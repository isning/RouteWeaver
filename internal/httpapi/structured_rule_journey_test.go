package httpapi_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"reflect"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestStaticDNSAnswersPersistAndPublishForSupportedClients(t *testing.T) {
	targets := []render.Target{
		{AdapterID: "xray", Version: render.ClientXrayVersion},
		{AdapterID: "sing-box", Version: render.SingBoxVersion},
	}
	for _, target := range targets {
		t.Run(target.AdapterID, func(t *testing.T) {
			s, srv := makeServer(t)
			u := inviteClient(t, s, srv, "static-dns-owner")
			p := templateTestProfile("static-dns", target)
			p.IR.Runtime.DNS = &domain.DNSIntent{
				Servers: []domain.DNSResolver{{ID: "default", Type: "udp", Address: "1.1.1.1"}}, Final: "default",
				Rules: []domain.DNSRule{{Match: "domain", Domain: "service.example", Addresses: []string{"192.0.2.40", "2001:db8::40"}}},
			}
			code, _, raw := req(t, u.c, "POST", srv.URL+"/api/me/profiles", u.csrf, p)
			if code != 200 {
				t.Fatalf("save profile: %d %s", code, raw)
			}
			code, _, raw = req(t, u.c, "GET", srv.URL+"/api/me/profiles/static-dns", "", nil)
			if code != 200 {
				t.Fatalf("read profile: %d %s", code, raw)
			}
			var stored httpapi.Profile
			if err := json.Unmarshal([]byte(raw), &stored); err != nil {
				t.Fatal(err)
			}
			if got := stored.IR.Runtime.DNS.Rules[0].Addresses; !reflect.DeepEqual(got, []string{"192.0.2.40", "2001:db8::40"}) {
				t.Fatalf("saved static DNS answers differ: %#v", got)
			}
			code, preview, raw := req(t, u.c, "POST", srv.URL+"/api/me/profiles/static-dns/preview", u.csrf, map[string]any{})
			if code != 200 || preview["valid"] != true {
				t.Fatalf("preview profile: %d %s", code, raw)
			}
			code, output, raw := req(t, u.c, "POST", srv.URL+"/api/me/outputs", u.csrf, map[string]any{"id": "static-dns-output", "name": "Static DNS", "profileId": "static-dns"})
			if code != 201 {
				t.Fatalf("create output: %d %s", code, raw)
			}
			files := downloadBundle(t, u.c, srv.URL+output["downloadPath"].(string))
			artifact := target.AdapterID + ".json"
			var config map[string]any
			if err := yaml.Unmarshal(files[artifact], &config); err != nil {
				t.Fatal(err)
			}
			if config["dns"] == nil {
				t.Fatalf("published %s client config omitted static DNS intent", target.AdapterID)
			}
		})
	}
}

func TestStaticDNSAnswersPublishForMihomo(t *testing.T) {
	s, srv := makeServer(t)
	u := inviteClient(t, s, srv, "mihomo-static-dns-owner")
	p := templateTestProfile("mihomo-static-dns", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion})
	p.IR.Runtime.DNS = &domain.DNSIntent{
		Servers: []domain.DNSResolver{{ID: "default", Type: "udp", Address: "1.1.1.1"}}, Final: "default",
		Rules: []domain.DNSRule{{Match: "domain", Domain: "service.example", Addresses: []string{"192.0.2.40"}}},
	}
	code, _, raw := req(t, u.c, "POST", srv.URL+"/api/me/profiles", u.csrf, p)
	if code != 200 {
		t.Fatalf("save profile: %d %s", code, raw)
	}
	code, output, raw := req(t, u.c, "POST", srv.URL+"/api/me/outputs", u.csrf, map[string]string{"id": "mihomo-static-dns-output", "name": "Static DNS", "profileId": p.ID})
	if code != 201 {
		t.Fatalf("publish Mihomo static DNS profile: %d %s", code, raw)
	}
	code, _, feed := req(t, http.DefaultClient, "GET", srv.URL+output["feedPath"].(string), "", nil)
	if code != 200 || !strings.Contains(feed, `"service.example"`) || !strings.Contains(feed, "192.0.2.40") {
		t.Fatalf("Mihomo static DNS answer missing from published feed: %d %s", code, feed)
	}
}

