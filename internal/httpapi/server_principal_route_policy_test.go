package httpapi_test

import (
	"net/http"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestServerPrincipalPolicySurvivesDeploymentReview(t *testing.T) {
	for _, target := range []render.Target{
		{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion},
		{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
	} {
		t.Run(target.AdapterID, func(t *testing.T) {
			s, srv := makeServer(t)
			f := fleetFixtureForTarget(t, s, srv, target)
			admin := operatorClient()
			url := f.srv.URL + "/api/server-deployments/" + f.in.DeploymentID
			opened := openServerDraft(t, admin, url+"/reveal")
			programs := opened["ir"].(map[string]any)["programs"].([]any)
			for _, raw := range programs {
				program := raw.(map[string]any)
				listener := program["listener"].(map[string]any)
				listener["authentication"] = "principals"
				connection := listener["connection"].(map[string]any)
				delete(connection, "username")
				delete(connection, "password")
				program["principals"] = []any{
					map[string]any{"subjectId": "subject-alice", "accountId": "alice", "routeId": "route", "credentialVersion": "v1", "policyRevision": "rev-1", "cycleId": "cycle-1", "credential": map[string]any{"username": "subject-alice", "password": "alice-password"}, "action": map[string]any{"kind": "direct"}},
					map[string]any{"subjectId": "subject-bob", "accountId": "bob", "routeId": "route", "credentialVersion": "v1", "policyRevision": "rev-1", "cycleId": "cycle-1", "credential": map[string]any{"username": "subject-bob", "password": "bob-password"}, "action": map[string]any{"kind": "direct"}},
				}
				program["rules"] = []any{map[string]any{
					"id": "alice-blocked-port",
					"match": map[string]any{"op": "and", "children": []any{
						map[string]any{"op": "server-principal", "value": "subject-alice"},
						map[string]any{"op": "destination-port", "value": "443"},
					}},
					"action": map[string]any{"kind": "reject"},
				}}
				var endpoint domain.ManagedEndpoint
				if err := f.s.Get("managed-endpoints", listener["id"].(string), &endpoint); err != nil {
					t.Fatal(err)
				}
				endpoint.Authentication = "principals"
				endpoint.Connection.Username, endpoint.Connection.Password = "", ""
				if err := f.s.Put("managed-endpoints", endpoint.ID, endpoint); err != nil {
					t.Fatal(err)
				}
			}
			openedRevision := opened["revisionToken"].(string)
			delete(opened, "revisionToken")
			code, saved, raw := putAdminRecord(t, admin, url, openedRevision, opened)
			if code != http.StatusOK {
				t.Fatalf("save account route condition: %d %s", code, raw)
			}
			reopened := openServerDraft(t, admin, url+"/reveal")
			savedPrograms := reopened["ir"].(map[string]any)["programs"].([]any)
			first := savedPrograms[0].(map[string]any)
			savedRules := first["rules"].([]any)
			if len(savedRules) != 1 {
				t.Fatalf("principal route policy was not preserved: %#v", savedRules)
			}
			match := savedRules[0].(map[string]any)["match"].(map[string]any)
			children := match["children"].([]any)
			if len(children) != 2 || children[0].(map[string]any)["op"] != "server-principal" || children[0].(map[string]any)["value"] != "subject-alice" {
				t.Fatalf("principal route policy was not preserved: %#v", savedRules)
			}
			if _, ok := saved["revisionToken"].(string); !ok {
				t.Fatalf("save returned no revision token: %#v", saved)
			}
			checked := requireServerValidation(t, admin, url, reopened["revisionToken"].(string))
			if checked["valid"] != true {
				t.Fatalf("%s account route policy did not pass control-plane validation: %#v", target.AdapterID, checked)
			}
		})
	}
}
