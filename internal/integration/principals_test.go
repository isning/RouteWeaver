//go:build linux

package integration_test

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"routeweaver/internal/agent"
	"routeweaver/internal/diagnostics"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/render"
)

// Two VLESS credentials share one listening socket but preserve independent
// authenticated routes. Stopping the required downstream hop must break only
// its principal, not silently fall back to the other principal's direct path.
func TestNativeSharedVLESSIngressKeepsPrincipalPathsSeparate(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" {
		t.Skip("explicit managed runtime binary required")
	}
	testSharedVLESSIngress(t, true, false, false, "")
}
func TestManagedSharedVLESSIngressKeepsPrincipalPathsSeparate(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" {
		t.Skip("explicit managed runtime binary required")
	}
	testSharedVLESSIngress(t, true, false, false, "")
}
func TestManagedMultipleListenersKeepPrincipalPathsSeparate(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" {
		t.Skip("explicit managed runtime binary required")
	}
	for _, transport := range []string{"udp", "tcp", "system"} {
		t.Run(transport+"/independent accounts", func(t *testing.T) { testSharedVLESSIngress(t, true, true, false, transport) })
		t.Run(transport+"/shared account", func(t *testing.T) { testSharedVLESSIngress(t, true, true, true, transport) })
	}
}

type principalDNSLogCapture struct {
	domain       string
	address      string
	found        bool
	wrongAddress bool
	masked       bool
	access       bool
	warning      bool
}

func (*principalDNSLogCapture) RawCoreLogSettings(context.Context) (diagnostics.RawCoreSettings, error) {
	return diagnostics.RawCoreSettings{InstanceID: "shared", Enabled: true, RetentionSeconds: 3600, Revision: "fixture", HistoryLimit: 128, LineBytesLimit: 4096}, nil
}

func (c *principalDNSLogCapture) ReportRawCoreLogs(_ context.Context, report diagnostics.RawCoreReport) (diagnostics.RawCoreReceipt, error) {
	for _, event := range report.Events {
		c.access = c.access || strings.Contains(event.Text, " accepted ")
		c.warning = c.warning || strings.Contains(event.Text, "[Warning] core: Xray ")
		if strings.Contains(event.Text, "got answer:") && strings.Contains(event.Text, c.domain) {
			c.found = true
			c.wrongAddress = c.wrongAddress || !strings.Contains(event.Text, c.address) ||
				(c.masked && (strings.Contains(event.Text, "127.0.0.") || strings.Contains(event.Text, "::1")))
		}
	}
	return diagnostics.RawCoreReceipt{Sequence: report.Sequence, Digest: report.Digest}, nil
}

