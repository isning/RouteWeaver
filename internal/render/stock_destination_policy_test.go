package render_test

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"strings"
	"testing"
)

func stockDestinationProgram(protocol string) domain.ServerDeploymentIR {
	ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	p := &ir.Programs[0]
	p.Listener.Connection = domain.Connection{Host: "127.0.0.1", Port: 18080, Protocol: protocol}
	switch protocol {
	case "vless", "vmess":
		p.Listener.Connection.UUID = "00000000-0000-4000-8000-000000000001"
		setTestListenerPrincipal(p, domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"})
	case "trojan":
		p.Listener.Connection.TLS = &domain.TLSOptions{Enabled: true}
		p.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem"}
		setTestListenerPrincipal(p, domain.PrincipalCredential{Password: "synthetic-only"})
	case "shadowsocks":
		p.Listener.Authentication = "principals"
		p.Listener.Connection.Method = "2022-blake3-aes-128-gcm"
		p.Listener.Connection.Password = base64.StdEncoding.EncodeToString(make([]byte, 16))
		userKey := make([]byte, 16)
		userKey[0] = 1
		p.Principals = []domain.ServerPrincipal{{SubjectID: "fixture-subject", AccountID: "fixture-account", RouteID: "fixture-route", CredentialVersion: "fixture-v1", PolicyRevision: "fixture-policy", CycleID: "fixture-cycle", Credential: domain.PrincipalCredential{Password: base64.StdEncoding.EncodeToString(userKey)}, Action: domain.ActionRef{Kind: "direct"}}}
	case "socks":
		setTestListenerPrincipal(p, domain.PrincipalCredential{Username: "fixture", Password: "synthetic-only"})
	}
	return ir
}

func stockDirectSettings(t *testing.T, artifacts []domain.Artifact) map[string]any {
	t.Helper()
	var config struct{ Outbounds []map[string]any }
	if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	var direct map[string]any
	for _, outbound := range config.Outbounds {
		if outbound["tag"] == "rw-direct" {
			direct = outbound["settings"].(map[string]any)
		} else if settings, ok := outbound["settings"].(map[string]any); ok && settings["finalRules"] != nil {
			t.Fatal("destination exceptions leaked to connector or reject outbound")
		}
	}
	if direct == nil {
		t.Fatal("missing direct outbound")
	}
	return direct
}

func TestManagedDestinationPolicyMapsOnlyExplicitExceptions(t *testing.T) {
	for _, target := range []struct{ adapter, version string }{
		{render.ServerAdapterManagedXray, render.ManagedXrayVersion},
		{render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion},
	} {
		for _, protocol := range []string{"vless", "vmess", "trojan", "shadowsocks"} {
			t.Run(target.adapter+"/"+protocol, func(t *testing.T) {
				ir := stockDestinationProgram(protocol)
				ir.Programs[0].Instance.AdapterID = target.adapter
				ir.Programs[0].Instance.Version = target.version
				ir.Programs[0].DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32", "fd12:3456::/48"}}
				artifacts, err := renderNativeServer(ir)
				if err != nil {
					t.Fatal(err)
				}
				if target.adapter == render.ServerAdapterManagedXray {
					if got := stockDirectSettings(t, artifacts); len(got) != 0 {
						t.Fatalf("unexpected finalRules in managed Xray config: %#v", got)
					}
				}
				var descriptor struct {
					DestinationPolicy struct {
						AllowCIDRs []string `json:"allowCidrs"`
					} `json:"destinationPolicy"`
				}
				if err := json.Unmarshal([]byte(artifacts[1].Content), &descriptor); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(descriptor.DestinationPolicy.AllowCIDRs, []string{"127.0.0.1/32", "fd12:3456::/48"}) {
					t.Fatalf("exceptions altered in entry-policy sidecar: %#v", descriptor.DestinationPolicy.AllowCIDRs)
				}
			})
		}
	}
}

func TestXrayFreedomOptionsRenderOnlyOnDirectOutbound(t *testing.T) {
	ir := stockDestinationProgram("vless")
	ir.Programs[0].XrayFreedom = &domain.XrayFreedomOptions{ProxyProtocol: 2}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	direct := stockDirectSettings(t, artifacts)
	if direct["proxyProtocol"] != float64(2) {
		t.Fatalf("unexpected Xray freedom options: %#v", direct)
	}
	for _, target := range []render.Target{{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, {AdapterID: render.ServerAdapterManagedXray, Version: "26.10.28"}} {
		candidate := serverIR(target.AdapterID, target.Version)
		candidate.Programs[0].XrayFreedom = &domain.XrayFreedomOptions{ProxyProtocol: 1}
		if _, err := renderNativeServer(candidate); err == nil {
			t.Fatalf("unsupported Xray Freedom options accepted for %s %s", target.AdapterID, target.Version)
		}
	}
}

func TestXrayFreedomDomainStrategyRendersAsOutboundSocketOption(t *testing.T) {
	ir := stockDestinationProgram("vless")
	ir.Programs[0].Instance.DNSUpstream.Address = "192.0.2.53"
	ir.Programs[0].XrayFreedom = &domain.XrayFreedomOptions{DomainStrategy: "UseIPv4"}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	for _, outbound := range config.Outbounds {
		if outbound["tag"] != "rw-direct" {
			continue
		}
		settings, _ := outbound["settings"].(map[string]any)
		if settings["domainStrategy"] != nil {
			t.Fatalf("legacy DNS-derived strategy overrides explicit socket strategy: %#v", settings)
		}
		stream, ok := outbound["streamSettings"].(map[string]any)
		if !ok {
			t.Fatal("direct outbound has no stream settings")
		}
		sockopt, ok := stream["sockopt"].(map[string]any)
		if !ok || sockopt["domainStrategy"] != "UseIPv4" {
			t.Fatalf("domain strategy not rendered as sockopt: %#v", outbound)
		}
		return
	}
	t.Fatal("missing direct outbound")
}

func TestXrayFreedomOptionsRemainListenerScopedOnOneCore(t *testing.T) {
	first := stockDestinationProgram("vless").Programs[0]
	first.Listener.ID = "entry-one"
	first.Listener.Connection.Port = 18443
	first.Egress = nil
	first.DefaultAction = domain.ActionRef{Kind: "direct"}
	first.XrayFreedom = &domain.XrayFreedomOptions{ProxyProtocol: 1}
	second := first
	second.Listener.ID = "entry-two"
	second.Listener.Name = "Second"
	second.Listener.Connection.Port = 18444
	second.XrayFreedom = &domain.XrayFreedomOptions{ProxyProtocol: 2}
	second.Principals = nil
	setTestListenerPrincipal(&second, domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000002"})
	artifacts, err := renderNativeServer(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "deployment", TopologyRevision: "revision", Programs: []domain.ServerProgram{first, second}})
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{"rw-1-": 1, "rw-2-": 2}
	for _, outbound := range config.Outbounds {
		if outbound["protocol"] != "freedom" {
			continue
		}
		tag, _ := outbound["tag"].(string)
		for prefix, proto := range want {
			if strings.HasPrefix(tag, prefix) {
				settings, _ := outbound["settings"].(map[string]any)
				if settings["proxyProtocol"] != proto {
					t.Fatalf("%s proxyProtocol = %#v, want %v", tag, settings["proxyProtocol"], proto)
				}
				delete(want, prefix)
			}
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing listener-scoped direct outbounds: %v", want)
	}
}

func TestManagedDestinationPolicyOmissionPreservesEmptyAllowCIDRs(t *testing.T) {
	for _, protocol := range []string{"vless", "vmess", "trojan", "shadowsocks"} {
		for _, policy := range []*domain.DestinationPolicy{nil, {}} {
			ir := stockDestinationProgram(protocol)
			ir.Programs[0].DestinationPolicy = policy
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			if got := stockDirectSettings(t, artifacts); len(got) != 0 {
				t.Fatalf("missing exceptions altered upstream defaults: %#v", got)
			}
		}
	}
	p := principalProgram(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	p.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
	artifacts, err := renderNativeServer(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "managed", TopologyRevision: "r1", Programs: []domain.ServerProgram{p}})
	if err != nil {
		t.Fatal(err)
	}
	if len(stockDirectSettings(t, artifacts)) != 0 || !strings.Contains(artifacts[1].Content, "127.0.0.1/32") {
		t.Fatal("stock finalRules leaked into managed embedded core or replaced its policy")
	}
}

func TestManagedDestinationPolicyRejectsUnsupportedTargetsAndUnsafeCIDRs(t *testing.T) {
	for _, target := range []struct{ adapter, version, protocol string }{
		{render.ServerAdapterManagedXray, "26.10.28", "vless"},
		{render.ServerAdapterManagedSingBox, "1.14.3", "vless"},
	} {
		ir := stockDestinationProgram(target.protocol)
		ir.Programs[0].Instance.AdapterID = target.adapter
		ir.Programs[0].Instance.Version = target.version
		ir.Programs[0].DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
		if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "SERVER_VERSION_UNVERIFIED") {
			t.Fatalf("unsupported target accepted destination policy: %+v %v", target, err)
		}
	}
	for _, cidrs := range [][]string{{"0.0.0.0/0"}, {"::/0"}, {"127.0.0.1/8"}, {"invalid"}, {"127.0.0.1/32", "127.0.0.1/32"}} {
		ir := stockDestinationProgram("vless")
		ir.Programs[0].DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: cidrs}
		if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "unique canonical non-default CIDRs") {
			t.Fatalf("invalid destination exceptions accepted: %v %v", cidrs, err)
		}
	}
}
