package domain

import "testing"

func TestTransportHeadersAreTypedAndRejectAmbiguity(t *testing.T) {
	base := Connection{Host: "proxy.example", Port: 443, Protocol: "vless", UUID: "00000000-0000-4000-8000-000000000001", Transport: &TransportOptions{Type: "ws", Path: "/proxy", Host: "cdn.example", Headers: map[string]string{"X-Client": "fixture"}}}
	if err := ValidateConnection(base); err != nil {
		t.Fatal(err)
	}
	for _, headers := range []map[string]string{{"Host": "ambiguous"}, {"X-Test": "one\r\nInjected: yes"}, {"X-Test": "a", "x-test": "b"}, {"Bad Header": "x"}} {
		c := base
		tr := *base.Transport
		tr.Headers = headers
		c.Transport = &tr
		if ValidateConnection(c) == nil {
			t.Fatal("unsafe headers accepted")
		}
	}
	c := base
	tr := *base.Transport
	tr.Type = "grpc"
	tr.Path = ""
	tr.Host = ""
	tr.Authority = "grpc.example"
	c.Transport = &tr
	if ValidateConnection(c) == nil {
		t.Fatal("HTTP headers accepted on grpc")
	}
	tr.Headers = nil
	if err := ValidateConnection(c); err != nil {
		t.Fatal(err)
	}
}

func TestFinalMaskVocabularyAndDirection(t *testing.T) {
	connection := Connection{Host: "proxy.example", Port: 443, Protocol: "vless", UUID: "00000000-0000-4000-8000-000000000001", TLS: &TLSOptions{Enabled: true, ServerName: "proxy.example"}, Transport: &TransportOptions{Type: "tcp", FinalMask: &FinalMaskOptions{TCP: []FinalMaskMask{{Type: "fragment", Settings: map[string]any{"interval": "10-20"}}}, UDP: []FinalMaskMask{{Type: "noise"}}, QUICParams: map[string]any{"congestion": "bbr"}}}}
	if err := ValidateConnection(connection); err != nil {
		t.Fatalf("valid Xray FinalMask rejected: %v", err)
	}
	endpoint := ClientEndpoint{Connection: connection}
	if err := ValidateClientEndpointConnection(endpoint); err != nil {
		t.Fatalf("valid outbound FinalMask rejected: %v", err)
	}
	endpoint.Connection.Transport.FinalMask.TCP[0].Type = "filter"
	if ValidateClientEndpointConnection(endpoint) == nil {
		t.Fatal("listener-only filter accepted on client endpoint")
	}
	endpoint.Connection.Transport.FinalMask.TCP[0].Type = "missing-mask"
	if ValidateConnection(endpoint.Connection) == nil {
		t.Fatal("unknown FinalMask mask accepted")
	}
}

func TestNewProtocolsRejectCrossProtocolAndLegacyOptions(t *testing.T) {
	base := Connection{Host: "proxy.example", Port: 443, Protocol: "vmess", UUID: "00000000-0000-4000-8000-000000000001", VMessSecurity: "auto"}
	if err := ValidateConnection(base); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Connection){func(c *Connection) { c.VMessSecurity = "unknown" }, func(c *Connection) { c.Flow = "xtls-rprx-vision" }, func(c *Connection) { c.Password = "wrong-auth" }, func(c *Connection) { c.Protocol = "vless" }} {
		c := base
		mutate(&c)
		if ValidateConnection(c) == nil {
			t.Fatal("cross-protocol field accepted")
		}
	}
	base.Protocol = "trojan"
	base.UUID = ""
	base.VMessSecurity = ""
	base.Password = "fixture"
	if ValidateConnection(base) == nil {
		t.Fatal("Trojan without TLS accepted")
	}
	base.TLS = &TLSOptions{Enabled: true}
	if err := ValidateConnection(base); err != nil {
		t.Fatal(err)
	}
}

func TestTransportHandshakeOwnedHeadersCannotBeOverridden(t *testing.T) {
	c := Connection{Host: "proxy.example", Port: 443, Protocol: "vless", UUID: "00000000-0000-4000-8000-000000000001", Transport: &TransportOptions{Type: "ws"}}
	for _, key := range []string{"Connection", "connection", "UPGRADE", "Sec-WebSocket-Key", "sec-websocket-version", "Sec-WebSocket-Extensions", "Content-Length", "transfer-encoding", "Trailer"} {
		c.Transport.Headers = map[string]string{key: "synthetic-value"}
		if ValidateConnection(c) == nil {
			t.Errorf("core-owned header accepted: %s", key)
		}
	}
	c.Transport.Headers = map[string]string{"Authorization": "Bearer synthetic-token", "Cookie": "fixture=1", "X-Client": "fixture", "Sec-WebSocket-Protocol": "rw-proxy"}
	if err := ValidateConnection(c); err != nil {
		t.Fatalf("legitimate request headers rejected: %v", err)
	}
}

func TestGRPCAuthorityRejectsMalformedHTTPAuthority(t *testing.T) {
	c := Connection{Host: "proxy.example", Port: 443, Protocol: "vless", UUID: "00000000-0000-4000-8000-000000000001", Transport: &TransportOptions{Type: "grpc", ServiceName: "service"}}
	for _, authority := range []string{"bad\x00host", "bad\r\nhost", "user@host", "host/path", "host?query", "host#fragment", "bad host"} {
		c.Transport.Authority = authority
		if ValidateConnection(c) == nil {
			t.Fatal("invalid authority accepted")
		}
	}
	for _, authority := range []string{"grpc.example", "grpc.example:443", "[::1]:443"} {
		c.Transport.Authority = authority
		if err := ValidateConnection(c); err != nil {
			t.Fatalf("authority rejected: %v", err)
		}
	}
}

