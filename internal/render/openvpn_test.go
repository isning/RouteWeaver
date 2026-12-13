package render_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
)

func TestOpenVPNClientEndpointIsSharedAcrossSingBoxListeners(t *testing.T) {
	boolValue := func(value bool) *bool { return &value }
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	first := &ir.Programs[0]
	first.Egress = nil
	first.Connectors = []domain.ServerConnector{{
		ID: "vpn", Connection: domain.Connection{Protocol: "openvpn", Host: "vpn.example", Port: 1194, Username: "demo", Password: "synthetic-only"},
		OpenVPN:    &domain.OpenVPNClientOptions{Mode: "tls", Network: "udp", Topology: "subnet", Address: []string{"10.8.0.2/24"}, Servers: []domain.OpenVPNRemote{{Server: "backup.example", ServerPort: 1195, Network: "tcp"}}, RemoteRandom: boolValue(true), BindAddressNoPort: boolValue(true), NetworkStrategy: "default", TCPMultiPath: boolValue(true), UDPMapping: "endpoint_independent", DomainResolver: &domain.OpenVPNDomainResolver{Server: "rw-system-dns"}, TLS: &domain.OpenVPNClientTLS{ServerName: "vpn.example", PeerFingerprint: []string{strings.Repeat("a", 64)}}},
		OpenVPNDNS: &domain.OpenVPNDNSOptions{Enabled: true, UseAsDefault: true, AcceptDefaultResolvers: boolValue(true), AcceptSearchDomain: boolValue(true)},
	}}
	first.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "vpn"}
	second := *first
	second.Listener.ID = "second"
	second.Listener.Connection.Port++
	ir.Programs = append(ir.Programs, second)

	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	content := artifacts[0].Content
	var config map[string]json.RawMessage
	if err := json.Unmarshal([]byte(content), &config); err != nil {
		t.Fatal(err)
	}
	var endpoints []map[string]any
	if err := json.Unmarshal(config["endpoints"], &endpoints); err != nil {
		t.Fatal(err)
	}
	if len(endpoints) != 1 || endpoints[0]["type"] != "openvpn-client" || endpoints[0]["tag"] != "rw-openvpn-vpn" || endpoints[0]["username"] != "demo" || endpoints[0]["bind_address_no_port"] != true || endpoints[0]["tcp_multi_path"] != true || endpoints[0]["remote_random"] != true || len(endpoints[0]["servers"].([]any)) != 2 {
		t.Fatalf("unexpected OpenVPN endpoint: %#v", endpoints)
	}
	var dns struct {
		Final   string           `json:"final"`
		Servers []map[string]any `json:"servers"`
	}
	if err := json.Unmarshal(config["dns"], &dns); err != nil {
		t.Fatal(err)
	}
	if dns.Final != "rw-openvpn-dns-vpn" || len(dns.Servers) != 2 || dns.Servers[1]["type"] != "openvpn" || dns.Servers[1]["endpoint"] != "rw-openvpn-vpn" {
		t.Fatalf("expected pushed DNS server to follow the shared endpoint: %#v", dns)
	}
	if strings.Count(content, `"outbound": "rw-openvpn-vpn"`) < 2 || !strings.Contains(content, `"entry"`) || !strings.Contains(content, `"second"`) {
		t.Fatalf("expected both listeners to route through the shared endpoint: %s", content)
	}
	if !strings.Contains(content, `"password": "synthetic-only"`) {
		t.Fatal("endpoint credential was not rendered")
	}

	t.Run("native", func(t *testing.T) {
		nativeManagedServerTargets()[1].checkArtifacts(t, artifacts)
	})
}

