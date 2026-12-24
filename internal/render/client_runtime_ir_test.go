package render

import (
	"encoding/json"
	"strings"
	"testing"

	"routeweaver/internal/domain"

	"gopkg.in/yaml.v3"
)

func boolPtr(v bool) *bool { return &v }

func minimalTestIR(rt domain.ClientRuntime) domain.ClientProfileIR {
	return domain.ClientProfileIR{
		SchemaVersion: "1.0",
		ID:            "p1",
		Name:          "Test",
		OwnerID:       "u1",
		Revision:      "1",
		Endpoints: []domain.ClientEndpoint{
			{
				ID:      "ep1",
				Name:    "Node-1",
				OwnerID: "u1",
				Origin:  "imported",
				Connection: domain.Connection{
					Protocol: "socks",
					Host:     "198.51.100.10",
					Port:     1080,
				},
			},
		},
		Groups: []domain.PolicyGroup{
			{
				ID:      "g1",
				Name:    "Proxy",
				Kind:    "manual",
				Members: []domain.ActionRef{{Kind: "endpoint", Ref: "ep1"}},
			},
		},
		DefaultAction: domain.ActionRef{Kind: "group", Ref: "g1"},
		Runtime:       rt,
	}
}

func TestClientRuntimeIR_OmittedWhenUnset(t *testing.T) {
	ir := minimalTestIR(domain.ClientRuntime{MixedPort: 7890})
	names := map[string]string{"ep1": "Node-1", "g1": "Proxy"}

	// Mihomo
	mOut, err := (MihomoClient{}).RenderClient(ir, Target{AdapterID: "mihomo", Version: "1.19.32"}, FullConfig, names)
	if err != nil {
		t.Fatalf("mihomo render: %v", err)
	}
	var mDoc map[string]any
	if err := yaml.Unmarshal([]byte(mOut.Artifacts[0].Content), &mDoc); err != nil {
		t.Fatalf("mihomo yaml unmarshal: %v", err)
	}
	for _, forbidden := range []string{
		"bind-address", "allow-lan", "mode", "log-level", "ipv6",
		"unified-delay", "tcp-concurrent", "global-client-fingerprint",
		"find-process-mode", "profile", "dns", "sniffer", "tun",
	} {
		if _, exists := mDoc[forbidden]; exists {
			t.Errorf("mihomo unexpectedly emitted preset key %q when unset in IR", forbidden)
		}
	}

	// sing-box
	sOut, err := (SingBoxClient{}).RenderClient(ir, Target{AdapterID: "sing-box", Version: "1.13.7"}, FullConfig, names)
	if err != nil {
		t.Fatalf("sing-box render: %v", err)
	}
	var sDoc map[string]any
	if err := json.Unmarshal([]byte(sOut.Artifacts[0].Content), &sDoc); err != nil {
		t.Fatalf("sing-box json unmarshal: %v", err)
	}
	for _, forbidden := range []string{"log", "dns", "experimental"} {
		if _, exists := sDoc[forbidden]; exists {
			t.Errorf("sing-box unexpectedly emitted preset key %q when unset in IR", forbidden)
		}
	}
}

