package httpapi_test

import (
	"net/http"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"strings"
	"testing"
)

func TestEntryAdministrationDoesNotReviveRetiredFeedCredentials(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "entry-owner")
	other := inviteClient(t, s, srv, "entry-other")
	admin := operatorClient()
	if err := s.Put("routes", "r", domain.Route{ID: "r", Name: "Entitled route", UserIDs: []string{user.id}}); err != nil {
		t.Fatal(err)
	}
	grant := httpapi.PublicEntryGrant{ID: "entry", Name: "User entry", RouteID: "r", CredentialVersion: "v1", Connection: domain.Connection{Host: "127.0.0.1", Port: 1080, Protocol: "socks", Username: "synthetic-user", Password: "synthetic-entry-secret"}, TransitCredentials: []httpapi.TransitCredentialBinding{{EndpointID: "transit-listener", Credential: domain.PrincipalCredential{UUID: "transit-only-secret"}, Action: domain.ActionRef{Kind: "direct"}}}}
	path := srv.URL + "/api/users/" + user.id + "/entries"
	if code, _, raw := req(t, admin, "POST", path, "", grant); code != 201 {
		t.Fatalf("grant %d %s", code, raw)
	}
	if code, _, raw := req(t, admin, "GET", path, "", nil); code != 200 || strings.Contains(raw, "synthetic-entry-secret") {
		t.Fatalf("summary %d %s", code, raw)
	}
	if code, _, raw := req(t, admin, "GET", path+"/entry/reveal", "", nil); code != 200 || !strings.Contains(raw, "synthetic-entry-secret") || strings.Contains(raw, "transit-only-secret") || strings.Contains(raw, "transitCredentials") {
		t.Fatalf("reveal %d %s", code, raw)
	}
	response, err := admin.Get(path + "/entry/reveal")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("credential reveal must prohibit caching")
	}
	if code, _, raw := req(t, other.c, "GET", path+"/entry/reveal", "", nil); code != 403 {
		t.Fatalf("unauthorized reveal %d %s", code, raw)
	}
	profile := httpapi.Profile{ID: "p", Name: "Platform profile", Target: render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, Mode: render.FullConfig, PlatformEntryIDs: []string{"entry"}, IR: domain.ClientProfileIR{SchemaVersion: "1.0", Endpoints: []domain.ClientEndpoint{{ID: "external", Name: "External", Origin: "imported", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.10", Port: 1080}}}, DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "entry"}}}
	if code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles", user.csrf, profile); code != 200 {
		t.Fatalf("profile %d %s", code, raw)
	}
	code, preview, raw := req(t, user.c, "POST", srv.URL+"/api/me/outputs/preview", user.csrf, map[string]string{"id": "o", "name": "Feed", "profileId": "p"})
	if code != 200 {
		t.Fatalf("mixed preview %d %s", code, raw)
	}
	eligibility := preview["independentMetering"].(map[string]any)
	if eligibility["required"] != false || eligibility["reason"] != "not_platform_only" {
		t.Fatalf("mixed eligibility %v", eligibility)
	}
	code, out, raw := req(t, user.c, "POST", srv.URL+"/api/me/outputs", user.csrf, map[string]string{"id": "o", "name": "Feed", "profileId": "p"})
	if code != 201 {
		t.Fatalf("output %d %s", code, raw)
	}
	feed := srv.URL + out["feedPath"].(string)
	if code, _, raw = req(t, http.DefaultClient, "GET", feed, "", nil); code != 200 {
		t.Fatalf("feed %d %s", code, raw)
	}
	if code, _, raw = req(t, admin, "DELETE", path+"/entry", "", nil); code != 200 {
		t.Fatalf("revoke %d %s", code, raw)
	}
	if code, _, _ = req(t, admin, "GET", path+"/entry/reveal", "", nil); code != http.StatusNotFound {
		t.Fatalf("revoked entry reveal returned %d", code)
	}
	if code, _, raw = req(t, http.DefaultClient, "GET", feed, "", nil); code == 200 {
		t.Fatalf("revoked credential served %s", raw)
	}
	if code, _, raw = req(t, admin, "POST", path, "", grant); code != 409 {
		t.Fatalf("revoked version reactivated %d %s", code, raw)
	}
	grant.CredentialVersion = "v2"
	if code, _, raw = req(t, admin, "POST", path, "", grant); code != 201 {
		t.Fatalf("new credential %d %s", code, raw)
	}
	if code, _, raw = req(t, http.DefaultClient, "GET", feed, "", nil); code == 200 {
		t.Fatalf("old frozen feed became valid %s", raw)
	}
	grant.CredentialVersion = "v1"
	if code, _, raw = req(t, admin, "POST", path, "", grant); code != 409 {
		t.Fatalf("retired version reused %d %s", code, raw)
	}
}
