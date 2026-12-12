package render_test

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestNativeHTTPAndMixedProxies(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		t.Run(target.AdapterID+"/"+target.Version, func(t *testing.T) {
			protocol := "http"
			if target.AdapterID == render.ServerAdapterManagedSingBox {
				protocol = "mixed"
			}
			ir := serverIR(target.AdapterID, target.Version)
			p := &ir.Programs[0]
			p.Listener.Connection = domain.Connection{Protocol: protocol, Host: "127.0.0.1", Port: 17180, Username: "fixture", Password: "fixture-only"}
			p.Egress = []domain.Connection{{Protocol: "http", Host: "127.0.0.1", Port: 17181, Username: "outbound", Password: "fixture-only"}}
			setTestListenerPrincipal(p, domain.PrincipalCredential{Username: "fixture", Password: "fixture-only"})
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			target.checkArtifacts(t, artifacts)
		})
	}
}

func TestNativeXrayFreedomDomainStrategyUsesSelectedAddressFamily(t *testing.T) {
	target := nativeManagedServerTargets()[0]
	binary := target.binary(t)
	for _, scenario := range []struct {
		strategy string
		want     string
		wantType dnsmessage.Type
	}{
		{strategy: "UseIPv4", want: "ipv4", wantType: dnsmessage.TypeA},
		{strategy: "UseIPv6", want: "ipv6", wantType: dnsmessage.TypeAAAA},
	} {
		t.Run(scenario.strategy, func(t *testing.T) {
			origin4 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ipv4") }))
			defer origin4.Close()
			originPort := origin4.Listener.Addr().(*net.TCPAddr).Port
			listener6, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(originPort)))
			if err != nil {
				t.Fatalf("bind IPv6 loopback origin: %v", err)
			}
			origin6 := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ipv6") }))
			_ = origin6.Listener.Close()
			origin6.Listener = listener6
			origin6.Start()
			defer origin6.Close()

			queries := make(chan dnsmessage.Question, 16)
			dnsPort := serveXrayDNSFixture(t, "udp", func(wire []byte) []byte {
				var query dnsmessage.Message
				if err := query.Unpack(wire); err != nil || len(query.Questions) != 1 {
					return nil
				}
				question := query.Questions[0]
				if question.Name.String() == "family.strategy.test." {
					select {
					case queries <- question:
					default:
					}
				}
				query.Response, query.RecursionAvailable = true, true
				switch question.Type {
				case dnsmessage.TypeA:
					query.Answers = append(query.Answers, dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: question.Name, Class: question.Class, TTL: 60}, Body: &dnsmessage.AResource{A: [4]byte{127, 0, 0, 1}}})
				case dnsmessage.TypeAAAA:
					query.Answers = append(query.Answers, dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: question.Name, Class: question.Class, TTL: 60}, Body: &dnsmessage.AAAAResource{AAAA: [16]byte{15: 1}}})
				}
				response, _ := query.Pack()
				return response
			})
			reserved, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			listenPort := reserved.Addr().(*net.TCPAddr).Port
			_ = reserved.Close()
			ir := serverIR(target.AdapterID, target.Version)
			p := &ir.Programs[0]
			p.Egress = nil
			p.Listener.Connection = domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: listenPort, Username: "fixture", Password: "fixture-only"}
			p.DefaultAction = domain.ActionRef{Kind: "direct"}
			p.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32", "::1/128"}}
			p.Instance.DNSUpstream = domain.CoreDNSUpstream{Address: "127.0.0.1", Port: dnsPort}
			p.XrayFreedom = &domain.XrayFreedomOptions{DomainStrategy: scenario.strategy}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			listenAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(listenPort))
			startManagedServerProcess(t, binary, artifacts, listenAddr)
			proxyURL := &url.URL{Scheme: "http", Host: listenAddr, User: url.UserPassword("fixture", "fixture-only")}
			transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			response, err := client.Get("http://family.strategy.test:" + strconv.Itoa(originPort) + "/check")
			if err != nil {
				t.Fatalf("Xray did not complete the proxied request: %v", err)
			}
			body, err := io.ReadAll(response.Body)
			_ = response.Body.Close()
			if err != nil || response.StatusCode != http.StatusOK || string(body) != scenario.want {
				t.Fatalf("%s response = %d %q, want %q: %v", scenario.strategy, response.StatusCode, body, scenario.want, err)
			}
			select {
			case question := <-queries:
				if question.Type != scenario.wantType {
					t.Fatalf("%s queried DNS type %v, want %v", scenario.strategy, question.Type, scenario.wantType)
				}
			case <-ctx.Done():
				t.Fatalf("%s made no DNS query for the target", scenario.strategy)
			}
		})
	}
}

