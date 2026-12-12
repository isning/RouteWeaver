package importer

import (
	"strings"
	"testing"

	"routeweaver/internal/domain"
)

func TestParseSingBoxProfileImportsDNSResolversAndDomainRules(t *testing.T) {
	content := `{"outbounds":[{"type":"socks","tag":"west","server":"192.0.2.10","server_port":1080},{"type":"direct","tag":"direct"}],"route":{"final":"direct"},"dns":{"servers":[{"type":"udp","tag":"primary","server":"1.1.1.1"},{"type":"tcp","tag":"internal","server":"192.0.2.53","server_port":5353}],"rules":[{"domain":["login.internal.example"],"server":"primary"},{"domain_suffix":["internal.example"],"server":"internal"}],"final":"primary"}}`
	profile, warnings, err := ParseSingBoxProfile(ClientProfileImportRequest{
		ProfileID: "dns-import", Name: "DNS import", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err != nil {
		t.Fatal(err)
	}
	if profile.Runtime.DNS == nil || len(profile.Runtime.DNS.Servers) != 2 || profile.Runtime.DNS.Final != profile.Runtime.DNS.Servers[0].ID || len(profile.Runtime.DNS.Rules) != 2 {
		t.Fatalf("sing-box DNS config was not imported: %+v", profile.Runtime.DNS)
	}
	if profile.Runtime.DNS.Rules[0].Match != "domain" || profile.Runtime.DNS.Rules[1].Match != "domain-suffix" {
		t.Fatalf("sing-box DNS rule order changed: %+v", profile.Runtime.DNS.Rules)
	}
	for _, warning := range warnings {
		for _, section := range warning.Sections {
			if section == "DNS" || strings.HasPrefix(section, "DNS ") {
				t.Fatalf("fully represented DNS settings produced omission warnings: %+v", warnings)
			}
		}
	}
	if err := domain.ValidateClientProfile(profile); err != nil {
		t.Fatalf("imported DNS profile is invalid: %v", err)
	}
}

func TestParseSingBoxProfileReportsUnsupportedDNSOptionsAndRejectsChangedRules(t *testing.T) {
	base := `"outbounds":[{"type":"socks","tag":"west","server":"192.0.2.10","server_port":1080},{"type":"direct","tag":"direct"}],"route":{"final":"direct"}`
	unsupportedOptions := `{` + base + `,"dns":{"servers":[{"type":"udp","tag":"primary","server":"1.1.1.1"},{"type":"fakeip","tag":"fake"}],"final":"primary","disable_cache":true}}`
	profile, warnings, err := ParseSingBoxProfile(ClientProfileImportRequest{
		ProfileID: "dns-import", Name: "DNS import", OwnerID: "alice", Revision: "r1", Content: []byte(unsupportedOptions),
	})
	if err != nil {
		t.Fatal(err)
	}
	if profile.Runtime.DNS == nil || len(profile.Runtime.DNS.Servers) != 1 || len(warnings) == 0 {
		t.Fatalf("unsupported DNS settings were silently lost: profile=%+v warnings=%+v", profile.Runtime.DNS, warnings)
	}
	changedRule := `{` + base + `,"dns":{"servers":[{"type":"udp","tag":"primary","server":"1.1.1.1"}],"rules":[{"domain_suffix":["internal.example"],"query_type":"A","server":"primary"}],"final":"primary"}}`
	if _, _, err := ParseSingBoxProfile(ClientProfileImportRequest{
		ProfileID: "dns-import", Name: "DNS import", OwnerID: "alice", Revision: "r1", Content: []byte(changedRule),
	}); err == nil {
		t.Fatal("accepted a DNS rule with a selector the profile model cannot preserve")
	}
}
