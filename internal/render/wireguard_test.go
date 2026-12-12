package render_test

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestWireGuardSharedCore(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		t.Run(target.AdapterID+"/"+target.Version, func(t *testing.T) {
			collection, routeKey := "outbounds", "outboundTag"
			if target.AdapterID == render.ServerAdapterManagedSingBox {
				collection, routeKey = "endpoints", "outbound"
			}
			key := func(value string) string {
				return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(value, 32)))
			}
			ir := serverIR(target.AdapterID, target.Version)
			first := &ir.Programs[0]
			first.Egress = nil
			first.Connectors = []domain.ServerConnector{{ID: "office", WireGuard: &domain.WireGuardOptions{
				PrivateKey: key("a"),
				Addresses:  []string{"10.64.0.2/24"},
				MTU:        1420,
				Peers: []domain.WireGuardPeer{{PublicKey: key("b"), Endpoint: "192.0.2.2:51820",
					AllowedIPs: []string{"10.65.0.0/24"}, PersistentKeepaliveSeconds: 25, Reserved: []int{1, 2, 3}}},
			}}}
			first.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "office"}
			second := *first
			second.Listener.ID = "second"
			second.Listener.Connection.Port++
			ir.Programs = append(ir.Programs, second)

			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			content := artifacts[0].Content
			var config map[string]json.RawMessage
			if err := json.Unmarshal([]byte(content), &config); err != nil {
				t.Fatal(err)
			}
			const tag = "rw-wireguard-office"
			if strings.Count(string(config[collection]), `"tag": "`+tag+`"`) != 1 ||
				strings.Count(content, `"`+routeKey+`": "`+tag+`"`) < 2 ||
				!strings.Contains(content, `"entry"`) || !strings.Contains(content, `"second"`) ||
				!strings.Contains(content, `"reserved": [`) {
				t.Fatal("expected one WireGuard tunnel and routes from both listeners")
			}
			t.Run("native", func(t *testing.T) {
				target.checkArtifacts(t, artifacts)
			})
			options := *second.Connectors[0].WireGuard
			options.MTU--
			ir.Programs[1].Connectors = []domain.ServerConnector{{ID: "office", WireGuard: &options}}
			if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "conflicting WireGuard connector") {
				t.Fatalf("expected conflicting tunnel settings to fail, got %v", err)
			}
		})
	}
}
