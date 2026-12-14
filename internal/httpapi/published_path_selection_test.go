package httpapi_test

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/store"
	"strings"
	"testing"
)

func pathSelectionFixture(t *testing.T) (*store.Store, *httptest.Server, httpapi.ServerDeployment, map[string]any) {
	t.Helper()
	s, srv, d := seedMixedPath(t, "fra", "x", "uk")
	code, old, body := req(t, operatorClient(), "POST", srv.URL+"/api/published-routes", "", mixedInput("fra", "x", "uk"))
	if code != 200 {
		t.Fatalf("create %d %s", code, body)
	}
	// An administrator has already saved a new full forwarding chain. This task
	// selects it without rewriting those programs, principals or credentials.
	d.IR.Programs[0].Connectors[0].ID = "y"
	d.IR.Programs[0].Connectors[1].Via = "y"
	for i := range d.IR.Programs[0].Connectors {
		if strings.HasPrefix(d.IR.Programs[0].Connectors[i].ID, "transit_") {
			d.IR.Programs[0].Connectors[i].Via = "y"
		}
	}
	d.IR.Programs[0].Principals = nil
	if err := s.Put("server-deployments", d.ID, d); err != nil {
		t.Fatal(err)
	}
	return s, srv, d, map[string]any{"expectedRouteRevision": old["revisionToken"], "hops": mixedHops("fra", "y", "uk")}
}
func TestPublishedPathSelectionReviewCommit(t *testing.T) {
	s, srv, d, in := pathSelectionFixture(t)
	d.IR.Programs[0].Principals = nil
	if err := s.Put("server-deployments", d.ID, d); err != nil {
		t.Fatal(err)
	}
	var old domain.PublishedRoute
	if err := s.Get("published-routes", "mixed-route", &old); err != nil {
		t.Fatal(err)
	}
	var depBefore json.RawMessage
	if err := s.Get("server-deployments", "deployment", &depBefore); err != nil {
		t.Fatal(err)
	}
	url := srv.URL + "/api/published-routes/mixed-route/path-selection"
	code, review, body := req(t, operatorClient(), "POST", url+"/preview", "", in)
	if code != 200 || review["status"] != "reviewed" {
		t.Fatalf("review %d %s", code, body)
	}
	if strings.Contains(body, mixedSecret) || strings.Contains(body, "proxy-user") || strings.Contains(body, "example.invalid") || strings.Contains(body, "33333333") {
		t.Fatal("review leaked credentials")
	}
	var after domain.PublishedRoute
	if err := s.Get("published-routes", "mixed-route", &after); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(old, after) {
		t.Fatal("review wrote route")
	}
	in["reviewToken"] = review["reviewToken"]
	code, result, body := req(t, operatorClient(), "POST", url, "", in)
	if code != 200 || result["status"] != "draft-saved" || result["revisionToken"] == in["expectedRouteRevision"] {
		t.Fatalf("commit %d %s", code, body)
	}
	if err := s.Get("published-routes", "mixed-route", &after); err != nil {
		t.Fatal(err)
	}
	want := old
	want.Hops = mixedHops("fra", "y", "uk")
	if !reflect.DeepEqual(after, want) {
		t.Fatal("selected path changed unrelated route fields")
	}
	var depAfter json.RawMessage
	if err := s.Get("server-deployments", "deployment", &depAfter); err != nil {
		t.Fatal(err)
	}
	if string(depBefore) != string(depAfter) {
		t.Fatal("commit changed deployment bytes")
	}
}
func TestPublishedPathSelectionRefusesUnsupported(t *testing.T) {
	for _, kind := range []string{"unknown-route", "unknown-hop", "unknown-deployment", "unknown-connector", "ingress", "principal", "default", "empty"} {
		t.Run(kind, func(t *testing.T) {
			s, srv, d, in := pathSelectionFixture(t)
			switch kind {
			case "unknown-route", "unknown-hop":
				var r map[string]any
				if err := s.Get("published-routes", "mixed-route", &r); err != nil {
					t.Fatal(err)
				}
				if kind == "unknown-route" {
					r["future"] = true
				} else {
					r["hops"].([]any)[1].(map[string]any)["future"] = true
				}
				if err := s.Put("published-routes", "mixed-route", r); err != nil {
					t.Fatal(err)
				}
			case "unknown-deployment", "unknown-connector":
				var r map[string]any
				if err := s.Get("server-deployments", "deployment", &r); err != nil {
					t.Fatal(err)
				}
				if kind == "unknown-deployment" {
					r["future"] = true
				} else {
					r["ir"].(map[string]any)["programs"].([]any)[0].(map[string]any)["connectors"].([]any)[0].(map[string]any)["future"] = true
				}
				if err := s.Put("server-deployments", "deployment", r); err != nil {
					t.Fatal(err)
				}
			case "ingress":
				in["hops"] = mixedHops("uk")
			case "principal":
				d.IR.Programs[0].Principals = []domain.ServerPrincipal{{
					SubjectID: "path-subject", AccountID: "path-account", RouteID: "mixed-route", CredentialVersion: "path-v1",
					Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"},
					Action:     domain.ActionRef{Kind: "direct"},
				}}
				if err := s.Put("server-deployments", d.ID, d); err != nil {
					t.Fatal(err)
				}
			case "default":
				d.IR.Programs[0].DefaultAction = domain.ActionRef{Kind: "direct"}
				d.IR.Programs[0].Principals = nil
				if err := s.Put("server-deployments", d.ID, d); err != nil {
					t.Fatal(err)
				}
			case "empty":
				in["hops"] = []domain.PublishedRouteHop{}
			}
			_, current, _ := req(t, operatorClient(), "GET", srv.URL+"/api/published-routes/mixed-route/resolve", "", nil)
			in["expectedRouteRevision"] = current["revisionToken"]
			code, _, _ := req(t, operatorClient(), "POST", srv.URL+"/api/published-routes/mixed-route/path-selection/preview", "", in)
			if code != 422 {
				t.Fatalf("unsupported %s status %d", kind, code)
			}
		})
	}
}

func TestPublishedPathSelectionNoChangeIsNotSaved(t *testing.T) {
	s, srv, _ := seedMixedPath(t, "fra", "x", "uk")
	code, old, body := req(t, operatorClient(), "POST", srv.URL+"/api/published-routes", "", mixedInput("fra", "x", "uk"))
	if code != 200 {
		t.Fatalf("create %d %s", code, body)
	}
	var before json.RawMessage
	if err := s.Get("published-routes", "mixed-route", &before); err != nil {
		t.Fatal(err)
	}
	in := map[string]any{"expectedRouteRevision": old["revisionToken"], "hops": mixedHops("fra", "x", "uk")}
	code, _, _ = req(t, operatorClient(), "POST", srv.URL+"/api/published-routes/mixed-route/path-selection/preview", "", in)
	if code != 422 {
		t.Fatalf("no change %d", code)
	}
	var after json.RawMessage
	if err := s.Get("published-routes", "mixed-route", &after); err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("no change wrote route")
	}
}
