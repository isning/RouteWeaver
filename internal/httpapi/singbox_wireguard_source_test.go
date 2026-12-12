package httpapi_test

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
)

func TestSingBoxWireGuardEndpointSourceImportIsPrivateAndRevealable(t *testing.T) {
	s, srv := makeServer(t)
	owner := inviteClient(t, s, srv, "singbox-wireguard-source")
	key := func(value string) string { return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(value, 32))) }
	privateKey, publicKey, sharedKey := key("a"), key("b"), key("c")
	content := `{"outbounds":[{"type":"direct","tag":"direct"}],"endpoints":[{"type":"wireguard","tag":"WG Tokyo","system":false,"private_key":"` + privateKey + `","address":["10.64.0.2/32"],"mtu":1408,"peers":[{"address":"peer.example","port":51820,"public_key":"` + publicKey + `","pre_shared_key":"` + sharedKey + `","allowed_ips":["0.0.0.0/0"],"persistent_keepalive_interval":25}]}]}`
	status, result, raw := req(t, owner.c, http.MethodPost, srv.URL+"/api/me/sources", owner.csrf, map[string]any{
		"id": "wg-source", "name": "WireGuard source", "kind": "text", "format": "sing-box", "enabled": true, "applyMode": "auto", "content": content,
	})
	if status != http.StatusOK {
		t.Fatalf("sing-box WireGuard source import failed: %d %s", status, raw)
	}
	if strings.Contains(raw, privateKey) || strings.Contains(raw, sharedKey) || !strings.Contains(raw, "WG Tokyo") {
		t.Fatalf("normal source response exposed private credentials or omitted the endpoint: %s", raw)
	}
	snapshot, ok := result["snapshot"].(map[string]any)
	if !ok || len(snapshot["endpoints"].([]any)) != 1 {
		t.Fatalf("WireGuard endpoint was not saved as a source node: %s", raw)
	}
	status, revealed, raw := req(t, owner.c, http.MethodGet, srv.URL+"/api/me/sources/wg-source/snapshot/reveal", "", nil)
	if status != http.StatusOK || !strings.Contains(raw, privateKey) || !strings.Contains(raw, sharedKey) || !strings.Contains(raw, publicKey) {
		t.Fatalf("owner could not reveal the saved WireGuard client endpoint: %d %s", status, raw)
	}
	other := inviteClient(t, s, srv, "singbox-wireguard-other")
	status, _, raw = req(t, other.c, http.MethodGet, srv.URL+"/api/me/sources/wg-source/snapshot/reveal", "", nil)
	if status != http.StatusNotFound || strings.Contains(raw, privateKey) || strings.Contains(raw, sharedKey) {
		t.Fatalf("another account could reveal the WireGuard endpoint: %d %s", status, raw)
	}
	_ = revealed
}
