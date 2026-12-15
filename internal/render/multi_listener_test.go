package render_test

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/proxy"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestMultiListenerRejectsInconsistentCoreSettingsAndDuplicateListeners(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	first := ir.Programs[0]
	second := first
	second.Listener.ID = "second"
	second.Listener.Connection.Port++
	second.Instance.LogLevel = "none"
	ir.Programs = append(ir.Programs, second)
	registry := render.DefaultServers()

	artifacts, err := registry.Render(ir)
	if err == nil || !strings.Contains(err.Error(), `listener "second" has different settings`) || len(artifacts) != 0 {
		t.Fatalf("conflicting log settings produced %d artifacts with error %v", len(artifacts), err)
	}
	second.Instance = first.Instance
	second.Listener.ID = first.Listener.ID
	ir.Programs[1] = second
	artifacts, err = registry.Render(ir)
	if err == nil || !strings.Contains(err.Error(), "appears more than once") || len(artifacts) != 0 {
		t.Fatalf("duplicate listener produced %d artifacts with error %v", len(artifacts), err)
	}
}

func TestManagedSingBoxFallbackResolvesSiblingListenerByStableID(t *testing.T) {
	xrayIR := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	xrayIR.Programs[0].Listener.Connection = domain.Connection{Host: "127.0.0.1", Port: 18443, Protocol: "vless", UUID: "00000000-0000-4000-8000-000000000001", TLS: &domain.TLSOptions{Enabled: true, ALPN: []string{"http/1.1"}}}
	setTestListenerPrincipal(&xrayIR.Programs[0], domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"})
	xrayCert, xrayKey := serverCertificate(t, "localhost")
	xrayIR.Programs[0].TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: xrayCert, PrivateKeyPEM: xrayKey}
	xrayIR.Programs[0].Listener.FallbackListenerID = "child"
	xrayChild := xrayIR.Programs[0]
	xrayChild.Principals = nil
	xrayChild.Listener = domain.ManagedEndpoint{ID: "child", InstanceID: xrayIR.Programs[0].Instance.ID, Name: "Child", Authentication: "principals", Connection: domain.Connection{Host: "127.0.0.2", Port: 18081, Protocol: "vless"}}
	setTestListenerPrincipal(&xrayChild, domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000002"})
	xrayChild.TLS = nil
	xrayIR.Programs = append(xrayIR.Programs, xrayChild)
	if _, err := renderNativeServer(xrayIR); err == nil || !strings.Contains(err.Error(), "LISTENER_FALLBACK_UNSUPPORTED") {
		t.Fatalf("expected managed Xray fallback to fail with LISTENER_FALLBACK_UNSUPPORTED, got %v", err)
	}

	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	master := ir.Programs[0]
	master.Listener.Connection = domain.Connection{Host: "127.0.0.1", Port: 18443, Protocol: "trojan", Password: "fallback-master-password", TLS: &domain.TLSOptions{Enabled: true, ALPN: []string{"http/1.1"}}}
	setTestListenerPrincipal(&master, domain.PrincipalCredential{Password: "fallback-master-password"})
	certificate, privateKey := serverCertificate(t, "localhost")
	master.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: certificate, PrivateKeyPEM: privateKey}
	master.Listener.FallbackListenerID = "child"
	child := master
	child.Principals = nil
	child.Listener = domain.ManagedEndpoint{ID: "child", InstanceID: master.Instance.ID, Name: "Child", Authentication: "principals", Connection: domain.Connection{Host: "127.0.0.2", Port: 18081, Protocol: "vless"}}
	setTestListenerPrincipal(&child, domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000002"})
	child.TLS = nil
	ir.Programs = []domain.ServerProgram{master, child}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Inbounds []struct {
			Tag      string `json:"tag"`
			Fallback struct {
				Server     string `json:"server"`
				ServerPort int    `json:"server_port"`
			} `json:"fallback"`
		} `json:"inbounds"`
	}
	var configArtifact *domain.Artifact
	for i := range artifacts {
		if artifacts[i].Path == master.Instance.ID+"/config.json" {
			configArtifact = &artifacts[i]
			break
		}
	}
	if configArtifact == nil || json.Unmarshal([]byte(configArtifact.Content), &config) != nil {
		t.Fatalf("expected one rendered core configuration: %+v", artifacts)
	}
	for _, inbound := range config.Inbounds {
		if inbound.Tag == "entry" && (inbound.Fallback.Server != "127.0.0.2" || inbound.Fallback.ServerPort != 18081) {
			t.Fatalf("fallback did not follow the child listener identity: %+v", inbound.Fallback)
		}
	}
	if len(config.Inbounds) != 2 {
		t.Fatalf("expected both master and child listeners, got %d", len(config.Inbounds))
	}
	target := nativeManagedServerTargets()[1]
	target.checkArtifacts(t, artifacts)
}

func TestDeploymentRejectsListenerAssignedToDifferentCores(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	setTestListenerPrincipal(&ir.Programs[0], domain.PrincipalCredential{Username: "entry-fixture-user", Password: "synthetic-password"})
	second := ir.Programs[0]
	second.Principals = nil
	second.Instance.ID = "second-core"
	second.Listener.InstanceID = second.Instance.ID
	second.Listener.Connection.Port++
	setTestListenerPrincipal(&second, domain.PrincipalCredential{Username: "second-fixture-user", Password: "synthetic-password"})
	ir.Programs = append(ir.Programs, second)
	registry := render.DefaultServers()

	artifacts, err := registry.Render(ir)
	if err == nil || !strings.Contains(err.Error(), "assigned to both core") || len(artifacts) != 0 {
		t.Fatalf("conflicting listener identity produced %d artifacts with error %v", len(artifacts), err)
	}

	ir.Programs[1].Listener.ID = "second"
	artifacts, err = registry.Render(ir)
	if err != nil || len(artifacts) != 4 || artifacts[0].Path == artifacts[2].Path {
		t.Fatalf("distinct listeners on separate cores produced %d artifacts with error %v", len(artifacts), err)
	}
}

func TestManagedXrayMultipleListenersKeepIndependentRoutes(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	setTestListenerPrincipal(&ir.Programs[0], domain.PrincipalCredential{Username: "fixture-user", Password: "synthetic-password"})
	second := ir.Programs[0]
	second.Listener.ID = "second"
	second.Listener.Connection.Port++
	second.Principals = nil
	setTestListenerPrincipal(&second, domain.PrincipalCredential{Username: "fixture-subject-second", Password: "synthetic-password"})
	second.Principals[0].AccountID = "fixture-account-second"
	second.Principals[0].RouteID = "fixture-route-second"
	second.Principals[0].CredentialVersion = "fixture-v2"
	second.DefaultAction = domain.ActionRef{Kind: "reject"}
	second.Principals[0].Action = second.DefaultAction
	ir.Programs = append(ir.Programs, second)
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Inbounds  []json.RawMessage
		Outbounds []struct {
			Tag      string
			Protocol string
		}
		Routing struct {
			Rules []struct {
				InboundTag  []string
				OutboundTag string
			}
		}
	}
	if len(artifacts) != 2 || json.Unmarshal([]byte(artifacts[0].Content), &config) != nil || len(config.Inbounds) != 2 {
		t.Fatal("expected one config and policy containing two listeners")
	}
	protocols := map[string]string{}
	for _, outbound := range config.Outbounds {
		protocols[outbound.Tag] = outbound.Protocol
	}
	rules := config.Routing.Rules
	entryDirect, secondReject := false, false
	for _, rule := range rules {
		if len(rule.InboundTag) != 1 {
			continue
		}
		entryDirect = entryDirect || rule.InboundTag[0] == "entry" && strings.HasPrefix(rule.OutboundTag, "rw-1-") && protocols[rule.OutboundTag] == "freedom"
		secondReject = secondReject || rule.InboundTag[0] == "second" && strings.HasPrefix(rule.OutboundTag, "rw-2-") && protocols[rule.OutboundTag] == "blackhole"
	}
	if !entryDirect || !secondReject {
		t.Fatalf("listener default routes were not isolated: %+v", rules)
	}
	t.Run("pinned parser", func(t *testing.T) {
		nativeManagedServerTargets()[0].checkArtifacts(t, artifacts)
	})
	ir.Programs[1].Listener.Connection.Port--
	if _, err := renderNativeServer(ir); err == nil {
		t.Fatal("conflicting listen port was accepted")
	}
}