func testSharedVLESSIngress(t *testing.T, managed, splitListeners, sharedAccount bool, dnsTransport string) {
	managedBinary := os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN")
	if managedBinary == "" || !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("requires explicit managed binary and local Xray process opt-in")
	}
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	serveEcho := func(listener net.Listener) {
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				go func() { defer conn.Close(); conn.SetDeadline(time.Now().Add(5 * time.Second)); io.Copy(conn, conn) }()
			}
		}()
	}
	serveEcho(echo)
	echoPort := echo.Addr().(*net.TCPAddr).Port
	if dnsTransport == "system" {
		echo6, err := net.Listen("tcp6", fmt.Sprintf("[::1]:%d", echoPort))
		if err != nil {
			t.Fatal(err)
		}
		defer echo6.Close()
		serveEcho(echo6)
	}
	freePort := func() int {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		return listener.Addr().(*net.TCPAddr).Port
	}
	entryPort, exitPort := freePort(), freePort()
	transit := domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: exitPort, Username: "private-transit-user", Password: "not-a-public-user-credential"}
	uuidA, uuidB := "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"
	ingress := domain.ServerProgram{Instance: domain.CoreInstance{ID: "shared", HostID: "fixture", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, Listener: domain.ManagedEndpoint{ID: "public-entry", InstanceID: "shared", Name: "Shared public ingress", Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: entryPort}}, Connectors: []domain.ServerConnector{{ID: "via-exit", Connection: transit}}, DefaultAction: domain.ActionRef{Kind: "reject"}, Principals: []domain.ServerPrincipal{
		{SubjectID: "opaque-alice", AccountID: "alice", RouteID: "direct-path", CredentialVersion: "v1", PolicyRevision: "policy1", CycleID: "cycle1", Credential: domain.PrincipalCredential{UUID: uuidA}, Action: domain.ActionRef{Kind: "direct"}},
		{SubjectID: "opaque-bob", AccountID: "bob", RouteID: "transit-path", CredentialVersion: "v1", PolicyRevision: "policy1", CycleID: "cycle1", Credential: domain.PrincipalCredential{UUID: uuidB}, Action: domain.ActionRef{Kind: "forward", Ref: "via-exit"}},
	}}
	ingress.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
	var rawLogs *agent.RawCoreLogs
	captured := principalDNSLogCapture{domain: "managed-entry-policy.example.invalid", address: "127.0.0.2"}
	if dnsTransport != "" {
		ingress.Instance.LogDNS = sharedAccount
		ingress.Instance.DisableAccessLog = !sharedAccount && dnsTransport == "tcp"
		if dnsTransport == "system" {
			captured.domain, captured.address = "localhost", "127.0.0.1"
			ingress.DestinationPolicy.AllowCIDRs = append(ingress.DestinationPolicy.AllowCIDRs, "::1/128")
		} else {
			upstream, port, _ := serveCacheFixtureDNS(t, dnsTransport, nil)
			t.Cleanup(func() { _ = upstream.Close() })
			ingress.Instance.DNSUpstream = domain.CoreDNSUpstream{
				Address: "127.0.0.1", Port: port, Transport: dnsTransport, AddressFamily: "ipv4",
			}
		}
		if sharedAccount {
			captured.masked = true
			switch dnsTransport {
			case "udp":
				ingress.Instance.LogAddressMask, captured.address = "half", "127.0.*.*"
			case "tcp":
				ingress.Instance.LogAddressMask, captured.address = "full", "[Masked IPv4]"
			case "system":
				ingress.Instance.LogAddressMask, captured.address = "quarter", "127.*.*.*"
			}
		}
	}
	if sharedAccount {
		ingress.Principals[1].AccountID = ingress.Principals[0].AccountID
	}
	exitCredential := domain.PrincipalCredential{Username: transit.Username, Password: transit.Password}
	transit.Username, transit.Password = "", ""
	exit := domain.ServerProgram{Instance: domain.CoreInstance{ID: "exit", HostID: "fixture", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, Listener: domain.ManagedEndpoint{ID: "transit-entry", InstanceID: "exit", Name: "Private transit", Authentication: "principals", Connection: transit}, DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}, DefaultAction: domain.ActionRef{Kind: "reject"}, Principals: []domain.ServerPrincipal{{SubjectID: "private-transit-user", AccountID: "private-transit-account", RouteID: "private-transit-route", CredentialVersion: "v1", PolicyRevision: "policy1", CycleID: "cycle1", Credential: exitCredential, Action: domain.ActionRef{Kind: "direct"}}}}
	programs := []domain.ServerProgram{exit, ingress}
	var restrictedTarget net.Listener
	secondPort := entryPort
	if splitListeners {
		exit.DestinationPolicy.AllowCIDRs = append(exit.DestinationPolicy.AllowCIDRs, "127.0.0.2/32")
		secondPort = freePort()
		second := ingress
		second.Listener.ID = "second-entry"
		second.Listener.Connection.Port = secondPort
		second.Principals = ingress.Principals[1:]
		second.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32", "127.0.0.2/32"}}
		programs[1].Principals = ingress.Principals[:1]
		programs = append(programs, second)
		restrictedTarget, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer restrictedTarget.Close()
		port := restrictedTarget.Addr().(*net.TCPAddr).Port
		programs[1].Rules = []domain.PolicyRule{{
			ID: "reject-test-port", Match: domain.MatchExpression{Op: "destination-port", Value: fmt.Sprintf("%d-%d", port, port)},
			Action: domain.ActionRef{Kind: "reject"},
		}}
	}
	artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "shared-ingress-proof", TopologyRevision: "r1", Programs: programs})
	if err != nil {
		t.Fatal(err)
	}
	supervisors := map[string]*agent.ProcessSupervisor{}
	roots := map[string]string{}
	for _, instance := range []string{"exit", "shared"} {
		adapter, version, binary := render.ServerAdapterManagedXray, render.ManagedXrayVersion, managedBinary
		root, err := os.MkdirTemp("", "rw-principal-")
		if err != nil {
			t.Fatal(err)
		}
		retain := false
		t.Cleanup(func() {
			if !retain {
				os.RemoveAll(root)
			}
		})
		content, err := os.ReadFile(binary)
		if err != nil {
			t.Fatal(err)
		}
		binary = filepath.Join(root, "native-core")
		if err = os.WriteFile(binary, content, 0700); err != nil {
			t.Fatal(err)
		}
		checker, err := agent.NewNativeChecker(adapter, version, binary, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		scope := agent.Scope{NodeID: "fixture", InstanceID: instance, EnrollmentEpoch: "epoch1"}
		options := agent.SupervisorOptions{AllowLocalProcess: true, StartupGrace: 150 * time.Millisecond, StopTimeout: time.Second}
		if dnsTransport != "" && instance == "shared" {
			rawLogs, err = agent.OpenRawCoreLogs(scope)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = rawLogs.Close() })
			if err := rawLogs.Flush(context.Background(), &captured); err != nil {
				t.Fatal(err)
			}
			options.RawCoreLogs = rawLogs
		}
		supervisor, err := agent.NewProcessSupervisor(checker, options)
		if err != nil {
			t.Fatal(err)
		}
		reconciler, err := agent.Open(root, scope, agent.NewRegistry(supervisor), agent.Options{MaxLease: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		if instance == "shared" {
			broker, err := agent.StartAdmissionBroker(root, pathAdmission{splitListeners: splitListeners, sharedAccount: sharedAccount})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { broker.Close() })
		} else {
			broker, err := agent.StartAdmissionBroker(root, exitAdmission{})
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
		material := []domain.Artifact{}
		for _, artifact := range artifacts {
			if strings.HasPrefix(artifact.Path, instance+"/") {
				material = append(material, domain.Artifact{Path: strings.TrimPrefix(artifact.Path, instance+"/"), Content: artifact.Content})
			}
		}
		digest, _ := agent.ArtifactDigest(material)
		now := time.Now()
		desired := agent.Desired{Scope: scope, AdapterID: adapter, CoreVersion: version, Generation: 1, RevisionID: "r1", OperationID: "op1", Digest: digest, EntryFile: "config.json", Artifacts: material, Lease: agent.PolicyLease{Revision: "p1", IssuedAt: now, ExpiresAt: now.Add(time.Minute), AccessAllowed: true, QuotaCertain: true}}
		state, err := reconciler.Submit(context.Background(), desired)
		if err != nil || state.Phase != agent.ObservedConformant {
			t.Fatalf("generated native shared ingress apply: %s %v", state.Phase, err)
		}
		supervisors[instance] = supervisor
		roots[instance] = root
	}
	open := func(uuid string) (net.Conn, error) {
		port := entryPort
		if uuid == uuidB {
			port = secondPort
		}
		return dialPrincipalProof(fmt.Sprintf("127.0.0.1:%d", port), echo.Addr().(*net.TCPAddr).Port, uuid)
	}
	if splitListeners {
		for _, wrong := range []struct {
			port int
			uuid string
		}{{entryPort, uuidB}, {secondPort, uuidA}} {
			conn, err := dialPrincipalProof(fmt.Sprintf("127.0.0.1:%d", wrong.port), echo.Addr().(*net.TCPAddr).Port, wrong.uuid)
			if err == nil {
				conn.Close()
				t.Fatal("credential authenticated on another managed listener")
			}
		}
	}
	roundtrip := func(uuid string) error {
		conn, err := open(uuid)
		if err != nil {
			return err
		}
		return conn.Close()
	}
	if err = roundtrip(uuidA); err != nil {
		t.Fatalf("first authenticated user: %v", err)
	}
	if err = roundtrip(uuidB); err != nil {
		t.Fatalf("second authenticated user: %v", err)
	}
	if err = roundtrip("00000000-0000-4000-8000-000000000003"); err == nil {
		t.Fatal("unregistered principal passed authentication")
	}
	if splitListeners {
		port := restrictedTarget.Addr().(*net.TCPAddr).Port
		if conn, err := dialPrincipalProof(fmt.Sprintf("127.0.0.1:%d", entryPort), port, uuidA); err == nil {
			conn.Close()
			t.Fatal("managed listener ignored its target-port rejection")
		}
		tcp := restrictedTarget.(*net.TCPListener)
		tcp.SetDeadline(time.Now().Add(50 * time.Millisecond))
		if conn, err := tcp.Accept(); err == nil {
			conn.Close()
			t.Fatal("rejected listener created a backend TCP connection")
		}
		tcp.SetDeadline(time.Now().Add(3 * time.Second))
		go func() {
			if conn, err := tcp.Accept(); err == nil {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(3 * time.Second))
				io.Copy(conn, conn)
			}
		}()
		conn, err := dialPrincipalProof(fmt.Sprintf("127.0.0.1:%d", secondPort), port, uuidB)
		if err != nil {
			t.Fatalf("first listener's reject rule leaked to the peer: %v", err)
		}
		conn.Close()

		extra, err := net.Listen("tcp", "127.0.0.2:0")
		if err != nil {
			t.Fatal(err)
		}
		defer extra.Close()
		go func() {
			for {
				conn, err := extra.Accept()
				if err != nil {
					return
				}
				go func() {
					defer conn.Close()
					conn.SetDeadline(time.Now().Add(3 * time.Second))
					io.Copy(conn, conn)
				}()
			}
		}()
		extraPort := extra.Addr().(*net.TCPAddr).Port
		ip := [4]byte{127, 0, 0, 2}
		if conn, err := dialPrincipalProofTo(fmt.Sprintf("127.0.0.1:%d", entryPort), extraPort, uuidA, ip); err == nil {
			conn.Close()
			t.Fatal("first listener inherited second listener's destination permission")
		}
		conn, err = dialPrincipalProofTo(fmt.Sprintf("127.0.0.1:%d", secondPort), extraPort, uuidB, ip)
		if err != nil {
			t.Fatalf("second listener could not reach its allowed destination: %v", err)
		}
		conn.Close()

		if dnsTransport != "" && dnsTransport != "system" {
			name := captured.domain
			target := append([]byte{2, byte(len(name))}, name...)
			if conn, err := dialPrincipalProofTarget(fmt.Sprintf("127.0.0.1:%d", entryPort), extraPort, uuidA, target); err == nil {
				conn.Close()
				t.Fatal("first listener accepted a domain resolving to an ungranted IP")
			}
			conn, err := dialPrincipalProofTarget(fmt.Sprintf("127.0.0.1:%d", secondPort), extraPort, uuidB, target)
			if err != nil {
				t.Fatalf("second listener could not reach its allowed destination via %s DNS: %v", dnsTransport, err)
			}
			conn.Close()
		}
		if dnsTransport == "system" {
			target := append([]byte{2, byte(len(captured.domain))}, captured.domain...)
			conn, err := dialPrincipalProofTarget(fmt.Sprintf("127.0.0.1:%d", entryPort), echoPort, uuidA, target)
			if err != nil {
				t.Fatalf("system resolver did not reach the permitted localhost echo: %v", err)
			}
			conn.Close()
		}
		if dnsTransport != "" {
			// Forwarding success and log delivery are asynchronous in native Xray.
			deadline := time.Now().Add(2 * time.Second)
			for {
				if err := rawLogs.Flush(context.Background(), &captured); err != nil {
					t.Fatal(err)
				}
				if (captured.found && captured.access && captured.warning) || time.Now().After(deadline) {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if !captured.warning {
				t.Fatal("core warning output was lost")
			}
			if captured.access == ingress.Instance.DisableAccessLog {
				t.Fatalf("access log observed %t with access disabled %t", captured.access, ingress.Instance.DisableAccessLog)
			}
			if captured.wrongAddress {
				t.Fatal("DNS log did not apply the configured address masking")
			}
			if captured.found != ingress.Instance.LogDNS {
				t.Fatalf("DNS answer log observed %t with logging enabled %t", captured.found, ingress.Instance.LogDNS)
			}
		}

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		snapshot, err := agent.ReadManagedSnapshot(ctx, roots["shared"])
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"opaque-alice": "public-entry", "opaque-bob": "second-entry"}
		if len(snapshot.Counters) != len(want) {
			t.Fatalf("expected two independent managed counters, got %d", len(snapshot.Counters))
		}
		for _, counter := range snapshot.Counters {
			entry := want[counter.SubjectID]
			if sharedAccount && counter.AccountID != "alice" {
				t.Fatalf("listener %q was attributed to account %q", entry, counter.AccountID)
			}
			if entry == "" || counter.EntryID != entry || counter.InboundTag != entry || counter.CumulativeBytes == 0 {
				t.Fatalf("incorrect managed counter binding for %q", counter.SubjectID)
			}
			delete(want, counter.SubjectID)
		}
	}
	if managed {
		alice, err := open(uuidA)
		if err != nil {
			t.Fatal(err)
		}
		defer alice.Close()
		bob, err := open(uuidB)
		if err != nil {
			t.Fatal(err)
		}
		defer bob.Close()
		if err = agent.RevokeManagedAccount(context.Background(), roots["shared"], "alice"); err != nil {
			t.Fatal(err)
		}
		exchange := func(conn net.Conn) (string, error) {
			conn.SetDeadline(time.Now().Add(time.Second))
			if _, err := conn.Write([]byte("still")); err != nil {
				return "", err
			}
			reply := make([]byte, 5)
			_, err := io.ReadFull(conn, reply)
			return string(reply), err
		}
		if _, err := exchange(alice); err == nil {
			t.Fatal("revoked account retained existing connection")
		} else if networkError, ok := err.(net.Error); ok && networkError.Timeout() {
			t.Fatal("revoked account connection stalled without closing")
		}
		if err = roundtrip(uuidA); err == nil {
			t.Fatal("revoked account opened new connection")
		}
		reply, err := exchange(bob)
		if sharedAccount {
			if err == nil || roundtrip(uuidB) == nil {
				t.Fatal("revoked account retained access through the second listener")
			}
			if networkError, ok := err.(net.Error); ok && networkError.Timeout() {
				t.Fatal("second revoked connection stalled without closing")
			}
			return
		}
		if err != nil || reply != "still" {
			t.Fatalf("revoking Alice interrupted Bob's existing connection: reply=%q, err=%v", reply, err)
		}
		if err = roundtrip(uuidB); err != nil {
			t.Fatalf("revoking Alice denied Bob's new connection: %v", err)
		}
	}
	if err = supervisors["exit"].Stop(context.Background(), roots["exit"]); err != nil {
		t.Fatal(err)
	}
	if !managed {
		if err = roundtrip(uuidA); err != nil {
			t.Fatalf("one path failure stopped another account's direct path: %v", err)
		}
	}
	if err = roundtrip(uuidB); err == nil {
		t.Fatal("transit principal bypassed its failed required hop")
	}
}

