package render_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestHysteriaV1ClientRendersForSingBoxAndMihomo(t *testing.T) {
	profile := domain.ClientProfileIR{SchemaVersion: "1.0", ID: "hysteria-v1", OwnerID: "u", Revision: "1", Name: "Hysteria v1",
		Endpoints: []domain.ClientEndpoint{{ID: "hy1", OwnerID: "u", Name: "Hysteria v1", Origin: "imported", Connection: domain.Connection{
			Protocol: "hysteria", Host: "hy.example", Port: 443, Password: "synthetic-auth",
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "hy.example"},
			Hysteria: &domain.HysteriaOptions{UpMbps: 20, DownMbps: 100, Obfs: "synthetic-obfs", ServerPorts: []string{"443", "8443:8445"}, HopIntervalSeconds: 30, Network: []string{"udp"}},
		}}}, DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "hy1"}}
	for _, target := range []render.Target{{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}, {AdapterID: "mihomo", Version: render.MihomoVersion}} {
		artifacts, err := render.DefaultClients().Render(profile, target, render.FullConfig)
		if err != nil {
			t.Fatalf("render %s: %v", target.AdapterID, err)
		}
		if target.AdapterID == "mihomo" {
			var config struct {
				Proxies []map[string]any `json:"proxies"`
			}
			if err := json.Unmarshal([]byte(artifacts.Artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			proxy := config.Proxies[0]
			if proxy["type"] != "hysteria" || proxy["password"] != "synthetic-auth" || proxy["obfs"] != "synthetic-obfs" || proxy["ports"] != "443,8443-8445" || proxy["hop-interval"] != float64(30) {
				t.Fatalf("unexpected Mihomo Hysteria v1 proxy: %#v", proxy)
			}
			continue
		}
		var config struct {
			Outbounds []map[string]any `json:"outbounds"`
		}
		if err := json.Unmarshal([]byte(artifacts.Artifacts[0].Content), &config); err != nil {
			t.Fatal(err)
		}
		var outbound map[string]any
		for _, candidate := range config.Outbounds {
			if candidate["type"] == "hysteria" {
				outbound = candidate
				break
			}
		}
		if outbound == nil || outbound["auth_str"] != "synthetic-auth" || outbound["obfs"] != "synthetic-obfs" || outbound["up_mbps"] != float64(20) || outbound["down_mbps"] != float64(100) || outbound["hop_interval"] != "30s" {
			t.Fatalf("unexpected sing-box Hysteria v1 outbound: %#v", outbound)
		}
		if binary := os.Getenv("ROUTEWEAVER_SINGBOX_BIN"); binary != "" && target.Version == render.SingBoxVersion {
			file := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(file, []byte(artifacts.Artifacts[0].Content), 0600); err != nil {
				t.Fatal(err)
			}
			if output, err := exec.Command(binary, "check", "-c", file).CombinedOutput(); err != nil {
				t.Fatalf("sing-box rejected Hysteria v1: %v %s", err, output)
			}
		}
	}
}