func TestOpenVPNClientProfileRendersEndpointAndPushedDNS(t *testing.T) {
	boolValue := func(value bool) *bool { return &value }
	routeMetric := 42
	pingRestartDisabled, renegotiateDisabled := true, true
	staticChallengeEcho := false
	renegotiateBytes, renegotiatePackets := uint64(1048576), uint64(1000)
	exitNotify := uint32(2)
	fragment := uint32(1300)
	replayWindow := uint32(128)
	acceptResolvers := true
	acceptSearch := true
	profile := domain.ClientProfileIR{
		SchemaVersion: "1.0", ID: "openvpn-client-profile", OwnerID: "owner", Revision: "1", Name: "OpenVPN client",
		Endpoints: []domain.ClientEndpoint{{
			ID: "vpn", Name: "VPN", OwnerID: "owner", Origin: "imported",
			Connection: domain.Connection{Protocol: "openvpn", Host: "vpn.example", Port: 1194, Username: "fixture-user", Password: "synthetic-openvpn-password"},
			OpenVPN: &domain.OpenVPNClientOptions{Mode: "tls", Network: "udp", TLS: &domain.OpenVPNClientTLS{
				ServerName: "vpn.example", PeerFingerprint: []string{strings.Repeat("a", 64)},
				RemoteCertificateKU: []string{"a0"}, RemoteCertificateEKU: "server",
				CertificateProfile: "preferred", Cipher: "ECDHE-RSA-AES128-GCM-SHA256", Groups: "X25519:SECP256R1",
				ControlWrap: &domain.OpenVPNControlWrap{Type: "tls_crypt_v2", Key: []string{"fixture-control-key"}},
			}, PullFilters: []domain.OpenVPNPullFilter{{Action: "ignore", Text: "route 10.0.0.0 255.0.0.0"}, {Action: "reject", Text: "dhcp-option DOMAIN"}},
				RouteNoPull: boolValue(true), RouteGateway: "10.8.0.1", RouteMetric: &routeMetric,
				Routes:       []string{"10.9.0.0/16", "2001:db8::/32"},
				PingInterval: "15s", PingRestartDisabled: &pingRestartDisabled, RenegotiateDisabled: &renegotiateDisabled,
				RenegotiateBytes: &renegotiateBytes, RenegotiatePackets: &renegotiatePackets, TLSTimeout: "3s",
				HandshakeWindow: "60s", ExplicitExitNotify: &exitNotify,
				AuthRetry: "interact", StaticChallenge: "Enter OTP", StaticChallengeEcho: &staticChallengeEcho,
				DataCiphersFallback: "AES-128-CBC", Fragment: &fragment, ReplayWindow: &replayWindow,
				ReplayWindowTime: "30s", Compression: "stub-v2", CompressionLZO: "no", AllowCompression: "no",
				RedirectGateway: boolValue(true), RedirectGatewayFlags: []string{"def1", "bypass-dhcp"},
				RedirectPrivate: boolValue(true), BlockIPv6: boolValue(true)},
			OpenVPNDNS: &domain.OpenVPNDNSOptions{Enabled: true, UseAsDefault: true, AcceptDefaultResolvers: &acceptResolvers, AcceptSearchDomain: &acceptSearch},
		}},
		DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "vpn"},
	}
	result, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Outbounds []map[string]any `json:"outbounds"`
		Endpoints []map[string]any `json:"endpoints"`
		DNS       struct {
			Final   string           `json:"final"`
			Servers []map[string]any `json:"servers"`
		} `json:"dns"`
	}
	if err := json.Unmarshal([]byte(result.Artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Endpoints) != 1 || config.Endpoints[0]["type"] != "openvpn-client" || config.Endpoints[0]["username"] != "fixture-user" || config.Endpoints[0]["password"] != "synthetic-openvpn-password" {
		t.Fatalf("OpenVPN client endpoint was not preserved in client profile: %#v", config.Endpoints)
	}
	if config.DNS.Final != "rw-openvpn-dns-vpn" || len(config.DNS.Servers) != 1 || config.DNS.Servers[0]["endpoint"] != "VPN" || config.DNS.Servers[0]["accept_default_resolvers"] != true || config.DNS.Servers[0]["accept_search_domain"] != true {
		t.Fatalf("OpenVPN pushed DNS was not preserved: %#v", config.DNS)
	}
	parsed, err := importer.Parse(importer.Request{Data: []byte(result.Artifacts[0].Content), Format: "sing-box", SourceID: "openvpn-roundtrip", SourceName: "OpenVPN", SnapshotID: "one", OwnerID: "owner"})
	if err != nil || !parsed.Complete || len(parsed.Snapshot.Endpoints) != 1 {
		t.Fatalf("rendered OpenVPN profile could not be imported again: %v", err)
	}
	imported := parsed.Snapshot.Endpoints[0]
	if imported.Connection.Host != "vpn.example" || imported.Connection.Username != "fixture-user" || imported.OpenVPN == nil || imported.OpenVPN.Mode != "tls" || imported.OpenVPN.Network != "udp" || imported.OpenVPN.TLS == nil || imported.OpenVPN.TLS.ServerName != "vpn.example" || len(imported.OpenVPN.TLS.PeerFingerprint) != 1 || imported.OpenVPN.TLS.PeerFingerprint[0] != strings.Repeat("a", 64) || imported.OpenVPN.TLS.RemoteCertificateEKU != "server" || len(imported.OpenVPN.TLS.RemoteCertificateKU) != 1 || imported.OpenVPN.TLS.RemoteCertificateKU[0] != "a0" || imported.OpenVPN.TLS.CertificateProfile != "preferred" || imported.OpenVPN.TLS.Cipher != "ECDHE-RSA-AES128-GCM-SHA256" || imported.OpenVPN.TLS.Groups != "X25519:SECP256R1" || imported.OpenVPN.TLS.ControlWrap == nil || imported.OpenVPN.TLS.ControlWrap.Type != "tls_crypt_v2" || imported.OpenVPN.TLS.ControlWrap.Key[0] != "fixture-control-key" || len(imported.OpenVPN.PullFilters) != 2 || imported.OpenVPN.PullFilters[0] != (domain.OpenVPNPullFilter{Action: "ignore", Text: "route 10.0.0.0 255.0.0.0"}) || imported.OpenVPN.PullFilters[1] != (domain.OpenVPNPullFilter{Action: "reject", Text: "dhcp-option DOMAIN"}) || imported.OpenVPN.RouteNoPull == nil || !*imported.OpenVPN.RouteNoPull || imported.OpenVPN.RouteGateway != "10.8.0.1" || imported.OpenVPN.RouteMetric == nil || *imported.OpenVPN.RouteMetric != 42 || imported.OpenVPN.RedirectGateway == nil || !*imported.OpenVPN.RedirectGateway || strings.Join(imported.OpenVPN.RedirectGatewayFlags, " ") != "def1 bypass-dhcp" || imported.OpenVPN.RedirectPrivate == nil || !*imported.OpenVPN.RedirectPrivate || imported.OpenVPN.BlockIPv6 == nil || !*imported.OpenVPN.BlockIPv6 || strings.Join(imported.OpenVPN.Routes, ",") != "10.9.0.0/16,2001:db8::/32" || imported.OpenVPNDNS == nil || !imported.OpenVPNDNS.UseAsDefault {
		t.Fatalf("OpenVPN client profile roundtrip lost endpoint settings: %+v", imported)
	}
	if imported.OpenVPN.PingInterval != "15s" || imported.OpenVPN.PingRestartDisabled == nil || !*imported.OpenVPN.PingRestartDisabled || imported.OpenVPN.RenegotiateDisabled == nil || !*imported.OpenVPN.RenegotiateDisabled || imported.OpenVPN.RenegotiateBytes == nil || *imported.OpenVPN.RenegotiateBytes != renegotiateBytes || imported.OpenVPN.RenegotiatePackets == nil || *imported.OpenVPN.RenegotiatePackets != renegotiatePackets || imported.OpenVPN.TLSTimeout != "3s" || imported.OpenVPN.HandshakeWindow != "60s" || imported.OpenVPN.ExplicitExitNotify == nil || *imported.OpenVPN.ExplicitExitNotify != exitNotify {
		t.Fatalf("OpenVPN timer settings were not preserved: %+v", imported.OpenVPN)
	}
	if imported.OpenVPN.AuthRetry != "interact" || imported.OpenVPN.StaticChallenge != "Enter OTP" || imported.OpenVPN.StaticChallengeEcho == nil || *imported.OpenVPN.StaticChallengeEcho {
		t.Fatalf("OpenVPN interactive authentication settings were not preserved: %+v", imported.OpenVPN)
	}
	if imported.OpenVPN.DataCiphersFallback != "AES-128-CBC" || imported.OpenVPN.Fragment == nil || *imported.OpenVPN.Fragment != fragment || imported.OpenVPN.ReplayWindow == nil || *imported.OpenVPN.ReplayWindow != replayWindow || imported.OpenVPN.ReplayWindowTime != "30s" || imported.OpenVPN.Compression != "stub-v2" || imported.OpenVPN.CompressionLZO != "no" || imported.OpenVPN.AllowCompression != "no" {
		t.Fatalf("OpenVPN data-channel settings were not preserved: %+v", imported.OpenVPN)
	}
	ovpn, err := render.RenderOpenVPNClientProfile(profile.Endpoints[0])
	if err != nil {
		t.Fatalf("OpenVPN peer fingerprint should be exportable: %v", err)
	}
	if binary := os.Getenv("ROUTEWEAVER_OPENVPN_BIN"); binary != "" {
		file := filepath.Join(t.TempDir(), "client.ovpn")
		if err := os.WriteFile(file, []byte(ovpn.Content), 0600); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.Command(binary, "--config", file, "--show-ciphers").CombinedOutput(); err != nil {
			t.Fatalf("OpenVPN rejected exported client profile: %v %s", err, output)
		}
	}
	wantFingerprint := strings.TrimSuffix(strings.Repeat("AA:", 32), ":")
	if !strings.Contains(ovpn.Content, "<peer-fingerprint>\n"+wantFingerprint+"\n</peer-fingerprint>") {
		t.Fatalf("OpenVPN export did not preserve peer fingerprint: %s", ovpn.Content)
	}
	for _, directive := range []string{"remote-cert-ku a0", "remote-cert-eku server", "tls-cert-profile preferred", "tls-cipher ECDHE-RSA-AES128-GCM-SHA256", "tls-groups X25519:SECP256R1", "<tls-crypt-v2>\nfixture-control-key\n</tls-crypt-v2>", "pull-filter ignore \"route 10.0.0.0 255.0.0.0\"", "pull-filter reject \"dhcp-option DOMAIN\"", "route-nopull", "route-gateway 10.8.0.1", "route-metric 42", "route 10.9.0.0 255.255.0.0", "route-ipv6 2001:db8::/32", "ping 15", "ping-restart 0", "reneg-sec 0", "reneg-bytes 1048576", "reneg-pkts 1000", "tls-timeout 3", "hand-window 60", "explicit-exit-notify 2", "auth-retry interact", "static-challenge \"Enter OTP\" 0", "data-ciphers-fallback AES-128-CBC", "fragment 1300", "replay-window 128 30", "compress stub-v2", "comp-lzo no", "allow-compression no", "redirect-gateway def1 bypass-dhcp", "redirect-private", "block-ipv6"} {
		if !strings.Contains(ovpn.Content, directive+"\n") {
			t.Fatalf("OpenVPN export dropped %q: %s", directive, ovpn.Content)
		}
	}
	ovpnImported, err := importer.Parse(importer.Request{Data: []byte(ovpn.Content), Format: "openvpn", SourceID: "ovpn-roundtrip", SourceName: "OpenVPN", SnapshotID: "two", OwnerID: "owner"})
	if err != nil || !ovpnImported.Complete || len(ovpnImported.Snapshot.Endpoints) != 1 {
		t.Fatalf("exported OpenVPN profile could not be imported again: %v", err)
	}
	ovpnTLS := ovpnImported.Snapshot.Endpoints[0].OpenVPN.TLS
	if got := ovpnTLS.PeerFingerprint; len(got) != 1 || got[0] != strings.Repeat("a", 64) || len(ovpnTLS.RemoteCertificateKU) != 1 || ovpnTLS.RemoteCertificateKU[0] != "a0" || ovpnTLS.RemoteCertificateEKU != "server" || ovpnTLS.CertificateProfile != "preferred" || ovpnTLS.Cipher != "ECDHE-RSA-AES128-GCM-SHA256" || ovpnTLS.Groups != "X25519:SECP256R1" {
		t.Fatalf("OpenVPN import did not retain TLS constraints: %+v", ovpnTLS)
	}
	invalidEndpoint := profile.Endpoints[0]
	invalidOptions := *invalidEndpoint.OpenVPN
	invalidEndpoint.OpenVPN = &invalidOptions
	invalidOptions.PullFilters = []domain.OpenVPNPullFilter{{Action: "ignore", Text: "route 10.0.0.0\nremote attacker.example 443"}}
	if _, err := render.RenderOpenVPNClientProfile(invalidEndpoint); err == nil {
		t.Fatal("pull-filter directive allowed a line break")
	}
	invalidTLS := *invalidEndpoint.OpenVPN.TLS
	invalidEndpoint.OpenVPN.TLS = &invalidTLS
	invalidTLS.PeerFingerprint = []string{"not-a-sha256-fingerprint"}
	if _, err := render.RenderOpenVPNClientProfile(invalidEndpoint); err == nil {
		t.Fatal("invalid peer fingerprint was silently exported")
	}
	if binary := os.Getenv("ROUTEWEAVER_SINGBOX_BIN"); binary != "" {
		file := filepath.Join(t.TempDir(), "client.json")
		if err := os.WriteFile(file, []byte(result.Artifacts[0].Content), 0600); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.Command(binary, "check", "-c", file).CombinedOutput(); err != nil {
			t.Fatalf("sing-box rejected rendered OpenVPN client profile: %v %s", err, output)
		}
	}
}

