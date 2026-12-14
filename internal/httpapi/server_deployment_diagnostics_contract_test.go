package httpapi_test

import (
	"path/filepath"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
	"strings"
	"testing"
)

func TestServerDeploymentDiagnosticsStayConsistentAcrossPrincipalLifecycle(t *testing.T) {
	s, srv := makeServerAt(t, filepath.Join(t.TempDir(), "db"))
	user := inviteClient(t, s, srv, "diag-lifecycle-owner")
	admin := operatorClient()

	host := domain.Host{ID: "diag-host", Name: "Diagnostics host", Address: "127.0.0.1"}
	instance := domain.CoreInstance{
		ID:        "diag-core",
		HostID:    host.ID,
		Name:      "Diagnostics core",
		AdapterID: render.ServerAdapterManagedXray,
		Version:   render.ManagedXrayVersion,
	}
	entry := domain.ManagedEndpoint{
		ID:             "diag-entry",
		InstanceID:     instance.ID,
		Name:           "Diagnostics entry",
		Authentication: "principals",
		Connection:     domain.Connection{Host: "127.0.0.1", Port: 21080, Protocol: "vless"},
	}
	deployment := httpapi.ServerDeployment{
		ID:   "diag-deployment",
		Name: "Diagnostics deployment",
		IR: domain.ServerDeploymentIR{
			ID:               "diag-deployment",
			SchemaVersion:    "1.0",
			TopologyRevision: "rev-1",
			Programs: []domain.ServerProgram{
				{Instance: instance, Listener: entry, DefaultAction: domain.ActionRef{Kind: "direct"}},
			},
		},
	}

	for _, step := range []struct {
		path string
		body any
	}{
		{"/api/hosts", host},
		{"/api/core-instances", instance},
		{"/api/managed-endpoints", entry},
		{"/api/server-deployments", deployment},
		{"/api/published-routes", map[string]any{
			"id":           "diag-route",
			"name":         "Diagnostics route",
			"deploymentId": deployment.ID,
			"endpointIds":  []string{entry.ID},
			"publicHost":   "127.0.0.1",
			"publicPort":   21080,
		}},
		{"/api/services", service.Plan{
			ID:       "diag-plan",
			Name:     "Diagnostics plan",
			RouteIDs: []string{"diag-route"},
			Cycle:    service.CyclePolicy{Mode: "none", Timezone: "UTC+8"},
		}},
	} {
		if code, _, raw := req(t, admin, "POST", srv.URL+step.path, "", step.body); code != 200 {
			t.Fatalf("POST %s = %d: %s", step.path, code, raw)
		}
	}
	if code, _, raw := req(t, admin, "PUT", srv.URL+"/api/users/"+user.id+"/entitlement", "", map[string]any{
		"serviceId": "diag-plan",
		"cycle":     map[string]any{"mode": "none", "timezone": "UTC+8"},
	}); code != 200 {
		t.Fatalf("PUT entitlement = %d: %s", code, raw)
	}

	readDeployment := func() httpapi.ServerDeployment {
		t.Helper()
		var got httpapi.ServerDeployment
		if err := s.Get("server-deployments", deployment.ID, &got); err != nil {
			t.Fatalf("get deployment: %v", err)
		}
		return got
	}

	initial := readDeployment()
	if len(initial.Diagnostics) != 1 || !strings.HasPrefix(initial.Diagnostics[0], "MANAGED_PRINCIPALS_REQUIRED:") {
		t.Fatalf("expected MANAGED_PRINCIPALS_REQUIRED before principal issuance, got %v", initial.Diagnostics)
	}

	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/published-routes/diag-route/principals", "", map[string]any{
		"accountId":         user.id,
		"entryId":           "diag-grant",
		"credentialVersion": "v1",
	}); code != 201 {
		t.Fatalf("issue principal = %d: %s", code, raw)
	}

	afterIssue := readDeployment()
	if len(afterIssue.Diagnostics) != 0 {
		t.Fatalf("expected deployment diagnostics cleared after principal issuance, got %v", afterIssue.Diagnostics)
	}

	// Seed a derived per-subscription sub-grant and verify single-entry DELETE cascades revocation.
	grantKind := store.TenantKind(user.id, "platform-entries")
	var baseGrant httpapi.PublicEntryGrant
	if err := s.Get(grantKind, "diag-grant", &baseGrant); err != nil {
		t.Fatalf("load base grant: %v", err)
	}
	childGrant := baseGrant
	childGrant.ID = "diag-grant-child"
	childGrant.ParentGrantID = "diag-grant"
	childGrant.OutputID = "out-1"
	if err := s.Put(grantKind, childGrant.ID, childGrant); err != nil {
		t.Fatalf("seed child grant: %v", err)
	}

	code, revokeOut, raw := req(t, admin, "DELETE", srv.URL+"/api/users/"+user.id+"/entries/diag-grant", "", nil)
	if code != 200 || revokeOut["deploymentRequired"] != nil {
		t.Fatalf("revoke managed principal = %d (%v): %s", code, revokeOut, raw)
	}
	var updatedChild httpapi.PublicEntryGrant
	if err := s.Get(grantKind, childGrant.ID, &updatedChild); err != nil || !updatedChild.Revoked {
		t.Fatalf("expected single-entry revocation to cascade to derived subscription sub-grant, got %+v (err=%v)", updatedChild, err)
	}

	// Verify static principal revocation strips the principal from ServerDeployment.IR and recomputes Diagnostics.
	staticGrant := baseGrant
	staticGrant.ID = "diag-static-grant"
	staticGrant.StaticPrincipal = true
	staticGrant.Revoked = false
	if err := s.Put(grantKind, staticGrant.ID, staticGrant); err != nil {
		t.Fatalf("seed static grant: %v", err)
	}
	code, staticRevokeOut, raw := req(t, admin, "DELETE", srv.URL+"/api/users/"+user.id+"/entries/diag-static-grant", "", nil)
	if code != 200 || staticRevokeOut["deploymentRequired"] != true {
		t.Fatalf("revoke static principal = %d (%v): %s", code, staticRevokeOut, raw)
	}
	afterStaticRevoke := readDeployment()
	if len(afterStaticRevoke.IR.Programs[0].Principals) != 0 {
		t.Fatalf("expected static principal stripped from deployment IR, got %+v", afterStaticRevoke.IR.Programs[0].Principals)
	}
	if len(afterStaticRevoke.Diagnostics) != 1 || !strings.HasPrefix(afterStaticRevoke.Diagnostics[0], "MANAGED_PRINCIPALS_REQUIRED:") {
		t.Fatalf("expected MANAGED_PRINCIPALS_REQUIRED restored after sole static principal stripped, got %v", afterStaticRevoke.Diagnostics)
	}
}
