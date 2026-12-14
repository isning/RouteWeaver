package httpapi_test

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
)

func TestOutputShareLinksFreezeReviewedNodesAndRespectRotation(t *testing.T) {
	tls := &domain.TLSOptions{Enabled: true, ServerName: "proxy.example"}
	for _, connection := range []domain.Connection{
		{Protocol: "vless", Host: "192.0.2.17", Port: 443, UUID: "00000000-0000-4000-8000-000000000004", TLS: tls},
		{Protocol: "vless", Host: "192.0.2.17", Port: 443, UUID: "00000000-0000-4000-8000-000000000010",
			TLS: &domain.TLSOptions{Enabled: true, ServerName: "proxy.example", Fingerprint: "chrome",
				Reality: &domain.RealityOptions{PublicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", ShortID: "0123456789abcdef"}}},
		{Protocol: "trojan", Host: "192.0.2.17", Port: 443, Password: "synthetic-test-only", TLS: tls},
		{Protocol: "trojan", Host: "192.0.2.17", Port: 443, Password: "synthetic-test-only", TLS: tls,
			Transport: &domain.TransportOptions{Type: "ws", Path: "/trojan?channel=example",
				MaxEarlyData: 1024, EarlyDataHeaderName: "Sec-WebSocket-Protocol"}},
		{Protocol: "vless", Host: "192.0.2.17", Port: 443, UUID: "00000000-0000-4000-8000-000000000011", TLS: tls,
			Transport: &domain.TransportOptions{Type: "ws", Path: "/vless?channel=example",
				MaxEarlyData: 4096, EarlyDataHeaderName: "Sec-WebSocket-Protocol"}},
		{Protocol: "vmess", Host: "192.0.2.17", Port: 443, UUID: "00000000-0000-4000-8000-000000000002", TLS: tls,
			VMessSecurity: "auto", Transport: &domain.TransportOptions{Type: "ws", Path: "/vmess?channel=example",
				MaxEarlyData: 2048, EarlyDataHeaderName: "Sec-WebSocket-Protocol"}},
		{Protocol: "vless", Host: "192.0.2.17", Port: 443, UUID: "00000000-0000-4000-8000-000000000005", TLS: tls,
			Transport: &domain.TransportOptions{Type: "grpc", ServiceName: "Relay"}},
		{Protocol: "vmess", Host: "192.0.2.17", Port: 443, UUID: "00000000-0000-4000-8000-000000000006", TLS: tls,
			VMessSecurity: "auto", Transport: &domain.TransportOptions{Type: "httpupgrade", Path: "/upgrade", Host: "cdn.example"}},
		{Protocol: "hysteria2", Host: "192.0.2.17", Port: 443, Password: "synthetic-test-only",
			TLS:       &domain.TLSOptions{Enabled: true, ServerName: "proxy.example", ALPN: []string{"h3"}},
			Hysteria2: &domain.Hysteria2Options{ServerPorts: []string{"443", "5000:6000"}, Obfs: &domain.ObfuscationOptions{Type: "salamander", Password: "synthetic-obfs"}}},
		{Protocol: "hysteria", Host: "192.0.2.18", Port: 443, Password: "synthetic-test-only",
			TLS: &domain.TLSOptions{Enabled: true, ServerName: "proxy.example", ALPN: []string{"h3"}},
			Hysteria: &domain.HysteriaOptions{UpMbps: 100, DownMbps: 500, Obfs: "synthetic-obfs", Network: []string{"udp"},
				ServerPorts: []string{"443", "5000:6000"}, HopIntervalSeconds: 30}},
		{Protocol: "tuic", Host: "192.0.2.17", Port: 443, UUID: "00000000-0000-4000-8000-000000000003", Password: "synthetic-test-only", TLS: tls,
			TUIC: &domain.TUICOptions{CongestionControl: "bbr", UDPRelayMode: "native"}},
		{Protocol: "anytls", Host: "192.0.2.17", Port: 443, Password: "synthetic-test-only", TLS: tls},
		{Protocol: "naive", Host: "naive.example", Port: 443, Username: "naive-user", Password: "synthetic-test-only",
			TLS:          &domain.TLSOptions{Enabled: true, ServerName: "naive.example"},
			NaiveHeaders: map[string]string{"X-Naive-Route": "fixture"}},
		{Protocol: "naive", Host: "naive.example", Port: 443, Username: "naive-user", Password: "synthetic-test-only",
			TLS: &domain.TLSOptions{Enabled: true, ServerName: "naive.example"}, NaiveQUIC: true},
		{Protocol: "socks4", Host: "192.0.2.17", Port: 1080, Username: "fixture-user-id"},
		{Protocol: "socks4a", Host: "198.51.100.17", Port: 1080, Username: "fixture-user-id"},
		{Protocol: "socks", Host: "192.0.2.17", Port: 1080, Username: "fixture-user", Password: "synthetic:pass"},
		{Protocol: "shadowsocks", Host: "192.0.2.17", Port: 443, Method: "2022-blake3-aes-128-gcm",
			Password: "AAAAAAAAAAAAAAAAAAAAAA==:AQEBAQEBAQEBAQEBAQEBAQ=="},
	} {
		name := connection.Protocol
		if connection.Protocol == "naive" {
			name = "naive-http2"
			if connection.NaiveQUIC {
				name = "naive-quic"
			}
		}
		if connection.Transport != nil {
			name += "-" + connection.Transport.Type
		}
		if connection.TLS != nil && connection.TLS.Reality != nil {
			name += "-reality"
		}
		t.Run(name, func(t *testing.T) {
			testOutputShareLinkDelivery(t, connection)
		})
	}
}

func testOutputShareLinkDelivery(t *testing.T, original domain.Connection) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "share-link-owner")
	target := render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}
	if original.Protocol == "socks4" || original.Protocol == "socks4a" || original.Protocol == "naive" {
		target = render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}
	}
	profile := templateTestProfile("share-profile", target)
	profile.Mode = render.NodesOnly
	credential := original.Password
	if credential == "" {
		credential = original.Username
	}
	if original.UUID != "" {
		credential = original.UUID
	}
	profile.IR.Endpoints[0].Connection = original
	base := srv.URL + "/api/me"
	if code, _, _ := req(t, user.c, "POST", base+"/profiles", user.csrf, profile); code != 200 {
		t.Fatalf("save profile: %d", code)
	}
	if code, _, raw := req(t, user.c, "POST", base+"/outputs", user.csrf, map[string]any{"id": "share-output", "name": "Share", "profileId": profile.ID}); code != 201 || strings.Contains(raw, credential) {
		t.Fatalf("publish output failed or exposed credentials: %d", code)
	}
	code, access, _ := req(t, user.c, "GET", base+"/outputs/share-output/access", "", nil)
	link, _ := access["shareLinksURL"].(string)
	if code != 200 || !strings.HasSuffix(link, "/links") {
		t.Fatalf("share links are unavailable: %d", code)
	}
	download := link
	if strings.HasPrefix(download, "/") {
		download = srv.URL + download
	}
	code, _, raw := req(t, http.DefaultClient, "GET", download, "", nil)
	if code != 200 {
		t.Fatalf("download share links: %d", code)
	}
	encodedLink, _ := access["encodedLinksURL"].(string)
	if !strings.HasSuffix(encodedLink, "/links-base64") {
		t.Fatal("Base64 subscription link is missing")
	}
	happLink, _ := access["happURL"].(string)
	if !strings.HasSuffix(happLink, "/happ") {
		t.Fatal("Happ subscription link is missing")
	}
	if strings.HasPrefix(encodedLink, "/") {
		encodedLink = srv.URL + encodedLink
	}
	response, err := http.DefaultClient.Get(encodedLink)
	if err != nil {
		t.Fatal(err)
	}
	encoded, readErr := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 200 || response.Header.Get("Profile-Update-Interval") != "6" {
		t.Fatal("Base64 subscription returned no refresh metadata")
	}
	decoded, err := base64.StdEncoding.DecodeString(string(encoded))
	if readErr != nil || err != nil || string(decoded) != raw {
		t.Fatal("Base64 subscription differs from the frozen share links")
	}
	feedPath, _ := access["feedPath"].(string)
	const v2rayN = "v2rayN/7.0"
	configBefore, _ := fetchShareAgent(t, srv.URL, feedPath, v2rayN)
	if !strings.HasPrefix(strings.TrimSpace(configBefore), "{") {
		t.Fatal("client detection must be disabled by default")
	}
	if code, _, _ := req(t, operatorClient(), "PUT", srv.URL+"/api/admin/subscription-delivery", "", map[string]any{
		"rawLinksClientPattern": "[", "revision": 0,
	}); code != http.StatusBadRequest {
		t.Fatalf("invalid plain-text client pattern: %d", code)
	}
	if code, _, _ := req(t, operatorClient(), "PUT", srv.URL+"/api/admin/subscription-delivery", "", map[string]any{"detectClientFormat": true, "base64ClientPattern": "^CustomNodeClient/", "rawLinksClientPattern": "^PlainNodeClient/", "builtInProfilePage": true, "revision": 0}); code != 200 {
		t.Fatalf("enable client format detection: %d", code)
	}
	for _, agent := range []string{v2rayN, "v2rayNG/2.1.4"} {
		if body, vary := fetchShareAgent(t, srv.URL, feedPath, agent); body != string(encoded) || !strings.Contains(vary, "User-Agent") {
			t.Fatalf("%s did not receive the frozen Base64 subscription", agent)
		}
	}
	if strings.HasPrefix(original.Method, "2022-") {
		body, vary := fetchShareAgent(t, srv.URL, feedPath, "Shadowrocket/2.2.4")
		compat, err := base64.StdEncoding.DecodeString(body)
		if err != nil || string(compat) == raw || !strings.Contains(vary, "User-Agent") {
			t.Fatalf("Shadowrocket did not receive its distinct frozen compatibility links: %v", err)
		}
		shadowrocketResult, err := importer.Parse(importer.Request{Data: compat, Format: "uri-list", OwnerID: "reader", SourceID: "source", SnapshotID: "shadowrocket"})
		if err != nil || !shadowrocketResult.Complete || len(shadowrocketResult.Snapshot.Endpoints) != 1 || !reflect.DeepEqual(shadowrocketResult.Snapshot.Endpoints[0].Connection, original) {
			t.Fatalf("Shadowrocket link changed its Shadowsocks 2022 credential: %v", err)
		}
	}
	if body, vary := fetchShareAgent(t, srv.URL, feedPath, "CustomNodeClient/1"); body != string(encoded) || !strings.Contains(vary, "User-Agent") {
		t.Fatal("custom client did not receive Base64 subscription")
	}
	if body, vary := fetchShareAgent(t, srv.URL, feedPath, "PlainNodeClient/1"); body != raw || !strings.Contains(vary, "User-Agent") {
		t.Fatal("custom client did not receive the frozen plain-text node list")
	}
	if body, _ := fetchShareAgent(t, srv.URL, feedPath, "OtherClient/1.0 (v2rayN/7.0)"); body != configBefore {
		t.Fatal("unknown client did not retain configured format")
	}
	pageRequest, err := http.NewRequest("GET", srv.URL+feedPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	pageRequest.Header.Set("Accept", "text/html")
	pageResponse, err := http.DefaultClient.Do(pageRequest)
	if err != nil {
		t.Fatal(err)
	}
	pageBody, err := io.ReadAll(pageResponse.Body)
	pageResponse.Body.Close()
	base64Href, _ := access["encodedLinksURL"].(string)
	if err != nil || pageResponse.StatusCode != 200 ||
		!strings.Contains(string(pageBody), `href="`+base64Href+`">下载 Base64 节点列表</a>`) {
		t.Fatalf("published node list has no Base64 download in the browser: HTTP %d, %v", pageResponse.StatusCode, err)
	}
	for _, item := range []struct{ accept, media, body string }{
		{"text/html;q=0.2,text/plain", "text/plain", raw},
		{"text/plain;q=0.2,text/html", "text/html", "复制订阅链接"},
	} {
		request, err := http.NewRequest("GET", srv.URL+feedPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("User-Agent", "PlainNodeClient/1")
		request.Header.Set("Accept", item.accept)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		contentMatches := string(body) == item.body
		if item.media == "text/html" {
			contentMatches = strings.Contains(string(body), item.body)
		}
		if err != nil || response.StatusCode != 200 || !contentMatches ||
			!strings.HasPrefix(response.Header.Get("Content-Type"), item.media+";") ||
			!slices.Contains(response.Header.Values("Vary"), "Accept") ||
			!slices.Contains(response.Header.Values("Vary"), "User-Agent") {
			t.Fatalf("negotiated %q: HTTP %d, %v", item.accept, response.StatusCode, err)
		}
	}

	configURL, _ := access["configURL"].(string)
	if body, _ := fetchShareAgent(t, srv.URL, configURL, "PlainNodeClient/1"); body != configBefore {
		t.Fatal("explicit configuration download was negotiated")
	}
	if original.Method == "2022-blake3-aes-128-gcm" && !strings.HasPrefix(raw, "ss://2022-blake3-aes-128-gcm:") {
		t.Fatal("Shadowsocks 2022 did not use SIP002 plaintext userinfo")
	}
	result, err := importer.Parse(importer.Request{Data: []byte(raw), Format: "auto", OwnerID: "reader", SourceID: "source", SnapshotID: "snapshot"})
	if err != nil || !result.Complete || len(result.Snapshot.Endpoints) != 1 {
		t.Fatalf("share links failed to import: %v", err)
	}
	connection := result.Snapshot.Endpoints[0].Connection
	if connection.Protocol != original.Protocol || connection.Host != original.Host || connection.Port != original.Port ||
		connection.Username != original.Username || connection.Password != original.Password || connection.UUID != original.UUID ||
		connection.Method != original.Method || !reflect.DeepEqual(connection.TLS, original.TLS) ||
		!reflect.DeepEqual(connection.Hysteria, original.Hysteria) || !reflect.DeepEqual(connection.Hysteria2, original.Hysteria2) || !reflect.DeepEqual(connection.TUIC, original.TUIC) {
		t.Fatal("reimported share link changed the published connection")
	}
	if connection.NaiveQUIC != original.NaiveQUIC || !reflect.DeepEqual(connection.NaiveHeaders, original.NaiveHeaders) {
		t.Fatal("reimported Naive share link changed transport or extra headers")
	}
	xrayURL, _ := access["xrayURL"].(string)
	switch original.Protocol {
	case "hysteria", "hysteria2", "tuic", "anytls", "naive", "socks4", "socks4a":
		if xrayURL != "" {
			t.Fatal("an unsupported protocol was given an Xray JSON link")
		}
	default:
		if !strings.HasSuffix(xrayURL, "/xray") {
			t.Fatal("Xray JSON link missing")
		}
		if strings.HasPrefix(xrayURL, "/") {
			xrayURL = srv.URL + xrayURL
		}
		body, _ := fetchShareAgent(t, srv.URL, xrayURL, v2rayN)
		var docs []struct {
			Outbounds []struct{ Protocol string }
		}
		if json.Unmarshal([]byte(body), &docs) != nil || len(docs) != 1 || len(docs[0].Outbounds) != 1 ||
			docs[0].Outbounds[0].Protocol != original.Protocol {
			t.Fatal("Xray subscription does not contain the expected independent configuration")
		}
		status, imported, _ := req(t, user.c, "POST", base+"/sources", user.csrf, map[string]any{
			"id": "xray-nodes", "name": "Xray nodes", "kind": "text", "format": "auto",
			"content": body, "enabled": true, "applyMode": "manual",
		})
		if status != http.StatusOK {
			t.Fatalf("import of downloaded Xray nodes returned %d", status)
		}
		snapshot := imported["snapshot"].(map[string]any)
		endpoint := snapshot["endpoints"].([]any)[0].(map[string]any)
		connection := endpoint["connection"].(map[string]any)
		if connection["protocol"] != original.Protocol || connection["host"] != original.Host ||
			connection["port"] != float64(original.Port) || original.Password != "" && connection["password"] == original.Password {
			t.Fatal("Xray source response must preserve the address and redact credentials")
		}
		result, err := importer.Parse(importer.Request{Data: []byte(body), Format: "auto", OwnerID: "reader", SourceID: "source", SnapshotID: "snapshot"})
		if err != nil || len(result.Snapshot.Endpoints) != 1 || !reflect.DeepEqual(result.Snapshot.Endpoints[0].Connection, original) {
			t.Fatalf("Xray node did not round-trip: %v", err)
		}
	}
	nextHost := "edited.proxy.example"
	if original.Protocol == "socks4" {
		nextHost = "192.0.2.18"
	}
	profile.IR.Endpoints[0].Connection.Host = nextHost
	if original.Protocol == "naive" && profile.IR.Endpoints[0].Connection.TLS != nil {
		tlsCopy := *profile.IR.Endpoints[0].Connection.TLS
		tlsCopy.ServerName = nextHost
		profile.IR.Endpoints[0].Connection.TLS = &tlsCopy
	}
	if code, _, _ := putCurrentProfileDraft(t, user, base+"/profiles/"+profile.ID, profile); code != 200 {
		t.Fatalf("save revised profile: %d", code)
	}
	code, _, liveLinks := req(t, http.DefaultClient, "GET", download, "", nil)
	if code != 200 || liveLinks == raw {
		t.Fatalf("live share links did not reflect saved profile edit: %d %s", code, liveLinks)
	}
	if parsedLive, err := importer.Parse(importer.Request{Data: []byte(liveLinks), Format: "auto", OwnerID: "reader", SourceID: "source", SnapshotID: "snapshot"}); err != nil || len(parsedLive.Snapshot.Endpoints) != 1 || parsedLive.Snapshot.Endpoints[0].Connection.Host != nextHost {
		t.Fatalf("re-parsed live share links lost updated host %s: err=%v", nextHost, err)
	}
	if body, _ := fetchShareAgent(t, srv.URL, feedPath, "PlainNodeClient/1"); body == raw {
		t.Fatalf("negotiated plain-text share links did not reflect saved profile edit: %s", body)
	}
	if code, _, _ := req(t, user.c, "POST", base+"/outputs/share-output/rotate", user.csrf, map[string]any{}); code != 200 {
		t.Fatalf("rotate token: %d", code)
	}
	if code, _, response := req(t, http.DefaultClient, "GET", download, "", nil); code != 404 || strings.Contains(response, credential) {
		t.Fatal("rotated token still delivers share links")
	}
	if code, _, _ := req(t, http.DefaultClient, "GET", encodedLink, "", nil); code != 404 {
		t.Fatalf("rotated token still delivers encoded links: %d", code)
	}
	request, err := http.NewRequest(http.MethodGet, srv.URL+feedPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("User-Agent", "PlainNodeClient/1")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("rotated token still delivers negotiated plain-text links: %d", response.StatusCode)
	}
	if xrayURL != "" {
		if code, _, _ := req(t, http.DefaultClient, "GET", xrayURL, "", nil); code != 404 {
			t.Fatalf("rotated token still delivers Xray JSON: %d", code)
		}
	}
}

func fetchShareAgent(t *testing.T, baseURL, path, agent string) (string, string) {
	t.Helper()
	if strings.HasPrefix(path, "/") {
		path = baseURL + path
	}
	request, err := http.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("User-Agent", agent)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if response.StatusCode != 200 || err != nil {
		t.Fatalf("fetch client subscription: %d %v", response.StatusCode, err)
	}
	return string(body), strings.Join(response.Header.Values("Vary"), ",")
}

func TestOutputXrayFullConfigKeepsPublishedPolicy(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "xray-policy-owner")
	base := srv.URL + "/api/me"
	profile := templateTestProfile("xray-policy", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion})
	profile.IR.Runtime.DNS = &domain.DNSIntent{Final: "resolver", Servers: []domain.DNSResolver{
		{ID: "resolver", Type: "https", Address: "192.0.2.53", Port: 8443},
	}}
	profile.IR.Groups = []domain.PolicyGroup{{ID: "one-exit", Name: "One exit", Kind: "manual", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "node"}}}}
	profile.IR.DefaultAction = domain.ActionRef{Kind: "group", Ref: "one-exit"}
	profile.IR.Rules = []domain.PolicyRule{{
		ID: "blocked", Match: domain.MatchExpression{Op: "domain", Value: "blocked.example"}, Action: domain.ActionRef{Kind: "reject"},
	}}
	profile.IR.Rules = append(profile.IR.Rules, domain.PolicyRule{
		ID: "direct-except-relay", Match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{
			{Op: "domain", Value: "relay.example"},
		}}, Action: domain.ActionRef{Kind: "direct"},
	})
	if code, _, _ := req(t, user.c, "POST", base+"/profiles", user.csrf, profile); code != 200 {
		t.Fatalf("save profile: %d", code)
	}
	const accessPath = "/outputs/xray-full/access"
	if code, _, _ := req(t, user.c, "POST", base+"/outputs", user.csrf, map[string]any{"id": "xray-full", "name": "Xray", "profileId": profile.ID}); code != 201 {
		t.Fatalf("publish output: %d", code)
	}
	code, access, _ := req(t, user.c, "GET", base+accessPath, "", nil)
	link, _ := access["xrayURL"].(string)
	if code != 200 || !strings.HasSuffix(link, "/xray") {
		t.Fatalf("full configuration link missing: %d", code)
	}
	if strings.HasPrefix(link, "/") {
		link = srv.URL + link
	}
	code, _, config := req(t, http.DefaultClient, "GET", link, "", nil)
	if code != 200 || !strings.HasPrefix(config, "{") || !strings.Contains(config, "full:blocked.example") || !strings.Contains(config, "https+local://192.0.2.53:8443/dns-query") || !strings.Contains(config, `"domain":["full:relay.example"]`) || !strings.Contains(config, `"outboundTag":"node-node"`) {
		t.Fatalf("full Xray configuration missing published policy: %d", code)
	}
	for _, version := range []string{render.ClientXrayVersion, render.HistoricalClientXrayVersion} {
		target := render.Target{AdapterID: "xray", Version: version}
		code, primary, _ := req(t, user.c, "POST", base+"/outputs", user.csrf, map[string]any{
			"id": "xray-primary-" + strings.ReplaceAll(version, ".", "-"), "name": "Xray primary", "profileId": profile.ID, "target": target, "mode": render.FullConfig,
		})
		if code != http.StatusCreated {
			t.Fatalf("publish primary Xray configuration: %d (%v)", code, primary["detail"])
		}
		response, err := srv.Client().Get(srv.URL + primary["feedPath"].(string))
		if err != nil {
			t.Fatal(err)
		}
		primaryConfig, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil || response.StatusCode != http.StatusOK ||
			response.Header.Get("Content-Disposition") != `attachment; filename="xray.json"` || string(primaryConfig) != config {
			t.Fatal("primary Xray feed differs from the verified full configuration")
		}
		code, formats, _ := req(t, user.c, "GET", base+"/outputs/xray-primary-"+strings.ReplaceAll(version, ".", "-")+"/access", "", nil)
		if code != http.StatusOK {
			t.Fatalf("Xray access returned %d", code)
		}
		for _, alternate := range []struct{ field, path, key string }{
			{"mihomoURL", "/mihomo", "proxies"},
			{"singBoxURL", "/sing-box", "outbounds"},
		} {
			link, _ := formats[alternate.field].(string)
			if !strings.HasSuffix(link, alternate.path) {
				t.Fatalf("primary Xray output omitted %s", alternate.field)
			}
			if strings.HasPrefix(link, "/") {
				link = srv.URL + link
			}
			code, alternative, _ := req(t, http.DefaultClient, "GET", link, "", nil)
			if code != http.StatusOK || alternative[alternate.key] == nil {
				t.Fatalf("primary Xray output did not deliver %s: %d", alternate.field, code)
			}
		}
	}

	const deliverySettings = "/api/admin/subscription-delivery"
	admin := operatorClient()
	if code, _, _ := req(t, admin, "PUT", srv.URL+deliverySettings, "", map[string]any{"xrayClientPattern": "[", "revision": 0}); code != 400 {
		t.Fatalf("invalid client regex: %d", code)
	}
	if code, _, _ := req(t, admin, "PUT", srv.URL+deliverySettings, "", map[string]any{
		"detectClientFormat": true, "xrayClientPattern": "^XrayFixture/", "base64ClientPattern": "^CustomNodeClient/", "rawLinksClientPattern": "^PlainNodeClient/", "revision": 0,
	}); code != 200 {
		t.Fatalf("save Xray client format settings: %d", code)
	}
	feedPath, _ := access["feedPath"].(string)
	matched, vary := fetchShareAgent(t, srv.URL, feedPath, "XrayFixture/1")
	if matched != "["+config+"]" || !strings.Contains(vary, "User-Agent") {
		t.Fatal("matching client did not receive the Xray subscription array")
	}
	unknown, _ := fetchShareAgent(t, srv.URL, feedPath, "Unknown/1")
	if unknown == matched || !strings.HasPrefix(strings.TrimSpace(unknown), "{") {
		t.Fatal("unmatched client did not keep the original format")
	}
	if body, _ := fetchShareAgent(t, srv.URL, feedPath, "CustomNodeClient/1"); body != unknown {
		t.Fatal("Base64 match changed a full configuration")
	}
	if body, _ := fetchShareAgent(t, srv.URL, feedPath, "PlainNodeClient/1"); body != unknown {
		t.Fatal("plain-text match changed a full configuration")
	}
	if explicit, _ := fetchShareAgent(t, srv.URL, link, "XrayFixture/1"); explicit != config {
		t.Fatal("explicit Xray download changed from an executable object")
	}
	profile.IR.Rules[0].Match.Value = "changed.example"
	if code, _, _ := putCurrentProfileDraft(t, user, base+"/profiles/"+profile.ID, profile); code != 200 {
		t.Fatalf("save revised profile: %d", code)
	}
	if code, _, updated := req(t, http.DefaultClient, "GET", link, "", nil); code != 200 || !strings.Contains(updated, "changed.example") {
		t.Fatalf("live Xray configuration did not reflect saved draft edit: %d %s", code, updated)
	}
}

