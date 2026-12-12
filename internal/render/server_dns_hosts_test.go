package render_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestServerDNSHostMappingsRenderForXrayAndSingBox(t *testing.T) {
	for _, target := range []struct {
		adapter string
		version string
	}{
		{adapter: render.ServerAdapterManagedXray, version: render.ManagedXrayVersion},
		{adapter: render.ServerAdapterManagedSingBox, version: render.ManagedSingBoxVersion},
	} {
		t.Run(target.adapter, func(t *testing.T) {
			ir := serverIR(target.adapter, target.version)
			ir.Programs[0].Instance.DNSHosts = []domain.CoreDNSHostMapping{{
				Domain: "internal.example.test", Addresses: []string{"192.0.2.10", "2001:db8::10"},
			}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			dns := config["dns"].(map[string]any)
			switch target.adapter {
			case render.ServerAdapterManagedXray:
				hosts := dns["hosts"].(map[string]any)
				if !equalJSONList(hosts["internal.example.test"], []any{"192.0.2.10", "2001:db8::10"}) {
					t.Fatalf("Xray DNS host mapping missing: %s", artifacts[0].Content)
				}
			case render.ServerAdapterManagedSingBox:
				servers := dns["servers"].([]any)
				found := false
				for _, raw := range servers {
					server, ok := raw.(map[string]any)
					if ok && server["type"] == "hosts" && server["tag"] == "rw-host-overrides" {
						found = equalJSONList(server["predefined"].(map[string]any)["internal.example.test"], []any{"192.0.2.10", "2001:db8::10"})
					}
				}
				if !found {
					t.Fatalf("sing-box hosts server missing: %s", artifacts[0].Content)
				}
				rules := dns["rules"].([]any)
				if len(rules) > 0 {
					first := rules[0].(map[string]any)
					if !equalJSONList(first["domain"], []any{"internal.example.test"}) || first["server"] != "rw-host-overrides" || first["action"] != "route" {
						t.Fatalf("DNS override must precede default DNS rules: %s", artifacts[0].Content)
					}
				}
			}
		})
	}
}

func TestServerDNSHostMappingsRejectInvalidEntries(t *testing.T) {
	for name, mapping := range map[string][]domain.CoreDNSHostMapping{
		"invalid domain": {{Domain: "*.example.test", Addresses: []string{"192.0.2.1"}}},
		"non IP target":  {{Domain: "valid.example.test", Addresses: []string{"target.example.test"}}},
		"duplicate domain": {
			{Domain: "same.example.test", Addresses: []string{"192.0.2.1"}},
			{Domain: "SAME.example.test", Addresses: []string{"192.0.2.2"}},
		},
		"empty target": {{Domain: "valid.example.test"}},
	} {
		t.Run(name, func(t *testing.T) {
			ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
			ir.Programs[0].Instance.DNSHosts = mapping
			if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "DNS_HOST_MAPPING_INVALID") {
				t.Fatalf("invalid DNS mapping was not rejected: %v", err)
			}
		})
	}
}

