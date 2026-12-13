package render_test

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	binaryencoding "encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
	"routeweaver/internal/resources"
	"strings"
	"testing"
	"time"

	"github.com/quic-go/quic-go/http3"
)

// This is a real native parser check, not deployment or network behavior proof.
// The full harness requires all binary env vars; ordinary unit tests skip it.
func TestNativeClientFixtures(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: "mihomo", Version: render.MihomoVersion}, {AdapterID: "sing-box", Version: render.SingBoxVersion}} {
		t.Run(target.AdapterID, func(t *testing.T) {
			env := "ROUTEWEAVER_MIHOMO_BIN"
			versionArgs := []string{"-v"}
			if target.AdapterID == "sing-box" {
				env = "ROUTEWEAVER_SINGBOX_BIN"
				versionArgs = []string{"version"}
			}
			binary := os.Getenv(env)
			if binary == "" {
				t.Skip("native validator not requested: " + env + " is unset")
			}
			version, err := exec.Command(binary, versionArgs...).CombinedOutput()
			if err != nil || !strings.Contains(string(version), target.Version) {
				t.Fatalf("native version mismatch: %s %v", version, err)
			}
			dir := t.TempDir()
			p := clientProfile()
			p.Endpoints[0].Name = "United Kingdom (Work), [TLS]"
			p.Groups[0].Name = "Choose (Main), [Group]"
			p.Runtime.Sniff = true
			p.Runtime.DNS = &domain.DNSIntent{Servers: []domain.DNSResolver{{ID: "dns", Type: "udp", Address: "1.1.1.1", Port: 53}}, Final: "dns"}
			p.Groups = append(p.Groups, domain.PolicyGroup{ID: "auto", Name: "Fast", Kind: "url-test", Members: []domain.ActionRef{{Kind: "group", Ref: "manual"}, {Kind: "endpoint", Ref: "us"}}, TestURL: "https://example.org/generate_204", IntervalSeconds: 300, ToleranceMS: 50})
			p.Rules = append(p.Rules, domain.PolicyRule{ID: "logic", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{{Op: "domain-suffix", Value: "example.net"}, {Op: "not", Children: []domain.MatchExpression{{Op: "domain", Value: "excluded.example.net"}}}}}, Action: domain.ActionRef{Kind: "reject"}})
			p.Rules = append(p.Rules, domain.PolicyRule{ID: "keyword", Match: domain.MatchExpression{Op: "domain-keyword", Value: "video"}, Action: domain.ActionRef{Kind: "reject"}})
			format := "mihomo-yaml"
			resourcePath := "rules/work.yaml"
			body := "payload:\n  - DOMAIN-SUFFIX,example.com\n"
			if target.AdapterID == "sing-box" {
				format = "sing-box-source"
				resourcePath = "rules/work.json"
				body = `{"version":5,"rules":[{"domain_suffix":["example.com"]}]}`
				p.Runtime.TUN = &domain.TUNIntent{Enabled: true, Addresses: []string{"172.19.0.1/30"}, AutoRoute: true}
			} else {
				for _, g := range []domain.PolicyGroup{{ID: "fallback", Name: "Fallback", Kind: "fallback"}, {ID: "balance", Name: "Balance", Kind: "load-balance", Strategy: "round-robin"}} {
					g.Members = []domain.ActionRef{{Kind: "endpoint", Ref: "uk"}, {Kind: "endpoint", Ref: "us"}}
					g.TestURL = "https://example.org/generate_204"
					g.IntervalSeconds = 300
					p.Groups = append(p.Groups, g)
				}
			}
			hash := sha256.Sum256([]byte(body))
			p.Resources = []domain.RuleResource{{ID: "work", UpdatePolicy: "pinned", Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + hex.EncodeToString(hash[:]), Format: format, FormatVersion: 5, Behavior: "classical", Location: "local", Path: resourcePath}}}}
			p.Rules = append(p.Rules, domain.PolicyRule{ID: "resource", Match: domain.MatchExpression{Op: "resource", Value: "work"}, Action: domain.ActionRef{Kind: "group", Ref: "auto"}})
			result, err := render.DefaultClients().Render(p, target, render.FullConfig)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.MkdirAll(filepath.Join(dir, "rules"), 0700); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(dir, resourcePath), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			configPath := filepath.Join(dir, result.Artifacts[0].Path)
			if err = os.WriteFile(configPath, []byte(result.Artifacts[0].Content), 0600); err != nil {
				t.Fatal(err)
			}
			args := []string{"-t", "-d", dir, "-f", configPath}
			if target.AdapterID == "sing-box" {
				args = []string{"check", "-c", configPath}
			}
			cmd := exec.Command(binary, args...)
			cmd.Dir = dir
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("native check failed: %v\n%s\n%s", err, output, result.Artifacts[0].Content)
			}
			t.Logf("%s %s native configuration check passed", target.AdapterID, target.Version)
			if os.Getenv("ROUTEWEAVER_UPDATE_FIXTURES") == "1" {
				destination := filepath.Join("testdata", target.AdapterID)
				if err = os.MkdirAll(filepath.Join(destination, "rules"), 0755); err != nil {
					t.Fatal(err)
				}
				input, _ := json.MarshalIndent(p, "", "  ")
				for filename, data := range map[string][]byte{"profile.json": input, result.Artifacts[0].Path: []byte(result.Artifacts[0].Content), resourcePath: []byte(body)} {
					if err = os.WriteFile(filepath.Join(destination, filename), data, 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

func TestNativeImportedClientProfiles(t *testing.T) {
	tests := []struct {
		name         string
		env          string
		versionArg   []string
		adapter      string
		version      string
		content      string
		resource     *resources.RuleFile
		resourceRefs map[string]domain.RuleResource
		parse        func(importer.ClientProfileImportRequest) (domain.ClientProfileIR, []importer.Diagnostic, error)
	}{
		{
			name: "mihomo", env: "ROUTEWEAVER_MIHOMO_BIN", versionArg: []string{"-v"}, adapter: "mihomo", version: render.MihomoVersion,
			content: "proxies:\n  - name: west\n    type: socks5\n    server: 192.0.2.10\n    port: 1080\nproxy-groups:\n  - name: manual\n    type: select\n    proxies: [west, DIRECT]\nrule-providers:\n  private:\n    type: file\n    behavior: domain\n    format: text\n    path: ./rules/private.txt\nrules:\n  - DOMAIN-SUFFIX,example.org,manual\n  - RULE-SET,private,manual\n  - MATCH,DIRECT\ndns:\n  enable: true\n  nameserver: [https://1.1.1.1/dns-query]\n  nameserver-policy:\n    '+.internal.example': tcp://192.0.2.53:5353\n",
			resource: func() *resources.RuleFile {
				file, err := resources.AcceptRuleFile(domain.RuleResource{
					ID: "native-import-rules", OwnerID: "owner", Name: "Private rules",
					UpdatePolicy: "follow", Formats: []domain.RuleResourceFormat{{Format: "mihomo-text", Behavior: "domain"}},
				}, []byte("private.example\n"))
				if err != nil {
					panic(err)
				}
				return &file
			}(),
			parse: importer.ParseMihomoProfile,
		},
		{
			name: "mihomo-remote-rules", env: "ROUTEWEAVER_MIHOMO_BIN", versionArg: []string{"-v"}, adapter: "mihomo", version: render.MihomoVersion,
			content: "proxies:\n  - name: west\n    type: socks5\n    server: 192.0.2.10\n    port: 1080\nproxy-groups: []\nrule-providers:\n  private:\n    type: http\n    behavior: domain\n    format: text\n    url: https://rules.example/list\n    path: ./rules/private.txt\n    interval: 3600\nrules:\n  - RULE-SET,private,DIRECT\n  - MATCH,DIRECT\n",
			resourceRefs: map[string]domain.RuleResource{"private": {
				ID: "remote-import-rules", OwnerID: "owner", Name: "Remote rules",
				Visibility: "public", UpdatePolicy: "follow", IntervalSeconds: 3600,
				Formats: []domain.RuleResourceFormat{{
					Revision: "reviewed", Digest: "sha256:" + strings.Repeat("a", 64),
					Format: "mihomo-text", Behavior: "domain", Location: "remote", URL: "https://rules.example/list",
				}},
			}},
			parse: importer.ParseMihomoProfile,
		},
		{
			name: "sing-box", env: "ROUTEWEAVER_SINGBOX_BIN", versionArg: []string{"version"}, adapter: "sing-box", version: render.SingBoxVersion,
			content: `{"outbounds":[{"type":"socks","tag":"west","server":"192.0.2.10","server_port":1080},{"type":"direct","tag":"direct"},{"type":"selector","tag":"manual","outbounds":["west","direct"]}],"route":{"rules":[{"domain_suffix":["example.org"],"outbound":"manual"},{"domain_suffix":["example.net","example.com"],"source_ip_cidr":["192.0.2.0/24"],"network":["tcp","udp"],"port":[443,8443],"port_range":["443:444"],"source_port_range":["1000:2000",":3000"],"interface_address":{"eth0":["192.0.2.0/24"]},"ip_version":6,"protocol":["tls"],"outbound":"manual"},{"type":"logical","mode":"or","rules":[{"domain_suffix":["logical.example"]},{"type":"logical","mode":"and","rules":[{"network":"tcp"},{"protocol":"tls"}]}],"outbound":"manual"},{"network":"icmp","outbound":"manual"},{"domain_suffix":"blocked.example","action":"reject"},{"domain_suffix":"dns.example","action":"hijack-dns"}],"final":"direct"},"dns":{"servers":[{"type":"udp","tag":"primary","server":"1.1.1.1"}],"final":"primary"}}`,
			parse:   importer.ParseSingBoxProfile,
		},
		{
			name: "sing-box-rule-set", env: "ROUTEWEAVER_SINGBOX_BIN", versionArg: []string{"version"}, adapter: "sing-box", version: render.SingBoxVersion,
			content: `{"outbounds":[{"type":"direct","tag":"direct"}],"route":{"rule_set":[{"type":"remote","tag":"private","format":"source","url":"https://rules.example/private.json","update_interval":"1d"}],"rules":[{"rule_set":"private","outbound":"direct"}],"final":"direct"}}`,
			resourceRefs: map[string]domain.RuleResource{"private": {
				ID: "singbox-remote-rules", OwnerID: "owner", Name: "Remote rules",
				Visibility: "public", UpdatePolicy: "follow", IntervalSeconds: 86400,
				Formats: []domain.RuleResourceFormat{{
					Revision: "reviewed", Digest: "sha256:" + strings.Repeat("a", 64),
					Format: "sing-box-source", FormatVersion: 3, Location: "remote", URL: "https://rules.example/private.json",
				}},
			}},
			parse: importer.ParseSingBoxProfile,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			binary := os.Getenv(tc.env)
			if binary == "" {
				t.Skip("native validator not requested: " + tc.env + " is unset")
			}
			version, err := exec.Command(binary, tc.versionArg...).CombinedOutput()
			if err != nil || !strings.Contains(string(version), tc.version) {
				t.Fatalf("native version mismatch: expected %s, got %s (%v)", tc.version, version, err)
			}
			request := importer.ClientProfileImportRequest{
				ProfileID: "imported-profile", Name: "Imported", OwnerID: "owner", Revision: "imported", Content: []byte(tc.content),
			}
			if tc.resource != nil {
				request.Resources = map[string]domain.RuleResource{"private": tc.resource.Resource}
			}
			if tc.resourceRefs != nil {
				request.Resources = tc.resourceRefs
			}
			profile, _, err := tc.parse(request)
			if err != nil {
				t.Fatal(err)
			}
			result, err := render.DefaultClients().Render(profile, render.Target{AdapterID: tc.adapter, Version: tc.version}, render.FullConfig)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if tc.resource != nil {
				resourcePath := filepath.Join(dir, tc.resource.Resource.PrimaryFormat().Path)
				if err := os.MkdirAll(filepath.Dir(resourcePath), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(resourcePath, tc.resource.Body, 0600); err != nil {
					t.Fatal(err)
				}
			}
			configPath := filepath.Join(dir, result.Artifacts[0].Path)
			if err := os.WriteFile(configPath, []byte(result.Artifacts[0].Content), 0600); err != nil {
				t.Fatal(err)
			}
			args := []string{"-t", "-d", dir, "-f", configPath}
			if tc.adapter == "sing-box" {
				args = []string{"check", "-c", configPath}
			}
			cmd := exec.Command(binary, args...)
			cmd.Dir = dir
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("native check failed: %v\n%s\n%s", err, output, result.Artifacts[0].Content)
			}
		})
	}
}

func TestNativeRemoteRuleResourceDownloadRoute(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: "mihomo", Version: render.MihomoVersion}, {AdapterID: "sing-box", Version: render.SingBoxVersion}} {
		t.Run(target.AdapterID, func(t *testing.T) {
			env := "ROUTEWEAVER_MIHOMO_BIN"
			versionArgs := []string{"-v"}
			if target.AdapterID == "sing-box" {
				env = "ROUTEWEAVER_SINGBOX_BIN"
				versionArgs = []string{"version"}
			}
			binary := os.Getenv(env)
			if binary == "" {
				t.Skip("native validator not requested: " + env + " is unset")
			}
			version, err := exec.Command(binary, versionArgs...).CombinedOutput()
			if err != nil || !strings.Contains(string(version), target.Version) {
				t.Fatalf("native version mismatch: expected %s, got %s (%v)", target.Version, version, err)
			}
			p := clientProfile()
			p.Groups = []domain.PolicyGroup{{ID: "download-proxy", Name: "Download proxy", Kind: "manual", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "uk"}}}}
			p.DefaultAction = domain.ActionRef{Kind: "direct"}
			p.Rules = nil
			format, behavior, versionNumber := "sing-box-source", "", 5
			if target.AdapterID == "mihomo" {
				format, behavior, versionNumber = "mihomo-yaml", "domain", 0
			}
			p.Resources = []domain.RuleResource{{
				ID:           "remote-rules",
				Visibility:   "public",
				UpdatePolicy: "follow", IntervalSeconds: 3600,
				DownloadVia: &domain.ActionRef{Kind: "group", Ref: "download-proxy"}, Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64),
					Format: format, FormatVersion: versionNumber, Behavior: behavior,
					Location: "remote", URL: "https://127.0.0.1:1/rules"}},
			}}
			if target.AdapterID == "sing-box" {
				p.Resources[0].DownloadHTTP = &domain.RuleDownloadHTTP{
					Version: 3, DisableVersionFallback: true, BindInterface: "lo",
					NetworkNamespace: "routeweaver-test", ProtectPath: "/run/routeweaver/protect.sock",
					IPv4BindAddress: "127.0.0.1", RoutingMark: 42, TCPFastOpen: true,
					BindAddressNoPort: true, ReuseAddress: true, TCPMultiPath: true,
					TCPKeepAliveSeconds: 30, TCPKeepAliveIntervalSeconds: 5, UDPFragment: true,
					ConnectTimeoutSeconds: 12, DomainResolver: "rw-system-dns",
					IdleTimeoutSeconds: 60, KeepAlivePeriodSeconds: 15,
					StreamReceiveWindowBytes: 1 << 20, ConnectionReceiveWindowBytes: 1 << 22,
					MaxConcurrentStreams: 100, InitialPacketSize: 1350, DisablePathMTUDiscovery: true,
				}
			}
			p.Rules = []domain.PolicyRule{{ID: "remote-rule", Match: domain.MatchExpression{Op: "resource", Value: "remote-rules"}, Action: domain.ActionRef{Kind: "reject"}}}
			result, err := render.DefaultClients().Render(p, target, render.FullConfig)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			configPath := filepath.Join(dir, result.Artifacts[0].Path)
			if err = os.WriteFile(configPath, []byte(result.Artifacts[0].Content), 0600); err != nil {
				t.Fatal(err)
			}
			args := []string{"-t", "-d", dir, "-f", configPath}
			if target.AdapterID == "sing-box" {
				args = []string{"check", "-c", configPath}
			}
			cmd := exec.Command(binary, args...)
			cmd.Dir = dir
			if output, checkErr := cmd.CombinedOutput(); checkErr != nil {
				t.Fatalf("native parser rejected remote rule download route: %v\n%s\n%s", checkErr, output, result.Artifacts[0].Content)
			}
		})
	}
}