type exitAdmission struct{}

func (exitAdmission) Acquire(_ context.Context, r entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	if r.SubjectID != "private-transit-user" || r.EntryID != "transit-entry" || r.CredentialVersion != "v1" || r.ClientIP != "127.0.0.1" {
		return entrypolicy.Lease{Allowed: false, Reason: "wrong-binding"}, nil
	}
	return entrypolicy.Lease{Allowed: true, LeaseID: r.PresenceID, AccountID: "private-transit-account", RouteID: "private-transit-route", ExpiresAt: time.Now().Add(entrypolicy.MaxLease)}, nil
}
func (exitAdmission) Release(context.Context, string) error { return nil }

// This authority isolates the native routing seam. Full HTTP admission and
// quota correctness are tested independently through the control-plane API.
type pathAdmission struct{ splitListeners, sharedAccount bool }

func (p pathAdmission) Acquire(_ context.Context, r entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	account, route := "", ""
	switch r.SubjectID {
	case "opaque-alice":
		account, route = "alice", "direct-path"
	case "opaque-bob":
		account, route = "bob", "transit-path"
		if p.sharedAccount {
			account = "alice"
		}
	default:
		return entrypolicy.Lease{Allowed: false, Reason: "unknown-subject"}, nil
	}
	entry := "public-entry"
	if p.splitListeners && r.SubjectID == "opaque-bob" {
		entry = "second-entry"
	}
	if r.ClientIP != "127.0.0.1" || r.EntryID != entry || r.CredentialVersion != "v1" {
		return entrypolicy.Lease{Allowed: false, Reason: "wrong-binding"}, nil
	}
	return entrypolicy.Lease{Allowed: true, LeaseID: r.PresenceID, AccountID: account, RouteID: route, ExpiresAt: time.Now().Add(entrypolicy.MaxLease)}, nil
}
func (pathAdmission) Release(context.Context, string) error { return nil }

