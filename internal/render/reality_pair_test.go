package render_test

import (
	"crypto/ecdh"
	"encoding/base64"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"strings"
	"testing"
)

func TestServerRealityClientParametersMatchServerMaterial(t *testing.T) {
	for _, target := range []struct{ adapter, version string }{{render.ServerAdapterManagedXray, render.ManagedXrayVersion}, {render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion}} {
		t.Run(target.adapter, func(t *testing.T) {
			raw := make([]byte, 32)
			for i := range raw {
				raw[i] = byte(i)
			}
			key, err := ecdh.X25519().NewPrivateKey(raw)
			if err != nil {
				t.Fatal(err)
			}
			cases := []struct {
				name   string
				change func(*domain.ServerProgram)
				valid  bool
			}{
				{"matching", func(p *domain.ServerProgram) {
					p.TLS.Reality.MaxTimeDifferenceMS = 60500
				}, true},
				{"negative time difference", func(p *domain.ServerProgram) {
					p.TLS.Reality.MaxTimeDifferenceMS = -1
				}, false},
				{"empty short ID", func(p *domain.ServerProgram) {
					p.Listener.Connection.TLS.Reality.ShortID = ""
					p.TLS.Reality.ShortIDs = []string{""}
				}, true},
				{"wildcard does not authorize concrete SNI", func(p *domain.ServerProgram) { p.TLS.Reality.ServerNames = []string{"*.com"} }, false},
				{"client REALITY with certificate server", func(p *domain.ServerProgram) {
					p.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem"}
				}, false},
				{"short ID hexadecimal case and padding", func(p *domain.ServerProgram) { p.Listener.Connection.TLS.Reality.ShortID = "AB00" }, true},
				{"missing client reality", func(p *domain.ServerProgram) { p.Listener.Connection.TLS.Reality = nil }, false},
				{"wrong public key", func(p *domain.ServerProgram) {
					p.Listener.Connection.TLS.Reality.PublicKey = base64.RawURLEncoding.EncodeToString(make([]byte, 32))
				}, false},
				{"wrong short ID", func(p *domain.ServerProgram) { p.Listener.Connection.TLS.Reality.ShortID = "ac" }, false},
				{"wrong server name", func(p *domain.ServerProgram) { p.Listener.Connection.TLS.ServerName = "other.example.com" }, false},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					ir := serverIR(target.adapter, target.version)
					p := &ir.Programs[0]
					p.Listener.Connection = domain.Connection{Host: "127.0.0.1", Port: 18443, Protocol: "vless", UUID: "00000000-0000-4000-8000-000000000001", TLS: &domain.TLSOptions{Enabled: true, ServerName: "example.com", Fingerprint: "chrome", Reality: &domain.RealityOptions{PublicKey: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), ShortID: "ab"}}}
					setTestListenerPrincipal(p, domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"})
					p.TLS = &domain.ServerTLSOptions{Reality: &domain.ServerRealityOptions{PrivateKey: base64.RawURLEncoding.EncodeToString(raw), HandshakeServer: "example.com", HandshakePort: 443, ServerNames: []string{"example.com"}, ShortIDs: []string{"ab"}}}
					tc.change(p)
					artifacts, err := render.DefaultServers().Render(ir)
					if (err == nil) != tc.valid {
						t.Fatalf("valid=%v, got error %v", tc.valid, err)
					}
					if tc.name == "matching" {
						field := `"maxTimeDiff": 60500`
						if target.adapter == render.ServerAdapterManagedSingBox {
							field = `"max_time_difference": "60500ms"`
						}
						if !strings.Contains(artifacts[0].Content, field) {
							t.Fatalf("missing REALITY clock tolerance %s", field)
						}
					}
				})
			}
		})
	}
}

func TestNativeServerRealityClockTolerance(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		t.Run(target.Version, func(t *testing.T) {
			raw := make([]byte, 32)
			raw[0] = 1
			key, err := ecdh.X25519().NewPrivateKey(raw)
			if err != nil {
				t.Fatal(err)
			}
			ir := serverIR(target.AdapterID, target.Version)
			program := &ir.Programs[0]
			program.Listener.Connection = domain.Connection{
				Host: "127.0.0.1", Port: 18443, Protocol: "vless",
				UUID: "00000000-0000-4000-8000-000000000001",
				TLS: &domain.TLSOptions{
					Enabled: true, ServerName: "example.com", Fingerprint: "chrome",
					Reality: &domain.RealityOptions{
						PublicKey: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), ShortID: "ab",
					},
				},
			}
			program.TLS = &domain.ServerTLSOptions{Reality: &domain.ServerRealityOptions{
				PrivateKey:      base64.RawURLEncoding.EncodeToString(raw),
				HandshakeServer: "example.com", HandshakePort: 443,
				ServerNames: []string{"example.com"}, ShortIDs: []string{"ab"},
				MaxTimeDifferenceMS: 60500,
			}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			target.checkArtifacts(t, artifacts)
		})
	}
}

