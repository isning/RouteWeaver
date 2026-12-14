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

func userCreationRequest(t *testing.T, base string, input any, conditions ...string) *http.Request {
	t.Helper()
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	r, err := http.NewRequest(http.MethodPost, base+"/api/users", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	for _, condition := range conditions {
		r.Header.Add("If-None-Match", condition)
	}
	return r
}

func TestUserGuardedCreationKeepsAuthenticationAdminAndMutationGuards(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "user-create-authority")
	input := domain.User{ID: "protected", Name: "Protected", Enabled: true}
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
			request := userCreationRequest(t, srv.URL, input, "*")
			request.Header.Set("X-CSRF-Token", test.csrf)
			if test.origin != "" {
				request.Header.Set("Origin", test.origin)
			}
			if code, _, raw := sendUserCreation(t, test.client, request); code != test.status {
				t.Fatalf("guarded create authority: %d %s", code, raw)
			}
		})
	}
	var saved domain.User
	if err := s.Get("users", input.ID, &saved); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unauthorized request created user: %v", err)
	}
}

func TestUserGuardedCreationStorageFailureIsNotReportedAsValidation(t *testing.T) {
	s, srv := makeServer(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	input := domain.User{ID: "unavailable", Name: "Unavailable", Enabled: true}
	code, body, raw := sendUserCreation(t, operatorClient(), userCreationRequest(t, srv.URL, input, "*"))
	if code != http.StatusInternalServerError || body["code"] != nil {
		t.Fatalf("storage failure mislabeled as a safe rejection: %d %s", code, raw)
	}
}

func sendUserCreation(t *testing.T, client *http.Client, request *http.Request) (int, map[string]any, string) {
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
		t.Fatal("user creation response was not a JSON object")
	}
	return response.StatusCode, value, string(body)
}
