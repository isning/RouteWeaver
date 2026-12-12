package httpapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
)

func TestEndpointRealityKeysAndDeployment(t *testing.T) {
	for _, tc := range []struct {
		target        render.Target
		expectedField string
	}{
		{render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, `"maxTimeDiff": 60500`},
		{render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, `"max_time_difference": "60500ms"`},
	} {
		t.Run(tc.target.Version, func(t *testing.T) {
			testEndpointRealityKeysAndDeployment(t, tc.target, tc.expectedField)
		})
	}
}

func testEndpointRealityKeysAndDeployment(t *testing.T, target render.Target, expectedField string) {
	t.Helper()
	s, srv := makeServer(t)
	admin := operatorClient()
	tenant := inviteClient(t, s, srv, "reality-reader")
	post := func(path string, body any) map[string]any {
		t.Helper()
		code, out, raw := req(t, admin, "POST", srv.URL+"/api/"+path, "", body)
		if code != 200 {
			t.Fatalf("POST %s failed (%d): %s", path, code, raw)
		}
		return out
	}
	if status, _, _ := req(t, tenant.c, "POST", srv.URL+"/api/managed-endpoints/reality-keys", tenant.csrf, nil); status != 403 {
		t.Fatalf("tenant reached the key generator: %d", status)
	}
	keys := post("managed-endpoints/reality-keys", nil)
	privateKey, publicKey, shortID := keys["privateKey"].(string), keys["publicKey"].(string), keys["shortId"].(string)
	host := domain.Host{ID: "host-reality", Name: "Host", Address: "127.0.0.1"}
	instance := domain.CoreInstance{ID: "core-reality", HostID: host.ID, AdapterID: target.AdapterID, Version: target.Version}
	endpoint := domain.ManagedEndpoint{
		ID: "reality-entry", InstanceID: instance.ID, Name: "Entry", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 1443, TLS: &domain.TLSOptions{
			Enabled: true, ServerName: "target.example", Fingerprint: "chrome", Reality: &domain.RealityOptions{PublicKey: publicKey, ShortID: shortID},
		}},
		Reality: &domain.ServerRealityOptions{PrivateKey: privateKey, HandshakeServer: "target.example", HandshakePort: 443, MaxTimeDifferenceMS: 60500, ServerNames: []string{"target.example"}, ShortIDs: []string{shortID}},
	}
	post("hosts", host)
	post("core-instances", instance)
	invalid := endpoint
	reality := *endpoint.Reality
	reality.MaxTimeDifferenceMS = -1
	invalid.Reality = &reality
	if code, _, _ := req(t, admin, "POST", srv.URL+"/api/managed-endpoints", "", invalid); code != 422 {
		t.Fatalf("negative REALITY clock tolerance returned %d", code)
	}
	post("managed-endpoints", endpoint)
	_, _, raw := req(t, admin, "GET", srv.URL+"/api/managed-endpoints/"+endpoint.ID, "", nil)
	if strings.Contains(raw, privateKey) {
		t.Fatal("endpoint summary exposed its private key")
	}
	programDraft := domain.ServerProgram{
		Instance: instance,
		Listener: endpoint,
		Principals: []domain.ServerPrincipal{{
			SubjectID: "reality-user", AccountID: "reality-account", RouteID: "reality-route",
			CredentialVersion: "v1", PolicyRevision: "v1", CycleID: "cycle-1",
			Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"},
			Action:     domain.ActionRef{Kind: "direct"},
		}},
	}
	post("server-deployments", httpapi.ServerDeployment{ID: "reality-draft", Name: "Draft", IR: domain.ServerDeploymentIR{TopologyRevision: "v1", Programs: []domain.ServerProgram{programDraft}}})
	var saved httpapi.ServerDeployment
	if err := s.Get("server-deployments", "reality-draft", &saved); err != nil {
		t.Fatal(err)
	}
	program := saved.IR.Programs[0]
	if len(saved.Diagnostics) != 0 || program.TLS == nil || program.TLS.Reality == nil || program.TLS.Reality.PrivateKey != privateKey {
		t.Fatal("endpoint REALITY credentials did not become a valid deployment snapshot")
	}
	if program.TLS.Reality.MaxTimeDifferenceMS != 60500 {
		t.Fatal("the saved listener clock tolerance did not reach the deployment")
	}
	path := srv.URL + "/api/server-deployments/" + saved.ID
	opened := openServerDraft(t, admin, path)
	validation := requireServerValidation(t, admin, path, opened["revisionToken"].(string))
	artifacts := validation["artifacts"].([]any)
	if validation["valid"] != true || len(artifacts) < 1 {
		t.Fatalf("saved REALITY deployment did not pass review: %#v", validation)
	}
	content, _ := artifacts[0].(map[string]any)["content"].(string)
	if !strings.Contains(content, expectedField) || strings.Contains(content, privateKey) {
		t.Fatal("the review did not retain the clock tolerance with the key redacted")
	}

	listenerURL := srv.URL + "/api/managed-endpoints/" + endpoint.ID
	code, openedEndpoint, _ := req(t, admin, "GET", listenerURL+"/reveal", "", nil)
	if code != 200 {
		t.Fatalf("open listener returned %d", code)
	}
	revision := openedEndpoint["revisionToken"].(string)
	endpoint.Reality.MaxTimeDifferenceMS = 0
	payload, err := json.Marshal(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	callUpdate := func(method, path, impact string) map[string]any {
		t.Helper()
		request, err := http.NewRequest(method, path, bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("If-Match", revision)
		request.Header.Set("X-Endpoint-Impact", impact)
		response, err := admin.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var result map[string]any
		if response.StatusCode != 200 || json.NewDecoder(response.Body).Decode(&result) != nil {
			t.Fatalf("%s %s returned %d", method, path, response.StatusCode)
		}
		return result
	}
	impact := callUpdate(http.MethodPost, listenerURL+"/impact", "")
	fields, _ := impact["changedFields"].([]any)
	if len(fields) != 1 || fields[0] != "REALITY 最大时差" {
		t.Fatalf("unexpected impact fields: %v", fields)
	}
	callUpdate(http.MethodPut, listenerURL, impact["reviewToken"].(string))
	var updated domain.ManagedEndpoint
	if err := s.Get("managed-endpoints", endpoint.ID, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Reality == nil || updated.Reality.MaxTimeDifferenceMS != 0 || updated.Reality.PrivateKey != privateKey {
		t.Fatal("clearing clock tolerance did not preserve listener key material")
	}

}

func TestListenerECHKeyGenerationRequiresOperator(t *testing.T) {
	storage, srv := makeServer(t)
	tenant := inviteClient(t, storage, srv, "ech-tenant")
	path := srv.URL + "/api/managed-endpoints/ech-keys"
	valid := map[string]string{"publicName": "public.example"}
	if code, _, _ := req(t, tenant.c, "POST", path, tenant.csrf, valid); code != 403 {
		t.Fatalf("tenant generated ECH keys: %d", code)
	}
	admin := operatorClient()
	if code, _, _ := req(t, admin, "POST", path, "", map[string]string{"publicName": "https://public.example"}); code != 422 {
		t.Fatalf("invalid public name was accepted: %d", code)
	}
	code, response, _ := req(t, admin, "POST", path, "", valid)
	key, _ := response["privateKey"].(string)
	config, _ := response["publicConfig"].(string)
	if code != 200 || !strings.HasPrefix(key, "-----BEGIN ECH KEYS-----") || !strings.HasPrefix(config, "-----BEGIN ECH CONFIGS-----") {
		t.Fatalf("generation did not return an ECH PEM pair: status %d", code)
	}
}
