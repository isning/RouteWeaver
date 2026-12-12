package render_test

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"slices"
	"strings"
	"testing"
)

func TestNativeXrayServerLoadsOfficialGeoData(t *testing.T) {
	archivePath := os.Getenv("ROUTEWEAVER_XRAY_ARCHIVE")
	if archivePath == "" {
		t.Skip("set ROUTEWEAVER_XRAY_ARCHIVE to a fixed Xray release archive")
	}
	target := nativeManagedServerTargets()[0]
	dir := t.TempDir()
	extractXrayOfficialGeoData(t, archivePath, dir)
	ir := serverIR(target.AdapterID, target.Version)
	program := &ir.Programs[0]
	program.DefaultAction = domain.ActionRef{Kind: "direct"}
	program.Rules = []domain.PolicyRule{
		{ID: "geosite-google", Match: domain.MatchExpression{Op: "geosite", Value: "google"}, Action: domain.ActionRef{Kind: "direct"}},
		{ID: "geoip-private", Match: domain.MatchExpression{Op: "geoip", Value: "private"}, Action: domain.ActionRef{Kind: "direct"}},
	}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	target.checkArtifactsInDir(t, dir, artifacts, "XRAY_LOCATION_ASSET="+dir)
}

func extractXrayOfficialGeoData(t *testing.T, archivePath, dir string) {
	t.Helper()
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	for _, name := range []string{"geoip.dat", "geosite.dat"} {
		var source *zip.File
		for _, file := range archive.File {
			if file.Name == name {
				source = file
				break
			}
		}
		if source == nil {
			t.Fatalf("fixed Xray archive does not contain %s", name)
		}
		input, err := source.Open()
		if err != nil {
			t.Fatal(err)
		}
		output, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			input.Close()
			t.Fatal(err)
		}
		_, copyErr := io.Copy(output, io.LimitReader(input, 64<<20))
		inputErr, outputErr := input.Close(), output.Close()
		if copyErr != nil || inputErr != nil || outputErr != nil {
			t.Fatalf("extract %s: copy=%v input=%v output=%v", name, copyErr, inputErr, outputErr)
		}
	}
}

func TestNativeXrayFinalMaskConfiguration(t *testing.T) {
	target := nativeManagedServerTargets()[0]
	ir := serverIR(target.AdapterID, target.Version)
	p := &ir.Programs[0]
	p.DefaultAction = domain.ActionRef{Kind: "direct"}
	p.Listener.Connection = domain.Connection{Host: "127.0.0.1", Port: 18443, Protocol: "vless", UUID: "00000000-0000-4000-8000-000000000001", Transport: &domain.TransportOptions{Type: "tcp", FinalMask: &domain.FinalMaskOptions{TCP: []domain.FinalMaskMask{{Type: "fragment", Settings: map[string]any{"packets": "tlshello", "lengths": []any{"10-20"}, "delays": []any{"0"}}}}}}}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	target.checkArtifacts(t, artifacts)
}

func TestNativeXrayFreedomOptionsConfiguration(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID != render.ServerAdapterManagedXray {
			continue
		}
		t.Run(target.Version, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			ir.Programs[0].Egress = nil
			ir.Programs[0].DefaultAction = domain.ActionRef{Kind: "direct"}
			ir.Programs[0].XrayFreedom = &domain.XrayFreedomOptions{ProxyProtocol: 2, DomainStrategy: "UseIPv4"}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			target.checkArtifacts(t, artifacts)
		})
	}
}

func TestNativeSingBoxServerInterfaceAddressPolicyConfiguration(t *testing.T) {
	target := nativeManagedServerTargets()[1]
	ir := serverIR(target.AdapterID, target.Version)
	ir.Programs[0].Rules = []domain.PolicyRule{{ID: "interface", Match: domain.MatchExpression{Op: "interface-address", Value: "eth0=192.0.2.0/24"}, Action: domain.ActionRef{Kind: "reject"}}}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	target.checkArtifacts(t, artifacts)
}

func TestNativeServerHealthBalancerConfiguration(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		t.Run(target.AdapterID+"/"+target.Version, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			program := &ir.Programs[0]
			program.Egress = nil
			program.Connectors = []domain.ServerConnector{
				{ID: "west", Connection: domain.Connection{Host: "198.51.100.10", Port: 443, Protocol: "socks"}},
				{ID: "east", Connection: domain.Connection{Host: "198.51.100.20", Port: 443, Protocol: "socks"}},
			}
			program.Balancers = []domain.ServerBalancer{{
				ID: "auto", Name: "Automatic", Kind: "url-test",
				ConnectorIDs: []string{"west", "east"},
				ProbeURL:     "https://probe.example/health", IntervalSeconds: 60, ToleranceMS: 0,
			}}
			program.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "auto"}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			target.checkArtifacts(t, artifacts)
		})
	}
}

func TestNativeServerDomainKeywordConfiguration(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		t.Run(target.AdapterID+"/"+target.Version, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			ir.Programs[0].Rules = []domain.PolicyRule{{
				ID: "keyword", Match: domain.MatchExpression{Op: "domain-keyword", Value: "video"}, Action: domain.ActionRef{Kind: "reject"},
			}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			target.checkArtifacts(t, artifacts)
		})
	}
}

func TestNativeServerDomainRegexConfiguration(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		t.Run(target.AdapterID+"/"+target.Version, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			ir.Programs[0].Rules = []domain.PolicyRule{{
				ID: "regex", Match: domain.MatchExpression{Op: "domain-regex", Value: `^([a-z0-9-]+\.)?example\.com$`}, Action: domain.ActionRef{Kind: "reject"},
			}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			target.checkArtifacts(t, artifacts)
		})
	}
}

func TestServerDomainKeywordRendersNativeMatcher(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		t.Run(target.AdapterID, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			ir.Programs[0].Rules = []domain.PolicyRule{{
				ID: "keyword", Match: domain.MatchExpression{Op: "domain-keyword", Value: "video"}, Action: domain.ActionRef{Kind: "reject"},
			}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			want := `"domain_keyword": [`
			value := `"video"`
			if target.AdapterID == render.ServerAdapterManagedXray {
				want = `"keyword:video"`
				value = want
			}
			if !strings.Contains(artifacts[0].Content, want) || !strings.Contains(artifacts[0].Content, value) {
				t.Fatalf("server renderer omitted native domain-keyword matcher %s: %s", want, artifacts[0].Content)
			}
		})
	}
}

func TestXrayEncryptedDNSUpstreamsRenderAsLocalResolvers(t *testing.T) {
	target := nativeManagedServerTargets()[0]
	for _, tc := range []struct {
		transport, path, want string
	}{
		{transport: "https", path: "/custom-dns", want: "https+local://127.0.0.2:443/custom-dns"},
		{transport: "quic", want: "quic+local://127.0.0.2:853"},
	} {
		t.Run(target.Version+"/"+tc.transport, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			ir.Programs[0].Instance.DNSUpstream = domain.CoreDNSUpstream{Address: "127.0.0.2", Transport: tc.transport, Path: tc.path}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(artifacts[0].Content, tc.want) {
				t.Fatalf("Xray DNS resolver omitted %s: %s", tc.want, artifacts[0].Content)
			}
			t.Run("native", func(t *testing.T) {
				target.checkArtifacts(t, artifacts)
			})
		})
	}
}

