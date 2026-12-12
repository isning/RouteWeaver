package importer

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestMihomoYAMLNodeDepthAndNodeBudget(t *testing.T) {
	// Exceeds depth limit (64)
	deepYAML := strings.Repeat("a:\n  ", 70) + "leaf: 1\n"
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(deepYAML), &doc); err != nil {
		t.Fatalf("unexpected yaml parse error: %v", err)
	}
	if err := validateMihomoYAMLNode(&doc); err == nil {
		t.Fatal("expected deeply nested YAML to be rejected")
	}

	// Exceeds node budget (20,000)
	var b strings.Builder
	b.WriteString("items:\n")
	for i := 0; i < 20005; i++ {
		b.WriteString("  - a\n")
	}
	var bigDoc yaml.Node
	if err := yaml.Unmarshal([]byte(b.String()), &bigDoc); err != nil {
		t.Fatalf("unexpected yaml parse error: %v", err)
	}
	if err := validateMihomoYAMLNode(&bigDoc); err == nil {
		t.Fatal("expected YAML exceeding 20,000 nodes to be rejected")
	}
}

func TestNativeOpenVPNNetnsAndHysteria2StrictObfs(t *testing.T) {
	rawOVPN := []byte(`{"type":"openvpn-client","tag":"ov1","server":"vpn.example","server_port":1194,"netns":"vpn-ns"}`)
	cand, err := fromSingBoxOpenVPNEndpoint(rawOVPN)
	if err != nil {
		t.Fatalf("expected openvpn-client with netns to import cleanly, got %v", err)
	}
	if cand.OpenVPN == nil || cand.OpenVPN.NetworkNamespace != "vpn-ns" {
		t.Fatalf("expected NetworkNamespace 'vpn-ns', got %+v", cand.OpenVPN)
	}

	rawHy2 := []byte(`{"type":"hysteria2","tag":"h2","server":"hy2.example","server_port":443,"password":"pw","obfs":{"type":"salamander","password":"obfs","unknown_field":123}}`)
	if _, err := fromSingBox(rawHy2); err == nil {
		t.Fatal("expected unknown field in hysteria2 obfs to be rejected by strictDecode")
	}
}

func TestXrayUnprefixedDomainMapsToKeyword(t *testing.T) {
	expr, err := parseXrayProfileMatch("domain", "example.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if expr.Op != "domain-keyword" || expr.Value != "example.com" {
		t.Fatalf("expected domain-keyword for unprefixed Xray domain, got %+v", expr)
	}
}

func TestOpenVPNCaseInsensitiveDirectivesAndCIDRRouteArgs(t *testing.T) {
	profile := strings.Join([]string{
		"client",
		"remote vpn.example 1194 udp",
		"RENEG-BYTES 1024",
		"COMPRESS stub-v2",
	}, "\n")
	cands, err := parseOpenVPN([]byte(profile))
	if err != nil {
		t.Fatalf("expected uppercase RENEG-BYTES/COMPRESS to parse, got %v", err)
	}
	if len(cands) != 1 || cands[0].OpenVPN == nil || cands[0].OpenVPN.RenegotiateBytes == nil || *cands[0].OpenVPN.RenegotiateBytes != 1024 {
		t.Fatalf("expected RenegotiateBytes=1024, got %+v", cands)
	}
	if cands[0].OpenVPN.Compression != "stub-v2" {
		t.Fatalf("expected Compression='stub-v2', got %q", cands[0].OpenVPN.Compression)
	}

	if _, err := parseOpenVPNIPv4Route([]string{"10.0.0.0/8", "10.0.0.1"}); err == nil {
		t.Fatal("expected CIDR route with extra gateway argument to be rejected")
	}
}
