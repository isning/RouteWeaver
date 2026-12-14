package httpapi_test

import (
	"encoding/json"
	"net/http"
	"routeweaver/internal/service"
	"testing"
)

// Each call is an explicit editor read. This helper never refreshes or retries
// a failed mutation, and does not attach a new baseline to an old draft.
func readServiceEditContext(t *testing.T, client *http.Client, base, id string) service.PolicyEditContext {
	t.Helper()
	code, value, raw := req(t, client, "GET", base+"/api/access-policy/edit-context/service/"+id, "", nil)
	if code != 200 {
		t.Fatalf("edit context: %d %s", code, raw)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var context service.PolicyEditContext
	if err := json.Unmarshal(encoded, &context); err != nil {
		t.Fatal(err)
	}
	return context
}

func TestServiceEditHTTPContextAndPreviewKeepAdminAuthority(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "policy-edit-user")
	admin := operatorClient()
	opened := readServiceEditContext(t, admin, srv.URL, "new-plan")
	for _, client := range []struct {
		client *http.Client
		csrf   string
		status int
	}{{http.DefaultClient, "", 401}, {user.c, user.csrf, 403}} {
		if code, _, raw := req(t, client.client, "GET", srv.URL+"/api/access-policy/edit-context/service/new-plan", "", nil); code != client.status {
			t.Fatalf("edit-context authority: %d %s", code, raw)
		}
		body := map[string]any{"change": service.PolicyChange{Service: &service.Plan{ID: "new-plan", Name: "Plan", Cycle: service.CyclePolicy{Mode: "none"}}}, "precondition": opened.Precondition}
		if code, _, raw := req(t, client.client, "POST", srv.URL+"/api/access-policy/preview", client.csrf, body); code != client.status {
			t.Fatalf("preview authority: %d %s", code, raw)
		}
	}
	response, err := admin.Get(srv.URL + "/api/access-policy/edit-context/service/new-plan")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("edit context can be reused by an HTTP cache")
	}
}
