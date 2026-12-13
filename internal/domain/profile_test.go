package domain_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"routeweaver/internal/domain"
	"strings"
	"testing"
	"time"
)

func profile() domain.ClientProfileIR {
	return domain.ClientProfileIR{SchemaVersion: "1.0", ID: "p", Name: "Daily", OwnerID: "u", Revision: "1", Endpoints: []domain.ClientEndpoint{{ID: "e", Name: "UK", OwnerID: "u", Origin: "imported", Connection: domain.Connection{Host: "example.org", Port: 1080, Protocol: "socks"}}}, Groups: []domain.PolicyGroup{{ID: "g1", Name: "Choose", Kind: "manual", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "e"}}}, {ID: "g2", Name: "Outer", Kind: "manual", Members: []domain.ActionRef{{Kind: "group", Ref: "g1"}}}, {ID: "g3", Name: "Deep", Kind: "manual", Members: []domain.ActionRef{{Kind: "group", Ref: "g2"}}}}, DefaultAction: domain.ActionRef{Kind: "group", Ref: "g3"}}
}
func TestProfileAcceptsDeepNestingAndRejectsCycle(t *testing.T) {
	p := profile()
	if err := domain.ValidateClientProfile(p); err != nil {
		t.Fatal(err)
	}
	p.Groups[0].Members = []domain.ActionRef{{Kind: "group", Ref: "g3"}}
	if err := domain.ValidateClientProfile(p); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("want cycle: %v", err)
	}
}

func TestDNSStaticAnswersRequireAnExactDomainAndUniqueIPs(t *testing.T) {
	p := profile()
	p.Runtime.DNS = &domain.DNSIntent{
		Servers: []domain.DNSResolver{{ID: "default", Type: "udp", Address: "1.1.1.1"}},
		Final:   "default",
		Rules:   []domain.DNSRule{{Match: "domain", Domain: "service.example", Addresses: []string{"192.0.2.10", "2001:db8::10"}}},
	}
	if err := domain.ValidateClientProfile(p); err != nil {
		t.Fatalf("valid static A/AAAA answers rejected: %v", err)
	}
	for name, mutate := range map[string]func(*domain.DNSRule){
		"invalid IP":        func(rule *domain.DNSRule) { rule.Addresses = []string{"not-an-ip"} },
		"duplicate IP":      func(rule *domain.DNSRule) { rule.Addresses = []string{"192.0.2.10", "192.0.2.10"} },
		"suffix match":      func(rule *domain.DNSRule) { rule.Match = "domain-suffix" },
		"resolver conflict": func(rule *domain.DNSRule) { rule.Server = "default" },
	} {
		t.Run(name, func(t *testing.T) {
			invalid := p
			invalid.Runtime.DNS = &domain.DNSIntent{
				Servers: []domain.DNSResolver{{ID: "default", Type: "udp", Address: "1.1.1.1"}},
				Final:   "default",
				Rules:   []domain.DNSRule{{Match: "domain", Domain: "service.example", Addresses: []string{"192.0.2.10"}}},
			}
			mutate(&invalid.Runtime.DNS.Rules[0])
			if err := domain.ValidateClientProfile(invalid); err == nil {
				t.Fatal("invalid static DNS rule accepted")
			}
		})
	}
}

func TestXrayLeastLoadSettingsAreBoundedAndStrategyScoped(t *testing.T) {
	p := profile()
	p.Groups = []domain.PolicyGroup{{ID: "balance", Name: "Balance", Kind: "load-balance", Strategy: "least-load", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "e"}}, TestURL: "https://probe.example/", IntervalSeconds: 30, XrayLeastLoad: &domain.XrayLeastLoad{Expected: 2, MaxRTTMS: 900, FailureTolerance: 0.02, BaselinesMS: []int{80}, Costs: []domain.XrayLeastLoadCost{{Match: "proxy-.*", Regexp: true, Value: 0.8}}}}}
	p.DefaultAction = domain.ActionRef{Kind: "group", Ref: "balance"}
	if err := domain.ValidateClientProfile(p); err != nil {
		t.Fatalf("valid Xray least-load settings rejected: %v", err)
	}
	p.Groups[0].XrayLeastLoad.Costs[0].Match = "["
	if err := domain.ValidateClientProfile(p); err == nil {
		t.Fatal("invalid Xray least-load cost regexp accepted")
	}
	p.Groups[0].XrayLeastLoad.Costs = nil
	p.Groups[0].XrayLeastLoad.FailureTolerance = 1.1
	if err := domain.ValidateClientProfile(p); err == nil {
		t.Fatal("out-of-range Xray least-load failure tolerance accepted")
	}
}

