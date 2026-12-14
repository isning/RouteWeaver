package httpapi_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/resources"
)

func TestMihomoProfileImportPreviewReturnsEditableProfileWithoutSaving(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "mihomo-profile-import")
	content := `proxies:
  - name: west
    type: socks5
    server: 192.0.2.10
    port: 1080
    username: alice
    password: imported-secret
  - name: east
    type: socks5
    server: 192.0.2.11
    port: 1080
    username: bob
    password: other-secret
proxy-groups:
  - name: automatic
    type: url-test
    include-all: true
    url: https://example.com/health
    interval: 300
  - name: proxy
    type: select
    proxies: [automatic, DIRECT]
rules:
  - DOMAIN-SUFFIX,example.org,proxy
  - MATCH,proxy
dns:
  enable: true
  nameserver: [https://1.1.1.1/dns-query]
  nameserver-policy:
    '+.internal.example': tcp://192.0.2.53:5353
`
	code, body, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles/import/mihomo", user.csrf, map[string]any{
		"id": "imported-profile", "name": " Imported ", "content": content,
	})
	if code != 200 {
		t.Fatalf("import preview: %d %s", code, raw)
	}
	var result struct {
		Profile  httpapi.Profile `json:"profile"`
		Warnings []struct {
			Sections []string `json:"sections"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatal(err)
	}
	if result.Profile.ID != "imported-profile" || result.Profile.Name != "Imported" || result.Profile.Target.AdapterID != "mihomo" || result.Profile.IR.DefaultAction.Kind != "group" || len(result.Profile.IR.Groups) != 2 || len(result.Profile.IR.Rules) != 1 {
		t.Fatalf("profile intent was not returned for editing: %+v", result.Profile)
	}
	if !strings.Contains(raw, "imported-secret") || len(result.Warnings) != 0 || result.Profile.IR.Runtime.DNS == nil || len(result.Profile.IR.Runtime.DNS.Rules) != 1 {
		t.Fatalf("owner preview lost credentials or omitted section diagnostics: %s", raw)
	}
	if code, _, raw = req(t, user.c, "GET", srv.URL+"/api/me/profiles", "", nil); code != 200 || strings.Contains(raw, "imported-profile") {
		t.Fatalf("preview unexpectedly persisted a profile: %d %s", code, raw)
	}
	if _, ok := body["profile"]; !ok {
		t.Fatalf("missing imported profile: %s", raw)
	}
	code, _, raw = req(t, user.c, "POST", srv.URL+"/api/me/profiles", user.csrf, result.Profile)
	if code != 200 {
		t.Fatalf("save imported profile: %d %s", code, raw)
	}
	code, output, raw := req(t, user.c, "POST", srv.URL+"/api/me/outputs", user.csrf, map[string]any{
		"id": "mihomo-import-output", "name": "Imported", "profileId": result.Profile.ID,
		"target": result.Profile.Target, "mode": render.FullConfig,
	})
	if code != 201 {
		t.Fatalf("publish imported profile: %d %s", code, raw)
	}
	code, config, raw := req(t, http.DefaultClient, "GET", srv.URL+output["feedPath"].(string), "", nil)
	if code != 200 {
		t.Fatalf("read imported profile output: %d %s", code, raw)
	}
	groups, ok := config["proxy-groups"].([]any)
	if !ok || len(groups) != 2 {
		t.Fatalf("published Mihomo output lost imported groups: %s", raw)
	}
	automatic, ok := groups[0].(map[string]any)
	if !ok {
		t.Fatalf("published automatic group has unexpected shape: %#v", groups[0])
	}
	members, ok := automatic["proxies"].([]any)
	if !ok || len(members) != 2 || members[0] != "west" || members[1] != "east" {
		t.Fatalf("published dynamic membership changed: %#v", automatic["proxies"])
	}
	rules, ok := config["rules"].([]any)
	if !ok || len(rules) != 2 || rules[0] != "DOMAIN-SUFFIX,example.org,proxy" || rules[1] != "MATCH,proxy" {
		t.Fatalf("published Mihomo output changed imported rules/default: %s", raw)
	}
	dns, ok := config["dns"].(map[string]any)
	if !ok || dns["enable"] != true || len(dns["nameserver"].([]any)) != 1 ||
		dns["nameserver-policy"].(map[string]any)["+.internal.example"] != "tcp://192.0.2.53:5353" {
		t.Fatalf("published Mihomo output changed imported DNS settings: %s", raw)
	}
}

func TestXrayProfileImportPreviewMapsRulesWithoutSaving(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "xray-profile-import")
	content := `{"inbounds":[{"tag":"local","listen":"127.0.0.1","port":1080,"protocol":"socks"}],"outbounds":[{"tag":"direct","protocol":"freedom","settings":{}},{"tag":"proxy-a","protocol":"socks","settings":{"servers":[{"address":"proxy.example","port":1080,"users":[{"user":"alice","pass":"imported-secret"}]}]}},{"tag":"proxy-b","protocol":"socks","settings":{"servers":[{"address":"other.example","port":1080}]}},{"tag":"backup","protocol":"socks","settings":{"servers":[{"address":"backup.example","port":1080}]}},{"tag":"reject","protocol":"blackhole","settings":{}}],"observatory":{"subjectSelector":["proxy-"],"probeUrl":"https://probe.example/health","probeInterval":"60s"},"routing":{"balancers":[{"tag":"auto","selector":["proxy-"],"fallbackTag":"backup","strategy":{"type":"leastPing"}}],"rules":[{"type":"field","domain":["domain:example.org"],"balancerTag":"auto"},{"type":"field","ip":["192.0.2.0/24"],"outboundTag":"reject"}]},"dns":{"servers":["1.1.1.1"]}}`
	code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles/import/xray", user.csrf, map[string]any{
		"id": "imported-xray-profile", "name": "Xray rules", "content": content,
	})
	if code != http.StatusOK {
		t.Fatalf("Xray profile import preview: %d %s", code, raw)
	}
	var result struct {
		Profile httpapi.Profile `json:"profile"`
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatal(err)
	}
	if result.Profile.Target.AdapterID != "xray" || result.Profile.Target.Version != render.ClientXrayVersion || len(result.Profile.IR.Endpoints) != 3 || len(result.Profile.IR.Groups) != 1 || len(result.Profile.IR.Rules) != 2 {
		t.Fatalf("Xray rules were not converted to an editable profile: %s", raw)
	}
	if !strings.Contains(raw, "imported-secret") {
		t.Fatalf("owner preview lost the imported endpoint credential: %s", raw)
	}
	if result.Profile.IR.Rules[0].Action.Kind != "group" || result.Profile.IR.Groups[0].XrayFallbackEndpointID == "" {
		t.Fatalf("balancer routing was not preserved: %+v", result.Profile.IR)
	}
	if result.Profile.IR.Runtime.DNS == nil || len(result.Profile.IR.Runtime.DNS.Servers) != 1 || result.Profile.IR.Runtime.DNS.Servers[0].Address != "1.1.1.1" {
		t.Fatalf("Xray DNS upstream was not imported: %+v", result.Profile.IR.Runtime.DNS)
	}
	if code, _, raw = req(t, user.c, "GET", srv.URL+"/api/me/profiles", "", nil); code != http.StatusOK || strings.Contains(raw, "imported-xray-profile") {
		t.Fatalf("preview unexpectedly persisted a profile: %d %s", code, raw)
	}
	if code, _, raw = req(t, user.c, "POST", srv.URL+"/api/me/profiles", user.csrf, result.Profile); code != http.StatusOK {
		t.Fatalf("save imported Xray profile: %d %s", code, raw)
	}
	code, output, raw := req(t, user.c, "POST", srv.URL+"/api/me/outputs", user.csrf, map[string]any{
		"id": "xray-import-output", "name": "Imported", "profileId": result.Profile.ID,
		"target": result.Profile.Target, "mode": render.FullConfig,
	})
	if code != http.StatusCreated {
		t.Fatalf("publish imported Xray profile: %d %s", code, raw)
	}
	code, config, raw := req(t, http.DefaultClient, "GET", srv.URL+output["feedPath"].(string), "", nil)
	if code != http.StatusOK {
		t.Fatalf("read imported Xray output: %d %s", code, raw)
	}
	dns, ok := config["dns"].(map[string]any)
	servers, serversOK := dns["servers"].([]any)
	var server map[string]any
	if serversOK && len(servers) == 1 {
		server, _ = servers[0].(map[string]any)
	}
	if !ok || !serversOK || len(servers) != 1 || server["address"] != "1.1.1.1" {
		t.Fatalf("published Xray output lost imported DNS: %s", raw)
	}
}

func TestMihomoProfileImportRejectsUnrepresentableRouting(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "mihomo-profile-import-invalid")
	content := "proxies: []\nproxy-groups: []\nrules:\n  - RULE-SET,private,DIRECT\n"
	code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles/import/mihomo", user.csrf, map[string]any{
		"name": "Rejected", "content": content,
	})
	if code != 422 || !strings.Contains(raw, "RULE-SET") {
		t.Fatalf("unrepresentable route rule was accepted: %d %s", code, raw)
	}
}

func TestMihomoProfileImportMapsOwnedRuleProvider(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "mihomo-profile-import-ruleset")
	upload := map[string]any{
		"resource": map[string]any{
			"id": "accepted-private-rules", "name": "Private rules", "updatePolicy": "follow",
			"formats": []any{map[string]any{"format": "mihomo-text", "behavior": "domain"}},
		},
		"contentBase64": base64.StdEncoding.EncodeToString([]byte("example.org\n")),
	}
	if code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/resources/import", user.csrf, upload); code != http.StatusCreated {
		t.Fatalf("import rule file: %d %s", code, raw)
	}
	content := `proxies: []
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
`
	code, preview, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles/import/mihomo", user.csrf, map[string]any{
		"name": "Imported", "content": content,
	})
	if code != http.StatusOK || preview["profile"] != nil {
		t.Fatalf("rule provider review step: %d %s", code, raw)
	}
	requirements, ok := preview["resourceRequirements"].([]any)
	if !ok || len(requirements) != 1 {
		t.Fatalf("rule provider requirements missing: %s", raw)
	}
	available := requirements[0].(map[string]any)["available"].([]any)
	if len(available) != 1 || available[0].(map[string]any)["id"] != "accepted-private-rules" {
		t.Fatalf("owned matching rule file not offered: %s", raw)
	}
	code, preview, raw = req(t, user.c, "POST", srv.URL+"/api/me/profiles/import/mihomo", user.csrf, map[string]any{
		"name": "Imported", "content": content,
		"resources": map[string]string{"private": "accepted-private-rules"},
	})
	if code != http.StatusOK {
		t.Fatalf("mapped rule provider import: %d %s", code, raw)
	}
	profile := preview["profile"].(map[string]any)
	ir := profile["ir"].(map[string]any)
	rules := ir["rules"].([]any)
	if len(ir["resources"].([]any)) != 1 || rules[0].(map[string]any)["match"].(map[string]any)["op"] != "resource" {
		t.Fatalf("imported profile lost provider mapping: %s", raw)
	}
	code, _, raw = req(t, user.c, "POST", srv.URL+"/api/me/profiles/import/mihomo", user.csrf, map[string]any{
		"name": "Imported", "content": content,
		"resources": map[string]string{"private": "foreign-resource"},
	})
	if code != http.StatusUnprocessableEntity || !strings.Contains(raw, "当前账号") {
		t.Fatalf("foreign resource must be rejected: %d %s", code, raw)
	}
}

func TestMihomoProfileImportFiltersRemoteRuleProvidersBySourceAndInterval(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "mihomo-profile-import-remote-rules")
	seed := func(id, source string, interval int) {
		file, err := resources.AcceptRuleFile(domain.RuleResource{
			ID: id, OwnerID: user.id, Name: id,
			UpdatePolicy: "follow", IntervalSeconds: interval, Formats: []domain.RuleResourceFormat{{Format: "mihomo-text", Behavior: "domain"}},
		}, []byte("example.org\n"))
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(file.Resource)
		if err != nil {
			t.Fatal(err)
		}
		var record map[string]any
		if err := json.Unmarshal(encoded, &record); err != nil {
			t.Fatal(err)
		}
		record["sourceUrl"] = source
		record["sourceIntervalSeconds"] = interval
		record["refreshStatus"] = "accepted"
		record["inspection"] = file.Inspection
		if err := s.TenantPut(user.id, "resources", id, record); err != nil {
			t.Fatal(err)
		}
		if err := s.TenantPut(user.id, "resource-versions", file.Resource.PrimaryFormat().AcceptedVersion, file); err != nil {
			t.Fatal(err)
		}
	}
	const source = "https://rules.example/list"
	seed("matching-remote", source, 3600)
	seed("wrong-source", "https://rules.example/other", 3600)
	seed("wrong-interval", source, 7200)
	remoteManifest := domain.RuleResource{
		ID: "remote-manifest", OwnerID: user.id, Name: "Remote provider",

		Visibility: "public", UpdatePolicy: "follow", IntervalSeconds: 3600, Formats: []domain.RuleResourceFormat{{Revision: "reviewed",
			Digest: "sha256:" + strings.Repeat("a", 64), Format: "mihomo-text", Behavior: "domain",
			Location: "remote", URL: source}},
	}
	if code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/resources", user.csrf, remoteManifest); code != http.StatusOK {
		t.Fatalf("save remote rule resource: %d %s", code, raw)
	}
	content := `proxies: []
proxy-groups: []
rule-providers:
  private:
    type: http
    behavior: domain
    format: text
    url: https://rules.example/list
    path: ./rules/private.txt
    interval: 3600
rules:
  - RULE-SET,private,DIRECT
  - MATCH,DIRECT
`
	code, preview, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles/import/mihomo", user.csrf, map[string]any{
		"name": "Imported", "content": content,
	})
	if code != http.StatusOK {
		t.Fatalf("provider inspection: %d %s", code, raw)
	}
	available := preview["resourceRequirements"].([]any)[0].(map[string]any)["available"].([]any)
	availableIDs := map[string]bool{}
	for _, item := range available {
		availableIDs[item.(map[string]any)["id"].(string)] = true
	}
	if len(available) != 2 || !availableIDs["matching-remote"] || !availableIDs["remote-manifest"] {
		t.Fatalf("source/interval mismatch appeared as an option: %s", raw)
	}
	for _, wrong := range []string{"wrong-source", "wrong-interval"} {
		code, _, raw = req(t, user.c, "POST", srv.URL+"/api/me/profiles/import/mihomo", user.csrf, map[string]any{
			"name": "Imported", "content": content, "resources": map[string]string{"private": wrong},
		})
		if code != http.StatusUnprocessableEntity {
			t.Fatalf("mismatched remote resource %q was accepted: %d %s", wrong, code, raw)
		}
	}
	code, imported, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles/import/mihomo", user.csrf, map[string]any{
		"name": "Imported", "content": content, "resources": map[string]string{"private": "matching-remote"},
	})
	if code != http.StatusOK || imported["profile"] == nil {
		t.Fatalf("matching remote rule provider was not imported: %d %s", code, raw)
	}
	code, imported, raw = req(t, user.c, "POST", srv.URL+"/api/me/profiles/import/mihomo", user.csrf, map[string]any{
		"name": "Imported", "content": content, "resources": map[string]string{"private": "remote-manifest"},
	})
	if code != http.StatusOK || imported["profile"].(map[string]any)["ir"].(map[string]any)["resources"].([]any)[0].(map[string]any)["formats"].([]any)[0].(map[string]any)["location"] != "remote" {
		t.Fatalf("remote rule refresh settings were not preserved: %d %s", code, raw)
	}
}

func TestSingBoxProfileImportPreviewReturnsEditableProfile(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "singbox-profile-import")
	content := `{"outbounds":[{"type":"socks","tag":"west","server":"192.0.2.10","server_port":1080,"username":"alice","password":"imported-secret"},{"type":"selector","tag":"manual","outbounds":["west"]}],"route":{"rules":[{"domain_suffix":["example.org"],"outbound":"manual"},{"type":"logical","mode":"or","rules":[{"domain":"one.example"},{"type":"logical","mode":"and","rules":[{"network":"tcp"},{"protocol":"tls"}]}],"invert":true,"outbound":"manual"},{"domain_suffix":"blocked.example","action":"reject"},{"domain_suffix":"dns.example","action":"hijack-dns"}],"final":"manual"},"dns":{"servers":[{"type":"udp","tag":"local","server":"192.0.2.53"}],"rules":[{"domain_suffix":["internal.example"],"server":"local"}],"final":"local"}}`
	code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles/import/sing-box", user.csrf, map[string]any{
		"name": "Imported", "content": content,
	})
	if code != http.StatusOK {
		t.Fatalf("sing-box import preview: %d %s", code, raw)
	}
	var result struct {
		Profile  httpapi.Profile `json:"profile"`
		Warnings []struct {
			Sections []string `json:"sections"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatal(err)
	}
	if result.Profile.Target.AdapterID != "sing-box" || result.Profile.Target.Version != render.SingBoxVersion || len(result.Profile.IR.Endpoints) != 1 || len(result.Profile.IR.Groups) != 1 || len(result.Profile.IR.Groups[0].Members) != 1 || len(result.Profile.IR.Rules) != 4 {
		t.Fatalf("sing-box routing profile was not imported: %+v", result.Profile)
	}
	logical := result.Profile.IR.Rules[1].Match
	if logical.Op != "not" || len(logical.Children) != 1 || logical.Children[0].Op != "or" || !result.Profile.IR.Runtime.Sniff {
		t.Fatalf("sing-box logical route semantics were not retained: match=%+v runtime=%+v", logical, result.Profile.IR.Runtime)
	}
	if result.Profile.IR.Rules[2].Action.Kind != "reject" || result.Profile.IR.Rules[3].Action.Kind != "hijack-dns" {
		t.Fatalf("sing-box route actions were not imported: %+v", result.Profile.IR.Rules)
	}
	if result.Profile.IR.Runtime.DNS == nil || len(result.Profile.IR.Runtime.DNS.Servers) != 1 || len(result.Profile.IR.Runtime.DNS.Rules) != 1 || result.Profile.IR.Runtime.DNS.Final != result.Profile.IR.Runtime.DNS.Servers[0].ID {
		t.Fatalf("sing-box DNS configuration was not imported: %+v", result.Profile.IR.Runtime.DNS)
	}
	if !strings.Contains(raw, "imported-secret") || len(result.Warnings) != 0 {
		t.Fatalf("credentials or DNS import diagnostics are incorrect: %s", raw)
	}
	if code, _, raw = req(t, user.c, "GET", srv.URL+"/api/me/profiles", "", nil); code != http.StatusOK || strings.Contains(raw, result.Profile.ID) {
		t.Fatalf("preview unexpectedly persisted a profile: %d %s", code, raw)
	}
	if code, _, raw = req(t, user.c, "POST", srv.URL+"/api/me/profiles", user.csrf, result.Profile); code != http.StatusOK {
		t.Fatalf("save imported sing-box profile: %d %s", code, raw)
	}
	code, output, raw := req(t, user.c, "POST", srv.URL+"/api/me/outputs", user.csrf, map[string]any{
		"id": "singbox-import-output", "name": "Imported", "profileId": result.Profile.ID,
		"target": result.Profile.Target, "mode": render.FullConfig,
	})
	if code != http.StatusCreated {
		t.Fatalf("publish imported sing-box profile: %d %s", code, raw)
	}
	code, config, raw := req(t, http.DefaultClient, "GET", srv.URL+output["feedPath"].(string), "", nil)
	if code != http.StatusOK {
		t.Fatalf("read imported sing-box output: %d %s", code, raw)
	}
	dns, ok := config["dns"].(map[string]any)
	servers, serversOK := dns["servers"].([]any)
	var server map[string]any
	if serversOK && len(servers) == 1 {
		server, _ = servers[0].(map[string]any)
	}
	if !ok || !serversOK || len(servers) != 1 || server["server"] != "192.0.2.53" {
		t.Fatalf("published sing-box output lost imported DNS: %s", raw)
	}
	route, routeOK := config["route"].(map[string]any)
	rules, rulesOK := route["rules"].([]any)
	if !routeOK || !rulesOK || len(rules) < 4 {
		t.Fatalf("published sing-box output lost imported rules: %s", raw)
	}
	logicalPreserved, rejectPreserved, hijackPreserved := false, false, false
	for _, item := range rules {
		logicalOutput, _ := item.(map[string]any)
		if logicalOutput["type"] == "logical" && logicalOutput["mode"] == "or" && logicalOutput["invert"] == true {
			logicalPreserved = true
		}
		switch logicalOutput["action"] {
		case "reject":
			rejectPreserved = true
		case "hijack-dns":
			hijackPreserved = true
		}
	}
	if !logicalPreserved || !rejectPreserved || !hijackPreserved {
		t.Fatalf("published sing-box output changed imported route rules/actions: %s", raw)
	}
}

