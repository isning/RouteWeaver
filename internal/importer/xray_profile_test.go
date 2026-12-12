package importer

import (
	"strings"
	"testing"

	"routeweaver/internal/domain"
)

func TestParseXrayProfileImportsPortableRulesAndReportsOtherSections(t *testing.T) {
	content := []byte(`{
  "inbounds": [{"tag":"local","listen":"127.0.0.1","port":1080,"protocol":"socks"}],
  "outbounds": [
    {"tag":"proxy","protocol":"socks","settings":{"servers":[{"address":"proxy.example","port":1080,"users":[{"user":"alice","pass":"secret"}]}]}},
    {"tag":"direct","protocol":"freedom","settings":{}},
    {"tag":"reject","protocol":"blackhole","settings":{}}
  ],
  "routing": {"rules": [
    {"type":"field","domain":["full:example.org","domain:example.net"],"ip":["192.0.2.0/24"],"network":"tcp","outboundTag":"proxy"},
    {"type":"field","port":"443","outboundTag":"reject"}
  ]},
  "dns": {"servers":["1.1.1.1"]}
}`)
	profile, warnings, err := ParseXrayProfile(ClientProfileImportRequest{
		ProfileID: "xray-profile", Name: " Imported ", OwnerID: "alice", Revision: "r1", Content: content,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Endpoints) != 1 || len(profile.Rules) != 2 || profile.DefaultAction.Kind != "endpoint" {
		t.Fatalf("unexpected imported profile: endpoints=%d rules=%d default=%+v", len(profile.Endpoints), len(profile.Rules), profile.DefaultAction)
	}
	if profile.Endpoints[0].Connection.Password != "secret" || profile.Rules[0].Match.Op != "and" || profile.Rules[1].Action.Kind != "reject" {
		t.Fatalf("credentials or route semantics changed: %+v %+v", profile.Endpoints[0], profile.Rules)
	}
	if len(warnings) != 1 || len(warnings[0].Sections) != 1 || warnings[0].Sections[0] != "入站" {
		t.Fatalf("omitted sections were not reported: %+v", warnings)
	}
	if profile.Runtime.DNS == nil || len(profile.Runtime.DNS.Servers) != 1 || profile.Runtime.DNS.Servers[0].Address != "1.1.1.1" {
		t.Fatalf("Xray DNS upstream was not imported: %+v", profile.Runtime.DNS)
	}
	if err := domain.ValidateClientProfile(profile); err != nil {
		t.Fatalf("imported profile is invalid: %v", err)
	}
}

func TestParseXrayProfileImportsLeastPingBalancerAndFallback(t *testing.T) {
	content := []byte(`{"outbounds":[
{"tag":"direct","protocol":"freedom"},
{"tag":"proxy-a","protocol":"socks","settings":{"servers":[{"address":"a.example","port":1080}]}},
{"tag":"proxy-b","protocol":"socks","settings":{"servers":[{"address":"b.example","port":1080}]}},
{"tag":"backup","protocol":"socks","settings":{"servers":[{"address":"backup.example","port":1080}]}}
],"observatory":{"subjectSelector":["proxy-"],"probeUrl":"https://probe.example/health","probeInterval":"60s"},"routing":{"balancers":[{"tag":"auto","selector":["proxy-"],"fallbackTag":"backup","strategy":{"type":"leastPing"}}],"rules":[{"type":"field","domain":["domain:example.org"],"balancerTag":"auto"}]}}`)
	profile, _, err := ParseXrayProfile(ClientProfileImportRequest{
		ProfileID: "xray-balance", Name: "Balanced", OwnerID: "alice", Revision: "r1", Content: content,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Endpoints) != 3 || len(profile.Groups) != 1 || profile.Groups[0].Kind != "url-test" || len(profile.Groups[0].Members) != 2 || profile.Groups[0].XrayFallbackEndpointID == "" {
		t.Fatalf("leastPing balancer was not preserved: endpoints=%d groups=%+v", len(profile.Endpoints), profile.Groups)
	}
	if profile.Rules[0].Action.Kind != "group" || profile.Rules[0].Action.Ref != profile.Groups[0].ID {
		t.Fatalf("rule did not resolve balancer tag: %+v", profile.Rules[0])
	}
}

func TestParseXrayProfileImportsLeastLoadBalancerSettings(t *testing.T) {
	content := []byte(`{"outbounds":[{"tag":"proxy-a","protocol":"socks","settings":{"servers":[{"address":"a.example","port":1080}]}},{"tag":"proxy-b","protocol":"socks","settings":{"servers":[{"address":"b.example","port":1080}]}}],"observatory":{"subjectSelector":["proxy-"],"probeUrl":"https://probe.example/health","probeInterval":"5s"},"burstObservatory":{"subjectSelector":["proxy-"],"pingConfig":{"destination":"https://probe.example/health","interval":"10s","sampling":2,"timeout":"5s","httpMethod":"HEAD"}},"routing":{"balancers":[{"tag":"auto","selector":["proxy-"],"strategy":{"type":"leastLoad","settings":{"expected":2,"maxRTT":"900ms","tolerance":0.02,"baselines":["80ms","150ms"],"costs":[{"match":"rw-.*","regexp":true,"value":0.8}]}}}]}}`)
	profile, _, err := ParseXrayProfile(ClientProfileImportRequest{
		ProfileID: "xray-load", Name: "Load", OwnerID: "alice", Revision: "r1", Content: content,
	})
	if err != nil {
		t.Fatal(err)
	}
	group := profile.Groups[0]
	if group.Kind != "load-balance" || group.Strategy != "least-load" || group.XrayLeastLoad == nil || group.XrayLeastLoad.MaxRTTMS != 900 || len(group.XrayLeastLoad.BaselinesMS) != 2 || len(group.XrayLeastLoad.Costs) != 1 {
		t.Fatalf("leastLoad settings changed: %+v", group)
	}
}

func TestParseXrayProfileRejectsUnrepresentableRouting(t *testing.T) {
	base := `{"outbounds":[{"tag":"direct","protocol":"freedom"}],"routing":{"rules":[%s]}}`
	for name, rule := range map[string]string{
		"balancer":        `{"type":"field","domain":["domain:example.org"],"balancerTag":"auto"}`,
		"unsupported key": `{"type":"field","domain":["domain:example.org"],"user":["alice"],"outboundTag":"direct"}`,
		"invalid matcher": `{"type":"field","domain":["ext:rules.dat:example"],"outboundTag":"direct"}`,
	} {
		t.Run(name, func(t *testing.T) {
			content := []byte(strings.Replace(base, "%s", rule, 1))
			_, _, err := ParseXrayProfile(ClientProfileImportRequest{
				ProfileID: "xray-profile", Name: "Imported", OwnerID: "alice", Revision: "r1", Content: content,
			})
			if err == nil {
				t.Fatal("unrepresentable Xray policy was accepted")
			}
		})
	}
}

func TestParseXrayProfileWarnsAboutUnreferencedUnsupportedOutbound(t *testing.T) {
	profile, warnings, err := ParseXrayProfile(ClientProfileImportRequest{
		ProfileID: "xray-profile", Name: "Imported", OwnerID: "alice", Revision: "r1",
		Content: []byte(`{"outbounds":[{"tag":"direct","protocol":"freedom"},{"tag":"tunnel","protocol":"wireguard"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Endpoints) != 0 || len(warnings) != 1 || warnings[0].Sections[0] != "不支持的出站" {
		t.Fatalf("unsupported outbound was not disclosed: profile=%+v warnings=%+v", profile, warnings)
	}
}

func TestParseXrayProfileRejectsDirectOutboundOptionsItCannotPreserve(t *testing.T) {
	_, _, err := ParseXrayProfile(ClientProfileImportRequest{
		ProfileID: "xray-profile", Name: "Imported", OwnerID: "alice", Revision: "r1",
		Content: []byte(`{"outbounds":[{"tag":"direct","protocol":"freedom","settings":{"domainStrategy":"UseIPv4"}}]}`),
	})
	if err == nil {
		t.Fatal("direct outbound settings were silently omitted")
	}
}

func TestParseXrayProfileMatchIPv6AndPrefixIsolation(t *testing.T) {
	if got, err := parseXrayProfileMatch("ip-cidr", "2001:db8::/32"); err != nil || got.Op != "ip-cidr" || got.Value != "2001:db8::/32" {
		t.Fatalf("expected IPv6 CIDR to parse, got %#v, %v", got, err)
	}
	if got, err := parseXrayProfileMatch("ip-cidr", "geoip:!cn"); err != nil || got.Op != "geoip" || got.Value != "!cn" {
		t.Fatalf("expected geoip:!cn to parse, got %#v, %v", got, err)
	}
	for _, badIP := range []string{"ext:geoip.dat:cn", "full:example.com", "domain:example.com", "geosite:cn", "not-a-cidr"} {
		if got, err := parseXrayProfileMatch("ip-cidr", badIP); err == nil {
			t.Errorf("expected ip-cidr matcher %q to be rejected, got %#v", badIP, got)
		}
	}
	for _, badDomain := range []string{"geoip:cn", "ext:geosite.dat:cn", "unknown:example.com"} {
		if got, err := parseXrayProfileMatch("domain", badDomain); err == nil {
			t.Errorf("expected domain matcher %q to be rejected, got %#v", badDomain, got)
		}
	}
}
