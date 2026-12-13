package resources_test

import (
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/resources"
)

func TestAcceptedRuleFileIntegrityAndEnvelopeLimits(t *testing.T) {
	r := domain.RuleResource{ID: "owned", OwnerID: "owner", UpdatePolicy: "pinned", Formats: []domain.RuleResourceFormat{{Format: "sing-box-source"}}}
	file, err := resources.AcceptRuleFile(r, []byte(`{"version":5,"rules":[{"domain":["owned.example"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	pf := file.Resource.PrimaryFormat()
	if pf.SizeBytes != int64(len(file.Body)) || pf.FormatVersion != 5 || pf.AcceptedVersion == "" || pf.Path == "" {
		t.Fatal("incomplete immutable file descriptor")
	}
	if err = resources.VerifyRuleFile(file); err != nil {
		t.Fatal(err)
	}
	tampered := file
	tampered.Body = []byte(`{"version":5,"rules":[]}`)
	if resources.VerifyRuleFile(tampered) == nil {
		t.Fatal("modified accepted bytes passed integrity")
	}
	tampered = file
	tampered.Resource.Formats = []domain.RuleResourceFormat{file.Resource.Formats[0]}
	tampered.Resource.Formats[0].Path = "../../etc/passwd"
	if resources.VerifyRuleFile(tampered) == nil {
		t.Fatal("tampered generated path accepted")
	}
	tampered = file
	tampered.Resource.Formats = []domain.RuleResourceFormat{file.Resource.Formats[0]}
	tampered.Resource.Formats[0].SizeBytes++
	if resources.VerifyRuleFile(tampered) == nil {
		t.Fatal("tampered accepted size")
	}
	for _, tc := range []struct{ name, format, body string }{
		{"html", "sing-box-source", "<html>login</html>"},
		{"yaml aliases", "mihomo-yaml", "payload: &x [one]\nextra: *x\n"},
		{"yaml documents", "mihomo-yaml", "payload: [one]\n---\npayload: [two]\n"},
		{"excessive depth", "sing-box-source", `{"version":5,"rules":[{"x":` + strings.Repeat("[", 70) + `1` + strings.Repeat("]", 70) + `}]}`},
		{"excessive bytes", "mihomo-text", strings.Repeat("a", resources.MaxRuleFileBytes+1)},
		{"fake srs", "srs", "<html>error</html>"},
		{"fake mrs", "mrs", "not compressed rule data"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, e := resources.InspectRuleFile(tc.format, []byte(tc.body)); e == nil {
				t.Fatal("invalid envelope accepted")
			}
		})
	}
}

func TestMihomoClassicalRuleMatch(t *testing.T) {
	for _, fixture := range []struct{ format, body string }{
		{"mihomo-text", "# comment\r\nDOMAIN,Exact.Example\r\n\r\nDOMAIN-SUFFIX,suffix.example\nDOMAIN-REGEX,^video\\.example$\n"},
		{"mihomo-yaml", "payload:\n  - DOMAIN,Exact.Example\n  - DOMAIN-SUFFIX,suffix.example\n  - DOMAIN-REGEX,^video\\.example$\n"},
	} {
		t.Run(fixture.format, func(t *testing.T) {
			resource := domain.RuleResource{ID: "domains", OwnerID: "owner", Formats: []domain.RuleResourceFormat{{Format: fixture.format, Behavior: "classical"}}}
			file, err := resources.AcceptRuleFile(resource, []byte(fixture.body))
			if err != nil {
				t.Fatal(err)
			}
			match, err := resources.MihomoRuleMatch(file)
			if err != nil || match.Op != "or" || len(match.Children) != 3 ||
				match.Children[0].Op != "domain" || match.Children[0].Value != "exact.example" ||
				match.Children[1].Op != "domain-suffix" || match.Children[1].Value != "suffix.example" ||
				match.Children[2].Op != "domain-regex" || match.Children[2].Value != `^video\.example$` {
				t.Fatalf("unexpected match: %+v, %v", match, err)
			}
			file.Body[0] ^= 1
			if _, err := resources.MihomoRuleMatch(file); err == nil {
				t.Fatal("changed accepted bytes passed integrity validation")
			}
		})
	}
	resource := domain.RuleResource{ID: "domains", OwnerID: "owner", Formats: []domain.RuleResourceFormat{{Format: "mihomo-text", Behavior: "classical"}}}
	for _, body := range []string{
		"# comment", "DOMAIN,*.example", "DOMAIN,example.com,no-resolve",
		"SRC-IP-CIDR,192.0.2.0/64", "DST-PORT,9000-8000", "SRC-PORT,0", "SRC-PORT,80//443", "DST-PORT,443/", "NETWORK,icmp", "IP-CIDR,192.0.2.0/24,no-resolve", "IP-CIDR,192.0.2.0/24,src,unknown", "SRC-PORT,80,443", "IP-CIDR6,2001:db8::/129",
		"DOMAIN,valid.example\nDOMAIN-KEYWORD,example", "DOMAIN-REGEX,[", strings.Repeat("DOMAIN,example.com\n", 256),
	} {
		file, err := resources.AcceptRuleFile(resource, []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := resources.MihomoRuleMatch(file); err == nil {
			t.Fatal("unsupported or excessive payload was projected")
		}
	}
}

func TestMihomoDomainRuleMatch(t *testing.T) {
	resource := domain.RuleResource{ID: "domains", OwnerID: "owner", Formats: []domain.RuleResourceFormat{{Format: "mihomo-yaml", Behavior: "domain"}}}
	file, err := resources.AcceptRuleFile(resource, []byte("payload: [Exact.Example, '+.suffix.example', '.child.example']"))
	if err != nil {
		t.Fatal(err)
	}
	match, err := resources.MihomoRuleMatch(file)
	if err != nil || match.Op != "or" || len(match.Children) != 3 ||
		match.Children[0].Op != "domain" || match.Children[0].Value != "exact.example" ||
		match.Children[1].Op != "domain-suffix" || match.Children[1].Value != "suffix.example" {
		t.Fatalf("unexpected domain match: %+v, %v", match, err)
	}
	subdomains := match.Children[2]
	if subdomains.Op != "and" || len(subdomains.Children) != 2 ||
		subdomains.Children[0].Op != "domain-suffix" || subdomains.Children[0].Value != "child.example" ||
		subdomains.Children[1].Op != "not" || len(subdomains.Children[1].Children) != 1 ||
		subdomains.Children[1].Children[0].Op != "domain" || subdomains.Children[1].Children[0].Value != "child.example" {
		t.Fatalf("root domain was not excluded: %+v", subdomains)
	}
	for _, entry := range []string{"*.suffix.example", ".+suffix.example"} {
		file, err = resources.AcceptRuleFile(resource, []byte("payload: ['"+entry+"']"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = resources.MihomoRuleMatch(file); err == nil {
			t.Fatalf("wildcard %q was broadened to a suffix match", entry)
		}
	}
}

func TestMihomoCIDRRuleMatch(t *testing.T) {
	resource := domain.RuleResource{ID: "cidrs", OwnerID: "owner", Formats: []domain.RuleResourceFormat{{Format: "mihomo-yaml", Behavior: "ipcidr"}}}
	file, err := resources.AcceptRuleFile(resource, []byte("payload: ['192.0.2.0/24', '2001:db8::/32']"))
	if err != nil {
		t.Fatal(err)
	}
	match, err := resources.MihomoRuleMatch(file)
	if err != nil || match.Op != "or" || len(match.Children) != 2 ||
		match.Children[0].Op != "ip-cidr" || match.Children[0].Value != "192.0.2.0/24" ||
		match.Children[1].Op != "ip-cidr" || match.Children[1].Value != "2001:db8::/32" {
		t.Fatalf("unexpected IP match: %+v, %v", match, err)
	}
	bad, err := resources.AcceptRuleFile(resource, []byte("payload: ['192.0.2.0/24', '2001:db8::/129']"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resources.MihomoRuleMatch(bad); err == nil {
		t.Fatal("invalid prefix was ignored")
	}
}

func TestSingBoxSourceRuleMatch(t *testing.T) {
	resource := domain.RuleResource{ID: "source", OwnerID: "owner", Formats: []domain.RuleResourceFormat{{Format: "sing-box-source"}}}
	file, err := resources.AcceptRuleFile(resource, []byte(`{"version":3,"rules":[{"domain":"exact.example"},{"domain_suffix":["suffix.example"]},{"domain_keyword":"video"},{"domain_regex":"^video\\.example$"},{"source_ip_cidr":["2001:db8::1"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	match, err := resources.SingBoxSourceRuleMatch(file)
	if err != nil || match.Op != "or" || len(match.Children) != 5 ||
		match.Children[0].Op != "domain" || match.Children[0].Value != "exact.example" ||
		match.Children[1].Op != "domain-suffix" || match.Children[1].Value != "suffix.example" ||
		match.Children[2].Op != "domain-keyword" || match.Children[2].Value != "video" ||
		match.Children[3].Op != "domain-regex" || match.Children[3].Value != `^video\.example$` ||
		match.Children[4].Op != "source-ip-cidr" || match.Children[4].Value != "2001:db8::1/128" {
		t.Fatalf("unexpected source match: %+v, %v", match, err)
	}
	for _, body := range []string{
		`{"version":3,"rules":[{"domain":"exact.example","invert":null}]}`,
		`{"version":3,"rules":[{"domain_regex":"["}]}`,
		`{"version":3,"rules":[{"domain":[]}]}`,
		`{"version":3,"rules":[{"port_range":":3000"}]}`,
		`{"version":3,"rules":[{"source_port":"443"}]}`,
		`{"version":3,"rules":[{"type":"logical","mode":"xor","rules":[{"domain":"exact.example"}]}]}`,
		`{"version":3,"rules":[{"type":"logical","mode":"and","rules":[]}]}`,
	} {
		file, err := resources.AcceptRuleFile(resource, []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := resources.SingBoxSourceRuleMatch(file); err == nil {
			t.Fatal("unsupported source condition was ignored")
		}
	}
}

func TestSingBoxSourcePortRuleMatch(t *testing.T) {
	resource := domain.RuleResource{ID: "ports", OwnerID: "owner", Formats: []domain.RuleResourceFormat{{Format: "sing-box-source"}}}
	file, err := resources.AcceptRuleFile(resource, []byte(`{"version":3,"rules":[{"port":[80,443],"port_range":["8000:8080","9000:"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	match, err := resources.SingBoxSourceRuleMatch(file)
	if err != nil || match.Op != "or" || len(match.Children) != 4 {
		t.Fatalf("unexpected port match: %+v, %v", match, err)
	}
	for i, value := range []string{"80", "443", "8000-8080", "9000-65535"} {
		if match.Children[i].Op != "destination-port" || match.Children[i].Value != value {
			t.Fatalf("unexpected port condition: %+v", match.Children[i])
		}
	}
}