func TestXrayClientHealthFallbackEndpointMustBeOutsideStaticGroup(t *testing.T) {
	p := profile()
	p.Endpoints = append(p.Endpoints, domain.ClientEndpoint{ID: "backup", Name: "Backup", OwnerID: "u", Origin: "imported", Connection: domain.Connection{Host: "backup.example", Port: 1080, Protocol: "socks"}})
	p.Groups = []domain.PolicyGroup{{ID: "health", Name: "Health", Kind: "url-test", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "e"}}, TestURL: "https://probe.example/", IntervalSeconds: 30, XrayFallbackEndpointID: "backup"}}
	p.DefaultAction = domain.ActionRef{Kind: "group", Ref: "health"}
	if err := domain.ValidateClientProfile(p); err != nil {
		t.Fatalf("valid Xray fallback endpoint rejected: %v", err)
	}
	p.Groups[0].XrayFallbackEndpointID = "missing"
	if err := domain.ValidateClientProfile(p); err == nil || !strings.Contains(err.Error(), "endpoint reference missing") {
		t.Fatalf("missing fallback endpoint accepted: %v", err)
	}
	p.Groups[0].XrayFallbackEndpointID = "e"
	if err := domain.ValidateClientProfile(p); err == nil || !strings.Contains(err.Error(), "outside the tested members") {
		t.Fatalf("tested group member accepted as its own fallback: %v", err)
	}
	p.Groups[0].XrayFallbackEndpointID = "backup"
	p.Groups[0].Dynamic = &domain.EndpointFilter{}
	if err := domain.ValidateClientProfile(p); err == nil || !strings.Contains(err.Error(), "cannot guarantee") {
		t.Fatalf("fallback with dynamic membership accepted: %v", err)
	}
}

func TestDomainRegexMatchValidationIsBoundedAndCompiled(t *testing.T) {
	for _, expression := range []string{`^([a-z0-9-]+\.)?example\.com$`, `.*video.*`} {
		if err := domain.ValidateMatch(domain.MatchExpression{Op: "domain-regex", Value: expression}, nil); err != nil {
			t.Fatalf("valid regex %q rejected: %v", expression, err)
		}
	}
	for _, expression := range []string{"", "[", strings.Repeat("a", 513), "host,other"} {
		if err := domain.ValidateMatch(domain.MatchExpression{Op: "domain-regex", Value: expression}, nil); err == nil {
			t.Fatalf("invalid or unsafe regex %q accepted", expression)
		}
	}
}

func TestHTTPHeaderMatchRequiresValidNameAndText(t *testing.T) {
	for _, match := range []domain.MatchExpression{
		{Op: "http-header", Name: ":method", Value: "GET"},
		{Op: "http-header", Name: ":path", Value: "/api/v1"},
		{Op: "http-header", Name: "Accept", Value: "text/html"},
	} {
		if err := domain.ValidateMatch(match, nil); err != nil {
			t.Errorf("valid HTTP header match rejected: %+v: %v", match, err)
		}
	}
	for _, match := range []domain.MatchExpression{
		{Op: "http-header", Name: "", Value: "x"},
		{Op: "http-header", Name: "bad header", Value: "x"},
		{Op: "http-header", Name: ":path", Value: ""},
		{Op: "http-header", Name: ":path", Value: "x\n"},
		{Op: "domain", Name: "ignored", Value: "example.com"},
	} {
		if err := domain.ValidateMatch(match, nil); err == nil {
			t.Errorf("invalid HTTP header match accepted: %+v", match)
		}
	}
}

func TestPrivateIPMatchHasNoValueOrChildren(t *testing.T) {
	for _, op := range []string{"source-ip-private", "destination-ip-private"} {
		if err := domain.ValidateMatch(domain.MatchExpression{Op: op}, nil); err != nil {
			t.Fatalf("%s privacy predicate rejected: %v", op, err)
		}
		for _, invalid := range []domain.MatchExpression{
			{Op: op, Value: "true"},
			{Op: op, Children: []domain.MatchExpression{{Op: "domain", Value: "example.com"}}},
		} {
			if err := domain.ValidateMatch(invalid, nil); err == nil {
				t.Fatalf("invalid %s privacy predicate accepted: %+v", op, invalid)
			}
		}
	}
}

