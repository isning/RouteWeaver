package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/pquerna/otp/totp"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/notifications"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
	"strings"
	"testing"
	"time"
)

func securityLogin(t *testing.T, srv *httptest.Server, name, password string) sessionClient {
	t.Helper()
	return securityLoginTOTP(t, srv, name, password, "")
}

func securityLoginTOTP(t *testing.T, srv *httptest.Server, name, password, code string) sessionClient {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	payload := map[string]string{"username": name, "password": password}
	if code != "" {
		payload["totp"] = code
	}
	status, v, raw := req(t, c, "POST", srv.URL+"/api/auth/login", "", payload)
	if status != 200 {
		t.Fatalf("login %d %s", status, raw)
	}
	return sessionClient{c, v["csrfToken"].(string), v["user"].(map[string]any)["id"].(string)}
}

func securitySessions(t *testing.T, srv *httptest.Server, u sessionClient) []store.SessionView {
	t.Helper()
	code, _, raw := req(t, u.c, "GET", srv.URL+"/api/auth/sessions", "", nil)
	if code != 200 {
		t.Fatalf("sessions %d %s", code, raw)
	}
	var v []store.SessionView
	if e := json.Unmarshal([]byte(raw), &v); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(raw, "digest") || strings.Contains(raw, "csrfToken") || strings.Contains(raw, "accountId") {
		t.Fatal("session secrets exposed")
	}
	return v
}

func TestAccountSecurityHTTPRotationCSRFAndOwnership(t *testing.T) {
	s, srv := makeServer(t)
	u := inviteClient(t, s, srv, "security-http")
	other := inviteClient(t, s, srv, "unrelated-http")
	old := securityLogin(t, srv, "security-http", "synthetic-test-password")
	entries := securitySessions(t, srv, u)
	if len(entries) != 2 {
		t.Fatal(entries)
	}
	otherEntries := securitySessions(t, srv, other)
	code, _, raw := req(t, u.c, "DELETE", srv.URL+"/api/auth/sessions/"+otherEntries[0].ID, u.csrf, nil)
	if code != 404 {
		t.Fatalf("cross-owner revoke %d %s", code, raw)
	}
	payload := map[string]string{"currentPassword": "synthetic-test-password", "newPassword": "synthetic-changed-password"}
	code, _, _ = req(t, u.c, "POST", srv.URL+"/api/auth/password", "", payload)
	if code != 403 {
		t.Fatalf("missing CSRF accepted: %d", code)
	}
	payload["currentPassword"] = "wrong-password"
	code, _, _ = req(t, u.c, "POST", srv.URL+"/api/auth/password", u.csrf, payload)
	if code != 403 {
		t.Fatalf("wrong password %d", code)
	}
	payload["currentPassword"] = "synthetic-test-password"
	code, out, raw := req(t, u.c, "POST", srv.URL+"/api/auth/password", u.csrf, payload)
	if code != 200 {
		t.Fatalf("change %d %s", code, raw)
	}
	rotated := out["csrfToken"].(string)
	if rotated == u.csrf {
		t.Fatal("CSRF not rotated")
	}
	if code, _, _ = req(t, old.c, "GET", srv.URL+"/api/auth/me", "", nil); code != 401 {
		t.Fatalf("old session survived: %d", code)
	}
	if code, _, _ = req(t, u.c, "POST", srv.URL+"/api/auth/logout", u.csrf, nil); code != 403 {
		t.Fatal("old CSRF accepted")
	}
	u.csrf = rotated
	entries = securitySessions(t, srv, u)
	if len(entries) != 1 || !entries[0].Current {
		t.Fatal(entries)
	}
	code, out, raw = req(t, u.c, "DELETE", srv.URL+"/api/auth/sessions/"+entries[0].ID, u.csrf, nil)
	if code != 200 || out["current"] != true {
		t.Fatalf("own revoke %d %s", code, raw)
	}
	if code, _, _ = req(t, u.c, "GET", srv.URL+"/api/auth/me", "", nil); code != 401 {
		t.Fatal("current session not revoked")
	}
	if code, _, _ = req(t, other.c, "GET", srv.URL+"/api/auth/me", "", nil); code != 200 {
		t.Fatal("other account affected")
	}
}

