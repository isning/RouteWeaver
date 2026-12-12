package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"strings"
	"testing"
)

func TestEndpointImpactReviewBindsDraftAndDependencies(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	tenant := inviteClient(t, s, srv, "endpoint-impact-reader")
	instance := domain.CoreInstance{ID: "impact-core", HostID: "impact-host", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	endpoint := domain.ManagedEndpoint{ID: "impact-listener", InstanceID: instance.ID, Name: "Shared entry", Sniff: true, Connection: domain.Connection{Host: "127.0.0.1", Port: 1080, Protocol: "socks"}}
	deployment := httpapi.ServerDeployment{ID: "impact-draft", Name: "Dependent deployment", IR: domain.ServerDeploymentIR{ID: "impact-draft", Programs: []domain.ServerProgram{{Instance: instance, Listener: endpoint}}}}
	for _, row := range []struct {
		kind, id string
		value    any
	}{{"core-instances", instance.ID, instance}, {"managed-endpoints", endpoint.ID, endpoint}, {"server-deployments", deployment.ID, deployment}, {"links", "impact-link", domain.Link{ID: "impact-link", From: endpoint.ID, To: "other"}}, {"published-routes", "impact-route", domain.PublishedRoute{ID: "impact-route", Name: "Dependent route", DeploymentID: deployment.ID, EndpointIDs: []string{endpoint.ID}}}} {
		if err := s.Put(row.kind, row.id, row.value); err != nil {
			t.Fatal(err)
		}
	}
	url := srv.URL + "/api/managed-endpoints/" + endpoint.ID
	call := func(method, path, revision, impact string, body any) (int, map[string]any, string) {
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		request, _ := http.NewRequest(method, path, reader)
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("If-Match", revision)
		request.Header.Set("X-Endpoint-Impact", impact)
		response, err := admin.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		raw, _ := io.ReadAll(response.Body)
		result := map[string]any{}
		_ = json.Unmarshal(raw, &result)
		return response.StatusCode, result, string(raw)
	}
	summaryCode, summary, _ := call("GET", url, "", "", nil)
	if summaryCode != 200 || summary["instanceId"] != instance.ID || summary["name"] != endpoint.Name {
		t.Fatalf("listener copy summary is incomplete or exposes credentials: %d", summaryCode)
	}
	code, opened, raw := call("GET", url+"/reveal", "", "", nil)
	if code != 200 {
		t.Fatal(code, raw)
	}
	revision, _ := opened["revisionToken"].(string)
	endpoint.Connection.Port = 2080
	endpoint.SniffProtocols = []string{"tls"}
	code, preview, raw := call("POST", url+"/impact", revision, "", endpoint)
	if code != 200 {
		t.Fatalf("impact preview: %d %s", code, raw)
	}
	if !strings.Contains(raw, "Dependent deployment") || !strings.Contains(raw, "Dependent route") || !strings.Contains(raw, "impact-link") || strings.Contains(raw, "private-impact-fixture") {
		t.Fatal("missing or unsafe impact", raw)
	}
	if !strings.Contains(raw, "流量识别") {
		t.Fatal("impact omitted the changed sniff protocol list")
	}
	token, _ := preview["reviewToken"].(string)
	if revision == "" || token == "" {
		t.Fatal("missing opened/draft review fences")
	}
	code, _, raw = call("PUT", url, revision, "", endpoint)
	if code != 409 {
		t.Fatal("unreviewed update accepted", code, raw)
	}
	changed := endpoint
	changed.Connection.Port = 3080
	code, _, raw = call("PUT", url, revision, token, changed)
	if code != 409 {
		t.Fatal("changed reviewed draft accepted", code, raw)
	}
	if err := s.Put("published-routes", "later-route", domain.PublishedRoute{ID: "later-route", Name: "New dependent", DeploymentID: deployment.ID}); err != nil {
		t.Fatal(err)
	}
	code, _, raw = call("PUT", url, revision, token, endpoint)
	if code != 409 {
		t.Fatal("new dependent did not invalidate impact", code, raw)
	}
	code, preview, raw = call("POST", url+"/impact", revision, "", endpoint)
	if code != 200 || !strings.Contains(raw, "New dependent") {
		t.Fatal(code, raw)
	}
	token = preview["reviewToken"].(string)
	deployment.Name = "Changed dependent name"
	if err := s.Put("server-deployments", deployment.ID, deployment); err != nil {
		t.Fatal(err)
	}
	code, _, raw = call("PUT", url, revision, token, endpoint)
	if code != 409 {
		t.Fatal("changed existing dependent did not invalidate impact", code, raw)
	}
	code, preview, raw = call("POST", url+"/impact", revision, "", endpoint)
	if code != 200 || !strings.Contains(raw, "Changed dependent name") {
		t.Fatal(code, raw)
	}
	token = preview["reviewToken"].(string)
	code, _, raw = call("PUT", url, revision, token, endpoint)
	if code != 200 {
		t.Fatal("reviewed save", code, raw)
	}
	code, _, raw = call("PUT", url, revision, token, endpoint)
	if code != 409 {
		t.Fatal("stale opened revision accepted", code, raw)
	}
	collision := endpoint
	collision.Name = "Conflicting listener copy"
	code, _, raw = call("POST", srv.URL+"/api/managed-endpoints", "", "", collision)
	if code != 409 {
		t.Fatal("POST bypass replaced existing endpoint", code, raw)
	}
	var saved domain.ManagedEndpoint
	if err := s.Get("managed-endpoints", endpoint.ID, &saved); err != nil || saved.Name != endpoint.Name {
		t.Fatalf("conflicting copy changed the saved listener: %v", err)
	}
	code, _, raw = req(t, tenant.c, "POST", url+"/impact", tenant.csrf, endpoint)
	if code != 403 || strings.Contains(raw, "Dependent route") {
		t.Fatal("tenant impact disclosure", code, raw)
	}
	code, _, raw = req(t, http.DefaultClient, "POST", url+"/impact", "", endpoint)
	if code != 401 {
		t.Fatal("unauthenticated impact", code, raw)
	}
	code, _, raw = call("GET", srv.URL+"/api/server-deployments/"+deployment.ID, "", "", nil)
	if code != 200 || !strings.Contains(raw, `"port":1080`) {
		t.Fatal("inventory edit changed deployment", code, raw)
	}
	code, opened, raw = call("GET", url+"/reveal", "", "", nil)
	if code != 200 {
		t.Fatal(code, raw)
	}
	revision = opened["revisionToken"].(string)
	t.Run("binding interface change", func(t *testing.T) {
		core := domain.CoreInstance{ID: "interface-core", HostID: instance.HostID, AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
		bound := domain.ManagedEndpoint{ID: "interface-listener", Name: "Bound listener", InstanceID: core.ID,
			Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.25", Port: 1080}}
		if err := s.Put("core-instances", core.ID, core); err != nil {
			t.Fatal(err)
		}
		if err := s.Put("managed-endpoints", bound.ID, bound); err != nil {
			t.Fatal(err)
		}
		listenerURL := srv.URL + "/api/managed-endpoints/" + bound.ID
		code, opened, raw := call("GET", listenerURL+"/reveal", "", "", nil)
		if code != 200 {
			t.Fatalf("open interface listener: %d %s", code, raw)
		}
		bound.ListenInterface = "eth1"
		code, impact, raw := call("POST", listenerURL+"/impact", opened["revisionToken"].(string), "", bound)
		if code != 200 || !reflect.DeepEqual(impact["changedFields"], []any{"绑定网卡"}) {
			t.Fatalf("impact omitted the changed network interface: %d %s", code, raw)
		}
	})
	if err := s.Put("server-deployments", "unknown-shape", map[string]any{"id": "unknown-shape", "futureEndpointRef": "private-unknown-reference"}); err != nil {
		t.Fatal(err)
	}
	code, _, raw = call("POST", url+"/impact", revision, "", endpoint)
	if code != 400 || strings.Contains(raw, "private-unknown-reference") {
		t.Fatal("unknown dependency shape not refused safely", code, raw)
	}
}

func TestEndpointFallbackInventoryRoundTrip(t *testing.T) {
	storage, srv := makeServer(t)
	admin := operatorClient()
	instance := domain.CoreInstance{ID: "fallback-core", HostID: "fallback-host", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	if err := storage.Put("core-instances", instance.ID, instance); err != nil {
		t.Fatal(err)
	}
	child := domain.ManagedEndpoint{ID: "fallback-child-listener", InstanceID: instance.ID, Name: "Fallback child",
		Connection: domain.Connection{Host: "127.0.0.1", Port: 8443, Protocol: "vless"}}
	if err := storage.Put("managed-endpoints", child.ID, child); err != nil {
		t.Fatal(err)
	}
	endpoint := domain.ManagedEndpoint{
		ID: "fallback-listener", InstanceID: instance.ID, Name: "Fallback listener", Authentication: "principals",
		Connection: domain.Connection{
			Host: "127.0.0.1", Port: 443, Protocol: "trojan",
			TLS: &domain.TLSOptions{Enabled: true, ALPN: []string{"http/1.1", "h2"}},
		},
		FallbackListenerID: child.ID,
		TLSMinVersion:      "1.3", TLSMaxVersion: "1.3",
		Fallbacks: []domain.ListenerFallback{
			{ALPN: "h2", TargetListenerID: child.ID},
			{ALPN: "http/1.1", Host: "127.0.0.1", Port: 8444},
		},
	}
	path := srv.URL + "/api/managed-endpoints"
	assertSaved := func(want domain.ManagedEndpoint) {
		t.Helper()
		code, _, raw := req(t, admin, "GET", path+"/"+want.ID+"/reveal", "", nil)
		var got domain.ManagedEndpoint
		if err := json.Unmarshal([]byte(raw), &got); code != 200 || err != nil {
			t.Fatalf("reveal fallback: status %d, decode %v", code, err)
		}
		if got.TLSMinVersion != want.TLSMinVersion || got.TLSMaxVersion != want.TLSMaxVersion || !reflect.DeepEqual(got.TLSCipherSuites, want.TLSCipherSuites) || !reflect.DeepEqual(got.TLSCurves, want.TLSCurves) {
			t.Fatalf("TLS bounds changed: %q–%q", got.TLSMinVersion, got.TLSMaxVersion)
		}
		if got.FallbackHost != want.FallbackHost || got.FallbackPort != want.FallbackPort || got.FallbackListenerID != want.FallbackListenerID ||
			!reflect.DeepEqual(got.Fallbacks, want.Fallbacks) {
			t.Fatalf("fallback fields changed: host %q, port %d, rules %+v",
				got.FallbackHost, got.FallbackPort, got.Fallbacks)
		}
	}
	endpoint.FallbackPort = 8080
	if code, _, raw := req(t, admin, "POST", path, "", endpoint); code != 422 {
		t.Fatalf("manual address beside a listener reference should be rejected: %d %s", code, raw)
	}
	endpoint.FallbackPort = 0
	if code, _, raw := req(t, admin, "POST", path, "", endpoint); code != 200 {
		t.Fatalf("create endpoint: %d %s", code, raw)
	}
	assertSaved(endpoint)

	endpoint.FallbackHost, endpoint.FallbackPort = "backend.example.test", 443
	endpoint.FallbackListenerID = ""
	endpoint.TLSMinVersion = "1.2"
	endpoint.TLSCurves = []string{"P384", "X25519"}
	endpoint.TLSCipherSuites = []string{"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256"}
	endpoint.Fallbacks = endpoint.Fallbacks[1:]
	fleetFixture{srv: srv}.updateEndpoint(t, endpoint)
	assertSaved(endpoint)
}

func TestEndpointClientCertificateModesAndPublication(t *testing.T) {
	_, srv := makeServer(t)
	admin := operatorClient()
	host := domain.Host{ID: "mtls-host", Name: "Synthetic host", Address: "127.0.0.1"}
	instance := domain.CoreInstance{ID: "mtls-core", HostID: host.ID, AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	material, _, ca := publishedSyntheticTLSWithCA(t)
	endpoint := domain.ManagedEndpoint{
		ID: "mtls-listener", InstanceID: instance.ID, Name: "Client certificate listener",
		Authentication: "principals", TLSClientCAPEM: ca, TLSClientAuth: domain.TLSClientAuthOptional,
		Connection: domain.Connection{Host: "127.0.0.1", Port: 18443, Protocol: "trojan",
			TLS: &domain.TLSOptions{Enabled: true, ServerName: "tls-entry.example"}},
	}
	post := func(path string, body any, status int) string {
		t.Helper()
		code, _, raw := req(t, admin, "POST", srv.URL+"/api/"+path, "", body)
		if code != status {
			t.Fatalf("POST %s: got %d, want %d: %s", path, code, status, raw)
		}
		return raw
	}
	assertSaved := func(want domain.ManagedEndpoint) {
		t.Helper()
		code, _, raw := req(t, admin, "GET", srv.URL+"/api/managed-endpoints/"+want.ID, "", nil)
		var got domain.ManagedEndpoint
		if err := json.Unmarshal([]byte(raw), &got); code != 200 || err != nil {
			t.Fatalf("read listener: status %d, decode %v", code, err)
		}
		if got.TLSClientAuth != want.TLSClientAuth || got.TLSClientCAPEM != want.TLSClientCAPEM {
			t.Fatalf("client authentication mode or CA changed after save: mode %q", got.TLSClientAuth)
		}
	}
	post("hosts", host, 200)
	post("core-instances", instance, 200)
	invalid := endpoint
	invalid.TLSClientCAPEM = ""
	post("managed-endpoints", invalid, 422)
	post("managed-endpoints", endpoint, 200)
	assertSaved(endpoint)

	for _, mode := range []string{domain.TLSClientAuthOptional, domain.TLSClientAuthRequired} {
		t.Run(mode, func(t *testing.T) {
			if endpoint.TLSClientAuth != mode {
				endpoint.TLSClientAuth = mode
				fleetFixture{srv: srv}.updateEndpoint(t, endpoint)
				assertSaved(endpoint)
			}
			deployment := httpapi.ServerDeployment{ID: "mtls-" + mode, Name: "Client certificate deployment",
				IR: domain.ServerDeploymentIR{SchemaVersion: "1.0", TopologyRevision: "1",
					Programs: []domain.ServerProgram{{Instance: instance, Listener: endpoint, TLS: material}}}}
			post("server-deployments", deployment, 200)
			route := map[string]any{"id": "mtls-route", "name": "Synthetic route", "deploymentId": deployment.ID,
				"endpointIds": []string{endpoint.ID}, "publicHost": "127.0.0.1", "publicPort": endpoint.Connection.Port}
			if mode == domain.TLSClientAuthRequired {
				raw := post("published-routes/preview", route, 422)
				if !strings.Contains(raw, "client certificate authentication") {
					t.Fatal("required client certificate was not reported as the publication blocker")
				}
				return
			}
			post("published-routes/preview", route, 200)
		})
	}
}

// Explicit fixture edit through the same opened-revision and impact review flow
// as an administrator. Never retries or repairs rejected mutations.
func (f fleetFixture) updateEndpoint(t *testing.T, endpoint domain.ManagedEndpoint) {
	t.Helper()
	client := operatorClient()
	url := f.srv.URL + "/api/managed-endpoints/" + endpoint.ID
	code, opened, raw := req(t, client, "GET", url, "", nil)
	if code != 200 {
		t.Fatalf("open endpoint: %d %s", code, raw)
	}
	revision, ok := opened["revisionToken"].(string)
	if !ok || revision == "" {
		t.Fatal("missing endpoint revision")
	}
	call := func(method, path, token string) map[string]any {
		t.Helper()
		body, err := json.Marshal(endpoint)
		if err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequest(method, path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("If-Match", revision)
		request.Header.Set("X-Endpoint-Impact", token)
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err = io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != 200 {
			t.Fatalf("%s endpoint: %d %s", method, response.StatusCode, body)
		}
		var out map[string]any
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	review := call("POST", url+"/impact", "")
	token, ok := review["reviewToken"].(string)
	if !ok || token == "" {
		t.Fatal("missing endpoint impact review token")
	}
	call("PUT", url, token)
}

func TestTUICListenerSettingsReviewAndPersistence(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	instance := domain.CoreInstance{ID: "tuic-core", HostID: "tuic-host", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	if err := s.Put("core-instances", instance.ID, instance); err != nil {
		t.Fatal(err)
	}
	endpoint := domain.ManagedEndpoint{
		ID: "tuic-listener", InstanceID: instance.ID, Name: "TUIC entry", Authentication: "principals",
		Connection: domain.Connection{Host: "127.0.0.1", Port: 4443, Protocol: "tuic", TLS: &domain.TLSOptions{Enabled: true}},
		TUIC:       &domain.TUICListenerOptions{AuthTimeout: "2500ms", Heartbeat: "1s", ZeroRTTHandshake: true},
	}
	collection := srv.URL + "/api/managed-endpoints"
	status, _, raw := req(t, admin, "POST", collection, "", endpoint)
	if status != http.StatusOK {
		t.Fatalf("create TUIC listener: %d %s", status, raw)
	}
	url := collection + "/" + endpoint.ID
	status, opened, raw := req(t, admin, "GET", url+"/reveal", "", nil)
	if status != http.StatusOK {
		t.Fatalf("open TUIC listener: %d %s", status, raw)
	}
	revision, _ := opened["revisionToken"].(string)
	if revision == "" {
		t.Fatal("listener revision missing")
	}
	endpoint.TUIC = &domain.TUICListenerOptions{AuthTimeout: "2500ms", Heartbeat: "2s", InitialPacketSize: 1250, DisablePathMTUDiscovery: true}
	submit := func(method, path, review string, endpoint domain.ManagedEndpoint) (int, []byte) {
		t.Helper()
		payload, err := json.Marshal(endpoint)
		if err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequest(method, path, bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("If-Match", revision)
		request.Header.Set("X-Endpoint-Impact", review)
		response, err := admin.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, body
	}
	invalid := endpoint
	invalid.TUIC = &domain.TUICListenerOptions{Heartbeat: "-1s"}
	if status, raw := submit("POST", url+"/impact", "", invalid); status < 400 || !strings.Contains(string(raw), "TUIC heartbeat") {
		t.Fatalf("invalid heartbeat was not rejected: %d %s", status, raw)
	}
	invalid.TUIC = &domain.TUICListenerOptions{InitialPacketSize: 1199}
	if status, raw := submit("POST", url+"/impact", "", invalid); status < 400 || !strings.Contains(string(raw), "TUIC initial packet size") {
		t.Fatalf("invalid initial QUIC packet size was not rejected: %d %s", status, raw)
	}
	status, body := submit("POST", url+"/impact", "", endpoint)
	var preview struct {
		ChangedFields []string
		ReviewToken   string
	}
	if status != http.StatusOK || json.Unmarshal(body, &preview) != nil ||
		!reflect.DeepEqual(preview.ChangedFields, []string{"TUIC 监听设置"}) || preview.ReviewToken == "" {
		t.Fatalf("TUIC update impact missing: %d %s", status, body)
	}
	if status, raw := submit("PUT", url, preview.ReviewToken, endpoint); status != http.StatusOK {
		t.Fatalf("save TUIC listener: %d %s", status, raw)
	}
	var stored domain.ManagedEndpoint
	if err := s.Get("managed-endpoints", endpoint.ID, &stored); err != nil || !reflect.DeepEqual(stored.TUIC, endpoint.TUIC) {
		t.Fatalf("TUIC options were not persisted: %+v, %v", stored.TUIC, err)
	}
	tls, _ := publishedSyntheticTLS(t)
	program := domain.ServerProgram{Instance: instance, Listener: stored, TLS: tls, DefaultAction: domain.ActionRef{Kind: "direct"}}
	program.Principals = []domain.ServerPrincipal{{
		SubjectID: "tuic-user", AccountID: "fixture", RouteID: "tuic-route", CredentialVersion: "v1",
		PolicyRevision: "rev-1", CycleID: "cycle-1",
		Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001", Password: "fixture-password"},
		Action:     domain.ActionRef{Kind: "direct"},
	}}
	artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
		ID: "tuic-publish", SchemaVersion: "1.0", TopologyRevision: "v1", Programs: []domain.ServerProgram{program},
	})
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Inbounds []struct {
			InitialPacketSize       int  `json:"initial_packet_size"`
			DisablePathMTUDiscovery bool `json:"disable_path_mtu_discovery"`
		}
	}
	if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil ||
		len(config.Inbounds) != 1 || config.Inbounds[0].InitialPacketSize != 1250 || !config.Inbounds[0].DisablePathMTUDiscovery {
		t.Fatalf("saved endpoint packet options did not reach the instance artifact: %+v, %v", config, err)
	}

}
