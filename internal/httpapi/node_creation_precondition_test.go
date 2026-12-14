package httpapi_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"routeweaver/internal/domain"
	"routeweaver/internal/store"
	"testing"
)

func nodeCreationRequest(t *testing.T, base string, input any, conditions ...string) *http.Request {
	t.Helper()
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	r, err := http.NewRequest(http.MethodPost, base+"/api/nodes", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	for _, condition := range conditions {
		r.Header.Add("If-None-Match", condition)
	}
	return r
}

func sendNodeCreation(t *testing.T, client *http.Client, request *http.Request) (int, map[string]any, string) {
	t.Helper()
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatal("node creation response was not a JSON object")
	}
	return response.StatusCode, value, string(body)
}

func TestNodeGuardedCreationStorageFailureIsNotValidation(t *testing.T) {
	s, srv := makeServer(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	input := domain.Node{ID: "unavailable", Name: "Unavailable", Host: "endpoint.invalid", Port: 1080, Protocol: "socks"}
	code, body, _ := sendNodeCreation(t, operatorClient(), nodeCreationRequest(t, srv.URL, input, "*"))
	if code != http.StatusInternalServerError || body["code"] != nil {
		t.Fatalf("storage failure mislabeled as safe rejection: %d", code)
	}
}

func TestNodeGuardedCreationKeepsAuthenticationAdminAndMutationGuards(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "node-create-authority")
	input := domain.Node{ID: "protected", Name: "Protected", Host: "endpoint.invalid", Port: 1080, Protocol: "socks"}
	for _, test := range []struct {
		name   string
		client *http.Client
		csrf   string
		origin string
		status int
	}{
		{"anonymous", http.DefaultClient, "", "", http.StatusUnauthorized},
		{"tenant missing csrf", user.c, "", "", http.StatusForbidden},
		{"tenant with csrf", user.c, user.csrf, "", http.StatusForbidden},
		{"foreign origin", operatorClient(), "", "https://foreign.example", http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := nodeCreationRequest(t, srv.URL, input, "*")
			request.Header.Set("X-CSRF-Token", test.csrf)
			if test.origin != "" {
				request.Header.Set("Origin", test.origin)
			}
			if code, _, raw := sendNodeCreation(t, test.client, request); code != test.status {
				t.Fatalf("guarded create authority: %d %s", code, raw)
			}
		})
	}
	var saved domain.Node
	if err := s.Get("nodes", input.ID, &saved); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unauthorized request created node: %v", err)
	}
}
