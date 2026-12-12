package render_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/proxy"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestNativeServerListenerNetworkOptions(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		t.Run(target.AdapterID+"/"+target.Version, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			on := true
			listener := &ir.Programs[0].Listener
			listener.SniffProtocols = []string{"tls"}
			if err := render.ValidateListenerNetworkOptions(*listener, ir.Programs[0].Instance); err == nil {
				t.Fatal("accepted protocol selection while sniffing is disabled")
			}
			listener.Sniff = true
			for _, invalid := range [][]string{{"dns"}, {"tls", "tls"}} {
				listener.SniffProtocols = invalid
				if err := render.ValidateListenerNetworkOptions(*listener, ir.Programs[0].Instance); err == nil {
					t.Fatal("accepted unsupported or duplicate sniffer")
				}
			}
			listener.SniffProtocols = []string{"tls"}
			listener.TCP = &domain.ListenerTCPOptions{FastOpen: &on, KeepAliveIdleSeconds: 60, KeepAliveIntervalSeconds: 20}
			want := []string{`"tcpFastOpen": true`, `"tcpKeepAliveIdle": 60`, `"tcpKeepAliveInterval": 20`}
			if target.AdapterID == render.ServerAdapterManagedSingBox {
				listener.UDP = &domain.ListenerUDPOptions{Fragment: &on, TimeoutSeconds: 300}
				if err := render.ValidateListenerNetworkOptions(*listener, ir.Programs[0].Instance); err == nil {
					t.Fatal("SOCKS accepted an ineffective UDP fragmentation option")
				}
				listener.UDP.Fragment = nil
				want = []string{`"tcp_fast_open": true`, `"tcp_keep_alive": "60s"`, `"tcp_keep_alive_interval": "20s"`, `"udp_timeout": "300s"`}
			} else {
				listener.TCP.Congestion = "reno"
				listener.TCP.MaxSegmentSize = 1200
				listener.TCP.UserTimeoutMillis = 10000
				want = append(want, `"tcpcongestion": "reno"`, `"tcpMaxSeg": 1200`, `"tcpUserTimeout": 10000`)
			}
			setTestListenerPrincipal(&ir.Programs[0], domain.PrincipalCredential{Username: "fixture-user", Password: "fixture-only"})
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			for _, field := range want {
				if !strings.Contains(artifacts[0].Content, field) {
					t.Fatalf("missing native option %s", field)
				}
			}
			var config struct {
				Inbounds []struct {
					Sniffing struct {
						RouteOnly    bool
						DestOverride []string
					}
				}
				Route struct {
					Rules []struct {
						Action  string
						Sniffer []string
					}
				}
			}
			if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			if target.AdapterID == render.ServerAdapterManagedSingBox {
				if !slices.ContainsFunc(config.Route.Rules, func(rule struct {
					Action  string
					Sniffer []string
				}) bool {
					return rule.Action == "sniff" && slices.Equal(rule.Sniffer, listener.SniffProtocols)
				}) {
					t.Fatal("native route did not preserve the selected sniffer")
				}
			} else if len(config.Inbounds) != 1 || !config.Inbounds[0].Sniffing.RouteOnly ||
				!slices.Equal(config.Inbounds[0].Sniffing.DestOverride, listener.SniffProtocols) {
				t.Fatal("Xray listener did not preserve the selected sniffer and routing-only mode")
			}
			target.checkArtifacts(t, artifacts)
		})
	}
}

