package domain_test

import (
	"encoding/base64"
	"math"
	"reflect"
	"strings"
	"testing"

	"routeweaver/internal/domain"
)

func TestSecurityHardeningDomainValidation(t *testing.T) {
	t.Run("rule-download-tls-rejects-insecure-skip-verify", func(t *testing.T) {
		r := domain.RuleResource{
			ID: "rs1",

			DownloadHTTP: &domain.RuleDownloadHTTP{
				TLS: &domain.RuleDownloadTLS{
					InsecureSkipVerify: true,
				},
			}, Formats: []domain.RuleResourceFormat{{Format: "srs",
				URL: "https://rules.example/list.srs"}},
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

	t.Run("endpoint-ingress-updates-http-hosts-and-tcp-http-request-header-values", func(t *testing.T) {
		origHTTPHosts := []string{"origin-a.example", "origin-b.example"}
		httpConn := domain.Connection{
			Protocol: "vless",
			Host:     "origin.example",
			Port:     443,
			UUID:     "11111111-1111-1111-1111-111111111111",
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "origin.example"},
			Transport: &domain.TransportOptions{
				Type:      "http",
				Path:      "/h2",
				HTTPHosts: origHTTPHosts,
			},
		}
		projectedHTTP := domain.ApplyEndpointIngressToConnection(httpConn, domain.ResolvedEndpointIngress{
			Host:          "edge.example",
			Port:          443,
			TransportHost: "cdn.example",
		})
		if projectedHTTP.Transport.Host != "" {
			t.Fatalf("expected Transport.Host to stay empty when HTTPHosts is used, got %q", projectedHTTP.Transport.Host)
		}
		if !reflect.DeepEqual(projectedHTTP.Transport.HTTPHosts, []string{"cdn.example"}) {
			t.Fatalf("expected HTTPHosts=[cdn.example], got %#v", projectedHTTP.Transport.HTTPHosts)
		}
		if err := domain.ValidateConnection(projectedHTTP); err != nil {
			t.Fatalf("expected projected HTTP connection to remain valid, got %v", err)
		}
		if !reflect.DeepEqual(origHTTPHosts, []string{"origin-a.example", "origin-b.example"}) {
			t.Fatalf("original HTTPHosts slice was mutated: %#v", origHTTPHosts)
		}

		origReqHeaders := map[string][]string{
			"hOsT":     {"origin.example", "alt.example"},
			"X-Custom": {"v1", "v2"},
		}
		tcpConn := domain.Connection{
			Protocol: "vmess",
			Host:     "origin.example",
			Port:     80,
			UUID:     "11111111-1111-1111-1111-111111111111",
			Transport: &domain.TransportOptions{
				Type:                       "tcp",
				TCPHTTPHeader:              true,
				TCPHTTPRequestHeaderValues: origReqHeaders,
			},
		}
		projectedTCP := domain.ApplyEndpointIngressToConnection(tcpConn, domain.ResolvedEndpointIngress{
			Host:          "edge.example",
			Port:          80,
			TransportHost: "cdn.example",
		})
		if !reflect.DeepEqual(projectedTCP.Transport.TCPHTTPRequestHeaderValues["hOsT"], []string{"cdn.example"}) {
			t.Fatalf("expected case-insensitive Host header values updated to [cdn.example], got %#v", projectedTCP.Transport.TCPHTTPRequestHeaderValues)
		}
		if projectedTCP.Transport.Host != "" {
			t.Fatalf("expected TCP HTTP-header projection to keep Transport.Host empty, got %q", projectedTCP.Transport.Host)
		}
		if err := domain.ValidateConnection(projectedTCP); err != nil {
			t.Fatalf("expected projected TCP HTTP-header connection to pass ValidateConnection, got %v", err)
		}
		if !reflect.DeepEqual(projectedTCP.Transport.TCPHTTPRequestHeaderValues["X-Custom"], []string{"v1", "v2"}) {
			t.Fatalf("expected non-Host header values preserved, got %#v", projectedTCP.Transport.TCPHTTPRequestHeaderValues)
		}
		emptyHeaderTCP := domain.ApplyEndpointIngressToConnection(domain.Connection{
			Protocol:  "vless",
			Host:      "127.0.0.1",
			Port:      8080,
			UUID:      "11111111-1111-1111-1111-111111111111",
			Transport: &domain.TransportOptions{Type: "tcp", TCPHTTPHeader: true},
		}, domain.ResolvedEndpointIngress{
			Host:          "198.51.100.10",
			Port:          443,
			TransportHost: "cdn.example.com",
		})
		if emptyHeaderTCP.Transport.Host != "" || !reflect.DeepEqual(emptyHeaderTCP.Transport.TCPHTTPRequestHeaderValues["Host"], []string{"cdn.example.com"}) {
			t.Fatalf("expected Host header injected into TCPHTTPRequestHeaderValues, got %+v", emptyHeaderTCP.Transport)
		}
		if err := domain.ValidateConnection(emptyHeaderTCP); err != nil {
			t.Fatalf("expected empty-header TCP HTTP-header ingress projection to pass ValidateConnection, got %v", err)
		}
		projectedTCP.Transport.TCPHTTPRequestHeaderValues["X-Custom"][0] = "mutated"
		if origReqHeaders["hOsT"][0] != "origin.example" || origReqHeaders["X-Custom"][0] != "v1" {
			t.Fatalf("original TCPHTTPRequestHeaderValues map/slices were mutated: %#v", origReqHeaders)
		}
	})

	t.Run("wireguard-rejects-scoped-ipv6-zone-ids", func(t *testing.T) {
		key := base64.StdEncoding.EncodeToString(make([]byte, 32))
		validWG := domain.WireGuardOptions{
			Addresses:  []string{"10.0.0.2/32"},
			PrivateKey: key,
			Peers: []domain.WireGuardPeer{
				{
					PublicKey:  key,
					Endpoint:   "[fe80::1]:51820",
					AllowedIPs: []string{"0.0.0.0/0"},
				},
			},
		}
		if err := domain.ValidateWireGuard(validWG); err != nil {
			t.Fatalf("expected unscoped IPv6 WireGuard endpoint to pass, got %v", err)
		}
		scopedPeer := validWG
		scopedPeer.Peers = []domain.WireGuardPeer{validWG.Peers[0]}
		scopedPeer.Peers[0].Endpoint = "[fe80::1%eth0]:51820"
		if err := domain.ValidateWireGuard(scopedPeer); err == nil {
			t.Fatal("expected ValidateWireGuard to reject scoped IPv6 zone ID in peer endpoint")
		}
		for _, badDNS := range []string{"fe80::1%eth0", "fe80::1%eth0,1.1.1.1"} {
			client := domain.WireGuardClientOptions{
				WireGuardOptions: validWG,
				DNS:              []string{badDNS},
			}
			if err := domain.ValidateWireGuardClient(client); err == nil {
				t.Fatalf("expected ValidateWireGuardClient to reject scoped IPv6 DNS %q", badDNS)
			}
		}
		validClient := domain.WireGuardClientOptions{
			WireGuardOptions: validWG,
			DNS:              []string{"2001:4860:4860::8888"},
		}
		if err := domain.ValidateWireGuardClient(validClient); err != nil {
			t.Fatalf("expected unscoped IPv6 DNS to pass, got %v", err)
		}
	})

	t.Run("xray-least-load-rejects-nan-floats", func(t *testing.T) {
		if err := domain.ValidateXrayLeastLoadSettings(&domain.XrayLeastLoad{
			FailureTolerance: math.NaN(),
		}); err == nil {
			t.Fatal("expected ValidateXrayLeastLoadSettings to reject NaN FailureTolerance")
		}
		if err := domain.ValidateXrayLeastLoadSettings(&domain.XrayLeastLoad{
			Costs: []domain.XrayLeastLoadCost{{Match: "node-a", Value: math.NaN()}},
		}); err == nil {
			t.Fatal("expected ValidateXrayLeastLoadSettings to reject NaN Cost.Value")
		}
		if err := domain.ValidateXrayLeastLoadSettings(&domain.XrayLeastLoad{
			FailureTolerance: 0.5,
			Costs:            []domain.XrayLeastLoadCost{{Match: "node-a", Value: 1.5}},
		}); err != nil {
			t.Fatalf("expected finite leastLoad settings to pass, got %v", err)
		}
	})
}
