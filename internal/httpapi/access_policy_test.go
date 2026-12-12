package httpapi_test

import (
	"encoding/json"
	"net/http"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"strings"
	"testing"
	"time"
)

func TestAccessPolicyHTTPPreviewApplyAndTenantIsolation(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	alice := inviteClient(t, s, srv, "group-alice")
	bob := inviteClient(t, s, srv, "group-bob")
	if e := s.Put("routes", "r1", domain.Route{ID: "r1", Name: "First"}); e != nil {
		t.Fatal(e)
	}
	plan := service.Plan{ID: "p1", Name: "Group plan", QuotaBytes: 1000, RouteIDs: []string{"r1"}, ConnectionLimit: 3, Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}}
	if status, _, raw := req(t, admin, "POST", srv.URL+"/api/services", "", plan); status != 200 {
		t.Fatalf("plan: %d %s", status, raw)
	}
	change := service.PolicyChange{Group: &service.Group{ID: "group", Name: "Members", ServiceID: plan.ID, Priority: 10, MemberIDs: []string{alice.id}}}
	status, preview, raw := req(t, admin, "POST", srv.URL+"/api/access-policy/preview", "", change)
	if status != 200 || len(preview["affected"].([]any)) != 1 {
		t.Fatalf("preview: %d %s", status, raw)
	}
	if status, _, raw = req(t, alice.c, "POST", srv.URL+"/api/access-policy/apply", alice.csrf, map[string]any{"change": change, "revision": preview["revision"]}); status != 403 {
		t.Fatalf("tenant policy write: %d %s", status, raw)
	}
	if status, _, raw = req(t, admin, "POST", srv.URL+"/api/access-policy/apply", "", map[string]any{"change": change, "revision": preview["revision"]}); status != 200 {
		t.Fatalf("apply: %d %s", status, raw)
	}
	if status, _, raw = req(t, admin, "POST", srv.URL+"/api/access-policy/apply", "", map[string]any{"change": change, "revision": preview["revision"]}); status != 409 {
		t.Fatalf("stale: %d %s", status, raw)
	}
	status, overview, raw := req(t, alice.c, "GET", srv.URL+"/api/me/overview", "", nil)
	effective := overview["effectivePolicy"].(map[string]any)
	if status != 200 || effective["serviceId"] != "p1" || effective["connectionLimit"] != float64(3) || len(overview["routes"].([]any)) != 1 {
		t.Fatalf("group overview %d %s", status, raw)
	}
	for _, suffix := range []string{"/effective-policy", "/admission-status"} {
		path := srv.URL + "/api/users/" + alice.id + suffix
		response, err := admin.Get(path)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK || response.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s returned %d without a successful private response", suffix, response.StatusCode)
		}
		if status, _, _ := req(t, bob.c, http.MethodGet, path, "", nil); status != http.StatusForbidden {
			t.Errorf("ordinary user could access %s: %d", suffix, status)
		}
	}

	if status, _, raw = req(t, bob.c, "GET", srv.URL+"/api/user-groups", "", nil); status != 403 {
		t.Fatalf("group directory disclosure: %d %s", status, raw)
	}
	// Exact route override must remove legacy route grants as well as group routes.
	if e := s.Put("routes", "r1", domain.Route{ID: "r1", Name: "First", UserIDs: []string{alice.id}}); e != nil {
		t.Fatal(e)
	}
	var ent service.Entitlement
	b, _ := json.Marshal(overview["entitlement"])
	json.Unmarshal(b, &ent)
	empty := []string{}
	ent.RouteIDsOverride = &empty
	limit := 1
	ent.ConnectionLimitOverride = &limit
	if status, _, raw = req(t, admin, "PUT", srv.URL+"/api/users/"+alice.id+"/entitlement", "", ent); status != 200 {
		t.Fatalf("individual override: %d %s", status, raw)
	}
	status, overview, raw = req(t, alice.c, "GET", srv.URL+"/api/me/overview", "", nil)
	if status != 200 || len(overview["routes"].([]any)) != 0 || overview["effectivePolicy"].(map[string]any)["connectionLimit"] != float64(1) {
		t.Fatalf("exact override ignored %d %s", status, raw)
	}
	ent.Paused = true
	if status, _, raw = req(t, admin, "PUT", srv.URL+"/api/users/"+alice.id+"/entitlement", "", ent); status != 200 {
		t.Fatalf("pause: %d %s", status, raw)
	}
	status, overview, raw = req(t, alice.c, "GET", srv.URL+"/api/me/overview", "", nil)
	if status != 200 || overview["status"] != "paused" {
		t.Fatalf("pause hidden %d %s", status, raw)
	}
}