func TestXrayDNSRejectsUnsupportedEncryptedResolverOptions(t *testing.T) {
	target := nativeManagedServerTargets()[0]
	for _, tc := range []struct {
		name     string
		upstream domain.CoreDNSUpstream
		want     string
	}{
		{name: "custom SNI", upstream: domain.CoreDNSUpstream{Address: "192.0.2.53", Transport: "https", ServerName: "dns.example"}, want: "does not support a separate server name"},
		{name: "HTTP3", upstream: domain.CoreDNSUpstream{Address: "192.0.2.53", Transport: "http3"}, want: "supports UDP, TCP, HTTPS or QUIC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			ir.Programs[0].Instance.DNSUpstream = tc.upstream
			if _, err := render.DefaultServers().Render(ir); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("unsupported Xray DNS option should be rejected with %q, got %v", tc.want, err)
			}
		})
	}
}

func serverIR(adapter, version string) domain.ServerDeploymentIR {
	return domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "deployment", TopologyRevision: "1", Programs: []domain.ServerProgram{{Instance: domain.CoreInstance{ID: "instance", HostID: "host", AdapterID: adapter, Version: version}, Listener: domain.ManagedEndpoint{ID: "entry", InstanceID: "instance", Name: "Entry", Authentication: "principals", Connection: domain.Connection{Host: "127.0.0.1", Port: 18080, Protocol: "socks"}}, Egress: []domain.Connection{{Host: "192.0.2.10", Port: 1080, Protocol: "socks"}, {Host: "192.0.2.20", Port: 1080, Protocol: "socks"}, {Host: "192.0.2.30", Port: 8388, Protocol: "shadowsocks", Method: "aes-128-gcm", Password: "synthetic-only"}}}}}
}

func setTestListenerPrincipal(program *domain.ServerProgram, credential domain.PrincipalCredential) {
	program.Listener.Authentication = "principals"
	program.Listener.Connection.UUID = ""
	program.Listener.Connection.Username = ""
	if program.Listener.Connection.Protocol != "shadowsocks" || domain.ShadowsocksUserKeySize(program.Listener.Connection.Method) == 0 {
		program.Listener.Connection.Password = ""
	}
	program.Listener.Connection.Flow = ""
	subject := program.Listener.ID + "-fixture-subject"
	if domain.PrincipalUsesUsername(program.Listener.Connection.Protocol) {
		if credential.Username == "" {
			credential.Username = subject
		} else {
			subject = credential.Username
		}
	}
	program.Principals = []domain.ServerPrincipal{{
		SubjectID: subject, AccountID: program.Listener.ID + "-fixture-account", RouteID: program.Listener.ID + "-fixture-route", CredentialVersion: "fixture-v1",
		PolicyRevision: "rev-1", CycleID: "cycle-1",
		Credential: credential, Action: domain.ActionRef{Kind: "direct"},
	}}
}

func renderNativeServer(ir domain.ServerDeploymentIR) ([]domain.Artifact, error) {
	for i := range ir.Programs {
		program := &ir.Programs[i]
		connection := &program.Listener.Connection
		defaultAction := program.DefaultAction
		if defaultAction.Kind == "" && len(program.Egress) > 0 {
			defaultAction = domain.ActionRef{Kind: "forward", Ref: fmt.Sprintf("egress-%d", len(program.Egress))}
		}
		if defaultAction.Kind == "" {
			defaultAction = domain.ActionRef{Kind: "direct"}
		}
		for j := range program.Principals {
			p := &program.Principals[j]
			if p.PolicyRevision == "" {
				p.PolicyRevision = "rev-1"
			}
			if p.CycleID == "" {
				p.CycleID = "cycle-1"
			}
			if domain.PrincipalUsesUsername(connection.Protocol) {
				if p.Credential.Username == "" && p.SubjectID != "" {
					p.Credential.Username = p.SubjectID
				} else if p.Credential.Username != "" && p.SubjectID != p.Credential.Username {
					p.SubjectID = p.Credential.Username
				}
			}
		}
		if len(program.Principals) > 0 {
			continue
		}
		credential := domain.PrincipalCredential{UUID: connection.UUID, Username: connection.Username, Password: connection.Password, Flow: connection.Flow}
		if connection.Protocol == "shadowsocks" && domain.ShadowsocksUserKeySize(connection.Method) > 0 {
			credential.Password = ""
		}
		if credential.UUID == "" && credential.Username == "" && credential.Password == "" && credential.Flow == "" {
			subject := program.Listener.ID + "-fixture-user"
			switch connection.Protocol {
			case "socks", "http", "mixed":
				credential = domain.PrincipalCredential{Username: subject, Password: "synthetic-only"}
			case "vless", "vmess":
				credential = domain.PrincipalCredential{UUID: fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)}
			case "tuic":
				credential = domain.PrincipalCredential{UUID: fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1), Password: "synthetic-only"}
			default:
				credential = domain.PrincipalCredential{Password: "synthetic-only"}
			}
			program.Listener.Authentication = "principals"
			program.Principals = []domain.ServerPrincipal{{
				SubjectID: subject, AccountID: program.Listener.ID + "-fixture-account",
				RouteID: program.Listener.ID + "-fixture-route", CredentialVersion: "fixture-v1",
				PolicyRevision: "rev-1", CycleID: "cycle-1",
				Credential: credential, Action: defaultAction,
			}}
			continue
		}
		subject := program.Listener.ID + "-fixture-subject"
		if domain.PrincipalUsesUsername(connection.Protocol) {
			if credential.Username == "" {
				credential.Username = subject
			} else {
				subject = credential.Username
			}
		}
		program.Listener.Authentication = "principals"
		program.Principals = append(program.Principals, domain.ServerPrincipal{
			SubjectID: subject, AccountID: program.Listener.ID + "-fixture-account", RouteID: program.Listener.ID + "-fixture-route", CredentialVersion: "fixture-v1",
			PolicyRevision: "rev-1", CycleID: "cycle-1",
			Credential: credential, Action: defaultAction,
		})
		connection.UUID, connection.Username, connection.Password, connection.Flow = "", "", "", ""
	}
	return render.DefaultServers().Render(ir)
}

func TestServerRendererRejectsFixedEndpointCredentials(t *testing.T) {
	ir := domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "deployment", TopologyRevision: "1", Programs: []domain.ServerProgram{{
		Instance: domain.CoreInstance{ID: "instance", HostID: "host", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion},
		Listener: domain.ManagedEndpoint{ID: "entry", InstanceID: "instance", Name: "Entry", Connection: domain.Connection{
			Host: "127.0.0.1", Port: 18080, Protocol: "vless", UUID: "65cadc5d-e1d8-4b68-8ce5-6cb491a8a757",
		}},
	}}}
	if _, err := render.DefaultServers().Render(ir); err == nil || !strings.Contains(err.Error(), "assigned to individual users") {
		t.Fatalf("fixed endpoint UUID was not rejected by server renderer: %v", err)
	}
}

