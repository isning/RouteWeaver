package render_test

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"reflect"
	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func clientProfile() domain.ClientProfileIR {
	return domain.ClientProfileIR{SchemaVersion: "1.0", ID: "daily", Name: "Daily", OwnerID: "u", Revision: "1", Endpoints: []domain.ClientEndpoint{{ID: "uk", Name: "United Kingdom", OwnerID: "u", Origin: "imported", Connection: domain.Connection{Host: "192.0.2.10", Port: 1080, Protocol: "socks"}}, {ID: "us", Name: "United States", OwnerID: "u", Origin: "platform-entry", Connection: domain.Connection{Host: "192.0.2.20", Port: 8388, Protocol: "shadowsocks", Method: "aes-128-gcm", Password: "synthetic-fixture-secret"}}}, Groups: []domain.PolicyGroup{{ID: "manual", Name: "Choose", Kind: "manual", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "uk"}, {Kind: "endpoint", Ref: "us"}}}}, Rules: []domain.PolicyRule{{ID: "work", Match: domain.MatchExpression{Op: "domain-suffix", Value: "example.org"}, Action: domain.ActionRef{Kind: "group", Ref: "manual"}}}, DefaultAction: domain.ActionRef{Kind: "direct"}, Runtime: domain.ClientRuntime{MixedPort: 17890}}
}

