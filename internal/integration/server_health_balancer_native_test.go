//go:build linux

package integration_test

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/proxy"
	"routeweaver/internal/agent"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestNativeSingBoxHealthBalancerSwitchesWhenProbeFails(t *testing.T) {
	requireHealthBalancerCore(t, "sing-box")
	testNativeHealthBalancerSwitchesWhenProbeFails(t, "sing-box", false)
}

func TestNativeXrayHealthBalancerSwitchesWhenProbeFails(t *testing.T) {
	requireHealthBalancerCore(t, "xray")
	testNativeHealthBalancerSwitchesWhenProbeFails(t, "xray", false)
}

func TestNativeXrayHealthBalancerFallsBackWhenAllProbesFail(t *testing.T) {
	requireHealthBalancerCore(t, "xray")
	testNativeHealthBalancerSwitchesWhenProbeFails(t, "xray", true)
}

func TestNativeXrayServerLeastLoadPrefersStableProbe(t *testing.T) {
	requireHealthBalancerCore(t, "xray")
	binary := os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN")
	caPEM, probeTLS := healthProbeCertificates(t)
	probe := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	probe.TLS = probeTLS.Clone()
	probe.StartTLS()
	t.Cleanup(probe.Close)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	t.Cleanup(target.Close)
	probePort := probe.Listener.Addr().(*net.TCPAddr).Port
	targetPort := target.Listener.Addr().(*net.TCPAddr).Port
	var stableProbes, jitterProbes, stableTargets, jitterTargets atomic.Int64
	stableProxy := startLeastLoadHTTPProxy(t, probePort, targetPort, false, &stableProbes, &stableTargets)
	jitterProxy := startLeastLoadHTTPProxy(t, probePort, targetPort, true, &jitterProbes, &jitterTargets)
	stablePort := stableProxy.Addr().(*net.TCPAddr).Port
	jitterPort := jitterProxy.Addr().(*net.TCPAddr).Port
	defer stableProxy.Close()
	defer jitterProxy.Close()
	trustPath := filepath.Join(t.TempDir(), "probe-ca.pem")
	if err := os.WriteFile(trustPath, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	dnsCloser, dnsPort, dnsErr := serveCacheFixtureDNS(t, "udp", nil)
	if dnsErr != nil {
		t.Fatal(dnsErr)
	}
	t.Cleanup(func() { _ = dnsCloser.Close() })
	entryPort := freeTCPPort(t)
	program := domain.ServerProgram{
		Instance:          domain.CoreInstance{ID: "least-load-core", HostID: "local-host", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion, DNSUpstream: domain.CoreDNSUpstream{Address: "127.0.0.1", Port: dnsPort, Transport: "udp", AddressFamily: "ipv4"}},
		DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32", "127.0.0.2/32"}},
		Listener:          domain.ManagedEndpoint{ID: "least-load-entry", InstanceID: "least-load-core", Name: "Least load entry", Authentication: "principals", Connection: domain.Connection{Host: "127.0.0.1", Port: entryPort, Protocol: "socks"}},
		Principals:        []domain.ServerPrincipal{{SubjectID: "fixture-user", AccountID: "fixture-account", RouteID: "fixture-route", CredentialVersion: "fixture-v1", PolicyRevision: "policy-1", CycleID: "cycle-1", Credential: domain.PrincipalCredential{Username: "fixture-user", Password: "fixture-password"}, Action: domain.ActionRef{Kind: "balancer", Ref: "automatic"}}},
		Connectors: []domain.ServerConnector{
			{ID: "stable", Connection: domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: stablePort}},
			{ID: "jitter", Connection: domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: jitterPort}},
		},
		Balancers:     []domain.ServerBalancer{{ID: "automatic", Name: "Automatic", Kind: "url-test", Strategy: "leastLoad", ConnectorIDs: []string{"stable", "jitter"}, ProbeURL: probe.URL + "/health", IntervalSeconds: 10, XrayLeastLoad: &domain.XrayLeastLoad{Expected: 1, MaxRTTMS: 2000, FailureTolerance: 0.02, Costs: []domain.XrayLeastLoadCost{{Match: "jitter", Value: 4}}}}},
		DefaultAction: domain.ActionRef{Kind: "balancer", Ref: "automatic"},
	}
	artifacts, err := renderNativeServer(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "least-load", TopologyRevision: "1", Programs: []domain.ServerProgram{program}})
	if err != nil {
		t.Fatal(err)
	}
	for i := range artifacts {
		artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, program.Instance.ID+"/")
	}
	artifacts = append(artifacts, domain.Artifact{Path: "cert.pem", Content: string(caPEM)})
	stop := runXrayHealthBalancerAgent(t, binary, trustPath, artifacts)
	defer stop()
	dial := func() net.Conn {
		t.Helper()
		conn, err := proxy.SOCKS5("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprint(entryPort)), &proxy.Auth{User: "fixture-user", Password: "fixture-password"}, &net.Dialer{Timeout: time.Second})
		if err != nil {
			t.Fatal(err)
		}
		stream, err := conn.Dial("tcp", fmt.Sprintf("target.invalid:%d", targetPort))
		if err != nil {
			t.Fatalf("connect through leastLoad server inbound: %v", err)
		}
		return stream
	}
	deadline := time.Now().Add(45 * time.Second)
	for stableProbes.Load() < 2 || jitterProbes.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("Xray server did not probe both balancer members: stable=%d jitter=%d", stableProbes.Load(), jitterProbes.Load())
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Burst Observatory samples on a randomized ten-second cycle. Wait for the
	// first complete sample cycle before measuring real inbound traffic.
	time.Sleep(12 * time.Second)
	for i := 0; i < 4; i++ {
		conn := dial()
		_, _ = io.WriteString(conn, "GET /route HTTP/1.1\r\nHost: target.invalid\r\nConnection: close\r\n\r\n")
		response, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodGet})
		if err != nil {
			_ = conn.Close()
			t.Fatalf("Xray server leastLoad request failed: %v", err)
		}
		body, readErr := io.ReadAll(response.Body)
		_ = response.Body.Close()
		_ = conn.Close()
		if readErr != nil || response.StatusCode != http.StatusOK || string(body) != "ok" {
			t.Fatalf("Xray server leastLoad request returned status=%d body=%q err=%v", response.StatusCode, body, readErr)
		}
	}
	if stableTargets.Load() != 4 || jitterTargets.Load() != 0 {
		t.Fatalf("server leastLoad did not prefer stable observed route: stable=%d jitter=%d probes=(%d,%d) config=%s", stableTargets.Load(), jitterTargets.Load(), stableProbes.Load(), jitterProbes.Load(), artifacts[0].Content)
	}
}

