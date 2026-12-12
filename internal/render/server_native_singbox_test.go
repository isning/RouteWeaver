package render_test

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/render"
)

func findNativeSingBox1144(t *testing.T) string {
	t.Helper()
	return nativeManagedServerTargets()[1].binary(t)
}

func runNativeSingBoxCheck(t *testing.T, binary string, artifacts []domain.Artifact) {
	t.Helper()
	dir := t.TempDir()
	var configFile string
	for _, a := range artifacts {
		path := filepath.Join(dir, a.Path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(a.Content), 0600); err != nil {
			t.Fatal(err)
		}
		if filepath.Base(a.Path) == "config.json" || filepath.Base(a.Path) == "sing-box.json" || (configFile == "" && strings.HasSuffix(a.Path, ".json") && filepath.Base(a.Path) != "entry-policy.json") {
			configFile = path
		}
	}
	if configFile == "" {
		t.Fatalf("no sing-box JSON config artifact found in %#v", artifacts)
	}
	policyFile := filepath.Join(filepath.Dir(configFile), "entry-policy.json")
	var cmd *exec.Cmd
	if _, err := os.Stat(policyFile); err == nil {
		cmd = exec.Command(binary, "check", "--config", configFile, "--policy", policyFile)
	} else {
		cmd = exec.Command(binary, "check", "-c", configFile)
	}
	cmd.Dir = filepath.Dir(configFile)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("native sing-box check failed: %v\noutput: %s\nconfig:\n%s", err, output, artifacts[0].Content)
	}
}

func managedSingBoxProgram(protocol string) domain.ServerProgram {
	p := principalProgram(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	p.Listener.Authentication = "principals"
	p.Listener.Connection.Protocol = protocol
	switch protocol {
	case "vless", "vmess":
		// already has UUID credentials
	case "snell":
		p.Listener.Connection.Snell = &domain.SnellOptions{Version: 4}
		p.Listener.Connection.Password = "test-snell-1234"
		for i := range p.Principals {
			p.Principals[i].Credential = domain.PrincipalCredential{Password: "synthetic-pass-" + p.Principals[i].SubjectID}
		}
	case "hysteria":
		p.Listener.Connection.Hysteria = &domain.HysteriaOptions{UpMbps: 100, DownMbps: 100}
		for i := range p.Principals {
			p.Principals[i].Credential = domain.PrincipalCredential{Password: "synthetic-pass-" + p.Principals[i].SubjectID}
		}
	case "trojan", "anytls", "hysteria2":
		for i := range p.Principals {
			p.Principals[i].Credential = domain.PrincipalCredential{Password: "synthetic-pass-" + p.Principals[i].SubjectID}
		}
	case "tuic":
		for i := range p.Principals {
			p.Principals[i].Credential.Password = "synthetic-tuic-" + p.Principals[i].SubjectID
		}
	case "socks", "http", "mixed":
		for i := range p.Principals {
			p.Principals[i].Credential = domain.PrincipalCredential{
				Username: p.Principals[i].SubjectID,
				Password: "synthetic-pass-" + p.Principals[i].SubjectID,
			}
		}
	case "shadowsocks":
		p.Listener.Connection.Method = "2022-blake3-aes-128-gcm"
		p.Listener.Connection.Password = base64.StdEncoding.EncodeToString(make([]byte, 16))
		for i := range p.Principals {
			key := make([]byte, 16)
			key[0] = byte(i + 1)
			p.Principals[i].Credential = domain.PrincipalCredential{Password: base64.StdEncoding.EncodeToString(key)}
		}
	}
	return p
}

func TestManagedSingBoxCapabilityAndProtocolMatrix(t *testing.T) {
	cap := (render.ManagedSingBoxServer{}).ServerCapability()
	if !cap.ManagedAccess {
		t.Fatalf("expected ManagedSingBox capability flags enabled, got %#v", cap)
	}
	if cap.AdapterID != render.ServerAdapterManagedSingBox || !slices.Contains(cap.Versions, render.ManagedSingBoxVersion) {
		t.Fatalf("unexpected ManagedSingBox identity: %#v", cap)
	}

	wantProtocols := []string{
		"vless", "vmess", "trojan", "shadowsocks",
		"hysteria", "hysteria2", "anytls", "tuic",
		"socks", "http", "mixed", "snell",
	}
	for _, proto := range wantProtocols {
		if !slices.Contains(cap.Protocols, proto) || !slices.Contains(cap.MultiPrincipalProtocols, proto) {
			t.Fatalf("ManagedSingBoxServer must support multi-principal protocol %s: %#v", proto, cap)
		}
	}
	for _, excluded := range []string{"naive", "openvpn", "tun", "port-forward", "redirect", "tproxy", "cloudflared"} {
		if slices.Contains(cap.Protocols, excluded) {
			t.Fatalf("ManagedSingBoxServer must exclude non-physical-peer protocol %s", excluded)
		}
	}

	cert, key := serverCertificate(t, "localhost")
	for _, proto := range wantProtocols {
		t.Run("protocol/"+proto, func(t *testing.T) {
			p := managedSingBoxProgram(proto)
			if proto != "vmess" && proto != "shadowsocks" && proto != "socks" && proto != "http" && proto != "mixed" && proto != "snell" {
				p.Listener.Connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "localhost"}
				p.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: cert, PrivateKeyPEM: key}
			}
			artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
				SchemaVersion:    "1.0",
				ID:               "managed-" + proto,
				TopologyRevision: "r1",
				Programs:         []domain.ServerProgram{p},
			})
			if err != nil {
				t.Fatalf("render %s failed: %v", proto, err)
			}
			var foundEntryPolicy bool
			for _, a := range artifacts {
				if filepath.Base(a.Path) == "entry-policy.json" {
					foundEntryPolicy = true
					var desc entrypolicy.Descriptor
					if err := json.Unmarshal([]byte(a.Content), &desc); err != nil {
						t.Fatalf("invalid entry-policy.json: %v", err)
					}
					if desc.AdapterID != render.ServerAdapterManagedSingBox || desc.RuntimeVersion != render.ManagedSingBoxVersion || desc.CoreVersion != render.ManagedSingBoxCoreVersion {
						t.Fatalf("unexpected entry-policy metadata: %#v", desc)
					}
					if len(desc.Bindings) != 2 {
						t.Fatalf("expected 2 bindings, got %d", len(desc.Bindings))
					}
				}
			}
			if !foundEntryPolicy {
				t.Fatalf("expected entry-policy.json artifact for %s", proto)
			}
		})
	}
}