func TestPublishedXraySubscriptionPreservesHealthTestGroup(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "xray-health-group-owner")
	base := srv.URL + "/api/me"
	target := render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}
	profile := templateTestProfile("xray-health-group", target)
	backup := profile.IR.Endpoints[0]
	second := profile.IR.Endpoints[0]
	second.ID, second.Name, second.Connection.Host = "tested", "Tested", "192.0.2.30"
	backup.ID, backup.Name, backup.Connection.Host = "backup", "Backup", "192.0.2.20"
	profile.IR.Endpoints = append(profile.IR.Endpoints, second, backup)
	profile.IR.Groups = []domain.PolicyGroup{{
		ID: "automatic", Name: "Automatic", Kind: "url-test",
		Members: []domain.ActionRef{{Kind: "endpoint", Ref: profile.IR.Endpoints[0].ID}, {Kind: "endpoint", Ref: "tested"}},
		TestURL: "https://probe.example/health", IntervalSeconds: 60, XrayFallbackEndpointID: "backup",
	}}
	profile.IR.DefaultAction = domain.ActionRef{Kind: "group", Ref: "automatic"}
	profile.IR.Rules = []domain.PolicyRule{{ID: "work", Match: domain.MatchExpression{Op: "domain-suffix", Value: "work.example"}, Action: domain.ActionRef{Kind: "group", Ref: "automatic"}}}
	if code, _, _ := req(t, user.c, "POST", base+"/profiles", user.csrf, profile); code != http.StatusOK {
		t.Fatalf("save Xray profile: %d", code)
	}
	code, output, _ := req(t, user.c, "POST", base+"/outputs", user.csrf, map[string]any{
		"id": "xray-health-output", "name": "Xray health group", "profileId": profile.ID, "target": target, "mode": render.FullConfig,
	})
	if code != http.StatusCreated {
		t.Fatalf("publish Xray profile: %d (%v)", code, output["detail"])
	}
	feedPath, _ := output["feedPath"].(string)
	response, err := srv.Client().Get(srv.URL + feedPath)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK || !strings.Contains(string(body), `"balancerTag":"rw-balance-automatic"`) ||
		!strings.Contains(string(body), `"probeUrl":"https://probe.example/health"`) || !strings.Contains(string(body), `"type":"leastPing"`) ||
		!strings.Contains(string(body), `"fallbackTag":"node-backup"`) {
		t.Fatalf("published Xray subscription lost its health group: %d %v %s", response.StatusCode, err, body)
	}
}