func TestNativeSingBoxRemoteHTTPClientIsolationOptionsOn144(t *testing.T) {
	binary := os.Getenv("ROUTEWEAVER_SINGBOX_1_14_4_BIN")
	if binary == "" {
		t.Skip("native validator not requested: ROUTEWEAVER_SINGBOX_1_14_4_BIN is unset")
	}
	version, err := exec.Command(binary, "version").CombinedOutput()
	if err != nil || !strings.Contains(string(version), "1.14.4") {
		t.Fatalf("native sing-box version mismatch: want 1.14.4, got %s (%v)", version, err)
	}
	p := clientProfile()
	p.Resources = []domain.RuleResource{{
		ID:           "remote-rules",
		Visibility:   "public",
		UpdatePolicy: "follow", IntervalSeconds: 3600,
		DownloadHTTP: &domain.RuleDownloadHTTP{Engine: "apple", Version: 2, NetworkNamespace: "routeweaver-test", ProtectPath: "/run/routeweaver/protect.sock", TLS: &domain.RuleDownloadTLS{ServerName: "rules.example", ALPN: []string{"h2"}, MinVersion: "1.3", MaxVersion: "1.3", CertificatePath: "/run/routeweaver/rules-ca.pem"}}, Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64),
			Format: "sing-box-source", FormatVersion: 5, Location: "remote",
			URL: "https://127.0.0.1:1/rules.json"}},
	}}
	result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), result.Artifacts[0].Path)
	if err = os.WriteFile(configPath, []byte(result.Artifacts[0].Content), 0600); err != nil {
		t.Fatal(err)
	}
	if output, checkErr := exec.Command(binary, "check", "-c", configPath).CombinedOutput(); checkErr != nil {
		t.Fatalf("sing-box 1.14.4 rejected network namespace/protect path options: %v\n%s\n%s", checkErr, output, result.Artifacts[0].Content)
	}
}

