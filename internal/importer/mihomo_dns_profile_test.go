package importer

import (
	"testing"

	"routeweaver/internal/domain"
)

func TestParseMihomoProfileImportsSupportedDNSResolversAndPolicies(t *testing.T) {
	content := "proxies:\n  - name: west\n    type: socks5\n    server: 192.0.2.10\n    port: 1080\nproxy-groups: []\nrules:\n  - MATCH,DIRECT\ndns:\n  enable: true\n  nameserver:\n    - https://1.1.1.1/dns-query\n  nameserver-policy:\n    '+.internal.example': tcp://192.0.2.53:5353\n    login.internal.example: 192.0.2.54\n"
	profile, warnings, err := ParseMihomoProfile(ClientProfileImportRequest{
		ProfileID: "dns-import", Name: "DNS import", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err != nil {
		t.Fatal(err)
	}
	if profile.Runtime.DNS == nil || len(profile.Runtime.DNS.Servers) != 3 || profile.Runtime.DNS.Final == "" {
		t.Fatalf("DNS resolver set was not imported: %+v", profile.Runtime.DNS)
	}
	if profile.Runtime.DNS.Servers[0].Type != "https" || profile.Runtime.DNS.Servers[0].Address != "1.1.1.1" ||
		profile.Runtime.DNS.Servers[0].Path != "/dns-query" || profile.Runtime.DNS.Servers[0].Port != 443 {
		t.Fatalf("DoH server was not preserved: %+v", profile.Runtime.DNS.Servers[0])
	}
	if len(profile.Runtime.DNS.Rules) != 2 || profile.Runtime.DNS.Rules[0].Match != "domain-suffix" ||
		profile.Runtime.DNS.Rules[1].Match != "domain" {
		t.Fatalf("DNS policy rules were not preserved: %+v", profile.Runtime.DNS.Rules)
	}
	if len(warnings) != 0 {
		t.Fatalf("fully represented DNS settings produced omission warnings: %+v", warnings)
	}
	if err := domain.ValidateClientProfile(profile); err != nil {
		t.Fatalf("imported DNS profile is invalid: %v", err)
	}
}

func TestParseMihomoProfileReportsDNSSettingsItCannotRepresent(t *testing.T) {
	content := "proxies:\n  - name: west\n    type: socks5\n    server: 192.0.2.10\n    port: 1080\nproxy-groups: []\nrules:\n  - MATCH,DIRECT\ndns:\n  enable: true\n  nameserver:\n    - 1.1.1.1\n  fallback:\n    - tls://8.8.8.8\n  nameserver-policy:\n    'geosite:cn': 223.5.5.5\n"
	profile, warnings, err := ParseMihomoProfile(ClientProfileImportRequest{
		ProfileID: "dns-import", Name: "DNS import", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err != nil {
		t.Fatal(err)
	}
	if profile.Runtime.DNS == nil || len(profile.Runtime.DNS.Servers) != 1 || len(profile.Runtime.DNS.Rules) != 0 {
		t.Fatalf("unsupported DNS behavior was partially applied: %+v", profile.Runtime.DNS)
	}
	sections := map[string]bool{}
	for _, warning := range warnings {
		for _, section := range warning.Sections {
			sections[section] = true
		}
	}
	if !sections["DNS 运行选项"] || !sections["DNS 域名策略"] {
		t.Fatalf("unsupported DNS settings were not disclosed: %+v", warnings)
	}
}

func TestParseMihomoProfileHandlesMultipleNameserversAndRejectsUnbootstrappedDoH(t *testing.T) {
	multi := "proxies:\n  - name: west\n    type: socks5\n    server: 192.0.2.10\n    port: 1080\nproxy-groups: []\nrules:\n  - MATCH,DIRECT\ndns:\n  enable: true\n  nameserver: [1.1.1.1, 8.8.8.8]\n"
	profile, _, err := ParseMihomoProfile(ClientProfileImportRequest{
		ProfileID: "dns-import", Name: "DNS import", OwnerID: "alice", Revision: "r1", Content: []byte(multi),
	})
	if err != nil {
		t.Fatalf("multi-nameserver import failed: %v", err)
	}
	if profile.Runtime.DNS == nil || len(profile.Runtime.DNS.Servers) == 0 || profile.Runtime.DNS.Servers[0].Address != "1.1.1.1" {
		t.Fatalf("expected first nameserver 1.1.1.1 as primary: %+v", profile.Runtime)
	}
	bad := "proxies:\n  - name: west\n    type: socks5\n    server: 192.0.2.10\n    port: 1080\nproxy-groups: []\nrules:\n  - MATCH,DIRECT\ndns:\n  enable: true\n  nameserver: [https://dns.example/dns-query]\n"
	if _, _, err := ParseMihomoProfile(ClientProfileImportRequest{
		ProfileID: "dns-import", Name: "DNS import", OwnerID: "alice", Revision: "r1", Content: []byte(bad),
	}); err == nil {
		t.Fatalf("accepted unbootstrapped DoH nameserver")
	}
}
