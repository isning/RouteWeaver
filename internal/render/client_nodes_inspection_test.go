package render_test

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"slices"
	"strings"
	"testing"
)

func TestNodesInspectionBoundsAggregateValuesBeforeOptionalComparison(t *testing.T) {
	// A byte-small but value-large array must not exhaust inspection heap. This
	// comparison limit does not change whether the original output can publish.
	body := `{"outbounds":[{"type":"vless","tag":"Alpha","server":"example.org","server_port":443,"uuid":"00000000-0000-4000-8000-000000000001","tls":{"enabled":true,"alpn":[` + strings.Repeat(`"",`, 1_000_000) + `""]}}]}`
	_, err := render.InspectNodesOnly(render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.NodesOnly, []domain.Artifact{{Path: "sing-box-nodes.json", Content: body}}, map[string]domain.NameAllocation{"node": {DisplayName: "Alpha", OutputName: "Alpha"}})
	if err == nil {
		t.Fatal("value-heavy inspection must return unavailable rather than allocate unbounded arrays")
	}
}

func TestNodesInspectionMatchesActualPortableEmission(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: "mihomo", Version: render.MihomoVersion}, {AdapterID: "sing-box", Version: render.SingBoxVersion}} {
		t.Run(target.AdapterID, func(t *testing.T) {
			transports := []string{"tcp", "ws", "httpupgrade", "grpc"}
			if target.AdapterID == "sing-box" {
				transports = append(transports, "quic", "http")
			}
			for _, transport := range transports {
				p := clientProfile()
				p.Endpoints = append(p.Endpoints, domain.ClientEndpoint{ID: "vless", Name: "Vless", OwnerID: p.OwnerID, Origin: "imported", Connection: domain.Connection{Protocol: "vless", Host: "vless.example", Port: 443, UUID: "00000000-0000-4000-8000-000000000001", TLS: &domain.TLSOptions{Enabled: true, Fingerprint: "chrome", ALPN: []string{"h2"}}, Transport: &domain.TransportOptions{Type: transport}}})
				if transport == "quic" {
					p.Endpoints[2].Connection.TLS.Fingerprint = ""
					p.Endpoints[2].Connection.TLS.ALPN = []string{"h3"}
				}
				if transport == "ws" {
					p.Endpoints[2].Connection.Transport.MaxEarlyData = 2048
					p.Endpoints[2].Connection.Transport.EarlyDataHeaderName = "Sec-WebSocket-Protocol"
				}
				rendered, err := render.DefaultClients().Render(p, target, render.NodesOnly)
				if err != nil {
					t.Fatal(err)
				}
				nodes, err := render.InspectNodesOnly(target, render.NodesOnly, rendered.Artifacts, rendered.NameAllocations)
				if err != nil || len(nodes) != 3 {
					t.Fatalf("valid %s unavailable", transport)
				}
				if nodes[2].ID() != "vless" || nodes[2].Name() != "Vless" {
					t.Fatal("identity association lost")
				}
				wire, _ := json.Marshal(nodes)
				for _, value := range []string{"vless", "Vless", "synthetic-fixture-secret", "00000000"} {
					if strings.Contains(string(wire), value) {
						t.Fatal("private inspector accidentally serializable")
					}
				}
				if transport != "quic" {
					p.Endpoints[2].Connection.TLS.Fingerprint = "Chrome"
				}
				next, err := render.DefaultClients().Render(p, target, render.NodesOnly)
				if err != nil {
					t.Fatal(err)
				}
				now, err := render.InspectNodesOnly(target, render.NodesOnly, next.Artifacts, next.NameAllocations)
				if err != nil || !nodes[2].SameSettings(now[2]) {
					t.Fatal("normalization treated as settings change")
				}
			}
		})
	}
}

