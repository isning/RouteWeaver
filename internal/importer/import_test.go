package importer

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func TestParseVLESSPreservesConnectionAndStableNameIdentity(t *testing.T) {
	req := Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "uri-list", Data: []byte("vless://00000000-0000-4000-8000-000000000001@proxy.example:443?type=ws&security=tls&sni=www.example.com&path=%2Fproxy&host=ws.example.com&alpn=h2%2Chttp%2F1.1#UK")}
	result, err := Parse(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Snapshot.Endpoints) != 1 {
		t.Fatal("missing endpoint")
	}
	e := result.Snapshot.Endpoints[0]
	if e.Name != "UK" || e.Connection.Protocol != "vless" || e.Connection.UUID != "00000000-0000-4000-8000-000000000001" || e.Connection.TLS.ServerName != "www.example.com" || e.Connection.Transport.Path != "/proxy" {
		t.Fatalf("lost fields: %s", e.ID)
	}
	req.SnapshotID = "snap2"
	req.Data = []byte(strings.Replace(string(req.Data), "#UK", "#Renamed", 1))
	next, err := Parse(req)
	if err != nil {
		t.Fatal(err)
	}
	if next.Snapshot.Endpoints[0].ID != e.ID {
		t.Fatal("rename changed identity")
	}
}

