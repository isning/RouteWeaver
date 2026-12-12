//go:build linux

package integration_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"routeweaver/internal/agent"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

// This reuses the owned-process/reconciler harness. Destinations, listeners and
// certificate trust are fixture-local. It never changes the host trust store.
func TestNativeEndpointProtocolsLoopback(t *testing.T) {
	binary := os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN")
	if binary == "" || !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("requires explicit local managed Xray process opt-in")
	}
	for _, protocol := range []string{"vmess", "trojan"} {
		for _, transport := range []string{"tcp", "raw-http", "ws", "httpupgrade", "grpc", "xhttp"} {
			t.Run(protocol+"/"+transport, func(t *testing.T) {
				endpointProtocolLoopback(t, binary, protocol, transport, stockLoopbackOptions{privateCIDRs: []string{"127.0.0.1/32"}, trustFixtureCA: true})
			})
		}
	}
	t.Run("vmess/tcp/finalmask-fragment", func(t *testing.T) {
		endpointProtocolLoopback(t, binary, "vmess", "tcp", stockLoopbackOptions{privateCIDRs: []string{"127.0.0.1/32"}, finalMask: true})
	})
	t.Run("vmess/xhttp/packet-up-options", func(t *testing.T) {
		endpointProtocolLoopback(t, binary, "vmess", "xhttp", stockLoopbackOptions{privateCIDRs: []string{"127.0.0.1/32"}, xhttpOptions: true})
	})
	for _, mode := range []string{"auto", "stream-up", "stream-one"} {
		t.Run("vmess/xhttp/"+mode, func(t *testing.T) {
			endpointProtocolLoopback(t, binary, "vmess", "xhttp", stockLoopbackOptions{privateCIDRs: []string{"127.0.0.1/32"}, xhttpMode: mode})
		})
	}
}

type stockLoopbackOptions struct {
	privateCIDRs    []string
	destinationHost string
	trustFixtureCA  bool
	wrongServerName bool
	wantDenied      bool
	finalMask       bool
	xhttpOptions    bool
	xhttpMode       string
}

