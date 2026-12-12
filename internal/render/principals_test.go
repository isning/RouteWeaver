package render_test

import (
	"encoding/json"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"strings"
	"testing"
)

func principalProgram(adapter, version string) domain.ServerProgram {
	return domain.ServerProgram{Instance: domain.CoreInstance{ID: "ingress", HostID: "host", AdapterID: adapter, Version: version}, Listener: domain.ManagedEndpoint{ID: "entry", InstanceID: "ingress", Name: "Entry", Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 12345}}, Principals: []domain.ServerPrincipal{
		{SubjectID: "sub_alice_opaque", AccountID: "alice", RouteID: "direct", CredentialVersion: "v1", Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"}, Action: domain.ActionRef{Kind: "direct"}, PolicyRevision: "policy1", CycleID: "cycle1"},
		{SubjectID: "sub_bob_opaque", AccountID: "bob", RouteID: "blocked", CredentialVersion: "v1", Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000002"}, Action: domain.ActionRef{Kind: "reject"}, PolicyRevision: "policy1", CycleID: "cycle1"},
	}}
}
func TestMultipleAuthenticatedPrincipalsHaveOpaqueNativeIdentity(t *testing.T) {
	for _, target := range []struct{ adapter, version string }{{render.ServerAdapterManagedXray, render.ManagedXrayVersion}, {render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion}} {
		t.Run(target.adapter, func(t *testing.T) {
			p := principalProgram(target.adapter, target.version)
			artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "deployment", TopologyRevision: "r1", Programs: []domain.ServerProgram{p}})
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err = json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			inbound := config["inbounds"].([]any)[0].(map[string]any)
			var users []any
			field := "email"
			if target.adapter == render.ServerAdapterManagedXray {
				users = inbound["settings"].(map[string]any)["clients"].([]any)
			} else {
				users = inbound["users"].([]any)
				field = "name"
			}
			if len(users) != 2 || users[0].(map[string]any)[field] != "sub_alice_opaque" || users[1].(map[string]any)[field] != "sub_bob_opaque" {
				t.Fatalf("authenticated identity missing: %v", users)
			}
			if strings.Contains(artifacts[0].Content, `"accountId"`) {
				t.Fatal("account mapping escaped native sidecar")
			}
		})
	}
}

func TestServerPolicyCanMatchAnAuthenticatedPrincipal(t *testing.T) {
	for _, target := range []struct{ adapter, version, field string }{
		{render.ServerAdapterManagedXray, render.ManagedXrayVersion, "user"},
		{render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion, "auth_user"},
	} {
		t.Run(target.adapter, func(t *testing.T) {
			p := principalProgram(target.adapter, target.version)
			p.Rules = []domain.PolicyRule{{ID: "alice-only", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
				{Op: "server-principal", Value: "sub_alice_opaque"},
				{Op: "domain-suffix", Value: "blocked.example"},
			}}, Action: domain.ActionRef{Kind: "reject"}}}
			artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "deployment", TopologyRevision: "r1", Programs: []domain.ServerProgram{p}})
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err = json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(artifacts[0].Content, `"`+target.field+`"`) || !strings.Contains(artifacts[0].Content, `"sub_alice_opaque"`) || !strings.Contains(artifacts[0].Content, "blocked.example") {
				t.Fatalf("authenticated account condition missing from %s policy: %s", target.adapter, artifacts[0].Content)
			}
		})
	}
}

func TestPrincipalAuthenticationModelsFailClosed(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*domain.ServerProgram)
	}{
		{"mixed listener credential", func(p *domain.ServerProgram) { p.Listener.Connection.UUID = "00000000-0000-4000-8000-000000000099" }},
		{"duplicate native UUID", func(p *domain.ServerProgram) { p.Principals[1].Credential = p.Principals[0].Credential }},
		{"duplicate subject", func(p *domain.ServerProgram) { p.Principals[1].SubjectID = p.Principals[0].SubjectID }},
		{"missing action", func(p *domain.ServerProgram) { p.Principals[1].Action = domain.ActionRef{} }},
		{"unknown connector", func(p *domain.ServerProgram) {
			p.Principals[1].Action = domain.ActionRef{Kind: "forward", Ref: "missing"}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := principalProgram(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
			tc.mutate(&p)
			if _, err := render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "test", TopologyRevision: "r1", Programs: []domain.ServerProgram{p}}); err == nil {
				t.Fatal("ambiguous or unauthenticated principal accepted")
			}
		})
	}
}
func TestManagedPrincipalArtifactRendersCleanSidecar(t *testing.T) {
	p := principalProgram(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "test", TopologyRevision: "r1", Programs: []domain.ServerProgram{p}})
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts) != 2 || artifacts[1].Path != "ingress/entry-policy.json" {
		t.Fatalf("missing managed binding sidecar: %v", artifacts)
	}
	var descriptor map[string]any
	if err = json.Unmarshal([]byte(artifacts[1].Content), &descriptor); err != nil {
		t.Fatal(err)
	}
	if descriptor["adapterId"] != render.ServerAdapterManagedXray || descriptor["runtimeVersion"] != render.ManagedXrayVersion {
		t.Fatalf("wrong managed descriptor: %v", descriptor)
	}
	if strings.Contains(artifacts[1].Content, p.Principals[0].Credential.UUID) {
		t.Fatal("credential included in admission sidecar")
	}
	if !(render.ManagedXrayServer{}).ServerCapability().ManagedAccess || !(render.ManagedSingBoxServer{}).ServerCapability().ManagedAccess {
		t.Fatal("managed runtime did not advertise managed enforcement")
	}
	p.Principals[0].Credential.Flow = "xtls-rprx-vision"
	p.Listener.Connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "localhost"}
	p.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem"}
	if artifacts, err = render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "test", TopologyRevision: "r1", Programs: []domain.ServerProgram{p}}); err != nil || !strings.Contains(artifacts[0].Content, `"xtls-rprx-vision"`) {
		t.Fatalf("managed VLESS Vision flow failed: %v", err)
	}
	p.Principals[0].Credential.Flow = "xtls-rprx-direct"
	if _, err = render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "test", TopologyRevision: "r1", Programs: []domain.ServerProgram{p}}); err == nil {
		t.Fatal("unsupported non-Vision managed flow accepted")
	}
}

