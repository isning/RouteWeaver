package importer

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/domain"
)

func TestValidateDNSRuleOrderLinearAndAccurate(t *testing.T) {
	// Conflicting domain-suffix followed by more specific domain for different server
	if err := validateDNSRuleOrder([]domain.DNSRule{
		{Match: "domain-suffix", Domain: "example.com", Server: "s1"},
		{Match: "domain", Domain: "api.example.com", Server: "s2"},
	}); err == nil {
		t.Fatal("expected conflict for suffix followed by narrower domain with different server")
	}

	// Same server is allowed
	if err := validateDNSRuleOrder([]domain.DNSRule{
		{Match: "domain-suffix", Domain: "example.com", Server: "s1"},
		{Match: "domain", Domain: "api.example.com", Server: "s1"},
	}); err != nil {
		t.Fatalf("expected same-server overlap to pass, got %v", err)
	}

	// Shorter suffix followed by longer overlapping suffix for different server
	if err := validateDNSRuleOrder([]domain.DNSRule{
		{Match: "domain-suffix", Domain: "example.com", Server: "s1"},
		{Match: "domain-suffix", Domain: "sub.example.com", Server: "s2"},
	}); err == nil {
		t.Fatal("expected conflict for shorter suffix followed by longer overlapping suffix")
	}

	// Shorter keyword followed by longer keyword for different server
	if err := validateDNSRuleOrder([]domain.DNSRule{
		{Match: "domain-keyword", Domain: "foo", Server: "s1"},
		{Match: "domain-keyword", Domain: "foobar", Server: "s2"},
	}); err == nil {
		t.Fatal("expected conflict for shorter keyword followed by longer keyword")
	}

	// Large non-conflicting list completes quickly (no O(N^2) blowup)
	large := make([]domain.DNSRule, 5000)
	for i := range large {
		large[i] = domain.DNSRule{
			Match:  "domain-suffix",
			Domain: fmt.Sprintf("host%d.example.com", i),
			Server: fmt.Sprintf("s%d", i%3),
		}
	}
	start := time.Now()
	if err := validateDNSRuleOrder(large); err != nil {
		t.Fatalf("expected non-overlapping large list to pass, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("validateDNSRuleOrder took too long for 5000 rules: %v", elapsed)
	}
}

func TestFromSingBoxOpenVPNEndpointAndCamelCaseHardening(t *testing.T) {
	t.Run("rejects-both-servers-and-server", func(t *testing.T) {
		raw := []byte(`{"type":"openvpn-client","tag":"ovpn","server":"a.example","server_port":1194,"servers":[{"server":"b.example","server_port":1195}]}`)
		if _, err := fromSingBoxOpenVPNEndpoint(raw); err == nil {
			t.Fatal("expected error when both servers and server/server_port are set")
		}
	})

	t.Run("preserves-first-network-and-rejects-conflict", func(t *testing.T) {
		raw := []byte(`{"type":"openvpn-client","tag":"ovpn","servers":[{"server":"a.example","server_port":1194,"network":"tcp"}]}`)
		cand, err := fromSingBoxOpenVPNEndpoint(raw)
		if err != nil {
			t.Fatalf("expected valid servers entry, got %v", err)
		}
		if cand.OpenVPN == nil || cand.OpenVPN.Network != "tcp" {
			t.Fatalf("expected first.Network preserved into options.Network, got %#v", cand.OpenVPN)
		}

		conflict := []byte(`{"type":"openvpn-client","tag":"ovpn","network":"udp","servers":[{"server":"a.example","server_port":1194,"network":"tcp"}]}`)
		if _, err := fromSingBoxOpenVPNEndpoint(conflict); err == nil {
			t.Fatal("expected error when top-level network conflicts with first server network")
		}
	})

	t.Run("singBoxCamelCase-rejects-colliding-keys", func(t *testing.T) {
		fields := map[string]json.RawMessage{
			"remote_random": json.RawMessage(`true`),
			"remoteRandom":  json.RawMessage(`false`),
		}
		if _, err := singBoxCamelCase(fields); err == nil {
			t.Fatal("expected ErrInput on colliding camelCase keys")
		}
	})
}

func TestRejectAliasedJSONFieldsRecursesIntoSlicesAndMaps(t *testing.T) {
	type inner struct {
		Host string `json:"host"`
	}
	type wrapper struct {
		Items []inner          `json:"items"`
		ByKey map[string]inner `json:"byKey"`
	}
	if err := rejectAliasedJSONFields([]byte(`{"items":[{"host":"a","HOST":"b"}]}`), reflect.TypeOf(wrapper{})); err == nil {
		t.Fatal("expected aliased field inside slice element to be rejected")
	}
	if err := rejectAliasedJSONFields([]byte(`{"byKey":{"k":{"host":"a","Host":"b"}}}`), reflect.TypeOf(wrapper{})); err == nil {
		t.Fatal("expected aliased field inside map value to be rejected")
	}
	if err := rejectAliasedJSONFields([]byte(`{"items":[{"host":"a"}],"byKey":{"k":{"host":"b"}}}`), reflect.TypeOf(wrapper{})); err != nil {
		t.Fatalf("expected clean nested slice/map to pass, got %v", err)
	}
}

func TestDecodeMihomoDocumentRejectsMultiDocAliasBombWithoutExpansion(t *testing.T) {
	// Build a second YAML document containing a 25-level alias bomb (2^25 elements if expanded into any).
	var bomb strings.Builder
	bomb.WriteString("proxies: []\n---\n")
	bomb.WriteString("a0: &a0 [x, x]\n")
	for i := 1; i <= 25; i++ {
		fmt.Fprintf(&bomb, "a%d: &a%d [*a%d, *a%d]\n", i, i, i-1, i-1)
	}
	start := time.Now()
	if _, err := decodeMihomoDocument([]byte(bomb.String())); err == nil {
		t.Fatal("expected multi-document Mihomo YAML with trailing alias bomb to be rejected")
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("decodeMihomoDocument took too long on trailing alias bomb: %v", elapsed)
	}

	// First document with alias followed by a second document must also be rejected cleanly.
	firstAlias := "a: &a [1, 2]\nb: *a\n---\nproxies: []\n"
	if _, err := decodeMihomoDocument([]byte(firstAlias)); err == nil {
		t.Fatal("expected Mihomo YAML with alias in first document to be rejected")
	}
}
