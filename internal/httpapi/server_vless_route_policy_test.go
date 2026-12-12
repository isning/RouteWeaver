package httpapi_test

import (
	"net/http"
	"testing"
)

func TestXrayVLESSRoutePolicySurvivesDeploymentReview(t *testing.T) {
	f := newVLESSFleetFixture(t)
	admin := operatorClient()
	url := f.srv.URL + "/api/server-deployments/" + f.in.DeploymentID

	opened := openServerDraft(t, admin, url+"/reveal")
	programs := opened["ir"].(map[string]any)["programs"].([]any)
	program := programs[0].(map[string]any)
	principals := program["principals"].([]any)
	if len(principals) != 1 {
		t.Fatalf("expected exactly the authorized account principal, got %#v", principals)
	}
	subjectID := principals[0].(map[string]any)["subjectId"].(string)
	program["rules"] = []any{map[string]any{
		"id": "vless-route-overlap",
		"match": map[string]any{"op": "and", "children": []any{
			map[string]any{"op": "server-principal", "value": subjectID},
			map[string]any{"op": "vless-route", "value": "14-20,100-200"},
			map[string]any{"op": "vless-route", "value": "18-24,150-250"},
		}},
		"action": map[string]any{"kind": "direct"},
	}}
	openedRevision := opened["revisionToken"].(string)
	delete(opened, "revisionToken")

	code, saved, raw := putAdminRecord(t, admin, url, openedRevision, opened)
	if code != http.StatusOK {
		t.Fatalf("save VLESS route policy: %d %s", code, raw)
	}
	reopened := openServerDraft(t, admin, url+"/reveal")
	savedPrograms := reopened["ir"].(map[string]any)["programs"].([]any)
	savedRules := savedPrograms[0].(map[string]any)["rules"].([]any)
	if len(savedRules) != 1 {
		t.Fatalf("VLESS route policy was not preserved: %#v", savedRules)
	}
	match := savedRules[0].(map[string]any)["match"].(map[string]any)
	children := match["children"].([]any)
	if match["op"] != "and" || len(children) != 3 ||
		children[0].(map[string]any)["op"] != "server-principal" || children[0].(map[string]any)["value"] != subjectID ||
		children[1].(map[string]any)["value"] != "14-20,100-200" || children[2].(map[string]any)["value"] != "18-24,150-250" {
		t.Fatalf("VLESS route range expression changed during persistence: %#v", match)
	}
	if _, ok := saved["revisionToken"].(string); !ok {
		t.Fatalf("save returned no revision token: %#v", saved)
	}

	checked := requireServerValidation(t, admin, url, reopened["revisionToken"].(string))
	if checked["valid"] != true {
		t.Fatalf("Xray VLESS route policy did not pass control-plane validation: %#v", checked)
	}
}