func TestManagedTrojanUsesAccountBoundPasswordPrincipals(t *testing.T) {
	p := principalProgram(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	p.Listener.Connection.Protocol = "trojan"
	p.Listener.Connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "localhost"}
	p.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem"}
	p.Principals[0].Credential = domain.PrincipalCredential{Password: "alice-secret"}
	p.Principals[1].Credential = domain.PrincipalCredential{Password: "bob-secret"}
	artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "test", TopologyRevision: "r1", Programs: []domain.ServerProgram{p}})
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	inbound := config["inbounds"].([]any)[0].(map[string]any)
	if inbound["protocol"] != "trojan" {
		t.Fatalf("managed Trojan listener rendered as %v", inbound["protocol"])
	}
	clients := inbound["settings"].(map[string]any)["clients"].([]any)
	if len(clients) != 2 || clients[0].(map[string]any)["email"] != "sub_alice_opaque" || clients[0].(map[string]any)["password"] != "alice-secret" || clients[1].(map[string]any)["email"] != "sub_bob_opaque" || clients[1].(map[string]any)["password"] != "bob-secret" {
		t.Fatalf("managed Trojan credentials are not independently mapped: %#v", clients)
	}
	if strings.Contains(artifacts[1].Content, "alice-secret") || strings.Contains(artifacts[1].Content, "bob-secret") {
		t.Fatal("Trojan passwords leaked into the admission sidecar")
	}
	if !strings.Contains(strings.Join((render.ManagedXrayServer{}).ServerCapability().MultiPrincipalProtocols, ","), "trojan") {
		t.Fatal("managed Trojan is missing multi-principal capability")
	}
}

func TestManagedVMessUsesAccountBoundUUIDPrincipals(t *testing.T) {
	p := principalProgram(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	p.Listener.Connection.Protocol = "vmess"
	artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "test", TopologyRevision: "r1", Programs: []domain.ServerProgram{p}})
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	users := config["inbounds"].([]any)[0].(map[string]any)["settings"].(map[string]any)["clients"].([]any)
	if len(users) != 2 || users[0].(map[string]any)["id"] != p.Principals[0].Credential.UUID || users[1].(map[string]any)["id"] != p.Principals[1].Credential.UUID {
		t.Fatalf("VMess UUID principals not rendered independently: %#v", users)
	}
	if strings.Contains(artifacts[1].Content, p.Principals[0].Credential.UUID) {
		t.Fatal("VMess UUID leaked into admission policy")
	}
}

func TestManagedDestinationExceptionsAreExplicitAndNotSilentlyDropped(t *testing.T) {
	p := principalProgram(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	p.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
	ir := domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "test", TopologyRevision: "r1", Programs: []domain.ServerProgram{p}}
	artifacts, err := render.DefaultServers().Render(ir)
	if err != nil {
		t.Fatal(err)
	}
	var descriptor map[string]any
	if err = json.Unmarshal([]byte(artifacts[1].Content), &descriptor); err != nil {
		t.Fatal(err)
	}
	allowed := descriptor["destinationPolicy"].(map[string]any)["allowCidrs"].([]any)
	if len(allowed) != 1 || allowed[0] != "127.0.0.1/32" {
		t.Fatal("explicit private target exception was not preserved")
	}
	for _, cidr := range []string{"0.0.0.0/0", "127.0.0.1/8", "not-a-prefix"} {
		ir.Programs[0].DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{cidr}}
		if _, err = render.DefaultServers().Render(ir); err == nil {
			t.Fatalf("unsafe/noncanonical exception accepted: %s", cidr)
		}
	}
	ir.Programs[0] = p
	ir.Programs[0].Instance.AdapterID = "unregistered"
	ir.Programs[0].Instance.Version = "1.0.0"
	if _, err = render.DefaultServers().Render(ir); err == nil {
		t.Fatal("unregistered runtime was accepted")
	}
}

