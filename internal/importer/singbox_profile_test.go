package importer

import (
	"strings"
	"testing"

	"routeweaver/internal/domain"
)

func TestParseSingBoxProfileImportsOutboundsGroupsAndRules(t *testing.T) {
	content := `{"outbounds":[{"type":"socks","tag":"west","server":"192.0.2.10","server_port":1080,"username":"alice","password":"secret"},{"type":"socks","tag":"east","server":"192.0.2.11","server_port":1080,"username":"bob","password":"secret"},{"type":"selector","tag":"manual","outbounds":["west","east"]},{"type":"urltest","tag":"automatic","outbounds":["west","east"],"url":"https://example.test/health","interval":"5m","tolerance":"50ms"}],"route":{"rules":[{"domain_suffix":["example.org","example.net"],"outbound":"manual"}],"final":"manual"}}`
	profile, warnings, err := ParseSingBoxProfile(ClientProfileImportRequest{
		ProfileID: "imported", Name: "Imported", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Endpoints) != 2 || len(profile.Groups) != 2 || len(profile.Rules) != 1 || profile.DefaultAction.Kind != "group" {
		t.Fatalf("profile structure mismatch: endpoints=%d groups=%d rules=%d default=%+v", len(profile.Endpoints), len(profile.Groups), len(profile.Rules), profile.DefaultAction)
	}
	if profile.Groups[0].Kind != "manual" || len(profile.Groups[0].Members) != 2 || profile.Groups[0].Members[0].Kind != "endpoint" {
		t.Fatalf("selector group was not preserved: %+v", profile.Groups[0])
	}
	if profile.Groups[1].Kind != "url-test" || profile.Groups[1].IntervalSeconds != 300 || profile.Groups[1].ToleranceMS != 50 {
		t.Fatalf("urltest settings were not preserved: %+v", profile.Groups[1])
	}
	if profile.Rules[0].Match.Op != "or" || len(profile.Rules[0].Match.Children) != 2 || profile.Rules[0].Action.Kind != "group" || len(warnings) != 0 {
		t.Fatalf("routing or warnings mismatch: %+v %+v", profile.Rules, warnings)
	}
	if profile.Endpoints[0].OwnerID != "alice" || profile.Endpoints[0].Connection.Username == "" {
		t.Fatal("imported endpoint ownership or credentials were lost")
	}
	if err := domain.ValidateClientProfile(profile); err != nil {
		t.Fatalf("imported profile is invalid: %v", err)
	}
}

func TestParseSingBoxProfileImportsCombinedRouteConditions(t *testing.T) {
	content := `{"outbounds":[{"type":"socks","tag":"proxy","server":"192.0.2.5","server_port":1080}],"route":{"rules":[{"domain_suffix":["example.org","example.net"],"source_ip_cidr":["192.0.2.0/24","198.51.100.0/24"],"network":["tcp","udp"],"port":[443,8443],"source_port_range":["1000:2000",":3000"],"ip_version":6,"protocol":["tls"],"outbound":"proxy"}],"final":"proxy"}}`
	profile, warnings, err := ParseSingBoxProfile(ClientProfileImportRequest{
		ProfileID: "combined-route", Name: "Combined route", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Rules) != 1 || profile.Rules[0].Match.Op != "and" || len(profile.Rules[0].Match.Children) != 7 || !profile.Runtime.Sniff || len(warnings) != 0 {
		t.Fatalf("combined route fields were not preserved: profile=%+v warnings=%+v", profile.Rules, warnings)
	}
	fields := map[string]domain.MatchExpression{}
	orGroups := map[string]int{}
	for _, child := range profile.Rules[0].Match.Children {
		fields[child.Op] = child
		if child.Op == "or" && len(child.Children) > 0 {
			orGroups[child.Children[0].Op]++
			for _, member := range child.Children[1:] {
				if member.Op != child.Children[0].Op {
					t.Fatalf("different route fields were merged into one OR: %+v", child)
				}
			}
		}
	}
	if fields["source-port"].Value != "1000-2000,1-3000" || fields["destination-port"].Value != "443,8443" || fields["ip-version"].Value != "6" ||
		orGroups["domain-suffix"] != 1 || orGroups["source-ip-cidr"] != 1 || orGroups["network"] != 1 {
		t.Fatalf("port or IP version conversion changed: %+v", fields)
	}
	if err := domain.ValidateClientProfile(profile); err != nil {
		t.Fatalf("imported combined route is invalid: %v", err)
	}
}

func TestParseSingBoxProfileImportsLogicalRules(t *testing.T) {
	content := `{"outbounds":[{"type":"socks","tag":"proxy","server":"192.0.2.5","server_port":1080}],"route":{"rules":[{"type":"logical","mode":"or","rules":[{"domain_suffix":["example.org","example.net"]},{"type":"logical","mode":"and","rules":[{"network":"tcp"},{"protocol":"tls"}]}],"invert":true,"outbound":"proxy"}],"final":"proxy"}}`
	profile, warnings, err := ParseSingBoxProfile(ClientProfileImportRequest{
		ProfileID: "logical-route", Name: "Logical route", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err != nil {
		t.Fatal(err)
	}
	match := profile.Rules[0].Match
	if match.Op != "not" || len(match.Children) != 1 || match.Children[0].Op != "or" || len(match.Children[0].Children) != 2 || match.Children[0].Children[0].Op != "or" || match.Children[0].Children[1].Op != "and" || !profile.Runtime.Sniff || len(warnings) != 0 {
		t.Fatalf("logical route semantics were not retained: match=%+v runtime=%+v warnings=%+v", match, profile.Runtime, warnings)
	}
	if err := domain.ValidateClientProfile(profile); err != nil {
		t.Fatalf("imported logical route is invalid: %v", err)
	}
}

func TestParseSingBoxProfileImportsICMPRouteCondition(t *testing.T) {
	content := `{"outbounds":[{"type":"direct","tag":"direct"}],"route":{"rules":[{"network":"icmp","outbound":"direct"}],"final":"direct"}}`
	profile, _, err := ParseSingBoxProfile(ClientProfileImportRequest{
		ProfileID: "icmp-route", Name: "ICMP route", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Rules) != 1 || profile.Rules[0].Match.Op != "network-icmp" {
		t.Fatalf("ICMP matcher was not retained: %+v", profile.Rules)
	}
	if err := domain.ValidateClientProfile(profile); err != nil {
		t.Fatalf("imported ICMP route is invalid: %v", err)
	}
}

func TestParseSingBoxProfileImportsRuleActions(t *testing.T) {
	content := `{"outbounds":[{"type":"direct","tag":"direct"}],"route":{"rules":[{"domain_suffix":"blocked.example","action":"reject"},{"domain_suffix":"dns.example","action":"hijack-dns"}],"final":"direct"}}`
	profile, _, err := ParseSingBoxProfile(ClientProfileImportRequest{
		ProfileID: "rule-actions", Name: "Rule actions", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Rules) != 2 || profile.Rules[0].Action.Kind != "reject" || profile.Rules[1].Action.Kind != "hijack-dns" {
		t.Fatalf("sing-box rule actions were not retained: %+v", profile.Rules)
	}
	if err := domain.ValidateClientProfile(profile); err != nil {
		t.Fatalf("imported action rules are invalid: %v", err)
	}
}

func TestSingBoxProfileUsedRuleSetsInfersRemoteFormatBeforeQuery(t *testing.T) {
	content := []byte(`{"route":{"rule_set":[{"type":"remote","tag":["alpha","beta"],"url":"https://rules.example/{tag}.JSON?key=value","update_interval":"12h"}],"rules":[{"rule_set":["alpha","beta"],"outbound":"direct"}]}}`)
	names, providers, err := SingBoxProfileUsedRuleSets(content)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names[0] != "alpha" || names[1] != "beta" || providers["alpha"].Format != "source" || providers["alpha"].URL != "https://rules.example/alpha.JSON?key=value" || providers["alpha"].IntervalSeconds != 43200 || providers["beta"].URL != "https://rules.example/beta.JSON?key=value" {
		t.Fatalf("remote rule-set metadata was not inferred and expanded correctly: names=%v providers=%+v", names, providers)
	}
}

func TestSingBoxProfileUsedRuleSetsRejectsUnpreservedRemoteOptions(t *testing.T) {
	for name, option := range map[string]string{
		"initial path":    `"initial_path":"./cache"`,
		"download detour": `"download_detour":"proxy"`,
		"http client":     `"http_client":{}`,
	} {
		t.Run(name, func(t *testing.T) {
			content := []byte(`{"route":{"rule_set":[{"type":"remote","tag":"private","format":"source","url":"https://rules.example/private.json",` + option + `}],"rules":[{"rule_set":"private"}]}}`)
			if _, _, err := SingBoxProfileUsedRuleSets(content); err == nil {
				t.Fatal("accepted a remote download setting the profile model cannot preserve")
			}
		})
	}
}

func TestParseSingBoxProfileRejectsInvalidLogicalRules(t *testing.T) {
	for name, routeRule := range map[string]string{
		"empty":                      `{"type":"logical","mode":"and","rules":[],"outbound":"proxy"}`,
		"unknown mode":               `{"type":"logical","mode":"xor","rules":[{"domain":"example.org"}],"outbound":"proxy"}`,
		"unpreservable child action": `{"type":"logical","mode":"and","rules":[{"domain":"example.org","action":"reject"}],"outbound":"proxy"}`,
	} {
		t.Run(name, func(t *testing.T) {
			content := `{"outbounds":[{"type":"socks","tag":"proxy","server":"192.0.2.5","server_port":1080}],"route":{"rules":[` + routeRule + `]}}`
			if _, _, err := ParseSingBoxProfile(ClientProfileImportRequest{
				ProfileID: "logical-route", Name: "Logical route", OwnerID: "alice", Revision: "r1", Content: []byte(content),
			}); err == nil {
				t.Fatal("accepted a logical rule whose semantics cannot be represented")
			}
		})
	}
}

func TestParseSingBoxProfileRejectsUnrepresentableRuleFields(t *testing.T) {
	content := `{"outbounds":[],"route":{"rules":[{"rule_set":["private"],"outbound":"direct"}],"final":"direct"}}`
	if _, _, err := ParseSingBoxProfile(ClientProfileImportRequest{
		ProfileID: "imported", Name: "Imported", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	}); err == nil {
		t.Fatal("unavailable rule resource was silently dropped")
	}
}

func TestParseSingBoxProfileImportsPrivateIPConditionsAndRejectsFalseFlags(t *testing.T) {
	content := `{"outbounds":[{"type":"socks","tag":"proxy","server":"192.0.2.5","server_port":1080}],"route":{"rules":[{"ip_is_private":true,"source_ip_is_private":true,"outbound":"proxy"}],"final":"proxy"}}`
	profile, _, err := ParseSingBoxProfile(ClientProfileImportRequest{
		ProfileID: "private-route", Name: "Private route", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err != nil {
		t.Fatal(err)
	}
	if profile.Rules[0].Match.Op != "and" || len(profile.Rules[0].Match.Children) != 2 {
		t.Fatalf("private IP conditions were not retained: %+v", profile.Rules)
	}
	falseFlag := `{"outbounds":[{"type":"socks","tag":"proxy","server":"192.0.2.5","server_port":1080}],"route":{"rules":[{"ip_is_private":false,"outbound":"proxy"}]}}`
	if _, _, err := ParseSingBoxProfile(ClientProfileImportRequest{
		ProfileID: "private-route", Name: "Private route", OwnerID: "alice", Revision: "r1", Content: []byte(falseFlag),
	}); err == nil {
		t.Fatal("accepted an explicit false private-IP flag with no exact profile equivalent")
	}
}

func TestParseSingBoxProfileImportsInterfaceAddressMatchers(t *testing.T) {
	content := `{"outbounds":[{"type":"socks","tag":"proxy","server":"192.0.2.5","server_port":1080}],"route":{"rules":[{"interface_address":{"eth0":["192.0.2.0/24","198.51.100.0/24"],"eth1":["2001:db8::/32"]},"outbound":"proxy"}]}}`
	profile, _, err := ParseSingBoxProfile(ClientProfileImportRequest{
		ProfileID: "interface-route", Name: "Interface route", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err != nil {
		t.Fatal(err)
	}
	match := profile.Rules[0].Match
	if match.Op != "or" || len(match.Children) != 3 || match.Children[0].Value != "eth0=192.0.2.0/24" || match.Children[1].Value != "eth0=198.51.100.0/24" || match.Children[2].Value != "eth1=2001:db8::/32" {
		t.Fatalf("interface address conditions or stable order were changed: %+v", match)
	}
	if err := domain.ValidateClientProfile(profile); err != nil {
		t.Fatalf("imported interface route is invalid: %v", err)
	}
}

func TestParseSingBoxProfileRejectsBlockOutboundInsideGroup(t *testing.T) {
	content := `{"outbounds":[{"type":"socks","tag":"west","server":"192.0.2.10","server_port":1080},{"type":"block","tag":"block"},{"type":"selector","tag":"manual","outbounds":["west","block"]}]}`
	_, _, err := ParseSingBoxProfile(ClientProfileImportRequest{
		ProfileID: "imported", Name: "Imported", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err == nil || !strings.Contains(err.Error(), "cannot contain a block member") {
		t.Fatalf("unrepresentable block group was not clearly rejected: %v", err)
	}
}

func TestParseSingBoxProfileResolvesActionsByOutboundTag(t *testing.T) {
	t.Run("proxy named direct", func(t *testing.T) {
		content := `{"outbounds":[{"type":"socks","tag":"direct","server":"192.0.2.10","server_port":1080}],"route":{"final":"direct"}}`
		profile, _, err := ParseSingBoxProfile(ClientProfileImportRequest{
			ProfileID: "imported", Name: "Imported", OwnerID: "alice", Revision: "r1", Content: []byte(content),
		})
		if err != nil {
			t.Fatal(err)
		}
		if profile.DefaultAction.Kind != "endpoint" {
			t.Fatalf("route target was confused with a built-in action: %+v", profile.DefaultAction)
		}
	})
	t.Run("built-in outbound settings are reported", func(t *testing.T) {
		content := `{"outbounds":[{"type":"direct","tag":"direct","bind_interface":"eth0"}],"route":{"final":"direct"}}`
		_, warnings, err := ParseSingBoxProfile(ClientProfileImportRequest{
			ProfileID: "imported", Name: "Imported", OwnerID: "alice", Revision: "r1", Content: []byte(content),
		})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, warning := range warnings {
			found = found || warning.Code == "non-connection-outbound" && warning.Index == 1
		}
		if !found {
			t.Fatalf("omitted built-in outbound settings were not reported: %+v", warnings)
		}
	})
}