func TestInterfaceAddressMatchRequiresAnInterfaceAndPrefix(t *testing.T) {
	for _, value := range []string{"eth0=192.0.2.0/24", "Wi-Fi=2001:db8::/64"} {
		if err := domain.ValidateMatch(domain.MatchExpression{Op: "interface-address", Value: value}, nil); err != nil {
			t.Errorf("valid interface address %q rejected: %v", value, err)
		}
	}
	for _, value := range []string{"=192.0.2.0/24", "eth0=", "eth0=192.0.2.1", "eth0=192.0.2.0/99", "eth0=192.0.2.0/24\nother=10.0.0.0/8", "eth0=192.0.2.0/24=extra"} {
		if err := domain.ValidateMatch(domain.MatchExpression{Op: "interface-address", Value: value}, nil); err == nil {
			t.Errorf("invalid interface address %q accepted", value)
		}
	}
}

func TestLocalIPMatchRequiresAValidPrefix(t *testing.T) {
	for _, value := range []string{"127.0.0.1/32", "2001:db8::/32"} {
		if err := domain.ValidateMatch(domain.MatchExpression{Op: "local-ip-cidr", Value: value}, nil); err != nil {
			t.Errorf("valid local IP prefix %q rejected: %v", value, err)
		}
	}
	for _, value := range []string{"", "127.0.0.1", "127.0.0.0/99", "127.0.0.0/8\n2001:db8::/32"} {
		if err := domain.ValidateMatch(domain.MatchExpression{Op: "local-ip-cidr", Value: value}, nil); err == nil {
			t.Errorf("invalid local IP prefix %q accepted", value)
		}
	}
}

func TestVLESSRouteMatchAcceptsBoundedRouteNumbers(t *testing.T) {
	for _, value := range []string{"0", "14", "1,14,100-200", "0-65535"} {
		if err := domain.ValidateMatch(domain.MatchExpression{Op: "vless-route", Value: value}, nil); err != nil {
			t.Errorf("valid VLESS route value %q rejected: %v", value, err)
		}
	}
	for _, value := range []string{"", "-1", "01", "1-0", "65536", "1,", "1-2-3"} {
		if err := domain.ValidateMatch(domain.MatchExpression{Op: "vless-route", Value: value}, nil); err == nil {
			t.Errorf("invalid VLESS route value %q accepted", value)
		}
	}
}

func TestInboundMatchIsScopedToConfiguredClientIngress(t *testing.T) {
	p := profile()
	p.Rules = []domain.PolicyRule{{ID: "proxy-only", Match: domain.MatchExpression{Op: "inbound", Value: "mixed"}, Action: domain.ActionRef{Kind: "direct"}}}
	if err := domain.ValidateClientProfile(p); err != nil {
		t.Fatalf("mixed inbound match rejected: %v", err)
	}
	for _, value := range []string{"", "unknown", "rw-mixed"} {
		if err := domain.ValidateMatch(domain.MatchExpression{Op: "inbound", Value: value}, nil); err == nil {
			t.Errorf("invalid inbound match %q accepted", value)
		}
	}
	p.Rules[0].Match.Value = "tun"
	if err := domain.ValidateClientProfile(p); err == nil || !strings.Contains(err.Error(), "TUN") {
		t.Fatalf("TUN condition without enabled TUN was accepted: %v", err)
	}
	p.Runtime.TUN = &domain.TUNIntent{Enabled: true, Addresses: []string{"172.19.0.1/30"}}
	if err := domain.ValidateClientProfile(p); err != nil {
		t.Fatalf("configured TUN inbound match rejected: %v", err)
	}
}