func TestManagedSingBoxMultipleListenersKeepIndependentRoutes(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	setTestListenerPrincipal(&ir.Programs[0], domain.PrincipalCredential{Username: "fixture-user", Password: "synthetic-password"})
	ir.Programs[0].DefaultAction = domain.ActionRef{Kind: "direct"}
	ir.Programs[0].Instance.NTP = domain.CoreNTPOptions{Server: "127.0.0.1", Port: 10123, IntervalSeconds: 60}
	ir.Programs[0].Instance.Cache = domain.CoreCacheOptions{Mode: "enabled", StoreDNS: true, ID: "office-dns"}
	second := ir.Programs[0]
	ir.Programs[0].Listener.Sniff = true
	ir.Programs[0].Rules = []domain.PolicyRule{{ID: "blocked-source", Match: domain.MatchExpression{Op: "source-ip-cidr", Value: "127.0.0.3/32"}, Action: domain.ActionRef{Kind: "reject"}}}
	ir.Programs[0].Rules = append(ir.Programs[0].Rules, domain.PolicyRule{ID: "recognized-quic", Match: domain.MatchExpression{
		Op: "application-protocol", Value: "quic",
	}, Action: domain.ActionRef{Kind: "reject"}})
	second.Rules = []domain.PolicyRule{{ID: "allow-port", Match: domain.MatchExpression{Op: "destination-port", Value: "443,8000-8080"}, Action: domain.ActionRef{Kind: "direct"}}}
	second.Rules = append(second.Rules, domain.PolicyRule{ID: "udp-source-port", Match: domain.MatchExpression{
		Op: "and", Children: []domain.MatchExpression{{Op: "network", Value: "udp"}, {Op: "source-port", Value: "4000-4010"}, {Op: "ip-version", Value: "6"}},
	}, Action: domain.ActionRef{Kind: "reject"}})
	second.Rules = append(second.Rules, domain.PolicyRule{ID: "private-source", Match: domain.MatchExpression{Op: "source-ip-private"}, Action: domain.ActionRef{Kind: "reject"}})
	second.Rules = append(second.Rules, domain.PolicyRule{ID: "private-destination", Match: domain.MatchExpression{Op: "destination-ip-private"}, Action: domain.ActionRef{Kind: "reject"}})
	second.Listener.ID = "second"
	second.Listener.Connection.Port++
	second.Principals = nil
	setTestListenerPrincipal(&second, domain.PrincipalCredential{Username: "fixture-subject-second", Password: "synthetic-password"})
	second.Principals[0].AccountID = "fixture-account-second"
	second.Principals[0].RouteID = "fixture-route-second"
	second.Principals[0].CredentialVersion = "fixture-v2"
	second.DefaultAction = domain.ActionRef{Kind: "reject"}
	second.Principals[0].Action = second.DefaultAction
	ir.Programs = append(ir.Programs, second)
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Inbounds     []json.RawMessage
		Experimental struct {
			Cache map[string]any `json:"cache_file"`
		}
		NTP struct {
			Enabled          bool
			Server, Interval string
			Port             int `json:"server_port"`
		}
		Route struct {
			Rules []struct {
				Inbound            []string
				SourceCIDR         []string `json:"source_ip_cidr"`
				SourcePrivate      bool     `json:"source_ip_is_private"`
				DestinationPrivate bool     `json:"ip_is_private"`
				Action             string
				Port               []int
				PortRange          []string `json:"port_range"`
				Outbound           string
			}
		}
	}
	if len(artifacts) != 2 || json.Unmarshal([]byte(artifacts[0].Content), &config) != nil || len(config.Inbounds) != 2 {
		t.Fatal("expected one config and policy containing two listeners")
	}
	if !config.NTP.Enabled || config.NTP.Server != "127.0.0.1" || config.NTP.Interval != "60s" || config.NTP.Port != 10123 {
		t.Fatalf("multi-listener config lost core NTP settings: %+v", config.NTP)
	}
	if config.Experimental.Cache["cache_id"] != "office-dns" {
		t.Fatal("shared configuration lost the cache identifier")
	}
	for _, key := range []string{"enabled", "store_dns"} {
		if config.Experimental.Cache[key] != true {
			t.Fatalf("multi-listener config lost cache setting %s", key)
		}
	}
	rules := config.Route.Rules
	entrySniff, entrySourceReject, entryDirect, secondPortRoute, terminalReject := false, false, false, false, false
	for _, rule := range rules {
		entrySniff = entrySniff || rule.Action == "sniff" && slices.Equal(rule.Inbound, []string{"entry"})
		entrySourceReject = entrySourceReject || rule.Action == "reject" && slices.Equal(rule.Inbound, []string{"entry"}) && slices.Equal(rule.SourceCIDR, []string{"127.0.0.3/32"})
		entryDirect = entryDirect || rule.Action == "route" && slices.Equal(rule.Inbound, []string{"entry"}) && rule.Outbound == "rw-1-rw-direct"
		secondPortRoute = secondPortRoute || rule.Action == "route" && slices.Equal(rule.Inbound, []string{"second"}) && rule.Outbound == "rw-2-rw-direct" && len(rule.Port) == 0 && slices.Equal(rule.PortRange, []string{"443:443", "8000:8080"})
		terminalReject = terminalReject || len(rule.Inbound) == 0 && rule.Action == "reject"
	}
	if !entrySniff || !entrySourceReject || !entryDirect || !secondPortRoute || !terminalReject {
		t.Fatalf("listener routing was not isolated: %+v", rules)
	}
	foundPrivateSource, foundPrivateDestination := false, false
	for _, rule := range rules {
		foundPrivateSource = foundPrivateSource || rule.SourcePrivate
		foundPrivateDestination = foundPrivateDestination || rule.DestinationPrivate
	}
	if !foundPrivateSource || !foundPrivateDestination {
		t.Fatalf("sing-box private IP predicates did not render: source=%t destination=%t", foundPrivateSource, foundPrivateDestination)
	}
	if !strings.Contains(artifacts[0].Content, `"ip_version": 6`) {
		t.Fatal("nested destination IP version did not survive multi-listener rendering")
	}

	t.Run("pinned parser", func(t *testing.T) {
		nativeManagedServerTargets()[1].checkArtifacts(t, artifacts)
	})
}

func TestNativeSingBoxSharedCoreNTPAndCache(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID != render.ServerAdapterManagedSingBox {
			continue
		}
		for _, cacheMode := range []string{"enabled", "disabled", "auto"} {
			t.Run(target.Version+"/"+cacheMode, func(t *testing.T) {
				testNativeSingBoxSharedCoreNTPAndCache(t, target, cacheMode)
			})
		}
	}
}