func TestNativeSingBoxListenerTLSVersionBounds(t *testing.T) {
	for _, target := range []nativeTarget{nativeManagedServerTargets()[1]} {
		t.Run(target.Version, func(t *testing.T) {
			binary := target.binary(t)
			for _, scenario := range []struct {
				label             string
				accepted, refused uint16
				curveName         string
				curve             tls.CurveID
				clientAuth        string
				ech               bool
			}{
				{"1.2", tls.VersionTLS12, tls.VersionTLS13, "P384", tls.CurveP384, "", false},
				{"1.3", tls.VersionTLS13, tls.VersionTLS12, "P384", tls.CurveP384, "", false},
				{"1.3", tls.VersionTLS13, tls.VersionTLS12, "X25519MLKEM768", tls.X25519MLKEM768, "", false},
				{"1.2", tls.VersionTLS12, tls.VersionTLS13, "P384", tls.CurveP384, domain.TLSClientAuthRequired, false},
				{"1.2", tls.VersionTLS12, tls.VersionTLS13, "P384", tls.CurveP384, domain.TLSClientAuthOptional, false},
				{"1.3", tls.VersionTLS13, tls.VersionTLS12, "P384", tls.CurveP384, "", true},
			} {
				name := "TLS_" + scenario.label + "-" + scenario.curveName
				if scenario.clientAuth != "" {
					name += "-" + scenario.clientAuth
				}
				if scenario.ech {
					name += "-ECH"
				}
				t.Run(name, func(t *testing.T) {
					socket, err := net.Listen("tcp4", "127.0.0.1:0")
					if err != nil {
						t.Fatal(err)
					}
					defer socket.Close()
					address := socket.Addr().String()
					ir := serverIR(target.AdapterID, target.Version)
					program := &ir.Programs[0]
					program.Egress = nil
					program.Listener.Connection = domain.Connection{
						Protocol: "trojan", Host: "127.0.0.1", Port: socket.Addr().(*net.TCPAddr).Port, Password: "fixture-only",
						TLS: &domain.TLSOptions{Enabled: true},
					}
					program.Listener.TLSMinVersion, program.Listener.TLSMaxVersion = scenario.label, scenario.label
					program.Listener.TLSCurves = []string{scenario.curveName}
					if scenario.accepted == tls.VersionTLS12 && scenario.clientAuth == "" {
						program.Listener.TLSHandshakeTimeoutSeconds = 1
					}
					var echConfigs []byte
					if scenario.ech {
						key, config, err := render.GenerateListenerECHPair("public.example")
						if err != nil {
							t.Fatal(err)
						}
						block, _ := pem.Decode([]byte(config))
						echConfigs = block.Bytes
						program.Listener.TLSECHKeyPEM = key
					}
					var clientCerts []tls.Certificate
					if scenario.clientAuth != "" {
						bundle, cert := listenerClientCertificate(t)
						program.Listener.TLSClientCAPEM = bundle
						program.Listener.TLSClientAuth = scenario.clientAuth
						clientCerts = append(clientCerts, cert)
					}
					if scenario.accepted == tls.VersionTLS12 {
						program.Listener.TLSCipherSuites = []string{tls.CipherSuiteName(tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256)}
					}
					cert, key := serverCertificate(t, "localhost")
					program.TLS = &domain.ServerTLSOptions{CertificatePath: "cert.pem", KeyPath: "key.pem", CertificatePEM: cert, PrivateKeyPEM: key}
					var secondSocket net.Listener
					if program.Listener.TLSHandshakeTimeoutSeconds == 1 {
						secondSocket, err = net.Listen("tcp4", "127.0.0.1:0")
						if err != nil {
							t.Fatal(err)
						}
						defer secondSocket.Close()
						second := *program
						second.Listener.ID = "second-tls-listener"
						second.Listener.Connection.Port = secondSocket.Addr().(*net.TCPAddr).Port
						second.Listener.TLSHandshakeTimeoutSeconds = 2
						ir.Programs = append(ir.Programs, second)
						program = &ir.Programs[0]
					}
					artifacts, err := renderNativeServer(ir)
					if err != nil {
						t.Fatal(err)
					}
					for _, key := range []string{"min_version", "max_version"} {
						field := fmt.Sprintf(`%q: %q`, key, scenario.label)
						if !strings.Contains(artifacts[0].Content, field) {
							t.Fatalf("missing native option %s", field)
						}
					}
					target.checkArtifacts(t, artifacts)
					program.Listener.TLSMinVersion, program.Listener.TLSMaxVersion = "1.3", "1.2"
					if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), "TLS version range") {
						t.Fatalf("reversed TLS range should fail: %v", err)
					}
					t.Run("handshake", func(t *testing.T) {
						socket.Close()
						var secondAddress string
						if secondSocket != nil {
							secondAddress = secondSocket.Addr().String()
							secondSocket.Close()
						}
						startManagedServerProcess(t, binary, artifacts, address)
						roots := x509.NewCertPool()
						roots.AppendCertsFromPEM([]byte(cert))
						dialer := &net.Dialer{Timeout: 200 * time.Millisecond}
						conn, err := tls.DialWithDialer(dialer, "tcp4", address, &tls.Config{
							RootCAs: roots, ServerName: "localhost", MinVersion: scenario.accepted, MaxVersion: scenario.accepted, CurvePreferences: []tls.CurveID{scenario.curve}, Certificates: clientCerts, EncryptedClientHelloConfigList: echConfigs,
						})
						if err != nil {
							t.Fatalf("sing-box handshake TLS %s failed: %v", scenario.label, err)
						}
						state := conn.ConnectionState()
						conn.Close()
						if scenario.ech && !state.ECHAccepted {
							t.Fatal("TLS handshake did not accept ECH")
						}
						if scenario.accepted == tls.VersionTLS12 && state.CipherSuite != tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256 {
							t.Fatalf("unexpected TLS 1.2 cipher: %s", tls.CipherSuiteName(state.CipherSuite))
						}
						if secondAddress != "" {
							addresses := []string{address, secondAddress}
							connections := make([]net.Conn, 0, len(addresses))
							starts := make([]time.Time, 0, len(addresses))
							for _, addr := range addresses {
								idle, err := net.DialTimeout("tcp4", addr, time.Second)
								if err != nil {
									t.Fatal(err)
								}
								defer idle.Close()
								start := time.Now()
								idle.SetReadDeadline(start.Add(3 * time.Second))
								connections = append(connections, idle)
								starts = append(starts, start)
							}
							for i, idle := range connections {
								var data [1]byte
								_, err := idle.Read(data[:])
								elapsed := time.Since(starts[i])
								expected := time.Duration(i+1) * time.Second
								if !errors.Is(err, io.EOF) || elapsed < expected-100*time.Millisecond || elapsed >= expected+700*time.Millisecond {
									t.Fatalf("listener %d closed after %v, expected near %v: %v", i+1, elapsed, expected, err)
								}
							}
						}
						if scenario.clientAuth != "" {
							_, foreign := listenerClientCertificate(t)
							for name, cert := range map[string]*tls.Certificate{"missing": {}, "untrusted": &foreign} {
								t.Run(name, func(t *testing.T) {
									conn, err := tls.DialWithDialer(dialer, "tcp4", address, &tls.Config{
										RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS12,
										MaxVersion: tls.VersionTLS12, CurvePreferences: []tls.CurveID{scenario.curve},
										GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
											return cert, nil
										},
									})
									if err == nil {
										conn.Close()
									}
									if name == "missing" && scenario.clientAuth == domain.TLSClientAuthOptional {
										if err != nil {
											t.Fatalf("optional client certificate handshake failed: %v", err)
										}
										return
									}
									if err == nil {
										t.Fatal("client without a trusted certificate was accepted")
									}
									if !strings.Contains(err.Error(), "remote error: tls:") {
										t.Fatalf("expected a TLS alert, got %v", err)
									}
								})
							}
							return
						}

						conn, err = tls.DialWithDialer(dialer, "tcp4", address, &tls.Config{
							RootCAs: roots, ServerName: "localhost", MinVersion: scenario.refused, MaxVersion: scenario.refused,
						})
						if err == nil {
							conn.Close()
							t.Fatalf("sing-box accepted %s on a TLS %s-only listener", tls.VersionName(scenario.refused), scenario.label)
						}
						if !strings.Contains(err.Error(), "protocol version") {
							t.Fatalf("expected TLS protocol version alert, got %v", err)
						}
						conn, err = tls.DialWithDialer(dialer, "tcp4", address, &tls.Config{
							RootCAs: roots, ServerName: "localhost", MinVersion: scenario.accepted, MaxVersion: scenario.accepted,
							CurvePreferences: []tls.CurveID{tls.X25519},
						})
						if err == nil {
							conn.Close()
							t.Fatal("sing-box accepted an unconfigured TLS curve")
						}
						if !strings.Contains(err.Error(), "handshake failure") {
							t.Fatalf("expected curve handshake failure, got %v", err)
						}
						if scenario.accepted == tls.VersionTLS12 {
							conn, err = tls.DialWithDialer(dialer, "tcp4", address, &tls.Config{
								RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12,
								CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384},
							})
							if err == nil {
								conn.Close()
								t.Fatal("listener accepted an unconfigured cipher suite")
							}
							if !strings.Contains(err.Error(), "handshake failure") {
								t.Fatalf("expected cipher handshake failure, got %v", err)
							}
						}
					})

				})
			}
		})
	}
}