func TestManagedSingBoxSpecialListenersAndEgress(t *testing.T) {
	cert, key := serverCertificate(t, "localhost")

	t.Run("vless-vision-allowed", func(t *testing.T) {
		p := managedSingBoxProgram("vless")
		p.Principals[0].Credential.Flow = "xtls-rprx-vision"
		p.Principals[1].Credential.Flow = "xtls-rprx-vision"
		p.Listener.Connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "localhost"}
		p.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: cert, PrivateKeyPEM: key}
		artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
			SchemaVersion:    "1.0",
			ID:               "vless-vision",
			TopologyRevision: "r1",
			Programs:         []domain.ServerProgram{p},
		})
		if err != nil {
			t.Fatalf("VLESS Vision should be allowed on managed sing-box: %v", err)
		}
		if !strings.Contains(artifacts[0].Content, `"xtls-rprx-vision"`) {
			t.Fatalf("missing xtls-rprx-vision flow: %s", artifacts[0].Content)
		}
	})

	t.Run("vless-reality-and-ech-and-shadowtls", func(t *testing.T) {
		priv, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		privB64 := base64.RawURLEncoding.EncodeToString(priv.Bytes())
		pubB64 := base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes())

		pReality := managedSingBoxProgram("vless")
		pReality.Principals[0].Credential.Flow = "xtls-rprx-vision"
		pReality.Principals[1].Credential.Flow = "xtls-rprx-vision"
		pReality.Listener.Connection.TLS = &domain.TLSOptions{
			Enabled:     true,
			ServerName:  "www.example.com",
			Fingerprint: "chrome",
			Reality:     &domain.RealityOptions{PublicKey: pubB64, ShortID: "01ab"},
		}
		pReality.TLS = &domain.ServerTLSOptions{
			Reality: &domain.ServerRealityOptions{
				PrivateKey:      privB64,
				HandshakeServer: "www.example.com",
				HandshakePort:   443,
				ServerNames:     []string{"www.example.com"},
				ShortIDs:        []string{"01ab"},
			},
		}
		if _, err := (render.ManagedSingBoxServer{}).RenderServer(pReality); err != nil {
			t.Fatalf("VLESS Reality failed on managed sing-box: %v", err)
		}

		echKey, _, err := render.GenerateListenerECHPair("public.example")
		if err != nil {
			t.Fatal(err)
		}
		pECH := managedSingBoxProgram("trojan")
		pECH.Listener.Connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "localhost"}
		pECH.Listener.TLSECHKeyPEM = echKey
		pECH.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: cert, PrivateKeyPEM: key}
		if _, err := (render.ManagedSingBoxServer{}).RenderServer(pECH); err != nil {
			t.Fatalf("ECH listener failed on managed sing-box: %v", err)
		}

		pShadowTLS := managedSingBoxProgram("shadowsocks")
		pShadowTLS.Listener.ShadowTLS = &domain.ShadowTLSListener{
			Version:       3,
			Password:      "synthetic-stls-password",
			HandshakeHost: "www.example.com",
			HandshakePort: 443,
		}
		if artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
			SchemaVersion:    "1.0",
			ID:               "shadowtls-ss",
			TopologyRevision: "r1",
			Programs:         []domain.ServerProgram{pShadowTLS},
		}); err != nil {
			t.Fatalf("ShadowTLS wrapper failed on managed sing-box: %v", err)
		} else if !strings.Contains(artifacts[0].Content, `"shadowtls"`) {
			t.Fatalf("expected shadowtls inbound in %s", artifacts[0].Content)
		}
	})

	t.Run("all-singbox-egress-connectors", func(t *testing.T) {
		wgPriv := base64.StdEncoding.EncodeToString(make([]byte, 32))
		wgPub := base64.StdEncoding.EncodeToString(make([]byte, 32))
		edPub, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		sshPub, err := ssh.NewPublicKey(edPub)
		if err != nil {
			t.Fatal(err)
		}
		sshHostKey := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
		p := managedSingBoxProgram("socks")
		p.Connectors = []domain.ServerConnector{
			{ID: "c-vless", Connection: domain.Connection{Protocol: "vless", Host: "198.51.100.1", Port: 443, UUID: "00000000-0000-4000-8000-000000000010"}},
			{ID: "c-vmess", Connection: domain.Connection{Protocol: "vmess", Host: "198.51.100.2", Port: 443, UUID: "00000000-0000-4000-8000-000000000011"}},
			{ID: "c-trojan", Connection: domain.Connection{Protocol: "trojan", Host: "198.51.100.3", Port: 443, Password: "synthetic-trojan-password", TLS: &domain.TLSOptions{Enabled: true, ServerName: "trojan.example"}}},
			{ID: "c-ss", Connection: domain.Connection{Protocol: "shadowsocks", Host: "198.51.100.4", Port: 8388, Method: "aes-128-gcm", Password: "synthetic-ss-password"}},
			{ID: "c-hy2", Connection: domain.Connection{Protocol: "hysteria2", Host: "198.51.100.5", Port: 443, Password: "synthetic-hy2-password", TLS: &domain.TLSOptions{Enabled: true, ServerName: "hy2.example"}}},
			{ID: "c-tuic", Connection: domain.Connection{Protocol: "tuic", Host: "198.51.100.6", Port: 443, UUID: "00000000-0000-4000-8000-000000000012", Password: "synthetic-tuic-password", TLS: &domain.TLSOptions{Enabled: true, ServerName: "tuic.example"}}},
			{ID: "c-anytls", Connection: domain.Connection{Protocol: "anytls", Host: "198.51.100.7", Port: 443, Password: "synthetic-anytls-password", TLS: &domain.TLSOptions{Enabled: true, ServerName: "anytls.example"}}},
			{ID: "c-ssh", Connection: domain.Connection{Protocol: "ssh", Host: "198.51.100.8", Port: 22, Username: "jump", Password: "synthetic-ssh-password", SSHHostKey: sshHostKey}},
			{ID: "c-wg", WireGuard: &domain.WireGuardOptions{Addresses: []string{"10.0.0.2/32"}, PrivateKey: wgPriv, Peers: []domain.WireGuardPeer{{PublicKey: wgPub, Endpoint: "198.51.100.9:51820", AllowedIPs: []string{"0.0.0.0/0"}}}}},
			{ID: "c-ts", Connection: domain.Connection{Protocol: "tailscale"}, Tailscale: &domain.TailscaleEndpointOptions{AuthKey: "tskey-auth-fixture-never-valid", Hostname: "rw-egress"}},
			{ID: "c-oc", Connection: domain.Connection{Protocol: "openconnect", Host: "vpn.example", Port: 443}, OpenConnect: &domain.OpenConnectOptions{Server: "https://vpn.example/remote", Username: "u", Password: "synthetic-oc-password"}},
		}
		p.Principals[0].Action = domain.ActionRef{Kind: "forward", Ref: "c-wg"}
		p.Principals[1].Action = domain.ActionRef{Kind: "forward", Ref: "c-ts"}
		if _, err := (render.ManagedSingBoxServer{}).RenderServer(p); err != nil {
			t.Fatalf("failed rendering egress connectors on managed-sing-box: %v", err)
		}
	})

	t.Run("multi-listener", func(t *testing.T) {
		p1 := managedSingBoxProgram("vless")
		p1.Listener.ID = "entry-a"
		p1.Listener.Connection.Port = 18443
		p2 := managedSingBoxProgram("trojan")
		p2.Listener.ID = "entry-b"
		p2.Listener.Connection.Port = 18444
		p2.Listener.Connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "localhost"}
		p2.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: cert, PrivateKeyPEM: key}
		p2.Principals[0].SubjectID = "sub_carol_opaque"
		p2.Principals[0].AccountID = "carol"
		p2.Principals[0].Credential.Password = "synthetic-pass-sub_carol_opaque"
		p2.Principals[1].SubjectID = "sub_dave_opaque"
		p2.Principals[1].AccountID = "dave"
		p2.Principals[1].Credential.Password = "synthetic-pass-sub_dave_opaque"
		artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
			SchemaVersion:    "1.0",
			ID:               "multi",
			TopologyRevision: "r1",
			Programs:         []domain.ServerProgram{p1, p2},
		})
		if err != nil {
			t.Fatalf("multi-listener managed-sing-box render failed: %v", err)
		}
		var hasConfig, hasPolicy bool
		for _, a := range artifacts {
			if filepath.Base(a.Path) == "config.json" {
				hasConfig = true
			}
			if filepath.Base(a.Path) == "entry-policy.json" {
				hasPolicy = true
			}
		}
		if !hasConfig || !hasPolicy {
			t.Fatalf("expected config.json and entry-policy.json in multi-listener artifacts, got %#v", artifacts)
		}
	})
}

