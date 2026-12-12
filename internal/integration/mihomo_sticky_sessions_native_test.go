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
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

// The target and source stay fixed while new SOCKS sessions are opened. This
// checks Mihomo's documented sticky-session behavior across fresh connections.
func TestNativeMihomoStickySessionsKeepTargetOnOneProxy(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_CLIENT_PROCESS_TESTS")+",", ",mihomo,") {
		t.Skip("requires explicit local Mihomo client process opt-in")
	}
	binary := os.Getenv("ROUTEWEAVER_MIHOMO_BIN")
	if binary == "" {
		t.Fatal("selected native Mihomo process test requires ROUTEWEAVER_MIHOMO_BIN")
	}
	version, err := exec.Command(binary, "-v").CombinedOutput()
	if err != nil || !strings.Contains(string(version), render.MihomoVersion) {
		t.Fatalf("native version mismatch: expected %s, got %s (%v)", render.MihomoVersion, version, err)
	}
	caPEM, probeTLS := healthProbeCertificates(t)
	probe := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	probe.TLS = probeTLS.Clone()
	probe.StartTLS()
	t.Cleanup(probe.Close)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "sticky-target-ok") }))
	t.Cleanup(target.Close)
	targetPort := target.Listener.Addr().(*net.TCPAddr).Port
	var firstHits, secondHits atomic.Int64
	first := startMihomoStickyHTTPProxy(t, targetPort, &firstHits)
	second := startMihomoStickyHTTPProxy(t, targetPort, &secondHits)
	firstPort := first.Addr().(*net.TCPAddr).Port
	secondPort := second.Addr().(*net.TCPAddr).Port
	t.Cleanup(func() { _ = first.Close(); _ = second.Close() })

	mixed, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mixedPort := mixed.Addr().(*net.TCPAddr).Port
	_ = mixed.Close()
	p := domain.ClientProfileIR{
		SchemaVersion: "1.0", ID: "mihomo-sticky", Name: "Mihomo sticky fixture", OwnerID: "local", Revision: "1",
		Endpoints: []domain.ClientEndpoint{
			{ID: "first", Name: "First", OwnerID: "local", Origin: "imported", Connection: domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: firstPort}},
			{ID: "second", Name: "Second", OwnerID: "local", Origin: "imported", Connection: domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: secondPort}},
		},
		Groups:        []domain.PolicyGroup{{ID: "sticky", Name: "Sticky", Kind: "load-balance", Strategy: "sticky-sessions", Members: []domain.ActionRef{{Kind: "endpoint", Ref: "first"}, {Kind: "endpoint", Ref: "second"}}, TestURL: probe.URL + "/health", IntervalSeconds: 1}},
		DefaultAction: domain.ActionRef{Kind: "group", Ref: "sticky"}, Runtime: domain.ClientRuntime{MixedPort: mixedPort},
	}
	result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	configPath := filepath.Join(dir, result.Artifacts[0].Path)
	if err = os.WriteFile(configPath, []byte(result.Artifacts[0].Content), 0600); err != nil {
		t.Fatal(err)
	}
	trustPath := filepath.Join(dir, "probe-ca.pem")
	if err = os.WriteFile(trustPath, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "-d", dir, "-f", configPath)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "SSL_CERT_FILE="+trustPath)
	var logs strings.Builder
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err = cmd.Start(); err != nil {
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
		conn, dialErr := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", mixedPort), 50*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("Mihomo did not start: %v\n%s", dialErr, logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	deadline := time.Now().Add(5 * time.Second)
	for firstHits.Load()+secondHits.Load() == 0 && time.Now().Before(deadline) {
		conn, requestErr := socksConnectDestination(fmt.Sprintf("127.0.0.1:%d", mixedPort), "sticky.example", targetPort)
		if requestErr == nil {
			_, _ = io.WriteString(conn, fmt.Sprintf("GET / HTTP/1.1\r\nHost: sticky.example:%d\r\nConnection: close\r\n\r\n", targetPort))
			response, readErr := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodGet})
			if readErr == nil {
				body, _ := io.ReadAll(response.Body)
				_ = response.Body.Close()
				if response.StatusCode != http.StatusOK || string(body) != "sticky-target-ok" {
					_ = conn.Close()
					t.Fatalf("unexpected target response: status=%d body=%q", response.StatusCode, body)
				}
			}
			_ = conn.Close()
			if readErr != nil {
				time.Sleep(100 * time.Millisecond)
				continue
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if firstHits.Load()+secondHits.Load() == 0 {
		t.Fatalf("no request reached either HTTP proxy\n%s", logs.String())
	}
	for range 5 {
		conn, requestErr := socksConnectDestination(fmt.Sprintf("127.0.0.1:%d", mixedPort), "sticky.example", targetPort)
		if requestErr != nil {
			t.Fatal(requestErr)
		}
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		_, _ = io.WriteString(conn, fmt.Sprintf("GET / HTTP/1.1\r\nHost: sticky.example:%d\r\nConnection: close\r\n\r\n", targetPort))
		response, readErr := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodGet})
		if readErr != nil {
			_ = conn.Close()
			t.Fatalf("Mihomo sticky request failed: %v\n%s", readErr, logs.String())
		}
		body, readErr := io.ReadAll(response.Body)
		_ = response.Body.Close()
		_ = conn.Close()
		if readErr != nil || response.StatusCode != http.StatusOK || string(body) != "sticky-target-ok" {
			t.Fatalf("unexpected sticky request response: status=%d body=%q err=%v", response.StatusCode, body, readErr)
		}
	}
	if (firstHits.Load() == 0) == (secondHits.Load() == 0) {
		t.Fatalf("same source and destination did not stay on a single proxy: first=%d second=%d\n%s", firstHits.Load(), secondHits.Load(), logs.String())
	}
}

func startMihomoStickyHTTPProxy(t *testing.T, targetPort int, targetHits *atomic.Int64) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			client, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			go func(client net.Conn) {
				defer client.Close()
				_ = client.SetDeadline(time.Now().Add(5 * time.Second))
				request, readErr := http.ReadRequest(bufio.NewReader(client))
				if readErr != nil {
					return
				}
				if request.Method != http.MethodConnect {
					_, _ = io.WriteString(client, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
					return
				}
				_, port, _ := net.SplitHostPort(request.Host)
				if port != fmt.Sprint(targetPort) {
					_, _ = io.WriteString(client, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
					return
				}
				targetHits.Add(1)
				backend, dialErr := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", targetPort), time.Second)
				if dialErr != nil {
					_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				defer backend.Close()
				_, _ = io.WriteString(client, "HTTP/1.1 200 Connection established\r\n\r\n")
				go func() { _, _ = io.Copy(backend, client) }()
				_, _ = io.Copy(client, backend)
			}(client)
		}
	}()
	return listener
}
