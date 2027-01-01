package httpapi_test

import (
	"encoding/json"
	"os"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/reuse"
	"strings"
	"testing"
)

func TestRegionServiceTemplatePublishesThroughValidatedCatalog(t *testing.T) {
	for _, path := range []string{"../../templates/region-service-routing.json", "../../templates/global-mihomo-routing.json"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var input struct {
			Kind string     `json:"kind"`
			Spec reuse.Spec `json:"spec"`
		}
		if err = json.Unmarshal(raw, &input); err != nil {
			t.Fatal(err)
		}
		if err = reuse.Validate(input.Kind, input.Spec); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		_, srv := makeServer(t)
		var payload map[string]any
		if err = json.Unmarshal(raw, &payload); err != nil {
			t.Fatal(err)
		}
		status, _, body := adminTemplateRequest(t, srv, payload)
		if status != 201 {
			t.Fatalf("%s publish failed: %d %s", path, status, body)
		}
	}
}

func TestGlobalMihomoTemplateSubStoreRoutingAndNoResolveInvariants(t *testing.T) {
	raw, err := os.ReadFile("../../templates/global-mihomo-routing.json")
	if err != nil {
		t.Fatal(err)
	}
	var input struct {
		Kind string     `json:"kind"`
		Spec reuse.Spec `json:"spec"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	ipSlots := map[string]bool{"private-ip": true, "netflix-ip": true, "telegram-ip": true, "google-ip": true, "cn-ip": true}
	local := domain.ClientProfileIR{
		SchemaVersion: "1.0",
		ID:            "prof-test",
		Name:          "Test",
		OwnerID:       "alice",
		Revision:      "1",
		Endpoints: []domain.ClientEndpoint{
			{ID: "ep-us", Name: "US 1 VLESS WS (CF)", Region: "US", OwnerID: "alice", Origin: "platform-entry", Connection: domain.Connection{Protocol: "vless", Host: "p-us-cf.isning.moe", Port: 443, UUID: "00000000-0000-4000-8000-000000000001", TLS: &domain.TLSOptions{Enabled: true, ServerName: "p-us-cf.isning.moe", ALPN: []string{"http/1.1"}}, Transport: &domain.TransportOptions{Type: "ws", Path: "/wss", Host: "p-us-cf.isning.moe"}}},
			{ID: "ep-uk", Name: "UK GTT VLESS Reality", Region: "UK", OwnerID: "alice", Origin: "platform-entry", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.2", Port: 1080}},
			{ID: "ep-de", Name: "DE FRA 1 Hysteria2", Region: "DE", OwnerID: "alice", Origin: "platform-entry", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.3", Port: 1080}},
		},
	}
	bindings := reuse.Bindings{Resources: map[string]string{}}
	for _, slot := range input.Spec.ResourceSlots {
		resID := "rs-" + slot.ID
		bindings.Resources[slot.ID] = resID
		beh := "domain"
		tree := "geosite"
		if ipSlots[slot.ID] {
			beh = "ipcidr"
			tree = "geoip"
		}
		local.Resources = append(local.Resources, domain.RuleResource{
			ID:              resID,
			Name:            slot.Name,
			OwnerID:         "alice",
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
					URL:      "https://example.com/" + tree + "/" + resID + ".mrs",
				},
				{
					Revision:      "1",
					Digest:        "sha256:" + strings.Repeat("b", 64),
					Format:        "srs",
					FormatVersion: 2,
					Location:      "remote",
					URL:           "https://example.com/" + tree + "/" + resID + ".srs",
				},
				{
					Revision: "follow",
					Format:   "surge-list",
					Behavior: "classical",
					Location: "remote",
					URL:      "https://example.com/" + tree + "/classical/" + resID + ".list",
				},
			},
		})
	}
	inst, err := input.Spec.Instantiate(local, bindings)
	if err != nil {
		t.Fatal(err)
	}
	if err := domain.ValidateClientProfile(inst); err != nil {
		t.Fatal(err)
	}
	res, err := render.DefaultClients().Render(inst, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	if res.Semantics == nil || res.Semantics.Groups.State != "available" || res.Semantics.Nodes.State != "available" {
		t.Fatalf("expected Mihomo template semantics to be available, got %+v", res.Semantics)
	}
	// Also run empty native override validation pass to enforce Mihomo DNS/rule and sing-box 1.14.4 JSON schema + tag reference checks
	instValidated := inst
	instValidated.NativeOverrides = map[string]*domain.NativeClientOverride{
		"mihomo":   {Format: "json", RuleMode: "prepend", Content: "{}"},
		"sing-box": {Format: "json", RuleMode: "prepend", Content: "{}"},
	}
	if _, err := render.DefaultClients().Render(instValidated, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig); err != nil {
		t.Fatalf("Mihomo native schema/DNS validation failed: %v", err)
	}
	if _, err := render.DefaultClients().Render(instValidated, render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}, render.FullConfig); err != nil {
		t.Fatalf("sing-box native schema/reference validation failed: %v", err)
	}
	content := res.Artifacts[0].Content
	for _, expected := range []string{
		"RULE-SET,rs-private-ip,DIRECT,no-resolve",
		"IP-CIDR6,fd7a:115c:a1e0::/48,DIRECT,no-resolve",
		"RULE-SET,rs-tailscale,Tailscale",
		"RULE-SET,rs-httpdns,DIRECT",
		"IP-CIDR,203.107.1.0/24,DIRECT,no-resolve",
		"IP-CIDR,119.29.29.29/32,DIRECT,no-resolve",
		"IP-CIDR,119.29.29.98/31,DIRECT,no-resolve",
		"IP-CIDR,180.76.76.112/32,DIRECT,no-resolve",
		"RULE-SET,rs-netease,DIRECT",
		"RULE-SET,rs-apple-cn,DIRECT",
		"RULE-SET,rs-microsoft-cn,DIRECT",
		"RULE-SET,rs-steam-cn,DIRECT",
		"RULE-SET,rs-biliintl,选择代理",
		"RULE-SET,rs-steam,Steam",
		"RULE-SET,rs-cn,DIRECT",
		"RULE-SET,rs-gfwlist,选择代理",
		"RULE-SET,rs-geolocation-not-cn,选择代理",
		"RULE-SET,rs-telegram-ip,Telegram,no-resolve",
		"RULE-SET,rs-netflix-ip,Netflix,no-resolve",
		"RULE-SET,rs-google-ip,谷歌服务,no-resolve",
		"RULE-SET,rs-cn-ip,DIRECT",
		"DOMAIN-SUFFIX,copilot.microsoft.com,Microsoft Copilot",
		"DOMAIN,edgeservices.bing.com,Microsoft Copilot",
		"DOMAIN-SUFFIX,truthsocial.com,Truth Social",
		"🇺🇸 美国",
		"🇬🇧 英国",
		"🇩🇪 德国",
		"https://fastly.jsdelivr.net/gh/Koolson/Qure@master/IconSet/Color/",
		"\"respect-rules\": true",
		"\"override-destination\": false",
		"\"+.ts.net\": \"udp://100.100.100.100:53\"",
		"\"rule-set:rs-tailscale\"",
		"\"rule-set:rs-netease\"",
		"\"rule-set:rs-cn\"",
		"\"rule-set:rs-bilibili\"",
	} {
		if !strings.Contains(content, expected) {
			t.Fatalf("expected %q in rendered Mihomo config", expected)
		}
	}
	for _, forbidden := range []string{
		"rs-openai,OpenAI,no-resolve",
		"rs-cn-ip,DIRECT,no-resolve",
		"🇭🇰 香港",
		"🇯🇵 日本",
	} {
		if strings.Contains(content, forbidden) {
			t.Fatalf("unexpected %q in rendered Mihomo config", forbidden)
		}
	}
	// Verify 4-stage pipeline ordering invariants:
	// 1. HTTPDNS DIRECT before AD REJECT
	// 2. Domestic/@cn peel-off before broad service/static rules
	// 3. Stage-3 bulk domain catch-all before Stage-4 IP rules
	assertBefore := func(earlier, later string) {
		t.Helper()
		i := strings.Index(content, earlier)
		j := strings.Index(content, later)
		if i < 0 || j < 0 || i >= j {
			t.Fatalf("expected %q (idx %d) before %q (idx %d)", earlier, i, later, j)
		}
	}
	assertBefore("RULE-SET,rs-httpdns,DIRECT", "RULE-SET,rs-ads,REJECT")
	assertBefore("IP-CIDR,203.107.1.0/24,DIRECT,no-resolve", "RULE-SET,rs-ads,REJECT")
	assertBefore("DOMAIN-SUFFIX,copilot.microsoft.com,Microsoft Copilot", "RULE-SET,rs-microsoft-cn,DIRECT")
	assertBefore("RULE-SET,rs-apple-cn,DIRECT", "RULE-SET,rs-apple,苹果服务")
	assertBefore("RULE-SET,rs-microsoft-cn,DIRECT", "RULE-SET,rs-microsoft,微软服务")
	assertBefore("RULE-SET,rs-steam-cn,DIRECT", "RULE-SET,rs-steam,Steam")
	assertBefore("RULE-SET,rs-biliintl,选择代理", "RULE-SET,rs-bilibili,哔哩哔哩")
	assertBefore("RULE-SET,rs-bilibili,哔哩哔哩", "RULE-SET,rs-static,静态资源")
	assertBefore("RULE-SET,rs-netease,DIRECT", "RULE-SET,rs-static,静态资源")
	assertBefore("RULE-SET,rs-static,静态资源", "RULE-SET,rs-cn,DIRECT")
	assertBefore("RULE-SET,rs-geolocation-not-cn,选择代理", "RULE-SET,rs-telegram-ip,Telegram,no-resolve")
	assertBefore("RULE-SET,rs-google-ip,谷歌服务,no-resolve", "RULE-SET,rs-cn-ip,DIRECT")

	// Verify multi-client compilation (sing-box 1.14.4 + Surge) from the exact same template instance
	sbRes, err := render.DefaultClients().Render(inst, render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatalf("sing-box template render failed: %v", err)
	}
	if _, err := render.InspectFullConfigSecrets(render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}, sbRes.Artifacts, sbRes.NameAllocations); err != nil {
		t.Fatalf("sing-box full config inspection failed: %v", err)
	}
	sbContent := sbRes.Artifacts[0].Content
	for _, needle := range []string{`"type": "fakeip"`, `"tag": "rw-fakeip"`, `"detour": "选择代理"`, `"match_response": true`, `"action": "evaluate"`, `"action": "resolve"`} {
		if !strings.Contains(sbContent, needle) {
			t.Fatalf("expected %s in rendered sing-box template config", needle)
		}
	}

	sgRes, err := render.DefaultClients().Render(inst, render.Target{AdapterID: "surge", Version: render.SurgeVersion}, render.FullConfig)
	if err != nil {
		t.Fatalf("surge template render failed: %v", err)
	}
	if !strings.Contains(sgRes.Artifacts[0].Content, "doh-server = https://223.5.5.5/dns-query") {
		t.Fatalf("expected domestic DoH primary in Surge [General], got:\n%s", sgRes.Artifacts[0].Content)
	}
	if strings.Contains(sgRes.Artifacts[0].Content, "dns-server = 100.100.100.100") || !strings.Contains(sgRes.Artifacts[0].Content, "*.ts.net") || !strings.Contains(sgRes.Artifacts[0].Content, "fd7a:115c:a1e0::/48") {
		t.Fatalf("expected Surge [General] to exclude domain-scoped MagicDNS from global dns-server and include Tailscale ranges in skip-proxy, got:\n%s", sgRes.Artifacts[0].Content)
	}

	var sbParsed struct {
		DNS struct {
			Servers []map[string]any `json:"servers"`
		} `json:"dns"`
	}
	if err := json.Unmarshal([]byte(sbContent), &sbParsed); err != nil {
		t.Fatal(err)
	}
	foundMagicDNS := false
	for _, srv := range sbParsed.DNS.Servers {
		if srv["tag"] == "dns-tailscale" {
			foundMagicDNS = true
			if _, hasDetour := srv["detour"]; hasDetour {
				t.Fatalf("local CGNAT MagicDNS server must not carry proxy detour: %#v", srv)
			}
		}
	}
	if !foundMagicDNS {
		t.Fatal("expected dns-tailscale resolver in sing-box config")
	}
}

func TestClientRuntimeTailscaleDualCoreRenderingRedactionAndTemplateMerge(t *testing.T) {
	raw, err := os.ReadFile("../../templates/global-mihomo-routing.json")
	if err != nil {
		t.Fatal(err)
	}
	var input struct {
		Kind string     `json:"kind"`
		Spec reuse.Spec `json:"spec"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	ipSlots := map[string]bool{"private-ip": true, "netflix-ip": true, "telegram-ip": true, "google-ip": true, "cn-ip": true}
	local := domain.ClientProfileIR{
		SchemaVersion: "1.0",
		ID:            "prof-ts",
		Name:          "TailscaleClient",
		OwnerID:       "alice",
		Revision:      "1",
		Endpoints: []domain.ClientEndpoint{
			{ID: "ep-us", Name: "US 1 Reality", Region: "US", OwnerID: "alice", Origin: "platform-entry", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.10", Port: 1080}},
		},
	}
	bindings := reuse.Bindings{Resources: map[string]string{}}
	for _, slot := range input.Spec.ResourceSlots {
		resID := "rs-" + slot.ID
		bindings.Resources[slot.ID] = resID
		beh, tree := "domain", "geosite"
		if ipSlots[slot.ID] {
			beh, tree = "ipcidr", "geoip"
		}
		local.Resources = append(local.Resources, domain.RuleResource{
			ID: resID, Name: slot.Name, OwnerID: "alice", Visibility: "public", UpdatePolicy: "follow", IntervalSeconds: 86400,
			Formats: []domain.RuleResourceFormat{
				{Revision: "1", Digest: "sha256:" + strings.Repeat("a", 64), Format: "mrs", Behavior: beh, Location: "remote", URL: "https://example.com/" + tree + "/" + resID + ".mrs"},
				{Revision: "1", Digest: "sha256:" + strings.Repeat("b", 64), Format: "srs", FormatVersion: 3, Location: "remote", URL: "https://example.com/" + tree + "/" + resID + ".srs"},
				{Revision: "follow", Format: "surge-list", Behavior: "classical", Location: "remote", URL: "https://example.com/" + tree + "/classical/" + resID + ".list"},
			},
		})
	}
	base, err := input.Spec.Instantiate(local, bindings)
	if err != nil {
		t.Fatal(err)
	}
	withTS := base
	withTS.Runtime.Tailscale = &domain.ClientTailscaleIntent{
		Enabled:      true,
		AuthKey:      "tskey-auth-fixture-secret",
		AcceptRoutes: true,
	}
	withTS.NativeOverrides = map[string]*domain.NativeClientOverride{
		"mihomo":   {Format: "json", RuleMode: "prepend", Content: "{}"},
		"sing-box": {Format: "json", RuleMode: "prepend", Content: "{}"},
	}

	// 1. Mihomo renders embedded type=tailscale proxy, tailscale:// MagicDNS, and Tailnet rules before private-ip
	mhRes, err := render.DefaultClients().Render(withTS, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig)
	if err != nil {
		t.Fatalf("Mihomo runtime.tailscale render failed: %v", err)
	}
	compactTS := domain.ClientProfileIR{
		SchemaVersion: "1.0",
		ID:            "prof-ts-compact",
		Name:          "CompactTS",
		OwnerID:       "alice",
		Revision:      "1",
		Endpoints:     local.Endpoints,
		DefaultAction: domain.ActionRef{Kind: "direct"},
		Runtime: domain.ClientRuntime{
			Tailscale: withTS.Runtime.Tailscale,
		},
	}
	mhCompactRes, err := render.DefaultClients().Render(compactTS, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig)
	if err != nil {
		t.Fatalf("compact Mihomo runtime.tailscale render failed: %v", err)
	}
	mhSecrets, err := render.InspectFullConfigSecrets(render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, mhCompactRes.Artifacts, mhCompactRes.NameAllocations)
	if err != nil {
		t.Fatalf("Mihomo secret inspection failed: %v", err)
	}
	if !strings.Contains(strings.Join(mhSecrets, ","), "tskey-auth-fixture-secret") {
		t.Fatalf("expected Tailscale authKey in inspected Mihomo secrets, got %v", mhSecrets)
	}
	mhContent := mhRes.Artifacts[0].Content
	for _, needle := range []string{
		`"type": "tailscale"`,
		`"accept-routes": true`,
		`"+.ts.net": "tailscale://Tailscale-组网"`,
		`"DOMAIN-SUFFIX,ts.net,Tailscale 内网"`,
		`"IP-CIDR,100.64.0.0/10,Tailscale 内网,no-resolve"`,
		`"IP-CIDR6,fd7a:115c:a1e0::/48,Tailscale 内网,no-resolve"`,
	} {
		if !strings.Contains(mhContent, needle) {
			t.Fatalf("missing %s in Mihomo Tailscale output", needle)
		}
	}
	if strings.Index(mhContent, `"IP-CIDR,100.64.0.0/10,Tailscale 内网,no-resolve"`) >= strings.Index(mhContent, `"RULE-SET,rs-private-ip,DIRECT,no-resolve"`) {
		t.Fatal("Tailnet 100.64.0.0/10 rule must precede private-ip DIRECT rule")
	}

	// 2. sing-box 1.14.4 renders endpoints[type=tailscale], dns.servers[type=tailscale], and Tailnet rules before private-ip
	sbRes, err := render.DefaultClients().Render(withTS, render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatalf("sing-box runtime.tailscale render failed: %v", err)
	}
	sbSecrets, err := render.InspectFullConfigSecrets(render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}, sbRes.Artifacts, sbRes.NameAllocations)
	if err != nil {
		t.Fatalf("sing-box secret inspection failed: %v", err)
	}
	if !strings.Contains(strings.Join(sbSecrets, ","), "tskey-auth-fixture-secret") {
		t.Fatalf("expected Tailscale authKey in inspected sing-box secrets, got %v", sbSecrets)
	}
	sbContent := sbRes.Artifacts[0].Content
	for _, needle := range []string{
		`"type": "tailscale"`,
		`"endpoint": "Tailscale-组网"`,
		`"tag": "rw-tailscale-dns"`,
		`"domain_resolver": "dns-cn"`,
	} {
		if !strings.Contains(sbContent, needle) {
			t.Fatalf("missing %s in sing-box Tailscale output", needle)
		}
	}
	var sbRouteDoc struct {
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal([]byte(sbContent), &sbRouteDoc); err != nil {
		t.Fatal(err)
	}
	tsRuleIdx, privRuleIdx := -1, -1
	for idx, r := range sbRouteDoc.Route.Rules {
		rawRule, _ := json.Marshal(r)
		sRule := string(rawRule)
		if tsRuleIdx < 0 && strings.Contains(sRule, `"100.64.0.0/10"`) {
			tsRuleIdx = idx
		}
		if privRuleIdx < 0 && strings.Contains(sRule, `"rs-private-ip"`) {
			privRuleIdx = idx
		}
	}
	if tsRuleIdx < 0 || privRuleIdx < 0 || tsRuleIdx >= privRuleIdx {
		t.Fatalf("sing-box Tailnet 100.64.0.0/10 rule (idx=%d) must precede rs-private-ip rule (idx=%d)", tsRuleIdx, privRuleIdx)
	}

	// 3. Surge export on unified 1:1 profile degrades cleanly without failing
	withTSNoNative := withTS
	withTSNoNative.NativeOverrides = nil
	if _, err := render.DefaultClients().Render(withTSNoNative, render.Target{AdapterID: "surge", Version: render.SurgeVersion}, render.FullConfig); err != nil {
		t.Fatalf("Surge unified export failed with runtime.tailscale enabled: %v", err)
	}

	// 4. Template SanitizeProfile strips personal Tailscale settings, while 3-way MergeProfile preserves local runtime.tailscale
	sanitized, err := reuse.SanitizeProfile(withTSNoNative)
	if err != nil {
		t.Fatalf("SanitizeProfile failed: %v", err)
	}
	if sanitized.Runtime.Tailscale != nil {
		t.Fatalf("expected SanitizeProfile to strip personal runtime.tailscale, got %+v", sanitized.Runtime.Tailscale)
	}
	merged, kept := reuse.MergeProfile(base, withTSNoNative, base)
	if merged.Runtime.Tailscale == nil || merged.Runtime.Tailscale.AuthKey != "tskey-auth-fixture-secret" {
		t.Fatalf("expected MergeProfile to preserve local runtime.tailscale, got %+v (kept=%v)", merged.Runtime.Tailscale, kept)
	}

	// 5. HTTP profile list redacts runtime.tailscale.authKey, /reveal exposes it, and saving with empty authKey preserves the stored secret
	s, srv := makeServer(t)
	u := inviteClient(t, s, srv, "ts-http-user")
	httpProfile := map[string]any{
		"id":   "prof-http-ts",
		"name": "HTTP Tailscale Profile",
		"ir": map[string]any{
			"schemaVersion": "1.0",
			"id":            "prof-http-ts",
			"name":          "HTTP Tailscale Profile",
			"ownerId":       u.id,
			"revision":      "1",
			"defaultAction": map[string]any{"kind": "direct"},
			"runtime": map[string]any{
				"mixedPort": 7890,
				"tailscale": map[string]any{
					"enabled":      true,
					"authKey":      "tskey-auth-fixture-http-secret",
					"acceptRoutes": true,
				},
			},
		},
	}
	if code, _, rawBody := req(t, u.c, "POST", srv.URL+"/api/me/profiles", u.csrf, httpProfile); (code != 200 && code != 201) || strings.Contains(rawBody, "tskey-auth-fixture-http-secret") {
		t.Fatalf("POST profile expected 200/201 with redacted response, got %d %s", code, rawBody)
	}
	if code, _, listBody := req(t, u.c, "GET", srv.URL+"/api/me/profiles", "", nil); code != 200 || strings.Contains(listBody, "tskey-auth-fixture-http-secret") {
		t.Fatalf("GET /api/me/profiles leaked runtime.tailscale.authKey: %d %s", code, listBody)
	}
	code, _, revBody := req(t, u.c, "GET", srv.URL+"/api/me/profiles/prof-http-ts/reveal", "", nil)
	if code != 200 || !strings.Contains(revBody, "tskey-auth-fixture-http-secret") {
		t.Fatalf("GET /reveal expected stored authKey, got %d %s", code, revBody)
	}
	// Re-saving after clearing authKey string in payload preserves existing stored secret
	updIR := httpProfile["ir"].(map[string]any)
	updRT := updIR["runtime"].(map[string]any)
	updTS := updRT["tailscale"].(map[string]any)
	updTS["authKey"] = ""
	updTS["hostname"] = "laptop-ts"
	if code, _, rawBody := req(t, u.c, "PUT", srv.URL+"/api/me/profiles/prof-http-ts", u.csrf, httpProfile); code != 200 {
		t.Fatalf("PUT profile update failed: %d %s", code, rawBody)
	}
	if code, _, revBody2 := req(t, u.c, "GET", srv.URL+"/api/me/profiles/prof-http-ts/reveal", "", nil); code != 200 || !strings.Contains(revBody2, "tskey-auth-fixture-http-secret") || !strings.Contains(revBody2, `"hostname":"laptop-ts"`) {
		t.Fatalf("expected stored authKey preserved across hostname edit, got %d %s", code, revBody2)
	}
}

func TestTemplateTwoLevelStickinessTopologyAndClientRenderContracts(t *testing.T) {
	raw, err := os.ReadFile("../../templates/global-mihomo-routing.json")
	if err != nil {
		t.Fatal(err)
	}
	var input struct {
		Kind string     `json:"kind"`
		Spec reuse.Spec `json:"spec"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	if input.Spec.StickyOptions == nil || input.Spec.StickyOptions.RegionMode != "sticky" || !input.Spec.StickyOptions.LandingGroups {
		t.Fatalf("expected template default stickyOptions={regionMode:sticky, landingGroups:true}, got %+v", input.Spec.StickyOptions)
	}

	ipSlots := map[string]bool{"private-ip": true, "netflix-ip": true, "telegram-ip": true, "google-ip": true, "cn-ip": true}
	local := domain.ClientProfileIR{
		SchemaVersion: "1.0",
		ID:            "prof-sticky",
		Name:          "StickyContract",
		OwnerID:       "alice",
		Revision:      "1",
		Endpoints: []domain.ClientEndpoint{
			// 4 paths landing on US 1 (direct multi-protocol + CDN + relay hop)
			{ID: "ep-us-reality", Name: "US 1 Reality", Region: "US", OwnerID: "alice", Origin: "platform-entry", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.11", Port: 1080}},
			{ID: "ep-us-hy2", Name: "US 1 Hy2", Region: "US", OwnerID: "alice", Origin: "platform-entry", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.12", Port: 1080}},
			{ID: "ep-us-cf", Name: "US 1 WS [Cloudflare]", Region: "US", OwnerID: "alice", Origin: "platform-entry", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.13", Port: 1080}},
			{ID: "ep-us-relay", Name: "US 1 Reality [FRA中转加速]", Region: "US", OwnerID: "alice", Origin: "platform-entry", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.14", Port: 1080}},
			// 2 paths landing on US 2 (second machine in the same US region)
			{ID: "ep-us2-reality", Name: "US 2 Reality", Region: "US", OwnerID: "alice", Origin: "platform-entry", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.15", Port: 1080}},
			{ID: "ep-us2-hy2", Name: "US 2 Hy2", Region: "US", OwnerID: "alice", Origin: "platform-entry", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.16", Port: 1080}},
			// 2 paths landing on UK GTT (arrow hop notation + direct)
			{ID: "ep-uk-hop", Name: "DE FRA 1 -> UK GTT Hy2", Region: "UK", OwnerID: "alice", Origin: "platform-entry", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.21", Port: 1080}},
			{ID: "ep-uk-direct", Name: "UK GTT Reality", Region: "UK", OwnerID: "alice", Origin: "platform-entry", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.22", Port: 1080}},
			// Single-protocol platform-entry on DE FRA 1 (still qualifies because protocol token stripped on platform-entry)
			{ID: "ep-de-hy2", Name: "DE FRA 1 Hy2", Region: "DE", OwnerID: "alice", Origin: "platform-entry", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.31", Port: 1080}},
			// Single-node external airport endpoints (must NEVER be wrapped into redundant 1-node groups)
			{ID: "ep-jp-01", Name: "🇯🇵日本高速01|CTCU|0.5x", Region: "JP", OwnerID: "alice", Origin: "imported", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.41", Port: 1080}},
			{ID: "ep-jp-02", Name: "🇯🇵日本高速02|CTCU|0.5x", Region: "JP", OwnerID: "alice", Origin: "imported", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.42", Port: 1080}},
		},
	}
	baseResources := map[string]string{}
	for _, slot := range input.Spec.ResourceSlots {
		resID := "rs-" + slot.ID
		baseResources[slot.ID] = resID
		beh := "domain"
		tree := "geosite"
		if ipSlots[slot.ID] {
			beh = "ipcidr"
			tree = "geoip"
		}
		local.Resources = append(local.Resources, domain.RuleResource{
			ID:              resID,
			Name:            slot.Name,
			OwnerID:         "alice",
			Visibility:      "public",
			UpdatePolicy:    "follow",
			IntervalSeconds: 86400,
			Formats: []domain.RuleResourceFormat{
				{Revision: "1", Digest: "sha256:" + strings.Repeat("a", 64), Format: "mrs", Behavior: beh, Location: "remote", URL: "https://example.com/" + tree + "/" + resID + ".mrs"},
				{Revision: "1", Digest: "sha256:" + strings.Repeat("b", 64), Format: "srs", FormatVersion: 2, Location: "remote", URL: "https://example.com/" + tree + "/" + resID + ".srs"},
				{Revision: "follow", Format: "surge-list", Behavior: "classical", Location: "remote", URL: "https://example.com/" + tree + "/classical/" + resID + ".list"},
			},
		})
	}

	// 1. Default sticky topology: regionMode="sticky", landingGroups=true
	instSticky, err := input.Spec.Instantiate(local, reuse.Bindings{Resources: baseResources})
	if err != nil {
		t.Fatal(err)
	}
	if err := domain.ValidateClientProfile(instSticky); err != nil {
		t.Fatal(err)
	}
	mihomoRes, err := render.DefaultClients().Render(instSticky, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	var mihomoDoc struct {
		ProxyGroups []struct {
			Name      string   `json:"name"`
			Type      string   `json:"type"`
			Tolerance int      `json:"tolerance"`
			Proxies   []string `json:"proxies"`
		} `json:"proxy-groups"`
	}
	if err := json.Unmarshal([]byte(mihomoRes.Artifacts[0].Content), &mihomoDoc); err != nil {
		t.Fatalf("unmarshal Mihomo JSON: %v", err)
	}
	groupsByName := map[string]struct {
		Type      string
		Tolerance int
		Proxies   []string
	}{}
	for _, g := range mihomoDoc.ProxyGroups {
		groupsByName[g.Name] = struct {
			Type      string
			Tolerance int
			Proxies   []string
		}{Type: g.Type, Tolerance: g.Tolerance, Proxies: g.Proxies}
	}

	// Landing-host groups synthesized with url-test + 50ms tolerance
	for name, expectedCount := range map[string]int{
		"🇺🇸 US 1":     4,
		"🇺🇸 US 2":     2,
		"🇬🇧 UK GTT":   2,
		"🇩🇪 DE FRA 1": 1,
	} {
		g, ok := groupsByName[name]
		if !ok {
			t.Fatalf("missing synthesized landing-host sticky group %q", name)
		}
		if g.Type != "url-test" || g.Tolerance != 50 || len(g.Proxies) != expectedCount {
			t.Fatalf("landing group %q unexpected shape: %+v", name, g)
		}
	}
	// Single-node external airport endpoints must not be wrapped into 1-node groups
	for _, g := range mihomoDoc.ProxyGroups {
		if strings.Contains(g.Name, "日本高速01") || strings.Contains(g.Name, "日本高速02") {
			t.Fatalf("single-node airport endpoint must not produce redundant wrapper group %q", g.Name)
		}
	}
	// Regional groups compile as fallback over landing-host groups (or raw airport nodes when unclustered)
	usReg := groupsByName["🇺🇸 美国"]
	if usReg.Type != "fallback" || len(usReg.Proxies) != 2 || usReg.Proxies[0] != "🇺🇸 US 1" || usReg.Proxies[1] != "🇺🇸 US 2" {
		t.Fatalf("expected 🇺🇸 美国 to be fallback over [🇺🇸 US 1, 🇺🇸 US 2], got %+v", usReg)
	}
	jpReg := groupsByName["🇯🇵 日本"]
	if jpReg.Type != "fallback" || len(jpReg.Proxies) != 2 || jpReg.Proxies[0] != "🇯🇵日本高速01|CTCU|0.5x" {
		t.Fatalf("expected 🇯🇵 日本 to be fallback over raw airport nodes, got %+v", jpReg)
	}
	// Proxy & AI groups expose landing-host groups; media groups remain uncluttered
	containsStr := func(xs []string, target string) bool {
		for _, x := range xs {
			if x == target {
				return true
			}
		}
		return false
	}
	for _, aiGroup := range []string{"选择代理", "AI服务", "OpenAI", "Gemini", "Claude", "GitHub Copilot", "Perplexity", "Grok", "Microsoft Copilot"} {
		if !containsStr(groupsByName[aiGroup].Proxies, "🇺🇸 US 1") || !containsStr(groupsByName[aiGroup].Proxies, "🇬🇧 UK GTT") {
			t.Fatalf("expected %q to expose landing-host sticky groups, got %v", aiGroup, groupsByName[aiGroup].Proxies)
		}
	}
	for _, mediaGroup := range []string{"哔哩哔哩", "Youtube", "Netflix"} {
		if containsStr(groupsByName[mediaGroup].Proxies, "🇺🇸 US 1") {
			t.Fatalf("expected media group %q not to be cluttered with landing-host groups, got %v", mediaGroup, groupsByName[mediaGroup].Proxies)
		}
	}

	// sing-box 1.14 renders regional fallback with 5000ms failover hysteresis and landing-host url-test with 50ms
	sbRes, err := render.DefaultClients().Render(instSticky, render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	var sbDoc struct {
		Outbounds []struct {
			Tag       string `json:"tag"`
			Type      string `json:"type"`
			Tolerance int    `json:"tolerance"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal([]byte(sbRes.Artifacts[0].Content), &sbDoc); err != nil {
		t.Fatal(err)
	}
	sbTolerance := map[string]int{}
	for _, ob := range sbDoc.Outbounds {
		if ob.Type == "urltest" {
			sbTolerance[ob.Tag] = ob.Tolerance
		}
	}
	if sbTolerance["🇺🇸 美国"] != 5000 || sbTolerance["🇺🇸 US 1"] != 50 {
		t.Fatalf("expected sing-box tolerance 🇺🇸 美国=5000 and 🇺🇸 US 1=50, got %v", sbTolerance)
	}

	// 2. User override via Bindings.StickyOptions: regionMode="url-test", landingGroups=false
	nonStickyOverride := &domain.StickyOptions{RegionMode: "url-test", LandingGroups: false}
	instFast, err := input.Spec.Instantiate(local, reuse.Bindings{
		Resources:     baseResources,
		StickyOptions: nonStickyOverride,
	})
	if err != nil {
		t.Fatal(err)
	}
	fastRes, err := render.DefaultClients().Render(instFast, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	var fastDoc struct {
		ProxyGroups []struct {
			Name    string   `json:"name"`
			Type    string   `json:"type"`
			Proxies []string `json:"proxies"`
		} `json:"proxy-groups"`
	}
	if err := json.Unmarshal([]byte(fastRes.Artifacts[0].Content), &fastDoc); err != nil {
		t.Fatal(err)
	}
	for _, g := range fastDoc.ProxyGroups {
		if g.Name == "🇺🇸 US 1" || g.Name == "🇬🇧 UK GTT" {
			t.Fatalf("expected no landing-host groups when landingGroups=false, found %q", g.Name)
		}
		if g.Name == "🇺🇸 美国" {
			if g.Type != "url-test" || len(g.Proxies) != 6 {
				t.Fatalf("expected 🇺🇸 美国 to be url-test over 6 raw US endpoints when overridden, got %+v", g)
			}
		}
	}

	// 3. Three-way MergeProfile preserves user's local StickyOptions customization across template updates
	merged, _ := reuse.MergeProfile(instSticky, instFast, instSticky)
	if merged.StickyOptions == nil || merged.StickyOptions.RegionMode != "url-test" || merged.StickyOptions.LandingGroups {
		t.Fatalf("expected 3-way MergeProfile to preserve local stickyOptions override, got %+v", merged.StickyOptions)
	}
}
