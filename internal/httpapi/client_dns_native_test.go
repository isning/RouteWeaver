package httpapi_test

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	"golang.org/x/net/dns/dnsmessage"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

const resolvedClientDomain = "resolved.example.invalid."
const missingClientDomain = "unavailable.example.invalid."
const customClientDoHPath = "/test/resolver"

// Exact API-published bytes configure the client's resolver. Unlike the SOCKS
// delegation case, direct routing forces resolution before reaching the origin.
func TestNativeDownloadedClientConfiguredDNS(t *testing.T) {
	for _, scenario := range []struct {
		name, resolver string
		target         render.Target
	}{
		{"mihomo", "udp", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}},
		{"mihomo", "tcp", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}},
		{"sing-box", "udp", render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}},
		{"sing-box", "tcp", render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}},
		{"mihomo", "https", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}},
		{"mihomo", "https-wrong-name", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}},
		{"mihomo", "tls", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}},
		{"mihomo", "tls-wrong-name", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}},
		{"sing-box", "tls", render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}},
		{"sing-box", "https", render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}},
		{"xray", "https", render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}},
		{"historical-xray", "https", render.Target{AdapterID: "xray", Version: render.HistoricalClientXrayVersion}},
		{"mihomo", "quic", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}},
		{"mihomo", "quic-wrong-name", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}},
		{"mihomo", "http3", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}},
		{"mihomo", "http3-wrong-name", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}},
		{"sing-box", "http3", render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}},
		{"sing-box", "quic", render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}},
		{"xray", "quic", render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}},
		{"historical-xray", "quic", render.Target{AdapterID: "xray", Version: render.HistoricalClientXrayVersion}},
	} {
		testName := scenario.name
		if scenario.resolver != "udp" {
			testName += "-" + scenario.resolver
		}
		t.Run(testName, func(t *testing.T) {
			target := scenario.target
			if !strings.Contains(","+os.Getenv("ROUTEWEAVER_CLIENT_PROCESS_TESTS")+",", ","+scenario.name+",") {
				t.Skip("explicit client process opt-in required")
			}
			binary := os.Getenv("ROUTEWEAVER_MIHOMO_BIN")
			args := []string{"-v"}
			if target.AdapterID == "sing-box" {
				binary = os.Getenv("ROUTEWEAVER_SINGBOX_BIN")
				args = []string{"version"}
			}
			if target.AdapterID == "xray" {
				if target.Version == render.ClientXrayVersion {
					binary = os.Getenv("ROUTEWEAVER_CLIENT_XRAY_CURRENT_BIN")
				} else {
					binary = os.Getenv("ROUTEWEAVER_XRAY_BIN")
				}
				args = []string{"version"}
			}
			if binary == "" {
				t.Fatal("requested native executable missing")
			}
			versionCtx, versionCancel := context.WithTimeout(context.Background(), 3*time.Second)
			version, err := exec.CommandContext(versionCtx, binary, args...).CombinedOutput()
			versionCancel()
			if err != nil || !strings.Contains(string(version), target.Version) {
				t.Fatalf("native version mismatch: %v %s", err, version)
			}
			dns := &clientDNSFixture{}
			var resolverAddress, resolverPath, resolverName, verifyName string
			resolverType := strings.TrimSuffix(scenario.resolver, "-wrong-name")
			wrongName := resolverType != scenario.resolver
			if target.AdapterID == "mihomo" && resolverType != "udp" && resolverType != "tcp" {
				verifyName = "example.com"
				if wrongName {
					verifyName = "wrong.example"
				}
			}
			var resolverPort int
			var certificate []byte
			if target.AdapterID == "sing-box" && resolverType != "udp" && resolverType != "tcp" {
				resolverName = "example.com"
			}
			switch resolverType {
			case "tcp", "tls":
				var config *tls.Config
				if resolverType == "tls" {
					config, certificate = clientDNSTLSFixture(resolverName)
				}
				listener := newClientStreamDNSFixture(t, dns, config)
				resolverAddress = listener.Addr().String()
				resolverPort = listener.Addr().(*net.TCPAddr).Port
			case "https":
				resolverPath = customClientDoHPath
				server := newClientDoHFixture(dns, resolverPath, resolverName)
				defer server.Close()
				resolverAddress = server.Listener.Addr().String()
				resolverPort = server.Listener.Addr().(*net.TCPAddr).Port
				certificate = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
			case "http3":
				resolverPath = customClientDoHPath
				socket, err := net.ListenPacket("udp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				config, cert := clientDNSTLSFixture(resolverName)
				server := &http3.Server{TLSConfig: config, Handler: clientDoHHandler(dns, resolverPath, resolverName)}
				done := make(chan struct{})
				go func() { defer close(done); _ = server.Serve(socket) }()
				t.Cleanup(func() { server.Close(); socket.Close(); <-done })
				resolverAddress = socket.LocalAddr().String()
				resolverPort = socket.LocalAddr().(*net.UDPAddr).Port
				certificate = cert
			case "quic":
				listener, cert := newClientDoQFixture(t, dns, resolverName)
				resolverAddress = listener.Addr().String()
				resolverPort = listener.Addr().(*net.UDPAddr).Port
				certificate = cert
			default:
				dns = newClientDNSFixture(t)
				resolverAddress = dns.conn.LocalAddr().String()
				resolverPort = dns.conn.LocalAddr().(*net.UDPAddr).Port
			}
			var reached atomic.Int64
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reached.Add(1)
				io.WriteString(w, "configured-dns-origin")
			}))
			defer origin.Close()
			originURL, _ := url.Parse(origin.URL)
			feed, port := publishedClientDNSFeed(t, target, resolverType, resolverPath, resolverName, verifyName, resolverPort)
			dir := t.TempDir()
			config := filepath.Join(dir, "downloaded-dns-feed.json")
			if err = os.WriteFile(config, []byte(feed), 0600); err != nil {
				t.Fatal(err)
			}
			log, err := os.Create(filepath.Join(dir, "native.log"))
			if err != nil {
				t.Fatal(err)
			}
			defer log.Close()
			args = []string{"-d", dir, "-f", config}
			marker, hook, err := newClientReadyMarker(dir, target.AdapterID)
			if err != nil {
				t.Fatal(err)
			}
			if hook != "" {
				args = append(args, "-post-up", hook)
			}
			if target.AdapterID == "sing-box" {
				args = []string{"run", "-c", config, "-D", dir}
			} else if target.AdapterID == "xray" {
				args = []string{"run", "-config", config}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, args...)
			if len(certificate) != 0 {
				root := filepath.Join(dir, "fixture-ca.pem")
				if err := os.WriteFile(root, certificate, 0600); err != nil {
					t.Fatal(err)
				}
				cmd.Env = append(os.Environ(), "SSL_CERT_FILE="+root)
			}
			cmd.Dir = dir
			cmd.Stdout = log
			cmd.Stderr = log
			binaryBytes, err := os.ReadFile(binary)
			if err != nil {
				t.Fatal(err)
			}
			binarySHA, configSHA := sha256.Sum256(binaryBytes), sha256.Sum256([]byte(feed))
			started := time.Now()
			if err = cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			var exitErr error // Read only after done closes.
			go func() { exitErr = cmd.Wait(); close(done) }()
			t.Cleanup(func() {
				cancel()
				processStatus := "did not exit"
				select {
				case <-done:
					processStatus = fmt.Sprint(exitErr)
				case <-time.After(3 * time.Second):
					t.Error("native DNS child did not exit")
				}
				if t.Failed() {
					body, readErr := os.ReadFile(log.Name())
					markerBytes, markerErr := os.ReadFile(marker)
					t.Logf("native DNS diagnostics: elapsed=%s pid=%d exit=%s binarySHA256=%x configSHA256=%x origin=%s mixed=127.0.0.1:%d dns=%s marker=%q markerReadError=%v reached=%d positiveQueries=%d negativeQueries=%d nativeLogReadError=%v\nnative.log:\n%s", time.Since(started), cmd.Process.Pid, processStatus, binarySHA, configSHA, origin.URL, port, resolverAddress, markerBytes, markerErr, reached.Load(), dns.positive.Load(), dns.negative.Load(), readErr, body)
				}
			})
			address := fmt.Sprintf("127.0.0.1:%d", port)
			startup, startupCancel := context.WithTimeout(ctx, 5*time.Second)
			err = waitClientReady(startup, address, marker, done)
			startupCancel()
			if err != nil {
				t.Fatal(err)
			}
			scheme := "http"
			if target.AdapterID == "xray" {
				scheme = "socks5"
			}
			proxy, _ := url.Parse(scheme + "://" + address)
			transport := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
			r, err := client.Get("http://" + net.JoinHostPort(strings.TrimSuffix(resolvedClientDomain, "."), originURL.Port()) + "/")
			if wrongName {
				if r != nil {
					r.Body.Close()
				}
				if (err == nil && (r == nil || r.StatusCode < 400)) || dns.positive.Load() != 0 || reached.Load() != 0 {
					t.Fatalf("wrong certificate name did not block upstream requests: %v", err)
				}
				return
			}
			if target.Version == render.ClientXrayVersion && scenario.resolver == "quic" {
				// This Xray DoQ version uses its bundled CA pool and does not trust the fixture CA.
				if r != nil {
					r.Body.Close()
				}
				logBytes, readErr := os.ReadFile(log.Name())
				if err == nil || readErr != nil || !strings.Contains(string(logBytes), "certificate signed by unknown authority") ||
					dns.positive.Load() != 0 || reached.Load() != 0 {
					t.Fatalf("Xray DoQ did not reject the untrusted resolver: %v (%v)", err, readErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("configured DNS positive: %v", err)
			}
			body, err := io.ReadAll(r.Body)
			r.Body.Close()
			if err != nil || r.StatusCode != 200 || string(body) != "configured-dns-origin" || reached.Load() != 1 || dns.positive.Load() == 0 {
				t.Fatalf("configured resolver not proven: status=%d body=%q err=%v reached=%d queries=%d", r.StatusCode, body, err, reached.Load(), dns.positive.Load())
			}
			r, err = client.Get("http://" + net.JoinHostPort(strings.TrimSuffix(missingClientDomain, "."), originURL.Port()) + "/")
			if err == nil {
				body, readErr := io.ReadAll(r.Body)
				r.Body.Close()
				if readErr == nil && r.StatusCode == 200 {
					t.Fatalf("NXDOMAIN unexpectedly succeeded: %q", body)
				}
			}
			if dns.negative.Load() == 0 {
				t.Fatal("failure did not query configured resolver")
			}
			if reached.Load() != 1 {
				t.Fatal("failed resolution reached the origin")
			}
			t.Logf("%s %s: exact published DNS configuration, observed %s resolution to owned origin and fresh-name NXDOMAIN failure passed", target.AdapterID, target.Version, scenario.resolver)
		})
	}
}

