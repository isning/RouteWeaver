package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
)

func TestServerPublicationMultipleListenersOneInstance(t *testing.T) {
	t.Run("independent listeners", func(t *testing.T) { testServerPublicationMultipleListeners(t, "", "") })
	t.Run("managed Xray DNS logging and HTTP port rule", func(t *testing.T) { testServerPublicationMultipleListeners(t, "127.0.0.1", "") })
	t.Run("IPv6-only listener beside IPv4 HTTP listener", func(t *testing.T) { testServerPublicationMultipleListeners(t, "::", "") })
	t.Run("shared sing-box NTP and cache settings", func(t *testing.T) { testServerPublicationMultipleListeners(t, "", "configured") })
	t.Run("shared sing-box disabled DNS cache", func(t *testing.T) { testServerPublicationMultipleListeners(t, "", "disabled") })
	t.Run("shared sing-box background DNS refresh", func(t *testing.T) { testServerPublicationMultipleListeners(t, "", "refresh") })
}

func testServerPublicationMultipleListeners(t *testing.T, fallbackBind, dnsCacheMode string) {
	t.Helper()
	configureNTP := dnsCacheMode != ""
	f := newVLESSFleetFixture(t)
	if configureNTP {
		f = newFleetFixture(t)
	}
	var draft httpapi.ServerDeployment
	if err := f.s.Get("server-deployments", f.in.DeploymentID, &draft); err != nil {
		t.Fatal(err)
	}
	first := draft.IR.Programs[0]
	second := draft.IR.Programs[1]
	second.Listener.Connection.Port += 2
	if configureNTP {
		first.Instance.AdapterID, first.Instance.Version = render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion
		second.Instance = first.Instance
		second.Listener.InstanceID = first.Instance.ID
		f.post(t, "core-instances", first.Instance, 200)
		unsupported := second.Listener
		unsupported.Connection = domain.Connection{
			Protocol: "vmess", Host: unsupported.Connection.Host, Port: unsupported.Connection.Port,
			Transport: &domain.TransportOptions{Type: "grpc", ServiceName: "Unsupported", GRPCMultiMode: true},
		}
		result := f.post(t, "managed-endpoints", unsupported, 400)
		if detail, _ := result["detail"].(string); !strings.Contains(detail, "GRPC_MULTI_MODE_UNSUPPORTED") {
			t.Fatal("sing-box inventory did not report the unsupported gRPC mode")
		}
		fragment := false
		first.Listener.UDP = &domain.ListenerUDPOptions{Fragment: &fragment, TimeoutSeconds: 17}
		result = f.post(t, "managed-endpoints", first.Listener, 422)
		if detail, _ := result["detail"].(string); !strings.Contains(detail, "UDP fragmentation is not configurable on sing-box SOCKS listeners") {
			t.Fatal("SOCKS inventory did not report unsupported fragmentation")
		}
		first.Listener.UDP.Fragment = nil
		first.Listener.ListenInterface = "eth0"
		result = f.post(t, "managed-endpoints", first.Listener, 422)
		if detail, _ := result["detail"].(string); !strings.Contains(detail, "non-loopback unicast listening IP") {
			t.Fatal("listener inventory did not reject loopback interface binding")
		}
		first.Listener.Connection.Host = "192.0.2.10"
		first.Listener.ListenInterface = "bad interface"
		result = f.post(t, "managed-endpoints", first.Listener, 422)
		if detail, _ := result["detail"].(string); !strings.Contains(detail, "invalid listener interface name") {
			t.Fatal("listener inventory did not reject invalid interface name")
		}
		first.Listener.ListenInterface = "eth0"
		first.Listener.Sniff = true
		first.Listener.SniffProtocols = []string{"http", "tls"}
		f.updateEndpoint(t, first.Listener)
		second.Listener.UDP = &domain.ListenerUDPOptions{TimeoutSeconds: 29}
		second.Listener.Sniff = true
		second.Listener.SniffProtocols = []string{"tls", "quic"}
		for i, program := range []*domain.ServerProgram{&first, &second} {
			allowFragmentation := i == 0
			program.Connectors = []domain.ServerConnector{{
				ID: "relay", UDPFragment: &allowFragmentation,
				Connection: domain.Connection{Protocol: "shadowsocks", Host: "127.0.0.1", Port: 18000 + i,
					Method: "aes-128-gcm", Password: "local-only"},
			}}
			program.DefaultAction = domain.ActionRef{Kind: "direct"}
		}
	}
	fallback := fallbackBind != ""
	if fallback {
		first.Instance.AdapterID, first.Instance.Version = render.ServerAdapterManagedXray, render.ManagedXrayVersion
		first.Instance.LogLevel = "error"
		first.Instance.LogDNS = true
		first.Instance.LogAddressMask = "full"
		first.Instance.DNSUpstream = domain.CoreDNSUpstream{Address: "127.0.0.2", Port: 5353, Transport: "tcp", AddressFamily: "ipv6"}
		first.Instance.DNSClientSubnet = "2001:db8::/48"
		f.post(t, "core-instances", first.Instance, 422)
		first.Instance.DNSClientSubnet = "2001:db8::/96"
		first.Instance.DNSCacheDisabled = true
		if fallbackBind == "::" {
			first.Instance.DNSCacheRefresh = domain.CoreDNSCacheRefresh{Enabled: true, StaleSeconds: 30}
			f.post(t, "core-instances", first.Instance, 422)
			first.Instance.DNSCacheDisabled = false
		}
		second.Instance = first.Instance
		f.post(t, "core-instances", first.Instance, 200)
		first.Listener.Connection = domain.Connection{
			Protocol: "vless", Host: fallbackBind, Port: first.Listener.Connection.Port,
			TLS: &domain.TLSOptions{Enabled: true, ServerName: "tls-entry.example", ALPN: []string{"http/1.1"}},
		}
		first.Listener.IPv6Only = fallbackBind == "::"
		first.TLS, _ = publishedSyntheticTLS(t)
		second.Listener.Connection.Host = "127.0.0.2"
		second.Listener.Connection.Port = first.Listener.Connection.Port + 1
		second.Listener.Connection.Protocol = "http"
		second.Listener.Authentication = "principals"
		second.Listener.Connection.Username, second.Listener.Connection.Password = "", ""
		second.Principals = nil
		second.Rules = []domain.PolicyRule{{
			ID: "reject-test-port", Match: domain.MatchExpression{Op: "destination-port", Value: "18090-18090"},
			Action: domain.ActionRef{Kind: "reject"},
		}}
		f.updateEndpoint(t, first.Listener)
	}
	if !fallback && !configureNTP {
		first.Instance.AdapterID, first.Instance.Version = render.ServerAdapterManagedXray, render.ManagedXrayVersion
		second.Instance = first.Instance
		f.post(t, "core-instances", first.Instance, 200)
		first.Listener.Connection = domain.Connection{
			Protocol: "vmess", Host: first.Listener.Connection.Host, Port: first.Listener.Connection.Port,
			Transport: &domain.TransportOptions{Type: "grpc", ServiceName: "MultiListener", GRPCMultiMode: true},
		}
		second.Listener.Connection = domain.Connection{
			Protocol: "vmess", Host: second.Listener.Connection.Host, Port: second.Listener.Connection.Port,
			Transport: &domain.TransportOptions{Type: "grpc", ServiceName: "SingleListener"},
		}
		second.DefaultAction = domain.ActionRef{Kind: "direct"}
		first.Listener.Sniff = true
		first.Listener.SniffProtocols = []string{"http", "tls"}
		second.Listener.Sniff = true
		second.Listener.SniffProtocols = []string{"tls", "quic"}
		f.updateEndpoint(t, first.Listener)
		first.Connectors = []domain.ServerConnector{{
			ID: "https-upstream", TLSSessionResumption: true,
			Connection: domain.Connection{Protocol: "http", Host: "upstream.example", Port: 443, TLS: &domain.TLSOptions{Enabled: true}},
		}}
		first.Connectors = append(first.Connectors, domain.ServerConnector{
			ID: "websocket-upstream",
			Connection: domain.Connection{
				Protocol: "vless", Host: "ws.example", Port: 443,
				UUID: "00000000-0000-4000-8000-000000000003",
				Transport: &domain.TransportOptions{Type: "ws", Path: "/relay?channel=example",
					MaxEarlyData: 2048, EarlyDataHeaderName: "Sec-WebSocket-Protocol"},
			},
		})
		first.DefaultAction = domain.ActionRef{Kind: "direct"}
	}
	second.Listener.InstanceID = first.Instance.ID
	f.updateEndpoint(t, second.Listener)
	draft.IR.Programs = []domain.ServerProgram{first, second}
	f.saveDeployment(t, draft)
	if !configureNTP {
		for _, id := range []string{"fleet-a", "fleet-b"} {
			f.post(t, "published-routes/route-"+id+"/principals", map[string]any{
				"accountId": "account-" + id, "entryId": "entry-" + id, "credentialVersion": "version-3",
			}, 201)
		}
	}
	url := f.srv.URL + "/api/server-deployments/" + draft.ID
	if configureNTP {
		admin := operatorClient()
		opened := openServerDraft(t, admin, url)
		revision := opened["revisionToken"].(string)
		prior := requireServerValidation(t, admin, url, revision)
		first.Instance.NTP = domain.CoreNTPOptions{Server: "127.0.0.1", Port: 10123, IntervalSeconds: 60}
		first.Instance.Cache = domain.CoreCacheOptions{Mode: "enabled", StoreDNS: true, ID: "office-dns"}
		first.Instance.LogLevel = "none"
		first.Instance.LogTimestamp = true
		first.Instance.DNSClientSubnet = "192.0.2.0/24"
		first.Instance.DNSCacheCapacity = 2048
		first.Instance.DNSCacheDisableExpire = true
		first.Instance.DNSUpstream = domain.CoreDNSUpstream{Address: "127.0.0.2", Port: 5853, Transport: "http3", ServerName: "dns.example.test", Path: "/custom-dns", AddressFamily: "prefer-ipv6"}
		f.post(t, "core-instances", first.Instance, 422)
		first.Instance.Cache.StoreDNS = false
		if dnsCacheMode == "disabled" {
			first.Instance.DNSCacheDisabled = true
			first.Instance.DNSCacheCapacity = 0
			first.Instance.DNSCacheDisableExpire = false
		}
		if dnsCacheMode == "refresh" {
			first.Instance.DNSCacheRefresh = domain.CoreDNSCacheRefresh{Enabled: true, StaleSeconds: 30}
			f.post(t, "core-instances", first.Instance, 422)
			first.Instance.DNSCacheDisableExpire = false
		}
		second.Instance = first.Instance
		f.post(t, "core-instances", first.Instance, 200)

		code, conflict, raw := validateOpenedServer(t, admin, url, revision)
		if code != 422 || conflict["code"] != "SERVER_INSTANCE_CHANGED" || conflict["instanceId"] != first.Instance.ID {
			t.Fatalf("expected stale core settings to invalidate the draft: %d %s", code, raw)
		}
		code, result, raw := req(t, admin, "POST", url+"/publish", "", map[string]any{
			"operationId": "stale-core-settings", "leaseSeconds": 300,
			"accessAllowed": true, "quotaCertain": true, "expectedFingerprint": prior["fingerprint"],
		})
		if code != 200 || result["status"] != "definitively-rejected" || result["code"] != "PUBLICATION_REJECTED" {
			t.Fatalf("expected previous review to be rejected after core settings changed: %d %s", code, raw)
		}
		draft.IR.Programs = []domain.ServerProgram{first, second}
		draft.IR.TopologyRevision = "updated-core-settings"
		f.saveDeployment(t, draft)
	}

	f.in.TargetIDs = []string{first.Instance.ID}
	f.in.Stages = [][]string{{first.Instance.ID}}
	plan := f.post(t, "admin/fleet-batches/preview", f.in, 200)
	if targets, ok := plan["targets"].([]any); plan["supported"] != true || !ok || len(targets) != 1 {
		t.Fatal("fleet plan did not accept both listeners as a single target")
	}

	opened := openServerDraft(t, operatorClient(), url)
	validated := requireServerValidation(t, operatorClient(), url, opened["revisionToken"].(string))
	code, result, raw := req(t, operatorClient(), "POST", url+"/publish", "", map[string]any{
		"operationId": "publish-multi-listener", "leaseSeconds": 300,
		"accessAllowed": true, "quotaCertain": true, "expectedFingerprint": validated["fingerprint"],
	})
	if code != 200 || result["status"] != "publication-accepted" {
		t.Fatalf("publish: HTTP %d %s", code, raw)
	}
	if targets, ok := result["instances"].([]any); !ok || len(targets) != 1 {
		t.Fatalf("expected one queued instance: %s", raw)
	}
	var desired controlprotocol.Desired
	if err := f.s.Get("agent-desired", first.Instance.ID, &desired); err != nil {
		t.Fatal(err)
	}
	var manifest domain.PublishedManifest
	if err := f.s.Get("published-manifests", desired.RevisionID, &manifest); err != nil {
		t.Fatal(err)
	}
	listeners := manifest.ListenerManifests()
	if len(listeners) != 2 || listeners[0].Program.Listener.ID != first.Listener.ID || listeners[1].Program.Listener.ID != second.Listener.ID {
		t.Fatal("queued revision did not retain both listener snapshots")
	}
	received, err := f.transports[first.Instance.ID].ReceiveDesired(context.Background(), desired.Scope, 0)
	if err != nil || received == nil || received.Digest != desired.Digest {
		t.Fatalf("Agent did not receive the queued configuration: %v", err)
	}
	if !fallback && !configureNTP {
		if !listeners[0].Program.Connectors[0].TLSSessionResumption || len(listeners[1].Program.Connectors) != 0 ||
			!strings.Contains(received.Artifacts[0].Content, `"enableSessionResumption": true`) {
			t.Fatal("connector session resumption was not preserved from the saved draft to the Agent")
		}
		if len(listeners[0].Program.Connectors) != 2 {
			t.Fatal("WebSocket connector missing from saved listener snapshot")
		}
		ws := listeners[0].Program.Connectors[1].Connection.Transport
		if ws == nil || ws.MaxEarlyData != 2048 || ws.EarlyDataHeaderName != "Sec-WebSocket-Protocol" ||
			!strings.Contains(received.Artifacts[0].Content, `"path": "/relay?channel=example\u0026ed=2048"`) {
			t.Fatal("WebSocket early data was not preserved from the saved draft to the Agent")
		}
	}
	var config struct {
		Log struct {
			Disabled    bool
			Level       string
			XrayLevel   string `json:"loglevel"`
			DNSLog      bool
			MaskAddress string
			Timestamp   bool
		}
		DNS struct {
			Optimistic struct {
				Enabled bool
				Timeout string
			}
			CacheCapacity       uint32 `json:"cache_capacity"`
			DisableExpire       bool   `json:"disable_expire"`
			DisableCache        bool   `json:"disable_cache"`
			ClientSubnet        string `json:"client_subnet"`
			XrayClientIP        string `json:"clientIp"`
			XrayDisableCache    bool   `json:"disableCache"`
			XrayServeStale      bool   `json:"serveStale"`
			XrayServeExpiredTTL uint32 `json:"serveExpiredTTL"`
			Strategy            string
			QueryStrategy       string
			Servers             []struct {
				Type    string
				Address string
				Server  string
				Port    int `json:"server_port"`
				TLS     struct {
					Enabled    bool
					ServerName string `json:"server_name"`
				}
				Path      string
				IPv4Range string `json:"inet4_range"`
			}
		}
		Experimental struct {
			Cache map[string]any `json:"cache_file"`
		}
		NTP struct {
			Enabled          bool
			Server, Interval string
			Port             int `json:"server_port"`
		}
		Route struct {
			Rules []struct {
				Action  string
				Inbound []string
				Sniffer []string
			}
		}
		Routing struct {
			Rules []struct {
				InboundTag  []string
				User        []string
				Port        string
				OutboundTag string
			}
		}
		Outbounds []struct {
			Tag         string
			Protocol    string
			Type        string
			ServerPort  int   `json:"server_port"`
			UDPFragment *bool `json:"udp_fragment"`
		}
		Inbounds []struct {
			Tag, Protocol, Listen, Type string
			BindInterface               string `json:"bind_interface"`
			UDPTimeout                  string `json:"udp_timeout"`
			UDPFragment                 *bool  `json:"udp_fragment"`
			ListenPort                  int    `json:"listen_port"`
			Port                        int
			Sniffing                    *struct {
				Enabled      bool
				RouteOnly    bool
				DestOverride []string
			}
			Settings struct {
				Fallbacks []struct{ Dest string }
			}
			StreamSettings struct {
				Sockopt      struct{ V6Only bool }
				GRPCSettings struct {
					ServiceName string
					MultiMode   bool
				}
			}
		}
	}
	for _, artifact := range received.Artifacts {
		if artifact.Path == received.EntryFile {
			if err := json.Unmarshal([]byte(artifact.Content), &config); err != nil {
				t.Fatal(err)
			}
		}
	}
	wantInbounds := 2
	if len(config.Inbounds) != wantInbounds || (!fallback && len(received.Artifacts) != 2) {
		ids := make([]string, 0, len(listeners))
		for _, listener := range listeners {
			ids = append(ids, listener.Program.Listener.ID)
		}
		rawInbounds, _ := json.Marshal(config.Inbounds)
		instanceIDs := make([]string, 0, len(listeners))
		for _, listener := range listeners {
			instanceIDs = append(instanceIDs, listener.Program.Instance.ID)
		}
		paths := make([]string, 0, len(received.Artifacts))
		for _, artifact := range received.Artifacts {
			paths = append(paths, artifact.Path)
		}
		t.Fatalf("queued revision contained %d inbounds and %d artifacts; want %d inbounds, listeners=%v instances=%v paths=%v inbounds=%s", len(config.Inbounds), len(received.Artifacts), wantInbounds, ids, instanceIDs, paths, rawInbounds)
	}
	if !fallback && !configureNTP {
		for i, program := range []domain.ServerProgram{first, second} {
			sniffing := config.Inbounds[i].Sniffing
			if !slices.Equal(listeners[i].Program.Listener.SniffProtocols, program.Listener.SniffProtocols) ||
				sniffing == nil || !sniffing.Enabled || !sniffing.RouteOnly ||
				!slices.Equal(sniffing.DestOverride, program.Listener.SniffProtocols) {
				t.Fatalf("publication changed route-only sniff protocols for %s", program.Listener.ID)
			}
			want := program.Listener.Connection.Transport
			snapshot := listeners[i].Program.Listener.Connection.Transport
			rendered := config.Inbounds[i].StreamSettings.GRPCSettings
			if snapshot == nil || snapshot.GRPCMultiMode != want.GRPCMultiMode ||
				rendered.ServiceName != want.ServiceName || rendered.MultiMode != want.GRPCMultiMode {
				t.Fatalf("publication changed gRPC settings for listener %s", program.Listener.ID)
			}
		}
	}

	if configureNTP {
		if !config.Log.Disabled || config.Log.Level != "warn" || !config.Log.Timestamp {
			t.Fatalf("Agent configuration lost the shared logging settings: %+v", config.Log)
		}
		for i, program := range []domain.ServerProgram{first, second} {
			if listeners[i].Program.Listener.ListenInterface != program.Listener.ListenInterface ||
				config.Inbounds[i].BindInterface != program.Listener.ListenInterface {
				t.Fatalf("publication changed the interface binding for %s", program.Listener.ID)
			}
			if !slices.Equal(listeners[i].Program.Listener.SniffProtocols, program.Listener.SniffProtocols) {
				t.Fatalf("publication changed sniff protocols for %s", program.Listener.ID)
			}
			sniffRules := 0
			for _, rule := range config.Route.Rules {
				if rule.Action == "sniff" && slices.Contains(rule.Inbound, program.Listener.ID) {
					sniffRules++
					if len(rule.Inbound) != 1 || !slices.Equal(rule.Sniffer, program.Listener.SniffProtocols) {
						t.Fatalf("Agent configuration changed sniff protocols for %s", program.Listener.ID)
					}
				}
			}
			if sniffRules != 1 {
				t.Fatalf("expected one scoped sniff rule for %s, got %d", program.Listener.ID, sniffRules)
			}
			want := program.Listener.UDP
			snapshot := listeners[i].Program.Listener.UDP
			inbound := config.Inbounds[i]
			if snapshot == nil || snapshot.TimeoutSeconds != want.TimeoutSeconds ||
				inbound.UDPTimeout != strconv.Itoa(want.TimeoutSeconds)+"s" {
				t.Fatalf("publication changed UDP timeout for %s", program.Listener.ID)
			}
			for _, observed := range []*bool{snapshot.Fragment, inbound.UDPFragment} {
				if (observed == nil) != (want.Fragment == nil) || observed != nil && *observed != *want.Fragment {
					t.Fatalf("publication changed UDP fragmentation for %s", program.Listener.ID)
				}
			}
			connector := program.Connectors[0]
			published := listeners[i].Program.Connectors[0]
			if published.UDPFragment == nil || *published.UDPFragment != *connector.UDPFragment {
				t.Fatalf("publication changed connector UDP fragmentation for %s", program.Listener.ID)
			}
			matched := false
			for _, outbound := range config.Outbounds {
				if outbound.Type == "shadowsocks" && outbound.ServerPort == connector.Connection.Port {
					if matched || outbound.UDPFragment == nil || *outbound.UDPFragment != *connector.UDPFragment {
						t.Fatalf("Agent received an incorrect connector for %s", program.Listener.ID)
					}
					matched = true
				}
			}
			if !matched {
				t.Fatalf("Agent did not receive the connector for %s", program.Listener.ID)
			}
		}
		if !config.NTP.Enabled || config.NTP.Server != first.Instance.NTP.Server ||
			config.NTP.Port != first.Instance.NTP.Port || config.NTP.Interval != "60s" {
			t.Fatalf("Agent configuration lost the shared NTP settings: %+v", config.NTP)
		}
		if config.DNS.CacheCapacity != first.Instance.DNSCacheCapacity ||
			config.DNS.DisableExpire != first.Instance.DNSCacheDisableExpire ||
			config.DNS.DisableCache != first.Instance.DNSCacheDisabled {
			t.Fatal("Agent configuration lost shared DNS cache settings")
		}
		if dnsCacheMode == "refresh" && (!config.DNS.Optimistic.Enabled || config.DNS.Optimistic.Timeout != "30s") {
			t.Fatal("Agent configuration lost shared background DNS refresh settings")
		}
		if len(config.DNS.Servers) != 1 {
			t.Fatal("Agent configuration had unexpected DNS server count")
		}
		if config.DNS.Strategy != "prefer_ipv6" || config.DNS.ClientSubnet != first.Instance.DNSClientSubnet {
			t.Fatal("Agent configuration lost the shared DNS address family preference")
		}
		upstream := config.DNS.Servers[0]
		if upstream.Type != "h3" || upstream.Server != first.Instance.DNSUpstream.Address || upstream.Port != first.Instance.DNSUpstream.Port ||
			!upstream.TLS.Enabled || upstream.TLS.ServerName != first.Instance.DNSUpstream.ServerName || upstream.Path != first.Instance.DNSUpstream.Path {
			t.Fatal("Agent configuration lost the custom DNS upstream")
		}
		if config.Experimental.Cache["cache_id"] != "office-dns" {
			t.Fatal("shared configuration lost the cache identifier")
		}
		if config.Experimental.Cache["store_dns"] != nil {
			t.Fatal("Agent configuration enabled persistent DNS caching with memory-only options")
		}
		if config.Experimental.Cache["enabled"] != true {
			t.Fatal("Agent configuration lost cache enabled setting")
		}
		for _, listener := range listeners {
			if listener.Program.Instance.NTP != first.Instance.NTP || listener.Program.Instance.Cache != first.Instance.Cache {
				t.Fatal("published listener snapshot lost the core NTP or cache settings")
			}
		}
	}
	if fallback {
		if config.DNS.XrayServeStale != first.Instance.DNSCacheRefresh.Enabled ||
			config.DNS.XrayServeExpiredTTL != first.Instance.DNSCacheRefresh.StaleSeconds {
			t.Fatal("Agent configuration lost the Xray DNS refresh settings")
		}
		if config.Log.XrayLevel != first.Instance.LogLevel || !config.Log.DNSLog || config.Log.MaskAddress != first.Instance.LogAddressMask {
			t.Fatal("Agent configuration lost the Xray log level")
		}
		if len(config.DNS.Servers) != 1 || config.DNS.Servers[0].Address != "tcp://127.0.0.2:5353" || config.DNS.QueryStrategy != "UseIPv6" || config.DNS.XrayClientIP != "2001:db8::" || config.DNS.XrayDisableCache != first.Instance.DNSCacheDisabled {
			t.Fatal("Agent configuration lost the shared Xray TCP DNS upstream")
		}
		entry, backend := config.Inbounds[0], config.Inbounds[1]
		if entry.Tag != first.Listener.ID || entry.Protocol != "vless" ||
			backend.Tag != second.Listener.ID || backend.Protocol != "http" || backend.Port != second.Listener.Connection.Port {
			t.Fatal("Agent configuration did not retain both VLESS and HTTP listeners")
		}
		if entry.Listen != fallbackBind || backend.Listen != second.Listener.Connection.Host ||
			entry.StreamSettings.Sockopt.V6Only != first.Listener.IPv6Only || backend.StreamSettings.Sockopt.V6Only {
			t.Fatal("Agent configuration changed the listener bindings")
		}
		rules := config.Routing.Rules[:0]
		for _, rule := range config.Routing.Rules {
			if len(rule.User) != 0 && len(rule.InboundTag) == 1 && rule.InboundTag[0] == second.Listener.ID {
				rules = append(rules, rule)
			}
		}
		if len(listeners[1].Program.Rules) != 1 || listeners[1].Program.Rules[0].ID != second.Rules[0].ID {
			t.Fatal("publication lost the HTTP listener rejection rule")
		}
		if len(listeners[1].Program.Principals) != 1 {
			t.Fatalf("expected one per-account HTTP listener principal, got %d", len(listeners[1].Program.Principals))
		}
		outboundProtocols := map[string]string{}
		for _, outbound := range config.Outbounds {
			outboundProtocols[outbound.Tag] = outbound.Protocol
		}
		fallbackUser := listeners[1].Program.Principals[0].Credential.Username
		if len(rules) != 2 || len(rules[0].InboundTag) != 1 || rules[0].InboundTag[0] != second.Listener.ID ||
			len(rules[0].User) != 1 || rules[0].User[0] != fallbackUser ||
			rules[0].Port != "18090-18090" || !strings.HasPrefix(rules[0].OutboundTag, "rw-2-") || outboundProtocols[rules[0].OutboundTag] != "blackhole" ||
			len(rules[1].User) != 1 || rules[1].User[0] != fallbackUser || !strings.HasPrefix(rules[1].OutboundTag, "rw-2-") || outboundProtocols[rules[1].OutboundTag] != "freedom" {
			t.Fatalf("Agent configuration lost the user-scoped reject priority or assigned outbound: %+v", rules)
		}
		if published := listeners[0].Program.Listener; published.IPv6Only != first.Listener.IPv6Only {
			t.Fatal("published listener snapshot lost the IPv6-only binding")
		}
	}
}