func TestClientRuntimeIR_ExplicitFieldsRendered(t *testing.T) {
	ir := minimalTestIR(domain.ClientRuntime{
		MixedPort:               7890,
		BindAddress:             "*",
		AllowLan:                boolPtr(true),
		Mode:                    "rule",
		LogLevel:                "info",
		IPv6:                    boolPtr(true),
		UnifiedDelay:            boolPtr(true),
		TCPConcurrent:           boolPtr(true),
		GlobalClientFingerprint: "chrome",
		FindProcessMode:         "strict",
		StoreSelected:           boolPtr(true),
		StoreFakeIP:             boolPtr(true),
		DNS: &domain.DNSIntent{
			Servers: []domain.DNSResolver{
				{ID: "boot", Type: "udp", Address: "223.5.5.5"},
				{ID: "main", Type: "https", Address: "1.1.1.1"},
				{ID: "fb", Type: "tls", Address: "8.8.8.8"},
			},
			Final:          "main",
			Bootstrap:      "boot",
			Direct:         "boot",
			Fallback:       []string{"fb"},
			RespectRules:   true,
			Mode:           "fake-ip",
			FakeIPRange:    "198.18.0.1/16",
			FakeIPFilter:   []string{"+.lan", "+.local"},
			Strategy:       "prefer-ipv4",
			IPv6:           boolPtr(false),
			UseHosts:       boolPtr(true),
			UseSystemHosts: boolPtr(false),
		},
		Sniff: true,
		SniffOptions: &domain.SniffOptions{
			ForceDNSMapping: boolPtr(true),
			ParsePureIP:     boolPtr(true),
			SkipDomain:      []string{"Mijia Cloud"},
			ForceDomain:     []string{"+.v2ex.com"},
		},
		TUN: &domain.TUNIntent{
			Enabled:                true,
			Addresses:              []string{"172.19.0.1/30"},
			AutoRoute:              true,
			Stack:                  "mixed",
			MTU:                    9000,
			AutoDetectInterface:    boolPtr(true),
			StrictRoute:            boolPtr(true),
			DNSHijack:              []string{"any:53"},
			EndpointIndependentNat: boolPtr(true),
		},
	})
	names := map[string]string{"ep1": "Node-1", "g1": "Proxy"}

	if err := domain.ValidateClientProfile(ir); err != nil {
		t.Fatalf("ValidateClientProfile failed: %v", err)
	}

	// Mihomo
	mOut, err := (MihomoClient{}).RenderClient(ir, Target{AdapterID: "mihomo", Version: "1.19.32"}, FullConfig, names)
	if err != nil {
		t.Fatalf("mihomo render: %v", err)
	}
	var mDoc map[string]any
	if err := yaml.Unmarshal([]byte(mOut.Artifacts[0].Content), &mDoc); err != nil {
		t.Fatalf("mihomo yaml unmarshal: %v", err)
	}
	if mDoc["bind-address"] != "*" || mDoc["allow-lan"] != true || mDoc["mode"] != "rule" ||
		mDoc["log-level"] != "info" || mDoc["ipv6"] != true || mDoc["unified-delay"] != true ||
		mDoc["tcp-concurrent"] != true || mDoc["global-client-fingerprint"] != "chrome" ||
		mDoc["find-process-mode"] != "strict" {
		t.Fatalf("mihomo top-level runtime fields mismatch: %#v", mDoc)
	}
	prof, ok := mDoc["profile"].(map[string]any)
	if !ok || prof["store-selected"] != true || prof["store-fake-ip"] != true {
		t.Fatalf("mihomo profile section mismatch: %#v", mDoc["profile"])
	}
	dnsDoc, ok := mDoc["dns"].(map[string]any)
	if !ok || dnsDoc["respect-rules"] != true || dnsDoc["enhanced-mode"] != "fake-ip" ||
		dnsDoc["fake-ip-range"] != "198.18.0.1/16" || dnsDoc["ipv6"] != false ||
		dnsDoc["use-hosts"] != true || dnsDoc["use-system-hosts"] != false {
		t.Fatalf("mihomo dns section mismatch: %#v", mDoc["dns"])
	}
	if _, ok := dnsDoc["default-nameserver"]; !ok {
		t.Errorf("mihomo dns missing default-nameserver")
	}
	if _, ok := dnsDoc["direct-nameserver"]; !ok {
		t.Errorf("mihomo dns missing direct-nameserver")
	}
	if _, ok := dnsDoc["fallback"]; !ok {
		t.Errorf("mihomo dns missing fallback")
	}
	sniffDoc, ok := mDoc["sniffer"].(map[string]any)
	if !ok || sniffDoc["force-dns-mapping"] != true || sniffDoc["parse-pure-ip"] != true {
		t.Fatalf("mihomo sniffer section mismatch: %#v", mDoc["sniffer"])
	}
	tunDoc, ok := mDoc["tun"].(map[string]any)
	if !ok || tunDoc["enable"] != true || tunDoc["stack"] != "mixed" || tunDoc["mtu"] != 9000 ||
		tunDoc["auto-route"] != true || tunDoc["auto-detect-interface"] != true ||
		tunDoc["strict-route"] != true || tunDoc["endpoint-independent-nat"] != true {
		t.Fatalf("mihomo tun section mismatch: %#v", mDoc["tun"])
	}

	// sing-box
	sOut, err := (SingBoxClient{}).RenderClient(ir, Target{AdapterID: "sing-box", Version: "1.13.7"}, FullConfig, names)
	if err != nil {
		t.Fatalf("sing-box render: %v", err)
	}
	var sDoc map[string]any
	if err := json.Unmarshal([]byte(sOut.Artifacts[0].Content), &sDoc); err != nil {
		t.Fatalf("sing-box json unmarshal: %v", err)
	}
	logDoc, ok := sDoc["log"].(map[string]any)
	if !ok || logDoc["level"] != "info" {
		t.Fatalf("sing-box log mismatch: %#v", sDoc["log"])
	}
	expDoc, ok := sDoc["experimental"].(map[string]any)
	if !ok {
		t.Fatalf("sing-box missing experimental.cache_file")
	}
	cacheDoc, ok := expDoc["cache_file"].(map[string]any)
	if !ok || cacheDoc["enabled"] != true || cacheDoc["store_fakeip"] != true {
		t.Fatalf("sing-box cache_file mismatch: %#v", expDoc["cache_file"])
	}
	routeDoc, ok := sDoc["route"].(map[string]any)
	if !ok || routeDoc["auto_detect_interface"] != true || routeDoc["default_domain_resolver"] != "boot" {
		t.Fatalf("sing-box route mismatch: %#v", sDoc["route"])
	}
}