func TestListenerLegacyCipherSuiteCompatibility(t *testing.T) {
	endpoint := domain.ManagedEndpoint{
		Connection:      domain.Connection{Protocol: "trojan", TLS: &domain.TLSOptions{Enabled: true}},
		TLSCipherSuites: []string{tls.CipherSuiteName(tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA256)},
	}
	xray := domain.CoreInstance{AdapterID: render.ServerAdapterManagedXray}
	singBox := domain.CoreInstance{AdapterID: render.ServerAdapterManagedSingBox}
	if err := render.ValidateListenerNetworkOptions(endpoint, xray); err != nil {
		t.Fatal(err)
	}
	if err := render.ValidateListenerNetworkOptions(endpoint, singBox); err == nil {
		t.Fatal("sing-box accepted an Xray-only legacy cipher suite")
	}
	endpoint.TLSMinVersion, endpoint.TLSMaxVersion = "1.0", "1.1"
	if err := render.ValidateListenerNetworkOptions(endpoint, xray); err == nil {
		t.Fatal("TLS 1.2-only cipher suite accepted for TLS 1.0–1.1")
	}
	endpoint.TLSCipherSuites = []string{tls.CipherSuiteName(tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA)}
	for _, instance := range []domain.CoreInstance{xray, singBox} {
		if err := render.ValidateListenerNetworkOptions(endpoint, instance); err != nil {
			t.Fatalf("%s: %v", instance.AdapterID, err)
		}
	}
}

func TestNativeXrayLegacyCipherSuitesOnSharedCore(t *testing.T) {
	binary := nativeManagedServerTargets()[0].binary(t)
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rsaCert, rsaPEM := serverCertificateForKey(t, rsaKey)
	ecCert, ecPEM := serverCertificate(t)
	ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	base := ir.Programs[0]
	base.Egress = nil
	ir.Programs = nil
	var sockets []net.Listener
	var suites []*tls.CipherSuite
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM([]byte(rsaCert))
	roots.AppendCertsFromPEM([]byte(ecCert))
	for _, suite := range tls.InsecureCipherSuites() {
		if !strings.Contains(suite.Name, "WITH_") {
			continue
		}
		socket, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { socket.Close() })
		sockets = append(sockets, socket)
		suites = append(suites, suite)
		program := base
		program.Listener.ID = fmt.Sprintf("legacy-%x", suite.ID)
		program.Listener.Connection = domain.Connection{
			Protocol: "trojan", Host: "127.0.0.1", Port: socket.Addr().(*net.TCPAddr).Port,
			Password: "fixture-only", TLS: &domain.TLSOptions{Enabled: true},
		}
		program.Listener.TLSMinVersion, program.Listener.TLSMaxVersion = "1.2", "1.2"
		program.Listener.TLSCipherSuites = []string{suite.Name}
		program.Listener.TLSRejectUnknownSNI = true
		program.Listener.TLSSessionResumption = len(suites)%2 == 0
		cert, key := rsaCert, rsaPEM
		if strings.Contains(suite.Name, "ECDSA") {
			cert, key = ecCert, ecPEM
		}
		program.TLS = &domain.ServerTLSOptions{CertificatePath: "cert.pem", KeyPath: "key.pem", CertificatePEM: cert, PrivateKeyPEM: key}
		ir.Programs = append(ir.Programs, program)
	}
	if len(suites) < 2 {
		t.Fatal("expected multiple legacy suites")
	}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	addresses := make([]string, len(sockets))
	for i, socket := range sockets {
		addresses[i] = socket.Addr().String()
		socket.Close()
	}
	startManagedServerProcess(t, binary, artifacts, addresses[0])
	for _, sni := range []string{"unmatched.example", ""} {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp4", addresses[0], &tls.Config{
			InsecureSkipVerify: true, ServerName: sni,
			MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12, CipherSuites: []uint16{suites[0].ID},
		})
		if err == nil {
			conn.Close()
			t.Fatalf("Xray accepted unexpected SNI %q", sni)
		}
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			t.Fatalf("Xray timed out instead of rejecting SNI %q: %v", sni, err)
		}
	}

	for i, suite := range suites {
		t.Run(suite.Name, func(t *testing.T) {
			config := &tls.Config{
				RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12,
				CipherSuites: []uint16{suite.ID}, ClientSessionCache: tls.NewLRUClientSessionCache(1),
			}
			for attempt := range 2 {
				conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp4", addresses[i], config)
				if err != nil {
					t.Fatal(err)
				}
				state := conn.ConnectionState()
				conn.Close()
				if state.CipherSuite != suite.ID {
					t.Fatalf("negotiated %s, want %s", tls.CipherSuiteName(state.CipherSuite), suite.Name)
				}
				wantResume := attempt == 1 && ir.Programs[i].Listener.TLSSessionResumption
				if state.DidResume != wantResume {
					t.Fatalf("handshake %d resumed=%t, want %t", attempt+1, state.DidResume, wantResume)
				}
			}
		})
	}
}

func TestNativeXrayConnectorTLSSessionResumption(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID != render.ServerAdapterManagedXray {
			continue
		}
		for _, version := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
			t.Run(target.Version+"/"+tls.VersionName(version), func(t *testing.T) {
				testNativeConnectorTLS(t, target, version)
			})
		}
	}
}

func TestNativeSingBoxConnectorTLSCA(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID != render.ServerAdapterManagedSingBox {
			continue
		}
		for _, version := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
			t.Run(target.Version+"/"+tls.VersionName(version), func(t *testing.T) {
				testNativeConnectorTLS(t, target, version)
			})
		}
	}
}