func TestNodesInspectionRejectsUnverifiedFrozenAssociation(t *testing.T) {
	target := render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}
	base := `{"proxies":[{"name":"Alpha","type":"socks5","server":"alpha.example","port":1080}]}`
	for _, bad := range []string{
		strings.Replace(base, `"port":1080`, `"port":1080,"port":1081`, 1),
		strings.Replace(base, `"port":1080`, `"port":1.08e3`, 1),
		strings.Replace(base, `"port":1080`, `"port":65536`, 1),
		strings.Replace(base, `"port":1080`, `"port":1080,"extra":true`, 1),
		strings.Replace(base, `"Alpha"`, `"Other"`, 1),
		`{"proxies":null}`, base + `{}`, strings.Replace(base, `"proxies"`, `"outbounds"`, 1),
		strings.Replace(base, `"port":1080`, `"port":`+strings.Repeat(`[`, 18)+`0`+strings.Repeat(`]`, 18), 1),
	} {
		_, err := render.InspectNodesOnly(target, render.NodesOnly, []domain.Artifact{{Path: "mihomo-nodes.json", Content: bad}}, map[string]domain.NameAllocation{"node": {OutputName: "Alpha"}})
		if err == nil {
			t.Fatal("unverified artifact accepted")
		}
	}
	for _, alloc := range []map[string]domain.NameAllocation{nil, {"node": {OutputName: "Alpha"}, "other": {OutputName: "Alpha"}}, {"bad id": {OutputName: "Alpha"}}, {"node": {OutputName: "Alpha"}, "other": {OutputName: "Beta"}}} {
		if _, err := render.InspectNodesOnly(target, render.NodesOnly, []domain.Artifact{{Path: "mihomo-nodes.json", Content: base}}, alloc); err == nil {
			t.Fatal("non-bijective allocation accepted")
		}
	}
	nodes, err := render.InspectNodesOnly(target, render.NodesOnly, []domain.Artifact{{Path: "mihomo-nodes.json", Content: `{"proxies":[]}`}}, nil)
	if err != nil || len(nodes) != 0 {
		t.Fatal("complete empty became unavailable")
	}
}

func TestNodesInspectionPreservesProxyTLSAndSOCKSVersion(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: "mihomo", Version: render.MihomoVersion}, {AdapterID: "sing-box", Version: render.SingBoxVersion}} {
		t.Run(target.AdapterID, func(t *testing.T) {
			profile := clientProfile()
			profile.Endpoints = append(profile.Endpoints, domain.ClientEndpoint{ID: "https", Name: "HTTPS", OwnerID: profile.OwnerID, Origin: "imported", Connection: domain.Connection{Protocol: "http", Host: "proxy.example", Port: 443, Username: "fixture", Password: "fixture-only", TLS: &domain.TLSOptions{Enabled: true, ServerName: "tls.example"}}})
			if target.AdapterID == "sing-box" {
				profile.Endpoints = append(profile.Endpoints, domain.ClientEndpoint{ID: "socks4a", Name: "SOCKS4a", OwnerID: profile.OwnerID, Origin: "imported", Connection: domain.Connection{Protocol: "socks4a", Host: "proxy.example", Port: 1080, Username: "fixture"}})
			}
			result, err := render.DefaultClients().Render(profile, target, render.NodesOnly)
			if err != nil {
				t.Fatal(err)
			}
			nodes, err := render.InspectNodesOnly(target, render.NodesOnly, result.Artifacts, result.NameAllocations)
			if err != nil || len(nodes) != len(profile.Endpoints) {
				t.Fatalf("new proxies unavailable for inspection: %v", err)
			}
		})
	}
}