func testNativeSingBoxSharedCoreNTPAndCache(t *testing.T, target nativeTarget, cacheMode string) {
	t.Helper()
	executable := target.binary(t)
	clock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer clock.Close()
	ir := serverIR(target.AdapterID, target.Version)
	ir.Programs[0].Instance.NTP = domain.CoreNTPOptions{Server: "127.0.0.1", Port: clock.LocalAddr().(*net.UDPAddr).Port, IntervalSeconds: 1}
	ir.Programs[0].Instance.LogLevel = "debug"
	ir.Programs[0].Instance.LogTimestamp = true
	ir.Programs[0].Instance.Cache = domain.CoreCacheOptions{Mode: cacheMode, StoreDNS: cacheMode == "enabled"}
	ir.Programs[0].Egress = nil
	var reservations []net.Listener
	for _, id := range []string{"entry", "second"} {
		socket, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { socket.Close() })
		reservations = append(reservations, socket)
		program := ir.Programs[0]
		program.Listener.ID = id
		program.Listener.Connection.Port = socket.Addr().(*net.TCPAddr).Port
		ir.Programs = append(ir.Programs, program)
	}
	ir.Programs = ir.Programs[1:]
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	listenAddr := reservations[0].Addr().String()
	for _, socket := range reservations {
		if err := socket.Close(); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	_, log := startManagedServerWithCommand(t, executable, dir, artifacts, listenAddr, false)
	if err := clock.SetReadDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	const offsetFromHost = 3 * time.Hour
	var first, previous time.Time
	for i := 0; i < 3; i++ {
		var request [48]byte
		n, peer, err := clock.ReadFromUDP(request[:])
		if err != nil || n != len(request) || request[0]&7 != 3 {
			t.Fatalf("NTP request %d: bytes=%d error=%v", i+1, n, err)
		}
		now := time.Now()
		if !previous.IsZero() && now.Sub(previous) < 750*time.Millisecond {
			t.Fatalf("received another NTP request too soon: %v", now.Sub(previous))
		}
		if first.IsZero() {
			first = now
		}
		previous = now
		var reply [48]byte
		reply[0], reply[1] = request[0]&0x38|4, 2
		copy(reply[24:32], request[40:48])
		seconds := uint32(now.Add(offsetFromHost).Unix() + 2208988800)
		fraction := uint32((uint64(now.Nanosecond()) << 32) / uint64(time.Second))
		for _, offset := range []int{16, 32, 40} {
			binary.BigEndian.PutUint32(reply[offset:offset+4], seconds)
			binary.BigEndian.PutUint32(reply[offset+4:offset+8], fraction)
		}
		if _, err := clock.WriteToUDP(reply[:], peer); err != nil {
			t.Fatal(err)
		}
	}
	const update = "ntp: updated time: "
	deadline := time.Now().Add(2 * time.Second)
	var updates int
	for {
		updates = 0
		for line := range strings.SplitSeq(log.String(), "\n") {
			prefix, timestamp, found := strings.Cut(line, update)
			if !found {
				continue
			}
			if !strings.Contains(prefix, first.Format("2006-01-02")) && !strings.Contains(prefix, previous.Format("2006-01-02")) {
				t.Fatalf("core did not prefix the event with a calendar date: %q", prefix)
			}
			corrected, err := time.Parse("2006-01-02 15:04:05 -0700", timestamp)
			if err != nil {
				t.Fatal(err)
			}
			if corrected.Before(first.Add(offsetFromHost-2*time.Second)) || corrected.After(previous.Add(offsetFromHost+2*time.Second)) {
				t.Fatalf("core reported unexpected synchronized time %s", corrected)
			}
			updates++
		}
		if updates >= 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if updates < 2 {
		t.Fatalf("expected two accepted NTP updates, got %d\n%s", updates, log.String())
	}
	configDir := filepath.Join(dir, ir.Programs[0].Instance.ID)
	cache, err := os.Stat(filepath.Join(configDir, "cache.db"))
	if cacheMode != "enabled" {
		if !os.IsNotExist(err) {
			t.Fatalf("expected core to run without a cache file, stat error: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatalf("shared core did not create a cache file: %v", err)
	}
	if !cache.Mode().IsRegular() || cache.Size() == 0 {
		t.Fatal("shared core cache is not a populated database file")
	}
}

func TestManagedXrayMultipleListenersLoopbackTraffic(t *testing.T) {
	t.Run("distinct ports", func(t *testing.T) {
		testManagedMultipleListenersLoopbackTraffic(t, nativeManagedServerTargets()[0], false, false)
	})
	t.Run("same port on distinct addresses", func(t *testing.T) {
		testManagedMultipleListenersLoopbackTraffic(t, nativeManagedServerTargets()[0], true, false)
	})
	t.Run("listener-specific sniff protocols", func(t *testing.T) {
		testManagedMultipleListenersLoopbackTraffic(t, nativeManagedServerTargets()[0], false, true)
	})
}

func TestManagedSingBoxListenerSniffProtocolSelection(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID == render.ServerAdapterManagedSingBox {
			t.Run(target.Version, func(t *testing.T) {
				testManagedMultipleListenersLoopbackTraffic(t, target, false, true)
			})
		}
	}
}

func testManagedMultipleListenersLoopbackTraffic(t *testing.T, native nativeTarget, samePort, selectSniff bool) {
	binary := native.binary(t)
	ir := serverIR(native.AdapterID, native.Version)
	first := ir.Programs[0]
	first.Instance.LogLevel = "info"
	first.Instance.LogDNS = native.AdapterID == render.ServerAdapterManagedXray
	first.Egress = nil
	first.Listener.Sniff = true
	first.DefaultAction = domain.ActionRef{Kind: "direct"}
	first.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
	first.Rules = []domain.PolicyRule{{ID: "blocked-source", Match: domain.MatchExpression{Op: "source-ip-cidr", Value: "127.0.0.3/32"}, Action: domain.ActionRef{Kind: "reject"}}}
	first.Listener.Connection = domain.Connection{Protocol: "socks", Host: "127.0.0.1", Username: "fixture", Password: "test-only-password"}
	setTestListenerPrincipal(&first, domain.PrincipalCredential{Username: "fixture", Password: "test-only-password"})
	second := first
	second.Listener.ID = "reject"
	second.Listener.Sniff = true
	second.Rules = []domain.PolicyRule{{ID: "blocked-http", Match: domain.MatchExpression{Op: "application-protocol", Value: "http"}, Action: domain.ActionRef{Kind: "reject"}}}
	if selectSniff {
		first.Listener.SniffProtocols = []string{"http", "tls"}
		second.Listener.SniffProtocols = []string{"tls"}
		second.Rules = []domain.PolicyRule{{ID: "blocked-domain", Match: domain.MatchExpression{Op: "domain", Value: "blocked.example"}, Action: domain.ActionRef{Kind: "reject"}}}
	}
	var reservations []net.Listener
	if samePort {
		second.Listener.Connection.Host = "127.0.0.2"
	}
	for _, program := range []*domain.ServerProgram{&first, &second} {
		port := 0
		if samePort {
			port = first.Listener.Connection.Port
		}
		socket, err := net.Listen("tcp", net.JoinHostPort(program.Listener.Connection.Host, strconv.Itoa(port)))
		if err != nil {
			t.Fatal(err)
		}
		defer socket.Close()
		program.Listener.Connection.Port = socket.Addr().(*net.TCPAddr).Port
		reservations = append(reservations, socket)
	}
	blockedTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("blocked destination"))
	}))
	defer blockedTarget.Close()
	port := blockedTarget.Listener.Addr().(*net.TCPAddr).Port
	first.Rules = append(first.Rules, domain.PolicyRule{ID: "blocked-port", Match: domain.MatchExpression{
		Op: "destination-port", Value: fmt.Sprintf("%d-%d", port, port),
	}, Action: domain.ActionRef{Kind: "reject"}})
	sourceSocket, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer sourceSocket.Close()
	rangeSocket, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer rangeSocket.Close()
	sourcePort := sourceSocket.Addr().(*net.TCPAddr).Port
	rangePort := rangeSocket.Addr().(*net.TCPAddr).Port
	first.Rules = append(first.Rules, domain.PolicyRule{ID: "blocked-source-port", Match: domain.MatchExpression{
		Op: "source-port", Value: fmt.Sprintf("%d,%d-%d", sourcePort, rangePort, rangePort),
	}, Action: domain.ActionRef{Kind: "reject"}})
	first.Rules = append(first.Rules, domain.PolicyRule{ID: "sniffed-domain", Match: domain.MatchExpression{
		Op: "domain", Value: "blocked.example",
	}, Action: domain.ActionRef{Kind: "reject"}})
	ir.Programs = []domain.ServerProgram{first, second}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("listener-direct"))
	}))
	defer target.Close()
	certificatePEM, privateKeyPEM := serverCertificate(t, "allowed.example", "blocked.example")
	certificate, err := tls.X509KeyPair([]byte(certificatePEM), []byte(privateKeyPEM))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(certificatePEM)) {
		t.Fatal("could not trust loopback certificate")
	}
	tlsTarget := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("listener-tls"))
	}))
	tlsTarget.TLS = &tls.Config{Certificates: []tls.Certificate{certificate}}
	tlsTarget.StartTLS()
	defer tlsTarget.Close()
	for _, socket := range reservations {
		socket.Close()
	}
	startManagedServerProcess(t, binary, artifacts, net.JoinHostPort(first.Listener.Connection.Host, strconv.Itoa(first.Listener.Connection.Port)))
	request := func(connection domain.Connection, source, destination string, sourcePort int, host string) (string, error) {
		dialer, err := proxy.SOCKS5("tcp", net.JoinHostPort(connection.Host, strconv.Itoa(connection.Port)), &proxy.Auth{User: connection.Username, Password: connection.Password}, &net.Dialer{Timeout: time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP(source), Port: sourcePort}})
		if err != nil {
			return "", err
		}
		transport := &http.Transport{DialContext: dialer.(proxy.ContextDialer).DialContext, DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: host}}
		defer transport.CloseIdleConnections()
		req, err := http.NewRequest(http.MethodGet, destination, nil)
		if err != nil {
			return "", err
		}
		if host != "" {
			req.Host = host
		}
		response, err := (&http.Client{Transport: transport, Timeout: time.Second}).Do(req)
		if err != nil {
			return "", err
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		return string(body), err
	}
	if got, err := request(first.Listener.Connection, "127.0.0.1", target.URL, 0, ""); err != nil || got != "listener-direct" {
		t.Fatalf("direct listener: %q, %v", got, err)
	}
	if _, err := request(first.Listener.Connection, "127.0.0.3", target.URL, 0, ""); err == nil {
		t.Fatal("blocked source unexpectedly used direct route")
	}
	if _, err := request(first.Listener.Connection, "127.0.0.1", blockedTarget.URL, 0, ""); err == nil {
		t.Fatal("blocked destination port used the direct route")
	}
	sourceSocket.Close()
	rangeSocket.Close()
	for _, port := range []int{sourcePort, rangePort} {
		if _, err := request(first.Listener.Connection, "127.0.0.1", target.URL, port, ""); err == nil ||
			errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, syscall.EADDRNOTAVAIL) {
			t.Fatalf("source port %d did not exercise the rejection rule: %v", port, err)
		}
	}
	if _, err := request(first.Listener.Connection, "127.0.0.1", target.URL, 0, "blocked.example"); err == nil {
		t.Fatal("HTTP sniffed domain did not match the routing rule")
	}
	if got, err := request(first.Listener.Connection, "127.0.0.1", target.URL, 0, "allowed.example"); err != nil || got != "listener-direct" {
		t.Fatalf("sniffing changed the original destination: %q %v", got, err)
	}
	if _, err := request(first.Listener.Connection, "127.0.0.1", tlsTarget.URL, 0, "blocked.example"); err == nil {
		t.Fatal("TLS SNI did not match the routing rule")
	}
	if got, err := request(first.Listener.Connection, "127.0.0.1", tlsTarget.URL, 0, "allowed.example"); err != nil || got != "listener-tls" {
		t.Fatalf("TLS SNI changed the original destination: %q %v", got, err)
	}
	if got, err := request(second.Listener.Connection, "127.0.0.1", tlsTarget.URL, 0, "allowed.example"); err != nil || got != "listener-tls" {
		t.Fatalf("HTTP protocol rejection blocked TLS traffic: %q %v", got, err)
	}
	if selectSniff {
		if got, err := request(second.Listener.Connection, "127.0.0.1", target.URL, 0, "blocked.example"); err != nil || got != "listener-direct" {
			t.Fatalf("TLS-only listener matched an HTTP host: %q %v", got, err)
		}
		if _, err := request(second.Listener.Connection, "127.0.0.1", tlsTarget.URL, 0, "blocked.example"); err == nil {
			t.Fatal("TLS-only listener did not match the TLS SNI")
		}
		return
	}
	if _, err := request(second.Listener.Connection, "127.0.0.1", target.URL, 0, ""); err == nil {
		t.Fatal("rejecting listener reached the direct listener's destination")
	}
}

func TestManagedMultipleListenersKeepDestinationPoliciesAndUniqueSubjects(t *testing.T) {
	first := principalProgram(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	first.Instance.LogLevel = "info"
	first.Instance.LogDNS = true
	first.Instance.DNSUpstream = domain.CoreDNSUpstream{Address: "127.0.0.1", Port: 5353, Transport: "tcp", AddressFamily: "ipv4"}
	second := first
	second.Listener.ID = "second"
	second.Listener.Connection.Port++
	first.Principals, second.Principals = first.Principals[:1], second.Principals[1:]
	ir := domain.ServerDeploymentIR{ID: "managed-listeners", SchemaVersion: "1.0", TopologyRevision: "r1", Programs: []domain.ServerProgram{first, second}}
	if artifacts, err := render.DefaultServers().Render(ir); err != nil || len(artifacts) != 2 {
		t.Fatalf("expected one managed config and one combined policy, got %d: %v", len(artifacts), err)
	}
	ir.Programs[1].DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
	artifacts, err := render.DefaultServers().Render(ir)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Log struct {
			LogLevel string
			DNSLog   bool
		}
	}
	if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil || config.Log.LogLevel != "info" || !config.Log.DNSLog {
		t.Fatalf("managed multi-listener config lost its log level: %v", err)
	}
	var policy struct {
		DestinationDNS struct {
			Address, Transport, AddressFamily string
			Port                              int
		}
		EntryDestinationPolicies map[string]struct{ AllowCIDRs []string }
	}
	if err := json.Unmarshal([]byte(artifacts[1].Content), &policy); err != nil || len(policy.EntryDestinationPolicies) != 2 ||
		len(policy.EntryDestinationPolicies["entry"].AllowCIDRs) != 0 || len(policy.EntryDestinationPolicies["second"].AllowCIDRs) != 1 {
		t.Fatal("per-entry destination policy was not preserved")
	}
	if dns := policy.DestinationDNS; dns.Address != "127.0.0.1" || dns.Port != 5353 || dns.Transport != "tcp" || dns.AddressFamily != "ipv4" {
		t.Fatalf("managed multi-listener configuration lost shared DNS settings: %+v", dns)
	}
	ir.Programs[1].DestinationPolicy = nil
	ir.Programs[1].Principals = first.Principals
	if _, err := render.DefaultServers().Render(ir); err == nil {
		t.Fatal("duplicate subject would make revocation ambiguous")
	}
}

