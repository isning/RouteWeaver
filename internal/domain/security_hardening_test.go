package domain_test

import (
	"strings"
	"testing"

	"routeweaver/internal/domain"
)

func TestSecurityHardeningDomainValidation(t *testing.T) {
	t.Run("rule-download-tls-rejects-insecure-skip-verify", func(t *testing.T) {
		r := domain.RuleResource{
			ID:     "rs1",
			Format: "srs",
			URL:    "https://rules.example/list.srs",
			DownloadHTTP: &domain.RuleDownloadHTTP{
				TLS: &domain.RuleDownloadTLS{
					InsecureSkipVerify: true,
				},
			},
		}
		if err := domain.ValidateRuleResource(r); err == nil {
			t.Fatal("expected ValidateRuleResource to reject InsecureSkipVerify on rule download TLS")
		}
	})

	t.Run("openvpn-credentials-reject-control-chars-and-colon", func(t *testing.T) {
		base := domain.ClientEndpoint{
			ID:   "ovpn1",
			Name: "ovpn",
			Connection: domain.Connection{
				Protocol: "openvpn",
				Host:     "vpn.example",
				Port:     1194,
				Username: "alice",
				Password: "secret",
			},
			OpenVPN: &domain.OpenVPNClientOptions{Mode: "tls"},
		}
		if err := domain.ValidateClientEndpointConnection(base); err != nil {
			t.Fatalf("expected valid OpenVPN endpoint, got %v", err)
		}
		for _, tc := range []struct {
			name string
			user string
			pass string
		}{
			{"colon-in-user", "al:ice", "secret"},
			{"newline-in-user", "al\nice", "secret"},
			{"cr-in-user", "al\rice", "secret"},
			{"nul-in-user", "al\x00ice", "secret"},
			{"newline-in-pass", "alice", "sec\nret"},
			{"cr-in-pass", "alice", "sec\rret"},
			{"nul-in-pass", "alice", "sec\x00ret"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ep := base
				ep.Connection.Username = tc.user
				ep.Connection.Password = tc.pass
				if err := domain.ValidateClientEndpointConnection(ep); err == nil {
					t.Fatalf("expected rejection for %s", tc.name)
				}
			})
		}
	})

	t.Run("masque-validates-tls-server-name", func(t *testing.T) {
		valid := domain.Connection{
			Protocol: "masque",
			Host:     "masque.example",
			Port:     443,
			Username: "alice",
			Password: "secret",
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "masque.example", ALPN: []string{"h3"}},
		}
		if err := domain.ValidateConnection(valid); err != nil {
			t.Fatalf("expected valid MASQUE connection, got %v", err)
		}
		for _, badSNI := range []string{"bad host", "bad/host", "bad\nhost", "bad:443", strings.Repeat("a", 254)} {
			c := valid
			c.TLS = &domain.TLSOptions{Enabled: true, ServerName: badSNI, ALPN: []string{"h3"}}
			if err := domain.ValidateConnection(c); err == nil {
				t.Fatalf("expected rejection for MASQUE ServerName %q", badSNI)
			}
		}
	})

	t.Run("validate-filter-enforces-name-pattern-length-cap", func(t *testing.T) {
		if err := domain.ValidateFilter(domain.EndpointFilter{NamePattern: strings.Repeat("a", 256)}); err != nil {
			t.Fatalf("expected 256-byte pattern to pass, got %v", err)
		}
		if err := domain.ValidateFilter(domain.EndpointFilter{NamePattern: strings.Repeat("a", 257)}); err == nil {
			t.Fatal("expected 257-byte NamePattern to be rejected")
		}
	})
}
