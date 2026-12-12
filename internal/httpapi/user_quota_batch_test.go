package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

func TestBatchUserBaseQuota(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	tenant := inviteClient(t, s, srv, "batch-quota-tenant")
	first := domain.User{ID: "batch-alpha", Name: "Alpha", QuotaBytes: 100, UsedBytes: 20, Enabled: true}
	second := domain.User{ID: "batch-beta", Name: "Beta", QuotaBytes: 500, UsedBytes: 50}
	for _, user := range []domain.User{first, second} {
		if err := s.Put("users", user.ID, user); err != nil {
			t.Fatal(err)
		}
	}
	path := srv.URL + "/api/users/batch-quota"
	payload := map[string]any{"userIds": []string{first.ID, second.ID}, "quotaBytes": 0}
	if status, _, _ := req(t, tenant.c, "POST", path, tenant.csrf, payload); status != http.StatusForbidden {
		t.Fatalf("tenant batch change returned %d", status)
	}
	check := func(want domain.User) {
		t.Helper()
		var stored domain.User
		if err := s.Get("users", want.ID, &stored); err != nil ||
			stored.ID != want.ID || stored.Name != want.Name || stored.QuotaBytes != want.QuotaBytes ||
			stored.UsedBytes != want.UsedBytes || stored.Enabled != want.Enabled {
			t.Fatalf("stored user differs from expected: %+v (%v)", stored, err)
		}
	}
	auditCount := func() int {
		t.Helper()
		rows, err := s.List("audit")
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, row := range rows {
			var event store.AuditEvent
			if err := json.Unmarshal(row, &event); err != nil {
				t.Fatal(err)
			}
			if event.Action == "user.base-quota.changed" && (event.TargetID == first.ID || event.TargetID == second.ID) {
				count++
			}
		}
		return count
	}
	if status, _, _ := req(t, admin, "POST", path, "", map[string]any{
		"userIds": []string{first.ID, "missing-user"}, "quotaBytes": 10,
	}); status != http.StatusNotFound {
		t.Fatalf("unknown user batch returned %d", status)
	}
	check(first)
	check(second)
	if count := auditCount(); count != 0 {
		t.Fatalf("rejected batch left %d audit events", count)
	}
	for range 2 {
		if status, result, raw := req(t, admin, "POST", path, "", payload); status != http.StatusOK || result["users"] != float64(2) {
			t.Fatalf("valid batch failed: %d %s", status, raw)
		}
	}
	first.QuotaBytes, second.QuotaBytes = 0, 0
	check(first)
	check(second)
	if count := auditCount(); count != 2 {
		t.Fatalf("want two audit events across identical retries, got %d", count)
	}
}

func TestBatchUserEnabledStatus(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	tenant := inviteClient(t, s, srv, "batch-status-tenant")
	ids := []string{"status-alpha", "status-beta"}
	for _, id := range ids {
		if err := s.PutUser(domain.User{ID: id, Name: id, Enabled: true, QuotaBytes: 400}); err != nil {
			t.Fatal(err)
		}
	}
	path := srv.URL + "/api/users/batch-enabled"
	payload := map[string]any{"userIds": ids, "enabled": false}
	if status, _, _ := req(t, tenant.c, "POST", path, tenant.csrf, payload); status != http.StatusForbidden {
		t.Fatalf("tenant status change returned %d", status)
	}
	check := func(enabled bool) {
		t.Helper()
		for _, id := range ids {
			var user domain.User
			if err := s.Get("users", id, &user); err != nil || user.Enabled != enabled || user.QuotaBytes != 400 {
				t.Fatalf("unexpected account state after batch: %+v (%v)", user, err)
			}
		}
	}
	if status, _, _ := req(t, admin, "POST", path, "", map[string]any{"userIds": ids}); status != http.StatusBadRequest {
		t.Fatalf("missing enabled status returned %d", status)
	}
	if status, _, _ := req(t, admin, "POST", path, "", map[string]any{"userIds": []string{ids[0], "missing-user"}, "enabled": false}); status != http.StatusNotFound {
		t.Fatalf("unknown batch user returned %d", status)
	}
	check(true)
	for _, enabled := range []bool{false, false, true} {
		payload["enabled"] = enabled
		if status, _, raw := req(t, admin, "POST", path, "", payload); status != http.StatusOK {
			t.Fatalf("update status failed: %d %s", status, raw)
		}
		check(enabled)
	}
	rows, err := s.List("audit")
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, row := range rows {
		var event store.AuditEvent
		if err := json.Unmarshal(row, &event); err != nil {
			t.Fatal(err)
		}
		if event.TargetID == ids[0] || event.TargetID == ids[1] {
			counts[event.Action]++
		}
	}
	if counts["user.disabled"] != 2 || counts["user.enabled"] != 2 {
		t.Fatalf("unexpected audit counts: %+v", counts)
	}
}

