package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
)

func TestCoreInstanceNativeOverrideRedactionRevealAndValidation(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	tenant := inviteClient(t, s, srv, "viewer")

	if code, _, raw := req(t, admin, http.MethodPost, srv.URL+"/api/hosts", "", map[string]any{"id": "h-sb", "name": "SingBox Host", "address": "127.0.0.1"}); code != http.StatusOK {
		t.Fatalf("create host: %d %s", code, raw)
	}

	nativeContent := `{"route":{"rules":[{"domain":["override-marker.example"],"action":"reject"}]}}`
	corePayload := domain.CoreInstance{
		ID:        "core-sb-managed",
		HostID:    "h-sb",
		Name:      "Managed SingBox",
		AdapterID: render.ServerAdapterManagedSingBox,
		Version:   render.ManagedSingBoxVersion,
		NativeOverride: &domain.NativeServerOverride{
			SchemaVersion: "1",
			RuleMode:      "prepend",
			Content:       nativeContent,
		},
	}

	code, created, raw := req(t, admin, http.MethodPost, srv.URL+"/api/core-instances", "", corePayload)
	if code != http.StatusOK {
		t.Fatalf("create core-instance with nativeOverride: %d %s", code, raw)
	}
	overrideMap, _ := created["nativeOverride"].(map[string]any)
	if overrideMap == nil || overrideMap["redacted"] != true || overrideMap["content"] != "" && overrideMap["content"] != nil {
		t.Fatalf("create response leaked nativeOverride content: %s", raw)
	}
	if strings.Contains(raw, "override-marker.example") {
		t.Fatalf("create response contained unredacted marker: %s", raw)
	}

	// GET /api/core-instances must remain []domain.CoreInstance (unwrapped JSON array) with redacted override.
	code, _, listRaw := req(t, admin, http.MethodGet, srv.URL+"/api/core-instances", "", nil)
	if code != http.StatusOK {
		t.Fatalf("list core-instances: %d %s", code, listRaw)
	}
	var instances []domain.CoreInstance
	if err := json.Unmarshal([]byte(listRaw), &instances); err != nil {
		t.Fatalf("GET /api/core-instances must return array, got error %v: %s", err, listRaw)
	}
	if len(instances) != 1 || instances[0].NativeOverride == nil || !instances[0].NativeOverride.Redacted || instances[0].NativeOverride.Content != "" {
		t.Fatalf("list core-instances did not redact nativeOverride properly: %+v", instances)
	}

	// Tenant cannot reveal core native override.
	if code, _, _ := req(t, tenant.c, http.MethodGet, srv.URL+"/api/core-instances/core-sb-managed/reveal", "", nil); code != http.StatusForbidden {
		t.Fatalf("expected 403 for tenant reveal, got %d", code)
	}

	// Admin reveal returns unredacted content, Cache-Control: no-store, and audit entry.
	revealReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/core-instances/core-sb-managed/reveal", nil)
	revealResp, err := admin.Do(revealReq)
	if err != nil {
		t.Fatal(err)
	}
	defer revealResp.Body.Close()
	if revealResp.StatusCode != http.StatusOK || revealResp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("reveal status/header mismatch: status=%d cache=%q", revealResp.StatusCode, revealResp.Header.Get("Cache-Control"))
	}
	var revealed struct {
		NativeOverride *domain.NativeServerOverride `json:"nativeOverride"`
	}
	if err := json.NewDecoder(revealResp.Body).Decode(&revealed); err != nil {
		t.Fatal(err)
	}
	if revealed.NativeOverride == nil || revealed.NativeOverride.Redacted || revealed.NativeOverride.Content != nativeContent {
		t.Fatalf("reveal did not return stored content: %+v", revealed.NativeOverride)
	}
	auditRows, err := s.List("audit")
	if err != nil {
		t.Fatal(err)
	}
	foundAudit := false
	for _, row := range auditRows {
		if strings.Contains(string(row), "core-instance.native.reveal") && strings.Contains(string(row), "core-sb-managed") {
			foundAudit = true
			break
		}
	}
	if !foundAudit {
		t.Fatalf("reveal did not write audit entry")
	}

	// PUT with redacted: true and empty content must preserve stored content while updating ruleMode.
	updatePayload := corePayload
	updatePayload.NativeOverride = &domain.NativeServerOverride{
		SchemaVersion: "1",
		RuleMode:      "append",
		Redacted:      true,
		Content:       "",
	}
	code, _, raw = req(t, admin, http.MethodPut, srv.URL+"/api/core-instances/core-sb-managed", "", updatePayload)
	if code != http.StatusOK || strings.Contains(raw, "override-marker.example") {
		t.Fatalf("update with preserved redacted content failed or leaked: %d %s", code, raw)
	}
	code, revealedMap, raw := req(t, admin, http.MethodGet, srv.URL+"/api/core-instances/core-sb-managed/reveal", "", nil)
	if code != http.StatusOK {
		t.Fatalf("re-reveal failed: %d %s", code, raw)
	}
	revOV, _ := revealedMap["nativeOverride"].(map[string]any)
	if revOV["ruleMode"] != "append" || revOV["content"] != nativeContent {
		t.Fatalf("PUT did not preserve stored content alongside ruleMode update: %v", revOV)
	}

	// Invalid / protected nativeOverride on save must return 422 without echoing submitted secret values.
	badPayload := domain.CoreInstance{
		ID:        "core-sb-managed-bad",
		HostID:    "h-sb",
		AdapterID: render.ServerAdapterManagedSingBox,
		Version:   render.ManagedSingBoxVersion,
		NativeOverride: &domain.NativeServerOverride{
			SchemaVersion: "1",
			Content:       `{"inbounds":[{"type":"socks","tag":"forbidden-probe","users":[{"password":"never-echo-marker"}]}]}`,
		},
	}
	code, _, errRaw := req(t, admin, http.MethodPost, srv.URL+"/api/core-instances", "", badPayload)
	if code != http.StatusUnprocessableEntity || strings.Contains(errRaw, "never-echo-marker") {
		t.Fatalf("protected native key should return 422 without echoing values, got %d %s", code, errRaw)
	}
}

