//go:build linux

package integration_test

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"golang.org/x/net/proxy"

	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/render"
)

func TestNativeUDPOverTCPThroughTCPOnlyRelay(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	serverBinary := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	if serverBinary == "" {
		t.Skip("requires ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	}
	for _, protocol := range []string{"socks", "shadowsocks"} {
		t.Run(protocol, func(t *testing.T) {
			connection := domain.Connection{Host: "127.0.0.1", Port: reservedUoTTestPort(t), Protocol: protocol, Password: "fixture-only"}
			var shadowsocksUserKey string
			if protocol == "socks" {
				connection.Username = "fixture"
			} else {
				connection.Method = "2022-blake3-aes-128-gcm"
				connection.Password = base64.StdEncoding.EncodeToString([]byte("fixture-server12"))
				shadowsocksUserKey = base64.StdEncoding.EncodeToString([]byte("fixture-user-key"))
			}
			instance := domain.CoreInstance{ID: "uot-server", HostID: "loopback", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
			program := domain.ServerProgram{
				Instance:          instance,
				Listener:          domain.ManagedEndpoint{ID: "uot-listener", InstanceID: instance.ID, Connection: connection},
				DefaultAction:     domain.ActionRef{Kind: "direct"},
				DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
			}
			if protocol == "shadowsocks" {
				program.Listener.Authentication = "principals"
				program.Principals = []domain.ServerPrincipal{{SubjectID: "fixture-user", AccountID: "fixture-user", RouteID: "fixture-route", CredentialVersion: "v1",
					Credential: domain.PrincipalCredential{Password: shadowsocksUserKey}, Action: domain.ActionRef{Kind: "direct"}}}
			}
			artifacts, err := renderNativeServer(domain.ServerDeploymentIR{
				SchemaVersion: "1.0", ID: "uot-server", TopologyRevision: "1", Programs: []domain.ServerProgram{program},
			})
			if err != nil {
				t.Fatal(err)
			}
			for i := range artifacts {
				artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, instance.ID+"/")
			}
			passwordTLSRunOwned(t, instance.ID, render.ManagedSingBoxVersion, serverBinary, artifacts)
			if protocol == "shadowsocks" {
				connection.Password += ":" + shadowsocksUserKey
			}

			relay, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer relay.Close()
			upstream := (&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: connection.Port}).String()
			var tcpConnections atomic.Int64
			go func() {
				for {
					client, err := relay.Accept()
					if err != nil {
						return
					}
					tcpConnections.Add(1)
					go relayUoTTestConnection(client, upstream)
				}
			}()
			connection.Port = relay.Addr().(*net.TCPAddr).Port
			type nativeClient struct {
				name   string
				target render.Target
				binary string
				args   []string
			}
			clients := []nativeClient{
				{
					name:   "sing-box-" + render.ClientSingBoxVersion,
					target: render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion},
					binary: os.Getenv("ROUTEWEAVER_SINGBOX_1_14_4_BIN"), args: []string{"run", "-c", "config.json"},
				},
				{
					name:   "sing-box-" + render.SingBoxVersion,
					target: render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion},
					binary: os.Getenv("ROUTEWEAVER_SINGBOX_BIN"), args: []string{"run", "-c", "config.json"},
				},
			}
			if protocol == "shadowsocks" {
				clients = append(clients, nativeClient{
					name:   "mihomo",
					target: render.Target{AdapterID: "mihomo", Version: render.MihomoVersion},
					binary: os.Getenv("ROUTEWEAVER_MIHOMO_BIN"), args: []string{"-d", ".", "-f", "config.json"},
				})
			}
			for _, client := range clients {
				t.Run(client.name, func(t *testing.T) {
					if client.binary == "" {
						t.Skip("native client binary is not configured")
					}

					for _, version := range []int{1, 2} {
						t.Run(strconv.Itoa(version), func(t *testing.T) {
							connection.UDPOverTCPVersion = version
							port := reservedUoTTestPort(t)
							profile := domain.ClientProfileIR{SchemaVersion: "1.0", ID: "uot-profile", OwnerID: "user", Name: "UoT", Revision: "1",
								Endpoints:     []domain.ClientEndpoint{{ID: "uot", Name: "UoT", OwnerID: "user", Origin: "imported", Connection: connection}},
								DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "uot"}, Runtime: domain.ClientRuntime{MixedPort: port}}
							result, err := render.DefaultClients().Render(profile, client.target, render.FullConfig)
							if err != nil {
								t.Fatal(err)
							}
							clientArtifacts := result.Artifacts
							clientArtifacts[0].Path = "config.json"
							before := tcpConnections.Load()
							runUoTCore(t, client.binary, port, clientArtifacts, client.args)
							assertSOCKSUDPEcho(t, (&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}).String(), "", "")
							if tcpConnections.Load() <= before {
								t.Fatal("UDP echo did not traverse the TCP-only relay")
							}
						})
					}
				})
			}

		})
	}
}

