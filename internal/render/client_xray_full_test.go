package render_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/proxy"

	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
)

func xrayFullFixture() domain.ClientProfileIR {
	return domain.ClientProfileIR{
		Endpoints: []domain.ClientEndpoint{{ID: "relay", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.1", Port: 1080}}},
		Groups: []domain.PolicyGroup{
			{ID: "outer", Kind: "manual", Members: []domain.ActionRef{{Kind: "group", Ref: "inner"}}},
			{ID: "inner", Kind: "manual", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "relay"}}},
			{ID: "default", Kind: "manual", Members: []domain.ActionRef{{Kind: "direct"}}},
		},
		Rules: []domain.PolicyRule{
			{ID: "disjoint", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
				{Op: "domain-suffix", Value: "example"}, {Op: "domain", Value: "notexample"},
			}}, Action: domain.ActionRef{Kind: "reject"}},
			{ID: "exception", Match: domain.MatchExpression{Op: "domain", Value: "blocked.example"}, Action: domain.ActionRef{Kind: "reject"}},
			{ID: "send-via-relay", Match: domain.MatchExpression{Op: "or", Children: []domain.MatchExpression{
				{Op: "and", Children: []domain.MatchExpression{
					{Op: "domain-suffix", Value: "example"},
					{Op: "or", Children: []domain.MatchExpression{
						{Op: "domain", Value: "PROXY.example"}, {Op: "domain", Value: "blocked.example"},
					}},
				}}, {Op: "domain", Value: "test.invalid"},
			}}, Action: domain.ActionRef{Kind: "group", Ref: "outer"}},
			{ID: "negated-exception", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
				{Op: "domain-suffix", Value: "only.invalid"}, {Op: "not", Children: []domain.MatchExpression{
					{Op: "domain", Value: "direct.only.invalid"},
				}},
			}}, Action: domain.ActionRef{Kind: "group", Ref: "outer"}},
		},
		DefaultAction: domain.ActionRef{Kind: "group", Ref: "default"},
		Runtime:       domain.ClientRuntime{MixedPort: 7891, Sniff: true},
	}
}

func TestXrayFullConfigPreservesOrderedPolicy(t *testing.T) {
	profile := xrayFullFixture()
	names := map[string]string{"relay": "Relay"}
	var config struct {
		Routing struct {
			Rules []struct {
				Domains  []string `json:"domain"`
				Outbound string   `json:"outboundTag"`
			}
		}
	}
	if err := json.Unmarshal([]byte(render.XrayFullConfig(profile, names)), &config); err != nil {
		t.Fatal(err)
	}
	rules := config.Routing.Rules
	routes := map[string]string{}
	for _, rule := range rules {
		for _, predicate := range rule.Domains {
			if _, seen := routes[predicate]; !seen {
				routes[predicate] = rule.Outbound
			}
		}
	}
	if routes["full:blocked.example"] != "rw-reject" || routes["full:proxy.example"] != "node-relay" ||
		routes["full:direct.only.invalid"] != "rw-direct" || routes["domain:only.invalid"] != "node-relay" ||
		rules[len(rules)-1].Outbound != "rw-direct" || len(rules[len(rules)-1].Domains) != 0 {
		t.Fatal("Xray export changed rule priority, negation or default action")
	}
	profile.Rules = []domain.PolicyRule{{Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
		{Op: "or", Children: []domain.MatchExpression{
			{Op: "ip-cidr", Value: "198.51.100.0/24"},
			{Op: "ip-cidr", Value: "203.0.113.0/24"},
		}},
		{Op: "or", Children: []domain.MatchExpression{
			{Op: "ip-cidr", Value: "198.51.100.128/25"},
			{Op: "ip-cidr", Value: "192.0.2.0/24"},
		}},
	}}, Action: domain.ActionRef{Kind: "reject"}}}
	if body := render.XrayFullConfig(profile, names); body != "" {
		t.Fatal("non-contained CIDR sets can match different DNS answers and must be rejected")
	}
}

func TestXrayFullConfigKeepsPrefixRelatedEndpointIDsOutOfEachOthersBalancers(t *testing.T) {
	profile := xrayFullFixture()
	profile.Endpoints = []domain.ClientEndpoint{
		{ID: "edge", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.1", Port: 1080}},
		{ID: "edge-west", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.2", Port: 1080}},
		{ID: "backup", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.3", Port: 1080}},
	}
	profile.Groups = []domain.PolicyGroup{
		{ID: "edge-pool", Kind: "url-test", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "edge"}, {Kind: "endpoint", Ref: "backup"}}, TestURL: "https://probe.example/health", IntervalSeconds: 60},
		{ID: "west-pool", Kind: "url-test", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "edge-west"}, {Kind: "endpoint", Ref: "backup"}}, TestURL: "https://probe.example/health", IntervalSeconds: 60},
	}
	profile.Rules = nil
	profile.DefaultAction = domain.ActionRef{Kind: "group", Ref: "edge-pool"}

	var config struct {
		Outbounds []struct {
			Tag      string `json:"tag"`
			Protocol string `json:"protocol"`
			Settings struct {
				Servers []struct {
					Address string `json:"address"`
				} `json:"servers"`
			} `json:"settings"`
		} `json:"outbounds"`
		Routing struct {
			Balancers []struct {
				Tag      string   `json:"tag"`
				Selector []string `json:"selector"`
			} `json:"balancers"`
		} `json:"routing"`
	}
	if err := json.Unmarshal([]byte(render.XrayFullConfig(profile, map[string]string{"edge": "Edge", "edge-west": "Edge West", "backup": "Backup"})), &config); err != nil {
		t.Fatal(err)
	}
	endpointTags := map[string]string{}
	for _, outbound := range config.Outbounds {
		if outbound.Protocol == "socks" && len(outbound.Settings.Servers) == 1 {
			endpointTags[outbound.Settings.Servers[0].Address] = outbound.Tag
		}
	}
	want := map[string]map[string]bool{
		"rw-balance-edge-pool": {endpointTags["192.0.2.1"]: true, endpointTags["192.0.2.3"]: true},
		"rw-balance-west-pool": {endpointTags["192.0.2.2"]: true, endpointTags["192.0.2.3"]: true},
	}
	for _, balancer := range config.Routing.Balancers {
		selected := map[string]bool{}
		for _, selector := range balancer.Selector {
			for _, tag := range endpointTags {
				if strings.HasPrefix(tag, selector) {
					selected[tag] = true
				}
			}
		}
		if len(selected) != len(want[balancer.Tag]) {
			t.Fatalf("balancer %s selected %v, want %v", balancer.Tag, selected, want[balancer.Tag])
		}
		for tag := range want[balancer.Tag] {
			if !selected[tag] {
				t.Fatalf("balancer %s omitted member %s: selected %v", balancer.Tag, tag, selected)
			}
		}
	}
}