func TestDNSHijackActionIsLimitedToRules(t *testing.T) {
	p := profile()
	p.Rules = []domain.PolicyRule{{ID: "dns", Match: domain.MatchExpression{Op: "destination-port", Value: "53"}, Action: domain.ActionRef{Kind: "hijack-dns"}}}
	if err := domain.ValidateClientProfile(p); err != nil {
		t.Fatalf("rule DNS hijack action rejected: %v", err)
	}
	p.DefaultAction = domain.ActionRef{Kind: "hijack-dns"}
	if err := domain.ValidateClientProfile(p); err == nil {
		t.Fatal("DNS hijack accepted as default action")
	}
	p = profile()
	p.Groups[0].Members = append(p.Groups[0].Members, domain.ActionRef{Kind: "hijack-dns"})
	if err := domain.ValidateClientProfile(p); err == nil {
		t.Fatal("DNS hijack accepted as a policy group member")
	}
}

func TestClientDNSRulesRequireValidDomainAndResolver(t *testing.T) {
	p := profile()
	p.Runtime.DNS = &domain.DNSIntent{Servers: []domain.DNSResolver{{ID: "primary", Type: "udp", Address: "1.1.1.1"}, {ID: "private", Type: "tls", Address: "192.0.2.53"}}, Final: "primary", Rules: []domain.DNSRule{{Match: "domain-suffix", Domain: "internal.example", Server: "private"}}}
	if err := domain.ValidateClientProfile(p); err != nil {
		t.Fatal(err)
	}
	p.Runtime.DNS.Rules[0].Server = "missing"
	if err := domain.ValidateClientProfile(p); err == nil {
		t.Fatal("missing DNS resolver accepted")
	}
	p.Runtime.DNS.Rules[0] = domain.DNSRule{Match: "domain-keyword", Domain: "internal", Server: "private"}
	if err := domain.ValidateClientProfile(p); err != nil {
		t.Fatalf("domain-keyword DNS matcher rejected: %v", err)
	}
	p.Runtime.DNS.Rules[0] = domain.DNSRule{Match: "domain-regex", Domain: `^([a-z0-9-]+\.)?internal\.example$`, Server: "private"}
	if err := domain.ValidateClientProfile(p); err != nil {
		t.Fatalf("domain-regex DNS matcher rejected: %v", err)
	}
	p.Runtime.DNS.Rules[0].Domain = "["
	if err := domain.ValidateClientProfile(p); err == nil {
		t.Fatal("invalid DNS regular expression accepted")
	}
}
func TestRemoteRuleResourceDownloadRouteMustReferenceAUsableAction(t *testing.T) {
	p := profile()
	p.Resources = []domain.RuleResource{{
		ID: "remote-rules",

		UpdatePolicy: "follow", IntervalSeconds: 3600,
		DownloadVia: &domain.ActionRef{Kind: "endpoint", Ref: "e"}, Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64),
			Format: "sing-box-source", Location: "remote", URL: "https://rules.example/rules.json"}},
	}}
	if err := domain.ValidateClientProfile(p); err != nil {
		t.Fatal(err)
	}
	if err := domain.ValidateRuleResource(p.Resources[0]); err == nil || !strings.Contains(err.Error(), "profile-specific") {
		t.Fatalf("profile route leaked into the shared resource manifest: %v", err)
	}
	p.Resources[0].DownloadVia = &domain.ActionRef{Kind: "endpoint", Ref: "missing"}
	if err := domain.ValidateClientProfile(p); err == nil || !strings.Contains(err.Error(), "downloadVia") {
		t.Fatalf("missing resource download route accepted: %v", err)
	}
	p.Resources[0].DownloadVia = &domain.ActionRef{Kind: "reject"}
	if err := domain.ValidateClientProfile(p); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("reject resource download route accepted: %v", err)
	}
	p.Resources[0].Formats[0].Location = "local"
	p.Resources[0].Formats[0].Path = "rules/remote-rules.json"
	p.Resources[0].Formats[0].URL = ""
	p.Resources[0].DownloadVia = &domain.ActionRef{Kind: "direct"}
	if err := domain.ValidateClientProfile(p); err == nil || !strings.Contains(err.Error(), "local resources") {
		t.Fatalf("local resource accepted a download route: %v", err)
	}
}

