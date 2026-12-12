package render_test

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
)

func TestClientShareLinksRefuseLossyOptionsAcrossEntireList(t *testing.T) {
	base := domain.Connection{Protocol: "vless", Host: "192.0.2.1", Port: 443,
		UUID: "00000000-0000-4000-8000-000000000001", TLS: &domain.TLSOptions{Enabled: true, ServerName: "proxy.example"}}
	profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{
		{ID: "a", Connection: base}, {ID: "b", Connection: base},
	}}
	names := map[string]string{"a": "First", "b": "Second"}
	if render.ClientShareLinks(profile, names) == "" {
		t.Fatal("expressible VLESS endpoints disabled share links")
	}
	profile.Endpoints[1].Connection.TLS = &domain.TLSOptions{Enabled: true, ECHConfig: "synthetic-unrepresentable"}
	if render.ClientShareLinks(profile, names) != "" {
		t.Fatal("unsupported TLS was silently removed or endpoint omitted")
	}
}

func TestShadowsocksHTTPPluginShareLinkRoundTrips(t *testing.T) {
	connection := domain.Connection{
		Protocol: "shadowsocks", Host: "proxy.example", Port: 443,
		Method: "aes-128-gcm", Password: "fixture-secret",
		ShadowsocksPlugin: &domain.ShadowsocksPluginOptions{Type: "obfs-local", Mode: "http", Host: "front.example"},
	}
	profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "ss", Name: "SS", Connection: connection}}}
	links := render.ClientShareLinks(profile, map[string]string{"ss": "SS"})
	if !strings.Contains(links, "plugin=obfs-local%3Bobfs%3Dhttp%3Bobfs-host%3Dfront.example") {
		t.Fatalf("SIP002 plugin settings missing from share link: %s", links)
	}
	result, err := importer.Parse(importer.Request{Data: []byte(links), Format: "uri-list", SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot"})
	if err != nil || !result.Complete || len(result.Snapshot.Endpoints) != 1 {
		t.Fatalf("plugin share link failed to import: %v", err)
	}
	if !reflect.DeepEqual(result.Snapshot.Endpoints[0].Connection, connection) {
		t.Fatalf("plugin settings changed on round trip: %#v", result.Snapshot.Endpoints[0].Connection)
	}
}

func TestVMessShareLinksPreserveTransportAndTLS(t *testing.T) {
	for _, transport := range []*domain.TransportOptions{
		{Type: "tcp"},
		{Type: "tcp", TCPHTTPHeader: true, TCPHTTPPath: "/fixture"},
		{Type: "ws", Host: "proxy.example", Path: "/connect"},
		{Type: "grpc", ServiceName: "Tunnel", Authority: "relay.example:443", GRPCMultiMode: true},
		{Type: "httpupgrade", Host: "proxy.example", Path: "/upgrade"},
		{Type: "xhttp", Host: "proxy.example", Path: "/split", Mode: "packet-up", Headers: map[string]string{"X-Client": "fixture"}, XHTTPPaddingBytes: &domain.XHTTPRange{From: 100, To: 1000}, XHTTPPaddingObfsMode: true, XHTTPPaddingKey: "x_padding", XHTTPPaddingHeader: "X-Padding", XHTTPPaddingPlacement: "cookie", XHTTPPaddingMethod: "tokenish", XHTTPUplinkHTTPMethod: "GET", XHTTPMaxEachPostBytes: &domain.XHTTPRange{From: 4096, To: 8192}, XHTTPMinPostsIntervalMs: &domain.XHTTPRange{From: 10, To: 30}, XHTTPNoGRPCHeader: true, XHTTPSessionIDPlacement: "query", XHTTPSessionIDKey: "sid", XHTTPSessionIDTable: "Base62", XHTTPSessionIDLength: &domain.XHTTPRange{From: 8, To: 16}, XHTTPSeqPlacement: "header", XHTTPSeqKey: "x-seq", XHTTPUplinkDataPlacement: "cookie", XHTTPUplinkDataKey: "up", XHTTPUplinkChunkSize: 4096},
	} {
		t.Run(transport.Type, func(t *testing.T) {
			connection := domain.Connection{
				Protocol: "vmess", Host: "2001:db8::10", Port: 443, UUID: "00000000-0000-4000-8000-000000000002",
				VMessSecurity: "auto", Transport: transport,
				TLS: &domain.TLSOptions{Enabled: true, ServerName: "proxy.example", ALPN: []string{"h2"}},
			}
			profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "node", Connection: connection}}}
			const name = "测试 VMess"
			names := map[string]string{"node": name}
			links := render.ClientShareLinks(profile, names)
			result, err := importer.Parse(importer.Request{
				Data: []byte(links), Format: "uri-list", SourceID: "node-source", OwnerID: "test-owner", SnapshotID: "test-snapshot",
			})
			if err != nil || !result.Complete || len(result.Snapshot.Endpoints) != 1 {
				t.Fatalf("cannot import VMess share link: %v", err)
			}
			got := result.Snapshot.Endpoints[0]
			if got.Name != name || !reflect.DeepEqual(got.Connection, connection) {
				t.Fatal("VMess share link altered the name or connection parameters")
			}
			if transport.TCPHTTPHeader {
				profile.Endpoints[0].Connection.Transport.TCPHTTPRequestHeaderValues = map[string][]string{"X-Fixture": {"one", "two"}}
				if render.ClientShareLinks(profile, names) != "" {
					t.Fatal("VMess share link silently omitted HTTP header candidates")
				}
				profile.Endpoints[0].Connection.Transport.TCPHTTPRequestHeaderValues = nil
			}

			if transport.Type == "xhttp" {
				transport.XHTTPMultiplex = &domain.XHTTPMultiplexOptions{KeepaliveSeconds: 15}
				if render.ClientShareLinks(profile, names) != "" {
					t.Fatal("VMess share link silently omitted XHTTP multiplex settings")
				}
				transport.XHTTPMultiplex = nil
			}

			if transport.Type == "grpc" {
				transport.GRPCKeepalive = &domain.GRPCKeepaliveOptions{IdleSeconds: 15}
				if render.ClientShareLinks(profile, names) != "" {
					t.Fatal("VMess share link silently omitted gRPC keepalive settings")
				}
				transport.GRPCKeepalive = nil
			}

			profile.Endpoints[0].Connection.TLS.ECHConfig = "unsupported"
			if render.ClientShareLinks(profile, names) != "" {
				t.Fatal("VMess share link silently omitted ECH")
			}
		})
	}
}