func TestXrayFullConfigRendersHTTPHeaderMatches(t *testing.T) {
	profile := xrayFullFixture()
	profile.SchemaVersion = "1.0"
	profile.ID, profile.OwnerID, profile.Name, profile.Revision = "profile", "owner", "Profile", "rev-1"
	profile.Endpoints[0].OwnerID = profile.OwnerID
	profile.Endpoints[0].Origin = "imported"
	profile.Endpoints[0].Name = "Relay"
	for i := range profile.Groups {
		profile.Groups[i].Name = profile.Groups[i].ID
	}
	profile.Rules = []domain.PolicyRule{{ID: "http-get", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
		{Op: "http-header", Name: ":method", Value: "GET"},
		{Op: "http-header", Name: "Accept", Value: "text.html"},
	}}, Action: domain.ActionRef{Kind: "reject"}}}
	var config struct {
		Routing struct {
			Rules []struct {
				Attrs    map[string]string `json:"attrs"`
				Outbound string            `json:"outboundTag"`
			}
		} `json:"routing"`
	}
	result, renderErr := render.DefaultClients().Render(profile, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, render.FullConfig)
	if renderErr != nil {
		t.Fatalf("render HTTP header rule: %v", renderErr)
	}
	if err := json.Unmarshal([]byte(result.Artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	var matched map[string]string
	for _, rule := range config.Routing.Rules {
		if rule.Outbound == "rw-reject" {
			matched = rule.Attrs
			break
		}
	}
	if matched[":method"] != "(?:GET)" || matched["accept"] != "(?:text\\.html)" {
		t.Fatalf("Xray attrs do not preserve literal match text: %#v", matched)
	}
	if _, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig); err == nil || !strings.Contains(err.Error(), "RULE_SEMANTICS_UNSUPPORTED") {
		t.Fatalf("sing-box silently accepted an Xray-only HTTP header match: %v", err)
	}
	profile.Rules[0].Match.Children = append(profile.Rules[0].Match.Children, domain.MatchExpression{Op: "http-header", Name: ":method", Value: "POST"})
	if body := render.XrayFullConfig(profile, nil); body != "" {
		t.Fatal("same-header AND was rendered despite lacking a proven equivalent")
	}
}

func TestNativeXrayFullClientHTTPHeaderMatchConfiguration(t *testing.T) {
	target := nativeClientXrayTarget()
	t.Run(target.Version, func(t *testing.T) {
		profile := xrayFullFixture()
		profile.SchemaVersion = "1.0"
		profile.ID, profile.OwnerID, profile.Name, profile.Revision = "profile", "owner", "Profile", "rev-1"
		profile.Endpoints[0].OwnerID = profile.OwnerID
		profile.Endpoints[0].Origin = "imported"
		profile.Endpoints[0].Name = "Relay"
		for i := range profile.Groups {
			profile.Groups[i].Name = profile.Groups[i].ID
		}
		profile.Rules = []domain.PolicyRule{{ID: "http-path", Match: domain.MatchExpression{Op: "http-header", Name: ":path", Value: "/api/v1"}, Action: domain.ActionRef{Kind: "reject"}}}
		result, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "xray", Version: target.Version}, render.FullConfig)
		if err != nil {
			t.Fatalf("render Xray HTTP attribute config: %v", err)
		}
		path := filepath.Join(t.TempDir(), "client.json")
		if err := os.WriteFile(path, []byte(result.Artifacts[0].Content), 0600); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.Command(target.binary(t), "run", "-test", "-config", path).CombinedOutput(); err != nil {
			t.Fatalf("Xray rejected HTTP attribute config: %v %s", err, output)
		}
	})
}

