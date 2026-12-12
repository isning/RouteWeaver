package domain_test

import (
	"strings"
	"testing"

	"routeweaver/internal/domain"
)

func TestPublishedPublicVLESSRequiresTLS(t *testing.T) {
	for _, host := range []string{"entry.example", "localhost", "8.8.8.8", "2001:4860:4860::8888", "169.254.169.254", "0.0.0.0", "::"} {
		t.Run(host, func(t *testing.T) {
			route := domain.PublishedRoute{PublicHost: host}
			if err := domain.ValidatePublishedEntrySecurity(route, domain.Connection{Protocol: "vless"}); err == nil {
				t.Fatal("unencrypted public or ambiguous entry accepted")
			}
			if err := domain.ValidatePublishedEntrySecurity(route, domain.Connection{Protocol: "vless", TLS: &domain.TLSOptions{Enabled: true}}); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, host := range []string{"127.0.0.1", "::1", "10.0.0.1", "172.16.0.1", "192.168.0.1", "fd00::1"} {
		if err := domain.ValidatePublishedEntrySecurity(domain.PublishedRoute{PublicHost: host}, domain.Connection{Protocol: "vless"}); err != nil {
			t.Fatalf("explicit internal entry %s: %v", host, err)
		}
	}
}

func TestServerListenerRejectsCredentialsStoredOnEndpoint(t *testing.T) {
	for _, connection := range []domain.Connection{
		{Protocol: "vless", Host: "0.0.0.0", Port: 443, UUID: "65cadc5d-e1d8-4b68-8ce5-6cb491a8a757"},
		{Protocol: "trojan", Host: "0.0.0.0", Port: 443, Password: "fixed-password"},
		{Protocol: "socks", Host: "127.0.0.1", Port: 1080, Username: "fixed-user", Password: "fixed-password"},
	} {
		program := domain.ServerProgram{Listener: domain.ManagedEndpoint{
			ID: "listener", InstanceID: "core", Name: "Listener", Connection: connection,
		}}
		err := domain.ValidateServerListener(program)
		if err == nil || !strings.Contains(err.Error(), "assigned to individual users") {
			t.Fatalf("fixed listener credentials for %s were not rejected clearly: %v", connection.Protocol, err)
		}
		endpoint := program.Listener
		if err := domain.ValidateManagedEndpoint(endpoint); err == nil || !strings.Contains(err.Error(), "assigned to individual users") {
			t.Fatalf("managed endpoint accepted fixed %s credentials: %v", connection.Protocol, err)
		}
	}
}

func TestListenerCredentialOwnershipRejectsCredentialsEvenWithPrincipalMode(t *testing.T) {
	for _, connection := range []domain.Connection{
		{Protocol: "vless", UUID: "65cadc5d-e1d8-4b68-8ce5-6cb491a8a757"},
		{Protocol: "trojan", Password: "fixed-password"},
		{Protocol: "socks", Username: "fixed-user", Password: "fixed-password"},
		{Protocol: "tuic", UUID: "65cadc5d-e1d8-4b68-8ce5-6cb491a8a757", Password: "fixed-password"},
	} {
		endpoint := domain.ManagedEndpoint{Authentication: "principals", Connection: connection}
		if err := domain.ValidateListenerCredentialOwnership(endpoint); err == nil || !strings.Contains(err.Error(), "assigned to individual users") {
			t.Fatalf("principal-mode listener retained fixed %s credentials: %v", connection.Protocol, err)
		}
	}
	sharedEndpointKey := domain.ManagedEndpoint{Authentication: "principals", Connection: domain.Connection{
		Protocol: "shadowsocks", Method: "2022-blake3-aes-128-gcm", Password: "shared-endpoint-key",
	}}
	if err := domain.ValidateListenerCredentialOwnership(sharedEndpointKey); err != nil {
		t.Fatalf("SS2022 endpoint key was treated as a user credential: %v", err)
	}
	snellEndpointKey := domain.ManagedEndpoint{Authentication: "principals", Connection: domain.Connection{
		Protocol: "snell", Host: "0.0.0.0", Port: 443, Password: "shared-snell-endpoint-key", Snell: &domain.SnellOptions{Version: 4},
	}}
	if err := domain.ValidateListenerCredentialOwnership(snellEndpointKey); err != nil {
		t.Fatalf("Snell endpoint key was treated as a user credential: %v", err)
	}
	legacyShadowsocks := domain.ManagedEndpoint{Authentication: "principals", Connection: domain.Connection{
		Protocol: "shadowsocks", Method: "aes-128-gcm", Password: "fixed-password",
	}}
	if err := domain.ValidateListenerCredentialOwnership(legacyShadowsocks); err == nil {
		t.Fatal("non-SS2022 shared password was accepted as an endpoint key")
	}
}

func TestConnectionWithPrincipalCredentialProjectsPerUserDialSettings(t *testing.T) {
	tests := []struct {
		name       string
		connection domain.Connection
		credential domain.PrincipalCredential
		check      func(domain.Connection) bool
	}{
		{
			name:       "vless UUID",
			connection: domain.Connection{Protocol: "vless", Host: "relay.example", Port: 443, TLS: &domain.TLSOptions{Enabled: true}},
			credential: domain.PrincipalCredential{UUID: "65cadc5d-e1d8-4b68-8ce5-6cb491a8a757"},
			check:      func(c domain.Connection) bool { return c.UUID == "65cadc5d-e1d8-4b68-8ce5-6cb491a8a757" },
		},
		{
			name:       "trojan password",
			connection: domain.Connection{Protocol: "trojan", Host: "relay.example", Port: 443, TLS: &domain.TLSOptions{Enabled: true}},
			credential: domain.PrincipalCredential{Password: "per-user-password"},
			check:      func(c domain.Connection) bool { return c.Password == "per-user-password" },
		},
		{
			name:       "socks username and password",
			connection: domain.Connection{Protocol: "socks", Host: "relay.example", Port: 1080},
			credential: domain.PrincipalCredential{Username: "account-a", Password: "per-user-password"},
			check:      func(c domain.Connection) bool { return c.Username == "account-a" && c.Password == "per-user-password" },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := domain.ConnectionWithPrincipalCredential(tt.connection, tt.credential)
			if err != nil {
				t.Fatal(err)
			}
			if !tt.check(got) || got.Host != tt.connection.Host || got.Port != tt.connection.Port || got.TLS != tt.connection.TLS {
				t.Fatalf("credential projection changed dial settings or omitted the credential: %+v", got)
			}
		})
	}
}

func TestDestinationExceptionsRequireCanonicalBoundedCIDRs(t *testing.T) {
	for _, cidrs := range [][]string{{"0.0.0.0/0"}, {"::/0"}, {"127.0.0.1/8"}, {"localhost"}, {"127.0.0.1/32", "127.0.0.1/32"}} {
		if err := domain.ValidateDestinationPolicy(&domain.DestinationPolicy{AllowCIDRs: cidrs}); err == nil {
			t.Fatalf("invalid destination exceptions accepted: %v", cidrs)
		}
	}
	if err := domain.ValidateDestinationPolicy(&domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32", "::1/128"}}); err != nil {
		t.Fatal(err)
	}
}

func TestXrayFreedomOptionsAreBoundedAndRequireAnEffect(t *testing.T) {
	for _, options := range []*domain.XrayFreedomOptions{
		{},
		{ProxyProtocol: 3},
		{DomainStrategy: "surprise"},
	} {
		if err := domain.ValidateXrayFreedomOptions(options); err == nil {
			t.Fatalf("invalid Xray Freedom options accepted: %+v", options)
		}
	}
	for _, options := range []*domain.XrayFreedomOptions{
		{ProxyProtocol: 1},
		{ProxyProtocol: 2, DomainStrategy: "UseIPv6"},
		{DomainStrategy: "UseIPv4"},
	} {
		if err := domain.ValidateXrayFreedomOptions(options); err != nil {
			t.Fatalf("valid Xray Freedom options rejected: %+v: %v", options, err)
		}
	}
}

func TestManagedPrincipalListenerRemainsCredentialFree(t *testing.T) {
	endpoint := domain.ManagedEndpoint{
		ID: "entry", InstanceID: "core", Name: "Renamed public listener", Authentication: "principals",
		Connection: domain.Connection{Host: "0.0.0.0", Port: 443, Protocol: "vless", TLS: &domain.TLSOptions{Enabled: true, ServerName: "entry.example.com"}},
	}
	if err := domain.ValidateManagedEndpoint(endpoint); err != nil {
		t.Fatalf("credential-free principal listener: %v", err)
	}
	for _, field := range []string{"uuid", "flow", "username", "password", "method", "protocol"} {
		t.Run(field, func(t *testing.T) {
			invalid := endpoint
			switch field {
			case "uuid":
				invalid.Connection.UUID = "00000000-0000-4000-8000-000000000001"
			case "flow":
				invalid.Connection.Flow = "xtls-rprx-vision"
			case "username":
				invalid.Connection.Username = "shared"
			case "password":
				invalid.Connection.Password = "fixture"
			case "method":
				invalid.Connection.Method = "aes-128-gcm"
			case "protocol":
				invalid.Connection.Protocol = "socks"
			}
			if err := domain.ValidateManagedEndpoint(invalid); err == nil {
				t.Fatalf("principal listener accepted shared credential or non-VLESS protocol: %s", field)
			}
		})
	}
	endpoint.Authentication = ""
	if err := domain.ValidateManagedEndpoint(endpoint); err == nil {
		t.Fatal("legacy VLESS listener accepted without a UUID")
	}
	endpoint.Connection.UUID = "00000000-0000-4000-8000-000000000001"
	if err := domain.ValidateManagedEndpoint(endpoint); err == nil || !strings.Contains(err.Error(), "assigned to individual users") {
		t.Fatalf("legacy VLESS listener with fixed UUID was not rejected: %v", err)
	}
}

func TestPrincipalProjectionRejectsListenerRequestHeaders(t *testing.T) {
	listener := domain.ManagedEndpoint{ID: "entry", Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 443, Transport: &domain.TransportOptions{Type: "ws", Headers: map[string]string{"Authorization": "synthetic-header-secret"}}}}
	route := domain.PublishedRoute{ID: "route", Path: domain.RoutePath{Entry: "entry"}, PublicHost: "public.example", PublicPort: 443}
	principal := domain.ServerPrincipal{RouteID: "route", Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"}}
	if _, err := domain.PublicPrincipalConnection(route, listener, principal); err == nil {
		t.Fatal("unsupported listener request header projected into principal connection")
	}
}

func TestPrincipalProjectionPreservesHysteria2GeckoParameters(t *testing.T) {
	obfs := domain.ObfuscationOptions{Type: "gecko", Password: "fixture-obfs", MinPacketSize: 600, MaxPacketSize: 1100}
	listener := domain.ManagedEndpoint{ID: "entry", Authentication: "principals", Connection: domain.Connection{
		Protocol: "hysteria2", Host: "127.0.0.1", Port: 8443, TLS: &domain.TLSOptions{Enabled: true},
		Hysteria2: &domain.Hysteria2Options{Obfs: &obfs},
	}}
	route := domain.PublishedRoute{ID: "route", Path: domain.RoutePath{Entry: "entry"}, PublicHost: "public.example", PublicPort: 443}
	principal := domain.ServerPrincipal{RouteID: "route", Credential: domain.PrincipalCredential{Password: "fixture-user-password"}}
	projected, err := domain.PublicPrincipalConnection(route, listener, principal)
	if err != nil {
		t.Fatal(err)
	}
	if projected.Host != route.PublicHost || projected.Port != route.PublicPort || projected.Password != principal.Credential.Password ||
		projected.Hysteria2 == nil || projected.Hysteria2.Obfs == nil || *projected.Hysteria2.Obfs != obfs {
		t.Fatal("projection lost the public address, user credential, or Gecko settings")
	}
}

func TestPrincipalProjectionUsesTLSFallbackIngressForChildShareLink(t *testing.T) {
	child := domain.ManagedEndpoint{ID: "child", Authentication: "principals", Connection: domain.Connection{
		Protocol: "vless", Host: "127.0.0.2", Port: 8443,
	}}
	ingress := domain.ManagedEndpoint{ID: "ingress", FallbackListenerID: child.ID, Connection: domain.Connection{
		Protocol: "vless", Host: "0.0.0.0", Port: 443,
		TLS: &domain.TLSOptions{Enabled: true, ServerName: "edge.example", ALPN: []string{"http/1.1"}},
	}}
	route := domain.PublishedRoute{ID: "route", Path: domain.RoutePath{Entry: child.ID}, PublicHost: "public.example", PublicPort: 443}
	principal := domain.ServerPrincipal{RouteID: route.ID, Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"}}
	projected, err := domain.PublicPrincipalConnectionForPrograms(route, child, []domain.ServerProgram{{Listener: ingress}}, principal)
	if err != nil {
		t.Fatal(err)
	}
	if projected.Host != route.PublicHost || projected.Port != route.PublicPort || projected.TLS == nil || !projected.TLS.Enabled ||
		projected.TLS.ServerName != "edge.example" || projected.UUID != principal.Credential.UUID {
		t.Fatalf("share link did not combine public address, ingress TLS and child credential: %+v", projected)
	}
}

func TestPrincipalProjectionUsesRuleFallbackSelectorsForChildShareLink(t *testing.T) {
	child := domain.ManagedEndpoint{ID: "child", Authentication: "principals", Connection: domain.Connection{
		Protocol: "vless", Host: "127.0.0.2", Port: 8443, UUID: "ignored",
		Transport: &domain.TransportOptions{Type: "ws", Path: "/old"},
	}}
	ingress := domain.ManagedEndpoint{ID: "ingress", Connection: domain.Connection{
		Protocol: "vless", Host: "0.0.0.0", Port: 443,
		TLS: &domain.TLSOptions{Enabled: true, ServerName: "default.example", ALPN: []string{"h2", "http/1.1"}},
	}, Fallbacks: []domain.ListenerFallback{{
		TargetListenerID: child.ID, ServerName: "child.example", ALPN: "http/1.1", Path: "/child",
	}}}
	route := domain.PublishedRoute{ID: "route", Path: domain.RoutePath{Entry: child.ID}, PublicHost: "public.example", PublicPort: 443}
	principal := domain.ServerPrincipal{RouteID: route.ID, Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"}}
	projected, err := domain.PublicPrincipalConnectionForPrograms(route, child, []domain.ServerProgram{{Listener: ingress}}, principal)
	if err != nil {
		t.Fatal(err)
	}
	if projected.Host != route.PublicHost || projected.Port != route.PublicPort || projected.TLS == nil ||
		projected.TLS.ServerName != "child.example" || len(projected.TLS.ALPN) != 1 || projected.TLS.ALPN[0] != "http/1.1" ||
		projected.Transport == nil || projected.Transport.Path != "/child" || projected.UUID != principal.Credential.UUID {
		t.Fatalf("client link did not follow the selected fallback rule: %+v", projected)
	}
	child.Connection.Transport = nil
	if _, err := domain.PublicPrincipalConnectionForPrograms(route, child, []domain.ServerProgram{{Listener: ingress}}, principal); err == nil {
		t.Fatal("fallback path was silently omitted from a raw TCP client connection")
	}
	child.Connection.Transport = &domain.TransportOptions{Type: "tcp", TCPHTTPHeader: true, TCPHTTPPath: "/old"}
	projected, err = domain.PublicPrincipalConnectionForPrograms(route, child, []domain.ServerProgram{{Listener: ingress}}, principal)
	if err != nil || projected.Transport == nil || projected.Transport.TCPHTTPPath != "/child" {
		t.Fatalf("fallback path was not applied to a TCP HTTP-header transport: %+v %v", projected, err)
	}
}

func TestPrincipalProjectionRejectsAmbiguousRuleFallbackSelectors(t *testing.T) {
	child := domain.ManagedEndpoint{ID: "child", Authentication: "principals", Connection: domain.Connection{
		Protocol: "vless", Host: "127.0.0.2", Port: 8443,
	}}
	ingress := domain.ManagedEndpoint{ID: "ingress", Connection: domain.Connection{
		Protocol: "vless", Host: "0.0.0.0", Port: 443,
		TLS: &domain.TLSOptions{Enabled: true, ALPN: []string{"http/1.1"}},
	}, Fallbacks: []domain.ListenerFallback{
		{TargetListenerID: child.ID, ServerName: "one.example"},
		{TargetListenerID: child.ID, ServerName: "two.example"},
	}}
	route := domain.PublishedRoute{ID: "route", Path: domain.RoutePath{Entry: child.ID}, PublicHost: "public.example", PublicPort: 443}
	principal := domain.ServerPrincipal{RouteID: route.ID, Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"}}
	if _, err := domain.PublicPrincipalConnectionForPrograms(route, child, []domain.ServerProgram{{Listener: ingress}}, principal); err == nil {
		t.Fatal("multiple fallback selector variants were projected as one client connection")
	}
}