func TestXrayServerExpandsBooleanRouteRules(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	program := &ir.Programs[0]
	program.Rules = []domain.PolicyRule{{
		ID: "combined",
		Match: domain.MatchExpression{Op: "or", Children: []domain.MatchExpression{
			{Op: "and", Children: []domain.MatchExpression{{Op: "domain-suffix", Value: "work.example"}, {Op: "destination-port", Value: "443"}}},
			{Op: "and", Children: []domain.MatchExpression{{Op: "not", Children: []domain.MatchExpression{{Op: "or", Children: []domain.MatchExpression{{Op: "ip-cidr", Value: "192.0.2.0/24"}, {Op: "ip-cidr", Value: "198.51.100.0/24"}}}}}, {Op: "network", Value: "tcp"}}},
		}},
		Action: domain.ActionRef{Kind: "direct"},
	}}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Routing struct {
			Rules []map[string]any `json:"rules"`
		} `json:"routing"`
	}
	if err = json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	var matched []map[string]any
	for _, rule := range config.Routing.Rules {
		if tags, ok := rule["inboundTag"].([]any); ok && len(tags) == 1 && tags[0] == "entry" && rule["outboundTag"] == "rw-direct" {
			if rule["domain"] != nil || rule["ip"] != nil {
				matched = append(matched, rule)
			}
		}
	}
	if len(matched) != 2 || matched[0]["domain"] == nil || matched[0]["port"] != "443" || matched[1]["ip"] == nil || matched[1]["network"] != "tcp" {
		t.Fatalf("positive boolean route branches were not expanded in order: %#v", matched)
	}
	ipPrefixes, ok := matched[1]["ip"].([]any)
	if !ok {
		t.Fatalf("CIDR complement is not a prefix list: %#v", matched[1]["ip"])
	}
	for _, blocked := range []string{"192.0.2.1", "198.51.100.1"} {
		address := netip.MustParseAddr(blocked)
		for _, rawPrefix := range ipPrefixes {
			prefixText, ok := rawPrefix.(string)
			prefix, err := netip.ParsePrefix(prefixText)
			if !ok || err != nil || strings.HasPrefix(prefixText, "!") || prefix.Contains(address) {
				t.Fatalf("CIDR complement contains invalid or blocked prefix %q for %s; all=%#v", prefixText, blocked, ipPrefixes)
			}
		}
	}
	if !slices.Contains(ipPrefixes, any("::/0")) {
		t.Fatalf("CIDR complement omitted the IPv6 address family: %#v", ipPrefixes)
	}
	target := nativeManagedServerTargets()[0]
	t.Run("native", func(t *testing.T) {
		target.checkArtifacts(t, artifacts)
	})
}

func TestXrayServerRejectsUnprovenBooleanRouteSemantics(t *testing.T) {
	for name, match := range map[string]domain.MatchExpression{
		"unknown geosite intersection": {Op: "and", Children: []domain.MatchExpression{{Op: "geosite", Value: "category-ai"}, {Op: "geosite", Value: "category-dev"}}},
		"non-contained target CIDR sets": {Op: "and", Children: []domain.MatchExpression{
			{Op: "or", Children: []domain.MatchExpression{{Op: "ip-cidr", Value: "192.0.2.0/25"}, {Op: "ip-cidr", Value: "198.51.100.0/24"}}},
			{Op: "or", Children: []domain.MatchExpression{{Op: "ip-cidr", Value: "192.0.2.0/24"}, {Op: "ip-cidr", Value: "203.0.113.0/24"}}},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
			ir.Programs[0].Rules = []domain.PolicyRule{{ID: "unsupported", Match: match, Action: domain.ActionRef{Kind: "direct"}}}
			if name == "non-contained target CIDR sets" {
				artifacts, err := renderNativeServer(ir)
				if err != nil {
					t.Fatalf("contained CIDR intersection was rejected: %v", err)
				}
				var config map[string]any
				if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
					t.Fatal(err)
				}
				routing := config["routing"].(map[string]any)
				rules := routing["rules"].([]any)
				found := false
				for _, raw := range rules {
					rule := raw.(map[string]any)
					prefixes, ok := rule["ip"].([]any)
					if ok && slices.Contains(prefixes, any("192.0.2.0/25")) && len(prefixes) == 1 {
						found = true
					}
				}
				if !found {
					t.Fatalf("CIDR intersection was not preserved exactly: %#v", rules)
				}
				return
			}
			if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "XRAY_RULE_BOOLEAN_UNSUPPORTED") {
				t.Fatalf("unproven boolean rule semantics were not rejected: %v", err)
			}
		})
	}
	t.Run("expansion limit", func(t *testing.T) {
		children := make([]domain.MatchExpression, 129)
		for i := range children {
			children[i] = domain.MatchExpression{Op: "domain", Value: fmt.Sprintf("host%d.example", i)}
		}
		ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
		ir.Programs[0].Rules = []domain.PolicyRule{{ID: "wide", Match: domain.MatchExpression{Op: "or", Children: children}, Action: domain.ActionRef{Kind: "direct"}}}
		if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "XRAY_RULE_EXPANSION_LIMIT") {
			t.Fatalf("unbounded boolean expansion was not rejected: %v", err)
		}
	})
}

func TestXrayServerDomainKeywordRejectsUnrepresentableBooleanCombinations(t *testing.T) {
	for name, match := range map[string]domain.MatchExpression{
		"keyword and suffix": {Op: "and", Children: []domain.MatchExpression{{Op: "domain-keyword", Value: "video"}, {Op: "domain-suffix", Value: "example.test"}}},
		"negated keyword":    {Op: "not", Children: []domain.MatchExpression{{Op: "domain-keyword", Value: "video"}}},
	} {
		t.Run(name, func(t *testing.T) {
			ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
			ir.Programs[0].Rules = []domain.PolicyRule{{ID: "unsupported", Match: match, Action: domain.ActionRef{Kind: "direct"}}}
			if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "XRAY_RULE_BOOLEAN_UNSUPPORTED") {
				t.Fatalf("Xray approximated an unrepresentable keyword expression: %v", err)
			}
		})
	}
}

func TestXrayServerInvertsNetworkAndIPVersionConditions(t *testing.T) {
	cases := []struct {
		name  string
		match domain.MatchExpression
		field string
		want  any
	}{
		{name: "TCP complement", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "network", Value: "tcp"}}}, field: "network", want: "udp"},
		{name: "IPv4 complement", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "ip-version", Value: "4"}}}, field: "ip", want: "::/0"},
		{name: "IPv6 complement", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "ip-version", Value: "6"}}}, field: "ip", want: "0.0.0.0/0"},
		{name: "source CIDR complement", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "source-ip-cidr", Value: "192.0.2.0/24"}}}, field: "source", want: "cidr-complement"},
		{name: "destination port complement", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "destination-port", Value: "80,443-445"}}}, field: "port", want: "1-79,81-442,446-65535"},
		{name: "source port complement", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "source-port", Value: "1-65535"}}}, field: "sourcePort", want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
			ir.Programs[0].Rules = []domain.PolicyRule{{ID: "inverse", Match: tc.match, Action: domain.ActionRef{Kind: "direct"}}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			var config struct {
				Routing struct {
					Rules []map[string]any `json:"rules"`
				} `json:"routing"`
			}
			if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			if tc.want == nil {
				for _, rule := range config.Routing.Rules {
					if rule["port"] != nil || rule["sourcePort"] != nil {
						t.Fatalf("empty inverse set unexpectedly emitted a listener rule: %#v", rule)
					}
				}
				return
			}
			target := nativeManagedServerTargets()[0]
			t.Run("native", func(t *testing.T) {
				target.checkArtifacts(t, artifacts)
			})
			for _, rule := range config.Routing.Rules {
				if rule["inboundTag"] == nil || rule[tc.field] == nil {
					continue
				}
				if tc.want == "cidr-complement" {
					values, ok := rule[tc.field].([]any)
					if !ok || len(values) != 25 {
						t.Fatalf("IPv4 CIDR complement should render 24 IPv4 prefixes and the IPv6 range, got %#v", rule[tc.field])
					}
					for _, value := range values {
						prefix, ok := value.(string)
						if !ok || strings.HasPrefix(prefix, "!") {
							t.Fatalf("CIDR complement contains unsupported negated prefix: %#v", value)
						}
					}
					return
				}
				if tc.field == "network" && rule[tc.field] == tc.want {
					return
				}
				if tc.field == "port" || tc.field == "sourcePort" {
					if rule[tc.field] == tc.want {
						return
					}
				}
				if values, ok := rule[tc.field].([]any); ok && len(values) == 1 && values[0] == tc.want {
					return
				}
			}
			t.Fatalf("inverse condition %s=%v missing from output: %s", tc.field, tc.want, artifacts[0].Content)
		})
	}
}