func TestImportedOpenVPNStaticKeyRendersClientEndpoint(t *testing.T) {
	parsed, err := importer.Parse(importer.Request{
		Data:   []byte("client\ndev tun\nproto udp\nremote vpn.example 1194\nkey-direction 1\n<secret>\nfixture-static-key\n</secret>\n"),
		Format: "auto", SourceID: "static-source", SourceName: "Static VPN", SnapshotID: "one", OwnerID: "owner",
	})
	if err != nil || !parsed.Complete || len(parsed.Snapshot.Endpoints) != 1 {
		t.Fatalf("static-key OpenVPN profile import failed: %v", err)
	}
	endpoint := parsed.Snapshot.Endpoints[0]
	profile := domain.ClientProfileIR{
		SchemaVersion: "1.0", ID: "static-openvpn-profile", OwnerID: "owner", Revision: "1", Name: "Static OpenVPN",
		Endpoints: []domain.ClientEndpoint{endpoint}, DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: endpoint.ID},
	}
	result, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Endpoints []map[string]any `json:"endpoints"`
	}
	if err := json.Unmarshal([]byte(result.Artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Endpoints) != 1 || config.Endpoints[0]["type"] != "openvpn-client" || config.Endpoints[0]["mode"] != "static_key" || config.Endpoints[0]["key_direction"] != "client" {
		t.Fatalf("imported static-key settings were not rendered: %#v", config.Endpoints)
	}
	keys, ok := config.Endpoints[0]["static_key"].([]any)
	if !ok || len(keys) != 1 || keys[0] != "fixture-static-key" {
		t.Fatalf("imported static key was not rendered: %#v", config.Endpoints[0]["static_key"])
	}
	file, err := render.RenderOpenVPNClientProfile(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(file.Content, "<secret>\nfixture-static-key\n</secret>") || !strings.Contains(file.Content, "key-direction 1") {
		t.Fatalf("static-key endpoint was not exported to OpenVPN format: %s", file.Content)
	}
	staticWithFilter := endpoint
	staticOptions := *endpoint.OpenVPN
	staticWithFilter.OpenVPN = &staticOptions
	staticOptions.PullFilters = []domain.OpenVPNPullFilter{{Action: "ignore", Text: "route"}}
	if _, err := render.RenderOpenVPNClientProfile(staticWithFilter); err == nil {
		t.Fatal("static-key profile silently accepted a pull filter")
	}
	endpoint.Connection.Username, endpoint.Connection.Password = "user", "password"
	if _, err := render.RenderOpenVPNClientProfile(endpoint); err == nil {
		t.Fatal("static-key export silently dropped user credentials")
	}
}

func TestOpenVPNConnectorRequiresSingBoxEndpointModel(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}} {
		ir := serverIR(target.AdapterID, target.Version)
		program := &ir.Programs[0]
		program.Egress = nil
		program.Connectors = []domain.ServerConnector{{ID: "vpn", Connection: domain.Connection{Protocol: "openvpn", Host: "vpn.example", Port: 1194}, OpenVPN: &domain.OpenVPNClientOptions{}}}
		program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "vpn"}
		if _, err := render.DefaultServers().Render(ir); err == nil || !strings.Contains(err.Error(), "sing-box") {
			t.Fatalf("expected explicit unsupported target error for %s %s, got %v", target.AdapterID, target.Version, err)
		}
	}
}