func TestNativeSingBoxDownloadsRemoteRuleSetUsingHTTP2(t *testing.T) {
	binary := os.Getenv("ROUTEWEAVER_SINGBOX_BIN")
	if binary == "" {
		t.Skip("native validator not requested: ROUTEWEAVER_SINGBOX_BIN is unset")
	}
	version, err := exec.Command(binary, "version").CombinedOutput()
	if err != nil || !strings.Contains(string(version), render.SingBoxVersion) {
		t.Fatalf("native sing-box version mismatch: want %s, got %s (%v)", render.SingBoxVersion, version, err)
	}
	type downloadedRequest struct {
		protocol    int
		header      http.Header
		path        string
		serverName  string
		tlsVersion  uint16
		alpn        string
		clientName  string
		echAccepted bool
	}
	clientPublicKey, clientPrivateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientTemplate := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "routeweaver-fixture"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTemplate, clientTemplate, clientPublicKey, clientPrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	clientCertPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientDER})
	clientKeyDER, err := x509.MarshalPKCS8PrivateKey(clientPrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	clientKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: clientKeyDER})
	echPrivatePEM, echConfigPEM, err := render.GenerateListenerECHPair("cover.example")
	if err != nil {
		t.Fatal(err)
	}
	echPrivateBlock, _ := pem.Decode([]byte(echPrivatePEM))
	echPublicBlock, _ := pem.Decode([]byte(echConfigPEM))
	if echPrivateBlock == nil || echPublicBlock == nil || len(echPrivateBlock.Bytes) < 4 || len(echPublicBlock.Bytes) < 2 {
		t.Fatal("generated ECH key pair is invalid")
	}
	privateKeyLength := int(binaryencoding.BigEndian.Uint16(echPrivateBlock.Bytes))
	if privateKeyLength == 0 || 2+privateKeyLength+2 > len(echPrivateBlock.Bytes) {
		t.Fatal("generated ECH private key is invalid")
	}
	privateKey := echPrivateBlock.Bytes[2 : 2+privateKeyLength]
	configOffset := 2 + privateKeyLength
	echLength := int(binaryencoding.BigEndian.Uint16(echPrivateBlock.Bytes[configOffset:]))
	if echLength == 0 || configOffset+2+echLength != len(echPrivateBlock.Bytes) {
		t.Fatal("generated ECH key config is invalid")
	}
	serverECHConfig := echPrivateBlock.Bytes[configOffset+2:]
	configListLength := int(binaryencoding.BigEndian.Uint16(echPublicBlock.Bytes))
	if configListLength != len(echPublicBlock.Bytes)-2 || configListLength == 0 {
		t.Fatal("generated ECH public config is invalid")
	}
	publicECHConfig := base64.StdEncoding.EncodeToString(echPublicBlock.Bytes)
	requests := make(chan downloadedRequest, 3)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request := downloadedRequest{protocol: r.ProtoMajor, header: r.Header.Clone(), path: r.URL.Path}
		if r.TLS != nil {
			request.serverName, request.tlsVersion, request.alpn = r.TLS.ServerName, r.TLS.Version, r.TLS.NegotiatedProtocol
			request.echAccepted = r.TLS.ECHAccepted
			if len(r.TLS.PeerCertificates) > 0 {
				request.clientName = r.TLS.PeerCertificates[0].Subject.CommonName
			}
		}
		requests <- request
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":1,"rules":[]}`))
	}))
	server.EnableHTTP2 = true
	server.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, EncryptedClientHelloKeys: []tls.EncryptedClientHelloKey{{Config: serverECHConfig, PrivateKey: privateKey}}}
	server.StartTLS()
	defer server.Close()

	dir := t.TempDir()
	clientCertificatePath := filepath.Join(dir, "client.pem")
	clientKeyPath := filepath.Join(dir, "client-key.pem")
	if err = os.WriteFile(clientCertificatePath, clientCertPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(clientKeyPath, clientKeyPEM, 0600); err != nil {
		t.Fatal(err)
	}
	certificate := server.TLS.Certificates[0].Certificate[0]
	parsedCertificate, err := x509.ParseCertificate(certificate)
	if err != nil {
		t.Fatal(err)
	}
	publicKeyDER, err := x509.MarshalPKIXPublicKey(parsedCertificate.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	publicKeyDigest := sha256.Sum256(publicKeyDER)
	publicKeyPin := base64.StdEncoding.EncodeToString(publicKeyDigest[:])
	customRoot := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate}))
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	p := clientProfile()
	p.Runtime.MixedPort = port
	p.Resources = []domain.RuleResource{{
		ID:           "remote-rules",
		Visibility:   "public",
		UpdatePolicy: "follow", IntervalSeconds: 3600,
		DownloadVia:  &domain.ActionRef{Kind: "direct"},
		DownloadHTTP: &domain.RuleDownloadHTTP{Version: 2, DisableVersionFallback: true, DomainResolver: "rw-system-dns", Headers: map[string][]string{"Authorization": {"Bearer local-fixture"}, "X-Rule-Channel": {"stable", "mirror"}}, TLS: &domain.RuleDownloadTLS{ServerName: "example.com", ALPN: []string{"h2"}, MinVersion: "1.2", MaxVersion: "1.3", Certificate: customRoot, ClientCertificatePath: clientCertificatePath, ClientKeyPath: clientKeyPath, UTLSFingerprint: "chrome"}}, Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64),
			Format: "sing-box-source", FormatVersion: 5, Location: "remote",
			URL: server.URL + "/rules.json"}},
	}}
	pinned := p.Resources[0]
	pinned.ID = "pinned-rules"
	pinned.Formats = append([]domain.RuleResourceFormat(nil), p.Resources[0].Formats...)
	pinned.Formats[0].URL = server.URL + "/pinned.json"
	pinned.DownloadHTTP = &domain.RuleDownloadHTTP{Version: 2, DisableVersionFallback: true, TLS: &domain.RuleDownloadTLS{ServerName: "example.com", ALPN: []string{"h2"}, MinVersion: "1.2", MaxVersion: "1.3", CertificatePublicKeySHA256: []string{publicKeyPin}, ClientCertificatePath: clientCertificatePath, ClientKeyPath: clientKeyPath}}
	p.Resources = append(p.Resources, pinned)
	echResource := p.Resources[0]
	echResource.ID = "ech-rules"
	echResource.Formats = append([]domain.RuleResourceFormat(nil), p.Resources[0].Formats...)
	echResource.Formats[0].URL = server.URL + "/ech.json"
	echResource.DownloadHTTP = &domain.RuleDownloadHTTP{Version: 2, DisableVersionFallback: true, TLS: &domain.RuleDownloadTLS{ServerName: "example.com", ALPN: []string{"h2"}, MinVersion: "1.3", MaxVersion: "1.3", Certificate: customRoot, ClientCertificatePath: clientCertificatePath, ClientKeyPath: clientKeyPath, ECH: &domain.RuleDownloadECH{Config: publicECHConfig, QueryServerName: "cover.example"}}}
	p.Resources = append(p.Resources, echResource)
	result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, result.Artifacts[0].Path)
	if err = os.WriteFile(configPath, []byte(result.Artifacts[0].Content), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "-c", configPath)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	var logs strings.Builder
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	waited := false
	defer func() {
		cancel()
		if !waited {
			<-done
		}
		if t.Failed() {
			t.Log(logs.String())
		}
	}()
	seenPaths := map[string]bool{}
	for range 3 {
		select {
		case request := <-requests:
			if request.protocol != 2 {
				t.Fatalf("rule file download used HTTP/%d, want HTTP/2", request.protocol)
			}
			if request.serverName != "example.com" || request.alpn != "h2" || request.tlsVersion < tls.VersionTLS12 || request.tlsVersion > tls.VersionTLS13 {
				t.Fatalf("rule download TLS overrides were not applied: SNI=%q ALPN=%q TLS version=%x", request.serverName, request.alpn, request.tlsVersion)
			}
			if request.clientName != "routeweaver-fixture" {
				t.Fatalf("rule download did not present the configured client certificate: %q", request.clientName)
			}
			if (request.path == "/ech.json") != request.echAccepted {
				t.Fatalf("rule ECH negotiation state mismatch for %s: accepted=%t", request.path, request.echAccepted)
			}
			if request.path == "/rules.json" && (request.header.Get("Authorization") != "Bearer local-fixture" || !reflect.DeepEqual(request.header.Values("X-Rule-Channel"), []string{"stable", "mirror"})) {
				t.Fatalf("rule file download custom headers were not sent: %#v", request.header)
			}
			seenPaths[request.path] = true
		case runErr := <-done:
			waited = true
			t.Fatalf("sing-box exited before downloading the rule file: %v\n%s", runErr, logs.String())
		case <-ctx.Done():
			t.Fatalf("sing-box did not download the local rule file over HTTP/2: %v\n%s", ctx.Err(), logs.String())
		}
	}
	if !seenPaths["/rules.json"] || !seenPaths["/pinned.json"] || !seenPaths["/ech.json"] {
		t.Fatalf("custom CA, pinned and ECH rule resources were not all downloaded: %#v", seenPaths)
	}
}