func TestServerDNSDomainRoutesRenderForXrayAndSingBox(t *testing.T) {
	for _, target := range []struct {
		adapter string
		version string
	}{
		{adapter: render.ServerAdapterManagedXray, version: render.ManagedXrayVersion},
		{adapter: render.ServerAdapterManagedSingBox, version: render.ManagedSingBoxVersion},
	} {
		t.Run(target.adapter, func(t *testing.T) {
			ir := serverIR(target.adapter, target.version)
			ir.Programs[0].Instance.DNSUpstream = domain.CoreDNSUpstream{Address: "1.1.1.1", Transport: "udp"}
			upstream := domain.CoreDNSUpstream{Address: "192.0.2.53", Port: 853, Transport: "tls", ServerName: "dns.corp.example.test"}
			if target.adapter == render.ServerAdapterManagedXray {
				upstream = domain.CoreDNSUpstream{Address: "192.0.2.53", Port: 443, Transport: "https", Path: "/dns-query"}
			}
			ir.Programs[0].Instance.DNSRoutes = []domain.CoreDNSRoute{{
				Match: "domain-suffix", Domain: "corp.example.test", Upstream: upstream,
			}}
			ir.Programs[0].Instance.DNSHosts = []domain.CoreDNSHostMapping{{Domain: "login.corp.example.test", Addresses: []string{"192.0.2.10"}}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			dns := config["dns"].(map[string]any)
			switch target.adapter {
			case render.ServerAdapterManagedXray:
				if dns["disableFallbackIfMatch"] != true {
					t.Fatalf("Xray must not fall back after a domain rule matches: %s", artifacts[0].Content)
				}
				servers := dns["servers"].([]any)
				if len(servers) != 2 {
					t.Fatalf("expected fallback and routed DNS servers, got %#v", servers)
				}
				routed := servers[1].(map[string]any)
				if routed["address"] != "https+local://192.0.2.53:443/dns-query" || routed["port"] != float64(443) || !equalJSONList(routed["domains"], []any{"domain:corp.example.test"}) {
					t.Fatalf("Xray routed DNS server mismatch: %#v", routed)
				}
			case render.ServerAdapterManagedSingBox:
				servers := dns["servers"].([]any)
				found := false
				for _, raw := range servers {
					server, ok := raw.(map[string]any)
					if ok && server["tag"] == "rw-dns-route-1" {
						found = server["type"] == "tls" && server["server"] == "192.0.2.53" && server["server_port"] == float64(853) && server["tls"].(map[string]any)["server_name"] == "dns.corp.example.test"
					}
				}
				if !found {
					t.Fatalf("sing-box routed DNS server missing: %#v", servers)
				}
				rules := dns["rules"].([]any)
				if len(rules) < 2 || rules[0].(map[string]any)["server"] != "rw-host-overrides" || rules[1].(map[string]any)["server"] != "rw-dns-route-1" {
					t.Fatalf("DNS host override must precede domain routing rules: %#v", rules)
				}
			}
		})
	}
}

func TestServerDNSRegexRoutesRenderForXrayAndSingBox(t *testing.T) {
	for _, target := range []struct{ adapter, version string }{
		{render.ServerAdapterManagedXray, render.ManagedXrayVersion},
		{render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion},
	} {
		t.Run(target.adapter, func(t *testing.T) {
			const pattern = `^([a-z0-9-]+\.)?corp\.example\.test$`
			ir := serverIR(target.adapter, target.version)
			ir.Programs[0].Instance.DNSRoutes = []domain.CoreDNSRoute{{
				Match: "domain-regex", Domain: pattern,
				Upstream: domain.CoreDNSUpstream{Address: "192.0.2.53", Port: 53, Transport: "udp"},
			}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			dns := config["dns"].(map[string]any)
			if target.adapter == render.ServerAdapterManagedXray {
				servers := dns["servers"].([]any)
				if len(servers) != 1 || !equalJSONList(servers[0].(map[string]any)["domains"], []any{"regexp:" + pattern}) {
					t.Fatalf("Xray DNS regex matcher missing: %#v", servers)
				}
				return
			}
			rules := dns["rules"].([]any)
			if len(rules) == 0 || !equalJSONList(rules[0].(map[string]any)["domain_regex"], []any{pattern}) {
				t.Fatalf("sing-box DNS regex matcher missing: %#v", rules)
			}
		})
	}
}

func TestServerDNSDomainRoutesRejectUnsupportedAndAmbiguousRules(t *testing.T) {
	for name, mutate := range map[string]func(*domain.CoreInstance){
		"invalid matcher": func(instance *domain.CoreInstance) { instance.DNSRoutes[0].Match = "domain-suffix-invalid" },
		"invalid domain":  func(instance *domain.CoreInstance) { instance.DNSRoutes[0].Domain = "*.example.test" },
		"invalid regex": func(instance *domain.CoreInstance) {
			instance.DNSRoutes[0].Match = "domain-regex"
			instance.DNSRoutes[0].Domain = "["
		},
		"missing upstream": func(instance *domain.CoreInstance) {
			instance.DNSRoutes[0].Upstream = domain.CoreDNSUpstream{}
		},
		"duplicate rule": func(instance *domain.CoreInstance) {
			instance.DNSRoutes = append(instance.DNSRoutes, instance.DNSRoutes[0])
		},
		"unsupported adapter": func(instance *domain.CoreInstance) { instance.AdapterID = "routeweaver/unknown" },
	} {
		t.Run(name, func(t *testing.T) {
			ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
			ir.Programs[0].Instance.DNSRoutes = []domain.CoreDNSRoute{{Match: "domain-suffix", Domain: "corp.example.test", Upstream: domain.CoreDNSUpstream{Address: "192.0.2.53"}}}
			mutate(&ir.Programs[0].Instance)
			if _, err := renderNativeServer(ir); err == nil {
				t.Fatal("invalid DNS policy was accepted")
			}
		})
	}
}

func TestNativeServerDNSHostMappings(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		if os.Getenv(target.env) == "" {
			continue
		}
		t.Run(target.AdapterID+"-"+target.Version, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			ir.Programs[0].Instance.DNSHosts = []domain.CoreDNSHostMapping{{Domain: "internal.example.test", Addresses: []string{"192.0.2.10", "2001:db8::10"}}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			target.checkArtifacts(t, artifacts)
		})
	}
}

func equalJSONList(got any, want []any) bool {
	values, ok := got.([]any)
	if !ok || len(values) != len(want) {
		return false
	}
	for i := range values {
		if values[i] != want[i] {
			return false
		}
	}
	return true
}
