//go:build linux

package integration_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestNativeXrayClientLeastLoadPrefersStableProbe(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("requires explicit local Xray process opt-in")
	}
	var targets []struct{ version, binary string }
	if binary := os.Getenv("ROUTEWEAVER_CLIENT_XRAY_CURRENT_BIN"); binary != "" {
		targets = append(targets, struct{ version, binary string }{render.ClientXrayVersion, binary})
	}
	if binary := os.Getenv("ROUTEWEAVER_XRAY_BIN"); binary != "" {
		targets = append(targets, struct{ version, binary string }{render.HistoricalClientXrayVersion, binary})
	}
	if len(targets) == 0 {
		t.Fatal("selected native process test requires an exact local Xray binary")
	}
	for _, target := range targets {
		t.Run(target.version, func(t *testing.T) { runXrayClientLeastLoadPrefersStableProbe(t, target.binary) })
	}
}

func TestNativeXrayClientHealthGroupUsesFallbackWhenAllProbesFail(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("requires explicit local Xray process opt-in")
	}
	binary := os.Getenv("ROUTEWEAVER_XRAY_BIN")
	if binary == "" {
		binary = os.Getenv("ROUTEWEAVER_CLIENT_XRAY_CURRENT_BIN")
	}
	if binary == "" {
		t.Fatal("selected native process test requires an exact local Xray binary")
	}
	probePort := freeClientTCPPort(t)
	targetOrigin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "backup") }))
	t.Cleanup(targetOrigin.Close)
	targetPort := targetOrigin.Listener.Addr().(*net.TCPAddr).Port
	var failedProbes, groupTargets, fallbackTargets atomic.Int64
	west := startClientFallbackProxy(t, probePort, targetPort, "west", true, &failedProbes, &groupTargets, &fallbackTargets)
	east := startClientFallbackProxy(t, probePort, targetPort, "east", true, &failedProbes, &groupTargets, &fallbackTargets)
	backup := startClientFallbackProxy(t, probePort, targetPort, "backup", false, &failedProbes, &groupTargets, &fallbackTargets)
	port := func(listener net.Listener) int { return listener.Addr().(*net.TCPAddr).Port }
	mixedPort := freeClientTCPPort(t)
	profile := domain.ClientProfileIR{
		SchemaVersion: "1.0", ID: "health-fallback", OwnerID: "fixture", Name: "Health fallback fixture", Revision: "1",
		Endpoints: []domain.ClientEndpoint{
			{ID: "west", Name: "West", OwnerID: "fixture", Origin: "imported", Connection: domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: port(west)}},
			{ID: "east", Name: "East", OwnerID: "fixture", Origin: "imported", Connection: domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: port(east)}},
			{ID: "backup", Name: "Backup", OwnerID: "fixture", Origin: "imported", Connection: domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: port(backup)}},
		},
		Groups:        []domain.PolicyGroup{{ID: "automatic", Name: "Automatic", Kind: "url-test", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "west"}, {Kind: "endpoint", Ref: "east"}}, XrayFallbackEndpointID: "backup", TestURL: fmt.Sprintf("https://probe.invalid:%d/health", probePort), IntervalSeconds: 1}},
		DefaultAction: domain.ActionRef{Kind: "group", Ref: "automatic"}, Runtime: domain.ClientRuntime{MixedPort: mixedPort},
	}
	result, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "xray-client.json")
	if err := os.WriteFile(configPath, []byte(result.Artifacts[0].Content), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "-config", configPath)
	var logs strings.Builder
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
		if t.Failed() {
			t.Log(logs.String())
		}
	}()
	for {
		conn, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", mixedPort), 50*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("Xray client did not start: %s", logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	deadline := time.Now().Add(30 * time.Second)
	for failedProbes.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if failedProbes.Load() < 2 {
		t.Fatalf("Xray did not probe both unhealthy client group members (failed probes=%d)\n%s", failedProbes.Load(), logs.String())
	}
	conn := dialXrayClientSOCKS(t, mixedPort, "target.invalid", targetPort)
	defer conn.Close()
	_, _ = io.WriteString(conn, "GET /fallback HTTP/1.1\r\nHost: target.invalid\r\nConnection: close\r\n\r\n")
	response, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatalf("Xray client request after failed probes: %v\n%s", err, logs.String())
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK || string(body) != "backup" || fallbackTargets.Load() == 0 || groupTargets.Load() != 0 {
		t.Fatalf("client traffic did not use only the fixed fallback (status=%d body=%q err=%v fallback traffic=%d group traffic=%d)\n%s", response.StatusCode, body, err, fallbackTargets.Load(), groupTargets.Load(), logs.String())
	}
}