func TestManagedMultipleListenersOmitUnprovisionedInbound(t *testing.T) {
	active := principalProgram(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	inactive := active
	inactive.Listener.ID = "pending"
	inactive.Listener.Connection.Port++
	inactive.Listener.Authentication = "principals"
	inactive.Principals = nil
	ir := domain.ServerDeploymentIR{ID: "managed-listeners", SchemaVersion: "1.0", TopologyRevision: "r1", Programs: []domain.ServerProgram{inactive, active}}
	artifacts, err := render.DefaultServers().Render(ir)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Inbounds []struct{ Tag string }
	}
	if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil || len(config.Inbounds) != 1 || config.Inbounds[0].Tag != active.Listener.ID {
		t.Fatal("unprovisioned listener was not kept closed")
	}
}

func TestManagedXrayMultipleListenersReusePortAcrossNetworks(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	setTestListenerPrincipal(&ir.Programs[0], domain.PrincipalCredential{Username: "fixture-user", Password: "synthetic-password"})
	first := ir.Programs[0]
	second := first
	second.Listener.ID = "datagram"
	second.Listener.Connection = domain.Connection{
		Protocol: "vless", Host: first.Listener.Connection.Host, Port: first.Listener.Connection.Port,
		UUID:      "00000000-0000-4000-8000-000000000001",
		Transport: &domain.TransportOptions{Type: "mkcp"},
	}
	setTestListenerPrincipal(&second, domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"})
	second.Principals[0].SubjectID = "fixture-subject-datagram"
	second.Principals[0].AccountID = "fixture-account-datagram"
	second.Principals[0].RouteID = "fixture-route-datagram"
	second.Principals[0].CredentialVersion = "fixture-v2"
	ir.Programs = append(ir.Programs, second)
	if _, err := renderNativeServer(ir); err != nil {
		t.Fatalf("distinct TCP and UDP bindings rejected: %v", err)
	}
	for _, wildcard := range []string{"0.0.0.0", "::"} {
		ir.Programs[1].Listener.Connection = first.Listener.Connection
		ir.Programs[1].Listener.Connection.Host = wildcard
		setTestListenerPrincipal(&ir.Programs[1], domain.PrincipalCredential{Username: "fixture-user", Password: "synthetic-password"})
		if _, err := renderNativeServer(ir); err == nil {
			t.Fatalf("wildcard %s accepted an overlapping TCP binding", wildcard)
		}
	}
}

func TestNativeDestinationIPVersionIsolation(t *testing.T) {
	testNativeDestinationIPVersionIsolation(t, false)
}

func TestNativeSingBoxDisabledLogsPreserveListenerRouting(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	testNativeDestinationIPVersionIsolation(t, true)
}

func testNativeDestinationIPVersionIsolation(t *testing.T, disableLogs bool) {
	t.Helper()
	ipv4 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "ipv4-origin")
	}))
	defer ipv4.Close()
	ipv6Socket, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	ipv6 := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "ipv6-origin")
	}))
	ipv6.Listener.Close()
	ipv6.Listener = ipv6Socket
	ipv6.Start()
	defer ipv6.Close()

	for _, target := range nativeManagedServerTargets() {
		if disableLogs && target.AdapterID != render.ServerAdapterManagedSingBox {
			continue
		}
		t.Run(target.AdapterID+"/"+target.Version, func(t *testing.T) {
			executable := target.binary(t)
			ir := serverIR(target.AdapterID, target.Version)
			template := ir.Programs[0]
			if disableLogs {
				template.Instance.LogLevel = "none"
			}
			template.Egress = nil
			template.DefaultAction = domain.ActionRef{Kind: "direct"}
			template.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32", "::1/128"}}
			ir.Programs = nil
			var reservations []net.Listener
			for _, blocked := range []string{"4", "6"} {
				socket, err := net.Listen("tcp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer socket.Close()
				reservations = append(reservations, socket)
				program := template
				program.Listener.ID = "reject-ipv" + blocked
				program.Listener.Connection.Port = socket.Addr().(*net.TCPAddr).Port
				program.Rules = []domain.PolicyRule{{
					ID: "block-version", Match: domain.MatchExpression{Op: "ip-version", Value: blocked},
					Action: domain.ActionRef{Kind: "reject"},
				}}
				ir.Programs = append(ir.Programs, program)
			}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			firstAddr := reservations[0].Addr().String()
			for _, reservation := range reservations {
				reservation.Close()
			}
			_, output := startManagedServerWithCommand(t, executable, t.TempDir(), artifacts, firstAddr, false)

			for _, program := range ir.Programs {
				t.Run(program.Listener.ID, func(t *testing.T) {
					listener := program.Listener.Connection
					address := net.JoinHostPort(listener.Host, strconv.Itoa(listener.Port))
					dialer, err := proxy.SOCKS5("tcp4", address, &proxy.Auth{User: "test-user", Password: "synthetic-only"},
						&net.Dialer{Timeout: time.Second})
					if err != nil {
						t.Fatal(err)
					}
					transport := &http.Transport{DialContext: dialer.(proxy.ContextDialer).DialContext, DisableKeepAlives: true}
					defer transport.CloseIdleConnections()
					client := &http.Client{Transport: transport, Timeout: time.Second}
					for _, origin := range []struct {
						version, url, body string
					}{{"4", ipv4.URL, "ipv4-origin"}, {"6", ipv6.URL, "ipv6-origin"}} {
						response, err := client.Get(origin.url)
						if origin.version == program.Rules[0].Match.Value {
							if err == nil {
								response.Body.Close()
								t.Fatalf("blocked destination IP family reached HTTP origin: %s", origin.url)
							}
							continue
						}
						if err != nil {
							t.Fatal(err)
						}
						body, err := io.ReadAll(response.Body)
						response.Body.Close()
						if err != nil || response.StatusCode != http.StatusOK || string(body) != origin.body {
							t.Fatalf("allowed destination returned %q, status %d: %v", body, response.StatusCode, err)
						}
					}
				})
			}
			if disableLogs && output.String() != "" {
				t.Fatalf("disabled logging emitted output: %s", output.String())
			}
		})
	}
}

func TestSingBoxCacheModeWithRemoteRules(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		enabled bool
	}{
		{"auto", true},
		{"disabled", false},
		{"enabled", true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
			first := &ir.Programs[0]
			first.Instance.Cache.Mode = tc.mode
			second := *first
			second.Listener.ID = "remote-rules"
			second.Listener.Connection.Port++
			second.Resources = []domain.RuleResource{{ID: "remote",
				UpdatePolicy: "follow", IntervalSeconds: 3600, Formats: []domain.RuleResourceFormat{{Location: "remote", Format: "sing-box-source",
					Revision: "r1", Digest: "sha256:" + strings.Repeat("a", 64), FormatVersion: 3, URL: "https://rules.example.invalid/rules.json"}}}}
			ir.Programs = append(ir.Programs, second)
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			var config struct {
				Experimental struct {
					Cache struct{ Enabled bool } `json:"cache_file"`
				}
				Route struct {
					RuleSets []json.RawMessage `json:"rule_set"`
				}
			}
			if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			if config.Experimental.Cache.Enabled != tc.enabled || len(config.Route.RuleSets) != 1 {
				t.Fatalf("cache enabled: %t; rule resources: %d", config.Experimental.Cache.Enabled, len(config.Route.RuleSets))
			}
		})
	}
}

func TestNativeXrayDNSQueryLogging(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID == render.ServerAdapterManagedXray {
			for _, network := range []string{"udp", "tcp"} {
				for _, family := range []string{"ipv4", "ipv6"} {
					t.Run(target.Version+"/"+network+"/"+family, func(t *testing.T) { testNativeXrayDNSQueryLogging(t, target, network, family) })
				}
			}
		}
	}
}

func TestNativeXrayDoHUpstreamForwardsARecordTraffic(t *testing.T) {
	for _, target := range []nativeTarget{nativeManagedServerTargets()[0]} {
		t.Run(target.Version, func(t *testing.T) { testNativeXrayDoHUpstreamForwardsARecordTraffic(t, target) })
	}
}

