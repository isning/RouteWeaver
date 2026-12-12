package domain_test

import (
	"strings"
	"testing"

	"routeweaver/internal/domain"
)

func TestEndpointIngressResolutionAndEdgeTLSProjection(t *testing.T) {
	originWS := domain.ManagedEndpoint{
		ID:             "ep-ws-origin",
		Name:           "US WS Origin",
		InstanceID:     "core-us",
		Authentication: "principals",
		Connection: domain.Connection{
			Protocol: "vless",
			Host:     "127.0.0.1",
			Port:     18080,
			Transport: &domain.TransportOptions{
				Type: "ws",
				Path: "/ws",
			},
		},
		Ingresses: []domain.EndpointIngress{
			{
				ID:            "cf-cdn",
				Name:          "Cloudflare CDN",
				Host:          "cdn.example.com",
				Port:          443,
				TLSMode:       domain.IngressTLSModeEdge,
				ServerName:    "sni.example.com",
				TransportHost: "ws-host.example.com",
			},
		},
	}

	// Loopback bind on a remote server suppresses the unreachable default direct ingress
	// and auto-selects the sole custom CDN ingress when ingressId is omitted.
	ingresses := domain.ListEffectiveEndpointIngresses(originWS, "198.51.100.10")
	if len(ingresses) != 1 || ingresses[0].ID != "cf-cdn" || ingresses[0].Builtin {
		t.Fatalf("expected sole custom ingress on remote loopback listener, got %+v", ingresses)
	}

	conn, resolved, err := domain.ResolveEndpointIngressConnection(originWS, "198.51.100.10", "")
	if err != nil {
		t.Fatalf("unexpected resolve error: %v", err)
	}
	if resolved.ID != "cf-cdn" || conn.Host != "cdn.example.com" || conn.Port != 443 {
		t.Fatalf("unexpected resolved host/port: %+v %+v", resolved, conn)
	}
	if conn.TLS == nil || !conn.TLS.Enabled || conn.TLS.ServerName != "sni.example.com" {
		t.Fatalf("expected edge TLS with SNI override, got %+v", conn.TLS)
	}
	if conn.Transport == nil || conn.Transport.Host != "ws-host.example.com" {
		t.Fatalf("expected transportHost override, got %+v", conn.Transport)
	}

	// PublicPrincipalConnectionForPrograms must project the exact EdgeTLS + SNI + Host header
	// for client subscriptions while keeping originWS.Connection unencrypted.
	fp := domain.ForwardingPath{
		ID:         "path-ws-cdn",
		Name:       "US WS CDN",
		Enabled:    true,
		Exposure:   domain.ForwardingPathExposurePublic,
		PublicHost: conn.Host,
		PublicPort: conn.Port,
		Hops: []domain.ForwardingPathHop{{
			Kind:       domain.PublishedHopManaged,
			EndpointID: originWS.ID,
			IngressID:  resolved.ID,
		}},
	}
	route := fp.ToPublishedRoute()
	if err := domain.ValidatePublishedEntrySecurity(route, conn); err != nil {
		t.Fatalf("edge TLS ingress should satisfy public VLESS security: %v", err)
	}
	principal := domain.ServerPrincipal{
		SubjectID:         "sub-1",
		AccountID:         "alice",
		RouteID:           route.ID,
		CredentialVersion: "v1",
		Credential:        domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000123"},
	}
	projectedClient, err := domain.PublicPrincipalConnectionForPrograms(route, originWS, []domain.ServerProgram{{Listener: originWS}}, principal)
	if err != nil {
		t.Fatalf("PublicPrincipalConnectionForPrograms failed: %v", err)
	}
	if projectedClient.Host != "cdn.example.com" || projectedClient.Port != 443 ||
		projectedClient.TLS == nil || !projectedClient.TLS.Enabled || projectedClient.TLS.ServerName != "sni.example.com" ||
		projectedClient.Transport == nil || projectedClient.Transport.Host != "ws-host.example.com" {
		t.Fatalf("unexpected projected client connection: %+v", projectedClient)
	}
}

