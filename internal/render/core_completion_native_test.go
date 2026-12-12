package render_test

import (
	"os"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"strings"
	"testing"
)

func TestNativeCompletedProtocolOptions(t *testing.T) {
	targets := []nativeTarget{
		{render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, "mihomo", "ROUTEWEAVER_MIHOMO_BIN"},
		{render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, "sing-box", "ROUTEWEAVER_SINGBOX_BIN"},
		nativeManagedServerTargets()[0],
		nativeManagedServerTargets()[1],
	}
	for _, target := range targets {
		for _, kind := range []string{"xhttp", "hy2-hop", "hy2-gecko", "2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305", "ss2022-user-keys"} {
			if kind == "xhttp" && !target.isManaged() {
				continue
			}
			if kind == "xhttp" && target.AdapterID != render.ServerAdapterManagedXray {
				continue
			}
			if target.isManaged() && (kind == "hy2-hop" || kind == "hy2-gecko" || kind == "ss2022-user-keys") {
				continue
			}
			t.Run(target.kind+"/"+kind, func(t *testing.T) {
				if target.isManaged() && kind == "2022-blake3-chacha20-poly1305" {
					t.Skip("SS2022 ChaCha is not supported for per-user server authentication")
				}
				if os.Getenv(target.env) == "" {
					t.Skip("native validator not requested: " + target.env)
				}
				key := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
				if kind == "2022-blake3-aes-128-gcm" {
					key = "AAAAAAAAAAAAAAAAAAAAAA=="
				}
				c := domain.Connection{Protocol: "shadowsocks", Host: "127.0.0.1", Port: 18443, Method: kind, Password: key}
				if kind == "ss2022-user-keys" {
					c.Method = "2022-blake3-aes-256-gcm"
					c.Password += ":AQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
				}
				if kind == "xhttp" {
					c = domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 18443, UUID: "00000000-0000-4000-8000-000000000001", Transport: &domain.TransportOptions{Type: "xhttp", Path: "/proxy", Mode: "packet-up"}}
				}
				if kind == "hy2-hop" || kind == "hy2-gecko" {
					c = hysteria2Connection()
					obfs := &domain.ObfuscationOptions{Type: "salamander", Password: "synthetic-obfs"}
					if kind == "hy2-gecko" {
						obfs = &domain.ObfuscationOptions{Type: "gecko", Password: "synthetic-obfs", MinPacketSize: 600, MaxPacketSize: 1100}
					}
					c.Hysteria2 = &domain.Hysteria2Options{Obfs: obfs, UpMbps: 100, DownMbps: 200, ServerPorts: []string{"443", "10000:10010"}, HopIntervalSeconds: 30}
				}
				var artifacts []domain.Artifact
				if target.isManaged() {
					ir := serverIR(target.AdapterID, target.Version)
					ir.Programs[0].Listener.Connection = c
					if c.Protocol == "shadowsocks" {
						serverKey, userKey, _ := strings.Cut(c.Password, ":")
						if userKey == "" {
							userKey = "AQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
							if c.Method == "2022-blake3-aes-128-gcm" {
								userKey = "AQAAAAAAAAAAAAAAAAAAAA=="
							}
						}
						ir.Programs[0].Listener.Connection.Password = serverKey
						setTestListenerPrincipal(&ir.Programs[0], domain.PrincipalCredential{Password: userKey})
					}
					ir.Programs[0].Egress = nil
					ir.Programs[0].TLS = nil
					var err error
					artifacts, err = renderNativeServer(ir)
					if err != nil {
						t.Fatal(err)
					}
				} else {
					p := clientProfile()
					p.Endpoints = p.Endpoints[:1]
					p.Endpoints[0].Connection = c
					p.Groups = nil
					p.Rules = nil
					r, err := render.DefaultClients().Render(p, target.Target, render.FullConfig)
					if err != nil {
						t.Fatal(err)
					}
					artifacts = r.Artifacts
				}
				target.checkArtifacts(t, artifacts)
			})
		}
	}
}

func TestNativeUDPOverTCPOutboundConfiguration(t *testing.T) {
	for _, candidate := range nativeProtocolTargets()[:2] {
		t.Run(candidate.AdapterID+"/"+candidate.Version, func(t *testing.T) {
			profile := clientProfile()
			profile.Endpoints[1].Connection.UDPOverTCPVersion = 2
			v1 := profile.Endpoints[1]
			v1.ID, v1.Name = "uot-v1", "UoT v1"
			v1.Connection.UDPOverTCPVersion = 1
			profile.Endpoints = append(profile.Endpoints, v1)
			if candidate.AdapterID == "sing-box" {
				profile.Endpoints[0].Connection.UDPOverTCPVersion = 2
			}
			result, err := render.DefaultClients().Render(profile, candidate.Target, render.FullConfig)
			if err != nil {
				t.Fatal(err)
			}
			candidate.checkArtifacts(t, result.Artifacts)
		})
	}
}

func TestNativeSingBoxOutboundBrutal(t *testing.T) {
	target := nativeProtocolTargets()[1]
	t.Run(target.Version, func(t *testing.T) {
		profile := clientProfile()
		profile.Endpoints[1].Connection.Multiplex = &domain.OutboundMultiplexOptions{
			Enabled: true, Protocol: "h2mux",
			Brutal: &domain.TCPBrutalOptions{UpMbps: 50, DownMbps: 100},
		}
		result, err := render.DefaultClients().Render(profile, target.Target, render.FullConfig)
		if err != nil {
			t.Fatal(err)
		}
		target.checkArtifacts(t, result.Artifacts)
	})
}