func TestManagedOutboundMeasurementCannotBeBypassedByUnverifiedModes(t *testing.T) {
	for _, field := range []string{"packet", "disallowed-finalmask"} {
		for _, placement := range []string{"egress", "connector"} {
			t.Run(placement+"/"+field, func(t *testing.T) {
				p := principalProgram(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
				c := domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 12346, UUID: "00000000-0000-4000-8000-000000000099"}
				switch field {
				case "packet":
					c.PacketEncoding = "xudp"
				case "disallowed-finalmask":
					c.Transport = &domain.TransportOptions{Type: "tcp", FinalMask: &domain.FinalMaskOptions{UDP: []domain.FinalMaskMask{{Type: "xdns"}}}}
				}
				if placement == "egress" {
					p.Egress = []domain.Connection{c}
				} else {
					p.Connectors = []domain.ServerConnector{{ID: "out", Connection: c}}
				}
				if _, err := (render.ManagedXrayServer{}).RenderServer(p); err == nil {
					t.Fatal("untested outbound bypass mode accepted by managed adapter")
				}
			})
		}
	}
}

func TestEmptyManagedSingBoxPrincipalListenerCannotFallBackToSharedAccess(t *testing.T) {
	for _, protocol := range []string{"socks", "shadowsocks"} {
		t.Run(protocol, func(t *testing.T) {
			p := principalProgram(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
			p.Listener.Connection.Protocol = protocol
			p.Listener.Authentication = "principals"
			p.Principals = nil
			if protocol == "shadowsocks" {
				p.Listener.Connection.Method = "2022-blake3-aes-128-gcm"
				p.Listener.Connection.Password = "AAAAAAAAAAAAAAAAAAAAAA=="
			}
			_, err := render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "empty", TopologyRevision: "r1", Programs: []domain.ServerProgram{p}})
			if err == nil || !strings.Contains(err.Error(), "MANAGED_PRINCIPALS_REQUIRED") {
				t.Fatalf("empty principal inventory did not fail closed: %v", err)
			}
		})
	}
}

func TestEmptyManagedXrayPrincipalListenerDoesNotEnableSharedAccess(t *testing.T) {
	for _, protocol := range []string{"socks", "shadowsocks"} {
		t.Run(protocol, func(t *testing.T) {
			p := principalProgram(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
			p.Listener.Authentication = "principals"
			p.Listener.Connection = domain.Connection{Host: "127.0.0.1", Port: 1080, Protocol: protocol}
			if protocol == "shadowsocks" {
				p.Listener.Connection.Method = "2022-blake3-aes-128-gcm"
				p.Listener.Connection.Password = "AAAAAAAAAAAAAAAAAAAAAA=="
			}
			p.Principals = nil
			_, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
				SchemaVersion: "1.0", ID: "empty", TopologyRevision: "r1", Programs: []domain.ServerProgram{p},
			})
			if err == nil || !strings.Contains(err.Error(), "MANAGED_PRINCIPALS_REQUIRED") {
				t.Fatalf("empty principal inventory did not fail closed: %v", err)
			}
		})
	}
}

func TestManagedXrayListenerRejectRulesPreservePrincipalOutbound(t *testing.T) {
	p := principalProgram(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	p.Connectors = []domain.ServerConnector{{ID: "assigned", Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 1080}}}
	p.DefaultAction = domain.ActionRef{Kind: "reject"}
	p.Principals[0].Action = domain.ActionRef{Kind: "forward", Ref: "assigned"}
	p.Rules = []domain.PolicyRule{
		{ID: "exception", Match: domain.MatchExpression{Op: "domain", Value: "allowed.example"}, Action: domain.ActionRef{Kind: "direct"}},
		{ID: "reject", Match: domain.MatchExpression{Op: "domain-suffix", Value: "example"}, Action: domain.ActionRef{Kind: "reject"}},
	}
	artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "deployment", TopologyRevision: "r1", Programs: []domain.ServerProgram{p}})
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Routing struct {
			Rules []struct {
				User        []string
				Domain      []string
				OutboundTag string
			}
		}
	}
	if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	rules := config.Routing.Rules
	if len(rules) != 7 ||
		len(rules[0].User) != 1 || rules[0].User[0] != p.Principals[0].SubjectID || rules[0].OutboundTag != "assigned" ||
		len(rules[0].Domain) != 1 || rules[0].Domain[0] != "full:allowed.example" ||
		len(rules[1].Domain) != 1 || rules[1].Domain[0] != "domain:example" || rules[1].OutboundTag != "rw-reject" ||
		len(rules[2].Domain) != 0 || rules[2].OutboundTag != "assigned" ||
		len(rules[3].User) != 1 || rules[3].User[0] != p.Principals[1].SubjectID || rules[3].OutboundTag != "rw-reject" {
		t.Fatalf("listener order or principal outbound was altered: %+v", rules)
	}
}