func TestXrayMASQUENodeExportReimportsWithoutLoss(t *testing.T) {
	connection := domain.Connection{
		Protocol: "masque", Host: "proxy.example", Port: 443,
		Username: "fixture-user", Password: "fixture-password",
		TLS: &domain.TLSOptions{Enabled: true, ServerName: "cover.example", ALPN: []string{"h3"}},
		Masque: &domain.MasqueOptions{
			Path: "/.well-known/masque/ip/{target}/{ipproto}/", Authority: "connect.example",
			RemoteDNS: []string{"1.1.1.1", "2606:4700:4700::1111"},
			Headers:   map[string]string{"User-Agent": "chrome", "X-Route": "fixture"},
		},
	}
	profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "masque", Name: "MASQUE exit", Connection: connection}}}
	body := render.XrayNodeConfigs(profile, map[string]string{"masque": "MASQUE exit"})
	if body == "" {
		t.Fatal("Xray MASQUE node list was not rendered")
	}
	result, err := importer.Parse(importer.Request{SourceID: "xray", OwnerID: "account", SnapshotID: "published", Format: "xray-nodes", Data: []byte(body)})
	if err != nil || len(result.Snapshot.Endpoints) != 1 {
		t.Fatalf("published Xray MASQUE nodes could not be reimported: %v", err)
	}
	if result.Snapshot.Endpoints[0].Name != "MASQUE exit" || !reflect.DeepEqual(result.Snapshot.Endpoints[0].Connection, connection) {
		t.Fatalf("MASQUE node changed on export/import: %+v", result.Snapshot.Endpoints[0].Connection)
	}
}