// The hostname normally resolves to loopback through the selected default
// resolver. A domain-specific rule must instead query the second local
// resolver, which returns 127.0.0.2 where the owned HTTP origin listens.
func TestNativePublishedClientDNSDomainRule(t *testing.T) {
	for _, scenario := range []struct {
		name, adapter, match, ruleDomain, version string
		staticAnswer                              bool
	}{
		{name: "sing-box-static-answer", adapter: "sing-box", match: "domain", ruleDomain: strings.TrimSuffix(resolvedClientDomain, "."), staticAnswer: true},
		{name: "xray-static-answer", adapter: "xray", match: "domain", ruleDomain: strings.TrimSuffix(resolvedClientDomain, "."), staticAnswer: true},
		{name: "mihomo-static-answer", adapter: "mihomo", match: "domain", ruleDomain: strings.TrimSuffix(resolvedClientDomain, "."), staticAnswer: true},
		{name: "mihomo-exact", adapter: "mihomo", match: "domain", ruleDomain: strings.TrimSuffix(resolvedClientDomain, ".")},
		{name: "mihomo-suffix", adapter: "mihomo", match: "domain-suffix", ruleDomain: "example.invalid"},
		{name: "sing-box-exact", adapter: "sing-box", match: "domain", ruleDomain: strings.TrimSuffix(resolvedClientDomain, ".")},
		{name: "sing-box-suffix", adapter: "sing-box", match: "domain-suffix", ruleDomain: "example.invalid"},
		{name: "sing-box-keyword", adapter: "sing-box", match: "domain-keyword", ruleDomain: "resolved"},
		{name: "sing-box-regex", adapter: "sing-box", match: "domain-regex", ruleDomain: `^resolved\.example\.invalid\.?$`},
		{name: "sing-box-current-regex", adapter: "sing-box", version: render.ClientSingBoxVersion, match: "domain-regex", ruleDomain: `^resolved\.example\.invalid\.?$`},
		{name: "xray-exact", adapter: "xray", match: "domain", ruleDomain: strings.TrimSuffix(resolvedClientDomain, ".")},
		{name: "xray-suffix", adapter: "xray", match: "domain-suffix", ruleDomain: "example.invalid"},
		{name: "xray-keyword", adapter: "xray", match: "domain-keyword", ruleDomain: "resolved"},
		{name: "xray-regex", adapter: "xray", match: "domain-regex", ruleDomain: `^resolved\.example\.invalid\.?$`},
		{name: "xray-historical-regex", adapter: "xray", version: render.HistoricalClientXrayVersion, match: "domain-regex", ruleDomain: `^resolved\.example\.invalid\.?$`},
	} {
		scenario := scenario
		adapter := scenario.adapter
		t.Run(scenario.name, func(t *testing.T) {
			if !strings.Contains(","+os.Getenv("ROUTEWEAVER_CLIENT_PROCESS_TESTS")+",", ","+adapter+",") {
				t.Skip("explicit client process opt-in required")
			}
			target := render.Target{AdapterID: adapter, Version: render.MihomoVersion}
			binary := os.Getenv("ROUTEWEAVER_MIHOMO_BIN")
			if adapter == "sing-box" {
				target.Version = render.SingBoxVersion
				binary = os.Getenv("ROUTEWEAVER_SINGBOX_BIN")
				if scenario.version != "" {
					target.Version = scenario.version
					binary = os.Getenv("ROUTEWEAVER_SINGBOX_1_14_4_BIN")
				}
			}
			if adapter == "xray" {
				target.Version = render.ClientXrayVersion
				binary = os.Getenv("ROUTEWEAVER_CLIENT_XRAY_CURRENT_BIN")
				if scenario.version != "" {
					target.Version = scenario.version
					binary = os.Getenv("ROUTEWEAVER_XRAY_BIN")
				}
			}
			if binary == "" {
				t.Fatal("requested native executable missing")
			}
			versionArgs := []string{"-v"}
			if adapter == "sing-box" {
				versionArgs = []string{"version"}
			}
			if adapter == "xray" {
				versionArgs = []string{"version"}
			}
			version, err := exec.Command(binary, versionArgs...).CombinedOutput()
			if err != nil || !strings.Contains(string(version), target.Version) {
				t.Fatalf("native version mismatch: %v %s", err, version)
			}

			defaultDNS := newClientDNSFixture(t)
			privateDNS := newClientDNSFixture(t)
			privateDNS.answer = [4]byte{127, 0, 0, 2}
			origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "domain-rule-origin") }))
			origin.Listener, err = net.Listen("tcp4", "127.0.0.2:0")
			if err != nil {
				t.Fatal(err)
			}
			origin.Start()
			defer origin.Close()
			originURL, _ := url.Parse(origin.URL)

			s, srv := makeServer(t)
			user := inviteClient(t, s, srv, "dns-rule-"+scenario.name)
			p := templateTestProfile("dns-rule-"+scenario.name, target)
			p.IR.Endpoints = nil
			p.IR.DefaultAction = domain.ActionRef{Kind: "direct"}
			p.IR.Runtime.MixedPort = publishedFreePort(t)
			defaultAddress := defaultDNS.conn.LocalAddr().(*net.UDPAddr)
			privateAddress := privateDNS.conn.LocalAddr().(*net.UDPAddr)
			dnsRule := domain.DNSRule{Match: scenario.match, Domain: scenario.ruleDomain, Server: "private"}
			if scenario.staticAnswer {
				dnsRule.Server = ""
				dnsRule.Addresses = []string{"127.0.0.2"}
			}
			p.IR.Runtime.DNS = &domain.DNSIntent{
				Servers: []domain.DNSResolver{
					{ID: "default", Type: "udp", Address: "127.0.0.1", Port: defaultAddress.Port},
					{ID: "private", Type: "udp", Address: "127.0.0.1", Port: privateAddress.Port},
				},
				Final: "default",
				Rules: []domain.DNSRule{dnsRule},
			}
			if code, _, body := req(t, user.c, "POST", srv.URL+"/api/me/profiles", user.csrf, p); code != 200 {
				t.Fatalf("save profile: %d %s", code, body)
			}
			code, output, body := req(t, user.c, "POST", srv.URL+"/api/me/outputs", user.csrf, map[string]string{"id": "dns-rule-output", "name": "DNS rule", "profileId": p.ID})
			if code != 201 {
				t.Fatalf("publish output: %d %s", code, body)
			}
			code, _, feed := req(t, http.DefaultClient, "GET", srv.URL+output["feedPath"].(string), "", nil)
			if code != 200 {
				t.Fatalf("download feed: %d", code)
			}

			dir := t.TempDir()
			config := filepath.Join(dir, "published-dns-rule.json")
			if err := os.WriteFile(config, []byte(feed), 0600); err != nil {
				t.Fatal(err)
			}
			log, err := os.Create(filepath.Join(dir, "native.log"))
			if err != nil {
				t.Fatal(err)
			}
			defer log.Close()
			args := []string{"-d", dir, "-f", config}
			marker, hook, err := newClientReadyMarker(dir, adapter)
			if err != nil {
				t.Fatal(err)
			}
			if adapter == "sing-box" {
				args = []string{"run", "-c", config, "-D", dir}
			}
			if adapter == "xray" {
				args = []string{"run", "-config", config}
			}
			if hook != "" {
				args = append(args, "-post-up", hook)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, args...)
			cmd.Dir, cmd.Stdout, cmd.Stderr = dir, log, log
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			var exitErr error
			go func() { exitErr = cmd.Wait(); close(done) }()
			t.Cleanup(func() {
				cancel()
				select {
				case <-done:
				case <-time.After(3 * time.Second):
					t.Error("native DNS rule client did not exit")
				}
				if t.Failed() {
					raw, _ := os.ReadFile(log.Name())
					t.Logf("native DNS rule log (exit %v):\n%s", exitErr, raw)
				}
			})
			address := fmt.Sprintf("127.0.0.1:%d", p.IR.Runtime.MixedPort)
			startup, startupCancel := context.WithTimeout(ctx, 5*time.Second)
			err = waitClientReady(startup, address, marker, done)
			startupCancel()
			if err != nil {
				t.Fatal(err)
			}
			scheme := "http"
			if adapter == "xray" {
				scheme = "socks5"
			}
			proxyURL, _ := url.Parse(scheme + "://" + address)
			client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}, Timeout: 3 * time.Second}
			defer client.Transport.(*http.Transport).CloseIdleConnections()
			response, err := client.Get("http://" + net.JoinHostPort(strings.TrimSuffix(resolvedClientDomain, "."), originURL.Port()) + "/")
			if err != nil {
				t.Fatalf("routed domain request: %v (static=%t private queries=%d default queries=%d)\nconfiguration:\n%s", err, scenario.staticAnswer, privateDNS.queries.Load(), defaultDNS.queries.Load(), feed)
			}
			bodyBytes, readErr := io.ReadAll(response.Body)
			response.Body.Close()
			if readErr != nil || response.StatusCode != 200 || string(bodyBytes) != "domain-rule-origin" {
				t.Fatalf("DNS rule did not reach the expected address: status=%d body=%q err=%v static=%t private queries=%d default queries=%d\nconfiguration:\n%s", response.StatusCode, bodyBytes, readErr, scenario.staticAnswer, privateDNS.queries.Load(), defaultDNS.queries.Load(), feed)
			}
			if scenario.staticAnswer {
				if privateDNS.queries.Load() != 0 || defaultDNS.queries.Load() != 0 {
					t.Fatalf("static answer unexpectedly queried an external resolver: private=%d default=%d", privateDNS.queries.Load(), defaultDNS.queries.Load())
				}
			} else if privateDNS.positive.Load() == 0 || defaultDNS.positive.Load() != 0 {
				t.Fatalf("DNS rule did not select the private resolver: private=%d default=%d", privateDNS.positive.Load(), defaultDNS.positive.Load())
			}
		})
	}
}