func TestCoreNTPSettingsPersistForSingBox(t *testing.T) {
	f := newFleetFixture(t)
	core := domain.CoreInstance{ID: "timed-core", HostID: "host-fleet-a", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion,
		NTP: domain.CoreNTPOptions{Server: "127.0.0.1", Port: 10123, IntervalSeconds: 60}}
	f.post(t, "core-instances", core, 422)
	core.AdapterID, core.Version = render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion
	f.post(t, "core-instances", core, 200)
	var saved domain.CoreInstance
	if err := f.s.Get("core-instances", core.ID, &saved); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved, core) {
		t.Fatalf("unexpected core settings: %+v", saved)
	}
}

func TestCoreDNSHostMappingsPersistAndRejectInvalidUpdates(t *testing.T) {
	f := newFleetFixture(t)
	core := domain.CoreInstance{
		ID: "dns-mapped-core", HostID: "host-fleet-a", AdapterID: render.ServerAdapterManagedSingBox,
		Version:  render.ManagedSingBoxVersion,
		DNSHosts: []domain.CoreDNSHostMapping{{Domain: "api.example.test", Addresses: []string{"192.0.2.10", "2001:db8::10"}}},
	}
	f.post(t, "core-instances", core, 200)
	var saved domain.CoreInstance
	if err := f.s.Get("core-instances", core.ID, &saved); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved.DNSHosts, core.DNSHosts) {
		t.Fatalf("DNS host mappings did not persist: got %+v, want %+v", saved.DNSHosts, core.DNSHosts)
	}
	invalid := core
	invalid.DNSHosts = []domain.CoreDNSHostMapping{{Domain: "api.example.test", Addresses: []string{"backend.example.test"}}}
	f.post(t, "core-instances", invalid, 422)
	if err := f.s.Get("core-instances", core.ID, &saved); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved.DNSHosts, core.DNSHosts) {
		t.Fatalf("rejected DNS mapping changed saved settings: %+v", saved.DNSHosts)
	}
}

