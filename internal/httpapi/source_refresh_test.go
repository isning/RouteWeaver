package httpapi_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"routeweaver/internal/render"
)

func sourceSnapshotID(t *testing.T, source map[string]any) string {
	t.Helper()
	snapshot, ok := source["snapshot"].(map[string]any)
	if !ok {
		t.Fatalf("missing accepted snapshot: %+v", source)
	}
	return snapshot["snapshotId"].(string)
}

func TestAutomaticSourceUpdateRequiresExplicitIdentityResolution(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "identity-resolution")
	path := srv.URL + "/api/me/sources/identity-source"
	source := map[string]any{"id": "identity-source", "applyMode": "auto", "name": "Airport", "kind": "text", "format": "uri-list", "enabled": true, "content": "socks5://first:old-one@proxy.example:1080#One\nsocks5://second:old-two@proxy.example:1080#Two"}
	status, accepted, raw := req(t, user.c, "POST", srv.URL+"/api/me/sources", user.csrf, source)
	if status != 200 {
		t.Fatal(raw)
	}
	oldSnapshot := accepted["snapshot"].(map[string]any)
	oldEndpoints := oldSnapshot["endpoints"].([]any)
	oldIDs := []string{oldEndpoints[0].(map[string]any)["id"].(string), oldEndpoints[1].(map[string]any)["id"].(string)}
	source["revision"] = accepted["revision"]
	source["content"] = "socks5://third:new-one@proxy.example:1080#One\nsocks5://fourth:new-two@proxy.example:1080#Two\nsocks5://fifth:new-three@proxy.example:1080#Three"
	status, pending, raw := req(t, user.c, "PUT", path, user.csrf, source)
	if status != 200 {
		t.Fatal(raw)
	}
	candidate := pending["candidate"].(map[string]any)
	conflicts := candidate["identityConflicts"].([]any)
	if len(conflicts) != 1 || pending["refreshStatus"] != "review-required" {
		t.Fatalf("ambiguous auto update was not held for review: %s", raw)
	}
	if strings.Contains(raw, "old-one") || strings.Contains(raw, "new-one") {
		t.Fatalf("candidate summary exposed credentials: %s", raw)
	}
	group := conflicts[0].(map[string]any)
	previous, incoming := group["previous"].([]any), group["incoming"].([]any)
	if len(previous) != 2 || len(incoming) != 3 {
		t.Fatalf("unexpected identity options: %s", raw)
	}
	mapIDs := map[string]string{incoming[0].(map[string]any)["id"].(string): oldIDs[1], incoming[1].(map[string]any)["id"].(string): oldIDs[0], incoming[2].(map[string]any)["id"].(string): ""}
	decision := map[string]any{"candidateId": candidate["id"], "sourceRevision": pending["revision"], "identityMapping": mapIDs}
	invalid := map[string]any{"candidateId": candidate["id"], "sourceRevision": pending["revision"], "identityMapping": map[string]string{incoming[0].(map[string]any)["id"].(string): oldIDs[0], incoming[1].(map[string]any)["id"].(string): oldIDs[0], incoming[2].(map[string]any)["id"].(string): ""}}
	status, _, _ = req(t, user.c, "POST", path+"/candidate/accept", user.csrf, invalid)
	if status != http.StatusBadRequest {
		t.Fatalf("duplicate identity mapping should be rejected, got %d", status)
	}
	status, resolved, raw := req(t, user.c, "POST", path+"/candidate/accept", user.csrf, decision)
	if status != 200 {
		t.Fatal(raw)
	}
	resolvedEndpoints := resolved["snapshot"].(map[string]any)["endpoints"].([]any)
	if resolvedEndpoints[0].(map[string]any)["id"] != oldIDs[1] || resolvedEndpoints[1].(map[string]any)["id"] != oldIDs[0] || resolvedEndpoints[2].(map[string]any)["id"] == oldIDs[0] || resolvedEndpoints[2].(map[string]any)["id"] == oldIDs[1] {
		t.Fatalf("explicit identity mapping was not applied: %s", raw)
	}
}
func TestSourceRefreshMaterialCandidateRequiresExactAcceptance(t *testing.T) {
	s, srv := makeServer(t)
	alice := inviteClient(t, s, srv, "candidate-alice")
	bob := inviteClient(t, s, srv, "candidate-bob")
	source := map[string]any{"id": "candidate-source", "applyMode": "manual", "name": "My airport", "kind": "text", "format": "uri-list", "enabled": true, "content": "socks5://user:first-secret@one.example:1080#One\nsocks5://two.example:1080#Two"}
	status, accepted, raw := req(t, alice.c, "POST", srv.URL+"/api/me/sources", alice.csrf, source)
	if status != 200 {
		t.Fatal(raw)
	}
	first := sourceSnapshotID(t, accepted)
	source["content"] = "socks5://user:rotated-secret@one.example:1080#Renamed"
	status, pending, raw := req(t, alice.c, "PUT", srv.URL+"/api/me/sources/candidate-source", alice.csrf, source)
	if status != 200 {
		t.Fatalf("candidate preparation: %d %s", status, raw)
	}
	candidate, ok := pending["candidate"].(map[string]any)
	if !ok {
		t.Fatalf("material update replaced accepted snapshot without review: %s", raw)
	}
	if sourceSnapshotID(t, pending) != first {
		t.Fatal("accepted snapshot changed before acceptance")
	}
	if strings.Contains(raw, "rotated-secret") || strings.Contains(raw, "first-secret") {
		t.Fatal("candidate summary leaked credentials")
	}
	changes := candidate["diff"].(map[string]any)["connectionChanged"].([]any)
	if len(changes) != 1 {
		t.Fatalf("missing credential-change row: %s", raw)
	}
	connection := changes[0].(map[string]any)
	if connection["beforeConnection"] != "socks one.example:1080" || connection["afterConnection"] != "socks one.example:1080" {
		t.Fatalf("credential-only change must keep safe endpoint context: %s", raw)
	}
	decision := map[string]any{"candidateId": candidate["id"], "sourceRevision": pending["revision"]}
	status, _, raw = req(t, bob.c, "POST", srv.URL+"/api/me/sources/candidate-source/candidate/accept", bob.csrf, decision)
	if status != 404 {
		t.Fatalf("cross-owner candidate action: %d %s", status, raw)
	}
	status, updated, raw := req(t, alice.c, "POST", srv.URL+"/api/me/sources/candidate-source/candidate/accept", alice.csrf, decision)
	if status != 200 || updated["candidate"] != nil || sourceSnapshotID(t, updated) == first {
		t.Fatalf("accept failed: %d %s", status, raw)
	}
	status, _, _ = req(t, alice.c, "POST", srv.URL+"/api/me/sources/candidate-source/candidate/accept", alice.csrf, decision)
	if status != 409 {
		t.Fatalf("replayed acceptance should be stale, got %d", status)
	}
	status, _, raw = req(t, alice.c, "GET", srv.URL+"/api/me/sources/candidate-source/reveal", "", nil)
	if status != 200 || !strings.Contains(raw, "rotated-secret") {
		t.Fatal("accepted owner-private credential unavailable")
	}
	var private map[string]any
	if err := s.TenantGet(alice.id, "sources", "candidate-source", &private); err != nil {
		t.Fatal(err)
	}
	if _, err := json.Marshal(private); err != nil {
		t.Fatal(err)
	}
}