func TestManagedSingBoxRejectsUnsafeTransportsAndDirectOverride(t *testing.T) {
	t.Run("http-transport-rejected", func(t *testing.T) {
		p := managedSingBoxProgram("vless")
		p.Listener.Connection.Transport = &domain.TransportOptions{Type: "http", Path: "/x"}
		if _, err := (render.ManagedSingBoxServer{}).RenderServer(p); err == nil || !strings.Contains(err.Error(), "MANAGED_") {
			t.Fatalf("expected HTTP ingress transport rejection on managed-sing-box, got %v", err)
		}
	})
	t.Run("grpc-transport-rejected", func(t *testing.T) {
		p := managedSingBoxProgram("vless")
		p.Listener.Connection.Transport = &domain.TransportOptions{Type: "grpc", ServiceName: "svc"}
		if _, err := (render.ManagedSingBoxServer{}).RenderServer(p); err == nil || !strings.Contains(err.Error(), "MANAGED_") {
			t.Fatalf("expected gRPC ingress transport rejection on managed-sing-box, got %v", err)
		}
	})
	t.Run("ws-multiplex-rejected", func(t *testing.T) {
		p := managedSingBoxProgram("vless")
		p.Listener.Connection.Transport = &domain.TransportOptions{Type: "ws", Path: "/ws"}
		p.Listener.Multiplex = &domain.ListenerMultiplexOptions{Padding: true}
		if _, err := (render.ManagedSingBoxServer{}).RenderServer(p); err == nil || !strings.Contains(err.Error(), "MANAGED_") {
			t.Fatalf("expected ws+multiplex rejection on managed-sing-box, got %v", err)
		}
	})
	t.Run("naive-and-openvpn-rejected", func(t *testing.T) {
		for _, proto := range []string{"naive", "openvpn", "tun", "port-forward"} {
			p := managedSingBoxProgram("vless")
			p.Listener.Connection.Protocol = proto
			if _, err := (render.ManagedSingBoxServer{}).RenderServer(p); err == nil {
				t.Fatalf("expected protocol %s rejection on managed-sing-box", proto)
			}
		}
	})
}

