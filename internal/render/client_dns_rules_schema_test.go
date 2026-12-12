package render

import (
	"encoding/json"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
	"routeweaver/internal/domain"
)

func TestDNSDomainRulesPassPinnedSingBoxSchema(t *testing.T) {
	p := domain.ClientProfileIR{
		SchemaVersion: "1.0", ID: "profile", Name: "DNS routing", OwnerID: "owner", Revision: "1",
		Endpoints:     []domain.ClientEndpoint{{ID: "node", Name: "Node", OwnerID: "owner", Origin: "imported", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.1", Port: 1080}}},
		DefaultAction: domain.ActionRef{Kind: "direct"},
		Runtime: domain.ClientRuntime{MixedPort: 7890, DNS: &domain.DNSIntent{
			Servers: []domain.DNSResolver{{ID: "default", Type: "udp", Address: "1.1.1.1"}, {ID: "private", Type: "tcp", Address: "192.0.2.53", Port: 5353}},
			Final:   "default",
			Rules:   []domain.DNSRule{{Match: "domain-suffix", Domain: "corp.example", Server: "private"}, {Match: "domain-keyword", Domain: "corp", Server: "default"}},
		}},
	}
	result, err := (SingBoxClient{}).RenderClient(p, Target{AdapterID: "sing-box", Version: SingBoxVersion}, FullConfig, map[string]string{"node": "Node"})
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal([]byte(result.Artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	if err := validateSingBoxNativeVersion(config, SingBoxVersion); err != nil {
		t.Fatalf("generated DNS policy rejected by sing-box schema: %v", err)
	}
}

func TestStaticDNSAnswersRenderOnSupportedClients(t *testing.T) {
	p := domain.ClientProfileIR{
		SchemaVersion: "1.0", ID: "profile", Name: "Static DNS", OwnerID: "owner", Revision: "1",
		Endpoints:     []domain.ClientEndpoint{{ID: "node", Name: "Node", OwnerID: "owner", Origin: "imported", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.1", Port: 1080}}},
		DefaultAction: domain.ActionRef{Kind: "direct"},
		Runtime: domain.ClientRuntime{MixedPort: 7890, DNS: &domain.DNSIntent{
			Servers: []domain.DNSResolver{{ID: "default", Type: "udp", Address: "1.1.1.1"}}, Final: "default",
			Rules: []domain.DNSRule{
				{Match: "domain", Domain: "service.example", Addresses: []string{"192.0.2.40", "2001:db8::40"}},
				{Match: "domain-suffix", Domain: "internal.example", Server: "default"},
			},
		}},
	}
	for _, target := range []Target{{AdapterID: "sing-box", Version: SingBoxVersion}, {AdapterID: "xray", Version: ClientXrayVersion}, {AdapterID: "mihomo", Version: MihomoVersion}} {
		t.Run(target.AdapterID, func(t *testing.T) {
			result, err := DefaultClients().Render(p, target, FullConfig)
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err := yaml.Unmarshal([]byte(result.Artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			switch target.AdapterID {
			case "sing-box":
				if err := validateSingBoxNativeVersion(config, SingBoxVersion); err != nil {
					t.Fatalf("static DNS response rejected by pinned sing-box schema: %v", err)
				}
				dns := config["dns"].(map[string]any)
				var found bool
				for _, item := range dns["servers"].([]any) {
					server := item.(map[string]any)
					if server["type"] == "hosts" {
						predefined := server["predefined"].(map[string]any)
						found = reflect.DeepEqual(predefined["service.example"], []any{"192.0.2.40", "2001:db8::40"})
					}
				}
				if !found {
					t.Fatalf("sing-box hosts resolver missing static A/AAAA answers: %#v", dns)
				}
			case "xray":
				dns := config["dns"].(map[string]any)
				hosts := dns["hosts"].(map[string]any)
				if !reflect.DeepEqual(hosts["service.example"], []any{"192.0.2.40", "2001:db8::40"}) {
					t.Fatalf("Xray static DNS answers differ: %#v", hosts)
				}
			case "mihomo":
				hosts := config["hosts"].(map[string]any)
				if !reflect.DeepEqual(hosts["service.example"], []any{"192.0.2.40", "2001:db8::40"}) {
					t.Fatalf("Mihomo static DNS answers differ: %#v", hosts)
				}
			}
		})
	}
}