func TestModernShareLinksPreserveAuthenticationAndTLS(t *testing.T) {
	tls := &domain.TLSOptions{Enabled: true, ServerName: "proxy.example"}
	for _, connection := range []domain.Connection{
		{Protocol: "hysteria", Host: "2001:db8::10", Port: 443, Password: "synthetic:auth @",
			TLS: &domain.TLSOptions{Enabled: true, ServerName: "proxy.example", ALPN: []string{"h3"}},
			Hysteria: &domain.HysteriaOptions{UpMbps: 100, DownMbps: 500, Obfs: "secret obfs", Network: []string{"udp"},
				ServerPorts: []string{"443", "5000:6000"}, HopIntervalSeconds: 30}},
		{Protocol: "hysteria2", Host: "2001:db8::10", Port: 443, Password: "synthetic:auth @", TLS: tls,
			Hysteria2: &domain.Hysteria2Options{Obfs: &domain.ObfuscationOptions{Type: "salamander", Password: "synthetic obfs&"}}},
		{Protocol: "tuic", Host: "2001:db8::10", Port: 443, UUID: "00000000-0000-4000-8000-000000000003", Password: "synthetic:auth @",
			TLS:  &domain.TLSOptions{Enabled: true, ServerName: "proxy.example", ALPN: []string{"h3"}},
			TUIC: &domain.TUICOptions{CongestionControl: "bbr"}},
		{Protocol: "anytls", Host: "2001:db8::10", Port: 443, Password: "synthetic:auth @", TLS: tls},
		{Protocol: "naive", Host: "proxy.example", Port: 8443, Username: "fixture user", Password: "fixture:p@ss",
			TLS: &domain.TLSOptions{Enabled: true, ServerName: "proxy.example"}, NaiveQUIC: true,
			NaiveHeaders: map[string]string{"X-Route": "one", "X-User": "fixture"}},
	} {
		t.Run(connection.Protocol, func(t *testing.T) {
			profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "node", Connection: connection}}}
			const name = "测试 #节点"
			links := render.ClientShareLinks(profile, map[string]string{"node": name})
			result, err := importer.Parse(importer.Request{
				Data: []byte(links), Format: "uri-list", SourceID: "node-source", OwnerID: "test-owner", SnapshotID: "test-snapshot",
			})
			if err != nil || !result.Complete || len(result.Snapshot.Endpoints) != 1 {
				t.Fatalf("cannot import share link: %v", err)
			}
			got := result.Snapshot.Endpoints[0]
			if got.Name != name || !reflect.DeepEqual(got.Connection, connection) {
				t.Fatalf("share link altered the name or connection parameters: got=%#v want=%#v", got, connection)
			}
			updated := *connection.TLS
			updated.ECHConfig = "unsupported"
			profile.Endpoints[0].Connection.TLS = &updated
			if render.ClientShareLinks(profile, map[string]string{"node": name}) != "" {
				t.Fatal("share link silently omitted ECH")
			}
		})
	}
}

