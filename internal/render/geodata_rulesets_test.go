package render

import (
	"encoding/json"
	"strings"
	"testing"

	"routeweaver/internal/domain"
)

func geodataProfile(rules ...domain.PolicyRule) domain.ClientProfileIR {
	return domain.ClientProfileIR{
		SchemaVersion: "1.0",
		ID:            "geo-profile",
		OwnerID:       "owner",
		Revision:      "1",
		Name:          "Geo profile",
		Endpoints: []domain.ClientEndpoint{{
			ID: "ep-1", OwnerID: "owner", Origin: "imported", Name: "US 1",
			Connection: domain.Connection{Protocol: "shadowsocks", Host: "198.51.100.1", Port: 8388, Method: "aes-256-gcm", Password: "secret"},
		}},
		Groups:        []domain.PolicyGroup{{ID: "proxy", Name: "Proxy", Kind: "manual", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "ep-1"}}}},
		Rules:         rules,
		DefaultAction: domain.ActionRef{Kind: "group", Ref: "proxy"},
	}
}

func geodataRules() []domain.PolicyRule {
	return []domain.PolicyRule{
		{ID: "cn-ip", Match: domain.MatchExpression{Op: "geoip", Value: "cn"}, Action: domain.ActionRef{Kind: "direct"}},
		{ID: "not-cn-ip", Match: domain.MatchExpression{Op: "geoip", Value: "!cn"}, Action: domain.ActionRef{Kind: "group", Ref: "proxy"}},
		{ID: "google-cn", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
			{Op: "geosite", Value: "google@cn"},
			{Op: "network", Value: "tcp"},
		}}, Action: domain.ActionRef{Kind: "direct"}},
	}
}

func TestMihomoClientCompilesGeoDataToSharedMRSRuleSets(t *testing.T) {
	result, err := DefaultClients().Render(geodataProfile(geodataRules()...), Target{AdapterID: "mihomo", Version: MihomoVersion}, FullConfig)
	if err != nil {
		t.Fatalf("mihomo rejected compilable GeoIP/GeoSite rules: %v", err)
	}
	content := result.Artifacts[0].Content
	for _, want := range []string{
		"RULE-SET,rw-geo-geoip-cn,DIRECT",
		"NOT,((RULE-SET,rw-geo-geoip-cn)),",
		"AND,((RULE-SET,rw-geo-geosite-google_at_cn),(NETWORK,tcp)),DIRECT",
		"https://github.com/MetaCubeX/meta-rules-dat/raw/meta/geo/geoip/cn.mrs",
		"https://github.com/MetaCubeX/meta-rules-dat/raw/meta/geo/geosite/google@cn.mrs",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("mihomo output is missing %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, "GEOIP") || strings.Contains(content, "GEOSITE") {
		t.Fatalf("mihomo output fell back to implicit native geodata:\n%s", content)
	}
	if got := strings.Count(content, "geo/geoip/cn.mrs"); got != 1 {
		t.Fatalf("expected one shared GeoIP provider, got %d:\n%s", got, content)
	}
	if len(result.Resources) != 2 {
		t.Fatalf("expected two generated remote rule-set dependencies, got %#v", result.Resources)
	}
	for _, resource := range result.Resources {
		pf := resource.PrimaryFormat()
		if pf.Location != "remote" || resource.UpdatePolicy != "follow" || pf.Digest != "" || pf.Format != "mrs" {
			t.Fatalf("generated rule set must be an unaccepted remote follow reference: %#v", resource)
		}
	}
}

func TestSingBoxClientCompilesGeoDataToSRSRuleSets(t *testing.T) {
	result, err := DefaultClients().Render(geodataProfile(geodataRules()...), Target{AdapterID: "sing-box", Version: ClientSingBoxVersion}, FullConfig)
	if err != nil {
		t.Fatalf("sing-box rejected compilable GeoIP/GeoSite rules: %v", err)
	}
	var config struct {
		Route struct {
			Rules   []map[string]any `json:"rules"`
			RuleSet []map[string]any `json:"rule_set"`
		} `json:"route"`
	}
	if err := json.Unmarshal([]byte(result.Artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	urls := map[string]string{}
	for _, set := range config.Route.RuleSet {
		if set["format"] != "binary" || set["type"] != "remote" {
			t.Fatalf("generated rule set must be a remote SRS file: %#v", set)
		}
		urls[set["tag"].(string)] = set["url"].(string)
	}
	if urls["rw-geo-geoip-cn"] != "https://github.com/MetaCubeX/meta-rules-dat/raw/sing/geo/geoip/cn.srs" ||
		urls["rw-geo-geosite-google_at_cn"] != "https://github.com/MetaCubeX/meta-rules-dat/raw/sing/geo/geosite/google@cn.srs" {
		t.Fatalf("unexpected rule-set URLs: %#v", urls)
	}
	content := result.Artifacts[0].Content
	if !strings.Contains(content, `"invert": true`) {
		t.Fatalf("GeoIP negation was not preserved as an inverted rule set:\n%s", content)
	}
}

func TestXrayClientKeepsNativeGeoData(t *testing.T) {
	rules := []domain.PolicyRule{
		{ID: "cn-ip", Match: domain.MatchExpression{Op: "geoip", Value: "cn"}, Action: domain.ActionRef{Kind: "direct"}},
		{ID: "google", Match: domain.MatchExpression{Op: "geosite", Value: "google"}, Action: domain.ActionRef{Kind: "group", Ref: "proxy"}},
	}
	result, err := DefaultClients().Render(geodataProfile(rules...), Target{AdapterID: "xray", Version: ClientXrayVersion}, FullConfig)
	if err != nil {
		t.Fatalf("xray rejected native GeoIP/GeoSite rules: %v", err)
	}
	content := result.Artifacts[0].Content
	if !strings.Contains(content, `"geoip:cn"`) || !strings.Contains(content, `"geosite:google"`) {
		t.Fatalf("xray output did not keep native categories:\n%s", content)
	}
	if len(result.Resources) != 0 {
		t.Fatalf("xray must not receive generated rule-set files: %#v", result.Resources)
	}
}

func TestGeoDataRuleSetRefusesReservedResourceIdentity(t *testing.T) {
	profile := geodataProfile(domain.PolicyRule{ID: "cn-ip", Match: domain.MatchExpression{Op: "geoip", Value: "cn"}, Action: domain.ActionRef{Kind: "direct"}})
	profile.Resources = []domain.RuleResource{{
		ID: "rw-geo-geoip-cn", OwnerID: "owner", Name: "Own", Visibility: "public",

		UpdatePolicy: "follow", IntervalSeconds: 3600, Formats: []domain.RuleResourceFormat{{Revision: "1",
			Digest: "sha256:" + strings.Repeat("b", 64), Format: "mrs", Behavior: "ipcidr", Location: "remote",
			URL: "https://rules.example/cn.mrs"}},
	}}
	if _, err := DefaultClients().Render(profile, Target{AdapterID: "mihomo", Version: MihomoVersion}, FullConfig); err == nil || !strings.Contains(err.Error(), "RULE_RESOURCE_CONFLICT") {
		t.Fatalf("expected an explicit identity conflict instead of silently sharing a user file, got %v", err)
	}
}