func TestInspectNodesOnlyExtendedProtocols(t *testing.T) {
	_, echConfigPEM, err := render.GenerateListenerECHPair("public.example")
	if err != nil {
		t.Fatal(err)
	}
	echBlock, _ := pem.Decode([]byte(echConfigPEM))
	if echBlock == nil {
		t.Fatal("failed to decode generated ECH PEM")
	}
	echConfig := base64.StdEncoding.EncodeToString(echBlock.Bytes)
	wgPriv := base64.StdEncoding.EncodeToString(make([]byte, 32))
	wgPub := base64.StdEncoding.EncodeToString(make([]byte, 32))

	sbProfile := domain.ClientProfileIR{
		SchemaVersion: "1.0",
		ID:            "inspect-sb-ext",
		Name:          "Inspect SB Extended",
		OwnerID:       "owner-1",
		Revision:      "1",
		Endpoints: []domain.ClientEndpoint{
			{
				ID:         "wg1",
				OwnerID:    "owner-1",
				Origin:     "imported",
				Name:       "WG Node",
				Connection: domain.Connection{Protocol: "wireguard", Host: "198.51.100.1", Port: 51820},
				WireGuard: &domain.WireGuardOptions{
					PrivateKey: wgPriv,
					Addresses:  []string{"10.0.0.2/32"},
					Peers:      []domain.WireGuardPeer{{PublicKey: wgPub, Endpoint: "198.51.100.1:51820", AllowedIPs: []string{"0.0.0.0/0"}}},
				},
			},
			{
				ID:      "hy1",
				OwnerID: "owner-1",
				Origin:  "imported",
				Name:    "Hysteria v1",
				Connection: domain.Connection{
					Protocol: "hysteria", Host: "hy1.example.com", Port: 443, Password: "hy1-secret-password",
					TLS:      &domain.TLSOptions{Enabled: true, ServerName: "hy1.example.com"},
					Hysteria: &domain.HysteriaOptions{Obfs: "hy1-obfs", UpMbps: 50, DownMbps: 100},
				},
			},
			{
				ID:      "ss1",
				OwnerID: "owner-1",
				Origin:  "imported",
				Name:    "SS Plugin",
				Connection: domain.Connection{
					Protocol: "shadowsocks", Host: "ss.example.com", Port: 8388, Method: "aes-128-gcm", Password: "ss-secret-password",
					ShadowsocksPlugin: &domain.ShadowsocksPluginOptions{Type: "obfs-local", Mode: "http", Host: "cdn.example.com"},
				},
			},
			{
				ID:      "vless-grpc",
				OwnerID: "owner-1",
				Origin:  "imported",
				Name:    "VLESS gRPC AdvTLS",
				Connection: domain.Connection{
					Protocol: "vless", Host: "vless.example.com", Port: 443, UUID: "11111111-1111-4111-8111-111111111111",
					TLS: &domain.TLSOptions{
						Enabled: true, ServerName: "vless.example.com",
						Fragment: true, FragmentFallbackDelay: "500ms", RecordFragment: true,
					},
					Transport: &domain.TransportOptions{
						Type: "grpc", ServiceName: "svc",
						GRPCKeepalive: &domain.GRPCKeepaliveOptions{IdleSeconds: 15, TimeoutSeconds: 5, PermitWithoutStream: true},
					},
				},
			},
			{
				ID:      "vless-http",
				OwnerID: "owner-1",
				Origin:  "imported",
				Name:    "VLESS HTTP",
				Connection: domain.Connection{
					Protocol: "vless", Host: "http.example.com", Port: 443, UUID: "22222222-2222-4222-8222-222222222222",
					TLS: &domain.TLSOptions{Enabled: true, ServerName: "http.example.com"},
					Transport: &domain.TransportOptions{
						Type: "http", Path: "/h2", HTTPIdleTimeoutSeconds: 15, HTTPPingTimeoutSeconds: 5,
					},
				},
			},
			{
				ID:      "http-adv",
				OwnerID: "owner-1",
				Origin:  "imported",
				Name:    "HTTP AdvTLS",
				Connection: domain.Connection{
					Protocol: "http", Host: "proxy.example.com", Port: 443, Username: "u", Password: "p",
					TLS: &domain.TLSOptions{Enabled: true, ServerName: "proxy.example.com", Fragment: true},
				},
			},
		},
		DefaultAction: domain.ActionRef{Kind: "direct"},
	}
	sbTarget := render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}
	sbRes, err := render.DefaultClients().Render(sbProfile, sbTarget, render.NodesOnly)
	if err != nil {
		t.Fatalf("sing-box NodesOnly render failed: %v", err)
	}
	inspected, err := render.InspectNodesOnly(sbTarget, render.NodesOnly, sbRes.Artifacts, sbRes.NameAllocations)
	if err != nil {
		t.Fatalf("InspectNodesOnly failed on extended sing-box nodes: %v", err)
	}
	if len(inspected) != len(sbProfile.Endpoints) {
		t.Fatalf("expected %d inspected nodes, got %d", len(sbProfile.Endpoints), len(inspected))
	}

	mhProfile := domain.ClientProfileIR{
		SchemaVersion: "1.0",
		ID:            "inspect-mh-ext",
		Name:          "Inspect Mihomo Extended",
		OwnerID:       "owner-1",
		Revision:      "1",
		Endpoints: []domain.ClientEndpoint{
			{
				ID:      "hy1",
				OwnerID: "owner-1",
				Origin:  "imported",
				Name:    "Hysteria v1",
				Connection: domain.Connection{
					Protocol: "hysteria", Host: "hy1.example.com", Port: 443, Password: "hy1-secret-password",
					TLS:      &domain.TLSOptions{Enabled: true, ServerName: "hy1.example.com"},
					Hysteria: &domain.HysteriaOptions{Obfs: "hy1-obfs", UpMbps: 50, DownMbps: 100},
				},
			},
			{
				ID:      "ss1",
				OwnerID: "owner-1",
				Origin:  "imported",
				Name:    "SS Plugin",
				Connection: domain.Connection{
					Protocol: "shadowsocks", Host: "ss.example.com", Port: 8388, Method: "aes-128-gcm", Password: "ss-secret-password",
					ShadowsocksPlugin: &domain.ShadowsocksPluginOptions{Type: "obfs-local", Mode: "http", Host: "cdn.example.com"},
				},
			},
		},
		DefaultAction: domain.ActionRef{Kind: "direct"},
	}
	mhTarget := render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}
	mhRes, err := render.DefaultClients().Render(mhProfile, mhTarget, render.NodesOnly)
	if err != nil {
		t.Fatalf("mihomo NodesOnly render failed: %v", err)
	}
	mhInspected, err := render.InspectNodesOnly(mhTarget, render.NodesOnly, mhRes.Artifacts, mhRes.NameAllocations)
	if err != nil {
		t.Fatalf("InspectNodesOnly failed on extended mihomo nodes: %v", err)
	}
	if len(mhInspected) != len(mhProfile.Endpoints) {
		t.Fatalf("expected %d inspected mihomo nodes, got %d", len(mhProfile.Endpoints), len(mhInspected))
	}

	// Verify ech/ech-opts on hysteria2/anytls/tuic directly in InspectNodesOnly.
	echPEMLines := strings.Split(strings.TrimSpace(echConfigPEM), "\n")
	sbECHDoc, _ := json.Marshal(map[string]any{
		"outbounds": []any{
			map[string]any{"tag": "hy2", "type": "hysteria2", "server": "hy2.example.com", "server_port": 443, "password": "pw", "tls": map[string]any{"enabled": true, "server_name": "hy2.example.com", "ech": map[string]any{"enabled": true, "config": echPEMLines}}},
			map[string]any{"tag": "any", "type": "anytls", "server": "any.example.com", "server_port": 443, "password": "pw", "tls": map[string]any{"enabled": true, "server_name": "any.example.com", "ech": map[string]any{"enabled": true, "config": echPEMLines}}},
			map[string]any{"tag": "tuic", "type": "tuic", "server": "tuic.example.com", "server_port": 443, "uuid": "11111111-1111-4111-8111-111111111111", "password": "pw", "tls": map[string]any{"enabled": true, "server_name": "tuic.example.com", "ech": map[string]any{"enabled": true, "config": echPEMLines}}},
		},
	})
	allocs := map[string]domain.NameAllocation{
		"hy2":  {OutputName: "hy2"},
		"any":  {OutputName: "any"},
		"tuic": {OutputName: "tuic"},
	}
	if got, err := render.InspectNodesOnly(sbTarget, render.NodesOnly, []domain.Artifact{{Path: "sing-box-nodes.json", Content: string(sbECHDoc)}}, allocs); err != nil || len(got) != 3 {
		t.Fatalf("expected sing-box ECH on hysteria2/anytls/tuic to pass inspection, got len=%d err=%v", len(got), err)
	}
	mhECHDoc, _ := json.Marshal(map[string]any{
		"proxies": []any{
			map[string]any{"name": "hy2", "type": "hysteria2", "server": "hy2.example.com", "port": 443, "password": "pw", "sni": "hy2.example.com", "ech-opts": map[string]any{"enable": true, "config": echConfig}},
			map[string]any{"name": "any", "type": "anytls", "server": "any.example.com", "port": 443, "password": "pw", "sni": "any.example.com", "ech-opts": map[string]any{"enable": true, "config": echConfig}},
			map[string]any{"name": "tuic", "type": "tuic", "server": "tuic.example.com", "port": 443, "uuid": "11111111-1111-4111-8111-111111111111", "password": "pw", "sni": "tuic.example.com", "ech-opts": map[string]any{"enable": true, "config": echConfig}},
		},
	})
	if got, err := render.InspectNodesOnly(mhTarget, render.NodesOnly, []domain.Artifact{{Path: "mihomo-nodes.json", Content: string(mhECHDoc)}}, allocs); err != nil || len(got) != 3 {
		t.Fatalf("expected mihomo ech-opts on hysteria2/anytls/tuic to pass inspection, got len=%d err=%v", len(got), err)
	}
}