func publishedClientDNSFeed(t *testing.T, target render.Target, resolver, resolverPath, resolverName, verifyName string, dnsPort int) (string, int) {
	t.Helper()
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "dns-client-user")
	p := templateTestProfile("dns-client", target)
	p.IR.Endpoints = nil
	p.IR.DefaultAction = domain.ActionRef{Kind: "direct"}
	p.IR.Runtime.MixedPort = publishedFreePort(t)
	p.IR.Runtime.DNS = &domain.DNSIntent{Servers: []domain.DNSResolver{{ID: "owned-dns", Type: resolver, Address: "127.0.0.1", Port: dnsPort, Path: resolverPath, ServerName: resolverName, VerifyName: verifyName}}, Final: "owned-dns"}
	code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles", user.csrf, p)
	if code != 200 {
		t.Fatalf("save DNS profile: %d %s", code, raw)
	}
	code, out, raw := req(t, user.c, "POST", srv.URL+"/api/me/outputs", user.csrf, map[string]string{"id": "dns-output", "name": "DNS reference", "profileId": p.ID})
	if code != 201 {
		t.Fatalf("publish DNS profile: %d %s", code, raw)
	}
	code, _, feed := req(t, http.DefaultClient, "GET", srv.URL+out["feedPath"].(string), "", nil)
	if code != 200 {
		t.Fatalf("download DNS profile: %d", code)
	}
	return feed, p.IR.Runtime.MixedPort
}