func TestRemoteRuleResourceHTTPClientOptionsAreProfileScopedAndValidated(t *testing.T) {
	p := profile()
	p.Resources = []domain.RuleResource{{
		ID: "remote-rules",

		UpdatePolicy: "follow", IntervalSeconds: 3600,
		DownloadHTTP: &domain.RuleDownloadHTTP{
			Headers: map[string][]string{"Authorization": {"Bearer fixture-token"}, "X-Rule-Channel": {"stable", "mirror"}},
			Engine:  "go",
			Version: 3, DisableVersionFallback: true, BindInterface: "eth0", NetworkNamespace: "/run/netns/rules", ProtectPath: "/run/client/protect.sock",
			IPv4BindAddress: "192.0.2.10", IPv6BindAddress: "2001:db8::10",
			RoutingMark: 42, TCPFastOpen: true, ConnectTimeoutSeconds: 12,
			BindAddressNoPort: true, ReuseAddress: true, TCPMultiPath: true,
			TCPKeepAliveSeconds: 30, TCPKeepAliveIntervalSeconds: 5, UDPFragment: true,
			DomainResolver: "rw-system-dns", IdleTimeoutSeconds: 60, KeepAlivePeriodSeconds: 15,
			StreamReceiveWindowBytes: 1 << 20, ConnectionReceiveWindowBytes: 1 << 22,
			MaxConcurrentStreams: 100, InitialPacketSize: 1350, DisablePathMTUDiscovery: true,
			TLS: &domain.RuleDownloadTLS{ServerName: "rules.example", ALPN: []string{"h2", "http/1.1"}, MinVersion: "1.3", MaxVersion: "1.3", CertificatePublicKeySHA256: []string{strings.Repeat("A", 43) + "="}, ClientCertificatePath: "/etc/routeweaver/client.pem", ClientKeyPath: "/etc/routeweaver/client-key.pem", ECH: &domain.RuleDownloadECH{Config: "AAX+DQABAQ==", QueryServerName: "cover.example"}},
		}, Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64),
			Format: "sing-box-source", Location: "remote", URL: "https://rules.example/rules.json"}},
	}}
	if err := domain.ValidateClientProfile(p); err != nil {
		t.Fatal(err)
	}
	if err := domain.ValidateRuleResource(p.Resources[0]); err == nil || !strings.Contains(err.Error(), "profile-specific") {
		t.Fatalf("profile HTTP settings leaked into the shared resource manifest: %v", err)
	}
	for name, mutate := range map[string]func(*domain.RuleResource){
		"unsupported HTTP version":                 func(r *domain.RuleResource) { r.DownloadHTTP.Version = 4 },
		"unsupported HTTP engine":                  func(r *domain.RuleResource) { r.DownloadHTTP.Engine = "native" },
		"fallback without version":                 func(r *domain.RuleResource) { r.DownloadHTTP.Version = 0 },
		"IPv4 field with IPv6":                     func(r *domain.RuleResource) { r.DownloadHTTP.IPv4BindAddress = "2001:db8::1" },
		"IPv6 field with IPv4":                     func(r *domain.RuleResource) { r.DownloadHTTP.IPv6BindAddress = "192.0.2.1" },
		"invalid timeout":                          func(r *domain.RuleResource) { r.DownloadHTTP.ConnectTimeoutSeconds = 301 },
		"HTTP2 params with HTTP1":                  func(r *domain.RuleResource) { r.DownloadHTTP.Version = 1 },
		"QUIC params without HTTP3":                func(r *domain.RuleResource) { r.DownloadHTTP.Version = 2 },
		"fallback delay without fallback strategy": func(r *domain.RuleResource) { r.DownloadHTTP.FallbackDelaySeconds = 5 },
		"window exceeds protocol limit":            func(r *domain.RuleResource) { r.DownloadHTTP.StreamReceiveWindowBytes = 1 << 33 },
		"resolver not configured":                  func(r *domain.RuleResource) { r.DownloadHTTP.DomainResolver = "missing" },
		"invalid namespace control character":      func(r *domain.RuleResource) { r.DownloadHTTP.NetworkNamespace = "ns\ninvalid" },
		"invalid protect path control character":   func(r *domain.RuleResource) { r.DownloadHTTP.ProtectPath = "socket\x00path" },
		"TLS options require HTTPS":                func(r *domain.RuleResource) { r.Formats[0].URL = "http://rules.example/rules.json" },
		"invalid TLS server name":                  func(r *domain.RuleResource) { r.DownloadHTTP.TLS.ServerName = "rules.example/path" },
		"invalid TLS protocol version":             func(r *domain.RuleResource) { r.DownloadHTTP.TLS.MinVersion = "SSLv3" },
		"reversed TLS version range": func(r *domain.RuleResource) {
			r.DownloadHTTP.TLS.MinVersion, r.DownloadHTTP.TLS.MaxVersion = "1.3", "1.2"
		},
		"duplicate ALPN":          func(r *domain.RuleResource) { r.DownloadHTTP.TLS.ALPN = []string{"h2", "h2"} },
		"invalid certificate PEM": func(r *domain.RuleResource) { r.DownloadHTTP.TLS.Certificate = "not a PEM certificate" },
		"invalid public key pin":  func(r *domain.RuleResource) { r.DownloadHTTP.TLS.CertificatePublicKeySHA256 = []string{"abcd"} },
		"pin conflicts with custom CA": func(r *domain.RuleResource) {
			r.DownloadHTTP.TLS.CertificatePath = "/etc/routeweaver/rules-ca.pem"
		},
		"incomplete client certificate pair": func(r *domain.RuleResource) {
			r.DownloadHTTP.TLS.ClientKeyPath = ""
		},
		"invalid ECH public config": func(r *domain.RuleResource) {
			r.DownloadHTTP.TLS.ECH.Config = "not-base64"
		},
		"ECH config and path conflict": func(r *domain.RuleResource) {
			r.DownloadHTTP.TLS.ECH.ConfigPath = "/etc/routeweaver/ech.conf"
		},
		"invalid ECH query server name": func(r *domain.RuleResource) {
			r.DownloadHTTP.TLS.ECH.QueryServerName = "https://cover.example"
		},
		"ECH with TLS 1.2": func(r *domain.RuleResource) {
			r.DownloadHTTP.TLS.MinVersion = "1.2"
		},
		"header value injection": func(r *domain.RuleResource) {
			r.DownloadHTTP.Headers = map[string][]string{"X-Test": {"ok\r\nInjected: yes"}}
		},
		"reserved framing header": func(r *domain.RuleResource) { r.DownloadHTTP.Headers = map[string][]string{"Content-Length": {"0"}} },
		"case-insensitive duplicate headers": func(r *domain.RuleResource) {
			r.DownloadHTTP.Headers = map[string][]string{"X-Test": {"one"}, "x-test": {"two"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			bad := p
			bad.Resources = append([]domain.RuleResource(nil), p.Resources...)
			opts := *bad.Resources[0].DownloadHTTP
			bad.Resources[0].DownloadHTTP = &opts
			mutate(&bad.Resources[0])
			if err := domain.ValidateClientProfile(bad); err == nil {
				t.Fatal("invalid download HTTP options accepted")
			}
		})
	}
}