func startTestUnixAdmissionBroker(t *testing.T, artifacts []domain.Artifact) (admSock, ctrlSock, journalDir string) {
	t.Helper()
	admission := newDescriptorFixtureAdmission(artifacts)
	dir, err := os.MkdirTemp("", "rw-sb-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		_ = os.RemoveAll(dir)
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		_ = os.RemoveAll(dir)
		t.Fatal(err)
	}
	admSock = filepath.Join(resolved, "adm.sock")
	ctrlSock = filepath.Join(resolved, "ctrl.sock")
	journalDir = filepath.Join(resolved, "journal")
	listener, err := net.Listen("unix", admSock)
	if err != nil {
		_ = os.RemoveAll(resolved)
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/admission-leases", func(w http.ResponseWriter, r *http.Request) {
		var req entrypolicy.AdmissionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		lease, err := admission.Acquire(r.Context(), req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(lease)
	})
	mux.HandleFunc("DELETE /v1/admission-leases/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = listener.Close()
		_ = os.RemoveAll(resolved)
	})
	return admSock, ctrlSock, journalDir
}

func reservedUoTTestPort(t *testing.T) int {
	t.Helper()
	socket, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	return socket.Addr().(*net.TCPAddr).Port
}

func relayUoTTestConnection(downstream net.Conn, address string) {
	defer downstream.Close()
	upstream, err := net.DialTimeout("tcp4", address, time.Second)
	if err != nil {
		return
	}
	defer upstream.Close()
	deadline := time.Now().Add(5 * time.Second)
	downstream.SetDeadline(deadline)
	upstream.SetDeadline(deadline)
	done := make(chan struct{})
	go func() {
		io.Copy(upstream, downstream)
		upstream.(*net.TCPConn).CloseWrite()
		close(done)
	}()
	io.Copy(downstream, upstream)
	downstream.Close()
	<-done
}

