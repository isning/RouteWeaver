package httpapi_test

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestMultiClientFeedNegotiationPreservesFullPolicyAndNodesOnlyContracts(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	user := inviteClient(t, s, srv, "multi-client-owner")
	base := srv.URL + "/api/me"

	if code, _, _ := req(t, admin, "PUT", srv.URL+"/api/admin/subscription-delivery", "", map[string]any{
		"detectClientFormat": true,
		"builtInProfilePage": true,
		"refreshHours":       6,
		"revision":           0,
	}); code != http.StatusOK {
		t.Fatalf("enable client format detection: %d", code)
	}

	// Register 10 multi-format shared rule resources (exceeding RenderBounded's 8-resource cap)
	// with mrs + srs + surge-list formats so every client target resolves its native rule format.
	profile := templateTestProfile("multi-client-full", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion})
	profile.IR.Endpoints = []domain.ClientEndpoint{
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
		{
			ID: "uk-hy2", Origin: "imported", Name: "UK Hysteria2",
			Connection: domain.Connection{
				Protocol: "hysteria2", Host: "198.51.100.30", Port: 9443, Password: "hy2-secret-fixture",
				TLS: &domain.TLSOptions{Enabled: true, ServerName: "uk.example.com"},
			},
		},
	}
	profile.IR.Groups = []domain.PolicyGroup{
		{
			ID: "select", Name: "Select Proxy", Kind: "manual",
			Members: []domain.ActionRef{
				{Kind: "group", Ref: "auto"},
				{Kind: "group", Ref: "fallback"},
				{Kind: "endpoint", Ref: "us-reality"},
				{Kind: "endpoint", Ref: "de-anytls"},
				{Kind: "endpoint", Ref: "uk-hy2"},
			},
		},
		{
			ID: "auto", Name: "Auto Fastest", Kind: "url-test",
			TestURL: "https://www.gstatic.com/generate_204", IntervalSeconds: 300,
			Members: []domain.ActionRef{
				{Kind: "endpoint", Ref: "us-reality"},
				{Kind: "endpoint", Ref: "de-anytls"},
			},
		},
		{
			ID: "fallback", Name: "Auto Failover", Kind: "fallback",
			TestURL: "https://www.gstatic.com/generate_204", IntervalSeconds: 300,
			Members: []domain.ActionRef{
				{Kind: "endpoint", Ref: "us-reality"},
				{Kind: "endpoint", Ref: "uk-hy2"},
			},
		},
	}
	profile.IR.DefaultAction = domain.ActionRef{Kind: "group", Ref: "select"}
	profile.IR.Resources = nil
	profile.IR.Rules = nil

	for i := 0; i < 10; i++ {
		resID := fmt.Sprintf("shared-set-%02d", i)
		shared := domain.RuleResource{
			ID:              resID,
			Name:            fmt.Sprintf("Shared Set %02d", i),
			Visibility:      "public",
			UpdatePolicy:    "follow",
			IntervalSeconds: 86400,
			Formats: []domain.RuleResourceFormat{
				{Format: "mrs", Behavior: "domain", Location: "remote", URL: fmt.Sprintf("https://rules.example/meta/%s.mrs", resID)},
				{Format: "srs", FormatVersion: 3, Location: "remote", URL: fmt.Sprintf("https://rules.example/sing/%s.srs", resID)},
				{Format: "surge-list", Behavior: "classical", Location: "remote", URL: fmt.Sprintf("https://rules.example/classical/%s.list", resID)},
			},
		}
		if code, body, _ := req(t, admin, "POST", srv.URL+"/api/admin/shared-resources", "", shared); code != http.StatusOK {
			t.Fatalf("create shared resource %s: %d (%v)", resID, code, body)
		}
		profile.IR.Resources = append(profile.IR.Resources, shared)
		profile.IR.Rules = append(profile.IR.Rules, domain.PolicyRule{
			ID:     "rule-" + resID,
			Match:  domain.MatchExpression{Op: "resource", Value: resID},
			Action: domain.ActionRef{Kind: "group", Ref: "select"},
		})
	}

	if code, body, _ := req(t, user.c, "POST", base+"/profiles", user.csrf, profile); code != http.StatusOK {
		t.Fatalf("save profile: %d (%v)", code, body)
	}
	code, created, _ := req(t, user.c, "POST", base+"/outputs", user.csrf, map[string]any{
		"id": "full-multi", "name": "Full Multi", "profileId": profile.ID,
		"target": render.Target{AdapterID: "mihomo", Version: render.MihomoVersion},
		"mode":   render.FullConfig,
	})
	if code != http.StatusCreated {
		t.Fatalf("publish FullConfig output: %d (%v)", code, created)
	}
	feedPath := created["feedPath"].(string)

	code, access, _ := req(t, user.c, "GET", base+"/outputs/full-multi/access", "", nil)
	if code != http.StatusOK {
		t.Fatalf("get output access: %d", code)
	}
	for _, key := range []string{"singBoxURL", "surgeURL", "loonURL", "quanxURL", "shadowrocketURL"} {
		if link, _ := access[key].(string); link == "" {
			t.Fatalf("expected %s to be advertised on multi-format FullConfig output, got %+v", key, access)
		}
	}

	// Verify User-Agent auto-negotiation on FullConfig delivers native full-routing configurations.
	uaFullChecks := []struct {
		ua          string
		mustContain []string
		mustExclude []string
	}{
		{"Stash/3.2.0", []string{`"rule-providers"`, "shared-set-09.mrs", `"rules"`}, []string{".srs", ".list"}},
		{"clash-verge-rev/2.2.0", []string{`"rule-providers"`, "shared-set-09.mrs"}, []string{".srs", ".list"}},
		{"SFI/1.14.4 (iOS; sing-box 1.14.4)", []string{`"rule_set"`, "shared-set-09.srs", `"type": "urltest"`, `"tolerance": 5000`}, []string{".mrs", ".list"}},
		{"Hiddify/2.5.7", []string{`"rule_set"`, "shared-set-09.srs", `"route"`, `"tolerance": 5000`}, []string{".mrs", ".list"}},
		{"Surge iOS/3399", []string{"#!MANAGED-CONFIG ", "interval=21600 strict=false", "[Proxy]", "RULE-SET,https://rules.example/classical/shared-set-09.list,"}, []string{".mrs", ".srs"}},
		{"Loon/816 CFNetwork/1568.200.51", []string{"[Remote Rule]", "https://rules.example/classical/shared-set-09.list", "[Proxy]", "= AnyTLS,"}, []string{".mrs", ".srs"}},
		{"Quantumult%20X/1.5.5 (iPhone16,2; iOS 18.1)", []string{"[filter_remote]", "https://rules.example/classical/shared-set-09.list", "[server_local]", "anytls=198.51.100.20:8443"}, []string{".mrs", ".srs"}},
		{"Shadowrocket/2.2.62", []string{"[General]", "[Proxy]", "RULE-SET,https://rules.example/classical/shared-set-09.list,"}, []string{".mrs", ".srs"}},
		// v2rayNG (a node-only URI client) must NEVER silently drop published routing policy on FullConfig!
		{"v2rayNG/2.1.4", []string{`"proxies"`, `"rules"`, "shared-set-09.mrs"}, []string{"vless://"}},
	}
	for _, tc := range uaFullChecks {
		body, vary := fetchShareAgent(t, srv.URL, feedPath, tc.ua)
		if !strings.Contains(vary, "User-Agent") {
			t.Fatalf("FullConfig response for %s missing Vary: User-Agent (%q)", tc.ua, vary)
		}
		for _, needle := range tc.mustContain {
			if !strings.Contains(body, needle) {
				t.Fatalf("FullConfig UA %s missing %q in:\n%s", tc.ua, needle, body)
			}
		}
		for _, forbidden := range tc.mustExclude {
			if strings.Contains(body, forbidden) {
				t.Fatalf("FullConfig UA %s unexpectedly contained %q in:\n%s", tc.ua, forbidden, body)
			}
		}
	}

	// Verify explicit query parameter formats (?format=surge, ?format=loon, ?format=quanx, ?format=hiddify, ?format=stash).
	for _, q := range []struct{ format, needle string }{
		{"surge", "#!MANAGED-CONFIG "},
		{"loon", "[Remote Rule]"},
		{"quanx", "[filter_remote]"},
		{"shadowrocket", "RULE-SET,https://rules.example/classical/shared-set-09.list"},
		{"hiddify", "shared-set-09.srs"},
		{"stash", "shared-set-09.mrs"},
	} {
		code, _, body := req(t, http.DefaultClient, "GET", srv.URL+feedPath+"?format="+q.format, "", nil)
		if code != http.StatusOK || !strings.Contains(body, q.needle) {
			t.Fatalf("?format=%s returned %d without %q:\n%s", q.format, code, q.needle, body)
		}
	}

	// Now publish NodesOnly from the same profile and verify client-native node lists.
	code, nodesCreated, _ := req(t, user.c, "POST", base+"/outputs", user.csrf, map[string]any{
		"id": "nodes-multi", "name": "Nodes Multi", "profileId": profile.ID,
		"target": render.Target{AdapterID: "mihomo", Version: render.MihomoVersion},
		"mode":   render.NodesOnly,
	})
	if code != http.StatusCreated {
		t.Fatalf("publish NodesOnly output: %d (%v)", code, nodesCreated)
	}
	nodesFeedPath := nodesCreated["feedPath"].(string)

	srBase64, _ := fetchShareAgent(t, srv.URL, nodesFeedPath, "Shadowrocket/2.2.62")
	srDecoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(srBase64))
	if err != nil || !strings.Contains(string(srDecoded), "vless://") || !strings.Contains(string(srDecoded), "anytls://") || !strings.Contains(string(srDecoded), "hysteria2://") {
		t.Fatalf("Shadowrocket NodesOnly did not return valid Base64 URI list: err=%v decoded=%q", err, string(srDecoded))
	}

	surgeNodes, _ := fetchShareAgent(t, srv.URL, nodesFeedPath, "Surge iOS/3399")
	if !strings.Contains(surgeNodes, "= vless, 198.51.100.10, 443") || strings.Contains(surgeNodes, "[Rule]") {
		t.Fatalf("Surge NodesOnly unexpected body:\n%s", surgeNodes)
	}

	loonNodes, _ := fetchShareAgent(t, srv.URL, nodesFeedPath, "Loon/816")
	if !strings.Contains(loonNodes, "= VLESS, 198.51.100.10, 443") || strings.Contains(loonNodes, "[Rule]") {
		t.Fatalf("Loon NodesOnly unexpected body:\n%s", loonNodes)
	}

	quanxNodes, _ := fetchShareAgent(t, srv.URL, nodesFeedPath, "Quantumult%20X/1.5.5")
	if !strings.Contains(quanxNodes, "vless=198.51.100.10:443") || strings.Contains(quanxNodes, "[filter_local]") {
		t.Fatalf("QuanX NodesOnly unexpected body:\n%s", quanxNodes)
	}

	// Enabling personal userspace Tailscale on the profile must keep unified FullConfig
	// alternates available for Apple clients with clean degradation and zero secret leakage.
	profile.ID = "multi-profile-ts"
	profile.Name = "Multi Profile Tailscale"
	profile.IR.Runtime.Tailscale = &domain.ClientTailscaleIntent{
		Enabled:      true,
		AuthKey:      "tskey-auth-fixture-secret",
		AcceptRoutes: true,
	}
	if code, body, _ := req(t, user.c, "POST", base+"/profiles", user.csrf, profile); code != http.StatusOK {
		t.Fatalf("save tailscale profile: %d (%v)", code, body)
	}
	code, tsCreated, _ := req(t, user.c, "POST", base+"/outputs", user.csrf, map[string]any{
		"id": "full-multi-ts", "name": "Full Multi Tailscale", "profileId": profile.ID,
		"target": render.Target{AdapterID: "mihomo", Version: render.MihomoVersion},
		"mode":   render.FullConfig,
	})
	if code != http.StatusCreated {
		t.Fatalf("publish Tailscale FullConfig output: %d (%v)", code, tsCreated)
	}
	tsFeedPath := tsCreated["feedPath"].(string)

	code, tsAccess, _ := req(t, user.c, "GET", base+"/outputs/full-multi-ts/access", "", nil)
	if code != http.StatusOK {
		t.Fatalf("get tailscale output access: %d", code)
	}
	for _, key := range []string{"singBoxURL", "surgeURL", "loonURL", "quanxURL", "shadowrocketURL"} {
		if link, _ := tsAccess[key].(string); link == "" {
			t.Fatalf("expected %s to remain advertised when runtime.tailscale is enabled, got %+v", key, tsAccess)
		}
	}

	mhTSBody, _ := fetchShareAgent(t, srv.URL, tsFeedPath, "Stash/3.2.0")
	if !strings.Contains(mhTSBody, "tskey-auth-fixture-secret") || !strings.Contains(mhTSBody, "tailscale://") {
		t.Fatalf("expected Mihomo feed to render userspace Tailscale credentials, got:\n%s", mhTSBody)
	}
	sbTSBody, _ := fetchShareAgent(t, srv.URL, tsFeedPath, "SFI/1.14.4 (iOS; sing-box 1.14.4)")
	if !strings.Contains(sbTSBody, "tskey-auth-fixture-secret") || !strings.Contains(sbTSBody, `"type": "tailscale"`) {
		t.Fatalf("expected sing-box feed to render userspace Tailscale endpoint, got:\n%s", sbTSBody)
	}
	for _, fmtName := range []string{"surge", "loon", "quanx", "shadowrocket"} {
		code, _, body := req(t, http.DefaultClient, "GET", srv.URL+tsFeedPath+"?format="+fmtName, "", nil)
		if code != http.StatusOK {
			t.Fatalf("?format=%s with runtime.tailscale returned %d:\n%s", fmtName, code, body)
		}
		if strings.Contains(body, "tskey-auth-fixture-secret") || strings.Contains(body, "tailscale://") {
			t.Fatalf("?format=%s leaked Tailscale secret or scheme:\n%s", fmtName, body)
		}
	}
}
