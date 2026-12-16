package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/agent"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
)

func TestAdminDeleteEndpointsAndDependencyChecks(t *testing.T) {
	st, srv := makeServer(t)
	admin := operatorClient()

	// 1. Single invite without email must return 400 (not 500).
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/invites", "", map[string]any{
		"name": "No Email User",
	}); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invite without email, got %d: %s", code, raw)
	}

	// 2. Service plan delete: blocked while referenced by a user group, succeeds once unreferenced.
	plan := service.Plan{
		ID:         "plan-del-test",
		Name:       "Deletable Plan",
		QuotaBytes: 10 << 30,
		Cycle:      service.CyclePolicy{Mode: "none", Timezone: "UTC+8"},
	}
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/services", "", plan); code != http.StatusOK {
		t.Fatalf("create service plan: %d %s", code, raw)
	}
	group := service.Group{
		ID:        "grp-del-test",
		Name:      "Ref Group",
		ServiceID: plan.ID,
		Priority:  1,
	}
	if err := st.Put("user-groups", group.ID, group); err != nil {
		t.Fatalf("create referencing group: %v", err)
	}
	if code, _, raw := req(t, admin, "DELETE", srv.URL+"/api/services/"+plan.ID, "", nil); code != http.StatusConflict {
		t.Fatalf("expected 409 deleting referenced service plan, got %d: %s", code, raw)
	}
	if code, _, raw := req(t, admin, "DELETE", srv.URL+"/api/user-groups/"+group.ID, "", nil); code != http.StatusOK {
		t.Fatalf("delete referencing group: %d %s", code, raw)
	}
	if code, _, raw := req(t, admin, "DELETE", srv.URL+"/api/services/"+plan.ID, "", nil); code != http.StatusOK {
		t.Fatalf("delete unreferenced service plan: %d %s", code, raw)
	}
	if code, _, _ := req(t, admin, "DELETE", srv.URL+"/api/services/"+plan.ID, "", nil); code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting already-deleted service plan, got %d", code)
	}

	// 3. Announcement delete.
	now := time.Now().UTC()
	ann := map[string]any{
		"id":        "ann-del-test",
		"title":     "Temp Notice",
		"body":      "Body text",
		"audience":  "all",
		"startsAt":  now.Add(-time.Minute).Format(time.RFC3339),
		"expiresAt": now.Add(time.Hour).Format(time.RFC3339),
		"enabled":   true,
	}
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/admin/announcements", "", ann); code != http.StatusOK {
		t.Fatalf("create announcement: %d %s", code, raw)
	}
	if code, _, raw := req(t, admin, "DELETE", srv.URL+"/api/admin/announcements/ann-del-test", "", nil); code != http.StatusOK {
		t.Fatalf("delete announcement: %d %s", code, raw)
	}
	if code, _, _ := req(t, admin, "DELETE", srv.URL+"/api/admin/announcements/ann-del-test", "", nil); code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting missing announcement, got %d", code)
	}

	// 4. Diagnostic target delete (needs a host nodeId).
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/hosts", "", domain.Host{
		ID:      "host-diag-test",
		Name:    "Diag Host",
		Address: "198.51.100.21",
	}); code != http.StatusOK {
		t.Fatalf("create diag host: %d %s", code, raw)
	}
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/admin/diagnostic-targets", "", map[string]any{
		"id":      "diag-del-test",
		"name":    "Cloudflare Trace",
		"nodeId":  "host-diag-test",
		"url":     "https://www.cloudflare.com/cdn-cgi/trace",
		"methods": []string{"connectivity"},
	}); code != http.StatusCreated {
		t.Fatalf("create diagnostic target: %d %s", code, raw)
	}
	if code, _, raw := req(t, admin, "DELETE", srv.URL+"/api/admin/diagnostic-targets/diag-del-test", "", nil); code != http.StatusOK {
		t.Fatalf("delete diagnostic target: %d %s", code, raw)
	}
	if code, _, _ := req(t, admin, "DELETE", srv.URL+"/api/admin/diagnostic-targets/diag-del-test", "", nil); code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting missing diagnostic target, got %d", code)
	}

	// 5. Infrastructure dependency chain: host -> core-instance -> managed-endpoint.
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/hosts", "", domain.Host{
		ID:      "host-del-test",
		Name:    "Temp Host",
		Address: "198.51.100.20",
	}); code != http.StatusOK {
		t.Fatalf("create host: %d %s", code, raw)
	}
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/core-instances", "", domain.CoreInstance{
		ID:        "core-del-test",
		Name:      "Temp Core",
		HostID:    "host-del-test",
		AdapterID: render.ServerAdapterManagedSingBox,
		Version:   render.ManagedSingBoxVersion,
	}); code != http.StatusOK {
		t.Fatalf("create core-instance: %d %s", code, raw)
	}
	ep := domain.ManagedEndpoint{
		ID:             "ep-del-test",
		Name:           "Temp Endpoint",
		InstanceID:     "core-del-test",
		Authentication: "principals",
		Connection: domain.Connection{
			Protocol: "socks",
			Host:     "198.51.100.20",
			Port:     8443,
		},
	}
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/managed-endpoints", "", ep); code != http.StatusOK {
		t.Fatalf("create managed-endpoint: %d %s", code, raw)
	}
	if code, _, _ := req(t, admin, "DELETE", srv.URL+"/api/hosts/host-del-test", "", nil); code != http.StatusConflict {
		t.Fatalf("expected 409 deleting host with core-instance, got %d", code)
	}
	if code, _, _ := req(t, admin, "DELETE", srv.URL+"/api/core-instances/core-del-test", "", nil); code != http.StatusConflict {
		t.Fatalf("expected 409 deleting core-instance with managed-endpoint, got %d", code)
	}
	if code, _, raw := req(t, admin, "DELETE", srv.URL+"/api/managed-endpoints/ep-del-test", "", nil); code != http.StatusOK {
		t.Fatalf("delete managed-endpoint: %d %s", code, raw)
	}
	if code, _, raw := req(t, admin, "DELETE", srv.URL+"/api/core-instances/core-del-test", "", nil); code != http.StatusOK {
		t.Fatalf("delete core-instance: %d %s", code, raw)
	}
	if code, _, raw := req(t, admin, "DELETE", srv.URL+"/api/hosts/host-del-test", "", nil); code != http.StatusOK {
		t.Fatalf("delete host: %d %s", code, raw)
	}

	// Verify services list no longer contains plan-del-test.
	code, _, raw := req(t, admin, "GET", srv.URL+"/api/services", "", nil)
	if code != http.StatusOK {
		t.Fatalf("list services: %d %s", code, raw)
	}
	var plans []service.Plan
	if err := json.Unmarshal([]byte(raw), &plans); err != nil {
		t.Fatalf("decode services: %v", err)
	}
	for _, p := range plans {
		if p.ID == plan.ID {
			t.Fatalf("deleted service plan %s still present in list", plan.ID)
		}
	}
}

func TestTransportErrorFormattingPreservesContractAndIncludesDetail(t *testing.T) {
	plain := &agent.TransportError{Status: 409, Code: "request_rejected"}
	if got := plain.Error(); got != "agent transport: request_rejected (HTTP 409)" {
		t.Fatalf("unexpected plain error: %q", got)
	}
	detailed := &agent.TransportError{
		Status: 409,
		Code:   "request_rejected",
		Method: "POST",
		Path:   "/api/agent/instances/core-us-1/meter-batches",
		Detail: "verified meter binding required before accounting",
	}
	got := detailed.Error()
	for _, want := range []string{"request_rejected", "HTTP 409", "POST /api/agent/instances/core-us-1/meter-batches", "verified meter binding required"} {
		if !strings.Contains(got, want) {
			t.Fatalf("detailed error %q missing %q", got, want)
		}
	}
}
