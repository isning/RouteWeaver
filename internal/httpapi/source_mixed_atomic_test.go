package httpapi_test

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"routeweaver/internal/httpapi"
)

func TestTolerantMixedSourceImportSkipsInvalidNodesWithoutLeakingSecrets(t *testing.T) {
	s, srv := makeServer(t)
	owner := inviteClient(t, s, srv, "mixed-import-owner")
	inputs := []struct{ name, format, content string }{
		{"uri unsupported", "uri-list", "socks5://new.example.test:1080#Valid\nunknown://synthetic-secret@bad.example.test:443"},
		{"uri malformed", "uri-list", "socks5://new.example.test:1080#Valid\nvless://not-a-uuid@bad.example.test:443#Invalid"},
		{"mihomo unsupported", "mihomo", `{"proxies":[{"name":"Valid","type":"socks5","server":"new.example.test","port":1080},{"name":"Invalid","type":"unknown","server":"bad.example.test","port":443,"password":"synthetic-secret"}]}`},
		{"mihomo malformed", "mihomo", `{"proxies":[{"name":"Valid","type":"socks5","server":"new.example.test","port":1080},{"name":"Invalid","type":"socks5","server":"bad.example.test","port":70000,"password":"synthetic-secret"}]}`},
		{"sing-box unsupported", "sing-box", `{"outbounds":[{"tag":"Valid","type":"socks","server":"new.example.test","server_port":1080},{"tag":"Invalid","type":"unknown","server":"bad.example.test","server_port":443,"password":"synthetic-secret"}]}`},
		{"sing-box malformed", "sing-box", `{"outbounds":[{"tag":"Valid","type":"socks","server":"new.example.test","server_port":1080},{"tag":"Invalid","type":"socks","server":"bad.example.test","server_port":70000,"password":"synthetic-secret"}]}`},
	}
	for _, input := range append([]struct{ name, format, content string }{}, inputs[:2]...) {
		input.name = strings.Replace(input.name, "uri", "base64", 1)
		input.format = "base64"
		input.content = base64.StdEncoding.EncodeToString([]byte(input.content))
		inputs = append(inputs, input)
	}
	for index, input := range inputs {
		for _, mode := range []string{"auto", "manual"} {
			t.Run(input.name+"/"+mode, func(t *testing.T) {
				id := fmt.Sprintf("mixed-%d-%s", index, mode)
				source := map[string]any{"id": id, "name": "Mixed import", "kind": "text", "enabled": true, "format": input.format, "content": input.content, "applyMode": mode}
				code, _, raw := req(t, owner.c, "POST", srv.URL+"/api/me/sources", owner.csrf, source)
				if code != 200 {
					t.Fatalf("POST /api/me/sources: %d %s", code, raw)
				}
				if strings.Contains(raw, "synthetic-secret") {
					t.Fatalf("mixed import diagnostics leaked skipped-node secret: %s", raw)
				}
				var saved httpapi.Source
				if err := s.TenantGet(owner.id, "sources", id, &saved); err != nil {
					t.Fatal(err)
				}
				if saved.Snapshot == nil || len(saved.Snapshot.Endpoints) != 1 || saved.Snapshot.Endpoints[0].Name != "Valid" {
					t.Fatalf("expected valid node accepted in snapshot, got %+v", saved.Snapshot)
				}
				hasSkippedDiag := false
				for _, d := range saved.Diagnostics {
					if d.Code == "skipped-node" {
						hasSkippedDiag = true
					}
				}
				if !hasSkippedDiag {
					t.Fatalf("expected skipped-node warning diagnostic, got %+v", saved.Diagnostics)
				}
			})
		}
	}
}