func TestEmptyMixedPrincipalListenerStaysClosed(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	ir.Programs[0].Listener.Connection = domain.Connection{Protocol: "mixed", Host: "127.0.0.1", Port: 17180}
	ir.Programs[0].Listener.Authentication = "principals"
	if _, err := render.DefaultServers().Render(ir); err == nil || !strings.Contains(err.Error(), "MANAGED_PRINCIPALS_REQUIRED") {
		t.Fatalf("empty principal listener must not accept anonymous connections: %v", err)
	}
}

func TestNativeHTTPSProxy(t *testing.T) {
	certificateServer := httptest.NewTLSServer(nil)
	defer certificateServer.Close()
	certificate := certificateServer.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range nativeManagedServerTargets() {
		t.Run(target.AdapterID, func(t *testing.T) {
			ir := serverIR(target.AdapterID, target.Version)
			p := &ir.Programs[0]
			p.Listener.Connection = domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: 17180, Username: "fixture", Password: "fixture-only", TLS: &domain.TLSOptions{Enabled: true}}
			p.Egress = []domain.Connection{{Protocol: "http", Host: "127.0.0.1", Port: 17181, Username: "outbound", Password: "fixture-only", TLS: &domain.TLSOptions{Enabled: true, ServerName: "proxy.example"}}}
			p.TLS = &domain.ServerTLSOptions{CertificatePath: "proxy.crt", KeyPath: "proxy.key",
				CertificatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]})),
				PrivateKeyPEM:  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			target.checkArtifacts(t, artifacts)
		})
	}
}

func TestXrayHTTPSProxyAuthenticatesLoopback(t *testing.T) {
	t.Run("standalone", func(t *testing.T) { testXrayHTTPSProxyAuthenticatesLoopback(t, false, false, false) })
	t.Run("via VLESS fallback on the same core", func(t *testing.T) { testXrayHTTPSProxyAuthenticatesLoopback(t, true, false, false) })
	t.Run("via IPv6-only VLESS fallback to IPv4", func(t *testing.T) { testXrayHTTPSProxyAuthenticatesLoopback(t, true, true, false) })
	t.Run("listener destination rule with per-user authentication", func(t *testing.T) {
		testXrayHTTPSProxyAuthenticatesLoopback(t, false, false, true)
	})
}

func TestXrayInverseCIDRRouteRulesApplyToLiveTraffic(t *testing.T) {
	for _, tc := range []struct {
		name          string
		match         domain.MatchExpression
		wantReachable bool
	}{
		{name: "outside excluded range is rejected", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "ip-cidr", Value: "192.0.2.0/24"}}}},
		{name: "inside excluded range is allowed", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "ip-cidr", Value: "127.0.0.0/8"}}}, wantReachable: true},
		{name: "outside excluded source range is rejected", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "source-ip-cidr", Value: "192.0.2.0/24"}}}},
		{name: "inside excluded source range is allowed", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "source-ip-cidr", Value: "127.0.0.0/8"}}}, wantReachable: true},
		{name: "outside excluded destination port is rejected", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "destination-port", Value: "1"}}}},
		{name: "excluded destination port is allowed", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "destination-port", Value: "origin-port"}}}, wantReachable: true},
		{name: "outside excluded source port is rejected", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "source-port", Value: "1"}}}},
		{name: "TCP complements to UDP", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "network", Value: "tcp"}}}, wantReachable: true},
		{name: "UDP complements to TCP", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "network", Value: "udp"}}}},
		{name: "IPv4 complements to IPv6", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "ip-version", Value: "4"}}}, wantReachable: true},
		{name: "IPv6 complements to IPv4", match: domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{{Op: "ip-version", Value: "6"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testHTTPSProxyAuthenticatesLoopback(t, nativeManagedServerTargets()[0], false, false, false, false, &tc.match, !tc.wantReachable)
		})
	}
}

