package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"

	"routeweaver/internal/domain"
)

func createCollectionWithCondition(t *testing.T, owner sessionClient, base string, value any, conditions ...string) (int, map[string]any, string) {
	t.Helper()
	code, out, body, err := requestCollectionCreation(owner, "POST", base+"/api/me/collections", value, conditions...)
	if err != nil {
		t.Fatal(err)
	}
	return code, out, body
}

func requestCollectionCreation(owner sessionClient, method, url string, value any, conditions ...string) (int, map[string]any, string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return 0, nil, "", err
	}
	request, err := http.NewRequest(method, url, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, "", err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CSRF-Token", owner.csrf)
	for _, condition := range conditions {
		request.Header.Add("If-None-Match", condition)
	}
	response, err := owner.c.Do(request)
	if err != nil {
		return 0, nil, "", err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return response.StatusCode, nil, string(body), err
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return response.StatusCode, nil, string(body), fmt.Errorf("collection response: %s: %w", body, err)
	}
	return response.StatusCode, out, string(body), nil
}

func TestCollectionGuardedCreationDoesNotBypassRequestSecurity(t *testing.T) {
	s, srv := makeServer(t)
	owner := inviteClient(t, s, srv, "collection-create-security")
	input := domain.Collection{ID: "secure", Name: "Secure", Sources: []domain.CollectionSource{}, Steps: []domain.ProcessingStep{}}
	for _, test := range []struct {
		client sessionClient
		input  any
		code   int
	}{
		{sessionClient{c: http.DefaultClient}, input, 401},
		{sessionClient{c: owner.c}, input, 403},
		{owner, domain.Collection{ID: "secure", OwnerID: "another-owner"}, 403},
		{owner, map[string]any{"id": "secure", "name": "Secure", "unknown": true}, 400},
	} {
		code, _, body := createCollectionWithCondition(t, test.client, srv.URL, test.input, "*")
		if code != test.code {
			t.Fatalf("guarded request security: want %d, got %d %s", test.code, code, body)
		}
	}
	if code, _, body := req(t, owner.c, "GET", srv.URL+"/api/me/collections/secure", "", nil); code != 404 {
		t.Fatalf("rejected request persisted recipe: %d %s", code, body)
	}
}
