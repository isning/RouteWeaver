package render

import (
	"strings"
	"testing"

	"routeweaver/internal/domain"
)

func TestRenderClientResolvesRuleResourceFormats(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	profile := domain.ClientProfileIR{
		SchemaVersion: "1.0",
		ID:            "variant-profile",
		OwnerID:       "owner",
		Revision:      "1",
		Name:          "Multi-format profile",
		Endpoints: []domain.ClientEndpoint{
			{
				ID:      "ep-1",
				OwnerID: "owner",
				Origin:  "imported",
				Name:    "US 1",
				Connection: domain.Connection{
					Protocol: "shadowsocks",
					Host:     "198.51.100.1",
					Port:     8388,
					Method:   "aes-256-gcm",
					Password: "secret",
				},
			},
		},
		Groups: []domain.PolicyGroup{
			{
				ID:      "grp-main",
				Name:    "Main",
				Kind:    "manual",
				Members: []domain.ActionRef{{Kind: "endpoint", Ref: "ep-1"}},
			},
		},
		Resources: []domain.RuleResource{
			{
				ID:              "res-openai",
				OwnerID:         "owner",
				Name:            "OpenAI",
				Visibility:      "public",
				UpdatePolicy:    "follow",
				IntervalSeconds: 86400,
				Formats: []domain.RuleResourceFormat{
					{
						Revision: "v1",
						Digest:   digest,
						Format:   "mrs",
						Behavior: "domain",
						Location: "remote",
						URL:      "https://rules.example/meta/openai.mrs",
					},
					{
						Revision:      "v1",
						Digest:        digest,
						Format:        "srs",
						FormatVersion: 3,
						Location:      "remote",
						URL:           "https://rules.example/sing/openai.srs",
					},
				},
			},
		},
		Rules: []domain.PolicyRule{
			{
				ID:     "rule-openai",
				Match:  domain.MatchExpression{Op: "resource", Value: "res-openai"},
				Action: domain.ActionRef{Kind: "group", Ref: "grp-main"},
			},
		},
		DefaultAction: domain.ActionRef{Kind: "direct"},
	}

	reg := DefaultClients()

	mihomoRes, err := reg.Render(profile, Target{AdapterID: "mihomo", Version: MihomoVersion}, FullConfig)
	if err != nil {
		t.Fatalf("mihomo render failed: %v", err)
	}
	if !strings.Contains(mihomoRes.Artifacts[0].Content, "https://rules.example/meta/openai.mrs") {
		t.Fatalf("expected mihomo output to use .mrs URL, got:\n%s", mihomoRes.Artifacts[0].Content)
	}

	sbRes, err := reg.Render(profile, Target{AdapterID: "sing-box", Version: ClientSingBoxVersion}, FullConfig)
	if err != nil {
		t.Fatalf("sing-box render failed: %v", err)
	}
	if !strings.Contains(sbRes.Artifacts[0].Content, "https://rules.example/sing/openai.srs") {
		t.Fatalf("expected sing-box output to use .srs format URL, got:\n%s", sbRes.Artifacts[0].Content)
	}
	if strings.Contains(sbRes.Artifacts[0].Content, "openai.mrs") {
		t.Fatalf("sing-box output must not contain .mrs URL, got:\n%s", sbRes.Artifacts[0].Content)
	}

	// Removing .srs format must restore strict RULE_FORMAT_UNSUPPORTED rejection.
	profile.Resources[0].Formats = profile.Resources[0].Formats[:1]
	if _, err := reg.Render(profile, Target{AdapterID: "sing-box", Version: ClientSingBoxVersion}, FullConfig); err == nil || !strings.Contains(err.Error(), "RULE_FORMAT_UNSUPPORTED") {
		t.Fatalf("expected RULE_FORMAT_UNSUPPORTED without srs format, got: %v", err)
	}
}

func TestValidateRuleResourceFormats(t *testing.T) {
	digest := "sha256:" + strings.Repeat("b", 64)
	mrsFmt := domain.RuleResourceFormat{
		Revision: "v1",
		Digest:   digest,
		Format:   "mrs",
		Behavior: "domain",
		Location: "remote",
		URL:      "https://rules.example/meta/a.mrs",
	}
	base := domain.RuleResource{
		ID:              "res-1",
		Visibility:      "public",
		UpdatePolicy:    "follow",
		IntervalSeconds: 3600,
		Formats:         []domain.RuleResourceFormat{mrsFmt},
	}

	valid := base
	valid.Formats = []domain.RuleResourceFormat{
		mrsFmt,
		{Revision: "v1", Digest: digest, Format: "srs", FormatVersion: 3, Location: "remote", URL: "https://rules.example/sing/a.srs"},
	}
	if err := domain.ValidateRuleResource(valid); err != nil {
		t.Fatalf("expected valid multi-format resource, got %v", err)
	}

	dup := base
	dup.Formats = []domain.RuleResourceFormat{
		mrsFmt,
		{Revision: "v1", Digest: digest, Format: "mrs", Behavior: "domain", Location: "remote", URL: "https://rules.example/meta/b.mrs"},
	}
	if err := domain.ValidateRuleResource(dup); err == nil {
		t.Fatalf("expected duplicate format error")
	}

	badURL := base
	badURL.Formats = []domain.RuleResourceFormat{
		mrsFmt,
		{Revision: "v1", Digest: digest, Format: "srs", Location: "remote", URL: "http://rules.example/sing/a.srs"},
	}
	if err := domain.ValidateRuleResource(badURL); err == nil {
		t.Fatalf("expected non-https format URL error")
	}
}