// The fixture never forwards queries. Only one reserved name has an IPv4
// answer; unknown names return NXDOMAIN and AAAA queries return an empty answer.
type clientDNSFixture struct {
	conn                        *net.UDPConn
	positive, negative, queries atomic.Int64
	answer                      [4]byte
}

func newClientDNSFixture(t *testing.T) *clientDNSFixture {
	t.Helper()
	return newClientDNSFixtureAt(t, "127.0.0.1")
}

func newClientDNSFixtureAt(t *testing.T, host string) *clientDNSFixture {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(host)})
	if err != nil {
		t.Fatal(err)
	}
	f := &clientDNSFixture{conn: conn}
	done := make(chan struct{})
	t.Cleanup(func() { conn.Close(); <-done })
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			n, peer, e := conn.ReadFromUDP(buf)
			if e != nil {
				return
			}
			if reply := f.reply(buf[:n]); reply != nil {
				_, _ = conn.WriteToUDP(reply, peer)
			}
		}
	}()
	return f
}

func newClientDoHFixture(f *clientDNSFixture, path, serverName string) *httptest.Server {
	server := httptest.NewUnstartedServer(clientDoHHandler(f, path, serverName))
	server.EnableHTTP2 = true
	server.StartTLS()
	return server
}

func clientDoHHandler(f *clientDNSFixture, path, serverName string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != path || (serverName != "" && r.TLS.ServerName != serverName) {
			http.NotFound(w, r)
			return
		}
		var payload []byte
		var err error
		if r.Method == http.MethodGet {
			payload, err = base64.RawURLEncoding.DecodeString(r.URL.Query().Get("dns"))
		} else if r.Method == http.MethodPost {
			payload, err = io.ReadAll(io.LimitReader(r.Body, 4096))
		} else {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		reply := f.reply(payload)
		if err != nil || reply == nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(reply)
	})
}

