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
	ipSlots := map[string]bool{"private-ip": true, "netflix-ip": true, "telegram-ip": true, "cn-ip": true}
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
		if ipSlots[slot.ID] {
			beh = "ipcidr"
		}
		local.Resources = append(local.Resources, domain.RuleResource{
			ID:         resID,
			Name:       slot.Name,
			OwnerID:    "alice",
			Visibility: "public",

			UpdatePolicy:    "follow",
			IntervalSeconds: 86400, Formats: []domain.RuleResourceFormat{{Revision: "1",
				Digest:   "sha256:" + strings.Repeat("a", 64),
				Format:   "mrs",
				Behavior: beh,
				Location: "remote",
				URL:      "https://example.com/" + resID + ".mrs"}},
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
	content := res.Artifacts[0].Content
	for _, expected := range []string{
		"RULE-SET,rs-private-ip,DIRECT,no-resolve",
		"RULE-SET,rs-telegram-ip,Telegram,no-resolve",
		"RULE-SET,rs-netflix-ip,Netflix,no-resolve",
		"RULE-SET,rs-gfwlist,选择代理",
		"RULE-SET,rs-cn-ip,DIRECT",
		"DOMAIN-SUFFIX,copilot.microsoft.com,Microsoft Copilot",
		"DOMAIN,edgeservices.bing.com,Microsoft Copilot",
		"DOMAIN-SUFFIX,truthsocial.com,Truth Social",
		"🇺🇸 美国",
		"🇬🇧 英国",
		"🇩🇪 德国",
		"https://fastly.jsdelivr.net/gh/Koolson/Qure@master/IconSet/Color/",
		"\"respect-rules\": true",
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
}