func TestOutputXrayCIDRRulesAreFrozenAtPublication(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "xray-cidr-owner")
	base := srv.URL + "/api/me"
	profile := templateTestProfile("xray-cidr", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion})
	profile.IR.Rules = []domain.PolicyRule{
		{ID: "deny-network-domain", Match: domain.MatchExpression{Op: "or", Children: []domain.MatchExpression{
			{Op: "and", Children: []domain.MatchExpression{
				{Op: "or", Children: []domain.MatchExpression{
					{Op: "domain-suffix", Value: "blocked.example"},
					{Op: "domain", Value: "also-blocked.example"},
				}},
				{Op: "ip-cidr", Value: "192.0.2.0/24"},
			}},
			{Op: "not", Children: []domain.MatchExpression{
				{Op: "not", Children: []domain.MatchExpression{{Op: "ip-cidr", Value: "192.0.2.99/32"}}},
			}},
		}}, Action: domain.ActionRef{Kind: "reject"}},
		{ID: "forward-network", Match: domain.MatchExpression{Op: "or", Children: []domain.MatchExpression{
			{Op: "ip-cidr", Value: "192.0.2.0/24"},
			{Op: "ip-cidr", Value: "2001:db8::/32"},
			{Op: "and", Children: []domain.MatchExpression{
				{Op: "domain-suffix", Value: "union.invalid"},
				{Op: "or", Children: []domain.MatchExpression{
					{Op: "domain", Value: "union.invalid"},
					{Op: "and", Children: []domain.MatchExpression{
						{Op: "or", Children: []domain.MatchExpression{
							{Op: "ip-cidr", Value: "198.51.100.128/25"},
							{Op: "ip-cidr", Value: "203.0.113.0/24"},
							{Op: "ip-cidr", Value: "198.51.100.0/25"},
						}},
						{Op: "ip-cidr", Value: "198.51.100.0/24"},
					}},
				}},
			}},
		}}, Action: domain.ActionRef{Kind: "endpoint", Ref: "node"}},
		{ID: "forward-nonlocal", Match: domain.MatchExpression{Op: "or", Children: []domain.MatchExpression{
			{Op: "domain", Value: "forward-by-name.invalid"},
			{Op: "not", Children: []domain.MatchExpression{{Op: "ip-cidr", Value: "127.0.0.0/8"}}},
		}}, Action: domain.ActionRef{Kind: "endpoint", Ref: "node"}},
		{ID: "deny-after-not", Match: domain.MatchExpression{Op: "domain", Value: "reject-after-not.invalid"}, Action: domain.ActionRef{Kind: "reject"}},
		{ID: "deny-nonloopback-host", Match: domain.MatchExpression{Op: "or", Children: []domain.MatchExpression{
			{Op: "not", Children: []domain.MatchExpression{
				{Op: "ip-cidr", Value: "127.0.0.1/32"},
			}},
			{Op: "and", Children: []domain.MatchExpression{
				{Op: "not", Children: []domain.MatchExpression{{Op: "ip-cidr", Value: "127.0.0.0/8"}}},
				{Op: "not", Children: []domain.MatchExpression{{Op: "ip-cidr", Value: "127.0.0.1/32"}}},
			}},
		}}, Action: domain.ActionRef{Kind: "reject"}},
		{ID: "terminal-exception", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
			{Op: "ip-cidr", Value: "127.0.0.1/32"},
			{Op: "or", Children: []domain.MatchExpression{
				{Op: "and", Children: []domain.MatchExpression{
					{Op: "and", Children: []domain.MatchExpression{
						{Op: "domain-suffix", Value: "terminal.invalid"},
						{Op: "not", Children: []domain.MatchExpression{{Op: "domain", Value: "except.terminal.invalid"}}},
					}},
					{Op: "not", Children: []domain.MatchExpression{{Op: "domain", Value: "also-except.terminal.invalid"}}},
				}},
				{Op: "domain", Value: "terminal-alias.invalid"},
			}},
		}}, Action: domain.ActionRef{Kind: "endpoint", Ref: "node"}},
		{ID: "direct-outside-exception", Match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{
			{Op: "domain", Value: "except.terminal.invalid"},
		}}, Action: domain.ActionRef{Kind: "direct"}},
		{ID: "deny-terminal-exception", Match: domain.MatchExpression{Op: "domain", Value: "except.terminal.invalid"}, Action: domain.ActionRef{Kind: "reject"}},
	}
	profile.IR.DefaultAction = domain.ActionRef{Kind: "direct"}
	if code, _, _ := req(t, user.c, "POST", base+"/profiles", user.csrf, profile); code != http.StatusOK {
		t.Fatalf("save CIDR profile: %d", code)
	}
	if code, _, _ := req(t, user.c, "POST", base+"/outputs", user.csrf, map[string]any{"id": "xray-cidr", "name": "Xray CIDR", "profileId": profile.ID}); code != http.StatusCreated {
		t.Fatalf("publish CIDR profile: %d", code)
	}
	code, access, _ := req(t, user.c, "GET", base+"/outputs/xray-cidr/access", "", nil)
	link, _ := access["xrayURL"].(string)
	if code != http.StatusOK || link == "" {
		t.Fatalf("missing Xray download: %d", code)
	}
	if strings.HasPrefix(link, "/") {
		link = srv.URL + link
	}
	code, _, body := req(t, http.DefaultClient, "GET", link, "", nil)
	var config struct {
		Routing struct {
			Strategy string `json:"domainStrategy"`
			Rules    []struct {
				Domain   []string `json:"domain"`
				IP       []string `json:"ip"`
				Outbound string   `json:"outboundTag"`
			}
		}
	}
	if code != http.StatusOK {
		t.Fatalf("download Xray configuration: %d", code)
	}
	if err := json.Unmarshal([]byte(body), &config); err != nil {
		t.Fatal(err)
	}
	expected := []struct{ domain, prefix, outbound string }{
		{"domain:blocked.example,full:also-blocked.example", "192.0.2.0/24", "rw-reject"},
		{"", "192.0.2.99/32", "rw-reject"},
		{"", "192.0.2.0/24", "node-node"},
		{"", "2001:db8::/32", "node-node"},
		{"full:union.invalid", "", "node-node"},
		{"domain:union.invalid", "198.51.100.0/24", "node-node"},
		{"full:forward-by-name.invalid", "", "node-node"},
		{"full:reject-after-not.invalid", "127.0.0.0/8", "rw-reject"},
		{"full:except.terminal.invalid", "127.0.0.1/32", "rw-reject"},
		{"full:except.terminal.invalid", "127.0.0.1/32", "rw-direct"},
		{"full:except.terminal.invalid,full:also-except.terminal.invalid", "127.0.0.1/32", "rw-direct"},
		{"domain:terminal.invalid", "127.0.0.1/32", "node-node"},
		{"full:terminal-alias.invalid", "127.0.0.1/32", "node-node"},
		{"full:except.terminal.invalid", "127.0.0.1/32", "rw-reject"},
		{"full:except.terminal.invalid", "127.0.0.1/32", "rw-direct"},
		{"", "127.0.0.1/32", "rw-direct"},
		{"", "127.0.0.0/8", "rw-reject"},
		{"", "", "node-node"},
	}
	if config.Routing.Strategy != "IPOnDemand" || len(config.Routing.Rules) != len(expected) {
		t.Fatalf("unexpected Xray routing: %+v", config.Routing)
	}
	for i, want := range expected {
		rule := config.Routing.Rules[i]
		if rule.Outbound != want.outbound || strings.Join(rule.Domain, ",") != want.domain || strings.Join(rule.IP, ",") != want.prefix {
			t.Fatalf("rule %d got %+v, want %+v", i, rule, want)
		}
	}
	profile.IR.Rules[0].Match.Children[0].Children[1].Value = "198.51.100.99/32"
	if code, _, _ := putCurrentProfileDraft(t, user, base+"/profiles/"+profile.ID, profile); code != http.StatusOK {
		t.Fatalf("edit CIDR draft: %d", code)
	}
	if code, _, updated := req(t, http.DefaultClient, "GET", link, "", nil); code != http.StatusOK || !strings.Contains(updated, "198.51.100.99/32") {
		t.Fatalf("live CIDR rules did not reflect saved draft edit: %d %s", code, updated)
	}
}