func testNativeXrayDoHUpstreamForwardsARecordTraffic(t *testing.T, target nativeTarget) {
	t.Helper()
	executable := target.binary(t)
	const hostname = "doh-proof.example."
	var dnsQueries, originRequests atomic.Int32
	doh := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/custom-dns" {
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}
		wire, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read DNS query", http.StatusBadRequest)
			return
		}
		var query dnsmessage.Message
		if err = query.Unpack(wire); err != nil || len(query.Questions) != 1 || query.Questions[0].Name.String() != hostname {
			http.Error(w, "unexpected DNS query", http.StatusBadRequest)
			return
		}
		dnsQueries.Add(1)
		query.Response, query.RecursionAvailable = true, true
		question := query.Questions[0]
		if question.Type == dnsmessage.TypeA {
			query.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: question.Name, Class: dnsmessage.ClassINET, TTL: 60}, Body: &dnsmessage.AResource{A: [4]byte{127, 0, 0, 1}}}}
		}
		answer, err := query.Pack()
		if err != nil {
			http.Error(w, "pack DNS response", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(answer)
	}))
	doh.EnableHTTP2 = true
	doh.StartTLS()
	defer doh.Close()
	trustPath := filepath.Join(t.TempDir(), "doh-root.pem")
	if err := os.WriteFile(trustPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: doh.TLS.Certificates[0].Certificate[0]}), 0600); err != nil {
		t.Fatal(err)
	}

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		originRequests.Add(1)
		_, _ = io.WriteString(w, "doh-forwarded")
	}))
	defer origin.Close()
	originPort := origin.Listener.Addr().(*net.TCPAddr).Port
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listenerAddress := listener.Addr().String()
	listenerPort := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	ir := serverIR(target.AdapterID, target.Version)
	program := &ir.Programs[0]
	program.Listener.Connection.Port = listenerPort
	program.Egress = nil
	program.DefaultAction = domain.ActionRef{Kind: "direct"}
	program.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
	program.Instance.DNSUpstream = domain.CoreDNSUpstream{Address: "127.0.0.1", Port: doh.Listener.Addr().(*net.TCPAddr).Port, Transport: "https", Path: "/custom-dns"}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", trustPath)
	_, logs := startManagedServerWithCommand(t, executable, t.TempDir(), artifacts, listenerAddress, false)
	dialer, err := proxy.SOCKS5("tcp4", listenerAddress, &proxy.Auth{User: "test-user", Password: "synthetic-only"}, proxy.Direct)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{DialContext: dialer.(proxy.ContextDialer).DialContext, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 4 * time.Second}
	response, err := client.Get(fmt.Sprintf("http://%s:%d/", strings.TrimSuffix(hostname, "."), originPort))
	if err != nil {
		t.Fatalf("request through Xray DoH: %v\n%s", err, logs.String())
	}
	body, readErr := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if readErr != nil || response.StatusCode != http.StatusOK || string(body) != "doh-forwarded" || dnsQueries.Load() == 0 || originRequests.Load() != 1 {
		t.Fatalf("DoH path did not resolve and forward: status=%d body=%q dns=%d origin=%d read=%v\n%s", response.StatusCode, body, dnsQueries.Load(), originRequests.Load(), readErr, logs.String())
	}
}

type lockedLogBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedLogBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(data)
}

func (b *lockedLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func testNativeXrayDNSQueryLogging(t *testing.T, target nativeTarget, network, family string) {
	t.Helper()
	executable := target.binary(t)
	const name = "log-proof.example."
	const staleName = "stale-proof.example."
	const expiredName = "expired-proof.example."
	var staleQueries, expiredQueries atomic.Int32
	refreshStarted := make(chan struct{})
	releaseRefresh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseRefresh) }) }
	defer release()
	var upstreamQueries atomic.Int32
	unexpected := make(chan dnsmessage.Type, 1)
	expected := dnsmessage.TypeA
	subnet, expectedECS := "192.0.2.0/24", "00011800c00002"
	var answer dnsmessage.ResourceBody = &dnsmessage.AResource{A: [4]byte{127, 0, 0, 1}}
	if family == "ipv6" {
		expected = dnsmessage.TypeAAAA
		subnet, expectedECS = "2001:db8:abcd::/96", "0002600020010db8abcd000000000000"
		answer = &dnsmessage.AAAAResource{AAAA: [16]byte{15: 1}}
	}
	reply := func(wire []byte) []byte {
		var query dnsmessage.Message
		if query.Unpack(wire) != nil || len(query.Questions) != 1 {
			return nil
		}
		query.Response, query.RecursionAvailable = true, true
		question := query.Questions[0]
		hostname := question.Name.String()
		if hostname == staleName || hostname == expiredName {
			ttl := uint32(1)
			if hostname == staleName && staleQueries.Add(1) > 1 {
				if staleQueries.Load() == 2 {
					close(refreshStarted)
				}
				select {
				case <-releaseRefresh:
				case <-time.After(2 * time.Second):
					return nil
				}
				ttl = 60
			} else if hostname == expiredName && expiredQueries.Add(1) > 1 {
				query.RCode = dnsmessage.RCodeNameError
				wire, _ := query.Pack()
				return wire
			}
			query.Answers = []dnsmessage.Resource{{
				Header: dnsmessage.ResourceHeader{Name: question.Name, Class: dnsmessage.ClassINET, TTL: ttl},
				Body:   answer,
			}}
		}
		if hostname == name {
			if question.Type == expected {
				matched := false
				for _, resource := range query.Additionals {
					if options, ok := resource.Body.(*dnsmessage.OPTResource); ok {
						for _, option := range options.Options {
							if option.Code == 8 && fmt.Sprintf("%x", option.Data) == expectedECS {
								matched = true
							}
						}
					}
				}
				if !matched {
					return nil
				}
				upstreamQueries.Add(1)
				query.Answers = []dnsmessage.Resource{{
					Header: dnsmessage.ResourceHeader{Name: question.Name, Class: dnsmessage.ClassINET, TTL: 60},
					Body:   answer,
				}}
			} else {
				select {
				case unexpected <- question.Type:
				default:
				}
			}
		}
		answer, _ := query.Pack()
		return answer
	}
	port := serveXrayDNSFixture(t, network, reply)
	modes := []string{"access-off", "off", "unmasked", "half", "quarter", "full", "uncached"}
	if family == "ipv4" {
		modes = append(modes, "background")
	}
	for _, mode := range modes {
		enabled := mode != "off" && mode != "access-off"
		t.Run(mode, func(t *testing.T) {
			reservation, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer reservation.Close()
			address := reservation.Addr().String()
			ir := serverIR(target.AdapterID, target.Version)
			p := &ir.Programs[0]
			p.Instance.LogLevel, p.Instance.LogDNS = "warning", enabled
			p.Instance.DisableAccessLog = mode == "access-off"
			p.Instance.DNSCacheDisabled = mode == "uncached"
			if mode == "background" {
				p.Instance.DNSCacheRefresh = domain.CoreDNSCacheRefresh{Enabled: true, StaleSeconds: 2}
			}
			if enabled && mode != "unmasked" && mode != "uncached" && mode != "background" {
				p.Instance.LogAddressMask = mode
			}
			p.Instance.DNSClientSubnet = subnet
			p.Instance.DNSUpstream = domain.CoreDNSUpstream{Address: "127.0.0.1", Port: port, Transport: network, AddressFamily: family}
			p.Listener.Connection.Port = reservation.Addr().(*net.TCPAddr).Port
			p.Egress = nil
			p.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32", "::1/128"}}
			second, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer second.Close()
			sibling := *p
			sibling.Listener.ID = "second"
			sibling.Listener.Connection.Port = second.Addr().(*net.TCPAddr).Port
			ir.Programs = append(ir.Programs, sibling)
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			if err := reservation.Close(); err != nil {
				t.Fatal(err)
			}
			if err := second.Close(); err != nil {
				t.Fatal(err)
			}
			_, log := startManagedServerWithCommand(t, executable, t.TempDir(), artifacts, address, false)
			origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				io.WriteString(w, "resolved")
			}))
			if family == "ipv6" {
				origin.Listener.Close()
				origin.Listener, err = net.Listen("tcp6", "[::1]:0")
				if err != nil {
					t.Fatal(err)
				}
			}
			origin.Start()
			defer origin.Close()
			dialer, err := proxy.SOCKS5("tcp4", address, &proxy.Auth{User: "test-user", Password: "synthetic-only"}, proxy.Direct)
			if err != nil {
				t.Fatal(err)
			}
			transport := &http.Transport{DialContext: dialer.(proxy.ContextDialer).DialContext, DisableKeepAlives: true}
			defer transport.CloseIdleConnections()
			originPort := origin.Listener.Addr().(*net.TCPAddr).Port
			url := fmt.Sprintf("http://%s:%d/", name, originPort)
			client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
			if mode == "background" {
				defer release()
				get := func(name string) error {
					response, err := client.Get(fmt.Sprintf("http://%s:%d/", name, originPort))
					if err != nil {
						return err
					}
					defer response.Body.Close()
					body, err := io.ReadAll(response.Body)
					if err != nil || response.StatusCode != http.StatusOK || string(body) != "resolved" {
						return fmt.Errorf("unexpected HTTP result: %d %q %v", response.StatusCode, body, err)
					}
					return nil
				}
				for _, host := range []string{staleName, expiredName} {
					if err := get(host); err != nil {
						t.Fatalf("prime DNS record %s: %v", host, err)
					}
				}
				filled := time.Now()
				time.Sleep(1100 * time.Millisecond)
				if err := get(staleName); err != nil {
					t.Fatalf("stale DNS answer did not reach origin before refresh completed: %v", err)
				}
				select {
				case <-refreshStarted:
				case <-time.After(time.Second):
					t.Fatal("stale response did not trigger a background query")
				}
				release()
				time.Sleep(time.Until(filled.Add(3200 * time.Millisecond)))
				if err := get(staleName); err != nil || staleQueries.Load() != 2 {
					t.Fatalf("refreshed DNS answer was not cached: %v, %d queries", err, staleQueries.Load())
				}
				if err := get(expiredName); err == nil || expiredQueries.Load() < 2 {
					t.Fatalf("DNS record outside the stale window did not wait for upstream: %v, %d queries", err, expiredQueries.Load())
				}
				return
			}
			queriesBefore := upstreamQueries.Load()
			requests, wantQueries := 1, int32(1)
			if mode == "unmasked" || mode == "uncached" {
				requests = 2
			}
			if mode == "uncached" {
				wantQueries = 2
			}
			for range requests {
				response, err := client.Get(url)
				if err != nil {
					t.Fatalf("routed DNS request failed: %v\n%s", err, log.String())
				}
				body, err := io.ReadAll(response.Body)
				response.Body.Close()
				if err != nil || string(body) != "resolved" {
					t.Fatalf("unexpected upstream response: %q %v", body, err)
				}
			}
			if queries := upstreamQueries.Load() - queriesBefore; queries != wantQueries {
				t.Fatalf("%s logged %d upstream queries, want %d", mode, queries, wantQueries)
			}
			select {
			case unexpectedType := <-unexpected:
				t.Fatalf("%s configuration sent a %v query", family, unexpectedType)
			default:
			}
			if got := strings.Contains(log.String(), "got answer: "+name); got != enabled {
				t.Fatalf("DNS query log present=%t, want %t\n%s", got, enabled, log.String())
			}
			if logged := strings.Contains(log.String(), "accepted tcp:"+name); logged == p.Instance.DisableAccessLog {
				t.Fatalf("access log present=%t with access disabled=%t\n%s", logged, p.Instance.DisableAccessLog, log.String())
			}
			if !strings.Contains(log.String(), "[Warning] core: Xray ") {
				t.Fatalf("core warning output was lost\n%s", log.String())
			}
			wantIPv4 := map[string]string{"half": "127.0.*.*", "quarter": "127.*.*.*", "full": "[Masked IPv4]"}
			wantIPv6 := map[string]string{"half": "::/32", "quarter": "::/16", "full": "Masked IPv6"}
			if masked := wantIPv4[mode]; masked != "" {
				for _, line := range strings.Split(log.String(), "\n") {
					if !strings.Contains(line, "got answer: "+name) {
						continue
					}
					if !strings.Contains(line, masked) || strings.Contains(line, "127.0.0.1") {
						t.Fatalf("unexpected IPv4 address in masked DNS log: %s", line)
					}
					if family == "ipv6" && (!strings.Contains(line, wantIPv6[mode]) || strings.Contains(line, "::1")) {
						t.Fatalf("unexpected IPv6 address in masked DNS log: %s", line)
					}
				}
			}
		})
	}
}

