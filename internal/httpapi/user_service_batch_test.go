package httpapi_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

func TestBatchUserServiceAssignment(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	tenant := inviteClient(t, s, srv, "batch-service-tenant")
	if err := s.PutServicePlan(service.Plan{ID: "batch-plan", Name: "Batch plan", QuotaBytes: 1000, Cycle: service.CyclePolicy{Mode: "fixed-days", Days: 14, Timezone: "UTC+8"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutServicePlan(service.Plan{ID: "old-plan", Name: "Old plan", Cycle: service.CyclePolicy{Mode: "none"}}); err != nil {
		t.Fatal(err)
	}
	starts := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	anchor0 := starts.Add(48 * time.Hour)
	anchor1 := starts.Add(72 * time.Hour)
	expires := starts.Add(30 * 24 * time.Hour)
	override := int64(77)
	original := []service.Entitlement{
		{UserID: "batch-service-alpha", ServiceID: "old-plan", StartsAt: starts, ExpiresAt: &expires, Cycle: service.CyclePolicy{Mode: "fixed-days", Days: 30, Anchor: anchor0, Timezone: "UTC+8"}, QuotaOverride: &override, Paused: true},
		{UserID: "batch-service-beta", ServiceID: "old-plan", StartsAt: starts.Add(time.Hour), Cycle: service.CyclePolicy{Mode: "fixed-days", Days: 14, Anchor: anchor1, Timezone: "UTC+8"}},
	}
	for _, entitlement := range original {
		if err := s.PutUser(domain.User{ID: entitlement.UserID, Name: entitlement.UserID, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		if err := putTestEntitlement(s, entitlement); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutUser(domain.User{ID: "batch-service-unassigned", Name: "Batch service unassigned", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutUser(domain.User{ID: "batch-service-history", Name: "Batch service with history", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("ledger", "batch-service-history-meter", store.MeterRecord{MeterBatch: store.MeterBatch{
		UserID: "batch-service-history", RouteID: "fixture-route", MeterID: "fixture-meter", Epoch: "fixture-epoch", Sequence: 1,
		ObservedAt: starts,
	}}); err != nil {
		t.Fatal(err)
	}
	path := srv.URL + "/api/users/batch-service"
	payload := map[string]any{"userIds": []string{original[0].UserID, original[1].UserID, "batch-service-unassigned", "batch-service-history"}, "serviceId": "batch-plan"}
	if status, _, _ := req(t, tenant.c, http.MethodPost, path, tenant.csrf, payload); status != http.StatusForbidden {
		t.Fatalf("tenant batch plan change returned %d", status)
	}
	if status, _, _ := req(t, admin, http.MethodPost, path, "", map[string]any{
		"userIds": []string{original[0].UserID, original[1].UserID}, "serviceId": "missing-plan",
	}); status != http.StatusNotFound {
		t.Fatalf("unknown service plan returned %d", status)
	}
	if status, _, raw := req(t, admin, http.MethodPost, path, "", map[string]any{
		"userIds": []string{original[0].UserID, "missing-user"}, "serviceId": "batch-plan",
	}); status != http.StatusNotFound {
		t.Fatalf("missing user returned %d: %s", status, raw)
	}
	for _, want := range original {
		var got service.Entitlement
		if err := s.Get("entitlements", want.UserID, &got); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("rejected batch changed entitlement: got %+v, want %+v (err %v)", got, want, err)
		}
	}
	beforeAssignment := time.Now().UTC()
	if status, result, raw := req(t, admin, http.MethodPost, path, "", payload); status != http.StatusOK || result["users"] != float64(4) {
		t.Fatalf("valid batch failed: %d %s", status, raw)
	}
	assignmentObserved := time.Now().UTC()
	for _, want := range original {
		want.ServiceID = "batch-plan"
		var got service.Entitlement
		if err := s.Get("entitlements", want.UserID, &got); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("batch did not preserve authorization fields: got %+v, want %+v (err %v)", got, want, err)
		}
	}
	var created service.Entitlement
	if err := s.Get("entitlements", "batch-service-unassigned", &created); err != nil {
		t.Fatalf("batch assignment did not create an entitlement: %v", err)
	}
	if created.ServiceID != "batch-plan" || created.StartsAt.Before(beforeAssignment) || created.StartsAt.After(assignmentObserved) ||
		created.Cycle.Mode != "fixed-days" || created.Cycle.Days != 14 || !created.Cycle.Anchor.Equal(created.StartsAt) || created.Cycle.Timezone != "UTC+8" {
		t.Fatalf("new authorization did not start with the assigned plan cycle: %+v", created)
	}
	var historical service.Entitlement
	if err := s.Get("entitlements", "batch-service-history", &historical); err != nil {
		t.Fatalf("batch assignment did not create an entitlement for the historical user: %v", err)
	}
	if historical.ServiceID != "batch-plan" || historical.StartsAt.Before(beforeAssignment) || historical.StartsAt.After(assignmentObserved) ||
		historical.Cycle.Mode != "none" || !historical.Cycle.Anchor.IsZero() {
		t.Fatalf("historical usage was assigned a fresh quota cycle: %+v", historical)
	}

	rows, err := s.List("audit")
	if err != nil {
		t.Fatal(err)
	}
	changed := 0
	for _, row := range rows {
		var event store.AuditEvent
		if err := json.Unmarshal(row, &event); err != nil {
			t.Fatal(err)
		}
		if event.Action == "entitlement.service.changed" {
			changed++
		}
	}
	if changed != len(original)+2 {
		t.Fatalf("want %d plan assignment audit events, got %d", len(original)+2, changed)
	}
}

func TestBatchUserLimitOverrides(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	tenant := inviteClient(t, s, srv, "batch-limit-tenant")
	ids := []string{"limit-alpha", "limit-beta"}
	start := time.Now().UTC().Add(-time.Hour)
	if err := s.PutServicePlan(service.Plan{ID: "limit-plan", Name: "Limit plan", OnlineIPLimit: 10, ConnectionLimit: 20, EntryRateBPS: 2_000_000, Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}}); err != nil {
		t.Fatal(err)
	}
	for i, id := range ids {
		if err := s.PutUser(domain.User{ID: id, Name: id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		prior := 9 + i
		if err := putTestEntitlement(s, service.Entitlement{UserID: id, ServiceID: "limit-plan", StartsAt: start, Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}, OnlineIPLimitOverride: &prior}); err != nil {
			t.Fatal(err)
		}
	}
	path := srv.URL + "/api/users/batch-limit-override"
	if status, _, _ := req(t, tenant.c, http.MethodPost, path, tenant.csrf, map[string]any{"userIds": ids, "field": "connectionLimit", "value": 3}); status != http.StatusForbidden {
		t.Fatalf("tenant limit update returned %d", status)
	}
	if status, _, raw := req(t, admin, http.MethodPost, path, "", map[string]any{"userIds": []string{ids[0], "missing-user"}, "field": "connectionLimit", "value": 3}); status != http.StatusNotFound {
		t.Fatalf("missing-user batch returned %d: %s", status, raw)
	}
	for i, id := range ids {
		var got service.Entitlement
		if err := s.Get("entitlements", id, &got); err != nil || got.ConnectionLimitOverride != nil || got.OnlineIPLimitOverride == nil || *got.OnlineIPLimitOverride != 9+i {
			t.Fatalf("rejected batch changed %s: %+v (%v)", id, got, err)
		}
	}
	for _, field := range []string{"onlineIpLimit", "connectionLimit", "entryRateBps"} {
		if status, _, raw := req(t, admin, http.MethodPost, path, "", map[string]any{"userIds": ids, "field": field, "value": 0}); status != http.StatusOK {
			t.Fatalf("set explicit unlimited override for %s: %d %s", field, status, raw)
		}
	}
	for _, id := range ids {
		if status, result, raw := req(t, admin, http.MethodGet, srv.URL+"/api/users/"+id+"/effective-policy", "", nil); status != http.StatusOK || result["onlineIpLimit"] != float64(0) || result["connectionLimit"] != float64(0) || result["entryRateBps"] != float64(0) {
			t.Fatalf("explicit unlimited overrides not effective for %s: %d %#v %s", id, status, result, raw)
		}
	}
	if status, _, raw := req(t, admin, http.MethodPost, path, "", map[string]any{"userIds": ids, "field": "onlineIpLimit"}); status != http.StatusOK {
		t.Fatalf("inherit plan limits: %d %s", status, raw)
	}
	if status, _, raw := req(t, admin, http.MethodPost, path, "", map[string]any{"userIds": ids, "field": "entryRateBps", "value": 1_562_500}); status != http.StatusOK {
		t.Fatalf("set exact entry rate: %d %s", status, raw)
	}
	for _, id := range ids {
		var got service.Entitlement
		if err := s.Get("entitlements", id, &got); err != nil || got.OnlineIPLimitOverride != nil || got.ConnectionLimitOverride == nil || *got.ConnectionLimitOverride != 0 || got.Cycle.Mode != "none" {
			t.Fatalf("unexpected final authorization for %s: %+v (%v)", id, got, err)
		}
		if status, result, raw := req(t, admin, http.MethodGet, srv.URL+"/api/users/"+id+"/effective-policy", "", nil); status != http.StatusOK || result["onlineIpLimit"] != float64(10) || result["connectionLimit"] != float64(0) || result["entryRateBps"] != float64(1_562_500) {
			t.Fatalf("inheritance does not follow current plan for %s: %d %#v %s", id, status, result, raw)
		}
	}
	if status, _, raw := req(t, admin, http.MethodPost, path, "", map[string]any{"userIds": ids, "field": "entryRateBps"}); status != http.StatusOK {
		t.Fatalf("inherit plan entry rate: %d %s", status, raw)
	}
	for _, id := range ids {
		if status, result, raw := req(t, admin, http.MethodGet, srv.URL+"/api/users/"+id+"/effective-policy", "", nil); status != http.StatusOK || result["entryRateBps"] != float64(2_000_000) {
			t.Fatalf("entry rate inheritance does not follow current plan for %s: %d %#v %s", id, status, result, raw)
		}
	}
}
