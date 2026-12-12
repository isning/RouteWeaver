package importer

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestParseSingBoxWireGuardEndpoint(t *testing.T) {
	key := func(letter string) string {
		return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(letter, 32)))
	}
	first := map[string]any{"address": "2001:db8::1", "port": 2408, "public_key": key("b"),
		"pre_shared_key": key("d"), "allowed_ips": []string{"10.64.0.0/24"},
		"reserved": []int{7, 19, 240}, "persistent_keepalive_interval": 25}
	second := map[string]any{"address": "peer.example", "port": 51820, "public_key": key("c"),
		"allowed_ips": []string{"fd00::/64"}, "reserved": []int{12, 81, 9}}
	raw, err := json.Marshal(map[string]any{
		"type": "wireguard", "tag": "source", "system": false, "private_key": key("a"),
		"address": []string{"192.0.2.2/32", "2001:db8::2/128"}, "peers": []any{first, second},
	})
	if err != nil {
		t.Fatal(err)
	}
	options, err := ParseSingBoxWireGuardEndpoint(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if options.PrivateKey != key("a") || options.MTU != 1408 || len(options.Peers) != 2 ||
		options.Peers[0].Endpoint != "[2001:db8::1]:2408" || options.Peers[0].PreSharedKey != key("d") ||
		options.Peers[0].PersistentKeepaliveSeconds != 25 || !reflect.DeepEqual(options.Peers[0].Reserved, []int{7, 19, 240}) ||
		!reflect.DeepEqual(options.Peers[1].Reserved, []int{12, 81, 9}) {
		t.Fatal("endpoint import lost WireGuard settings")
	}
	for _, field := range []string{`"system":true`, `"system":false,"listen_port":51820`} {
		if _, err := ParseSingBoxWireGuardEndpoint(strings.Replace(string(raw), `"system":false`, field, 1)); err == nil {
			t.Fatal("endpoint accepted unrepresentable system or listen settings")
		}
	}
}
