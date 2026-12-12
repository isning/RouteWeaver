package domain_test

import (
	"math"
	"testing"

	"routeweaver/internal/domain"
)

func TestRuleResourceLocalPathAndVariants(t *testing.T) {
	base := domain.RuleResource{
		ID:           "r1",
		Revision:     "rev1",
		Digest:       "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Format:       "srs",
		UpdatePolicy: "pinned",
		Location:     "local",
		Path:         "rules/list.srs",
	}
	if err := domain.ValidateRuleResource(base); err != nil {
		t.Fatalf("valid local pinned resource failed: %v", err)
	}

	dotdot := base
	dotdot.Path = ".."
	if err := domain.ValidateRuleResource(dotdot); err == nil {
		t.Fatal("expected local resource with path '..' to be rejected")
	}

	localWithVariants := base
	localWithVariants.Variants = []domain.RuleResourceVariant{{Format: "mrs", URL: "https://rules.example/list.mrs"}}
	if err := domain.ValidateRuleResource(localWithVariants); err == nil {
		t.Fatal("expected local resource with variants to be rejected")
	}

	pinnedRemoteWithVariants := base
	pinnedRemoteWithVariants.Location = "remote"
	pinnedRemoteWithVariants.Path = ""
	pinnedRemoteWithVariants.URL = "https://rules.example/list.srs"
	pinnedRemoteWithVariants.IntervalSeconds = 3600
	pinnedRemoteWithVariants.Variants = []domain.RuleResourceVariant{{Format: "mrs", URL: "https://rules.example/list.mrs"}}
	if err := domain.ValidateRuleResource(pinnedRemoteWithVariants); err == nil {
		t.Fatal("expected pinned resource with variants to be rejected")
	}
}

func TestValidateNodeOutboundMutualExclusionAndValidation(t *testing.T) {
	combined := domain.Node{
		ID:   "n1",
		Name: "Combined",
		Outbound: &domain.ServerConnector{
			ID:          "n1",
			Connection:  domain.Connection{Protocol: "openconnect", Host: "vpn.example", Port: 443},
			OpenConnect: &domain.OpenConnectOptions{Server: "https://vpn.example/remote"},
			Tailscale:   &domain.TailscaleEndpointOptions{Hostname: "rw"},
		},
	}
	if err := domain.ValidateNode(combined); err == nil {
		t.Fatal("expected node combining OpenConnect and Tailscale to be rejected")
	}

	insecureOC := domain.Node{
		ID:   "n2",
		Name: "InsecureOC",
		Outbound: &domain.ServerConnector{
			ID:         "n2",
			Connection: domain.Connection{Protocol: "openconnect", Host: "vpn.example", Port: 443},
			OpenConnect: &domain.OpenConnectOptions{
				Server:              "https://vpn.example/remote",
				AllowInsecureCrypto: true,
			},
		},
	}
	if err := domain.ValidateNode(insecureOC); err == nil {
		t.Fatal("expected OpenConnect outbound with AllowInsecureCrypto to be rejected")
	}

	insecureOCTLS := domain.Node{
		ID:   "n3",
		Name: "InsecureOCTLS",
		Outbound: &domain.ServerConnector{
			ID:         "n3",
			Connection: domain.Connection{Protocol: "openconnect", Host: "vpn.example", Port: 443},
			OpenConnect: &domain.OpenConnectOptions{
				Server: "https://vpn.example/remote",
				TLS:    domain.OpenConnectTLSOptions{Insecure: true},
			},
		},
	}
	if err := domain.ValidateNode(insecureOCTLS); err == nil {
		t.Fatal("expected OpenConnect outbound with TLS.Insecure to be rejected")
	}

	badOpenVPN := domain.Node{
		ID:   "n4",
		Name: "BadOpenVPN",
		Outbound: &domain.ServerConnector{
			ID:         "n4",
			Connection: domain.Connection{Protocol: "openvpn", Host: "vpn.example", Port: 1194, Username: "only-user"},
			OpenVPN:    &domain.OpenVPNClientOptions{},
		},
	}
	if err := domain.ValidateNode(badOpenVPN); err == nil {
		t.Fatal("expected OpenVPN outbound with unmatched username/password to be rejected")
	}

	badTailscale := domain.Node{
		ID:   "n5",
		Name: "BadTailscale",
		Outbound: &domain.ServerConnector{
			ID:         "n5",
			Connection: domain.Connection{Protocol: "tailscale", Host: "unexpected.example"},
			Tailscale:  &domain.TailscaleEndpointOptions{Hostname: "rw"},
		},
	}
	if err := domain.ValidateNode(badTailscale); err == nil {
		t.Fatal("expected Tailscale outbound with unexpected connection host to be rejected")
	}
}

func TestMasqueHeadersAndFinalMaskValidation(t *testing.T) {
	baseMasque := domain.Connection{
		Protocol: "masque",
		Host:     "masque.example",
		Port:     443,
		TLS:      &domain.TLSOptions{Enabled: true, ServerName: "masque.example"},
		Masque:   &domain.MasqueOptions{Headers: map[string]string{"X-Custom": "a", "x-custom": "b"}},
	}
	if err := domain.ValidateConnection(baseMasque); err == nil {
		t.Fatal("expected case-insensitive duplicate MASQUE headers to be rejected")
	}

	proxyAuth := baseMasque
	proxyAuth.Masque = &domain.MasqueOptions{Headers: map[string]string{"Proxy-Authorization": "Basic secret"}}
	if err := domain.ValidateConnection(proxyAuth); err == nil {
		t.Fatal("expected Proxy-Authorization MASQUE header to be rejected")
	}

	deep := map[string]any{"a": "leaf"}
	for i := 0; i < 10; i++ {
		deep = map[string]any{"nested": deep}
	}
	if err := domain.ValidateFinalMask(&domain.FinalMaskOptions{
		TCP: []domain.FinalMaskMask{{Type: "fragment", Settings: deep}},
	}); err == nil {
		t.Fatal("expected overly nested FinalMask settings to be rejected")
	}
	if err := domain.ValidateFinalMask(&domain.FinalMaskOptions{
		QUICParams: map[string]any{"brutalUp": math.NaN()},
	}); err == nil {
		t.Fatal("expected NaN FinalMask QUIC parameter to be rejected")
	}
	if err := domain.ValidateFinalMask(&domain.FinalMaskOptions{
		UDP: []domain.FinalMaskMask{{Type: "noise", Settings: map[string]any{"bad": func() {}}}},
	}); err == nil {
		t.Fatal("expected unsupported FinalMask value type to be rejected")
	}
}

func TestAnyTLSPaddingSchemeRejectsInvertedRange(t *testing.T) {
	ep := domain.ManagedEndpoint{
		ID:         "ep-anytls",
		InstanceID: "inst-1",
		Connection: domain.Connection{
			Protocol: "anytls",
			Host:     "198.51.100.1",
			Port:     443,
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "anytls.example"},
		},
		AnyTLSPaddingScheme: []string{"stop=4", "0=100-50"},
	}
	if err := domain.ValidateManagedEndpoint(ep); err == nil {
		t.Fatal("expected AnyTLS padding scheme with low > high to be rejected")
	}
}