func runUoTCore(t *testing.T, binary string, port int, artifacts []domain.Artifact, args []string) {
	t.Helper()
	dir := t.TempDir()
	for _, artifact := range artifacts {
		if !filepath.IsLocal(artifact.Path) {
			t.Fatal("non-local test artifact")
		}
		path := filepath.Join(dir, artifact.Path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(artifact.Content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = dir
	var logs strings.Builder
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	if port == 0 {
		return
	}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	timeout := time.After(5 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp4", address, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			return
		}
		select {
		case <-done:
			t.Fatalf("native process exited before listening: %s", logs.String())
		case <-timeout:
			t.Fatalf("native process did not start listening: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestNativeSingBoxListenerUDPIdleTimeout(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	binary := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	if binary == "" {
		t.Skip("requires ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	}
	port := reservedUoTTestPort(t)
	instance := domain.CoreInstance{ID: "udp-listener", HostID: "loopback", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	program := domain.ServerProgram{Instance: instance, DefaultAction: domain.ActionRef{Kind: "direct"},
		DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
		Listener: domain.ManagedEndpoint{ID: "socks", InstanceID: instance.ID,
			Connection: domain.Connection{Host: "127.0.0.1", Port: port, Protocol: "socks", Username: "fixture", Password: "local-only"},
			UDP:        &domain.ListenerUDPOptions{TimeoutSeconds: 1},
		},
	}
	artifacts, err := renderNativeServer(domain.ServerDeploymentIR{
		SchemaVersion: "1.0", ID: instance.ID, TopologyRevision: "1", Programs: []domain.ServerProgram{program},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range artifacts {
		artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, instance.ID+"/")
	}
	passwordTLSRunOwned(t, instance.ID, render.ManagedSingBoxVersion, binary, artifacts)
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	probe := openSOCKSUDPEcho(t, address, "fixture", "local-only")
	probe("before-idle", true)
	probe("still-active", true)
	time.Sleep(1500 * time.Millisecond)
	probe("after-idle", false)
	reopened := openSOCKSUDPEcho(t, address, "fixture", "local-only")
	reopened("new-association", true)
}

func TestNativeSingBoxListenerUDPFragment(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	binary := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	if binary == "" {
		t.Skip("requires ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	}
	tracer, err := exec.LookPath("strace")
	if err != nil {
		t.Skip("strace is required to observe Linux UDP socket options")
	}
	instance := domain.CoreInstance{ID: "udp-fragment", HostID: "loopback", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	_, certificate, key := loopbackCertificate(t)
	tls := &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: certificate, PrivateKeyPEM: key}
	var programs []domain.ServerProgram
	var reservations []net.PacketConn
	for _, protocol := range []string{"shadowsocks", "hysteria2", "tuic"} {
		for _, fragment := range []bool{true, false} {
			reservation, err := net.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { reservation.Close() })
			reservations = append(reservations, reservation)
			listenerID := protocol + "-" + strconv.FormatBool(fragment)
			connection := domain.Connection{Host: "127.0.0.1", Port: reservation.LocalAddr().(*net.UDPAddr).Port, Protocol: protocol}
			program := domain.ServerProgram{
				Instance: instance,
				Listener: domain.ManagedEndpoint{
					ID: listenerID, InstanceID: instance.ID, Authentication: "principals",
					Connection: connection, UDP: &domain.ListenerUDPOptions{Fragment: &fragment},
				},
				DefaultAction:     domain.ActionRef{Kind: "direct"},
				DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
			}
			switch protocol {
			case "shadowsocks":
				program.Listener.Connection.Method = "2022-blake3-aes-128-gcm"
				program.Listener.Connection.Password = base64.StdEncoding.EncodeToString([]byte("fixture-server12"))
				program.Principals = []domain.ServerPrincipal{{
					SubjectID: listenerID, AccountID: listenerID, RouteID: "fixture-route", CredentialVersion: "v1",
					PolicyRevision: "policy-1", CycleID: "cycle-1",
					Credential: domain.PrincipalCredential{Password: base64.StdEncoding.EncodeToString([]byte("fixture-user-key"))},
					Action:     domain.ActionRef{Kind: "direct"},
				}}
			case "tuic":
				program.Listener.Connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "localhost"}
				program.TLS = tls
				program.Principals = []domain.ServerPrincipal{{
					SubjectID: listenerID, AccountID: listenerID, RouteID: "fixture-route", CredentialVersion: "v1",
					PolicyRevision: "policy-1", CycleID: "cycle-1",
					Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001", Password: "fixture-only"},
					Action:     domain.ActionRef{Kind: "direct"},
				}}
			default:
				program.Listener.Connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "localhost"}
				program.TLS = tls
				program.Principals = []domain.ServerPrincipal{{
					SubjectID: listenerID, AccountID: listenerID, RouteID: "fixture-route", CredentialVersion: "v1",
					PolicyRevision: "policy-1", CycleID: "cycle-1",
					Credential: domain.PrincipalCredential{Password: "fixture-only"},
					Action:     domain.ActionRef{Kind: "direct"},
				}}
			}
			programs = append(programs, program)
		}
	}
	artifacts, err := renderNativeServer(domain.ServerDeploymentIR{
		SchemaVersion: "1.0", ID: instance.ID, TopologyRevision: "1", Programs: programs,
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range artifacts {
		artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, instance.ID+"/")
	}
	for _, reservation := range reservations {
		reservation.Close()
	}
	admSock, ctrlSock, journalDir := startTestUnixAdmissionBroker(t, artifacts)
	tracePath := filepath.Join(t.TempDir(), "udp.trace")
	runUoTCore(t, tracer, 0, artifacts, []string{
		"-f", "-yy", "--kill-on-exit", "-e", "signal=none", "-e", "trace=setsockopt,bind", "-o", tracePath,
		binary, "run", "--config", "config.json", "--policy", "entry-policy.json", "--ipc", "unix",
		"--admission-socket", admSock, "--control-socket", ctrlSock, "--journal-dir", journalDir,
	})
	for _, program := range programs {
		listener := program.Listener
		t.Run(listener.ID, func(t *testing.T) {
			var trace []byte
			var socket string
			boundPort := "sin_port=htons(" + strconv.Itoa(listener.Connection.Port) + ")"
			deadline := time.Now().Add(3 * time.Second)
			for socket == "" && time.Now().Before(deadline) {
				trace, err = os.ReadFile(tracePath)
				if err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				for _, line := range strings.Split(string(trace), "\n") {
					if strings.Contains(line, "<UDP:") && strings.Contains(line, boundPort) &&
						strings.HasSuffix(strings.TrimSpace(line), "= 0") {
						_, argument, _ := strings.Cut(line, "bind(")
						socket, _, _ = strings.Cut(argument, ",")
						break
					}
				}
				if socket == "" {
					time.Sleep(20 * time.Millisecond)
				}
			}
			want := "IP_MTU_DISCOVER, [2]"
			if *listener.UDP.Fragment {
				want = "IP_MTU_DISCOVER, [0]"
			}
			if socket == "" || !strings.Contains(string(trace), "setsockopt("+socket+", SOL_IP, "+want+", 4) = 0") {
				t.Fatalf("UDP listener did not apply %s on %q:\n%s", want, socket, trace)
			}
		})
	}
}

func TestNativeSingBoxConnectorConnectTimeout(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	binary := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	if binary == "" {
		t.Skip("requires ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	}
	// Hold one local connection in the smallest accept queue. The next
	// connection waits on TCP instead of getting an immediate refusal.
	upstream, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	raw, err := upstream.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var listenErr error
	if err := raw.Control(func(fd uintptr) { listenErr = syscall.Listen(int(fd), 0) }); err != nil {
		t.Fatal(err)
	}
	if listenErr != nil {
		t.Fatal(listenErr)
	}
	upstreamAddress := upstream.Addr().(*net.TCPAddr)
	pending, err := net.DialTimeout("tcp4", upstreamAddress.String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer pending.Close()
	probe, err := net.DialTimeout("tcp4", upstreamAddress.String(), 150*time.Millisecond)
	if err == nil {
		probe.Close()
		t.Fatal("local fixture did not stall the second dial")
	}
	if failure, ok := err.(net.Error); !ok || !failure.Timeout() {
		t.Fatalf("local fixture did not produce a dial timeout: %v", err)
	}

	instance := domain.CoreInstance{ID: "dial-timeout", HostID: "loopback", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	var programs []domain.ServerProgram
	for _, seconds := range []int{1, 2} {
		id := "socks-" + strconv.Itoa(seconds)
		programs = append(programs, domain.ServerProgram{
			Instance: instance,
			Listener: domain.ManagedEndpoint{ID: id, InstanceID: instance.ID, Connection: domain.Connection{
				Protocol: "socks", Host: "127.0.0.1", Port: reservedUoTTestPort(t), Username: "fixture-" + id, Password: "local-only",
			}},
			Connectors: []domain.ServerConnector{{ID: "relay", ConnectTimeoutSeconds: seconds, Connection: domain.Connection{
				Protocol: "socks", Host: "127.0.0.1", Port: upstreamAddress.Port,
			}}},
			DefaultAction:     domain.ActionRef{Kind: "forward", Ref: "relay"},
			DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32", "192.0.2.10/32"}},
		})
	}
	artifacts, err := renderNativeServer(domain.ServerDeploymentIR{
		SchemaVersion: "1.0", ID: instance.ID, TopologyRevision: "1", Programs: programs,
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range artifacts {
		artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, instance.ID+"/")
	}
	passwordTLSRunOwned(t, instance.ID, render.ManagedSingBoxVersion, binary, artifacts)
	for _, program := range programs {
		address := net.JoinHostPort("127.0.0.1", strconv.Itoa(program.Listener.Connection.Port))
		dialer, err := proxy.SOCKS5("tcp", address, &proxy.Auth{User: "fixture-" + program.Listener.ID, Password: "local-only"}, &net.Dialer{})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		start := time.Now()
		conn, err := dialer.(proxy.ContextDialer).DialContext(ctx, "tcp", "192.0.2.10:443")
		if err == nil {
			_ = conn.SetDeadline(start.Add(4 * time.Second))
			_, err = conn.Read(make([]byte, 1))
			conn.Close()
		}
		cancel()
		elapsed := time.Since(start)
		want := time.Duration(program.Connectors[0].ConnectTimeoutSeconds) * time.Second
		if err == nil || elapsed < want-150*time.Millisecond || elapsed > want+750*time.Millisecond {
			t.Fatalf("%s: dial ended after %s, want about %s and a failure: %v", program.Listener.ID, elapsed, want, err)
		}
	}
}

func TestNativeSingBoxConnectorUDPFragment(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	binary := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	if binary == "" {
		t.Skip("requires ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	}
	tracer, err := exec.LookPath("strace")
	if err != nil {
		t.Skip("strace is required to observe Linux UDP socket options")
	}
	const shadowsocksServerKey = "fixture-server12"
	const shadowsocksUserKey = "fixture-user-key"
	renderLocal := func(instance domain.CoreInstance, listener domain.Connection, connector *domain.ServerConnector, tls *domain.ServerTLSOptions) []domain.Artifact {
		t.Helper()
		program := domain.ServerProgram{Instance: instance,
			Listener:          domain.ManagedEndpoint{ID: "entry", InstanceID: instance.ID, Connection: listener},
			DefaultAction:     domain.ActionRef{Kind: "direct"},
			DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
			TLS:               tls,
		}
		if listener.Protocol == "shadowsocks" {
			program.Listener.Authentication = "principals"
			program.Listener.Connection.Method = "2022-blake3-aes-128-gcm"
			program.Listener.Connection.Password = base64.StdEncoding.EncodeToString([]byte(shadowsocksServerKey))
			program.Principals = []domain.ServerPrincipal{{SubjectID: "fixture-user", AccountID: "fixture-user", RouteID: "fixture-route", CredentialVersion: "v1",
				Credential: domain.PrincipalCredential{Password: base64.StdEncoding.EncodeToString([]byte(shadowsocksUserKey))}, Action: domain.ActionRef{Kind: "direct"}}}
		}
		if connector != nil {
			program.Connectors = []domain.ServerConnector{*connector}
			program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: connector.ID}
		}
		artifacts, err := renderNativeServer(domain.ServerDeploymentIR{
			SchemaVersion: "1.0", ID: instance.ID, TopologyRevision: "1", Programs: []domain.ServerProgram{program},
		})
		if err != nil {
			t.Fatal(err)
		}
		for i := range artifacts {
			artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, instance.ID+"/")
		}
		return artifacts
	}
	for _, protocol := range []string{"shadowsocks", "hysteria2", "tuic"} {
		t.Run(protocol, func(t *testing.T) {
			instance := domain.CoreInstance{ID: "relay", HostID: "loopback", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
			relay := domain.Connection{Protocol: protocol, Host: "127.0.0.1", Port: reservedUoTTestPort(t), Method: "aes-128-gcm", Password: "fixture-only"}
			var caPath string
			var tls *domain.ServerTLSOptions
			if protocol != "shadowsocks" {
				reservation, err := net.ListenPacket("udp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				relay.Port = reservation.LocalAddr().(*net.UDPAddr).Port
				reservation.Close()
				var certificate, key string
				caPath, certificate, key = loopbackCertificate(t)
				relay.Method = ""
				relay.TLS = &domain.TLSOptions{Enabled: true, ServerName: "localhost"}
				tls = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: certificate, PrivateKeyPEM: key}
				if protocol == "tuic" {
					relay.UUID = "00000000-0000-4000-8000-000000000001"
				}
			}
			passwordTLSRunOwned(t, instance.ID, render.ManagedSingBoxVersion, binary, renderLocal(instance, relay, nil, tls))
			if protocol == "shadowsocks" {
				relay.Method = "2022-blake3-aes-128-gcm"
				relay.Password = base64.StdEncoding.EncodeToString([]byte(shadowsocksServerKey)) + ":" + base64.StdEncoding.EncodeToString([]byte(shadowsocksUserKey))
			}
			instance.ID = "entry-core"
			for _, fragment := range []bool{true, false} {
				t.Run("fragment="+strconv.FormatBool(fragment), func(t *testing.T) {
					entry := domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: reservedUoTTestPort(t), Username: "fixture", Password: "local-only"}
					connector := domain.ServerConnector{ID: protocol, Connection: relay, UDPFragment: &fragment}
					tracePath := filepath.Join(t.TempDir(), "udp.trace")
					artifacts := renderLocal(instance, entry, &connector, nil)
					if caPath != "" {
						var config struct {
							Document map[string]json.RawMessage
						}
						if err := json.Unmarshal([]byte(artifacts[0].Content), &config.Document); err != nil {
							t.Fatal(err)
						}
						var outbounds []map[string]any
						if err := json.Unmarshal(config.Document["outbounds"], &outbounds); err != nil {
							t.Fatal(err)
						}
						for _, outbound := range outbounds {
							if outbound["type"] == protocol {
								outbound["tls"].(map[string]any)["certificate_path"] = caPath
							}
						}
						outboundJSON, err := json.Marshal(outbounds)
						if err != nil {
							t.Fatal(err)
						}
						config.Document["outbounds"] = outboundJSON
						configJSON, err := json.Marshal(config.Document)
						if err != nil {
							t.Fatal(err)
						}
						artifacts[0].Content = string(configJSON)
					}
					admSock, ctrlSock, journalDir := startTestUnixAdmissionBroker(t, artifacts)
					runUoTCore(t, tracer, entry.Port, artifacts, []string{
						"-f", "-yy", "--kill-on-exit", "-e", "signal=none", "-e", "trace=setsockopt,connect", "-o", tracePath,
						binary, "run", "--config", "config.json", "--policy", "entry-policy.json", "--ipc", "unix",
						"--admission-socket", admSock, "--control-socket", ctrlSock, "--journal-dir", journalDir,
					})
					assertSOCKSUDPEcho(t, net.JoinHostPort(entry.Host, strconv.Itoa(entry.Port)), entry.Username, entry.Password)
					trace, err := os.ReadFile(tracePath)
					if err != nil {
						t.Fatal(err)
					}
					want := "IP_MTU_DISCOVER, [2]"
					if fragment {
						want = "IP_MTU_DISCOVER, [0]"
					}
					for _, line := range strings.Split(string(trace), "\n") {
						if strings.Contains(line, "<UDP:") && strings.Contains(line, want) && strings.HasSuffix(strings.TrimSpace(line), "= 0") {
							_, arguments, _ := strings.Cut(line, "setsockopt(")
							socket, _, _ := strings.Cut(arguments, ",")
							if strings.Contains(string(trace), "connect("+socket+", {sa_family=AF_INET, sin_port=htons("+strconv.Itoa(relay.Port)+")") {
								return
							}
						}
					}
					t.Fatalf("UDP outbound did not apply %s:\n%s", want, trace)
				})
			}
		})
	}
}

func TestNativeSingBoxQUICSniffDomainSelection(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	binary := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	if binary == "" {
		t.Skip("requires ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	}
	const blockedHost = "blocked.example"
	blocked := nativeQUICInitial(t, blockedHost, false)
	fragmented := nativeQUICInitial(t, blockedHost, true)
	fragmentedAllowed := nativeQUICInitial(t, "allowed.example", true)
	allowed := nativeQUICInitial(t, "allowed.example", false)
	instance := domain.CoreInstance{ID: "sniff-quic", HostID: "loopback", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	var programs []domain.ServerProgram
	for _, protocol := range []string{"quic", "tls"} {
		programs = append(programs, domain.ServerProgram{
			Instance: instance,
			Listener: domain.ManagedEndpoint{ID: protocol, InstanceID: instance.ID, Sniff: true, SniffProtocols: []string{protocol}, Connection: domain.Connection{
				Protocol: "socks", Host: "127.0.0.1", Port: reservedUoTTestPort(t), Username: "fixture-" + protocol, Password: "local-only",
			}},
			DefaultAction:     domain.ActionRef{Kind: "direct"},
			DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
			Rules: []domain.PolicyRule{{ID: "block-sni", Match: domain.MatchExpression{Op: "domain", Value: blockedHost},
				Action: domain.ActionRef{Kind: "reject"}}},
		})
	}
	artifacts, err := renderNativeServer(domain.ServerDeploymentIR{
		SchemaVersion: "1.0", ID: instance.ID, TopologyRevision: "1", Programs: programs,
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range artifacts {
		artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, instance.ID+"/")
	}
	passwordTLSRunOwned(t, instance.ID, render.ManagedSingBoxVersion, binary, artifacts)
	for _, program := range programs {
		address := net.JoinHostPort("127.0.0.1", strconv.Itoa(program.Listener.Connection.Port))
		user := "fixture-" + program.Listener.ID
		probe := openSOCKSUDPBatchEcho(t, address, user, "local-only")
		probe(allowed, true)
		// Use a new association so a rule decision on the previous
		// datagram cannot be reused for this independent connection.
		probe = openSOCKSUDPBatchEcho(t, address, user, "local-only")
		probe(blocked, program.Listener.ID == "tls")
		probe = openSOCKSUDPBatchEcho(t, address, user, "local-only")
		probe(fragmented, program.Listener.ID == "tls")
		probe = openSOCKSUDPBatchEcho(t, address, user, "local-only")
		probe(fragmentedAllowed, true)
	}
}

func nativeQUICInitial(t *testing.T, name string, fragmented bool) []string {
	t.Helper()
	socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	done := make(chan struct{})
	curve, count := tls.X25519, 1
	if fragmented {
		curve, count = tls.X25519MLKEM768, 2
	}
	go func() {
		defer close(done)
		_, _ = quic.DialAddr(ctx, socket.LocalAddr().String(), &tls.Config{
			ServerName: name, NextProtos: []string{"h3"}, CurvePreferences: []tls.CurveID{curve},
		}, nil)
	}()
	defer func() { cancel(); <-done }()
	_ = socket.SetReadDeadline(time.Now().Add(time.Second))
	buffer := make([]byte, 2000)
	packets := make([]string, 0, count)
	for range count {
		n, _, err := socket.ReadFromUDP(buffer)
		if err != nil || n < 1200 {
			t.Fatalf("capture local QUIC Initial: %d bytes, %v", n, err)
		}
		packets = append(packets, string(buffer[:n]))
	}
	return packets
}