func TestShadowrocketShareLinksUseCompatibleShadowsocks2022Userinfo(t *testing.T) {
	key := base64.StdEncoding.EncodeToString([]byte{0xfb, 0xff, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	connection := domain.Connection{Protocol: "shadowsocks", Host: "proxy.example", Port: 443, Method: "2022-blake3-aes-128-gcm", Password: key}
	profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "node", Connection: connection}}}
	names := map[string]string{"node": "Test node"}
	standard := render.ClientShareLinks(profile, names)
	shadowrocket := render.ShadowrocketShareLinks(profile, names)
	if standard == shadowrocket || !strings.Contains(standard, "%2F") || strings.Contains(shadowrocket, "%2F") {
		t.Fatalf("standard SIP022 output changed: %q vs %q", standard, shadowrocket)
	}
	result, err := importer.Parse(importer.Request{Data: []byte(shadowrocket), Format: "uri-list", SourceID: "shadowrocket", OwnerID: "owner", SnapshotID: "snapshot"})
	if err != nil || !result.Complete || len(result.Snapshot.Endpoints) != 1 || !reflect.DeepEqual(result.Snapshot.Endpoints[0].Connection, connection) {
		t.Fatalf("Shadowrocket-compatible link did not round-trip: %v %#v", err, result.Snapshot.Endpoints)
	}
}

func TestNaiveShareLinksRefuseUnrepresentableOptions(t *testing.T) {
	connection := domain.Connection{Protocol: "naive", Host: "proxy.example", Port: 443, Username: "u", Password: "p",
		TLS: &domain.TLSOptions{Enabled: true, ServerName: "proxy.example"}}
	for name, mutate := range map[string]func(*domain.Connection){
		"custom-sni":      func(c *domain.Connection) { c.TLS.ServerName = "other.example" },
		"concurrency":     func(c *domain.Connection) { c.NaiveConcurrency = 2 },
		"receive-window":  func(c *domain.Connection) { c.NaiveReceiveWindow = 1024 },
		"quic-window":     func(c *domain.Connection) { c.NaiveQUICSessionReceiveWindow = 1024 },
		"quic-congestion": func(c *domain.Connection) { c.NaiveQUICCongestionControl = "bbr" },
		"ech":             func(c *domain.Connection) { c.TLS.ECHConfig = "unrepresentable" },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := connection
			candidate.TLS = func() *domain.TLSOptions { copy := *connection.TLS; return &copy }()
			mutate(&candidate)
			profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "node", Connection: candidate}}}
			if render.ClientShareLinks(profile, map[string]string{"node": "Node"}) != "" {
				t.Fatal("unrepresentable Naive option was dropped from share link")
			}
		})
	}
}

func TestHTTPShareLinksPreserveAuthenticationAndOptionalTLS(t *testing.T) {
	for _, connection := range []domain.Connection{
		{Protocol: "http", Host: "2001:db8::10", Port: 8080, Username: "user name", Password: "p@ss:/?"},
		{Protocol: "http", Host: "proxy.example", Port: 8443, Username: "alice", Password: "secret", TLS: &domain.TLSOptions{Enabled: true, ServerName: "tls.example"}},
	} {
		t.Run(connection.Host, func(t *testing.T) {
			profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "http-node", Connection: connection}}}
			links := render.ClientShareLinks(profile, map[string]string{"http-node": "HTTP proxy"})
			parsed, err := importer.Parse(importer.Request{Data: []byte(links), Format: "uri-list", SourceID: "http-source", OwnerID: "owner", SnapshotID: "snapshot"})
			if err != nil || !parsed.Complete || len(parsed.Snapshot.Endpoints) != 1 {
				t.Fatalf("share link did not re-import: %v", err)
			}
			if got := parsed.Snapshot.Endpoints[0].Connection; !reflect.DeepEqual(got, connection) {
				t.Fatalf("share link changed connection: got %#v, want %#v", got, connection)
			}
		})
	}
	if _, err := importer.Parse(importer.Request{Data: []byte("https://proxy.example:443/path#proxy"), Format: "uri-list", SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot"}); err == nil {
		t.Fatal("HTTPS proxy URI with an unsupported path was accepted")
	}
}

