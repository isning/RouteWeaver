//go:build linux

package integration_test

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
)

func TestNativeShadowTLSConnectorTraffic(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	serverBinary := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	if serverBinary == "" {
		t.Skip("requires ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	}
	for _, mode := range []string{"authed", "all"} {
		t.Run("dynamic-"+mode, func(t *testing.T) {
			testNativeShadowTLSConnector(t, serverBinary, 3, true, mode)
		})
	}
	for version := 1; version <= 3; version++ {
		t.Run(fmt.Sprintf("per-user-v%d", version), func(t *testing.T) {
			testNativeShadowTLSConnector(t, serverBinary, version, true, "")
		})
	}
}

func testNativeShadowTLSConnector(t *testing.T, serverBinary string, version int, perUser bool, dynamicMode string) {
	t.Helper()
	clientVersion := render.ClientSingBoxVersion
	clientBinary := os.Getenv("ROUTEWEAVER_SINGBOX_1_14_4_BIN")
	if clientBinary == "" {
		clientVersion = render.SingBoxVersion
		clientBinary = os.Getenv("ROUTEWEAVER_SINGBOX_BIN")
	}
	if clientBinary == "" {
		t.Skip("requires client sing-box binary (ROUTEWEAVER_SINGBOX_1_14_4_BIN or ROUTEWEAVER_SINGBOX_BIN)")
	}
	caPath, certPEM, keyPEM := loopbackCertificate(t, "cover.fixture.test")
	ca, err := os.ReadFile(caPath)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		t.Fatal(err)
	}
	cover := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	cover.TLS = &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12}
	cover.StartTLS()
	t.Cleanup(cover.Close)
	coverPort := cover.Listener.Addr().(*net.TCPAddr).Port

	const outerSecret = "fixture-shadowtls"
	innerSecret := "fixture-shadowsocks"
	outerPort := reservedUoTTestPort(t)
	exitInstance := domain.CoreInstance{ID: "shadow-exit", HostID: "fixture", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	wrap := &domain.ShadowTLSListener{Version: version, HandshakeHost: "127.0.0.1", HandshakePort: coverPort, Strict: version == 3}
	if version != 1 {
		wrap.Password = outerSecret
	}
	wrapped := domain.ServerProgram{Instance: exitInstance,
		Listener: domain.ManagedEndpoint{ID: "wrapped", InstanceID: exitInstance.ID, Name: "Wrapped", ShadowTLS: wrap,
			Connection: domain.Connection{Host: "127.0.0.1", Port: outerPort, Protocol: "shadowsocks", Method: "2022-blake3-aes-128-gcm"}},
		DefaultAction:     domain.ActionRef{Kind: "direct"},
		DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}}
	var issued, peerIssued domain.Connection
	if version > 1 {
		wrap.HandshakeTargets = []domain.ShadowTLSHandshakeTarget{{ServerName: "cover.fixture.test", Host: "127.0.0.1", Port: coverPort}}
		wrap.HandshakePort = reservedUoTTestPort(t)
		if version == 3 {
			wrap.WildcardSNI = "all"
			wrap.HandshakeHost, wrap.HandshakePort = "", 0
		}
	}
	key := func(value byte) string {
		data := make([]byte, 16)
		data[0] = value
		return base64.StdEncoding.EncodeToString(data)
	}
	wrapped.Listener.Authentication = "principals"
	wrapped.Listener.Connection.Password = key(1)
	wrap.ServerName = "localhost"
	if version > 1 {
		wrap.ServerName = "cover.fixture.test"
	}
	principal := domain.ServerPrincipal{SubjectID: "fixture-user", AccountID: "fixture-user",
		RouteID: "shadow", CredentialVersion: "v1", PolicyRevision: "policy-1", CycleID: "cycle-1",
		Credential: domain.PrincipalCredential{Password: key(2)},
		Action:     domain.ActionRef{Kind: "direct"}}
	wrapped.Principals = []domain.ServerPrincipal{principal}
	if perUser {
		peer := principal
		peer.SubjectID, peer.AccountID, peer.Credential.Password = "fixture-peer", "fixture-peer", key(3)
		wrapped.Principals = append(wrapped.Principals, peer)
		peerIssued, err = domain.PublicPrincipalConnection(domain.PublishedRoute{ID: "shadow",
			Path: domain.RoutePath{Entry: wrapped.Listener.ID}, PublicHost: "127.0.0.1", PublicPort: outerPort}, wrapped.Listener, peer)
		if err != nil {
			t.Fatal(err)
		}
	}
	issued, err = domain.PublicPrincipalConnection(domain.PublishedRoute{ID: "shadow",
		Path: domain.RoutePath{Entry: wrapped.Listener.ID}, PublicHost: "127.0.0.1", PublicPort: outerPort}, wrapped.Listener, principal)
	if err != nil {
		t.Fatal(err)
	}
	innerSecret = issued.Password
	var dialObserver *mixedSOCKSPeer
	const dynamicTarget = "cover.fixture.test:443"
	if dynamicMode != "" {
		wrap.WildcardSNI = dynamicMode
		wrap.HandshakeTargets = nil
		if dynamicMode == "authed" {
			wrap.HandshakeHost, wrap.HandshakePort = "127.0.0.1", coverPort
		} else {
			wrap.HandshakeHost, wrap.HandshakePort = "", 0
		}
		dialObserver = mixedSOCKSProxyForTarget(t, cover.Listener.Addr().String(), dynamicTarget, 23)
	}
	sibling := domain.ServerProgram{Instance: exitInstance,
		Listener: domain.ManagedEndpoint{ID: "sibling", InstanceID: exitInstance.ID, Name: "Sibling",
			Connection: domain.Connection{Host: "127.0.0.1", Port: reservedUoTTestPort(t), Protocol: "socks", Username: "fixture-sibling", Password: "fixture-auth"}},
		DefaultAction:     domain.ActionRef{Kind: "reject"},
		DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}}
	apply, _ := openOwnedFixtureCore(t, exitInstance.ID, exitInstance.AdapterID, exitInstance.Version, serverBinary)
	redeploy := func(generation uint64) {
		t.Helper()
		artifacts, err := renderNativeServer(domain.ServerDeploymentIR{
			SchemaVersion: "1.0", ID: "shadow-exit", TopologyRevision: fmt.Sprint(generation), Programs: []domain.ServerProgram{wrapped, sibling}})
		if err != nil {
			t.Fatal(err)
		}
		for i := range artifacts {
			artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, exitInstance.ID+"/")
		}
		// Route handshake dials through a loopback observer so the requested
		// name and port remain visible without public DNS or a privileged bind.
		if dialObserver != nil && len(wrapped.Principals) > 0 {
			var cfg struct {
				Inbounds  []map[string]any
				Outbounds []map[string]any
			}
			var tree map[string]json.RawMessage
			content := []byte(artifacts[0].Content)
			if json.Unmarshal(content, &cfg) != nil || json.Unmarshal(content, &tree) != nil {
				t.Fatal("cannot inspect generated test configuration")
			}
			for _, inbound := range cfg.Inbounds {
				if inbound["type"] == "shadowtls" {
					handshake, _ := inbound["handshake"].(map[string]any)
					if handshake == nil {
						handshake = map[string]any{}
						inbound["handshake"] = handshake
					}
					handshake["detour"] = "fixture-dial-observer"
				}
			}
			addr := dialObserver.listener.Addr().(*net.TCPAddr)
			cfg.Outbounds = append(cfg.Outbounds, map[string]any{
				"type": "socks", "tag": "fixture-dial-observer", "server": addr.IP.String(), "server_port": addr.Port,
				"username": dialObserver.username, "password": dialObserver.password,
			})
			tree["inbounds"], err = json.Marshal(cfg.Inbounds)
			if err != nil {
				t.Fatal(err)
			}
			tree["outbounds"], err = json.Marshal(cfg.Outbounds)
			if err != nil {
				t.Fatal(err)
			}
			content, err = json.Marshal(tree)
			if err != nil {
				t.Fatal(err)
			}
			artifacts[0].Content = string(content)
		}
		state, err := apply(generation, artifacts)
		requireOwnedActivation(t, exitInstance.ID, state, err)
	}
	redeploy(1)

	var backendRequests atomic.Int64
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		backendRequests.Add(1)
		fmt.Fprint(w, "shadowtls tunneled")
	}))
	t.Cleanup(backend.Close)
	siblingProxy := &url.URL{Scheme: "socks5",
		Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(sibling.Listener.Connection.Port)),
		User: url.UserPassword("fixture-sibling", "fixture-auth")}
	siblingClient := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(siblingProxy)}, Timeout: 3 * time.Second}
	if response, err := siblingClient.Get(backend.URL); err == nil {
		response.Body.Close()
		t.Fatal("the sibling listener used the wrapped listener's direct rule")
	}
	if backendRequests.Load() != 0 {
		t.Fatal("the sibling listener reached the backend despite its reject policy")
	}
	t.Run("export and re-import client profile", func(t *testing.T) {
		c := domain.Connection{Protocol: "shadowsocks", Host: "127.0.0.1", Port: outerPort,
			Method: "aes-128-gcm", Password: innerSecret, UDPOverTCPVersion: 2,
			ShadowTLS: &domain.ShadowTLSClient{Version: version, ServerName: "localhost", Password: wrap.Password}}
		if perUser {
			c = issued
		}
		profile := domain.ClientProfileIR{SchemaVersion: "1.0", ID: "shadow", OwnerID: "fixture", Name: "Shadow", Revision: "1",
			Endpoints:     []domain.ClientEndpoint{{ID: "proxy", Name: "Proxy", OwnerID: "fixture", Origin: "imported", Connection: c}},
			DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "proxy"}}
		exported, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: clientVersion}, render.NodesOnly)
		if err != nil {
			t.Fatal(err)
		}
		imported, err := importer.Parse(importer.Request{SourceID: "shadow", OwnerID: "fixture", SnapshotID: "fixture",
			Format: "sing-box", Data: []byte(exported.Artifacts[0].Content)})
		if err != nil || len(imported.Snapshot.Endpoints) != 1 {
			t.Fatalf("could not restore the combined node: %v", err)
		}
		port := runNativeTLSClient(t, clientVersion, clientBinary, imported.Snapshot.Endpoints[0].Connection, ca)
		address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		proxy := &url.URL{Scheme: "socks5", Host: address}
		client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}, Timeout: 3 * time.Second}
		response, err := client.Get(backend.URL)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil || string(body) != "shadowtls tunneled" {
			t.Fatalf("full config did not reach the backend: %q, %v", body, err)
		}
		assertSOCKSUDPEcho(t, address, "", "")
	})
	if dialObserver != nil {
		before := dialObserver.snapshot()
		if before.Target != dynamicTarget || before.Connected == 0 {
			t.Fatalf("dynamic SNI did not reach the expected local observer: %+v", before)
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(ca) {
			t.Fatal("invalid fixture CA")
		}
		address := net.JoinHostPort("127.0.0.1", strconv.Itoa(outerPort))
		raw, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", address, &tls.Config{
			RootCAs: roots, ServerName: wrap.ServerName, MinVersion: tls.VersionTLS13,
		})
		if raw != nil {
			raw.Close()
		}
		after := dialObserver.snapshot()
		if dynamicMode == "all" {
			if err != nil || after.Target != dynamicTarget || after.Connected <= before.Connected {
				t.Fatalf("all mode did not use SNI for plain TLS: %+v, %v", after, err)
			}
		} else if after.Target != cover.Listener.Addr().String() || after.RejectedTarget <= before.RejectedTarget {
			t.Fatalf("authed mode did not use the default target for plain TLS: %+v, %v", after, err)
		}
		return
	}
	for _, tc := range []struct {
		name                   string
		wrongOuter, wrongInner bool
	}{
		{name: "valid"},
		{name: "invalid outer password", wrongOuter: true},
		{name: "invalid inner password", wrongInner: true},
	} {
		if tc.wrongOuter && version == 1 {
			continue
		}
		allowed := !tc.wrongOuter && !tc.wrongInner
		t.Run(tc.name, func(t *testing.T) {
			port := reservedUoTTestPort(t)
			instance := domain.CoreInstance{ID: "shadow-entry", HostID: "fixture", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
			tunnel := domain.Connection{Protocol: "shadowtls", Host: "127.0.0.1", Port: outerPort, ShadowTLSVersion: version,
				TLS: &domain.TLSOptions{Enabled: true, ServerName: "localhost"}}
			if perUser {
				tunnel.TLS.ServerName = wrap.ServerName
			}
			if version != 1 {
				tunnel.Password = outerSecret
			}
			if tc.wrongOuter {
				tunnel.Password = "fixture-wrong"
			}
			innerPassword := innerSecret
			if tc.wrongInner {
				innerPassword = "fixture-wrong-inner"
				if perUser {
					innerPassword = wrapped.Listener.Connection.Password
				}
			}
			program := domain.ServerProgram{Instance: instance,
				Listener: domain.ManagedEndpoint{ID: "entry", InstanceID: instance.ID, Name: "Entry",
					Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: port, Username: "fixture", Password: "fixture-auth"}},
				Connectors: []domain.ServerConnector{
					{ID: "shadow", Connection: tunnel},
					// The detour supplies the raw stream. Connecting directly to this port would fail.
					{ID: "proxy", Via: "shadow", Connection: domain.Connection{Protocol: "shadowsocks", Host: "127.0.0.1", Port: 1,
						Method: wrapped.Listener.Connection.Method, Password: innerPassword, UDPOverTCPVersion: 2}},
				},
				DefaultAction:     domain.ActionRef{Kind: "forward", Ref: "proxy"},
				DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}}
			artifacts, err := renderNativeServer(domain.ServerDeploymentIR{
				SchemaVersion: "1.0", ID: "shadow-test", TopologyRevision: "1", Programs: []domain.ServerProgram{program}})
			if err != nil {
				t.Fatal(err)
			}
			for i := range artifacts {
				artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, instance.ID+"/")
				if artifacts[i].Path != "config.json" {
					continue
				}
				var cfg map[string]any
				if err := json.Unmarshal([]byte(artifacts[i].Content), &cfg); err != nil {
					t.Fatal(err)
				}
				for _, raw := range cfg["outbounds"].([]any) {
					out := raw.(map[string]any)
					if out["tag"] == "shadow" {
						out["tls"].(map[string]any)["certificate_path"] = "fixture-ca.pem"
					}
				}
				config, err := json.Marshal(cfg)
				if err != nil {
					t.Fatal(err)
				}
				artifacts[i].Content = string(config)
			}
			artifacts = append(artifacts, domain.Artifact{Path: "fixture-ca.pem", Content: string(ca)})
			passwordTLSRunOwned(t, instance.ID, render.ManagedSingBoxVersion, serverBinary, artifacts)
			address := "127.0.0.1:" + strconv.Itoa(port)
			proxy := &url.URL{Scheme: "socks5", Host: address, User: url.UserPassword("fixture", "fixture-auth")}
			client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}, Timeout: 3 * time.Second}
			before := backendRequests.Load()
			res, err := client.Get(backend.URL)
			if allowed {
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				body, readErr := io.ReadAll(res.Body)
				if readErr != nil || string(body) != "shadowtls tunneled" {
					t.Fatalf("TCP did not reach backend through ShadowTLS: %q, %v", body, readErr)
				}
			} else if err == nil {
				res.Body.Close()
				t.Fatal("wrong chain credential returned a TCP response")
			}
			assertSOCKSUDPEchoOutcome(t, address, "fixture", "fixture-auth", allowed)
			if !allowed && backendRequests.Load() != before {
				t.Fatal("wrong chain credential reached TCP backend")
			}
		})
	}
	if perUser {
		probe := func(name string, c domain.Connection, allowed bool) {
			t.Run(name, func(t *testing.T) {
				port := runNativeTLSClient(t, clientVersion, clientBinary, c, ca)
				address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
				proxy := &url.URL{Scheme: "socks5", Host: address}
				client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}, Timeout: 3 * time.Second}
				before := backendRequests.Load()
				response, err := client.Get(backend.URL)
				if response != nil {
					response.Body.Close()
				}
				if (err == nil) != allowed || (!allowed && backendRequests.Load() != before) {
					t.Fatalf("TCP access after credential update: allowed=%v, error=%v", allowed, err)
				}
				assertSOCKSUDPEchoOutcome(t, address, "", "", allowed)
			})
		}
		probe("peer before revocation", peerIssued, true)
		wrapped.Principals = wrapped.Principals[:1]
		redeploy(2)
		probe("revoked peer", peerIssued, false)
		probe("remaining user", issued, true)
		wrapped.Principals = nil
		redeploy(3)
		address := net.JoinHostPort("127.0.0.1", strconv.Itoa(outerPort))
		if connection, err := net.DialTimeout("tcp", address, time.Second); err == nil {
			connection.Close()
			t.Fatal("the public ShadowTLS port stayed open after the last user was removed")
		}
		siblingAddress := net.JoinHostPort("127.0.0.1", strconv.Itoa(sibling.Listener.Connection.Port))
		connection, err := net.DialTimeout("tcp", siblingAddress, time.Second)
		if err != nil {
			t.Fatalf("removing the wrapped listener affected its sibling: %v", err)
		}
		connection.Close()
	}
}