// API/render composition only: no resolver queries, TUN activation or native process.
func TestStructuredRuntimeAndOwnedRuleVersionPublication(t *testing.T) {
	for _, engine := range []string{"mihomo", "sing-box"} {
		t.Run(engine, func(t *testing.T) {
			s, srv := makeServer(t)
			u := inviteClient(t, s, srv, "structured-owner")
			target := render.Target{AdapterID: engine, Version: render.MihomoVersion}
			format := "mihomo-yaml"
			body := func(name string) string { return "payload:\n  - '+." + name + ".example'\n" }
			if engine == "sing-box" {
				target.Version = render.SingBoxVersion
				format = "sing-box-source"
				body = func(name string) string { return `{"version":5,"rules":[{"domain_suffix":["` + name + `.example"]}]}` }
			}
			call := func(method, path string, data any, status int) map[string]any {
				t.Helper()
				code, value, raw := req(t, u.c, method, srv.URL+path, u.csrf, data)
				if code != status {
					t.Fatalf("%s %s: %d %s", method, path, code, raw)
				}
				return value
			}
			upload := func(name string) map[string]any {
				return call("POST", "/api/me/resources/import", map[string]any{"resource": map[string]any{"id": "owned", "format": format, "behavior": "domain", "updatePolicy": "follow"}, "contentBase64": base64.StdEncoding.EncodeToString([]byte(body(name)))}, 201)
			}
			old := upload("old")
			outputs := map[string]map[string]any{}
			frozen := map[string]map[string][]byte{}
			for _, policy := range []string{"pinned", "follow"} {
				p := templateTestProfile(policy, target)
				p.IR.Runtime = domain.ClientRuntime{MixedPort: 7890, DNS: &domain.DNSIntent{Servers: []domain.DNSResolver{{ID: "resolver", Type: "tls", Address: "192.0.2.53", Port: 853}}, Final: "resolver"}, Sniff: true, TUN: &domain.TUNIntent{Enabled: true, Addresses: []string{"172.19.0.1/30"}, AutoRoute: true}}
				p.IR.Resources = []domain.RuleResource{{ID: "owned", UpdatePolicy: policy, Formats: []domain.RuleResourceFormat{{AcceptedVersion: old["acceptedVersion"].(string)}}}}
				p.IR.Rules = []domain.PolicyRule{{ID: "owned-rule", Match: domain.MatchExpression{Op: "resource", Value: "owned"}, Action: domain.ActionRef{Kind: "reject"}}}
				call("POST", "/api/me/profiles", p, 200)
				if engine == "mihomo" {
					rejected := call("POST", "/api/me/profiles/"+policy+"/preview", map[string]any{}, 422)
					if !strings.Contains(rejected["detail"].(string), "RUNTIME_OPTION_UNSUPPORTED: runtime.tun") {
						t.Fatal(rejected)
					}
					p.IR.Runtime.TUN.Enabled = false
					saveCurrentProfileDraft(t, u, srv.URL+"/api/me/profiles/"+policy, p)
				}
				preview := call("POST", "/api/me/profiles/"+policy+"/preview", map[string]any{}, 200)
				if preview["valid"] != true {
					t.Fatalf("valid structured draft rejected: %v", preview)
				}
				outputs[policy] = call("POST", "/api/me/outputs", map[string]any{"id": policy, "name": policy, "profileId": policy}, 201)
				frozen[policy] = downloadBundle(t, u.c, srv.URL+outputs[policy]["downloadPath"].(string))
				var config map[string]any
				if err := json.Unmarshal(frozen[policy][engine+".json"], &config); err != nil {
					t.Fatal(err)
				}
				if config["dns"] == nil {
					t.Fatal("structured DNS missing")
				}
				if engine == "mihomo" {
					if config["sniffer"] == nil {
						t.Fatal("structured TUN/sniff omitted")
					}
				} else {
					raw, _ := json.Marshal(config)
					if !strings.Contains(string(raw), `"type":"tun"`) || !strings.Contains(string(raw), `"action":"sniff"`) {
						t.Fatal("structured TUN/sniff omitted", string(raw))
					}
				}
			}
			stale := call("POST", "/api/me/profiles/follow/preview", map[string]any{"outputId": "follow"}, 200)
			next := upload("new")
			call("POST", "/api/me/outputs/follow/publish", map[string]any{"previewDigest": stale["previewDigest"]}, 409)
			for _, policy := range []string{"pinned", "follow"} {
				if !reflect.DeepEqual(downloadBundle(t, u.c, srv.URL+outputs[policy]["downloadPath"].(string)), frozen[policy]) {
					t.Fatal("resource update or rejected publication mutated frozen output", policy)
				}
			}
			for _, policy := range []string{"pinned", "follow"} {
				review := call("POST", "/api/me/profiles/"+policy+"/preview", map[string]any{"outputId": policy}, 200)
				call("POST", "/api/me/outputs/"+policy+"/publish", map[string]any{"previewDigest": review["previewDigest"]}, 200)
				files := downloadBundle(t, u.c, srv.URL+outputs[policy]["downloadPath"].(string))
				expected := old
				name := "old"
				if policy == "follow" {
					expected = next
					name = "new"
				}
				if string(files[expected["path"].(string)]) != body(name) {
					t.Fatalf("%s resource version not preserved", policy)
				}
				if policy == "pinned" && !reflect.DeepEqual(downloadBundle(t, u.c, srv.URL+outputs["follow"]["downloadPath"].(string)), frozen["follow"]) {
					t.Fatal("sibling output changed")
				}
			}
		})
	}
}