func TestNativeXrayServerRoutesByLocalInboundIP(t *testing.T) {
	requireHealthBalancerCore(t, "xray")
	binary := os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN")
	var targetRequests atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetRequests.Add(1)
		_, _ = io.WriteString(w, "reached")
	}))
	defer target.Close()
	port, portReservations := freeTCPPortOnAddresses(t, "127.0.0.1", "127.0.0.2")
	t.Cleanup(func() {
		for _, listener := range portReservations {
			_ = listener.Close()
		}
	})
	instance := domain.CoreInstance{ID: "local-ip-core", HostID: "local-host", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	program := func(id, bind string) domain.ServerProgram {
		return domain.ServerProgram{
			Instance:          instance,
			DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
			Listener:          domain.ManagedEndpoint{ID: id, InstanceID: instance.ID, Name: id, Connection: domain.Connection{Host: bind, Port: port, Protocol: "socks", Username: "fixture-" + id, Password: "fixture-password"}},
			DefaultAction:     domain.ActionRef{Kind: "direct"},
			Rules:             []domain.PolicyRule{{ID: "block-first-bind", Match: domain.MatchExpression{Op: "local-ip-cidr", Value: "127.0.0.1/32"}, Action: domain.ActionRef{Kind: "reject"}}},
		}
	}
	artifacts, err := renderNativeServer(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "local-ip-routing", TopologyRevision: "1", Programs: []domain.ServerProgram{program("entry-v4a", "127.0.0.1"), program("entry-v4b", "127.0.0.2")}})
	if err != nil {
		t.Fatal(err)
	}
	for i := range artifacts {
		artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, instance.ID+"/")
	}
	for _, listener := range portReservations {
		if err := listener.Close(); err != nil {
			t.Fatal(err)
		}
	}
	passwordTLSRunOwnedAdapter(t, instance.ID, instance.AdapterID, instance.Version, binary, artifacts)
	request := func(bind, username string) (int, string, error) {
		dialer, err := proxy.SOCKS5("tcp", net.JoinHostPort(bind, fmt.Sprint(port)), &proxy.Auth{User: username, Password: "fixture-password"}, &net.Dialer{Timeout: time.Second})
		if err != nil {
			return 0, "", err
		}
		conn, err := dialer.Dial("tcp", target.Listener.Addr().String())
		if err != nil {
			return 0, "", err
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: local.test\r\nConnection: close\r\n\r\n"); err != nil {
			return 0, "", err
		}
		response, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodGet})
		if err != nil {
			return 0, "", err
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		return response.StatusCode, string(body), err
	}
	if status, body, err := request("127.0.0.1", "fixture-entry-v4a"); err == nil || status != 0 {
		t.Fatalf("localIP-matched listener was not rejected: status=%d body=%q err=%v", status, body, err)
	}
	if status, body, err := request("127.0.0.2", "fixture-entry-v4b"); err != nil || status != http.StatusOK || body != "reached" {
		t.Fatalf("other listener did not retain its default route: status=%d body=%q err=%v", status, body, err)
	}
	if count := targetRequests.Load(); count != 1 {
		t.Fatalf("localIP-rejected request reached target; request count=%d", count)
	}
}