func TestNativeSingBoxDownloadsRemoteRuleSetUsingHTTP3(t *testing.T) {
	binary := os.Getenv("ROUTEWEAVER_SINGBOX_BIN")
	if binary == "" {
		t.Skip("native validator not requested: ROUTEWEAVER_SINGBOX_BIN is unset")
	}
	wantVersion := os.Getenv("ROUTEWEAVER_SINGBOX_EXPECTED_VERSION")
	if wantVersion == "" {
		wantVersion = render.SingBoxVersion
	}
	version, err := exec.Command(binary, "version").CombinedOutput()
	if err != nil || !strings.Contains(string(version), wantVersion) {
		t.Fatalf("native sing-box version mismatch: want %s, got %s (%v)", wantVersion, version, err)
	}
	requests := make(chan int, 2)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.ProtoMajor
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":1,"rules":[]}`))
	})
	fixture := httptest.NewTLSServer(nil)
	t.Cleanup(fixture.Close)
	certificate := fixture.TLS.Certificates[0]
	socket, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http3.Server{Handler: handler, TLSConfig: &tls.Config{Certificates: []tls.Certificate{certificate}}}
	go func() { _ = server.Serve(socket) }()
	t.Cleanup(func() { _ = server.Close(); _ = socket.Close() })

	dir := t.TempDir()
	certificatePath := filepath.Join(dir, "test-root.pem")
	if err = os.WriteFile(certificatePath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]}), 0600); err != nil {
		t.Fatal(err)
	}
	p := clientProfile()
	p.Resources = []domain.RuleResource{{
		ID:         "remote-rules",
		Visibility: "public",

		UpdatePolicy: "follow", IntervalSeconds: 3600, DownloadVia: &domain.ActionRef{Kind: "direct"},
		DownloadHTTP: &domain.RuleDownloadHTTP{Version: 3, DisableVersionFallback: true, InitialPacketSize: 1350, DisablePathMTUDiscovery: true}, Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64),
			Format: "sing-box-source", FormatVersion: 5, Location: "remote",
			URL: fmt.Sprintf("https://127.0.0.1:%d/rules.json", socket.LocalAddr().(*net.UDPAddr).Port)}},
	}}
	result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, result.Artifacts[0].Path)
	if err = os.WriteFile(configPath, []byte(result.Artifacts[0].Content), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "-c", configPath)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "SSL_CERT_FILE="+certificatePath)
	var logs strings.Builder
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	waited := false
	defer func() {
		cancel()
		if !waited {
			<-done
		}
		if t.Failed() {
			t.Log(logs.String())
		}
	}()
	select {
	case protocol := <-requests:
		if protocol != 3 {
			t.Fatalf("rule file download used HTTP/%d, want HTTP/3", protocol)
		}
	case runErr := <-done:
		waited = true
		t.Fatalf("sing-box exited before downloading the rule file: %v\n%s", runErr, logs.String())
	case <-ctx.Done():
		t.Fatalf("sing-box did not download the local rule file over HTTP/3: %v\n%s", ctx.Err(), logs.String())
	}
}

