package render_test

import (
	"encoding/json"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func boolPointer(value bool) *bool       { return &value }
func uint32Pointer(value uint32) *uint32 { return &value }

func TestTailscaleEndpointRendersRoutesAndChecksWithManagedSingBox(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	p := &ir.Programs[0]
	p.Egress = nil
	p.Connectors = []domain.ServerConnector{{
		ID: "tailnet", Connection: domain.Connection{Protocol: "tailscale"}, ConnectTimeoutSeconds: 15,
		Tailscale: &domain.TailscaleEndpointOptions{AuthKey: "tskey-auth-fixture-never-valid", ControlURL: "https://control.example", Hostname: "rw-node", AcceptRoutes: true, ExitNode: "rw-exit", AdvertiseRoutes: []string{"10.20.0.0/16"}, AdvertiseTags: []string{"tag:server"}, Ephemeral: true, NetworkStrategy: "hybrid", NetworkType: []string{"wifi"}, FallbackNetworkType: []string{"ethernet"}, FallbackDelay: "300ms", BindAddressNoPort: true, ProtectPath: "/run/core/protect.sock", RoutingMark: "100", ReuseAddr: true, DomainResolver: &domain.OpenVPNDomainResolver{Server: "rw-system-dns", Strategy: "prefer_ipv4", Timeout: "1s", DisableCache: boolPointer(true), DisableOptimisticCache: boolPointer(true), RewriteTTL: uint32Pointer(60), ClientSubnet: "192.0.2.0/24"}},
	}}
	p.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "tailnet"}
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
	if len(config.Endpoints) != 1 || config.Route.Final != "tailnet" {
		t.Fatalf("Tailscale endpoint is not routed: endpoints=%#v final=%q", config.Endpoints, config.Route.Final)
	}
	endpoint := config.Endpoints[0]
	if endpoint["type"] != "tailscale" || endpoint["auth_key"] != "tskey-auth-fixture-never-valid" || endpoint["control_url"] != "https://control.example" || endpoint["accept_routes"] != true || endpoint["exit_node"] != "rw-exit" || endpoint["network_strategy"] != "hybrid" || endpoint["fallback_delay"] != "300ms" || endpoint["bind_address_no_port"] != true || endpoint["connect_timeout"] != "15s" {
		t.Fatalf("Tailscale settings were not rendered: %#v", endpoint)
	}
	resolver, ok := endpoint["domain_resolver"].(map[string]any)
	if !ok || resolver["disable_cache"] != true || resolver["disable_optimistic_cache"] != true || resolver["rewrite_ttl"] != float64(60) || resolver["client_subnet"] != "192.0.2.0/24" {
		t.Fatalf("Tailscale DNS resolver settings were not rendered: %#v", endpoint["domain_resolver"])
	}
	target := nativeManagedServerTargets()[1]
	t.Run("native", func(t *testing.T) {
		target.checkArtifacts(t, artifacts)
	})
	fastOpen := true
	p.Connectors[0].Tailscale.NetworkStrategy = ""
	p.Connectors[0].TCP = &domain.ListenerTCPOptions{FastOpen: &fastOpen}
	p.Connectors[0].SourceAddress = "192.0.2.10"
	p.Connectors[0].BindInterface = "eth0"
	dialArtifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatalf("render Tailscale network-bound dial settings: %v", err)
	}
	if !strings.Contains(dialArtifacts[0].Content, `"tcp_fast_open": true`) || !strings.Contains(dialArtifacts[0].Content, `"inet4_bind_address": "192.0.2.10"`) || !strings.Contains(dialArtifacts[0].Content, `"bind_interface": "eth0"`) {
		t.Fatalf("Tailscale TCP Fast Open and source binding were not rendered: %s", dialArtifacts[0].Content)
	}
	t.Run("native-dial", func(t *testing.T) {
		target.checkArtifacts(t, dialArtifacts)
	})
	p.Connectors[0].Tailscale.NetworkStrategy = "hybrid"
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "network strategy conflicts") {
		t.Fatalf("incompatible Tailscale network strategy and dial settings were not rejected: %v", err)
	}
	p.Connectors[0].Tailscale.NetworkStrategy = ""
	p.Connectors[0].TCP = nil
	p.Connectors[0].SourceAddress = ""
	p.Connectors[0].BindInterface = ""

	p.Connectors[0].Tailscale.AdvertiseRoutes = []string{"not-a-cidr"}
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "advertised route") {
		t.Fatalf("invalid advertised route was not rejected: %v", err)
	}
	p.Connectors[0].Tailscale.AdvertiseRoutes = nil
	p.Connectors[0].Tailscale.StateDirectory = "../outside-core"
	if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "relative to the core state directory") {
		t.Fatalf("unsafe Tailscale state path was not rejected: %v", err)
	}
}