func testNativeConnectorTLS(t *testing.T, target nativeTarget, version uint16) {
	t.Helper()
	binary := target.binary(t)
	resumed := make(chan bool, 2)
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		conn, buffered, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(time.Second))
		buffered.WriteString("HTTP/1.1 200 OK\r\n\r\n")
		buffered.Flush()
		data := make([]byte, 4)
		if _, err := io.ReadFull(buffered, data); err != nil {
			t.Error(err)
			return
		}
		if _, err := conn.Write(data); err != nil {
			t.Error(err)
			return
		}
		resumed <- r.TLS.DidResume
	}))
	caPEM, certificate := listenerCertificate(t, x509.ExtKeyUsageServerAuth, "localhost")
	unrelatedCA, _ := listenerClientCertificate(t)
	upstream.TLS = &tls.Config{MinVersion: version, MaxVersion: version, Certificates: []tls.Certificate{certificate}}
	upstream.StartTLS()
	defer upstream.Close()
	port := upstream.Listener.Addr().(*net.TCPAddr).Port
	ir := serverIR(target.AdapterID, target.Version)
	base := ir.Programs[0]
	base.Egress = nil
	ir.Programs = nil
	var listeners []net.Listener
	type scenario struct {
		enabled       bool
		serverName    string
		ca            string
		port, timeout int
		tlsVersion    string
	}
	matchingVersion, incompatibleVersion := "1.2", "1.3"
	if version == tls.VersionTLS13 {
		matchingVersion, incompatibleVersion = incompatibleVersion, matchingVersion
	}
	scenarios := []scenario{
		{true, "localhost", caPEM, port, 0, matchingVersion},
		{false, "localhost", caPEM, port, 0, matchingVersion},
		{true, "wrong.example", caPEM, port, 0, matchingVersion},
		{true, "localhost", unrelatedCA, port, 0, matchingVersion},
		{false, "localhost", caPEM, port, 0, incompatibleVersion},
	}
	if target.AdapterID == render.ServerAdapterManagedSingBox {
		stalled, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer stalled.Close()
		go func() {
			conn, err := stalled.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(4 * time.Second))
			io.Copy(io.Discard, conn)
		}()
		scenarios = append(scenarios, scenario{false, "localhost", caPEM, stalled.Addr().(*net.TCPAddr).Port, 1, matchingVersion})
	}
	for index, scenario := range scenarios {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		listeners = append(listeners, listener)
		program := base
		program.Listener.ID = fmt.Sprintf("entry-resume-%d", index)
		program.Listener.Connection.Port = listener.Addr().(*net.TCPAddr).Port
		program.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
		program.Connectors = []domain.ServerConnector{{
			ID: "https-proxy", TLSSessionResumption: scenario.enabled && target.AdapterID == render.ServerAdapterManagedXray, TLSCAPEM: scenario.ca, TLSHandshakeTimeoutSeconds: scenario.timeout, TLSMinVersion: scenario.tlsVersion, TLSMaxVersion: scenario.tlsVersion,
			Connection: domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: scenario.port, TLS: &domain.TLSOptions{Enabled: true, ServerName: scenario.serverName}},
		}}
		program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "https-proxy"}
		if len(program.Principals) > 0 {
			program.Principals[0].Action = program.DefaultAction
		}
		ir.Programs = append(ir.Programs, program)
	}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	addresses := make([]string, len(listeners))
	for i, listener := range listeners {
		addresses[i] = listener.Addr().String()
		listener.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	startManagedServerProcess(t, binary, artifacts, addresses[0])
	for i, inbound := range addresses {
		enabled := ir.Programs[i].Connectors[0].TLSSessionResumption
		dialer, err := proxy.SOCKS5("tcp", inbound, &proxy.Auth{User: "test-user", Password: "synthetic-only"}, &net.Dialer{Timeout: time.Second})
		if err != nil {
			t.Fatal(err)
		}
		if timeout := scenarios[i].timeout; timeout != 0 {
			start := time.Now()
			flow, err := dialer.Dial("tcp", "127.0.0.1:9999")
			if err == nil {
				flow.SetDeadline(start.Add(3 * time.Second))
				var reply [1]byte
				_, err = flow.Read(reply[:])
				flow.Close()
			}
			elapsed := time.Since(start)
			var timeoutError net.Error
			if err == nil || (errors.As(err, &timeoutError) && timeoutError.Timeout()) ||
				elapsed < time.Duration(timeout)*time.Second || elapsed > 3*time.Second {
				t.Fatalf("stalled TLS connector ended after %v: %v", elapsed, err)
			}
			continue
		}
		if connector := ir.Programs[i].Connectors[0]; connector.Connection.TLS.ServerName != "localhost" || connector.TLSCAPEM != caPEM || connector.TLSMinVersion != matchingVersion {
			conn, err := dialer.Dial("tcp", "127.0.0.1:9999")
			if err == nil {
				conn.SetDeadline(time.Now().Add(time.Second))
				if _, err = io.WriteString(conn, "echo"); err == nil {
					var reply [4]byte
					_, err = io.ReadFull(conn, reply[:])
				}
				conn.Close()
			}
			if err == nil {
				t.Fatal("connector accepted incompatible TLS settings")
			}
			select {
			case <-resumed:
				t.Fatal("connection reached the upstream despite incompatible TLS settings")
			default:
			}
			continue
		}
		for attempt := range 2 {
			conn, err := dialer.Dial("tcp", "127.0.0.1:9999")
			if err != nil {
				t.Fatal(err)
			}
			conn.SetDeadline(time.Now().Add(time.Second))
			_, err = io.WriteString(conn, "echo")
			if err == nil {
				var reply [4]byte
				_, err = io.ReadFull(conn, reply[:])
				if err == nil && string(reply[:]) != "echo" {
					err = fmt.Errorf("unexpected relay response %q", reply)
				}
			}
			conn.Close()
			if err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-resumed:
				if want := enabled && attempt == 1; got != want {
					t.Fatalf("outbound TLS handshake %d resumed=%t, want %t", attempt+1, got, want)
				}
			case <-ctx.Done():
				t.Fatal("upstream saw no valid TLS tunnel")
			}
		}
	}
}

func TestConnectorRejectsInvalidTLSCA(t *testing.T) {
	ca, _ := listenerClientCertificate(t)
	leaf, key := serverCertificate(t)
	for _, scenario := range []struct {
		name, adapter, bundle string
		tls                   bool
		want                  string
	}{
		{"private key", render.ServerAdapterManagedXray, ca + key, true, "only PEM certificates"},
		{"leaf", render.ServerAdapterManagedXray, leaf, true, "invalid CA certificate"},
		{"plain TCP", render.ServerAdapterManagedXray, ca, false, "ordinary TCP TLS"},
		{"sing-box session resumption", render.ServerAdapterManagedSingBox, ca, true, "require a supported managed core"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			version := render.ManagedXrayVersion
			if scenario.adapter == render.ServerAdapterManagedSingBox {
				version = render.ManagedSingBoxVersion
			}
			ir := serverIR(scenario.adapter, version)
			program := &ir.Programs[0]
			program.Egress = nil
			var security *domain.TLSOptions
			if scenario.tls {
				security = &domain.TLSOptions{Enabled: true}
			}
			program.Connectors = []domain.ServerConnector{{
				ID: "upstream", TLSCAPEM: scenario.bundle, TLSSessionResumption: scenario.adapter == render.ServerAdapterManagedSingBox,
				Connection: domain.Connection{Protocol: "http", Host: "upstream.example", Port: 443,
					TLS: security},
			}}
			program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "upstream"}
			if _, err := renderNativeServer(ir); err == nil || !strings.Contains(err.Error(), scenario.want) {
				t.Fatalf("expected %q, got %v", scenario.want, err)
			}
		})
	}
}

func listenerClientCertificate(t *testing.T) (string, tls.Certificate) {
	t.Helper()
	return listenerCertificate(t, x509.ExtKeyUsageClientAuth)
}

func listenerCertificate(t *testing.T, usage x509.ExtKeyUsage, names ...string) (string, tls.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, caKey.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	client := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}, DNSNames: names}
	clientDER, err := x509.CreateCertificate(rand.Reader, client, ca, clientKey.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})), tls.Certificate{
		Certificate: [][]byte{clientDER}, PrivateKey: clientKey,
	}
}