func TestCoreDNSRoutesPersistAndRejectInvalidUpdates(t *testing.T) {
	f := newFleetFixture(t)
	core := domain.CoreInstance{
		ID: "dns-routed-core", HostID: "host-fleet-a", AdapterID: render.ServerAdapterManagedSingBox,
		Version: render.ManagedSingBoxVersion,
		DNSRoutes: []domain.CoreDNSRoute{
			{
				Match: "domain-suffix", Domain: "corp.example.test",
				Upstream: domain.CoreDNSUpstream{Address: "192.0.2.53", Port: 53, Transport: "udp"},
			},
			{
				Match: "domain-regex", Domain: `^([a-z0-9-]+\.)?corp\.example\.test$`,
				Upstream: domain.CoreDNSUpstream{Address: "192.0.2.54", Port: 53, Transport: "udp"},
			},
		},
	}
	f.post(t, "core-instances", core, 200)
	var saved domain.CoreInstance
	if err := f.s.Get("core-instances", core.ID, &saved); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved.DNSRoutes, core.DNSRoutes) {
		t.Fatalf("DNS routes did not persist: got %+v, want %+v", saved.DNSRoutes, core.DNSRoutes)
	}
	invalid := core
	invalid.DNSRoutes = []domain.CoreDNSRoute{{Match: "domain-regex", Domain: "[", Upstream: domain.CoreDNSUpstream{Address: "192.0.2.53", Port: 53, Transport: "udp"}}}
	f.post(t, "core-instances", invalid, 422)
	if err := f.s.Get("core-instances", core.ID, &saved); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved.DNSRoutes, core.DNSRoutes) {
		t.Fatalf("rejected DNS route update changed saved settings: %+v", saved.DNSRoutes)
	}
}

