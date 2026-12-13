package render_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func generateRuntimeTestCertPEM(t *testing.T, dnsName string) (certPEM, keyPEM string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		DNSNames:     []string{dnsName},
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
}

func TestSingBoxClientOutboundTLSAdvancedAndTransports(t *testing.T) {
	profile := domain.ClientProfileIR{
		SchemaVersion: "1.0",
		ID:            "client-adv",
		Name:          "Client Advanced",
		OwnerID:       "user-1",
		Revision:      "rev-1",
		Endpoints: []domain.ClientEndpoint{
			{
				ID:      "ep-tls-http",
				Name:    "HTTP Keepalive + TLS Adv",
				OwnerID: "user-1",
				Origin:  "imported",
				Connection: domain.Connection{
					Protocol: "vless",
					Host:     "edge.example",
					Port:     443,
					UUID:     "00000000-0000-4000-8000-000000000001",
					TLS: &domain.TLSOptions{
						Enabled:               true,
						ServerName:            "edge.example",
						ALPN:                  []string{"h2"},
						Fragment:              true,
						FragmentFallbackDelay: "400ms",
						RecordFragment:        true,
						KernelTX:              true,
						KernelRX:              true,
						Spoof:                 "decoy.example",
						SpoofMethod:           "wrong-sequence",
					},
					Transport: &domain.TransportOptions{
						Type:                   "http",
						Path:                   "/h2path",
						HTTPIdleTimeoutSeconds: 45,
						HTTPPingTimeoutSeconds: 15,
					},
				},
			},
			{
				ID:      "ep-grpc",
				Name:    "gRPC Keepalive",
				OwnerID: "user-1",
				Origin:  "imported",
				Connection: domain.Connection{
					Protocol: "trojan",
					Host:     "grpc.example",
					Port:     443,
					Password: "fixture-password",
					TLS: &domain.TLSOptions{
						Enabled:    true,
						ServerName: "grpc.example",
					},
					Transport: &domain.TransportOptions{
						Type:        "grpc",
						ServiceName: "proxy.Svc",
						GRPCKeepalive: &domain.GRPCKeepaliveOptions{
							IdleSeconds:         60,
							TimeoutSeconds:      20,
							PermitWithoutStream: true,
						},
					},
				},
			},
			{
				ID:      "ep-https-proxy",
				Name:    "HTTPS Proxy Adv",
				OwnerID: "user-1",
				Origin:  "imported",
				Connection: domain.Connection{
					Protocol: "http",
					Host:     "http-proxy.example",
					Port:     443,
					TLS: &domain.TLSOptions{
						Enabled:        true,
						ServerName:     "http-proxy.example",
						Fragment:       true,
						RecordFragment: true,
						Spoof:          "cover.example",
						SpoofMethod:    "wrong-ack",
					},
				},
			},
		},
		DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "ep-tls-http"},
		Runtime:       domain.ClientRuntime{MixedPort: 17890},
	}

	res, err := (render.SingBoxClient{}).RenderClient(
		profile,
		render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion},
		render.FullConfig,
		map[string]string{
			"ep-tls-http":    "HTTP Keepalive + TLS Adv",
			"ep-grpc":        "gRPC Keepalive",
			"ep-https-proxy": "HTTPS Proxy Adv",
		},
	)
	if err != nil {
		t.Fatalf("sing-box client render failed: %v", err)
	}
	if bin := os.Getenv("ROUTEWEAVER_SINGBOX_BIN"); bin != "" {
		runNativeSingBoxCheck(t, bin, res.Artifacts)
	}

	var doc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal([]byte(res.Artifacts[0].Content), &doc); err != nil {
		t.Fatal(err)
	}
	first := doc.Outbounds[0]
	tlsMap := first["tls"].(map[string]any)
	if tlsMap["fragment"] != true || tlsMap["fragment_fallback_delay"] != "400ms" ||
		tlsMap["record_fragment"] != true || tlsMap["kernel_tx"] != true ||
		tlsMap["kernel_rx"] != true || tlsMap["spoof"] != "decoy.example" ||
		tlsMap["spoof_method"] != "wrong-sequence" {
		t.Fatalf("unexpected TLS fields: %#v", tlsMap)
	}
	trHTTP := first["transport"].(map[string]any)
	if trHTTP["idle_timeout"] != "45s" || trHTTP["ping_timeout"] != "15s" {
		t.Fatalf("unexpected HTTP transport fields: %#v", trHTTP)
	}
	trGRPC := doc.Outbounds[1]["transport"].(map[string]any)
	if trGRPC["idle_timeout"] != "60s" || trGRPC["ping_timeout"] != "20s" || trGRPC["permit_without_stream"] != true {
		t.Fatalf("unexpected gRPC transport fields: %#v", trGRPC)
	}
	httpsTLS := doc.Outbounds[2]["tls"].(map[string]any)
	if httpsTLS["fragment"] != true || httpsTLS["spoof"] != "cover.example" {
		t.Fatalf("unexpected HTTPS proxy TLS fields: %#v", httpsTLS)
	}

	// Fail-closed checks on Mihomo, Xray & Share Links
	if _, err := (render.MihomoClient{}).RenderClient(
		profile,
		render.Target{AdapterID: "mihomo", Version: render.MihomoVersion},
		render.FullConfig,
		map[string]string{"ep-tls-http": "a", "ep-grpc": "b", "ep-https-proxy": "c"},
	); err == nil {
		t.Fatal("expected Mihomo client to fail closed on sing-box TLS/HTTP/gRPC advanced options")
	}
	if _, err := (render.Xray{}).Render(
		domain.Route{ID: "r1", Name: "r1", Hops: []string{"n1"}, Engine: "xray"},
		[]domain.Node{{
			ID: "n1", Name: "n1", Protocol: "trojan", Host: "edge.example", Port: 443, Password: "p",
			TLS: &domain.TLSOptions{Enabled: true, ServerName: "edge.example", Fragment: true},
		}},
	); err == nil {
		t.Fatal("expected Xray to fail closed on outbound TLS fragment")
	}
	if links := render.ClientShareLinks(profile, map[string]string{"ep-tls-http": "a", "ep-grpc": "b", "ep-https-proxy": "c"}); !strings.Contains(links, "#b") || !strings.Contains(links, "#c") {
		t.Fatalf("expected best-effort share links to render representable endpoints, got: %s", links)
	}
}