func TestListenerClientCABundleValidation(t *testing.T) {
	ca, _ := listenerClientCertificate(t)
	leaf, key := serverCertificate(t)
	target := domain.CoreInstance{AdapterID: render.ServerAdapterManagedSingBox}
	endpoint := domain.ManagedEndpoint{
		Connection:     domain.Connection{Protocol: "trojan", TLS: &domain.TLSOptions{Enabled: true}},
		TLSClientCAPEM: ca,
	}
	if err := render.ValidateListenerNetworkOptions(endpoint, target); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{leaf, ca + key, "-----BEGIN CERTIFICATE-----\n" + key + ca} {
		endpoint.TLSClientCAPEM = invalid
		if err := render.ValidateListenerNetworkOptions(endpoint, target); err == nil {
			t.Fatal("invalid CA bundle was accepted")
		}
	}
}

func TestListenerRejectsMalformedECHKeyRecords(t *testing.T) {
	for _, adapter := range []string{render.ServerAdapterManagedXray, render.ServerAdapterManagedSingBox} {
		t.Run(adapter, func(t *testing.T) {
			instance := domain.CoreInstance{AdapterID: adapter}
			endpoint := domain.ManagedEndpoint{Connection: domain.Connection{
				Protocol: "trojan", TLS: &domain.TLSOptions{Enabled: true},
			}}
			for _, data := range [][]byte{
				{0},                   // Incomplete key length.
				{0, 2, 1},             // Incomplete key.
				{0, 1, 1, 0, 0},       // Empty ECHConfig.
				{0, 1, 1, 0, 1, 1, 0}, // Trailing partial record.
			} {
				endpoint.TLSECHKeyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "ECH KEYS", Bytes: data}))
				if err := render.ValidateListenerNetworkOptions(endpoint, instance); err == nil {
					t.Fatal("accepted malformed ECH key record")
				}
			}
		})
	}
}