func startClientFallbackProxy(t *testing.T, probePort, targetPort int, label string, failProbe bool, failedProbes, groupTargets, fallbackTargets *atomic.Int64) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			go func(client net.Conn) {
				defer client.Close()
				request, err := http.ReadRequest(bufio.NewReader(client))
				if err != nil {
					return
				}
				destination := request.Host
				if request.URL != nil && request.URL.Host != "" {
					destination = request.URL.Host
				}
				_, portText, _ := net.SplitHostPort(destination)
				port, _ := strconv.Atoi(portText)
				if port == probePort {
					if failProbe {
						failedProbes.Add(1)
						_, _ = io.WriteString(client, "HTTP/1.1 503 Unavailable\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
					} else {
						_, _ = io.WriteString(client, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
					}
					return
				}
				if port != targetPort || request.Method != http.MethodConnect {
					_, _ = fmt.Fprintf(client, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(label), label)
					return
				}
				if label != "backup" {
					groupTargets.Add(1)
				}
				backend, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", targetPort), time.Second)
				if err != nil {
					_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				defer backend.Close()
				if label == "backup" {
					fallbackTargets.Add(1)
				}
				_, _ = io.WriteString(client, "HTTP/1.1 200 Connection established\r\n\r\n")
				go io.Copy(backend, client)
				_, _ = io.Copy(client, backend)
			}(client)
		}
	}()
	return listener
}

func freeClientTCPPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return port
}

func runXrayClientLeastLoadPrefersStableProbe(t *testing.T, binary string) {
	t.Helper()
	caPEM, probeTLS := healthProbeCertificates(t)
	probe := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	probe.TLS = probeTLS.Clone()
	probe.StartTLS()
	t.Cleanup(probe.Close)
	probePort := probe.Listener.Addr().(*net.TCPAddr).Port
	targetOrigin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	t.Cleanup(targetOrigin.Close)
	targetPort := targetOrigin.Listener.Addr().(*net.TCPAddr).Port
	var stableProbes, jitterProbes, stableTargets, jitterTargets atomic.Int64
	stableProxy := startLeastLoadHTTPProxy(t, probePort, targetPort, false, &stableProbes, &stableTargets)
	jitterProxy := startLeastLoadHTTPProxy(t, probePort, targetPort, true, &jitterProbes, &jitterTargets)
	stablePort := stableProxy.Addr().(*net.TCPAddr).Port
	jitterPort := jitterProxy.Addr().(*net.TCPAddr).Port
	defer stableProxy.Close()
	defer jitterProxy.Close()

	reserved, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mixedPort := reserved.Addr().(*net.TCPAddr).Port
	_ = reserved.Close()
	profile := domain.ClientProfileIR{
		SchemaVersion: "1.0", ID: "least-load", OwnerID: "fixture", Name: "Least load fixture", Revision: "1",
		Endpoints: []domain.ClientEndpoint{
			{ID: "stable", Name: "Stable", OwnerID: "fixture", Origin: "imported", Connection: domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: stablePort}},
			{ID: "jitter", Name: "Jitter", OwnerID: "fixture", Origin: "imported", Connection: domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: jitterPort}},
		},
		Groups: []domain.PolicyGroup{{ID: "balanced", Name: "Balanced", Kind: "load-balance", Strategy: "least-load",
			Members: []domain.ActionRef{{Kind: "endpoint", Ref: "stable"}, {Kind: "endpoint", Ref: "jitter"}}, TestURL: probe.URL + "/health", IntervalSeconds: 1}},
		DefaultAction: domain.ActionRef{Kind: "group", Ref: "balanced"}, Runtime: domain.ClientRuntime{MixedPort: mixedPort},
	}
	result, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "xray-client.json")
	if err := os.WriteFile(configPath, []byte(result.Artifacts[0].Content), 0600); err != nil {
		t.Fatal(err)
	}
	trustPath := filepath.Join(t.TempDir(), "probe-ca.pem")
	if err := os.WriteFile(trustPath, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "-config", configPath)
	cmd.Env = append(os.Environ(), "SSL_CERT_FILE="+trustPath)
	var logs strings.Builder
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
		if t.Failed() {
			t.Log(logs.String())
		}
	}()
	for {
		conn, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", mixedPort), 50*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("Xray client did not start: %s", logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Burst Observatory samples at randomized times within a 20-second cycle.
	deadline := time.Now().Add(42 * time.Second)
	for stableProbes.Load() < 2 || jitterProbes.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("Xray observatory did not probe both group members: stable=%d jitter=%d\n%s", stableProbes.Load(), jitterProbes.Load(), logs.String())
		}
		time.Sleep(25 * time.Millisecond)
	}
	// The proxy increments probe counters only after the simulated RTT, but give
	// the core one scheduling tick to publish the resulting observation.
	time.Sleep(250 * time.Millisecond)
	for i := 0; i < 4; i++ {
		conn := dialXrayClientSOCKS(t, mixedPort, "target.invalid", targetPort)
		_, _ = io.WriteString(conn, "GET /route HTTP/1.1\r\nHost: target.invalid\r\nConnection: close\r\n\r\n")
		response, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodGet})
		if err != nil {
			_ = conn.Close()
			t.Fatalf("Xray leastLoad request failed: %v\n%s", err, logs.String())
		}
		body, readErr := io.ReadAll(response.Body)
		_ = response.Body.Close()
		_ = conn.Close()
		if readErr != nil || response.StatusCode != http.StatusOK || string(body) != "ok" {
			t.Fatalf("Xray leastLoad request returned status=%d body=%q err=%v", response.StatusCode, body, readErr)
		}
	}
	if stableTargets.Load() != 4 || jitterTargets.Load() != 0 {
		t.Fatalf("leastLoad did not prefer the stable observed route: stable=%d jitter=%d probes=(%d,%d)\n%s",
			stableTargets.Load(), jitterTargets.Load(), stableProbes.Load(), jitterProbes.Load(), logs.String())
	}
}