func TestNativeServerRoutesByAuthenticatedPrincipal(t *testing.T) {
	for _, core := range []string{"xray", "sing-box"} {
		t.Run(core, func(t *testing.T) {
			requireHealthBalancerCore(t, core)
			adapter, version, binary := render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion, os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN")
			if core == "xray" {
				adapter, version, binary = render.ServerAdapterManagedXray, render.ManagedXrayVersion, os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN")
			}
			newTarget := func(body string) *httptest.Server {
				target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					_, _ = io.WriteString(w, body)
				}))
				t.Cleanup(target.Close)
				return target
			}
			blockedTarget, allowedTarget := newTarget("blocked-port"), newTarget("allowed-port")
			portOf := func(target *httptest.Server) string {
				t.Helper()
				address, err := url.Parse(target.URL)
				if err != nil {
					t.Fatal(err)
				}
				return address.Port()
			}
			listenerPort := freeTCPPort(t)
			principals := []domain.ServerPrincipal{
				{SubjectID: "opaque-alice", AccountID: "alice", RouteID: "route", CredentialVersion: "v1", PolicyRevision: "policy-1", CycleID: "cycle-1", Credential: domain.PrincipalCredential{Username: "opaque-alice", Password: "alice-password"}, Action: domain.ActionRef{Kind: "direct"}},
				{SubjectID: "opaque-bob", AccountID: "bob", RouteID: "route", CredentialVersion: "v1", PolicyRevision: "policy-1", CycleID: "cycle-1", Credential: domain.PrincipalCredential{Username: "opaque-bob", Password: "bob-password"}, Action: domain.ActionRef{Kind: "direct"}},
			}
			program := domain.ServerProgram{
				Instance:          domain.CoreInstance{ID: "principal-policy-core", HostID: "local", AdapterID: adapter, Version: version},
				DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
				Listener:          domain.ManagedEndpoint{ID: "principal-policy-entry", InstanceID: "principal-policy-core", Name: "Principal policy", Authentication: "principals", Connection: domain.Connection{Host: "127.0.0.1", Port: listenerPort, Protocol: "socks"}},
				Principals:        principals, DefaultAction: domain.ActionRef{Kind: "direct"},
				Rules: []domain.PolicyRule{{ID: "alice-blocked-port", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
					{Op: "server-principal", Value: "opaque-alice"},
					{Op: "destination-port", Value: portOf(blockedTarget)},
				}}, Action: domain.ActionRef{Kind: "reject"}}},
			}
			artifacts, err := renderNativeServer(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "principal-policy", TopologyRevision: "1", Programs: []domain.ServerProgram{program}})
			if err != nil {
				t.Fatal(err)
			}
			for i := range artifacts {
				artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, program.Instance.ID+"/")
			}
			passwordTLSRunOwnedAdapter(t, program.Instance.ID, adapter, version, binary, artifacts)
			address := net.JoinHostPort("127.0.0.1", fmt.Sprint(listenerPort))
			request := func(username, password string, target *httptest.Server) (string, error) {
				dialer, err := proxy.SOCKS5("tcp", address, &proxy.Auth{User: username, Password: password}, &net.Dialer{Timeout: time.Second})
				if err != nil {
					return "", err
				}
				connection, err := dialer.Dial("tcp", target.Listener.Addr().String())
				if err != nil {
					return "", err
				}
				defer connection.Close()
				_ = connection.SetDeadline(time.Now().Add(2 * time.Second))
				_, err = io.WriteString(connection, "GET / HTTP/1.1\r\nHost: route.example\r\nConnection: close\r\n\r\n")
				if err != nil {
					return "", err
				}
				response, err := http.ReadResponse(bufio.NewReader(connection), &http.Request{Method: http.MethodGet})
				if err != nil {
					return "", err
				}
				defer response.Body.Close()
				body, err := io.ReadAll(response.Body)
				return string(body), err
			}
			if body, err := request("opaque-alice", "alice-password", blockedTarget); err == nil {
				t.Fatalf("alice reached the account-specific rejected target: %q", body)
			}
			if body, err := request("opaque-bob", "bob-password", blockedTarget); err != nil || body != "blocked-port" {
				t.Fatalf("bob should retain access to the target: body=%q err=%v", body, err)
			}
			if body, err := request("opaque-alice", "alice-password", allowedTarget); err != nil || body != "allowed-port" {
				t.Fatalf("alice should retain access outside the matching rule: body=%q err=%v", body, err)
			}
		})
	}
}