func TestServerDomainKeywordRejectsMatchingHTTPSProxyTraffic(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		t.Run(target.AdapterID+"/"+target.Version, func(t *testing.T) {
			match := domain.MatchExpression{Op: "domain-keyword", Value: "localhost"}
			testHTTPSProxyAuthenticatesLoopback(t, target, false, false, false, false, &match, true)
		})
	}
}

func TestServerDomainRegexRejectsMatchingHTTPSProxyTraffic(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		t.Run(target.AdapterID+"/"+target.Version, func(t *testing.T) {
			match := domain.MatchExpression{Op: "domain-regex", Value: `^localhost$`}
			testHTTPSProxyAuthenticatesLoopback(t, target, false, false, false, false, &match, true)
		})
	}
}

func TestXraySameFieldCIDRIntersectionAppliesToLiveTraffic(t *testing.T) {
	match := domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
		{Op: "ip-cidr", Value: "127.0.0.0/8"},
		{Op: "ip-cidr", Value: "127.0.0.1/32"},
	}}
	testHTTPSProxyAuthenticatesLoopback(t, nativeManagedServerTargets()[0], false, false, false, false, &match, true)
}

func TestXraySameFieldPortIntersectionAppliesToLiveTraffic(t *testing.T) {
	match := domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
		{Op: "destination-port", Value: "1-65535"},
		{Op: "destination-port", Value: "origin-port"},
	}}
	testHTTPSProxyAuthenticatesLoopback(t, nativeManagedServerTargets()[0], false, false, false, false, &match, true)
}

func TestXraySameFieldSourceCIDRIntersectionAppliesToLiveTraffic(t *testing.T) {
	match := domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
		{Op: "source-ip-cidr", Value: "127.0.0.0/8"},
		{Op: "source-ip-cidr", Value: "127.0.0.1/32"},
	}}
	testHTTPSProxyAuthenticatesLoopback(t, nativeManagedServerTargets()[0], false, false, false, false, &match, true)
}

func TestSingBoxHTTPSProxyEnforcesListenerRulesForPrincipals(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID == render.ServerAdapterManagedSingBox {
			t.Run(target.Version, func(t *testing.T) {
				testHTTPSProxyAuthenticatesLoopback(t, target, false, false, false, true, nil, false)
			})
		}
	}
}

func testXrayHTTPSProxyAuthenticatesLoopback(t *testing.T, fallback, ipv6Only, listenerPolicy bool) {
	t.Helper()
	testHTTPSProxyAuthenticatesLoopback(t, nativeManagedServerTargets()[0], fallback, ipv6Only, listenerPolicy, false, nil, false)
}

