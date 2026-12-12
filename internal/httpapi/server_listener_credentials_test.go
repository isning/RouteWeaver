package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
)

func TestListenerInventoryRejectsFixedUserCredentials(t *testing.T) {
	f := newFleetFixture(t)
	candidate := domain.ManagedEndpoint{
		ID: "fixed-credential-listener", InstanceID: "fleet-a", Name: "Fixed credential listener",
		Connection: domain.Connection{
			Protocol: "vless", Host: "127.0.0.1", Port: 23000,
			UUID: "00000000-0000-4000-8000-000000000001",
		},
	}
	code, _, raw := req(t, operatorClient(), "POST", f.srv.URL+"/api/managed-endpoints", "", candidate)
	if code != 400 || !strings.Contains(raw, "listener user credentials must be assigned to individual users") {
		t.Fatalf("fixed listener UUID was not rejected by inventory API: %d %s", code, raw)
	}
	if err := f.s.Get("managed-endpoints", candidate.ID, &domain.ManagedEndpoint{}); err == nil {
		t.Fatal("rejected fixed-credential listener was persisted")
	}
	candidate.ID = "fixed-credential-principal-listener"
	candidate.Authentication = "principals"
	code, _, raw = req(t, operatorClient(), "POST", f.srv.URL+"/api/managed-endpoints", "", candidate)
	if code != 400 || !strings.Contains(raw, "listener user credentials must be assigned to individual users") {
		t.Fatalf("principal listener accepted a fixed UUID: %d %s", code, raw)
	}
	if err := f.s.Get("managed-endpoints", candidate.ID, &domain.ManagedEndpoint{}); err == nil {
		t.Fatal("principal listener with a fixed credential was persisted")
	}
}

func TestLegacyServerDraftRejectsListenerFixedCredentialsOnSave(t *testing.T) {
	f := newVLESSFleetFixture(t)
	var deployment httpapi.ServerDeployment
	if err := f.s.Get("server-deployments", f.in.DeploymentID, &deployment); err != nil {
		t.Fatal(err)
	}
	deployment.IR.Programs[0].Listener.Connection.UUID = "00000000-0000-4000-8000-000000000099"
	if err := f.s.Put("server-deployments", deployment.ID, deployment); err != nil {
		t.Fatal(err)
	}
	legacy := deployment.IR.Programs[0].Listener
	if err := f.s.Put("managed-endpoints", legacy.ID, legacy); err != nil {
		t.Fatal(err)
	}

	url := f.srv.URL + "/api/server-deployments/" + deployment.ID
	opened := openServerDraft(t, operatorClient(), url+"/reveal")
	programs := opened["ir"].(map[string]any)["programs"].([]any)
	program := programs[0].(map[string]any)
	connection := program["listener"].(map[string]any)["connection"].(map[string]any)
	if connection["uuid"] != "00000000-0000-4000-8000-000000000099" {
		t.Fatalf("legacy fixed credential was silently hidden during read: %#v", connection)
	}
	revision := opened["revisionToken"].(string)
	delete(opened, "revisionToken")
	body, err := json.Marshal(opened)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPut, url, strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("If-Match", revision)
	response, err := operatorClient().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(raw), "listener user credentials must be assigned to individual users") {
		t.Fatalf("legacy fixed credential was accepted or misreported: %d %s", response.StatusCode, raw)
	}
	var saved httpapi.ServerDeployment
	if err := f.s.Get("server-deployments", deployment.ID, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.IR.Programs[0].Listener.Connection.UUID != connection["uuid"] {
		t.Fatal("rejected save altered the restored legacy record")
	}
}