func TestVlessAndTrojanShareLinksPreserveXrayTransportFields(t *testing.T) {
	for _, protocol := range []string{"vless", "trojan"} {
		for _, transport := range []*domain.TransportOptions{
			{Type: "tcp", TCPHTTPHeader: true, TCPHTTPPath: "/fixture", FinalMask: &domain.FinalMaskOptions{TCP: []domain.FinalMaskMask{{Type: "fragment", Settings: map[string]any{"interval": "10-20"}}}, UDP: []domain.FinalMaskMask{{Type: "noise", Settings: map[string]any{"packet": "fixture"}}}, QUICParams: map[string]any{"congestion": "bbr"}}},
			{Type: "grpc", ServiceName: "Relay", Authority: "relay.example:443", GRPCMultiMode: true},
			{Type: "xhttp", Path: "/split", Host: "cdn.example", Mode: "packet-up", Headers: map[string]string{"X-Client": "fixture"}, XHTTPPaddingBytes: &domain.XHTTPRange{From: 100, To: 1000}, XHTTPPaddingObfsMode: true, XHTTPPaddingKey: "x_padding", XHTTPPaddingHeader: "X-Padding", XHTTPPaddingPlacement: "cookie", XHTTPPaddingMethod: "tokenish", XHTTPUplinkHTTPMethod: "GET", XHTTPMaxEachPostBytes: &domain.XHTTPRange{From: 4096, To: 8192}, XHTTPMinPostsIntervalMs: &domain.XHTTPRange{From: 10, To: 30}, XHTTPNoGRPCHeader: true, XHTTPSessionIDPlacement: "query", XHTTPSessionIDKey: "sid", XHTTPSessionIDTable: "Base62", XHTTPSessionIDLength: &domain.XHTTPRange{From: 8, To: 16}, XHTTPSeqPlacement: "header", XHTTPSeqKey: "x-seq", XHTTPUplinkDataPlacement: "cookie", XHTTPUplinkDataKey: "up", XHTTPUplinkChunkSize: 4096},
		} {
			t.Run(protocol+"/"+transport.Type, func(t *testing.T) {
				connection := domain.Connection{
					Protocol: protocol, Host: "proxy.example", Port: 443, Transport: transport,
					TLS: &domain.TLSOptions{Enabled: true, ServerName: "proxy.example"},
				}
				if protocol == "vless" {
					connection.UUID = "00000000-0000-4000-8000-000000000001"
				} else {
					connection.Password = "synthetic-credential"
				}
				profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "node", Connection: connection}}}
				names := map[string]string{"node": "Fixture"}
				links := render.ClientShareLinks(profile, names)
				result, err := importer.Parse(importer.Request{
					Data: []byte(links), Format: "uri-list", SourceID: "test-source", OwnerID: "test-owner", SnapshotID: "test-snapshot",
				})
				if err != nil || !result.Complete || len(result.Snapshot.Endpoints) != 1 ||
					!reflect.DeepEqual(result.Snapshot.Endpoints[0].Connection, connection) {
					t.Fatalf("transport did not round-trip: %v", err)
				}
			})
		}
	}
}

func TestXrayNodeImportPreservesGRPCKeepalive(t *testing.T) {
	connection := domain.Connection{
		Protocol: "vless", Host: "proxy.example", Port: 443, UUID: "00000000-0000-4000-8000-000000000007",
		TLS: &domain.TLSOptions{Enabled: true, ServerName: "proxy.example"},
		Transport: &domain.TransportOptions{
			Type: "grpc", ServiceName: "Relay", Authority: "relay.example:443", GRPCMultiMode: true,
			GRPCKeepalive: &domain.GRPCKeepaliveOptions{IdleSeconds: 30, TimeoutSeconds: 10, PermitWithoutStream: true},
			FinalMask:     &domain.FinalMaskOptions{TCP: []domain.FinalMaskMask{{Type: "sudoku", Settings: map[string]any{"password": "synthetic-secret"}}}},
		},
	}
	profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "node", Connection: connection}}}
	body := render.XrayNodeConfigs(profile, map[string]string{"node": "gRPC relay"})
	result, err := importer.Parse(importer.Request{
		Data: []byte(body), Format: "auto", SourceID: "test-source", OwnerID: "test-owner", SnapshotID: "test-snapshot",
	})
	if err != nil || !result.Complete || len(result.Snapshot.Endpoints) != 1 ||
		!reflect.DeepEqual(result.Snapshot.Endpoints[0].Connection, connection) {
		t.Fatalf("Xray gRPC configuration did not round-trip: %v", err)
	}
}