func TestParseMihomoExtractsNodesAndReportsOtherConfig(t *testing.T) {
	result, err := Parse(Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "mihomo", Data: []byte("proxies:\n  - name: UK\n    type: ss\n    server: proxy.example\n    port: 443\n    cipher: aes-128-gcm\n    password: fixture-only\nrules:\n  - MATCH,DIRECT\n")})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Complete || len(result.Snapshot.Endpoints) != 1 || len(result.Warnings) == 0 {
		t.Fatalf("missing import result or ignored-config warning")
	}
	if result.Snapshot.Endpoints[0].Connection.Password != "fixture-only" {
		t.Fatal("credential lost")
	}
	if len(result.Warnings) != 1 || strings.Join(result.Warnings[0].Sections, ",") != "路由规则" {
		t.Fatalf("Mihomo import did not identify the omitted section safely: %+v", result.Warnings)
	}
}
func TestParseSingBoxExtractsNodesNotInternalGroups(t *testing.T) {
	result, err := Parse(Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "sing-box", Data: []byte(`{"outbounds":[{"type":"socks","tag":"UK","server":"proxy.example","server_port":1080,"version":"5"},{"type":"direct","tag":"direct"}],"route":{"final":"UK"}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Snapshot.Endpoints) != 1 || len(result.Warnings) == 0 {
		t.Fatal("non-node export not identified")
	}
	if got := strings.Join(result.Warnings[0].Sections, ","); got != "路由" {
		t.Fatalf("sing-box diagnostic did not name the omitted route section: %q", got)
	}
}

func TestParseSingBoxReportsUnsupportedEndpoints(t *testing.T) {
	result, err := Parse(Request{
		SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot", Format: "sing-box",
		Data: []byte(`{"outbounds":[{"type":"direct","tag":"direct"}],"endpoints":[{"type":"tailscale","tag":"tailnet","auth_key":"must-not-leak"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, warning := range result.Warnings {
		if warning.Code == "non-connection-endpoint" {
			if warning.Index != 1 || strings.Contains(warning.Message, "must-not-leak") {
				t.Fatalf("invalid endpoint diagnostic: %+v", warning)
			}
			return
		}
	}
	t.Fatal("unsupported sing-box endpoint was omitted without a diagnostic")
}

func TestParseSingBoxImportsWireGuardEndpointAsClientNode(t *testing.T) {
	key := func(value string) string { return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(value, 32))) }
	data := []byte(`{"outbounds":[{"type":"direct","tag":"direct"}],"endpoints":[{"type":"wireguard","tag":"remote WG","system":false,"private_key":"` + key("a") + `","address":["10.64.0.2/32"],"peers":[{"address":"peer.example","port":51820,"public_key":"` + key("b") + `","pre_shared_key":"` + key("c") + `","allowed_ips":["0.0.0.0/0"],"persistent_keepalive_interval":25},{"address":"backup.example","port":51821,"public_key":"` + key("d") + `","allowed_ips":["::/0"]}]}]}`)
	result, err := Parse(Request{SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot", Format: "sing-box", Data: data})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Complete || len(result.Snapshot.Endpoints) != 1 || result.Snapshot.Endpoints[0].Name != "remote WG" {
		t.Fatalf("WireGuard endpoint was not imported: %+v", result)
	}
	endpoint := result.Snapshot.Endpoints[0]
	if endpoint.Connection.Protocol != "wireguard" || endpoint.Connection.Host != "peer.example" || endpoint.Connection.Port != 51820 || endpoint.WireGuard == nil || endpoint.WireGuard.PrivateKey != key("a") || len(endpoint.WireGuard.Peers) != 2 || endpoint.WireGuard.Peers[0].PreSharedKey != key("c") || endpoint.WireGuard.Peers[0].PersistentKeepaliveSeconds != 25 || endpoint.WireGuard.Peers[1].Endpoint != "backup.example:51821" || endpoint.WireGuard.Peers[1].PublicKey != key("d") || endpoint.WireGuard.Peers[1].AllowedIPs[0] != "::/0" {
		t.Fatalf("WireGuard import lost endpoint settings: %+v", endpoint)
	}
	for _, warning := range result.Warnings {
		if warning.Code == "non-connection-endpoint" {
			t.Fatal("supported WireGuard endpoint was reported as skipped")
		}
	}
	request := Request{SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot-2", Format: "sing-box", Previous: &result.Snapshot, Data: data}
	next, err := Parse(request)
	if err != nil || next.Snapshot.Endpoints[0].ID != endpoint.ID {
		t.Fatalf("unchanged WireGuard location did not keep its source identity: %v", err)
	}
}

func TestParseXrayFullConfigExtractsConnectionsAndReportsOmittedSettings(t *testing.T) {
	data := []byte(`{"log":{"loglevel":"warning"},"inbounds":[{"listen":"127.0.0.1","port":1080,"protocol":"socks"}],"outbounds":[{"tag":"direct","protocol":"freedom","settings":{}},{"tag":"us-node","protocol":"vless","settings":{"vnext":[{"address":"proxy.example","port":443,"users":[{"id":"00000000-0000-4000-8000-000000000001","encryption":"none"}]}]},"streamSettings":{"network":"tcp","security":"tls","tlsSettings":{"serverName":"tls.example"}}},{"tag":"blocked","protocol":"blackhole","settings":{}}],"routing":{"rules":[]},"dns":{"servers":[]}}`)
	result, err := Parse(Request{SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot", Format: "auto", Data: data})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Complete || len(result.Snapshot.Endpoints) != 1 {
		t.Fatalf("expected only the VLESS connection, got %+v", result.Snapshot.Endpoints)
	}
	got := result.Snapshot.Endpoints[0]
	if got.Name != "us-node" || got.Connection.Protocol != "vless" || got.Connection.UUID != "00000000-0000-4000-8000-000000000001" || got.Connection.TLS.ServerName != "tls.example" {
		t.Fatalf("Xray outbound fields were not preserved: %+v", got)
	}
	var extraction, omitted int
	for _, warning := range result.Warnings {
		switch warning.Code {
		case "connection-extraction":
			extraction++
		case "non-connection-xray-outbound":
			omitted++
			if warning.Index != 1 && warning.Index != 3 {
				t.Fatalf("diagnostic has wrong outbound index: %+v", warning)
			}
		}
	}
	if extraction != 1 || omitted != 2 {
		t.Fatalf("full-config omissions were not reported: %+v", result.Warnings)
	}
	for _, warning := range result.Warnings {
		if warning.Code == "connection-extraction" && strings.Join(warning.Sections, ",") != "DNS,入站,日志,路由" {
			t.Fatalf("Xray diagnostic did not identify known omitted sections: %+v", warning)
		}
	}
}

func TestParseXrayFullConfigExpandsVLESSServerAndUserAlternatives(t *testing.T) {
	data := []byte(`{"outbounds":[{"tag":"multi","protocol":"vless","settings":{"vnext":[{"address":"one.example","port":443,"users":[{"id":"00000000-0000-4000-8000-000000000001","encryption":"none","flow":"xtls-rprx-vision"},{"id":"00000000-0000-4000-8000-000000000002","encryption":"none"}]},{"address":"two.example","port":8443,"users":[{"id":"00000000-0000-4000-8000-000000000003","encryption":"none"}]}]},"streamSettings":{"network":"tcp","security":"tls","tlsSettings":{"serverName":"front.example","alpn":["h2"]}}}]}`)
	result, err := Parse(Request{SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot", Format: "xray-config", Data: data})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Snapshot.Endpoints) != 3 {
		t.Fatalf("expanded %d nodes, want three: %+v", len(result.Snapshot.Endpoints), result.Snapshot.Endpoints)
	}
	want := []struct {
		host, uuid, flow string
		port             int
	}{
		{"one.example", "00000000-0000-4000-8000-000000000001", "xtls-rprx-vision", 443},
		{"one.example", "00000000-0000-4000-8000-000000000002", "", 443},
		{"two.example", "00000000-0000-4000-8000-000000000003", "", 8443},
	}
	ids, names := map[string]bool{}, map[string]bool{}
	for i, endpoint := range result.Snapshot.Endpoints {
		if endpoint.Connection.Host != want[i].host || endpoint.Connection.Port != want[i].port || endpoint.Connection.UUID != want[i].uuid || endpoint.Connection.Flow != want[i].flow {
			t.Fatalf("alternative %d lost server/account fields: %+v", i+1, endpoint.Connection)
		}
		if endpoint.Connection.TLS == nil || endpoint.Connection.TLS.ServerName != "front.example" || len(endpoint.Connection.TLS.ALPN) != 1 || endpoint.Connection.TLS.ALPN[0] != "h2" {
			t.Fatalf("alternative %d lost shared TLS settings: %+v", i+1, endpoint.Connection.TLS)
		}
		if endpoint.Name == "" || names[endpoint.Name] || endpoint.ID == "" || ids[endpoint.ID] {
			t.Fatalf("alternatives need distinct display names and stable IDs: %+v", endpoint)
		}
		names[endpoint.Name], ids[endpoint.ID] = true, true
	}
	request := Request{SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot-2", Previous: &result.Snapshot, Format: "xray-config", Data: data}
	next, err := Parse(request)
	if err != nil {
		t.Fatal(err)
	}
	for i := range result.Snapshot.Endpoints {
		if next.Snapshot.Endpoints[i].ID != result.Snapshot.Endpoints[i].ID {
			t.Fatalf("alternative %d changed identity on reimport", i+1)
		}
	}
}

func TestParseXrayFullConfigExpandsVMessServerAlternatives(t *testing.T) {
	data := []byte(`{"outbounds":[{"tag":"vmess-pool","protocol":"vmess","settings":{"vnext":[{"address":"one.example","port":443,"users":[{"id":"00000000-0000-4000-8000-000000000001","security":"auto"}]},{"address":"two.example","port":8443,"users":[{"id":"00000000-0000-4000-8000-000000000002","security":"zero"}]}]}}]}`)
	result, err := Parse(Request{SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot", Format: "xray-config", Data: data})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Snapshot.Endpoints) != 2 {
		t.Fatalf("expanded %d VMess nodes, want two", len(result.Snapshot.Endpoints))
	}
	for i, endpoint := range result.Snapshot.Endpoints {
		if endpoint.Connection.Protocol != "vmess" || endpoint.Connection.Host != []string{"one.example", "two.example"}[i] || endpoint.Connection.UUID != []string{"00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"}[i] || endpoint.Connection.VMessSecurity != []string{"auto", "zero"}[i] {
			t.Fatalf("VMess alternative %d was not preserved: %+v", i+1, endpoint.Connection)
		}
	}
}

func TestParseXrayFullConfigExpandsProxyServerAlternatives(t *testing.T) {
	tests := []struct {
		name, protocol, settings, credentialField, wantProtocol string
	}{
		{"Trojan", "trojan", `{"servers":[{"address":"one.example","port":443,"password":"one-pass"},{"address":"two.example","port":8443,"password":"two-pass"}]}`, "password", "trojan"},
		{"Shadowsocks", "shadowsocks", `{"servers":[{"address":"one.example","port":443,"method":"aes-128-gcm","password":"one-pass"},{"address":"two.example","port":8443,"method":"aes-256-gcm","password":"two-pass"}]}`, "password", "shadowsocks"},
		{"HTTP", "http", `{"servers":[{"address":"one.example","port":8080,"users":[{"user":"one-user","pass":"one-pass"}]},{"address":"two.example","port":8081,"users":[{"user":"two-user","pass":"two-pass"}]}]}`, "username", "http"},
		{"SOCKS", "socks", `{"servers":[{"address":"one.example","port":1080,"users":[{"user":"one-user","pass":"one-pass"}]},{"address":"two.example","port":1081,"users":[{"user":"two-user","pass":"two-pass"}]}]}`, "username", "socks"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stream := ""
			if tc.protocol == "trojan" {
				stream = `,"streamSettings":{"network":"tcp","security":"tls","tlsSettings":{"serverName":"front.example"}}`
			}
			data := []byte(`{"outbounds":[{"tag":"` + tc.name + ` pool","protocol":"` + tc.protocol + `","settings":` + tc.settings + stream + `}]}`)
			result, err := Parse(Request{SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot", Format: "xray-config", Data: data})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Snapshot.Endpoints) != 2 {
				t.Fatalf("expanded %d nodes, want two", len(result.Snapshot.Endpoints))
			}
			for i, want := range []struct{ host, auth, password string }{{"one.example", "one-user", "one-pass"}, {"two.example", "two-user", "two-pass"}} {
				endpoint := result.Snapshot.Endpoints[i]
				if endpoint.Connection.Protocol != tc.wantProtocol || endpoint.Connection.Host != want.host || endpoint.Name == "" {
					t.Fatalf("server alternative %d was lost: %+v", i+1, endpoint)
				}
				if tc.credentialField == "username" {
					if endpoint.Connection.Username != want.auth || endpoint.Connection.Password != want.password {
						t.Fatalf("server alternative %d lost credentials: %+v", i+1, endpoint.Connection)
					}
				} else if endpoint.Connection.Password != want.password {
					t.Fatalf("server alternative %d lost password: %+v", i+1, endpoint.Connection)
				}
			}
		})
	}
}

func TestParseSingBoxHTTPAndQUICTransports(t *testing.T) {
	const base = `{"outbounds":[{"type":"vless","tag":"proxy","server":"proxy.example","server_port":443,"uuid":"00000000-0000-4000-8000-000000000001","tls":{"enabled":true},"transport":`
	for _, tc := range []struct {
		transport, kind, host string
		hostCount             int
	}{
		{`{"type":"http","host":["transport.example"],"path":"/proxy"}`, "http", "transport.example", 0},
		{`{"type":"http","host":["one.example","two.example"],"method":"PUT"}`, "http", "", 2},
		{`{"type":"quic"}`, "quic", "", 0},
	} {
		result, err := Parse(Request{SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot", Format: "sing-box", Data: []byte(base + tc.transport + `}]}`)})
		if err != nil || len(result.Snapshot.Endpoints) != 1 {
			t.Fatalf("expected one %s transport endpoint: %v", tc.kind, err)
		}
		transport := result.Snapshot.Endpoints[0].Connection.Transport
		if transport == nil || transport.Type != tc.kind || transport.Host != tc.host || len(transport.HTTPHosts) != tc.hostCount || tc.hostCount == 2 && transport.HTTPMethod != "PUT" {
			t.Fatalf("transport lost on import: %+v", transport)
		}
	}
}

func TestParseNativeHTTPProxyCredentials(t *testing.T) {
	for format, content := range map[string]string{
		"mihomo":   "proxies:\n  - {name: Proxy, type: http, server: proxy.example, port: 8080, username: fixture, password: fixture-only}\n",
		"sing-box": `{"outbounds":[{"type":"http","tag":"Proxy","server":"proxy.example","server_port":8080,"username":"fixture","password":"fixture-only"}]}`,
	} {
		t.Run(format, func(t *testing.T) {
			result, err := Parse(Request{SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot", Format: format, Data: []byte(content)})
			if err != nil || len(result.Snapshot.Endpoints) != 1 {
				t.Fatalf("expected one HTTP proxy: %v", err)
			}
			proxy := result.Snapshot.Endpoints[0].Connection
			if proxy.Protocol != "http" || proxy.Username != "fixture" || proxy.Password != "fixture-only" {
				t.Fatal("HTTP proxy import did not preserve protocol and authentication")
			}
		})
	}
}

func TestParseNoAuthSOCKSAndBase64SS(t *testing.T) {
	for _, req := range []Request{
		{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "uri-list", Data: []byte("socks5://proxy.example:1080#Local")},
		{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "base64", Data: []byte("c3M6Ly9ZV1Z6TFRFeU9DMW5ZMjA2Wm1sNGRIVnlaUzF2Ym14NUByZW1vdGUuZXhhbXBsZTo0NDMjVUs=")},
	} {
		r, err := Parse(req)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Snapshot.Endpoints) != 1 {
			t.Fatal("missing imported connection")
		}
	}
}
func TestParseRejectsDuplicateJSONKeysAndNeverLeaksCredentials(t *testing.T) {
	req := Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "sing-box", Data: []byte(`{"outbounds":[{"type":"shadowsocks","tag":"UK","server":"proxy.example","server_port":443,"method":"aes-128-gcm","password":"top-secret","password":"other"}]}`)}
	_, err := Parse(req)
	if err == nil {
		t.Fatal("ambiguous duplicate key accepted")
	}
	if strings.Contains(err.Error(), "top-secret") {
		t.Fatal("secret leaked")
	}
}

func TestParseRejectsUnsupportedSecurityWithoutPartialSnapshot(t *testing.T) {
	inputs := []struct{ format, data string }{
		{"uri-list", "vless://00000000-0000-4000-8000-000000000001@proxy.example:443?security=tls&allowInsecure=1#top-secret"},
		{"uri-list", "unknown://private-secret@two.example:443"},
		{"mihomo", "proxies:\n - name: Example\n   type: vless\n   server: proxy.example\n   port: 443\n   uuid: 00000000-0000-4000-8000-000000000001\n   tls: true\n   skip-cert-verify: true\n"},
	}
	for _, input := range inputs {
		result, err := Parse(Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: input.format, Data: []byte(input.data)})
		if err == nil || result.Complete || len(result.Snapshot.Endpoints) != 0 {
			t.Fatal("bad candidate accepted")
		}
		if strings.Contains(err.Error(), "private-secret") || strings.Contains(err.Error(), "top-secret") {
			t.Fatal("error leaked input")
		}
	}
}
func TestCredentialRotationDoesNotChangeSourceIdentity(t *testing.T) {
	req := Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "sing-box", Data: []byte(`{"outbounds":[{"type":"shadowsocks","tag":"UK","server":"proxy.example","server_port":443,"method":"aes-128-gcm","password":"old-fixture"}]}`)}
	old, err := Parse(req)
	if err != nil {
		t.Fatal(err)
	}
	req.Data = []byte(strings.Replace(string(req.Data), "old-fixture", "new-fixture", 1))
	req.SnapshotID = "snap2"
	next, err := Parse(req)
	if err != nil {
		t.Fatal(err)
	}
	if old.Snapshot.Endpoints[0].ID != next.Snapshot.Endpoints[0].ID {
		t.Fatal("credential rotation changed identity")
	}
}
func FuzzParseUntrustedSources(f *testing.F) {
	f.Add("uri-list", []byte("socks5://proxy.example:1080#UK"))
	f.Add("mihomo", []byte("proxies: []"))
	f.Add("sing-box", []byte(`{"outbounds":[]}`))
	f.Fuzz(func(t *testing.T, format string, data []byte) {
		if len(data) > 65536 {
			t.Skip()
		}
		_, _ = Parse(Request{SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot", Format: format, Data: data})
	})
}

func TestLateValidationFailureSkipsInvalidNodesBestEffort(t *testing.T) {
	result, err := Parse(Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "uri-list", Data: []byte("socks5://one.example:1080#Good\nvless://not-a-uuid@two.example:443#Bad")})
	if err != nil || len(result.Snapshot.Endpoints) != 1 || result.Snapshot.Endpoints[0].Name != "Good" {
		t.Fatalf("expected valid node to survive best-effort import, got err=%v endpoints=%+v", err, result.Snapshot.Endpoints)
	}
	if _, err := Parse(Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "uri-list", Data: []byte("vless://not-a-uuid@two.example:443#Bad")}); err == nil {
		t.Fatal("all-invalid import should fail")
	}
}

func TestMultipleAccountsOnSameServerPreserveIdentitiesAcrossReorder(t *testing.T) {
	req := Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "uri-list", Data: []byte("socks5://first:fixture-one@proxy.example:1080#One\nsocks5://second:fixture-two@proxy.example:1080#Two")}
	first, err := Parse(req)
	if err != nil {
		t.Fatal(err)
	}
	req.Previous = &first.Snapshot
	req.SnapshotID = "snap2"
	req.Data = []byte("socks5://second:fixture-two@proxy.example:1080#Renamed\nsocks5://first:fixture-one@proxy.example:1080#One")
	next, err := Parse(req)
	if err != nil {
		t.Fatal(err)
	}
	if next.Snapshot.Endpoints[0].ID != first.Snapshot.Endpoints[1].ID || next.Snapshot.Endpoints[1].ID != first.Snapshot.Endpoints[0].ID {
		t.Fatal("reorder or rename reassigned identity")
	}
}

func TestAmbiguousBulkCredentialChangesKeepPreviousSnapshot(t *testing.T) {
	req := Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "uri-list", Data: []byte("socks5://first:fixture-one@proxy.example:1080#One\nsocks5://second:fixture-two@proxy.example:1080#Two")}
	previous, err := Parse(req)
	if err != nil {
		t.Fatal(err)
	}
	req.Previous = &previous.Snapshot
	req.SnapshotID = "snap2"
	req.Data = []byte("socks5://third:fixture-three@proxy.example:1080#Changed\nsocks5://fourth:fixture-four@proxy.example:1080#Changed")
	next, err := Parse(req)
	if err != nil || !next.Complete || len(next.IdentityConflicts) != 1 || len(next.Snapshot.Endpoints) != 2 {
		t.Fatal("ambiguous reassociation should be returned as an explicit review candidate")
	}
	if next.IdentityConflicts[0].Previous[0].ID == next.IdentityConflicts[0].Incoming[0].ID {
		t.Fatal("incoming candidate must have a provisional identity")
	}
	if previous.Snapshot.Endpoints[0].Connection.Username != "first" {
		t.Fatal("prior snapshot mutated")
	}
}
func TestAddingSameLocationDoesNotRenameOriginalIdentity(t *testing.T) {
	req := Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "uri-list", Data: []byte("socks5://first:fixture-one@proxy.example:1080#One")}
	first, err := Parse(req)
	if err != nil {
		t.Fatal(err)
	}
	req.Previous = &first.Snapshot
	req.SnapshotID = "snap2"
	req.Data = []byte("socks5://second:fixture-two@proxy.example:1080#Two\nsocks5://first:fixture-one@proxy.example:1080#Renamed")
	next, err := Parse(req)
	if err != nil {
		t.Fatal(err)
	}
	if next.Snapshot.Endpoints[1].ID != first.Snapshot.Endpoints[0].ID || next.Snapshot.Endpoints[0].ID == next.Snapshot.Endpoints[1].ID {
		t.Fatal("existing identity changed or collapsed")
	}
}

func TestAutoDetectionUsesInputStructureNotWordsInsideNames(t *testing.T) {
	for _, input := range []string{"# provider comment\nsocks5://proxy.example:1080#proxies:", "proxies :\n - name: UK\n   type: socks5\n   server: proxy.example\n   port: 1080\n"} {
		result, err := Parse(Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "auto", Data: []byte(input)})
		if err != nil || len(result.Snapshot.Endpoints) != 1 {
			t.Fatalf("valid auto input failed: %v", err)
		}
	}
}

func TestSubscriptionImportAcceptsLeadingUTF8BOM(t *testing.T) {
	const uri = "socks5://proxy.example:1080#Fixture"
	for _, tc := range []struct{ name, data string }{
		{"URI list", utf8BOM + "# Provider\r\n" + uri},
		{"Base64 wrapper", utf8BOM + base64.StdEncoding.EncodeToString([]byte(uri))},
		{"Base64 payload", base64.StdEncoding.EncodeToString([]byte(utf8BOM + uri))},
		{"sing-box JSON", utf8BOM + `{"outbounds":[{"type":"socks","tag":"Fixture","server":"proxy.example","server_port":1080}]}`},
		{"Mihomo YAML", utf8BOM + "proxies:\n  - {name: Fixture, type: socks5, server: proxy.example, port: 1080}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := Parse(Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "auto", Data: []byte(tc.data)})
			if err != nil || !result.Complete || len(result.Snapshot.Endpoints) != 1 {
				t.Fatalf("BOM-prefixed input failed to import: %v", err)
			}
			got := result.Snapshot.Endpoints[0]
			if got.Name != "Fixture" || got.Connection.Host != "proxy.example" || got.Connection.Port != 1080 {
				t.Fatal("BOM-prefixed input did not preserve the original endpoint")
			}
		})
	}
}

func TestRealityCredentialRotationDoesNotAffectIdentity(t *testing.T) {
	req := Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "uri-list", Data: []byte("vless://00000000-0000-4000-8000-000000000001@proxy.example:443?type=tcp&security=reality&sni=www.example.com&fp=chrome&pbk=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&sid=0123456789abcdef#UK")}
	previous, err := Parse(req)
	if err != nil {
		t.Fatal(err)
	}
	req.Data = []byte(strings.Replace(string(req.Data), "0123456789abcdef", "fedcba9876543210", 1))
	req.SnapshotID = "snap2"
	next, err := Parse(req)
	if err != nil {
		t.Fatal(err)
	}
	if next.Snapshot.Endpoints[0].ID != previous.Snapshot.Endpoints[0].ID {
		t.Fatal("REALITY short ID was part of exported identity")
	}
}

func TestMihomoHTTPUpgradePreservesNativeTransport(t *testing.T) {
	result, err := Parse(Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "mihomo", Data: []byte(`{"proxies":[{"name":"Upgrade","type":"vless","server":"proxy.example","port":443,"uuid":"00000000-0000-4000-8000-000000000001","network":"ws","ws-opts":{"path":"/proxy","headers":{"Host":"cdn.example"},"v2ray-http-upgrade":true}}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	c := result.Snapshot.Endpoints[0].Connection
	if c.Transport == nil || c.Transport.Type != "httpupgrade" || c.Transport.Host != "cdn.example" || c.Transport.Path != "/proxy" {
		t.Fatal("HTTPUpgrade semantics lost")
	}
}

func TestTrojanURIRequiresOrdinaryTLSAndPreservesPassword(t *testing.T) {
	base := "trojan://p%40ss@proxy.example:443?type=ws&path=%2Fproxy&sni=tls.example"
	req := Request{SourceID: "source", OwnerID: "u", SnapshotID: "snap", Format: "uri-list", Data: []byte(base)}
	result, err := Parse(req)
	if err != nil {
		t.Fatal(err)
	}
	c := result.Snapshot.Endpoints[0].Connection
	if c.Protocol != "trojan" || c.Password != "p@ss" || c.TLS == nil || !c.TLS.Enabled || c.Transport.Path != "/proxy" {
		t.Fatal("Trojan URI fields lost")
	}
	for _, extra := range []string{"&security=none", "&security=reality", "&flow=xtls-rprx-vision", "&encryption=none"} {
		req.Data = []byte(base + extra)
		if _, err := Parse(req); err == nil {
			t.Fatal("unsupported Trojan options accepted")
		}
	}
}

func TestVMessAEADShareLinkAndLegacyRejection(t *testing.T) {
	body := `{"v":"2","ps":"VMess","add":"proxy.example","port":"443","id":"00000000-0000-4000-8000-000000000001","aid":"0","scy":"auto","net":"grpc","type":"none","path":"service","tls":"tls","sni":"tls.example"}`
	request := Request{SourceID: "source", OwnerID: "u", SnapshotID: "snap", Format: "uri-list", Data: []byte("vmess://" + base64.StdEncoding.EncodeToString([]byte(body)))}
	result, err := Parse(request)
	if err != nil {
		t.Fatal(err)
	}
	c := result.Snapshot.Endpoints[0].Connection
	if c.Protocol != "vmess" || c.Transport.ServiceName != "service" || c.VMessSecurity != "auto" {
		t.Fatal("VMess share link lost fields")
	}
	for _, bad := range []string{strings.Replace(body, `"aid":"0"`, `"aid":"64"`, 1), strings.Replace(body, `"tls":"tls"`, `"tls":"reality"`, 1), strings.Replace(body, `"scy":"auto"`, `"insecure":"1","scy":"auto"`, 1)} {
		request.Data = []byte("vmess://" + base64.StdEncoding.EncodeToString([]byte(bad)))
		if _, err := Parse(request); err == nil {
			t.Fatal("unsupported link accepted")
		}
	}
}

func TestNativeProtocolSpecificFieldsCannotBeSilentlyIgnored(t *testing.T) {
	for _, body := range []string{
		`{"outbounds":[{"type":"trojan","tag":"T","server":"proxy.example","server_port":443,"password":"fixture","tls":{"enabled":true},"alter_id":0}]}`,
		`{"outbounds":[{"type":"trojan","tag":"T","server":"proxy.example","server_port":443,"password":"fixture","tls":{"enabled":true},"version":"5"}]}`,
		`{"outbounds":[{"type":"vmess","tag":"V","server":"proxy.example","server_port":443,"uuid":"00000000-0000-4000-8000-000000000001","alter_id":64}]}`,
	} {
		if _, err := Parse(Request{SourceID: "source", OwnerID: "u", SnapshotID: "snap", Format: "sing-box", Data: []byte(body)}); err == nil {
			t.Fatal("cross-protocol/legacy field ignored")
		}
	}
}

func TestHysteria2ShareLinkAndUnsupportedOptions(t *testing.T) {
	req := Request{SourceID: "source", OwnerID: "alice", SnapshotID: "snapshot", Format: "uri-list", Data: []byte("hy2://fixture-password@proxy.example:443/?sni=proxy.example&alpn=h3&insecure=0#HY2")}
	result, err := Parse(req)
	if err != nil {
		t.Fatal(err)
	}
	c := result.Snapshot.Endpoints[0].Connection
	if c.Protocol != "hysteria2" || c.Password != "fixture-password" || c.TLS == nil || !c.TLS.Enabled || c.TLS.ServerName != "proxy.example" {
		t.Fatal("HY2 link lost settings")
	}
	for _, raw := range []string{
		"hy2://fixture-password@proxy.example:443/?insecure=1",
		"hy2://fixture-password@proxy.example:443/?obfs=unsupported&obfs-password=secret",
	} {
		req.Data = []byte(raw)
		r, e := Parse(req)
		if e == nil || len(r.Snapshot.Endpoints) > 0 {
			t.Fatal("unsupported URI silently weakened")
		}
	}
	req.Format = "sing-box"
	req.Data = []byte(`{"outbounds":[{"type":"hysteria2","tag":"HY2","server":"proxy.example","server_port":443,"password":"fixture-password","tls":{"enabled":true},"up_mbps":-10}]}`)
	if _, err := Parse(req); err == nil {
		t.Fatal("invalid bandwidth accepted")
	}
}

func TestHysteriaV1ShareAndSingBoxImport(t *testing.T) {
	base := Request{SourceID: "source", OwnerID: "alice", SnapshotID: "snapshot", Format: "uri-list", Data: []byte("hysteria://proxy.example:443/?auth=fixture-auth&peer=proxy.example&obfsParam=fixture-obfs&upmbps=20&downmbps=100&protocol=udp&ports=443,8443-8445&hopInterval=30#HY1")}
	result, err := Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	c := result.Snapshot.Endpoints[0].Connection
	if c.Protocol != "hysteria" || c.Password != "fixture-auth" || c.TLS == nil || c.TLS.ServerName != "proxy.example" || c.Hysteria == nil || c.Hysteria.Obfs != "fixture-obfs" || c.Hysteria.HopIntervalSeconds != 30 || len(c.Hysteria.ServerPorts) != 2 {
		t.Fatalf("Hysteria v1 link lost settings: %#v", c)
	}
	base.Format = "sing-box"
	base.Data = []byte(`{"outbounds":[{"type":"hysteria","tag":"HY1","server":"proxy.example","server_port":443,"auth_str":"fixture-auth","obfs":"fixture-obfs","network":["udp"],"tls":{"enabled":true,"server_name":"proxy.example","alpn":["h3"]}}]}`)
	result, err = Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	c = result.Snapshot.Endpoints[0].Connection
	if c.Protocol != "hysteria" || c.Password != "fixture-auth" || c.Hysteria == nil || c.Hysteria.Obfs != "fixture-obfs" || len(c.Hysteria.Network) != 1 {
		t.Fatalf("sing-box Hysteria v1 outbound lost settings: %#v", c)
	}
	base.Format = "mihomo"
	base.Data = []byte(`proxies: [{name: HY1, type: hysteria, server: proxy.example, port: 443, password: fixture-auth, sni: proxy.example, network: udp, obfs: fixture-obfs, up: 20, down: 100, ports: "443,8443-8445", hop-interval: 30}]`)
	result, err = Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	c = result.Snapshot.Endpoints[0].Connection
	if c.Protocol != "hysteria" || c.Password != "fixture-auth" || c.Hysteria == nil || c.Hysteria.Obfs != "fixture-obfs" || len(c.Hysteria.ServerPorts) != 2 {
		t.Fatalf("Mihomo Hysteria v1 proxy lost settings: %#v", c)
	}
}

func TestHysteria2ImportRejectsEmptyUTLS(t *testing.T) {
	_, err := Parse(Request{SourceID: "source", OwnerID: "u", SnapshotID: "snap", Format: "sing-box", Data: []byte(`{"outbounds":[{"type":"hysteria2","server":"proxy.example","server_port":443,"password":"fixture","tls":{"enabled":true,"utls":{"enabled":true}}}]}`)})
	if err == nil {
		t.Fatal("unmodeled uTLS silently discarded")
	}
}

func TestHysteria2ShareLinkDefaultPort(t *testing.T) {
	for _, link := range []string{"hy2://fixture@proxy.example", "hysteria2://fixture@proxy.example"} {
		r, err := Parse(Request{SourceID: "source", OwnerID: "u", SnapshotID: "snap", Format: "uri-list", Data: []byte(link)})
		if err != nil || len(r.Snapshot.Endpoints) != 1 || r.Snapshot.Endpoints[0].Connection.Port != 443 {
			t.Fatalf("default port: %v", err)
		}
	}
	for _, link := range []string{"hy2://fixture@proxy.example:", "hy2://fixture@proxy.example:0", "hy2://fixture@proxy.example:65536"} {
		if _, err := Parse(Request{SourceID: "source", OwnerID: "u", SnapshotID: "snap", Format: "uri-list", Data: []byte(link)}); err == nil {
			t.Fatal("invalid port accepted")
		}
	}
}

func TestHysteria2ShareLinkPortHopping(t *testing.T) {
	req := Request{SourceID: "source", OwnerID: "u", SnapshotID: "snap", Format: "auto"}
	for _, host := range []string{"proxy.example", "[2001:db8::1]"} {
		req.Data = []byte("# Subscription\n\nhy2://fixture@" + host + ":443,5000-6000/?sni=proxy.example")
		result, err := Parse(req)
		if err != nil || len(result.Snapshot.Endpoints) != 1 {
			t.Fatalf("port hopping link failed: %v", err)
		}
		c := result.Snapshot.Endpoints[0].Connection
		if c.Port != 443 || c.Hysteria2 == nil || strings.Join(c.Hysteria2.ServerPorts, ",") != "443,5000:6000" {
			t.Fatalf("port hopping settings changed: %+v", c.Hysteria2)
		}
	}
	for _, ports := range []string{"443,", "443,0", "443,65536", "443,6000-5000", "443-5000-6000", "0443,5000"} {
		req.Data = []byte("hy2://fixture@proxy.example:" + ports)
		if _, err := Parse(req); err == nil {
			t.Fatalf("invalid port hopping list accepted: %s", ports)
		}
	}
}

func TestAnyTLSShareURIKeepsPasswordNameAndTLS(t *testing.T) {
	for _, raw := range []string{
		"anytls://p%3Aa%40ss@proxy.example/?sni=tls.example&insecure=0#My%20node",
		"anytls://p%3Aa%40ss@[2001:db8::1]/?sni=tls.example#My%20node",
	} {
		r, err := Parse(Request{SourceID: "source", OwnerID: "u", SnapshotID: "snapshot", Format: "uri-list", Data: []byte(raw)})
		if err != nil {
			t.Fatal(err)
		}
		e := r.Snapshot.Endpoints[0]
		if e.Name != "My node" || e.Connection.Protocol != "anytls" || e.Connection.Password != "p:a@ss" || e.Connection.Port != 443 || e.Connection.TLS == nil || !e.Connection.TLS.Enabled || e.Connection.TLS.ServerName != "tls.example" {
			t.Fatal("AnyTLS link lost semantics")
		}
	}
	for _, serverName := range []string{"127.0.0.1", "2001:db8::1"} {
		r, err := Parse(Request{SourceID: "source", OwnerID: "u", SnapshotID: "snapshot", Format: "uri-list", Data: []byte("anytls://pass@proxy.example:8443/?sni=" + serverName)})
		if err != nil {
			t.Fatal(err)
		}
		if r.Snapshot.Endpoints[0].Connection.Port != 8443 || r.Snapshot.Endpoints[0].Connection.TLS.ServerName != serverName {
			t.Fatal("IP certificate identity or explicit port changed")
		}
	}
	for _, raw := range []string{
		"anytls://pass@proxy.example/?insecure=1", "anytls://pass@proxy.example/?insecure=true", "anytls://pass@proxy.example/?insecure=",
		"anytls://user:pass@proxy.example/", "anytls://pass@proxy.example/?sni=a&sni=b", "anytls://pass@proxy.example/?alpn=h3", "anytls://pass@proxy.example/path", "anytls://pass@proxy.example:0", "anytls://pass@proxy.example:",
	} {
		r, err := Parse(Request{SourceID: "source", OwnerID: "u", SnapshotID: "snapshot", Format: "uri-list", Data: []byte(raw)})
		if err == nil || len(r.Snapshot.Endpoints) != 0 {
			t.Fatal("unsupported AnyTLS URI accepted or partially imported")
		}
	}
}

func TestSingBoxImportRejectsUnsupportedMultiplexIntent(t *testing.T) {
	for _, multiplex := range []string{
		`{"enabled":true,"max_connections":2,"max_streams":4}`,
		`{"enabled":false,"padding":true}`,
		`{"enabled":true,"protocol":"unknown"}`,
		`{"enabled":true,"max_connections":2,"MAX_CONNECTIONS":3}`,
		`{"enabled":true,"brutal":{"enabled":true}}`,
	} {
		data := `{"outbounds":[{"type":"shadowsocks","tag":"Proxy","server":"proxy.example","server_port":443,"method":"aes-128-gcm","password":"fixture","multiplex":` + multiplex + `}]}`
		if _, err := Parse(Request{SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot", Format: "sing-box", Data: []byte(data)}); err == nil {
			t.Errorf("accepted unsupported multiplex configuration: %s", multiplex)
		}
	}
}

func TestNaiveReceiveWindowNativeUnits(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		want  uint32
		valid bool
	}{
		{raw: `8388608`, want: 8 << 20, valid: true},
		{raw: `"8 MB"`, want: 8 << 20, valid: true},
		{raw: `"14mb"`, want: 14 << 20, valid: true},
		{raw: `"2GB"`},
		{raw: `"8 nowhere"`},
		{raw: `-1`},
	} {
		got, err := parseNaiveWindow([]byte(tc.raw))
		if (err == nil) != tc.valid || got != tc.want {
			t.Errorf("parseNaiveWindow(%s) = %d, %v", tc.raw, got, err)
		}
	}
}

func TestNaiveConcurrencyImportBounds(t *testing.T) {
	for _, tc := range []struct {
		native string
		want   uint32
		valid  bool
	}{
		{native: "0", valid: true},
		{native: "2", want: 2, valid: true},
		{native: "64", want: 64, valid: true},
		{native: "65"},
		{native: "-1"},
		{native: "1.5"},
	} {
		node := `{"type":"naive","server":"proxy.example","server_port":443,"username":"fixture","password":"fixture-only","tls":{"enabled":true},"insecure_concurrency":` + tc.native + "}"
		got, err := fromSingBox([]byte(node))
		if (err == nil) != tc.valid || got.Connection.NaiveConcurrency != tc.want {
			t.Errorf("concurrency %s: got %d, %v", tc.native, got.Connection.NaiveConcurrency, err)
		}
	}
}

func TestNaiveExtraHeadersImport(t *testing.T) {
	for _, tc := range []struct {
		headers string
		valid   bool
	}{
		{headers: `{"X-Route":"fixture"}`, valid: true},
		{headers: `{"X-Route":["fixture"]}`, valid: true},
		{headers: `{"X-Route":["fixture","second"]}`},
		{headers: `{"x-route":"fixture","X-Route":"fixture"}`},
		{headers: `{"Proxy-Authorization":"fixture"}`},
		{headers: `{"-connect-authority":"fixture"}`},
	} {
		raw := `{"type":"naive","server":"proxy.example","server_port":443,"username":"fixture","password":"fixture-only","tls":{"enabled":true},"extra_headers":` + tc.headers + "}"
		result, err := Parse(Request{SourceID: "headers", OwnerID: "actor", SnapshotID: "snap", Format: "sing-box",
			Data: []byte(`{"outbounds":[` + raw + `]}`)})
		if (err == nil) != tc.valid {
			t.Errorf("header fixture %s: unexpected import outcome: %v", tc.headers, err)
		} else if tc.valid && (len(result.Snapshot.Endpoints) != 1 || result.Snapshot.Endpoints[0].Connection.NaiveHeaders["X-Route"] != "fixture") {
			t.Errorf("header fixture %s: unexpected import outcome: %v", tc.headers, err)
		}
	}
}

func TestXrayNodeImportRejectsUnmodeledConfiguration(t *testing.T) {
	const config = `{"remarks":"HTTP proxy","inbounds":[{"protocol":"socks","listen":"127.0.0.1","port":10808,"settings":{"auth":"noauth","udp":true}}],"outbounds":[{"tag":"proxy","protocol":"http","settings":{"servers":[{"address":"proxy.example","port":3128,"users":[{"user":"fixture","pass":"fixture-password"}]}]}}]}`
	req := Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "auto", Data: []byte("[" + config + "]")}
	outboundOnly := strings.Replace(config, `"inbounds":[{"protocol":"socks","listen":"127.0.0.1","port":10808,"settings":{"auth":"noauth","udp":true}}],`, "", 1)
	for _, input := range []string{config, "[" + config + "]", outboundOnly} {
		req.Data = []byte(input)
		result, err := Parse(req)
		if err != nil || len(result.Snapshot.Endpoints) != 1 {
			t.Fatalf("Xray HTTP node did not import: %v", err)
		}
		ep := result.Snapshot.Endpoints[0]
		if ep.Name != "HTTP proxy" || ep.Connection.Protocol != "http" || ep.Connection.Username != "fixture" || ep.Connection.Password != "fixture-password" {
			t.Fatal("Xray node authentication or name changed")
		}
	}
	for _, config := range []string{
		strings.Replace(config, `"listen":"127.0.0.1"`, `"listen":"0.0.0.0"`, 1),
		strings.Replace(config, `"remarks":`, `"routing":{},"remarks":`, 1),
		strings.Replace(config, `"tag":"proxy",`, `"streamSettings":{"tlsSettings":{"serverName":"ignored.example"}},"tag":"proxy",`, 1),
		strings.Replace(config, `"protocol":"http"`, `"protocol":"vless"`, 1),
	} {
		req.Data = []byte(config)
		req.Format = "xray-nodes"
		if _, err := Parse(req); err == nil {
			t.Fatal("unsupported Xray intent was silently discarded")
		}
	}
}

func TestXrayMASQUENodeImportPreservesClientSettings(t *testing.T) {
	const node = `{"remarks":"MASQUE exit","inbounds":[{"protocol":"socks","listen":"127.0.0.1","port":10808,"settings":{"auth":"noauth","udp":true}}],"outbounds":[{"tag":"proxy","protocol":"masque","settings":{"address":"proxy.example","port":443,"remoteDNS":["1.1.1.1","2606:4700:4700::1111"]},"streamSettings":{"network":"masque","security":"tls","tlsSettings":{"serverName":"cover.example","alpn":["h3"]},"masqueSettings":{"user":"fixture-user","pass":"fixture-password","host":"connect.example","path":"/.well-known/masque/ip/{target}/{ipproto}/","headers":{"User-Agent":"chrome","X-Route":"fixture"}}}}]}`
	request := Request{SourceID: "xray", OwnerID: "alice", SnapshotID: "snap1", Format: "xray-nodes", Data: []byte(node)}
	result, err := Parse(request)
	if err != nil || len(result.Snapshot.Endpoints) != 1 {
		t.Fatalf("Xray MASQUE node rejected: %v", err)
	}
	connection := result.Snapshot.Endpoints[0].Connection
	if result.Snapshot.Endpoints[0].Name != "MASQUE exit" || connection.Protocol != "masque" ||
		connection.Host != "proxy.example" || connection.Port != 443 || connection.Username != "fixture-user" || connection.Password != "fixture-password" ||
		connection.TLS == nil || connection.TLS.ServerName != "cover.example" || len(connection.TLS.ALPN) != 1 || connection.TLS.ALPN[0] != "h3" ||
		connection.Masque == nil || connection.Masque.Authority != "connect.example" || connection.Masque.Path != "/.well-known/masque/ip/{target}/{ipproto}/" ||
		len(connection.Masque.RemoteDNS) != 2 || connection.Masque.RemoteDNS[1] != "2606:4700:4700::1111" ||
		connection.Masque.Headers["User-Agent"] != "chrome" || connection.Masque.Headers["X-Route"] != "fixture" {
		t.Fatalf("MASQUE fields were not preserved: %+v", connection)
	}
	for _, invalid := range []string{
		strings.Replace(node, `"security":"tls"`, `"security":"none"`, 1),
		strings.Replace(node, `"remoteDNS":["1.1.1.1","2606:4700:4700::1111"]`, `"remoteDNS":["dns.example"]`, 1),
		strings.Replace(node, `"pass":"fixture-password"`, `"pass":"fixture-password","unsupported":true`, 1),
	} {
		request.Data = []byte(invalid)
		if _, err := Parse(request); err == nil {
			t.Fatal("invalid or unmodeled MASQUE configuration was accepted")
		}
	}
}

func TestXrayNodeImportAcceptsLegacyVLESSAndTrojanSettings(t *testing.T) {
	const prefix = `[{"inbounds":[{"protocol":"socks","listen":"127.0.0.1","port":10808,"settings":{"auth":"noauth"}}],"outbounds":[`
	const suffix = `]}]`
	const realityKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	const vless = `{"protocol":"vless","settings":{"vnext":[{"address":"proxy.example","port":443,"users":[{"id":"00000000-0000-4000-8000-000000000013","encryption":"none"}]}]},"streamSettings":{"network":"tcp","security":"reality","realitySettings":{"publicKey":"` + realityKey + `","shortId":"deadbeef","fingerprint":"chrome","serverName":"relay.example"}}}`
	const trojan = `{"protocol":"trojan","settings":{"servers":[{"address":"proxy.example","port":443,"password":"fixture-password"}]},"streamSettings":{"network":"tcp","security":"tls","tlsSettings":{"serverName":"relay.example"}}}`
	req := Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Format: "auto", Data: []byte(prefix + vless + "," + trojan + suffix)}
	if _, err := Parse(req); err == nil {
		t.Fatal("multiple outbounds were reduced to one")
	}
	for _, row := range []string{vless, trojan} {
		req.Data = []byte(prefix + row + suffix)
		result, err := Parse(req)
		if err != nil || len(result.Snapshot.Endpoints) != 1 {
			t.Fatalf("legacy Xray settings rejected: %v", err)
		}
		c := result.Snapshot.Endpoints[0].Connection
		if c.Host != "proxy.example" || c.Port != 443 || c.TLS == nil || c.TLS.ServerName != "relay.example" {
			t.Fatal("legacy Xray settings did not preserve address or TLS")
		}
		if row == vless && (c.UUID == "" || c.TLS.Reality == nil || c.TLS.Reality.PublicKey != realityKey) ||
			row == trojan && c.Password != "fixture-password" {
			t.Fatal("legacy Xray credentials were not preserved")
		}
	}
	req.Data = []byte(prefix + strings.Replace(trojan, `"network":"tcp","security":"tls","tlsSettings":{"serverName":"relay.example"}`, `"security":"tls"`, 1) + suffix)
	result, err := Parse(req)
	if err != nil || len(result.Snapshot.Endpoints) != 1 {
		t.Fatalf("implicit Xray TLS settings rejected: %v", err)
	}
	if tls := result.Snapshot.Endpoints[0].Connection.TLS; tls == nil || !tls.Enabled || tls.ServerName != "" {
		t.Fatal("implicit Xray TLS settings were not preserved")
	}
	req.Data = []byte(prefix + strings.Replace(vless, `"publicKey":`, `"password":"conflicting","publicKey":`, 1) + suffix)
	if _, err := Parse(req); err == nil {
		t.Fatal("conflicting REALITY aliases were accepted")
	}
}

func TestXrayNodeImportPreservesWebSocketHost(t *testing.T) {
	const node = `{"inbounds":[{"protocol":"socks","listen":"127.0.0.1","port":10808,"settings":{"auth":"noauth"}}],"outbounds":[{"protocol":"trojan","settings":{"servers":[{"address":"proxy.example","port":443,"password":"fixture-password"}]},"streamSettings":{"network":"ws","security":"tls","wsSettings":{"path":"/ws","headers":{"hOsT":"legacy.example","X-Fixture":"preserved"}%s}}}]}`
	for _, tc := range []struct{ extra, host string }{
		{"", "legacy.example"},
		{`,"host":"explicit.example"`, "explicit.example"},
	} {
		input := strings.Replace(node, "%s", tc.extra, 1)
		req := Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Data: []byte(input)}
		result, err := Parse(req)
		if err != nil || len(result.Snapshot.Endpoints) != 1 {
			t.Fatalf("WebSocket node rejected: %v", err)
		}
		transport := result.Snapshot.Endpoints[0].Connection.Transport
		if transport == nil || transport.Host != tc.host || len(transport.Headers) != 1 || transport.Headers["X-Fixture"] != "preserved" {
			t.Fatal("effective WebSocket host or other headers changed")
		}
	}
}

func TestXrayNodeImportAcceptsFlatProxySettings(t *testing.T) {
	const format = `{"inbounds":[{"protocol":"socks","listen":"127.0.0.1","port":10808}],"outbounds":[{"protocol":"%s","settings":{"address":"proxy.example","port":1080,%s}}]}`
	for _, tc := range []struct {
		protocol, credentials, user, method string
	}{
		{"socks", `"user":"fixture","pass":"fixture-password"`, "fixture", ""},
		{"http", `"user":"fixture","pass":"fixture-password"`, "fixture", ""},
		{"shadowsocks", `"method":"aes-128-gcm","password":"fixture-password"`, "", "aes-128-gcm"},
		{"shadowsocks", `"method":"AEAD_AES_128_GCM","password":"fixture-password"`, "", "aes-128-gcm"},
		{"shadowsocks", `"method":"aead_aes_256_gcm","password":"fixture-password"`, "", "aes-256-gcm"},
		{"shadowsocks", `"method":"chacha20-poly1305","password":"fixture-password"`, "", "chacha20-ietf-poly1305"},
		{"shadowsocks", `"method":"aead_chacha20_poly1305","password":"fixture-password"`, "", "chacha20-ietf-poly1305"},
	} {
		input := fmt.Sprintf(format, tc.protocol, tc.credentials)
		request := Request{SourceID: "airport", OwnerID: "alice", SnapshotID: "snap1", Data: []byte(input)}
		result, err := Parse(request)
		if err != nil || len(result.Snapshot.Endpoints) != 1 {
			t.Fatalf("flat %s settings rejected: %v", tc.protocol, err)
		}
		c := result.Snapshot.Endpoints[0].Connection
		if c.Host != "proxy.example" || c.Port != 1080 || c.Username != tc.user || c.Method != tc.method || c.Password != "fixture-password" {
			t.Fatalf("%s destination or credentials changed", tc.protocol)
		}
		request.Data = []byte(strings.Replace(input, `"address":`, `"servers":[{"address":"other.example","port":1081}],"address":`, 1))
		if _, err := Parse(request); err == nil {
			t.Fatalf("mixed %s settings were accepted", tc.protocol)
		}
	}
}

func TestShareURIImportPreservesWebSocketEarlyData(t *testing.T) {
	vmess := `{"v":"2","ps":"relay","add":"proxy.example","port":"443","id":"00000000-0000-4000-8000-000000000001","aid":"0","net":"ws","type":"none","path":"/ws?channel=test&ed=2048","tls":"tls"}`
	for _, input := range []string{
		"vmess://" + base64.StdEncoding.EncodeToString([]byte(vmess)),
		"vless://00000000-0000-4000-8000-000000000001@proxy.example:443?type=ws&path=%2Fws%3Fchannel%3Dtest%26ed%3D2048",
		"trojan://fixture@proxy.example:443?type=ws&path=%2Fws%3Fchannel%3Dtest%26ed%3D2048",
	} {
		request := Request{SourceID: "source", OwnerID: "u", SnapshotID: "snap", Data: []byte(input)}
		result, err := Parse(request)
		if err != nil || len(result.Snapshot.Endpoints) != 1 {
			t.Fatalf("WebSocket share link was rejected: %v", err)
		}
		transport := result.Snapshot.Endpoints[0].Connection.Transport
		if transport == nil || transport.Path != "/ws?channel=test" ||
			transport.MaxEarlyData != 2048 || transport.EarlyDataHeaderName != "Sec-WebSocket-Protocol" {
			t.Fatal("WebSocket early data settings were not preserved")
		}
	}
	const prefix = "vless://00000000-0000-4000-8000-000000000001@proxy.example:443?type=ws&path="
	for _, path := range []string{"/ws?ed=2048&ed=1024", "/ws?ed=2048&invalid=%GG"} {
		request := Request{SourceID: "source", OwnerID: "u", SnapshotID: "snap", Data: []byte(prefix + url.QueryEscape(path))}
		if _, err := Parse(request); err == nil {
			t.Fatalf("ambiguous or malformed early data path was accepted: %s", path)
		}
	}
}