func TestCoreLogAddressMaskValidation(t *testing.T) {
	f := newFleetFixture(t)
	core := domain.CoreInstance{
		ID: "masked-core", HostID: "host-fleet-a", AdapterID: render.ServerAdapterManagedSingBox,
		Version: render.ManagedSingBoxVersion, LogAddressMask: "half",
	}
	f.post(t, "core-instances", core, 422)

	core.AdapterID, core.Version = render.ServerAdapterManagedXray, render.ManagedXrayVersion
	for _, mask := range []string{"half", "invalid", ""} {
		core.LogAddressMask = mask
		status := 200
		if mask == "invalid" {
			status = 422
		}
		f.post(t, "core-instances", core, status)
		var saved domain.CoreInstance
		if err := f.s.Get("core-instances", core.ID, &saved); err != nil {
			t.Fatal(err)
		}
		want := mask
		if mask == "invalid" {
			want = "half"
		}
		if saved.LogAddressMask != want {
			t.Fatalf("after saving %q, got log address mask %q, want %q", mask, saved.LogAddressMask, want)
		}
	}
}

func TestCoreDisabledDNSCacheValidation(t *testing.T) {
	f := newFleetFixture(t)
	core := domain.CoreInstance{
		ID: "uncached-core", HostID: "host-fleet-a", AdapterID: render.ServerAdapterManagedSingBox,
		Version: render.ManagedSingBoxVersion, DNSCacheDisabled: true,
	}
	f.post(t, "core-instances", core, 200)
	for _, test := range []struct {
		name  string
		apply func(*domain.CoreInstance)
	}{
		{"capacity", func(c *domain.CoreInstance) { c.DNSCacheCapacity = 2048 }},
		{"retain expired records", func(c *domain.CoreInstance) { c.DNSCacheDisableExpire = true }},
		{"persist DNS cache", func(c *domain.CoreInstance) {
			c.Cache = domain.CoreCacheOptions{Mode: "enabled", StoreDNS: true}
		}},
		{"Xray", func(c *domain.CoreInstance) {
			c.AdapterID, c.Version = render.ServerAdapterManagedXray, render.ManagedXrayVersion
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			change := core
			test.apply(&change)
			f.post(t, "core-instances", change, 422)
			var saved domain.CoreInstance
			if err := f.s.Get("core-instances", core.ID, &saved); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(saved, core) {
				t.Fatal("rejected update changed saved core settings")
			}
		})
	}

	core.DNSCacheDisabled = false
	core.DNSCacheCapacity = 2048
	f.post(t, "core-instances", core, 200)
	var saved domain.CoreInstance
	if err := f.s.Get("core-instances", core.ID, &saved); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved, core) {
		t.Fatal("re-enabling DNS caching did not save the new settings")
	}
}