func TestBatchUserUsageResetCanRetryWithoutErasingNewUsage(t *testing.T) {
	s, srv := makeServer(t)
	first := inviteClient(t, s, srv, "reset-alpha")
	second := inviteClient(t, s, srv, "reset-beta")
	ids := []string{first.id, second.id}
	for _, id := range ids {
		if err := s.RecordMeter(store.MeterBatch{UserID: id, RouteID: "fixture", MeterID: "batch-reset", Epoch: "fixture", Sequence: 1, RawBytes: 120, ObservedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	overview := srv.URL + "/api/me/overview"
	check := func(want float64) {
		t.Helper()
		for _, c := range []*http.Client{first.c, second.c} {
			status, out, raw := req(t, c, "GET", overview, "", nil)
			usage, ok := out["usage"].(map[string]any)
			if status != http.StatusOK || !ok || usage["rawBytes"] != want {
				t.Fatalf("unexpected current usage: %d %s", status, raw)
			}
		}
	}
	check(120)
	path := srv.URL + "/api/users/batch-reset"
	payload := map[string]any{"userIds": ids, "operationId": "fixture-reset", "reason": "correction"}
	if status, _, _ := req(t, first.c, "POST", path, first.csrf, payload); status != http.StatusForbidden {
		t.Fatalf("tenant reset returned %d", status)
	}
	admin := operatorClient()
	if status, _, raw := req(t, admin, "POST", path, "", payload); status != http.StatusOK {
		t.Fatalf("batch reset failed: %d %s", status, raw)
	}
	check(0)
	for _, id := range ids {
		if err := s.RecordMeter(store.MeterBatch{UserID: id, RouteID: "fixture", MeterID: "batch-reset", Epoch: "fixture", Sequence: 2, RawBytes: 30, ObservedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	payload["userIds"] = []string{second.id, first.id}
	if status, _, raw := req(t, admin, "POST", path, "", payload); status != http.StatusOK {
		t.Fatalf("batch retry failed: %d %s", status, raw)
	}
	payload["reason"] = "different correction"
	if status, _, _ := req(t, admin, "POST", path, "", payload); status != http.StatusConflict {
		t.Fatalf("changed reset reused an operation ID: %d", status)
	}
	check(30)
	for _, id := range ids {
		history, err := s.Usage(id, time.Time{}, time.Time{})
		if err != nil || history.RawBytes != 150 {
			t.Fatalf("reset changed historical usage for %s: %+v %v", id, history, err)
		}
	}
	if rows, err := s.List("resets"); err != nil || len(rows) != 2 {
		t.Fatalf("expected exactly two reset boundaries: %v", err)
	}
}

func TestBatchUserExpiryPreservesExistingAuthorization(t *testing.T) {
	s, srv := makeServer(t)
	first := inviteClient(t, s, srv, "expiry-alpha")
	second := inviteClient(t, s, srv, "expiry-beta")
	now := time.Now().UTC()
	ids := []string{first.id, second.id}
	for index, id := range ids {
		start := now.Add(time.Duration(index-2) * time.Hour)
		quota := int64(2048 + index)
		if err := putTestEntitlement(s, service.Entitlement{
			UserID: id, StartsAt: start, Cycle: service.CyclePolicy{Mode: "fixed-days", Days: 14, Anchor: start},
			QuotaOverride: &quota,
		}); err != nil {
			t.Fatal(err)
		}
	}
	admin := operatorClient()
	path := srv.URL + "/api/users/batch-expiry"
	payload := map[string]any{"userIds": ids, "expiresAt": now.Add(-90 * time.Minute).Format(time.RFC3339)}
	if status, _, _ := req(t, first.c, "POST", path, first.csrf, payload); status != http.StatusForbidden {
		t.Fatalf("tenant changed batch expiry: %d", status)
	}
	if status, _, _ := req(t, admin, "POST", path, "", payload); status != http.StatusBadRequest {
		t.Fatalf("date before second user's authorization returned %d", status)
	}
	check := func(expiry *time.Time, wantStatus string) {
		t.Helper()
		for index, c := range []*http.Client{first.c, second.c} {
			status, out, raw := req(t, c, "GET", srv.URL+"/api/me/overview", "", nil)
			if status != http.StatusOK || out["status"] != wantStatus {
				t.Fatalf("unexpected overview: %d %s", status, raw)
			}
			var record service.Entitlement
			if err := s.Get("entitlements", ids[index], &record); err != nil {
				t.Fatal(err)
			}
			start := now.Add(time.Duration(index-2) * time.Hour)
			if !record.StartsAt.Equal(start) || !record.Cycle.Anchor.Equal(start) || record.Cycle.Days != 14 ||
				record.QuotaOverride == nil || *record.QuotaOverride != int64(2048+index) {
				t.Fatalf("batch expiry changed unrelated fields: %+v", record)
			}
			if (record.ExpiresAt == nil) != (expiry == nil) || expiry != nil && !record.ExpiresAt.Equal(*expiry) {
				t.Fatalf("unexpected expiry for %s: %v", ids[index], record.ExpiresAt)
			}
		}
	}
	check(nil, "active")
	expiry := now.Add(-30 * time.Minute).Truncate(time.Second)
	payload["expiresAt"] = expiry.Format(time.RFC3339)
	if status, _, raw := req(t, admin, "POST", path, "", payload); status != http.StatusOK {
		t.Fatalf("batch expiry failed: %d %s", status, raw)
	}
	check(&expiry, "expired")
	payload["expiresAt"] = ""
	if status, _, raw := req(t, admin, "POST", path, "", payload); status != http.StatusOK {
		t.Fatalf("batch expiry clear failed: %d %s", status, raw)
	}
	check(nil, "active")
}
