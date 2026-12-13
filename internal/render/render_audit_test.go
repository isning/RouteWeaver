package render_test

import (
	"encoding/json"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestMihomoDNSRejectsSkipCertVerifyAndNativeV1RejectsInsecure(t *testing.T) {
	p := clientProfile()
	p.NativeOverride = &domain.NativeClientOverride{
		Namespace:     "routeweaver/native-client",
		Target:        domain.NativeClientTarget{AdapterID: "mihomo", Version: render.MihomoVersion},
		Format:        "yaml",
		SchemaVersion: "1",
		RuleMode:      "prepend",
		Content:       "dns:\n  enable: true\n  nameserver:\n    - https://1.1.1.1/dns-query#skip-cert-verify=true\n",
	}
	if _, err := render.DefaultClients().Render(p, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig); err == nil {
		t.Fatal("expected Mihomo DNS skip-cert-verify=true to be rejected")
	}

	p.NativeOverride.Content = "dns:\n  enable: true\n  nameserver:\n    - https://1.1.1.1/dns-query#skip-cert-verify\n"
	if _, err := render.DefaultClients().Render(p, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig); err == nil {
		t.Fatal("expected bare Mihomo DNS skip-cert-verify to be rejected")
	}

	p.NativeOverride.Content = "dns:\n  enable: true\n  nameserver:\n    - https://1.1.1.1/dns-query#skip-cert-verify=false\n"
	if _, err := render.DefaultClients().Render(p, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig); err != nil {
		t.Fatalf("expected Mihomo DNS skip-cert-verify=false to succeed, got %v", err)
	}

	pSB := clientProfile()
	pSB.NativeOverride = &domain.NativeClientOverride{
		Namespace:     "routeweaver/native-client",
		Target:        domain.NativeClientTarget{AdapterID: "sing-box", Version: render.SingBoxVersion},
		Format:        "json",
		SchemaVersion: "1",
		RuleMode:      "prepend",
		Content:       `{"dns":{"servers":[{"tag":"custom-doh","type":"https","server":"1.1.1.1","tls":{"enabled":true,"insecure":true}}]}}`,
	}
	if _, err := render.DefaultClients().Render(pSB, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig); err == nil {
		t.Fatal("expected sing-box v1 native override with insecure: true to be rejected")
	}
}

func TestOpenConnectRejectsInsecureOptions(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	ir.Programs[0].Egress = nil
	ir.Programs[0].DefaultAction = domain.ActionRef{Kind: "direct"}
	ir.Programs[0].Connectors = []domain.ServerConnector{{
		ID:         "oc-1",
		Connection: domain.Connection{Protocol: "openconnect", Host: "vpn.example", Port: 443},
		OpenConnect: &domain.OpenConnectOptions{
			Server:              "https://vpn.example/remote",
			Username:            "u",
			Password:            "pw",
			AllowInsecureCrypto: true,
		},
	}}
	if _, err := render.DefaultServers().Render(ir); err == nil || !strings.Contains(err.Error(), "allowInsecureCrypto") {
		t.Fatalf("expected allowInsecureCrypto rejection, got %v", err)
	}
	ir.Programs[0].Connectors[0].OpenConnect.AllowInsecureCrypto = false
	ir.Programs[0].Connectors[0].OpenConnect.TLS.Insecure = true
	if _, err := render.DefaultServers().Render(ir); err == nil || !strings.Contains(err.Error(), "insecure TLS") {
		t.Fatalf("expected TLS.Insecure rejection, got %v", err)
	}
}

func TestXrayServerBalancerTagClonedUnderHasListenerReject(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	p := &ir.Programs[0]
	p.Egress = nil
	p.DefaultAction = domain.ActionRef{Kind: "direct"}
	p.Connectors = []domain.ServerConnector{
		{ID: "c1", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.1", Port: 1080}},
		{ID: "c2", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.2", Port: 1080}},
	}
	p.Balancers = []domain.ServerBalancer{{ID: "bal1", Name: "Bal1", Kind: "url-test", ConnectorIDs: []string{"c1", "c2"}, Strategy: "leastPing"}}
	p.Principals = []domain.ServerPrincipal{{
		SubjectID:         "sub_bal_user",
		AccountID:         "acct-bal",
		RouteID:           "route-bal",
		CredentialVersion: "v1",
		PolicyRevision:    "rev1",
		CycleID:           "cycle-1",
		Credential:        domain.PrincipalCredential{Username: "sub_bal_user", Password: "pw_bal"},
		Action:            domain.ActionRef{Kind: "balancer", Ref: "bal1"},
	}}
	p.Rules = []domain.PolicyRule{
		{ID: "r-reject", Match: domain.MatchExpression{Op: "domain", Value: "blocked.example"}, Action: domain.ActionRef{Kind: "reject"}},
		{ID: "r-allow", Match: domain.MatchExpression{Op: "domain", Value: "allowed.example"}, Action: domain.ActionRef{Kind: "direct"}},
	}
	artifacts, err := render.DefaultServers().Render(ir)
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(artifacts[0].Content), &doc); err != nil {
		t.Fatal(err)
	}
	rules := doc["routing"].(map[string]any)["rules"].([]any)
	foundAllowed := false
	for _, raw := range rules {
		r := raw.(map[string]any)
		domains, _ := r["domain"].([]any)
		users, _ := r["user"].([]any)
		if len(users) == 1 && users[0] == "sub_bal_user" && len(domains) == 1 && domains[0] == "full:allowed.example" {
			foundAllowed = true
			if _, hasOutbound := r["outboundTag"]; hasOutbound {
				t.Fatalf("expected outboundTag to be deleted on balancer principal rule: %#v", r)
			}
			if r["balancerTag"] != "rw-balance-bal1" {
				t.Fatalf("expected balancerTag 'rw-balance-bal1', got %#v", r["balancerTag"])
			}
		}
	}
	if !foundAllowed {
		t.Fatalf("expected cloned allowed.example rule for sub_bal_user in %#v", rules)
	}
}

func TestXrayNativeFinalMaskWalksChildren(t *testing.T) {
	instance := domain.CoreInstance{
		ID:        "core-fm",
		HostID:    "host-1",
		AdapterID: render.ServerAdapterManagedXray,
		Version:   render.ManagedXrayVersion,
		NativeOverride: &domain.NativeServerOverride{
			SchemaVersion: "1",
			RuleMode:      "prepend",
			Content: `{
				"outbounds": [{
					"tag": "custom-out",
					"protocol": "socks",
					"settings": {"servers": [{"address": "198.51.100.11", "port": 1080}]},
					"streamSettings": {
						"finalmask": {
							"tcp": [{"type": "fragment", "settings": {"allowInsecure": true}}]
						}
					}
				}]
			}`,
		},
	}
	if err := render.ValidateCoreSettings(instance); err == nil || !strings.Contains(err.Error(), "SERVER_NATIVE_PROTECTED_FIELD") {
		t.Fatalf("expected SERVER_NATIVE_PROTECTED_FIELD inside finalmask child, got %v", err)
	}
}

func TestSingBoxDeduplicatesOpenVPNDNSTag(t *testing.T) {
	boolTrue := true
	p := clientProfile()
	p.Endpoints = append(p.Endpoints, domain.ClientEndpoint{
		ID:         "ov1",
		Name:       "OVPN1",
		OwnerID:    p.OwnerID,
		Origin:     "imported",
		Connection: domain.Connection{Protocol: "openvpn", Host: "198.51.100.50", Port: 1194, Username: "u", Password: "p"},
		OpenVPN:    &domain.OpenVPNClientOptions{Network: "udp", TLS: &domain.OpenVPNClientTLS{PeerFingerprint: []string{"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}}},
		OpenVPNDNS: &domain.OpenVPNDNSOptions{Enabled: true, AcceptDefaultResolvers: &boolTrue, UseAsDefault: true},
	})
	p.Runtime.DNS = &domain.DNSIntent{
		Final: "rw-openvpn-dns-ov1",
		Servers: []domain.DNSResolver{{
			ID:      "rw-openvpn-dns-ov1",
			Type:    "udp",
			Address: "1.1.1.1",
		}},
	}
	res, err := render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(res.Artifacts[0].Content), &doc); err != nil {
		t.Fatal(err)
	}
	dnsObj := doc["dns"].(map[string]any)
	servers := dnsObj["servers"].([]any)
	seen := map[string]bool{}
	for _, s := range servers {
		tag := s.(map[string]any)["tag"].(string)
		if seen[tag] {
			t.Fatalf("duplicate DNS server tag %q in %#v", tag, servers)
		}
		seen[tag] = true
	}
	if !seen["rw-openvpn-dns-ov1-2"] || dnsObj["final"] != "rw-openvpn-dns-ov1-2" {
		t.Fatalf("expected deduplicated OpenVPN DNS tag 'rw-openvpn-dns-ov1-2' as final, got final=%v tags=%v", dnsObj["final"], seen)
	}
}

func TestMihomoSemanticInspectionAllowsHosts(t *testing.T) {
	p := clientProfile()
	p.Runtime.DNS = &domain.DNSIntent{
		Final:   "d1",
		Servers: []domain.DNSResolver{{ID: "d1", Type: "udp", Address: "1.1.1.1"}},
		Rules:   []domain.DNSRule{{Match: "domain", Domain: "intranet.example", Addresses: []string{"192.0.2.10"}}},
	}
	target := render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}
	res, err := render.DefaultClients().Render(p, target, render.FullConfig)
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	if _, err := render.InspectFullConfigSecrets(target, res.Artifacts, res.NameAllocations); err != nil {
		t.Fatalf("expected InspectFullConfigSecrets to accept Mihomo config with hosts, got %v", err)
	}
}