func clientDNSTLSFixture(serverName string) (*tls.Config, []byte) {
	certificateServer := httptest.NewTLSServer(nil)
	cert := certificateServer.TLS.Certificates[0]
	certificateServer.Close()
	config := &tls.Config{Certificates: []tls.Certificate{cert}}
	if serverName != "" {
		config.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			if hello.ServerName != serverName {
				return nil, fmt.Errorf("unexpected TLS server name %q", hello.ServerName)
			}
			return nil, nil
		}
	}
	return config, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]})
}

func newClientStreamDNSFixture(t *testing.T, f *clientDNSFixture, config *tls.Config) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if config != nil {
		listener = tls.NewListener(listener, config)
	}
	done := make(chan struct{})
	t.Cleanup(func() { listener.Close(); <-done })
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				for {
					_ = conn.SetDeadline(time.Now().Add(time.Second))
					if !exchangeFramedClientDNS(conn, f) {
						return
					}
				}
			}()
		}
	}()
	return listener
}

func newClientDoQFixture(t *testing.T, f *clientDNSFixture, serverName string) (*quic.Listener, []byte) {
	t.Helper()
	config, cert := clientDNSTLSFixture(serverName)
	config.NextProtos = []string{"doq"}
	listener, err := quic.ListenAddr("127.0.0.1:0", config, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); listener.Close(); <-done })
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept(ctx)
			if err != nil {
				return
			}
			go func() {
				for {
					stream, err := conn.AcceptStream(ctx)
					if err != nil {
						return
					}
					serveClientDoQStream(stream, f)
				}
			}()
		}
	}()
	return listener, cert
}

