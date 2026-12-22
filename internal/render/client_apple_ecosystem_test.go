package render_test

import (
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func multiProtocolAppleFixture() domain.ClientProfileIR {
	return domain.ClientProfileIR{
		SchemaVersion: "1.0",
		Revision:      "1",
		ID:            "apple-multi",
		Name:    "Apple Multi",
		OwnerID: "alice",
		Runtime: domain.ClientRuntime{
			DNS: &domain.DNSIntent{
				Final: "doh",
				Servers: []domain.DNSResolver{
					{ID: "plain", Type: "udp", Address: "223.5.5.5"},
					{ID: "doh", Type: "https", Address: "1.1.1.1", Path: "/dns-query"},
				},
			},
		},
		Endpoints: []domain.ClientEndpoint{
			{
				ID:      "us-reality",
				OwnerID: "alice",
				Name:    "US Reality",
				Origin:  "imported",
				Connection: domain.Connection{
					Protocol: "vless",
					Host:     "198.51.100.10",
					Port:     443,
					UUID:     "11111111-1111-1111-1111-111111111111",
					Flow:     "xtls-rprx-vision",
					TLS: &domain.TLSOptions{
						Enabled:         true,
						ServerName:      "www.microsoft.com",
						Fingerprint: "chrome",
						Reality: &domain.RealityOptions{
							PublicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
							ShortID:   "01ab",
						},
					},
				},
			},
			{
				ID:      "de-anytls",
				OwnerID: "alice",
				Name:    "DE AnyTLS",
				Origin:  "imported",
				Connection: domain.Connection{
					Protocol: "anytls",
					Host:     "198.51.100.20",
					Port:     8443,
					Password: "anytls-secret-fixture",
					TLS: &domain.TLSOptions{
						Enabled:    true,
						ServerName: "de.example.com",
						ALPN:       []string{"h2", "http/1.1"},
					},
				},
			},
			{
				ID:      "uk-hy2",
				OwnerID: "alice",
				Name:    "UK Hysteria2",
				Origin:  "imported",
				Connection: domain.Connection{
					Protocol: "hysteria2",
					Host:     "198.51.100.30",
					Port:     9443,
					Password: "hy2-secret-fixture",
					Hysteria2: &domain.Hysteria2Options{
						DownMbps: 300,
					},
					TLS: &domain.TLSOptions{
						Enabled:    true,
						ServerName: "uk.example.com",
					},
				},
			},
		},
		Resources: []domain.RuleResource{
			{
				ID:              "openai",
				Name:            "OpenAI",
				OwnerID:         "alice",
				Visibility:      "public",
				UpdatePolicy:    "follow",
				IntervalSeconds: 86400,
				Formats: []domain.RuleResourceFormat{
					{
						Format:   "mrs",
						Behavior: "domain",
						Location: "remote",
						URL:      "https://github.com/MetaCubeX/meta-rules-dat/raw/meta/geo/geosite/openai.mrs",
					},
					{
						Format:        "srs",
						FormatVersion: 3,
						Location:      "remote",
						URL:           "https://github.com/MetaCubeX/meta-rules-dat/raw/sing/geo/geosite/openai.srs",
					},
					{
						Format:   "surge-list",
						Behavior: "classical",
						Location: "remote",
						URL:      "https://github.com/MetaCubeX/meta-rules-dat/raw/meta/geo/geosite/classical/openai.list",
					},
				},
			},
		},
		Groups: []domain.PolicyGroup{
			{
				ID:              "auto",
				Name:            "Auto Best",
				Kind:            "url-test",
				Members:         []domain.ActionRef{{Kind: "endpoint", Ref: "us-reality"}, {Kind: "endpoint", Ref: "de-anytls"}, {Kind: "endpoint", Ref: "uk-hy2"}},
				TestURL:         "https://www.gstatic.com/generate_204",
				IntervalSeconds: 300,
			},
			{
				ID:      "select",
				Name:    "Select Proxy",
				Kind:    "manual",
				Members: []domain.ActionRef{{Kind: "group", Ref: "auto"}, {Kind: "endpoint", Ref: "us-reality"}, {Kind: "endpoint", Ref: "de-anytls"}, {Kind: "endpoint", Ref: "uk-hy2"}},
			},
		},
		Rules: []domain.PolicyRule{
			{
				ID:     "block-ads",
				Match:  domain.MatchExpression{Op: "domain-suffix", Value: "ads.example"},
				Action: domain.ActionRef{Kind: "reject"},
			},
			{
				ID:     "ai-route",
				Match:  domain.MatchExpression{Op: "resource", Value: "openai"},
				Action: domain.ActionRef{Kind: "group", Ref: "select"},
			},
			{
				ID:     "cn-direct",
				Match:  domain.MatchExpression{Op: "geoip", Value: "cn"},
				Action: domain.ActionRef{Kind: "direct"},
			},
		},
		DefaultAction: domain.ActionRef{Kind: "group", Ref: "select"},
	}
}

func TestAppleEcosystemClientsRenderFullAndNodesOnlyContracts(t *testing.T) {
	ir := multiProtocolAppleFixture()
	if err := domain.ValidateClientProfile(ir); err != nil {
		t.Fatalf("fixture profile invalid: %v", err)
	}
	clients := render.DefaultClients()

	cases := []struct {
		target           render.Target
		fullPath         string
		nodesPath        string
		fullMustContain  []string
		nodesMustContain []string
	}{
		{
			target:    render.Target{AdapterID: "surge", Version: render.SurgeVersion},
			fullPath:  "surge.conf",
			nodesPath: "surge-nodes.list",
			fullMustContain: []string{
				"[General]",
				"[Proxy]",
				"= vless, 198.51.100.10, 443",
				"reality-public-key=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
				"= anytls, 198.51.100.20, 8443",
				"= hysteria2, 198.51.100.30, 9443",
				"[Proxy Group]",
				"[Rule]",
				"RULE-SET,https://github.com/MetaCubeX/meta-rules-dat/raw/meta/geo/geosite/classical/openai.list,",
				"https://github.com/MetaCubeX/meta-rules-dat/raw/meta/geo/geoip/classical/cn.list,DIRECT",
				"FINAL,",
			},
			nodesMustContain: []string{
				"= vless, 198.51.100.10, 443",
				"= anytls, 198.51.100.20, 8443",
				"= hysteria2, 198.51.100.30, 9443",
			},
		},
		{
			target:    render.Target{AdapterID: "shadowrocket", Version: render.ShadowrocketVersion},
			fullPath:  "shadowrocket.conf",
			nodesPath: "shadowrocket-nodes.txt",
			fullMustContain: []string{
				"[General]",
				"[Proxy]",
				"RULE-SET,https://github.com/MetaCubeX/meta-rules-dat/raw/meta/geo/geosite/classical/openai.list,",
				"FINAL,",
			},
			nodesMustContain: []string{
				"vless://",
				"anytls://",
				"hysteria2://",
			},
		},
		{
			target:    render.Target{AdapterID: "loon", Version: render.LoonVersion},
			fullPath:  "loon.conf",
			nodesPath: "loon-nodes.txt",
			fullMustContain: []string{
				"[General]",
				"[Proxy]",
				"= VLESS, 198.51.100.10, 443",
				"public-key=",
				"= AnyTLS, 198.51.100.20, 8443",
				"= Hysteria2, 198.51.100.30, 9443",
				"[Proxy Group]",
				"[Remote Rule]",
				"https://github.com/MetaCubeX/meta-rules-dat/raw/meta/geo/geosite/classical/openai.list",
				"[Rule]",
				"FINAL,",
			},
			nodesMustContain: []string{
				"= VLESS, 198.51.100.10, 443",
				"= AnyTLS, 198.51.100.20, 8443",
				"= Hysteria2, 198.51.100.30, 9443",
			},
		},
		{
			target:    render.Target{AdapterID: "quanx", Version: render.QuanXVersion},
			fullPath:  "quanx.conf",
			nodesPath: "quanx-nodes.txt",
			fullMustContain: []string{
				"[general]",
				"[server_local]",
				"vless=198.51.100.10:443",
				"vless-flow=xtls-rprx-vision",
				"reality-base64-pubkey=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
				"anytls=198.51.100.20:8443",
				"hysteria2=198.51.100.30:9443",
				"[policy]",
				"[filter_remote]",
				"https://github.com/MetaCubeX/meta-rules-dat/raw/meta/geo/geosite/classical/openai.list",
				"[filter_local]",
				"FINAL, Select Proxy",
			},
			nodesMustContain: []string{
				"vless=198.51.100.10:443",
				"anytls=198.51.100.20:8443",
				"hysteria2=198.51.100.30:9443",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.target.AdapterID, func(t *testing.T) {
			fullRes, err := clients.Render(ir, tc.target, render.FullConfig)
			if err != nil {
				t.Fatalf("FullConfig render failed for %s: %v", tc.target.AdapterID, err)
			}
			if len(fullRes.Artifacts) != 1 || fullRes.Artifacts[0].Path != tc.fullPath {
				t.Fatalf("unexpected FullConfig artifact for %s: %+v", tc.target.AdapterID, fullRes.Artifacts)
			}
			content := fullRes.Artifacts[0].Content
			if strings.Contains(content, ".mrs") || strings.Contains(content, ".srs") {
				t.Fatalf("%s output leaked binary mrs/srs URL:\n%s", tc.target.AdapterID, content)
			}
			for _, needle := range tc.fullMustContain {
				if !strings.Contains(content, needle) {
					t.Fatalf("%s FullConfig missing %q in:\n%s", tc.target.AdapterID, needle, content)
				}
			}

			nodesRes, err := clients.Render(ir, tc.target, render.NodesOnly)
			if err != nil {
				t.Fatalf("NodesOnly render failed for %s: %v", tc.target.AdapterID, err)
			}
			if len(nodesRes.Artifacts) != 1 || nodesRes.Artifacts[0].Path != tc.nodesPath {
				t.Fatalf("unexpected NodesOnly artifact for %s: %+v", tc.target.AdapterID, nodesRes.Artifacts)
			}
			nodesContent := nodesRes.Artifacts[0].Content
			for _, needle := range tc.nodesMustContain {
				if !strings.Contains(nodesContent, needle) {
					t.Fatalf("%s NodesOnly missing %q in:\n%s", tc.target.AdapterID, needle, nodesContent)
				}
			}

			// Contract: removing surge-list format must fail explicitly rather than dropping routing rules.
			withoutList := multiProtocolAppleFixture()
			withoutList.Resources[0].Formats = withoutList.Resources[0].Formats[:2]
			if _, err := clients.Render(withoutList, tc.target, render.FullConfig); err == nil || !strings.Contains(err.Error(), "RULE_FORMAT_UNSUPPORTED") {
				t.Fatalf("%s unexpectedly accepted resource without surge-list/mihomo-text format: %v", tc.target.AdapterID, err)
			}
		})
	}
}