func endpointProtocolLoopback(t *testing.T, binary, protocol, transport string, options stockLoopbackOptions) {
	t.Helper()
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	var accepted atomic.Int64
	go func() {
		for {
			c, e := echo.Accept()
			if e != nil {
				return
			}
			accepted.Add(1)
			go func() { defer c.Close(); c.SetDeadline(time.Now().Add(5 * time.Second)); io.Copy(c, c) }()
		}
	}()
	port := func() int {
		l, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	entryPort, exitPort := port(), port()
	caPath, certificate, key := "", "", ""
	if protocol == "trojan" {
		caPath, certificate, key = loopbackCertificate(t)
	}
	connection := func() domain.Connection {
		c := domain.Connection{Host: "127.0.0.1", Port: exitPort, Protocol: protocol, Transport: &domain.TransportOptions{Type: transport}}
		if options.finalMask {
			c.Transport.FinalMask = &domain.FinalMaskOptions{TCP: []domain.FinalMaskMask{{Type: "fragment", Settings: map[string]any{"packets": "1-3", "lengths": []any{"1-2"}, "delays": []any{"0"}}}}}
		}
		if protocol == "trojan" {
			c.Password = "synthetic-loopback-password"
			c.TLS = &domain.TLSOptions{Enabled: true, ServerName: "localhost"}
			if options.wrongServerName {
				c.TLS.ServerName = "wrong.fixture.invalid"
			}
		} else {
			c.UUID = "00000000-0000-4000-8000-000000000001"
			c.VMessSecurity = "auto"
		}
		switch transport {
		case "raw-http":
			c.Transport = &domain.TransportOptions{Type: "tcp", TCPHTTPHeader: true}
		case "ws", "httpupgrade", "xhttp":
			c.Transport.Path = "/proxy-safe_1"
			c.Transport.Host = "loopback.invalid"
			if transport == "xhttp" {
				c.Transport.Mode = "packet-up"
				if options.xhttpMode != "" {
					c.Transport.Mode = options.xhttpMode
				}
				if options.xhttpOptions {
					c.Transport.XHTTPPaddingBytes = &domain.XHTTPRange{From: 100, To: 1000}
					c.Transport.XHTTPPaddingObfsMode, c.Transport.XHTTPPaddingKey = true, "x_padding"
					c.Transport.XHTTPPaddingHeader, c.Transport.XHTTPPaddingPlacement = "X-Padding", "queryInHeader"
					c.Transport.XHTTPPaddingMethod = "repeat-x"
					c.Transport.XHTTPSessionIDPlacement, c.Transport.XHTTPSessionIDKey = "query", "sid"
					c.Transport.XHTTPSessionIDTable = "Base62"
					c.Transport.XHTTPSessionIDLength = &domain.XHTTPRange{From: 8, To: 16}
					c.Transport.XHTTPSeqPlacement, c.Transport.XHTTPSeqKey = "header", "x-seq"
					c.Transport.XHTTPUplinkDataPlacement = "auto"
					c.Transport.XHTTPMaxEachPostBytes = &domain.XHTTPRange{From: 4096, To: 8192}
					c.Transport.XHTTPMinPostsIntervalMs = &domain.XHTTPRange{From: 10, To: 30}
					c.Transport.XHTTPNoGRPCHeader = true
				}
			}
		case "grpc":
			c.Transport.ServiceName = "loopback"
			c.Transport.GRPCMultiMode = protocol == "vmess"
		}
		return c
	}
	program := func(id string, c domain.Connection) domain.ServerProgram {
		return domain.ServerProgram{Instance: domain.CoreInstance{ID: id, HostID: "local-host", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, Listener: domain.ManagedEndpoint{ID: id + "-entry", InstanceID: id, Name: id, Connection: c}}
	}
	exit := program("exit", connection())
	if transport == "raw-http" {
		exit.Listener.Connection.Transport.TCPHTTPStatus = 204
		exit.Listener.Connection.Transport.TCPHTTPResponseHeaderValues = map[string][]string{"X-Loopback-Response": {"fixture", "alternate"}}
		exit.Listener.Connection.Transport.TCPHTTPPath = "/fixture"
	}
	if len(options.privateCIDRs) > 0 {
		exit.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: options.privateCIDRs}
	}
	if protocol == "trojan" {
		exit.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: certificate, PrivateKeyPEM: key}
	}
	entry := program("entry", domain.Connection{Host: "127.0.0.1", Port: entryPort, Protocol: "socks", Username: "fixture", Password: "local-only"})
	entry.DestinationPolicy = exit.DestinationPolicy
	outbound := connection()
	if options.xhttpOptions {
		outbound.Transport.XHTTPUplinkHTTPMethod = "GET"
		outbound.Transport.XHTTPUplinkChunkSize = 4096
	}
	if transport == "raw-http" {
		outbound.Transport.TCPHTTPPath, outbound.Transport.TCPHTTPMethod = "/fixture", "POST"
		outbound.Transport.TCPHTTPRequestHeaderValues = map[string][]string{"X-Loopback-Fixture": {"fixture", "alternate"}}
	}
	if transport == "grpc" && protocol == "vmess" {
		outbound.Transport.Authority = "relay.example:443"
	}

	if transport == "ws" || transport == "httpupgrade" {
		outbound.Transport.Headers = map[string]string{"X-Loopback-Fixture": "synthetic-request-header"}
	}
	entry.Egress = []domain.Connection{outbound}
	programs := []domain.ServerProgram{exit, entry}
	var singleEntryPort int
	if transport == "grpc" && protocol == "vmess" {
		singleExit := exit
		singleExit.Listener.ID = "single-exit"
		singleExit.Listener.Connection = connection()
		singleExit.Listener.Connection.Port = port()
		singleExit.Listener.Connection.UUID = "00000000-0000-4000-8000-000000000002"
		singleExit.Listener.Connection.Transport = &domain.TransportOptions{Type: "grpc", ServiceName: "single"}
		singleExitConn := singleExit.Listener.Connection
		singleExit.Listener.Authentication = "principals"
		singleExit.Listener.Connection.UUID = ""
		singleExit.Principals = []domain.ServerPrincipal{{
			SubjectID: "fixture-single-subject", AccountID: "fixture-account", RouteID: "fixture-route", CredentialVersion: "fixture-v1",
			PolicyRevision: "policy-1", CycleID: "cycle-1",
			Credential: domain.PrincipalCredential{UUID: singleExitConn.UUID},
			Action:     domain.ActionRef{Kind: "direct"},
		}}
		singleEntry := entry
		singleEntry.Listener.ID = "single-entry"
		singleEntryPort = port()
		singleEntry.Listener.Connection.Port = singleEntryPort
		singleEntry.Listener.Connection.Username = "fixture-single"
		singleEntry.Egress = []domain.Connection{singleExitConn}
		programs = append(programs, singleExit, singleEntry)
	}
	artifacts, err := renderNativeServer(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "loopback-route", TopologyRevision: "1", Programs: programs})
	if err != nil {
		t.Fatal(err)
	}
	if options.trustFixtureCA && caPath != "" {
		artifacts = injectEndpointFixtureCATrust(t, artifacts, caPath)
	}
	grouped := map[string][]domain.Artifact{}
	for _, a := range artifacts {
		id, relative, ok := strings.Cut(a.Path, "/")
		if !ok {
			t.Fatal("artifact not instance-scoped")
		}
		grouped[id] = append(grouped[id], domain.Artifact{Path: relative, Content: a.Content})
	}
	var exitSupervisor *agent.ProcessSupervisor
	var exitRoot string
	for _, id := range []string{"exit", "entry"} {
		checker, err := agent.NewNativeChecker(render.ServerAdapterManagedXray, render.ManagedXrayVersion, binary, 5*time.Second)

		if err != nil {
			t.Fatal(err)
		}
		supervisor, err := agent.NewProcessSupervisor(checker, agent.SupervisorOptions{AllowLocalProcess: true, StartupGrace: 150 * time.Millisecond, StopTimeout: time.Second})
		if err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(t.TempDir(), "private-agent")
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		if id == "exit" {
			exitSupervisor = supervisor
			exitRoot = root
		}
		scope := agent.Scope{NodeID: "local-host", InstanceID: id, EnrollmentEpoch: "fixture-epoch"}
		reconciler, err := agent.Open(root, scope, agent.NewRegistry(supervisor), agent.Options{MaxLease: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		broker, err := agent.StartAdmissionBroker(root, newDescriptorFixtureAdmission(grouped[id]))
		if err != nil {
			reconciler.Close()
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := supervisor.Stop(ctx, root); err != nil {
				t.Error(err)
			}
			_ = broker.Close()
			reconciler.Close()
		})
		now := time.Now()
		digest, err := agent.ArtifactDigest(grouped[id])
		if err != nil {
			t.Fatal(err)
		}
		desired := agent.Desired{Scope: scope, AdapterID: render.ServerAdapterManagedXray, CoreVersion: render.ManagedXrayVersion, Generation: 1, RevisionID: "revision-one", OperationID: "apply-one", Digest: digest, EntryFile: "config.json", Artifacts: grouped[id], Lease: agent.PolicyLease{Revision: "policy-one", IssuedAt: now.Add(-time.Second), ExpiresAt: now.Add(5 * time.Minute), AccessAllowed: true, QuotaCertain: true}}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		state, err := reconciler.Submit(ctx, desired)
		cancel()
		if err != nil || state.Phase != agent.ObservedConformant {
			t.Fatalf("loopback apply failed: %s %v", state.Phase, err)
		}
	}
	destinationHost := options.destinationHost
	if destinationHost == "" {
		destinationHost = "127.0.0.1"
	}
	c, err := socksConnectDestination(fmt.Sprintf("127.0.0.1:%d", entryPort), destinationHost, echo.Addr().(*net.TCPAddr).Port)
	if options.wantDenied {
		if err == nil {
			defer c.Close()
			if _, err = io.WriteString(c, "must-not-reach-origin"); err == nil {
				_, err = io.ReadFull(c, make([]byte, len("must-not-reach-origin")))
			}
		}
		if err == nil || accepted.Load() != 0 {
			t.Fatalf("security default or exception boundary allowed origin traffic: err=%v originConnections=%d", err, accepted.Load())
		}
		return
	}
	payload := "bounded-loopback-" + protocol + "-" + transport
	checkEcho := func(conn net.Conn, err error, payload string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err = io.WriteString(conn, payload); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(payload))
		if _, err = io.ReadFull(conn, got); err != nil {
			t.Fatal(err)
		}
		if string(got) != payload {
			t.Fatal("loopback payload mismatch")
		}
	}
	checkEcho(c, err, payload)
	if singleEntryPort != 0 {
		second, secondErr := socksConnectDestinationAuth(fmt.Sprintf("127.0.0.1:%d", singleEntryPort), destinationHost, echo.Addr().(*net.TCPAddr).Port, "fixture-single", "local-only")
		checkEcho(second, secondErr, payload+"-single")
	}

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 3*time.Second)
	err = exitSupervisor.Stop(stopCtx, exitRoot)
	stopCancel()
	if err != nil {
		t.Fatal(err)
	}
	// Echo remains available. A fresh successful payload now would demonstrate
	// an unintended direct fallback rather than use of the selected protocol.
	for i, proxyPort := range []int{entryPort, singleEntryPort} {
		if proxyPort == 0 {
			continue
		}
		user := "fixture"
		if i == 1 {
			user = "fixture-single"
		}
		bypass, bypassErr := socksConnectDestinationAuth(fmt.Sprintf("127.0.0.1:%d", proxyPort), destinationHost, echo.Addr().(*net.TCPAddr).Port, user, "local-only")
		if bypassErr != nil {
			continue
		}
		if _, bypassErr = io.WriteString(bypass, payload); bypassErr == nil {
			_, bypassErr = io.ReadFull(bypass, make([]byte, len(payload)))
		}
		bypass.Close()
		if bypassErr == nil {
			t.Fatalf("exit stopped but proxy port %d bypassed protocol hop", proxyPort)
		}
	}
}