func TestSourceIPPrivateRuleIsSingBoxOnly(t *testing.T) {
	p := clientProfile()
	p.Rules = []domain.PolicyRule{{ID: "private-source", Match: domain.MatchExpression{Op: "source-ip-private"}, Action: domain.ActionRef{Kind: "group", Ref: "manual"}}, {ID: "private-destination", Match: domain.MatchExpression{Op: "destination-ip-private"}, Action: domain.ActionRef{Kind: "group", Ref: "manual"}}}
	singBox, err := render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"source_ip_is_private": true`, `"ip_is_private": true`} {
		if !strings.Contains(singBox.Artifacts[0].Content, field) {
			t.Fatalf("sing-box output omitted native private IP predicate %s: %s", field, singBox.Artifacts[0].Content)
		}
	}
	for _, target := range []render.Target{{AdapterID: "xray", Version: render.ClientXrayVersion}, {AdapterID: "mihomo", Version: render.MihomoVersion}} {
		if _, err := render.DefaultClients().Render(p, target, render.FullConfig); err == nil || !strings.Contains(err.Error(), "RULE_SEMANTICS_UNSUPPORTED") {
			t.Fatalf("%s silently accepted unsupported private source IP predicate: %v", target.AdapterID, err)
		}
	}
}

func TestShadowsocksHTTPPluginIsRenderedOrExplicitlyRejected(t *testing.T) {
	p := clientProfile()
	plugin := &domain.ShadowsocksPluginOptions{Type: "obfs-local", Mode: "http", Host: "front.example"}
	p.Endpoints[1].Connection.ShadowsocksPlugin = plugin
	singBox, err := render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.NodesOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"plugin": "obfs-local"`, `"plugin_opts": "obfs=http;obfs-host=front.example"`} {
		if !strings.Contains(singBox.Artifacts[0].Content, field) {
			t.Fatalf("sing-box output omitted %s: %s", field, singBox.Artifacts[0].Content)
		}
	}
	mihomo, err := render.DefaultClients().Render(p, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.NodesOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"plugin": "obfs-local"`, `"mode": "http"`, `"host": "front.example"`} {
		if !strings.Contains(mihomo.Artifacts[0].Content, field) {
			t.Fatalf("Mihomo output omitted %s: %s", field, mihomo.Artifacts[0].Content)
		}
	}
	onlyPlugin := p
	onlyPlugin.Endpoints = []domain.ClientEndpoint{p.Endpoints[1]}
	if _, err := render.DefaultClients().Render(onlyPlugin, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, render.NodesOnly); err == nil {
		t.Fatal("Xray exported when only unsupported SIP003 plugin endpoint existed")
	}
}

func TestDNSHijackRuleActionIsSingBoxOnly(t *testing.T) {
	p := clientProfile()
	p.Rules = []domain.PolicyRule{{ID: "dns", Match: domain.MatchExpression{Op: "destination-port", Value: "53"}, Action: domain.ActionRef{Kind: "hijack-dns"}}}
	singBox, err := render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(singBox.Artifacts[0].Content, `"action": "hijack-dns"`) {
		t.Fatalf("sing-box output omitted DNS hijack action: %s", singBox.Artifacts[0].Content)
	}
	for _, target := range []render.Target{{AdapterID: "xray", Version: render.ClientXrayVersion}, {AdapterID: "mihomo", Version: render.MihomoVersion}} {
		if _, err := render.DefaultClients().Render(p, target, render.FullConfig); err == nil || !strings.Contains(err.Error(), "RULE_ACTION_UNSUPPORTED") {
			t.Fatalf("%s silently accepted DNS hijack semantics: %v", target.AdapterID, err)
		}
	}
}

func TestInterfaceAddressRouteIsSingBoxOnly(t *testing.T) {
	p := clientProfile()
	p.Rules = []domain.PolicyRule{{ID: "wifi", Match: domain.MatchExpression{Op: "interface-address", Value: "Wi-Fi=192.0.2.0/24"}, Action: domain.ActionRef{Kind: "direct"}}}
	result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Artifacts[0].Content, `"interface_address":`) || !strings.Contains(result.Artifacts[0].Content, `"Wi-Fi":`) || !strings.Contains(result.Artifacts[0].Content, `"192.0.2.0/24"`) {
		t.Fatalf("sing-box output omitted interface address rule: %s", result.Artifacts[0].Content)
	}
	for _, target := range []render.Target{{AdapterID: "xray", Version: render.ClientXrayVersion}, {AdapterID: "mihomo", Version: render.MihomoVersion}} {
		if _, err := render.DefaultClients().Render(p, target, render.FullConfig); err == nil {
			t.Fatalf("%s silently accepted interface address condition", target.AdapterID)
		}
	}
}

func TestICMPNetworkRouteIsSingBoxOnly(t *testing.T) {
	p := clientProfile()
	p.Rules = []domain.PolicyRule{{ID: "icmp", Match: domain.MatchExpression{Op: "network-icmp"}, Action: domain.ActionRef{Kind: "group", Ref: "manual"}}}
	result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal([]byte(result.Artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	route, _ := config["route"].(map[string]any)
	rules, _ := route["rules"].([]any)
	rule, _ := rules[0].(map[string]any)
	network, _ := rule["network"].([]any)
	if len(network) != 1 || network[0] != "icmp" {
		t.Fatalf("sing-box output omitted the ICMP network match: %s", result.Artifacts[0].Content)
	}
	for _, target := range []render.Target{{AdapterID: "xray", Version: render.ClientXrayVersion}, {AdapterID: "mihomo", Version: render.MihomoVersion}} {
		if _, err := render.DefaultClients().Render(p, target, render.FullConfig); err == nil || !strings.Contains(err.Error(), "RULE_SEMANTICS_UNSUPPORTED") {
			t.Fatalf("%s silently accepted a sing-box-only ICMP condition: %v", target.AdapterID, err)
		}
	}
}

func TestClientInboundRouteIsSingBoxOnly(t *testing.T) {
	p := clientProfile()
	p.Rules = []domain.PolicyRule{{ID: "proxy-entry", Match: domain.MatchExpression{Op: "inbound", Value: "mixed"}, Action: domain.ActionRef{Kind: "reject"}}}
	result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Artifacts[0].Content, `"inbound": [`) || !strings.Contains(result.Artifacts[0].Content, `"rw-mixed"`) {
		t.Fatalf("sing-box output omitted the selected ingress: %s", result.Artifacts[0].Content)
	}
	for _, target := range []render.Target{{AdapterID: "xray", Version: render.ClientXrayVersion}, {AdapterID: "mihomo", Version: render.MihomoVersion}} {
		if _, err := render.DefaultClients().Render(p, target, render.FullConfig); err == nil || !strings.Contains(err.Error(), "RULE_SEMANTICS_UNSUPPORTED") {
			t.Fatalf("%s accepted an unsupported ingress condition: %v", target.AdapterID, err)
		}
	}
	p.Runtime.TUN = &domain.TUNIntent{Enabled: true, Addresses: []string{"172.19.0.1/30"}}
	p.Rules[0].Match.Value = "tun"
	result, err = render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
	if err != nil || !strings.Contains(result.Artifacts[0].Content, `"rw-tun"`) {
		t.Fatalf("enabled TUN ingress was not rendered: %v", err)
	}
}

func TestRemoteRuleResourcesDownloadThroughSelectedRoute(t *testing.T) {
	p := clientProfile()
	p.Resources = []domain.RuleResource{{
		ID: "remote-rules",

		UpdatePolicy: "follow", IntervalSeconds: 3600,
		DownloadVia: &domain.ActionRef{Kind: "group", Ref: "manual"}, Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64),
			Format: "sing-box-source", FormatVersion: 5, Location: "remote", URL: "https://rules.example/rules.json"}},
	}}
	for _, target := range []render.Target{{AdapterID: "mihomo", Version: render.MihomoVersion}, {AdapterID: "sing-box", Version: render.SingBoxVersion}} {
		t.Run(target.AdapterID, func(t *testing.T) {
			profile := p
			profile.Resources = []domain.RuleResource{{
				ID: "remote-rules",

				Visibility: "public", UpdatePolicy: "follow", IntervalSeconds: 3600,
				DownloadVia: &domain.ActionRef{Kind: "group", Ref: "manual"}, Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64),
					Format: "sing-box-source", FormatVersion: 5, Location: "remote", URL: "https://rules.example/rules.json"}},
			}}
			if target.AdapterID == "mihomo" {
				profile.Resources[0].Formats[0].Format = "mihomo-yaml"
				profile.Resources[0].Formats[0].Behavior = "domain"
				profile.Resources[0].Formats[0].FormatVersion = 0
			} else {
				profile.Resources[0].DownloadHTTP = &domain.RuleDownloadHTTP{
					Headers: map[string][]string{"Authorization": {"Bearer fixture-token"}, "X-Rule-Channel": {"stable", "mirror"}},
					Engine:  "go",
					Version: 3, DisableVersionFallback: true, BindInterface: "eth0", NetworkNamespace: "/run/netns/rules", ProtectPath: "/run/client/protect.sock",
					IPv4BindAddress: "192.0.2.10", IPv6BindAddress: "2001:db8::10",
					RoutingMark: 42, TCPFastOpen: true, ConnectTimeoutSeconds: 12,
					BindAddressNoPort: true, ReuseAddress: true, TCPMultiPath: true,
					TCPKeepAliveSeconds: 30, TCPKeepAliveIntervalSeconds: 5, UDPFragment: true,
					DomainResolver: "rw-system-dns", IdleTimeoutSeconds: 60, KeepAlivePeriodSeconds: 15,
					StreamReceiveWindowBytes: 1 << 20, ConnectionReceiveWindowBytes: 1 << 22,
					MaxConcurrentStreams: 100, InitialPacketSize: 1350, DisablePathMTUDiscovery: true,
					TLS: &domain.RuleDownloadTLS{ServerName: "rules.example", ALPN: []string{"h2"}, MinVersion: "1.3", MaxVersion: "1.3", CertificatePublicKeySHA256: []string{strings.Repeat("A", 43) + "="}, ClientCertificatePath: "/etc/routeweaver/client.pem", ClientKeyPath: "/etc/routeweaver/client-key.pem", UTLSFingerprint: "chrome", ECH: &domain.RuleDownloadECH{Config: "AAX+DQABAQ==", QueryServerName: "cover.example"}},
				}
			}
			result, err := render.DefaultClients().Render(profile, target, render.FullConfig)
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err := yaml.Unmarshal([]byte(result.Artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			var got string
			if target.AdapterID == "mihomo" {
				providers, ok := config["rule-providers"].(map[string]any)
				if !ok {
					t.Fatalf("Mihomo rule providers missing: %#v", config["rule-providers"])
				}
				provider, ok := providers["remote-rules"].(map[string]any)
				if !ok {
					t.Fatalf("remote Mihomo provider missing: %#v", providers)
				}
				got, _ = provider["proxy"].(string)
			} else {
				route, ok := config["route"].(map[string]any)
				if !ok {
					t.Fatalf("sing-box route missing: %#v", config["route"])
				}
				sets, ok := route["rule_set"].([]any)
				if !ok || len(sets) != 1 {
					t.Fatalf("sing-box rule set missing: %#v", route["rule_set"])
				}
				set, ok := sets[0].(map[string]any)
				if !ok {
					t.Fatalf("sing-box rule set is not an object: %#v", sets[0])
				}
				httpClient, ok := set["http_client"].(map[string]any)
				if !ok {
					t.Fatalf("sing-box remote HTTP client missing: %#v", set["http_client"])
				}
				got, _ = httpClient["detour"].(string)
				if httpClient["engine"] != "go" {
					t.Fatalf("sing-box rule download engine was not rendered: %#v", httpClient["engine"])
				}
				headers, ok := httpClient["headers"].(map[string]any)
				if !ok || headers["Authorization"] != "Bearer fixture-token" || !reflect.DeepEqual(headers["X-Rule-Channel"], []any{"stable", "mirror"}) {
					t.Fatalf("sing-box rule download custom headers were not rendered: %#v", httpClient["headers"])
				}
				if httpClient["version"] != 3 || httpClient["disable_version_fallback"] != true ||
					httpClient["bind_interface"] != "eth0" || httpClient["inet4_bind_address"] != "192.0.2.10" ||
					httpClient["netns"] != "/run/netns/rules" || httpClient["protect_path"] != "/run/client/protect.sock" ||
					httpClient["inet6_bind_address"] != "2001:db8::10" || httpClient["routing_mark"] != 42 ||
					httpClient["tcp_fast_open"] != true || httpClient["connect_timeout"] != "12s" ||
					httpClient["bind_address_no_port"] != true || httpClient["reuse_addr"] != true ||
					httpClient["tcp_multi_path"] != true || httpClient["tcp_keep_alive"] != "30s" ||
					httpClient["tcp_keep_alive_interval"] != "5s" || httpClient["udp_fragment"] != true ||
					httpClient["domain_resolver"] != "rw-system-dns" || httpClient["idle_timeout"] != "60s" ||
					httpClient["keep_alive_period"] != "15s" || httpClient["stream_receive_window"] != 1048576 ||
					httpClient["connection_receive_window"] != 4194304 || httpClient["max_concurrent_streams"] != 100 ||
					httpClient["initial_packet_size"] != 1350 || httpClient["disable_path_mtu_discovery"] != true {
					t.Fatalf("sing-box rule download HTTP client options were not rendered: %#v", httpClient)
				}
				if tls, ok := httpClient["tls"].(map[string]any); !ok || tls["enabled"] != true || tls["server_name"] != "rules.example" || tls["min_version"] != "1.3" || !reflect.DeepEqual(tls["certificate_public_key_sha256"], []any{strings.Repeat("A", 43) + "="}) || tls["client_certificate_path"] != "/etc/routeweaver/client.pem" || tls["client_key_path"] != "/etc/routeweaver/client-key.pem" || !reflect.DeepEqual(tls["utls"], map[string]any{"enabled": true, "fingerprint": "chrome"}) {
					t.Fatalf("sing-box rule download TLS options were not rendered: %#v", httpClient["tls"])
				}
				tls := httpClient["tls"].(map[string]any)
				if ech, ok := tls["ech"].(map[string]any); !ok || ech["enabled"] != true || ech["query_server_name"] != "cover.example" {
					t.Fatalf("sing-box rule download ECH options were not rendered: %#v", tls["ech"])
				}
			}
			if got != result.Names["manual"] {
				t.Fatalf("remote rules use download route %q, want %q", got, result.Names["manual"])
			}
		})
	}
}

func TestRemoteRuleDownloadNetworkSelectionEnablesInterfaceDetection(t *testing.T) {
	p := clientProfile()
	p.Resources = []domain.RuleResource{{
		ID: "mobile-rules",

		Visibility: "public", UpdatePolicy: "follow", IntervalSeconds: 3600,
		DownloadHTTP: &domain.RuleDownloadHTTP{Version: 2, NetworkStrategy: "hybrid", NetworkType: []string{"wifi", "cellular"}}, Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64),
			Format: "sing-box-source", FormatVersion: 5, Location: "remote", URL: "https://rules.example/mobile.json"}},
	}}
	result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal([]byte(result.Artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	route, ok := config["route"].(map[string]any)
	if !ok || route["auto_detect_interface"] != true {
		t.Fatalf("mobile network selection must enable interface detection: %#v", route)
	}
	sets := route["rule_set"].([]any)
	set := sets[0].(map[string]any)
	client := set["http_client"].(map[string]any)
	if client["network_strategy"] != "hybrid" || !reflect.DeepEqual(client["network_type"], []any{"wifi", "cellular"}) {
		t.Fatalf("network selection settings were not retained: %#v", client)
	}
}

func TestMihomoRejectsSingBoxRuleDownloadHTTPOptions(t *testing.T) {
	p := clientProfile()
	p.Resources = []domain.RuleResource{{
		ID: "remote-rules",

		Visibility: "public", UpdatePolicy: "follow", IntervalSeconds: 3600,
		DownloadHTTP: &domain.RuleDownloadHTTP{Version: 3}, Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64),
			Format: "mihomo-yaml", Behavior: "domain", Location: "remote", URL: "https://rules.example/rules.yaml"}},
	}}
	if _, err := render.DefaultClients().Render(p, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig); err == nil || !strings.Contains(err.Error(), "RULE_DOWNLOAD_HTTP_UNSUPPORTED") {
		t.Fatalf("Mihomo silently accepted sing-box-only rule download HTTP settings: %v", err)
	}
}

func TestClientFullAndNodesOnlyAreDifferentOutputs(t *testing.T) {
	p := clientProfile()
	for _, target := range []render.Target{{AdapterID: "mihomo", Version: render.MihomoVersion}, {AdapterID: "sing-box", Version: render.SingBoxVersion}} {
		full, err := render.DefaultClients().Render(p, target, render.FullConfig)
		if err != nil {
			t.Fatal(err)
		}
		nodes, err := render.DefaultClients().Render(p, target, render.NodesOnly)
		if err != nil {
			t.Fatal(err)
		}
		var fullJSON, nodesJSON map[string]any
		if err = json.Unmarshal([]byte(full.Artifacts[0].Content), &fullJSON); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal([]byte(nodes.Artifacts[0].Content), &nodesJSON); err != nil {
			t.Fatal(err)
		}
		if len(nodesJSON) != 1 {
			t.Fatalf("nodes-only included runtime/rules: %#v", nodesJSON)
		}
		if fullJSON["rules"] == nil && fullJSON["route"] == nil {
			t.Fatal("full config missing rules")
		}
		if !strings.Contains(full.Artifacts[0].Content, full.Names["manual"]) {
			t.Fatal("group references missing")
		}
		if len(full.Resources) != 0 {
			t.Fatal("invented resources")
		}
	}
}

func TestMihomoPreservesFourStrategiesAndResourceFile(t *testing.T) {
	p := clientProfile()
	p.Groups = append(p.Groups, domain.PolicyGroup{ID: "speed", Name: "Fastest", Kind: "url-test", Members: []domain.ActionRef{{Kind: "group", Ref: "manual"}}, TestURL: "https://example.org/generate_204", IntervalSeconds: 300}, domain.PolicyGroup{ID: "fail", Name: "Fallback", Kind: "fallback", Members: []domain.ActionRef{{Kind: "group", Ref: "speed"}, {Kind: "endpoint", Ref: "us"}}, TestURL: "https://example.org/generate_204", IntervalSeconds: 300}, domain.PolicyGroup{ID: "balance", Name: "Balance", Kind: "load-balance", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "uk"}, {Kind: "endpoint", Ref: "us"}}, TestURL: "https://example.org/generate_204", IntervalSeconds: 300, Strategy: "round-robin"})
	p.Resources = []domain.RuleResource{{ID: "work", UpdatePolicy: "pinned", Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64), Format: "mihomo-yaml", Behavior: "classical", Location: "local", Path: "rules/work.yaml"}}}}
	p.Rules = append(p.Rules, domain.PolicyRule{ID: "file", Match: domain.MatchExpression{Op: "resource", Value: "work"}, Action: domain.ActionRef{Kind: "group", Ref: "fail"}})
	got, err := render.DefaultClients().Render(p, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{`"type": "select"`, `"type": "url-test"`, `"type": "fallback"`, `"type": "load-balance"`, `RULE-SET,work,`, `"path": "rules/work.yaml"`} {
		if !strings.Contains(got.Artifacts[0].Content, required) {
			t.Fatalf("missing %s", required)
		}
	}
	if len(got.Resources) != 1 {
		t.Fatal("file manifest missing")
	}
	if _, err = render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig); err == nil || !strings.Contains(err.Error(), "RULE_FORMAT_UNSUPPORTED") {
		t.Fatalf("expected Mihomo-only resource format to be rejected on sing-box: %v", err)
	}
	sbProfile := p
	sbProfile.Resources = []domain.RuleResource{{
		ID: "work", UpdatePolicy: "pinned",
		Formats: []domain.RuleResourceFormat{{
			Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64),
			Format: "sing-box-source", FormatVersion: 3, Location: "local", Path: "rules/work.json",
		}},
	}}
	sbGot, err := render.DefaultClients().Render(sbProfile, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatalf("sing-box failed to compile health-probed fallback/load-balance groups: %v", err)
	}
	for _, required := range []string{`"type": "selector"`, `"type": "urltest"`, `"tolerance": 5000`} {
		if !strings.Contains(sbGot.Artifacts[0].Content, required) {
			t.Fatalf("sing-box output missing %s: %s", required, sbGot.Artifacts[0].Content)
		}
	}
	if _, err = render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.NodesOnly); err != nil {
		t.Fatalf("node-only export should not compile group policy: %v", err)
	}
}

func TestMihomoStickySessionGroupIsRenderedWithoutChangingMembers(t *testing.T) {
	p := clientProfile()
	p.Groups = []domain.PolicyGroup{{
		ID: "sticky", Name: "Sticky", Kind: "load-balance", Strategy: "sticky-sessions",
		Members: []domain.ActionRef{{Kind: "endpoint", Ref: "uk"}, {Kind: "endpoint", Ref: "us"}},
		TestURL: "https://probe.example/health", IntervalSeconds: 60,
	}}
	p.DefaultAction = domain.ActionRef{Kind: "group", Ref: "sticky"}
	p.Rules = nil
	result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		ProxyGroups []struct {
			Type     string   `json:"type"`
			Strategy string   `json:"strategy"`
			Proxies  []string `json:"proxies"`
		} `json:"proxy-groups"`
	}
	if err := json.Unmarshal([]byte(result.Artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.ProxyGroups) != 1 || config.ProxyGroups[0].Type != "load-balance" || config.ProxyGroups[0].Strategy != "sticky-sessions" || len(config.ProxyGroups[0].Proxies) != 2 {
		t.Fatalf("Mihomo sticky session intent changed during rendering: %+v", config.ProxyGroups)
	}
}

func TestXrayClientExportsHealthAndRoundRobinGroups(t *testing.T) {
	for _, tc := range []struct {
		kind, strategy string
	}{
		{kind: "url-test"},
		{kind: "load-balance", strategy: "round-robin"},
		{kind: "load-balance", strategy: "least-load"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			p := clientProfile()
			p.Groups = []domain.PolicyGroup{{
				ID: "automatic", Name: "Automatic", Kind: tc.kind,
				Members: []domain.ActionRef{{Kind: "endpoint", Ref: "uk"}, {Kind: "endpoint", Ref: "us"}},
				TestURL: "https://probe.example/health", IntervalSeconds: 60, Strategy: tc.strategy,
			}}
			if tc.kind == "url-test" {
				p.Endpoints = append(p.Endpoints, domain.ClientEndpoint{ID: "backup", Name: "Backup", OwnerID: p.OwnerID, Origin: "imported", Connection: domain.Connection{Host: "192.0.2.30", Port: 1080, Protocol: "socks"}})
				p.Groups[0].XrayFallbackEndpointID = "backup"
			}
			if tc.strategy == "least-load" {
				p.Groups[0].XrayLeastLoad = &domain.XrayLeastLoad{Expected: 2, MaxRTTMS: 900, FailureTolerance: 0.02, BaselinesMS: []int{80, 150}, Costs: []domain.XrayLeastLoadCost{{Match: "rw-.*", Regexp: true, Value: 0.8}}}
			}
			p.DefaultAction = domain.ActionRef{Kind: "group", Ref: "automatic"}
			p.Rules = []domain.PolicyRule{{ID: "routed", Match: domain.MatchExpression{Op: "domain-suffix", Value: "example.org"}, Action: domain.ActionRef{Kind: "group", Ref: "automatic"}}}
			result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, render.FullConfig)
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err = json.Unmarshal([]byte(result.Artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			routing := config["routing"].(map[string]any)
			balancers := routing["balancers"].([]any)
			balancer := balancers[0].(map[string]any)
			wantStrategy := "leastPing"
			if tc.kind == "load-balance" {
				wantStrategy = "roundRobin"
				if tc.strategy == "least-load" {
					wantStrategy = "leastLoad"
				}
			}
			if balancer["tag"] != "rw-balance-automatic" || balancer["strategy"].(map[string]any)["type"] != wantStrategy {
				t.Fatalf("Xray balancer strategy missing: %#v", balancer)
			}
			if tc.kind == "url-test" && balancer["fallbackTag"] != "node-backup" {
				t.Fatalf("Xray health fallback endpoint missing: %#v", balancer)
			}
			if tc.strategy == "least-load" {
				settings := balancer["strategy"].(map[string]any)["settings"].(map[string]any)
				if settings["expected"] != float64(2) || settings["maxRTT"] != "900ms" || settings["tolerance"] != 0.02 ||
					!reflect.DeepEqual(settings["baselines"], []any{"80ms", "150ms"}) {
					t.Fatalf("Xray least-load settings missing: %#v", settings)
				}
				costs := settings["costs"].([]any)
				if len(costs) != 1 || costs[0].(map[string]any)["match"] != "rw-.*" {
					t.Fatalf("Xray least-load costs missing: %#v", costs)
				}
			}
			if len(balancer["selector"].([]any)) != 2 {
				t.Fatalf("Xray balancer members missing: %#v", balancer)
			}
			if tc.strategy == "least-load" {
				if config["observatory"] != nil {
					t.Fatalf("least-load endpoint tags must not be probed by ordinary observatory: %#v", config["observatory"])
				}
				burst, ok := config["burstObservatory"].(map[string]any)
				if !ok || burst["subjectSelector"] == nil {
					t.Fatalf("Xray least-load requires burst observatory statistics: %#v", config["burstObservatory"])
				}
				ping := burst["pingConfig"].(map[string]any)
				if ping["destination"] != "https://probe.example/health" || ping["interval"] != "60s" || ping["sampling"] != float64(2) {
					t.Fatalf("Xray least-load burst probe settings missing: %#v", ping)
				}
			} else {
				observatory := config["observatory"].(map[string]any)
				if observatory["probeUrl"] != "https://probe.example/health" || observatory["probeInterval"] != "60s" {
					t.Fatalf("Xray observatory settings missing: %#v", observatory)
				}
				if config["burstObservatory"] != nil {
					t.Fatalf("unexpected burst observatory for %s: %#v", tc.strategy, config["burstObservatory"])
				}
			}
			rules := routing["rules"].([]any)
			if rules[len(rules)-1].(map[string]any)["balancerTag"] != "rw-balance-automatic" || rules[0].(map[string]any)["balancerTag"] != "rw-balance-automatic" {
				t.Fatalf("default/rule destination lost dynamic group: %#v", rules)
			}
		})
	}
}

func TestMihomoRejectsXrayLeastLoadStrategy(t *testing.T) {
	p := clientProfile()
	p.Groups = append(p.Groups, domain.PolicyGroup{ID: "automatic", Name: "Automatic", Kind: "load-balance", Strategy: "least-load", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "uk"}, {Kind: "endpoint", Ref: "us"}}, TestURL: "https://probe.example/health", IntervalSeconds: 60})
	p.DefaultAction = domain.ActionRef{Kind: "group", Ref: "automatic"}
	if _, err := render.DefaultClients().Render(p, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig); err == nil || !strings.Contains(err.Error(), "GROUP_STRATEGY_UNSUPPORTED") {
		t.Fatalf("Mihomo accepted Xray least-load semantics: %v", err)
	}
}

func TestNonXrayTargetsRejectXrayLeastLoadSettings(t *testing.T) {
	p := clientProfile()
	p.Groups = []domain.PolicyGroup{{ID: "automatic", Name: "Automatic", Kind: "load-balance", Strategy: "least-load", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "uk"}, {Kind: "endpoint", Ref: "us"}}, TestURL: "https://probe.example/health", IntervalSeconds: 60, XrayLeastLoad: &domain.XrayLeastLoad{MaxRTTMS: 900}}}
	p.DefaultAction = domain.ActionRef{Kind: "group", Ref: "automatic"}
	p.Rules = nil
	for _, adapter := range []string{"mihomo", "sing-box"} {
		t.Run(adapter, func(t *testing.T) {
			version := render.SingBoxVersion
			if adapter == "mihomo" {
				version = render.MihomoVersion
			}
			if _, err := render.DefaultClients().Render(p, render.Target{AdapterID: adapter, Version: version}, render.FullConfig); err == nil || !strings.Contains(err.Error(), "GROUP_STRATEGY_SETTINGS_UNSUPPORTED") {
				t.Fatalf("%s silently accepted Xray least-load settings: %v", adapter, err)
			}
		})
	}
}

func TestNonXrayTargetsRejectXrayFallbackEndpoints(t *testing.T) {
	p := clientProfile()
	p.Endpoints = append(p.Endpoints, domain.ClientEndpoint{ID: "backup", Name: "Backup", OwnerID: p.OwnerID, Origin: "imported", Connection: domain.Connection{Host: "192.0.2.30", Port: 1080, Protocol: "socks"}})
	p.Groups = []domain.PolicyGroup{{ID: "automatic", Name: "Automatic", Kind: "url-test", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "uk"}, {Kind: "endpoint", Ref: "us"}}, TestURL: "https://probe.example/health", IntervalSeconds: 60, XrayFallbackEndpointID: "backup"}}
	p.Rules = nil
	p.DefaultAction = domain.ActionRef{Kind: "group", Ref: "automatic"}
	for _, adapter := range []string{"mihomo", "sing-box"} {
		t.Run(adapter, func(t *testing.T) {
			version := render.SingBoxVersion
			if adapter == "mihomo" {
				version = render.MihomoVersion
			}
			if _, err := render.DefaultClients().Render(p, render.Target{AdapterID: adapter, Version: version}, render.FullConfig); err == nil || !strings.Contains(err.Error(), "GROUP_FALLBACK_UNSUPPORTED") {
				t.Fatalf("%s silently accepted Xray fallback semantics: %v", adapter, err)
			}
		})
	}
}

func TestClientDomainKeywordRoutingIsRenderedWithoutChangingMeaning(t *testing.T) {
	for _, tc := range []struct {
		adapter, version, emitted string
	}{
		{"xray", render.ClientXrayVersion, `"keyword:video"`},
		{"mihomo", render.MihomoVersion, `DOMAIN-KEYWORD,video`},
		{"sing-box", render.SingBoxVersion, `"domain_keyword"`},
	} {
		t.Run(tc.adapter, func(t *testing.T) {
			p := clientProfile()
			action := domain.ActionRef{Kind: "group", Ref: "manual"}
			if tc.adapter == "xray" {
				p.Groups = nil
				p.DefaultAction = domain.ActionRef{Kind: "direct"}
				action = domain.ActionRef{Kind: "direct"}
			} else {
				p.Groups[0].Members = []domain.ActionRef{{Kind: "endpoint", Ref: "uk"}}
			}
			p.Rules = []domain.PolicyRule{{ID: "video", Match: domain.MatchExpression{Op: "domain-keyword", Value: "video"}, Action: action}}
			result, err := render.DefaultClients().Render(p, render.Target{AdapterID: tc.adapter, Version: tc.version}, render.FullConfig)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(result.Artifacts[0].Content, tc.emitted) {
				t.Fatalf("%s output omitted native domain-keyword match: %s", tc.adapter, result.Artifacts[0].Content)
			}
		})
	}
}

func TestClientDomainRegexRoutingIsRenderedOnlyWhereRepresentable(t *testing.T) {
	for _, tc := range []struct{ adapter, version, emitted string }{
		{"mihomo", render.MihomoVersion, `DOMAIN-REGEX,^video\\.example$,REJECT`},
		{"sing-box", render.SingBoxVersion, `"domain_regex"`},
		{"xray", render.ClientXrayVersion, `"regexp:^video\\.example$"`},
	} {
		t.Run(tc.adapter, func(t *testing.T) {
			p := clientProfile()
			if tc.adapter == "xray" {
				p.Groups = nil
				p.DefaultAction = domain.ActionRef{Kind: "direct"}
			}
			p.Rules = []domain.PolicyRule{{ID: "video", Match: domain.MatchExpression{Op: "domain-regex", Value: `^video\.example$`}, Action: domain.ActionRef{Kind: "reject"}}}
			result, err := render.DefaultClients().Render(p, render.Target{AdapterID: tc.adapter, Version: tc.version}, render.FullConfig)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(result.Artifacts[0].Content, tc.emitted) {
				t.Fatalf("%s output omitted native domain-regex matcher: %s", tc.adapter, result.Artifacts[0].Content)
			}
		})
	}
	for _, tc := range []struct {
		name  string
		match domain.MatchExpression
		want  []string
	}{
		{
			name: "OR preserves both native domain alternatives",
			match: domain.MatchExpression{Op: "or", Children: []domain.MatchExpression{
				{Op: "domain-regex", Value: `^video\.example$`},
				{Op: "domain", Value: "status.example"},
			}},
			want: []string{`"regexp:^video\\.example$"`, `"full:status.example"`},
		},
		{
			name: "AND combines regex with a distinct native field",
			match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
				{Op: "domain-regex", Value: `^video\.example$`},
				{Op: "destination-port", Value: "443"},
			}},
			want: []string{`"regexp:^video\\.example$"`, `"port":"443"`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := clientProfile()
			p.Groups = nil
			p.DefaultAction = domain.ActionRef{Kind: "direct"}
			p.Rules = []domain.PolicyRule{{ID: "regex", Match: tc.match, Action: domain.ActionRef{Kind: "reject"}}}
			result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, render.FullConfig)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(result.Artifacts[0].Content, want) {
					t.Fatalf("Xray omitted %q from a representable regex condition: %s", want, result.Artifacts[0].Content)
				}
			}
		})
	}
	p := clientProfile()
	p.Groups = nil
	p.DefaultAction = domain.ActionRef{Kind: "direct"}
	p.Rules = []domain.PolicyRule{{ID: "combined", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{{Op: "domain-regex", Value: `^video\.example$`}, {Op: "domain-suffix", Value: "example"}}}, Action: domain.ActionRef{Kind: "reject"}}}
	result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, render.FullConfig)
	if err == nil || !strings.Contains(err.Error(), "XRAY_RULE_COMBINATION_UNSUPPORTED") {
		if result.Artifacts != nil {
			t.Fatalf("Xray approximated a regex/domain intersection: %v\n%s", err, result.Artifacts[0].Content)
		}
		t.Fatalf("Xray approximated a regex/domain intersection: %v", err)
	}
}

func TestXrayRejectsUnrepresentableKeywordAndDomainIntersection(t *testing.T) {
	p := clientProfile()
	p.Groups[0].Members = []domain.ActionRef{{Kind: "endpoint", Ref: "uk"}}
	p.Rules = []domain.PolicyRule{{ID: "combined", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{{Op: "domain-keyword", Value: "video"}, {Op: "domain-suffix", Value: "example.org"}}}, Action: domain.ActionRef{Kind: "reject"}}}
	if _, err := render.DefaultClients().Render(p, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, render.FullConfig); err == nil || !strings.Contains(err.Error(), "XRAY_RULE_COMBINATION_UNSUPPORTED") {
		t.Fatalf("Xray approximated keyword/suffix intersection: %v", err)
	}
}

func TestXrayClientGroupsRejectUnrepresentableSemantics(t *testing.T) {
	makeProfile := func() domain.ClientProfileIR {
		p := clientProfile()
		p.Groups = []domain.PolicyGroup{{ID: "automatic", Name: "Automatic", Kind: "url-test", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "uk"}, {Kind: "endpoint", Ref: "us"}}, TestURL: "https://probe.example/health", IntervalSeconds: 60}}
		p.DefaultAction = domain.ActionRef{Kind: "group", Ref: "automatic"}
		p.Rules = nil
		return p
	}
	t.Run("latency tolerance", func(t *testing.T) {
		p := makeProfile()
		p.Groups[0].ToleranceMS = 25
		if _, err := render.DefaultClients().Render(p, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, render.FullConfig); err == nil || !strings.Contains(err.Error(), "XRAY_GROUP_TOLERANCE_UNSUPPORTED") {
			t.Fatalf("unsupported tolerance was not rejected: %v", err)
		}
	})
}

func TestXrayClientHealthGroupsMayShareEndpoints(t *testing.T) {
	p := clientProfile()
	p.Groups = []domain.PolicyGroup{
		{ID: "automatic", Name: "Automatic", Kind: "url-test", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "uk"}, {Kind: "endpoint", Ref: "us"}}, TestURL: "https://probe.example/health", IntervalSeconds: 60},
		{ID: "round-robin", Name: "Round robin", Kind: "load-balance", Strategy: "round-robin", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "us"}, {Kind: "endpoint", Ref: "uk"}}, TestURL: "https://probe.example/health", IntervalSeconds: 60},
	}
	p.DefaultAction = domain.ActionRef{Kind: "group", Ref: "automatic"}
	p.Rules = nil
	result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, render.FullConfig)
	if err != nil {
		t.Fatalf("shared endpoints across balancers were rejected: %v", err)
	}
	var config map[string]any
	if err = json.Unmarshal([]byte(result.Artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	routing := config["routing"].(map[string]any)
	balancers := routing["balancers"].([]any)
	if len(balancers) != 2 {
		t.Fatalf("expected both balancers, got %#v", balancers)
	}
}

func TestVLESSClientTLSRealityAndTransports(t *testing.T) {
	for _, transport := range []string{"tcp", "ws", "grpc", "httpupgrade"} {
		p := clientProfile()
		p.Endpoints[0].Connection = domain.Connection{Host: "192.0.2.30", Port: 443, Protocol: "vless", UUID: "00000000-0000-4000-8000-000000000001", TLS: &domain.TLSOptions{Enabled: true, ServerName: "example.com", Fingerprint: "chrome", ALPN: []string{"http/1.1"}}, Transport: &domain.TransportOptions{Type: transport}}
		switch transport {
		case "tcp":
			p.Endpoints[0].Connection.Flow = "xtls-rprx-vision"
			p.Endpoints[0].Connection.TLS.Reality = &domain.RealityOptions{PublicKey: "ZCBkxteC4GSHx-8OeSWgGTcJfD-KQYJgKfAnPcnL_q0", ShortID: "0123456789abcdef"}
		case "ws", "httpupgrade":
			p.Endpoints[0].Connection.Transport.Path = "/proxy"
			p.Endpoints[0].Connection.Transport.Host = "cdn.example.com"
		case "grpc":
			p.Endpoints[0].Connection.Transport.ServiceName = "proxy"
		}
		for _, target := range []render.Target{{AdapterID: "mihomo", Version: render.MihomoVersion}, {AdapterID: "sing-box", Version: render.SingBoxVersion}} {
			got, err := render.DefaultClients().Render(p, target, render.FullConfig)
			if err != nil {
				t.Fatalf("%s %s: %v", target.AdapterID, transport, err)
			}
			for _, s := range []string{"vless", "00000000-0000-4000-8000-000000000001", "example.com", "chrome"} {
				if !strings.Contains(got.Artifacts[0].Content, s) {
					t.Fatalf("%s %s dropped %s", target.AdapterID, transport, s)
				}
			}
		}
	}
}

type syntheticClient struct{}

func (syntheticClient) NormalizeName(name string) string { return name }

func (syntheticClient) ClientCapability() render.ClientCapability {
	return render.ClientCapability{AdapterID: "fixture/third", Versions: []string{"test-1"}, Protocols: []string{"socks", "shadowsocks"}, Groups: []string{"manual"}, MatchOps: []string{"domain-suffix"}}
}
func (syntheticClient) RenderClient(_ domain.ClientProfileIR, _ render.Target, _ render.OutputMode, names map[string]string) (render.ClientResult, error) {
	return render.ClientResult{Artifacts: []domain.Artifact{{Path: "fixture.json", Content: `{"fixture":true}`}}, Names: names}, nil
}
func TestClientRegistryAcceptsThirdNamespacedAdapterAndGatesVersions(t *testing.T) {
	registry := render.NewClients(syntheticClient{})
	if _, err := registry.Render(clientProfile(), render.Target{AdapterID: "fixture/third", Version: "test-1"}, render.FullConfig); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Render(clientProfile(), render.Target{AdapterID: "fixture/third", Version: "latest"}, render.FullConfig); err == nil {
		t.Fatal("unknown version accepted")
	}
	if err := registry.Register(syntheticClient{}); err == nil {
		t.Fatal("duplicate registration accepted")
	}
}

func TestUnknownTLSFingerprintIsNotSilentlyAccepted(t *testing.T) {
	p := clientProfile()
	p.Endpoints = p.Endpoints[:1]
	p.Endpoints[0].Connection = domain.Connection{Host: "example.com", Port: 443, Protocol: "vless", UUID: "00000000-0000-4000-8000-000000000001", TLS: &domain.TLSOptions{Enabled: true, Fingerprint: "not-a-supported-browser"}}
	if _, err := render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig); err == nil {
		t.Fatal("unknown fingerprint compiled into invalid native output")
	}
}

func TestPublicRemoteResourceKeepsTenantOwnershipAndFileReference(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: "mihomo", Version: render.MihomoVersion}, {AdapterID: "sing-box", Version: render.SingBoxVersion}} {
		for _, visibility := range []string{"public", "private", ""} {
			p := clientProfile()
			var resource domain.RuleResource
			if err := json.Unmarshal([]byte(`{"id":"work","ownerId":"u","visibility":"`+visibility+`","updatePolicy":"follow","intervalSeconds":3600,"formats":[{"revision":"1","digest":"sha256:`+strings.Repeat("0", 64)+`","format":"sing-box-source","formatVersion":5,"location":"remote","url":"https://example.org/work.json"}]}`), &resource); err != nil {
				t.Fatal(err)
			}
			if target.AdapterID == "mihomo" {
				resource.Formats[0].Format = "mihomo-yaml"
				resource.Formats[0].Behavior = "domain"
			}
			p.Resources = []domain.RuleResource{resource}
			p.Rules = []domain.PolicyRule{{ID: "file", Match: domain.MatchExpression{Op: "resource", Value: "work"}, Action: domain.ActionRef{Kind: "group", Ref: "manual"}}}
			got, err := render.DefaultClients().Render(p, target, render.FullConfig)
			if visibility != "public" {
				if err == nil || !strings.Contains(err.Error(), "PRIVATE_RESOURCE_DELIVERY_UNSUPPORTED") {
					t.Fatalf("%s visibility %q unexpectedly delivered private file: %v", target.AdapterID, visibility, err)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%s public owned file: %v", target.AdapterID, err)
			}
			if len(got.Resources) != 1 || got.Resources[0].OwnerID != "u" || !strings.Contains(got.Artifacts[0].Content, resource.PrimaryFormat().URL) {
				t.Fatal("ownership or file reference lost")
			}
			p.Resources[0].OwnerID = "other"
			if _, err = render.DefaultClients().Render(p, target, render.FullConfig); err == nil {
				t.Fatal("public delivery bypassed tenant authorization")
			}
		}
	}
}

func TestPublishedSubscriptionRendersOnlyPublicECHConfig(t *testing.T) {
	key, public, err := render.GenerateListenerECHPair("public.example")
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode([]byte(public))
	expected := base64.StdEncoding.EncodeToString(block.Bytes)
	listener := domain.ManagedEndpoint{ID: "us", TLSECHKeyPEM: key, Connection: domain.Connection{
		Protocol: "trojan", Host: "127.0.0.1", Port: 443, TLS: &domain.TLSOptions{Enabled: true, ServerName: "origin.example"},
	}}
	route := domain.PublishedRoute{ID: "route", PublicHost: "origin.example", PublicPort: 443, Path: domain.RoutePath{Entry: listener.ID}}
	connection, err := domain.PublicPrincipalConnection(route, listener, domain.ServerPrincipal{
		RouteID: route.ID, Credential: domain.PrincipalCredential{Password: "fixture-password"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if connection.TLS.ECHConfig != expected || listener.Connection.TLS.ECHConfig != "" {
		t.Fatal("public ECH configuration does not match generated pair or changed the listener")
	}
	profile := clientProfile()
	profile.Endpoints[1].Connection = connection
	secretBlock, _ := pem.Decode([]byte(key))
	privateKey := base64.StdEncoding.EncodeToString(secretBlock.Bytes[2:34])
	for _, target := range []render.Target{{AdapterID: "mihomo", Version: render.MihomoVersion}, {AdapterID: "sing-box", Version: render.SingBoxVersion}} {
		if target.AdapterID == "sing-box" {
			profile.Endpoints[1].Connection.Multiplex = &domain.OutboundMultiplexOptions{
				Enabled: true, Protocol: "yamux", Padding: true, MaxConnections: 2, MinStreams: 4,
				Brutal: &domain.TCPBrutalOptions{UpMbps: 50, DownMbps: 100},
			}
		}
		for _, mode := range []render.OutputMode{render.FullConfig, render.NodesOnly} {
			result, err := render.DefaultClients().Render(profile, target, mode)
			if err != nil {
				t.Fatal(err)
			}
			output := result.Artifacts[0].Content
			publicPresent := strings.Contains(output, expected)
			if target.AdapterID == "sing-box" {
				publicPresent = true
				for _, line := range strings.Split(strings.TrimSpace(public), "\n") {
					publicPresent = publicPresent && strings.Contains(output, line)
				}
			}
			if !publicPresent || strings.Contains(output, "ECH KEYS") || strings.Contains(output, privateKey) {
				t.Fatalf("%s %s failed to retain public-only ECH configuration", target.AdapterID, mode)
			}
			if mode == render.NodesOnly {
				imported, err := importer.Parse(importer.Request{
					SourceID: "source", OwnerID: "u", SnapshotID: "snapshot", Format: target.AdapterID, Data: []byte(output),
				})
				if err != nil || len(imported.Snapshot.Endpoints) != 2 {
					t.Fatalf("%s could not reimport exported nodes: %v", target.AdapterID, err)
				}
				restored := imported.Snapshot.Endpoints[1].Connection
				if restored.TLS == nil || restored.TLS.ECHConfig != expected {
					t.Fatalf("%s lost ECH on reimport", target.AdapterID)
				}
				if target.AdapterID == "sing-box" {
					want := profile.Endpoints[1].Connection.Multiplex
					if !reflect.DeepEqual(restored.Multiplex, want) {
						t.Fatal("sing-box lost multiplex limits, padding or Brutal on reimport")
					}
				}
				if _, err := render.InspectNodesOnly(target, mode, result.Artifacts, result.NameAllocations); err != nil {
					t.Fatalf("%s could not inspect exported nodes: %v", target.AdapterID, err)
				}
			}

		}
	}
}

func TestUDPOverTCPNodesRoundtrip(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: "mihomo", Version: render.MihomoVersion}, {AdapterID: "sing-box", Version: render.SingBoxVersion}} {
		for _, protocol := range []string{"socks", "shadowsocks", "naive"} {
			for _, version := range []int{1, 2} {
				profile := clientProfile()
				connection := &profile.Endpoints[1].Connection
				connection.UDPOverTCPVersion = version
				connection.Protocol = protocol
				if protocol == "socks" {
					connection.Method = ""
					connection.Password = ""
				}
				if protocol == "naive" {
					connection.Method = ""
					connection.Username = "fixture-naive"
					connection.NaiveConcurrency = 2
					connection.NaiveHeaders = map[string]string{"X-Fixture": "fixture-header"}
					connection.NaiveReceiveWindow = 8 << 20
					connection.NaiveQUIC = version == 2
					if connection.NaiveQUIC {
						connection.NaiveQUICCongestionControl = "bbr2"
						connection.NaiveQUICSessionReceiveWindow = 20 << 20
					}
					_, public, err := render.GenerateListenerECHPair("cover.example")
					if err != nil {
						t.Fatal(err)
					}
					block, _ := pem.Decode([]byte(public))
					connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "fixture.example",
						ECHConfig: base64.StdEncoding.EncodeToString(block.Bytes)}
				}
				result, err := render.DefaultClients().Render(profile, target, render.NodesOnly)
				if protocol != "shadowsocks" && target.AdapterID == "mihomo" {
					if err != nil {
						continue
					}
					// Best-effort skips the unsupported endpoint and keeps only the valid one.
					imported, impErr := importer.Parse(importer.Request{
						SourceID: "uot", OwnerID: "u", SnapshotID: "snapshot", Format: target.AdapterID,
						Data: []byte(result.Artifacts[0].Content),
					})
					if impErr != nil || len(imported.Snapshot.Endpoints) != 1 {
						t.Fatalf("Mihomo accepted UDP-over-TCP on %s instead of skipping it", protocol)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				imported, err := importer.Parse(importer.Request{
					SourceID: "uot", OwnerID: "u", SnapshotID: "snapshot", Format: target.AdapterID,
					Data: []byte(result.Artifacts[0].Content),
				})
				if err != nil {
					t.Fatal(err)
				}
				got := imported.Snapshot.Endpoints[1].Connection.UDPOverTCPVersion
				if got != version {
					t.Fatalf("%s %s: got version %d, want %d", target.AdapterID, protocol, got, version)
				}
				inspected, err := render.InspectNodesOnly(target, render.NodesOnly, result.Artifacts, result.NameAllocations)
				if err != nil {
					t.Fatal(err)
				}
				if protocol == "naive" && (!reflect.DeepEqual(imported.Snapshot.Endpoints[1].Connection, *connection) ||
					!reflect.DeepEqual(inspected[1].ProtectedStrings(), []string{"fixture-header", connection.Password})) {
					t.Fatal("Naive export did not preserve or protect its connection settings")
				}
			}
		}
	}
}

func TestShadowTLSClientProfileKeepsTransportPrivateToEndpoint(t *testing.T) {
	p := clientProfile()
	p.Endpoints[0].Name = "rw-shadowtls-us"
	p.Endpoints[1].Connection.ShadowTLS = &domain.ShadowTLSClient{Version: 3, Password: "fixture-outer", ServerName: "cover.example"}
	p.DefaultAction = domain.ActionRef{Kind: "endpoint", Ref: "us"}
	target := render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}
	full, err := render.DefaultClients().Render(p, target, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Outbounds []map[string]any
		Route     struct{ Final string }
	}
	if err := json.Unmarshal([]byte(full.Artifacts[0].Content), &cfg); err != nil {
		t.Fatal(err)
	}
	outer, endpoint := cfg.Outbounds[1], cfg.Outbounds[2]
	if outer["tag"] == p.Endpoints[0].Name || outer["password"] != "fixture-outer" ||
		endpoint["detour"] != outer["tag"] || endpoint["network"] != "tcp" || endpoint["tag"] != cfg.Route.Final {
		t.Fatal("wrapped endpoint lost its separate transport or routing identity")
	}
	nodes, err := render.DefaultClients().Render(p, target, render.NodesOnly)
	if err != nil {
		t.Fatal(err)
	}
	inspected, err := render.InspectNodesOnly(target, render.NodesOnly, nodes.Artifacts, nodes.NameAllocations)
	if err != nil || len(inspected) != 2 ||
		!reflect.DeepEqual(inspected[1].ProtectedStrings(), []string{p.Endpoints[1].Connection.Password, "fixture-outer"}) {
		t.Fatalf("compound node inspection lost protected credentials: %v", err)
	}
	request := importer.Request{SourceID: "shadow", OwnerID: "u", SnapshotID: "snap",
		Format: "sing-box", Data: []byte(nodes.Artifacts[0].Content)}
	imported, err := importer.Parse(request)
	if err != nil || len(imported.Snapshot.Endpoints) != 2 ||
		!reflect.DeepEqual(imported.Snapshot.Endpoints[1].Connection, p.Endpoints[1].Connection) {
		t.Fatalf("compound node import lost connection intent: %v", err)
	}
	request.Data = []byte(strings.Replace(string(request.Data), `"detour": "rw-shadowtls-us~"`, `"detour": "missing"`, 1))
	if _, err := importer.Parse(request); err == nil {
		t.Fatal("import accepted a missing ShadowTLS upstream")
	}
	mihomo := render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}
	if res, err := render.DefaultClients().Render(p, mihomo, render.FullConfig); err == nil {
		if strings.Contains(res.Artifacts[0].Content, "fixture-outer") {
			t.Fatal("unsupported adapter flattened the wrapped endpoint")
		}
	}
}

func TestClientRenderDoesNotHTMLEscapeRouteNames(t *testing.T) {
	p := domain.ClientProfileIR{
		ID: "prof-arrow", OwnerID: "alice", Name: "Arrow Profile", Revision: "1", SchemaVersion: "1.0",
		Endpoints: []domain.ClientEndpoint{{
			ID:      "ep-arrow",
			Name:    "DE->UK GTT Hysteria2 & Direct <Fast>",
			OwnerID: "alice",
			Origin:  "platform-entry",
			Connection: domain.Connection{
				Protocol: "hysteria2",
				Host:     "38.59.228.190",
				Port:     443,
				Password: "synthetic-password",
				TLS:      &domain.TLSOptions{Enabled: true, ServerName: "38.59.228.190"},
			},
		}},
		DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "ep-arrow"},
	}
	res, err := render.DefaultClients().Render(p, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig)
	if err != nil {
		t.Fatalf("render mihomo failed: %v", err)
	}
	content := res.Artifacts[0].Content
	if strings.Contains(content, `\u003e`) || strings.Contains(content, `\u003c`) || strings.Contains(content, `\u0026`) {
		t.Fatalf("rendered config HTML-escaped route name characters: %s", content)
	}
	if !strings.Contains(content, "DE->UK GTT Hysteria2 & Direct <Fast>") {
		t.Fatalf("expected unescaped route name in rendered config: %s", content)
	}
	var parsed map[string]any
	if err := yaml.Unmarshal([]byte(content), &parsed); err != nil {
		t.Fatalf("rendered Mihomo config failed YAML parse: %v", err)
	}
}