func dialPrincipalProof(address string, port int, uuid string) (net.Conn, error) {
	return dialPrincipalProofTo(address, port, uuid, [4]byte{127, 0, 0, 1})
}

func dialPrincipalProofTo(address string, port int, uuid string, ip [4]byte) (net.Conn, error) {
	return dialPrincipalProofTarget(address, port, uuid, append([]byte{1}, ip[:]...))
}

func dialPrincipalProofTarget(address string, port int, uuid string, target []byte) (net.Conn, error) {
	conn, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			conn.Close()
		}
	}()
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	id, err := hex.DecodeString(strings.ReplaceAll(uuid, "-", ""))
	if err != nil {
		return nil, err
	}
	header := append([]byte{0}, id...)
	header = append(header, 0, 1, byte(port>>8), byte(port))
	header = append(header, target...)
	payload := []byte("principal-path-proof")
	header = append(header, payload...)
	if _, err = conn.Write(header); err != nil {
		return nil, err
	}
	response := make([]byte, 2)
	if _, err = io.ReadFull(conn, response); err != nil {
		return nil, err
	}
	if response[0] != 0 || response[1] != 0 {
		return nil, fmt.Errorf("invalid VLESS response")
	}
	got := make([]byte, len(payload))
	if _, err = io.ReadFull(conn, got); err != nil {
		return nil, err
	}
	if string(got) != string(payload) {
		return nil, fmt.Errorf("payload mismatch")
	}
	ok = true
	return conn, nil
}

func serveCacheFixtureDNS(t *testing.T, network string, _ any) (io.Closer, int, error) {
	t.Helper()
	reply := func(wire []byte) []byte {
		var query dnsmessage.Message
		if query.Unpack(wire) != nil || len(query.Questions) != 1 {
			return nil
		}
		q := query.Questions[0]
		query.Response, query.RecursionAvailable = true, true
		if q.Type == dnsmessage.TypeA {
			query.Answers = []dnsmessage.Resource{{
				Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, TTL: 60},
				Body:   &dnsmessage.AResource{A: [4]byte{127, 0, 0, 2}},
			}}
		}
		resp, err := query.Pack()
		if err != nil {
			return nil
		}
		return resp
	}
	if network == "tcp" {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return nil, 0, err
		}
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
		return listener, listener.Addr().(*net.TCPAddr).Port, nil
	}
	socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, 0, err
	}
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
	return socket, socket.LocalAddr().(*net.UDPAddr).Port, nil
}