func TestXrayServerIntersectsSameFieldConditions(t *testing.T) {
	cases := []struct {
		name  string
		match domain.MatchExpression
		field string
		want  any
	}{
		{
			name: "narrow CIDR intersection",
			match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
				{Op: "ip-cidr", Value: "192.0.2.0/24"}, {Op: "ip-cidr", Value: "192.0.2.128/25"},
			}},
			field: "ip", want: "192.0.2.128/25",
		},
		{
			name: "exact domain within suffix",
			match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
				{Op: "domain", Value: "api.example"}, {Op: "domain-suffix", Value: "example"},
			}},
			field: "domain", want: "full:api.example",
		},
		{
			name: "destination port range intersection",
			match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
				{Op: "destination-port", Value: "1000-2000,3000"}, {Op: "destination-port", Value: "1500-2500"},
			}},
			field: "port", want: "1500-2000",
		},
		{
			name: "source port list intersection",
			match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
				{Op: "source-port", Value: "80,100-110"}, {Op: "source-port", Value: "90-105"},
			}},
			field: "sourcePort", want: "100-105",
		},
		{
			name: "source address intersection",
			match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
				{Op: "source-ip-cidr", Value: "127.0.0.0/8"}, {Op: "source-ip-cidr", Value: "127.0.0.1/32"},
			}},
			field: "source", want: "127.0.0.1/32",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
			ir.Programs[0].Rules = []domain.PolicyRule{{ID: "intersection", Match: tc.match, Action: domain.ActionRef{Kind: "direct"}}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			var config struct {
				Routing struct {
					Rules []map[string]any `json:"rules"`
				} `json:"routing"`
			}
			if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			for _, rule := range config.Routing.Rules {
				var got any
				switch value := rule[tc.field].(type) {
				case []any:
					if len(value) == 1 {
						got = value[0]
					}
				case string:
					got = value
				}
				if got == tc.want && rule["inboundTag"] != nil {
					return
				}
			}
			t.Fatalf("expected normalized %s condition %q in output: %s", tc.field, tc.want, artifacts[0].Content)
		})
	}
	target := nativeManagedServerTargets()[0]
	t.Run("native", func(t *testing.T) {
		for _, tc := range cases {
			ir := serverIR(target.AdapterID, target.Version)
			ir.Programs[0].Rules = []domain.PolicyRule{{ID: "intersection", Match: tc.match, Action: domain.ActionRef{Kind: "direct"}}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			target.checkArtifacts(t, artifacts)
		}
	})
	t.Run("contradictory domain branch is omitted", func(t *testing.T) {
		ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
		ir.Programs[0].Rules = []domain.PolicyRule{{ID: "branches", Match: domain.MatchExpression{Op: "or", Children: []domain.MatchExpression{
			{Op: "and", Children: []domain.MatchExpression{{Op: "domain", Value: "api.example"}, {Op: "domain-suffix", Value: "other.example"}}},
			{Op: "domain", Value: "visible.example"},
		}}, Action: domain.ActionRef{Kind: "direct"}}}
		artifacts, err := renderNativeServer(ir)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(artifacts[0].Content, "api.example") || strings.Contains(artifacts[0].Content, "other.example") || !strings.Contains(artifacts[0].Content, "full:visible.example") {
			t.Fatalf("contradictory branch was not simplified away: %s", artifacts[0].Content)
		}
	})
}

func TestXrayServerNormalizesGeoIPNegation(t *testing.T) {
	for name, match := range map[string]domain.MatchExpression{
		"direct negation":     {Op: "geoip", Value: "!cn"},
		"expression negation": {Op: "not", Children: []domain.MatchExpression{{Op: "geoip", Value: "cn"}}},
	} {
		t.Run(name, func(t *testing.T) {
			ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
			ir.Programs[0].Rules = []domain.PolicyRule{{ID: "not-cn", Match: match, Action: domain.ActionRef{Kind: "direct"}}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err = json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			routing := config["routing"].(map[string]any)
			rules := routing["rules"].([]any)
			found := false
			for _, entry := range rules {
				rule := entry.(map[string]any)
				if rule["outboundTag"] == "rw-direct" && rule["ip"] != nil {
					found = rule["ip"].([]any)[0] == "!geoip:cn"
				}
			}
			if !found {
				t.Fatalf("inverse GeoIP rule was not normalized: %s", artifacts[0].Content)
			}
		})
	}
}

func TestSingBoxServerCompilesNamedGeoDataCategoriesToRuleSets(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	ir.Programs[0].Rules = []domain.PolicyRule{
		{ID: "private-ip", Match: domain.MatchExpression{Op: "geoip", Value: "!private"}, Action: domain.ActionRef{Kind: "direct"}},
		{ID: "google", Match: domain.MatchExpression{Op: "geosite", Value: "google"}, Action: domain.ActionRef{Kind: "reject"}},
	}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatalf("sing-box server rejected compilable GeoIP/GeoSite categories: %v", err)
	}
	content := artifacts[0].Content
	for _, want := range []string{
		`"url": "https://github.com/MetaCubeX/meta-rules-dat/raw/sing/geo/geoip/private.srs"`,
		`"url": "https://github.com/MetaCubeX/meta-rules-dat/raw/sing/geo/geosite/google.srs"`,
		`"tag": "rw-geo-geoip-private"`,
		`"tag": "rw-geo-geosite-google"`,
		`"invert": true`,
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("compiled sing-box server config is missing %s:\n%s", want, content)
		}
	}
}

func TestSingBoxServerRejectsHTTPHeaderMatching(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	ir.Programs[0].Rules = []domain.PolicyRule{{ID: "unsupported-match", Match: domain.MatchExpression{Op: "http-header", Name: "Host", Value: "example.com"}, Action: domain.ActionRef{Kind: "direct"}}}
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "HTTP header matching is not available") {
		t.Fatalf("expected explicit capability rejection, got %v", err)
	}
}

func TestSingBoxServerRejectsClientOnlyICMPRules(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	ir.Programs[0].Rules = []domain.PolicyRule{{ID: "icmp", Match: domain.MatchExpression{Op: "network-icmp"}, Action: domain.ActionRef{Kind: "direct"}}}
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "NETWORK_ICMP_TARGET_UNSUPPORTED") {
		t.Fatalf("server renderer accepted a client-only ICMP route condition: %v", err)
	}
}

