package importer

import (
	"strings"
	"testing"
)

func TestOpenVPNInlineProfileImport(t *testing.T) {
	profile := `client
dev tun
proto udp
remote vpn.example 1194
remote backup.example tcp-client
auth-user-pass
remote-cert-tls server
<auth-user-pass>
alice
fixture-password
</auth-user-pass>
<ca>
-----BEGIN CERTIFICATE-----
fixture-ca
-----END CERTIFICATE-----
</ca>
<tls-auth>
fixture-control-key
</tls-auth>
key-direction 1
`
	result, err := Parse(Request{SourceID: "source", SourceName: "VPN", OwnerID: "owner", SnapshotID: "snapshot", Format: "auto", Data: []byte(profile)})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Snapshot.Endpoints) != 1 {
		t.Fatalf("got %d endpoints", len(result.Snapshot.Endpoints))
	}
	e := result.Snapshot.Endpoints[0]
	if e.Connection.Protocol != "openvpn" || e.Connection.Host != "vpn.example" || e.Connection.Port != 1194 || e.Connection.Username != "alice" || e.Connection.Password != "fixture-password" {
		t.Fatalf("unexpected connection: %#v", e.Connection)
	}
	if e.OpenVPN == nil || len(e.OpenVPN.Servers) != 1 || e.OpenVPN.Servers[0].Server != "backup.example" || e.OpenVPN.Servers[0].Network != "tcp" || e.OpenVPN.TLS == nil || e.OpenVPN.TLS.RemoteCertificateTLS != "server" || e.OpenVPN.TLS.ControlWrap == nil || e.OpenVPN.TLS.ControlWrap.Type != "tls_auth" || e.OpenVPN.TLS.ControlWrap.Direction != "client" {
		t.Fatalf("OpenVPN options not retained: %#v", e.OpenVPN)
	}
	if !strings.Contains(e.OpenVPN.TLS.Certificate[0], "fixture-ca") {
		t.Fatal("inline CA certificate was not retained")
	}
}

func TestOpenVPNInlineTLSCryptV2Import(t *testing.T) {
	profile := `client
dev tun
proto udp
remote vpn.example 1194
<tls-crypt-v2>
fixture-control-key
</tls-crypt-v2>
`
	result, err := Parse(Request{SourceID: "source", SourceName: "VPN", OwnerID: "owner", SnapshotID: "snapshot", Format: "openvpn", Data: []byte(profile)})
	if err != nil || !result.Complete || len(result.Snapshot.Endpoints) != 1 {
		t.Fatalf("TLS-crypt-v2 profile import failed: %v", err)
	}
	wrap := result.Snapshot.Endpoints[0].OpenVPN.TLS.ControlWrap
	if wrap == nil || wrap.Type != "tls_crypt_v2" || len(wrap.Key) != 1 || wrap.Key[0] != "fixture-control-key" {
		t.Fatalf("TLS-crypt-v2 settings were not retained: %+v", wrap)
	}
	if _, err := Parse(Request{SourceID: "source", OwnerID: "owner", SnapshotID: "bad-direction", Format: "openvpn", Data: []byte(profile + "key-direction 1\n")}); err == nil || !strings.Contains(err.Error(), "key-direction requires tls-auth") {
		t.Fatalf("tls-crypt-v2 incorrectly accepted key-direction: %v", err)
	}
}

func TestOpenVPNImportRejectsUnsupportedDirective(t *testing.T) {
	_, err := Parse(Request{SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot", Format: "openvpn", Data: []byte("client\nremote vpn.example 1194\nredirect-gateway def1\nunsupported-option value\n")})
	if err == nil || !strings.Contains(err.Error(), "unsupported OpenVPN directive") {
		t.Fatalf("expected unsupported directive error, got %v", err)
	}
}

func TestOpenVPNRoutesNormalizeIPv4AndIPv6Prefixes(t *testing.T) {
	profile := "client\nproto udp\nremote vpn.example 1194\nroute 10.9.4.7 255.255.0.0\nroute 192.0.2.10\nroute-ipv6 2001:db8:1::1234/48\n"
	result, err := Parse(Request{SourceID: "source", OwnerID: "owner", SnapshotID: "routes", Format: "openvpn", Data: []byte(profile)})
	if err != nil || !result.Complete || len(result.Snapshot.Endpoints) != 1 {
		t.Fatalf("OpenVPN routes failed to import: %v", err)
	}
	got := result.Snapshot.Endpoints[0].OpenVPN.Routes
	want := []string{"10.9.0.0/16", "192.0.2.10/32", "2001:db8:1::/48"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("routes = %v, want %v", got, want)
	}
}

func TestOpenVPNRoutesRejectPerRouteGatewayAndMetric(t *testing.T) {
	for _, route := range []string{"route 10.0.0.0 255.0.0.0 vpn_gateway", "route-ipv6 2001:db8::/32 vpn_gateway 10"} {
		profile := "client\nproto udp\nremote vpn.example 1194\n" + route + "\n"
		if _, err := Parse(Request{SourceID: "source", OwnerID: "owner", SnapshotID: "unsupported-route", Format: "openvpn", Data: []byte(profile)}); err == nil || !strings.Contains(err.Error(), "unsupported route") && !strings.Contains(err.Error(), "not represented") {
			t.Fatalf("route override %q was not explicitly rejected: %v", route, err)
		}
	}
}

func TestOpenVPNImportRejectsNonIPRouteGateway(t *testing.T) {
	profile := "client\nproto udp\nremote vpn.example 1194\nroute-gateway vpn_gateway\n"
	if _, err := Parse(Request{SourceID: "source", OwnerID: "owner", SnapshotID: "invalid-gateway", Format: "openvpn", Data: []byte(profile)}); err == nil || !strings.Contains(err.Error(), "route-gateway requires an IPv4 address") {
		t.Fatalf("non-IP route gateway was not rejected: %v", err)
	}
}

func TestOpenVPNInlineStaticKeyImport(t *testing.T) {
	profile := `client
dev tun
proto udp
remote vpn.example 1194
key-direction 1
<secret>
fixture-static-key
</secret>
`
	result, err := Parse(Request{SourceID: "source", SourceName: "VPN", OwnerID: "owner", SnapshotID: "snapshot", Format: "openvpn", Data: []byte(profile)})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Snapshot.Endpoints) != 1 {
		t.Fatalf("got %d endpoints", len(result.Snapshot.Endpoints))
	}
	endpoint := result.Snapshot.Endpoints[0]
	if endpoint.OpenVPN == nil || endpoint.OpenVPN.Mode != "static_key" || len(endpoint.OpenVPN.StaticKey) != 1 || endpoint.OpenVPN.StaticKey[0] != "fixture-static-key" || endpoint.OpenVPN.KeyDirection != "client" {
		t.Fatalf("static-key options were not retained: %#v", endpoint.OpenVPN)
	}
	if endpoint.Connection.Username != "" || endpoint.Connection.Password != "" {
		t.Fatal("static-key profile unexpectedly produced user credentials")
	}
}

func TestOpenVPNImportRejectsMixedStaticKeyAndTLS(t *testing.T) {
	profile := `client
dev tun
proto udp
remote vpn.example 1194
<secret>
fixture-static-key
</secret>
<ca>
fixture-certificate
</ca>
`
	_, err := Parse(Request{SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot", Format: "openvpn", Data: []byte(profile)})
	if err == nil || !strings.Contains(err.Error(), "static-key and TLS/authentication options cannot be combined") {
		t.Fatalf("expected mixed-mode rejection, got %v", err)
	}
}