func testHTTPSProxyAuthenticatesLoopback(t *testing.T, target nativeTarget, fallback, ipv6Only, listenerPolicy, secondListener bool, policyMatch *domain.MatchExpression, expectOriginBlocked bool) {
	t.Helper()
	binary := target.binary(t)
	var originRequests atomic.Int64
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		originRequests.Add(1)
		w.Write([]byte("https-proxy"))
	}))
	defer origin.Close()
	var blockedConnections atomic.Int64
	newBlockedBackend := func() *httptest.Server {
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
			if state == http.StateNew {
				blockedConnections.Add(1)
			}
		}
		server.StartTLS()
		t.Cleanup(server.Close)
		return server
	}
	blocked := newBlockedBackend()
	blockedRange := newBlockedBackend()
	blockedPort := blocked.Listener.Addr().(*net.TCPAddr).Port
	rangePort := blockedRange.Listener.Addr().(*net.TCPAddr).Port
	certificate := origin.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	network, bindHost, publicHost := "tcp4", "127.0.0.1", "127.0.0.1"
	if ipv6Only {
		network, bindHost, publicHost = "tcp6", "::", "::1"
	}
	reservation, err := net.Listen(network, net.JoinHostPort(bindHost, "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer reservation.Close()
	ir := serverIR(target.AdapterID, target.Version)
	p := &ir.Programs[0]
	p.Listener.Connection = domain.Connection{Protocol: "http", Host: bindHost, Port: reservation.Addr().(*net.TCPAddr).Port, TLS: &domain.TLSOptions{Enabled: true}}
	p.Listener.Authentication = "principals"
	p.Principals = []domain.ServerPrincipal{{SubjectID: "subject", AccountID: "account", RouteID: "route", CredentialVersion: "v1", PolicyRevision: "policy-1", CycleID: "cycle-1", Credential: domain.PrincipalCredential{Username: "fixture", Password: "fixture-only"}, Action: domain.ActionRef{Kind: "direct"}}}
	p.DefaultAction = domain.ActionRef{Kind: "reject"}
	if listenerPolicy {
		p.DefaultAction = domain.ActionRef{Kind: "direct"}
	}
	p.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32", "127.0.0.2/32", "::1/128"}}
	p.Rules = []domain.PolicyRule{{
		ID: "reject-destination-port", Match: domain.MatchExpression{Op: "destination-port", Value: fmt.Sprintf("%d,%d-%d", blockedPort, rangePort, rangePort)},
		Action: domain.ActionRef{Kind: "reject"},
	}}
	if policyMatch != nil {
		match := *policyMatch
		originPort := origin.Listener.Addr().(*net.TCPAddr).Port
		var replaceOriginPort func(*domain.MatchExpression)
		replaceOriginPort = func(expression *domain.MatchExpression) {
			if expression.Op == "destination-port" && expression.Value == "origin-port" {
				expression.Value = strconv.Itoa(originPort)
			}
			for index := range expression.Children {
				replaceOriginPort(&expression.Children[index])
			}
		}
		replaceOriginPort(&match)
		p.Rules = []domain.PolicyRule{{ID: "native-policy-match", Match: match, Action: domain.ActionRef{Kind: "reject"}}}
		p.DefaultAction = domain.ActionRef{Kind: "direct"}
	}
	if secondListener {
		originPort := origin.Listener.Addr().(*net.TCPAddr).Port
		originMatch := domain.MatchExpression{Op: "destination-port", Value: fmt.Sprintf("%d-%d", originPort, originPort)}
		// The exception must retain the user's direct exit even though the
		// listener action itself names a different outbound.
		p.Connectors = []domain.ServerConnector{{
			ID: "unused-by-principal", Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: blockedPort},
		}}
		p.Rules[0].Match = domain.MatchExpression{Op: "or", Children: []domain.MatchExpression{p.Rules[0].Match, originMatch}}
		p.Rules = append([]domain.PolicyRule{{
			ID: "allow-origin-first", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
				originMatch, {Op: "network", Value: "tcp"},
			}}, Action: domain.ActionRef{Kind: "forward", Ref: "unused-by-principal"},
		}}, p.Rules...)
	}
	p.Egress = nil
	p.TLS = &domain.ServerTLSOptions{CertificatePath: "proxy.crt", KeyPath: "proxy.key",
		CertificatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]})),
		PrivateKeyPEM:  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))}
	if fallback {
		backend, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.2", fmt.Sprint(p.Listener.Connection.Port)))
		if err != nil {
			t.Fatal(err)
		}
		defer backend.Close()
		proxy := *p
		proxy.Listener.ID = "http-fallback"
		proxy.Listener.Connection.TLS = nil
		proxy.Listener.Connection.Host = "127.0.0.2"
		proxy.Listener.Connection.Port = backend.Addr().(*net.TCPAddr).Port
		proxy.TLS = nil

		p.Listener.IPv6Only = ipv6Only
		p.Listener.Authentication = "principals"
		p.Listener.Connection.Protocol = "vless"
		p.Listener.Connection.UUID = ""
		p.Principals = []domain.ServerPrincipal{{SubjectID: "fallback-subject", AccountID: "fallback-account", RouteID: "fallback-route", CredentialVersion: "v1", PolicyRevision: "policy-1", CycleID: "cycle-1",
			Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"}, Action: domain.ActionRef{Kind: "direct"}}}
		p.Listener.Connection.TLS.ALPN = []string{"http/1.1"}
		p.Listener.FallbackHost = proxy.Listener.Connection.Host
		p.Listener.FallbackPort = proxy.Listener.Connection.Port
		p.Rules = nil
		p.DefaultAction = domain.ActionRef{Kind: "direct"}
		p.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32", "127.0.0.2/32", "::1/128"}}
		ir.Programs = append(ir.Programs, proxy)
		if err := backend.Close(); err != nil {
			t.Fatal(err)
		}
	}
	var secondAddress string
	if secondListener {
		second, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer second.Close()
		secondAddress = second.Addr().String()
		peer := *p
		peer.Listener.ID = "peer"
		peer.Listener.Connection.Port = second.Addr().(*net.TCPAddr).Port
		peer.Rules = nil
		ir.Programs = append(ir.Programs, peer)
		if err := second.Close(); err != nil {
			t.Fatal(err)
		}
	}
	artifacts, err := render.DefaultServers().Render(ir)
	if err != nil {
		t.Fatal(err)
	}
	serverPort := reservation.Addr().(*net.TCPAddr).Port
	address := net.JoinHostPort(publicHost, fmt.Sprint(serverPort))
	reservation.Close()
	startManagedServerProcess(t, binary, artifacts, address)

	pool := x509.NewCertPool()
	pool.AddCert(origin.Certificate())
	pool.AddCert(blocked.Certificate())
	request := func(proxyAddress, targetURL string, credentials *url.Userinfo) (string, error) {
		proxyURL := url.URL{Scheme: "https", Host: proxyAddress, User: credentials}
		transport := &http.Transport{Proxy: http.ProxyURL(&proxyURL), TLSClientConfig: &tls.Config{RootCAs: pool}}
		defer transport.CloseIdleConnections()
		response, err := (&http.Client{Transport: transport, Timeout: time.Second}).Get(targetURL)
		if err != nil {
			return "", err
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		return string(body), err
	}
	if policyMatch != nil {
		targetURL := origin.URL
		if policyMatch.Op == "domain-keyword" || policyMatch.Op == "domain-regex" {
			parsed, parseErr := url.Parse(origin.URL)
			if parseErr != nil {
				t.Fatal(parseErr)
			}
			parsed.Host = net.JoinHostPort("localhost", strconv.Itoa(origin.Listener.Addr().(*net.TCPAddr).Port))
			targetURL = parsed.String()
		}
		body, err := request(address, targetURL, url.UserPassword("fixture", "fixture-only"))
		if expectOriginBlocked {
			if err == nil || originRequests.Load() != 0 {
				t.Fatalf("routing policy unexpectedly allowed the request for match %+v: body=%q err=%v requests=%d", policyMatch, body, err, originRequests.Load())
			}
		} else if err != nil || body != "https-proxy" || originRequests.Load() != 1 {
			t.Fatalf("routing policy unexpectedly rejected the request for match %+v: body=%q err=%v requests=%d", policyMatch, body, err, originRequests.Load())
		}
		return
	}
	if _, err := request(address, origin.URL, nil); err == nil || !strings.Contains(err.Error(), "Proxy Authentication Required") {
		t.Fatalf("expected credential challenge, got %v", err)
	}
	if body, err := request(address, origin.URL, url.UserPassword("fixture", "fixture-only")); err != nil || body != "https-proxy" {
		t.Fatalf("authenticated HTTPS tunnel: %q %v", body, err)
	}
	for _, target := range []string{blocked.URL, blockedRange.URL} {
		if _, err := request(address, target, url.UserPassword("fixture", "fixture-only")); err == nil {
			t.Fatal("authenticated proxy ignored an entry in the destination-port list")
		}
	}
	if count := blockedConnections.Load(); count != 0 {
		t.Fatalf("rejected destination received %d connections", count)
	}
	if secondListener {
		if _, err := request(secondAddress, blocked.URL, url.UserPassword("fixture", "fixture-only")); err != nil {
			t.Fatalf("rule leaked to the peer listener: %v", err)
		}
		if count := blockedConnections.Load(); count != 1 {
			t.Fatalf("peer listener reached the backend %d times, want 1", count)
		}
	}

	if fallback {
		proveVLESSOnSharedPort(t, nativeClientXrayTarget().binary(t), t.TempDir(), publicHost, serverPort, certificate.Certificate[0])
	}

}

func proveVLESSOnSharedPort(t *testing.T, binary, dir, serverHost string, serverPort int, certificate []byte) {
	t.Helper()
	reservation, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reservation.Addr().String()
	clientPort := reservation.Addr().(*net.TCPAddr).Port
	reservation.Close()
	config := fmt.Sprintf(`{
		"log":{"loglevel":"debug"},
		"inbounds":[{"listen":"127.0.0.1","port":%d,"protocol":"socks"}],
		"outbounds":[{"protocol":"vless","settings":{"vnext":[{"address":%q,"port":%d,
			"users":[{"id":"00000000-0000-4000-8000-000000000001","encryption":"none"}]}]},
			"streamSettings":{"security":"tls","tlsSettings":{"serverName":%q,"alpn":["http/1.1"],"pinnedPeerCertSha256":"%x"}}}]
	}`, clientPort, serverHost, serverPort, serverHost, sha256.Sum256(certificate))
	path := filepath.Join(dir, "client.json")
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "-config", path)
	var log strings.Builder
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
		if t.Failed() {
			t.Log(log.String())
		}
	}()
	for {
		conn, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			break
		}
		if ctx.Err() != nil {
			t.Fatal("VLESS client did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "vless-shared-port")
	}))
	defer origin.Close()
	proxy := &url.URL{Scheme: "socks5", Host: address}
	transport := &http.Transport{Proxy: http.ProxyURL(proxy)}
	defer transport.CloseIdleConnections()
	response, err := (&http.Client{Transport: transport, Timeout: 3 * time.Second}).Get(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != 200 || string(body) != "vless-shared-port" {
		t.Fatalf("shared-port VLESS response: HTTP %d %q %v", response.StatusCode, body, err)
	}
}