func TestRemoteRuleDownloadTLSInlineClientCertificatePair(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "routeweaver-test-client"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	certificate, err := x509.CreateCertificate(rand.Reader, template, template, publicKey, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	p := profile()
	p.Resources = []domain.RuleResource{{
		ID:           "remote-rules",
		UpdatePolicy: "follow", IntervalSeconds: 3600,
		DownloadHTTP: &domain.RuleDownloadHTTP{TLS: &domain.RuleDownloadTLS{
			ServerName: "rules.example", ClientCertificate: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate})),
			ClientKey: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})),
		}}, Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64),
			Format: "sing-box-source", Location: "remote", URL: "https://rules.example/rules.json"}},
	}}
	if err := domain.ValidateClientProfile(p); err != nil {
		t.Fatalf("valid inline client identity rejected: %v", err)
	}
	p.Resources[0].DownloadHTTP.TLS.ClientKey = "-----BEGIN PRIVATE KEY-----\ninvalid\n-----END PRIVATE KEY-----"
	if err := domain.ValidateClientProfile(p); err == nil || !strings.Contains(err.Error(), "do not form a valid pair") {
		t.Fatalf("mismatched inline client identity accepted: %v", err)
	}
}

func TestRemoteRuleDownloadTLSUTLSIsEngineScoped(t *testing.T) {
	newProfile := func() domain.ClientProfileIR {
		p := profile()
		p.Resources = []domain.RuleResource{{
			ID:           "remote-rules",
			UpdatePolicy: "follow", IntervalSeconds: 3600,
			DownloadHTTP: &domain.RuleDownloadHTTP{TLS: &domain.RuleDownloadTLS{UTLSFingerprint: "chrome"}}, Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64),
				Format: "sing-box-source", Location: "remote", URL: "https://rules.example/rules.json"}},
		}}
		return p
	}
	p := newProfile()
	if err := domain.ValidateClientProfile(p); err != nil {
		t.Fatalf("valid uTLS fingerprint rejected: %v", err)
	}
	p.Resources[0].DownloadHTTP.Engine = "apple"
	if err := domain.ValidateClientProfile(p); err == nil || !strings.Contains(err.Error(), "uTLS fingerprints require the Go HTTP engine") {
		t.Fatalf("Apple engine accepted uTLS: %v", err)
	}
	p.Resources[0].DownloadHTTP.Engine = "go"
	p.Resources[0].DownloadHTTP.TLS.UTLSFingerprint = "not-a-fingerprint"
	if err := domain.ValidateClientProfile(p); err == nil || !strings.Contains(err.Error(), "uTLS fingerprint is not supported") {
		t.Fatalf("unknown uTLS fingerprint accepted: %v", err)
	}
	for name, configure := range map[string]func(*domain.RuleDownloadTLS){
		"ECH":          func(tls *domain.RuleDownloadTLS) { tls.ECH = &domain.RuleDownloadECH{Config: "AAX+DQABAQ=="} },
		"disabled SNI": func(tls *domain.RuleDownloadTLS) { tls.DisableSNI = true },
		"client certificate": func(tls *domain.RuleDownloadTLS) {
			tls.ClientCertificatePath, tls.ClientKeyPath = "/client.pem", "/client-key.pem"
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProfile()
			p.Resources[0].DownloadHTTP.Engine = "apple"
			p.Resources[0].DownloadHTTP.TLS.UTLSFingerprint = ""
			configure(p.Resources[0].DownloadHTTP.TLS)
			if err := domain.ValidateClientProfile(p); err == nil || !strings.Contains(err.Error(), "Apple HTTP engine does not support") {
				t.Fatalf("Apple engine accepted unsupported TLS option: %v", err)
			}
		})
	}
}