func TestClientRuntimeIR_ZeroInboundsOmittedAndCustomInboundsAndNativeInboundOverrides(t *testing.T) {
	// 1. Zero-inbound / zero-DNS contract: omit inbounds, mixed-port, listeners, tun, dns cleanly
	zeroIR := minimalTestIR(domain.ClientRuntime{MixedPort: 0})
	if err := domain.ValidateClientProfile(zeroIR); err != nil {
		t.Fatalf("zero-inbound profile rejected: %v", err)
	}
	sZero, err := DefaultClients().Render(zeroIR, Target{AdapterID: "sing-box", Version: ClientSingBoxVersion}, FullConfig)
	if err != nil {
		t.Fatalf("sing-box zero-inbound render: %v", err)
	}
	var sZeroDoc map[string]any
	if err := json.Unmarshal([]byte(sZero.Artifacts[0].Content), &sZeroDoc); err != nil {
		t.Fatal(err)
	}
	if _, hasInb := sZeroDoc["inbounds"]; hasInb {
		t.Fatalf("sing-box emitted inbounds when 0 inbounds configured: %s", sZero.Artifacts[0].Content)
	}
	if _, err := InspectFullConfigSecrets(Target{AdapterID: "sing-box", Version: ClientSingBoxVersion}, sZero.Artifacts, sZero.NameAllocations); err != nil {
		t.Fatalf("InspectFullConfigSecrets failed on sing-box zero-inbound config: %v", err)
	}

	mZero, err := DefaultClients().Render(zeroIR, Target{AdapterID: "mihomo", Version: MihomoVersion}, FullConfig)
	if err != nil {
		t.Fatalf("mihomo zero-inbound render: %v", err)
	}
	var mZeroDoc map[string]any
	if err := yaml.Unmarshal([]byte(mZero.Artifacts[0].Content), &mZeroDoc); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"mixed-port", "listeners", "tun", "dns"} {
		if _, exists := mZeroDoc[k]; exists {
			t.Fatalf("mihomo emitted %q when 0 inbounds/DNS configured: %s", k, mZero.Artifacts[0].Content)
		}
	}
	if _, err := InspectFullConfigSecrets(Target{AdapterID: "mihomo", Version: MihomoVersion}, mZero.Artifacts, mZero.NameAllocations); err != nil {
		t.Fatalf("InspectFullConfigSecrets failed on mihomo zero-inbound config: %v", err)
	}

	// Phantom rw-mixed reference must be rejected in sing-box native override when MixedPort == 0
	phantomPatch := zeroIR
	phantomPatch.NativeOverrides = map[string]*domain.NativeClientOverride{
		"sing-box": {
			Format:   "json",
			RuleMode: "prepend",
			Content:  `{"route":{"rules":[{"inbound":["rw-mixed"],"outbound":"Proxy"}]}}`,
		},
	}
	if _, err := DefaultClients().Render(phantomPatch, Target{AdapterID: "sing-box", Version: ClientSingBoxVersion}, FullConfig); err == nil || !strings.Contains(err.Error(), "NATIVE_REFERENCE") {
		t.Fatalf("expected phantom rw-mixed reference to fail when MixedPort == 0, got: %v", err)
	}

	// 2. Composable multi-client custom Inbounds (mixed/http/socks/tun + per-inbound sniff + platform.http_proxy + custom tag route rule)
	customIR := minimalTestIR(domain.ClientRuntime{
		MixedPort: 0,
		Inbounds: []domain.ClientInbound{
			{
				ID:             "lanhttp",
				Type:           "http",
				Tag:            "lan-http",
				Listen:         "*",
				Port:           8088,
				Sniff:          boolPtr(true),
				SetSystemProxy: boolPtr(true),
			},
			{
				ID:     "localsocks",
				Type:   "socks",
				Tag:    "local-socks",
				Listen: "127.0.0.1",
				Port:   1088,
			},
			{
				ID:        "customtun",
				Type:      "tun",
				Tag:       "custom-tun",
				HTTPProxy: boolPtr(true),
				TUN: &domain.TUNIntent{
					Enabled:   true,
					Addresses: []string{"172.19.0.5/30"},
					AutoRoute: true,
					Stack:     "mixed",
				},
			},
		},
	})
	customIR.Rules = []domain.PolicyRule{
		{
			ID:     "socks-direct",
			Match:  domain.MatchExpression{Op: "inbound", Value: "local-socks"},
			Action: domain.ActionRef{Kind: "direct"},
		},
	}
	if err := domain.ValidateClientProfile(customIR); err != nil {
		t.Fatalf("custom inbounds profile failed validation: %v", err)
	}

	// Render sing-box & verify upstream schema via native empty override pass
	customIRWithNativeInb := customIR
	customIRWithNativeInb.NativeOverrides = map[string]*domain.NativeClientOverride{
		"sing-box": {
			Format:   "json",
			RuleMode: "prepend",
			Content:  `{"inbounds":[{"type":"mixed","tag":"extra-native-in","listen":"127.0.0.1","listen_port":17899}],"route":{"rules":[{"inbound":["extra-native-in"],"outbound":"Proxy"}]}}`,
		},
		"mihomo": {
			Format:   "json",
			RuleMode: "prepend",
			Content:  `{"socks-port":7891,"tproxy-port":7893,"listeners":[{"name":"extra-tproxy","type":"tproxy","port":7894,"udp":true,"proxy":"Proxy"}],"rules":["IN-NAME,extra-tproxy,Proxy"]}`,
		},
	}
	sbOut, err := DefaultClients().Render(customIRWithNativeInb, Target{AdapterID: "sing-box", Version: ClientSingBoxVersion}, FullConfig)
	if err != nil {
		t.Fatalf("sing-box custom + native inbounds render failed: %v", err)
	}
	if sbOut.NativeOverride == nil || len(sbOut.NativeOverride.ReplacedPaths) != 0 {
		t.Fatalf("expected additive /inbounds not to appear in ReplacedPaths, got: %+v", sbOut.NativeOverride)
	}
	sbBody := sbOut.Artifacts[0].Content
	for _, needle := range []string{`"lan-http"`, `"set_system_proxy": true`, `"server_port": 8088`, `"local-socks"`, `"custom-tun"`, `"extra-native-in"`, `"action": "sniff"`} {
		if !strings.Contains(sbBody, needle) {
			t.Fatalf("sing-box output missing %s:\n%s", needle, sbBody)
		}
	}

	mhIR := customIRWithNativeInb
	mhIR.Rules = nil
	mhOut, err := DefaultClients().Render(mhIR, Target{AdapterID: "mihomo", Version: MihomoVersion}, FullConfig)
	if err != nil {
		t.Fatalf("mihomo custom + native listeners render failed: %v", err)
	}
	mhBody := mhOut.Artifacts[0].Content
	for _, needle := range []string{`"lan-http"`, `"local-socks"`, `"extra-tproxy"`, `"socks-port": 7891`, `"tproxy-port": 7893`, `"IN-NAME,extra-tproxy,Proxy"`, `"172.19.0.5/30"`} {
		if !strings.Contains(mhBody, needle) {
			t.Fatalf("mihomo output missing %s:\n%s", needle, mhBody)
		}
	}

	// Render Surge (without sing-box-only inbound rule) & verify http-listen and socks5-listen in [General]
	surgeIR := customIR
	surgeIR.Rules = nil
	sgOut, err := DefaultClients().Render(surgeIR, Target{AdapterID: "surge", Version: SurgeVersion}, FullConfig)
	if err != nil {
		t.Fatalf("surge custom inbounds render failed: %v", err)
	}
	sgBody := sgOut.Artifacts[0].Content
	if !strings.Contains(sgBody, "http-listen = 0.0.0.0:8088") || !strings.Contains(sgBody, "socks5-listen = 127.0.0.1:1088") {
		t.Fatalf("surge [General] missing http-listen / socks5-listen:\n%s", sgBody)
	}
}

