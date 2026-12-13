package domain

import (
	"strings"
	"testing"
)

func TestValidateConnectionOpenConnectStrictFields(t *testing.T) {
	valid := Connection{Protocol: "openconnect", Host: "vpn.example.com", Port: 443}
	if err := ValidateConnection(valid); err != nil {
		t.Fatalf("expected valid openconnect connection, got %v", err)
	}

	cases := []struct {
		name string
		conn Connection
	}{
		{
			name: "hysteria options",
			conn: Connection{Protocol: "openconnect", Host: "vpn.example.com", Port: 443, Hysteria: &HysteriaOptions{UpMbps: 10}},
		},
		{
			name: "udp over tcp",
			conn: Connection{Protocol: "openconnect", Host: "vpn.example.com", Port: 443, UDPOverTCPVersion: 2},
		},
		{
			name: "packet encoding",
			conn: Connection{Protocol: "openconnect", Host: "vpn.example.com", Port: 443, PacketEncoding: "xudp"},
		},
		{
			name: "multiplex",
			conn: Connection{Protocol: "openconnect", Host: "vpn.example.com", Port: 443, Multiplex: &OutboundMultiplexOptions{Protocol: "smux"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateConnection(tc.conn); err == nil {
				t.Fatalf("expected error for openconnect with %s", tc.name)
			}
		})
	}
}

func TestValidateConnectionXHTTPPlacementKeyTableGuards(t *testing.T) {
	nonXHTTPFields := []struct {
		name      string
		transport TransportOptions
	}{
		{"session id placement", TransportOptions{Type: "ws", Path: "/ws", XHTTPSessionIDPlacement: "header"}},
		{"seq placement", TransportOptions{Type: "ws", Path: "/ws", XHTTPSeqPlacement: "query"}},
		{"session id table", TransportOptions{Type: "ws", Path: "/ws", XHTTPSessionIDTable: "abcdef"}},
		{"session id key", TransportOptions{Type: "ws", Path: "/ws", XHTTPSessionIDPlacement: "header", XHTTPSessionIDKey: "X-Sid"}},
		{"seq key", TransportOptions{Type: "ws", Path: "/ws", XHTTPSeqPlacement: "query", XHTTPSeqKey: "seq"}},
		{"uplink data placement", TransportOptions{Type: "ws", Path: "/ws", XHTTPUplinkDataPlacement: "body"}},
		{"uplink data key", TransportOptions{Type: "ws", Path: "/ws", XHTTPUplinkDataKey: "X-Up"}},
	}
	for _, tc := range nonXHTTPFields {
		t.Run("non-xhttp/"+tc.name, func(t *testing.T) {
			c := Connection{
				Protocol:  "vless",
				Host:      "example.com",
				Port:      443,
				UUID:      "00000000-0000-4000-8000-000000000000",
				TLS:       &TLSOptions{Enabled: true, ServerName: "example.com"},
				Transport: &tc.transport,
			}
			if err := ValidateConnection(c); err == nil {
				t.Fatalf("expected error for non-xhttp transport with %s", tc.name)
			}
		})
	}

	badKeys := []struct {
		name string
		key  string
	}{
		{"too long", strings.Repeat("a", 129)},
		{"cr", "bad\rkey"},
		{"lf", "bad\nkey"},
		{"nul", "bad\x00key"},
	}
	for _, tc := range badKeys {
		t.Run("xhttp-uplink-key/"+tc.name, func(t *testing.T) {
			c := Connection{
				Protocol: "vless",
				Host:     "example.com",
				Port:     443,
				UUID:     "00000000-0000-4000-8000-000000000000",
				TLS:      &TLSOptions{Enabled: true, ServerName: "example.com"},
				Transport: &TransportOptions{
					Type:                     "xhttp",
					Mode:                     "packet-up",
					Path:                     "/xhttp",
					XHTTPUplinkDataPlacement: "header",
					XHTTPUplinkDataKey:       tc.key,
				},
			}
			if err := ValidateConnection(c); err == nil {
				t.Fatalf("expected error for invalid XHTTPUplinkDataKey (%s)", tc.name)
			}
		})
	}
}

func TestValidateServerListenerRunsNonCredentialChecksWithPrincipals(t *testing.T) {
	baseProgram := func(conn Connection) ServerProgram {
		return ServerProgram{
			Listener: ManagedEndpoint{
				ID:             "ep-1",
				Name:           "vless-in",
				Authentication: "principals",
				Connection:     conn,
			},
			Principals: []ServerPrincipal{
				{
					SubjectID:         "sub-1",
					AccountID:         "acct-1",
					RouteID:           "route-1",
					CredentialVersion: "v1",
					Credential:        PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000000"},
				},
			},
		}
	}

	withUoT := baseProgram(Connection{
		Protocol:          "vless",
		Host:              "0.0.0.0",
		Port:              443,
		UDPOverTCPVersion: 2,
	})
	if err := ValidateServerListener(withUoT); err == nil {
		t.Fatal("expected ValidateServerListener to reject UDPOverTCPVersion when principals are present")
	}

	withMux := baseProgram(Connection{
		Protocol:  "vless",
		Host:      "0.0.0.0",
		Port:      443,
		Multiplex: &OutboundMultiplexOptions{Protocol: "smux"},
	})
	if err := ValidateServerListener(withMux); err == nil {
		t.Fatal("expected ValidateServerListener to reject Connection.Multiplex when principals are present")
	}
}

func TestValidateNodeHostAndCredentialsHardening(t *testing.T) {
	validHosts := []string{"example.com", "192.0.2.1", "2001:db8::1", "::1"}
	for _, host := range validHosts {
		n := Node{ID: "n1", Name: "node", Host: host, Port: 1080, Protocol: "socks"}
		if err := ValidateNode(n); err != nil {
			t.Fatalf("expected valid host %q, got %v", host, err)
		}
	}

	invalidHosts := []string{
		"example.com\x00",
		"example.com\x1f",
		"example.com\x7f",
		"example.com?a=1",
		"example.com#frag",
		"user@example.com",
		"[2001:db8::1]",
		"example.com,evil.com",
		"example.com;evil.com",
		"fe80::1%eth0",
	}
	for _, host := range invalidHosts {
		n := Node{ID: "n1", Name: "node", Host: host, Port: 1080, Protocol: "socks"}
		if err := ValidateNode(n); err == nil {
			t.Fatalf("expected invalid host %q to be rejected", host)
		}
	}

	badCredCases := []struct {
		name     string
		protocol string
		user     string
		pass     string
	}{
		{"http password cr", "http", "alice", "pw\r\nX-Injected: 1"},
		{"http password nul", "http", "alice", "pw\x00"},
		{"mixed password lf", "mixed", "alice", "pw\n"},
		{"socks username cr", "socks", "alice\r", "secret"},
		{"socks username lf", "socks", "alice\n", "secret"},
		{"socks username nul", "socks", "alice\x00", "secret"},
		{"socks password cr", "socks", "alice", "secret\r"},
		{"socks password lf", "socks", "alice", "secret\n"},
		{"socks password nul", "socks", "alice", "secret\x00"},
	}
	for _, tc := range badCredCases {
		t.Run(tc.name, func(t *testing.T) {
			n := Node{
				ID:       "n1",
				Name:     "node",
				Host:     "example.com",
				Port:     1080,
				Protocol: tc.protocol,
				Username: tc.user,
				Password: tc.pass,
			}
			if err := ValidateNode(n); err == nil {
				t.Fatalf("expected %s to be rejected", tc.name)
			}
		})
	}
}