func TestNativePublishedECHClientTraffic(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID != render.ServerAdapterManagedSingBox {
			continue
		}
		t.Run(target.Version, func(t *testing.T) {
			binary := target.binary(t)
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				io.WriteString(w, "published-ech-traffic")
			}))
			defer origin.Close()
			readiness := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			}))
			readiness.Listener.Close()
			readinessListener, err := net.Listen("tcp4", "127.0.0.2:0")
			if err != nil {
				t.Fatal(err)
			}
			readiness.Listener = readinessListener
			readiness.Start()
			defer readiness.Close()

			reserve := func() net.Listener {
				socket, err := net.Listen("tcp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { socket.Close() })
				return socket
			}

			cert, privateKey := serverCertificate(t)
			echKey, _, err := render.GenerateListenerECHPair("public.example")
			if err != nil {
				t.Fatal(err)
			}
			ir := serverIR(target.AdapterID, target.Version)
			base := ir.Programs[0]
			ir.Programs = nil
			var serverSockets []net.Listener
			for _, protocol := range []string{"trojan", "vless", "vmess", "shadowsocks"} {
				socket := reserve()
				serverSockets = append(serverSockets, socket)
				program := base
				program.Listener.ID = protocol
				program.Egress = nil
				program.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32", "127.0.0.2/32"}}
				program.Listener.Connection = domain.Connection{
					Protocol: protocol, Host: "127.0.0.1", Port: socket.Addr().(*net.TCPAddr).Port,
					TLS: &domain.TLSOptions{Enabled: true, ServerName: "localhost"},
				}
				program.Listener.Authentication = "principals"
				principal := domain.ServerPrincipal{SubjectID: protocol + "-user", AccountID: protocol + "-account", RouteID: "route", CredentialVersion: "v1",
					PolicyRevision: "policy-1", CycleID: "cycle-1", Action: domain.ActionRef{Kind: "direct"}}
				switch protocol {
				case "shadowsocks":
					program.Listener.Connection.Method = "2022-blake3-aes-128-gcm"
					program.Listener.Connection.Password = base64.StdEncoding.EncodeToString([]byte("fixture-server12"))
					principal.Credential.Password = base64.StdEncoding.EncodeToString([]byte("fixture-user-key"))
					program.Listener.Connection.TLS = nil
				case "trojan":
					principal.Credential.Password = "fixture-only"
				default:
					principal.Credential.UUID = "00000000-0000-4000-8000-000000000001"
				}
				program.Principals = []domain.ServerPrincipal{principal}
				if protocol != "shadowsocks" {
					program.Listener.TLSECHKeyPEM = echKey
					program.TLS = &domain.ServerTLSOptions{CertificatePath: "cert.pem", KeyPath: "key.pem", CertificatePEM: cert, PrivateKeyPEM: privateKey}
				}
				program.Listener.Multiplex = &domain.ListenerMultiplexOptions{Padding: true}

				ir.Programs = append(ir.Programs, program)
			}
			serverArtifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}

			start := func(t *testing.T, executable string, args []string, socket net.Listener, files map[string]string, env ...string) func() string {
				t.Helper()
				dir := t.TempDir()
				for name, content := range files {
					path := filepath.Join(dir, name)
					if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(content), 0600); err != nil {
						t.Fatal(err)
					}
				}
				ctx, cancel := context.WithCancel(context.Background())
				cmd := exec.CommandContext(ctx, executable, args...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), env...)
				var output strings.Builder
				cmd.Stdout, cmd.Stderr = &output, &output
				address := socket.Addr().String()
				socket.Close()
				if err := cmd.Start(); err != nil {
					cancel()
					t.Fatal(err)
				}
				done := make(chan struct{})
				go func() { cmd.Wait(); close(done) }()
				t.Cleanup(func() { cancel(); <-done })
				timeout := time.After(3 * time.Second)
				for {
					conn, err := net.DialTimeout("tcp4", address, 100*time.Millisecond)
					if err == nil {
						conn.Close()
						return func() string { cancel(); <-done; return output.String() }
					}
					select {
					case <-done:
						t.Fatalf("client exited before listening: %s", output.String())
					case <-timeout:
						t.Fatal("client did not start listening")
					case <-time.After(20 * time.Millisecond):
					}
				}
			}
			serverAddr := serverSockets[0].Addr().String()
			for _, socket := range serverSockets {
				socket.Close()
			}
			startManagedServerProcess(t, binary, serverArtifacts, serverAddr)

			singBoxClient := nativeProtocolTargets()[1]
			mihomoClient := nativeProtocolTargets()[0]
			clients := []nativeTarget{singBoxClient, mihomoClient}
			for _, clientTarget := range clients {
				t.Run(clientTarget.AdapterID, func(t *testing.T) {
					clientBinary := clientTarget.binary(t)
					clientArgs := []string{"run", "-c", "config.json"}
					if clientTarget.AdapterID == "mihomo" {
						clientArgs = []string{"-d", ".", "-f", "config.json"}
					}

					for _, program := range ir.Programs {
						t.Run(program.Listener.ID, func(t *testing.T) {
							route := domain.PublishedRoute{ID: "route", PublicHost: "127.0.0.1", PublicPort: program.Listener.Connection.Port,
								Path: domain.RoutePath{Entry: program.Listener.ID}}
							principal := program.Principals[0]
							principal.RouteID = route.ID

							type scenario struct {
								name, multiplex  string
								wrongECH, padded bool
							}
							var cases []scenario
							if program.Listener.TLSECHKeyPEM != "" {
								cases = append(cases, scenario{name: "matching-ECH"}, scenario{name: "mismatched-ECH", wrongECH: true})
							}
							if clientTarget.AdapterID == "sing-box" {
								for _, protocol := range []string{"smux", "h2mux", "yamux"} {
									cases = append(cases, scenario{name: protocol + "-padded-multiplex", multiplex: protocol, padded: true},
										scenario{name: protocol + "-unpadded-multiplex", multiplex: protocol})
								}
							}
							for _, test := range cases {
								rejected := test.wrongECH || test.multiplex != "" && !test.padded
								listener := program.Listener
								if test.wrongECH {
									listener.TLSECHKeyPEM, _, err = render.GenerateListenerECHPair("different.example")
									if err != nil {
										t.Fatal(err)
									}
								}
								t.Run(test.name, func(t *testing.T) {
									connection := listener.Connection
									if connection.Protocol == "shadowsocks" {
										connection.Password += ":" + principal.Credential.Password
									} else {
										var err error
										connection, err = domain.PublicPrincipalConnection(route, listener, principal)
										if err != nil {
											t.Fatal(err)
										}
									}
									clientSocket := reserve()
									proxyURL := url.URL{Scheme: "socks5", Host: clientSocket.Addr().String()}
									profile := clientProfile()
									if test.multiplex != "" {
										connection.Multiplex = &domain.OutboundMultiplexOptions{
											Enabled: true, Protocol: test.multiplex, Padding: test.padded, MaxConnections: 1, MinStreams: 2,
										}
									}
									profile.Endpoints[1].Connection = connection
									profile.DefaultAction = domain.ActionRef{Kind: "endpoint", Ref: profile.Endpoints[1].ID}
									profile.Runtime.MixedPort = clientSocket.Addr().(*net.TCPAddr).Port
									profile.Rules = append([]domain.PolicyRule{{
										ID: "readiness", Match: domain.MatchExpression{Op: "ip-cidr", Value: "127.0.0.2/32"},
										Action: domain.ActionRef{Kind: "direct"},
									}}, profile.Rules...)

									config, err := render.DefaultClients().Render(profile, clientTarget.Target, render.FullConfig)
									if err != nil {
										t.Fatal(err)
									}
									trustPath := filepath.Join(t.TempDir(), "root.pem")
									if err := os.WriteFile(trustPath, []byte(cert), 0600); err != nil {
										t.Fatal(err)
									}
									clientConfig := config.Artifacts[0].Content
									if clientTarget.AdapterID == "mihomo" {
										clientConfig = strings.Replace(clientConfig, `"log-level": "warning"`, `"log-level": "debug"`, 1)
									}
									clientLogs := start(t, clientBinary, clientArgs, clientSocket, map[string]string{"config.json": clientConfig}, "SSL_CERT_FILE="+trustPath)
									transport := &http.Transport{Proxy: http.ProxyURL(&proxyURL)}
									defer transport.CloseIdleConnections()
									client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
									deadline := time.Now().Add(3 * time.Second)
									for {
										ready, err := client.Get(readiness.URL)
										if err == nil {
											ready.Body.Close()
											if ready.StatusCode == http.StatusNoContent {
												break
											}
										}
										if time.Now().After(deadline) {
											t.Fatalf("client proxy readiness failed: %v: %s", err, clientLogs())
										}
										time.Sleep(20 * time.Millisecond)
									}
									response, err := client.Get(origin.URL)
									if err != nil {
										if rejected {
											return
										}
										t.Fatalf("%v: %s", err, clientLogs())
									}
									defer response.Body.Close()
									body, err := io.ReadAll(response.Body)
									if rejected {
										if string(body) == "published-ech-traffic" {
											t.Fatal("client reached origin with rejected ECH or multiplex configuration")
										}
										return
									}
									if err != nil || response.StatusCode != 200 || string(body) != "published-ech-traffic" {
										t.Fatalf("proxy request: status %d, body %q, error %v: %s", response.StatusCode, body, err, clientLogs())
									}
								})
							}
						})
					}

				})
			}

		})
	}
}

