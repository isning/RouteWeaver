package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestInviteBatchCreatesSeparateSingleUseInvitations(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	tenant := inviteClient(t, s, srv, "batch-invite-tenant")
	path := srv.URL + "/api/invites/batch"
	before, err := s.List("invites")
	if err != nil {
		t.Fatal(err)
	}
	if code, _, _ := req(t, tenant.c, "POST", path, tenant.csrf, map[string]any{"names": []string{"Unauthorized"}}); code != 403 {
		t.Fatalf("non-admin invitation generation: %d", code)
	}
	if code, _, _ := req(t, admin, "POST", path, "", map[string]any{"names": []string{"Valid", " "}}); code != 400 {
		t.Fatalf("invalid invitation batch: %d", code)
	}
	if after, err := s.List("invites"); err != nil || len(after) != len(before) {
		t.Fatalf("unsuccessful batch partially created invitations: %v", err)
	}
	code, response, _ := req(t, admin, "POST", path, "", map[string]any{"names": []string{"Alpha", "Beta"}, "expiresInHours": 12})
	rows, ok := response["invitations"].([]any)
	if code != 201 || !ok || len(rows) != 2 {
		t.Fatalf("batch creation failed: %d", code)
	}
	seen := map[string]bool{}
	for index, item := range rows {
		row := item.(map[string]any)
		name := []string{"Alpha", "Beta"}[index]
		token, _ := row["token"].(string)
		id, _ := row["id"].(string)
		if token == "" || seen[token] || id == "" || row["name"] != name || row["role"] != "user" {
			t.Fatal("batch response omitted or duplicated an invitation")
		}
		seen[token] = true
		var event map[string]any
		if err := s.Get("audit", "invite-"+id, &event); err != nil ||
			event["targetId"] != id || event["action"] != "invite.created" {
			t.Fatalf("invitation audit missing: %v", err)
		}
		accept := srv.URL + "/api/auth/accept-invite"
		payload := map[string]string{"token": token, "username": "batch-" + strings.ToLower(name), "password": "synthetic-test-password"}
		if code, _, _ := req(t, http.DefaultClient, "POST", accept, "", payload); code != 200 {
			t.Fatalf("redeem batch invitation: %d", code)
		}
		payload["username"] += "-duplicate"
		if code, _, _ := req(t, http.DefaultClient, "POST", accept, "", payload); code == 200 {
			t.Fatal("batch invitation was reusable")
		}
	}
}
