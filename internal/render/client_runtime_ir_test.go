package render

import (
	"encoding/json"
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