func TestNativeMihomoStickySessionsConfiguration(t *testing.T) {
	binary := os.Getenv("ROUTEWEAVER_MIHOMO_BIN")
	if binary == "" {
		t.Skip("native validator not requested: ROUTEWEAVER_MIHOMO_BIN is unset")
	}
	p := clientProfile()
	p.Groups = []domain.PolicyGroup{{
		ID: "sticky", Name: "Sticky", Kind: "load-balance", Strategy: "sticky-sessions",
		Members: []domain.ActionRef{{Kind: "endpoint", Ref: "uk"}, {Kind: "endpoint", Ref: "us"}},
		TestURL: "https://example.org/generate_204", IntervalSeconds: 60,
	}}
	p.DefaultAction = domain.ActionRef{Kind: "group", Ref: "sticky"}
	p.Rules = nil
	result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	configPath := filepath.Join(dir, result.Artifacts[0].Path)
	if err = os.WriteFile(configPath, []byte(result.Artifacts[0].Content), 0600); err != nil {
		t.Fatal(err)
	}
	version, err := exec.Command(binary, "-v").CombinedOutput()
	if err != nil || !strings.Contains(string(version), render.MihomoVersion) {
		t.Fatalf("native version mismatch: expected %s, got %s (%v)", render.MihomoVersion, version, err)
	}
	cmd := exec.Command(binary, "-t", "-d", dir, "-f", configPath)
	cmd.Dir = dir
	if output, checkErr := cmd.CombinedOutput(); checkErr != nil {
		t.Fatalf("Mihomo rejected sticky-sessions configuration: %v\n%s", checkErr, output)
	}
}