func TestNativeXrayXHTTPReality(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID != render.ServerAdapterManagedXray {
			continue
		}
		for _, mode := range []string{"auto", "stream-one", "stream-up", "packet-up"} {
			t.Run(target.Version+"/"+mode, func(t *testing.T) {
				raw := make([]byte, 32)
				raw[0] = 1
				key, err := ecdh.X25519().NewPrivateKey(raw)
				if err != nil {
					t.Fatal(err)
				}
				ir := serverIR(target.AdapterID, target.Version)
				p := &ir.Programs[0]
				p.Listener.Connection = domain.Connection{Host: "127.0.0.1", Port: 18443, Protocol: "vless", UUID: "00000000-0000-4000-8000-000000000001", Transport: &domain.TransportOptions{
					Type: "xhttp", Path: "/proxy", Mode: mode,
					XHTTPPaddingBytes:    &domain.XHTTPRange{From: 100, To: 1000},
					XHTTPPaddingObfsMode: true, XHTTPPaddingKey: "x_padding", XHTTPPaddingHeader: "X-Padding",
					XHTTPPaddingPlacement: "queryInHeader", XHTTPPaddingMethod: "repeat-x", XHTTPServerMaxHeaderBytes: 16384,
					XHTTPSessionIDPlacement: "query", XHTTPSessionIDKey: "sid", XHTTPSessionIDTable: "Base62", XHTTPSessionIDLength: &domain.XHTTPRange{From: 8, To: 16},
					XHTTPSeqPlacement: "header", XHTTPSeqKey: "x-seq", XHTTPUplinkDataPlacement: "auto",
					XHTTPMaxEachPostBytes: &domain.XHTTPRange{From: 4096, To: 8192}, XHTTPMinPostsIntervalMs: &domain.XHTTPRange{From: 10, To: 30},
					XHTTPStreamUpServerSecs: &domain.XHTTPRange{From: 20, To: 80}, XHTTPMaxBufferedPosts: 24,
					XHTTPNoGRPCHeader: true, XHTTPNoSSEHeader: true,
				}, TLS: &domain.TLSOptions{Enabled: true, ServerName: "example.com", Fingerprint: "chrome", Reality: &domain.RealityOptions{PublicKey: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), ShortID: "ab"}}}
				if mode == "packet-up" {
					p.Listener.Connection.Transport.XHTTPUplinkDataPlacement = "cookie"
					p.Listener.Connection.Transport.XHTTPUplinkDataKey = "up"
				}
				p.TLS = &domain.ServerTLSOptions{Reality: &domain.ServerRealityOptions{PrivateKey: base64.RawURLEncoding.EncodeToString(raw), HandshakeServer: "example.com", HandshakePort: 443, ServerNames: []string{"example.com"}, ShortIDs: []string{"ab"}}}
				outbound := p.Listener.Connection
				outbound.Port++
				outboundTransport := *outbound.Transport
				outboundTransport.Headers = map[string]string{"X-RouteWeaver-Test": "fixture"}
				outboundTransport.XHTTPServerMaxHeaderBytes = 0
				if mode == "packet-up" {
					outboundTransport.XHTTPUplinkHTTPMethod = "GET"
					outboundTransport.XHTTPUplinkChunkSize = 4096
					outboundTransport.XHTTPUplinkDataPlacement = "cookie"
				}
				outboundTransport.XHTTPStreamUpServerSecs = nil
				outboundTransport.XHTTPMaxBufferedPosts = 0
				outboundTransport.XHTTPNoSSEHeader = false
				outbound.Transport = &outboundTransport
				if target.Version == render.ManagedXrayVersion {
					transport := *outbound.Transport
					transport.XHTTPMultiplex = &domain.XHTTPMultiplexOptions{
						MaxConnections: 3, MaxReuseTimes: 20,
						Ranges:             map[string]domain.XHTTPMultiplexRange{"maxRequests": {Min: 600, Max: 900}},
						MaxReusableSeconds: 1800, KeepaliveSeconds: 30,
					}
					outbound.Transport = &transport
				}
				p.Egress = []domain.Connection{outbound}
				artifacts, err := renderNativeServer(ir)
				if err != nil {
					t.Fatal(err)
				}
				target.checkArtifacts(t, artifacts)
			})
		}
	}
}