func TestNativeXrayHTTPHeaderRouteBlocksMatchingPath(t *testing.T) {
	target := nativeClientXrayTarget()
	for _, target := range []nativeTarget{target} {
		t.Run(target.Version, func(t *testing.T) {
			backend, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer backend.Close()
			var accepted atomic.Int32
			go func() {
				for {
					conn, err := backend.Accept()
					if err != nil {
						return
					}
					accepted.Add(1)
					go func() {
						defer conn.Close()
						request, err := http.ReadRequest(bufio.NewReader(conn))
						if err != nil {
							return
						}
						_ = request.Body.Close()
						_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
					}()
				}
			}()

			reserved, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			listenAddr := reserved.Addr().String()
			profile := xrayFullFixture()
			profile.Runtime.MixedPort = reserved.Addr().(*net.TCPAddr).Port
			profile.Rules = []domain.PolicyRule{{ID: "block-path", Match: domain.MatchExpression{Op: "http-header", Name: ":path", Value: "/blocked"}, Action: domain.ActionRef{Kind: "reject"}}}
			config := render.XrayFullConfig(profile, map[string]string{"relay": "Local relay"})
			if config == "" {
				reserved.Close()
				t.Fatal("could not render HTTP attribute policy")
			}
			path := filepath.Join(t.TempDir(), "client.json")
			if err := os.WriteFile(path, []byte(config), 0600); err != nil {
				reserved.Close()
				t.Fatal(err)
			}
			reserved.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, target.binary(t), "run", "-config", path)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { cancel(); _ = cmd.Wait() }()
			for ctx.Err() == nil {
				conn, err := net.DialTimeout("tcp", listenAddr, 100*time.Millisecond)
				if err == nil {
					conn.Close()
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if ctx.Err() != nil {
				t.Fatal("Xray Mixed inbound did not start")
			}
			dialer, err := proxy.SOCKS5("tcp", listenAddr, nil, &net.Dialer{Timeout: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			send := func(path string) (int, error) {
				conn, err := dialer.Dial("tcp", backend.Addr().String())
				if err != nil {
					return 0, err
				}
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
				request := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: local.test\r\nConnection: close\r\n\r\n", path)
				if _, err := io.WriteString(conn, request); err != nil {
					return 0, err
				}
				response, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: "GET"})
				if err != nil {
					return 0, err
				}
				defer response.Body.Close()
				return response.StatusCode, nil
			}
			if status, err := send("/allowed"); err != nil || status != http.StatusOK {
				t.Fatalf("non-matching path did not reach direct backend: status=%d err=%v", status, err)
			}
			before := accepted.Load()
			if status, err := send("/blocked"); err == nil || status != 0 {
				t.Fatalf("matching path was not rejected: status=%d err=%v", status, err)
			}
			time.Sleep(100 * time.Millisecond)
			if after := accepted.Load(); after != before {
				t.Fatalf("rejected request reached backend: accepted before=%d after=%d", before, after)
			}
		})
	}
}

func TestXrayFullConfigPreservesCIDRPolicy(t *testing.T) {
	profile := xrayFullFixture()
	profile.Rules = []domain.PolicyRule{
		{Match: domain.MatchExpression{Op: "domain", Value: "exception.example"}, Action: domain.ActionRef{Kind: "direct"}},
		{Match: domain.MatchExpression{Op: "ip-cidr", Value: "192.0.2.1/24"}, Action: domain.ActionRef{Kind: "reject"}},
		{Match: domain.MatchExpression{Op: "ip-cidr", Value: "2001:db8::/32"}, Action: domain.ActionRef{Kind: "group", Ref: "outer"}},
	}
	var config struct {
		Routing struct {
			Strategy string `json:"domainStrategy"`
			Rules    []struct {
				Domain   []string `json:"domain"`
				IP       []string `json:"ip"`
				Outbound string   `json:"outboundTag"`
			}
		}
	}
	if err := json.Unmarshal([]byte(render.XrayFullConfig(profile, map[string]string{"relay": "Relay"})), &config); err != nil {
		t.Fatal(err)
	}
	rules := config.Routing.Rules
	if config.Routing.Strategy != "IPOnDemand" || len(rules) != 4 ||
		len(rules[0].Domain) != 1 || rules[0].Domain[0] != "full:exception.example" || rules[0].Outbound != "rw-direct" ||
		len(rules[1].IP) != 1 || rules[1].IP[0] != "192.0.2.0/24" || rules[1].Outbound != "rw-reject" ||
		len(rules[2].IP) != 1 || rules[2].IP[0] != "2001:db8::/32" || rules[2].Outbound != "node-relay" ||
		rules[3].Outbound != "rw-direct" {
		t.Fatalf("unexpected Xray CIDR routing: %+v", config.Routing)
	}
}

func TestDNSDomainRulesRenderToEachNativeClient(t *testing.T) {
	dns := &domain.DNSIntent{
		Servers: []domain.DNSResolver{{ID: "default", Type: "udp", Address: "1.1.1.1"}, {ID: "private", Type: "tcp", Address: "192.0.2.53", Port: 5353}},
		Final:   "default",
		Rules:   []domain.DNSRule{{Match: "domain-suffix", Domain: "corp.example", Server: "private"}, {Match: "domain", Domain: "login.corp.example", Server: "default"}},
	}
	xrayProfile := xrayFullFixture()
	xrayProfile.Runtime.DNS = dns
	var xray struct {
		DNS struct {
			Servers []map[string]any `json:"servers"`
		} `json:"dns"`
	}
	body := render.XrayFullConfig(xrayProfile, map[string]string{"relay": "Relay"})
	if err := json.Unmarshal([]byte(body), &xray); err != nil {
		t.Fatal(err)
	}
	if len(xray.DNS.Servers) != 3 {
		t.Fatalf("Xray DNS servers: %#v", xray.DNS.Servers)
	}
	if got := xray.DNS.Servers[1]["domains"].([]any)[0]; got != "full:login.corp.example" || xray.DNS.Servers[2]["domains"].([]any)[0] != "domain:corp.example" {
		t.Fatalf("Xray DNS match order: %#v", xray.DNS.Servers)
	}
	p := clientProfile()
	p.Runtime.DNS = dns
	for _, target := range []render.Target{{AdapterID: "sing-box", Version: render.SingBoxVersion}, {AdapterID: "mihomo", Version: render.MihomoVersion}} {
		result, err := render.DefaultClients().Render(p, target, render.FullConfig)
		if err != nil {
			t.Fatalf("%s: %v", target.AdapterID, err)
		}
		var config map[string]any
		if err := json.Unmarshal([]byte(result.Artifacts[0].Content), &config); err != nil {
			t.Fatal(err)
		}
		if target.AdapterID == "sing-box" {
			dns := config["dns"].(map[string]any)
			rules := dns["rules"].([]any)
			if rules[0].(map[string]any)["server"] != "default" || rules[1].(map[string]any)["server"] != "private" {
				t.Fatalf("sing-box rules: %#v", rules)
			}
			routeRules := config["route"].(map[string]any)["rules"].([]any)
			foundResolve := false
			for _, value := range routeRules {
				rule := value.(map[string]any)
				if rule["action"] == "resolve" && rule["domain"] != nil {
					foundResolve = true
				}
			}
			if !foundResolve {
				t.Fatalf("sing-box missing DNS-rule-triggered destination resolution: %#v", routeRules)
			}
		} else {
			policy := config["dns"].(map[string]any)["nameserver-policy"].(map[string]any)
			if policy["+.corp.example"] == nil || policy["login.corp.example"] == nil {
				t.Fatalf("Mihomo DNS policy: %#v", policy)
			}
		}
	}
}

func TestDNSKeywordRulesRenderOnlyWhereRepresentable(t *testing.T) {
	dns := &domain.DNSIntent{
		Servers: []domain.DNSResolver{{ID: "default", Type: "udp", Address: "1.1.1.1"}, {ID: "keyword", Type: "tcp", Address: "192.0.2.53", Port: 5353}},
		Final:   "default",
		Rules: []domain.DNSRule{
			{Match: "domain-keyword", Domain: "corp", Server: "keyword"},
			{Match: "domain-suffix", Domain: "corp.example", Server: "keyword"},
			{Match: "domain", Domain: "login.corp.example", Server: "default"},
			{Match: "domain-regex", Domain: `^([a-z0-9-]+\.)?private\.example$`, Server: "keyword"},
		},
	}
	profile := xrayFullFixture()
	profile.Runtime.DNS = dns
	var xray struct {
		DNS struct {
			Servers []map[string]any `json:"servers"`
		} `json:"dns"`
	}
	if err := json.Unmarshal([]byte(render.XrayFullConfig(profile, map[string]string{"relay": "Relay"})), &xray); err != nil {
		t.Fatal(err)
	}
	if len(xray.DNS.Servers) != 5 || xray.DNS.Servers[1]["domains"].([]any)[0] != "full:login.corp.example" ||
		xray.DNS.Servers[2]["domains"].([]any)[0] != "domain:corp.example" || xray.DNS.Servers[3]["domains"].([]any)[0] != "keyword:corp" {
		t.Fatalf("Xray DNS keyword order or mapping changed: %#v", xray.DNS.Servers)
	}
	if got := xray.DNS.Servers[4]["domains"].([]any)[0]; got != `regexp:^([a-z0-9-]+\.)?private\.example$` {
		t.Fatalf("Xray DNS regex was not preserved: %#v", xray.DNS.Servers[4])
	}
	p := clientProfile()
	p.Runtime.DNS = dns
	result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal([]byte(result.Artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	rules := config["dns"].(map[string]any)["rules"].([]any)
	if rules[0].(map[string]any)["domain"] == nil || rules[1].(map[string]any)["domain_suffix"] == nil ||
		rules[2].(map[string]any)["domain_keyword"] == nil || rules[3].(map[string]any)["domain_regex"] == nil {
		t.Fatalf("sing-box DNS keyword mapping/order changed: %#v", rules)
	}
	routeRules := config["route"].(map[string]any)["rules"].([]any)
	if routeRules[2].(map[string]any)["action"] != "resolve" || routeRules[2].(map[string]any)["domain_keyword"] == nil {
		t.Fatalf("sing-box keyword DNS rule did not request matching domain resolution: %#v", routeRules)
	}
	if routeRules[3].(map[string]any)["action"] != "resolve" || routeRules[3].(map[string]any)["domain_regex"] == nil {
		t.Fatalf("sing-box regex DNS rule did not request matching domain resolution: %#v", routeRules)
	}
	mihomoRes, err := render.DefaultClients().Render(p, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig)
	if err != nil {
		t.Fatalf("best-effort Mihomo should skip unsupported DNS keyword/regex rules instead of failing: %v", err)
	}
	if strings.Contains(mihomoRes.Artifacts[0].Content, "keyword") {
		t.Fatalf("Mihomo emitted unsupported keyword DNS rule: %s", mihomoRes.Artifacts[0].Content)
	}
}

func TestXrayFullConfigDoesNotReplaceManualChoice(t *testing.T) {
	profile := xrayFullFixture()
	profile.Groups[1].Members = append(profile.Groups[1].Members, domain.ActionRef{Kind: "direct"})
	if render.XrayFullConfig(profile, map[string]string{"relay": "Relay"}) != "" {
		t.Fatal("multiple manual choices were reduced to one endpoint")
	}
}

func TestXrayFullConfigRejectsUnsupportedFinalResolver(t *testing.T) {
	profile := xrayFullFixture()
	profile.Runtime.DNS = &domain.DNSIntent{Final: "tls", Servers: []domain.DNSResolver{
		{ID: "unused", Type: "udp", Address: "192.0.2.53"},
		{ID: "tls", Type: "tls", Address: "192.0.2.54"},
	}}
	if render.XrayFullConfig(profile, map[string]string{"relay": "Relay"}) != "" {
		t.Fatal("unsupported DNS transport was silently replaced")
	}
}

func TestNativeXrayFullClientConfiguration(t *testing.T) {
	body := render.XrayFullConfig(xrayFullFixture(), map[string]string{"relay": "Relay"})
	if body == "" {
		t.Fatal("Xray rejected supported profile")
	}
	for _, target := range []nativeTarget{nativeClientXrayTarget()} {
		t.Run(target.Version, func(t *testing.T) {
			binary := target.binary(t)
			path := filepath.Join(t.TempDir(), "client.json")
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			if output, err := exec.Command(binary, "run", "-test", "-config", path).CombinedOutput(); err != nil {
				t.Fatalf("Xray rejected client policy: %v %s", err, output)
			}
		})
	}
}

func TestNativeXrayImportedRoutingProfileConfiguration(t *testing.T) {
	content := []byte(`{"outbounds":[{"tag":"direct","protocol":"freedom"},{"tag":"proxy-a","protocol":"socks","settings":{"servers":[{"address":"a.example","port":1080}]}},{"tag":"proxy-b","protocol":"socks","settings":{"servers":[{"address":"b.example","port":1080}]}},{"tag":"backup","protocol":"socks","settings":{"servers":[{"address":"backup.example","port":1080}]}}],"observatory":{"subjectSelector":["proxy-"],"probeUrl":"https://probe.example/health","probeInterval":"60s"},"routing":{"balancers":[{"tag":"auto","selector":["proxy-"],"fallbackTag":"backup","strategy":{"type":"leastPing"}}],"rules":[{"type":"field","domain":["domain:example.org"],"balancerTag":"auto"}]},"dns":{"servers":["1.1.1.1"]}}`)
	profile, _, err := importer.ParseXrayProfile(importer.ClientProfileImportRequest{
		ProfileID: "imported-xray", Name: "Imported", OwnerID: "owner", Revision: "r1", Content: content,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []nativeTarget{nativeClientXrayTarget()} {
		t.Run(target.Version, func(t *testing.T) {
			result, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "xray", Version: target.Version}, render.FullConfig)
			if err != nil || len(result.Artifacts) != 1 {
				t.Fatalf("render imported Xray route profile: %v", err)
			}
			path := filepath.Join(t.TempDir(), "client.json")
			if err := os.WriteFile(path, []byte(result.Artifacts[0].Content), 0600); err != nil {
				t.Fatal(err)
			}
			if output, err := exec.Command(target.binary(t), "run", "-test", "-config", path).CombinedOutput(); err != nil {
				t.Fatalf("Xray rejected imported route profile: %v %s", err, output)
			}
		})
	}
}

func TestNativeXrayImportedLeastLoadProfileConfiguration(t *testing.T) {
	content := []byte(`{"outbounds":[{"tag":"proxy-a","protocol":"socks","settings":{"servers":[{"address":"a.example","port":1080}]}},{"tag":"proxy-b","protocol":"socks","settings":{"servers":[{"address":"b.example","port":1080}]}}],"observatory":{"subjectSelector":["proxy-"],"probeUrl":"https://probe.example/health","probeInterval":"5s"},"burstObservatory":{"subjectSelector":["proxy-"],"pingConfig":{"destination":"https://probe.example/health","interval":"10s","sampling":2,"timeout":"5s","httpMethod":"HEAD"}},"routing":{"balancers":[{"tag":"auto","selector":["proxy-"],"strategy":{"type":"leastLoad","settings":{"maxRTT":"900ms","baselines":["80ms","150ms"]}}}]}}`)
	profile, _, err := importer.ParseXrayProfile(importer.ClientProfileImportRequest{
		ProfileID: "imported-xray-load", Name: "Imported", OwnerID: "owner", Revision: "r1", Content: content,
	})
	if err != nil {
		t.Fatal(err)
	}
	target := nativeClientXrayTarget()
	binary := target.binary(t)
	result, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "xray", Version: target.Version}, render.FullConfig)
	if err != nil || len(result.Artifacts) != 1 {
		t.Fatalf("render imported leastLoad profile: %v", err)
	}
	path := filepath.Join(t.TempDir(), "xray-least-load.json")
	if err := os.WriteFile(path, []byte(result.Artifacts[0].Content), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(binary, "run", "-test", "-config", path).CombinedOutput(); err != nil {
		t.Fatalf("Xray rejected imported leastLoad profile: %v %s", err, output)
	}
}

func TestNativeXrayFullClientPrefixRelatedIDsConfiguration(t *testing.T) {
	profile := xrayFullFixture()
	profile.Endpoints = []domain.ClientEndpoint{
		{ID: "edge", Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 1081}},
		{ID: "edge-west", Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 1082}},
	}
	profile.Groups = []domain.PolicyGroup{{ID: "edge-pool", Kind: "url-test", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "edge"}, {Kind: "endpoint", Ref: "edge-west"}}, TestURL: "https://probe.example/health", IntervalSeconds: 60}}
	profile.Rules = nil
	profile.DefaultAction = domain.ActionRef{Kind: "group", Ref: "edge-pool"}
	body := render.XrayFullConfig(profile, map[string]string{"edge": "Edge", "edge-west": "Edge West"})
	if body == "" {
		t.Fatal("Xray rejected prefix-related endpoint IDs")
	}
	for _, target := range []nativeTarget{nativeClientXrayTarget()} {
		t.Run(target.Version, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "client.json")
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			if output, err := exec.Command(target.binary(t), "run", "-test", "-config", path).CombinedOutput(); err != nil {
				t.Fatalf("Xray rejected disambiguated group selectors: %v %s", err, output)
			}
		})
	}
}