func serveXrayDNSFixture(t *testing.T, network string, reply func([]byte) []byte) int {
	t.Helper()
	if network == "tcp" {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { listener.Close() })
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				go func() {
					defer conn.Close()
					_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
					for {
						var length [2]byte
						if _, err := io.ReadFull(conn, length[:]); err != nil {
							return
						}
						wire := make([]byte, binary.BigEndian.Uint16(length[:]))
						if _, err := io.ReadFull(conn, wire); err != nil {
							return
						}
						if answer := reply(wire); len(answer) != 0 {
							if _, err := conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(answer))), answer...)); err != nil {
								return
							}
						}
					}
				}()
			}
		}()
		return listener.Addr().(*net.TCPAddr).Port
	}
	socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { socket.Close() })
	go func() {
		for {
			var packet [512]byte
			n, peer, err := socket.ReadFromUDP(packet[:])
			if err != nil {
				return
			}
			if answer := reply(packet[:n]); len(answer) != 0 {
				_, _ = socket.WriteToUDP(answer, peer)
			}
		}
	}()
	return socket.LocalAddr().(*net.UDPAddr).Port
}

func TestNativeSingBoxUpstreamDNSAddressStrategy(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	origin4 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "ipv4")
	}))
	defer origin4.Close()
	originPort := origin4.Listener.Addr().(*net.TCPAddr).Port
	listenAddr := net.JoinHostPort("::1", strconv.Itoa(originPort))
	listener6, err := net.Listen("tcp6", listenAddr)
	if err != nil {
		t.Fatal(err)
	}
	origin6 := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "ipv6")
	}))
	origin6.Listener.Close()
	origin6.Listener = listener6
	origin6.Start()
	defer origin6.Close()

	queries := make(chan dnsmessage.Question, 32)
	dnsPort := serveXrayDNSFixture(t, "udp", func(wire []byte) []byte {
		var query dnsmessage.Message
		if query.Unpack(wire) != nil || len(query.Questions) != 1 {
			return nil
		}
		question := query.Questions[0]
		queries <- question
		var answer dnsmessage.ResourceBody
		// The second listener exercises fallback when the preferred family has no address.
		if strings.Contains(question.Name.String(), ".fallback4.") && question.Type == dnsmessage.TypeAAAA ||
			strings.Contains(question.Name.String(), ".fallback6.") && question.Type == dnsmessage.TypeA {
			query.Response, query.RecursionAvailable = true, true
			response, _ := query.Pack()
			return response
		}
		switch question.Type {
		case dnsmessage.TypeA:
			answer = &dnsmessage.AResource{A: [4]byte{127, 0, 0, 1}}
		case dnsmessage.TypeAAAA:
			answer = &dnsmessage.AAAAResource{AAAA: [16]byte{15: 1}}
		default:
			return nil
		}
		query.Response, query.RecursionAvailable = true, true
		query.Answers = []dnsmessage.Resource{{
			Header: dnsmessage.ResourceHeader{Name: question.Name, Class: question.Class, TTL: 60}, Body: answer,
		}}
		response, _ := query.Pack()
		return response
	})
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID != render.ServerAdapterManagedSingBox {
			continue
		}
		for _, strategy := range []string{"ipv4", "ipv6", "prefer-ipv4", "prefer-ipv6"} {
			t.Run(target.Version+"/"+strategy, func(t *testing.T) {
				testSingBoxDNSStrategyTraffic(t, target, strategy, dnsPort, originPort, queries)
			})
		}
	}
}

func testSingBoxDNSStrategyTraffic(t *testing.T, target nativeTarget, strategy string, dnsPort, originPort int, queries <-chan dnsmessage.Question) {
	t.Helper()
	executable := target.binary(t)
	ir := serverIR(target.AdapterID, target.Version)
	first := ir.Programs[0]
	first.Egress = nil
	first.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32", "::1/128"}}
	first.Instance.DNSUpstream = domain.CoreDNSUpstream{Address: "127.0.0.1", Port: dnsPort, AddressFamily: strategy}
	ir.Programs = nil
	var reservations []net.Listener
	for _, id := range []string{"first", "second"} {
		socket, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer socket.Close()
		reservations = append(reservations, socket)
		program := first
		program.Listener.ID = id
		program.Listener.Connection.Port = socket.Addr().(*net.TCPAddr).Port
		ir.Programs = append(ir.Programs, program)
	}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	firstAddr := net.JoinHostPort(ir.Programs[0].Listener.Connection.Host, strconv.Itoa(ir.Programs[0].Listener.Connection.Port))
	for _, socket := range reservations {
		socket.Close()
	}
	startManagedServerProcess(t, executable, artifacts, firstAddr)
	for _, program := range ir.Programs {
		listener := program.Listener.Connection
		address := net.JoinHostPort(listener.Host, strconv.Itoa(listener.Port))
		dialer, err := proxy.SOCKS5("tcp4", address, &proxy.Auth{User: "test-user", Password: "synthetic-only"}, &net.Dialer{Timeout: time.Second})
		if err != nil {
			t.Fatal(err)
		}
		transport := &http.Transport{DialContext: dialer.(proxy.ContextDialer).DialContext, DisableKeepAlives: true}
		client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
		name := program.Listener.ID + ".strategy.example"
		preference := strings.HasPrefix(strategy, "prefer-")
		want := strings.TrimPrefix(strategy, "prefer-")
		bothReachable := preference && program.Listener.ID == "first"
		if preference && !bothReachable {
			if want == "ipv6" {
				name, want = "second.fallback4.strategy.example", "ipv4"
			} else {
				name, want = "second.fallback6.strategy.example", "ipv6"
			}
		}
		response, err := client.Get("http://" + net.JoinHostPort(name, strconv.Itoa(originPort)))
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		matched := string(body) == want || bothReachable && (string(body) == "ipv4" || string(body) == "ipv6")
		if err != nil || response.StatusCode != http.StatusOK || !matched {
			t.Fatalf("listener %s got %q for %s: %v", program.Listener.ID, body, strategy, err)
		}
		requested := map[dnsmessage.Type]bool{}
	drain:
		for {
			select {
			case question := <-queries:
				if question.Name.String() == name+"." {
					requested[question.Type] = true
				}
			default:
				break drain
			}
		}
		if requested[dnsmessage.TypeA] != (strategy != "ipv6") || requested[dnsmessage.TypeAAAA] != (strategy != "ipv4") {
			t.Fatalf("listener %s queried unexpected address families for %s: %v", program.Listener.ID, strategy, requested)
		}
		if bothReachable {
			t.Logf("%s selected %s with both families reachable", strategy, body)
		}
	}
}

func TestDeploymentChecksSharedHostBindingsAcrossCores(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	first := &ir.Programs[0]
	first.Listener.Connection.Host = "0.0.0.0"
	setTestListenerPrincipal(first, domain.PrincipalCredential{Username: "entry-fixture-user", Password: "synthetic-password"})
	second := *first
	second.Principals = nil
	second.Instance.ID = "second-core"
	second.Listener.InstanceID = second.Instance.ID
	second.Listener.ID = "second-listener"
	second.Listener.Connection.Host = "127.0.0.1"
	setTestListenerPrincipal(&second, domain.PrincipalCredential{Username: "second-fixture-user", Password: "synthetic-password"})
	ir.Programs = append(ir.Programs, second)
	artifacts, err := render.DefaultServers().Render(ir)
	if len(artifacts) != 0 || err == nil || !strings.Contains(err.Error(), "overlapping bindings on host") {
		t.Fatalf("cross-core wildcard collision was not rejected: %v", err)
	}
	ir.Programs[1].Instance.HostID = "second-host"
	artifacts, err = render.DefaultServers().Render(ir)
	if err != nil || len(artifacts) != 4 {
		t.Fatalf("independent hosts cannot reuse the port: %v", err)
	}
	ir.Programs[0].Listener.Connection.Host = "::"
	ir.Programs[0].Listener.IPv6Only = true
	ir.Programs[1].Instance.HostID = ir.Programs[0].Instance.HostID
	artifacts, err = render.DefaultServers().Render(ir)
	if err != nil || len(artifacts) != 4 {
		t.Fatalf("IPv6-only and IPv4 listeners should coexist: %v", err)
	}
}