func TestNativeShadowsocksHTTPPluginConfigurations(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: "sing-box", Version: render.SingBoxVersion}, {AdapterID: "mihomo", Version: render.MihomoVersion}} {
		t.Run(target.AdapterID, func(t *testing.T) {
			env := "ROUTEWEAVER_SINGBOX_BIN"
			if target.AdapterID == "mihomo" {
				env = "ROUTEWEAVER_MIHOMO_BIN"
			}
			binary := os.Getenv(env)
			if binary == "" {
				t.Skip("native validator not requested: " + env + " is unset")
			}
			p := clientProfile()
			p.Endpoints[1].Connection.ShadowsocksPlugin = &domain.ShadowsocksPluginOptions{Type: "obfs-local", Mode: "http", Host: "front.example"}
			result, err := render.DefaultClients().Render(p, target, render.FullConfig)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			configPath := filepath.Join(dir, result.Artifacts[0].Path)
			if err = os.WriteFile(configPath, []byte(result.Artifacts[0].Content), 0600); err != nil {
				t.Fatal(err)
			}
			args := []string{"-t", "-d", dir, "-f", configPath}
			if target.AdapterID == "sing-box" {
				args = []string{"check", "-c", configPath}
			}
			if output, checkErr := exec.Command(binary, args...).CombinedOutput(); checkErr != nil {
				t.Fatalf("native %s rejected Shadowsocks plugin config: %v\n%s", target.AdapterID, checkErr, output)
			}
		})
	}
}

