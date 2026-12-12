//go:build linux

package integration_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/proxy"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestNativeXrayServerGeoIPRuleRoutesPrivateAddress(t *testing.T) {
	runNativeXrayServerGeoRuleTraffic(t, domain.MatchExpression{Op: "geoip", Value: "private"}, "", false)
}

func TestNativeXrayServerGeoSiteRuleRoutesGoogleDomain(t *testing.T) {
	runNativeXrayServerGeoRuleTraffic(t, domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
		{Op: "server-principal", Value: "fixture-user"},
		{Op: "geosite", Value: "google"},
	}}, "www.google.com", true)
}

func runNativeXrayServerGeoRuleTraffic(t *testing.T, match domain.MatchExpression, requestedTarget string, forwardToLocalTarget bool) {
	t.Helper()
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("requires explicit local Xray process opt-in")
	}
	binary := os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN")
	if binary == "" {
		t.Skip("requires ROUTEWEAVER_MANAGED_XRAY_BIN")
	}
	clientBinary := os.Getenv("ROUTEWEAVER_CLIENT_XRAY_CURRENT_BIN")
	if clientBinary == "" {
		clientBinary = os.Getenv("ROUTEWEAVER_XRAY_BIN")
	}
	if clientBinary == "" {
		t.Fatal("requires ROUTEWEAVER_CLIENT_XRAY_CURRENT_BIN or ROUTEWEAVER_XRAY_BIN for native client")
	}
	assets := os.Getenv("ROUTEWEAVER_XRAY_ASSET_DIR")
	if assets == "" {
		assets = filepath.Join("..", "..", "bin", "verification", "geodata-source")
	}
	absAssets, err := filepath.Abs(assets)
	if err != nil {
		t.Fatalf("resolve geodata asset directory: %v", err)
	}
	assets = absAssets
	for _, name := range []string{"geoip.dat", "geosite.dat"} {
		if _, err := os.Stat(filepath.Join(assets, name)); err != nil {
			t.Skipf("official Xray geodata fixture %s is unavailable: %v", name, err)
		}
	}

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
				_, _ = io.WriteString(connection, "server route matched: "+line)
			}(connection)
		}
	}()

	serverPort := freeTCPPort(t)
	instance := domain.CoreInstance{ID: "geoip-route-core", HostID: "local-host", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	const fixtureUUID = "00001111-2222-4333-8444-555555555555"
	if requestedTarget == "" {
		requestedTarget = target.Addr().String()
	}
	rule := domain.PolicyRule{ID: "geo-data-match", Match: match, Action: domain.ActionRef{Kind: "direct"}}
	allowCIDRs := []string{"127.0.0.1/32"}
	var connectors []domain.ServerConnector
	if forwardToLocalTarget {
		dnsCloser, dnsPort, dnsErr := serveCacheFixtureDNS(t, "udp", nil)
		if dnsErr != nil {
			t.Fatal(dnsErr)
		}
		t.Cleanup(func() { _ = dnsCloser.Close() })
		instance.DNSUpstream = domain.CoreDNSUpstream{Address: "127.0.0.1", Port: dnsPort, Transport: "udp", AddressFamily: "ipv4"}
		allowCIDRs = append(allowCIDRs, "127.0.0.2/32")
		relayPort := startGeoLoopbackRelay(t, target.Addr().String())
		connectors = []domain.ServerConnector{{ID: "matched-exit", Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: relayPort}}}
		rule.Action = domain.ActionRef{Kind: "forward", Ref: "matched-exit"}
	}
	program := domain.ServerProgram{
		Instance:          instance,
		Listener:          domain.ManagedEndpoint{ID: "geoip-route-entry", InstanceID: instance.ID, Name: "VLESS entry", Authentication: "principals", Connection: domain.Connection{Host: "127.0.0.1", Port: serverPort, Protocol: "vless"}},
		DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: allowCIDRs},
		Connectors:        connectors,
		DefaultAction:     domain.ActionRef{Kind: "reject"},
		Rules:             []domain.PolicyRule{rule},
		Principals:        []domain.ServerPrincipal{{SubjectID: "fixture-user", AccountID: "fixture-account", RouteID: "fixture-route", CredentialVersion: "fixture-v1", PolicyRevision: "policy-1", CycleID: "cycle-1", Credential: domain.PrincipalCredential{UUID: fixtureUUID}, Action: domain.ActionRef{Kind: "direct"}}},
	}
	artifacts, err := renderNativeServer(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "geoip-route-native", TopologyRevision: "1", Programs: []domain.ServerProgram{program}})
	if err != nil {
		t.Fatal(err)
	}
	for i := range artifacts {
		artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, instance.ID+"/")
	}
	apply, _ := openOwnedFixtureCoreEnv(t, instance.ID, instance.AdapterID, instance.Version, binary, "XRAY_LOCATION_ASSET="+assets)
	state, err := apply(1, artifacts)
	requireOwnedActivation(t, instance.ID, state, err)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	root := t.TempDir()

	socksPort := freeTCPPort(t)
	clientConfig := map[string]any{
		"log":      map[string]any{"loglevel": "warning"},
		"inbounds": []any{map[string]any{"tag": "local-socks", "listen": "127.0.0.1", "port": socksPort, "protocol": "socks", "settings": map[string]any{"auth": "noauth"}}},
		"outbounds": []any{
			map[string]any{"tag": "entry", "protocol": "vless", "settings": map[string]any{"vnext": []any{map[string]any{"address": "127.0.0.1", "port": serverPort, "users": []any{map[string]any{"id": fixtureUUID, "encryption": "none"}}}}}, "streamSettings": map[string]any{"network": "tcp", "security": "none"}},
			map[string]any{"tag": "direct", "protocol": "freedom"},
		},
		"routing": map[string]any{"rules": []any{map[string]any{"type": "field", "inboundTag": []string{"local-socks"}, "outboundTag": "entry"}}},
	}
	clientBytes, err := json.Marshal(clientConfig)
	if err != nil {
		t.Fatal(err)
	}
	clientPath := filepath.Join(root, "client.json")
	if err := os.WriteFile(clientPath, clientBytes, 0600); err != nil {
		t.Fatal(err)
	}
	client := exec.CommandContext(ctx, clientBinary, "run", "-config", clientPath)
	var clientLogs strings.Builder
	client.Stdout, client.Stderr = &clientLogs, &clientLogs
	if err := client.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		_ = client.Wait()
		if t.Failed() {
			t.Logf("Xray client logs:\n%s", clientLogs.String())
		}
	}()
	waitTCPListener(t, ctx, "127.0.0.1", socksPort, &clientLogs)

	dialer, err := proxy.SOCKS5("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprint(socksPort)), nil, &net.Dialer{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := dialer.Dial("tcp", net.JoinHostPort(requestedTarget, "80"))
	if requestedTarget == target.Addr().String() {
		connection, err = dialer.Dial("tcp", requestedTarget)
	}
	if err != nil {
		t.Fatalf("%s rule did not route to direct action: %v\nclient=%s", match.Op, err, clientLogs.String())
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(connection, "ping\n"); err != nil {
		t.Fatal(err)
	}
	response, err := bufio.NewReader(connection).ReadString('\n')
	if err != nil || response != "server route matched: ping\n" || targetRequests.Load() != 1 {
		t.Fatalf("%s route result mismatch: response=%q requests=%d err=%v", match.Op, response, targetRequests.Load(), err)
	}
}

func startGeoLoopbackRelay(t *testing.T, targetAddr string) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(3 * time.Second))
				var methods [2]byte
				if _, err := io.ReadFull(c, methods[:]); err != nil {
					return
				}
				if _, err := io.CopyN(io.Discard, c, int64(methods[1])); err != nil {
					return
				}
				if _, err := c.Write([]byte{5, 0}); err != nil {
					return
				}
				var req [4]byte
				if _, err := io.ReadFull(c, req[:]); err != nil {
					return
				}
				addrLen := 4
				switch req[3] {
				case 3:
					var b [1]byte
					if _, err := io.ReadFull(c, b[:]); err != nil {
						return
					}
					addrLen = int(b[0])
				case 4:
					addrLen = 16
				}
				if _, err := io.CopyN(io.Discard, c, int64(addrLen+2)); err != nil {
					return
				}
				upstream, err := net.DialTimeout("tcp", targetAddr, time.Second)
				if err != nil {
					_, _ = c.Write([]byte{5, 1, 0, 1, 0, 0, 0, 0, 0, 0})
					return
				}
				defer upstream.Close()
				if _, err := c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0}); err != nil {
					return
				}
				var buf [2]byte
				_ = buf
				_ = upstream.SetDeadline(time.Now().Add(3 * time.Second))
				done := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(upstream, c); done <- struct{}{} }()
				go func() { _, _ = io.Copy(c, upstream); done <- struct{}{} }()
				<-done
			}(conn)
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port
}