func TestAccessPolicyPreviewRejectsUnknownReferencesAndShowsAmbiguity(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	alice := inviteClient(t, s, srv, "ambiguous-alice")
	for _, id := range []string{"one", "two"} {
		if e := s.PutServicePlan(service.Plan{ID: id, Name: id, Cycle: service.CyclePolicy{Mode: "none"}}); e != nil {
			t.Fatal(e)
		}
	}
	group := service.Group{ID: "one", Name: "One", ServiceID: "one", MemberIDs: []string{alice.id}}
	change := service.PolicyChange{Group: &group}
	preview, e := s.PreviewPolicyChange(change, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.ApplyPolicyChange(change, preview.Revision, time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	group.ID = "two"
	group.ServiceID = "two"
	status, p, raw := req(t, admin, "POST", srv.URL+"/api/access-policy/preview", "", service.PolicyChange{Group: &group})
	if status != 200 || len(p["blockers"].([]any)) != 1 || !strings.Contains(raw, "ambiguous") {
		t.Fatalf("ambiguous result %d %s", status, raw)
	}
	if status, _, raw = req(t, admin, "POST", srv.URL+"/api/access-policy/apply", "", map[string]any{"change": service.PolicyChange{Group: &group}, "revision": p["revision"]}); status == 200 {
		t.Fatalf("ambiguous applied: %s", raw)
	}
	group.MemberIDs = []string{"missing"}
	if status, _, raw = req(t, admin, "POST", srv.URL+"/api/access-policy/preview", "", service.PolicyChange{Group: &group}); status == 200 {
		t.Fatalf("unknown member accepted %s", raw)
	}
}

func TestFutureCycleAnchorOverviewDoesNotExposeEffectiveQuota(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "future-anchor-overview")
	anchor := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
	if err := s.Put("routes", "future-route", domain.Route{ID: "future-route", Name: "Future route"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutServicePlan(service.Plan{
		ID: "future-plan", Name: "Future plan", QuotaBytes: 4096, RouteIDs: []string{"future-route"},
		Cycle: service.CyclePolicy{Mode: "monthly", Day: anchor.In(service.DefaultLocation).Day(), Anchor: anchor, Timezone: "UTC+8"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := putTestEntitlement(s, service.Entitlement{
		UserID: user.id, StartsAt: anchor.Add(-time.Hour), Cycle: service.CyclePolicy{Mode: "monthly", Day: anchor.In(service.DefaultLocation).Day(), Anchor: anchor, Timezone: "UTC+8"},
		ServiceID: "future-plan",
	}); err != nil {
		t.Fatal(err)
	}
	status, overview, raw := req(t, user.c, http.MethodGet, srv.URL+"/api/me/overview", "", nil)
	if status != http.StatusOK {
		t.Fatalf("future anchor overview %d %s", status, raw)
	}
	policy := overview["effectivePolicy"].(map[string]any)
	if overview["status"] != "not-started" || overview["quotaBytes"] != float64(0) || overview["remainingBytes"] != nil || len(overview["routes"].([]any)) != 0 ||
		policy["quotaBytes"] != float64(0) || len(policy["routeIds"].([]any)) != 0 || policy["serviceId"] != "future-plan" {
		t.Fatalf("future authorization exposed active service values: %#v", overview)
	}
}

func TestPolicyEditPreviewAndApplyPreserveLaterCycleAnchor(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	user := inviteClient(t, s, srv, "policy-future-cycle-anchor")
	now := time.Now().UTC().Truncate(time.Second)
	anchor := now.Add(time.Hour)
	quota := int64(500)
	noRoutes := []string{}
	change := service.PolicyChange{Entitlement: &service.Entitlement{
		UserID: user.id, StartsAt: now.Add(-time.Hour), QuotaOverride: &quota,
		RouteIDsOverride: &noRoutes,
		Cycle:            service.CyclePolicy{Mode: "fixed-days", Days: 30, Anchor: anchor, Timezone: "UTC+8"},
	}}
	opened := readEntitlementEditContext(t, admin, srv.URL, user.id)
	code, _, raw := req(t, admin, http.MethodPost, srv.URL+"/api/access-policy/preview", "", map[string]any{
		"change": change, "precondition": opened.Precondition,
	})
	var preview service.PolicyPreview
	if code != http.StatusOK || json.Unmarshal([]byte(raw), &preview) != nil || preview.Resource == nil || !preview.Resource.After.Entitlement.Cycle.Anchor.Equal(anchor) {
		t.Fatalf("preview lost explicit later cycle anchor: %d %s", code, raw)
	}
	code, _, raw = req(t, admin, http.MethodPost, srv.URL+"/api/access-policy/apply", "", map[string]any{
		"change": change, "revision": preview.Revision,
	})
	if code != http.StatusOK {
		t.Fatalf("apply later cycle anchor: %d %s", code, raw)
	}
	var saved service.Entitlement
	if err := s.Get("entitlements", user.id, &saved); err != nil || !saved.Cycle.Anchor.Equal(anchor) {
		t.Fatalf("applied entitlement anchor = %v, want %v: %v", saved.Cycle.Anchor, anchor, err)
	}
	before, err := s.EffectivePolicy(user.id, anchor.Add(-time.Nanosecond))
	if err != nil || before.Status != "not-started" || before.QuotaBytes != 0 || len(before.RouteIDs) != 0 {
		t.Fatalf("preview/apply path served before cycle anchor: %+v %v", before, err)
	}
	atAnchor, err := s.EffectivePolicy(user.id, anchor)
	if err != nil || atAnchor.Status != "active" || atAnchor.QuotaBytes != quota {
		t.Fatalf("preview/apply path did not activate at cycle anchor: %+v %v", atAnchor, err)
	}
}

func TestEntitlementAPIHonorsExplicitCycleAnchorLaterThanStart(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	user := inviteClient(t, s, srv, "separate-cycle-anchor")
	now := time.Now().UTC().Truncate(time.Second)
	anchor := now.Add(time.Hour)
	var account domain.User
	if err := s.Get("users", user.id, &account); err != nil {
		t.Fatal(err)
	}
	account.QuotaBytes = 500
	if err := s.PutUser(account); err != nil {
		t.Fatal(err)
	}
	input := service.Entitlement{
		UserID: user.id, StartsAt: now.Add(-time.Hour),
		Cycle: service.CyclePolicy{Mode: "fixed-days", Days: 30, Anchor: anchor, Timezone: "UTC+8"},
	}
	status, saved, raw := req(t, admin, http.MethodPut, srv.URL+"/api/users/"+user.id+"/entitlement", "", input)
	if status != http.StatusOK {
		t.Fatalf("save entitlement with later cycle anchor: %d %s", status, raw)
	}
	if parsed, err := time.Parse(time.RFC3339Nano, saved["cycle"].(map[string]any)["anchor"].(string)); err != nil || !parsed.Equal(anchor) {
		t.Fatalf("explicit cycle anchor was rewritten: %v %v", parsed, err)
	}
	before, err := s.EffectivePolicy(user.id, anchor.Add(-time.Nanosecond))
	if err != nil || before.Status != "not-started" || before.QuotaBytes != 0 || len(before.RouteIDs) != 0 {
		t.Fatalf("service became active before cycle anchor: %+v %v", before, err)
	}
	atAnchor, err := s.EffectivePolicy(user.id, anchor)
	if err != nil || atAnchor.Status != "active" || atAnchor.QuotaBytes != 500 {
		t.Fatalf("service and quota did not begin at cycle anchor: %+v %v", atAnchor, err)
	}
	if err := recordTestUsage(s, user.id, "anchor-history", 1); err != nil {
		t.Fatal(err)
	}
	input.Cycle.Anchor = anchor.Add(time.Hour)
	status, _, raw = req(t, admin, http.MethodPut, srv.URL+"/api/users/"+user.id+"/entitlement", "", input)
	if status != http.StatusBadRequest {
		t.Fatalf("cycle anchor moved after usage history: %d %s", status, raw)
	}
}
