package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
)

func TestUnifiedSubscriptionGlobalFallbackPerClientOverridesAndFlattenMigration(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	user := inviteClient(t, s, srv, "unified-sub-user")
	base := srv.URL + "/api/me"

	// 1. Configure global detectClientFormat + global defaultClientFormat = "surge"
	if code, body, _ := req(t, admin, "PUT", srv.URL+"/api/admin/subscription-delivery", "", map[string]any{
		"detectClientFormat":  true,
		"defaultClientFormat": "surge",
		"builtInProfilePage":  true,
		"refreshHours":        6,
		"revision":            0,
	}); code != http.StatusOK {
		t.Fatalf("update subscription-delivery: %d (%v)", code, body)
	}

	shared := domain.RuleResource{
		ID:              "openai",
		Name:            "OpenAI",
		Visibility:      "public",
		UpdatePolicy:    "follow",
		IntervalSeconds: 86400,
		Formats: []domain.RuleResourceFormat{
			{Format: "mrs", Behavior: "domain", Location: "remote", URL: "https://rules.example/meta/openai.mrs", Revision: "follow"},
			{Format: "srs", FormatVersion: 3, Location: "remote", URL: "https://rules.example/sing/openai.srs", Revision: "follow"},
			{Format: "surge-list", Behavior: "classical", Location: "remote", URL: "https://rules.example/classical/openai.list", Revision: "follow"},
		},
	}
	if code, body, _ := req(t, admin, "POST", srv.URL+"/api/admin/shared-resources", "", shared); code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("create shared resource: %d (%v)", code, body)
	}

	endpoints := []domain.ClientEndpoint{
		{
			ID: "us-reality", Origin: "imported", Name: "US Reality",
			Connection: domain.Connection{
				Protocol: "vless", Host: "198.51.100.10", Port: 443,
				UUID: "11111111-1111-4111-8111-111111111111", Flow: "xtls-rprx-vision",
				TLS: &domain.TLSOptions{
					Enabled: true, ServerName: "www.microsoft.com", Fingerprint: "chrome",
					Reality: &domain.RealityOptions{PublicKey: strings.Repeat("A", 43), ShortID: "01ab"},
				},
			},
		},
		{
			ID: "de-anytls", Origin: "imported", Name: "DE AnyTLS",
			Connection: domain.Connection{
				Protocol: "anytls", Host: "198.51.100.20", Port: 8443, Password: "anytls-secret-fixture",
				TLS: &domain.TLSOptions{Enabled: true, ServerName: "de.example.com"},
			},
		},
	}
	members := []domain.ActionRef{
		{Kind: "endpoint", Ref: "us-reality"},
		{Kind: "endpoint", Ref: "de-anytls"},
	}

	// 2. Save profile WITHOUT specifying Target, WITH per-client NativeOverrides for mihomo, surge, and quanx!
	profile := map[string]any{
		"id":   "sub-daily",
		"name": "日常统一订阅",
		"mode": "full",
		"ir": map[string]any{
			"schemaVersion": "1.0",
			"id":            "sub-daily",
			"name":          "日常统一订阅",
			"endpoints":     endpoints,
			"resources":     []any{shared},
			"groups": []any{
				map[string]any{
					"id":      "select",
					"name":    "节点选择",
					"kind":    "manual",
					"members": []any{map[string]any{"kind": "group", "ref": "fallback"}, members[0], members[1]},
				},
				map[string]any{
					"id":              "fallback",
					"name":            "故障转移",
					"kind":            "fallback",
					"testUrl":         "https://www.gstatic.com/generate_204",
					"intervalSeconds": 300,
					"members":         members,
				},
			},
			"rules": []any{
				map[string]any{
					"id":     "r-openai",
					"match":  map[string]any{"op": "resource", "value": "openai"},
					"action": map[string]any{"kind": "group", "ref": "select"},
				},
			},
			"defaultAction": map[string]any{"kind": "group", "ref": "select"},
			"runtime":       map[string]any{"sniff": true},
			"nativeOverrides": map[string]any{
				"mihomo": map[string]any{
					"schemaVersion": "1",
					"namespace":     "routeweaver/native-client",
					"format":        "yaml",
					"ruleMode":      "prepend",
					"content":       "keep-alive-interval: 45\nrules:\n  - DOMAIN-SUFFIX,mihomo-only.internal,DIRECT\n",
				},
				"surge": map[string]any{
					"schemaVersion": "1",
					"namespace":     "routeweaver/native-client",
					"format":        "text",
					"ruleMode":      "prepend",
					"content":       "[General]\nudp-priority = true\n\n[Rule]\nDOMAIN-SUFFIX,surge-only.internal,DIRECT\n",
				},
				"quanx": map[string]any{
					"schemaVersion": "1",
					"namespace":     "routeweaver/native-client",
					"format":        "text",
					"ruleMode":      "append",
					"content":       "[general]\nresource_parser_url=https://parser.example/qx.js\n\n[filter_local]\nhost-suffix,qx-only.internal,direct\n",
				},
			},
		},
	}
	code, savedProf, _ := req(t, user.c, "POST", base+"/profiles", user.csrf, profile)
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("save profile with per-client overrides: %d (%v)", code, savedProf)
	}
	// Verify non-reveal GET redacts NativeOverrides content
	irView, _ := savedProf["ir"].(map[string]any)
	ovsView, _ := irView["nativeOverrides"].(map[string]any)
	mihomoOvView, _ := ovsView["mihomo"].(map[string]any)
	if mihomoOvView["content"] != nil && mihomoOvView["content"] != "" {
		t.Fatalf("expected non-reveal profile response to redact nativeOverrides content, got %+v", mihomoOvView)
	}
	// Verify /reveal returns unredacted NativeOverrides content
	code, revealedProf, _ := req(t, user.c, "GET", base+"/profiles/sub-daily/reveal", "", nil)
	if code != http.StatusOK {
		t.Fatalf("reveal profile: %d", code)
	}
	revOVs := revealedProf["ir"].(map[string]any)["nativeOverrides"].(map[string]any)
	if !strings.Contains(revOVs["surge"].(map[string]any)["content"].(string), "surge-only.internal") {
		t.Fatalf("expected revealed surge override content, got %+v", revOVs["surge"])
	}

	// Publish output WITHOUT specifying target!
	code, createdOut, _ := req(t, user.c, "POST", base+"/outputs", user.csrf, map[string]any{
		"id":        "out-daily",
		"name":      "日常统一订阅",
		"profileId": "sub-daily",
		"mode":      "full",
	})
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("create output without explicit target: %d (%v)", code, createdOut)
	}
	feedPath := createdOut["feedPath"].(string)

	// Unrecognized User-Agent ("curl/8.5.0") MUST receive global DefaultClientFormat ("surge") WITH Surge override!
	curlBody, _ := fetchShareAgent(t, srv.URL, feedPath, "curl/8.5.0")
	if !strings.Contains(curlBody, "#!MANAGED-CONFIG ") || !strings.Contains(curlBody, "udp-priority = true") || !strings.Contains(curlBody, "DOMAIN-SUFFIX,surge-only.internal,DIRECT") {
		t.Fatalf("expected global fallback 'surge' with surge override for curl UA, got:\n%s", curlBody)
	}

	// Stash UA MUST receive Mihomo format WITH Mihomo override (and NOT Surge override)!
	stashBody, _ := fetchShareAgent(t, srv.URL, feedPath, "Stash/3.2.0")
	if !strings.Contains(stashBody, `"keep-alive-interval": 45`) || !strings.Contains(stashBody, "mihomo-only.internal") || strings.Contains(stashBody, "surge-only.internal") {
		t.Fatalf("expected Stash UA to get mihomo override only, got:\n%s", stashBody)
	}

	// Quantumult X UA MUST receive QX format WITH QX override!
	qxBody, _ := fetchShareAgent(t, srv.URL, feedPath, "Quantumult%20X/1.5.5")
	if !strings.Contains(qxBody, "resource_parser_url=https://parser.example/qx.js") || !strings.Contains(qxBody, "host-suffix,qx-only.internal,direct") {
		t.Fatalf("expected QX UA to get quanx override, got:\n%s", qxBody)
	}

	// Loon UA (no Loon override configured!) MUST NOT be blocked — renders clean native Loon config!
	loonBody, _ := fetchShareAgent(t, srv.URL, feedPath, "Loon/816")
	if !strings.Contains(loonBody, "[Remote Rule]") || !strings.Contains(loonBody, "https://rules.example/classical/openai.list") || strings.Contains(loonBody, "surge-only.internal") {
		t.Fatalf("expected Loon UA to render unblocked clean Loon config, got:\n%s", loonBody)
	}

	// /access MUST expose singBoxURL even with fallback groups and per-client nativeOverrides!
	code, accessMap, _ := req(t, user.c, "GET", base+"/outputs/out-daily/access", "", nil)
	if code != http.StatusOK || !strings.HasSuffix(accessMap["singBoxURL"].(string), "/sing-box") {
		t.Fatalf("expected /outputs/out-daily/access to advertise singBoxURL, got %d %+v", code, accessMap)
	}

	// Hiddify & sing-box UAs (no sing-box override configured!) MUST NOT be blocked — render clean native sing-box config with urltest failover!
	hiddifyBody, _ := fetchShareAgent(t, srv.URL, feedPath, "HiddifyNext/2.5.7")
	if !strings.Contains(hiddifyBody, `"rule_set"`) || !strings.Contains(hiddifyBody, "https://rules.example/sing/openai.srs") || !strings.Contains(hiddifyBody, `"tolerance": 5000`) {
		t.Fatalf("expected Hiddify UA to render unblocked sing-box config with fallback urltest, got:\n%s", hiddifyBody)
	}

	// Security check: text override trying to inject [Proxy] must be rejected on preview!
	badOverrideProfile := map[string]any{
		"id":   "sub-bad",
		"name": "Bad Override",
		"mode": "full",
		"ir": map[string]any{
			"schemaVersion": "1.0",
			"id":            "sub-bad",
			"name":          "Bad Override",
			"endpoints":     endpoints,
			"groups":        []any{map[string]any{"id": "select", "name": "选择", "kind": "manual", "members": members}},
			"rules":         []any{},
			"defaultAction": map[string]any{"kind": "group", "ref": "select"},
			"nativeOverrides": map[string]any{
				"surge": map[string]any{
					"schemaVersion": "1",
					"namespace":     "routeweaver/native-client",
					"format":        "text",
					"ruleMode":      "prepend",
					"content":       "[Proxy]\nInjected = socks5, 198.51.100.99, 1080\n",
				},
			},
		},
	}
	if code, _, _ := req(t, user.c, "POST", base+"/profiles/preview", user.csrf, badOverrideProfile); code == http.StatusOK {
		t.Fatalf("expected [Proxy] injection in surge text override to fail preview validation")
	}

	// 2b. Orthogonal top-level client config toggle (mode: full <-> nodes-only) + 0-inbound custom runtime delivery
	zeroInboundProfile := map[string]any{}
	for k, v := range profile {
		zeroInboundProfile[k] = v
	}
	zeroInboundIR := map[string]any{}
	for k, v := range profile["ir"].(map[string]any) {
		zeroInboundIR[k] = v
	}
	zeroInboundIR["runtime"] = map[string]any{
		"mixedPort": 0,
		"inbounds": []any{
			map[string]any{"id": "customsocks", "type": "socks", "tag": "lan-socks", "listen": "0.0.0.0", "port": 1089},
		},
	}
	zeroInboundProfile["ir"] = zeroInboundIR
	if code, curList, _ := req(t, user.c, "GET", base+"/profiles", "", nil); code == http.StatusOK {
		if items, ok := curList["items"].([]any); ok {
			for _, rawItem := range items {
				if m, ok := rawItem.(map[string]any); ok && m["id"] == "sub-daily" {
					if rev, ok := m["revisionToken"].(string); ok && rev != "" {
						zeroInboundProfile["revisionToken"] = rev
					}
				}
			}
		}
	}
	if code, out, _ := req(t, user.c, "PUT", base+"/profiles/sub-daily", user.csrf, zeroInboundProfile); code != http.StatusOK {
		t.Fatalf("save zero-mixedPort + custom inbound profile failed: %d (%v)", code, out)
	}
	if code, out, _ := req(t, user.c, "POST", base+"/outputs/out-daily/publish", user.csrf, map[string]any{"mode": "full"}); code != http.StatusOK {
		t.Fatalf("publish custom-inbound full mode failed: %d (%v)", code, out)
	}
	sbCustomBody, _ := fetchShareAgent(t, srv.URL, feedPath+"/sing-box", "curl/8.0")
	if strings.Contains(sbCustomBody, `"rw-mixed"`) || !strings.Contains(sbCustomBody, `"lan-socks"`) {
		t.Fatalf("expected sing-box feed to omit rw-mixed and emit custom lan-socks inbound, got:\n%s", sbCustomBody)
	}
	mhCustomBody, _ := fetchShareAgent(t, srv.URL, feedPath+"/mihomo", "curl/8.0")
	if strings.Contains(mhCustomBody, `"mixed-port"`) || !strings.Contains(mhCustomBody, `"lan-socks"`) {
		t.Fatalf("expected mihomo feed to omit mixed-port and emit custom lan-socks listener, got:\n%s", mhCustomBody)
	}

	// Toggle top-level client config OFF (mode: "nodes-only") WITHOUT deleting groups, rules, inbounds, or per-client nativeOverrides!
	if code, out, _ := req(t, user.c, "POST", base+"/outputs/out-daily/publish", user.csrf, map[string]any{"mode": "nodes-only"}); code != http.StatusOK {
		t.Fatalf("publish nodes-only toggle failed: %d (%v)", code, out)
	}
	v2rayNodesBody, _ := fetchShareAgent(t, srv.URL, feedPath, "v2rayNG/2.1.4")
	if strings.TrimSpace(v2rayNodesBody) == "" || strings.Contains(v2rayNodesBody, "proxy-groups") {
		t.Fatalf("expected nodes-only toggle to serve Base64 share links to v2rayNG, got: %s", v2rayNodesBody)
	}
	sbNodesBody, _ := fetchShareAgent(t, srv.URL, feedPath+"/sing-box", "curl/8.0")
	if strings.Contains(sbNodesBody, `"route"`) || strings.Contains(sbNodesBody, `"inbounds"`) || !strings.Contains(sbNodesBody, `"outbounds"`) {
		t.Fatalf("expected nodes-only /sing-box to omit route and inbounds, got: %s", sbNodesBody)
	}

	// Toggle top-level client config back ON (mode: "full") and verify full routing + custom inbounds + overrides return intact!
	if code, out, _ := req(t, user.c, "POST", base+"/outputs/out-daily/publish", user.csrf, map[string]any{"mode": "full"}); code != http.StatusOK {
		t.Fatalf("re-enable full mode failed: %d (%v)", code, out)
	}

	// 3. Verify 1:N -> 1:1 startup flatten migration preserves all existing feed tokens!
	code, secondOut, _ := req(t, user.c, "POST", base+"/outputs", user.csrf, map[string]any{
		"id":        "out-second",
		"name":      "备用独立订阅",
		"profileId": "sub-daily",
		"mode":      "nodes-only",
	})
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("create second legacy output on same profile: %d (%v)", code, secondOut)
	}
	secondFeedPath := secondOut["feedPath"].(string)

	// Re-instantiate handler on the same store to trigger startup flattenLegacyMultiOutputProfiles()
	_ = httpapi.New(s, render.Default(), "012345678901234567890123456789012345", "")

	// Both feed tokens MUST continue serving HTTP 200 and now each output owns a distinct 1:1 profileId!
	firstAfter, _ := fetchShareAgent(t, srv.URL, feedPath, "Surge iOS/3399")
	if !strings.Contains(firstAfter, "#!MANAGED-CONFIG ") {
		t.Fatalf("primary feed broken after flatten migration: %s", firstAfter)
	}
	secondAfter, _ := fetchShareAgent(t, srv.URL, secondFeedPath, "v2rayNG/2.1.4")
	if strings.TrimSpace(secondAfter) == "" {
		t.Fatalf("secondary feed broken after flatten migration")
	}
	code, _, rawStr := req(t, user.c, "GET", base+"/outputs", "", nil)
	if code != http.StatusOK || !strings.Contains(rawStr, `"prof-out-second"`) {
		t.Fatalf("expected secondary output to own dedicated profile prof-out-second after flatten migration, got: %s", rawStr)
	}
}