func TestInspectNodesOnlyEndpointsValidationAndSecrets(t *testing.T) {
	sbTarget := render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}
	wgPriv := base64.StdEncoding.EncodeToString(make([]byte, 32))
	wgPub := base64.StdEncoding.EncodeToString(make([]byte, 32))
	wgPSK := base64.StdEncoding.EncodeToString(bytesRepeat(0x42, 32))

	t.Run("valid-openvpn-client-and-wireguard-protected-strings", func(t *testing.T) {
		ovpnCertPEM, ovpnKeyPEM := serverCertificate(t, "vpn.example")
		ovpnCertLines := strings.Split(strings.TrimSpace(ovpnCertPEM), "\n")
		ovpnKeyLines := strings.Split(strings.TrimSpace(ovpnKeyPEM), "\n")
		ovpnKeySecretLine := ovpnKeyLines[1]
		profile := domain.ClientProfileIR{
			SchemaVersion: "1.0",
			ID:            "inspect-endpoints",
			Name:          "Inspect Endpoints",
			OwnerID:       "owner-1",
			Revision:      "1",
			Endpoints: []domain.ClientEndpoint{
				{
					ID:         "wg1",
					OwnerID:    "owner-1",
					Origin:     "imported",
					Name:       "WG Node",
					Connection: domain.Connection{Protocol: "wireguard", Host: "198.51.100.1", Port: 51820},
					WireGuard: &domain.WireGuardOptions{
						PrivateKey: wgPriv,
						Addresses:  []string{"10.0.0.2/32"},
						MTU:        1420,
						Peers: []domain.WireGuardPeer{{
							PublicKey:                  wgPub,
							PreSharedKey:               wgPSK,
							Endpoint:                   "198.51.100.1:51820",
							AllowedIPs:                 []string{"0.0.0.0/0"},
							PersistentKeepaliveSeconds: 25,
						}},
					},
				},
				{
					ID:      "ovpn1",
					OwnerID: "owner-1",
					Origin:  "imported",
					Name:    "OpenVPN TLS Node",
					Connection: domain.Connection{
						Protocol: "openvpn",
						Host:     "198.51.100.50",
						Port:     1194,
						Username: "ovpn-user",
						Password: "ovpn-secret-password",
					},
					OpenVPN: &domain.OpenVPNClientOptions{
						Mode:    "tls",
						Network: "udp",
						Address: []string{"10.8.0.2/24"},
						TLS: &domain.OpenVPNClientTLS{
							ServerName:        "vpn.example",
							PeerFingerprint:   []string{strings.Repeat("a", 64)},
							ClientCertificate: ovpnCertLines,
							ClientKey:         ovpnKeyLines,
							ControlWrap: &domain.OpenVPNControlWrap{
								Type: "tls_crypt",
								Key:  []string{"-----BEGIN OpenVPN Static key V1-----", "OVPN_CTRL_WRAP_SECRET", "-----END OpenVPN Static key V1-----"},
							},
						},
					},
				},
			},
			DefaultAction: domain.ActionRef{Kind: "direct"},
		}
		res, err := render.DefaultClients().Render(profile, sbTarget, render.NodesOnly)
		if err != nil {
			t.Fatalf("render failed: %v", err)
		}
		inspected, err := render.InspectNodesOnly(sbTarget, render.NodesOnly, res.Artifacts, res.NameAllocations)
		if err != nil {
			t.Fatalf("InspectNodesOnly failed: %v", err)
		}
		if len(inspected) != 2 {
			t.Fatalf("expected 2 inspected endpoints, got %d", len(inspected))
		}
		byID := map[string]render.InspectedNode{}
		for _, n := range inspected {
			byID[n.ID()] = n
		}
		wgSecrets := byID["wg1"].ProtectedStrings()
		if !slices.Contains(wgSecrets, wgPriv) || !slices.Contains(wgSecrets, wgPSK) {
			t.Fatalf("wireguard ProtectedStrings missing secrets: %#v", wgSecrets)
		}
		ovpnSecrets := byID["ovpn1"].ProtectedStrings()
		for _, want := range []string{"ovpn-secret-password", ovpnKeySecretLine, "OVPN_CTRL_WRAP_SECRET"} {
			if !slices.Contains(ovpnSecrets, want) {
				t.Fatalf("openvpn-client ProtectedStrings missing %q: %#v", want, ovpnSecrets)
			}
		}
	})

	t.Run("negative-rejections", func(t *testing.T) {
		allocs := map[string]domain.NameAllocation{"ep1": {OutputName: "ep1"}}
		cases := []struct {
			name string
			body string
		}{
			{
				name: "openvpn-tls-insecure",
				body: `{"endpoints":[{"type":"openvpn-client","tag":"ep1","server":"198.51.100.50","server_port":1194,"tls":{"server_name":"vpn.example","insecure":true}}]}`,
			},
			{
				name: "openvpn-unknown-top-field",
				body: `{"endpoints":[{"type":"openvpn-client","tag":"ep1","server":"198.51.100.50","server_port":1194,"extra_unknown":true}]}`,
			},
			{
				name: "openvpn-unknown-tls-field",
				body: `{"endpoints":[{"type":"openvpn-client","tag":"ep1","server":"198.51.100.50","server_port":1194,"tls":{"unknown_key":"val"}}]}`,
			},
			{
				name: "openvpn-bad-port-type",
				body: `{"endpoints":[{"type":"openvpn-client","tag":"ep1","server":"198.51.100.50","server_port":"1194"}]}`,
			},
			{
				name: "wireguard-unknown-top-field",
				body: `{"endpoints":[{"type":"wireguard","tag":"ep1","system":false,"address":["10.0.0.2/32"],"private_key":"` + wgPriv + `","peers":[{"public_key":"` + wgPub + `","address":"198.51.100.1","port":51820,"allowed_ips":["0.0.0.0/0"]}],"extra":1}]}`,
			},
			{
				name: "wireguard-unknown-peer-field",
				body: `{"endpoints":[{"type":"wireguard","tag":"ep1","system":false,"address":["10.0.0.2/32"],"private_key":"` + wgPriv + `","peers":[{"public_key":"` + wgPub + `","address":"198.51.100.1","port":51820,"allowed_ips":["0.0.0.0/0"],"evil":true}]}]}`,
			},
			{
				name: "wireguard-system-true",
				body: `{"endpoints":[{"type":"wireguard","tag":"ep1","system":true,"address":["10.0.0.2/32"],"private_key":"` + wgPriv + `","peers":[{"public_key":"` + wgPub + `","address":"198.51.100.1","port":51820,"allowed_ips":["0.0.0.0/0"]}]}]}`,
			},
			{
				name: "wireguard-bad-mtu-type",
				body: `{"endpoints":[{"type":"wireguard","tag":"ep1","system":false,"address":["10.0.0.2/32"],"private_key":"` + wgPriv + `","mtu":"1420","peers":[{"public_key":"` + wgPub + `","address":"198.51.100.1","port":51820,"allowed_ips":["0.0.0.0/0"]}]}]}`,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := render.InspectNodesOnly(sbTarget, render.NodesOnly, []domain.Artifact{{Path: "sing-box-nodes.json", Content: tc.body}}, allocs); err == nil {
					t.Fatalf("expected %s to be rejected by InspectNodesOnly", tc.name)
				}
			})
		}
	})
}

func bytesRepeat(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}
