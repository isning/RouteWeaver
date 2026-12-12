package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestAcceptedSourceSnapshotRevealIsOwnerScopedAndOmitsFeedInput(t *testing.T) {
	s, srv := makeServer(t)
	owner := inviteClient(t, s, srv, "source-import-owner")
	other := inviteClient(t, s, srv, "source-import-other")
	const feed = "socks5://source-user:synthetic-import-secret@192.0.2.40:1080#Tokyo"
	sourceInput := map[string]any{
		"id": "server-pool", "name": "Outbound pool", "kind": "text", "format": "uri-list", "content": feed, "enabled": true,
	}
	code, _, raw := req(t, owner.c, http.MethodPost, srv.URL+"/api/me/sources", owner.csrf, sourceInput)
	if code != http.StatusOK {
		t.Fatalf("create accepted source: %d %s", code, raw)
	}
	code, snapshot, raw := req(t, owner.c, http.MethodGet, srv.URL+"/api/me/sources/server-pool/snapshot/reveal", "", nil)
	if code != http.StatusOK || snapshot["sourceId"] != "server-pool" {
		t.Fatalf("reveal accepted snapshot: %d %s", code, raw)
	}
	if strings.Contains(raw, "socks5://") || strings.Contains(raw, feed) || !strings.Contains(raw, "synthetic-import-secret") {
		t.Fatalf("snapshot reveal must include connector credentials but omit feed input: %s", raw)
	}
	if snapshot["ownerId"] != owner.id {
		t.Fatalf("snapshot owner was not preserved: %#v", snapshot["ownerId"])
	}
	endpoints, ok := snapshot["endpoints"].([]any)
	if !ok || len(endpoints) != 1 {
		t.Fatalf("expected one imported connector endpoint: %s", raw)
	}
	endpoint, ok := endpoints[0].(map[string]any)
	if !ok || endpoint["ownerId"] != owner.id {
		t.Fatalf("endpoint owner was not preserved: %#v", endpoints[0])
	}
	code, _, raw = req(t, other.c, http.MethodGet, srv.URL+"/api/me/sources/server-pool/snapshot/reveal", "", nil)
	if code != http.StatusNotFound {
		t.Fatalf("another account revealed a private source snapshot: %d %s", code, raw)
	}
	sourceInput["enabled"] = false
	code, _, raw = req(t, owner.c, http.MethodPut, srv.URL+"/api/me/sources/server-pool", owner.csrf, sourceInput)
	if code != http.StatusOK {
		t.Fatalf("disable accepted source: %d %s", code, raw)
	}
	code, _, raw = req(t, owner.c, http.MethodGet, srv.URL+"/api/me/sources/server-pool/snapshot/reveal", "", nil)
	if code != http.StatusConflict || strings.Contains(raw, "synthetic-import-secret") {
		t.Fatalf("disabled source snapshot was disclosed for import: %d %s", code, raw)
	}
}
