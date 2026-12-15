package render_test

import (
	"reflect"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
)

func TestRound5XrayRejectsShadowsocksPluginAndNativeRoundTripFidelity(t *testing.T) {
	// 1. ManagedXrayServer and legacy Xray must reject ShadowsocksPlugin instead of stripping obfs-local.
	serverIR := domain.ServerDeploymentIR{
		SchemaVersion:    "1.0",
		ID:               "dep-ss-plugin",
		TopologyRevision: "rev-1",
		Programs: []domain.ServerProgram{{
			Instance: domain.CoreInstance{
				ID:        "core-xray",
				HostID:    "host-1",
				AdapterID: render.ServerAdapterManagedXray,
				Version:   render.ManagedXrayVersion,
			},
			Listener: domain.ManagedEndpoint{
				ID:             "ep-in",
				Name:           "Inbound",
				InstanceID:     "core-xray",
				Authentication: "principals",
				Connection: domain.Connection{
					Protocol: "socks",
					Host:     "127.0.0.1",
					Port:     10808,
				},
			},
			Principals: []domain.ServerPrincipal{{
				SubjectID:         "sub-1",
				AccountID:         "acc-1",
				RouteID:           "r1",
				CredentialVersion: "v1",
				PolicyRevision:    "pol-1",
				CycleID:           "cyc-1",
				Credential:        domain.PrincipalCredential{Username: "sub-1", Password: "p"},
				Action:            domain.ActionRef{Kind: "forward", Ref: "ss-obfs"},
			}},
			Connectors: []domain.ServerConnector{{
				ID:   "ss-obfs",
				Name: "SS Obfs",
				Connection: domain.Connection{
					Protocol: "shadowsocks",
					Host:     "198.51.100.10",
					Port:     8388,
					Method:   "aes-256-gcm",
					Password: "secret-password",
					ShadowsocksPlugin: &domain.ShadowsocksPluginOptions{
						Type: "obfs-local",
						Mode: "http",
						Host: "front.example.com",
					},
				},
			}},
			DefaultAction: domain.ActionRef{Kind: "forward", Ref: "ss-obfs"},
		}},
	}
	if _, err := render.DefaultServers().Render(serverIR); err == nil || !strings.Contains(err.Error(), "SHADOWSOCKS_PLUGIN_TARGET_UNSUPPORTED") {
		t.Fatalf("expected ManagedXrayServer to reject ShadowsocksPlugin, got %v", err)
	}

	// 2. Native round-trip for Mihomo & sing-box ShadowsocksPlugin, sing-box TLS advanced options, and HTTP/gRPC transport timeouts.
	profile := domain.ClientProfileIR{
		SchemaVersion: "1.0",
		ID:            "prof-rt",
		Name:          "RoundTrip",
		OwnerID:       "u1",
		Revision:      "1",
		DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "ep-ss"},
		Endpoints: []domain.ClientEndpoint{
			{
				ID:      "ep-ss",
				Name:    "SS-Obfs",
				OwnerID: "u1",
				Origin:  "imported",
				Connection: domain.Connection{
					Protocol: "shadowsocks",
					Host:     "ss.example.com",
					Port:     8388,
					Method:   "aes-256-gcm",
					Password: "ss-password",
					ShadowsocksPlugin: &domain.ShadowsocksPluginOptions{
						Type: "obfs-local",
						Mode: "http",
						Host: "front.example.com",
					},
				},
			},
			{
				ID:      "ep-vless-http",
				Name:    "VLESS-H2-AdvTLS",
				OwnerID: "u1",
				Origin:  "imported",
				Connection: domain.Connection{
					Protocol: "vless",
					Host:     "vless.example.com",
					Port:     443,
					UUID:     "11111111-1111-4111-8111-111111111111",
					TLS: &domain.TLSOptions{
						Enabled:               true,
						ServerName:            "vless.example.com",
						Fragment:              true,
						FragmentFallbackDelay: "500ms",
						RecordFragment:        true,
						KernelTX:              true,
						KernelRX:              true,
						Spoof:                 "cover.example.com",
						SpoofMethod:           "wrong-sequence",
					},
					Transport: &domain.TransportOptions{
						Type:                   "http",
						Path:                   "/h2",
						Host:                   "vless.example.com",
						HTTPIdleTimeoutSeconds: 30,
						HTTPPingTimeoutSeconds: 15,
					},
				},
			},
			{
				ID:      "ep-vless-grpc",
				Name:    "VLESS-gRPC-Keepalive",
				OwnerID: "u1",
				Origin:  "imported",
				Connection: domain.Connection{
					Protocol: "vless",
					Host:     "grpc.example.com",
					Port:     443,
					UUID:     "22222222-2222-4222-8222-222222222222",
					TLS: &domain.TLSOptions{
						Enabled:    true,
						ServerName: "grpc.example.com",
					},
					Transport: &domain.TransportOptions{
						Type:        "grpc",
						ServiceName: "GunService",
						GRPCKeepalive: &domain.GRPCKeepaliveOptions{
							IdleSeconds:         20,
							TimeoutSeconds:      10,
							PermitWithoutStream: true,
						},
					},
				},
			},
		},
	}

	sbOut, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}, render.NodesOnly)
	if err != nil || len(sbOut.Artifacts) != 1 {
		t.Fatalf("SingBoxClient NodesOnly render failed: %v", err)
	}
	sbImported, err := importer.Parse(importer.Request{
		Data:       []byte(sbOut.Artifacts[0].Content),
		Format:     "sing-box",
		SourceID:   "src-sb",
		OwnerID:    "u1",
		SnapshotID: "snap-sb",
	})
	if err != nil {
		t.Fatalf("re-import sing-box NodesOnly failed: %v", err)
	}
	if len(sbImported.Snapshot.Endpoints) != 3 {
		t.Fatalf("expected 3 re-imported sing-box endpoints, got %d", len(sbImported.Snapshot.Endpoints))
	}
	for i, want := range profile.Endpoints {
		got := sbImported.Snapshot.Endpoints[i].Connection
		if !reflect.DeepEqual(got, want.Connection) {
			t.Fatalf("sing-box endpoint[%d] round-trip mismatch:\ngot:  %#v\nwant: %#v", i, got, want.Connection)
		}
	}

	mihomoProfile := profile
	mihomoProfile.Endpoints = profile.Endpoints[:1]
	mhOut, err := render.DefaultClients().Render(mihomoProfile, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.NodesOnly)
	if err != nil || len(mhOut.Artifacts) != 1 {
		t.Fatalf("MihomoClient NodesOnly render failed: %v", err)
	}
	mhImported, err := importer.Parse(importer.Request{
		Data:       []byte(mhOut.Artifacts[0].Content),
		Format:     "mihomo",
		SourceID:   "src-mh",
		OwnerID:    "u1",
		SnapshotID: "snap-mh",
	})
	if err != nil || len(mhImported.Snapshot.Endpoints) != 1 {
		t.Fatalf("re-import Mihomo ShadowsocksPlugin failed: %v (endpoints=%d)", err, len(mhImported.Snapshot.Endpoints))
	}
	if !reflect.DeepEqual(mhImported.Snapshot.Endpoints[0].Connection, mihomoProfile.Endpoints[0].Connection) {
		t.Fatalf("Mihomo ShadowsocksPlugin round-trip mismatch:\ngot:  %#v\nwant: %#v", mhImported.Snapshot.Endpoints[0].Connection, mihomoProfile.Endpoints[0].Connection)
	}

	// 3. Xray config with leastLoad balancer using burstObservatory only (without shadowing observatory) imports cleanly via ParseXrayProfile.
	burstOnlyXray := []byte(`{
		"burstObservatory": {
			"subjectSelector": ["proxy-"],
			"pingConfig": {
				"destination": "https://www.gstatic.com/generate_204",
				"interval": "15s",
				"sampling": 2,
				"timeout": "5s",
				"httpMethod": "HEAD"
			}
		},
		"outbounds": [
			{"tag": "direct", "protocol": "freedom"},
			{"tag": "proxy-a", "protocol": "socks", "settings": {"servers": [{"address": "a.example.com", "port": 1080}]}},
			{"tag": "proxy-b", "protocol": "socks", "settings": {"servers": [{"address": "b.example.com", "port": 1080}]}}
		],
		"routing": {
			"domainStrategy": "AsIs",
			"balancers": [{
				"tag": "auto-ll",
				"selector": ["proxy-"],
				"strategy": {"type": "leastLoad", "settings": {"expected": 1, "maxRTT": "800ms"}}
			}],
			"rules": [{
				"type": "field",
				"domain": ["domain:example.org"],
				"balancerTag": "auto-ll"
			}]
		}
	}`)
	reimportedXray, unrepresented, err := importer.ParseXrayProfile(importer.ClientProfileImportRequest{
		Content:   burstOnlyXray,
		OwnerID:   "u1",
		ProfileID: "prof-xray-ll-imported",
		Name:      "Xray LeastLoad Imported",
		Revision:  "1",
	})
	if err != nil {
		t.Fatalf("ParseXrayProfile rejected RouteWeaver-rendered burstObservatory leastLoad config: %v\nconfig:\n%s", err, string(burstOnlyXray))
	}
	if len(reimportedXray.Groups) != 1 || reimportedXray.Groups[0].Strategy != "least-load" || len(unrepresented) != 0 {
		t.Fatalf("unexpected reimported Xray leastLoad profile: groups=%+v unrepresented=%v", reimportedXray.Groups, unrepresented)
	}
}