func TestNativeXrayMASQUEOutboundConfiguration(t *testing.T) {
	profile := xrayFullFixture()
	profile.Endpoints[0].Connection = domain.Connection{
		Protocol: "masque", Host: "127.0.0.1", Port: 18443,
		Username: "fixture-user", Password: "fixture-password",
		TLS:    &domain.TLSOptions{Enabled: true, ServerName: "localhost", ALPN: []string{"h2"}},
		Masque: &domain.MasqueOptions{Path: domain.DefaultMasquePath, RemoteDNS: []string{"1.1.1.1"}},
	}
	body := render.XrayFullConfig(profile, map[string]string{"relay": "MASQUE"})
	if body == "" {
		t.Fatal("Xray MASQUE client config was not rendered")
	}
	var config map[string]any
	if err := json.Unmarshal([]byte(body), &config); err != nil {
		t.Fatal(err)
	}
	outbound := config["outbounds"].([]any)[2].(map[string]any)
	stream := outbound["streamSettings"].(map[string]any)
	masque := stream["masqueSettings"].(map[string]any)
	if outbound["protocol"] != "masque" || stream["network"] != "masque" ||
		masque["user"] != "fixture-user" || masque["pass"] != "fixture-password" ||
		masque["path"] != domain.DefaultMasquePath {
		t.Fatalf("MASQUE settings were not preserved: %s", body)
	}
	target := nativeTarget{render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, "xray", "ROUTEWEAVER_CLIENT_XRAY_CURRENT_BIN"}
	path := filepath.Join(t.TempDir(), "client.json")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(target.binary(t), "run", "-test", "-config", path).CombinedOutput(); err != nil {
		t.Fatalf("Xray rejected MASQUE client config: %v %s", err, output)
	}
}