func serveClientDoQStream(stream *quic.Stream, f *clientDNSFixture) {
	defer stream.Close()
	_ = stream.SetDeadline(time.Now().Add(time.Second))
	exchangeFramedClientDNS(stream, f)
}

func exchangeFramedClientDNS(stream io.ReadWriter, f *clientDNSFixture) bool {
	var header [2]byte
	if _, err := io.ReadFull(stream, header[:]); err != nil {
		return false
	}
	size := int(binary.BigEndian.Uint16(header[:]))
	if size == 0 || size > 4096 {
		return false
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(stream, payload); err != nil {
		return false
	}
	reply := f.reply(payload)
	if reply == nil {
		return false
	}
	binary.BigEndian.PutUint16(header[:], uint16(len(reply)))
	_, err := stream.Write(append(header[:], reply...))
	return err == nil
}

func (f *clientDNSFixture) reply(payload []byte) []byte {
	var query dnsmessage.Message
	if query.Unpack(payload) != nil || len(query.Questions) != 1 || query.Header.Response {
		return nil
	}
	f.queries.Add(1)
	question := query.Questions[0]
	name := strings.ToLower(question.Name.String())
	reply := dnsmessage.Message{Header: dnsmessage.Header{ID: query.ID, Response: true, RecursionDesired: query.RecursionDesired, RecursionAvailable: true}, Questions: query.Questions}
	if name == resolvedClientDomain {
		f.positive.Add(1)
		if question.Type == dnsmessage.TypeA && question.Class == dnsmessage.ClassINET {
			answer := f.answer
			if answer == [4]byte{} {
				answer = [4]byte{127, 0, 0, 1}
			}
			reply.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: question.Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}, Body: &dnsmessage.AResource{A: answer}}}
		}
	} else {
		reply.Header.RCode = dnsmessage.RCodeNameError
		if name == missingClientDomain {
			f.negative.Add(1)
		}
	}
	packet, err := reply.Pack()
	if err != nil {
		return nil
	}
	return packet
}