func TestManagedSingBoxPublishedRouteProtocolsAndTransportGuards(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	alice := inviteClient(t, s, srv, "alice")

	post := func(path string, v any) (int, map[string]any, string) {
		t.Helper()
		return req(t, admin, http.MethodPost, srv.URL+"/api/"+path, "", v)
	}
	if code, _, raw := post("hosts", map[string]any{"id": "host-sb", "name": "SB Node", "address": "127.0.0.1"}); code != http.StatusOK {
		t.Fatalf("host: %d %s", code, raw)
	}
	instance := domain.CoreInstance{
		ID:        "managed-sb",
		HostID:    "host-sb",
		AdapterID: render.ServerAdapterManagedSingBox,
		Version:   entrypolicy.TerminalManagedSingBoxRuntime,
	}
	if code, _, raw := post("core-instances", instance); code != http.StatusOK {
		t.Fatalf("instance: %d %s", code, raw)
	}
	listener := domain.ManagedEndpoint{
		ID:             "hy2-entry",
		InstanceID:     instance.ID,
		Name:           "Hysteria2 Entry",
		Authentication: "principals",
		Connection:     domain.Connection{Protocol: "hysteria2", Host: "127.0.0.1", Port: 9443, TLS: &domain.TLSOptions{Enabled: true, ServerName: "hy2.example"}},
	}
	if code, _, raw := post("managed-endpoints", listener); code != http.StatusOK {
		t.Fatalf("listener: %d %s", code, raw)
	}
	tlsOpt, _, _ := publishedSyntheticTLSWithCA(t)
	dep := httpapi.ServerDeployment{
		ID:   "dep-managed-sb",
		Name: "Managed SB",
		IR: domain.ServerDeploymentIR{
			SchemaVersion:    "1.0",
			TopologyRevision: "topo-sb-1",
			Programs: []domain.ServerProgram{{
				Instance:      instance,
				Listener:      listener,
				TLS:           tlsOpt,
				DefaultAction: domain.ActionRef{Kind: "reject"},
			}},
		},
	}
	if code, _, raw := post("server-deployments", dep); code != http.StatusOK {
		t.Fatalf("deployment: %d %s", code, raw)
	}
	if code, _, raw := post("published-routes", map[string]any{
		"id":           "pub-hy2",
		"name":         "Public Hysteria2",
		"deploymentId": dep.ID,
		"endpointIds":  []string{listener.ID},
		"publicHost":   "127.0.0.1",
		"publicPort":   9443,
	}); code != http.StatusOK {
		t.Fatalf("published-route: %d %s", code, raw)
	}
	plan := service.Plan{
		ID:            "sb-plan",
		Name:          "SB Service",
		QuotaBytes:    1 << 20,
		RouteIDs:      []string{"pub-hy2"},
		OnlineIPLimit: 2,
		Cycle:         service.CyclePolicy{Mode: "none", Timezone: "UTC+8"},
	}
	if code, _, raw := post("services", plan); code != http.StatusOK {
		t.Fatalf("service plan: %d %s", code, raw)
	}
	if code, _, raw := req(t, admin, http.MethodPut, srv.URL+"/api/users/"+alice.id+"/entitlement", "", service.Entitlement{ServiceID: plan.ID, Cycle: plan.Cycle}); code != http.StatusOK {
		t.Fatalf("entitle alice: %d %s", code, raw)
	}
	code, _, raw := post("published-routes/pub-hy2/principals", map[string]any{
		"accountId": alice.id, "entryId": "alice-hy2", "credentialVersion": "v1",
	})
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("provision managed sing-box hysteria2 principal failed: %d %s", code, raw)
	}

	// Unsupported protocol (naive) and unsafe transport (grpc) on managed-sing-box must fail deployment validation.
	for _, tc := range []struct {
		name     string
		endpoint domain.ManagedEndpoint
	}{
		{
			name: "naive-protocol",
			endpoint: domain.ManagedEndpoint{
				ID: "naive-entry", InstanceID: instance.ID, Name: "Naive Entry",
				Authentication: "principals",
				Connection:     domain.Connection{Protocol: "naive", Host: "127.0.0.1", Port: 9444, TLS: &domain.TLSOptions{Enabled: true, ServerName: "naive.example"}},
			},
		},
		{
			name: "grpc-transport",
			endpoint: domain.ManagedEndpoint{
				ID: "grpc-entry", InstanceID: instance.ID, Name: "GRPC Entry",
				Authentication: "principals",
				Connection: domain.Connection{
					Protocol:  "vless",
					Host:      "127.0.0.1",
					Port:      9445,
					TLS:       &domain.TLSOptions{Enabled: true, ServerName: "grpc.example"},
					Transport: &domain.TransportOptions{Type: "grpc", ServiceName: "svc"},
				},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, raw := post("managed-endpoints", tc.endpoint)
			if c == http.StatusBadRequest || c == http.StatusUnprocessableEntity {
				return
			}
			if c != http.StatusOK {
				t.Fatalf("unexpected endpoint status %s: %d %s", tc.name, c, raw)
			}
			bad := dep
			bad.ID = "dep-managed-sb-" + tc.name
			bad.IR.Programs = []domain.ServerProgram{{
				Instance:      instance,
				Listener:      tc.endpoint,
				TLS:           tlsOpt,
				DefaultAction: domain.ActionRef{Kind: "reject"},
			}}
			if dc, _, _ := post("server-deployments", bad); dc == http.StatusOK {
				opened := openServerDraft(t, admin, srv.URL+"/api/server-deployments/"+bad.ID)
				code, val, vraw := req(t, admin, http.MethodPost, srv.URL+"/api/server-deployments/"+bad.ID+"/validate", "", map[string]any{"revisionToken": opened["revisionToken"]})
				if code == http.StatusOK && val["valid"] == true {
					t.Fatalf("%s unexpectedly passed managed-sing-box validation: %s", tc.name, vraw)
				}
			}
		})
	}
}
