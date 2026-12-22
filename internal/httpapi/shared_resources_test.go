package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/reuse"
)

func TestSharedRuleResourcesAutoBindInTemplateAndProfile(t *testing.T) {
	s, srv := makeServer(t)
	member := inviteClient(t, s, srv, "shared-res-member")

	adminDo := func(method, path string, body any) (int, string) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		r, _ := http.NewRequest(method, srv.URL+path, reader)
		r.Header.Set("Authorization", "Bearer 012345678901234567890123456789012345")
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}

	shared := domain.RuleResource{
		ID:           "openai",
		Name:         "OpenAI (平台共享)",
		Visibility:   "public",
		UpdatePolicy: "follow",
		Formats: []domain.RuleResourceFormat{
			{
				Format:   "mrs",
				Behavior: "domain",
				Location: "remote",
				URL:      "https://github.com/MetaCubeX/meta-rules-dat/raw/meta/geo/geosite/openai.mrs",
			},
		},
	}

	// Non-admin cannot publish shared resource.
	if status, _, _ := req(t, member.c, "POST", srv.URL+"/api/admin/shared-resources", member.csrf, shared); status != 403 {
		t.Fatalf("expected 403 for member creating shared resource, got %d", status)
	}

	// Admin creates shared resource.
	if status, raw := adminDo("POST", "/api/admin/shared-resources", shared); status != 200 {
		t.Fatalf("create shared resource: status %d %s", status, raw)
	}

	// Member can list shared resources.
	status, _, raw := req(t, member.c, "GET", srv.URL+"/api/shared-resources", "", nil)
	if status != 200 || !strings.Contains(raw, `"openai"`) {
		t.Fatalf("list shared resources: status %d %s", status, raw)
	}

	// Admin publishes a client-profile template with a resourceSlot "openai".
	spec := reuse.Spec{
		ResourceSlots: []reuse.Slot{{ID: "openai", Name: "OpenAI"}},
		Groups:        []reuse.Group{{ID: "proxy", Name: "Proxy", Kind: "manual", Dynamic: &reuse.Filter{}}},
		Rules: []domain.PolicyRule{{
			ID:     "rule-openai",
			Match:  domain.MatchExpression{Op: "resource", Value: "openai"},
			Action: domain.ActionRef{Kind: "group", Ref: "proxy"},
		}},
		DefaultAction: domain.ActionRef{Kind: "group", Ref: "proxy"},
	}
	if code, _, body := adminTemplateRequest(t, srv, map[string]any{
		"id":              "shared-slot-tpl",
		"name":            "Shared Slot Template",
		"kind":            reuse.ClientProfile,
		"expectedVersion": 0,
		"spec":            spec,
	}); code != 201 {
		t.Fatalf("publish template: %d %s", code, body)
	}

	// Member creates a blank profile and selects the template with NO manual bindings.resources.
	prof := templateTestProfile("member-prof", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion})
	if code, _, body := req(t, member.c, "POST", srv.URL+"/api/me/profiles", member.csrf, prof); code != 200 {
		t.Fatalf("create profile: %d %s", code, body)
	}
	if code, _, body := req(t, member.c, "POST", srv.URL+"/api/me/templates/shared-slot-tpl/select", member.csrf, map[string]any{
		"mode":     "follow",
		"targetId": "member-prof",
	}); code != 200 {
		t.Fatalf("auto-bind selectTemplate failed: %d %s", code, body)
	}

	// Verify profile now contains the auto-bound shared resource and renders cleanly.
	code, _, body := req(t, member.c, "GET", srv.URL+"/api/me/profiles/member-prof/reveal", "", nil)
	if code != 200 {
		t.Fatalf("read profile: %d %s", code, body)
	}
	var saved httpapi.Profile
	if err := json.Unmarshal([]byte(body), &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.IR.Resources) != 1 || saved.IR.Resources[0].ID != "openai" {
		t.Fatalf("expected auto-attached shared resource openai, got %+v", saved.IR.Resources)
	}

	// Admin deletes shared resource.
	if status, raw := adminDo("DELETE", "/api/admin/shared-resources/openai", nil); status != 200 {
		t.Fatalf("delete shared resource: %d %s", status, raw)
	}
}
