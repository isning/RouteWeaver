//go:build linux

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routeweaver/internal/agent"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
)

// Generated client -> password-TLS listener -> loopback origin. CA trust belongs only to
// this fixture. Parser success is deliberately tested separately from traffic.
func TestNativeHysteria2Loopback(t *testing.T)       { nativePasswordTLSLoopback(t, "hysteria2") }
func TestNativeTUICStreamRelayLoopback(t *testing.T) { nativePasswordTLSLoopback(t, "tuic") }
func TestNativeAnyTLSLoopback(t *testing.T)          { nativePasswordTLSLoopback(t, "anytls") }

func TestNativeHysteriaV1ShareLinkLoopback(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	serverBinary := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	if serverBinary == "" {
		t.Skip("requires ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	}
	clientBinary := os.Getenv("ROUTEWEAVER_SINGBOX_BIN")
	if clientBinary == "" {
		t.Fatal("requested Hysteria v1 runtime gate requires exact compatibility client")
	}
	var hits atomic.Int64
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		io.WriteString(w, "hysteria-v1-loopback-payload")
	}))
	defer origin.Close()
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serverPort := udp.LocalAddr().(*net.UDPAddr).Port
	udp.Close()
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	clientPort := tcp.Addr().(*net.TCPAddr).Port
	tcp.Close()
	caPath, certificate, key := loopbackCertificate(t)
	const password = "synthetic-hysteria-v1-password"
	serverProgram := domain.ServerProgram{
		Instance:          domain.CoreInstance{ID: "server", HostID: "local-host", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
		DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
		Listener: domain.ManagedEndpoint{ID: "hysteria-v1-entry", InstanceID: "server", Name: "Hysteria v1", Authentication: "principals",
			Connection: domain.Connection{Protocol: "hysteria", Host: "127.0.0.1", Port: serverPort, TLS: &domain.TLSOptions{Enabled: true, ALPN: []string{"h3"}}, Hysteria: &domain.HysteriaOptions{UpMbps: 100, DownMbps: 100}}},
		Principals: []domain.ServerPrincipal{{SubjectID: "fixture-user", AccountID: "fixture-account", RouteID: "fixture-route", CredentialVersion: "v1", PolicyRevision: "policy-1", CycleID: "cycle-1",
			Credential: domain.PrincipalCredential{Password: password}, Action: domain.ActionRef{Kind: "direct"}}},
		DefaultAction: domain.ActionRef{Kind: "direct"},
		TLS:           &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: certificate, PrivateKeyPEM: key},
	}
	artifacts, err := renderNativeServer(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "hysteria-v1-native", TopologyRevision: "1", Programs: []domain.ServerProgram{serverProgram}})
	if err != nil {
		t.Fatal(err)
	}
	for i := range artifacts {
		artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, "server/")
	}
	checkDir := t.TempDir()
	for _, artifact := range artifacts {
		path := filepath.Join(checkDir, filepath.FromSlash(artifact.Path))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(artifact.Content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := exec.Command(serverBinary, "check", "--config", "config.json", "--policy", "entry-policy.json")
	check.Dir = checkDir
	if output, err := check.CombinedOutput(); err != nil {
		t.Fatalf("sing-box rejected generated Hysteria v1 configuration: %v\n%s", err, output)
	}
	stopServer := passwordTLSRunOwned(t, "hysteria-v1-server", render.ManagedSingBoxVersion, serverBinary, artifacts)

	connection := domain.Connection{Protocol: "hysteria", Host: "127.0.0.1", Port: serverPort, Password: password,
		TLS: &domain.TLSOptions{Enabled: true, ServerName: "localhost", ALPN: []string{"h3"}}, Hysteria: &domain.HysteriaOptions{UpMbps: 100, DownMbps: 100}}
	profile := domain.ClientProfileIR{SchemaVersion: "1.0", ID: "hysteria-v1-client", Name: "Fixture", OwnerID: "fixture", Revision: "1",
		Endpoints:     []domain.ClientEndpoint{{ID: "endpoint", Name: "Fixture", OwnerID: "fixture", Origin: "imported", Connection: connection}},
		DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "endpoint"}, Runtime: domain.ClientRuntime{MixedPort: clientPort}}
	links := render.ClientShareLinks(profile, map[string]string{"endpoint": "Fixture"})
	imported, err := importer.Parse(importer.Request{SourceID: "fixture", OwnerID: profile.OwnerID, SnapshotID: "hysteria-v1-share", Format: "uri-list", Data: []byte(links)})
	if err != nil || !imported.Complete || len(imported.Snapshot.Endpoints) != 1 {
		t.Fatalf("import generated Hysteria v1 share link: %v", err)
	}
	profile.Endpoints[0].Connection = imported.Snapshot.Endpoints[0].Connection
	clientConfig, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal([]byte(clientConfig.Artifacts[0].Content), &config); err != nil {
		t.Fatal(err)
	}
	for _, raw := range config["outbounds"].([]any) {
		out := raw.(map[string]any)
		if out["type"] == "hysteria" {
			out["tls"].(map[string]any)["certificate_path"] = "fixture-ca.pem"
		}
	}
	encoded, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := os.ReadFile(caPath)
	if err != nil {
		t.Fatal(err)
	}
	clientArtifacts := []domain.Artifact{{Path: "config.json", Content: string(encoded)}, {Path: "fixture-ca.pem", Content: string(ca)}}
	stopClient := passwordTLSRunClientPort(t, clientBinary, clientPort, clientArtifacts)
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", clientPort))
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	response, err := client.Get(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK || string(body) != "hysteria-v1-loopback-payload" || hits.Load() != 1 {
		t.Fatalf("Hysteria v1 HTTP roundtrip: status=%d body=%q error=%v origin_hits=%d", response.StatusCode, body, err, hits.Load())
	}
	stopClient()
	stopServer()
}

func nativePasswordTLSLoopback(t *testing.T, protocol string) {
	t.Helper()
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	serverBinary := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	if serverBinary == "" {
		t.Skip("requires ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	}
	clientBinary := os.Getenv("ROUTEWEAVER_SINGBOX_BIN")
	if clientBinary == "" {
		t.Fatal("requested password-TLS runtime gate requires exact compatibility client")
	}
	scenarios := []string{"roundtrip-and-stop", "wrong-password", "wrong-server-name"}
	if protocol == "tuic" {
		scenarios = []string{"roundtrip-and-stop", "udp-only", "tcp-only"}
	}
	for _, scenario := range scenarios {
		t.Run(scenario, func(t *testing.T) {
			var hits atomic.Int64
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				io.WriteString(w, "password-tls-loopback-payload")
			}))
			defer origin.Close()
			var serverPort, alternatePort int
			if protocol == "hysteria2" || protocol == "tuic" {
				udp, err := net.ListenPacket("udp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				serverPort = udp.LocalAddr().(*net.UDPAddr).Port
				if protocol == "hysteria2" && scenario == "roundtrip-and-stop" {
					alternate, err := net.ListenPacket("udp4", "127.0.0.1:0")
					if err != nil {
						udp.Close()
						t.Fatal(err)
					}
					alternatePort = alternate.LocalAddr().(*net.UDPAddr).Port
					alternate.Close()
				}
				udp.Close()
			} else {
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				serverPort = listener.Addr().(*net.TCPAddr).Port
				listener.Close()
			}
			tcp, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			clientPort := tcp.Addr().(*net.TCPAddr).Port
			tcp.Close()
			caPath, certificate, key := loopbackCertificate(t)
			connection := domain.Connection{Protocol: protocol, Host: "127.0.0.1", Port: serverPort, Password: "synthetic-loopback-password", TLS: &domain.TLSOptions{Enabled: true, ServerName: "localhost"}}
			if alternatePort != 0 {
				connection.Hysteria2 = &domain.Hysteria2Options{
					Obfs: &domain.ObfuscationOptions{Type: "gecko", Password: "synthetic-gecko-fixture"},
				}
			}
			if protocol == "tuic" {
				connection.UUID = "00000000-0000-4000-8000-000000000001"
			}
			if protocol == "anytls" {
				connection.TLS.ALPN = []string{"http/1.1"}
			}
			program := domain.ServerProgram{Instance: domain.CoreInstance{ID: "server", HostID: "local-host", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}, Listener: domain.ManagedEndpoint{ID: "entry", InstanceID: "server", Name: "Fixture", Connection: connection}, DefaultAction: domain.ActionRef{Kind: "direct"}, TLS: &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: certificate, PrivateKeyPEM: key}}
			if protocol == "tuic" {
				program.Listener.TUIC = &domain.TUICListenerOptions{ZeroRTTHandshake: true, InitialPacketSize: 1250, DisablePathMTUDiscovery: true}
			}
			programs := []domain.ServerProgram{program}
			if alternatePort != 0 {
				program.Listener.Hysteria2 = &domain.Hysteria2ListenerOptions{IgnoreClientBandwidth: true, BBRProfile: "conservative"}
				serverOptions := *connection.Hysteria2
				serverObfs := *serverOptions.Obfs
				serverObfs.MinPacketSize, serverObfs.MaxPacketSize = 560, 1180
				serverOptions.Obfs = &serverObfs
				serverOptions.InitialPacketSize, serverOptions.DisablePathMTUDiscovery = 1250, true
				program.Listener.Connection.Hysteria2 = &serverOptions
				program.Listener.Authentication = "principals"
				program.Principals = []domain.ServerPrincipal{{
					SubjectID: "hy2-entry", AccountID: "fixture-account", RouteID: "fixture-route", CredentialVersion: "v1",
					PolicyRevision: "policy-1", CycleID: "cycle-1",
					Credential: domain.PrincipalCredential{Password: connection.Password},
					Action:     domain.ActionRef{Kind: "direct"},
				}}
				program.Listener.Connection.Password = ""
				programs[0] = program
				alternate := program
				alternate.Listener.ID = "entry-alternate"
				alternate.Listener.Connection.Port = alternatePort
				alternate.Principals = []domain.ServerPrincipal{{
					SubjectID: "hy2-alternate", AccountID: "fixture-account", RouteID: "fixture-route", CredentialVersion: "v1",
					PolicyRevision: "policy-1", CycleID: "cycle-1",
					Credential: domain.PrincipalCredential{Password: connection.Password},
					Action:     domain.ActionRef{Kind: "direct"},
				}}
				programs = append(programs, alternate)
			}
			material, err := renderNativeServer(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "password-tls-loopback", TopologyRevision: "1", Programs: programs})
			if err != nil {
				t.Fatal(err)
			}
			for i := range material {
				material[i].Path = strings.TrimPrefix(material[i].Path, "server/")
			}
			stopServer := passwordTLSRunOwned(t, "server", render.ManagedSingBoxVersion, serverBinary, material)
			if scenario == "wrong-password" {
				connection.Password = "incorrect-synthetic-password"
			}
			if scenario == "wrong-server-name" {
				connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "wrong.fixture.invalid"}
			}
			profile := domain.ClientProfileIR{SchemaVersion: "1.0", ID: "password-tls-client", Name: "Fixture", OwnerID: "fixture", Revision: "1", Endpoints: []domain.ClientEndpoint{{ID: "endpoint", Name: "Fixture", OwnerID: "fixture", Origin: "imported", Connection: connection}}, DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "endpoint"}, Runtime: domain.ClientRuntime{MixedPort: clientPort}}
			if alternatePort != 0 {
				profile.Endpoints[0].Connection.Hysteria2.ServerPorts = []string{fmt.Sprint(serverPort), fmt.Sprint(alternatePort)}
				link := render.ClientShareLinks(profile, map[string]string{"endpoint": "Fixture"})
				imported, err := importer.Parse(importer.Request{SourceID: "fixture", OwnerID: profile.OwnerID, SnapshotID: "ports",
					Format: "uri-list", Data: []byte(link)})
				if err != nil || !imported.Complete || len(imported.Snapshot.Endpoints) != 1 {
					t.Fatalf("import multi-port share link: %v", err)
				}
				profile.Endpoints[0].Connection = imported.Snapshot.Endpoints[0].Connection
				profile.Endpoints[0].Connection.Hysteria2.Obfs.MinPacketSize = 540
				profile.Endpoints[0].Connection.Hysteria2.Obfs.MaxPacketSize = 1150
				profile.Endpoints[0].Connection.Hysteria2.BBRProfile = "aggressive"
				profile.Endpoints[0].Connection.Hysteria2.InitialPacketSize = 1280
				profile.Endpoints[0].Connection.Hysteria2.DisablePathMTUDiscovery = true
				if render.ClientShareLinks(profile, map[string]string{"endpoint": "Fixture"}) != "" {
					t.Fatal("share URL silently omitted the custom Gecko packet sizes")
				}
				nodeConfig, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.NodesOnly)
				if err != nil {
					t.Fatal(err)
				}
				imported, err = importer.Parse(importer.Request{SourceID: "fixture", OwnerID: profile.OwnerID, SnapshotID: "gecko-packets",
					Format: "sing-box", Data: []byte(nodeConfig.Artifacts[0].Content)})
				if err != nil || !imported.Complete || len(imported.Snapshot.Endpoints) != 1 {
					t.Fatalf("import Gecko node configuration: %v", err)
				}
				profile.Endpoints[0].Connection = imported.Snapshot.Endpoints[0].Connection
				obfs := profile.Endpoints[0].Connection.Hysteria2.Obfs
				if obfs == nil || obfs.MinPacketSize != 540 || obfs.MaxPacketSize != 1150 ||
					profile.Endpoints[0].Connection.Hysteria2.BBRProfile != "aggressive" || profile.Endpoints[0].Connection.Hysteria2.InitialPacketSize != 1280 || !profile.Endpoints[0].Connection.Hysteria2.DisablePathMTUDiscovery {
					t.Fatal("native node import did not retain the Gecko packet sizes")
				}
			}
			if protocol == "tuic" {
				profile.Endpoints[0].Connection.TUIC = &domain.TUICOptions{UDPOverStream: true, ZeroRTTHandshake: true, Heartbeat: "1s", InitialPacketSize: 1280, DisablePathMTUDiscovery: true}
				if scenario == "udp-only" {
					profile.Endpoints[0].Connection.TUIC.Network = "udp"
				} else if scenario == "tcp-only" {
					profile.Endpoints[0].Connection.TUIC.Network = "tcp"
					profile.Endpoints[0].Connection.TUIC.UDPOverStream = false
				}
			}
			rendered, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, render.FullConfig)
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err = json.Unmarshal([]byte(rendered.Artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			// Only extend the test process's trust. Do not disable certificate checking.
			for _, raw := range config["outbounds"].([]any) {
				out := raw.(map[string]any)
				if out["type"] == protocol {
					out["tls"].(map[string]any)["certificate_path"] = "fixture-ca.pem"
				}
			}
			encoded, err := json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			ca, err := os.ReadFile(caPath)
			if err != nil {
				t.Fatal(err)
			}
			passwordTLSRunClientPort(t, clientBinary, clientPort, []domain.Artifact{{Path: "config.json", Content: string(encoded)}, {Path: "fixture-ca.pem", Content: string(ca)}})
			proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", clientPort))
			transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: 4 * time.Second}
			request := func() (string, error) {
				resp, e := client.Get(origin.URL)
				if e != nil {
					return "", e
				}
				defer resp.Body.Close()
				body, e := io.ReadAll(resp.Body)
				if resp.StatusCode != 200 {
					return "", fmt.Errorf("proxy status %d", resp.StatusCode)
				}
				return string(body), e
			}
			if scenario == "udp-only" {
				if _, err := request(); err == nil || hits.Load() != 0 {
					t.Fatal("UDP-only TUIC allowed a TCP request")
				}
				assertSOCKSUDPEcho(t, fmt.Sprintf("127.0.0.1:%d", clientPort), "", "")
				return
			}
			body, err := request()
			if scenario != "roundtrip-and-stop" && scenario != "tcp-only" {
				if err == nil || hits.Load() != 0 {
					t.Fatalf("invalid credentials reached origin: body=%q error=%v hits=%d", body, err, hits.Load())
				}
				return
			}
			if err != nil || body != "password-tls-loopback-payload" || hits.Load() != 1 {
				t.Fatalf("password-TLS roundtrip failed: body=%q error=%v hits=%d", body, err, hits.Load())
			}
			if protocol == "tuic" {
				assertSOCKSUDPEchoOutcome(t, fmt.Sprintf("127.0.0.1:%d", clientPort), "", "", scenario != "tcp-only")
			}
			stopServer()
			if body, err = request(); err == nil || hits.Load() != 1 {
				t.Fatalf("stopped server fell back to direct: body=%q error=%v hits=%d", body, err, hits.Load())
			}
		})
	}
}

