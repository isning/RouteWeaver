package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

func TestPreWriteStoreRejectionsReturnDefinite4xxWhileStorageFailuresReturn500(t *testing.T) {
	st, srv := makeServer(t)
	user := inviteClient(t, st, srv, "rate-contract-owner")
	admin := operatorClient()
	now := time.Now().UTC().Truncate(time.Second)

	instance := domain.CoreInstance{
		ID:        "core-rate-contract",
		HostID:    "host-rate-contract",
		AdapterID: render.ServerAdapterManagedXray,
		Version:   render.ManagedXrayVersion,
	}
	entryEndpoint := domain.ManagedEndpoint{
		ID:             "ep-rate-contract",
		InstanceID:     instance.ID,
		Name:           "Rate Contract Entry",
		Authentication: "principals",
		Connection: domain.Connection{
			Host:     "127.0.0.1",
			Port:     1080,
			Protocol: "vless",
		},
	}
	deployment := httpapi.ServerDeployment{
		ID:   "dep-rate-contract",
		Name: "Rate Contract Deployment",
		IR: domain.ServerDeploymentIR{
			ID:               "dep-rate-contract",
			SchemaVersion:    "1.0",
			TopologyRevision: "rev-1",
			Programs: []domain.ServerProgram{{
				Instance:      instance,
				Listener:      entryEndpoint,
				DefaultAction: domain.ActionRef{Kind: "direct"},
			}},
		},
	}
	pubRoute := domain.PublishedRoute{
		ID:           "pub-rate-contract",
		Name:         "Rate Contract Route",
		DeploymentID: deployment.ID,
		EndpointIDs:  []string{entryEndpoint.ID},
		Path:         domain.RoutePath{ID: "pub-rate-contract", Entry: entryEndpoint.ID, Exit: entryEndpoint.ID},
		PublicHost:   "127.0.0.1",
		PublicPort:   1080,
	}
	plan := service.Plan{
		ID:            "plan-rate-contract",
		Name:          "Rate Contract Plan",
		QuotaBytes:    10 << 30,
		RouteIDs:      []string{pubRoute.ID},
		OnlineIPLimit: 2,
		EntryRateBPS:  4096,
		Cycle:         service.CyclePolicy{Mode: "none", Timezone: "UTC+8"},
	}
	for _, record := range []struct {
		kind, id string
		value    any
	}{
		{"hosts", instance.HostID, domain.Host{ID: instance.HostID, Name: "Rate Contract Host", Address: "127.0.0.1"}},
		{"core-instances", instance.ID, instance},
		{"managed-endpoints", entryEndpoint.ID, entryEndpoint},
		{"server-deployments", deployment.ID, deployment},
		{"routes", pubRoute.ID, domain.Route{ID: pubRoute.ID, Name: pubRoute.Name}},
		{"published-routes", pubRoute.ID, pubRoute},
		{"services", plan.ID, plan},
		{"entitlements", user.id, service.Entitlement{UserID: user.id, ServiceID: plan.ID, Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}}},
	} {
		if err := st.Put(record.kind, record.id, record.value); err != nil {
			t.Fatal(err)
		}
	}

	code, issued, raw := req(t, admin, http.MethodPost, srv.URL+"/api/published-routes/"+pubRoute.ID+"/principals", "", map[string]any{
		"accountId":         user.id,
		"entryId":           "grant-rate-contract",
		"credentialVersion": "v1",
	})
	if code != http.StatusCreated {
		t.Fatalf("issue managed principal: %d %s", code, raw)
	}
	subjectID := issued["subjectId"].(string)

	code, enrolled, raw := req(t, admin, http.MethodPost, srv.URL+"/api/agent/enrollments", "", map[string]any{
		"nodeId":     instance.HostID,
		"instanceId": instance.ID,
		"expiresAt":  now.Add(2 * time.Hour),
	})
	if code != http.StatusCreated {
		t.Fatalf("enroll core: %d %s", code, raw)
	}
	var scope controlprotocol.Scope
	scopeRaw, _ := json.Marshal(enrolled["scope"])
	if err := json.Unmarshal(scopeRaw, &scope); err != nil {
		t.Fatal(err)
	}
	agentClient := &http.Client{Transport: scopedAgentHTTP{scope: scope, token: enrolled["token"].(string)}}

	opened := openServerDraft(t, admin, srv.URL+"/api/server-deployments/"+deployment.ID)
	checked := requireServerValidation(t, admin, srv.URL+"/api/server-deployments/"+deployment.ID, opened["revisionToken"].(string))
	if code, out, raw := req(t, admin, http.MethodPost, srv.URL+"/api/server-deployments/"+deployment.ID+"/publish", "", map[string]any{
		"operationId":         "publish-rate-contract",
		"leaseSeconds":        300,
		"accessAllowed":       true,
		"quotaCertain":        true,
		"expectedFingerprint": checked["fingerprint"],
	}); code != http.StatusOK || out["status"] != "publication-accepted" {
		t.Fatalf("publish deployment: %d %s", code, raw)
	}

	var desired controlprotocol.Desired
	if err := st.Get("agent-desired", instance.ID, &desired); err != nil {
		t.Fatal(err)
	}
	identity := desired.Identity()
	if err := st.Put("agent-observations", instance.ID, controlprotocol.State{
		HighestAccepted: desired.Generation,
		Desired:         &identity,
		Phase:           controlprotocol.ObservedConformant,
		NativeChecked:   true,
		Observed:        &controlprotocol.Observation{Identity: identity, Known: true, Quiescent: true, ObservedAt: time.Now().UTC()},
	}); err != nil {
		t.Fatal(err)
	}

	code, leaseOut, raw := req(t, agentClient, http.MethodPost, srv.URL+"/api/agent/instances/"+instance.ID+"/admission-leases", "", store.AdmissionRequest{
		EntryID:           entryEndpoint.ID,
		SubjectID:         subjectID,
		CredentialVersion: "v1",
		ClientIP:          "192.0.2.10",
		PresenceID:        "flow-rate-contract",
	})
	if code != http.StatusOK || leaseOut["allowed"] != true || leaseOut["byteBudget"] == nil {
		t.Fatalf("expected active byte-budgeted admission lease: %d %s", code, raw)
	}
	leaseExpiresAt, err := time.Parse(time.RFC3339Nano, leaseOut["expiresAt"].(string))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Invalid rate revision -> 400 (never 500).
	code, out, raw := req(t, admin, http.MethodPost, srv.URL+"/api/rates", "", map[string]any{
		"id":          "rate-invalid",
		"routeId":     pubRoute.ID,
		"micros":      -1,
		"effectiveAt": now.Add(2 * time.Minute).Format(time.RFC3339),
	})
	if code != http.StatusBadRequest || out["detail"] != "invalid rate revision" {
		t.Fatalf("expected 400 invalid rate revision, got %d %s", code, raw)
	}

	// 2. Rate effectiveAt overlapping an active 30s byte budget -> 400 with exact precondition message (never 500), and zero persisted rates.
	code, out, raw = req(t, admin, http.MethodPost, srv.URL+"/api/rates", "", map[string]any{
		"id":          "rate-overlap",
		"routeId":     pubRoute.ID,
		"micros":      1_500_000,
		"effectiveAt": now.Format(time.RFC3339),
	})
	if code != http.StatusBadRequest || !strings.Contains(
		stringOrEmpty(out["detail"]),
		"rate boundary overlaps an issued byte budget",
	) {
		t.Fatalf("expected 400 overlapping byte budget rejection, got %d %s", code, raw)
	}
	if rates, rErr := st.Rates(); rErr != nil || len(rates) != 0 {
		t.Fatalf("rejected overlapping rate must not persist: rates=%+v err=%v", rates, rErr)
	}

	// 3. Rate scheduled after the active 30s byte budget (>= +1m) -> 201 Created.
	futureBoundary := leaseExpiresAt.Add(30 * time.Second).Truncate(time.Minute).Add(time.Minute)
	code, _, raw = req(t, admin, http.MethodPost, srv.URL+"/api/rates", "", map[string]any{
		"id":          "rate-valid-future",
		"routeId":     pubRoute.ID,
		"micros":      1_500_000,
		"effectiveAt": futureBoundary.Format(time.RFC3339),
	})
	if code != http.StatusCreated {
		t.Fatalf("expected 201 for future rate boundary after active lease expiry, got %d %s", code, raw)
	}

	// 4. Duplicate boundary & immutable ID replay -> 400 (never 500).
	code, out, raw = req(t, admin, http.MethodPost, srv.URL+"/api/rates", "", map[string]any{
		"id":          "rate-dup-boundary",
		"routeId":     pubRoute.ID,
		"micros":      2_000_000,
		"effectiveAt": futureBoundary.Format(time.RFC3339),
	})
	if code != http.StatusBadRequest || out["detail"] != "duplicate effective boundary" {
		t.Fatalf("expected 400 duplicate effective boundary, got %d %s", code, raw)
	}
	code, out, raw = req(t, admin, http.MethodPost, srv.URL+"/api/rates", "", map[string]any{
		"id":          "rate-valid-future",
		"routeId":     pubRoute.ID,
		"micros":      2_000_000,
		"effectiveAt": futureBoundary.Add(time.Minute).Format(time.RFC3339),
	})
	if code != http.StatusBadRequest || out["detail"] != "rate revisions are immutable" {
		t.Fatalf("expected 400 immutable rate revision, got %d %s", code, raw)
	}

	// 5. Manual usage reset & policy quota reduction overlapping active byte budget -> 400 (never 500).
	code, out, raw = req(t, admin, http.MethodPost, srv.URL+"/api/users/"+user.id+"/reset", "", map[string]any{
		"reason": "",
	})
	if code != http.StatusBadRequest || out["detail"] != "reset reason and time required" {
		t.Fatalf("expected 400 empty reset reason, got %d %s", code, raw)
	}
	code, out, raw = req(t, admin, http.MethodPost, srv.URL+"/api/users/"+user.id+"/reset", "", map[string]any{
		"reason": "operator cycle reset attempt while active",
	})
	if code != http.StatusBadRequest || !strings.Contains(stringOrEmpty(out["detail"]), "settle active or unresolved byte budgets") {
		t.Fatalf("expected 400 unresolved byte budget reset rejection, got %d %s", code, raw)
	}

	reducedPlan := plan
	reducedPlan.QuotaBytes = 1 << 30
	code, out, raw = req(t, admin, http.MethodPut, srv.URL+"/api/services/"+plan.ID, "", reducedPlan)
	if code != http.StatusBadRequest || !strings.Contains(stringOrEmpty(out["detail"]), "quota reduction overlaps issued byte budgets") {
		t.Fatalf("expected 400 quota reduction overlap rejection, got %d %s", code, raw)
	}

	// 6. Batch validation rejections -> 400 (never 500).
	code, out, raw = req(t, admin, http.MethodPost, srv.URL+"/api/users/batch-quota", "", map[string]any{
		"userIds":    []string{user.id},
		"quotaBytes": 5 << 30,
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 single-user batch rejection, got %d %s", code, raw)
	}

	// 7. Genuine underlying database failure (closed store) -> 500 with sanitized detail.
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	code, out, raw = req(t, admin, http.MethodPost, srv.URL+"/api/rates", "", map[string]any{
		"id":          "rate-after-close",
		"routeId":     pubRoute.ID,
		"micros":      1_250_000,
		"effectiveAt": futureBoundary.Add(5 * time.Minute).Format(time.RFC3339),
	})
	if code != http.StatusInternalServerError || out["detail"] != "internal server error" {
		t.Fatalf("expected sanitized 500 on closed store, got %d %s", code, raw)
	}
}

func stringOrEmpty(v any) string {
	s, _ := v.(string)
	return s
}