func TestPublishImportedXrayOnlyNodes(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "xray-node-publication")
	base := srv.URL + "/api/me"
	nodes := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{
		{ID: "xhttp", Connection: domain.Connection{
			Protocol: "vless", Host: "192.0.2.30", Port: 443, UUID: "00000000-0000-4000-8000-000000000030",
			Transport: &domain.TransportOptions{Type: "xhttp", Path: "/relay", Mode: "stream-up"},
		}},
		{ID: "mkcp", Connection: domain.Connection{
			Protocol: "vless", Host: "192.0.2.31", Port: 443, UUID: "00000000-0000-4000-8000-000000000031",
			Transport: &domain.TransportOptions{Type: "mkcp", MKCP: &domain.MKCPOptions{MTU: 1300, TTIMilliseconds: 30}},
		}},
		{ID: "ws", Connection: domain.Connection{
			Protocol: "trojan", Host: "proxy.example", Port: 443, Password: "fixture-password",
			TLS: &domain.TLSOptions{Enabled: true},
			Transport: &domain.TransportOptions{Type: "ws", Path: "/relay?channel=example",
				MaxEarlyData: 2048, EarlyDataHeaderName: "Sec-WebSocket-Protocol"},
		}},
	}}
	names := map[string]string{"xhttp": "XHTTP relay", "mkcp": "mKCP relay", "ws": "WebSocket relay"}
	source := render.XrayNodeConfigs(nodes, names)
	source = strings.NewReplacer(`"network":"xhttp"`, `"network":"splithttp"`, `"xhttpSettings"`, `"splithttpSettings"`).Replace(source)
	if source == "" {
		t.Fatal("Xray fixture did not render")
	}
	const flatHTTP = `{"remarks":"HTTPS relay","outbounds":[{"protocol":"http","settings":{"address":"proxy.example","port":443,"user":"fixture","pass":"fixture-password"},"streamSettings":{"security":"tls"}}]}`
	source = strings.TrimSuffix(source, "]") + "," + flatHTTP + "]"
	nodes.Endpoints = append(nodes.Endpoints, domain.ClientEndpoint{Connection: domain.Connection{
		Protocol: "http", Host: "proxy.example", Port: 443, Username: "fixture", Password: "fixture-password",
		TLS: &domain.TLSOptions{Enabled: true},
	}})
	if code, _, _ := req(t, user.c, "POST", base+"/sources", user.csrf, map[string]any{
		"id": "xray-source", "name": "Xray source", "kind": "text", "format": "auto",
		"content": source, "enabled": true, "applyMode": "manual",
	}); code != http.StatusOK {
		t.Fatalf("Xray source import returned %d", code)
	}
	target := render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}
	profile := templateTestProfile("xray-profile", target)
	profile.SourceIDs = []string{"xray-source"}
	profile.IR.Endpoints = nil
	if code, preview, _ := req(t, user.c, "POST", base+"/profiles/preview", user.csrf, profile); code != http.StatusOK || preview["valid"] != true {
		t.Fatalf("Xray source preview returned %d (%v)", code, preview["diagnostics"])
	}
	if code, _, _ := req(t, user.c, "POST", base+"/profiles", user.csrf, profile); code != http.StatusOK {
		t.Fatalf("Xray source profile returned %d", code)
	}
	publication := map[string]any{"id": "xray-output", "name": "Xray nodes", "profileId": profile.ID, "target": target, "mode": render.NodesOnly}
	code, out, _ := req(t, user.c, "POST", base+"/outputs", user.csrf, publication)
	if code != http.StatusCreated {
		t.Fatalf("Xray node publication returned %d: %v", code, out["detail"])
	}
	code, formats, _ := req(t, user.c, "GET", base+"/outputs/xray-output/access", "", nil)
	if code != http.StatusOK || formats["mihomoURL"] != nil || formats["singBoxURL"] != nil {
		t.Fatal("an incompatible alternate format was offered for Xray-only nodes")
	}

	response, err := http.Get(srv.URL + out["feedPath"].(string))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK ||
		response.Header.Get("Content-Disposition") != `attachment; filename="xray-nodes.json"` {
		t.Fatalf("Xray node delivery returned %d: %v", response.StatusCode, err)
	}
	imported, err := importer.Parse(importer.Request{Data: body, Format: "auto", OwnerID: "reader", SourceID: "source", SnapshotID: "snapshot"})
	if err != nil || len(imported.Snapshot.Endpoints) != len(nodes.Endpoints) {
		t.Fatalf("downloaded publication did not import: %v", err)
	}
	for i, endpoint := range imported.Snapshot.Endpoints {
		if !reflect.DeepEqual(endpoint.Connection, nodes.Endpoints[i].Connection) {
			t.Fatal("Xray-only connection changed during publication")
		}
	}
}