func TestProfileDoesNotExportTransitOrAnotherOwner(t *testing.T) {
	for _, mutate := range []func(*domain.ClientProfileIR){func(p *domain.ClientProfileIR) { p.Endpoints[0].Origin = "internal" }, func(p *domain.ClientProfileIR) { p.Endpoints[0].OwnerID = "other" }} {
		p := profile()
		mutate(&p)
		if err := domain.ValidateClientProfile(p); err == nil {
			t.Fatal("invalid ownership or transit accepted")
		}
	}
}
func TestTopologyAllowsThreeHopsSameHostAndDirect(t *testing.T) {
	g := domain.RouteGraph{Endpoints: []domain.ManagedEndpoint{{ID: "a", InstanceID: "same"}, {ID: "b", InstanceID: "same"}, {ID: "c", InstanceID: "third"}}, Links: []domain.Link{{ID: "ab", From: "a", To: "b"}, {ID: "bc", From: "b", To: "c"}}}
	path, err := domain.ResolvePath(g, domain.RoutePath{ID: "r", Entry: "a", Exit: "c", Links: []string{"ab", "bc"}})
	if err != nil || len(path) != 3 {
		t.Fatalf("%v %#v", err, path)
	}
	_, err = domain.ResolvePath(g, domain.RoutePath{ID: "direct", Entry: "b", Exit: "b"})
	if err != nil {
		t.Fatal(err)
	}
	g.Links = append(g.Links, domain.Link{ID: "ca", From: "c", To: "a"})
	if _, err = domain.ResolvePath(g, domain.RoutePath{ID: "direct", Entry: "b", Exit: "b"}); err != nil {
		t.Fatalf("unselected alternative inventory cycle rejected: %v", err)
	}
	if _, err = domain.ResolvePath(g, domain.RoutePath{ID: "loop", Entry: "a", Exit: "a", Links: []string{"ab", "bc", "ca"}}); err == nil {
		t.Fatal("selected path with repeated endpoint accepted")
	}
}
func TestStableNamesDoNotDependOnInputOrder(t *testing.T) {
	a := []domain.NamedIdentity{{ID: "a", Name: "Same"}, {ID: "b", Name: "Same"}}
	x, err := domain.StableNames(a)
	if err != nil {
		t.Fatal(err)
	}
	y, err := domain.StableNames([]domain.NamedIdentity{a[1], a[0]})
	if err != nil || x["a"] != y["a"] || x["b"] != y["b"] || x["a"] == x["b"] {
		t.Fatal("unstable or duplicate names")
	}
}