func TestSourceRefreshReportsOpenVPNEndpointOptionChanges(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "openvpn-source-user")
	config := func(mtu int) string {
		return fmt.Sprintf(`{"outbounds":[{"type":"direct","tag":"rw-direct"}],"endpoints":[{"type":"openvpn-client","tag":"VPN","server":"vpn.example","server_port":1194,"mode":"tls","mtu":%d,"tls":{"server_name":"vpn.example","peer_fingerprint":["aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"]}}]}`, mtu)
	}
	source := map[string]any{"id": "openvpn-source", "name": "OpenVPN", "kind": "text", "format": "sing-box", "applyMode": "manual", "enabled": true, "content": config(1400)}
	status, accepted, raw := req(t, user.c, "POST", srv.URL+"/api/me/sources", user.csrf, source)
	if status != 200 {
		t.Fatalf("create OpenVPN source: %d %s", status, raw)
	}
	endpoint := accepted["snapshot"].(map[string]any)["endpoints"].([]any)[0].(map[string]any)
	endpointID := endpoint["id"]
	source["content"] = config(1300)
	status, pending, raw := req(t, user.c, "PUT", srv.URL+"/api/me/sources/openvpn-source", user.csrf, source)
	if status != 200 {
		t.Fatalf("prepare OpenVPN settings update: %d %s", status, raw)
	}
	candidate := pending["candidate"].(map[string]any)
	if pending["snapshot"].(map[string]any)["endpoints"].([]any)[0].(map[string]any)["id"] != endpointID {
		t.Fatal("OpenVPN settings change must retain the endpoint identity")
	}
	changes := candidate["diff"].(map[string]any)["connectionChanged"].([]any)
	if len(changes) != 1 || !slices.Contains(changes[0].(map[string]any)["fields"].([]any), "openVpn") {
		t.Fatalf("OpenVPN setting change was hidden from source review: %s", raw)
	}
}

func TestSourceRefreshUnchangedKeepsSnapshotAndHarmlessRenamePreservesIdentity(t *testing.T) {
	s, srv := makeServer(t)
	a := inviteClient(t, s, srv, "quiet-refresh")
	source := map[string]any{"id": "quiet", "name": "Airport", "kind": "text", "content": "socks5://one.example:1080#One", "enabled": true}
	status, initial, raw := req(t, a.c, "POST", srv.URL+"/api/me/sources", a.csrf, source)
	if status != 200 {
		t.Fatal(raw)
	}
	snapshot := sourceSnapshotID(t, initial)
	status, next, raw := req(t, a.c, "POST", srv.URL+"/api/me/sources/quiet/refresh", a.csrf, map[string]any{})
	if status != 200 || next["candidate"] != nil || sourceSnapshotID(t, next) != snapshot || next["refreshStatus"] != "unchanged" {
		t.Fatalf("unchanged fetch should preserve identity without review: %d %s", status, raw)
	}
	endpoint := initial["snapshot"].(map[string]any)["endpoints"].([]any)[0].(map[string]any)["id"]
	source["content"] = "socks5://one.example:1080#Renamed\nsocks5://two.example:1080#Two"
	status, next, raw = req(t, a.c, "PUT", srv.URL+"/api/me/sources/quiet", a.csrf, source)
	if status != 200 || next["candidate"] != nil {
		t.Fatalf("harmless additions/rename unnecessarily blocked: %s", raw)
	}
	if next["snapshot"].(map[string]any)["endpoints"].([]any)[0].(map[string]any)["id"] != endpoint {
		t.Fatal("rename changed stable identity")
	}
}

func TestSourceValidEmptyRequiresReviewAndFailedEditedInputRemainsSaved(t *testing.T) {
	s, srv := makeServer(t)
	a := inviteClient(t, s, srv, "empty-refresh")
	source := map[string]any{"id": "empty", "applyMode": "manual", "name": "Airport", "kind": "text", "format": "auto", "content": "socks5://one.example:1080#One", "enabled": true}
	_, initial, raw := req(t, a.c, "POST", srv.URL+"/api/me/sources", a.csrf, source)
	snapshot := sourceSnapshotID(t, initial)
	source["content"] = `{"proxies":[]}`
	status, pending, raw := req(t, a.c, "PUT", srv.URL+"/api/me/sources/empty", a.csrf, source)
	if status != 200 || pending["candidate"] == nil || sourceSnapshotID(t, pending) != snapshot {
		t.Fatalf("empty feed is a removal candidate: %d %s", status, raw)
	}
	c := pending["candidate"].(map[string]any)
	d := c["diff"].(map[string]any)
	if d["afterCount"] != float64(0) || len(d["removed"].([]any)) != 1 {
		t.Fatalf("missing removal diff: %s", raw)
	}
	decision := map[string]any{"candidateId": c["id"], "sourceRevision": pending["revision"]}
	status, rejected, raw := req(t, a.c, "POST", srv.URL+"/api/me/sources/empty/candidate/reject", a.csrf, decision)
	if status != 200 || rejected["candidate"] != nil || sourceSnapshotID(t, rejected) != snapshot {
		t.Fatalf("reject lost accepted data: %s", raw)
	}
	source["content"] = "<html>private-invalid-edit</html>"
	status, failed, raw := req(t, a.c, "PUT", srv.URL+"/api/me/sources/empty", a.csrf, source)
	if status != 422 {
		t.Fatalf("invalid input accepted: %s", raw)
	}
	saved := failed["source"].(map[string]any)
	if sourceSnapshotID(t, saved) != snapshot || saved["candidate"] != nil || strings.Contains(raw, "private-invalid-edit") {
		t.Fatalf("last-good or redaction failed: %s", raw)
	}
	status, _, raw = req(t, a.c, "GET", srv.URL+"/api/me/sources/empty/reveal", "", nil)
	if status != 200 || !strings.Contains(raw, "private-invalid-edit") {
		t.Fatal("failed edited input was discarded")
	}
	source["kind"] = "url"
	source["url"] = "https://localhost/private-token"
	delete(source, "content")
	status, failed, raw = req(t, a.c, "PUT", srv.URL+"/api/me/sources/empty", a.csrf, source)
	if status != 422 || sourceSnapshotID(t, failed["source"].(map[string]any)) != snapshot || strings.Contains(raw, "private-token") {
		t.Fatalf("safe-fetch denial lost snapshot/leaked URL: %d %s", status, raw)
	}
}