func TestHysteriaV1ListenerRendersPerUserAuthAndQUICSettings(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	p := &ir.Programs[0]
	p.Listener = domain.ManagedEndpoint{ID: "hy1", InstanceID: p.Instance.ID, Name: "Hysteria v1", Authentication: "principals", Connection: domain.Connection{
		Host: "0.0.0.0", Port: 443, Protocol: "hysteria", TLS: &domain.TLSOptions{Enabled: true, ALPN: []string{"h3"}},
		Hysteria: &domain.HysteriaOptions{Obfs: "fixture-obfs", UpMbps: 100, DownMbps: 200},
	}, Hysteria: &domain.HysteriaListenerOptions{IdleTimeoutSeconds: 60, KeepAlivePeriodSeconds: 10, InitialPacketSize: 1280, DisablePathMTUDiscovery: true}}
	p.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/server.crt", KeyPath: "tls/server.key"}
	p.Principals = []domain.ServerPrincipal{{SubjectID: "subject-a", AccountID: "account-a", RouteID: "route-a", CredentialVersion: "v1", PolicyRevision: "rev-1", CycleID: "cycle-1", Credential: domain.PrincipalCredential{Password: "fixture-user-auth"}, Action: domain.ActionRef{Kind: "direct"}}}
	artifacts, err := render.DefaultServers().Render(ir)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Inbounds []map[string]any `json:"inbounds"`
	}
	if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	var inbound map[string]any
	for _, candidate := range config.Inbounds {
		if candidate["type"] == "hysteria" {
			inbound = candidate
			break
		}
	}
	if inbound == nil || inbound["up_mbps"] != float64(100) || inbound["down_mbps"] != float64(200) || inbound["obfs"] != "fixture-obfs" || inbound["idle_timeout"] != "60s" {
		t.Fatalf("Hysteria v1 listener settings lost: %#v", inbound)
	}
	users, ok := inbound["users"].([]any)
	if !ok || len(users) != 1 {
		t.Fatalf("missing Hysteria v1 user: %#v", inbound["users"])
	}
	user, _ := users[0].(map[string]any)
	if user["auth_str"] != "fixture-user-auth" || user["password"] != nil {
		t.Fatalf("Hysteria v1 user auth rendered incorrectly: %#v", user)
	}
}
func TestServerRendererSeparatesProgramsAndNeverUsesClientListener(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, {AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}} {
		ir := serverIR(target.AdapterID, target.Version)
		ir.Programs[0].Listener.Connection.Protocol = "socks"
		setTestListenerPrincipal(&ir.Programs[0], domain.PrincipalCredential{Username: "test-user", Password: "synthetic-only"})
		artifacts, err := render.DefaultServers().Render(ir)
		if err != nil {
			t.Fatal(err)
		}
		if len(artifacts) != 2 || artifacts[0].Path != "instance/config.json" {
			t.Fatalf("wrong per-instance artifact %#v", artifacts)
		}
		if !strings.Contains(artifacts[0].Content, "18080") || strings.Contains(artifacts[0].Content, "10808") {
			t.Fatal("server program substituted client loopback listener")
		}
		if !strings.Contains(artifacts[0].Content, "synthetic-only") {
			t.Fatal("auth omitted")
		}
	}
}

func TestServerPolicyUsesStableConnectorAndPreservesRules(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	p := &ir.Programs[0]
	p.Egress = nil
	p.Connectors = []domain.ServerConnector{{ID: "entry-proxy", Connection: domain.Connection{Host: "192.0.2.1", Port: 1080, Protocol: "socks"}}, {ID: "uk-exit", Via: "entry-proxy", Connection: domain.Connection{Host: "192.0.2.2", Port: 1080, Protocol: "socks"}}}
	p.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "uk-exit"}
	p.Rules = []domain.PolicyRule{{ID: "reject", Match: domain.MatchExpression{Op: "domain", Value: "blocked.example"}, Action: domain.ActionRef{Kind: "reject"}}, {ID: "direct", Match: domain.MatchExpression{Op: "domain-suffix", Value: "local.example"}, Action: domain.ActionRef{Kind: "direct"}}}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`"detour": "entry-proxy"`, `"final": "uk-exit"`, `"domain": [`, `"action": "reject"`} {
		if !strings.Contains(artifacts[0].Content, part) {
			t.Fatalf("lost policy: %s", part)
		}
	}
	p.Connectors[0].Via = "uk-exit"
	if _, err = renderNativeServer(ir); err == nil {
		t.Fatal("connector cycle accepted")
	}
}

func TestServerPolicyMatchesInterfaceAddressOnlyOnSingBox(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, {AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}} {
		t.Run(target.AdapterID, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			ir.Programs[0].Rules = []domain.PolicyRule{{ID: "wifi", Match: domain.MatchExpression{Op: "interface-address", Value: "en0=2001:db8::/64"}, Action: domain.ActionRef{Kind: "reject"}}}
			artifacts, err := renderNativeServer(ir)
			if target.AdapterID == render.ServerAdapterManagedXray {
				if err == nil || !strings.Contains(err.Error(), "XRAY_RULE_SEMANTICS_UNSUPPORTED") {
					t.Fatalf("Xray must reject an unmappable interface address condition: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			route := config["route"].(map[string]any)
			rules := route["rules"].([]any)
			found := false
			for _, raw := range rules {
				if rule, ok := raw.(map[string]any); ok {
					if value, ok := rule["interface_address"].(map[string]any); ok && value["en0"] != nil {
						found = true
					}
				}
			}
			if !found {
				t.Fatalf("sing-box server policy omitted interface address match: %s", artifacts[0].Content)
			}
		})
	}
}

func TestServerPolicyMatchesLocalInboundIPOnlyOnXray(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, {AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}} {
		t.Run(target.AdapterID, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			ir.Programs[0].Rules = []domain.PolicyRule{{ID: "local-address", Match: domain.MatchExpression{Op: "local-ip-cidr", Value: "127.0.0.1/32"}, Action: domain.ActionRef{Kind: "reject"}}}
			artifacts, err := renderNativeServer(ir)
			if target.AdapterID == render.ServerAdapterManagedSingBox {
				if err == nil || !strings.Contains(err.Error(), "RULE_SEMANTICS_UNSUPPORTED") {
					t.Fatalf("sing-box must reject Xray local inbound IP semantics: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			routing := config["routing"].(map[string]any)
			rules := routing["rules"].([]any)
			found := false
			for _, raw := range rules {
				if rule, ok := raw.(map[string]any); ok {
					if values, ok := rule["localIP"].([]any); ok && len(values) == 1 && values[0] == "127.0.0.1/32" {
						found = true
					}
				}
			}
			if !found {
				t.Fatalf("Xray server policy omitted localIP matcher: %s", artifacts[0].Content)
			}
		})
	}
}

func TestServerPolicyMatchesVLESSRouteOnlyOnXray(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, {AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}} {
		t.Run(target.AdapterID, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			ir.Programs[0].Rules = []domain.PolicyRule{{ID: "route-number", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
				{Op: "vless-route", Value: "14-20,100-200"},
				{Op: "vless-route", Value: "18-24,150-250"},
			}}, Action: domain.ActionRef{Kind: "reject"}}}
			artifacts, err := renderNativeServer(ir)
			if target.AdapterID == render.ServerAdapterManagedSingBox {
				if err == nil || !strings.Contains(err.Error(), "VLESS route matching is Xray-specific") {
					t.Fatalf("sing-box must reject Xray VLESS route semantics: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			rules := config["routing"].(map[string]any)["rules"].([]any)
			found := false
			for _, raw := range rules {
				if rule, ok := raw.(map[string]any); ok && rule["vlessRoute"] == "18-20,150-200" {
					found = true
				}
			}
			if !found {
				t.Fatalf("Xray server policy omitted vlessRoute matcher: %s", artifacts[0].Content)
			}
		})
	}
}

func TestServerPolicyRejectsClientInboundMatch(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	ir.Programs[0].Rules = []domain.PolicyRule{{ID: "client-ingress", Match: domain.MatchExpression{Op: "inbound", Value: "mixed"}, Action: domain.ActionRef{Kind: "reject"}}}
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "client inbound tags cannot be used") {
		t.Fatalf("server policy accepted a client-only inbound tag: %v", err)
	}
}