func startLeastLoadHTTPProxy(t *testing.T, probePort, targetPort int, jitter bool, probes, targets *atomic.Int64) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var probeSequence atomic.Int64
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			go func(client net.Conn) {
				defer client.Close()
				request, err := http.ReadRequest(bufio.NewReader(client))
				if err != nil {
					return
				}
				destination := request.Host
				if request.URL != nil && request.URL.Host != "" {
					destination = request.URL.Host
				}
				_, portText, _ := net.SplitHostPort(destination)
				port, _ := strconv.Atoi(portText)
				if port == probePort {
					sequence := probeSequence.Add(1)
					if jitter && sequence%2 == 0 {
						time.Sleep(800 * time.Millisecond)
					}
					probes.Add(1)
				} else if port == targetPort {
					targets.Add(1)
				}
				if request.Method != http.MethodConnect {
					_, _ = fmt.Fprintf(client, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\nok", len("ok"))
					return
				}
				backendAddress := fmt.Sprintf("127.0.0.1:%d", port)
				if port == targetPort {
					backendAddress = fmt.Sprintf("127.0.0.1:%d", targetPort)
				}
				backend, err := net.DialTimeout("tcp4", backendAddress, time.Second)
				if err != nil {
					_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				defer backend.Close()
				_, _ = io.WriteString(client, "HTTP/1.1 200 Connection established\r\n\r\n")
				go io.Copy(backend, client)
				_, _ = io.Copy(client, backend)
			}(client)
		}
	}()
	return listener
}

func dialXrayClientSOCKS(t *testing.T, port int, host string, targetPort int) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		t.Fatal(err)
	}
	var response [2]byte
	if _, err := io.ReadFull(conn, response[:]); err != nil || response != [2]byte{5, 0} {
		_ = conn.Close()
		t.Fatalf("SOCKS negotiation failed: %v %v", response, err)
	}
	if len(host) > 255 {
		_ = conn.Close()
		t.Fatal("test destination hostname is too long")
	}
	request := []byte{5, 1, 0, 3, byte(len(host))}
	request = append(request, host...)
	request = append(request, byte(targetPort>>8), byte(targetPort))
	if _, err := conn.Write(request); err != nil {
		t.Fatal(err)
	}
	var header [4]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil || header[1] != 0 {
		_ = conn.Close()
		t.Fatalf("SOCKS CONNECT failed: %v %v", header, err)
	}
	addressBytes := 4
	if header[3] == 3 {
		var size [1]byte
		if _, err := io.ReadFull(conn, size[:]); err != nil {
			t.Fatal(err)
		}
		addressBytes = int(size[0])
	} else if header[3] == 4 {
		addressBytes = 16
	}
	if _, err := io.CopyN(io.Discard, conn, int64(addressBytes+2)); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	return conn
}