func TestSourceManualApplicationRecomputesDependenciesWithoutRepublishing(t *testing.T) {
	s, srv := makeServer(t)
	a := inviteClient(t, s, srv, "dependent-refresh")
	source := map[string]any{"id": "dependent", "applyMode": "manual", "name": "Airport", "kind": "text", "content": "socks5://user:before-secret@one.example:1080#One", "enabled": true}
	_, initial, _ := req(t, a.c, "POST", srv.URL+"/api/me/sources", a.csrf, source)
	endpoint := initial["snapshot"].(map[string]any)["endpoints"].([]any)[0].(map[string]any)["id"]
	collection := map[string]any{"id": "collection", "name": "Travel collection", "sources": []any{map[string]any{"sourceId": "dependent", "steps": []any{}}}, "steps": []any{}}
	status, _, raw := req(t, a.c, "POST", srv.URL+"/api/me/collections", a.csrf, collection)
	if status != 200 {
		t.Fatal(raw)
	}
	profile := map[string]any{"id": "profile", "name": "Travel profile", "collectionId": "collection", "target": map[string]any{"adapterId": "mihomo", "version": render.MihomoVersion}, "mode": "full", "ir": map[string]any{"schemaVersion": "1.0", "groups": []any{map[string]any{"id": "selection", "name": "ChatGPT", "kind": "manual", "members": []any{map[string]any{"kind": "endpoint", "ref": endpoint}}}}, "defaultAction": map[string]any{"kind": "group", "ref": "selection"}, "runtime": map[string]any{"mixedPort": 7890}}}
	ir := profile["ir"].(map[string]any)
	ir["groups"] = append(ir["groups"].([]any), map[string]any{"id": "nested", "name": "Nested routing", "kind": "manual", "members": []any{map[string]any{"kind": "group", "ref": "selection"}}})
	ir["defaultAction"] = map[string]any{"kind": "group", "ref": "nested"}
	status, _, raw = req(t, a.c, "POST", srv.URL+"/api/me/profiles", a.csrf, profile)
	if status != 200 {
		t.Fatal(raw)
	}
	status, published, raw := req(t, a.c, "POST", srv.URL+"/api/me/outputs", a.csrf, map[string]any{"id": "feed", "name": "Travel subscription", "profileId": "profile"})
	if status != 201 {
		t.Fatalf("publish fixture: %d %s", status, raw)
	}
	_, feedBefore, _ := req(t, a.c, "GET", srv.URL+"/api/me/outputs", "", nil)
	_ = feedBefore
	source["content"] = "socks5://user:after-secret@one.example:1080#One"
	status, pending, raw := req(t, a.c, "PUT", srv.URL+"/api/me/sources/dependent", a.csrf, source)
	if status != 200 {
		t.Fatal(raw)
	}
	c := pending["candidate"].(map[string]any)
	for _, name := range []string{"Travel collection", "Travel profile", "ChatGPT", "Nested routing", "Travel subscription"} {
		if !strings.Contains(raw, name) {
			t.Fatalf("missing affected name %q: %s", name, raw)
		}
	}
	if strings.Contains(raw, "before-secret") || strings.Contains(raw, "after-secret") || strings.Contains(raw, "\"inputs\"") {
		t.Fatalf("review exposes private manifest: %s", raw)
	}
	diff := c["diff"].(map[string]any)
	changed := diff["connectionChanged"].([]any)
	if len(changed) != 1 || changed[0].(map[string]any)["fields"].([]any)[0] != "password" {
		t.Fatalf("expected field-only credential rotation diff: %s", raw)
	}
	decision := map[string]any{"candidateId": c["id"], "sourceRevision": pending["revision"]}
	// A new dependent profile after fetching is included in the current apply
	// transaction, rather than forcing a second obsolete review workflow.
	profile["id"] = "new-profile"
	profile["name"] = "New selection"
	status, _, raw = req(t, a.c, "POST", srv.URL+"/api/me/profiles", a.csrf, profile)
	if status != 200 {
		t.Fatal(raw)
	}
	status, _, raw = req(t, a.c, "POST", srv.URL+"/api/me/sources/dependent/apply", a.csrf, decision)
	if status != 200 {
		t.Fatalf("new dependency incorrectly blocked application: %d %s", status, raw)
	}
	status, _, raw = req(t, a.c, "POST", srv.URL+"/api/me/sources/dependent/candidate/accept", a.csrf, decision)
	if status != 409 {
		t.Fatalf("old applied candidate was replayed: %d %s", status, raw)
	}
	status, _, raw = req(t, a.c, "GET", srv.URL+"/api/me/outputs", "", nil)
	if status != 200 || !strings.Contains(raw, published["revision"].(string)) {
		t.Fatalf("source acceptance silently republished subscription: %s", raw)
	}
	status, _, raw = req(t, a.c, "POST", srv.URL+"/api/me/outputs/feed/revoke", a.csrf, map[string]any{})
	if status != 200 {
		t.Fatal(raw)
	}
	source["content"] = "socks5://user:third-secret@one.example:1080#One"
	status, _, raw = req(t, a.c, "PUT", srv.URL+"/api/me/sources/dependent", a.csrf, source)
	if status != 200 || strings.Contains(raw, "Travel subscription") {
		t.Fatalf("revoked output represented as a published subscription: %s", raw)
	}
}

func TestSourceAutomaticDynamicAdditionDoesNotRequireReview(t *testing.T) {
	s, srv := makeServer(t)
	a := inviteClient(t, s, srv, "dynamic-refresh")
	source := map[string]any{"id": "dynamic", "name": "Airport", "kind": "text", "content": "socks5://one.example:1080#One", "enabled": true}
	status, _, raw := req(t, a.c, "POST", srv.URL+"/api/me/sources", a.csrf, source)
	if status != 200 {
		t.Fatal(raw)
	}
	profile := map[string]any{"id": "dynamic-profile", "name": "Dynamic profile", "sourceIds": []string{"dynamic"}, "target": map[string]any{"adapterId": "mihomo", "version": render.MihomoVersion}, "mode": "full", "ir": map[string]any{"groups": []any{map[string]any{"id": "automatic", "name": "Matching airport options", "kind": "manual", "members": []any{}, "dynamic": map[string]any{"sourceId": "dynamic"}}}, "defaultAction": map[string]any{"kind": "group", "ref": "automatic"}, "runtime": map[string]any{"mixedPort": 7890}}}
	status, _, raw = req(t, a.c, "POST", srv.URL+"/api/me/profiles", a.csrf, profile)
	if status != 200 {
		t.Fatal(raw)
	}
	source["content"] = "socks5://one.example:1080#One\nsocks5://two.example:1080#Two"
	status, pending, raw := req(t, a.c, "PUT", srv.URL+"/api/me/sources/dynamic", a.csrf, source)
	if status != 200 || pending["candidate"] != nil || pending["refreshStatus"] != "accepted" {
		t.Fatalf("automatic dynamic addition was unnecessarily gated: %s", raw)
	}
}