func TestAllUserMFAAndSelfServiceProfileHTTP(t *testing.T) {
	s, srv := makeServer(t)
	u := inviteClient(t, s, srv, "member-one")
	_ = inviteClient(t, s, srv, "taken-handle")

	// 1. Display-name update requires zero password friction and syncs accounts + users.
	code, out, raw := req(t, u.c, "POST", srv.URL+"/api/auth/profile", u.csrf, map[string]string{
		"name":     "Member Renamed",
		"username": "member-one",
	})
	if code != 200 {
		t.Fatalf("display name update %d %s", code, raw)
	}
	if out["user"].(map[string]any)["name"] != "Member Renamed" {
		t.Fatalf("unexpected user response %v", out)
	}
	var syncedUser domain.User
	if err := s.Get("users", u.id, &syncedUser); err != nil || syncedUser.Name != "Member Renamed" {
		t.Fatalf("users record not synced: %v %+v", err, syncedUser)
	}

	// 2. Changing username requires password verification and enforces uniqueness.
	code, _, _ = req(t, u.c, "POST", srv.URL+"/api/auth/profile", u.csrf, map[string]string{
		"name":     "Member Renamed",
		"username": "member-two",
	})
	if code != 403 {
		t.Fatalf("username change without password returned %d, want 403", code)
	}
	code, _, raw = req(t, u.c, "POST", srv.URL+"/api/auth/profile", u.csrf, map[string]string{
		"name":            "Member Renamed",
		"username":        "taken-handle",
		"currentPassword": "synthetic-test-password",
	})
	if code != 409 {
		t.Fatalf("username collision returned %d %s, want 409", code, raw)
	}
	code, out, raw = req(t, u.c, "POST", srv.URL+"/api/auth/profile", u.csrf, map[string]string{
		"name":            "Member Renamed",
		"username":        "member-two",
		"currentPassword": "synthetic-test-password",
	})
	if code != 200 || out["user"].(map[string]any)["username"] != "member-two" {
		t.Fatalf("username rename %d %s", code, raw)
	}
	// Old username must no longer log in; new username must succeed.
	if status, _, _ := req(t, http.DefaultClient, "POST", srv.URL+"/api/auth/login", "", map[string]string{"username": "member-one", "password": "synthetic-test-password"}); status != 401 {
		t.Fatalf("old username still authenticated: %d", status)
	}
	u = securityLogin(t, srv, "member-two", "synthetic-test-password")

	// 3. Ordinary (non-admin) user can enroll, verify, and disable TOTP 2FA.
	code, setupOut, raw := req(t, u.c, "POST", srv.URL+"/api/auth/mfa/setup", u.csrf, map[string]string{"password": "synthetic-test-password"})
	if code != 200 {
		t.Fatalf("ordinary user MFA setup %d %s", code, raw)
	}
	secret := setupOut["secret"].(string)
	totpNow, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	code, enableOut, raw := req(t, u.c, "POST", srv.URL+"/api/auth/mfa/enable", u.csrf, map[string]string{"code": totpNow})
	if code != 200 || enableOut["user"].(map[string]any)["mfaEnabled"] != true {
		t.Fatalf("ordinary user MFA enable %d %s", code, raw)
	}
	u.csrf = enableOut["csrfToken"].(string)

	// Rewind LastTOTPStep slightly in fixture store so we can generate a fresh step code immediately without sleeping 30s.
	var acct store.Account
	if err := s.Get("accounts", u.id, &acct); err != nil {
		t.Fatal(err)
	}
	acct.LastTOTPStep -= 2
	if err := s.Put("accounts", u.id, acct); err != nil {
		t.Fatal(err)
	}
	freshCode, _ := totp.GenerateCode(secret, time.Now())

	// Username change while 2FA is enabled requires TOTP.
	if status, _, _ := req(t, u.c, "POST", srv.URL+"/api/auth/profile", u.csrf, map[string]string{
		"name":            "Member MFA",
		"username":        "member-three",
		"currentPassword": "synthetic-test-password",
	}); status != 403 {
		t.Fatalf("MFA-protected username change without TOTP returned %d", status)
	}
	code, disableOut, raw := req(t, u.c, "POST", srv.URL+"/api/auth/mfa/disable", u.csrf, map[string]string{
		"currentPassword": "synthetic-test-password",
		"totp":            freshCode,
	})
	if code != 200 || disableOut["user"].(map[string]any)["mfaEnabled"] != false {
		t.Fatalf("MFA disable %d %s", code, raw)
	}
	// Password-only login works again after disabling 2FA.
	_ = securityLogin(t, srv, "member-two", "synthetic-test-password")
}