func TestServerSingBoxNativeOverrideValidationAndMerge(t *testing.T) {
	t.Run("valid-extensions-managed-and-stock", func(t *testing.T) {
		managedInstance := domain.CoreInstance{
			ID:        "core-m",
			HostID:    "host-1",
			AdapterID: render.ServerAdapterManagedSingBox,
			Version:   render.ManagedSingBoxVersion,
			NativeOverride: &domain.NativeServerOverride{
				SchemaVersion: "1",
				RuleMode:      "prepend",
				Content: `{
					"endpoints": [
						{
							"type": "wireguard",
							"tag": "wg-backbone",
							"address": ["10.9.0.2/32"],
							"private_key": "` + base64.StdEncoding.EncodeToString(make([]byte, 32)) + `",
							"peers": [{"address": "198.51.100.50", "port": 51820, "public_key": "` + base64.StdEncoding.EncodeToString(make([]byte, 32)) + `", "allowed_ips": ["10.9.0.0/24"]}]
						}
					],
					"outbounds": [{"type": "socks", "tag": "corp-socks", "server": "127.0.0.1", "server_port": 1081}],
					"dns": {
						"servers": [{"type": "udp", "tag": "corp-dns", "server": "1.1.1.1"}],
						"rules": [{"domain_suffix": ["corp.internal"], "server": "corp-dns"}]
					},
					"route": {
						"rules": [{"domain_suffix": ["corp.internal"], "outbound": "corp-socks"}]
					}
				}`,
			},
		}
		if err := render.ValidateCoreSettings(managedInstance); err != nil {
			t.Fatalf("expected valid managed-sing-box native override, got %v", err)
		}

		// Render single and multi-listener deployment with this NativeOverride
		p1 := managedSingBoxProgram("vless")
		p1.Instance = managedInstance
		p1.Listener.ID = "entry-a"
		p1.Listener.InstanceID = managedInstance.ID
		p1.Listener.Connection.Port = 19001
		p2 := managedSingBoxProgram("socks")
		p2.Instance = managedInstance
		p2.Listener.ID = "entry-b"
		p2.Listener.InstanceID = managedInstance.ID
		p2.Listener.Connection.Port = 19002
		p2.Principals[0].SubjectID = "sub_carol_opaque"
		p2.Principals[0].AccountID = "carol"
		p2.Principals[0].Credential = domain.PrincipalCredential{Username: "sub_carol_opaque", Password: "synthetic-pass-sub_carol_opaque"}
		p2.Principals[1].SubjectID = "sub_dave_opaque"
		p2.Principals[1].AccountID = "dave"
		p2.Principals[1].Credential = domain.PrincipalCredential{Username: "sub_dave_opaque", Password: "synthetic-pass-sub_dave_opaque"}

		for _, programs := range [][]domain.ServerProgram{{p1}, {p1, p2}} {
			artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
				SchemaVersion:    "1.0",
				ID:               "native-merge",
				TopologyRevision: "r1",
				Programs:         programs,
			})
			if err != nil {
				t.Fatalf("render %d program(s) with NativeOverride failed: %v", len(programs), err)
			}
			var doc map[string]any
			if err := json.Unmarshal([]byte(artifacts[0].Content), &doc); err != nil {
				t.Fatal(err)
			}
			endpoints, _ := doc["endpoints"].([]any)
			if len(endpoints) != 1 {
				t.Fatalf("expected merged wireguard endpoint, got %#v", doc["endpoints"])
			}
			// Native check with real managed sing-box binary if available
			if bin := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN"); bin != "" {
				runNativeSingBoxCheck(t, bin, artifacts)
			}
		}
	})

	t.Run("replace-route-ordering", func(t *testing.T) {
		p := managedSingBoxProgram("vless")
		p.Instance.NativeOverride = &domain.NativeServerOverride{
			SchemaVersion: "1",
			RuleMode:      "replace",
			Content: `{
				"outbounds": [{"type": "socks", "tag": "custom-fallback", "server": "127.0.0.1", "server_port": 1082}],
				"route": {"final": "custom-fallback"}
			}`,
		}
		artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
			SchemaVersion:    "1.0",
			ID:               "replace-fallback",
			TopologyRevision: "r1",
			Programs:         []domain.ServerProgram{p},
		})
		if err != nil {
			t.Fatalf("replace failed: %v", err)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(artifacts[0].Content), &doc); err != nil {
			t.Fatal(err)
		}
		route := doc["route"].(map[string]any)
		if route["final"] != "custom-fallback" {
			t.Fatalf("expected route.final=custom-fallback, got %v", route["final"])
		}
	})

	t.Run("validation-rejections-and-secret-safety", func(t *testing.T) {
		const secretToken = "TOP_SECRET_PRIVATE_VALUE_DO_NOT_LEAK"
		cases := []struct {
			name     string
			override *domain.NativeServerOverride
			wantCode string
		}{
			{
				name:     "redacted-without-content",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Redacted: true},
				wantCode: "SERVER_NATIVE_REDACTED",
			},
			{
				name:     "unknown-schema-version",
				override: &domain.NativeServerOverride{SchemaVersion: "99", Content: `{}`},
				wantCode: "SERVER_NATIVE_ENVELOPE",
			},
			{
				name:     "bad-rule-mode",
				override: &domain.NativeServerOverride{SchemaVersion: "1", RuleMode: "drop-all", Content: `{}`},
				wantCode: "SERVER_NATIVE_RULE_MODE",
			},
			{
				name:     "unknown-top-level-section",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"mystery": 1}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "inbounds-blocked-on-managed-singbox",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"inbounds": [{"type": "socks", "tag": "bypass"}]}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "v2ray-api-blocked-on-managed-singbox",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"experimental": {"v2ray_api": {"listen": "127.0.0.1:8080"}}}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "override-destination-blocked",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"route": {"rules": [{"override_destination": true, "secret": "` + secretToken + `"}]}}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "override-address-blocked",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"route": {"rules": [{"override_address": "1.2.3.4", "password": "` + secretToken + `"}]}}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "mptcp-blocked",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"type": "direct", "tag": "d1", "tcp_multi_path": true, "password": "` + secretToken + `"}]}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "managed-tag-collision",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"type": "direct", "tag": "rw-direct"}]}`},
				wantCode: "SERVER_NATIVE_IDENTITY_CONFLICT",
			},
			{
				name:     "outbound-reference-cycle",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"type": "selector", "tag": "s1", "outbounds": ["s2"]}, {"type": "selector", "tag": "s2", "outbounds": ["s1"]}]}`},
				wantCode: "SERVER_NATIVE_GROUP_CYCLE",
			},
			{
				name:     "schema-violation",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"type": "unknown-core-type", "tag": "bad"}]}`},
				wantCode: "SERVER_NATIVE_",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := render.ValidateCoreSettings(domain.CoreInstance{
					ID:             "core-m",
					HostID:         "host-1",
					AdapterID:      render.ServerAdapterManagedSingBox,
					Version:        render.ManagedSingBoxVersion,
					NativeOverride: tc.override,
				})
				if err == nil || !strings.Contains(err.Error(), tc.wantCode) {
					t.Fatalf("want error containing %s, got %v", tc.wantCode, err)
				}
				if strings.Contains(err.Error(), secretToken) {
					t.Fatalf("validation error leaked secret token: %v", err)
				}
			})
		}

		t.Run("dangling-outbound-reference-on-render", func(t *testing.T) {
			p := managedSingBoxProgram("vless")
			p.Instance.NativeOverride = &domain.NativeServerOverride{
				SchemaVersion: "1",
				Content:       `{"route": {"rules": [{"outbound": "non-existent-tag"}]}}`,
			}
			_, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
				SchemaVersion:    "1.0",
				ID:               "dangling-ref",
				TopologyRevision: "r1",
				Programs:         []domain.ServerProgram{p},
			})
			if err == nil || !strings.Contains(err.Error(), "SERVER_NATIVE_REFERENCE") {
				t.Fatalf("want SERVER_NATIVE_REFERENCE on render, got %v", err)
			}
		})
	})
}

func TestClientSingBoxV2CompleteNativeExtensions(t *testing.T) {
	t.Run("valid-v2-full-sections", func(t *testing.T) {
		p := clientProfile()
		p.NativeOverride = &domain.NativeClientOverride{
			Namespace:     "routeweaver/native-client",
			Target:        domain.NativeClientTarget{AdapterID: "sing-box", Version: render.SingBoxVersion},
			Format:        "json",
			SchemaVersion: "2",
			RuleMode:      "prepend",
			Content: `{
				"endpoints": [{
					"type": "wireguard",
					"tag": "home-wg",
					"address": ["10.7.0.2/32"],
					"private_key": "` + base64.StdEncoding.EncodeToString(make([]byte, 32)) + `",
					"peers": [{"address": "198.51.100.20", "port": 51820, "public_key": "` + base64.StdEncoding.EncodeToString(make([]byte, 32)) + `", "allowed_ips": ["10.7.0.0/24"]}]
				}],
				"outbounds": [{"type": "socks", "tag": "sidecar-socks", "server": "127.0.0.1", "server_port": 1088}],
				"inbounds": [{"type": "mixed", "tag": "extra-in", "listen": "127.0.0.1", "listen_port": 27890}],
				"dns": {
					"servers": [{"type": "udp", "tag": "corp-dns", "server": "1.1.1.1"}],
					"rules": [{"domain_suffix": ["corp.example"], "server": "corp-dns"}]
				},
				"route": {
					"rules": [{"inbound": ["extra-in"], "outbound": "sidecar-socks"}]
				}
			}`,
		}
		res, err := render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
		if err != nil {
			t.Fatalf("v2 sing-box native extension failed: %v", err)
		}
		out := res.Artifacts[0].Content
		for _, want := range []string{`"home-wg"`, `"sidecar-socks"`, `"extra-in"`, `"corp-dns"`} {
			if !strings.Contains(out, want) {
				t.Fatalf("missing %s in v2 client config: %s", want, out)
			}
		}
		if bin := findNativeSingBox1144(t); bin != "" {
			runNativeSingBoxCheck(t, bin, res.Artifacts)
		}
	})

	t.Run("v2-rejects-errors", func(t *testing.T) {
		p := clientProfile()
		p.NativeOverride = &domain.NativeClientOverride{
			Namespace:     "routeweaver/native-client",
			Target:        domain.NativeClientTarget{AdapterID: "mihomo", Version: render.MihomoVersion},
			Format:        "yaml",
			SchemaVersion: "2",
			RuleMode:      "prepend",
			Content:       "{}",
		}
		if _, err := render.DefaultClients().Render(p, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig); err == nil {
			t.Fatal("mihomo must reject schemaVersion 2")
		}

		p2 := clientProfile()
		p2.NativeOverride = &domain.NativeClientOverride{
			Namespace:     "routeweaver/native-client",
			Target:        domain.NativeClientTarget{AdapterID: "sing-box", Version: render.SingBoxVersion},
			Format:        "json",
			SchemaVersion: "2",
			RuleMode:      "prepend",
			Content:       `{"inbounds": [{"type": "mixed", "tag": "rw-mixed", "listen": "127.0.0.1", "listen_port": 17891}]}`,
		}
		if _, err := render.DefaultClients().Render(p2, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig); err == nil {
			t.Fatal("v2 should reject colliding inbound tag")
		}

		p3 := clientProfile()
		p3.NativeOverride = &domain.NativeClientOverride{
			Namespace:     "routeweaver/native-client",
			Target:        domain.NativeClientTarget{AdapterID: "sing-box", Version: render.SingBoxVersion},
			Format:        "json",
			SchemaVersion: "2",
			RuleMode:      "prepend",
			Content:       `{"outbounds": [{"type": "socks", "tag": "bad-detour", "server": "127.0.0.1", "server_port": 1088, "detour": "missing-tag"}]}`,
		}
		if _, err := render.DefaultClients().Render(p3, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig); err == nil {
			t.Fatal("v2 should reject dangling detour reference")
		}
	})
}

func TestNativeSingBoxBinaryCheckManagedAndStockConfigs(t *testing.T) {
	bin := findNativeSingBox1144(t)
	cert, key := serverCertificate(t, "localhost")

	for _, proto := range []string{"vless", "vmess", "trojan", "shadowsocks", "hysteria", "hysteria2", "anytls", "tuic", "socks", "http", "mixed", "snell"} {
		t.Run("managed-sing-box/"+proto, func(t *testing.T) {
			p := managedSingBoxProgram(proto)
			if proto != "vmess" && proto != "shadowsocks" && proto != "socks" && proto != "http" && proto != "mixed" && proto != "snell" {
				p.Listener.Connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "localhost"}
				p.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: cert, PrivateKeyPEM: key}
			}
			artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
				SchemaVersion:    "1.0",
				ID:               "managed-" + proto,
				TopologyRevision: "r1",
				Programs:         []domain.ServerProgram{p},
			})
			if err != nil {
				t.Fatal(err)
			}
			runNativeSingBoxCheck(t, bin, artifacts)
		})
	}
}

func TestServerSingBoxNativeRejectsInsecureTLSAndOrdersMandatoryRulesFirst(t *testing.T) {
	instance := domain.CoreInstance{
		ID:        "core-sb-tls",
		HostID:    "host-1",
		AdapterID: render.ServerAdapterManagedSingBox,
		Version:   render.ManagedSingBoxVersion,
		NativeOverride: &domain.NativeServerOverride{
			SchemaVersion: "1",
			RuleMode:      "prepend",
			Content:       `{"outbounds": [{"type": "trojan", "tag": "bad-tls", "server": "198.51.100.1", "server_port": 443, "password": "pw", "tls": {"enabled": true, "insecure": true}}]}`,
		},
	}
	if err := render.ValidateCoreSettings(instance); err == nil || !strings.Contains(err.Error(), "SERVER_NATIVE_PROTECTED_FIELD") {
		t.Fatalf("expected SERVER_NATIVE_PROTECTED_FIELD for tls.insecure: true, got %v", err)
	}

	for _, mode := range []string{"prepend", "append", "replace"} {
		t.Run("mandatory-before-user-"+mode, func(t *testing.T) {
			p := managedSingBoxProgram("socks")
			p.Instance.NativeOverride = &domain.NativeServerOverride{
				SchemaVersion: "1",
				RuleMode:      mode,
				Content: `{
					"outbounds": [{"type": "socks", "tag": "custom-out", "server": "198.51.100.11", "server_port": 1080}],
					"route": {"rules": [{"domain": ["custom.example"], "action": "route", "outbound": "custom-out"}]}
				}`,
			}
			artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
				SchemaVersion:    "1.0",
				ID:               "sb-mandatory-order",
				TopologyRevision: "r1",
				Programs:         []domain.ServerProgram{p},
			})
			if err != nil {
				t.Fatalf("render failed: %v", err)
			}
			var doc map[string]any
			if err := json.Unmarshal([]byte(artifacts[0].Content), &doc); err != nil {
				t.Fatal(err)
			}
			rules := doc["route"].(map[string]any)["rules"].([]any)
			lastGuard, firstCatchAll, lastCatchAll, firstUser := -1, -1, -1, -1
			for i, raw := range rules {
				r := raw.(map[string]any)
				if r["auth_user"] != nil {
					if r["action"] == "reject" {
						lastGuard = i
					} else {
						if firstCatchAll == -1 {
							firstCatchAll = i
						}
						lastCatchAll = i
					}
				}
				if r["outbound"] == "custom-out" && firstUser == -1 {
					firstUser = i
				}
			}
			if lastGuard == -1 || firstCatchAll == -1 || firstUser == -1 || lastGuard >= firstUser {
				t.Fatalf("mode %s: expected mandatory auth_user guard rules before custom user rules (lastGuard=%d, firstUser=%d): %#v", mode, lastGuard, firstUser, rules)
			}
			if mode == "prepend" {
				if firstUser >= firstCatchAll {
					t.Fatalf("mode prepend: expected custom user rules before catch-all principal rules (firstUser=%d, firstCatchAll=%d): %#v", firstUser, firstCatchAll, rules)
				}
			} else if lastCatchAll >= firstUser {
				t.Fatalf("mode %s: expected catch-all principal rules before custom user rules (lastCatchAll=%d, firstUser=%d): %#v", mode, lastCatchAll, firstUser, rules)
			}
		})
	}
}

func TestServerSingBoxNativeLogicalAuthUserRejectAndMultiSniffOrder(t *testing.T) {
	hasNestedAuthUser := func(raw any) bool {
		var walk func(any) bool
		walk = func(v any) bool {
			m, ok := v.(map[string]any)
			if !ok {
				return false
			}
			if m["auth_user"] != nil {
				return true
			}
			if nested, ok := m["rules"].([]any); ok {
				for _, child := range nested {
					if walk(child) {
						return true
					}
				}
			}
			return false
		}
		return walk(raw)
	}

	for _, mode := range []string{"prepend", "append", "replace"} {
		t.Run(mode, func(t *testing.T) {
			p1 := managedSingBoxProgram("socks")
			p1.Instance.ID = "core-sb-logical"
			p1.Listener.ID = "entry-a"
			p1.Listener.InstanceID = p1.Instance.ID
			p1.Listener.Connection.Port = 19401
			p1.Listener.Sniff = true
			p1.Rules = []domain.PolicyRule{{
				ID: "block-logical-or",
				Match: domain.MatchExpression{
					Op: "or",
					Children: []domain.MatchExpression{
						{Op: "domain", Value: "blocked-a.example"},
						{Op: "domain", Value: "blocked-b.example"},
					},
				},
				Action: domain.ActionRef{Kind: "reject"},
			}}
			p1.Instance.NativeOverride = &domain.NativeServerOverride{
				SchemaVersion: "1",
				RuleMode:      mode,
				Content: `{
					"outbounds": [{"type": "socks", "tag": "custom-out", "server": "198.51.100.11", "server_port": 1080}],
					"route": {"rules": [{"domain": ["custom.example"], "action": "route", "outbound": "custom-out"}]}
				}`,
			}

			p2 := managedSingBoxProgram("socks")
			p2.Instance = p1.Instance
			p2.Listener.ID = "entry-b"
			p2.Listener.InstanceID = p1.Instance.ID
			p2.Listener.Connection.Port = 19402
			p2.Listener.Sniff = true
			p2.Principals[0].SubjectID = "sub_carol_sb_logical"
			p2.Principals[0].AccountID = "carol"
			p2.Principals[0].Credential = domain.PrincipalCredential{Username: "sub_carol_sb_logical", Password: "pw-3"}
			p2.Principals[1].SubjectID = "sub_dave_sb_logical"
			p2.Principals[1].AccountID = "dave"
			p2.Principals[1].Credential = domain.PrincipalCredential{Username: "sub_dave_sb_logical", Password: "pw-4"}

			artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
				SchemaVersion:    "1.0",
				ID:               "sb-logical-order-" + mode,
				TopologyRevision: "r1",
				Programs:         []domain.ServerProgram{p1, p2},
			})
			if err != nil {
				t.Fatalf("render failed: %v", err)
			}
			var doc map[string]any
			if err := json.Unmarshal([]byte(artifacts[0].Content), &doc); err != nil {
				t.Fatal(err)
			}
			rules := doc["route"].(map[string]any)["rules"].([]any)

			sniffIndices := []int{}
			logicalRejectIdx := -1
			firstCatchAllPrincipalIdx := -1
			lastCatchAllPrincipalIdx := -1
			firstMandatoryIdx := -1
			lastGuardIdx := -1
			userIdx := -1

			for i, raw := range rules {
				r := raw.(map[string]any)
				if r["action"] == "sniff" {
					sniffIndices = append(sniffIndices, i)
					continue
				}
				if hasNestedAuthUser(r) {
					if firstMandatoryIdx == -1 {
						firstMandatoryIdx = i
					}
					if r["type"] == "logical" && r["action"] == "reject" && logicalRejectIdx == -1 {
						logicalRejectIdx = i
					}
					if r["type"] != "logical" && r["auth_user"] != nil && r["outbound"] != nil {
						if firstCatchAllPrincipalIdx == -1 {
							firstCatchAllPrincipalIdx = i
						}
						lastCatchAllPrincipalIdx = i
					} else {
						lastGuardIdx = i
					}
				}
				if r["outbound"] == "custom-out" && userIdx == -1 {
					userIdx = i
				}
			}

			if len(sniffIndices) != 2 {
				t.Fatalf("mode %s: expected 2 sniff rules in head, got indices %v in %#v", mode, sniffIndices, rules)
			}
			if firstMandatoryIdx == -1 || sniffIndices[len(sniffIndices)-1] >= firstMandatoryIdx {
				t.Fatalf("mode %s: expected all sniff rules (%v) before first mandatory rule (%d): %#v", mode, sniffIndices, firstMandatoryIdx, rules)
			}
			if logicalRejectIdx == -1 {
				t.Fatalf("mode %s: logical auth_user reject rule was dropped: %#v", mode, rules)
			}
			if firstCatchAllPrincipalIdx == -1 || logicalRejectIdx >= firstCatchAllPrincipalIdx {
				t.Fatalf("mode %s: logical reject rule (%d) must precede catch-all principal route rule (%d): %#v", mode, logicalRejectIdx, firstCatchAllPrincipalIdx, rules)
			}
			if userIdx == -1 || lastGuardIdx == -1 || lastGuardIdx >= userIdx {
				t.Fatalf("mode %s: expected all mandatory guard rules (last=%d) before custom user rule (%d): %#v", mode, lastGuardIdx, userIdx, rules)
			}
			if mode == "prepend" {
				if userIdx >= firstCatchAllPrincipalIdx {
					t.Fatalf("mode prepend: expected custom user rule (%d) before catch-all principal route rule (%d): %#v", userIdx, firstCatchAllPrincipalIdx, rules)
				}
			} else if lastCatchAllPrincipalIdx >= userIdx {
				t.Fatalf("mode %s: expected catch-all principal rules (last=%d) before custom user rule (%d): %#v", mode, lastCatchAllPrincipalIdx, userIdx, rules)
			}
		})
	}
}