func TestSourceAcceptanceUpdatesOnlyOptedInServerDrafts(t *testing.T) {
	s, srv := makeServer(t)
	alice := inviteClient(t, s, srv, "followed-source-owner")
	bob := inviteClient(t, s, srv, "other-followed-source-owner")
	source := map[string]any{"id": "airport", "applyMode": "auto", "name": "Airport", "kind": "text", "format": "uri-list", "enabled": true, "content": "socks5://fixture-user:old-pass@one.example:1080#One"}
	status, initial, raw := req(t, alice.c, "POST", srv.URL+"/api/me/sources", alice.csrf, source)
	if status != 200 {
		t.Fatalf("create followed source: %d %s", status, raw)
	}
	oldSnapshot := sourceSnapshotID(t, initial)
	seedDeployment := func(id, owner string, follow bool) {
		t.Helper()
		deployment := map[string]any{
			"id": id, "name": id, "status": "applied", "diagnostics": []any{},
			"ir": map[string]any{"id": id, "schemaVersion": "1.0", "topologyRevision": "topology-1", "programs": []any{map[string]any{
				"instance": map[string]any{"id": "core-" + id, "hostId": "host-" + id, "adapterId": "routeweaver/managed-sing-box", "version": "1.14.4-rw1"},
				"listener": map[string]any{"id": "entry-" + id, "instanceId": "core-" + id, "name": "Entry", "connection": map[string]any{"protocol": "socks", "host": "127.0.0.1", "port": 21080}},
				"connectors": []any{
					map[string]any{"id": "old-node", "name": "One", "connection": map[string]any{"protocol": "socks", "host": "one.example", "port": 1080, "username": "fixture-user", "password": "old-pass"}},
					map[string]any{"id": "manual-node", "name": "Manual", "connection": map[string]any{"protocol": "socks", "host": "manual.example", "port": 1080}},
				},
				"balancers":     []any{map[string]any{"id": "health", "name": "Health", "kind": "url-test", "connectorIds": []any{"old-node", "manual-node"}, "sources": []any{map[string]any{"ownerId": owner, "sourceId": "airport", "snapshotId": oldSnapshot, "connectorIds": []any{"old-node"}, "filter": map[string]any{"protocol": "socks"}, "followUpdates": follow}}}},
				"defaultAction": map[string]any{"kind": "balancer", "ref": "health"},
			}}},
		}
		if err := s.Put("server-deployments", id, deployment); err != nil {
			t.Fatal(err)
		}
	}
	seedDeployment("following-draft", alice.id, true)
	seedDeployment("manual-draft", alice.id, false)
	seedDeployment("other-owner-draft", bob.id, true)
	source["content"] = "socks5://fixture-user:new-pass@one.example:1080#One\nvless://00000000-0000-4000-8000-000000000001@two.example:443#Two"
	status, updatedSource, raw := req(t, alice.c, "PUT", srv.URL+"/api/me/sources/airport", alice.csrf, source)
	if status != 200 || updatedSource["candidate"] != nil || sourceSnapshotID(t, updatedSource) == oldSnapshot {
		t.Fatalf("accept source update: %d %s", status, raw)
	}
	read := func(id string) map[string]any {
		t.Helper()
		var result map[string]any
		if err := s.Get("server-deployments", id, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	program := func(id string) map[string]any {
		draft := read(id)
		ir := draft["ir"].(map[string]any)
		return ir["programs"].([]any)[0].(map[string]any)
	}
	followed := program("following-draft")
	group := followed["balancers"].([]any)[0].(map[string]any)
	sourceRef := group["sources"].([]any)[0].(map[string]any)
	filter, _ := sourceRef["filter"].(map[string]any)
	if sourceRef["snapshotId"] == oldSnapshot || sourceRef["followUpdates"] != true || filter["protocol"] != "socks" {
		t.Fatalf("opted-in server draft did not advance to accepted snapshot: %+v", sourceRef)
	}
	ids := group["connectorIds"].([]any)
	if slices.Contains(ids, "old-node") || !slices.Contains(ids, "manual-node") || len(sourceRef["connectorIds"].([]any)) != 1 {
		t.Fatalf("source replacement changed unrelated group members: group=%+v source=%+v", group, sourceRef)
	}
	if draftStatus := read("following-draft")["status"]; draftStatus != "draft" {
		t.Fatalf("source acceptance must update a draft, not claim it remains applied: %v", draftStatus)
	}
	connectors := followed["connectors"].([]any)
	foundNewCredential := false
	for _, value := range connectors {
		connector := value.(map[string]any)
		if connector["id"] == "manual-node" && connector["name"] == "Manual" {
			continue
		}
		connection, _ := connector["connection"].(map[string]any)
		if connection["password"] == "new-pass" {
			foundNewCredential = true
		}
	}
	if !foundNewCredential || len(connectors) != 2 {
		t.Fatal("accepted source credential was not copied into the followed draft")
	}
	for _, value := range connectors {
		connector := value.(map[string]any)
		if connector["name"] == "Two" {
			t.Fatal("source update ignored its saved dynamic protocol filter")
		}
	}
	for _, id := range []string{"manual-draft", "other-owner-draft"} {
		untouched := program(id)
		untouchedGroup := untouched["balancers"].([]any)[0].(map[string]any)
		untouchedRef := untouchedGroup["sources"].([]any)[0].(map[string]any)
		if untouchedRef["snapshotId"] != oldSnapshot || !slices.Contains(untouchedGroup["connectorIds"].([]any), "old-node") {
			t.Fatalf("source acceptance changed a non-opted-in or other-owner deployment %s: %+v", id, untouchedGroup)
		}
	}
	if strings.Contains(raw, "new-pass") {
		t.Fatalf("source response exposed credentials: %s", raw)
	}
}

func TestManualSourceCandidateAcceptanceUpdatesFollowedServerDraft(t *testing.T) {
	s, srv := makeServer(t)
	owner := inviteClient(t, s, srv, "manual-followed-source")
	source := map[string]any{"id": "airport", "applyMode": "manual", "name": "Airport", "kind": "text", "format": "uri-list", "enabled": true, "content": "socks5://fixture-user:old-pass@one.example:1080#One"}
	status, initial, raw := req(t, owner.c, "POST", srv.URL+"/api/me/sources", owner.csrf, source)
	if status != 200 {
		t.Fatalf("create followed source: %d %s", status, raw)
	}
	oldSnapshot := sourceSnapshotID(t, initial)
	deployment := map[string]any{
		"id": "manual-followed-draft", "name": "Manual followed draft", "status": "applied", "diagnostics": []any{},
		"ir": map[string]any{"id": "manual-followed-draft", "schemaVersion": "1.0", "topologyRevision": "topology-1", "programs": []any{map[string]any{
			"instance": map[string]any{"id": "core-manual-followed", "hostId": "host-manual-followed", "adapterId": "routeweaver/managed-sing-box", "version": "1.14.4-rw1"},
			"listener": map[string]any{"id": "entry-manual-followed", "instanceId": "core-manual-followed", "name": "Entry", "connection": map[string]any{"protocol": "socks", "host": "127.0.0.1", "port": 21080}},
			"connectors": []any{
				map[string]any{"id": "old-node", "name": "One", "connection": map[string]any{"protocol": "socks", "host": "one.example", "port": 1080, "username": "fixture-user", "password": "old-pass"}},
				map[string]any{"id": "manual-node", "name": "Manual", "connection": map[string]any{"protocol": "socks", "host": "manual.example", "port": 1080}},
			},
			"balancers":     []any{map[string]any{"id": "health", "name": "Health", "kind": "url-test", "connectorIds": []any{"old-node", "manual-node"}, "sources": []any{map[string]any{"ownerId": owner.id, "sourceId": "airport", "snapshotId": oldSnapshot, "connectorIds": []any{"old-node"}, "followUpdates": true}}}},
			"defaultAction": map[string]any{"kind": "balancer", "ref": "health"},
		}}},
	}
	if err := s.Put("server-deployments", "manual-followed-draft", deployment); err != nil {
		t.Fatal(err)
	}
	source["content"] = "socks5://fixture-user:new-pass@one.example:1080#One"
	status, candidateSource, raw := req(t, owner.c, "PUT", srv.URL+"/api/me/sources/airport", owner.csrf, source)
	if status != 200 {
		t.Fatalf("prepare source candidate: %d %s", status, raw)
	}
	candidate := candidateSource["candidate"].(map[string]any)
	decision := map[string]any{"candidateId": candidate["id"], "sourceRevision": candidateSource["revision"]}
	status, accepted, raw := req(t, owner.c, "POST", srv.URL+"/api/me/sources/airport/candidate/accept", owner.csrf, decision)
	if status != 200 || accepted["candidate"] != nil || sourceSnapshotID(t, accepted) == oldSnapshot {
		t.Fatalf("accept candidate: %d %s", status, raw)
	}
	var saved map[string]any
	if err := s.Get("server-deployments", "manual-followed-draft", &saved); err != nil {
		t.Fatal(err)
	}
	program := saved["ir"].(map[string]any)["programs"].([]any)[0].(map[string]any)
	group := program["balancers"].([]any)[0].(map[string]any)
	ref := group["sources"].([]any)[0].(map[string]any)
	if ref["snapshotId"] != sourceSnapshotID(t, accepted) || saved["status"] != "draft" || slices.Contains(group["connectorIds"].([]any), "old-node") || !slices.Contains(group["connectorIds"].([]any), "manual-node") {
		t.Fatalf("manual acceptance did not atomically update followed draft only: draft=%+v source=%+v", saved, ref)
	}
}

func TestAutomaticSourceRefreshKeepsAcceptedSnapshotWhenFollowedGroupWouldBecomeInvalid(t *testing.T) {
	s, srv := makeServer(t)
	owner := inviteClient(t, s, srv, "invalid-followed-group")
	source := map[string]any{"id": "airport", "applyMode": "auto", "name": "Airport", "kind": "text", "format": "uri-list", "enabled": true, "content": "socks5://one.example:1080#One\nsocks5://two.example:1080#Two"}
	status, initial, raw := req(t, owner.c, "POST", srv.URL+"/api/me/sources", owner.csrf, source)
	if status != 200 {
		t.Fatalf("create followed source: %d %s", status, raw)
	}
	oldSnapshot := sourceSnapshotID(t, initial)
	deployment := map[string]any{
		"id": "invalid-followed-draft", "name": "Invalid followed draft", "status": "draft", "diagnostics": []any{},
		"ir": map[string]any{"id": "invalid-followed-draft", "schemaVersion": "1.0", "topologyRevision": "topology-1", "programs": []any{map[string]any{
			"instance": map[string]any{"id": "core-invalid-followed", "hostId": "host-invalid-followed", "adapterId": "routeweaver/managed-sing-box", "version": "1.14.4-rw1"},
			"listener": map[string]any{"id": "entry-invalid-followed", "instanceId": "core-invalid-followed", "name": "Entry", "connection": map[string]any{"protocol": "socks", "host": "127.0.0.1", "port": 21080}},
			"connectors": []any{
				map[string]any{"id": "old-one", "name": "One", "connection": map[string]any{"protocol": "socks", "host": "one.example", "port": 1080}},
				map[string]any{"id": "old-two", "name": "Two", "connection": map[string]any{"protocol": "socks", "host": "two.example", "port": 1080}},
			},
			"balancers":     []any{map[string]any{"id": "health", "name": "Health", "kind": "url-test", "connectorIds": []any{"old-one", "old-two"}, "sources": []any{map[string]any{"ownerId": owner.id, "sourceId": "airport", "snapshotId": oldSnapshot, "connectorIds": []any{"old-one", "old-two"}, "followUpdates": true}}}},
			"defaultAction": map[string]any{"kind": "balancer", "ref": "health"},
		}}},
	}
	if err := s.Put("server-deployments", "invalid-followed-draft", deployment); err != nil {
		t.Fatal(err)
	}
	beforeDraft, err := json.Marshal(deployment)
	if err != nil {
		t.Fatal(err)
	}
	source["content"] = "socks5://one-new.example:1080#One"
	status, failedResponse, raw := req(t, owner.c, "PUT", srv.URL+"/api/me/sources/airport", owner.csrf, source)
	failed, _ := failedResponse["source"].(map[string]any)
	if status != http.StatusUnprocessableEntity || failed["refreshStatus"] != "failed" || sourceSnapshotID(t, failed) != oldSnapshot {
		t.Fatalf("invalid followed update should keep old accepted snapshot: %d %s", status, raw)
	}
	if len(failed["applyHistory"].([]any)) != len(initial["applyHistory"].([]any)) {
		t.Fatalf("failed automatic source update must not enter application history: %s", raw)
	}
	var afterDraft map[string]any
	if err := s.Get("server-deployments", "invalid-followed-draft", &afterDraft); err != nil {
		t.Fatal(err)
	}
	afterBytes, err := json.Marshal(afterDraft)
	if err != nil {
		t.Fatal(err)
	}
	if string(beforeDraft) != string(afterBytes) {
		t.Fatalf("invalid source update partially modified the saved deployment: before=%s after=%s", beforeDraft, afterBytes)
	}
}

func TestSourceCandidateRevealStaleEditDeletionAndInvalidPartial(t *testing.T) {
	s, srv := makeServer(t)
	a := inviteClient(t, s, srv, "candidate-security")
	b := inviteClient(t, s, srv, "candidate-other")
	source := map[string]any{"id": "secure", "applyMode": "manual", "name": "Airport", "kind": "text", "content": "vless://00000000-0000-4000-8000-000000000001@proxy.example:443?type=ws&security=tls&path=%2Fws%3Ftoken%3Dold-url-secret#London", "enabled": true}
	status, initial, raw := req(t, a.c, "POST", srv.URL+"/api/me/sources", a.csrf, source)
	if status != 200 {
		t.Fatal(raw)
	}
	first := sourceSnapshotID(t, initial)
	source["content"] = "vless://00000000-0000-4000-8000-000000000002@proxy.example:443?type=ws&security=tls&path=%2Fws%3Ftoken%3Dnew-url-secret#London"
	status, pending, raw := req(t, a.c, "PUT", srv.URL+"/api/me/sources/secure", a.csrf, source)
	if status != 200 {
		t.Fatal(raw)
	}
	for _, path := range []string{"/api/me/sources", "/api/me/sources/secure", "/api/me/sources/secure/candidate"} {
		status, _, raw = req(t, a.c, "GET", srv.URL+path, "", nil)
		for _, secret := range []string{"00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002", "old-url-secret", "new-url-secret", "\"inputs\"", "\"sets\""} {
			if strings.Contains(raw, secret) {
				t.Fatalf("%s leaks %s", path, secret)
			}
		}
	}
	status, _, raw = req(t, a.c, "GET", srv.URL+"/api/me/sources/secure/candidate/reveal", "", nil)
	if status != 200 || !strings.Contains(raw, "new-url-secret") || !strings.Contains(raw, "00000000-0000-4000-8000-000000000002") {
		t.Fatalf("explicit candidate reveal missing: %s", raw)
	}
	status, _, raw = req(t, b.c, "GET", srv.URL+"/api/me/sources/secure/candidate/reveal", "", nil)
	if status != 404 {
		t.Fatalf("candidate reveal IDOR: %d %s", status, raw)
	}
	candidate := pending["candidate"].(map[string]any)
	decision := map[string]any{"candidateId": candidate["id"], "sourceRevision": pending["revision"]}
	source["content"] = "unsupported://partial-secret@bad.example:443"
	source["revision"] = pending["revision"]
	status, failed, raw := req(t, a.c, "PUT", srv.URL+"/api/me/sources/secure", a.csrf, source)
	if status != 422 || sourceSnapshotID(t, failed["source"].(map[string]any)) != first {
		t.Fatalf("partial import discarded accepted snapshot: %d %s", status, raw)
	}
	status, _, raw = req(t, a.c, "POST", srv.URL+"/api/me/sources/secure/candidate/accept", a.csrf, decision)
	if status != 409 {
		t.Fatalf("stale candidate after edit accepted: %d %s", status, raw)
	}
	status, _, raw = req(t, a.c, "DELETE", srv.URL+"/api/me/sources/secure", a.csrf, nil)
	if status != 200 {
		t.Fatal(raw)
	}
	status, _, raw = req(t, a.c, "POST", srv.URL+"/api/me/sources/secure/candidate/reject", a.csrf, decision)
	if status != 404 {
		t.Fatalf("deleted source candidate remained: %d %s", status, raw)
	}
}

func TestSourceCandidateDistinguishesSameNameConnectionReplacementWithoutCredentials(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "summary-owner")
	source := map[string]any{"id": "summary-source", "applyMode": "manual", "name": "Airport", "kind": "text", "format": "uri-list", "enabled": true, "content": "socks5://fixture-user:fixture-secret@[2001:db8::50]:1080#Same"}
	status, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/sources", user.csrf, source)
	if status != 200 {
		t.Fatal(raw)
	}
	source["content"] = "socks5://fixture-user:fixture-secret@[2001:db8::50]:1081#Same"
	status, result, raw := req(t, user.c, "PUT", srv.URL+"/api/me/sources/summary-source", user.csrf, source)
	if status != 200 {
		t.Fatal(raw)
	}
	candidate, ok := result["candidate"].(map[string]any)
	if !ok {
		t.Fatalf("replacement needs review: %s", raw)
	}
	diff := candidate["diff"].(map[string]any)
	removed := diff["removed"].([]any)[0].(map[string]any)
	added := diff["added"].([]any)[0].(map[string]any)
	if removed["beforeConnection"] != "socks [2001:db8::50]:1080" || added["afterConnection"] != "socks [2001:db8::50]:1081" {
		t.Fatalf("missing distinguishable summaries: %s", raw)
	}
	if strings.Contains(raw, "fixture-user") || strings.Contains(raw, "fixture-secret") {
		t.Fatal("connection summary leaked credentials")
	}
	if candidate["snapshot"] != nil || candidate["inputs"] != nil {
		t.Fatal("private candidate state exposed")
	}
}

func TestSourceFailureCodeIsServerOwnedAndRetainsPrivateInput(t *testing.T) {
	s, srv := makeServer(t)
	owner := inviteClient(t, s, srv, "failure-code-owner")
	other := inviteClient(t, s, srv, "failure-code-other")
	source := map[string]any{"id": "typed-failure", "name": "Synthetic source", "kind": "url", "enabled": true, "url": "https://localhost/sub?token=synthetic-secret", "lastErrorCode": "source_fetch_timeout"}
	status, failed, raw := req(t, owner.c, "POST", srv.URL+"/api/me/sources", owner.csrf, source)
	if status != 422 {
		t.Fatalf("expected retained denial: %d %s", status, raw)
	}
	retained := failed["source"].(map[string]any)
	if retained["lastErrorCode"] != "source_url_not_allowed" || retained["refreshStatus"] != "failed" || retained["revision"] == "" || retained["snapshot"] != nil || retained["candidate"] != nil {
		t.Fatalf("missing trusted failure metadata: %s", raw)
	}
	if strings.Contains(raw, "synthetic-secret") || strings.Contains(raw, "localhost") {
		t.Fatal("failure leaked source URL")
	}
	for _, path := range []string{"/api/me/sources", "/api/me/sources/typed-failure"} {
		status, _, raw = req(t, owner.c, "GET", srv.URL+path, "", nil)
		if status != 200 || !strings.Contains(raw, `"lastErrorCode":"source_url_not_allowed"`) || strings.Contains(raw, "synthetic-secret") {
			t.Fatalf("redacted projection: %d %s", status, raw)
		}
	}
	status, revealed, raw := req(t, owner.c, "GET", srv.URL+"/api/me/sources/typed-failure/reveal", "", nil)
	if status != 200 || revealed["url"] != source["url"] || revealed["revision"] != retained["revision"] || revealed["lastErrorCode"] != "source_url_not_allowed" {
		t.Fatalf("owner reveal lost retained state: %d %s", status, raw)
	}
	for _, path := range []string{"/api/me/sources/typed-failure", "/api/me/sources/typed-failure/reveal"} {
		status, _, raw = req(t, other.c, "GET", srv.URL+path, "", nil)
		if status != 404 || strings.Contains(raw, "synthetic-secret") || strings.Contains(raw, "source_url_not_allowed") {
			t.Fatalf("cross-owner failure metadata: %d %s", status, raw)
		}
	}
	source["kind"] = "text"
	delete(source, "url")
	source["content"] = "socks5://synthetic.example:1080#Kept"
	source["lastErrorCode"] = "source_url_not_allowed"
	status, accepted, raw := req(t, owner.c, "PUT", srv.URL+"/api/me/sources/typed-failure", owner.csrf, source)
	if status != 200 || accepted["lastErrorCode"] != nil || accepted["lastError"] != nil {
		t.Fatalf("success retained forged/stale code: %d %s", status, raw)
	}
	snapshot := sourceSnapshotID(t, accepted)
	source["kind"] = "url"
	delete(source, "content")
	source["url"] = "https://127.0.0.1/sub?token=synthetic-secret"
	source["lastErrorCode"] = "constructor"
	status, failed, raw = req(t, owner.c, "PUT", srv.URL+"/api/me/sources/typed-failure", owner.csrf, source)
	if status != 422 {
		t.Fatalf("private address denial: %d %s", status, raw)
	}
	retained = failed["source"].(map[string]any)
	if retained["lastErrorCode"] != "source_address_not_public" || sourceSnapshotID(t, retained) != snapshot || strings.Contains(raw, "synthetic-secret") {
		t.Fatalf("private denial lost snapshot/code redaction: %s", raw)
	}
	status, failed, raw = req(t, owner.c, "POST", srv.URL+"/api/me/sources/typed-failure/refresh", owner.csrf, map[string]any{})
	if status != 422 || failed["source"].(map[string]any)["lastErrorCode"] != "source_address_not_public" {
		t.Fatalf("refresh code: %d %s", status, raw)
	}
	source["enabled"] = false
	source["lastErrorCode"] = "source_fetch_failed"
	status, paused, raw := req(t, owner.c, "PUT", srv.URL+"/api/me/sources/typed-failure", owner.csrf, source)
	if status != 200 || paused["lastErrorCode"] != nil || paused["lastError"] != nil || paused["refreshStatus"] != "paused" || sourceSnapshotID(t, paused) != snapshot {
		t.Fatalf("pause retained forged/stale error: %d %s", status, raw)
	}
	var persisted map[string]any
	if err := s.TenantGet(owner.id, "sources", "typed-failure", &persisted); err != nil {
		t.Fatal(err)
	}
	if persisted["lastErrorCode"] != nil {
		t.Fatal("pause only hid stale code instead of clearing storage")
	}
	source["enabled"] = true
	source["kind"] = "text"
	delete(source, "url")
	source["content"] = "invalid synthetic content"
	status, failed, raw = req(t, owner.c, "PUT", srv.URL+"/api/me/sources/typed-failure", owner.csrf, source)
	if status != 422 || failed["source"].(map[string]any)["lastErrorCode"] != "source_parse_failed" {
		t.Fatalf("parse failure code: %d %s", status, raw)
	}
	source["content"] = "unsupported://partial-secret@synthetic.example:443"
	status, failed, raw = req(t, owner.c, "PUT", srv.URL+"/api/me/sources/typed-failure", owner.csrf, source)
	if status != 422 || failed["source"].(map[string]any)["lastErrorCode"] != "source_parse_failed" || strings.Contains(raw, "partial-secret") {
		t.Fatalf("invalid parse failure code: %d %s", status, raw)
	}
	source["content"] = "socks5://synthetic.example:1080#Kept\nunsupported://partial-secret@synthetic.example:443"
	status, partialOK, raw := req(t, owner.c, "PUT", srv.URL+"/api/me/sources/typed-failure", owner.csrf, source)
	if status != 200 || partialOK["refreshStatus"] == "failed" || strings.Contains(raw, "partial-secret") {
		t.Fatalf("tolerant partial import leaked secret or failed: %d %s", status, raw)
	}
}

func TestSourceFailureCodeProjectionDropsUnknownAndNonfailedCodes(t *testing.T) {
	s, srv := makeServer(t)
	owner := inviteClient(t, s, srv, "failure-code-projection")
	for _, tc := range []struct {
		status, code string
		want         bool
	}{
		{"failed", "source_fetch_failed", true},
		{"failed", "constructor", false},
		{"failed", "https://synthetic.example/?token=private", false},
		{"accepted", "source_fetch_failed", false},
		{"unchanged", "source_fetch_failed", false},
		{"paused", "source_fetch_failed", false},
		{"review-required", "source_fetch_failed", false},
		{"", "source_fetch_failed", false},
	} {
		source := map[string]any{"id": "projection", "name": "Legacy source", "ownerId": owner.id, "kind": "text", "enabled": true, "lastError": "redacted legacy failure", "lastErrorCode": tc.code}
		if tc.status != "" {
			source["refreshStatus"] = tc.status
		}
		if err := s.TenantPut(owner.id, "sources", "projection", source); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/api/me/sources/projection", "/api/me/sources/projection/reveal"} {
			status, got, raw := req(t, owner.c, "GET", srv.URL+path, "", nil)
			if status != 200 {
				t.Fatal(raw)
			}
			if tc.want && got["lastErrorCode"] != tc.code || !tc.want && got["lastErrorCode"] != nil {
				t.Fatalf("status=%q code=%q path=%s projection %s", tc.status, tc.code, path, raw)
			}
		}
	}
}