func passwordTLSRunOwned(t *testing.T, id, version, binary string, material []domain.Artifact) func() {
	t.Helper()
	return passwordTLSRunOwnedAdapter(t, id, render.ServerAdapterManagedSingBox, version, binary, material)
}

func passwordTLSRunClient(t *testing.T, binary string, material []domain.Artifact) func() {
	t.Helper()
	return passwordTLSRunClientPort(t, binary, 0, material)
}

func passwordTLSRunClientPort(t *testing.T, binary string, clientPort int, material []domain.Artifact) func() {
	t.Helper()
	dir := t.TempDir()
	for _, item := range material {
		path := filepath.Join(dir, filepath.FromSlash(item.Path))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(item.Content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, binary, "run", "-c", "config.json")
	cmd.Dir = dir
	var logs synchronizedTestBuffer
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	stop := func() {
		cancel()
		<-done
	}
	t.Cleanup(func() {
		stop()
		if t.Failed() {
			t.Logf("client logs:\n%s", logs.String())
		}
	})
	if clientPort > 0 {
		addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(clientPort))
		deadline := time.After(5 * time.Second)
		for {
			conn, err := net.DialTimeout("tcp4", addr, 100*time.Millisecond)
			if err == nil {
				_ = conn.Close()
				break
			}
			select {
			case <-done:
				t.Fatalf("client process exited before listening on %s:\n%s", addr, logs.String())
			case <-deadline:
				t.Fatalf("client process did not start listening on %s: %v\n%s", addr, err, logs.String())
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	return stop
}

type descriptorFixtureAdmission struct {
	mu     sync.RWMutex
	exact  map[string]entrypolicy.Binding
	bySubj map[string]entrypolicy.Binding
}

func newDescriptorFixtureAdmission(artifacts []domain.Artifact) *descriptorFixtureAdmission {
	a := &descriptorFixtureAdmission{}
	a.update(artifacts)
	return a
}

func (a *descriptorFixtureAdmission) update(artifacts []domain.Artifact) {
	exact := make(map[string]entrypolicy.Binding)
	bySubj := make(map[string]entrypolicy.Binding)
	for _, item := range artifacts {
		if !strings.HasSuffix(item.Path, "entry-policy.json") {
			continue
		}
		var d entrypolicy.Descriptor
		if json.Unmarshal([]byte(item.Content), &d) != nil {
			continue
		}
		for _, b := range d.Bindings {
			exact[b.EntryID+"\x00"+b.SubjectID+"\x00"+b.CredentialVersion] = b
			bySubj[b.EntryID+"\x00"+b.SubjectID] = b
		}
	}
	a.mu.Lock()
	a.exact = exact
	a.bySubj = bySubj
	a.mu.Unlock()
}

func (a *descriptorFixtureAdmission) Acquire(_ context.Context, r entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	accountID, routeID := "fixture-account", "fixture-route"
	a.mu.RLock()
	if b, ok := a.exact[r.EntryID+"\x00"+r.SubjectID+"\x00"+r.CredentialVersion]; ok {
		accountID, routeID = b.AccountID, b.RouteID
	} else if b, ok := a.bySubj[r.EntryID+"\x00"+r.SubjectID]; ok {
		accountID, routeID = b.AccountID, b.RouteID
	}
	a.mu.RUnlock()
	return entrypolicy.Lease{Allowed: true, LeaseID: r.PresenceID, AccountID: accountID, RouteID: routeID, ExpiresAt: time.Now().Add(entrypolicy.MaxLease)}, nil
}

func (*descriptorFixtureAdmission) Release(context.Context, string) error { return nil }

func passwordTLSRunOwnedAdapter(t *testing.T, id, adapter, version, binary string, material []domain.Artifact) func() {
	t.Helper()
	apply, stop := openOwnedFixtureCore(t, id, adapter, version, binary)
	state, err := apply(1, material)
	requireOwnedActivation(t, id, state, err)
	return stop
}

func openOwnedFixtureCore(t *testing.T, id, adapter, version, binary string) (apply func(uint64, []domain.Artifact) (agent.State, error), stop func()) {
	t.Helper()
	return openOwnedFixtureCoreAt(t, id, adapter, version, binary, filepath.Join(t.TempDir(), "private-agent"))
}

func openOwnedFixtureCoreAt(t *testing.T, id, adapter, version, binary, root string, env ...string) (apply func(uint64, []domain.Artifact) (agent.State, error), stop func()) {
	t.Helper()
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	checker, err := agent.NewNativeChecker(adapter, version, binary, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(env) > 0 {
		checker = checker.WithEnvironment(env...)
	}
	supervisor, err := agent.NewProcessSupervisor(checker, agent.SupervisorOptions{AllowLocalProcess: true, StartupGrace: 150 * time.Millisecond, StopTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	scope := agent.Scope{NodeID: "local-host", InstanceID: id, EnrollmentEpoch: "fixture-epoch"}
	reconciler, err := agent.Open(root, scope, agent.NewRegistry(supervisor), agent.Options{MaxLease: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	admission := newDescriptorFixtureAdmission(nil)
	var closeBroker func() error
	if domain.IsManagedServerAdapter(adapter) {
		broker, err := agent.StartAdmissionBroker(root, admission)
		if err != nil {
			reconciler.Close()
			t.Fatal(err)
		}
		closeBroker = broker.Close
	}
	stop = func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := supervisor.Stop(ctx, root); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() {
		stop()
		if closeBroker != nil {
			_ = closeBroker()
		}
		reconciler.Close()
	})
	apply = func(generation uint64, material []domain.Artifact) (agent.State, error) {
		t.Helper()
		admission.update(material)
		digest, err := agent.ArtifactDigest(material)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		desired := agent.Desired{Scope: scope, AdapterID: adapter, CoreVersion: version, Generation: generation, RevisionID: fmt.Sprintf("revision-%d", generation), OperationID: fmt.Sprintf("apply-%d", generation), Digest: digest, EntryFile: "config.json", Artifacts: material, Lease: agent.PolicyLease{Revision: "policy-one", IssuedAt: now.Add(-time.Second), ExpiresAt: now.Add(5 * time.Minute), AccessAllowed: true, QuotaCertain: true}}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return reconciler.Submit(ctx, desired)
	}
	return apply, stop
}

func openOwnedFixtureCoreEnv(t *testing.T, id, adapter, version, binary string, env ...string) (apply func(uint64, []domain.Artifact) (agent.State, error), stop func()) {
	t.Helper()
	return openOwnedFixtureCoreAt(t, id, adapter, version, binary, filepath.Join(t.TempDir(), "private-agent"), env...)
}

func requireOwnedActivation(t *testing.T, id string, state agent.State, err error) {
	t.Helper()
	if err != nil || state.Phase != agent.ObservedConformant {
		t.Fatalf("%s process activation failed: phase=%s error=%v", id, state.Phase, err)
	}
}