func TestCoreAccessLogValidation(t *testing.T) {
	f := newFleetFixture(t)
	core := domain.CoreInstance{
		ID: "quiet-core", HostID: "host-fleet-a", AdapterID: render.ServerAdapterManagedSingBox,
		Version: render.ManagedSingBoxVersion, DisableAccessLog: true,
	}
	f.post(t, "core-instances", core, 422)

	core.AdapterID, core.Version = render.ServerAdapterManagedXray, render.ManagedXrayVersion
	core.LogDNS = true
	f.post(t, "core-instances", core, 422)
	core.LogDNS = false
	f.post(t, "core-instances", core, 200)
	var saved domain.CoreInstance
	if err := f.s.Get("core-instances", core.ID, &saved); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved, core) {
		t.Fatal("access log settings were not preserved")
	}
}

func TestServerPublicationKeepsUpstreamCAsSeparate(t *testing.T) {
	for _, target := range []render.Target{
		{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion},
		{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
	} {
		t.Run(target.AdapterID, func(t *testing.T) {
			f := newFleetFixture(t)
			// This is a listener/connector packaging test, not a published-route
			// test. Remove fixture paths that point at listeners replaced below.
			for _, routeID := range []string{"route-fleet-a", "route-fleet-b"} {
				if err := f.s.Remove("published-routes", routeID); err != nil {
					t.Fatal(err)
				}
			}
			var draft httpapi.ServerDeployment
			if err := f.s.Get("server-deployments", f.in.DeploymentID, &draft); err != nil {
				t.Fatal(err)
			}
			base := draft.IR.Programs[0]
			base.Instance.AdapterID, base.Instance.Version = target.AdapterID, target.Version
			f.post(t, "core-instances", base.Instance, 200)
			base.Egress = nil
			draft.IR.Programs = nil
			certificates := map[string]string{}
			timeouts := map[string]int{}
			for i, host := range []string{"first.example", "second.example"} {
				_, _, ca := publishedSyntheticTLSWithCA(t)
				certificates[host] = strings.TrimSpace(ca)
				program := base
				if len(base.Principals) > 0 {
					program.Principals = append([]domain.ServerPrincipal(nil), base.Principals...)
					program.Principals[0].SubjectID = fmt.Sprintf("ca-subject-%d", i)
					if domain.PrincipalUsesUsername(program.Listener.Connection.Protocol) || program.Principals[0].Credential.Username != "" {
						program.Principals[0].Credential.Username = program.Principals[0].SubjectID
					}
				}
				program.Listener.ID = "ca-listener-" + strconv.Itoa(i)
				program.Listener.Connection.Port += i
				program.Connectors = []domain.ServerConnector{{
					ID: "upstream", TLSCAPEM: ca,
					Connection: domain.Connection{Protocol: "http", Host: host, Port: 443,
						TLS: &domain.TLSOptions{Enabled: true, ServerName: host}},
				}}
				if target.AdapterID == render.ServerAdapterManagedSingBox {
					timeouts[host] = i + 7
					program.Connectors[0].ConnectTimeoutSeconds = timeouts[host]
				}
				program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "upstream"}
				f.post(t, "managed-endpoints", program.Listener, 200)
				draft.IR.Programs = append(draft.IR.Programs, program)
			}
			f.saveDeployment(t, draft)
			admin := operatorClient()
			url := f.srv.URL + "/api/server-deployments/" + draft.ID
			opened := openServerDraft(t, admin, url)
			checked := requireServerValidation(t, admin, url, opened["revisionToken"].(string))
			code, result, raw := req(t, admin, "POST", url+"/publish", "", map[string]any{
				"operationId": "publish-upstream-cas", "leaseSeconds": 300, "accessAllowed": true,
				"quotaCertain": true, "expectedFingerprint": checked["fingerprint"],
			})
			if code != 200 || result["status"] != "publication-accepted" {
				t.Fatalf("publish upstream CAs: %d %s", code, raw)
			}
			var enrollment httpapi.Enrollment
			if err := f.s.Get("instance-enrollments", base.Instance.ID, &enrollment); err != nil {
				t.Fatal(err)
			}
			received, err := f.transports[base.Instance.ID].ReceiveDesired(context.Background(), enrollment.Scope, 0)
			if err != nil || received == nil || len(received.Artifacts) == 0 {
				t.Fatalf("missing Agent configuration: %v", err)
			}
			var manifest domain.PublishedManifest
			if err := f.s.Get("published-manifests", received.RevisionID, &manifest); err != nil {
				t.Fatal(err)
			}
			listeners := manifest.ListenerManifests()
			if len(listeners) != 2 {
				t.Fatalf("expected two listener snapshots, got %d", len(listeners))
			}
			for _, snapshot := range listeners {
				connector := snapshot.Program.Connectors[0]
				if connector.ConnectTimeoutSeconds != timeouts[connector.Connection.Host] {
					t.Fatal("publication snapshot changed the connector dial timeout")
				}
				if strings.TrimSpace(connector.TLSCAPEM) != certificates[connector.Connection.Host] {
					t.Fatal("publication snapshot mixed up connector CAs")
				}
			}
			var config struct {
				Inbounds []struct {
					Tag string
					TLS struct {
						HandshakeTimeout string `json:"handshake_timeout"`
					}
				}
				Outbounds []struct {
					Protocol       string
					Type           string
					ConnectTimeout string `json:"connect_timeout"`
					TLS            struct {
						Name        string `json:"server_name"`
						Certificate []string
					}
					Stream struct {
						TLS struct {
							Name              string `json:"serverName"`
							DisableSystemRoot bool   `json:"disableSystemRoot"`
							Certificates      []struct{ Certificate []string }
						} `json:"tlsSettings"`
					} `json:"streamSettings"`
				}
			}
			if err := json.Unmarshal([]byte(received.Artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			if target.AdapterID == render.ServerAdapterManagedSingBox {
				for i, listener := range config.Inbounds {
					if listener.Tag != draft.IR.Programs[i].Listener.ID {
						t.Fatalf("listener %q does not match saved deployment", listener.Tag)
					}
				}
				if len(config.Inbounds) != 2 {
					t.Fatal("missing sing-box TLS listeners")
				}
			}
			seen := map[string]bool{}
			for _, outbound := range config.Outbounds {
				var name string
				var pem []string
				switch {
				case outbound.Protocol == "http":
					tls := outbound.Stream.TLS
					if !tls.DisableSystemRoot || len(tls.Certificates) != 1 {
						t.Fatal("Xray upstream did not receive isolated CA trust")
					}
					name, pem = tls.Name, tls.Certificates[0].Certificate
				case outbound.Type == "http":
					if outbound.ConnectTimeout != strconv.Itoa(timeouts[outbound.TLS.Name])+"s" {
						t.Fatal("Agent configuration changed the connector dial timeout")
					}
					name, pem = outbound.TLS.Name, outbound.TLS.Certificate
				default:
					continue
				}
				if want, ok := certificates[name]; !ok || seen[name] || strings.Join(pem, "\n") != want {
					t.Fatalf("invalid Agent CA association for %q", name)
				}
				seen[name] = true
			}
			if len(seen) != 2 {
				t.Fatal("not all connector CAs reached the Agent")
			}
		})
	}
}

func TestServerPublicationSharesXrayGeoDataAcrossListeners(t *testing.T) {
	s, _ := makeServer(t)
	geoIP, err := controlprotocol.EncodeGeoDataArtifact("geoip.dat", []byte{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	geoSite, err := controlprotocol.EncodeGeoDataArtifact("geosite.dat", []byte{4, 5, 6})
	if err != nil {
		t.Fatal(err)
	}
	options := httpapi.Options{AdminToken: "012345678901234567890123456789012345", XrayGeoData: []domain.Artifact{geoIP, geoSite}}
	server := httptest.NewServer(httpapi.NewWithOptions(s, render.Default(), options))
	t.Cleanup(server.Close)
	f := fleetFixtureForTarget(t, s, server, render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion})
	if err := s.Remove("published-routes", "route-fleet-b"); err != nil {
		t.Fatal(err)
	}
	var draft httpapi.ServerDeployment
	if err := s.Get("server-deployments", f.in.DeploymentID, &draft); err != nil {
		t.Fatal(err)
	}
	first := draft.IR.Programs[0]
	first.Rules = []domain.PolicyRule{
		{ID: "private", Match: domain.MatchExpression{Op: "geoip", Value: "!private"}, Action: domain.ActionRef{Kind: "reject"}},
		{ID: "mixed-ports", Match: domain.MatchExpression{Op: "destination-port", Value: "443,8000-8080"}, Action: domain.ActionRef{Kind: "reject"}},
	}
	second := first
	if len(first.Principals) > 0 {
		second.Principals = append([]domain.ServerPrincipal(nil), first.Principals...)
		second.Principals[0].SubjectID = "second-geo-subject"
		if domain.PrincipalUsesUsername(second.Listener.Connection.Protocol) || second.Principals[0].Credential.Username != "" {
			second.Principals[0].Credential.Username = second.Principals[0].SubjectID
		}
		if second.Principals[0].Credential.UUID != "" {
			second.Principals[0].Credential.UUID = "00000000-0000-4000-8000-000000000002"
		}
	}
	second.Listener.ID = "second-geo"
	second.Listener.Connection.Port += 10
	second.Rules = []domain.PolicyRule{
		{ID: "private", Match: domain.MatchExpression{Op: "geoip", Value: "private"}, Action: domain.ActionRef{Kind: "reject"}},
		{ID: "category", Match: domain.MatchExpression{Op: "geosite", Value: "google@cn@telemetry"}, Action: domain.ActionRef{Kind: "reject"}},
	}
	f.post(t, "managed-endpoints", second.Listener, 200)
	draft.IR.Programs = []domain.ServerProgram{first, second}
	f.saveDeployment(t, draft)
	f.in.TargetIDs = []string{first.Instance.ID}
	f.in.Stages = nil
	plan := f.post(t, "admin/fleet-batches/preview", f.in, 200)
	if plan["supported"] != true || strings.Contains(fmt.Sprint(plan), geoSite.Content) {
		t.Fatal("fleet preview did not safely review the bundle")
	}
	url := server.URL + "/api/server-deployments/" + draft.ID
	admin := operatorClient()
	opened := openServerDraft(t, admin, url)
	validated := requireServerValidation(t, admin, url, opened["revisionToken"].(string))
	if artifacts := fmt.Sprint(validated["artifacts"]); !strings.Contains(artifacts, "geosite:google@cn@telemetry") || !strings.Contains(artifacts, "!geoip:private") || !strings.Contains(artifacts, "443,8000-8080") {
		t.Fatal("review omitted the rendered GeoSite rule")
	}
	updated, err := controlprotocol.EncodeGeoDataArtifact("geosite.dat", []byte{7, 8, 9})
	if err != nil {
		t.Fatal(err)
	}
	changedOptions := options
	changedOptions.XrayGeoData = []domain.Artifact{geoIP, updated}
	changed := httptest.NewServer(httpapi.NewWithOptions(s, render.Default(), changedOptions))
	t.Cleanup(changed.Close)
	code, stale, _ := req(t, admin, "POST", changed.URL+"/api/server-deployments/"+draft.ID+"/publish", "", map[string]any{
		"operationId": "stale-geodata", "leaseSeconds": 300,
		"accessAllowed": true, "quotaCertain": true, "expectedFingerprint": validated["fingerprint"],
	})
	if code != 200 || stale["code"] != "SERVER_DRAFT_CHANGED" {
		t.Fatalf("reviewed geodata could change before publication: %d %#v", code, stale)
	}
	code, result, raw := req(t, admin, "POST", url+"/publish", "", map[string]any{
		"operationId": "publish-geodata", "leaseSeconds": 300,
		"accessAllowed": true, "quotaCertain": true, "expectedFingerprint": validated["fingerprint"],
	})
	if code != 200 || result["status"] != "publication-accepted" {
		t.Fatalf("publish geodata: %d %s", code, raw)
	}
	desired, err := f.transports[first.Instance.ID].ReceiveDesired(context.Background(), func() controlprotocol.Scope {
		var enrollment httpapi.Enrollment
		if err := s.Get("instance-enrollments", first.Instance.ID, &enrollment); err != nil {
			t.Fatal(err)
		}
		return enrollment.Scope
	}(), 0)
	if err != nil || desired == nil {
		t.Fatalf("Agent did not receive the publication: %v", err)
	}
	for _, want := range []domain.Artifact{geoIP, geoSite} {
		count := 0
		for _, artifact := range desired.Artifacts {
			if artifact == want {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("expected one copy of %s, got %d", want.Path, count)
		}
	}
}

func TestServerDeploymentDomainKeywordPersistsAndValidatesThroughAPI(t *testing.T) {
	f := newFleetFixture(t)
	var deployment httpapi.ServerDeployment
	if err := f.s.Get("server-deployments", f.in.DeploymentID, &deployment); err != nil {
		t.Fatal(err)
	}
	deployment.IR.Programs[0].Rules = []domain.PolicyRule{{
		ID: "keyword-rule", Match: domain.MatchExpression{Op: "domain-keyword", Value: "video"}, Action: domain.ActionRef{Kind: "reject"},
	}}
	saved := f.saveDeployment(t, deployment)
	url := f.srv.URL + "/api/server-deployments/" + deployment.ID
	code, rawValue, raw := req(t, operatorClient(), "GET", url, "", nil)
	if code != 200 {
		t.Fatalf("read saved route: %d %s", code, raw)
	}
	encoded, err := json.Marshal(rawValue)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded httpapi.ServerDeployment
	if err = json.Unmarshal(encoded, &reloaded); err != nil {
		t.Fatal(err)
	}
	match := reloaded.IR.Programs[0].Rules[0].Match
	if match.Op != "domain-keyword" || match.Value != "video" {
		t.Fatalf("API round-trip changed route condition: %+v; response: %s", match, raw)
	}
	review := requireServerValidation(t, operatorClient(), url, saved["revisionToken"].(string))
	if review["valid"] != true {
		t.Fatalf("valid keyword route did not pass server review: %v", review["diagnostics"])
	}
}

func TestServerBalancerSourcesPersistOwnerScopedIdentityThroughAPI(t *testing.T) {
	f := newFleetFixture(t)
	var deployment httpapi.ServerDeployment
	if err := f.s.Get("server-deployments", f.in.DeploymentID, &deployment); err != nil {
		t.Fatal(err)
	}
	deployment.IR.Programs[0].Balancers = []domain.ServerBalancer{{
		ID: "health-group", Name: "Health group", Kind: "url-test",
		Sources: []domain.ServerBalancerSource{
			{OwnerID: "alice", SourceID: "airport", SnapshotID: "alice-snapshot", ConnectorIDs: []string{"alice-node"}, Filter: &domain.EndpointFilter{Protocol: "socks", Region: "JP"}, FollowUpdates: true},
			{OwnerID: "bob", SourceID: "airport", SnapshotID: "bob-snapshot", ConnectorIDs: []string{"bob-node"}},
		},
	}}
	saved := f.saveDeployment(t, deployment)
	url := f.srv.URL + "/api/server-deployments/" + deployment.ID
	code, value, raw := req(t, operatorClient(), "GET", url, "", nil)
	if code != 200 {
		t.Fatalf("read saved owner-scoped sources: %d %s", code, raw)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded httpapi.ServerDeployment
	if err = json.Unmarshal(encoded, &reloaded); err != nil {
		t.Fatal(err)
	}
	sources := reloaded.IR.Programs[0].Balancers[0].Sources
	if len(sources) != 2 || sources[0].OwnerID != "alice" || sources[1].OwnerID != "bob" || sources[0].SourceID != sources[1].SourceID || !sources[0].FollowUpdates || sources[1].FollowUpdates || sources[0].Filter == nil || sources[0].Filter.Protocol != "socks" || sources[0].Filter.Region != "JP" {
		t.Fatalf("API round-trip lost owner-scoped source identity: %+v (save revision %v)", sources, saved["revisionToken"])
	}
}

func TestServerDeploymentInterfaceAddressPersistsAndValidatesThroughAPI(t *testing.T) {
	target := render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	s, srv := makeServer(t)
	f := fleetFixtureForTarget(t, s, srv, target)
	var deployment httpapi.ServerDeployment
	if err := f.s.Get("server-deployments", f.in.DeploymentID, &deployment); err != nil {
		t.Fatal(err)
	}
	deployment.IR.Programs[0].Rules = []domain.PolicyRule{{ID: "interface", Match: domain.MatchExpression{Op: "interface-address", Value: "eth0=192.0.2.0/24"}, Action: domain.ActionRef{Kind: "reject"}}}
	saved := f.saveDeployment(t, deployment)
	url := f.srv.URL + "/api/server-deployments/" + deployment.ID
	code, body, raw := req(t, operatorClient(), "GET", url, "", nil)
	if code != 200 {
		t.Fatalf("read interface address route: %d %s", code, raw)
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded httpapi.ServerDeployment
	if err := json.Unmarshal(encoded, &reloaded); err != nil {
		t.Fatal(err)
	}
	match := reloaded.IR.Programs[0].Rules[0].Match
	if match.Op != "interface-address" || match.Value != "eth0=192.0.2.0/24" {
		t.Fatalf("API round-trip changed interface address condition: %+v; response: %s", match, raw)
	}
	review := requireServerValidation(t, operatorClient(), url, saved["revisionToken"].(string))
	if review["valid"] != true {
		t.Fatalf("valid interface address route did not pass server review: %v", review["diagnostics"])
	}
}

func TestServerConnectorLocalBindOptionsPersistThroughAPI(t *testing.T) {
	target := render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	s, srv := makeServer(t)
	f := fleetFixtureForTarget(t, s, srv, target)
	var deployment httpapi.ServerDeployment
	if err := s.Get("server-deployments", f.in.DeploymentID, &deployment); err != nil {
		t.Fatal(err)
	}
	for i := range deployment.IR.Programs {
		deployment.IR.Programs[i].Connectors = []domain.ServerConnector{{
			ID: "local-proxy", SourceAddress: "192.0.2.10", IPv6BindAddress: "2001:db8::10", ProtectPath: "/run/routeweaver/protect.sock",
			DomainResolver:    &domain.OpenVPNDomainResolver{Server: "rw-system-dns", Strategy: "prefer_ipv6", Timeout: "2s"},
			BindAddressNoPort: true, ReuseAddress: true, NetworkNamespace: "rw-egress",
			Connection: domain.Connection{Protocol: "socks", Host: "proxy.example", Port: 1080},
		}}
		deployment.IR.Programs[i].DefaultAction = domain.ActionRef{Kind: "forward", Ref: "local-proxy"}
	}
	f.saveDeployment(t, deployment)
	code, value, raw := req(t, operatorClient(), "GET", f.srv.URL+"/api/server-deployments/"+deployment.ID, "", nil)
	if code != 200 {
		t.Fatalf("read connector dial options: %d %s", code, raw)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded httpapi.ServerDeployment
	if err := json.Unmarshal(encoded, &reloaded); err != nil {
		t.Fatal(err)
	}
	for _, program := range reloaded.IR.Programs {
		if len(program.Connectors) != 1 || program.Connectors[0].SourceAddress != "192.0.2.10" || program.Connectors[0].IPv6BindAddress != "2001:db8::10" ||
			program.Connectors[0].ProtectPath != "/run/routeweaver/protect.sock" || program.Connectors[0].DomainResolver == nil || program.Connectors[0].DomainResolver.Server != "rw-system-dns" ||
			!program.Connectors[0].BindAddressNoPort || !program.Connectors[0].ReuseAddress || program.Connectors[0].NetworkNamespace != "rw-egress" {
			t.Fatalf("API round-trip lost connector dial options: %+v", program.Connectors)
		}
	}
}

func TestXrayDoHDNSUpstreamPersistsAndPassesDeploymentReview(t *testing.T) {
	f := newFleetFixture(t)
	var deployment httpapi.ServerDeployment
	if err := f.s.Get("server-deployments", f.in.DeploymentID, &deployment); err != nil {
		t.Fatal(err)
	}
	deployment.IR.Programs[0].Instance.DNSUpstream = domain.CoreDNSUpstream{
		Address: "192.0.2.53", Transport: "https", Path: "/custom-dns",
	}
	if err := f.s.Put("core-instances", deployment.IR.Programs[0].Instance.ID, deployment.IR.Programs[0].Instance); err != nil {
		t.Fatal(err)
	}
	saved := f.saveDeployment(t, deployment)
	url := f.srv.URL + "/api/server-deployments/" + deployment.ID
	code, rawValue, raw := req(t, operatorClient(), "GET", url, "", nil)
	if code != 200 {
		t.Fatalf("read saved DNS settings: %d %s", code, raw)
	}
	encoded, err := json.Marshal(rawValue)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded httpapi.ServerDeployment
	if err = json.Unmarshal(encoded, &reloaded); err != nil {
		t.Fatal(err)
	}
	upstream := reloaded.IR.Programs[0].Instance.DNSUpstream
	if upstream.Address != "192.0.2.53" || upstream.Transport != "https" || upstream.Path != "/custom-dns" {
		t.Fatalf("API round-trip changed Xray DoH settings: %+v", upstream)
	}
	review := requireServerValidation(t, operatorClient(), url, saved["revisionToken"].(string))
	if review["valid"] != true {
		t.Fatalf("valid Xray DoH upstream did not pass review: %v", review["diagnostics"])
	}
}