func TestClientPreviewReportsUnsupportedGroupAndResolver(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "xray-preview-errors")
	base := srv.URL + "/api/me"
	p := templateTestProfile("xray-preview-errors", render.Target{AdapterID: "xray", Version: render.ClientXrayVersion})
	p.IR.Groups = []domain.PolicyGroup{{ID: "choice", Name: "Choice", Kind: "manual", Members: []domain.ActionRef{
		{Kind: "endpoint", Ref: "node"}, {Kind: "direct"},
	}}}
	p.IR.DefaultAction = domain.ActionRef{Kind: "group", Ref: "choice"}
	check := func(t *testing.T, prefix string) {
		t.Helper()
		code, response, _ := req(t, user.c, "POST", base+"/profiles/preview", user.csrf, p)
		detail, _ := response["detail"].(string)
		if code != http.StatusUnprocessableEntity || !strings.HasPrefix(detail, prefix) || response["artifacts"] != nil {
			t.Fatalf("preview for %s did not diagnose %s: %d %s", p.Target.AdapterID, prefix, code, detail)
		}
	}
	check(t, "XRAY_GROUP_UNSUPPORTED")
	p.IR.Groups = nil
	p.IR.DefaultAction = domain.ActionRef{Kind: "endpoint", Ref: "node"}
	p.IR.Runtime.DNS = &domain.DNSIntent{Final: "tls", Servers: []domain.DNSResolver{
		{ID: "tls", Type: "tls", Address: "192.0.2.53", Port: 853},
	}}
	check(t, "XRAY_DNS_UNSUPPORTED")
	p.IR.Runtime.DNS = nil
	p.IR.Rules = []domain.PolicyRule{{ID: "tls-rule", Match: domain.MatchExpression{Op: "application-protocol", Value: "tls"},
		Action: domain.ActionRef{Kind: "reject"}}}
	check(t, "RULE_SNIFF_REQUIRED")

	p.IR.Rules = nil
	for _, target := range []struct {
		adapter, version, code string
	}{
		{"xray", render.ClientXrayVersion, "XRAY_DNS_UNSUPPORTED"},
		{"mihomo", render.MihomoVersion, "MIHOMO_DNS_UNSUPPORTED"},
	} {
		t.Run(target.adapter, func(t *testing.T) {
			p.Target = render.Target{AdapterID: target.adapter, Version: target.version}
			resolver := domain.DNSResolver{ID: "secure", Type: "http3", Address: "192.0.2.53", Path: "/custom"}
			p.IR.Runtime.DNS = &domain.DNSIntent{Final: resolver.ID, Servers: []domain.DNSResolver{resolver}}
			if target.adapter == "xray" {
				check(t, target.code+": select a different final DNS transport")
			}
			resolver.Type = "https"
			resolver.ServerName = "resolver.example"
			p.IR.Runtime.DNS.Servers[0] = resolver
			check(t, target.code+":")
			resolver.ServerName = ""
			p.IR.Runtime.DNS.Servers[0] = resolver
			status, _, raw := req(t, user.c, "POST", base+"/profiles/preview", user.csrf, p)
			if status != http.StatusOK {
				t.Fatalf("corrected DNS configuration rejected: %d %s", status, raw)
			}
		})
	}
}