func requireHealthBalancerCore(t *testing.T, core string) {
	t.Helper()
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ","+core+",") {
		t.Skip("requires explicit local " + core + " process opt-in")
	}
	envVar := "ROUTEWEAVER_MANAGED_SINGBOX_BIN"
	if core == "xray" {
		envVar = "ROUTEWEAVER_MANAGED_XRAY_BIN"
	}
	if os.Getenv(envVar) == "" {
		t.Skip("requires " + envVar)
	}
}

func testNativeHealthBalancerSwitchesWhenProbeFails(t *testing.T, core string, allFailed bool) {
	t.Helper()
	adapter, version, binary := render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion, os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	if core == "xray" {
		adapter, version, binary = render.ServerAdapterManagedXray, render.ManagedXrayVersion, os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN")
	}
	var westHealthy, eastHealthy atomic.Bool
	var westProbes, eastProbes atomic.Int64
	var probeURL string
	westHealthy.Store(true)
	eastHealthy.Store(true)
	caPEM, serverTLS := healthProbeCertificates(t)
	newUpstream := func(label string, healthy *atomic.Bool, probes *atomic.Int64) *httptest.Server {
		t.Helper()
		plainOrigin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, label) }))
		t.Cleanup(plainOrigin.Close)
		origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			probes.Add(1)
			if r.URL.Path != "/health" {
				http.NotFound(w, r)
				return
			}
			if !healthy.Load() {
				connection, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					_ = connection.Close()
				}
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		origin.TLS = serverTLS.Clone()
		origin.Config.ErrorLog = log.New(io.Discard, "", 0)
		origin.StartTLS()
		if label == "west" {
			probeURL = "https://" + origin.Listener.Addr().String() + "/health"
		}
		t.Cleanup(origin.Close)
		proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodConnect {
				if r.URL.Hostname() == "target.invalid" || r.URL.Hostname() == "127.0.0.2" {
					_, _ = io.WriteString(w, label)
					return
				}
				http.Error(w, "unexpected proxy request", http.StatusNotFound)
				return
			}
			target := origin.Listener.Addr().String()
			if strings.HasPrefix(r.Host, "target.invalid:") || strings.HasPrefix(r.Host, "127.0.0.2:") {
				target = plainOrigin.Listener.Addr().String()
			}
			client, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer client.Close()
			backend, err := net.DialTimeout("tcp", target, time.Second)
			if err != nil {
				_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
				return
			}
			defer backend.Close()
			_, _ = io.WriteString(client, "HTTP/1.1 200 Connection established\r\n\r\n")
			go io.Copy(backend, client)
			_, _ = io.Copy(client, backend)
		}))
		proxyServer.Config.ErrorLog = log.New(io.Discard, "", 0)
		t.Cleanup(proxyServer.Close)
		return proxyServer
	}
	west := newUpstream("west", &westHealthy, &westProbes)
	east := newUpstream("east", &eastHealthy, &eastProbes)
	proxyConnector := func(id string, server *httptest.Server) domain.ServerConnector {
		t.Helper()
		address, err := url.Parse(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		return domain.ServerConnector{ID: id, Connection: domain.Connection{Protocol: "http", Host: address.Hostname(), Port: mustPort(t, address)}}
	}
	connectors := []domain.ServerConnector{
		proxyConnector("west", west),
		proxyConnector("east", east),
	}
	fallbackID := ""
	if allFailed {
		fallbackHealthy := &atomic.Bool{}
		fallbackHealthy.Store(true)
		fallback := newUpstream("fallback", fallbackHealthy, &atomic.Int64{})
		connectors = append(connectors, proxyConnector("fallback", fallback))
		fallbackID = "fallback"
		westHealthy.Store(false)
		eastHealthy.Store(false)
	}
	trustPath := filepath.Join(t.TempDir(), "probe-ca.pem")
	if err := os.WriteFile(trustPath, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	dnsCloser, dnsPort, dnsErr := serveCacheFixtureDNS(t, "udp", nil)
	if dnsErr != nil {
		t.Fatal(dnsErr)
	}
	t.Cleanup(func() { _ = dnsCloser.Close() })
	entryPort := freeTCPPort(t)
	program := domain.ServerProgram{
		Instance:          domain.CoreInstance{ID: "health-core", HostID: "local-host", AdapterID: adapter, Version: version, DNSUpstream: domain.CoreDNSUpstream{Address: "127.0.0.1", Port: dnsPort, Transport: "udp", AddressFamily: "ipv4"}},
		DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32", "127.0.0.2/32"}},
		Listener:          domain.ManagedEndpoint{ID: "health-entry", InstanceID: "health-core", Name: "Health entry", Authentication: "principals", Connection: domain.Connection{Host: "127.0.0.1", Port: entryPort, Protocol: "socks"}},
		Principals:        []domain.ServerPrincipal{{SubjectID: "fixture-user", AccountID: "fixture-account", RouteID: "fixture-route", CredentialVersion: "fixture-v1", PolicyRevision: "policy-1", CycleID: "cycle-1", Credential: domain.PrincipalCredential{Username: "fixture-user", Password: "fixture-password"}, Action: domain.ActionRef{Kind: "balancer", Ref: "auto"}}},
		Connectors:        connectors,
		Balancers:         []domain.ServerBalancer{{ID: "auto", Name: "Auto", Kind: "url-test", ConnectorIDs: []string{"west", "east"}, FallbackID: fallbackID, ProbeURL: probeURL, IntervalSeconds: 10}},
		DefaultAction:     domain.ActionRef{Kind: "balancer", Ref: "auto"},
	}
	artifacts, err := renderNativeServer(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "health-balance", TopologyRevision: "1", Programs: []domain.ServerProgram{program}})
	if err != nil {
		t.Fatal(err)
	}
	for i := range artifacts {
		artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, program.Instance.ID+"/")
	}
	var stop func()
	if adapter == render.ServerAdapterManagedXray {
		artifacts = append(artifacts, domain.Artifact{Path: "cert.pem", Content: string(caPEM)})
		stop = runXrayHealthBalancerAgent(t, binary, trustPath, artifacts)
	} else {
		stop = runHealthBalancerAgent(t, binary, trustPath, artifacts)
	}
	defer stop()
	readSelected := func() string {
		t.Helper()
		dialer, err := proxy.SOCKS5("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprint(entryPort)), &proxy.Auth{User: "fixture-user", Password: "fixture-password"}, &net.Dialer{Timeout: time.Second})
		if err != nil {
			t.Fatal(err)
		}
		conn, err := dialer.Dial("tcp", "target.invalid:80")
		if err != nil {
			t.Fatalf("connect through the health-selected connector: %v", err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := io.WriteString(conn, "GET /selected HTTP/1.1\r\nHost: target.invalid\r\nConnection: close\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		response, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodGet})
		if err != nil {
			t.Fatalf("read selected connector response: %v", err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	deadline := time.Now().Add(5 * time.Second)
	var selected string
	for time.Now().Before(deadline) {
		selected = readSelected()
		if selected == "west" || selected == "east" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if selected != "west" && selected != "east" {
		if !allFailed {
			t.Fatalf("initial health selection returned %q", selected)
		}
	}
	if allFailed {
		deadline = time.Now().Add(40 * time.Second)
		for time.Now().Before(deadline) {
			selected = readSelected()
			if westProbes.Load() > 0 && eastProbes.Load() > 0 && selected == "fallback" {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatalf("traffic did not use fallback after both health probes failed (selected=%q probes west=%d east=%d)", selected, westProbes.Load(), eastProbes.Load())
	}
	selectedProbeCount := westProbes.Load()
	if selected == "east" {
		selectedProbeCount = eastProbes.Load()
	}
	if selectedProbeCount == 0 {
		t.Fatalf("initial connector %s carried traffic without any recorded health probe", selected)
	}
	if selected == "west" {
		westHealthy.Store(false)
	} else {
		eastHealthy.Store(false)
	}
	want := "west"
	if selected == "west" {
		want = "east"
	}
	deadline = time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		if got := readSelected(); got == want {
			failedProbeCount := westProbes.Load()
			if selected == "east" {
				failedProbeCount = eastProbes.Load()
			}
			if failedProbeCount >= 2 {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("health selection did not move from failed %s probe to %s (probe requests west=%d east=%d)", selected, want, westProbes.Load(), eastProbes.Load())
}

func runXrayHealthBalancerAgent(t *testing.T, binary, trustPath string, artifacts []domain.Artifact) func() {
	t.Helper()
	base, err := agent.NewManagedXrayChecker(binary, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	checker := base.WithEnvironment("SSL_CERT_FILE=" + trustPath)
	supervisor, err := agent.NewProcessSupervisor(checker, agent.SupervisorOptions{AllowLocalProcess: true, StartupGrace: 150 * time.Millisecond, StopTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "private-agent")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	scope := agent.Scope{NodeID: "local-host", InstanceID: "health-core", EnrollmentEpoch: "fixture-epoch"}
	reconciler, err := agent.Open(root, scope, agent.NewRegistry(supervisor), agent.Options{MaxLease: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	broker, err := agent.StartAdmissionBroker(root, newDescriptorFixtureAdmission(artifacts))
	if err != nil {
		reconciler.Close()
		t.Fatal(err)
	}
	stop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := supervisor.Stop(ctx, root); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { stop(); _ = broker.Close(); reconciler.Close() })
	digest, err := agent.ArtifactDigest(artifacts)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	desired := agent.Desired{Scope: scope, AdapterID: render.ServerAdapterManagedXray, CoreVersion: render.ManagedXrayVersion, Generation: 1, RevisionID: "revision-1", OperationID: "apply-1", Digest: digest, EntryFile: "config.json", Artifacts: artifacts, Lease: agent.PolicyLease{Revision: "policy-one", IssuedAt: now.Add(-time.Second), ExpiresAt: now.Add(5 * time.Minute), AccessAllowed: true, QuotaCertain: true}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	state, err := reconciler.Submit(ctx, desired)
	cancel()
	requireOwnedActivation(t, scope.InstanceID, state, err)
	return stop
}

func runHealthBalancerAgent(t *testing.T, binary, trustPath string, artifacts []domain.Artifact) func() {
	t.Helper()
	base, err := agent.NewManagedSingBoxChecker(binary, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	checker := base.WithEnvironment("SSL_CERT_FILE=" + trustPath)
	supervisor, err := agent.NewProcessSupervisor(checker, agent.SupervisorOptions{AllowLocalProcess: true, StartupGrace: 150 * time.Millisecond, StopTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "private-agent")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	scope := agent.Scope{NodeID: "local-host", InstanceID: "health-balancer", EnrollmentEpoch: "fixture-epoch"}
	reconciler, err := agent.Open(root, scope, agent.NewRegistry(supervisor), agent.Options{MaxLease: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	broker, err := agent.StartAdmissionBroker(root, newDescriptorFixtureAdmission(artifacts))
	if err != nil {
		reconciler.Close()
		t.Fatal(err)
	}
	stop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := supervisor.Stop(ctx, root); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { stop(); _ = broker.Close(); reconciler.Close() })
	digest, err := agent.ArtifactDigest(artifacts)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	desired := agent.Desired{Scope: scope, AdapterID: render.ServerAdapterManagedSingBox, CoreVersion: render.ManagedSingBoxVersion, Generation: 1, RevisionID: "revision-1", OperationID: "apply-1", Digest: digest, EntryFile: "config.json", Artifacts: artifacts, Lease: agent.PolicyLease{Revision: "policy-one", IssuedAt: now.Add(-time.Second), ExpiresAt: now.Add(5 * time.Minute), AccessAllowed: true, QuotaCertain: true}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	state, err := reconciler.Submit(ctx, desired)
	cancel()
	requireOwnedActivation(t, scope.InstanceID, state, err)
	return stop
}

func healthProbeCertificates(t *testing.T) ([]byte, *tls.Config) {
	t.Helper()
	caKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	caTemplate := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "RouteWeaver test CA"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	serverKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	serverTemplate := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "127.0.0.1"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTemplate, ca, &serverKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	serverPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverDER})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(serverKey)})
	pair, err := tls.X509KeyPair(serverPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func freeTCPPortOnAddresses(t *testing.T, addresses ...string) (int, []net.Listener) {
	t.Helper()
	for range 100 {
		first, err := net.Listen("tcp4", net.JoinHostPort(addresses[0], "0"))
		if err != nil {
			t.Fatal(err)
		}
		port := first.Addr().(*net.TCPAddr).Port
		reservations := []net.Listener{first}
		for _, address := range addresses[1:] {
			listener, listenErr := net.Listen("tcp4", net.JoinHostPort(address, fmt.Sprint(port)))
			if listenErr != nil {
				for _, reservation := range reservations {
					_ = reservation.Close()
				}
				reservations = nil
				break
			}
			reservations = append(reservations, listener)
		}
		if reservations != nil {
			return port, reservations
		}
	}
	t.Fatal("reserve a TCP port on all requested loopback addresses")
	return 0, nil
}

func mustPort(t *testing.T, address *url.URL) int {
	t.Helper()
	var port int
	if _, err := fmt.Sscan(address.Port(), &port); err != nil {
		t.Fatal(err)
	}
	return port
}
