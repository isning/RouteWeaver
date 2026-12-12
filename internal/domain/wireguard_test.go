package domain

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestValidateWireGuardPeerPrefixes(t *testing.T) {
	key := func(value string) string {
		return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(value, 32)))
	}
	options := WireGuardOptions{
		PrivateKey: key("a"),
		Addresses:  []string{"10.64.0.2/24", "fd00::2/64"},
		MTU:        1420,
		Peers: []WireGuardPeer{
			{PublicKey: key("b"), Endpoint: "[2001:db8::1]:51820", AllowedIPs: []string{"10.65.0.0/24"}},
			{PublicKey: key("c"), Endpoint: "peer.example:51820", AllowedIPs: []string{"10.66.0.0/24"}},
		},
	}
	if err := ValidateWireGuard(options); err != nil {
		t.Fatal(err)
	}
	options.Peers[1].AllowedIPs[0] = options.Peers[0].AllowedIPs[0]
	if err := ValidateWireGuard(options); err == nil {
		t.Fatal("accepted the same prefix for two peers")
	}
	options.Peers[1].AllowedIPs[0] = "10.66.0.0/24"
	options.Peers[1].PreSharedKey = "malformed-test-key"
	if err := ValidateWireGuard(options); err == nil || strings.Contains(err.Error(), options.Peers[1].PreSharedKey) {
		t.Fatal("expected an invalid-key error that omits the supplied key")
	}
}
