package importer

import (
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/resources"
)

func TestParseMihomoProfileImportsGroupsRulesAndFallback(t *testing.T) {
	content := `
proxies:
  - name: west
    type: socks5
    server: 192.0.2.10
    port: 1080
    username: alice
    password: secret
  - name: east
    type: socks5
    server: 192.0.2.11
    port: 1080
    username: bob
    password: secret
proxy-groups:
  - name: automatic
    type: url-test
    proxies: [west, east]
    include-all: true
    url: https://example.com/health
    interval: 300
    tolerance: 50
  - name: proxy
    type: select
    proxies: [automatic, west, DIRECT]
    icon: https://example.com/proxy.png
rules:
  - DOMAIN-SUFFIX,example.org,proxy
  - IP-CIDR,192.0.2.0/24,DIRECT
  - MATCH,proxy
dns:
  enable: true
`
	profile, warnings, err := ParseMihomoProfile(ClientProfileImportRequest{
		ProfileID: "imported", Name: "Imported", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Endpoints) != 2 || len(profile.Groups) != 2 || len(profile.Rules) != 2 {
		t.Fatalf("profile structure mismatch: endpoints=%d groups=%d rules=%d", len(profile.Endpoints), len(profile.Groups), len(profile.Rules))
	}
	if profile.DefaultAction.Kind != "group" || profile.Groups[1].Kind != "manual" || profile.Groups[1].Members[0].Kind != "group" {
		t.Fatalf("group/default action not preserved: %+v %+v", profile.DefaultAction, profile.Groups)
	}
	if profile.Groups[0].Dynamic == nil {
		t.Fatal("include-all membership was not preserved")
	}
	if profile.Rules[0].Match.Op != "domain-suffix" || profile.Rules[0].Action.Ref != profile.Groups[1].ID || profile.Rules[1].Action.Kind != "direct" {
		t.Fatalf("rules not preserved: %+v", profile.Rules)
	}
	if profile.Endpoints[0].OwnerID != "alice" || profile.Endpoints[0].Connection.Username == "" {
		t.Fatal("imported credentials or owner were lost")
	}
	if len(warnings) == 0 {
		t.Fatal("non-profile settings should be reported")
	}
	if len(warnings[0].Sections) != 1 || warnings[0].Sections[0] != "DNS" {
		t.Fatalf("diagnostics should list only non-imported sections: %+v", warnings)
	}
	if len(warnings) != 2 || warnings[1].Sections[0] != "策略组外观" {
		t.Fatalf("dropped group appearance should be disclosed: %+v", warnings)
	}
	if err := domain.ValidateClientProfile(profile); err != nil {
		t.Fatalf("imported IR is invalid: %v", err)
	}
}

func TestParseMihomoProfileImportsMappedRuleProvider(t *testing.T) {
	file, err := resources.AcceptRuleFile(domain.RuleResource{
		ID: "accepted-rules", OwnerID: "alice", Name: "Private rules",
		UpdatePolicy: "follow", Formats: []domain.RuleResourceFormat{{Format: "mihomo-text", Behavior: "domain"}},
	}, []byte("example.org\n"))
	if err != nil {
		t.Fatal(err)
	}
	content := []byte(`proxies:
  - name: west
    type: socks5
    server: 192.0.2.10
    port: 1080
proxy-groups: []
rule-providers:
  private:
    type: file
    behavior: domain
    format: text
    path: ./rules/private.txt
rules:
  - RULE-SET,private,DIRECT
  - MATCH,DIRECT
`)
	names, providers, err := MihomoUsedRuleProviders(content)
	if err != nil || len(names) != 1 || names[0] != "private" || providers["private"].Path == "" {
		t.Fatalf("used provider discovery failed: names=%v providers=%v err=%v", names, providers, err)
	}
	profile, _, err := ParseMihomoProfile(ClientProfileImportRequest{
		ProfileID: "imported", Name: "Imported", OwnerID: "alice", Revision: "r1", Content: content,
		Resources: map[string]domain.RuleResource{"private": file.Resource},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Resources) != 1 || len(profile.Rules) != 1 || profile.Rules[0].Match.Op != "resource" || profile.Rules[0].Match.Value != file.Resource.ID {
		t.Fatalf("resource rule was not preserved: %+v", profile)
	}
	if err := domain.ValidateClientProfile(profile); err != nil {
		t.Fatalf("invalid imported profile: %v", err)
	}
	remoteProvider := MihomoRuleProvider{Type: "http", Behavior: "domain", Format: "text", URL: "https://rules.example/list", Interval: 3600}
	remoteResource := file.Resource
	remoteResource.IntervalSeconds = remoteProvider.Interval
	if !MihomoProviderResourceMatches(remoteProvider, remoteResource) {
		t.Fatal("matching remote provider metadata was rejected")
	}
	remoteResource.IntervalSeconds++
	if MihomoProviderResourceMatches(remoteProvider, remoteResource) {
		t.Fatal("provider refresh interval mismatch was accepted")
	}
}

func TestParseMihomoProfileRejectsUnrepresentableRules(t *testing.T) {
	content := `
proxies:
  - name: west
    type: socks5
    server: 192.0.2.10
    port: 1080
proxy-groups: []
rules:
  - RULE-SET,private,DIRECT
`
	if _, _, err := ParseMihomoProfile(ClientProfileImportRequest{
		ProfileID: "imported", Name: "Imported", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	}); err == nil {
		t.Fatal("unavailable rule resource was silently dropped")
	}
}

func TestParseMihomoProfileRejectsDuplicateKeysAndAliases(t *testing.T) {
	for name, content := range map[string]string{
		"duplicate YAML key": "proxies: []\nproxies: []\nproxy-groups: []\nrules: []\n",
		"duplicate JSON key": `{"proxies":[],"proxies":[],"proxy-groups":[],"rules":[]}`,
		"YAML alias":         "defaults: &defaults {type: socks5}\nproxies: [{name: west, server: 192.0.2.10, port: 1080, <<: *defaults}]\nproxy-groups: []\nrules: []\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := ParseMihomoProfile(ClientProfileImportRequest{
				ProfileID: "imported", Name: "Imported", OwnerID: "alice", Revision: "r1", Content: []byte(content),
			}); err == nil {
				t.Fatal("ambiguous YAML/JSON keys were accepted")
			}
		})
	}
}