func TestSubscriptionRefreshIntervalPersistsAndRejectsUnsupportedValues(t *testing.T) {
	s, srv := makeServer(t)
	owner := inviteClient(t, s, srv, "interval-owner")
	source := map[string]any{"id": "interval-source", "name": "Subscription", "kind": "url", "url": "https://example.com/subscribe", "enabled": false, "refreshIntervalSeconds": 900}
	status, saved, raw := req(t, owner.c, "POST", srv.URL+"/api/me/sources", owner.csrf, source)
	if status != 200 || saved["refreshIntervalSeconds"] != float64(900) {
		t.Fatalf("interval not persisted: %d %s", status, raw)
	}
	source["refreshIntervalSeconds"] = 1
	status, _, _ = req(t, owner.c, "PUT", srv.URL+"/api/me/sources/interval-source", owner.csrf, source)
	if status != 400 {
		t.Fatalf("unsupported interval accepted: %d", status)
	}
}

func TestSSHSourceRefreshPreservesIdentityAndProtectsRotatedCredentials(t *testing.T) {
	store, server := makeServer(t)
	user := inviteClient(t, store, server, "ssh-refresh-user")
	endpoint := server.URL + "/api/me/sources"
	hostPublic, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostKey, err := ssh.NewPublicKey(hostPublic)
	if err != nil {
		t.Fatal(err)
	}

	content := func(passphrase, cipher string) string {
		t.Helper()
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		block, err := ssh.MarshalPrivateKeyWithPassphrase(key, "", []byte(passphrase))
		if err != nil {
			t.Fatal(err)
		}
		outbound := map[string]any{"type": "ssh", "tag": "SSH " + passphrase, "server": "ssh.example",
			"user": "fixture", "host_key": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hostKey))),
			"cipher": cipher, "private_key": string(pem.EncodeToMemory(block)), "private_key_passphrase": passphrase}
		data, err := json.Marshal(map[string]any{"outbounds": []any{outbound}})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	const oldPassphrase, nextPassphrase = "fixture-old-passphrase", "fixture-new-passphrase"
	assertRedacted := func(body string) {
		t.Helper()
		for _, secret := range []string{oldPassphrase, nextPassphrase, "BEGIN OPENSSH PRIVATE KEY"} {
			if strings.Contains(body, secret) {
				t.Fatal("source summary exposed SSH credentials")
			}
		}
	}

	input := map[string]any{"id": "ssh-refresh", "name": "SSH source", "kind": "text", "applyMode": "manual",
		"enabled": true, "format": "sing-box", "content": content(oldPassphrase, "aes128-ctr")}
	status, initial, raw := req(t, user.c, "POST", endpoint, user.csrf, input)
	if status != 200 {
		t.Fatalf("SSH import returned HTTP %d", status)
	}
	assertRedacted(raw)
	snapshot := sourceSnapshotID(t, initial)
	id := initial["snapshot"].(map[string]any)["endpoints"].([]any)[0].(map[string]any)["id"]

	input["content"] = content(nextPassphrase, "aes256-ctr")
	source := endpoint + "/ssh-refresh"
	status, pending, raw := req(t, user.c, "PUT", source, user.csrf, input)
	if status != 200 || sourceSnapshotID(t, pending) != snapshot {
		t.Fatalf("SSH refresh did not stage a candidate: HTTP %d", status)
	}
	assertRedacted(raw)
	candidate := pending["candidate"].(map[string]any)
	changes := candidate["diff"].(map[string]any)["connectionChanged"].([]any)
	if len(changes) != 1 {
		t.Fatal("expected a single SSH connection change")
	}
	change := changes[0].(map[string]any)
	fields := []string{}
	for _, field := range change["fields"].([]any) {
		fields = append(fields, field.(string))
	}
	if change["id"] != id || !slices.Equal(fields, []string{"sshAlgorithms.ciphers", "sshPrivateKey", "sshPrivateKeyPassphrase"}) {
		t.Fatalf("unexpected SSH change fields: %v", fields)
	}
	decision := map[string]any{"candidateId": candidate["id"], "sourceRevision": pending["revision"]}
	status, accepted, raw := req(t, user.c, "POST", source+"/candidate/accept", user.csrf, decision)
	if status != 200 || sourceSnapshotID(t, accepted) == snapshot {
		t.Fatalf("SSH candidate acceptance returned HTTP %d", status)
	}
	assertRedacted(raw)
	if accepted["snapshot"].(map[string]any)["endpoints"].([]any)[0].(map[string]any)["id"] != id {
		t.Fatal("SSH credential rotation replaced the selected connection identity")
	}
	status, _, raw = req(t, user.c, "GET", source+"/reveal", "", nil)
	if status != 200 || !strings.Contains(raw, nextPassphrase) || !strings.Contains(raw, "BEGIN OPENSSH PRIVATE KEY") {
		t.Fatal("the source owner cannot retrieve the accepted SSH credentials")
	}
}