func TestXHTTPOptionsValidation(t *testing.T) {
	c := Connection{Host: "proxy.example", Port: 443, Protocol: "vless", UUID: "00000000-0000-4000-8000-000000000001", Transport: &TransportOptions{Type: "xhttp", XHTTPPaddingBytes: &XHTTPRange{From: 100, To: 1000}}}
	if err := ValidateConnection(c); err != nil {
		t.Fatalf("valid XHTTP padding range rejected: %v", err)
	}
	for _, bounds := range []XHTTPRange{{From: -1, To: 10}, {From: 10, To: 9}, {From: 0, To: 1<<20 + 1}} {
		c.Transport.XHTTPPaddingBytes = &bounds
		if ValidateConnection(c) == nil {
			t.Fatalf("invalid XHTTP padding range accepted: %+v", bounds)
		}
	}
	c.Transport.XHTTPPaddingBytes = &XHTTPRange{From: 1, To: 1}
	c.Transport.Type = "tcp"
	if ValidateConnection(c) == nil {
		t.Fatal("XHTTP padding accepted on another transport")
	}
	c.Transport = &TransportOptions{Type: "xhttp", Mode: "packet-up", XHTTPUplinkHTTPMethod: "GET"}
	if err := ValidateConnection(c); err != nil {
		t.Fatalf("valid XHTTP uplink method rejected: %v", err)
	}
	c.Transport = &TransportOptions{Type: "xhttp", Mode: "stream-up", XHTTPUplinkHTTPMethod: "GET"}
	if ValidateConnection(c) == nil {
		t.Fatal("GET XHTTP uplink method accepted outside packet-up mode")
	}
	c.Transport = &TransportOptions{Type: "xhttp", XHTTPMaxEachPostBytes: &XHTTPRange{From: 1000, To: 2000}, XHTTPMinPostsIntervalMs: &XHTTPRange{From: 10, To: 30}, XHTTPStreamUpServerSecs: &XHTTPRange{From: 20, To: 80}, XHTTPMaxBufferedPosts: 20, XHTTPNoGRPCHeader: true, XHTTPNoSSEHeader: true}
	if err := ValidateConnection(c); err != nil {
		t.Fatalf("valid XHTTP flow control settings rejected: %v", err)
	}
	c.Transport.XHTTPMaxEachPostBytes = &XHTTPRange{From: 20, To: 10}
	if ValidateConnection(c) == nil {
		t.Fatal("inverted XHTTP range accepted")
	}
	c.Transport = &TransportOptions{Type: "ws", XHTTPNoSSEHeader: true}
	if ValidateConnection(c) == nil {
		t.Fatal("XHTTP-specific setting accepted on another transport")
	}
	c.Transport = &TransportOptions{Type: "xhttp", XHTTPMaxBufferedPosts: -1}
	if ValidateConnection(c) == nil {
		t.Fatal("negative XHTTP buffer limit accepted")
	}
	c.Transport = &TransportOptions{Type: "xhttp", XHTTPPaddingObfsMode: true, XHTTPPaddingKey: "x_padding", XHTTPPaddingHeader: "X-Padding", XHTTPPaddingPlacement: "queryInHeader", XHTTPPaddingMethod: "repeat-x", XHTTPServerMaxHeaderBytes: 16384}
	if err := ValidateConnection(c); err != nil {
		t.Fatalf("valid XHTTP padding obfuscation rejected: %v", err)
	}
	c.Transport.XHTTPPaddingObfsMode = false
	if ValidateConnection(c) == nil {
		t.Fatal("padding obfuscation options accepted while the mode is disabled")
	}
	c.Transport = &TransportOptions{Type: "xhttp", XHTTPPaddingObfsMode: true, XHTTPPaddingHeader: "Host"}
	if ValidateConnection(c) == nil {
		t.Fatal("core-owned Host header accepted as the XHTTP padding header")
	}
	c.Transport = &TransportOptions{Type: "xhttp", Mode: "packet-up", XHTTPSessionIDPlacement: "query", XHTTPSessionIDKey: "sid", XHTTPSessionIDTable: "Base62", XHTTPSessionIDLength: &XHTTPRange{From: 8, To: 16}, XHTTPSeqPlacement: "header", XHTTPSeqKey: "seq", XHTTPUplinkDataPlacement: "cookie", XHTTPUplinkDataKey: "up"}
	if err := ValidateConnection(c); err != nil {
		t.Fatalf("valid XHTTP session and placement settings rejected: %v", err)
	}
	c.Transport.XHTTPUplinkDataKey = ""
	c.Transport.XHTTPUplinkChunkSize = 4096
	c.Transport.Mode = "stream-up"
	if ValidateConnection(c) == nil {
		t.Fatal("uplink chunk size accepted outside packet-up mode")
	}
	c.Transport.Mode = "packet-up"
	if err := ValidateConnection(c); err != nil {
		t.Fatalf("valid packet-up chunk size rejected: %v", err)
	}
	c.Transport = &TransportOptions{Type: "xhttp"}
	for _, method := range []string{"GET\r\nINJECT", "THISMETHODISTOOLONG"} {
		c.Transport.XHTTPUplinkHTTPMethod = method
		if ValidateConnection(c) == nil {
			t.Fatalf("invalid XHTTP uplink method accepted: %q", method)
		}
	}
}