func TestListenerXraySocketOptionValidation(t *testing.T) {
	xray := domain.CoreInstance{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	singBox := domain.CoreInstance{AdapterID: render.ServerAdapterManagedSingBox}
	endpoint := domain.ManagedEndpoint{Connection: domain.Connection{Protocol: "trojan"}}
	endpoint.TCP = &domain.ListenerTCPOptions{Congestion: "reno", MaxSegmentSize: 1200, UserTimeoutMillis: 10000}
	if err := render.ValidateListenerNetworkOptions(endpoint, xray); err != nil {
		t.Fatal(err)
	}
	if err := render.ValidateListenerNetworkOptions(endpoint, singBox); err == nil {
		t.Fatal("sing-box accepted Xray-only TCP options")
	}
	endpoint.TCP = &domain.ListenerTCPOptions{WindowClamp: 65536}
	if err := render.ValidateListenerNetworkOptions(endpoint, xray); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []domain.ListenerTCPOptions{
		{Congestion: "not valid"}, {MaxSegmentSize: 87}, {MaxSegmentSize: 32768}, {UserTimeoutMillis: -1}, {WindowClamp: -1},
	} {
		endpoint.TCP = &invalid
		if err := render.ValidateListenerNetworkOptions(endpoint, xray); err == nil {
			t.Errorf("accepted invalid TCP options: %+v", invalid)
		}
	}
}

func TestNativeXrayAppliesListenerSocketOptions(t *testing.T) {
	testNativeDialSocketOptions(t, render.ServerAdapterManagedXray, "", false, false, "")
}

func TestNativeXrayDisablesListenerKeepAlive(t *testing.T) {
	testNativeDialSocketOptions(t, render.ServerAdapterManagedXray, "", false, true, "")
}

func TestNativeXrayDisablesConnectorKeepAlive(t *testing.T) {
	testNativeDialSocketOptions(t, render.ServerAdapterManagedXray, "127.0.0.2", false, true, "")
}

func TestNativeXrayAppliesConnectorSocketOptions(t *testing.T) {
	testNativeDialSocketOptions(t, render.ServerAdapterManagedXray, "127.0.0.2", false, false, "")
}

func TestNativeXrayBindsIPv6ConnectorSourceAddress(t *testing.T) {
	testNativeDialSocketOptions(t, render.ServerAdapterManagedXray, "::1", false, false, "")
}

func TestNativeSingBoxBindsConnectorSourceAddress(t *testing.T) {
	for _, address := range []string{"127.0.0.2", "::1"} {
		t.Run(address, func(t *testing.T) {
			t.Run("literal", func(t *testing.T) {
				testNativeDialSocketOptions(t, render.ServerAdapterManagedSingBox, address, false, false, "")
			})
			t.Run("hostname", func(t *testing.T) {
				testNativeDialSocketOptions(t, render.ServerAdapterManagedSingBox, address, true, false, "")
			})
		})
	}
}

func TestNativeSingBoxBindsListenerInterface(t *testing.T) {
	device, _ := localInterfaceAddress(t)
	testNativeDialSocketOptions(t, render.ServerAdapterManagedSingBox, "", false, false, device)
}

func TestNativeSingBoxUnavailableListenerInterfaceFailsClosed(t *testing.T) {
	_, address := localInterfaceAddress(t)
	const missingInterface = "rw-missing0"
	if _, err := net.InterfaceByName(missingInterface); err == nil {
		t.Fatal("fixture interface already exists")
	}
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID != render.ServerAdapterManagedSingBox {
			continue
		}
		t.Run(target.Version, func(t *testing.T) {
			executable := target.binary(t)
			reservation, err := net.Listen("tcp4", net.JoinHostPort(address, "0"))
			if err != nil {
				t.Fatal(err)
			}
			defer reservation.Close()
			ir := serverIR(target.AdapterID, target.Version)
			listener := &ir.Programs[0].Listener
			listener.Connection.Host = address
			listener.Connection.Port = reservation.Addr().(*net.TCPAddr).Port
			listener.ListenInterface = missingInterface
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			reservation.Close()
			waitDone, logs := startManagedServerExpectFailure(t, executable, t.TempDir(), artifacts)
			select {
			case err := <-waitDone:
				var exit *exec.ExitError
				if !errors.As(err, &exit) || !strings.Contains(logs.String(), "no such network interface") {
					t.Fatalf("expected startup failure for a missing interface: %v\n%s", err, logs.String())
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("expected startup failure for a missing interface:\n%s", logs.String())
			}
		})
	}
}

func TestNativeSingBoxListenerKeepaliveAndFastOpen(t *testing.T) {
	t.Run("configured timers", func(t *testing.T) {
		testNativeDialSocketOptions(t, render.ServerAdapterManagedSingBox, "", false, false, "")
	})
	t.Run("disabled keepalive", func(t *testing.T) {
		testNativeDialSocketOptions(t, render.ServerAdapterManagedSingBox, "", false, true, "")
	})
}

func TestNativeSingBoxDisablesConnectorKeepalive(t *testing.T) {
	testNativeDialSocketOptions(t, render.ServerAdapterManagedSingBox, "127.0.0.2", false, true, "")
}

func TestNativeSingBoxBindsConnectorInterface(t *testing.T) {
	device, address := localInterfaceAddress(t)
	testNativeDialSocketOptions(t, render.ServerAdapterManagedSingBox, address, false, false, device)
}

func TestNativeSingBoxUnavailableConnectorInterfaceFailsClosed(t *testing.T) {
	_, address := localInterfaceAddress(t)
	testNativeDialSocketOptions(t, render.ServerAdapterManagedSingBox, address, false, false, "rw-missing0")
}

func localInterfaceAddress(t *testing.T) (string, string) {
	t.Helper()
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, device := range interfaces {
		if device.Flags&net.FlagUp == 0 || device.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := device.Addrs()
		if err != nil {
			t.Fatal(err)
		}
		for _, address := range addresses {
			ip, _, err := net.ParseCIDR(address.String())
			if err == nil && ip.To4() != nil && ip.IsGlobalUnicast() {
				return device.Name, ip.String()
			}
		}
	}
	t.Skip("non-loopback IPv4 interface required")
	return "", ""
}

func testNativeDialSocketOptions(t *testing.T, adapter, sourceAddress string, hostname, disableKeepAlive bool, bindInterface string) {
	t.Helper()
	outbound := sourceAddress != ""
	xray := adapter == render.ServerAdapterManagedXray
	ipv6 := sourceAddress == "::1"
	tracer, err := exec.LookPath("strace")
	if err != nil {
		t.Skip("strace is required to observe Linux TCP socket options")
	}
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID != adapter {
			continue
		}
		t.Run(target.Version, func(t *testing.T) {
			executable := target.binary(t)
			listenHost := "127.0.0.1"
			if !outbound && bindInterface != "" {
				_, listenHost = localInterfaceAddress(t)
			}
			listener, err := net.Listen("tcp4", net.JoinHostPort(listenHost, "0"))
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			address := listener.Addr().String()
			ir := serverIR(target.AdapterID, target.Version)
			program := &ir.Programs[0]
			program.Egress = nil
			program.Listener.Connection.Host = listenHost
			program.Listener.Connection.Port = listener.Addr().(*net.TCPAddr).Port
			options := &domain.ListenerTCPOptions{Congestion: "reno", MaxSegmentSize: 1200, WindowClamp: 65536, UserTimeoutMillis: 10000}
			source := make(chan net.TCPAddr, 1)
			if outbound {
				fastOpen := true
				options.FastOpen = &fastOpen
				options.DisableKeepAlive = disableKeepAlive
				if !disableKeepAlive {
					options.KeepAliveIdleSeconds = 67
					options.KeepAliveIntervalSeconds = 23
				}
				relayNetwork, relayAddress := "tcp4", "127.0.0.1"
				if ipv6 {
					relayNetwork, relayAddress = "tcp6", "::1"
				}
				if bindInterface != "" {
					relayAddress = sourceAddress
				}
				relay, err := net.Listen(relayNetwork, net.JoinHostPort(relayAddress, "0"))
				if err != nil {
					t.Fatal(err)
				}
				defer relay.Close()
				if hostname {
					relayAddress = "localhost"
				}
				program.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32", "::1/128"}}
				program.Connectors = []domain.ServerConnector{{
					ID: "relay", TCP: options, SourceAddress: sourceAddress, BindInterface: bindInterface, Connection: domain.Connection{
						Host: relayAddress, Port: relay.Addr().(*net.TCPAddr).Port, Protocol: "socks",
					},
				}}
				if !xray {
					program.Connectors[0].ConnectTimeoutSeconds = 2
					program.Connectors[0].TCP = &domain.ListenerTCPOptions{FastOpen: &fastOpen, KeepAliveIdleSeconds: 67, KeepAliveIntervalSeconds: 23}
					if disableKeepAlive {
						program.Connectors[0].TCP = &domain.ListenerTCPOptions{FastOpen: &fastOpen, DisableKeepAlive: true}
					}
				}
				program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "relay"}
				if len(program.Principals) > 0 {
					program.Principals[0].Action = program.DefaultAction
				}
				go serveSocketOptionsSOCKSEcho(relay, source)
			} else {
				if !xray {
					options = &domain.ListenerTCPOptions{}
				}
				fastOpen := true
				options.FastOpen = &fastOpen
				if !disableKeepAlive {
					options.KeepAliveIdleSeconds = 67
					options.KeepAliveIntervalSeconds = 23
				}
				options.DisableKeepAlive = disableKeepAlive
				program.Listener.TCP = options
				program.Listener.ListenInterface = bindInterface
			}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			listener.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			startManagedServerWithCommand(t, executable, dir, artifacts, address, false,
				tracer, "-f", "-yy", "--kill-on-exit", "-e", "signal=none", "-e", "trace=setsockopt,bind", "-o", filepath.Join(dir, "socket.trace"))

			conn, err := net.DialTimeout("tcp4", address, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(time.Second))
			if _, err := conn.Write([]byte{5, 1, 2}); err != nil {
				t.Fatal(err)
			}
			var greeting [2]byte
			if _, err := io.ReadFull(conn, greeting[:]); err != nil || greeting != [2]byte{5, 2} {
				t.Fatalf("unexpected SOCKS negotiation: %v %v", greeting, err)
			}
			var peer net.TCPAddr
			if outbound {
				dialer, err := proxy.SOCKS5("tcp", address, &proxy.Auth{User: "test-user", Password: "synthetic-only"}, &net.Dialer{Timeout: time.Second})
				if err != nil {
					t.Fatal(err)
				}
				flow, err := dialer.Dial("tcp", "127.0.0.1:9999")
				if bindInterface == "rw-missing0" {
					if err == nil {
						_ = flow.SetDeadline(time.Now().Add(time.Second))
						_, _ = flow.Write([]byte("echo"))
						var echo [4]byte
						_, err = io.ReadFull(flow, echo[:])
						_ = flow.Close()
						if err == nil {
							t.Fatal("unavailable interface fell back to an unbound connection")
						}
					}
					select {
					case peer := <-source:
						t.Fatalf("unavailable interface connected to the relay from %s", peer.IP)
					default:
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				defer flow.Close()
				_ = flow.SetDeadline(time.Now().Add(time.Second))
				if _, err := flow.Write([]byte("echo")); err != nil {
					t.Fatal(err)
				}
				var response [4]byte
				if _, err := io.ReadFull(flow, response[:]); err != nil || string(response[:]) != "echo" {
					t.Fatalf("connector did not relay bytes: %q %v", response, err)
				}
				select {
				case peer = <-source:
					if peer.IP.String() != sourceAddress {
						t.Fatalf("outbound source address = %s, want %s", peer.IP, sourceAddress)
					}
				case <-ctx.Done():
					t.Fatal("outbound peer did not record the source address")
				}
			}
			trace, err := os.ReadFile(filepath.Join(dir, "socket.trace"))
			if err != nil {
				t.Fatal(err)
			}
			if bindInterface != "" {
				device, err := net.InterfaceByName(bindInterface)
				if err != nil {
					t.Fatal(err)
				}
				index := fmt.Sprintf("SO_BINDTOIFINDEX, [%d]", device.Index)
				bound := false
				for _, line := range strings.Split(string(trace), "\n") {
					if (strings.Contains(line, index) || strings.Contains(line, fmt.Sprintf("SO_BINDTODEVICE, %q", bindInterface))) &&
						strings.HasSuffix(strings.TrimSpace(line), "= 0") {
						bound = true
						break
					}
				}
				if !bound {
					t.Fatalf("expected interface socket binding:\n%s", trace)
				}
			}
			if ipv6 {
				bound := false
				for _, line := range strings.Split(string(trace), "\n") {
					if strings.Contains(line, "bind(") && strings.Contains(line, "sin6_port=htons(0)") &&
						strings.Contains(line, `inet_pton(AF_INET6, "::1"`) && strings.HasSuffix(strings.TrimSpace(line), "= 0") {
						bound = true
						break
					}
				}
				if !bound {
					t.Fatalf("IPv6 relay worked without an observed explicit source bind:\n%s", trace)
				}
			}
			expectedOptions := []string{}
			if xray {
				expectedOptions = append(expectedOptions, "TCP_CONGESTION", "TCP_MAXSEG, [1200]")
			}
			if xray && options.WindowClamp != 0 {
				expectedOptions = append(expectedOptions, "TCP_WINDOW_CLAMP, [65536]")
			}
			if xray && options.UserTimeoutMillis != 0 {
				expectedOptions = append(expectedOptions, "TCP_USER_TIMEOUT, [10000]")
			}
			if outbound {
				expectedOptions = append(expectedOptions, "TCP_FASTOPEN_CONNECT, [1]")
				if !disableKeepAlive {
					expectedOptions = append(expectedOptions, "TCP_KEEPIDLE, [67]", "TCP_KEEPINTVL, [23]")
				}
				if !ipv6 {
					enabled := false
					for _, line := range strings.Split(string(trace), "\n") {
						if strings.Contains(line, "TCP:["+peer.String()+"->") &&
							strings.Contains(line, "SO_KEEPALIVE, [1]") &&
							strings.HasSuffix(strings.TrimSpace(line), "= 0") {
							enabled = true
							break
						}
					}
					if enabled == disableKeepAlive {
						t.Fatalf("SO_KEEPALIVE enabled = %t, want %t on the actual relay socket:\n%s", enabled, !disableKeepAlive, trace)
					}
				}
			}
			if !outbound {
				expectedOptions = append(expectedOptions, "TCP_FASTOPEN,")
				if xray && disableKeepAlive {
					expectedOptions = append(expectedOptions, "SO_KEEPALIVE, [0]")
				}
			}
			if !outbound {
				socket := "TCP:[" + conn.RemoteAddr().String() + "->" + conn.LocalAddr().String() + "]"
				options := []string{"SO_KEEPALIVE, [1]", "TCP_KEEPIDLE, [67]", "TCP_KEEPINTVL, [23]"}
				for _, option := range options {
					applied := successfulTracedSocketOption(string(trace), socket, option)
					want := !disableKeepAlive
					if applied != want {
						t.Fatalf("accepted socket %s: %s applied = %t, want %t:\n%s", socket, option, applied, want, trace)
					}
				}
			}
			for _, option := range expectedOptions {
				applied := false
				for _, line := range strings.Split(string(trace), "\n") {
					if option == "TCP_CONGESTION" && !(strings.Contains(line, `"reno"`) ||
						strings.Contains(line, fmt.Sprintf("[%d]", binary.NativeEndian.Uint32([]byte("reno"))))) {
						continue
					}
					if option == "TCP_FASTOPEN," && strings.Contains(line, "TCP_FASTOPEN, [0]") {
						continue
					}
					if strings.Contains(line, option) && strings.HasSuffix(strings.TrimSpace(line), "= 0") {
						applied = true
						break
					}
				}
				if !applied {
					t.Errorf("missing successful setsockopt for %s in:\n%s", option, trace)
				}
			}
		})
	}
}

func TestNativeXrayIPv6OnlyListener(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID != render.ServerAdapterManagedXray {
			continue
		}
		t.Run(target.Version, func(t *testing.T) {
			binary := target.binary(t)
			const ipv6User, ipv6Password = "ipv6-only", "fixture-ipv6-password"
			const ipv4User, ipv4Password = "ipv4-only", "fixture-ipv4-password"
			socket, err := net.Listen("tcp6", "[::]:0")
			if err != nil {
				t.Skipf("IPv6 socket unavailable: %v", err)
			}
			defer socket.Close()
			port := socket.Addr().(*net.TCPAddr).Port
			ir := serverIR(target.AdapterID, target.Version)
			base := ir.Programs[0]
			base.Egress = nil
			base.Listener.Connection.Host = "::"
			base.Listener.Connection.Port = port
			base.Listener.IPv6Only = true
			setTestListenerPrincipal(&base, domain.PrincipalCredential{Username: ipv6User, Password: ipv6Password})
			ir.Programs[0] = base
			ipv4Program := base
			ipv4Program.Listener.ID = "ipv4"
			ipv4Program.Listener.IPv6Only = false
			ipv4Program.Listener.Connection.Host = "127.0.0.1"
			setTestListenerPrincipal(&ipv4Program, domain.PrincipalCredential{Username: ipv4User, Password: ipv4Password})
			ir.Programs = append(ir.Programs, ipv4Program)
			shared, err := renderNativeServer(ir)
			if err != nil {
				t.Fatalf("valid same-port IPv4 and IPv6-only bindings: %v", err)
			}
			ir.Programs[0].Listener.IPv6Only = false
			if _, err := renderNativeServer(ir); err == nil {
				t.Fatal("dual-stack wildcard overlapped IPv4 without rejection")
			}
			ir.Programs = []domain.ServerProgram{base}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			socket.Close()
			for _, scenario := range []struct {
				name      string
				artifacts []domain.Artifact
				shared    bool
			}{
				{"ipv6-only", artifacts, false},
				{"shared-port", shared, true},
			} {
				t.Run(scenario.name, func(t *testing.T) {
					listenCheck := fmt.Sprintf("[::1]:%d", port)
					if scenario.shared {
						listenCheck = fmt.Sprintf("127.0.0.1:%d", port)
					}
					startManagedServerProcess(t, binary, scenario.artifacts, listenCheck)
					probe := func(network, address, username string) {
						t.Helper()
						conn, err := net.DialTimeout(network, address, time.Second)
						if err != nil {
							t.Fatalf("Xray listener dial failed at %s: %v", address, err)
						}
						defer conn.Close()
						conn.SetDeadline(time.Now().Add(time.Second))
						if _, err := conn.Write([]byte{5, 2, 0, 2}); err != nil {
							t.Fatal(err)
						}
						var greeting [2]byte
						if _, err := io.ReadFull(conn, greeting[:]); err != nil || greeting != [2]byte{5, 2} {
							t.Fatalf("unexpected SOCKS method for %s: %v, %v", address, greeting, err)
						}
						password := ipv6Password
						if username == ipv4User {
							password = ipv4Password
						}
						auth := append([]byte{1, byte(len(username))}, username...)
						auth = append(auth, byte(len(password)))
						auth = append(auth, password...)
						if _, err := conn.Write(auth); err != nil {
							t.Fatal(err)
						}
						if _, err := io.ReadFull(conn, greeting[:]); err != nil || greeting != [2]byte{1, 0} {
							t.Fatalf("SOCKS listener did not accept its own credentials at %s: %v, %v", address, greeting, err)
						}
					}
					probe("tcp6", fmt.Sprintf("[::1]:%d", port), ipv6User)
					ipv4 := fmt.Sprintf("127.0.0.1:%d", port)
					if scenario.shared {
						probe("tcp4", ipv4, ipv4User)
					} else if conn, err := net.DialTimeout("tcp4", ipv4, time.Second); err == nil {
						conn.Close()
						t.Fatal("IPv6-only listener accepted IPv4")
					}
				})
			}
		})
	}
}

