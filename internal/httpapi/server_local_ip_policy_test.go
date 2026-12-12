package httpapi_test

import (
	"net/http"
	"testing"
)

func TestXrayLocalInboundIPPolicySurvivesDeploymentReview(t *testing.T) {
	f := newFleetFixture(t)
	admin := operatorClient()
	url := f.srv.URL + "/api/server-deployments/" + f.in.DeploymentID

	opened := openServerDraft(t, admin, url+"/reveal")
	programs := opened["ir"].(map[string]any)["programs"].([]any)
	program := programs[0].(map[string]any)
	program["rules"] = []any{map[string]any{
		"id":     "local-entry-only",
		"match":  map[string]any{"op": "local-ip-cidr", "value": "127.0.0.1/32"},
		"action": map[string]any{"kind": "reject"},
	}}
	openedRevision := opened["revisionToken"].(string)
	delete(opened, "revisionToken")

	code, saved, raw := putAdminRecord(t, admin, url, openedRevision, opened)
	if code != http.StatusOK {
		t.Fatalf("save local-IP policy: %d %s", code, raw)
	}
	reopened := openServerDraft(t, admin, url+"/reveal")
	savedPrograms := reopened["ir"].(map[string]any)["programs"].([]any)
	savedRules := savedPrograms[0].(map[string]any)["rules"].([]any)
	if len(savedRules) != 1 || savedRules[0].(map[string]any)["match"].(map[string]any)["op"] != "local-ip-cidr" {
		t.Fatalf("local-IP policy was not preserved: %#v", savedRules)
	}
	if _, ok := saved["revisionToken"].(string); !ok {
		t.Fatalf("save returned no revision token: %#v", saved)
	}

	checked := requireServerValidation(t, admin, url, reopened["revisionToken"].(string))
	if checked["valid"] != true {
		t.Fatalf("Xray local-IP policy did not pass control-plane validation: %#v", checked)
	}
}