func TestNativeVLESSClientFixtures(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: "mihomo", Version: render.MihomoVersion}, {AdapterID: "sing-box", Version: render.SingBoxVersion}} {
		for _, transport := range []string{"tcp", "ws", "grpc", "httpupgrade", "ws-early-data"} {
			t.Run(target.AdapterID+"/"+transport, func(t *testing.T) {
				env := "ROUTEWEAVER_MIHOMO_BIN"
				if target.AdapterID == "sing-box" {
					env = "ROUTEWEAVER_SINGBOX_BIN"
				}
				binary := os.Getenv(env)
				if binary == "" {
					t.Skip("native validator not requested")
				}
				p := clientProfile()
				c := domain.Connection{Host: "192.0.2.30", Port: 443, Protocol: "vless", UUID: "00000000-0000-4000-8000-000000000001", PacketEncoding: "xudp", TLS: &domain.TLSOptions{Enabled: true, ServerName: "example.com", Fingerprint: "chrome"}, Transport: &domain.TransportOptions{Type: transport}}
				switch transport {
				case "tcp":
					c.Flow = "xtls-rprx-vision"
					c.TLS.Reality = &domain.RealityOptions{PublicKey: "ZCBkxteC4GSHx-8OeSWgGTcJfD-KQYJgKfAnPcnL_q0", ShortID: "0123456789abcdef"}
				case "ws-early-data", "ws", "httpupgrade":
					if transport == "ws-early-data" {
						c.Transport.Type = "ws"
						c.Transport.MaxEarlyData = 2048
						c.Transport.EarlyDataHeaderName = "Sec-WebSocket-Protocol"
					}
					c.Transport.Path = "/proxy"
					c.Transport.Host = "cdn.example.com"
					c.TLS.ALPN = []string{"http/1.1"}
				case "grpc":
					c.Transport.ServiceName = "proxy"
					c.TLS.ALPN = []string{"h2"}
				}
				p.Endpoints[0].Connection = c
				result, err := render.DefaultClients().Render(p, target, render.FullConfig)
				if err != nil {
					t.Fatal(err)
				}
				dir := t.TempDir()
				file := filepath.Join(dir, "config.json")
				if err = os.WriteFile(file, []byte(result.Artifacts[0].Content), 0600); err != nil {
					t.Fatal(err)
				}
				args := []string{"-t", "-d", dir, "-f", file}
				if target.AdapterID == "sing-box" {
					args = []string{"check", "-c", file}
				}
				cmd := exec.Command(binary, args...)
				cmd.Dir = dir
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("native VLESS check failed: %v\n%s\n%s", err, output, result.Artifacts[0].Content)
				}
				if os.Getenv("ROUTEWEAVER_UPDATE_FIXTURES") == "1" && transport != "ws-early-data" {
					dir := filepath.Join("testdata", target.AdapterID)
					if err = os.MkdirAll(dir, 0755); err != nil {
						t.Fatal(err)
					}
					if err = os.WriteFile(filepath.Join(dir, "vless-"+transport+".json"), []byte(result.Artifacts[0].Content), 0644); err != nil {
						t.Fatal(err)
					}
				}
			})
		}
	}
}

