package httpapi_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"testing"
)

func readGroupEditContext(t *testing.T, client *http.Client, base, id string) service.PolicyEditContext {
	t.Helper()
	code, _, raw := req(t, client, "GET", base+"/api/access-policy/edit-context/group/"+id, "", nil)
	if code != 200 {
		t.Fatalf("group context: %d %s", code, raw)
	}
	var context service.PolicyEditContext
	if err := json.Unmarshal([]byte(raw), &context); err != nil {
		t.Fatal(err)
	}
	return context
}

func TestGroupEditHTTPKeepsAdminAuthorityNoStoreAndStrictStoredShape(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	user := inviteClient(t, s, srv, "group-editor-user")
	opened := readGroupEditContext(t, admin, srv.URL, "new-group")
	change := service.PolicyChange{Group: &service.Group{ID: "new-group", Name: "New", ServiceID: "plan"}}
	for _, client := range []struct {
		client *http.Client
		csrf   string
		status int
	}{{http.DefaultClient, "", 401}, {user.c, user.csrf, 403}} {
		if code, _, raw := req(t, client.client, "GET", srv.URL+"/api/access-policy/edit-context/group/new-group", "", nil); code != client.status {
			t.Fatalf("context authority: %d %s", code, raw)
		}
		if code, _, raw := req(t, client.client, "POST", srv.URL+"/api/access-policy/preview", client.csrf, map[string]any{"change": change, "precondition": opened.Precondition}); code != client.status {
			t.Fatalf("preview authority: %d %s", code, raw)
		}
	}
	response, err := admin.Get(srv.URL + "/api/access-policy/edit-context/group/new-group")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("group edit context may be cached")
	}
	if err := s.Put("user-groups", "new-group", map[string]any{"id": "new-group", "name": "New", "serviceId": "plan", "memberIds": []string{}, "futureRule": true}); err != nil {
		t.Fatal(err)
	}
	if code, p, raw := req(t, admin, "GET", srv.URL+"/api/access-policy/edit-context/group/new-group", "", nil); code != 422 || p["code"] != "POLICY_EDIT_UNSUPPORTED_RECORD" {
		t.Fatalf("unknown stored group field discarded: %d %s", code, raw)
	}
	if code, _, raw := req(t, admin, "GET", srv.URL+"/api/access-policy/edit-context/entitlement/missing-subject", "", nil); code != 404 {
		t.Fatalf("missing entitlement subject was synthesized: %d %s", code, raw)
	}
}

func TestGroupEditHTTPReferenceLabelsAreAdditiveTransportOnly(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	if err := s.PutUser(domain.User{ID: "u1", Name: "Alice", Enabled: true, UsedBytes: 7}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutServicePlan(service.Plan{ID: "plan", Name: "Plan", Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}}); err != nil {
		t.Fatal(err)
	}
	opened := readGroupEditContext(t, admin, srv.URL, "new-group")
	empty := service.PolicyReferenceLabels{Users: []service.PolicyReferenceLabel{}, Services: []service.PolicyReferenceLabel{}}
	if opened.References == nil || !reflect.DeepEqual(*opened.References, empty) {
		t.Fatalf("absent context reference shape: %+v", opened.References)
	}
	change := service.PolicyChange{Group: &service.Group{ID: "new-group", Name: "Members", ServiceID: "plan", MemberIDs: []string{"u1"}}}
	code, body, raw := req(t, admin, "POST", srv.URL+"/api/access-policy/preview", "", map[string]any{"change": change, "precondition": opened.Precondition})
	var preview service.PolicyPreview
	if code != 200 || json.Unmarshal([]byte(raw), &preview) != nil || preview.Resource == nil || preview.Resource.References == nil {
		t.Fatalf("guarded display review: %d %s", code, raw)
	}
	want := service.PolicyReferenceLabels{Users: []service.PolicyReferenceLabel{{ID: "u1", Name: "Alice"}}, Services: []service.PolicyReferenceLabel{{ID: "plan", Name: "Plan"}}}
	if !reflect.DeepEqual(preview.Resource.References.Before, empty) || !reflect.DeepEqual(preview.Resource.References.After, want) {
		t.Fatalf("reference sides do not match create: %+v", preview.Resource.References)
	}
	refs := body["resource"].(map[string]any)["references"].(map[string]any)["after"].(map[string]any)
	for _, kind := range []string{"users", "services"} {
		label := refs[kind].([]any)[0].(map[string]any)
		if len(label) != 2 || label["id"] == nil || label["name"] == nil {
			t.Fatalf("reference metadata includes non-display fields: %+v", label)
		}
	}
	// An additive-response-tolerant old client does not need labels in either
	// its decoded preview shape or its unchanged apply payload.
	var oldClient struct {
		Revision string `json:"revision"`
	}
	if err := json.Unmarshal([]byte(raw), &oldClient); err != nil || oldClient.Revision == "" {
		t.Fatalf("old response decoder: %+v %v", oldClient, err)
	}
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/access-policy/apply", "", map[string]any{"change": change, "revision": oldClient.Revision}); code != 200 {
		t.Fatalf("label-free apply payload rejected: %d %s", code, raw)
	}
	context := readGroupEditContext(t, admin, srv.URL, "new-group")
	if context.References == nil || !reflect.DeepEqual(*context.References, want) {
		t.Fatalf("saved context labels: %+v", context.References)
	}
	code, _, raw = req(t, admin, "GET", srv.URL+"/api/user-groups", "", nil)
	var rows []map[string]any
	if code != 200 || json.Unmarshal([]byte(raw), &rows) != nil || len(rows) != 1 || len(rows[0]) != 5 || rows[0]["references"] != nil {
		t.Fatalf("display metadata persisted in group: %d %s", code, raw)
	}
	if code, body, raw := req(t, admin, "GET", srv.URL+"/api/access-policy/edit-context/service/plan", "", nil); code != 200 || body["references"] != nil {
		t.Fatalf("service display scope changed: %d %s", code, raw)
	}
	if code, body, raw := req(t, admin, "POST", srv.URL+"/api/access-policy/preview", "", change); code != 200 || body["guard"] != nil || body["resource"] == nil {
		t.Fatalf("explicit raw replacement compatibility changed: %d %s", code, raw)
	}
}
