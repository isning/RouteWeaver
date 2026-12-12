package httpapi_test

import (
	"strings"
	"testing"
)

func TestXrayFullConfigSourceImportPublishesExtractedNodesAndWarnings(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "xray-config-source")
	content := `{"inbounds":[{"listen":"127.0.0.1","port":1080,"protocol":"socks"}],"outbounds":[{"tag":"direct","protocol":"freedom","settings":{}},{"tag":"remote","protocol":"socks","settings":{"servers":[{"address":"proxy.example","port":1080,"users":[{"user":"fixture-user","pass":"fixture-pass"}]}]}},{"tag":"pool","protocol":"vless","settings":{"vnext":[{"address":"one.example","port":443,"users":[{"id":"00000000-0000-4000-8000-000000000001","encryption":"none"}]},{"address":"two.example","port":8443,"users":[{"id":"00000000-0000-4000-8000-000000000002","encryption":"none"}]}]}},{"tag":"block","protocol":"blackhole","settings":{}}],"routing":{"rules":[]},"dns":{"servers":[]}}`
	status, result, raw := req(t, user.c, "POST", srv.URL+"/api/me/sources", user.csrf, map[string]any{
		"id": "xray-config", "name": "Xray config", "kind": "text", "format": "auto", "enabled": true, "applyMode": "auto", "content": content,
	})
	if status != 200 {
		t.Fatalf("full Xray config import failed: %d %s", status, raw)
	}
	snapshot := result["snapshot"].(map[string]any)
	endpoints := snapshot["endpoints"].([]any)
	if len(endpoints) != 3 || endpoints[0].(map[string]any)["name"] != "remote" {
		t.Fatalf("expected supported proxy and expanded VLESS outbounds to be imported: %s", raw)
	}
	for i, want := range []string{"one.example", "two.example"} {
		endpoint := endpoints[i+1].(map[string]any)
		connection := endpoint["connection"].(map[string]any)
		if connection["host"] != want || connection["protocol"] != "vless" || endpoint["name"] == "" {
			t.Fatalf("multi-server VLESS alternative %d was lost: %s", i+1, raw)
		}
	}
	diagnostics := result["diagnostics"].([]any)
	seenExtraction, skipped := false, 0
	for _, value := range diagnostics {
		diagnostic := value.(map[string]any)
		switch diagnostic["code"] {
		case "connection-extraction":
			seenExtraction = true
			sections := diagnostic["sections"].([]any)
			if len(sections) != 3 || sections[0] != "DNS" || sections[1] != "入站" || sections[2] != "路由" {
				t.Fatalf("source API did not preserve safe omitted-section labels: %#v", diagnostic)
			}
		case "non-connection-xray-outbound":
			skipped++
		}
	}
	if !seenExtraction || skipped != 2 {
		t.Fatalf("omitted config sections/outbounds were not reported: %s", raw)
	}
	if strings.Contains(raw, "fixture-pass") {
		t.Fatal("source import summary exposed an outbound password")
	}
}
