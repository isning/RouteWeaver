package render_test

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestSecurityHardeningRenderFixes(t *testing.T) {
	renderSingle := func(t *testing.T, id string, p domain.ServerProgram) []domain.Artifact {
		t.Helper()
		artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
			SchemaVersion:    "1.0",
			ID:               id,
			TopologyRevision: "r1",
			Programs:         []domain.ServerProgram{p},
		})
		if err != nil {
			t.Fatalf("Render %s failed: %v", id, err)
		}
		return artifacts
	}

	t.Run("singbox-server-principal-rules-precede-expanded-listener-rules", func(t *testing.T) {
		p := managedSingBoxProgram("vless")
		p.Rules = []domain.PolicyRule{
			{
				ID:     "r-deny",
				Match:  domain.MatchExpression{Op: "domain-suffix", Value: "blocked.example"},
				Action: domain.ActionRef{Kind: "reject"},
			},
			{
				ID: "r-principal",
				Match: domain.MatchExpression{
					Op: "and",
					Children: []domain.MatchExpression{
						{Op: "server-principal", Value: p.Principals[0].SubjectID},
						{Op: "domain-suffix", Value: "blocked.example"},
					},
				},
				Action: domain.ActionRef{Kind: "direct"},
			},
		}
		artifacts := renderSingle(t, "principal-order", p)
		var doc struct {
			Route struct {
				Rules []map[string]any `json:"rules"`
			} `json:"route"`
		}
		if err := json.Unmarshal([]byte(artifacts[0].Content), &doc); err != nil {
			t.Fatal(err)
		}
		principalIdx, rejectIdx := -1, -1
		for i, r := range doc.Route.Rules {
			raw, _ := json.Marshal(r)
			s := string(raw)
			if strings.Contains(s, p.Principals[0].SubjectID) && strings.Contains(s, "blocked.example") {
				if r["outbound"] == "rw-direct" && principalIdx < 0 {
					principalIdx = i
				}
				if r["action"] == "reject" && rejectIdx < 0 {
					rejectIdx = i
				}
			}
		}
		if principalIdx < 0 || rejectIdx < 0 || principalIdx >= rejectIdx {
			t.Fatalf("expected server-principal rule (%d) before expanded listener reject rule (%d)", principalIdx, rejectIdx)
		}
	})

	t.Run("openvpn-server-connector-rejects-node-local-paths-and-keeps-snake-case-resolver", func(t *testing.T) {
		p := managedSingBoxProgram("socks")
		disableCache := true
		validConn := domain.ServerConnector{
			ID:         "ovpn-egress",
			Connection: domain.Connection{Protocol: "openvpn", Host: "vpn.example", Port: 1194},
			OpenVPN: &domain.OpenVPNClientOptions{
				Mode: "tls",
				DomainResolver: &domain.OpenVPNDomainResolver{
					Server:       "rw-system-dns",
					DisableCache: &disableCache,
					ClientSubnet: "198.51.100.0/24",
				},
				TLS: &domain.OpenVPNClientTLS{
					PeerFingerprint: []string{strings.Repeat("a", 64)},
				},
			},
		}
		p.Connectors = []domain.ServerConnector{validConn}
		p.DefaultAction = domain.ActionRef{Kind: "direct"}
		p.Principals[0].Action = domain.ActionRef{Kind: "forward", Ref: "ovpn-egress"}
		artifacts := renderSingle(t, "ovpn-valid", p)
		if !strings.Contains(artifacts[0].Content, `"disable_cache": true`) || !strings.Contains(artifacts[0].Content, `"client_subnet": "198.51.100.0/24"`) {
			t.Fatalf("expected snake_case domain_resolver fields in rendered config: %s", artifacts[0].Content)
		}
		if strings.Contains(artifacts[0].Content, `"disableCache"`) || strings.Contains(artifacts[0].Content, `"clientSubnet"`) {
			t.Fatalf("found camelCase domain_resolver fields in rendered config: %s", artifacts[0].Content)
		}

		// Each *_path field must be rejected
		pathMutators := []struct {
			name   string
			mutate func(*domain.OpenVPNClientOptions)
		}{
			{"CertificatePath", func(o *domain.OpenVPNClientOptions) { o.TLS.CertificatePath = "/etc/ca.pem" }},
			{"ClientCertificatePath", func(o *domain.OpenVPNClientOptions) {
				o.TLS.ClientCertificatePath = "/etc/c.pem"
				o.TLS.ClientKeyPath = "/etc/k.pem"
			}},
			{"CRLPath", func(o *domain.OpenVPNClientOptions) { o.TLS.CRLPath = "/etc/crl.pem" }},
			{"ControlWrap.KeyPath", func(o *domain.OpenVPNClientOptions) {
				o.TLS.ControlWrap = &domain.OpenVPNControlWrap{Type: "tls_crypt", KeyPath: "/etc/ta.key"}
			}},
			{"StaticKeyPath", func(o *domain.OpenVPNClientOptions) {
				o.Mode = "static_key"
				o.TLS = nil
				o.StaticKeyPath = "/etc/static.key"
			}},
			{"ProtectPath", func(o *domain.OpenVPNClientOptions) { o.ProtectPath = "/var/run/protect.sock" }},
		}
		for _, tc := range pathMutators {
			t.Run(tc.name, func(t *testing.T) {
				opts := *validConn.OpenVPN
				tlsCopy := *validConn.OpenVPN.TLS
				opts.TLS = &tlsCopy
				tc.mutate(&opts)
				pBad := managedSingBoxProgram("socks")
				pBad.Connectors = []domain.ServerConnector{{ID: "ovpn-bad", Connection: validConn.Connection, OpenVPN: &opts}}
				if _, err := (render.ManagedSingBoxServer{}).RenderServer(pBad); err == nil {
					t.Fatalf("expected rejection for OpenVPN %s", tc.name)
				}
			})
		}
	})

	t.Run("server-native-singbox-blocks-allow-insecure-crypto-services-and-listening-endpoints", func(t *testing.T) {
		mkInstance := func(content string) domain.CoreInstance {
			return domain.CoreInstance{
				ID:        "core-m",
				HostID:    "host-1",
				AdapterID: render.ServerAdapterManagedSingBox,
				Version:   render.ManagedSingBoxVersion,
				NativeOverride: &domain.NativeServerOverride{
					SchemaVersion: "1",
					RuleMode:      "prepend",
					Content:       content,
				},
			}
		}
		wgKey := base64.StdEncoding.EncodeToString(make([]byte, 32))
		for _, tc := range []struct {
			name    string
			content string
		}{
			{
				"allow_insecure_crypto",
				`{"endpoints":[{"type":"openconnect","tag":"oc1","server":"https://vpn.example/remote","allow_insecure_crypto":true}]}`,
			},
			{
				"services-rejected",
				`{"services":[{"type":"derp","tag":"derp1","listen":"0.0.0.0","listen_port":8443}]}`,
			},
			{
				"openvpn-server-endpoint-rejected",
				`{"endpoints":[{"type":"openvpn-server","tag":"ovpn-srv","listen":"0.0.0.0","listen_port":1194}]}`,
			},
			{
				"wireguard-listen-port-rejected",
				`{"endpoints":[{"type":"wireguard","tag":"wg-in","listen_port":51820,"address":["10.9.0.2/32"],"private_key":"` + wgKey + `","peers":[{"address":"198.51.100.50","port":51820,"public_key":"` + wgKey + `","allowed_ips":["10.9.0.0/24"]}]}]}`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if err := render.ValidateCoreSettings(mkInstance(tc.content)); err == nil {
					t.Fatalf("expected ValidateCoreSettings to reject %s", tc.name)
				}
			})
		}
	})

	t.Run("multi-listener-supports-openconnect-tailscale-and-hysteria-udp", func(t *testing.T) {
		p1 := managedSingBoxProgram("socks")
		p1.Listener.ID = "entry-a"
		p1.Listener.Connection.Port = 19101
		p1.Connectors = []domain.ServerConnector{
			{ID: "c-oc", Connection: domain.Connection{Protocol: "openconnect", Host: "vpn.example", Port: 443}, OpenConnect: &domain.OpenConnectOptions{Server: "https://vpn.example/remote", Username: "u", Password: "p"}},
			{ID: "c-ts", Connection: domain.Connection{Protocol: "tailscale"}, Tailscale: &domain.TailscaleEndpointOptions{AuthKey: "tskey-auth-fixture-never-valid", Hostname: "rw-egress"}},
		}
		p1.DefaultAction = domain.ActionRef{Kind: "direct"}
		p1.Principals[0].Action = domain.ActionRef{Kind: "forward", Ref: "c-oc"}
		p1.Principals[1].Action = domain.ActionRef{Kind: "forward", Ref: "c-ts"}

		p2 := managedSingBoxProgram("socks")
		p2.Listener.ID = "entry-b"
		p2.Listener.Connection.Port = 19102
		p2.Principals[0].SubjectID = "sub_carol_opaque"
		p2.Principals[0].AccountID = "carol"
		p2.Principals[0].Credential = domain.PrincipalCredential{Username: "sub_carol_opaque", Password: "p1"}
		p2.Principals[1].SubjectID = "sub_dave_opaque"
		p2.Principals[1].AccountID = "dave"
		p2.Principals[1].Credential = domain.PrincipalCredential{Username: "sub_dave_opaque", Password: "p2"}
		p2.Connectors = p1.Connectors
		p2.DefaultAction = domain.ActionRef{Kind: "direct"}
		p2.Principals[0].Action = domain.ActionRef{Kind: "forward", Ref: "c-oc"}
		p2.Principals[1].Action = domain.ActionRef{Kind: "forward", Ref: "c-ts"}

		artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
			SchemaVersion:    "1.0",
			ID:               "multi-oc-ts",
			TopologyRevision: "r1",
			Programs:         []domain.ServerProgram{p1, p2},
		})
		if err != nil {
			t.Fatalf("multi-listener render with openconnect+tailscale failed: %v", err)
		}
		if !strings.Contains(artifacts[0].Content, `"rw-openconnect-c-oc"`) || !strings.Contains(artifacts[0].Content, `"rw-tailscale-c-ts"`) {
			t.Fatalf("expected scoped openconnect and tailscale tags in %s", artifacts[0].Content)
		}

		// Hysteria (UDP) + VLESS TCP on same port do not overlap; two Hysteria (UDP) on same port do overlap
		hy := managedSingBoxProgram("hysteria")
		hy.Listener.Connection.Port = 19200
		vlessTCP := managedSingBoxProgram("vless")
		vlessTCP.Listener.Connection.Port = 19200
		if render.ServerListenerBindingsOverlap(hy, vlessTCP) {
			t.Fatal("expected Hysteria (UDP) and VLESS (TCP) on same port not to overlap")
		}
		hy2 := managedSingBoxProgram("hysteria2")
		hy2.Listener.Connection.Port = 19200
		if !render.ServerListenerBindingsOverlap(hy, hy2) {
			t.Fatal("expected Hysteria (UDP) and Hysteria2 (UDP) on same port to overlap")
		}
	})

	t.Run("inspect-full-config-secrets-includes-singbox-endpoints", func(t *testing.T) {
		wgPriv := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
		wgPub := base64.StdEncoding.EncodeToString([]byte("fedcba9876543210fedcba9876543210"))
		p := clientProfile()
		ep := p.Endpoints[0]
		ep.ID = "wg1"
		ep.Name = "wg-home"
		ep.Connection = domain.Connection{
			Protocol: "wireguard",
			Host:     "198.51.100.10",
			Port:     51820,
		}
		ep.WireGuard = &domain.WireGuardOptions{
			Addresses:  []string{"10.0.0.2/32"},
			PrivateKey: wgPriv,
			Peers: []domain.WireGuardPeer{
				{
					PublicKey:    wgPub,
					Endpoint:     "198.51.100.10:51820",
					AllowedIPs:   []string{"0.0.0.0/0"},
					PreSharedKey: wgPub,
				},
			},
		}
		p.Endpoints = []domain.ClientEndpoint{ep}
		p.Groups = nil
		p.Rules = nil
		p.DefaultAction = domain.ActionRef{Kind: "endpoint", Ref: "wg1"}
		target := render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}
		res, err := render.DefaultClients().Render(p, target, render.FullConfig)
		if err != nil {
			t.Fatalf("Render full config with wireguard failed: %v", err)
		}
		secrets, err := render.InspectFullConfigSecrets(target, res.Artifacts, res.NameAllocations)
		if err != nil {
			t.Fatalf("InspectFullConfigSecrets failed: %v", err)
		}
		foundPriv := false
		for _, s := range secrets {
			if s == wgPriv {
				foundPriv = true
			}
		}
		if !foundPriv {
			t.Fatalf("expected WireGuard private key in inspected secrets, got %#v", secrets)
		}
	})

	t.Run("mihomo-dns-resource-validates-comma-separated-tokens", func(t *testing.T) {
		for _, content := range []string{
			`{"dns":{"enable":true,"nameserver":["https://1.1.1.1/dns-query"],"nameserver-policy":{"example.com, geosite:cn":["1.1.1.1"]}}}`,
			`{"dns":{"enable":true,"nameserver":["https://1.1.1.1/dns-query"],"nameserver-policy":{"example.com, rule-set:foreign":["1.1.1.1"]}}}`,
		} {
			p := clientProfile()
			p.NativeOverride = &domain.NativeClientOverride{
				Namespace:     "routeweaver/native-client",
				Target:        domain.NativeClientTarget{AdapterID: "mihomo", Version: render.MihomoVersion},
				Format:        "json",
				SchemaVersion: "1",
				RuleMode:      "prepend",
				Content:       content,
			}
			if _, err := render.DefaultClients().Render(p, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig); err == nil {
				t.Fatalf("expected Mihomo DNS override rejection for %s", content)
			}
		}
	})

	t.Run("snell-with-zero-principals-is-inactive-on-singbox", func(t *testing.T) {
		active := managedSingBoxProgram("vless")
		active.Listener.ID = "entry-active"
		active.Listener.Connection.Port = 19301
		inactiveSnell := managedSingBoxProgram("snell")
		inactiveSnell.Listener.ID = "entry-snell-inactive"
		inactiveSnell.Listener.Connection.Port = 19302
		inactiveSnell.Principals = nil
		artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
			SchemaVersion:    "1.0",
			ID:               "snell-inactive",
			TopologyRevision: "r1",
			Programs:         []domain.ServerProgram{active, inactiveSnell},
		})
		if err != nil {
			t.Fatalf("Render multi-listener with inactive snell failed: %v", err)
		}
		var doc struct {
			Inbounds []map[string]any `json:"inbounds"`
		}
		if err := json.Unmarshal([]byte(artifacts[0].Content), &doc); err != nil {
			t.Fatal(err)
		}
		if len(doc.Inbounds) != 1 || doc.Inbounds[0]["tag"] != "entry-active" {
			t.Fatalf("expected only active inbound, got %#v", doc.Inbounds)
		}
	})

	t.Run("openvpn-profile-rejects-auth-user-pass-tag-breakout", func(t *testing.T) {
		base := domain.ClientEndpoint{
			ID:   "ovpn-cred",
			Name: "ovpn-cred",
			Connection: domain.Connection{
				Protocol: "openvpn",
				Host:     "vpn.example",
				Port:     1194,
				Username: "alice",
				Password: "secret",
			},
			OpenVPN: &domain.OpenVPNClientOptions{
				Mode: "tls",
				TLS: &domain.OpenVPNClientTLS{
					PeerFingerprint: []string{strings.Repeat("a", 64)},
				},
			},
		}
		artifact, err := render.RenderOpenVPNClientProfile(base)
		if err != nil {
			t.Fatalf("expected valid OpenVPN profile to render, got %v", err)
		}
		if !strings.Contains(artifact.Content, "auth-user-pass\n<auth-user-pass>\nalice\nsecret\n</auth-user-pass>\n") {
			t.Fatalf("expected inline auth-user-pass block, got:\n%s", artifact.Content)
		}
		for _, tc := range []struct {
			name string
			user string
			pass string
		}{
			{"password-close-tag", "alice", "</auth-user-pass>"},
			{"password-close-tag-upper", "alice", "</AUTH-USER-PASS>"},
			{"password-close-tag-spaces", "alice", "  </auth-user-pass>  "},
			{"username-close-tag", "</auth-user-pass>", "secret"},
			{"username-close-tag-upper", "</AUTH-USER-PASS>", "secret"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ep := base
				ep.Connection.Username = tc.user
				ep.Connection.Password = tc.pass
				if _, err := render.RenderOpenVPNClientProfile(ep); err == nil {
					t.Fatalf("expected RenderOpenVPNClientProfile to reject %s", tc.name)
				}
			})
		}
	})

	t.Run("server-native-singbox-rejects-host-file-and-executable-paths", func(t *testing.T) {
		mkInstance := func(content string) domain.CoreInstance {
			return domain.CoreInstance{
				ID:        "core-m",
				HostID:    "host-1",
				AdapterID: render.ServerAdapterManagedSingBox,
				Version:   render.ManagedSingBoxVersion,
				NativeOverride: &domain.NativeServerOverride{
					SchemaVersion: "1",
					RuleMode:      "prepend",
					Content:       content,
				},
			}
		}
		wgKey := base64.StdEncoding.EncodeToString(make([]byte, 32))
		for _, tc := range []struct {
			name    string
			content string
		}{
			{
				"endpoint-protect-path",
				`{"endpoints":[{"type":"wireguard","tag":"wg1","address":["10.0.0.2/32"],"private_key":"` + wgKey + `","protect_path":"/var/run/protect.sock","peers":[{"address":"198.51.100.1","port":51820,"public_key":"` + wgKey + `","allowed_ips":["0.0.0.0/0"]}]}]}`,
			},
			{
				"endpoint-static-key-path",
				`{"endpoints":[{"type":"openvpn-client","tag":"ov1","server":"vpn.example","server_port":1194,"static_key_path":"/etc/openvpn/static.key"}]}`,
			},
			{
				"endpoint-tls-certificate-path",
				`{"endpoints":[{"type":"openconnect","tag":"oc1","server":"https://vpn.example/remote","tls":{"enabled":true,"certificate_path":"/etc/ssl/ca.pem"}}]}`,
			},
			{
				"outbound-private-key-path",
				`{"outbounds":[{"type":"ssh","tag":"ssh1","server":"ssh.example","server_port":22,"user":"u","private_key_path":"/root/.ssh/id_ed25519"}]}`,
			},
			{
				"outbound-executable-path",
				`{"outbounds":[{"type":"tor","tag":"tor1","executable_path":"/bin/sh"}]}`,
			},
			{
				"wrapper-path",
				`{"outbounds":[{"type":"direct","tag":"d1","wrapper_path":"/usr/local/bin/evil"}]}`,
			},
			{
				"route-process-path",
				`{"route":{"rules":[{"process_path":["/usr/bin/curl"],"outbound":"rw-direct"}]}}`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if err := render.ValidateCoreSettings(mkInstance(tc.content)); err == nil {
					t.Fatalf("expected managed sing-box override rejection for %s", tc.name)
				}
			})
		}
		// Allowed: non-host-path keys like WebSocket transport "path" and tcp_multi_path: false.
		allowed := `{"outbounds":[{"type":"vless","tag":"v1","server":"edge.example","server_port":443,"uuid":"11111111-1111-1111-1111-111111111111","tcp_multi_path":false,"transport":{"type":"ws","path":"/ws"}}]}`
		if err := render.ValidateCoreSettings(mkInstance(allowed)); err != nil {
			t.Fatalf("expected ws transport path and tcp_multi_path=false to pass, got %v", err)
		}
	})
}
