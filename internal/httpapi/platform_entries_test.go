package httpapi_test

import (
	"encoding/json"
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
	if _, exists := preview["independentMetering"]; exists {
		t.Fatalf("unexpected legacy independentMetering field %v", preview["independentMetering"])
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
	grant.Connection.Password = "synthetic-entry-secret-v2"
	if code, _, raw = req(t, admin, "POST", path, "", grant); code != 201 {
		t.Fatalf("new credential %d %s", code, raw)
	}
	if code, _, raw = req(t, http.DefaultClient, "GET", feed, "", nil); code != 200 || !strings.Contains(raw, "synthetic-entry-secret-v2") || strings.Contains(raw, `"synthetic-entry-secret"`) {
		t.Fatalf("live feed did not adopt v2 or revived retired v1 secret: %d %s", code, raw)
	}
	grant.CredentialVersion = "v1"
	if code, _, raw = req(t, admin, "POST", path, "", grant); code != 409 {
		t.Fatalf("retired version reused %d %s", code, raw)
	}
}

func TestMePlatformEntriesPreservesEntitledEntriesWithAccurateStatus(t *testing.T) {
	f := newPathFixture(t)
	alice := inviteClient(t, f.s, f.srv, "me-entries-owner")
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-live", Name: "Live VLESS", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 12443},
	})
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-pending", Name: "Pending VLESS", InstanceID: "core-de", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 12444},
	})
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "pub-live", "name": "Live Route", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 12443,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-live"}},
	}, 200)
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "pub-pending", "name": "Pending Route", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 12444,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-pending"}},
	}, 200)
	for _, r := range []domain.Route{
		{ID: "pub-live", Name: "Live Route", UserIDs: []string{alice.id}},
		{ID: "pub-pending", Name: "Pending Route", UserIDs: []string{alice.id}},
		{ID: "manual-route", Name: "Manual Route", UserIDs: []string{alice.id}},
	} {
		if err := f.s.Put("routes", r.ID, r); err != nil {
			t.Fatal(err)
		}
	}
	liveEntry := f.call(t, "POST", "forwarding-paths/pub-live/principals", map[string]any{
		"accountId": alice.id, "credentialVersion": "v1",
	}, 201)["entryId"].(string)
	pendingEntry := f.call(t, "POST", "forwarding-paths/pub-pending/principals", map[string]any{
		"accountId": alice.id, "credentialVersion": "v1",
	}, 201)["entryId"].(string)

	// Deploy & observe only core-us so pub-live is effective while pub-pending remains pending-deployment.
	preview := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	f.call(t, "POST", "instance-deployments/deploy", map[string]any{
		"operationId":          "op-me-entries-1",
		"leaseSeconds":         600,
		"accessAllowed":        true,
		"quotaCertain":         true,
		"expectedFingerprints": map[string]string{"core-us": preview["fingerprint"].(string)},
	}, 200)
	f.observeCurrentDesired(t, "core-us")

	// Add a non-published manual entry, a revoked entry, and a per-output attributed grant.
	manualGrant := httpapi.PublicEntryGrant{ID: "ent-manual", UserID: alice.id, Name: "Manual Entry", RouteID: "manual-route", CredentialVersion: "v1", Connection: domain.Connection{Host: "127.0.0.1", Port: 1080, Protocol: "socks"}}
	revokedGrant := httpapi.PublicEntryGrant{ID: "ent-revoked", UserID: alice.id, Name: "Revoked Entry", RouteID: "manual-route", CredentialVersion: "v1", Revoked: true, Connection: manualGrant.Connection}
	attributedGrant := httpapi.PublicEntryGrant{ID: "og-reserved", UserID: alice.id, Name: "Attributed Entry", RouteID: "manual-route", OutputID: "out-1", CredentialVersion: "v1", Connection: manualGrant.Connection}
	for _, g := range []httpapi.PublicEntryGrant{manualGrant, revokedGrant, attributedGrant} {
		if err := f.s.TenantPut(alice.id, "platform-entries", g.ID, g); err != nil {
			t.Fatal(err)
		}
	}

	fetchEntries := func() map[string]map[string]any {
		t.Helper()
		resp, err := alice.c.Get(f.srv.URL + "/api/me/platform-entries")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("GET /api/me/platform-entries status %d", resp.StatusCode)
		}
		var list []map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
			t.Fatal(err)
		}
		byID := map[string]map[string]any{}
		for _, item := range list {
			byID[item["id"].(string)] = item
		}
		return byID
	}

	got := fetchEntries()
	if len(got) != 3 {
		t.Fatalf("expected 3 selectable entitled entries, got %d: %+v", len(got), got)
	}
	if got[liveEntry]["status"] != "effective" {
		t.Fatalf("live entry status = %v, want effective", got[liveEntry]["status"])
	}
	if got[pendingEntry]["status"] != "pending-deployment" {
		t.Fatalf("pending entry status = %v, want pending-deployment", got[pendingEntry]["status"])
	}
	if got["ent-manual"]["status"] != "configured-unverified" {
		t.Fatalf("manual entry status = %v, want configured-unverified", got["ent-manual"]["status"])
	}
	if _, exists := got["ent-revoked"]; exists {
		t.Fatal("revoked entry must not be returned")
	}
	if _, exists := got["og-reserved"]; exists {
		t.Fatal("per-output attributed grant must not be returned")
	}

	// Even when the account is temporarily suspended (overview.Status != "active"),
	// /api/me/platform-entries must still return entitled entries so profile editing
	// does not degrade to bare IDs ("入口暂不可用").
	f.call(t, "PUT", "users/"+alice.id+"/entitlement", map[string]any{"paused": true}, 200)
	gotSuspended := fetchEntries()
	if len(gotSuspended) != 3 || gotSuspended[liveEntry]["status"] != "effective" {
		t.Fatalf("entitled entries must remain visible when account status is inactive, got %+v", gotSuspended)
	}
}
