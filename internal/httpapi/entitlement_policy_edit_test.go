package httpapi_test

import (
	"encoding/json"
	"net/http"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"testing"
	"time"
)

func readEntitlementEditContext(t *testing.T, client *http.Client, base, id string) service.PolicyEditContext {
	t.Helper()
	code, _, raw := req(t, client, "GET", base+"/api/access-policy/edit-context/entitlement/"+id, "", nil)
	var context service.PolicyEditContext
	if code != 200 || json.Unmarshal([]byte(raw), &context) != nil {
		t.Fatalf("entitlement context: %d %s", code, raw)
	}
	return context
}

func TestEntitlementCycleEditWithUsageHistoryReturnsReviewBlocker(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	if err := s.PutUser(domain.User{ID: "subject", Name: "Subject", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	entitlement := service.Entitlement{UserID: "subject", Cycle: service.CyclePolicy{Mode: "monthly", Day: 1, Anchor: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Timezone: "UTC+8"}}
	if err := putTestEntitlement(s, entitlement); err != nil {
		t.Fatal(err)
	}
	if err := recordTestUsage(s, "subject", "known-usage", 7); err != nil {
		t.Fatal(err)
	}
	opened := readEntitlementEditContext(t, admin, srv.URL, "subject")
	opened.Record.Entitlement.Cycle.Anchor = opened.Record.Entitlement.Cycle.Anchor.AddDate(0, 0, 1)
	code, _, raw := req(t, admin, "POST", srv.URL+"/api/access-policy/preview", "", map[string]any{"change": opened.Record, "precondition": opened.Precondition})
	var preview service.PolicyPreview
	if code != http.StatusOK || json.Unmarshal([]byte(raw), &preview) != nil || len(preview.Blockers) != 1 || preview.Blockers[0] != "该账号已有用量或重置记录，不能更改周期起点或重置规则，避免历史用量被重新归类" {
		t.Fatalf("cycle history blocker not returned for review: %d %s", code, raw)
	}
	if code, _, raw = req(t, admin, "POST", srv.URL+"/api/access-policy/apply", "", map[string]any{"change": opened.Record, "revision": preview.Revision}); code == http.StatusOK {
		t.Fatalf("blocked calendar change applied: %d %s", code, raw)
	}
	current := readEntitlementEditContext(t, admin, srv.URL, "subject")
	if !current.Record.Entitlement.Cycle.Anchor.Equal(entitlement.Cycle.Anchor) {
		t.Fatalf("blocked preview changed saved calendar: %+v", current.Record.Entitlement.Cycle)
	}
}

func TestEntitlementEditHTTPKeepsAuthorityNoStoreAndStrictSubjectShape(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	ordinary := inviteClient(t, s, srv, "entitlement-editor-user")
	opened := readEntitlementEditContext(t, admin, srv.URL, ordinary.id)
	change := service.PolicyChange{Entitlement: &opened.Effective.Entitlement}
	for _, client := range []struct {
		client *http.Client
		csrf   string
		status int
	}{{http.DefaultClient, "", 401}, {ordinary.c, ordinary.csrf, 403}} {
		if code, _, raw := req(t, client.client, "GET", srv.URL+"/api/access-policy/edit-context/entitlement/"+ordinary.id, "", nil); code != client.status {
			t.Fatalf("context authority: %d %s", code, raw)
		}
		if code, _, raw := req(t, client.client, "POST", srv.URL+"/api/access-policy/preview", client.csrf, map[string]any{"change": change, "precondition": opened.Precondition}); code != client.status {
			t.Fatalf("preview authority: %d %s", code, raw)
		}
	}
	response, err := admin.Get(srv.URL + "/api/access-policy/edit-context/entitlement/" + ordinary.id)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("context may be cached")
	}
	if code, _, raw := req(t, admin, "GET", srv.URL+"/api/access-policy/edit-context/entitlement/missing-subject", "", nil); code != 404 {
		t.Fatalf("missing user synthesized: %d %s", code, raw)
	}
	if err := s.Put("entitlements", ordinary.id, map[string]any{"userId": ordinary.id, "futureRule": true}); err != nil {
		t.Fatal(err)
	}
	if code, body, raw := req(t, admin, "GET", srv.URL+"/api/access-policy/edit-context/entitlement/"+ordinary.id, "", nil); code != 422 || body["code"] != "POLICY_EDIT_UNSUPPORTED_RECORD" {
		t.Fatalf("unknown stored shape discarded: %d %s", code, raw)
	}
	// New explanatory context is entitlement-only; service/group DTOs stay lean.
	if code, body, raw := req(t, admin, "GET", srv.URL+"/api/access-policy/edit-context/service/absent-service", "", nil); code != 200 || body["effective"] != nil {
		t.Fatalf("service context contract changed: %d %s", code, raw)
	}
	if code, body, raw := req(t, admin, "GET", srv.URL+"/api/access-policy/edit-context/group/absent-group", "", nil); code != 200 || body["effective"] != nil {
		t.Fatalf("group context contract changed: %d %s", code, raw)
	}
}

func TestPutUserEntitlementAdoptsInitialMonthlyCycleOnlyWhenAllLedgerFitsActiveWindow(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	inWindowUser := inviteClient(t, s, srv, "monthly-adopt-ok")
	crossMonthUser := inviteClient(t, s, srv, "monthly-adopt-prior")

	nowLocal := time.Now().In(service.DefaultLocation)
	monthStart := time.Date(nowLocal.Year(), nowLocal.Month(), 1, 0, 0, 0, 0, service.DefaultLocation)
	nextMonthStart := monthStart.AddDate(0, 1, 0)
	observedInMonth := monthStart.Add(time.Minute)
	if observedInMonth.After(nowLocal) {
		observedInMonth = nowLocal
	}

	if err := s.Put("published-routes", "pub-us-reality", domain.PublishedRoute{ID: "pub-us-reality", Name: "US Reality"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		uid string
		at  time.Time
		seq uint64
	}{
		{inWindowUser.id, observedInMonth, 1},
		{crossMonthUser.id, monthStart.Add(-time.Hour), 1},
		{crossMonthUser.id, observedInMonth, 2},
	} {
		code, _, raw := req(t, admin, "POST", srv.URL+"/api/usage", "", map[string]any{
			"userId":     tc.uid,
			"routeId":    "pub-us-reality",
			"meterId":    "m-" + tc.uid,
			"epoch":      "e1",
			"sequence":   tc.seq,
			"rawBytes":   4096,
			"observedAt": tc.at.Format(time.RFC3339),
		})
		if code != http.StatusOK {
			t.Fatalf("POST /api/usage (%s): %d %s", tc.uid, code, raw)
		}
	}

	payload := func(day int) map[string]any {
		return map[string]any{
			"startsAt": monthStart.Format(time.RFC3339),
			"cycle": map[string]any{
				"mode":     "monthly",
				"day":      day,
				"anchor":   monthStart.Format(time.RFC3339),
				"timezone": "UTC+8",
			},
			"paused": false,
		}
	}

	// Prior-month ledger history cannot be silently hidden behind monthStart -> 400.
	if code, _, raw := req(t, admin, "PUT", srv.URL+"/api/users/"+crossMonthUser.id+"/entitlement", "", payload(1)); code != http.StatusBadRequest {
		t.Fatalf("expected 400 when prior-month ledger exists, got %d %s", code, raw)
	}

	// Unmaterialized account with 100% current-month ledger adopts monthly Day-1 cleanly -> 200.
	if code, _, raw := req(t, admin, "PUT", srv.URL+"/api/users/"+inWindowUser.id+"/entitlement", "", payload(1)); code != http.StatusOK {
		t.Fatalf("expected 200 for safe initial monthly adoption, got %d %s", code, raw)
	}
	eff, err := s.EffectivePolicy(inWindowUser.id, nowLocal.UTC())
	if err != nil {
		t.Fatal(err)
	}
	win, err := eff.Entitlement.Cycle.Window(nowLocal.UTC())
	if err != nil || !win.Start.Equal(monthStart) || win.NextReset == nil || !win.NextReset.Equal(nextMonthStart) {
		t.Fatalf("unexpected adopted window: %+v err=%v", win, err)
	}
	u, err := s.Usage(inWindowUser.id, win.Start, *win.NextReset)
	if err != nil || u.RawBytes != 4096 {
		t.Fatalf("expected 4096 current-period rawBytes preserved, got %+v err=%v", u, err)
	}

	// Once materialized, further cycle changes remain rejected with 400.
	if code, _, raw := req(t, admin, "PUT", srv.URL+"/api/users/"+inWindowUser.id+"/entitlement", "", payload(15)); code != http.StatusBadRequest {
		t.Fatalf("expected 400 on subsequent cycle rewrite, got %d %s", code, raw)
	}
}