func TestSingBoxInboundTLSAdvancedAndProviders(t *testing.T) {
	certPEM, keyPEM := generateRuntimeTestCertPEM(t, "pin.example")
	pin := base64.StdEncoding.EncodeToString(make([]byte, sha256.Size))

	// 1. kTLS + SHA-256 client pin + static server certificate
	pPin := domain.ServerProgram{
		Instance: domain.CoreInstance{ID: "sb-core", HostID: "h1", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
		Listener: domain.ManagedEndpoint{
			ID: "entry-pin", InstanceID: "sb-core", Name: "Pinned TLS", Authentication: "principals",
			TLSKernelTX:              true,
			TLSKernelRX:              true,
			TLSClientPublicKeySHA256: []string{pin},
			Connection: domain.Connection{
				Protocol: "trojan", Host: "127.0.0.1", Port: 28443,
				TLS: &domain.TLSOptions{Enabled: true, ALPN: []string{"http/1.1"}},
			},
		},
		Principals:    []domain.ServerPrincipal{{SubjectID: "sub-1", AccountID: "acc-1", RouteID: "rt-1", CredentialVersion: "1", PolicyRevision: "pol-1", CycleID: "cyc-1", Credential: domain.PrincipalCredential{Password: "pw-1"}, Action: domain.ActionRef{Kind: "direct"}}},
		TLS:           &domain.ServerTLSOptions{CertificatePEM: certPEM, PrivateKeyPEM: keyPEM, CertificatePath: "cert.pem", KeyPath: "key.pem"},
		DefaultAction: domain.ActionRef{Kind: "direct"},
	}
	artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "dep-pin", TopologyRevision: "1", Programs: []domain.ServerProgram{pPin}})
	if err != nil {
		t.Fatalf("pinned inbound TLS render failed: %v", err)
	}
	if bin := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN"); bin != "" {
		runNativeSingBoxCheck(t, bin, artifacts)
	}

	// 2. Shared certificate_provider tag via NativeOverride + ManagedSingBoxServer
	pShared := managedSingBoxProgram("trojan")
	pShared.Instance.NativeOverride = &domain.NativeServerOverride{
		SchemaVersion: "1",
		Content: `{
			"certificate_providers": [
				{
					"type": "cloudflare-origin-ca",
					"tag": "cf-shared",
					"domain": ["shared.example"],
					"api_token": "synthetic-token"
				}
			]
		}`,
	}
	pShared.Listener.Connection.TLS = &domain.TLSOptions{Enabled: true}
	pShared.Listener.TLSCertificateProvider = "cf-shared"
	pShared.TLS = nil
	artifacts, err = render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "dep-shared", TopologyRevision: "1", Programs: []domain.ServerProgram{pShared}})
	if err != nil {
		t.Fatalf("shared certificate provider render failed: %v", err)
	}
	if bin := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN"); bin != "" {
		runNativeSingBoxCheck(t, bin, artifacts)
	}
	if strings.Contains(artifacts[0].Content, `"certificate_path"`) {
		t.Fatalf("unexpected static certificate_path when certificate_provider is configured: %s", artifacts[0].Content)
	}

	// 3. Inline ACME DNS-01 certificate provider
	pACME := domain.ServerProgram{
		Instance: domain.CoreInstance{ID: "sb-acme", HostID: "h1", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
		Listener: domain.ManagedEndpoint{
			ID: "entry-acme", InstanceID: "sb-acme", Name: "ACME TLS", Authentication: "principals",
			TLSCertificateProviderConfig: &domain.TLSCertificateProviderConfig{
				Type:                    "acme",
				Domain:                  []string{"acme.example"},
				Email:                   "ops@acme.example",
				DisableHTTPChallenge:    true,
				DisableTLSALPNChallenge: true,
				KeyType:                 "ed25519",
				ExternalAccount:         &domain.ACMEExternalAccountOptions{KeyID: "eab-id", MACKey: "AAAA"},
				DNS01Challenge: &domain.ACMEDNS01ChallengeOptions{
					Provider:           "cloudflare",
					PropagationTimeout: "2m",
					APIToken:           "synthetic-cf-dns-token",
				},
			},
			Connection: domain.Connection{
				Protocol: "vless", Host: "127.0.0.1", Port: 28444,
				TLS: &domain.TLSOptions{Enabled: true},
			},
		},
		Principals:    []domain.ServerPrincipal{{SubjectID: "sub-1", AccountID: "acc-1", RouteID: "rt-1", CredentialVersion: "1", PolicyRevision: "pol-1", CycleID: "cyc-1", Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"}, Action: domain.ActionRef{Kind: "direct"}}},
		DefaultAction: domain.ActionRef{Kind: "direct"},
	}
	artifacts, err = render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "dep-acme", TopologyRevision: "1", Programs: []domain.ServerProgram{pACME}})
	if err != nil {
		t.Fatalf("inline ACME provider render failed: %v", err)
	}
	if bin := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN"); bin != "" {
		runNativeSingBoxCheck(t, bin, artifacts)
	}
}