func TestClientDNSFixtureAndPublishedResolver(t *testing.T) {
	dns := newClientDNSFixture(t)
	for _, name := range []string{resolvedClientDomain, missingClientDomain} {
		qname, err := dnsmessage.NewName(name)
		if err != nil {
			t.Fatal(err)
		}
		query := dnsmessage.Message{Header: dnsmessage.Header{ID: 71, RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: qname, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
		packet, err := query.Pack()
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.DialUDP("udp", nil, dns.conn.LocalAddr().(*net.UDPAddr))
		if err != nil {
			t.Fatal(err)
		}
		conn.SetDeadline(time.Now().Add(time.Second))
		if _, err = conn.Write(packet); err != nil {
			conn.Close()
			t.Fatal(err)
		}
		buf := make([]byte, 4096)
		n, err := conn.Read(buf)
		conn.Close()
		if err != nil {
			t.Fatal(err)
		}
		var reply dnsmessage.Message
		if err = reply.Unpack(buf[:n]); err != nil {
			t.Fatal(err)
		}
		if reply.ID != 71 || !reply.Response {
			t.Fatal("fixture response identity mismatch")
		}
		if name == resolvedClientDomain {
			if len(reply.Answers) != 1 || reply.Answers[0].Body.(*dnsmessage.AResource).A != [4]byte{127, 0, 0, 1} {
				t.Fatal("fixture positive mismatch")
			}
		} else if reply.RCode != dnsmessage.RCodeNameError || len(reply.Answers) != 0 {
			t.Fatal("fixture negative mismatch")
		}
	}
	if dns.positive.Load() != 1 || dns.negative.Load() != 1 {
		t.Fatal("fixture query counters mismatch")
	}
	for _, target := range []render.Target{{AdapterID: "mihomo", Version: render.MihomoVersion}, {AdapterID: "sing-box", Version: render.SingBoxVersion}} {
		t.Run(target.AdapterID, func(t *testing.T) {
			feed, _ := publishedClientDNSFeed(t, target, "udp", "", "", "", dns.conn.LocalAddr().(*net.UDPAddr).Port)
			var config map[string]any
			if err := json.Unmarshal([]byte(feed), &config); err != nil {
				t.Fatal(err)
			}
			dnsConfig := config["dns"].(map[string]any)
			port := dns.conn.LocalAddr().(*net.UDPAddr).Port
			if target.AdapterID == "mihomo" {
				names := dnsConfig["nameserver"].([]any)
				if len(names) != 1 || names[0] != fmt.Sprintf("udp://127.0.0.1:%d", port) || dnsConfig["enable"] != true {
					t.Fatal("published Mihomo DNS endpoint differs from configured intent")
				}
			} else {
				servers := dnsConfig["servers"].([]any)
				if len(servers) != 1 {
					t.Fatal("unexpected published resolver count")
				}
				server := servers[0].(map[string]any)
				if server["type"] != "udp" || server["server"] != "127.0.0.1" || server["server_port"] != float64(port) || server["tag"] != "owned-dns" || dnsConfig["final"] != "owned-dns" || config["route"].(map[string]any)["default_domain_resolver"] != "owned-dns" {
					t.Fatal("published sing-box DNS endpoint or selection differs from configured intent")
				}
			}
		})
	}
}