func TestOutputXrayPortRulesAreDeliveredAtPublication(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "xray-port-owner")
	base := srv.URL + "/api/me"
	profile := templateTestProfile("xray-ports", render.Target{AdapterID: "xray", Version: render.ClientXrayVersion})
	profile.IR.Rules = []domain.PolicyRule{
		{ID: "deny-combined", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
			{Op: "destination-port", Value: "443,8000-8080"},
			{Op: "destination-port", Value: "443,8050-9000"},
			{Op: "source-port", Value: "12000,12010-12020"},
			{Op: "source-ip-cidr", Value: "192.0.2.0/24"},
			{Op: "source-ip-cidr", Value: "192.0.2.64/26"},
			{Op: "network", Value: "tcp"},
		}}, Action: domain.ActionRef{Kind: "reject"}},
		{ID: "relay", Match: domain.MatchExpression{Op: "destination-port", Value: "8443"}, Action: domain.ActionRef{Kind: "endpoint", Ref: "node"}},
		{ID: "deny-complement", Match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{
			{Op: "and", Children: []domain.MatchExpression{
				{Op: "destination-port", Value: "9000-9002"},
				{Op: "not", Children: []domain.MatchExpression{{Op: "destination-port", Value: "9001"}}},
			}},
		}}, Action: domain.ActionRef{Kind: "reject"}},
	}
	if code, _, raw := req(t, user.c, "POST", base+"/profiles", user.csrf, profile); code != http.StatusOK {
		t.Fatalf("save Xray port rules: HTTP %d %s", code, raw)
	}
	for _, version := range []string{render.ClientXrayVersion, render.HistoricalClientXrayVersion} {
		code, output, _ := req(t, user.c, "POST", base+"/outputs", user.csrf, map[string]any{
			"id": "ports-" + strings.ReplaceAll(version, ".", "-"), "name": "Xray ports", "profileId": profile.ID,
			"target": render.Target{AdapterID: "xray", Version: version}, "mode": render.FullConfig,
		})
		if code != http.StatusCreated {
			t.Fatalf("publish Xray %s: HTTP %d (%v)", version, code, output["detail"])
		}
		code, _, body := req(t, http.DefaultClient, "GET", srv.URL+output["feedPath"].(string), "", nil)
		var config struct {
			Routing struct {
				Rules []struct {
					Port, SourcePort, Network, OutboundTag string
					Source                                 []string
				}
			}
		}
		err := json.Unmarshal([]byte(body), &config)
		rules := config.Routing.Rules
		if code != http.StatusOK || err != nil || len(rules) != 5 ||
			rules[0].Port != "443,8050-8080" || rules[0].SourcePort != "12000,12010-12020" || rules[0].OutboundTag != "rw-reject" ||
			rules[0].Network != "tcp" || !slices.Equal(rules[0].Source, []string{"192.0.2.64/26"}) ||
			rules[1].Port != "8443" || rules[1].OutboundTag != "node-node" || rules[2].Port != "9001" || rules[2].OutboundTag != "rw-reject" ||
			rules[3].Port != "9000-9002" || rules[3].OutboundTag != "rw-direct" ||
			rules[4].Port != "" || rules[4].OutboundTag != "rw-reject" {
			t.Fatalf("downloaded Xray %s changed the port policy: HTTP %d, %v, %+v", version, code, err, rules)
		}
		outputID := "ports-" + strings.ReplaceAll(version, ".", "-")
		code, access, _ := req(t, user.c, "GET", base+"/outputs/"+outputID+"/access", "", nil)
		link, _ := access["singBoxURL"].(string)
		if code != http.StatusOK || !strings.HasSuffix(link, "/sing-box") {
			t.Fatal("publication did not offer an equivalent sing-box configuration")
		}
		if strings.HasPrefix(link, "/") {
			link = srv.URL + link
		}
		code, _, alternate := req(t, http.DefaultClient, "GET", link, "", nil)
		if code != http.StatusOK || !strings.Contains(alternate, "12010:12020") || !strings.Contains(alternate, "8000:8080") || !strings.Contains(alternate, "192.0.2.64/26") {
			t.Fatalf("downloaded sing-box configuration lost port ranges: HTTP %d", code)
		}
	}
}