func TestNativeXrayFullClientRoutesLiveTraffic(t *testing.T) {
	for _, target := range []nativeTarget{nativeClientXrayTarget()} {
		t.Run(target.Version, func(t *testing.T) {
			binary := target.binary(t)
			for _, network := range []string{"", "udp", "tcp"} {
				t.Run("resolver-"+network, func(t *testing.T) {
					checkXrayFullClientRouting(t, binary, network, false, false)
				})
			}
		})
	}
}

func TestNativeXrayFullClientRoutesCIDRTraffic(t *testing.T) {
	target := nativeClientXrayTarget()
	t.Run(target.Version, func(t *testing.T) {
		checkXrayFullClientRouting(t, target.binary(t), "tcp", true, false)
	})
}

func TestNativeXrayFullClientRoutesPortComplement(t *testing.T) {
	target := nativeClientXrayTarget()
	t.Run(target.Version, func(t *testing.T) {
		checkXrayFullClientRouting(t, target.binary(t), "", false, true)
	})
}

func TestNativeXrayFullClientRoutesDomainRegexTraffic(t *testing.T) {
	target := nativeTarget{render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, "xray", "ROUTEWEAVER_CLIENT_XRAY_CURRENT_BIN"}
	t.Run(target.Version, func(t *testing.T) {
		checkXrayFullClientRouting(t, target.binary(t), "", false, false, true)
	})
}