func TestSingBoxProfileImportMapsOwnedRuleSet(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "singbox-profile-import-ruleset")
	file := `{"version":3,"rules":[{"domain_suffix":["example.org"]}]}`
	code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/resources/import", user.csrf, map[string]any{
		"resource":      map[string]any{"id": "accepted-singbox-rules", "name": "Example domains", "updatePolicy": "pinned", "formats": []any{map[string]any{"format": "sing-box-source"}}},
		"contentBase64": base64.StdEncoding.EncodeToString([]byte(file)),
	})
	if code != http.StatusCreated {
		t.Fatalf("accept sing-box rule file: %d %s", code, raw)
	}
	content := `{"outbounds":[{"type":"direct","tag":"direct"}],"route":{"rule_set":[{"type":"local","tag":"example","format":"source","path":"rules/example.json"}],"rules":[{"type":"logical","mode":"and","rules":[{"domain":"example.org"},{"rule_set":"example"}],"outbound":"direct"}],"final":"direct"}}`
	code, preview, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles/import/sing-box", user.csrf, map[string]any{"name": "Imported", "content": content})
	if code != http.StatusOK || preview["profile"] != nil {
		t.Fatalf("rule-set selection step: %d %s", code, raw)
	}
	requirements, ok := preview["resourceRequirements"].([]any)
	if !ok || len(requirements) != 1 {
		t.Fatalf("sing-box rule-set requirement missing: %s", raw)
	}
	available := requirements[0].(map[string]any)["available"].([]any)
	if len(available) != 1 || available[0].(map[string]any)["id"] != "accepted-singbox-rules" {
		t.Fatalf("owned matching rule file not offered: %s", raw)
	}
	code, preview, raw = req(t, user.c, "POST", srv.URL+"/api/me/profiles/import/sing-box", user.csrf, map[string]any{
		"name": "Imported", "content": content, "resources": map[string]string{"example": "accepted-singbox-rules"},
	})
	if code != http.StatusOK {
		t.Fatalf("mapped sing-box rule set: %d %s", code, raw)
	}
	ir := preview["profile"].(map[string]any)["ir"].(map[string]any)
	rules := ir["rules"].([]any)
	match := rules[0].(map[string]any)["match"].(map[string]any)
	children, childrenOK := match["children"].([]any)
	if len(ir["resources"].([]any)) != 1 || match["op"] != "and" || !childrenOK || len(children) != 2 || children[1].(map[string]any)["op"] != "resource" {
		t.Fatalf("imported profile lost rule-set mapping: %s", raw)
	}
	profile := preview["profile"].(map[string]any)
	code, _, raw = req(t, user.c, "POST", srv.URL+"/api/me/profiles", user.csrf, profile)
	if code != http.StatusOK {
		t.Fatalf("save imported profile with rule set: %d %s", code, raw)
	}
	code, output, raw := req(t, user.c, "POST", srv.URL+"/api/me/outputs", user.csrf, map[string]any{
		"id": "singbox-ruleset-output", "name": "Imported", "profileId": profile["id"], "target": profile["target"], "mode": render.FullConfig,
	})
	if code != http.StatusCreated || output["delivery"] != "bundle" {
		t.Fatalf("publish imported profile with rule set: %d %s", code, raw)
	}
	code, _, raw = req(t, user.c, "POST", srv.URL+"/api/me/profiles/import/sing-box", user.csrf, map[string]any{
		"name": "Imported", "content": `{"outbounds":[]}`, "resources": map[string]string{"unused": "accepted-singbox-rules"},
	})
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("unused resource mapping was accepted: %d %s", code, raw)
	}
}

func TestMihomoProfileImportAcceptsLargeBoundedConfigBody(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "mihomo-profile-import-large")
	content := "proxies: []\nproxy-groups: []\nrules: []\n#" + strings.Repeat("x", 2<<20)
	code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles/import/mihomo", user.csrf, map[string]any{
		"name": "Large config", "content": content,
	})
	if code != http.StatusOK {
		t.Fatalf("bounded large profile import: %d %s", code, raw)
	}
}
