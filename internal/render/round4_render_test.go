package render

import (
	"net/url"
	"reflect"
	"strings"
	"testing"

	"routeweaver/internal/domain"
)

func TestWalkSingBoxSafetyNodeForbidHostPaths(t *testing.T) {
	rejected := []struct {
		name string
		tree map[string]any
	}{
		{
			name: "log.output",
			tree: map[string]any{"log": map[string]any{"output": "/var/log/sing-box.log"}},
		},
		{
			name: "experimental.cache_file.path",
			tree: map[string]any{"experimental": map[string]any{"cache_file": map[string]any{"enabled": true, "path": "/tmp/cache.db"}}},
		},
		{
			name: "route.dhcp_lease_files",
			tree: map[string]any{"route": map[string]any{"dhcp_lease_files": []any{"/var/lib/dhcp/dhclient.leases"}}},
		},
		{
			name: "network_namespaces.path",
			tree: map[string]any{"network_namespaces": []any{map[string]any{"tag": "ns1", "path": "/var/run/netns/ns1"}}},
		},
		{
			name: "network_namespaces.pid_file",
			tree: map[string]any{"network_namespaces": []any{map[string]any{"tag": "ns1", "pid_file": "/var/run/ns1.pid"}}},
		},
		{
			name: "suffix _directory",
			tree: map[string]any{"certificate": map[string]any{"store_directory": "/etc/ssl/certs"}},
		},
		{
			name: "suffix _file",
			tree: map[string]any{"outbounds": []any{map[string]any{"type": "direct", "tag": "d", "key_file": "/etc/secret"}}},
		},
		{
			name: "local rule_set path",
			tree: map[string]any{"route": map[string]any{"rule_set": []any{map[string]any{"tag": "rs1", "type": "local", "path": "/etc/rules.srs"}}}},
		},
		{
			name: "hosts dns server path",
			tree: map[string]any{"dns": map[string]any{"servers": []any{map[string]any{"tag": "h1", "type": "hosts", "path": "/etc/hosts"}}}},
		},
	}

	for _, tc := range rejected {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			if err := walkSingBoxSafetyTree(tc.tree, "", true, true, serverNativeError); err == nil {
				t.Fatalf("expected %s to be rejected when forbidHostPaths=true", tc.name)
			}
		})
	}

	allowed := map[string]any{
		"outbounds": []any{
			map[string]any{
				"type": "vless",
				"tag":  "ws-out",
				"transport": map[string]any{
					"type": "ws",
					"path": "/ws-endpoint",
				},
			},
		},
		"dns": map[string]any{
			"servers": []any{
				map[string]any{
					"tag":    "doh",
					"type":   "https",
					"server": "1.1.1.1",
					"path":   "/dns-query",
				},
			},
		},
	}
	if err := walkSingBoxSafetyTree(allowed, "", true, true, serverNativeError); err != nil {
		t.Fatalf("expected HTTP/WS/DoH URL paths to be allowed, got %v", err)
	}
}

func TestSingBoxMatchMixedPortsAndRanges(t *testing.T) {
	got := singboxMatch(domain.MatchExpression{Op: "destination-port", Value: "80,8000-8080,443"})
	if _, hasPort := got["port"]; hasPort {
		t.Fatalf("did not expect port alongside port_range: %#v", got)
	}
	want := []string{"80:80", "8000:8080", "443:443"}
	if !reflect.DeepEqual(got["port_range"], want) {
		t.Fatalf("got port_range=%#v, want %#v", got["port_range"], want)
	}

	gotSrc := singboxMatch(domain.MatchExpression{Op: "source-port", Value: "53,1000-2000"})
	if _, hasSrcPort := gotSrc["source_port"]; hasSrcPort {
		t.Fatalf("did not expect source_port alongside source_port_range: %#v", gotSrc)
	}
	wantSrc := []string{"53:53", "1000:2000"}
	if !reflect.DeepEqual(gotSrc["source_port_range"], wantSrc) {
		t.Fatalf("got source_port_range=%#v, want %#v", gotSrc["source_port_range"], wantSrc)
	}

	gotSingle := singboxMatch(domain.MatchExpression{Op: "destination-port", Value: "80,443"})
	if _, hasRange := gotSingle["port_range"]; hasRange {
		t.Fatalf("did not expect port_range for single-only ports: %#v", gotSingle)
	}
	if !reflect.DeepEqual(gotSingle["port"], []int{80, 443}) {
		t.Fatalf("got port=%#v, want [80 443]", gotSingle["port"])
	}
}

