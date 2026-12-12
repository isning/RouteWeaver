package render_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestRenderWireGuardClient(t *testing.T) {
	key := func(value string) string {
		return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(value, 32)))
	}
	options := domain.WireGuardClientOptions{
		DNS: []string{"10.64.0.53", "office.example"}, ListenPort: 51822,
		WireGuardOptions: domain.WireGuardOptions{
			PrivateKey: key("a"),
			Addresses:  []string{"10.64.0.2/32", "fd00::2/128"},
			MTU:        1420,
			Peers: []domain.WireGuardPeer{
				{PublicKey: key("b"), PreSharedKey: key("c"), Endpoint: "[2001:db8::1]:51820", AllowedIPs: []string{"10.65.0.0/24"}, PersistentKeepaliveSeconds: 25},
				{PublicKey: key("d"), Endpoint: "peer.example:51821", AllowedIPs: []string{"fd02::/64"}},
			},
		},
	}
	artifact, err := render.RenderWireGuardClient(options)
	if err != nil {
		t.Fatal(err)
	}
	want := "[Interface]\nPrivateKey = " + key("a") + "\nAddress = 10.64.0.2/32, fd00::2/128\nMTU = 1420\nDNS = 10.64.0.53, office.example\nListenPort = 51822\n" +
		"\n[Peer]\nPublicKey = " + key("b") + "\nPresharedKey = " + key("c") + "\nAllowedIPs = 10.65.0.0/24\nEndpoint = [2001:db8::1]:51820\nPersistentKeepalive = 25\n" +
		"\n[Peer]\nPublicKey = " + key("d") + "\nAllowedIPs = fd02::/64\nEndpoint = peer.example:51821\n"
	if artifact.Path != "wireguard.conf" || artifact.Content != want {
		t.Fatal("WireGuard output did not preserve interface and peer settings")
	}
	options.Peers[0].Endpoint = "peer.example\nPostUp = invalid:51820"
	if artifact, err := render.RenderWireGuardClient(options); err == nil || artifact.Content != "" {
		t.Fatal("unsafe endpoint produced an artifact")
	}
}