func TestGeckoSourceRefreshShowsPacketSizeChanges(t *testing.T) {
	store, server := makeServer(t)
	user := inviteClient(t, store, server, "gecko-refresh-user")
	base := server.URL + "/api/me/sources"
	const oldPassword, newPassword = "fixture-gecko-old", "fixture-gecko-new"
	content := func(minimum, maximum int, password string) string {
		return fmt.Sprintf(`{"outbounds":[{"type":"hysteria2","tag":"Gecko","server":"proxy.example","server_port":443,"password":"fixture-user-password","tls":{"enabled":true},"obfs":{"type":"gecko","password":%q,"min_packet_size":%d,"max_packet_size":%d}}]}`, password, minimum, maximum)
	}
	input := map[string]any{"id": "gecko-refresh", "name": "Gecko", "kind": "text", "applyMode": "manual",
		"enabled": true, "format": "sing-box", "content": content(512, 1200, oldPassword)}
	status, initial, _ := req(t, user.c, "POST", base, user.csrf, input)
	if status != 200 {
		t.Fatalf("initial import: HTTP %d", status)
	}
	input["content"] = content(600, 1150, newPassword)
	status, pending, raw := req(t, user.c, "PUT", base+"/gecko-refresh", user.csrf, input)
	if status != 200 || sourceSnapshotID(t, pending) != sourceSnapshotID(t, initial) {
		t.Fatalf("staging update: HTTP %d", status)
	}
	if strings.Contains(raw, oldPassword) || strings.Contains(raw, newPassword) {
		t.Fatal("source preview exposed the obfuscation password")
	}
	candidate := pending["candidate"].(map[string]any)
	changes := candidate["diff"].(map[string]any)["connectionChanged"].([]any)
	if len(changes) != 1 {
		t.Fatalf("expected one Gecko connection change, got %d", len(changes))
	}
	fields := changes[0].(map[string]any)["fields"].([]any)
	if !slices.Equal(fields, []any{"hysteria2.obfs.maxPacketSize", "hysteria2.obfs.minPacketSize", "hysteria2.obfs.password"}) {
		t.Fatalf("unexpected Gecko field changes: %v", fields)
	}
}