func TestSingBoxHysteria2TrojanFallbacksAndKeepaliveGuards(t *testing.T) {
	certPEM, keyPEM := generateRuntimeTestCertPEM(t, "proto.example")

	// 1. Hysteria2 brutal_debug + string masquerade + realm on managed sing-box
	pHy2 := domain.ServerProgram{
		Instance: domain.CoreInstance{ID: "hy2-core", HostID: "h1", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
		Listener: domain.ManagedEndpoint{
			ID: "hy2-in", InstanceID: "hy2-core", Name: "Hy2 In", Authentication: "principals",
			Hysteria2: &domain.Hysteria2ListenerOptions{
				BrutalDebug: true,
				Masquerade: &domain.Hysteria2MasqueradeOptions{
					Type:       "string",
					StatusCode: 403,
					Headers:    map[string]string{"X-Mask": "yes"},
					Content:    "forbidden",
				},
				Realm: &domain.Hysteria2InboundRealm{
					ServerURL:          "https://realm.example",
					Token:              "synthetic-realm-token",
					RealmID:            "realm-a",
					STUNServers:        []string{"stun.example:3478"},
					IPVersion:          4,
					PortMapping:        &domain.Hysteria2RealmPortMapping{Enabled: true, Timeout: "5s", Lifetime: "1m"},
					STUNDomainResolver: &domain.OpenVPNDomainResolver{Server: "rw-system-dns", Strategy: "ipv4_only"},
				},
			},
			Connection: domain.Connection{Protocol: "hysteria2", Host: "127.0.0.1", Port: 28445, TLS: &domain.TLSOptions{Enabled: true, ALPN: []string{"h3"}}},
		},
		Principals:    []domain.ServerPrincipal{{SubjectID: "sub-1", AccountID: "acc-1", RouteID: "rt-1", CredentialVersion: "1", PolicyRevision: "pol-1", CycleID: "cyc-1", Credential: domain.PrincipalCredential{Password: "synthetic-hy2-pass"}, Action: domain.ActionRef{Kind: "direct"}}},
		TLS:           &domain.ServerTLSOptions{CertificatePEM: certPEM, PrivateKeyPEM: keyPEM, CertificatePath: "cert.pem", KeyPath: "key.pem"},
		DefaultAction: domain.ActionRef{Kind: "direct"},
	}
	artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "dep-hy2", TopologyRevision: "1", Programs: []domain.ServerProgram{pHy2}})
	if err != nil {
		t.Fatalf("managed hysteria2 render failed: %v", err)
	}
	if bin := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN"); bin != "" {
		runNativeSingBoxCheck(t, bin, artifacts)
	}

	// 2. Trojan fallback + fallback_for_alpn with TargetListenerID resolution across multi-listener core
	trojanIngress := domain.ServerProgram{
		Instance: domain.CoreInstance{ID: "tr-core", HostID: "h1", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
		Listener: domain.ManagedEndpoint{
			ID: "tr-in", InstanceID: "tr-core", Name: "Trojan In", Authentication: "principals",
			FallbackHost: "198.51.100.80", FallbackPort: 80,
			Fallbacks: []domain.ListenerFallback{
				{ALPN: "h2", TargetListenerID: "http-in"},
				{ALPN: "http/1.1", Host: "198.51.100.81", Port: 8081},
			},
			Connection: domain.Connection{
				Protocol: "trojan", Host: "127.0.0.1", Port: 28446,
				TLS: &domain.TLSOptions{Enabled: true, ALPN: []string{"h2", "http/1.1"}},
			},
		},
		Principals:    []domain.ServerPrincipal{{SubjectID: "sub-1", AccountID: "acc-1", RouteID: "rt-1", CredentialVersion: "1", PolicyRevision: "pol-1", CycleID: "cyc-1", Credential: domain.PrincipalCredential{Password: "synthetic-tr-pass"}, Action: domain.ActionRef{Kind: "direct"}}},
		TLS:           &domain.ServerTLSOptions{CertificatePEM: certPEM, PrivateKeyPEM: keyPEM, CertificatePath: "cert.pem", KeyPath: "key.pem"},
		DefaultAction: domain.ActionRef{Kind: "direct"},
	}
	httpBackend := domain.ServerProgram{
		Instance: domain.CoreInstance{ID: "tr-core", HostID: "h1", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
		Listener: domain.ManagedEndpoint{
			ID: "http-in", InstanceID: "tr-core", Name: "HTTP Backend", Authentication: "principals",
			Connection: domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: 28080},
		},
		Principals:    []domain.ServerPrincipal{{SubjectID: "u1", AccountID: "acc-2", RouteID: "rt-2", CredentialVersion: "1", PolicyRevision: "pol-1", CycleID: "cyc-1", Credential: domain.PrincipalCredential{Username: "u1", Password: "p1"}, Action: domain.ActionRef{Kind: "direct"}}},
		DefaultAction: domain.ActionRef{Kind: "direct"},
	}
	artifacts, err = render.DefaultServers().Render(domain.ServerDeploymentIR{
		SchemaVersion: "1.0", ID: "dep-tr", TopologyRevision: "1",
		Programs: []domain.ServerProgram{trojanIngress, httpBackend},
	})
	if err != nil {
		t.Fatalf("multi-listener Trojan fallback render failed: %v", err)
	}
	if bin := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN"); bin != "" {
		runNativeSingBoxCheck(t, bin, artifacts)
	}
	if !strings.Contains(artifacts[0].Content, `"fallback_for_alpn"`) || !strings.Contains(artifacts[0].Content, `"server_port": 28080`) {
		t.Fatalf("expected resolved fallback_for_alpn target port 28080 in config: %s", artifacts[0].Content)
	}

	// 3. ManagedSingBox & ManagedXray fail-closed rejections on listener HTTP & gRPC keepalive
	pHTTPIn := domain.ServerProgram{
		Instance: domain.CoreInstance{ID: "sb-tr", HostID: "h1", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
		Listener: domain.ManagedEndpoint{
			ID: "http-tr-in", InstanceID: "sb-tr", Name: "HTTP Keepalive Listener", Authentication: "principals",
			Connection: domain.Connection{
				Protocol: "vless", Host: "127.0.0.1", Port: 28447,
				Transport: &domain.TransportOptions{
					Type:                   "http",
					Path:                   "/h2in",
					HTTPIdleTimeoutSeconds: 40,
					HTTPPingTimeoutSeconds: 12,
				},
			},
		},
		Principals:    []domain.ServerPrincipal{{SubjectID: "sub-1", AccountID: "acc-1", RouteID: "rt-1", CredentialVersion: "1", PolicyRevision: "pol-1", CycleID: "cyc-1", Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"}, Action: domain.ActionRef{Kind: "direct"}}},
		DefaultAction: domain.ActionRef{Kind: "direct"},
	}
	pGRPCIn := pHTTPIn
	pGRPCIn.Listener.Connection.Transport = &domain.TransportOptions{
		Type: "grpc", ServiceName: "svc",
		GRPCKeepalive: &domain.GRPCKeepaliveOptions{IdleSeconds: 50, TimeoutSeconds: 10, PermitWithoutStream: true},
	}
	xrayInstance := domain.CoreInstance{ID: "xray-tr", HostID: "h1", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	if render.ValidateListenerNetworkOptions(pGRPCIn.Listener, xrayInstance) == nil {
		t.Fatal("expected Xray listener to reject gRPC keepalive")
	}
	if render.ValidateListenerNetworkOptions(pHTTPIn.Listener, xrayInstance) == nil {
		t.Fatal("expected Xray listener to reject HTTP timeouts")
	}
	managedSingBoxInst := domain.CoreInstance{ID: "msb-tr", HostID: "h1", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	if render.ValidateListenerNetworkOptions(pGRPCIn.Listener, managedSingBoxInst) == nil {
		t.Fatal("expected managed-sing-box listener to reject gRPC keepalive")
	}
	if render.ValidateListenerNetworkOptions(pHTTPIn.Listener, managedSingBoxInst) == nil {
		t.Fatal("expected managed-sing-box listener to reject HTTP timeouts")
	}
}

func TestSingBoxAdditionalProvidersAndNegativeGuards(t *testing.T) {
	certPEM, keyPEM := generateRuntimeTestCertPEM(t, "hy2-extra.example")

	// Hysteria2 proxy masquerade + server connector outbound TLS advanced
	pHy2Proxy := domain.ServerProgram{
		Instance: domain.CoreInstance{ID: "sb-extra", HostID: "h1", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
		Listener: domain.ManagedEndpoint{
			ID: "hy2-proxy", InstanceID: "sb-extra", Name: "Hy2 Proxy", Authentication: "principals",
			Hysteria2: &domain.Hysteria2ListenerOptions{
				Masquerade: &domain.Hysteria2MasqueradeOptions{
					Type:        "proxy",
					URL:         "https://upstream-decoy.example",
					RewriteHost: true,
				},
			},
			Connection: domain.Connection{Protocol: "hysteria2", Host: "127.0.0.1", Port: 28448, TLS: &domain.TLSOptions{Enabled: true, ALPN: []string{"h3"}}},
		},
		Principals: []domain.ServerPrincipal{{
			SubjectID: "sub-1", AccountID: "acc-1", RouteID: "rt-1", CredentialVersion: "1",
			PolicyRevision: "pol-1", CycleID: "cyc-1",
			Credential: domain.PrincipalCredential{Password: "synthetic-hy2-pass"},
			Action:     domain.ActionRef{Kind: "forward", Ref: "exit-tls"},
		}},
		Connectors: []domain.ServerConnector{{
			ID: "exit-tls",
			Connection: domain.Connection{
				Protocol: "vless", Host: "next.example", Port: 443,
				UUID: "00000000-0000-4000-8000-000000000002",
				TLS: &domain.TLSOptions{
					Enabled:               true,
					ServerName:            "next.example",
					Fragment:              true,
					FragmentFallbackDelay: "250ms",
					RecordFragment:        true,
					Spoof:                 "decoy-hop.example",
					SpoofMethod:           "wrong-timestamp",
				},
			},
		}},
		TLS:           &domain.ServerTLSOptions{CertificatePEM: certPEM, PrivateKeyPEM: keyPEM, CertificatePath: "cert.pem", KeyPath: "key.pem"},
		DefaultAction: domain.ActionRef{Kind: "direct"},
	}
	artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "dep-hy2-proxy", TopologyRevision: "1", Programs: []domain.ServerProgram{pHy2Proxy}})
	if err != nil {
		t.Fatalf("hysteria2 proxy + connector TLS advanced render failed: %v", err)
	}
	if bin := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN"); bin != "" {
		runNativeSingBoxCheck(t, bin, artifacts)
	}

	// Cloudflare Origin CA inline certificate provider
	pCF := domain.ServerProgram{
		Instance: domain.CoreInstance{ID: "sb-cf", HostID: "h1", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
		Listener: domain.ManagedEndpoint{
			ID: "cf-in", InstanceID: "sb-cf", Name: "CF Origin", Authentication: "principals",
			TLSCertificateProviderConfig: &domain.TLSCertificateProviderConfig{
				Type:              "cloudflare-origin-ca",
				Domain:            []string{"cf.example"},
				APIToken:          "synthetic-cf-token",
				RequestType:       "origin-ecc",
				RequestedValidity: 365,
			},
			Connection: domain.Connection{
				Protocol: "vless", Host: "127.0.0.1", Port: 28449,
				TLS: &domain.TLSOptions{Enabled: true},
			},
		},
		Principals: []domain.ServerPrincipal{{
			SubjectID: "sub-1", AccountID: "acc-1", RouteID: "rt-1", CredentialVersion: "1",
			PolicyRevision: "pol-1", CycleID: "cyc-1",
			Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"},
			Action:     domain.ActionRef{Kind: "direct"},
		}},
		DefaultAction: domain.ActionRef{Kind: "direct"},
	}
	artifacts, err = render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "dep-cf", TopologyRevision: "1", Programs: []domain.ServerProgram{pCF}})
	if err != nil {
		t.Fatalf("inline cloudflare-origin-ca render failed: %v", err)
	}
	if bin := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN"); bin != "" {
		runNativeSingBoxCheck(t, bin, artifacts)
	}

	// Negative guards: Managed Xray & managed sing-box Trojan fallback limits
	xrayInst := domain.CoreInstance{ID: "x1", HostID: "h1", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	if render.ValidateListenerNetworkOptions(pCF.Listener, xrayInst) == nil {
		t.Fatal("expected Xray to reject certificate provider")
	}
	xrayPin := domain.ManagedEndpoint{
		ID: "x-pin", InstanceID: "x1", Name: "X",
		TLSKernelTX: true,
		Connection:  domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 443, TLS: &domain.TLSOptions{Enabled: true}},
	}
	if render.ValidateListenerNetworkOptions(xrayPin, xrayInst) == nil {
		t.Fatal("expected Xray to reject listener kTLS")
	}
	sbInst := domain.CoreInstance{ID: "sb1", HostID: "h1", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	badTrojanFB := domain.ManagedEndpoint{
		ID: "tr-bad", InstanceID: "sb1", Name: "Trojan",
		FallbackHost: "/run/http.sock",
		Connection:   domain.Connection{Protocol: "trojan", Host: "127.0.0.1", Port: 443, TLS: &domain.TLSOptions{Enabled: true, ALPN: []string{"http/1.1"}}},
	}
	if render.ValidateListenerNetworkOptions(badTrojanFB, sbInst) == nil {
		t.Fatal("expected sing-box Trojan fallback to reject unix socket")
	}
	badTrojanSNI := domain.ManagedEndpoint{
		ID: "tr-bad2", InstanceID: "sb1", Name: "Trojan",
		Fallbacks:  []domain.ListenerFallback{{ALPN: "http/1.1", ServerName: "a.example", Host: "127.0.0.2", Port: 80}},
		Connection: domain.Connection{Protocol: "trojan", Host: "127.0.0.1", Port: 443, TLS: &domain.TLSOptions{Enabled: true, ALPN: []string{"http/1.1"}}},
	}
	if render.ValidateListenerNetworkOptions(badTrojanSNI, sbInst) == nil {
		t.Fatal("expected sing-box Trojan fallback to reject Xray-only ServerName selector")
	}
}