func TestProfileRejectsMissingReferencesAndPinnedRemoteResource(t *testing.T) {
	p := profile()
	p.Groups[0].Members = []domain.ActionRef{{Kind: "endpoint", Ref: "missing"}}
	if err := domain.ValidateClientProfile(p); err == nil {
		t.Fatal("missing reference accepted")
	}
	p = profile()
	p.Resources = []domain.RuleResource{{ID: "rules", UpdatePolicy: "pinned", IntervalSeconds: 3600, Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64), Format: "srs", FormatVersion: 5, Location: "remote", URL: "https://example.org/rules.srs"}}}}
	if err := domain.ValidateClientProfile(p); err == nil {
		t.Fatal("remote digest falsely presented as enforceable pin")
	}
}
func TestRenamingDoesNotChangeStableReferences(t *testing.T) {
	p := profile()
	before := p.Groups[0].Members[0]
	p.Endpoints[0].Name = "New friendly name"
	if err := domain.ValidateClientProfile(p); err != nil {
		t.Fatal(err)
	}
	if p.Groups[0].Members[0] != before {
		t.Fatal("renaming changed identity reference")
	}
}

func TestReadableNamesPersistAcrossCollisionChanges(t *testing.T) {
	initial, err := domain.AllocateNames([]domain.NamedIdentity{{ID: "z", Name: "UK [Work], London (TLS)"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if initial["z"].OutputName != "UK [Work], London (TLS)" {
		t.Fatal("unique label should remain readable")
	}
	expanded, err := domain.AllocateNames([]domain.NamedIdentity{{ID: "a", Name: "UK [Work], London (TLS)"}, {ID: "z", Name: "UK [Work], London (TLS)"}}, initial)
	if err != nil {
		t.Fatal(err)
	}
	if expanded["z"] != initial["z"] || expanded["a"].OutputName == expanded["z"].OutputName {
		t.Fatal("adding a collision renamed existing output")
	}
	removed, err := domain.AllocateNames([]domain.NamedIdentity{{ID: "a", Name: "UK [Work], London (TLS)"}}, expanded)
	if err != nil || removed["a"] != expanded["a"] {
		t.Fatal("removing a collision renamed surviving output")
	}
	renamed, err := domain.AllocateNames([]domain.NamedIdentity{{ID: "a", Name: "New York"}}, removed)
	if err != nil || renamed["a"].OutputName != "New York" {
		t.Fatal("explicit rename did not update name")
	}
}

func TestNaiveECHRequiresDNSName(t *testing.T) {
	for _, tc := range []struct {
		host, sni string
		valid     bool
	}{
		{host: "127.0.0.1"},
		{host: "proxy.example", sni: "localhost"},
		{host: "proxy.example", sni: "node.localhost"},
		{host: "proxy.example", sni: "invalid..example"},
		{host: "proxy.example", valid: true},
		{host: "127.0.0.1", sni: "proxy.example", valid: true},
	} {
		c := domain.Connection{Protocol: "naive", Host: tc.host, Port: 443, Username: "fixture", Password: "fixture-only",
			TLS: &domain.TLSOptions{Enabled: true, ServerName: tc.sni, ECHConfig: "AAX+DQABAQ=="}}
		if err := domain.ValidateConnection(c); (err == nil) != tc.valid {
			t.Errorf("host %q, SNI %q: %v", tc.host, tc.sni, err)
		}
	}
}

func TestValidateConnectionHTTPTLSRejectsECH(t *testing.T) {
	c := domain.Connection{
		Protocol: "http",
		Host:     "proxy.example.com",
		Port:     443,
		TLS:      &domain.TLSOptions{Enabled: true, ServerName: "proxy.example.com", ECHConfig: "AEX+DQBBfwAgACAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=="},
	}
	if err := domain.ValidateConnection(c); err == nil {
		t.Fatalf("expected HTTP TLS with ECHConfig to be rejected")
	}
}