func TestClientSplitDNSClosedLoopAndHTTPDNSPreservationContract(t *testing.T) {
	makeRes := func(id, beh, tree string) domain.RuleResource {
		return domain.RuleResource{
			ID:              id,
			Name:            id,
			OwnerID:         "u1",
			Visibility:      "public",
			UpdatePolicy:    "follow",
			IntervalSeconds: 86400,
			Formats: []domain.RuleResourceFormat{
				{
					Revision: "1",
					Digest:   "sha256:" + strings.Repeat("a", 64),
					Format:   "mrs",
					Behavior: beh,
					Location: "remote",
					URL:      "https://example.com/geo/" + tree + "/" + id + ".mrs",
				},
				{
					Revision:      "1",
					Digest:        "sha256:" + strings.Repeat("b", 64),
					Format:        "srs",
					FormatVersion: 2,
					Location:      "remote",
					URL:           "https://example.com/geo/" + tree + "/" + id + ".srs",
				},
			},
		}
	}

	ir := domain.ClientProfileIR{
		SchemaVersion: "1.0",
		ID:            "split-dns-contract",
		Name:          "SplitDNSContract",
		OwnerID:       "u1",
		Revision:      "1",
		Endpoints: []domain.ClientEndpoint{
			{
				ID:      "ep-us",
				Name:    "US-1",
				OwnerID: "u1",
				Origin:  "imported",
				Connection: domain.Connection{
					Protocol: "socks",
					Host:     "198.51.100.10",
					Port:     1080,
				},
			},
		},
		Resources: []domain.RuleResource{
			makeRes("private-ip", "ipcidr", "geoip"),
			makeRes("httpdns", "domain", "geosite"),
			makeRes("ads", "domain", "geosite"),
			makeRes("netease", "domain", "geosite"),
			makeRes("microsoft-cn", "domain", "geosite"),
			makeRes("bilibili", "domain", "geosite"),
			makeRes("microsoft", "domain", "geosite"),
			makeRes("cn", "domain", "geosite"),
			makeRes("geolocation-not-cn", "domain", "geosite"),
			makeRes("google-ip", "ipcidr", "geoip"),
			makeRes("cn-ip", "ipcidr", "geoip"),
		},
		Groups: []domain.PolicyGroup{
			{
				ID:      "proxy",
				Name:    "选择代理",
				Kind:    "manual",
				Members: []domain.ActionRef{{Kind: "endpoint", Ref: "ep-us"}, {Kind: "direct"}},
			},
			{
				ID:      "ai",
				Name:    "AI服务",
				Kind:    "manual",
				Members: []domain.ActionRef{{Kind: "group", Ref: "proxy"}, {Kind: "direct"}},
			},
			{
				ID:      "ms-copilot",
				Name:    "Microsoft Copilot",
				Kind:    "manual",
				Members: []domain.ActionRef{{Kind: "group", Ref: "ai"}, {Kind: "direct"}},
			},
			{
				ID:      "bilibili",
				Name:    "哔哩哔哩",
				Kind:    "manual",
				Members: []domain.ActionRef{{Kind: "direct"}, {Kind: "group", Ref: "proxy"}},
			},
			{
				ID:      "final",
				Name:    "Final",
				Kind:    "manual",
				Members: []domain.ActionRef{{Kind: "group", Ref: "proxy"}, {Kind: "direct"}},
			},
		},
		Rules: []domain.PolicyRule{
			{ID: "r-priv", Match: domain.MatchExpression{Op: "resource", Value: "private-ip"}, Action: domain.ActionRef{Kind: "direct"}, NoResolve: true},
			{ID: "r-httpdns", Match: domain.MatchExpression{Op: "resource", Value: "httpdns"}, Action: domain.ActionRef{Kind: "direct"}},
			{ID: "r-httpdns-ip", Match: domain.MatchExpression{Op: "ip-cidr", Value: "203.107.1.0/24"}, Action: domain.ActionRef{Kind: "direct"}, NoResolve: true},
			{ID: "r-ads", Match: domain.MatchExpression{Op: "resource", Value: "ads"}, Action: domain.ActionRef{Kind: "reject"}},
			{ID: "r-copilot-suf", Match: domain.MatchExpression{Op: "domain-suffix", Value: "copilot.microsoft.com"}, Action: domain.ActionRef{Kind: "group", Ref: "ms-copilot"}},
			{ID: "r-copilot-dom", Match: domain.MatchExpression{Op: "domain", Value: "edgeservices.bing.com"}, Action: domain.ActionRef{Kind: "group", Ref: "ms-copilot"}},
			{ID: "r-netease", Match: domain.MatchExpression{Op: "resource", Value: "netease"}, Action: domain.ActionRef{Kind: "direct"}},
			{ID: "r-ms-cn", Match: domain.MatchExpression{Op: "resource", Value: "microsoft-cn"}, Action: domain.ActionRef{Kind: "direct"}},
			{ID: "r-bili", Match: domain.MatchExpression{Op: "resource", Value: "bilibili"}, Action: domain.ActionRef{Kind: "group", Ref: "bilibili"}},
			{ID: "r-ms", Match: domain.MatchExpression{Op: "resource", Value: "microsoft"}, Action: domain.ActionRef{Kind: "group", Ref: "proxy"}},
			{ID: "r-cn", Match: domain.MatchExpression{Op: "resource", Value: "cn"}, Action: domain.ActionRef{Kind: "direct"}},
			{ID: "r-not-cn", Match: domain.MatchExpression{Op: "resource", Value: "geolocation-not-cn"}, Action: domain.ActionRef{Kind: "group", Ref: "proxy"}},
			{ID: "r-gip", Match: domain.MatchExpression{Op: "resource", Value: "google-ip"}, Action: domain.ActionRef{Kind: "group", Ref: "proxy"}, NoResolve: true},
			{ID: "r-cnip", Match: domain.MatchExpression{Op: "resource", Value: "cn-ip"}, Action: domain.ActionRef{Kind: "direct"}},
		},
		DefaultAction: domain.ActionRef{Kind: "group", Ref: "final"},
		Runtime: domain.ClientRuntime{
			MixedPort: 7890,
			Sniff:     true,
			SniffOptions: &domain.SniffOptions{
				ForceDNSMapping: boolPtr(true),
				ParsePureIP:     boolPtr(true),
			},
			TUN: &domain.TUNIntent{
				Enabled:   true,
				Addresses: []string{"172.19.0.1/30"},
				AutoRoute: true,
				Stack:     "mixed",
			},
			DNS: &domain.DNSIntent{
				Servers: []domain.DNSResolver{
					{ID: "dns-cn", Type: "https", Address: "223.5.5.5"},
					{ID: "dns-main", Type: "https", Address: "1.1.1.1"},
				},
				Bootstrap:    "dns-cn",
				Direct:       "dns-cn",
				Final:        "dns-main",
				RespectRules: true,
				Mode:         "fake-ip",
				FakeIPRange:  "198.18.0.1/16",
				FakeIPFilter: []string{"+.lan", "localhost.ptlogin2.qq.com"},
			},
		},
	}

	if err := domain.ValidateClientProfile(ir); err != nil {
		t.Fatalf("ValidateClientProfile failed: %v", err)
	}

	// 1. Mihomo contract: HTTPDNS-preserving override-destination=false, direct rule-set nameserver-policy & fake-ip-filter without unordered proxy superset collisions
	mRes, err := DefaultClients().Render(ir, Target{AdapterID: "mihomo", Version: MihomoVersion}, FullConfig)
	if err != nil {
		t.Fatalf("mihomo render failed: %v", err)
	}
	if _, err := InspectFullConfigSecrets(Target{AdapterID: "mihomo", Version: MihomoVersion}, mRes.Artifacts, mRes.NameAllocations); err != nil {
		t.Fatalf("mihomo full config inspection failed: %v", err)
	}
	var mDoc map[string]any
	if err := yaml.Unmarshal([]byte(mRes.Artifacts[0].Content), &mDoc); err != nil {
		t.Fatal(err)
	}
	if err := validateMihomoNativeDNS(mDoc, ir.Resources); err != nil {
		t.Fatalf("validateMihomoNativeDNS rejected generated DNS config: %v", err)
	}
	sniffer := mDoc["sniffer"].(map[string]any)
	if sniffer["override-destination"] != false {
		t.Fatalf("expected sniffer.override-destination=false for HTTPDNS preservation when split DNS is active, got %#v", sniffer["override-destination"])
	}
	mDNS := mDoc["dns"].(map[string]any)
	mPolicy := mDNS["nameserver-policy"].(map[string]any)
	const cnDoH = "https://223.5.5.5:443/dns-query"
	const mainDoH = "https://1.1.1.1:443/dns-query"
	for _, directKey := range []string{"rule-set:httpdns", "rule-set:netease", "rule-set:microsoft-cn", "rule-set:bilibili", "rule-set:cn"} {
		if mPolicy[directKey] != cnDoH {
			t.Fatalf("expected nameserver-policy[%q]=%q, got %#v", directKey, cnDoH, mPolicy[directKey])
		}
	}
	if mPolicy["+.copilot.microsoft.com"] != mainDoH || mPolicy["edgeservices.bing.com"] != mainDoH {
		t.Fatalf("expected literal proxy domain overrides in nameserver-policy -> %q, got %#v", mainDoH, mPolicy)
	}
	if _, collided := mPolicy["rule-set:microsoft"]; collided {
		t.Fatalf("nameserver-policy must not include proxy superset rule-set:microsoft that collides non-deterministically with rule-set:microsoft-cn")
	}
	var filterList []string
	for _, item := range mDNS["fake-ip-filter"].([]any) {
		filterList = append(filterList, item.(string))
	}
	filterJoined := "|" + strings.Join(filterList, "|") + "|"
	for _, token := range []string{"+.lan", "rule-set:httpdns", "rule-set:netease", "rule-set:microsoft-cn", "rule-set:bilibili", "rule-set:cn"} {
		if !strings.Contains(filterJoined, "|"+token+"|") {
			t.Fatalf("expected %q in fake-ip-filter, got %v", token, filterList)
		}
	}

	// Explicit overrideDestination=true must still be honored when requested
	irExplicitTrue := ir
	sniffTrue := *ir.Runtime.SniffOptions
	sniffTrue.OverrideDestination = boolPtr(true)
	irExplicitTrue.Runtime.SniffOptions = &sniffTrue
	mTrue, err := DefaultClients().Render(irExplicitTrue, Target{AdapterID: "mihomo", Version: MihomoVersion}, FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	var mTrueDoc map[string]any
	if err := yaml.Unmarshal([]byte(mTrue.Artifacts[0].Content), &mTrueDoc); err != nil {
		t.Fatal(err)
	}
	if mTrueDoc["sniffer"].(map[string]any)["override-destination"] != true {
		t.Fatalf("expected explicit overrideDestination=true to be preserved")
	}

	// 2. sing-box 1.14.3 & 1.14.4 contract: rw-fakeip server, detour on remote DNS only, hijack-dns, pipeline-order single-predicate dns.rules, evaluate+match_response cn-ip, and Stage-4 inbound-scoped resolve
	for _, ver := range []string{SingBoxVersion, ClientSingBoxVersion} {
		sbRes, err := DefaultClients().Render(ir, Target{AdapterID: "sing-box", Version: ver}, FullConfig)
		if err != nil {
			t.Fatalf("sing-box %s render failed: %v", ver, err)
		}
		if _, err := InspectFullConfigSecrets(Target{AdapterID: "sing-box", Version: ver}, sbRes.Artifacts, sbRes.NameAllocations); err != nil {
			t.Fatalf("sing-box %s full config inspection failed: %v", ver, err)
		}
		var sbDoc map[string]any
		if err := json.Unmarshal([]byte(sbRes.Artifacts[0].Content), &sbDoc); err != nil {
			t.Fatal(err)
		}
		if err := validateSingBoxNativeVersion(sbDoc, ver); err != nil {
			t.Fatalf("sing-box %s schema rejected config: %v", ver, err)
		}
		sbDNS := sbDoc["dns"].(map[string]any)
		if _, legacyFakeIP := sbDNS["fakeip"]; legacyFakeIP {
			t.Fatalf("sing-box %s must not emit legacy dns.fakeip object", ver)
		}
		serversByTag := map[string]map[string]any{}
		for _, raw := range sbDNS["servers"].([]any) {
			srv := raw.(map[string]any)
			serversByTag[srv["tag"].(string)] = srv
		}
		if _, hasDetourOnCN := serversByTag["dns-cn"]["detour"]; hasDetourOnCN {
			t.Fatalf("bootstrap/direct dns-cn must not set detour (would cause bootstrap loop): %#v", serversByTag["dns-cn"])
		}
		if serversByTag["dns-main"]["detour"] != "选择代理" {
			t.Fatalf("expected dns-main detour='选择代理', got %#v", serversByTag["dns-main"])
		}
		if serversByTag["rw-fakeip"]["type"] != "fakeip" || serversByTag["rw-fakeip"]["inet4_range"] != "198.18.0.1/16" {
			t.Fatalf("expected sing-box 1.14 fakeip DNSServer rw-fakeip, got %#v", serversByTag["rw-fakeip"])
		}

		// Verify pipeline order in dns.rules: copilot proxy fake-ip rule precedes microsoft-cn direct rule, and evaluate+match_response cn-ip precedes tail rw-fakeip
		dnsRules := sbDNS["rules"].([]any)
		idxCopilotFake, idxMSCNDirect, idxEvalCN, idxMatchCN, idxTailFake := -1, -1, -1, -1, -1
		for i, raw := range dnsRules {
			r := raw.(map[string]any)
			matchPreds := 0
			for _, k := range []string{"rule_set", "domain", "domain_suffix", "domain_keyword", "domain_regex"} {
				if _, ok := r[k]; ok {
					matchPreds++
				}
			}
			if matchPreds > 1 {
				t.Fatalf("sing-box DNSRule[%d] combined multiple predicates (logical AND hazard): %#v", i, r)
			}
			if sufs, ok := r["domain_suffix"].([]any); ok && len(sufs) == 1 && sufs[0] == "copilot.microsoft.com" && r["server"] == "rw-fakeip" {
				idxCopilotFake = i
			}
			if rs, ok := r["rule_set"].([]any); ok {
				for _, item := range rs {
					if item == "microsoft-cn" && r["server"] == "dns-cn" {
						idxMSCNDirect = i
					}
					if item == "cn-ip" && r["match_response"] == true && r["action"] == "respond" {
						idxMatchCN = i
					}
				}
			}
			if r["action"] == "evaluate" && r["server"] == "dns-cn" {
				idxEvalCN = i
			}
			if i == len(dnsRules)-1 && r["action"] == "route" && r["server"] == "rw-fakeip" {
				idxTailFake = i
			}
		}
		if !(idxCopilotFake >= 0 && idxCopilotFake < idxMSCNDirect && idxMSCNDirect < idxEvalCN && idxEvalCN+1 == idxMatchCN && idxMatchCN < idxTailFake) {
			t.Fatalf("unexpected sing-box dns.rules ordering: copilot=%d ms-cn=%d eval=%d match=%d tail=%d\n%s",
				idxCopilotFake, idxMSCNDirect, idxEvalCN, idxMatchCN, idxTailFake, sbRes.Artifacts[0].Content)
		}

		// Verify route.rules contains hijack-dns and places inbound-scoped Stage-4 resolve right before cn-ip (after google-ip noResolve)
		routeRules := sbDoc["route"].(map[string]any)["rules"].([]any)
		idxHijack, idxGoogleIP, idxStage4Resolve, idxCNIP := -1, -1, -1, -1
		for i, raw := range routeRules {
			r := raw.(map[string]any)
			if r["action"] == "hijack-dns" {
				idxHijack = i
			}
			if r["action"] == "resolve" && r["server"] == "dns-cn" {
				idxStage4Resolve = i
				inb, ok := r["inbound"].([]any)
				if !ok || len(inb) != 1 || inb[0] != "rw-mixed" {
					t.Fatalf("expected Stage-4 resolve to be scoped to proxy inbound [rw-mixed] when Fake-IP TUN is enabled, got %#v", r)
				}
			}
			if rs, ok := r["rule_set"].([]any); ok && len(rs) == 1 {
				if rs[0] == "google-ip" {
					idxGoogleIP = i
				}
				if rs[0] == "cn-ip" {
					idxCNIP = i
				}
			}
		}
		if !(idxHijack == 1 && idxGoogleIP > idxHijack && idxStage4Resolve == idxCNIP-1 && idxGoogleIP < idxStage4Resolve) {
			t.Fatalf("unexpected sing-box route.rules ordering: hijack=%d google-ip=%d resolve=%d cn-ip=%d",
				idxHijack, idxGoogleIP, idxStage4Resolve, idxCNIP)
		}
	}
}
