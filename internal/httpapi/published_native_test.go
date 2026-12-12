package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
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
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
)

// This uses the actual scoped HTTP admission transport, not a lease fixture:
// service/grant → immutable desired package → native apply → authenticated
// managed ingress → required native transit → local target → byte settlement.
func TestNativePublishedManagedPrincipalEndToEnd(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" || !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("explicit managed runtime and Xray process opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{}, "", false)
}

func TestNativePublishedManagedRouteRetargetPerUserTransit(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" || !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("explicit managed runtime and Xray process opt-in required")
	}
	testPublishedRoutePrincipalsWithRetarget(t)
}

func TestNativePublishedManagedTrojanAccountIsolation(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" || !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("explicit managed runtime and Xray process opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{}, "trojan", false)
}

func TestNativePublishedManagedXrayBatchRevocation(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" || !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("explicit managed Xray process opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, "vless", false)
}

func TestNativePublishedManagedSingBoxBatchRevocation(t *testing.T) {
	targets := "," + os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS") + ","
	if os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN") == "" || os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" ||
		!strings.Contains(targets, ",sing-box,") || !strings.Contains(targets, ",xray,") {
		t.Skip("explicit managed sing-box and Xray transit process opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "vless", false)
}

func TestNativePublishedSingBoxMixedUsesSubscriptionCredentials(t *testing.T) {
	targets := "," + os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS") + ","
	if os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN") == "" || os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" ||
		!strings.Contains(targets, ",sing-box,") || !strings.Contains(targets, ",xray,") {
		t.Skip("explicit managed sing-box and Xray transit process opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "mixed", false)
}

func TestNativePublishedManagedSingBoxHTTPUsesSubscriptionCredentials(t *testing.T) {
	targets := "," + os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS") + ","
	if os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN") == "" || os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" ||
		!strings.Contains(targets, ",sing-box,") || !strings.Contains(targets, ",xray,") {
		t.Skip("explicit managed sing-box and Xray transit process opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "http", false)
}

func TestNativePublishedManagedXrayHTTPUsesSubscriptionCredentials(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" || !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("explicit managed Xray process opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, "http", false)
}

func TestNativePublishedManagedXraySOCKSUsesSubscriptionCredentials(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" || !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("explicit managed Xray process opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, "socks", false)
}

func TestNativePublishedManagedSingBoxSOCKSUsesSubscriptionCredentials(t *testing.T) {
	targets := "," + os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS") + ","
	if os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN") == "" || os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" ||
		!strings.Contains(targets, ",sing-box,") || !strings.Contains(targets, ",xray,") {
		t.Skip("explicit managed sing-box and Xray transit process opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "socks", false)
}

func TestNativePublishedManagedSingBoxTrojanUsesSubscriptionCredentials(t *testing.T) {
	targets := "," + os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS") + ","
	if os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN") == "" || os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" ||
		!strings.Contains(targets, ",sing-box,") || !strings.Contains(targets, ",xray,") {
		t.Skip("explicit managed sing-box and Xray transit process opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "trojan", false)
}

func TestNativePublishedManagedXrayTrojanUsesSubscriptionCredentials(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" || !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("explicit managed Xray process opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, "trojan", false)
}

func singBoxClientBin() string {
	if binary := os.Getenv("ROUTEWEAVER_SINGBOX_1_14_4_BIN"); binary != "" {
		return binary
	}
	return os.Getenv("ROUTEWEAVER_SINGBOX_BIN")
}

func TestNativePublishedManagedSingBoxVMessUsesSubscriptionCredentials(t *testing.T) {
	targets := "," + os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS") + ","
	if os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN") == "" || os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" || singBoxClientBin() == "" ||
		!strings.Contains(targets, ",sing-box,") || !strings.Contains(targets, ",xray,") {
		t.Skip("explicit managed sing-box, managed Xray transit, and sing-box client opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "vmess", false)
}

func TestNativePublishedManagedXrayVMessUsesSubscriptionCredentials(t *testing.T) {
	targets := "," + os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS") + ","
	if os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" || singBoxClientBin() == "" ||
		!strings.Contains(targets, ",sing-box,") || !strings.Contains(targets, ",xray,") {
		t.Skip("explicit managed Xray and sing-box client process opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, "vmess", false)
}

func TestNativePublishedManagedSingBoxAnyTLSUsesSubscriptionCredentials(t *testing.T) {
	targets := "," + os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS") + ","
	if os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN") == "" || os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" || singBoxClientBin() == "" ||
		!strings.Contains(targets, ",sing-box,") || !strings.Contains(targets, ",xray,") {
		t.Skip("explicit managed sing-box, managed Xray transit, and sing-box client opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "anytls", false)
}

func TestNativePublishedManagedSingBoxHysteria2UsesSubscriptionCredentials(t *testing.T) {
	targets := "," + os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS") + ","
	if os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN") == "" || os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" || singBoxClientBin() == "" ||
		!strings.Contains(targets, ",sing-box,") || !strings.Contains(targets, ",xray,") {
		t.Skip("explicit managed sing-box, managed Xray transit, and sing-box client opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "hysteria2", false)
}

func TestNativePublishedManagedSingBoxTUICUsesSubscriptionCredentials(t *testing.T) {
	targets := "," + os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS") + ","
	if os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN") == "" || os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" || singBoxClientBin() == "" ||
		!strings.Contains(targets, ",sing-box,") || !strings.Contains(targets, ",xray,") {
		t.Skip("explicit managed sing-box, managed Xray transit, and sing-box client opt-in required")
	}
	testPublishedRoutePrincipals(t, true, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "tuic", false)
}

func provePublishedSingBoxClientTraffic(t *testing.T, body, protocol, ca string) {
	t.Helper()
	var config map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &config); err != nil {
		t.Fatal(err)
	}
	port := publishedFreePort(t)
	// Use an ephemeral loopback client port while preserving the downloaded
	// outbound credentials and routing.
	config["inbounds"] = json.RawMessage(fmt.Sprintf(`[{"type":"mixed","tag":"mixed-in","listen":"127.0.0.1","listen_port":%d}]`, port))
	if ca != "" {
		var outbounds []map[string]json.RawMessage
		if err := json.Unmarshal(config["outbounds"], &outbounds); err != nil {
			t.Fatal(err)
		}
		for _, outbound := range outbounds {
			if string(outbound["type"]) != fmt.Sprintf("%q", protocol) {
				continue
			}
			var tlsOptions map[string]any
			if err := json.Unmarshal(outbound["tls"], &tlsOptions); err != nil {
				t.Fatal(err)
			}
			if tlsOptions["enabled"] != true || tlsOptions["insecure"] == true {
				t.Fatal("download did not require verified TLS")
			}
			tlsOptions["certificate"] = []string{ca}
			outbound["tls"], _ = json.Marshal(tlsOptions)
		}
		config["outbounds"], _ = json.Marshal(outbounds)
	}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "client.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	binary := singBoxClientBin()
	if binary == "" {
		cancel()
		t.Fatal("missing sing-box client binary (ROUTEWEAVER_SINGBOX_1_14_4_BIN or ROUTEWEAVER_SINGBOX_BIN)")
	}
	cmd := exec.CommandContext(ctx, binary, "run", "-c", path, "-D", dir)
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	if err := waitClientReady(ctx, addr, "", done); err != nil {
		t.Fatal(err)
	}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "published sing-box traffic")
	}))
	defer origin.Close()
	transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: addr})}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	response, err := client.Get(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reply, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK || string(reply) != "published sing-box traffic" {
		t.Fatalf("%s HTTP round trip failed: status=%d, read error=%v", protocol, response.StatusCode, err)
	}
}

func provePublishedTrojanTraffic(t *testing.T, body string, clientTLS *tls.Config) {
	t.Helper()
	var config struct {
		Outbounds []struct {
			Type     string
			Server   string
			Port     int `json:"server_port"`
			Password string
			TLS      struct {
				ServerName string `json:"server_name"`
			}
		}
	}
	if err := json.Unmarshal([]byte(body), &config); err != nil {
		t.Fatal(err)
	}
	for _, outbound := range config.Outbounds {
		if outbound.Type != "trojan" {
			continue
		}
		if outbound.Password == "" || outbound.TLS.ServerName != clientTLS.ServerName {
			t.Fatal("Trojan subscription omitted the password or TLS server name")
		}
		port, stop := startPublishedPauseEcho(t)
		defer stop()
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", net.JoinHostPort(outbound.Server, fmt.Sprint(outbound.Port)), clientTLS)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		// Trojan authenticates with hex SHA-224, followed by its CONNECT header.
		request := []byte(fmt.Sprintf("%x\r\n", sha256.Sum224([]byte(outbound.Password))))
		request = append(request, 1, 1, 127, 0, 0, 1, byte(port>>8), byte(port), '\r', '\n')
		payload := []byte("published Trojan traffic")
		if _, err := conn.Write(append(request, payload...)); err != nil {
			t.Fatal(err)
		}
		reply := make([]byte, len(payload))
		if _, err := io.ReadFull(conn, reply); err != nil || !bytes.Equal(reply, payload) {
			t.Fatalf("Trojan echo failed: %v", err)
		}
		return
	}
	t.Fatal("subscription omitted the Trojan outbound")
}

func proveManagedPublishedTrojanEntry(t *testing.T, entryPort int, password string, clientTLS *tls.Config, allowed bool) {
	t.Helper()
	port, stop := startPublishedPauseEcho(t)
	defer stop()
	conn, err := dialPublishedEntry(entryPort, clientTLS)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	hash := sha256.Sum224([]byte(password))
	request := []byte(fmt.Sprintf("%x\r\n", hash))
	request = append(request, 1, 1, 127, 0, 0, 1, byte(port>>8), byte(port), '\r', '\n')
	payload := []byte("published-managed-trojan")
	if _, err := conn.Write(append(request, payload...)); err != nil {
		if !allowed {
			return
		}
		t.Fatalf("write Trojan CONNECT request: %v", err)
	}
	reply := make([]byte, len(payload))
	_, err = io.ReadFull(conn, reply)
	if allowed && (err != nil || !bytes.Equal(reply, payload)) {
		t.Fatalf("published managed Trojan TCP/TLS flow failed: %q %v", reply, err)
	}
	if !allowed && err == nil {
		t.Fatal("invalid or revoked Trojan password reached the target")
	}
}

func publishedFreePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}
func runPublishedNativeTarget(t *testing.T, desired agent.Desired, transport *agent.HTTPTransport) agent.State {
	t.Helper()
	return startPublishedNativeReconciler(t, desired, transport)(t, desired)
}

func startPublishedNativeReconciler(t *testing.T, desired agent.Desired, transport *agent.HTTPTransport) func(*testing.T, agent.Desired) agent.State {
	t.Helper()
	var binary string
	switch desired.AdapterID {
	case render.ServerAdapterManagedXray:
		binary = os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN")
	case render.ServerAdapterManagedSingBox:
		binary = os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	default:
		t.Fatalf("unsupported server adapter in native test: %q", desired.AdapterID)
	}
	if binary == "" {
		t.Fatalf("missing managed runtime binary for %s", desired.AdapterID)
	}
	root, err := os.MkdirTemp("", "rw-published-")
	if err != nil {
		t.Fatal(err)
	}
	retain := false
	t.Cleanup(func() {
		if !retain {
			os.RemoveAll(root)
		}
	})
	// Builds elsewhere in the shared workspace must not replace the executable
	// underneath the supervisor's exact process-identity check.
	content, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	binary = filepath.Join(root, "native-core")
	if err = os.WriteFile(binary, content, 0700); err != nil {
		t.Fatal(err)
	}
	checker, err := agent.NewNativeChecker(desired.AdapterID, desired.CoreVersion, binary, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	supervisor, err := agent.NewProcessSupervisor(checker, agent.SupervisorOptions{AllowLocalProcess: true, StartupGrace: 150 * time.Millisecond, StopTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	reconciler, err := agent.Open(root, desired.Scope, agent.NewRegistry(supervisor), agent.Options{MaxLease: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if desired.AdapterID == render.ServerAdapterManagedXray || desired.AdapterID == render.ServerAdapterManagedSingBox {
		broker, err := agent.StartAdmissionBroker(root, transport)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { broker.Close() })
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := supervisor.Stop(ctx, root); err != nil {
			retain = true
			t.Errorf("native cleanup refused; retained exact identity evidence at %s: %v", root, err)
		}
		reconciler.Close()
	})
	return func(t *testing.T, desired agent.Desired) agent.State {
		t.Helper()
		state, err := reconciler.Submit(context.Background(), desired)
		if err != nil || state.Phase != agent.ObservedConformant {
			retain = true
			t.Fatalf("actual published target %s: phase=%s err=%v evidence=%s", desired.InstanceID, state.Phase, err, root)
		}
		return state
	}
}
func provePublishedPrincipalTraffic(t *testing.T, entryPort int, uuid string, clientTLS *tls.Config) {
	t.Helper()
	checkPublishedPrincipalTraffic(t, entryPort, uuid, clientTLS, true)
}

func checkPublishedPrincipalTraffic(t *testing.T, entryPort int, uuid string, clientTLS *tls.Config, allowed bool) {
	t.Helper()
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		conn, err := echo.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(3 * time.Second))
		payload := make([]byte, len("published-admitted-payload"))
		if _, err = io.ReadFull(conn, payload); err == nil {
			_, _ = conn.Write(payload)
		}
	}()
	conn, err := dialPublishedEntry(entryPort, clientTLS)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	credential, err := hex.DecodeString(strings.ReplaceAll(uuid, "-", ""))
	if err != nil {
		t.Fatal(err)
	}
	port := echo.Addr().(*net.TCPAddr).Port
	header := append([]byte{0}, credential...)
	header = append(header, 0, 1, byte(port>>8), byte(port), 1, 127, 0, 0, 1)
	payload := []byte("published-admitted-payload")
	header = append(header, payload...)
	if _, err = conn.Write(header); err != nil {
		t.Fatal(err)
	}
	response := make([]byte, 2)
	_, err = io.ReadFull(conn, response)
	if !allowed {
		if err == nil {
			t.Fatal("revoked credential received a VLESS response")
		}
		if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
			t.Fatalf("expected connection rejection, got timeout: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatalf("real CP admission blocked published credential: %v", err)
	}
	if response[0] != 0 || response[1] != 0 {
		t.Fatal("invalid VLESS response")
	}
	got := make([]byte, len(payload))
	if _, err = io.ReadFull(conn, got); err != nil || string(got) != string(payload) {
		t.Fatalf("published managed path payload: %q %v", got, err)
	}
}

func startPublishedPauseEcho(t *testing.T) (port int, stop func()) {
	t.Helper()
	return startPublishedPauseEchoAt(t, "127.0.0.1:0")
}

func startPublishedPauseEchoAt(t *testing.T, address string) (port int, stop func()) {
	t.Helper()
	target, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		for {
			conn, err := target.Accept()
			if err != nil {
				return
			}
			go func() {
				<-done
				conn.Close()
			}()
			go func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(3 * entrypolicy.RenewInterval))
				io.Copy(conn, conn)
			}()
		}
	}()
	return target.Addr().(*net.TCPAddr).Port, func() {
		close(done)
		target.Close()
	}
}

func requirePublishedStreamClosed(t *testing.T, stream net.Conn, deadline time.Time) {
	t.Helper()
	if err := stream.SetReadDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	var data [1]byte
	if _, err := stream.Read(data[:]); err == nil {
		t.Fatal("paused stream remained open")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatalf("paused stream did not close before the deadline: %v", err)
	}
}

func provePublishedAdmissionToggle(t *testing.T, toggle func(bool), whileRestricted func(), entries ...publishedBudgetEntry) int64 {
	t.Helper()
	port, stop := startPublishedPauseEcho(t)
	defer stop()
	const payload = "published-admitted-payload"
	var streams []net.Conn
	for _, entry := range entries {
		stream, err := openPublishedStream(entry.port, port, entry.uuid, payload)
		if err != nil {
			t.Fatalf("open listener %d: %v", entry.port, err)
		}
		defer stream.Close()
		streams = append(streams, stream)
	}
	toggle(true)
	deadline := time.Now().Add(entrypolicy.RenewInterval + 4*time.Second)
	for _, stream := range streams {
		requirePublishedStreamClosed(t, stream, deadline)
	}
	for _, entry := range entries {
		checkPublishedPrincipalTraffic(t, entry.port, entry.uuid, nil, false)
	}
	if whileRestricted != nil {
		whileRestricted()
	}
	toggle(false)
	for _, entry := range entries {
		stream, err := openPublishedStream(entry.port, port, entry.uuid, payload)
		if err != nil {
			t.Fatalf("resumed listener %d: %v", entry.port, err)
		}
		stream.Close()
	}
	return int64(len(entries) * len(payload) * 4)
}

// The same account competes through two real managed ingress processes. The
// control plane atomically reserves one finite combined upload+download budget;
// runtime streams cannot exceed it and final settlement charges it once.
func provePublishedSharedBudget(t *testing.T, post func(string, any) map[string]any, baseURL string, admin *http.Client, user sessionClient, plan service.Plan, hostID string, primaryPort int, primaryUUID string, initialUsage int64) {
	t.Helper()
	awaitPublishedBudgetsClosed(t, admin, baseURL, "managed-core")
	defer func() {
		if t.Failed() {
			for _, id := range []string{"managed-core", "second-managed-core"} {
				_, _, evidence := req(t, admin, "GET", baseURL+"/api/agent/instances/"+id+"/admission-budgets", "", nil)
				t.Logf("admission budget evidence for %s: %s", id, evidence)
			}
		}
	}()
	port := publishedFreePort(t)
	instance := domain.CoreInstance{ID: "second-managed-core", HostID: hostID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	tlsMaterial, clientTLS := publishedSyntheticTLS(t)
	endpoint := domain.ManagedEndpoint{ID: "second-managed-entry", InstanceID: instance.ID, Name: "Second public TLS entry", Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: port, TLS: &domain.TLSOptions{Enabled: true, ServerName: clientTLS.ServerName}}}
	post("core-instances", instance)
	post("managed-endpoints", endpoint)
	deployment := httpapi.ServerDeployment{ID: "second-managed-deployment", Name: "Second managed deployment", IR: domain.ServerDeploymentIR{SchemaVersion: "1.0", TopologyRevision: "policy2", Programs: []domain.ServerProgram{{Instance: instance, Listener: endpoint, TLS: tlsMaterial, DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}}}}}
	post("server-deployments", deployment)
	post("published-routes", map[string]any{"id": "second-published-route", "name": "Second direct route", "deploymentId": deployment.ID, "endpointIds": []string{endpoint.ID}, "publicHost": clientTLS.ServerName, "publicPort": port})
	originalPlan := plan
	defer post("services", originalPlan)
	plan.RouteIDs = append(append([]string(nil), plan.RouteIDs...), "second-published-route")
	post("services", plan)
	post("published-routes/second-published-route/principals", map[string]any{"accountId": user.id, "entryId": "second-account-entry", "credentialVersion": "v1"})
	enrollment := post("agent/enrollments", map[string]any{"nodeId": hostID, "instanceId": instance.ID, "expiresAt": time.Now().Add(time.Hour)})
	var scope agent.Scope
	raw, _ := json.Marshal(enrollment["scope"])
	json.Unmarshal(raw, &scope)
	transport, err := agent.NewHTTPTransport(agent.HTTPTransportOptions{BaseURL: baseURL, Token: enrollment["token"].(string), Scope: scope, RequestTimeout: time.Second, MaxAttempts: 1, Backoff: time.Millisecond, AllowLoopbackHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	defer transport.Close()
	opened := openServerDraft(t, admin, baseURL+"/api/server-deployments/"+deployment.ID)
	validation := requireServerValidation(t, admin, baseURL+"/api/server-deployments/"+deployment.ID, opened["revisionToken"].(string))
	publication := post("server-deployments/"+deployment.ID+"/publish", map[string]any{"operationId": "publish-native", "leaseSeconds": 300, "accessAllowed": true, "quotaCertain": true, "expectedFingerprint": validation["fingerprint"]})
	if publication["status"] != "publication-accepted" || publication["nativeChecked"] != false {
		t.Fatalf("publication not accepted: %v", publication)
	}
	desired, err := transport.ReceiveDesired(context.Background(), scope, 0)
	if err != nil || desired == nil {
		t.Fatalf("second entry desired %v %v", desired, err)
	}
	state := runPublishedNativeTarget(t, *desired, transport)
	if err = transport.ReportObservation(context.Background(), scope, state); err != nil {
		t.Fatal(err)
	}
	code, out, rawText := req(t, admin, "GET", baseURL+"/api/users/"+user.id+"/entries/second-account-entry/reveal", "", nil)
	if code != 200 {
		t.Fatalf("second effective entry %d %s", code, rawText)
	}
	if strings.Contains(rawText, "PRIVATE KEY") || strings.Contains(rawText, tlsMaterial.PrivateKeyPEM) {
		t.Fatal("public TLS entry leaked server private material")
	}
	if out["connection"].(map[string]any)["host"] != clientTLS.ServerName {
		t.Fatal("public TLS address was not preserved")
	}
	if untrusted, err := dialPublishedEntry(port, &tls.Config{ServerName: clientTLS.ServerName, MinVersion: tls.VersionTLS13}); err == nil {
		untrusted.Close()
		t.Fatal("synthetic server TLS accepted without scoped CA trust")
	}
	secondUUID := out["connection"].(map[string]any)["uuid"].(string)
	provePublishedPrincipalTraffic(t, port, secondUUID, clientTLS)
	settledBefore := initialUsage + int64(len("published-admitted-payload")*2)
	awaitPublishedUsage(t, user, baseURL, settledBefore, settledBefore)
	awaitPublishedBudgetsClosed(t, admin, baseURL, "second-managed-core")
	exercisePublishedFiniteBudget(t, post, baseURL, user, plan, settledBefore,
		publishedBudgetEntry{port: primaryPort, uuid: primaryUUID},
		publishedBudgetEntry{port: port, uuid: secondUUID, tls: clientTLS}, nil)
}

type publishedBudgetEntry struct {
	port int
	uuid string
	tls  *tls.Config
}

const publishedBudgetAllowance = 4096

func exercisePublishedFiniteBudget(t *testing.T, post func(string, any) map[string]any, baseURL string, user sessionClient, plan service.Plan, settledBefore int64, first, second publishedBudgetEntry, whileExhausted func()) {
	t.Helper()
	originalPlan := plan
	const allowance = publishedBudgetAllowance
	plan.QuotaBytes = settledBefore + allowance
	post("services", plan)
	defer post("services", originalPlan)
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var targetBytes, clientBytes atomic.Int64
	var serving sync.WaitGroup
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for {
			conn, err := echo.Accept()
			if err != nil {
				return
			}
			serving.Add(1)
			go func() {
				defer serving.Done()
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(4 * time.Second))
				buffer := make([]byte, 1024)
				for {
					n, err := conn.Read(buffer)
					if n > 0 {
						targetBytes.Add(int64(n))
						if _, writeErr := conn.Write(buffer[:n]); writeErr != nil {
							return
						}
					}
					if err != nil {
						return
					}
				}
			}()
		}
	}()
	targetPort := echo.Addr().(*net.TCPAddr).Port
	var flows sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 8; i++ {
		flows.Add(1)
		go func(index int) {
			defer flows.Done()
			<-start
			entry := first
			if index%2 == 1 {
				entry = second
			}
			conn, err := dialPublishedEntry(entry.port, entry.tls)
			if err != nil {
				return
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(4 * time.Second))
			credential, _ := hex.DecodeString(strings.ReplaceAll(entry.uuid, "-", ""))
			header := append([]byte{0}, credential...)
			header = append(header, 0, 1, byte(targetPort>>8), byte(targetPort), 1, 127, 0, 0, 1)
			header = append(header, bytes.Repeat([]byte("b"), 256)...)
			if _, err = conn.Write(header); err != nil {
				return
			}
			response := make([]byte, 2)
			if _, err = io.ReadFull(conn, response); err != nil {
				return
			}
			if response[0] != 0 || response[1] != 0 {
				return
			}
			_, _ = conn.Write(bytes.Repeat([]byte("b"), 128<<10))
			n, _ := io.Copy(io.Discard, conn)
			clientBytes.Add(n)
		}(i)
	}
	defer func() {
		echo.Close()
		<-acceptDone
		serving.Wait()
	}()
	close(start)
	flows.Wait()
	transferred := targetBytes.Load() + clientBytes.Load()
	if transferred <= 0 || transferred > allowance {
		_, _, evidence := req(t, user.c, "GET", baseURL+"/api/me/overview", "", nil)
		t.Fatalf("shared native finite budget exceeded or carried no payload: upstream=%d downstream=%d allowance=%d ledger=%s", targetBytes.Load(), clientBytes.Load(), allowance, evidence)
	}
	awaitPublishedUsage(t, user, baseURL, settledBefore+allowance, settledBefore+allowance)
	code, out, rawText := req(t, user.c, "GET", baseURL+"/api/me/overview", "", nil)
	if code != 200 || out["status"] != "exhausted" {
		t.Fatalf("quota exhaustion not reflected in same ledger %d %s", code, rawText)
	}
	before := targetBytes.Load()
	for _, entry := range []publishedBudgetEntry{first, second} {
		if conn, err := openPublishedStreamWithTLS(entry.port, targetPort, entry.uuid, "after-exhaustion", entry.tls); err == nil {
			conn.Close()
			t.Fatalf("listener %d accepted replenishment-free traffic after quota exhaustion", entry.port)
		}
	}
	if targetBytes.Load() != before {
		t.Fatal("a denied post-exhaustion flow reached the echo target")
	}
	if whileExhausted != nil {
		whileExhausted()
	}
	awaitPublishedUsage(t, user, baseURL, settledBefore+allowance, settledBefore+allowance)
}
func awaitPublishedUsage(t *testing.T, user sessionClient, baseURL string, rawBytes, weightedBytes int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		code, out, raw := req(t, user.c, "GET", baseURL+"/api/me/overview", "", nil)
		if code != 200 {
			t.Fatalf("settled overview %d %s", code, raw)
		}
		usage := out["usage"].(map[string]any)
		if usage["rawBytes"] == float64(rawBytes) && usage["weightedBytes"] == float64(weightedBytes) && out["accountingPending"] == false {
			return
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("native byte settlement mismatch want %d/%d: %s", rawBytes, weightedBytes, raw)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func awaitPublishedBudgetsClosed(t *testing.T, admin *http.Client, baseURL, instanceID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		code, _, raw := req(t, admin, "GET", baseURL+"/api/agent/instances/"+instanceID+"/admission-budgets", "", nil)
		var budgets []struct {
			Closed bool `json:"closed"`
		}
		if code != 200 || json.Unmarshal([]byte(raw), &budgets) != nil {
			t.Fatalf("inspect final native settlements: %d %s", code, raw)
		}
		closed := len(budgets) > 0
		for _, budget := range budgets {
			closed = closed && budget.Closed
		}
		if closed {
			return
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("native presence did not finalize: %s", raw)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