func TestSourceRefreshGroupsPrivateHeaderChanges(t *testing.T) {
	store, server := makeServer(t)
	user := inviteClient(t, store, server, "headers-refresh-user")
	base := server.URL + "/api/me/sources"
	content := func(name, value string) string {
		return fmt.Sprintf(`{"proxies":[{"name":%q,"type":"vmess","server":"proxy.example","port":443,"uuid":"00000000-0000-4000-8000-000000000001","alterId":0,"cipher":"auto","network":"ws","ws-opts":{"path":"/fixture","headers":{%q:%q}}}]}`, value, name, value)
	}
	input := map[string]any{"id": "headers-refresh", "name": "Headers", "kind": "text", "applyMode": "manual",
		"enabled": true, "format": "mihomo", "content": content("X-Fixture-Old", "fixture-old-value")}
	if status, _, _ := req(t, user.c, "POST", base, user.csrf, input); status != 200 {
		t.Fatalf("initial import: HTTP %d", status)
	}
	input["content"] = content("X-Fixture-New", "fixture-new-value")
	status, pending, raw := req(t, user.c, "PUT", base+"/headers-refresh", user.csrf, input)
	if status != 200 {
		t.Fatalf("staging update: HTTP %d", status)
	}
	candidate := pending["candidate"].(map[string]any)
	changes := candidate["diff"].(map[string]any)["connectionChanged"].([]any)
	if len(changes) != 1 {
		t.Fatalf("expected one connection change, got %d", len(changes))
	}
	change := changes[0].(map[string]any)
	if !slices.Equal(change["fields"].([]any), []any{"transport.headers"}) {
		t.Fatal("header changes must use the group field, without header names")
	}
	for _, private := range []string{"X-Fixture-Old", "X-Fixture-New", "fixture-old-value", "fixture-new-value"} {
		if strings.Contains(raw, private) {
			t.Fatal("preview exposed a private header name or value")
		}
	}
}