func TestMultiListenerXrayBalancersAndSingBoxOutboundsAndDefaultResolver(t *testing.T) {
	t.Run("xray-balancers-observatory-and-domain-strategy", func(t *testing.T) {
		p1 := managedXrayOverrideProgram("socks")
		p1.Instance.ID = "core-xray-bal"
		p1.Listener.ID = "entry-a"
		p1.Listener.InstanceID = p1.Instance.ID
		p1.Listener.Connection.Port = 19201
		p1.Connectors = []domain.ServerConnector{
			{ID: "c1", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.1", Port: 1080}},
			{ID: "c2", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.2", Port: 1080}},
			{ID: "c-fb", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.9", Port: 1080}},
		}
		p1.Balancers = []domain.ServerBalancer{{
			ID: "pool", Name: "Pool", Kind: "url-test", ConnectorIDs: []string{"c1", "c2"}, FallbackID: "c-fb",
			ProbeURL: "https://example.com/probe", IntervalSeconds: 30,
		}}
		p1.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "pool"}

		p2 := managedXrayOverrideProgram("socks")
		p2.Instance = p1.Instance
		p2.Listener.ID = "entry-b"
		p2.Listener.InstanceID = p1.Instance.ID
		p2.Listener.Connection.Port = 19202
		p2.Principals[0].SubjectID = "sub_carol_bal"
		p2.Principals[0].AccountID = "carol"
		p2.Principals[0].Credential = domain.PrincipalCredential{Username: "sub_carol_bal", Password: "pw-3"}
		p2.Principals[1].SubjectID = "sub_dave_bal"
		p2.Principals[1].AccountID = "dave"
		p2.Principals[1].Credential = domain.PrincipalCredential{Username: "sub_dave_bal", Password: "pw-4"}
		p2.Connectors = []domain.ServerConnector{
			{ID: "c3", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.3", Port: 1080}},
			{ID: "c4", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.4", Port: 1080}},
		}
		p2.Balancers = []domain.ServerBalancer{{
			ID: "pool", Name: "Pool", Kind: "url-test", Strategy: "leastLoad", ConnectorIDs: []string{"c3", "c4"},
			ProbeURL: "https://example.com/probe", IntervalSeconds: 30,
		}}
		p2.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "pool"}

		artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
			SchemaVersion:    "1.0",
			ID:               "xray-multi-bal",
			TopologyRevision: "r1",
			Programs:         []domain.ServerProgram{p1, p2},
		})
		if err != nil {
			t.Fatalf("render failed: %v", err)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(artifacts[0].Content), &doc); err != nil {
			t.Fatal(err)
		}
		routing := doc["routing"].(map[string]any)
		if routing["domainStrategy"] != "AsIs" {
			t.Fatalf("expected domainStrategy AsIs, got %#v", routing["domainStrategy"])
		}
		balancers, _ := routing["balancers"].([]any)
		if len(balancers) != 2 {
			t.Fatalf("expected 2 scoped balancers, got %#v", balancers)
		}
		b0 := balancers[0].(map[string]any)
		b1 := balancers[1].(map[string]any)
		if b0["tag"] == b1["tag"] || b0["fallbackTag"] == "c-fb" {
			t.Fatalf("expected scoped balancer tags and fallbackTag, got %#v and %#v", b0, b1)
		}
		if _, hasObs := doc["observatory"]; hasObs {
			t.Fatalf("expected observatory to be omitted when burstObservatory is active")
		}
		burst, ok := doc["burstObservatory"].(map[string]any)
		if !ok {
			t.Fatalf("expected burstObservatory in merged config")
		}
		if sel, _ := burst["subjectSelector"].([]any); len(sel) != 4 {
			t.Fatalf("expected 4 scoped subjectSelector entries, got %#v", sel)
		}
		rules := routing["rules"].([]any)
		foundBalancerRule := 0
		for _, raw := range rules {
			r := raw.(map[string]any)
			if bt, ok := r["balancerTag"].(string); ok && bt != "" {
				foundBalancerRule++
			}
		}
		if foundBalancerRule < 2 {
			t.Fatalf("expected scoped balancerTag rules, got %d in %#v", foundBalancerRule, rules)
		}
	})

	t.Run("singbox-balancer-outbounds-and-default-domain-resolver", func(t *testing.T) {
		acceptResolvers := true
		ovpnConn := domain.ServerConnector{
			ID:         "vpn",
			Connection: domain.Connection{Protocol: "openvpn", Host: "198.51.100.50", Port: 1194, Username: "u", Password: "p"},
			OpenVPN: &domain.OpenVPNClientOptions{
				Mode:    "tls",
				Network: "udp",
				Address: []string{"10.8.0.2/24"},
				TLS:     &domain.OpenVPNClientTLS{ServerName: "vpn.example", PeerFingerprint: []string{strings.Repeat("a", 64)}},
			},
			OpenVPNDNS: &domain.OpenVPNDNSOptions{
				Enabled:                true,
				UseAsDefault:           true,
				AcceptDefaultResolvers: &acceptResolvers,
			},
		}
		p1 := managedSingBoxProgram("socks")
		p1.Instance.ID = "core-sb-multi-bal"
		p1.Listener.ID = "entry-a"
		p1.Listener.InstanceID = p1.Instance.ID
		p1.Listener.Connection.Port = 19301
		p1.Connectors = []domain.ServerConnector{
			ovpnConn,
			{ID: "c1", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.1", Port: 1080}},
			{ID: "c2", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.2", Port: 1080}},
		}
		p1.Balancers = []domain.ServerBalancer{{
			ID: "pool", Name: "Pool", Kind: "url-test", ConnectorIDs: []string{"c1", "c2"},
			ProbeURL: "https://example.com/probe", IntervalSeconds: 30,
		}}
		p1.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "pool"}

		p2 := managedSingBoxProgram("socks")
		p2.Instance = p1.Instance
		p2.Listener.ID = "entry-b"
		p2.Listener.InstanceID = p1.Instance.ID
		p2.Listener.Connection.Port = 19302
		p2.Principals[0].SubjectID = "sub_carol_sb"
		p2.Principals[0].AccountID = "carol"
		p2.Principals[0].Credential = domain.PrincipalCredential{Username: "sub_carol_sb", Password: "pw-3"}
		p2.Principals[1].SubjectID = "sub_dave_sb"
		p2.Principals[1].AccountID = "dave"
		p2.Principals[1].Credential = domain.PrincipalCredential{Username: "sub_dave_sb", Password: "pw-4"}
		p2.Connectors = []domain.ServerConnector{ovpnConn}
		p2.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "vpn"}

		artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
			SchemaVersion:    "1.0",
			ID:               "sb-multi-bal",
			TopologyRevision: "r1",
			Programs:         []domain.ServerProgram{p1, p2},
		})
		if err != nil {
			t.Fatalf("render failed: %v", err)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(artifacts[0].Content), &doc); err != nil {
			t.Fatal(err)
		}
		route := doc["route"].(map[string]any)
		if route["default_domain_resolver"] != "rw-openvpn-dns-vpn" {
			t.Fatalf("expected default_domain_resolver from dns.final (rw-openvpn-dns-vpn), got %#v", route["default_domain_resolver"])
		}
		var foundScopedGroup bool
		for _, raw := range doc["outbounds"].([]any) {
			ob := raw.(map[string]any)
			if ob["type"] == "urltest" {
				foundScopedGroup = true
				members := ob["outbounds"].([]any)
				if len(members) != 2 || members[0] != "rw-1-c1" || members[1] != "rw-1-c2" {
					t.Fatalf("expected scoped urltest members, got %#v", members)
				}
			}
		}
		if !foundScopedGroup {
			t.Fatalf("expected urltest outbound in merged sing-box config")
		}
	})
}

type xrayDomainStrategyTestAdapter struct {
	render.ManagedXrayServer
	strategies map[string]string
}

func (a xrayDomainStrategyTestAdapter) RenderServer(p domain.ServerProgram) (any, error) {
	raw, err := a.ManagedXrayServer.RenderServer(p)
	if err != nil {
		return nil, err
	}
	if ds, ok := a.strategies[p.Listener.ID]; ok {
		doc := raw.(map[string]any)
		routing := doc["routing"].(map[string]any)
		routing["domainStrategy"] = ds
	}
	return raw, nil
}