func TestNativeSingBoxMixedListenerAuthenticatesBothProtocols(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		if target.AdapterID != render.ServerAdapterManagedSingBox {
			continue
		}
		t.Run(target.Version, func(t *testing.T) {
			binary := target.binary(t)
			reserved, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer reserved.Close()
			address := reserved.Addr().String()
			ir := serverIR(target.AdapterID, target.Version)
			program := &ir.Programs[0]
			program.Listener.Connection = domain.Connection{
				Protocol: "mixed", Host: "127.0.0.1", Port: reserved.Addr().(*net.TCPAddr).Port,
			}
			program.Listener.Authentication = "principals"
			program.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
			program.Principals = []domain.ServerPrincipal{{
				SubjectID: "mixed-subject", AccountID: "mixed-account", RouteID: "mixed-route", CredentialVersion: "v1",
				PolicyRevision: "policy-1", CycleID: "cycle-1",
				Credential: domain.PrincipalCredential{Username: "mixed-user", Password: "fixture-only"},
				Action:     domain.ActionRef{Kind: "direct"},
			}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			if err := reserved.Close(); err != nil {
				t.Fatal(err)
			}
			startManagedServerProcess(t, binary, artifacts, address)

			var reached atomic.Int32
			backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				reached.Add(1)
				_, _ = io.WriteString(w, "mixed listener")
			}))
			defer backend.Close()
			for _, scheme := range []string{"http", "socks5"} {
				request := func(user *url.Userinfo) (string, error) {
					transport := backend.Client().Transport.(*http.Transport).Clone()
					defer transport.CloseIdleConnections()
					transport.Proxy = http.ProxyURL(&url.URL{Scheme: scheme, Host: address, User: user})
					client := &http.Client{Transport: transport, Timeout: time.Second}
					response, err := client.Get(backend.URL)
					if err != nil {
						return "", err
					}
					defer response.Body.Close()
					body, err := io.ReadAll(response.Body)
					return string(body), err
				}
				before := reached.Load()
				for _, user := range []*url.Userinfo{nil, url.UserPassword("mixed-user", "wrong")} {
					if _, err := request(user); err == nil || reached.Load() != before {
						t.Fatalf("%s accepted unauthenticated or invalid credentials", scheme)
					}
				}
				if body, err := request(url.UserPassword("mixed-user", "fixture-only")); err != nil || body != "mixed listener" || reached.Load() != before+1 {
					t.Fatalf("%s did not complete the authenticated request: %v", scheme, err)
				}
			}
		})
	}
}