func TestAdminAccountCreateDisableResetAndCompleteDeletionHTTP(t *testing.T) {
	s, srv := makeServer(t)
	if e := s.EnsureAdmin("security-admin", "synthetic-admin-password"); e != nil {
		t.Fatal(e)
	}
	admin := securityLogin(t, srv, "security-admin", "synthetic-admin-password")

	// Direct account creation via POST /api/admin/accounts.
	status, created, raw := req(t, admin.c, "POST", srv.URL+"/api/admin/accounts", admin.csrf, map[string]any{
		"name":                   "Managed Account",
		"username":               "managed-account",
		"password":               "synthetic-test-password",
		"role":                   "user",
		"passwordChangeRequired": false,
	})
	if status != 201 {
		t.Fatalf("admin create account %d %s", status, raw)
	}
	if dupStatus, _, _ := req(t, admin.c, "POST", srv.URL+"/api/admin/accounts", admin.csrf, map[string]any{
		"name":     "Duplicate",
		"username": "managed-account",
		"password": "synthetic-test-password",
		"role":     "user",
	}); dupStatus != 409 {
		t.Fatalf("duplicate username returned %d, want 409", dupStatus)
	}
	u := securityLogin(t, srv, "managed-account", "synthetic-test-password")
	if u.id != created["id"].(string) {
		t.Fatalf("created id mismatch: %s vs %v", u.id, created["id"])
	}

	profile := templateTestProfile("account-feed", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion})
	if status, _, raw := req(t, u.c, "POST", srv.URL+"/api/me/profiles", u.csrf, profile); status != 200 {
		t.Fatalf("prepare profile: %d %s", status, raw)
	}
	status, output, raw := req(t, u.c, "POST", srv.URL+"/api/me/outputs", u.csrf, map[string]string{"id": "account-feed", "name": "Account feed", "profileId": profile.ID})
	if status != 201 {
		t.Fatalf("prepare feed: %d %s", status, raw)
	}
	feed := srv.URL + output["feedPath"].(string)
	if status, _, raw := req(t, http.DefaultClient, "GET", feed, "", nil); status != 200 {
		t.Fatalf("initial feed: %d %s", status, raw)
	}

	// Seed dependent group membership, notification event/inbox, and forwarding-path principal + transit connector.
	if err := s.Put("user-groups", "vip-group", service.Group{ID: "vip-group", Name: "VIP", MemberIDs: []string{admin.id, u.id}}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateNotifications(func(st *notifications.State) error {
		st.Events["ev-purge-1"] = notifications.Event{EventID: "ev-purge-1", Kind: "security", RecipientID: u.id, Title: "Notice", Body: "Hello", CreatedAt: time.Now().UTC()}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	fp := domain.ForwardingPath{
		ID:       "fp-purge-test",
		Name:     "Purge Test Route",
		Enabled:  true,
		Exposure: domain.ForwardingPathExposurePublic,
		Hops: []domain.ForwardingPathHop{
			{
				Kind:       domain.PublishedHopManaged,
				EndpointID: "ep-entry-1",
				Principals: []domain.ServerPrincipal{
					{SubjectID: "sub_target", AccountID: u.id, RouteID: "fp-purge-test", CredentialVersion: "v1", Action: domain.ActionRef{Kind: "forward", Ref: "transit_sub_target_ep-exit-1"}},
					{SubjectID: "sub_keep", AccountID: admin.id, RouteID: "fp-purge-test", CredentialVersion: "v1", Action: domain.ActionRef{Kind: "direct"}},
				},
				Connectors: []domain.ServerConnector{
					{ID: "transit_sub_target_ep-exit-1", Connection: domain.Connection{Protocol: "vless", Host: "198.51.100.10", Port: 443}},
				},
			},
		},
	}
	if err := s.Put("forwarding-paths", fp.ID, fp); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("published-routes", fp.ID, fp.ToPublishedRoute()); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("issued-principal-credentials", "inst-1:cred-target", "sub_target"); err != nil {
		t.Fatal(err)
	}

	action := func(target, kind string, more map[string]string) (int, map[string]any, string) {
		in := map[string]string{"action": kind, "currentPassword": "synthetic-admin-password", "reason": "Synthetic security test"}
		for k, v := range more {
			in[k] = v
		}
		return req(t, admin.c, "POST", srv.URL+"/api/admin/accounts/"+target+"/security", admin.csrf, in)
	}
	if code, _, raw := action(admin.id, "disable", nil); code != 409 {
		t.Fatalf("self disable %d %s", code, raw)
	}
	if code, _, raw := action(admin.id, "delete", nil); code != 409 {
		t.Fatalf("self delete %d %s", code, raw)
	}
	h := httpapi.New(s, render.Default(), validationTestToken, "")
	r := httptest.NewRequest("POST", "/api/admin/accounts/"+u.id+"/security", strings.NewReader(`{}`))
	r.Header.Set("Authorization", "Bearer "+validationTestToken)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("operator bearer bypassed browser reauthentication")
	}
	if code, _, raw := action(u.id, "disable", nil); code != 200 {
		t.Fatalf("disable %d %s", code, raw)
	}
	if code, _, _ := req(t, u.c, "GET", srv.URL+"/api/auth/me", "", nil); code != 401 {
		t.Fatal("disabled session survived")
	}
	if status, _, raw := req(t, http.DefaultClient, "GET", feed, "", nil); status != 403 {
		t.Fatalf("disabled feed: %d %s", status, raw)
	}
	policy, e := s.EffectivePolicy(u.id, time.Now())
	if e != nil || policy.Status == "active" {
		t.Fatalf("disabled account delivery policy %v %v", policy, e)
	}
	if code, _, raw := action(u.id, "enable", nil); code != 200 {
		t.Fatalf("enable %d %s", code, raw)
	}
	if code, _, raw := action(u.id, "reset-password", map[string]string{"newPassword": "synthetic-temporary-password"}); code != 200 {
		t.Fatalf("reset %d %s", code, raw)
	}
	u = securityLogin(t, srv, "managed-account", "synthetic-temporary-password")
	if code, _, _ := req(t, u.c, "GET", srv.URL+"/api/me/profiles", "", nil); code != 403 {
		t.Fatal("temporary password gained normal access")
	}
	if code, _, raw := req(t, u.c, "POST", srv.URL+"/api/auth/password", u.csrf, map[string]string{"currentPassword": "synthetic-temporary-password", "newPassword": "synthetic-final-password"}); code != 200 {
		t.Fatalf("required password change failed %d %s", code, raw)
	}
	if code, _, _ := req(t, u.c, "GET", srv.URL+"/api/me/profiles", "", nil); code != 200 {
		t.Fatal("password change did not restore access")
	}

	// Verify pre-existing retired accounts can ALSO be completely deleted (no permanent tombstones).
	var legacyRetired store.Account
	if err := s.Get("accounts", u.id, &legacyRetired); err != nil {
		t.Fatal(err)
	}
	legacyRetired.Retired = true
	if err := s.Put("accounts", u.id, legacyRetired); err != nil {
		t.Fatal(err)
	}
	// Quota-only purge endpoint must refuse to delete a login account without step-up auth.
	if code, _, _ := req(t, admin.c, "POST", srv.URL+"/api/admin/users/"+u.id+"/purge", admin.csrf, map[string]string{}); code != 409 {
		t.Fatalf("quota purge allowed login account deletion: %d", code)
	}

	if code, delOut, raw := action(u.id, "delete", nil); code != 200 || delOut["deleted"] != true {
		t.Fatalf("complete account delete %d %s", code, raw)
	}
	if status, _, raw := req(t, http.DefaultClient, "GET", feed, "", nil); status != 404 {
		t.Fatalf("deleted feed expected 404, got %d %s", status, raw)
	}
	var deletedAcct store.Account
	if err := s.Get("accounts", u.id, &deletedAcct); err != store.ErrNotFound {
		t.Fatalf("account record survived delete: %v", err)
	}
	var deletedUser domain.User
	if err := s.Get("users", u.id, &deletedUser); err != store.ErrNotFound {
		t.Fatalf("user record survived delete: %v", err)
	}
	var updatedGroup service.Group
	if err := s.Get("user-groups", "vip-group", &updatedGroup); err != nil || len(updatedGroup.MemberIDs) != 1 || updatedGroup.MemberIDs[0] != admin.id {
		t.Fatalf("group membership not cleaned: %v %+v", err, updatedGroup)
	}
	var updatedFP domain.ForwardingPath
	if err := s.Get("forwarding-paths", fp.ID, &updatedFP); err != nil {
		t.Fatal(err)
	}
	if len(updatedFP.Hops[0].Principals) != 1 || updatedFP.Hops[0].Principals[0].AccountID != admin.id || len(updatedFP.Hops[0].Connectors) != 0 {
		t.Fatalf("forwarding-path principal/transit not stripped: %+v", updatedFP.Hops[0])
	}
	var issuedSub string
	if err := s.Get("issued-principal-credentials", "inst-1:cred-target", &issuedSub); err != store.ErrNotFound {
		t.Fatalf("issued-principal-credentials survived delete: %v %q", err, issuedSub)
	}
	// Username is released and reusable after complete deletion.
	if status, _, raw := req(t, admin.c, "POST", srv.URL+"/api/admin/accounts", admin.csrf, map[string]any{
		"name":     "Reused Username",
		"username": "managed-account",
		"password": "synthetic-test-password",
		"role":     "user",
	}); status != 201 {
		t.Fatalf("reusing username after complete delete failed: %d %s", status, raw)
	}

	// Standalone quota-only user purge cleans dependent entitlements and preserves backup integrity.
	if err := s.Put("users", "quota-only-1", domain.User{ID: "quota-only-1", Name: "Quota Only", Enabled: true, QuotaBytes: 1024}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("entitlements", "quota-only-1", service.Entitlement{UserID: "quota-only-1"}); err != nil {
		t.Fatal(err)
	}
	if code, _, raw := req(t, admin.c, "POST", srv.URL+"/api/admin/users/quota-only-1/purge", admin.csrf, map[string]string{}); code != 200 {
		t.Fatalf("purge quota user %d %s", code, raw)
	}
	if err := s.Get("users", "quota-only-1", &deletedUser); err != store.ErrNotFound {
		t.Fatalf("quota-only user survived purge: %v", err)
	}

	// Export and restore into a fresh store to prove all bidirectional backup relationship invariants hold after purge.
	snap, err := s.ExportSnapshot(context.Background())
	if err != nil {
		t.Fatalf("export after purge: %v", err)
	}
	restoreStore, err := store.Open(filepath.Join(t.TempDir(), "restored.db"), bytes.Repeat([]byte{42}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer restoreStore.Close()
	if err := restoreStore.ImportSnapshot(context.Background(), snap); err != nil {
		t.Fatalf("backup relationship invariant broken after purge: %v", err)
	}
}