func TestWriteOpenVPNDirectiveRejectsInjectionTokens(t *testing.T) {
	badValues := []string{
		"vpn.example.com name\t--script-security",
		"vpn.example.com extra",
		`TLS-ECDHE "injected"`,
		`TLS-ECDHE 'injected'`,
		`TLS-ECDHE\injected`,
		"prime256v1\x0bsecp384r1",
	}
	for _, v := range badValues {
		var b strings.Builder
		if err := writeOpenVPNDirective(&b, "tls-cipher", v); err == nil {
			t.Fatalf("expected writeOpenVPNDirective to reject %q", v)
		}
	}

	var b strings.Builder
	if err := writeOpenVPNDirective(&b, "verify-x509-name", "vpn.example.com", "name"); err != nil {
		t.Fatalf("expected valid multi-token directive, got %v", err)
	}
	if b.String() != "verify-x509-name vpn.example.com name\n" {
		t.Fatalf("unexpected directive output: %q", b.String())
	}

	b.Reset()
	if err := writeOpenVPNDirective(&b, "verify-x509-name", "vpn.example.com name", "name"); err == nil {
		t.Fatal("expected space in ServerName token to be rejected")
	}
}

func TestHysteriaShareLinkOmitsZeroIntegers(t *testing.T) {
	conn := domain.Connection{
		Protocol: "hysteria",
		Host:     "hy.example.com",
		Port:     443,
		Password: "secret",
		TLS:      &domain.TLSOptions{Enabled: true, ServerName: "hy.example.com"},
		Hysteria: &domain.HysteriaOptions{Obfs: "salamander"},
	}
	raw := hysteriaShareLink(conn, "hy1")
	if raw == "" {
		t.Fatal("expected non-empty hysteria share link")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse share link: %v", err)
	}
	q := parsed.Query()
	for _, forbidden := range []string{"upmbps", "downmbps", "hopInterval"} {
		if q.Has(forbidden) {
			t.Fatalf("expected %s to be omitted when zero, got %q", forbidden, raw)
		}
	}

	conn.Hysteria.UpMbps = 50
	conn.Hysteria.DownMbps = 100
	conn.Hysteria.HopIntervalSeconds = 30
	rawWithNums := hysteriaShareLink(conn, "hy1")
	parsedWithNums, err := url.Parse(rawWithNums)
	if err != nil {
		t.Fatalf("parse share link with values: %v", err)
	}
	q2 := parsedWithNums.Query()
	if q2.Get("upmbps") != "50" || q2.Get("downmbps") != "100" || q2.Get("hopInterval") != "30" {
		t.Fatalf("expected positive params to be included, got %q", rawWithNums)
	}
}

func TestShadowsocksWithShadowTLSOmittedFromShareLinks(t *testing.T) {
	conn := domain.Connection{
		Protocol: "shadowsocks",
		Host:     "ss.example.com",
		Port:     443,
		Method:   "aes-128-gcm",
		Password: "secret",
		ShadowTLS: &domain.ShadowTLSClient{
			Version:    3,
			Password:   "stls-pass",
			ServerName: "tls.example.com",
		},
	}
	profile := domain.ClientProfileIR{
		Endpoints: []domain.ClientEndpoint{{ID: "ep1", Name: "ss-stls", Connection: conn}},
	}
	if got := ClientShareLinks(profile, map[string]string{"ep1": "ss-stls"}); got != "" {
		t.Fatalf("expected empty share link for shadowsocks+shadowtls, got %q", got)
	}
}

