package domain

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"
)

func TestSingBoxOutboundTLSAdvancedValidation(t *testing.T) {
	base := Connection{
		Protocol: "vless",
		Host:     "edge.example",
		Port:     443,
		UUID:     "00000000-0000-4000-8000-000000000001",
		TLS: &TLSOptions{
			Enabled:               true,
			ServerName:            "edge.example",
			Fragment:              true,
			FragmentFallbackDelay: "500ms",
			RecordFragment:        true,
			KernelTX:              true,
			KernelRX:              true,
			Spoof:                 "decoy.example",
			SpoofMethod:           "wrong-sequence",
		},
	}
	if err := ValidateConnection(base); err != nil {
		t.Fatalf("valid sing-box outbound TLS advanced options rejected: %v", err)
	}

	httpConn := Connection{
		Protocol: "http",
		Host:     "proxy.example",
		Port:     443,
		TLS: &TLSOptions{
			Enabled:        true,
			ServerName:     "proxy.example",
			Fragment:       true,
			RecordFragment: true,
			Spoof:          "cover.example",
			SpoofMethod:    "wrong-checksum",
		},
	}
	if err := ValidateConnection(httpConn); err != nil {
		t.Fatalf("valid HTTPS proxy TLS advanced options rejected: %v", err)
	}

	invalidCases := []struct {
		name   string
		mutate func(*Connection)
	}{
		{
			name: "fallback delay without fragment",
			mutate: func(c *Connection) {
				tlsCopy := *c.TLS
				tlsCopy.Fragment = false
				c.TLS = &tlsCopy
			},
		},
		{
			name: "non-positive fallback delay",
			mutate: func(c *Connection) {
				tlsCopy := *c.TLS
				tlsCopy.FragmentFallbackDelay = "0s"
				c.TLS = &tlsCopy
			},
		},
		{
			name: "spoof equals sni",
			mutate: func(c *Connection) {
				tlsCopy := *c.TLS
				tlsCopy.Spoof = "EDGE.EXAMPLE"
				c.TLS = &tlsCopy
			},
		},
		{
			name: "spoof with ip server name",
			mutate: func(c *Connection) {
				c.Host = "192.0.2.10"
				tlsCopy := *c.TLS
				tlsCopy.ServerName = ""
				c.TLS = &tlsCopy
			},
		},
		{
			name: "spoof method without spoof",
			mutate: func(c *Connection) {
				tlsCopy := *c.TLS
				tlsCopy.Spoof = ""
				c.TLS = &tlsCopy
			},
		},
		{
			name: "invalid spoof method",
			mutate: func(c *Connection) {
				tlsCopy := *c.TLS
				tlsCopy.SpoofMethod = "bad-method"
				c.TLS = &tlsCopy
			},
		},
		{
			name: "spoof with reality",
			mutate: func(c *Connection) {
				tlsCopy := *c.TLS
				tlsCopy.Fingerprint = "chrome"
				tlsCopy.Reality = &RealityOptions{PublicKey: base64.RawURLEncoding.EncodeToString(make([]byte, 32)), ShortID: "01"}
				c.TLS = &tlsCopy
			},
		},
		{
			name: "quic transport rejects tls advanced",
			mutate: func(c *Connection) {
				c.Transport = &TransportOptions{Type: "quic"}
				tlsCopy := *c.TLS
				tlsCopy.Spoof = ""
				tlsCopy.SpoofMethod = ""
				c.TLS = &tlsCopy
			},
		},
		{
			name: "naive rejects tls advanced",
			mutate: func(c *Connection) {
				*c = Connection{
					Protocol: "naive",
					Host:     "naive.example",
					Port:     443,
					Username: "fixture-user",
					Password: "fixture-password",
					TLS:      &TLSOptions{Enabled: true, ServerName: "naive.example", KernelTX: true},
				}
			},
		},
		{
			name: "hysteria2 rejects tls advanced",
			mutate: func(c *Connection) {
				*c = Connection{
					Protocol: "hysteria2",
					Host:     "hy2.example",
					Port:     443,
					Password: "fixture-password",
					TLS:      &TLSOptions{Enabled: true, ServerName: "hy2.example", RecordFragment: true},
				}
			},
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			tc.mutate(&c)
			if err := ValidateConnection(c); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestHTTPAndGRPCTransportTimeoutsValidation(t *testing.T) {
	httpConn := Connection{
		Protocol: "vless",
		Host:     "edge.example",
		Port:     443,
		UUID:     "00000000-0000-4000-8000-000000000001",
		Transport: &TransportOptions{
			Type:                   "http",
			Path:                   "/tunnel",
			HTTPIdleTimeoutSeconds: 30,
			HTTPPingTimeoutSeconds: 10,
		},
	}
	if err := ValidateConnection(httpConn); err != nil {
		t.Fatalf("valid outbound HTTP transport timeouts rejected: %v", err)
	}
	httpListener := httpConn
	httpListener.UUID = ""
	if err := ValidateListenerTransport(httpListener); err != nil {
		t.Fatalf("valid listener HTTP transport timeouts rejected: %v", err)
	}
	httpListener.Transport.HTTPIdleTimeoutSeconds = 90000
	if ValidateListenerTransport(httpListener) == nil {
		t.Fatal("out-of-range HTTP timeout accepted")
	}
	httpConn.Transport.Type = "ws"
	if ValidateConnection(httpConn) == nil {
		t.Fatal("HTTP timeouts accepted on WebSocket transport")
	}

	grpcListener := Connection{
		Protocol: "vless",
		Host:     "127.0.0.1",
		Port:     443,
		Transport: &TransportOptions{
			Type:        "grpc",
			ServiceName: "svc",
			GRPCKeepalive: &GRPCKeepaliveOptions{
				IdleSeconds:         60,
				TimeoutSeconds:      20,
				PermitWithoutStream: true,
			},
		},
	}
	if err := ValidateListenerTransport(grpcListener); err != nil {
		t.Fatalf("valid sing-box listener gRPC keepalive rejected: %v", err)
	}
}

func TestInboundTLSAdvancedValidation(t *testing.T) {
	pin := base64.StdEncoding.EncodeToString(make([]byte, sha256.Size))
	endpoint := ManagedEndpoint{
		ID:                       "tls-entry",
		InstanceID:               "core-a",
		Name:                     "TLS Entry",
		Authentication:           "principals",
		TLSKernelTX:              true,
		TLSKernelRX:              true,
		TLSClientPublicKeySHA256: []string{pin},
		TLSCertificateProvider:   "shared-acme",
		Connection: Connection{
			Protocol: "trojan",
			Host:     "127.0.0.1",
			Port:     443,
			TLS:      &TLSOptions{Enabled: true, ALPN: []string{"http/1.1"}},
		},
	}
	if err := ValidateManagedEndpoint(endpoint); err != nil {
		t.Fatalf("valid inbound TLS advanced options rejected: %v", err)
	}
	if !endpoint.RequiresTLSClientCertificate() {
		t.Fatal("expected SHA-256 client pin without verify-if-given to require client cert")
	}

	endpoint.TLSCertificateProviderConfig = &TLSCertificateProviderConfig{
		Type: "tailscale", Endpoint: "ts-ep",
	}
	if ValidateManagedEndpoint(endpoint) == nil {
		t.Fatal("expected mutual exclusion error for shared tag + inline config")
	}

	endpoint.TLSCertificateProvider = ""
	if err := ValidateManagedEndpoint(endpoint); err != nil {
		t.Fatalf("valid inline tailscale provider rejected: %v", err)
	}

	endpoint.TLSCertificateProviderConfig = &TLSCertificateProviderConfig{
		Type:              "cloudflare-origin-ca",
		Domain:            []string{"edge.example"},
		APIToken:          "synthetic-cf-token",
		RequestType:       "origin-ecc",
		RequestedValidity: 365,
	}
	if err := ValidateManagedEndpoint(endpoint); err != nil {
		t.Fatalf("valid cloudflare-origin-ca provider rejected: %v", err)
	}

	endpoint.CertificateID = "cert-1"
	if ValidateManagedEndpoint(endpoint) == nil {
		t.Fatal("expected mutual exclusion error for certificateId + provider")
	}
	endpoint.CertificateID = ""

	endpoint.TLSClientCAPEM = "pem"
	if ValidateManagedEndpoint(endpoint) == nil {
		t.Fatal("expected mutual exclusion error for CA PEM + SHA-256 pin")
	}
	endpoint.TLSClientCAPEM = ""
	endpoint.Connection.TLS.KernelTX = true
	if ValidateManagedEndpoint(endpoint) == nil {
		t.Fatal("outbound TLS kernelTx accepted on listener connection")
	}
}

func TestHysteria2ListenerValidation(t *testing.T) {
	hy2 := ManagedEndpoint{
		ID:             "hy2",
		InstanceID:     "core-a",
		Name:           "Hy2",
		Authentication: "principals",
		Connection: Connection{
			Protocol: "hysteria2",
			Host:     "127.0.0.1",
			Port:     8443,
			TLS:      &TLSOptions{Enabled: true},
		},
		Hysteria2: &Hysteria2ListenerOptions{
			BrutalDebug: true,
			Masquerade: &Hysteria2MasqueradeOptions{
				Type:       "string",
				StatusCode: 404,
				Headers:    map[string]string{"Content-Type": "text/plain"},
				Content:    "not found",
			},
			Realm: &Hysteria2InboundRealm{
				ServerURL:   "https://realm.example",
				Token:       "synthetic-realm-token",
				RealmID:     "node-1",
				STUNServers: []string{"stun.example:3478"},
				IPVersion:   4,
				PortMapping: &Hysteria2RealmPortMapping{Enabled: true, Timeout: "5s", Lifetime: "1m"},
				HTTPClient:  "shared-http",
				STUNDomainResolver: &OpenVPNDomainResolver{
					Server: "rw-system-dns", Strategy: "ipv4_only",
				},
			},
		},
	}
	if err := ValidateManagedEndpoint(hy2); err != nil {
		t.Fatalf("valid hysteria2 options rejected: %v", err)
	}
	hy2.Hysteria2.Realm.IPVersion = 6
	if err := ValidateManagedEndpoint(hy2); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("expected IPv4/IPv6 realm conflict, got: %v", err)
	}
}

func TestValidateACMEDomainListAllowsWildcardHostnames(t *testing.T) {
	if err := validateACMEDomainList([]string{"*.p.isning.moe"}); err != nil {
		t.Fatalf("expected wildcard domain to be accepted, got %v", err)
	}
	for _, bad := range []string{"*.moe", "*.*.p.isning.moe", "p.*.isning.moe", "1.2.3.4"} {
		if err := validateACMEDomainList([]string{bad}); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
}