func TestNativeXrayFullClientGeositeRuleUsesOfficialData(t *testing.T) {
	archivePath := os.Getenv("ROUTEWEAVER_XRAY_ARCHIVE")
	if archivePath == "" {
		t.Skip("set ROUTEWEAVER_XRAY_ARCHIVE to a fixed Xray release archive")
	}
	target := nativeClientXrayTarget()
	binary := target.binary(t)
	assets := t.TempDir()
	extractXrayOfficialGeoData(t, archivePath, assets)

	upstream, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	accepted := make(chan net.TCPAddr, 8)
	go func() {
		for range cap(accepted) {
			serveSocketOptionsSOCKSEcho(upstream, accepted)
		}
	}()

	profile := xrayFullFixture()
	profile.Endpoints[0].Connection.Host = "127.0.0.1"
	profile.Endpoints[0].Connection.Port = upstream.Addr().(*net.TCPAddr).Port
	profile.Runtime.MixedPort = reserveXrayTCPPort(t)
	profile.Rules = []domain.PolicyRule{
		{ID: "reject-google-geosite", Match: domain.MatchExpression{Op: "geosite", Value: "google"}, Action: domain.ActionRef{Kind: "reject"}},
		{ID: "reject-private-geoip", Match: domain.MatchExpression{Op: "geoip", Value: "private"}, Action: domain.ActionRef{Kind: "reject"}},
	}
	profile.DefaultAction = domain.ActionRef{Kind: "group", Ref: "outer"}
	config := render.XrayFullConfig(profile, map[string]string{"relay": "Local relay"})
	if config == "" {
		t.Fatal("could not render geosite policy")
	}
	configPath := filepath.Join(assets, "client.json")
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "-config", configPath)
	cmd.Env = append(os.Environ(), "XRAY_LOCATION_ASSET="+assets)
	var logs strings.Builder
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	proxyAddress := net.JoinHostPort("127.0.0.1", strconv.Itoa(profile.Runtime.MixedPort))
	for ctx.Err() == nil {
		conn, err := net.DialTimeout("tcp", proxyAddress, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if ctx.Err() != nil {
		t.Fatalf("Xray listener did not start: %s", logs.String())
	}
	dialer, err := proxy.SOCKS5("tcp", proxyAddress, nil, &net.Dialer{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	for _, destination := range []string{"www.google.com:443", "127.0.0.1:443"} {
		if conn, err := dialer.Dial("tcp", destination); err == nil {
			conn.Close()
		}
		select {
		case <-accepted:
			t.Fatalf("matching geodata traffic to %s reached the relay", destination)
		case <-time.After(100 * time.Millisecond):
		}
	}
	conn, err := dialer.Dial("tcp", "1.1.1.1:443")
	if err != nil {
		t.Fatalf("nonmatching traffic did not use the configured relay: %v\n%s", err, logs.String())
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Write([]byte("route-check")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len("route-check"))
	if _, err := io.ReadFull(conn, got); err != nil || string(got) != "route-check" {
		t.Fatalf("nonmatching traffic did not round-trip: %q %v", got, err)
	}
	select {
	case <-accepted:
	case <-time.After(time.Second):
		t.Fatal("nonmatching traffic did not reach the relay")
	}
	select {
	case <-accepted:
		t.Fatal("unexpected second connection reached the relay")
	case <-time.After(100 * time.Millisecond):
	}
}

func reserveXrayTCPPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func checkXrayFullClientRouting(t *testing.T, binary, network string, cidr, complement bool, regexMode ...bool) {
	t.Helper()
	upstream, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	forwarded := make(chan net.TCPAddr, 32)
	go func() {
		for range cap(forwarded) {
			serveSocketOptionsSOCKSEcho(upstream, forwarded)
		}
	}()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "direct")
	}))
	defer local.Close()
	reserved, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer reserved.Close()
	address := reserved.Addr().String()
	profile := xrayFullFixture()
	if len(regexMode) != 0 && regexMode[0] {
		profile.Rules = []domain.PolicyRule{
			{Match: domain.MatchExpression{Op: "domain-regex", Value: `^blocked\.example$`}, Action: domain.ActionRef{Kind: "reject"}},
			{Match: domain.MatchExpression{Op: "domain-suffix", Value: "example"}, Action: domain.ActionRef{Kind: "group", Ref: "outer"}},
		}
	}
	profile.Endpoints[0].Connection.Host = "127.0.0.1"
	profile.Endpoints[0].Connection.Port = upstream.Addr().(*net.TCPAddr).Port
	profile.Runtime.MixedPort = reserved.Addr().(*net.TCPAddr).Port
	directURL := local.URL
	destinations := []string{"proxy.example:443", "test.invalid:443", "proxy.only.invalid:443"}
	blocked := "blocked.example:443"
	if len(regexMode) != 0 && regexMode[0] {
		destinations = []string{"proxy.example:443"}
	}
	if cidr {
		profile.Rules = []domain.PolicyRule{
			{Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
				{Op: "domain", Value: "ports.invalid"},
				{Op: "destination-port", Value: "8443-8444"},
				{Op: "destination-port", Value: "8444-8445"},
				{Op: "source-port", Value: "1024-65535"},
				{Op: "source-ip-cidr", Value: "127.0.0.0/8"},
				{Op: "source-ip-cidr", Value: "127.0.0.1/32"},
				{Op: "network", Value: "tcp"},
			}}, Action: domain.ActionRef{Kind: "reject"}},
			{Match: domain.MatchExpression{Op: "domain", Value: "ports.invalid"}, Action: domain.ActionRef{Kind: "group", Ref: "outer"}},
			{Match: domain.MatchExpression{Op: "domain", Value: "direct.only.invalid"}, Action: domain.ActionRef{Kind: "direct"}},
			{Match: domain.MatchExpression{Op: "or", Children: []domain.MatchExpression{
				{Op: "and", Children: []domain.MatchExpression{
					{Op: "ip-cidr", Value: "192.0.2.0/24"},
					{Op: "or", Children: []domain.MatchExpression{
						{Op: "domain-suffix", Value: "blocked.invalid"},
						{Op: "domain", Value: "also-blocked.invalid"},
					}},
				}},
				{Op: "not", Children: []domain.MatchExpression{
					{Op: "not", Children: []domain.MatchExpression{{Op: "ip-cidr", Value: "192.0.2.99/32"}}},
				}},
			}}, Action: domain.ActionRef{Kind: "reject"}},
			{Match: domain.MatchExpression{Op: "or", Children: []domain.MatchExpression{
				{Op: "ip-cidr", Value: "192.0.2.0/24"},
				{Op: "ip-cidr", Value: "2001:db8::/32"},
				{Op: "and", Children: []domain.MatchExpression{
					{Op: "domain-suffix", Value: "union.invalid"},
					{Op: "or", Children: []domain.MatchExpression{
						{Op: "domain", Value: "union.invalid"},
						{Op: "and", Children: []domain.MatchExpression{
							{Op: "or", Children: []domain.MatchExpression{
								{Op: "ip-cidr", Value: "198.51.100.128/25"},
								{Op: "ip-cidr", Value: "198.51.100.0/25"},
							}},
							{Op: "ip-cidr", Value: "198.51.100.0/24"},
						}},
					}},
				}},
			}}, Action: domain.ActionRef{Kind: "group", Ref: "outer"}},
			{Match: domain.MatchExpression{Op: "or", Children: []domain.MatchExpression{
				{Op: "domain", Value: "forward-by-name.invalid"},
				{Op: "not", Children: []domain.MatchExpression{{Op: "ip-cidr", Value: "127.0.0.0/8"}}},
			}}, Action: domain.ActionRef{Kind: "group", Ref: "outer"}},
			{Match: domain.MatchExpression{Op: "domain", Value: "reject-after-not.invalid"}, Action: domain.ActionRef{Kind: "reject"}},
			{Match: domain.MatchExpression{Op: "or", Children: []domain.MatchExpression{
				{Op: "not", Children: []domain.MatchExpression{
					{Op: "ip-cidr", Value: "127.0.0.1/32"},
				}},
				{Op: "and", Children: []domain.MatchExpression{
					{Op: "not", Children: []domain.MatchExpression{{Op: "ip-cidr", Value: "127.0.0.0/8"}}},
					{Op: "not", Children: []domain.MatchExpression{{Op: "ip-cidr", Value: "127.0.0.1/32"}}},
				}},
			}}, Action: domain.ActionRef{Kind: "reject"}},
			{Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
				{Op: "ip-cidr", Value: "127.0.0.1/32"},
				{Op: "or", Children: []domain.MatchExpression{
					{Op: "and", Children: []domain.MatchExpression{
						{Op: "and", Children: []domain.MatchExpression{
							{Op: "domain-suffix", Value: "terminal.invalid"},
							{Op: "not", Children: []domain.MatchExpression{{Op: "domain", Value: "except.terminal.invalid"}}},
						}},
						{Op: "not", Children: []domain.MatchExpression{{Op: "domain", Value: "also-except.terminal.invalid"}}},
					}},
					{Op: "domain", Value: "terminal-alias.invalid"},
				}},
			}}, Action: domain.ActionRef{Kind: "group", Ref: "outer"}},
			{Match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{
				{Op: "domain", Value: "except.terminal.invalid"},
			}}, Action: domain.ActionRef{Kind: "direct"}},
			{Match: domain.MatchExpression{Op: "domain", Value: "except.terminal.invalid"}, Action: domain.ActionRef{Kind: "reject"}},
		}
		destinations = []string{"192.0.2.10:443", "[2001:db8::1]:443", "resolved-cidr.invalid:443", "union.invalid:443", "sub.union.invalid:443", "203.0.113.10:443", "no-address.invalid:443", "forward-by-name.invalid:443", "forward.terminal.invalid:443", "terminal-alias.invalid:443", "ports.invalid:8443", "ports.invalid:8445"}
		blocked = "192.0.2.99:443"
	}
	if complement {
		profile.Rules = []domain.PolicyRule{
			{Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
				{Op: "domain", Value: "complement.invalid"},
				{Op: "not", Children: []domain.MatchExpression{
					{Op: "and", Children: []domain.MatchExpression{
						{Op: "destination-port", Value: "9000-9002"},
						{Op: "not", Children: []domain.MatchExpression{{Op: "destination-port", Value: "9001"}}},
					}},
				}},
			}}, Action: domain.ActionRef{Kind: "reject"}},
			{Match: domain.MatchExpression{Op: "domain", Value: "complement.invalid"}, Action: domain.ActionRef{Kind: "group", Ref: "outer"}},
			{Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
				{Op: "domain", Value: "union-complement.invalid"},
				{Op: "not", Children: []domain.MatchExpression{
					{Op: "or", Children: []domain.MatchExpression{
						{Op: "destination-port", Value: "9011"},
						{Op: "not", Children: []domain.MatchExpression{{Op: "destination-port", Value: "9010-9012"}}},
					}},
				}},
			}}, Action: domain.ActionRef{Kind: "reject"}},
			{Match: domain.MatchExpression{Op: "domain", Value: "union-complement.invalid"}, Action: domain.ActionRef{Kind: "group", Ref: "outer"}},
		}
		destinations = []string{"complement.invalid:9000", "complement.invalid:9002", "union-complement.invalid:9011", "union-complement.invalid:9013"}
		blocked = "complement.invalid:9001"
	}
	queries := make(chan string, 128)
	if network != "" {
		dnsPort := serveXrayDNSFixture(t, network, func(wire []byte) []byte {
			var query dnsmessage.Message
			if query.Unpack(wire) != nil || len(query.Questions) != 1 {
				return nil
			}
			question := query.Questions[0]
			select {
			case queries <- question.Name.String():
			default:
			}
			query.Response, query.RecursionAvailable = true, true
			if question.Type == dnsmessage.TypeA && question.Name.String() != "no-address.invalid." {
				answer := [4]byte{127, 0, 0, 1}
				if cidr && (question.Name.String() == "resolved-cidr.invalid." || question.Name.String() == "match.blocked.invalid." || question.Name.String() == "also-blocked.invalid.") {
					answer = [4]byte{192, 0, 2, 10}
				}
				if cidr && question.Name.String() == "sub.union.invalid." {
					answer = [4]byte{198, 51, 100, 10}
				}
				query.Answers = []dnsmessage.Resource{{
					Header: dnsmessage.ResourceHeader{Name: question.Name, Class: dnsmessage.ClassINET, TTL: 60},
					Body:   &dnsmessage.AResource{A: answer},
				}}
			}
			body, _ := query.Pack()
			return body
		})
		profile.Runtime.DNS = &domain.DNSIntent{Final: "selected", Servers: []domain.DNSResolver{
			{ID: "unused", Type: network, Address: "127.0.0.1", Port: 1},
			{ID: "selected", Type: network, Address: "127.0.0.1", Port: dnsPort},
		}}
		profile.Endpoints[0].Connection.Host = "relay.invalid"
		directURL = "http://" + net.JoinHostPort("direct.only.invalid", strconv.Itoa(local.Listener.Addr().(*net.TCPAddr).Port))
	}
	config := render.XrayFullConfig(profile, map[string]string{"relay": "Local relay"})
	if config == "" {
		t.Fatal("could not render policy")
	}
	path := filepath.Join(t.TempDir(), "client.json")
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	reserved.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "-config", path)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	for ctx.Err() == nil {
		conn, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if ctx.Err() != nil {
		t.Fatal("Xray listener did not start")
	}
	dialer, err := proxy.SOCKS5("tcp", address, nil, &net.Dialer{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	rejected := []string{blocked}
	if complement {
		rejected = append(rejected, "complement.invalid:9003", "union-complement.invalid:9010", "union-complement.invalid:9012")
	}
	if cidr {
		rejected = append(rejected, "match.blocked.invalid:443", "also-blocked.invalid:443", "reject-after-not.invalid:443", "127.0.0.2:443", "except.terminal.invalid:443", "ports.invalid:8444")
	}
	exchange := func(destination string) ([4]byte, error) {
		conn, err := dialer.Dial("tcp", destination)
		var response [4]byte
		if err == nil {
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(1500 * time.Millisecond))
			if _, err = conn.Write([]byte("echo")); err == nil {
				_, err = io.ReadFull(conn, response[:])
			}
		}
		return response, err
	}
	for _, destination := range destinations {
		if response, err := exchange(destination); err != nil || string(response[:]) != "echo" {
			t.Fatalf("selected relay did not carry %s: %v", destination, err)
		}
	}
	type rejectionResult struct {
		destination string
		err         error
	}
	results := make(chan rejectionResult, len(rejected))
	for _, destination := range rejected {
		go func() {
			_, err := exchange(destination)
			results <- rejectionResult{destination: destination, err: err}
		}()
	}
	for range rejected {
		if result := <-results; result.err == nil {
			t.Errorf("reject rule was bypassed by a later rule for %s", result.destination)
		}
	}
	transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: address})}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	directTargets := []string{directURL}
	if cidr {
		directTargets = append(directTargets, local.URL, "http://"+net.JoinHostPort("also-except.terminal.invalid", strconv.Itoa(local.Listener.Addr().(*net.TCPAddr).Port)), "http://"+net.JoinHostPort("outside.blocked.invalid", strconv.Itoa(local.Listener.Addr().(*net.TCPAddr).Port)))
	}
	for _, target := range directTargets {
		response, err := client.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil || response.StatusCode != 200 || string(payload) != "direct" {
			t.Fatal("direct action did not reach the target through the HTTP entry")
		}
	}
	if len(forwarded) != len(destinations) {
		t.Fatalf("relay handled %d connections, want %d", len(forwarded), len(destinations))
	}
	if network != "" {
		seen := map[string]bool{}
		for len(queries) > 0 {
			seen[<-queries] = true
		}
		if !seen["relay.invalid."] || !seen["direct.only.invalid."] || cidr && (!seen["resolved-cidr.invalid."] || !seen["match.blocked.invalid."] || !seen["outside.blocked.invalid."] || !seen["also-blocked.invalid."] || !seen["no-address.invalid."]) {
			t.Fatalf("selected resolver did not resolve both dial targets: %v", seen)
		}
	}
}