func TestOutputXrayPortUnionComplementIsDelivered(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "xray-port-union-owner")
	base := srv.URL + "/api/me"
	profile := templateTestProfile("xray-port-union", render.Target{AdapterID: "xray", Version: render.ClientXrayVersion})
	profile.IR.DefaultAction = domain.ActionRef{Kind: "direct"}
	profile.IR.Rules = []domain.PolicyRule{
		{ID: "deny-union-complement", Match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{
			{Op: "or", Children: []domain.MatchExpression{
				{Op: "destination-port", Value: "9011"},
				{Op: "not", Children: []domain.MatchExpression{{Op: "destination-port", Value: "9010-9012"}}},
			}},
		}}, Action: domain.ActionRef{Kind: "reject"}},
	}
	if code, _, raw := req(t, user.c, "POST", base+"/profiles", user.csrf, profile); code != http.StatusOK {
		t.Fatalf("save port union: HTTP %d %s", code, raw)
	}
	type routeRule struct {
		Port        string
		OutboundTag string
	}
	expected := []routeRule{
		{Port: "9011", OutboundTag: "rw-direct"},
		{Port: "9010-9012", OutboundTag: "rw-reject"},
		{OutboundTag: "rw-direct"},
	}
	for _, version := range []string{render.ClientXrayVersion, render.HistoricalClientXrayVersion} {
		code, output, _ := req(t, user.c, "POST", base+"/outputs", user.csrf, map[string]any{
			"id": "union-" + strings.ReplaceAll(version, ".", "-"), "name": "Xray port union", "profileId": profile.ID,
			"target": render.Target{AdapterID: "xray", Version: version}, "mode": render.FullConfig,
		})
		if code != http.StatusCreated {
			t.Fatalf("publish Xray %s: HTTP %d (%v)", version, code, output["detail"])
		}
		code, _, body := req(t, http.DefaultClient, "GET", srv.URL+output["feedPath"].(string), "", nil)
		var config struct {
			Routing struct{ Rules []routeRule }
		}
		err := json.Unmarshal([]byte(body), &config)
		if code != http.StatusOK || err != nil || !slices.Equal(config.Routing.Rules, expected) {
			t.Fatalf("downloaded Xray %s changed the complemented union: HTTP %d, %v, %+v", version, code, err, config.Routing.Rules)
		}
	}
}
