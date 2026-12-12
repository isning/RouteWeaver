package render_test

import (
	"encoding/json"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestOpenConnectConnectorRendersSharedEndpointAndRejectsPlainHTTP(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	p := &ir.Programs[0]
	p.Egress = nil
	p.Connectors = []domain.ServerConnector{{
		ID:                    "corp-vpn",
		Connection:            domain.Connection{Protocol: "openconnect", Host: "vpn.example", Port: 443},
		TCP:                   &domain.ListenerTCPOptions{KeepAliveIdleSeconds: 10},
		ConnectTimeoutSeconds: 20,
		OpenConnect:           &domain.OpenConnectOptions{Server: "https://vpn.example/remote", Flavor: "gp", Username: "fixture-user", Password: "fixture-openconnect-password", AuthGroup: "staff", TLS: domain.OpenConnectTLSOptions{ServerName: "vpn.example"}, NoUDP: true, DPDInterval: "30s", System: true, Name: "rw-openconnect", NetworkStrategy: "hybrid", NetworkType: []string{"wifi"}, FallbackNetworkType: []string{"ethernet"}, FallbackDelay: "300ms", DomainResolver: &domain.OpenVPNDomainResolver{Server: "rw-system-dns", Timeout: "1s", Strategy: "prefer_ipv4"}, Mobile: &domain.OpenConnectMobileOptions{PlatformVersion: "17.0", DeviceType: "iPhone", DeviceUniqueID: "fixture-device"}, FortinetHostCheck: &domain.OpenConnectFortinetHostCheck{HostCheck: "0100,10.0.19042"}, ReconnectTimeout: "5m", FormEntries: []domain.OpenConnectFormEntry{{SubmissionKey: "otp", Value: "123456"}}},
	}}
	p.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "corp-vpn"}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Endpoints []map[string]any `json:"endpoints"`
		Route     struct {
			Final string `json:"final"`
		} `json:"route"`
	}
	if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Endpoints) != 1 {
		t.Fatalf("OpenConnect was not rendered as one shared endpoint: %#v", config.Endpoints)
	}
	endpoint := config.Endpoints[0]
	if endpoint["type"] != "openconnect" || endpoint["tag"] != "corp-vpn" || endpoint["server"] != "https://vpn.example/remote" || endpoint["flavor"] != "gp" || endpoint["auth_group"] != "staff" || endpoint["no_udp"] != true || endpoint["dpd_interval"] != "30s" {
		t.Fatalf("OpenConnect endpoint settings were not preserved: %#v", endpoint)
	}
	formEntries, ok := endpoint["form_entries"].([]any)
	if !ok || len(formEntries) != 1 || formEntries[0].(map[string]any)["submission_key"] != "otp" || formEntries[0].(map[string]any)["value"] != "123456" {
		t.Fatalf("OpenConnect authentication form entry was not rendered: %#v", endpoint["form_entries"])
	}
	if endpoint["system"] != true || endpoint["name"] != "rw-openconnect" || endpoint["reconnect_timeout"] != "5m" || endpoint["mobile"].(map[string]any)["device_type"] != "iPhone" || endpoint["fortinet_host_check"].(map[string]any)["hostcheck"] != "0100,10.0.19042" {
		t.Fatalf("OpenConnect platform and interface settings were not rendered: %#v", endpoint)
	}
	if endpoint["network_strategy"] != "hybrid" || endpoint["network_type"].([]any)[0] != "wifi" || endpoint["fallback_network_type"].([]any)[0] != "ethernet" || endpoint["fallback_delay"] != "300ms" || endpoint["domain_resolver"].(map[string]any)["server"] != "rw-system-dns" {
		t.Fatalf("OpenConnect network selection and resolver settings were not rendered: %#v", endpoint)
	}
	if endpoint["tcp_keep_alive"] != "10s" || endpoint["connect_timeout"] != "20s" {
		t.Fatalf("OpenConnect common dial settings were not rendered: %#v", endpoint)
	}
	if config.Route.Final != "corp-vpn" {
		t.Fatalf("route did not select OpenConnect endpoint: %q", config.Route.Final)
	}
	target := nativeManagedServerTargets()[1]
	t.Run("native", func(t *testing.T) {
		target.checkArtifacts(t, artifacts)
	})
	fastOpen := true
	p.Connectors[0].OpenConnect.NetworkStrategy = ""
	p.Connectors[0].TCP.FastOpen = &fastOpen
	p.Connectors[0].SourceAddress = "192.0.2.10"
	dialArtifacts, err := render.DefaultServers().Render(ir)
	if err != nil {
		t.Fatalf("render OpenConnect network-bound dial settings: %v", err)
	}
	if !strings.Contains(dialArtifacts[0].Content, `"tcp_fast_open": true`) || !strings.Contains(dialArtifacts[0].Content, `"inet4_bind_address": "192.0.2.10"`) {
		t.Fatalf("OpenConnect TCP Fast Open and source binding were not rendered: %s", dialArtifacts[0].Content)
	}
	t.Run("native-dial", func(t *testing.T) {
		target.checkArtifacts(t, dialArtifacts)
	})
	p.Connectors[0].OpenConnect.NetworkStrategy = "hybrid"
	if _, err := render.DefaultServers().Render(ir); err == nil || !strings.Contains(err.Error(), "network strategy conflicts") {
		t.Fatalf("incompatible network strategy and dial settings were not rejected: %v", err)
	}
	p.Connectors[0].OpenConnect.NetworkStrategy = ""
	p.Connectors[0].TCP.FastOpen = nil
	p.Connectors[0].SourceAddress = ""

	p.Connectors[0].OpenConnect.Server = "http://vpn.example/remote"
	if _, err := render.DefaultServers().Render(ir); err == nil || !strings.Contains(err.Error(), "HTTPS URL") {
		t.Fatalf("plain HTTP OpenConnect endpoint was not rejected: %v", err)
	}
	p.Connectors[0].OpenConnect.Server = "https://vpn.example/remote"
	p.Connectors[0].OpenConnect.FormEntries = []domain.OpenConnectFormEntry{{FormID: "login"}}
	if _, err := render.DefaultServers().Render(ir); err == nil || !strings.Contains(err.Error(), "submission key or both form ID and field name") {
		t.Fatalf("incomplete OpenConnect authentication field was not rejected: %v", err)
	}
	p.Connectors[0].OpenConnect.FormEntries = nil
	p.Connectors[0].OpenConnect.Mobile = &domain.OpenConnectMobileOptions{PlatformVersion: "17.0"}
	if _, err := render.DefaultServers().Render(ir); err == nil || !strings.Contains(err.Error(), "mobile identity requires") {
		t.Fatalf("incomplete OpenConnect mobile identity was not rejected: %v", err)
	}
	p.Connectors[0].OpenConnect.Mobile = nil
	p.Connectors[0].OpenConnect.FallbackDelay = "soon"
	if _, err := render.DefaultServers().Render(ir); err == nil || !strings.Contains(err.Error(), "fallback delay") {
		t.Fatalf("invalid OpenConnect fallback delay was not rejected: %v", err)
	}
}