func TestServerHealthBalancerRendersForFixedCores(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, {AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}} {
		t.Run(target.AdapterID, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			p := &ir.Programs[0]
			p.Egress = nil
			p.Connectors = []domain.ServerConnector{
				{ID: "west", Connection: domain.Connection{Host: "198.51.100.10", Port: 443, Protocol: "socks"}},
				{ID: "east", Connection: domain.Connection{Host: "198.51.100.20", Port: 443, Protocol: "socks"}},
				{ID: "backup", Connection: domain.Connection{Host: "198.51.100.30", Port: 443, Protocol: "socks"}},
			}
			p.Balancers = []domain.ServerBalancer{{ID: "auto", Name: "Automatic", Kind: "url-test", ConnectorIDs: []string{"west", "east"}, ProbeURL: "https://probe.example/health", IntervalSeconds: 45, ToleranceMS: 25}}
			if target.AdapterID == render.ServerAdapterManagedXray {
				p.Balancers[0].FallbackID = "backup"
				p.Balancers[0].IntervalSeconds = 60
				p.Balancers[0].ToleranceMS = 0
			}
			p.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "auto"}
			p.Rules = []domain.PolicyRule{{ID: "rule", Match: domain.MatchExpression{Op: "domain-suffix", Value: "example.org"}, Action: domain.ActionRef{Kind: "balancer", Ref: "auto"}}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			if target.AdapterID == render.ServerAdapterManagedXray {
				routing := config["routing"].(map[string]any)
				balancers := routing["balancers"].([]any)
				observatory := config["observatory"].(map[string]any)
				if len(balancers) != 1 || balancers[0].(map[string]any)["fallbackTag"] != "backup" || observatory["probeUrl"] != "https://probe.example/health" {
					t.Fatalf("Xray health balancer missing probe or fallback: %#v", config)
				}
				rules := routing["rules"].([]any)
				if rules[len(rules)-1].(map[string]any)["balancerTag"] != "rw-balance-auto" {
					t.Fatalf("Xray default action did not select the group: %#v", rules)
				}
			} else {
				outbounds := config["outbounds"].([]any)
				found := false
				for _, value := range outbounds {
					outbound := value.(map[string]any)
					if outbound["type"] == "urltest" && outbound["tag"] == "rw-balance-auto" && outbound["url"] == "https://probe.example/health" {
						found = true
					}
				}
				route := config["route"].(map[string]any)
				if !found || route["final"] != "rw-balance-auto" {
					t.Fatalf("sing-box urltest group missing: %#v", config)
				}
			}
		})
	}
}

func TestNativeXrayServerLeastLoadBalancerConfiguration(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID != render.ServerAdapterManagedXray {
			continue
		}
		t.Run(target.Version, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			program := &ir.Programs[0]
			program.Egress = nil
			program.Connectors = []domain.ServerConnector{
				{ID: "west", Connection: domain.Connection{Host: "198.51.100.10", Port: 443, Protocol: "socks"}},
				{ID: "east", Connection: domain.Connection{Host: "198.51.100.20", Port: 443, Protocol: "socks"}},
			}
			program.Balancers = []domain.ServerBalancer{{
				ID: "stable", Name: "Stable", Kind: "url-test", Strategy: "leastLoad",
				ConnectorIDs: []string{"west", "east"}, ProbeURL: "https://probe.example/health", IntervalSeconds: 60,
				XrayLeastLoad: &domain.XrayLeastLoad{Expected: 2, MaxRTTMS: 900, FailureTolerance: 0.02,
					BaselinesMS: []int{80, 150}, Costs: []domain.XrayLeastLoadCost{{Match: "west", Value: 1.5}}},
			}}
			program.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "stable"}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			if config["observatory"] != nil {
				t.Fatalf("ordinary observatory would shadow burstObservatory: %#v", config["observatory"])
			}
			burst, ok := config["burstObservatory"].(map[string]any)
			if !ok || burst["subjectSelector"] == nil || burst["pingConfig"].(map[string]any)["destination"] != "https://probe.example/health" {
				t.Fatalf("leastLoad did not receive burst observatory statistics: %#v", config["burstObservatory"])
			}
			routing := config["routing"].(map[string]any)
			balancer := routing["balancers"].([]any)[0].(map[string]any)
			strategy := balancer["strategy"].(map[string]any)
			settings := strategy["settings"].(map[string]any)
			if strategy["type"] != "leastLoad" || settings["expected"] != float64(2) || settings["maxRTT"] != "900ms" || len(settings["costs"].([]any)) != 1 {
				t.Fatalf("leastLoad strategy settings were not rendered: %#v", balancer)
			}
			t.Run("native", func(t *testing.T) {
				target.checkArtifacts(t, artifacts)
			})
		})
	}
}

func TestServerBalancerSourceIdentityIsOwnerScoped(t *testing.T) {
	makeIR := func() domain.ServerDeploymentIR {
		ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
		p := &ir.Programs[0]
		p.Egress = nil
		p.Connectors = []domain.ServerConnector{
			{ID: "alice-node", Connection: domain.Connection{Host: "198.51.100.10", Port: 443, Protocol: "socks"}},
			{ID: "bob-node", Connection: domain.Connection{Host: "198.51.100.20", Port: 443, Protocol: "socks"}},
		}
		p.Balancers = []domain.ServerBalancer{{
			ID: "shared-group", Name: "Shared group", Kind: "url-test", ConnectorIDs: []string{"alice-node", "bob-node"},
			Sources: []domain.ServerBalancerSource{
				{OwnerID: "alice", SourceID: "airport", SnapshotID: "alice-snapshot", ConnectorIDs: []string{"alice-node"}},
				{OwnerID: "bob", SourceID: "airport", SnapshotID: "bob-snapshot", ConnectorIDs: []string{"bob-node"}},
			},
		}}
		p.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "shared-group"}
		return ir
	}
	t.Run("same source ID under separate owners is valid", func(t *testing.T) {
		ir := makeIR()
		if _, err := renderNativeServer(ir); err != nil {
			t.Fatalf("owner-scoped source identities should render: %v", err)
		}
	})
	t.Run("duplicate identity under one owner is rejected", func(t *testing.T) {
		ir := makeIR()
		duplicate := ir.Programs[0].Balancers[0].Sources[0]
		duplicate.SnapshotID = "alice-snapshot-2"
		ir.Programs[0].Balancers[0].Sources = append(ir.Programs[0].Balancers[0].Sources, duplicate)
		if _, err := renderNativeServer(ir); err == nil {
			t.Fatal("duplicate owner/source identity was accepted")
		}
	})
	t.Run("invalid dynamic filter is rejected", func(t *testing.T) {
		ir := makeIR()
		ir.Programs[0].Balancers[0].Sources[0].Filter = &domain.EndpointFilter{NamePattern: "["}
		if _, err := renderNativeServer(ir); err == nil {
			t.Fatal("invalid dynamic source filter was accepted")
		}
	})
}