func TestXrayHistoricalClientRejectsNewTransportOptions(t *testing.T) {
	target := render.Target{AdapterID: "xray", Version: render.HistoricalClientXrayVersion}
	for _, transport := range []*domain.TransportOptions{
		{Type: "mkcp"},
		{Type: "xhttp", Path: "/relay", XHTTPMultiplex: &domain.XHTTPMultiplexOptions{MaxConnections: 4}},
	} {
		t.Run(transport.Type, func(t *testing.T) {
			f := clientProfile()
			f.Endpoints = f.Endpoints[:1]
			f.Endpoints[0].Connection = domain.Connection{
				Host: "proxy.example", Port: 443, Protocol: "vless",
				UUID: "00000000-0000-4000-8000-000000000011", Transport: transport,
			}
			f.Groups, f.Rules, f.Resources = nil, nil, nil
			f.Runtime = domain.ClientRuntime{}
			f.DefaultAction = domain.ActionRef{Kind: "direct"}
			for _, mode := range []render.OutputMode{render.NodesOnly, render.FullConfig} {
				_, err := render.DefaultClients().RenderBounded(f, target, mode)
				if err == nil || !strings.Contains(err.Error(), "TARGET_UNSUPPORTED") || !strings.Contains(err.Error(), render.ClientXrayVersion) {
					t.Fatalf("historical Xray did not report the transport incompatibility for %s: %v", mode, err)
				}
			}
		})
	}
}

func TestXrayFullConfigRendersGeoIPAndGeoSiteRoutingRules(t *testing.T) {
	profile := xrayFullFixture()
	profile.Rules = []domain.PolicyRule{
		{ID: "google", Match: domain.MatchExpression{Op: "geosite", Value: "google@cn"}, Action: domain.ActionRef{Kind: "reject"}},
		{ID: "private", Match: domain.MatchExpression{Op: "geoip", Value: "private"}, Action: domain.ActionRef{Kind: "direct"}},
	}
	var config struct {
		Routing struct {
			Rules []map[string]any `json:"rules"`
		} `json:"routing"`
	}
	if err := json.Unmarshal([]byte(render.XrayFullConfig(profile, map[string]string{"relay": "Relay"})), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Routing.Rules) != 3 {
		t.Fatalf("expected both geodata rules and fallback, got %#v", config.Routing.Rules)
	}
	if got := config.Routing.Rules[0]["domain"].([]any); len(got) != 1 || got[0] != "geosite:google@cn" || config.Routing.Rules[0]["outboundTag"] != "rw-reject" {
		t.Fatalf("GeoSite rule was not preserved: %#v", config.Routing.Rules[0])
	}
	if got := config.Routing.Rules[1]["ip"].([]any); len(got) != 1 || got[0] != "geoip:private" || config.Routing.Rules[1]["outboundTag"] != "rw-direct" {
		t.Fatalf("GeoIP rule was not preserved: %#v", config.Routing.Rules[1])
	}
}

