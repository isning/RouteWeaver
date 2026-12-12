package importer

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestParseXrayWireGuardSettings(t *testing.T) {
	key := func(letter string) string {
		return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(letter, 32)))
	}
	peer := map[string]any{"endpoint": "[2001:db8::1]:2408", "publicKey": key("b"), "keepAlive": 25}
	source := map[string]any{
		"secretKey": key("a"), "address": []string{"192.0.2.2", "2001:db8::2"},
		"mtu": 1280, "reserved": []int{7, 19, 240}, "peers": []any{peer},
	}
	content, err := json.Marshal(source)
	if err != nil {
		t.Fatal(err)
	}
	options, err := ParseXrayWireGuardSettings(string(content))
	if err != nil {
		t.Fatal(err)
	}
	if options.PrivateKey != key("a") || options.MTU != 1280 ||
		strings.Join(options.Addresses, ",") != "192.0.2.2/32,2001:db8::2/128" || len(options.Peers) != 1 {
		t.Fatal("import lost native interface settings")
	}
	result := options.Peers[0]
	if result.PublicKey != key("b") || result.Endpoint != "[2001:db8::1]:2408" || result.PersistentKeepaliveSeconds != 25 ||
		strings.Join(result.AllowedIPs, ",") != "0.0.0.0/0,::/0" || len(result.Reserved) != 3 || result.Reserved[2] != 240 {
		t.Fatal("import lost native peer settings")
	}
	bad := strings.Replace(string(content), `"mtu":1280`, `"mtu":1280,"mtu":1380`, 1)
	if _, err := ParseXrayWireGuardSettings(bad); err == nil {
		t.Fatal("ambiguous native settings were accepted")
	}
}