func TestNativeServerFixtures(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		for _, protocol := range []string{"socks", "shadowsocks", "vless"} {
			t.Run(target.AdapterID+"/"+target.Version+"/"+protocol, func(t *testing.T) {
				ir := serverIR(target.AdapterID, target.Version)
				listener := &ir.Programs[0].Listener.Connection
				switch protocol {
				case "shadowsocks":
					*listener = domain.Connection{Host: "127.0.0.1", Port: 18080, Protocol: protocol, Method: "2022-blake3-aes-128-gcm", Password: base64.StdEncoding.EncodeToString([]byte("fixture-server12"))}
					setTestListenerPrincipal(&ir.Programs[0], domain.PrincipalCredential{Password: base64.StdEncoding.EncodeToString([]byte("fixture-user-key"))})
				case "vless":
					*listener = domain.Connection{Host: "127.0.0.1", Port: 18443, Protocol: protocol, UUID: "00000000-0000-4000-8000-000000000001", Flow: "xtls-rprx-vision", TLS: &domain.TLSOptions{Enabled: true, ServerName: "example.com", Fingerprint: "chrome", Reality: &domain.RealityOptions{PublicKey: "ZCBkxteC4GSHx-8OeSWgGTcJfD-KQYJgKfAnPcnL_q0", ShortID: "0123456789abcdef"}}}
					ir.Programs[0].TLS = &domain.ServerTLSOptions{Reality: &domain.ServerRealityOptions{PrivateKey: "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8", HandshakeServer: "example.com", HandshakePort: 443, ServerNames: []string{"example.com"}, ShortIDs: []string{"0123456789abcdef"}}}
					serverKeyBytes, err := base64.RawURLEncoding.DecodeString(ir.Programs[0].TLS.Reality.PrivateKey)
					if err != nil {
						t.Fatal(err)
					}
					serverKey, err := ecdh.X25519().NewPrivateKey(serverKeyBytes)
					if err != nil {
						t.Fatal(err)
					}
					listener.TLS.Reality.PublicKey = base64.RawURLEncoding.EncodeToString(serverKey.PublicKey().Bytes())
					ir.Programs[0].Egress[2] = domain.Connection{Host: "192.0.2.30", Port: 443, Protocol: "vless", UUID: "00000000-0000-4000-8000-000000000002", Flow: "xtls-rprx-vision", TLS: &domain.TLSOptions{Enabled: true, ServerName: "example.com", Fingerprint: "chrome", Reality: &domain.RealityOptions{PublicKey: "ZCBkxteC4GSHx-8OeSWgGTcJfD-KQYJgKfAnPcnL_q0", ShortID: "0123456789abcdef"}}}
				}
				ir.Programs[0].Rules = []domain.PolicyRule{{ID: "block", Match: domain.MatchExpression{Op: "domain", Value: "blocked.example"}, Action: domain.ActionRef{Kind: "reject"}}, {ID: "direct", Match: domain.MatchExpression{Op: "ip-cidr", Value: "192.0.2.0/24"}, Action: domain.ActionRef{Kind: "direct"}}}
				resourceBody := `{"version":5,"rules":[{"domain_suffix":["rules.example"]}]}`
				if target.AdapterID == render.ServerAdapterManagedSingBox {
					hash := sha256.Sum256([]byte(resourceBody))
					ir.Programs[0].Resources = []domain.RuleResource{{ID: "server-rules", UpdatePolicy: "pinned", Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + hex.EncodeToString(hash[:]), Format: "sing-box-source", FormatVersion: 5, Location: "local", Path: "server-rules.json"}}}}
					ir.Programs[0].Rules = append(ir.Programs[0].Rules, domain.PolicyRule{ID: "file-rule", Match: domain.MatchExpression{Op: "resource", Value: "server-rules"}, Action: domain.ActionRef{Kind: "reject"}})
				}
				artifacts, err := renderNativeServer(ir)
				if err != nil {
					t.Fatal(err)
				}
				if target.AdapterID == render.ServerAdapterManagedSingBox {
					artifacts = append(artifacts, domain.Artifact{Path: ir.Programs[0].Instance.ID + "/server-rules.json", Content: resourceBody})
				}
				target.checkArtifacts(t, artifacts)
				if os.Getenv("ROUTEWEAVER_UPDATE_FIXTURES") == "1" {
					fixtureName := "server-" + strings.TrimPrefix(target.AdapterID, "routeweaver/")
					dir := filepath.Join("testdata", fixtureName)
					if err = os.MkdirAll(dir, 0755); err != nil {
						t.Fatal(err)
					}
					if target.AdapterID == render.ServerAdapterManagedSingBox {
						if err = os.WriteFile(filepath.Join(dir, "server-rules.json"), []byte(resourceBody), 0644); err != nil {
							t.Fatal(err)
						}
					}
					if err = os.WriteFile(filepath.Join(dir, protocol+".json"), []byte(artifacts[0].Content), 0644); err != nil {
						t.Fatal(err)
					}
				}
			})
		}
	}
}

func TestNativeSingBoxServerConnectorLocalBindOptions(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID != render.ServerAdapterManagedSingBox {
			continue
		}
		t.Run(target.Version, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			program := &ir.Programs[0]
			program.Egress = nil
			program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "exit"}
			program.Connectors = []domain.ServerConnector{{
				ID: "exit", SourceAddress: "127.0.0.2", BindAddressNoPort: true, ReuseAddress: true, NetworkNamespace: "rw-egress",
				Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.1", Port: 1080},
			}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			target.checkArtifacts(t, artifacts)
		})
	}
}