func TestParseMihomoProfileSupportsProxyProvidersOnlyAndUnknownGroupFields(t *testing.T) {
	for name, content := range map[string]string{
		"missing proxies": `
proxy-providers:
  airport:
    type: http
    url: https://example.com/sub
proxy-groups:
  - name: Auto
    type: url-test
    url: https://example.com/health
    interval: 300
    use: [airport]
    filter: "HK|SG"
    exclude-filter: "Expired"
    lazy: true
    expected-status: 204
rules:
  - MATCH,Auto
`,
		"null proxies": `
proxies:
proxy-providers:
  airport:
    type: http
    url: https://example.com/sub
proxy-groups:
  - name: Select
    type: select
    use: [airport]
    exclude-type: direct
rules:
  - MATCH,Select
`,
	} {
		t.Run(name, func(t *testing.T) {
			profile, warnings, err := ParseMihomoProfile(ClientProfileImportRequest{
				ProfileID: "imported", Name: "Imported", OwnerID: "alice", Revision: "r1", Content: []byte(content),
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(profile.Endpoints) != 0 || len(profile.Groups) != 1 {
				t.Fatalf("unexpected profile shape: endpoints=%d groups=%d", len(profile.Endpoints), len(profile.Groups))
			}
			if len(warnings) == 0 {
				t.Fatal("expected proxy-providers warning")
			}
		})
	}
}

func TestParseMihomoProfileIncludeAllWithProxyProvidersOnlySetsEmptyFallback(t *testing.T) {
	content := `
proxy-providers:
  airport:
    type: http
    url: https://example.com/sub
proxy-groups:
  - name: All
    type: select
    include-all: true
rules:
  - MATCH,All
`
	profile, warnings, err := ParseMihomoProfile(ClientProfileImportRequest{
		ProfileID: "imported", Name: "Imported", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(profile.Groups) != 1 || profile.Groups[0].Dynamic == nil || profile.Groups[0].EmptyFallback != "direct" {
		t.Fatalf("expected include-all group to set EmptyFallback=direct: %+v", profile.Groups)
	}
	if len(warnings) == 0 {
		t.Fatal("expected proxy-providers warning")
	}
	if err := domain.ValidateClientProfile(profile); err != nil {
		t.Fatalf("imported profile should validate: %v", err)
	}
}

func TestParseMihomoProfilePreservesSkippedNodeWarnings(t *testing.T) {
	content := `
proxies:
  - name: west
    type: socks5
    server: 192.0.2.10
    port: 1080
  - name: broken
    type: socks5
    server: 192.0.2.11
    port: 0
proxy-groups:
  - name: proxy
    type: select
    proxies: [west]
rules:
  - MATCH,proxy
`
	profile, warnings, err := ParseMihomoProfile(ClientProfileImportRequest{
		ProfileID: "imported", Name: "Imported", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(profile.Endpoints) != 1 {
		t.Fatalf("expected 1 valid endpoint, got %d", len(profile.Endpoints))
	}
	foundSkipped := false
	for _, w := range warnings {
		if w.Code == "skipped-node" {
			foundSkipped = true
			break
		}
	}
	if !foundSkipped {
		t.Fatalf("expected skipped-node warning to be preserved, got %+v", warnings)
	}
}

func TestParseAutoDetectsMihomoJSONWithProxyProvidersOnly(t *testing.T) {
	content := `{"proxy-providers":{"airport":{"type":"http","url":"https://example.com/sub"}},"proxy-groups":[],"rules":["MATCH,DIRECT"]}`
	res, err := Parse(Request{
		SourceID: "src-1", SourceName: "sub", OwnerID: "alice", SnapshotID: "snap-1", Format: "auto", Data: []byte(content),
	})
	if err != nil {
		t.Fatalf("expected auto-detect to accept mihomo JSON with proxy-providers: %v", err)
	}
	if len(res.Snapshot.Endpoints) != 0 {
		t.Fatalf("expected 0 endpoints, got %d", len(res.Snapshot.Endpoints))
	}
}