func loopbackCertificate(t *testing.T, extraNames ...string) (string, string, string) {
	t.Helper()
	now := time.Now()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "RouteWeaver ephemeral loopback CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: append([]string{"localhost"}, extraNames...), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(leafKey)
	if err != nil {
		t.Fatal(err)
	}
	caPath := filepath.Join(t.TempDir(), "loopback-ca.pem")
	if err = os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0600); err != nil {
		t.Fatal(err)
	}
	return caPath, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
}

func injectEndpointFixtureCATrust(t *testing.T, artifacts []domain.Artifact, caPath string) []domain.Artifact {
	t.Helper()
	ca, err := os.ReadFile(caPath)
	if err != nil {
		t.Fatal(err)
	}
	result := append([]domain.Artifact(nil), artifacts...)
	for i, a := range artifacts {
		if !strings.HasSuffix(a.Path, "/config.json") {
			continue
		}
		var config map[string]any
		if err = json.Unmarshal([]byte(a.Content), &config); err != nil {
			t.Fatal(err)
		}
		changed := false
		for _, value := range config["outbounds"].([]any) {
			outbound := value.(map[string]any)
			stream, ok := outbound["streamSettings"].(map[string]any)
			if !ok {
				continue
			}
			tls, ok := stream["tlsSettings"].(map[string]any)
			if !ok {
				continue
			}
			tls["certificates"] = []any{map[string]any{"certificateFile": "tls/fixture-ca.pem", "usage": "verify"}}
			tls["disableSystemRoot"] = true
			if tls["allowInsecure"] == true {
				t.Fatal("test must not disable TLS verification")
			}
			changed = true
		}
		if changed {
			raw, err := json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			result[i].Content = string(raw)
			instance, _, _ := strings.Cut(a.Path, "/")
			result = append(result, domain.Artifact{Path: instance + "/tls/fixture-ca.pem", Content: string(ca)})
		}
	}
	return result
}
