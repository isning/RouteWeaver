//go:build linux

package agent

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestNativeXrayAgentAppliesWireGuard(t *testing.T) {
	testNativeAgentAppliesWireGuard(t, ManagedXrayID, ManagedXrayVersion, "ROUTEWEAVER_MANAGED_XRAY_BIN")
}

func TestNativeSingBoxAgentAppliesWireGuard(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("explicit sing-box process verification required")
	}
	testNativeAgentAppliesWireGuard(t, ManagedSingBoxID, ManagedSingBoxVersion, "ROUTEWEAVER_MANAGED_SINGBOX_BIN")
}

func testNativeAgentAppliesWireGuard(t *testing.T, adapter, version, envVar string) {
	t.Helper()
	binary := os.Getenv(envVar)
	peerBinary := os.Getenv("ROUTEWEAVER_SINGBOX_BIN")
	if binary == "" || peerBinary == "" {
		t.Skip("explicit managed binary and client sing-box peer binary required")
	}
	desired := nativeDesired(t, adapter, version)
	firstPort, secondPort := wireGuardListenerPort(t), wireGuardListenerPort(t)
	local, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString
	var delivered atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		delivered.Add(1)
		_, _ = io.WriteString(w, "wireguard:"+r.URL.Path)
	}))
	defer origin.Close()
	originPort := origin.Listener.Addr().(*net.TCPAddr).Port

	const firstPeer, secondPeer = "10.64.0.1", "10.64.0.3"
	peers := []domain.WireGuardPeer{
		startWireGuardTestPeer(t, peerBinary, local, firstPeer, originPort),
		startWireGuardTestPeer(t, peerBinary, local, secondPeer, originPort),
	}
	options := &domain.WireGuardOptions{
		PrivateKey: encoded(local.Bytes()),
		Addresses:  []string{"10.64.0.2/32"},
		Peers:      peers,
	}
	instance := domain.CoreInstance{ID: desired.Scope.InstanceID, HostID: "local-fixture", AdapterID: adapter, Version: version}
	first := domain.ServerProgram{
		Instance: instance,
		Listener: domain.ManagedEndpoint{ID: "first", InstanceID: instance.ID, Authentication: "principals",
			Connection: domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: firstPort}},
		Connectors:        []domain.ServerConnector{{ID: "loopback-tunnel", WireGuard: options}},
		DefaultAction:     domain.ActionRef{Kind: "reject"},
		DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"10.64.0.0/24"}},
		Principals: []domain.ServerPrincipal{{SubjectID: "first-user", AccountID: "first-account", RouteID: "wireguard-route", CredentialVersion: "v1",
			Credential: domain.PrincipalCredential{Username: "fixture", Password: "fixture-password"}, Action: domain.ActionRef{Kind: "forward", Ref: "loopback-tunnel"}}},
	}
	second := first
	second.Listener.ID, second.Listener.Connection.Port = "second", secondPort
	second.Principals = []domain.ServerPrincipal{{SubjectID: "second-user", AccountID: "second-account", RouteID: "wireguard-route", CredentialVersion: "v1",
		Credential: domain.PrincipalCredential{Username: "fixture", Password: "fixture-password"}, Action: domain.ActionRef{Kind: "forward", Ref: "loopback-tunnel"}}}
	ir := domain.ServerDeploymentIR{ID: "wireguard-proof", SchemaVersion: "1.0", TopologyRevision: "wireguard-proof", Programs: []domain.ServerProgram{first, second}}
	checker, err := NewNativeChecker(adapter, version, binary, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	supervisor, err := NewProcessSupervisor(checker, SupervisorOptions{AllowLocalProcess: true, StartupGrace: 200 * time.Millisecond, StopTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	broker, err := StartAdmissionBroker(root, brokerAuthority{})
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close()
	reconciler := openTest(t, root, supervisor)
	defer supervisor.Stop(context.Background(), root)
	apply := func(generation uint64, revision string) {
		t.Helper()
		artifacts, err := render.DefaultServers().Render(ir)
		if err != nil {
			t.Fatal(err)
		}
		next := desired
		next.Generation = generation
		next.RevisionID, next.OperationID = revision, revision
		next.Artifacts = artifacts
		next.Digest, err = ArtifactDigest(next.Artifacts)
		if err != nil {
			t.Fatal(err)
		}
		state, err := reconciler.Submit(context.Background(), next)
		if err != nil || !state.NativeChecked || state.Observed == nil || state.Observed.Identity.Generation != generation {
			t.Fatalf("agent did not report activation of generation %d: phase=%s err=%v", generation, state.Phase, err)
		}
	}
	request := func(port int, destination, path string, timeout time.Duration) (*http.Response, error) {
		t.Helper()
		listener := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
		proxy := &url.URL{Scheme: "http", Host: listener.String(), User: url.UserPassword("fixture", "fixture-password")}
		transport := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
		client := &http.Client{Transport: transport, Timeout: timeout}
		return client.Get("http://" + net.JoinHostPort(destination, "443") + path)
	}
	verifyDelivery := func(port int, destination, path string) {
		t.Helper()
		res, err := request(port, destination, path, 6*time.Second)
		if err != nil {
			t.Fatalf("through listener %d: %v", port, err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != http.StatusOK || string(body) != "wireguard:"+path {
			t.Fatalf("listener %d returned status %d and %q: %v", port, res.StatusCode, body, err)
		}
	}
	apply(1, "wireguard-valid")
	verifyDelivery(firstPort, firstPeer, "/first")
	verifyDelivery(secondPort, secondPeer, "/second")

	wrong, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	originalPublicKey := options.Peers[0].PublicKey
	options.Peers[0].PublicKey = encoded(wrong.PublicKey().Bytes())
	apply(2, "wireguard-wrong-peer")
	verifyBlocked := func(destination, path string) {
		t.Helper()
		count := delivered.Load()
		res, err := request(secondPort, destination, path, time.Second)
		if err != nil {
			netErr, ok := err.(net.Error)
			if !ok || !netErr.Timeout() {
				t.Fatalf("expected a tunnel timeout, got %v", err)
			}
		} else {
			res.Body.Close()
			if res.StatusCode != http.StatusBadGateway && res.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("unexpected status for blocked peer: %d", res.StatusCode)
			}
		}
		if delivered.Load() != count {
			t.Fatal("blocked peer reached origin")
		}
	}
	verifyBlocked(firstPeer, "/wrong-peer")
	options.Peers[0].PublicKey = originalPublicKey
	apply(3, "wireguard-restored")
	verifyDelivery(secondPort, firstPeer, "/restored")

	options.Peers = options.Peers[1:]
	apply(4, "wireguard-peer-removed")
	verifyBlocked(firstPeer, "/removed")
	verifyDelivery(firstPort, secondPeer, "/retained")

	capture, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer capture.Close()
	options.Peers[0].Endpoint = capture.LocalAddr().String()
	options.Peers[0].Reserved = []int{7, 19, 240}
	apply(5, "wireguard-reserved")
	verifyBlocked(secondPeer, "/capture")
	if err := capture.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var packet [256]byte
	length, _, err := capture.ReadFromUDP(packet[:])
	if err != nil {
		t.Fatalf("read WireGuard initiation: %v", err)
	}
	if length != 148 || [4]byte(packet[:4]) != [4]byte{1, 7, 19, 240} {
		t.Fatalf("unexpected WireGuard initiation header: %d bytes, %v", length, packet[:4])
	}
}

func wireGuardListenerPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func startWireGuardTestPeer(t *testing.T, peerBinary string, local *ecdh.PrivateKey, tunnelAddress string, originPort int) domain.WireGuardPeer {
	t.Helper()
	remote, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	peerAddress := peer.LocalAddr().String()
	peerPort := peer.LocalAddr().(*net.UDPAddr).Port
	peer.Close()
	encoded := base64.StdEncoding.EncodeToString
	peerConfig := map[string]any{
		"log": map[string]any{"level": "warn"},
		"endpoints": []any{map[string]any{
			"type": "wireguard", "tag": "test-peer", "system": false,
			"address": []string{tunnelAddress + "/32"}, "private_key": encoded(remote.Bytes()), "listen_port": peerPort,
			"peers": []any{map[string]any{
				"public_key": encoded(local.PublicKey().Bytes()), "allowed_ips": []string{"10.64.0.2/32"},
			}},
		}},
		"outbounds": []any{map[string]any{"type": "direct", "tag": "loopback"}},
		"route": map[string]any{"rules": []any{
			map[string]any{"inbound": []string{"test-peer"}, "ip_cidr": []string{"127.0.0.1/32"}, "port": []int{443}, "action": "route", "outbound": "loopback",
				"override_address": "127.0.0.1", "override_port": originPort},
			map[string]any{"action": "reject"},
		}},
	}
	configBytes, err := json.Marshal(peerConfig)
	if err != nil {
		t.Fatal(err)
	}
	peerFile := filepath.Join(t.TempDir(), "peer.json")
	if err := os.WriteFile(peerFile, configBytes, 0600); err != nil {
		t.Fatal(err)
	}
	peerProcess := exec.Command(peerBinary, "run", "-c", peerFile)
	peerLog, err := os.Create(filepath.Join(filepath.Dir(peerFile), "peer.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peerLog.Close() })
	peerProcess.Stderr = peerLog
	t.Cleanup(func() {
		if t.Failed() {
			output, _ := os.ReadFile(peerLog.Name())
			t.Logf("peer diagnostics: %s", output)
		}
	})
	if err := peerProcess.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = peerProcess.Process.Kill()
		_ = peerProcess.Wait()
	})
	return domain.WireGuardPeer{
		PublicKey: encoded(remote.PublicKey().Bytes()), Endpoint: peerAddress, AllowedIPs: []string{tunnelAddress + "/32"},
	}
}