func TestXrayNodeImportPreservesXHTTPMultiplex(t *testing.T) {
	connection := domain.Connection{
		Protocol: "vless", Host: "proxy.example", Port: 443, UUID: "00000000-0000-4000-8000-000000000008",
		TLS: &domain.TLSOptions{Enabled: true, ServerName: "proxy.example"},
		Transport: &domain.TransportOptions{
			Type: "xhttp", Path: "/split", Host: "cdn.example", Mode: "packet-up",
			XHTTPPaddingBytes:       &domain.XHTTPRange{From: 100, To: 1000},
			XHTTPUplinkHTTPMethod:   "GET",
			Headers:                 map[string]string{"X-Client": "fixture"},
			XHTTPMaxEachPostBytes:   &domain.XHTTPRange{From: 4096, To: 8192},
			XHTTPMinPostsIntervalMs: &domain.XHTTPRange{From: 10, To: 30},
			XHTTPPaddingObfsMode:    true, XHTTPPaddingKey: "x_padding", XHTTPPaddingHeader: "X-Padding",
			XHTTPPaddingPlacement: "queryInHeader", XHTTPPaddingMethod: "repeat-x", XHTTPNoGRPCHeader: true,
			XHTTPSessionIDPlacement: "query", XHTTPSessionIDKey: "sid", XHTTPSessionIDTable: "Base62", XHTTPSessionIDLength: &domain.XHTTPRange{From: 8, To: 16},
			XHTTPSeqPlacement: "header", XHTTPSeqKey: "x-seq", XHTTPUplinkDataPlacement: "cookie", XHTTPUplinkDataKey: "up", XHTTPUplinkChunkSize: 4096,
			XHTTPMultiplex: &domain.XHTTPMultiplexOptions{
				MaxReuseTimes: 20, MaxReusableSeconds: 90, KeepaliveSeconds: 30,
				Ranges: map[string]domain.XHTTPMultiplexRange{"maxConcurrency": {Min: 4, Max: 8}, "maxRequests": {Min: 10, Max: 20}},
			},
		},
	}
	profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "node", Connection: connection}}}
	body := render.XrayNodeConfigs(profile, map[string]string{"node": "XHTTP relay"})
	request := importer.Request{Data: []byte(body), Format: "auto", SourceID: "test-source", OwnerID: "test-owner", SnapshotID: "test-snapshot"}
	legacy := strings.NewReplacer(`"network":"xhttp"`, `"network":"splithttp"`, `"xhttpSettings"`, `"splithttpSettings"`).Replace(body)
	if legacy == body {
		t.Fatal("Xray renderer did not emit XHTTP settings")
	}
	for _, input := range []string{body, legacy} {
		request.Data = []byte(input)
		result, err := importer.Parse(request)
		if err != nil || !result.Complete || len(result.Snapshot.Endpoints) != 1 ||
			!reflect.DeepEqual(result.Snapshot.Endpoints[0].Connection, connection) {
			t.Fatalf("Xray XHTTP configuration did not round-trip: %v", err)
		}
	}
	for _, replacements := range [][2]string{
		{`"maxConcurrency":"4-8"`, `"maxConcurrency":"8-4"`},
		{`"cMaxReuseTimes":20`, `"cMaxReuseTimes":null`},
		{`"cMaxReuseTimes":20`, `"unknown":20`},
		{`"hKeepAlivePeriod":30`, `"hKeepAlivePeriod":"15-30"`},
		{`"xhttpSettings":`, `"splithttpSettings":{},"xhttpSettings":`},
	} {
		request.Data = []byte(strings.Replace(body, replacements[0], replacements[1], 1))
		if _, err := importer.Parse(request); err == nil {
			t.Fatal("invalid or unsupported XMUX field was accepted")
		}
	}
}