func TestEndpointIngressValidationRules(t *testing.T) {
	// Reject edge TLS on QUIC-native Hysteria2.
	hy2 := domain.ManagedEndpoint{
		ID:             "ep-hy2",
		Name:           "HY2",
		InstanceID:     "core-us",
		Authentication: "principals",
		Connection: domain.Connection{
			Protocol: "hysteria2",
			Host:     "0.0.0.0",
			Port:     37480,
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "hy2.example.com"},
		},
		Ingresses: []domain.EndpointIngress{{
			ID:      "bad-edge",
			Host:    "cdn.example.com",
			Port:    443,
			TLSMode: domain.IngressTLSModeEdge,
		}},
	}
	if err := domain.ValidateManagedEndpoint(hy2); err == nil {
		t.Fatal("expected edge TLS on hysteria2 listener to be rejected")
	}

	// Reject reserved "default" ID in custom ingresses.
	hy2.Ingresses = []domain.EndpointIngress{{ID: "default", Host: "a.example.com"}}
	if err := domain.ValidateManagedEndpoint(hy2); err == nil {
		t.Fatal("expected reserved ingress id 'default' to be rejected")
	}

	// Reject DisableDefaultIngress with zero custom ingresses.
	hy2.Ingresses = nil
	hy2.DisableDefaultIngress = true
	if err := domain.ValidateManagedEndpoint(hy2); err == nil {
		t.Fatal("expected DisableDefaultIngress without custom ingresses to be rejected")
	}
}

func TestEndpointIngressEdgeTLSProtocolAllowlist(t *testing.T) {
	disallowed := []string{"shadowsocks", "socks", "snell", "hysteria", "hysteria2", "tuic", "mixed", "ssh"}
	for _, proto := range disallowed {
		prog := domain.ServerProgram{
			Instance: domain.CoreInstance{ID: "core-1", AdapterID: domain.ServerAdapterManagedSingBox, Version: domain.ManagedSingBoxVersion},
			Listener: domain.ManagedEndpoint{
				ID:             "ep-" + proto,
				InstanceID:     "core-1",
				Authentication: "principals",
				Connection:     domain.Connection{Protocol: proto, Host: "127.0.0.1", Port: 443},
				Ingresses: []domain.EndpointIngress{{
					ID:      "cdn",
					Host:    "cdn.example.com",
					Port:    443,
					TLSMode: domain.IngressTLSModeEdge,
				}},
			},
			TLS: &domain.ServerTLSOptions{CertificatePath: "cert.pem", KeyPath: "key.pem"},
		}
		if err := domain.ValidateServerListener(prog); err == nil {
			t.Errorf("expected edge TLS to be rejected for protocol %q", proto)
		}
	}
	allowed := []string{"vless", "vmess", "trojan", "http", "anytls", "naive"}
	for _, proto := range allowed {
		conn := domain.Connection{Protocol: proto, Host: "127.0.0.1", Port: 443}
		auth := "principals"
		if proto == "trojan" || proto == "anytls" || proto == "naive" {
			conn.TLS = &domain.TLSOptions{Enabled: true, ServerName: "example.com"}
		}
		adapterID := domain.ServerAdapterManagedSingBox
		prog := domain.ServerProgram{
			Instance: domain.CoreInstance{ID: "core-1", AdapterID: adapterID, Version: domain.ManagedSingBoxVersion},
			Listener: domain.ManagedEndpoint{
				ID:             "ep-" + proto,
				InstanceID:     "core-1",
				Authentication: auth,
				Connection:     conn,
				Ingresses: []domain.EndpointIngress{{
					ID:      "cdn",
					Host:    "cdn.example.com",
					Port:    443,
					TLSMode: domain.IngressTLSModeEdge,
				}},
			},
		}
		err := domain.ValidateServerListener(prog)
		if proto == "naive" {
			if err != nil && strings.Contains(err.Error(), "edge TLS termination") {
				t.Errorf("expected edge TLS to be allowed for protocol %q, got %v", proto, err)
			}
		} else if err != nil {
			t.Errorf("expected edge TLS to be allowed for protocol %q, got %v", proto, err)
		}
	}
}