func TestServerBalancerRejectsUnrepresentableFallbackAndPrefixSelection(t *testing.T) {
	makeProgram := func(adapter, version string) domain.ServerProgram {
		ir := serverIR(adapter, version)
		p := ir.Programs[0]
		p.Egress = nil
		p.Connectors = []domain.ServerConnector{
			{ID: "west", Connection: domain.Connection{Host: "198.51.100.10", Port: 443, Protocol: "socks"}},
			{ID: "west-backup", Connection: domain.Connection{Host: "198.51.100.20", Port: 443, Protocol: "socks"}},
			{ID: "east", Connection: domain.Connection{Host: "198.51.100.30", Port: 443, Protocol: "socks"}},
		}
		p.Balancers = []domain.ServerBalancer{{ID: "auto", Name: "Automatic", Kind: "url-test", ConnectorIDs: []string{"west", "east"}}}
		p.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "auto"}
		return p
	}
	t.Run("sing-box explicit fallback", func(t *testing.T) {
		p := makeProgram(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
		p.Balancers[0].FallbackID = "west-backup"
		if _, err := renderNativeServer(domain.ServerDeploymentIR{SchemaVersion: "1.0", Programs: []domain.ServerProgram{p}}); err == nil {
			t.Fatal("sing-box silently accepted an explicit fallback it cannot represent")
		}
	})
	t.Run("Xray prefix selector collision", func(t *testing.T) {
		p := makeProgram(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
		if _, err := renderNativeServer(domain.ServerDeploymentIR{SchemaVersion: "1.0", Programs: []domain.ServerProgram{p}}); err == nil {
			t.Fatal("Xray prefix selector silently included an unselected connector")
		}
	})
}

func TestServerConnectorAdvancedTCPRejectsUnsupportedTargets(t *testing.T) {
	for _, target := range []struct {
		name, adapter, version, via string
	}{
		{"sing-box", render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion, ""},
		{"chained dial", render.ServerAdapterManagedXray, render.ManagedXrayVersion, "relay"},
	} {
		t.Run(target.name, func(t *testing.T) {
			ir := serverIR(target.adapter, target.version)
			p := &ir.Programs[0]
			p.Egress = nil
			p.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "exit"}
			upstream := domain.Connection{Protocol: "socks", Host: "192.0.2.1", Port: 1080}
			p.Connectors = []domain.ServerConnector{
				{ID: "exit", Connection: upstream, TCP: &domain.ListenerTCPOptions{UserTimeoutMillis: 10000}, Via: target.via},
				{ID: "relay", Connection: upstream},
			}
			if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "TCP") {
				t.Fatalf("unsupported TCP option was not rejected: %v", err)
			}
		})
	}
}

func TestServerConnectorConnectTimeout(t *testing.T) {
	for _, item := range []struct {
		name, adapter, version, via string
		timeout                     int
	}{
		{"direct", render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion, "", 7},
		{"negative", render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion, "", -1},
		{"detour", render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion, "relay", 7},
		{"xray", render.ServerAdapterManagedXray, render.ManagedXrayVersion, "", 7},
	} {
		t.Run(item.name, func(t *testing.T) {
			ir := serverIR(item.adapter, item.version)
			program := &ir.Programs[0]
			program.Egress = nil
			program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "exit"}
			upstream := domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 1080}
			program.Connectors = []domain.ServerConnector{
				{ID: "exit", Connection: upstream, ConnectTimeoutSeconds: item.timeout, Via: item.via},
				{ID: "relay", Connection: upstream},
			}
			artifacts, err := renderNativeServer(ir)
			if item.name == "direct" {
				if err != nil || !strings.Contains(artifacts[0].Content, `"connect_timeout": "7s"`) {
					t.Fatalf("missing direct dial timeout: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "connect timeout") {
				t.Fatalf("expected connect timeout rejection: %v", err)
			}
		})
	}
}

func TestServerConnectorRoutingMark(t *testing.T) {
	for _, target := range []struct {
		name, adapter, version, field string
	}{
		{"Xray", render.ServerAdapterManagedXray, render.ManagedXrayVersion, `"mark": 42`},
		{"sing-box", render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion, `"routing_mark": 42`},
	} {
		t.Run(target.name, func(t *testing.T) {
			ir := serverIR(target.adapter, target.version)
			program := &ir.Programs[0]
			program.Egress = nil
			program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "exit"}
			program.Connectors = []domain.ServerConnector{{ID: "exit", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.10", Port: 1080}, RoutingMark: 42}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(artifacts[0].Content, target.field) {
				t.Fatalf("routing mark was not emitted: %s", artifacts[0].Content)
			}
		})
	}
	t.Run("detour is rejected", func(t *testing.T) {
		ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
		program := &ir.Programs[0]
		program.Egress = nil
		program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "exit"}
		program.Connectors = []domain.ServerConnector{
			{ID: "exit", Via: "relay", RoutingMark: 42, Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.10", Port: 1080}},
			{ID: "relay", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.20", Port: 1080}},
		}
		if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "direct dial") {
			t.Fatalf("expected chained routing mark to be rejected, got %v", err)
		}
	})
}

func TestNativeServerConnectorRoutingMark(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		t.Run(target.AdapterID, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			program := &ir.Programs[0]
			program.Egress = nil
			program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "exit"}
			program.Connectors = []domain.ServerConnector{{ID: "exit", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.10", Port: 1080}, RoutingMark: 42}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			target.checkArtifacts(t, artifacts)
		})
	}
}

func TestServerConnectorInterfaceRejectsUnboundDial(t *testing.T) {
	for _, tc := range []struct {
		name, adapter, version, host, device, via, reason string
	}{
		{"Xray binding can fall back", render.ServerAdapterManagedXray, render.ManagedXrayVersion, "192.0.2.1", "eth0", "", "sing-box"},
		{"DNS can resolve to loopback", render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion, "exit.example", "eth0", "", "non-loopback"},
		{"loopback", render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion, "127.0.0.1", "eth0", "", "non-loopback"},
		{"multicast", render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion, "ff02::1", "eth0", "", "non-loopback"},
		{"invalid interface name", render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion, "192.0.2.1", "eth 0", "", "invalid connector interface"},
		{"chained dial", render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion, "192.0.2.1", "eth0", "relay", "direct network dial"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ir := serverIR(tc.adapter, tc.version)
			program := &ir.Programs[0]
			program.Egress = nil
			program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "exit"}
			upstream := domain.Connection{Protocol: "socks", Host: tc.host, Port: 1080}
			program.Connectors = []domain.ServerConnector{
				{ID: "exit", Connection: upstream, BindInterface: tc.device, Via: tc.via},
				{ID: "relay", Connection: upstream},
			}
			if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("expected rejection containing %q, got %v", tc.reason, err)
			}
		})
	}
}

