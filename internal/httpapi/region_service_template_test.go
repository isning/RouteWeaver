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
}