func TestXrayFullConfigRejectsUnprovenGeoDataIntersections(t *testing.T) {
	for _, match := range []domain.MatchExpression{
		{Op: "and", Children: []domain.MatchExpression{{Op: "geosite", Value: "google"}, {Op: "domain-suffix", Value: "google.com"}}},
		{Op: "and", Children: []domain.MatchExpression{{Op: "geoip", Value: "private"}, {Op: "ip-cidr", Value: "127.0.0.0/8"}}},
	} {
		profile := xrayFullFixture()
		profile.Rules = []domain.PolicyRule{{ID: "unproven-intersection", Match: match, Action: domain.ActionRef{Kind: "reject"}}}
		if got := render.XrayFullConfig(profile, map[string]string{"relay": "Relay"}); got != "" {
			t.Fatalf("unproven geodata intersection was silently approximated: %s", got)
		}
	}
}

func TestXrayFullConfigPreservesPortRuleCombinations(t *testing.T) {
	profile := xrayFullFixture()
	profile.Rules = []domain.PolicyRule{
		{Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
			{Op: "destination-port", Value: "443,8000-8080"},
			{Op: "destination-port", Value: "443,8050-9000"},
			{Op: "source-port", Value: "12000,12010-12020"},
		}}, Action: domain.ActionRef{Kind: "reject"}},
		{Match: domain.MatchExpression{Op: "or", Children: []domain.MatchExpression{
			{Op: "domain", Value: "relay.example"},
			{Op: "destination-port", Value: "8443"},
		}}, Action: domain.ActionRef{Kind: "group", Ref: "outer"}},
	}
	var config struct {
		Routing struct {
			Rules []struct {
				Port, SourcePort, OutboundTag string
				Domain                        []string
			}
		}
	}
	if err := json.Unmarshal([]byte(render.XrayFullConfig(profile, map[string]string{"relay": "Relay"})), &config); err != nil {
		t.Fatal(err)
	}
	rules := config.Routing.Rules
	if len(rules) != 4 || rules[0].Port != "443,8050-8080" || rules[0].SourcePort != "12000,12010-12020" ||
		rules[0].OutboundTag != "rw-reject" || len(rules[1].Domain) != 1 || rules[1].Domain[0] != "full:relay.example" ||
		rules[1].OutboundTag != "node-relay" || rules[2].Port != "8443" || rules[2].OutboundTag != "node-relay" ||
		rules[3].OutboundTag != "rw-direct" {
		t.Fatalf("unexpected Xray port rules: %+v", rules)
	}
}

func TestXrayFullConfigCompilesComplementOfPortExclusion(t *testing.T) {
	profile := xrayFullFixture()
	profile.Rules = []domain.PolicyRule{
		{Match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{
			{Op: "and", Children: []domain.MatchExpression{
				{Op: "destination-port", Value: "8443-8445"},
				{Op: "not", Children: []domain.MatchExpression{{Op: "destination-port", Value: "8444"}}},
			}},
		}}, Action: domain.ActionRef{Kind: "reject"}},
		{Match: domain.MatchExpression{Op: "domain", Value: "relay.invalid"}, Action: domain.ActionRef{Kind: "group", Ref: "outer"}},
	}
	var config struct {
		Routing struct {
			Rules []struct {
				Port, OutboundTag string
				Domain            []string
			}
		}
	}
	if err := json.Unmarshal([]byte(render.XrayFullConfig(profile, map[string]string{"relay": "Relay"})), &config); err != nil {
		t.Fatal(err)
	}
	rules := config.Routing.Rules
	if len(rules) != 4 ||
		rules[0].Port != "8444" || rules[0].OutboundTag != "rw-reject" ||
		rules[1].Port != "8443-8445" || len(rules[1].Domain) != 1 || rules[1].Domain[0] != "full:relay.invalid" || rules[1].OutboundTag != "node-relay" ||
		rules[2].Port != "8443-8445" || rules[2].OutboundTag != "rw-direct" ||
		rules[3].OutboundTag != "rw-reject" {
		t.Fatalf("unexpected compiled routing: %+v", rules)
	}
}

func TestXrayClientMixedObservatoryAndReverseGeoIPAndNoHTMLEscape(t *testing.T) {
	profile := domain.ClientProfileIR{
		SchemaVersion: "1.0",
		ID:            "xray-mixed-obs",
		Name:          "Mixed Observatory",
		OwnerID:       "owner-1",
		Revision:      "1",
		Endpoints: []domain.ClientEndpoint{
			{ID: "ep1", OwnerID: "owner-1", Origin: "imported", Name: "Node A & B", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.1", Port: 1080}},
			{ID: "ep2", OwnerID: "owner-1", Origin: "imported", Name: "Node <C>", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.2", Port: 1080}},
			{ID: "ep3", OwnerID: "owner-1", Origin: "imported", Name: "Node D", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.3", Port: 1080}},
		},
		Groups: []domain.PolicyGroup{
			{
				ID: "g-ping", Name: "Ping", Kind: "url-test",
				TestURL: "https://example.com/probe?a=1&b=2", IntervalSeconds: 30,
				Members: []domain.ActionRef{{Kind: "endpoint", Ref: "ep1"}, {Kind: "endpoint", Ref: "ep2"}},
			},
			{
				ID: "g-load", Name: "Load", Kind: "load-balance", Strategy: "least-load",
				TestURL: "https://example.com/probe?a=1&b=2", IntervalSeconds: 30,
				Members: []domain.ActionRef{{Kind: "endpoint", Ref: "ep2"}, {Kind: "endpoint", Ref: "ep3"}},
			},
		},
		Rules: []domain.PolicyRule{
			{ID: "r-geoip", Match: domain.MatchExpression{Op: "geoip", Value: "!cn"}, Action: domain.ActionRef{Kind: "group", Ref: "g-load"}},
		},
		DefaultAction: domain.ActionRef{Kind: "group", Ref: "g-ping"},
	}
	res, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, render.FullConfig)
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	raw := res.Artifacts[0].Content
	if strings.Contains(raw, `\u0026`) || strings.Contains(raw, `\u003c`) {
		t.Fatalf("expected unescaped HTML characters in Xray JSON: %s", raw)
	}
	if !strings.Contains(raw, `"geoip:!cn"`) || strings.Contains(raw, `"!geoip:cn"`) {
		t.Fatalf("expected reverse GeoIP syntax geoip:!cn, got: %s", raw)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	if _, hasObs := doc["observatory"]; hasObs {
		t.Fatalf("expected observatory to be omitted when burstObservatory is active")
	}
	burst, ok := doc["burstObservatory"].(map[string]any)
	if !ok {
		t.Fatalf("expected burstObservatory in rendered config")
	}
	sel, _ := burst["subjectSelector"].([]any)
	if len(sel) != 3 {
		t.Fatalf("expected merged subjectSelector with all 3 endpoints, got %#v", sel)
	}
}