func TestServerConnectorSourceAddressRejectsInvalidDials(t *testing.T) {
	for _, target := range []struct {
		name, adapter, version, source, via string
	}{
		{"hostname", render.ServerAdapterManagedXray, render.ManagedXrayVersion, "gateway.example", ""},
		{"unspecified", render.ServerAdapterManagedXray, render.ManagedXrayVersion, "0.0.0.0", ""},
		{"wrong family", render.ServerAdapterManagedXray, render.ManagedXrayVersion, "::1", ""},
		{"chained dial", render.ServerAdapterManagedXray, render.ManagedXrayVersion, "127.0.0.2", "relay"},
		{"sing-box wrong family", render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion, "::1", ""},
	} {
		t.Run(target.name, func(t *testing.T) {
			ir := serverIR(target.adapter, target.version)
			program := &ir.Programs[0]
			program.Egress = nil
			program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "exit"}
			upstream := domain.Connection{Protocol: "socks", Host: "192.0.2.1", Port: 1080}
			program.Connectors = []domain.ServerConnector{
				{ID: "exit", Connection: upstream, SourceAddress: target.source, Via: target.via},
				{ID: "relay", Connection: upstream},
			}
			if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "source") {
				t.Fatalf("unsupported source address was not rejected: %v", err)
			}
		})
	}
}

func TestServerConnectorUDPFragmentation(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	program := &ir.Programs[0]
	program.Egress = nil
	program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "exit"}
	fragment := false
	program.Connectors = []domain.ServerConnector{{
		ID: "exit", UDPFragment: &fragment,
		Connection: domain.Connection{Protocol: "shadowsocks", Host: "127.0.0.1", Port: 1080, Method: "aes-128-gcm", Password: "fixture-only"},
	}}
	artifacts, err := renderNativeServer(ir)
	if err != nil || !strings.Contains(artifacts[0].Content, `"udp_fragment": false`) {
		t.Fatalf("missing explicit UDP fragmentation setting: %v", err)
	}
	program.Connectors[0].Connection.UDPOverTCPVersion = 2
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "UDP fragmentation") {
		t.Fatalf("UDP-over-TCP must reject the UDP socket option: %v", err)
	}
}

func TestServerConnectorLocalBindReuseOptions(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	program := &ir.Programs[0]
	program.Egress = nil
	program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "exit"}
	program.Connectors = []domain.ServerConnector{{
		ID: "exit", SourceAddress: "192.0.2.10", BindAddressNoPort: true, ReuseAddress: true, NetworkNamespace: "rw-egress",
		Connection: domain.Connection{Protocol: "socks", Host: "proxy.example", Port: 1080},
	}}
	artifacts, err := renderNativeServer(ir)
	if err != nil || !strings.Contains(artifacts[0].Content, `"bind_address_no_port": true`) || !strings.Contains(artifacts[0].Content, `"reuse_addr": true`) || !strings.Contains(artifacts[0].Content, `"netns": "rw-egress"`) {
		t.Fatalf("sing-box connector options were not rendered: %v\n%v", err, artifacts)
	}

	program.Connectors[0].SourceAddress = ""
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "requires a source IP") {
		t.Fatalf("bind_address_no_port without source IP must fail: %v", err)
	}
	program.Connectors[0].SourceAddress = "192.0.2.10"
	program.Connectors[0].Via = "relay"
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "direct dial") {
		t.Fatalf("local bind and network namespace options on chained connector must fail: %v", err)
	}

	ir = serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	program = &ir.Programs[0]
	program.Egress = nil
	program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "exit"}
	program.Connectors = []domain.ServerConnector{{
		ID: "exit", SourceAddress: "192.0.2.10", ReuseAddress: true,
		Connection: domain.Connection{Protocol: "socks", Host: "proxy.example", Port: 1080},
	}}
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "require managed sing-box") {
		t.Fatalf("Xray must reject sing-box-only local bind options: %v", err)
	}
	program.Connectors[0].BindAddressNoPort = false
	program.Connectors[0].ReuseAddress = false
	program.Connectors[0].NetworkNamespace = "rw-egress"
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "sing-box") {
		t.Fatalf("Xray must reject sing-box network namespaces: %v", err)
	}
}

func TestServerConnectorSingBoxSharedDialOptions(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	program := &ir.Programs[0]
	program.Egress = nil
	program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "exit"}
	program.Connectors = []domain.ServerConnector{{
		ID: "exit", IPv4BindAddress: "192.0.2.10", IPv6BindAddress: "2001:db8::10",
		ProtectPath:    "/run/routeweaver/protect.sock",
		DomainResolver: &domain.OpenVPNDomainResolver{Server: "rw-system-dns", Strategy: "prefer_ipv6", Timeout: "2s", ClientSubnet: "192.0.2.0/24"},
		Connection:     domain.Connection{Protocol: "socks", Host: "proxy.example", Port: 1080},
	}}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"inet4_bind_address": "192.0.2.10"`, `"inet6_bind_address": "2001:db8::10"`,
		`"protect_path": "/run/routeweaver/protect.sock"`, `"domain_resolver": {`, `"server": "rw-system-dns"`,
		`"strategy": "prefer_ipv6"`, `"timeout": "2s"`, `"client_subnet": "192.0.2.0/24"`} {
		if !strings.Contains(artifacts[0].Content, field) {
			t.Fatalf("sing-box connector dial field %s was not rendered: %s", field, artifacts[0].Content)
		}
	}

	program.Connectors[0].IPv4BindAddress = "2001:db8::1"
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "matching family") {
		t.Fatalf("mismatched IPv4 bind address should be rejected, got %v", err)
	}
	program.Connectors[0].IPv4BindAddress = "192.0.2.10"
	program.Connectors[0].DomainResolver.Server = "unconfigured"
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "configured DNS server") {
		t.Fatalf("unconfigured resolver should be rejected, got %v", err)
	}
	program.Connectors[0].DomainResolver.Server = "rw-system-dns"
	program.Connectors[0].ProtectPath = "relative.sock"
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("relative protect path should be rejected, got %v", err)
	}
	program.Connectors[0].ProtectPath = "/run/routeweaver/protect.sock"
	program.Connectors[0].IPv4BindAddress = "192.0.2.10"
	program.Connectors[0].SourceAddress = "192.0.2.10"
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "duplicates") {
		t.Fatalf("same-family legacy and explicit bind should be rejected, got %v", err)
	}

	ir = serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	program = &ir.Programs[0]
	program.Egress = nil
	program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "exit"}
	program.Connectors = []domain.ServerConnector{{ID: "exit", IPv4BindAddress: "192.0.2.10", Connection: domain.Connection{Protocol: "socks", Host: "proxy.example", Port: 1080}}}
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "require managed sing-box") {
		t.Fatalf("Xray must explicitly reject sing-box-only dial options: %v", err)
	}
}

func TestNativeServerConnectorSingBoxSharedDialOptions(t *testing.T) {
	target := nativeManagedServerTargets()[1]
	ir := serverIR(target.AdapterID, target.Version)
	program := &ir.Programs[0]
	program.Egress = nil
	program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "exit"}
	program.Connectors = []domain.ServerConnector{{
		ID: "exit", IPv4BindAddress: "192.0.2.10", IPv6BindAddress: "2001:db8::10", ProtectPath: "/run/routeweaver/protect.sock",
		DomainResolver: &domain.OpenVPNDomainResolver{Server: "rw-system-dns", Strategy: "prefer_ipv6", Timeout: "2s"},
		Connection:     domain.Connection{Protocol: "socks", Host: "proxy.example", Port: 1080},
	}}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	target.checkArtifacts(t, artifacts)
}