func successfulTracedSocketOption(trace, socket, option string) bool {
	lines := strings.Split(trace, "\n")
	for index, line := range lines {
		if !strings.Contains(line, socket) || !strings.Contains(line, option) {
			continue
		}
		if strings.HasSuffix(strings.TrimSpace(line), "= 0") {
			return true
		}
		if !strings.Contains(line, "<unfinished ...>") {
			continue
		}
		pid, _, _ := strings.Cut(strings.TrimSpace(line), " ")
		for _, resumed := range lines[index+1:] {
			resumed = strings.TrimSpace(resumed)
			if !strings.HasPrefix(resumed, pid+" ") {
				continue
			}
			if strings.Contains(resumed, "<... setsockopt resumed>)") {
				return strings.HasSuffix(resumed, "= 0")
			}
		}
	}
	return false
}

func TestNativeSingBoxListenerMultiplex(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID != render.ServerAdapterManagedSingBox {
			continue
		}
		t.Run(target.Version, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			base := ir.Programs[0]
			base.Egress = nil
			ir.Programs = nil
			for i, protocol := range []string{"vless", "vmess", "trojan", "shadowsocks"} {
				program := base
				program.Listener.ID = protocol
				program.Listener.Connection = domain.Connection{Protocol: protocol, Host: "127.0.0.1", Port: 18510 + i}
				switch protocol {
				case "vless", "vmess":
					setTestListenerPrincipal(&program, domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"})
				case "shadowsocks":
					program.Listener.Authentication = "principals"
					program.Listener.Connection.Method = "2022-blake3-aes-128-gcm"
					program.Listener.Connection.Password = base64.StdEncoding.EncodeToString([]byte("fixture-server12"))
					program.Principals = []domain.ServerPrincipal{{SubjectID: "fixture-subject", AccountID: "fixture-account", RouteID: "fixture-route", CredentialVersion: "v1", PolicyRevision: "policy-1", CycleID: "cycle-1",
						Credential: domain.PrincipalCredential{Password: base64.StdEncoding.EncodeToString([]byte("fixture-user-key"))}, Action: domain.ActionRef{Kind: "direct"}}}
				case "trojan":
					setTestListenerPrincipal(&program, domain.PrincipalCredential{Password: "fixture-only"})
				}
				if protocol == "trojan" {
					cert, key := serverCertificate(t)
					program.Listener.Connection.TLS = &domain.TLSOptions{Enabled: true}
					program.TLS = &domain.ServerTLSOptions{CertificatePath: "cert.pem", KeyPath: "key.pem", CertificatePEM: cert, PrivateKeyPEM: key}
				}
				program.Listener.Multiplex = &domain.ListenerMultiplexOptions{
					Padding: true, Brutal: &domain.TCPBrutalOptions{UpMbps: 50, DownMbps: 100},
				}
				ir.Programs = append(ir.Programs, program)
			}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			content := artifacts[0].Content
			for _, field := range []string{`"multiplex": {`, `"padding": true`, `"up_mbps": 50`, `"down_mbps": 100`} {
				if strings.Count(content, field) != len(ir.Programs) {
					t.Fatalf("missing native multiplex option %s on some listeners", field)
				}
			}
			target.checkArtifacts(t, artifacts)
		})
	}
}

func serveSocketOptionsSOCKSEcho(listener net.Listener, source chan<- net.TCPAddr) {
	conn, err := listener.Accept()
	if err != nil {
		return
	}
	source <- *conn.RemoteAddr().(*net.TCPAddr)
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	var header [10]byte
	if _, err := io.ReadFull(conn, header[:2]); err != nil || header[0] != 5 || header[1] == 0 {
		return
	}
	if _, err := io.CopyN(io.Discard, conn, int64(header[1])); err != nil {
		return
	}
	if _, err := conn.Write([]byte{5, 0}); err != nil {
		return
	}
	if _, err := io.ReadFull(conn, header[:4]); err != nil || header[1] != 1 {
		return
	}
	var size int64
	switch header[3] {
	case 1:
		size = 4
	case 3:
		if _, err := io.ReadFull(conn, header[:1]); err != nil {
			return
		}
		size = int64(header[0])
	case 4:
		size = 16
	default:
		return
	}
	if _, err := io.CopyN(io.Discard, conn, size+2); err != nil {
		return
	}
	if _, err := conn.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0}); err != nil {
		return
	}
	_, _ = io.Copy(conn, conn)
}
