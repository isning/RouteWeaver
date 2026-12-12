package render_test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestSingBoxClientProfileRendersImportedWireGuardEndpoint(t *testing.T) {
	key := func(value string) string { return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(value, 32))) }
	endpoint := domain.ClientEndpoint{
		ID: "wireguard-node", Name: "WireGuard node", OwnerID: "owner", Origin: "imported",
		Connection: domain.Connection{Protocol: "wireguard", Host: "peer.example", Port: 51820},
		WireGuard: &domain.WireGuardOptions{
			PrivateKey: key("a"), Addresses: []string{"10.64.0.2/32"}, MTU: 1408,
			Peers: []domain.WireGuardPeer{{PublicKey: key("b"), PreSharedKey: key("c"), Endpoint: "peer.example:51820", AllowedIPs: []string{"0.0.0.0/0", "::/0"}, PersistentKeepaliveSeconds: 25}},
		},
	}
	profile := domain.ClientProfileIR{
		SchemaVersion: "1.0", ID: "wg-profile", Name: "WireGuard", OwnerID: "owner", Revision: "1",
		Endpoints: []domain.ClientEndpoint{endpoint}, Groups: []domain.PolicyGroup{}, Rules: []domain.PolicyRule{}, Resources: []domain.RuleResource{},
		DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: endpoint.ID},
	}
	result, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Endpoints []map[string]any `json:"endpoints"`
	}
	if err := json.Unmarshal([]byte(result.Artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Endpoints) != 1 || config.Endpoints[0]["type"] != "wireguard" || config.Endpoints[0]["private_key"] != key("a") || config.Endpoints[0]["tag"] != "WireGuard node" {
		t.Fatalf("sing-box profile omitted imported WireGuard endpoint: %#v", config.Endpoints)
	}
	if binary := os.Getenv("ROUTEWEAVER_SINGBOX_BIN"); binary != "" {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(result.Artifacts[0].Content), 0600); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.Command(binary, "check", "-c", path).CombinedOutput(); err != nil {
			t.Fatalf("sing-box rejected imported WireGuard endpoint: %v %s", err, output)
		}
	}
	if _, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, render.FullConfig); err == nil {
		t.Fatal("Xray accepted a sing-box WireGuard endpoint")
	}
}