func TestXrayNodeImportPreservesRawHTTPRequest(t *testing.T) {
	connection := domain.Connection{
		Protocol: "vmess", Host: "proxy.example", Port: 443, UUID: "00000000-0000-4000-8000-000000000009",
		VMessSecurity: "auto",
		Transport: &domain.TransportOptions{
			Type: "tcp", TCPHTTPHeader: true, TCPHTTPMethod: "POST", TCPHTTPPath: "/relay",
			TCPHTTPRequestHeaderValues: map[string][]string{"X-Fixture": {"one", "two"}},
		},
	}
	profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "node", Connection: connection}}}
	body := render.XrayNodeConfigs(profile, map[string]string{"node": "TCP Raw relay"})
	request := importer.Request{Data: []byte(body), Format: "auto", SourceID: "test-source", OwnerID: "test-owner", SnapshotID: "test-snapshot"}
	legacy := strings.NewReplacer(`"network":"raw"`, `"network":"tcp"`, `"rawSettings"`, `"tcpSettings"`).Replace(body)
	defaults := strings.NewReplacer(`"network":"tcp",`, "", `"security":"none",`, "").Replace(legacy)
	for _, input := range []string{body, legacy, defaults} {
		request.Data = []byte(input)
		result, err := importer.Parse(request)
		if err != nil || !result.Complete || len(result.Snapshot.Endpoints) != 1 ||
			!reflect.DeepEqual(result.Snapshot.Endpoints[0].Connection, connection) {
			t.Fatalf("Xray TCP Raw HTTP configuration did not round-trip: %v", err)
		}
	}
	for _, replacement := range [][2]string{
		{`"path":["/relay"]`, `"path":["/relay","/alternative"]`},
		{`"type":"http"`, `"type":"http","response":{"status":"200"}`},
		{`"rawSettings":`, `"tcpSettings":{},"rawSettings":`},
	} {
		request.Data = []byte(strings.Replace(body, replacement[0], replacement[1], 1))
		if _, err := importer.Parse(request); err == nil {
			t.Fatal("unsupported TCP Raw HTTP settings were silently dropped")
		}
	}
}

func TestXrayNodeImportPreservesWebSocketEarlyData(t *testing.T) {
	connection := domain.Connection{
		Protocol: "trojan", Host: "proxy.example", Port: 443, Password: "fixture-password",
		TLS: &domain.TLSOptions{Enabled: true, ServerName: "proxy.example"},
		Transport: &domain.TransportOptions{
			Type: "ws", Path: "/relay?channel=example", MaxEarlyData: 2048,
			EarlyDataHeaderName: "Sec-WebSocket-Protocol",
		},
	}
	profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "node", Connection: connection}}}
	names := map[string]string{"node": "WebSocket relay"}
	body := render.XrayNodeConfigs(profile, names)
	if !strings.Contains(body, "ed=2048") {
		t.Fatal("missing Xray WebSocket early data parameter")
	}
	result, err := importer.Parse(importer.Request{Data: []byte(body), SourceID: "test-source", OwnerID: "test-owner", SnapshotID: "test-snapshot"})
	if err != nil || !result.Complete || len(result.Snapshot.Endpoints) != 1 ||
		!reflect.DeepEqual(result.Snapshot.Endpoints[0].Connection, connection) {
		t.Fatalf("Xray WebSocket early data did not round-trip: %v", err)
	}
	connection.Transport.EarlyDataHeaderName = "X-Custom"
	if render.XrayNodeConfigs(profile, names) != "" {
		t.Fatal("custom early data header was accepted")
	}
}