func TestHysteriaShareLinkFallsBackOnIncompatiblePortHoppingAndMultiNetwork(t *testing.T) {
	conn := domain.Connection{
		Protocol: "hysteria",
		Host:     "hy.example.com",
		Port:     443,
		Password: "secret",
		TLS:      &domain.TLSOptions{Enabled: true, ServerName: "hy.example.com"},
		Hysteria: &domain.HysteriaOptions{
			Network:     []string{"tcp", "udp"},
			ServerPorts: []string{"1000:2000"},
		},
	}
	raw := hysteriaShareLink(conn, "hy1")
	if raw == "" {
		t.Fatal("expected hysteria share link to fall back instead of dropping")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse share link: %v", err)
	}
	if parsed.Host != "hy.example.com:443" {
		t.Fatalf("expected fallback to connection.Port 443, got host %q", parsed.Host)
	}
	if parsed.Query().Has("protocol") {
		t.Fatalf("expected protocol param omitted for multi-network, got %q", raw)
	}
}

func TestXrayBestEffortDowngradesAutomaticGroupsBelowTwoMembers(t *testing.T) {
	vless := domain.ClientEndpoint{
		ID:      "ep-vless",
		Name:    "VLESS",
		OwnerID: "owner",
		Origin:  "imported",
		Connection: domain.Connection{
			Protocol: "vless",
			Host:     "vless.example.com",
			Port:     443,
			UUID:     "00000000-0000-4000-8000-000000000001",
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "vless.example.com"},
		},
	}
	hy2 := domain.ClientEndpoint{
		ID:      "ep-hy2",
		Name:    "HY2",
		OwnerID: "owner",
		Origin:  "imported",
		Connection: domain.Connection{
			Protocol: "hysteria2",
			Host:     "hy2.example.com",
			Port:     443,
			Password: "secret",
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "hy2.example.com"},
		},
	}
	fallback := vless
	fallback.ID = "ep-fallback"
	fallback.Name = "Fallback"
	profile := domain.ClientProfileIR{
		SchemaVersion: "1.0",
		ID:            "p1",
		Name:          "Xray Best Effort",
		OwnerID:       "owner",
		Revision:      "r1",
		Endpoints:     []domain.ClientEndpoint{vless, hy2, fallback},
		Groups: []domain.PolicyGroup{
			{
				ID:                     "g-auto",
				Name:                   "Auto",
				Kind:                   "url-test",
				TestURL:                "https://www.gstatic.com/generate_204",
				IntervalSeconds:        300,
				XrayFallbackEndpointID: "ep-fallback",
				Members: []domain.ActionRef{
					{Kind: "endpoint", Ref: "ep-vless"},
					{Kind: "endpoint", Ref: "ep-hy2"},
				},
			},
			{
				ID:              "g-lb",
				Name:            "LB",
				Kind:            "load-balance",
				Strategy:        "least-load",
				TestURL:         "https://www.gstatic.com/generate_204",
				IntervalSeconds: 300,
				XrayLeastLoad:   &domain.XrayLeastLoad{Expected: 2},
				Members: []domain.ActionRef{
					{Kind: "endpoint", Ref: "ep-hy2"},
				},
			},
		},
		DefaultAction: domain.ActionRef{Kind: "group", Ref: "g-auto"},
	}
	res, err := DefaultClients().Render(profile, Target{AdapterID: "xray", Version: ClientXrayVersion}, FullConfig)
	if err != nil {
		t.Fatalf("expected xray render to succeed after downgrading groups, got %v", err)
	}
	if len(res.Artifacts) == 0 {
		t.Fatal("expected rendered artifact")
	}
}