func TestVMessRawHTTPSourceRefreshPreservesEndpoint(t *testing.T) {
	store, server := makeServer(t)
	user := inviteClient(t, store, server, "raw-http-refresh-user")
	base := server.URL + "/api/me/sources"
	source := base + "/raw-http-refresh"
	node := func(path string) string {
		config := fmt.Sprintf(`{"v":"2","ps":"VMess","add":"proxy.example","port":"443","id":"00000000-0000-4000-8000-000000000001","aid":"0","net":"tcp","type":"http","path":%q}`, path)
		return "vmess://" + base64.StdEncoding.EncodeToString([]byte(config))
	}
	input := map[string]any{"id": "raw-http-refresh", "name": "VMess", "kind": "text",
		"applyMode": "manual", "enabled": true, "format": "uri-list", "content": node("/original")}
	status, initial, _ := req(t, user.c, "POST", base, user.csrf, input)
	if status != 200 {
		t.Fatalf("import returned HTTP %d", status)
	}
	endpoint := initial["snapshot"].(map[string]any)["endpoints"].([]any)[0].(map[string]any)
	id := endpoint["id"]
	input["content"] = node("/updated")
	status, pending, _ := req(t, user.c, "PUT", source, user.csrf, input)
	if status != 200 || sourceSnapshotID(t, initial) != sourceSnapshotID(t, pending) {
		t.Fatalf("refresh did not preserve the current snapshot: HTTP %d", status)
	}
	candidate := pending["candidate"].(map[string]any)
	changes := candidate["diff"].(map[string]any)["connectionChanged"].([]any)
	if len(changes) != 1 {
		t.Fatalf("expected one connection change, got %d", len(changes))
	}
	change := changes[0].(map[string]any)
	if change["id"] != id || !slices.Equal(change["fields"].([]any), []any{"transport.tcpHttpPath"}) {
		t.Fatal("candidate should report a path change on the existing endpoint")
	}
	status, accepted, _ := req(t, user.c, "POST", source+"/candidate/accept", user.csrf,
		map[string]any{"candidateId": candidate["id"], "sourceRevision": pending["revision"]})
	if status != 200 || sourceSnapshotID(t, accepted) == sourceSnapshotID(t, initial) {
		t.Fatalf("candidate acceptance returned HTTP %d", status)
	}
	endpoint = accepted["snapshot"].(map[string]any)["endpoints"].([]any)[0].(map[string]any)
	transport := endpoint["connection"].(map[string]any)["transport"].(map[string]any)
	if endpoint["id"] != id || transport["tcpHttpHeader"] != true || transport["tcpHttpPath"] != "/updated" {
		t.Fatal("accepted snapshot did not keep the existing endpoint and the updated TCP Raw settings")
	}
}

func TestHysteria2PortHoppingSourceRefreshPreservesEndpoint(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "hysteria-port-refresh")
	base := srv.URL + "/api/me/sources"
	path := base + "/port-hopping"
	node := func(ports string) string {
		return "hy2://synthetic-password@[2001:db8::1]:" + ports + "/?sni=proxy.example#Fixture"
	}
	input := map[string]any{
		"id": "port-hopping", "name": "Hysteria2", "kind": "text", "format": "auto",
		"applyMode": "manual", "enabled": true, "content": node("443,5000-6000"),
	}
	status, initial, _ := req(t, user.c, http.MethodPost, base, user.csrf, input)
	if status != http.StatusOK {
		t.Fatalf("automatic Hysteria2 import returned HTTP %d", status)
	}
	endpoint := initial["snapshot"].(map[string]any)["endpoints"].([]any)[0].(map[string]any)
	id := endpoint["id"]
	input["content"] = "\uFEFF" + node("443,7000-8000")
	status, pending, _ := req(t, user.c, http.MethodPut, path, user.csrf, input)
	if status != http.StatusOK || sourceSnapshotID(t, pending) != sourceSnapshotID(t, initial) {
		t.Fatalf("manual refresh changed the applied snapshot or failed: HTTP %d", status)
	}
	candidate := pending["candidate"].(map[string]any)
	changes := candidate["diff"].(map[string]any)["connectionChanged"].([]any)
	if len(changes) != 1 {
		t.Fatalf("expected one changed endpoint, got %d", len(changes))
	}
	change := changes[0].(map[string]any)
	if change["id"] != id || !slices.Equal(change["fields"].([]any), []any{"hysteria2.serverPorts"}) {
		t.Fatal("candidate did not report a port range change on the original endpoint")
	}
	status, accepted, _ := req(t, user.c, http.MethodPost, path+"/candidate/accept", user.csrf,
		map[string]any{"candidateId": candidate["id"], "sourceRevision": pending["revision"]})
	if status != http.StatusOK || sourceSnapshotID(t, accepted) == sourceSnapshotID(t, initial) {
		t.Fatalf("candidate acceptance failed: HTTP %d", status)
	}
	endpoint = accepted["snapshot"].(map[string]any)["endpoints"].([]any)[0].(map[string]any)
	connection := endpoint["connection"].(map[string]any)
	ports := connection["hysteria2"].(map[string]any)["serverPorts"].([]any)
	if endpoint["id"] != id || connection["port"] != float64(443) || !slices.Equal(ports, []any{"443", "7000:8000"}) {
		t.Fatal("accepted candidate changed endpoint identity or lost the port range")
	}
}
