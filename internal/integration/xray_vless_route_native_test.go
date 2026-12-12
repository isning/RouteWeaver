//go:build linux

package integration_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/proxy"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestNativeXrayServerRoutesByVLESSRouteNumber(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("requires explicit local Xray process opt-in")
	}
	testXrayServerRoutesByVLESSRouteNumber(t)
}

func testXrayServerRoutesByVLESSRouteNumber(t *testing.T) {
	t.Helper()
	binary := os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN")
	if binary == "" {
		t.Skip("requires ROUTEWEAVER_MANAGED_XRAY_BIN")
	}
	clientBinary := os.Getenv("ROUTEWEAVER_CLIENT_XRAY_CURRENT_BIN")
	if clientBinary == "" {
		clientBinary = os.Getenv("ROUTEWEAVER_XRAY_BIN")
	}
	if clientBinary == "" {
		t.Fatal("requires ROUTEWEAVER_CLIENT_XRAY_CURRENT_BIN or ROUTEWEAVER_XRAY_BIN")
	}
	baseUUID := "00001111-2222-3333-4444-555555555555"
	serverPort := freeTCPPort(t)
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	var targetRequests atomic.Int64
	go func() {
		for {
			connection, err := target.Accept()
			if err != nil {
				return
			}
			go func(connection net.Conn) {
				defer connection.Close()
				line, err := bufio.NewReader(connection).ReadString('\n')
				if err != nil {
					return
				}
				targetRequests.Add(1)
				_, _ = io.WriteString(connection, "route matched: "+line)
			}(connection)
		}
	}()
	instance := domain.CoreInstance{ID: "vless-route-core", HostID: "local-host", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	program := domain.ServerProgram{
		Instance:          instance,
		Listener:          domain.ManagedEndpoint{ID: "vless-route-entry", InstanceID: instance.ID, Name: "VLESS entry", Connection: domain.Connection{Host: "127.0.0.1", Port: serverPort, Protocol: "vless", UUID: baseUUID}},
		DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
		DefaultAction:     domain.ActionRef{Kind: "reject"},
		Rules: []domain.PolicyRule{{ID: "route-range-overlap", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
			{Op: "vless-route", Value: "14-20,100-200"},
			{Op: "vless-route", Value: "18-24,150-250"},
		}}, Action: domain.ActionRef{Kind: "direct"}}},
	}
	program.Listener.Authentication = "principals"
	program.Listener.Connection.UUID = ""
	for i, uuid := range []string{
		"00001111-2222-000e-4444-555555555555",
		"00001111-2222-0012-4444-555555555555",
		"00001111-2222-0014-4444-555555555555",
		"00001111-2222-0015-4444-555555555555",
	} {
		program.Principals = append(program.Principals, domain.ServerPrincipal{
			SubjectID: fmt.Sprintf("route-user-%d", i), AccountID: fmt.Sprintf("route-account-%d", i), RouteID: "route", CredentialVersion: "v1",
			PolicyRevision: "policy-1", CycleID: "cycle-1",
			Credential: domain.PrincipalCredential{UUID: uuid}, Action: domain.ActionRef{Kind: "reject"},
		})
	}
	artifacts, err := renderNativeServer(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "vless-route-native", TopologyRevision: "1", Programs: []domain.ServerProgram{program}})
	if err != nil {
		t.Fatal(err)
	}
	for i := range artifacts {
		artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, instance.ID+"/")
	}
	apply, _ := openOwnedFixtureCoreEnv(t, instance.ID, instance.AdapterID, instance.Version, binary)
	state, err := apply(1, artifacts)
	requireOwnedActivation(t, instance.ID, state, err)

	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	request := func(uuid string) (string, error) {
		socksPort := freeTCPPort(t)
		config := map[string]any{
			"log":      map[string]any{"loglevel": "debug"},
			"inbounds": []any{map[string]any{"tag": "local-socks", "listen": "127.0.0.1", "port": socksPort, "protocol": "socks", "settings": map[string]any{"auth": "noauth"}}},
			"outbounds": []any{
				map[string]any{"tag": "vless-route", "protocol": "vless", "settings": map[string]any{"vnext": []any{map[string]any{"address": "127.0.0.1", "port": serverPort, "users": []any{map[string]any{"id": uuid, "encryption": "none"}}}}}, "streamSettings": map[string]any{"network": "tcp", "security": "none"}},
				map[string]any{"tag": "direct", "protocol": "freedom"},
			},
			"routing": map[string]any{"rules": []any{map[string]any{"type": "field", "inboundTag": []string{"local-socks"}, "outboundTag": "vless-route"}}},
		}
		body, err := json.Marshal(config)
		if err != nil {
			return "", err
		}
		clientConfig := filepath.Join(root, fmt.Sprintf("client-%d.json", socksPort))
		if err := os.WriteFile(clientConfig, body, 0600); err != nil {
			return "", err
		}
		clientCtx, stopClient := context.WithCancel(ctx)
		defer stopClient()
		client := exec.CommandContext(clientCtx, clientBinary, "run", "-config", clientConfig)
		var clientLogs synchronizedTestBuffer
		client.Stdout, client.Stderr = &clientLogs, &clientLogs
		if err := client.Start(); err != nil {
			return "", err
		}
		defer func() {
			stopClient()
			_ = client.Wait()
			if t.Failed() {
				t.Logf("Xray client logs:\n%s", clientLogs.String())
			}
		}()
		waitTCPListener(t, ctx, "127.0.0.1", socksPort, &clientLogs)
		dialer, err := proxy.SOCKS5("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprint(socksPort)), nil, &net.Dialer{Timeout: time.Second})
		if err != nil {
			return "", err
		}
		connection, err := dialer.Dial("tcp", target.Addr().String())
		if err != nil {
			return "", err
		}
		defer connection.Close()
		_ = connection.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := io.WriteString(connection, "ping\n"); err != nil {
			return "", err
		}
		response, err := bufio.NewReader(connection).ReadString('\n')
		if err != nil {
			err = fmt.Errorf("%w; target accepts=%d; client logs=%s", err, targetRequests.Load(), clientLogs.String())
		}
		return response, err
	}
	if body, err := request("00001111-2222-000e-4444-555555555555"); err == nil {
		t.Fatalf("VLESS route 14 unexpectedly passed the intersected route ranges: body=%q", body)
	}
	for _, routeUUID := range []string{"00001111-2222-0012-4444-555555555555", "00001111-2222-0014-4444-555555555555"} {
		if body, err := request(routeUUID); err != nil || body != "route matched: ping\n" {
			t.Fatalf("VLESS route number in the intersected range did not reach the matching action: body=%q err=%v", body, err)
		}
	}
	if body, err := request("00001111-2222-0015-4444-555555555555"); err == nil {
		t.Fatalf("VLESS route 21 unexpectedly passed the intersected route ranges: body=%q", body)
	}
	if count := targetRequests.Load(); count != 2 {
		t.Fatalf("unexpected target request count: got %d want 2", count)
	}
}

type synchronizedTestBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *synchronizedTestBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *synchronizedTestBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func waitTCPListener(t *testing.T, ctx context.Context, host string, port int, logs interface{ String() string }) {
	t.Helper()
	address := net.JoinHostPort(host, fmt.Sprint(port))
	for ctx.Err() == nil {
		connection, err := net.DialTimeout("tcp4", address, 50*time.Millisecond)
		if err == nil {
			_ = connection.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("listener %s did not start: %s", address, logs.String())
}