func runNativeTLSClient(t *testing.T, version, binary string, c domain.Connection, ca []byte) int {
	t.Helper()
	port := reservedUoTTestPort(t)
	profile := domain.ClientProfileIR{
		SchemaVersion: "1.0", ID: "shadow-client", OwnerID: "fixture", Name: "Shadow Client", Revision: "1",
		Endpoints:     []domain.ClientEndpoint{{ID: "proxy", Name: "Proxy", OwnerID: "fixture", Origin: "imported", Connection: c}},
		DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "proxy"},
		Runtime:       domain.ClientRuntime{MixedPort: port},
	}
	rendered, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: version}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(rendered.Artifacts[0].Content), &cfg); err != nil {
		t.Fatal(err)
	}
	for _, raw := range cfg["outbounds"].([]any) {
		out := raw.(map[string]any)
		if tlsObj, ok := out["tls"].(map[string]any); ok {
			tlsObj["certificate_path"] = "fixture-ca.pem"
		}
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	passwordTLSRunClient(t, binary, []domain.Artifact{{Path: "config.json", Content: string(encoded)}, {Path: "fixture-ca.pem", Content: string(ca)}})
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		conn, dialErr := net.DialTimeout("tcp4", address, 100*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			return port
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("native sing-box client did not start listening on %s", address)
	return 0
}