func TestShareLinksPreserveWebSocketEarlyData(t *testing.T) {
	for _, protocol := range []string{"vless", "trojan", "vmess"} {
		connection := domain.Connection{
			Protocol: protocol, Host: "proxy.example", Port: 443,
			TLS: &domain.TLSOptions{Enabled: true},
			Transport: &domain.TransportOptions{Type: "ws", Path: "/relay?channel=example",
				MaxEarlyData: 2048, EarlyDataHeaderName: "Sec-WebSocket-Protocol"},
		}
		if protocol == "trojan" {
			connection.Password = "fixture-password"
		} else {
			connection.UUID = "00000000-0000-4000-8000-000000000007"
		}
		profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "node", Connection: connection}}}
		names := map[string]string{"node": "WebSocket relay"}
		body := render.ClientShareLinks(profile, names)
		got, err := importer.Parse(importer.Request{Data: []byte(body), SourceID: "source", OwnerID: "owner", SnapshotID: "snapshot"})
		if err != nil || len(got.Snapshot.Endpoints) != 1 || !reflect.DeepEqual(got.Snapshot.Endpoints[0].Connection, connection) {
			t.Fatalf("%s WebSocket early data did not round-trip: %v", protocol, err)
		}
		connection.Transport.EarlyDataHeaderName = "X-Custom"
		if render.ClientShareLinks(profile, names) != "" {
			t.Fatalf("%s emitted a share link with an unsupported early data header", protocol)
		}
	}
}

func TestVLESSShareLinksPreserveFallbackRuleClientParameters(t *testing.T) {
	connection := domain.Connection{
		Protocol: "vless", Host: "public.example", Port: 443, UUID: "00000000-0000-4000-8000-000000000001",
		TLS:       &domain.TLSOptions{Enabled: true, ServerName: "child.example", ALPN: []string{"http/1.1"}},
		Transport: &domain.TransportOptions{Type: "ws", Path: "/child"},
	}
	profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "child", Connection: connection}}}
	links := render.ClientShareLinks(profile, map[string]string{"child": "Child listener"})
	result, err := importer.Parse(importer.Request{
		Data: []byte(links), Format: "uri-list", SourceID: "fallback-source", OwnerID: "fallback-owner", SnapshotID: "fallback-snapshot",
	})
	if err != nil || !result.Complete || len(result.Snapshot.Endpoints) != 1 ||
		!reflect.DeepEqual(result.Snapshot.Endpoints[0].Connection, connection) {
		t.Fatalf("fallback rule client parameters did not survive share link import: %v", err)
	}
}

func TestNaiveShareLinkFailClosedOnUnprojectedFields(t *testing.T) {
	linkFor := func(c domain.Connection) string {
		profile := domain.ClientProfileIR{
			Endpoints: []domain.ClientEndpoint{{ID: "ep1", Name: "Naive", Connection: c}},
		}
		return render.ClientShareLinks(profile, map[string]string{"ep1": "Naive"})
	}
	base := domain.Connection{
		Protocol: "naive",
		Host:     "naive.example.com",
		Port:     443,
		Username: "user",
		Password: "secret",
		TLS:      &domain.TLSOptions{Enabled: true, ServerName: "naive.example.com"},
	}
	if got := linkFor(base); got == "" {
		t.Fatalf("expected valid naive share link")
	}
	withUoT := base
	withUoT.UDPOverTCPVersion = 2
	if got := linkFor(withUoT); got != "" {
		t.Fatalf("expected naive share link to fail closed with UDPOverTCPVersion, got %q", got)
	}
	withAdvTLS := base
	withAdvTLS.TLS = &domain.TLSOptions{Enabled: true, ServerName: "naive.example.com", Fragment: true}
	if got := linkFor(withAdvTLS); got != "" {
		t.Fatalf("expected naive share link to fail closed with TLS Fragment, got %q", got)
	}
}