func TestMultiListenerXrayRejectsConflictingDomainStrategyAndObservatory(t *testing.T) {
	makePair := func() (domain.ServerProgram, domain.ServerProgram) {
		p1 := managedXrayOverrideProgram("socks")
		p1.Instance.ID = "core-xray-conflict"
		p1.Listener.ID = "entry-a"
		p1.Listener.InstanceID = p1.Instance.ID
		p1.Listener.Connection.Port = 19501
		p1.Connectors = []domain.ServerConnector{
			{ID: "c1", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.1", Port: 1080}},
			{ID: "c2", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.2", Port: 1080}},
		}

		p2 := managedXrayOverrideProgram("socks")
		p2.Instance = p1.Instance
		p2.Listener.ID = "entry-b"
		p2.Listener.InstanceID = p1.Instance.ID
		p2.Listener.Connection.Port = 19502
		p2.Principals[0].SubjectID = "sub_carol_conflict"
		p2.Principals[0].AccountID = "carol"
		p2.Principals[0].Credential = domain.PrincipalCredential{Username: "sub_carol_conflict", Password: "pw-3"}
		p2.Principals[1].SubjectID = "sub_dave_conflict"
		p2.Principals[1].AccountID = "dave"
		p2.Principals[1].Credential = domain.PrincipalCredential{Username: "sub_dave_conflict", Password: "pw-4"}
		p2.Connectors = []domain.ServerConnector{
			{ID: "c3", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.3", Port: 1080}},
			{ID: "c4", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.4", Port: 1080}},
		}
		return p1, p2
	}

	t.Run("conflicting-observatory-probeUrl", func(t *testing.T) {
		p1, p2 := makePair()
		p1.Balancers = []domain.ServerBalancer{{
			ID: "pool", Name: "Pool", Kind: "url-test", ConnectorIDs: []string{"c1", "c2"},
			ProbeURL: "https://probe-a.example/health", IntervalSeconds: 30,
		}}
		p1.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "pool"}
		p2.Balancers = []domain.ServerBalancer{{
			ID: "pool", Name: "Pool", Kind: "url-test", ConnectorIDs: []string{"c3", "c4"},
			ProbeURL: "https://probe-b.example/health", IntervalSeconds: 30,
		}}
		p2.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "pool"}

		_, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
			SchemaVersion: "1.0", ID: "xray-obs-url-conflict", TopologyRevision: "r1",
			Programs: []domain.ServerProgram{p1, p2},
		})
		if err == nil || !strings.Contains(err.Error(), "conflicting Xray observatory probeUrl") {
			t.Fatalf("expected conflicting observatory probeUrl error, got %v", err)
		}
	})

	t.Run("conflicting-observatory-probeInterval", func(t *testing.T) {
		p1, p2 := makePair()
		p1.Balancers = []domain.ServerBalancer{{
			ID: "pool", Name: "Pool", Kind: "url-test", ConnectorIDs: []string{"c1", "c2"},
			ProbeURL: "https://probe.example/health", IntervalSeconds: 30,
		}}
		p1.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "pool"}
		p2.Balancers = []domain.ServerBalancer{{
			ID: "pool", Name: "Pool", Kind: "url-test", ConnectorIDs: []string{"c3", "c4"},
			ProbeURL: "https://probe.example/health", IntervalSeconds: 60,
		}}
		p2.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "pool"}

		_, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
			SchemaVersion: "1.0", ID: "xray-obs-interval-conflict", TopologyRevision: "r1",
			Programs: []domain.ServerProgram{p1, p2},
		})
		if err == nil || !strings.Contains(err.Error(), "conflicting Xray observatory probeInterval") {
			t.Fatalf("expected conflicting observatory probeInterval error, got %v", err)
		}
	})

	t.Run("conflicting-burstObservatory-pingConfig", func(t *testing.T) {
		p1, p2 := makePair()
		p1.Balancers = []domain.ServerBalancer{{
			ID: "pool", Name: "Pool", Kind: "url-test", Strategy: "leastLoad", ConnectorIDs: []string{"c1", "c2"},
			ProbeURL: "https://probe-a.example/health", IntervalSeconds: 30,
		}}
		p1.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "pool"}
		p2.Balancers = []domain.ServerBalancer{{
			ID: "pool", Name: "Pool", Kind: "url-test", Strategy: "leastLoad", ConnectorIDs: []string{"c3", "c4"},
			ProbeURL: "https://probe-b.example/health", IntervalSeconds: 30,
		}}
		p2.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "pool"}

		_, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
			SchemaVersion: "1.0", ID: "xray-burst-conflict", TopologyRevision: "r1",
			Programs: []domain.ServerProgram{p1, p2},
		})
		if err == nil || !strings.Contains(err.Error(), "conflicting Xray burstObservatory pingConfig") {
			t.Fatalf("expected conflicting burstObservatory pingConfig error, got %v", err)
		}
	})

	t.Run("conflicting-observatory-and-burstObservatory", func(t *testing.T) {
		p1, p2 := makePair()
		p1.Balancers = []domain.ServerBalancer{{
			ID: "pool", Name: "Pool", Kind: "url-test", ConnectorIDs: []string{"c1", "c2"},
			ProbeURL: "https://probe-a.example/health", IntervalSeconds: 30,
		}}
		p1.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "pool"}
		p2.Balancers = []domain.ServerBalancer{{
			ID: "pool", Name: "Pool", Kind: "url-test", Strategy: "leastLoad", ConnectorIDs: []string{"c3", "c4"},
			ProbeURL: "https://probe-b.example/health", IntervalSeconds: 30,
		}}
		p2.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "pool"}

		_, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
			SchemaVersion: "1.0", ID: "xray-obs-burst-conflict", TopologyRevision: "r1",
			Programs: []domain.ServerProgram{p1, p2},
		})
		if err == nil || !strings.Contains(err.Error(), "conflicting Xray observatory probeUrl and burstObservatory destination") {
			t.Fatalf("expected conflicting observatory vs burstObservatory error, got %v", err)
		}
	})

	t.Run("conflicting-non-AsIs-domainStrategy", func(t *testing.T) {
		p1, p2 := makePair()
		p1.Connectors, p2.Connectors = nil, nil
		reg := render.NewServers(xrayDomainStrategyTestAdapter{
			strategies: map[string]string{
				"entry-a": "IPIfNonMatch",
				"entry-b": "IPOnDemand",
			},
		})
		_, err := reg.Render(domain.ServerDeploymentIR{
			SchemaVersion: "1.0", ID: "xray-ds-conflict", TopologyRevision: "r1",
			Programs: []domain.ServerProgram{p1, p2},
		})
		if err == nil || !strings.Contains(err.Error(), "conflicting Xray routing domainStrategy") {
			t.Fatalf("expected conflicting domainStrategy error, got %v", err)
		}
	})

	t.Run("non-conflicting-AsIs-and-IPIfNonMatch-domainStrategy", func(t *testing.T) {
		p1, p2 := makePair()
		p1.Connectors, p2.Connectors = nil, nil
		reg := render.NewServers(xrayDomainStrategyTestAdapter{
			strategies: map[string]string{
				"entry-a": "AsIs",
				"entry-b": "IPIfNonMatch",
			},
		})
		artifacts, err := reg.Render(domain.ServerDeploymentIR{
			SchemaVersion: "1.0", ID: "xray-ds-ok", TopologyRevision: "r1",
			Programs: []domain.ServerProgram{p1, p2},
		})
		if err != nil {
			t.Fatalf("expected AsIs + IPIfNonMatch to merge cleanly, got %v", err)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(artifacts[0].Content), &doc); err != nil {
			t.Fatal(err)
		}
		if got := doc["routing"].(map[string]any)["domainStrategy"]; got != "IPIfNonMatch" {
			t.Fatalf("expected merged domainStrategy IPIfNonMatch, got %#v", got)
		}
	})
}

func TestManagedXrayMultiListenerPrefixFreeBalancerTagsAndLeastLoadCosts(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	first := ir.Programs[0]
	first.Egress = nil
	setTestListenerPrincipal(&first, domain.PrincipalCredential{Username: "u-first", Password: "pw1"})
	first.Connectors = []domain.ServerConnector{
		{ID: "hk", Name: "HK Primary", Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 21080}},
		{ID: "hk-backup", Name: "HK Backup", Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 21081}},
	}
	first.Balancers = []domain.ServerBalancer{{
		ID:           "bal-hk",
		Name:         "HK LeastLoad",
		Kind:         "url-test",
		Strategy:     "leastLoad",
		ConnectorIDs: []string{"hk", "hk-backup"},
		ProbeURL:     "https://cp.cloudflare.com/generate_204",
		XrayLeastLoad: &domain.XrayLeastLoad{
			Expected: 1,
			Costs: []domain.XrayLeastLoadCost{
				{Match: "hk", Value: 0.5},
				{Match: "hk-backup", Value: 2.0},
			},
		},
	}}
	first.DefaultAction = domain.ActionRef{Kind: "balancer", Ref: "bal-hk"}
	first.Principals[0].Action = first.DefaultAction

	second := ir.Programs[0]
	second.Listener.ID = "second"
	second.Listener.Connection.Port++
	second.Principals = nil
	setTestListenerPrincipal(&second, domain.PrincipalCredential{Username: "u-second", Password: "pw2"})
	second.Principals[0].AccountID = "acct-2"
	second.Principals[0].RouteID = "route-2"
	second.Principals[0].CredentialVersion = "v2"
	ir.Programs = []domain.ServerProgram{first, second}

	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatalf("renderNativeServer failed: %v", err)
	}
	var cfg struct {
		Outbounds []struct {
			Tag string `json:"tag"`
		} `json:"outbounds"`
		Routing struct {
			Balancers []struct {
				Selector []string `json:"selector"`
				Strategy struct {
					Type     string `json:"type"`
					Settings struct {
						Costs []struct {
							Match  string  `json:"match"`
							Regexp bool    `json:"regexp"`
							Value  float64 `json:"value"`
						} `json:"costs"`
					} `json:"settings"`
				} `json:"strategy"`
			} `json:"balancers"`
		} `json:"routing"`
	}
	if err := json.Unmarshal([]byte(artifacts[0].Content), &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Routing.Balancers) != 1 {
		t.Fatalf("expected 1 balancer, got %d", len(cfg.Routing.Balancers))
	}
	bal := cfg.Routing.Balancers[0]
	// Every selector must be prefix-free across all rendered outbounds (each selector matches exactly 1 outbound by prefix).
	for _, sel := range bal.Selector {
		matches := 0
		for _, ob := range cfg.Outbounds {
			if strings.HasPrefix(ob.Tag, sel) {
				matches++
			}
		}
		if matches != 1 {
			t.Fatalf("selector %q matched %d outbounds by prefix (want exact 1): outbounds=%+v", sel, matches, cfg.Outbounds)
		}
	}
	// LeastLoad costs must be rewritten to exact scoped outbound tags rather than raw connector IDs.
	if len(bal.Strategy.Settings.Costs) != 2 {
		t.Fatalf("expected 2 rewritten LeastLoad costs, got %+v", bal.Strategy.Settings.Costs)
	}
	for _, cost := range bal.Strategy.Settings.Costs {
		if cost.Match == "hk" || cost.Match == "hk-backup" || !slices.Contains(bal.Selector, cost.Match) {
			t.Fatalf("expected LeastLoad cost match rewritten to scoped selector tag, got %+v (selectors=%v)", cost, bal.Selector)
		}
	}
}
