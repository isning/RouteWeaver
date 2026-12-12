package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	socksproxy "golang.org/x/net/proxy"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

// This is opt-in process evidence, not a parser test. The exact downloaded feed
// is the process configuration; no post-publication adapter fields are patched.
// Domain names are delegated to a controlled SOCKS peer, not resolved by public
// DNS. TUN/device integration and a user's ISP network are outside this test.
func TestNativeInvitedUserDownloadedClientTraffic(t *testing.T) {
	mihomo := render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}
	singBox := render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}
	clientSingBox := render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}
	xray := render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}
	historicalXray := render.Target{AdapterID: "xray", Version: render.HistoricalClientXrayVersion}
	for _, scenario := range []struct {
		name               string
		published, runtime render.Target
	}{{"mihomo", mihomo, mihomo}, {"sing-box", singBox, singBox}, {"sing-box-current", clientSingBox, clientSingBox}, {"auto-mihomo", singBox, mihomo}, {"auto-sing-box", mihomo, singBox}, {"xray-to-sing-box", xray, singBox}, {"xray", xray, xray}, {"historical-xray", historicalXray, historicalXray}} {
		t.Run(scenario.name, func(t *testing.T) {
			target := scenario.runtime
			explicitAlternate := scenario.name == "xray-to-sing-box"
			automatic := scenario.published != scenario.runtime && !explicitAlternate
			if !strings.Contains(","+os.Getenv("ROUTEWEAVER_CLIENT_PROCESS_TESTS")+",", ","+scenario.name+",") {
				t.Skip("explicit client process opt-in required")
			}
			env := "ROUTEWEAVER_MIHOMO_BIN"
			versionArgs := []string{"-v"}
			if target.AdapterID == "sing-box" {
				env = "ROUTEWEAVER_SINGBOX_BIN"
				versionArgs = []string{"version"}
				if target.Version == render.ClientSingBoxVersion {
					env = "ROUTEWEAVER_SINGBOX_1_14_4_BIN"
				}
			}
			if target.AdapterID == "xray" {
				env, versionArgs = "ROUTEWEAVER_CLIENT_XRAY_CURRENT_BIN", []string{"version"}
				if target.Version == render.HistoricalClientXrayVersion {
					env = "ROUTEWEAVER_XRAY_BIN"
				}
			}
			binary := os.Getenv(env)
			if binary == "" {
				t.Fatal("requested native executable missing: " + env)
			}
			versionCtx, versionCancel := context.WithTimeout(context.Background(), 3*time.Second)
			version, err := exec.CommandContext(versionCtx, binary, versionArgs...).CombinedOutput()
			versionCancel()
			if err != nil || !strings.Contains(string(version), target.Version) {
				t.Fatalf("native version mismatch: %v %s", err, version)
			}
			var originRequests atomic.Int64
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				originRequests.Add(1)
				io.WriteString(w, "client-feed-loopback-proof")
			}))
			defer origin.Close()
			originURL, _ := url.Parse(origin.URL)
			relay := newDeliverySOCKS(t, originURL.Host)
			s, srv := makeServer(t)
			user := inviteClient(t, s, srv, "delivery-user")
			other := inviteClient(t, s, srv, "other-user")
			p := templateTestProfile("delivery", scenario.published)
			p.IR.Runtime.MixedPort = publishedFreePort(t)
			p.IR.Endpoints[0].Connection = domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: relay.listener.Addr().(*net.TCPAddr).Port}
			p.IR.DefaultAction = domain.ActionRef{Kind: "endpoint", Ref: "node"}
			p.IR.Rules = []domain.PolicyRule{{ID: "reject", Match: domain.MatchExpression{Op: "domain", Value: "blocked.example.invalid"}, Action: domain.ActionRef{Kind: "reject"}}}
			inlineRules := scenario.published.AdapterID == "xray" && target.AdapterID == "xray"
			importRules := func(id, format, behavior, body string) domain.MatchExpression {
				t.Helper()
				code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/resources/import", user.csrf, map[string]any{
					"resource":      map[string]any{"id": id, "format": format, "behavior": behavior, "updatePolicy": "pinned"},
					"contentBase64": base64.StdEncoding.EncodeToString([]byte(body)),
				})
				if code != http.StatusCreated {
					t.Fatalf("import native rule file: %d %s", code, raw)
				}
				p.IR.Resources = append(p.IR.Resources, domain.RuleResource{ID: id})
				return domain.MatchExpression{Op: "resource", Value: id}
			}
			if inlineRules {
				p.IR.Rules[0].Match = importRules("native-domains", "mihomo-text", "domain", "blocked.example.invalid\n+.blocked-suffix.invalid\n")
				p.IR.Rules = append(p.IR.Rules, domain.PolicyRule{
					ID:     "reject-ip-file",
					Match:  importRules("native-destination-cidrs", "mihomo-text", "ipcidr", "192.0.2.0/24\n2001:db8::/48\n"),
					Action: domain.ActionRef{Kind: "reject"},
				})
				p.IR.Rules = append(p.IR.Rules, domain.PolicyRule{
					ID:     "reject-classical-ip",
					Match:  importRules("native-classical-cidrs", "mihomo-text", "classical", "IP-CIDR,198.51.100.0/24\nIP-CIDR6,2001:db8:1::/48\n"),
					Action: domain.ActionRef{Kind: "reject"},
				})
				p.IR.Rules = append(p.IR.Rules, domain.PolicyRule{
					ID:     "reject-singbox-source-file",
					Match:  importRules("native-singbox-source", "sing-box-source", "", `{"version":3,"rules":[{"domain_suffix":".route.example.invalid"},{"type":"logical","mode":"and","rules":[{"type":"logical","mode":"or","rules":[{"domain":"blocked-source.invalid"},{"ip_cidr":["203.0.113.12"]}]},{"source_ip_cidr":"127.0.0.1","network":"tcp"}]},{"type":"logical","mode":"and","rules":[{"domain":"route.example.invalid"},{"source_ip_cidr":"127.0.0.1","invert":true}]}]}`),
					Action: domain.ActionRef{Kind: "reject"},
				})
			}
			var sourcePorts []int
			var directOrigin, tlsOrigin, ipv6Origin, ipv4Peer *httptest.Server
			var tlsConnections atomic.Int64
			var allowedUDP, blockedUDP *net.UDPConn
			if !automatic {
				first, err := net.Listen("tcp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer first.Close()
				second, err := net.Listen("tcp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer second.Close()
				sourcePorts = []int{first.Addr().(*net.TCPAddr).Port, second.Addr().(*net.TCPAddr).Port}
				directOrigin = httptest.NewServer(origin.Config.Handler)
				defer directOrigin.Close()
				directPort := directOrigin.Listener.Addr().(*net.TCPAddr).Port
				blockedUDP = deliveryUDPEcho(t, directPort)
				allowedUDP = deliveryUDPEcho(t, 0)
				tcpMatch := domain.MatchExpression{Op: "network", Value: "tcp"}
				udpMatch := domain.MatchExpression{Op: "network", Value: "udp"}
				if inlineRules {
					tcpMatch = importRules("native-network-tcp", "mihomo-text", "classical", "NETWORK,TCP\n")
					udpMatch = importRules("native-network-udp", "mihomo-text", "classical", "NETWORK,udp\n")
				}
				p.IR.Rules = append(p.IR.Rules,
					domain.PolicyRule{ID: "reject-udp", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
						udpMatch, {Op: "destination-port", Value: fmt.Sprint(directPort)},
					}}, Action: domain.ActionRef{Kind: "reject"}},
					domain.PolicyRule{ID: "direct-udp", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
						{Op: "network", Value: "udp"}, {Op: "destination-port", Value: fmt.Sprint(allowedUDP.LocalAddr().(*net.UDPAddr).Port)},
					}}, Action: domain.ActionRef{Kind: "direct"}},
				)
				sourceList := fmt.Sprintf("%d,%d-%d", sourcePorts[0], sourcePorts[1], sourcePorts[1])
				if target.AdapterID == "mihomo" {
					// Exercise both sides of Mihomo's 28-range native payload limit.
					sourceList = fmt.Sprintf("%d,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,%d-%d",
						sourcePorts[0], sourcePorts[1], sourcePorts[1])
				}
				sourcePort := domain.MatchExpression{Op: "source-port", Value: sourceList}
				sourceIP := domain.MatchExpression{Op: "source-ip-cidr", Value: "127.0.0.1/32"}
				destinationPort := domain.MatchExpression{Op: "destination-port", Value: fmt.Sprint(directPort)}
				if inlineRules {
					sourcePort = importRules("native-source-ports", "mihomo-text", "classical", fmt.Sprintf("SRC-PORT,%d/%d-%d\n", sourcePorts[0], sourcePorts[1], sourcePorts[1]))
					sourceIP = importRules("native-source-ip", "mihomo-text", "classical", "ip-cidr,127.0.0.1/32,src,no-resolve\n")
					destinationPort = importRules("native-destination-port", "mihomo-text", "classical", fmt.Sprintf("DST-PORT,%d\n", directPort))
				}
				if inlineRules {
					portFile := importRules("native-singbox-ports", "sing-box-source", "", fmt.Sprintf(
						`{"version":3,"rules":[{"source_port":%d,"source_port_range":"%d:%d","port":%d}]}`,
						sourcePorts[0], sourcePorts[1], sourcePorts[1], directPort))
					sourcePort = domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{sourcePort, portFile}}
				}
				p.IR.Rules = append(p.IR.Rules,
					domain.PolicyRule{ID: "reject-bound-source", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
						sourcePort, sourceIP, destinationPort, tcpMatch,
					}}, Action: domain.ActionRef{Kind: "reject"}},
					domain.PolicyRule{ID: "direct-for-port", Match: domain.MatchExpression{Op: "destination-port", Value: fmt.Sprint(directPort)},
						Action: domain.ActionRef{Kind: "direct"}},
				)
				if target.AdapterID == "xray" || target.AdapterID == "sing-box" {
					p.IR.Runtime.Sniff = true
					rule := &p.IR.Rules[len(p.IR.Rules)-1]
					rule.Match = domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
						rule.Match, {Op: "application-protocol", Value: "http"},
					}}
					tlsOrigin = httptest.NewUnstartedServer(origin.Config.Handler)
					tlsOrigin.Config.ConnState = func(_ net.Conn, state http.ConnState) {
						if state == http.StateNew {
							tlsConnections.Add(1)
						}
					}
					tlsOrigin.StartTLS()
					defer tlsOrigin.Close()
					tlsPort := domain.MatchExpression{Op: "destination-port", Value: fmt.Sprint(tlsOrigin.Listener.Addr().(*net.TCPAddr).Port)}
					p.IR.Rules = append(p.IR.Rules,
						domain.PolicyRule{ID: "direct-tls", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
							tlsPort, {Op: "application-protocol", Value: "tls"},
						}}, Action: domain.ActionRef{Kind: "direct"}},
						domain.PolicyRule{ID: "reject-non-tls", Match: tlsPort, Action: domain.ActionRef{Kind: "reject"}},
					)
					p.IR.Rules = append([]domain.PolicyRule{{
						ID: "reject-quic", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
							{Op: "application-protocol", Value: "quic"},
							{Op: "destination-port", Value: fmt.Sprint(allowedUDP.LocalAddr().(*net.UDPAddr).Port)},
						}}, Action: domain.ActionRef{Kind: "reject"},
					}}, p.IR.Rules...)
				}
				first.Close()
				second.Close()
			}

			if !automatic && scenario.published.AdapterID == "sing-box" {
				v6, err := net.Listen("tcp6", "[::1]:0")
				if err != nil {
					t.Logf("IPv6 loopback unavailable: %v", err)
				} else {
					port := v6.Addr().(*net.TCPAddr).Port
					ipv6Origin = httptest.NewUnstartedServer(origin.Config.Handler)
					ipv6Origin.Listener.Close()
					ipv6Origin.Listener = v6
					ipv6Origin.Start()
					defer ipv6Origin.Close()
					v4, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", fmt.Sprint(port)))
					if err != nil {
						t.Fatal(err)
					}
					ipv4Peer = httptest.NewUnstartedServer(origin.Config.Handler)
					ipv4Peer.Listener.Close()
					ipv4Peer.Listener = v4
					ipv4Peer.Start()
					defer ipv4Peer.Close()
					destination := domain.MatchExpression{Op: "destination-port", Value: fmt.Sprint(port)}
					p.IR.Rules = append(p.IR.Rules,
						domain.PolicyRule{ID: "direct-ipv6", Match: domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
							{Op: "ip-version", Value: "6"}, destination,
						}}, Action: domain.ActionRef{Kind: "direct"}},
						domain.PolicyRule{ID: "reject-ipv4", Match: destination, Action: domain.ActionRef{Kind: "reject"}},
					)
				}
			}

			code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles", user.csrf, p)
			if code != 200 {
				t.Fatalf("save profile: %d %s", code, raw)
			}
			code, out, raw := req(t, user.c, "POST", srv.URL+"/api/me/outputs", user.csrf, map[string]string{"id": "delivery", "name": "Private client feed", "profileId": p.ID})
			if code != 201 {
				t.Fatalf("publish: %d %s", code, raw)
			}
			explicitSingBoxPath := func(feedPath string) string {
				t.Helper()
				if !explicitAlternate {
					return feedPath
				}
				code, access, _ := req(t, user.c, "GET", srv.URL+"/api/me/outputs/delivery/access", "", nil)
				link, _ := access["singBoxURL"].(string)
				if code != http.StatusOK || !strings.HasSuffix(link, "/sing-box") {
					t.Fatalf("sing-box alternate download unavailable: HTTP %d", code)
				}
				return strings.TrimPrefix(link, srv.URL)
			}
			first := explicitSingBoxPath(out["feedPath"].(string))
			download := func(path string) (int, string) {
				t.Helper()
				if !automatic {
					code, _, content := req(t, http.DefaultClient, "GET", srv.URL+path, "", nil)
					return code, content
				}
				request, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
				if err != nil {
					t.Fatal(err)
				}
				agent := target.AdapterID + "/" + target.Version
				if scenario.name == "auto-mihomo" {
					agent = "clash.meta"
				}
				request.Header.Set("User-Agent", agent)
				response, err := http.DefaultClient.Do(request)
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				content, err := io.ReadAll(response.Body)
				if err != nil {
					t.Fatal(err)
				}
				return response.StatusCode, string(content)
			}
			if automatic {
				if code, _, _ := req(t, operatorClient(), "PUT", srv.URL+"/api/admin/subscription-delivery", "", map[string]any{"detectClientFormat": true, "revision": 0}); code != 200 {
					t.Fatalf("enable format detection: %d", code)
				}
				_, configured, _ := req(t, http.DefaultClient, "GET", srv.URL+first, "", nil)
				configKey := "route"
				if scenario.published.AdapterID == "mihomo" {
					configKey = "proxies"
				}
				if configured[configKey] == nil {
					t.Fatal("unknown client did not retain the original format")
				}
			}
			code, feed := download(first)
			if code != 200 {
				t.Fatalf("download: %d", code)
			}
			if code, _, _ = req(t, other.c, "GET", srv.URL+"/api/me/outputs/delivery/access", "", nil); code != 404 {
				t.Fatalf("other account feed access: %d", code)
			}
			dir := t.TempDir()
			config := filepath.Join(dir, "downloaded-feed.json")
			if err = os.WriteFile(config, []byte(feed), 0600); err != nil {
				t.Fatal(err)
			}
			binaryBytes, err := os.ReadFile(binary)
			if err != nil {
				t.Fatal(err)
			}
			binarySHA, configSHA := sha256.Sum256(binaryBytes), sha256.Sum256([]byte(feed))
			logFile, err := os.Create(filepath.Join(dir, "native.log"))
			if err != nil {
				t.Fatal(err)
			}
			defer logFile.Close()
			args := []string{"-d", dir, "-f", config}
			marker, hook, err := newClientReadyMarker(dir, target.AdapterID)
			if err != nil {
				t.Fatal(err)
			}
			if hook != "" {
				args = append(args, "-post-up", hook)
			}
			switch target.AdapterID {
			case "sing-box":
				args = []string{"run", "-c", config, "-D", dir}
			case "xray":
				args = []string{"run", "-config", config}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, args...)
			cmd.Dir = dir
			cmd.Stdout = logFile
			cmd.Stderr = logFile
			started := time.Now()
			phase := "startup"
			if err = cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			var exitErr error // Read only after done closes.
			go func() { exitErr = cmd.Wait(); close(done) }()
			t.Cleanup(func() {
				cancel()
				processStatus := "did not exit"
				select {
				case <-done:
					processStatus = fmt.Sprint(exitErr)
				case <-time.After(3 * time.Second):
					t.Error("native child did not exit")
				}
				if t.Failed() {
					log, readErr := os.ReadFile(logFile.Name())
					markerBytes, markerErr := os.ReadFile(marker)
					t.Logf("native delivery diagnostics: phase=%s elapsed=%s pid=%d exit=%s binarySHA256=%x configSHA256=%x origin=%s mixed=127.0.0.1:%d relay=%s marker=%q markerReadError=%v originRequests=%d connections=%d requests=%d accepted=%d domains=%d trace=%v nativeLogReadError=%v\nnative.log:\n%s", phase, time.Since(started), cmd.Process.Pid, processStatus, binarySHA, configSHA, origin.URL, p.IR.Runtime.MixedPort, relay.listener.Addr(), markerBytes, markerErr, originRequests.Load(), relay.connections.Load(), relay.requests.Load(), relay.accepted.Load(), relay.domains.Load(), relay.diagnostics(), readErr, log)
				}
			})
			address := fmt.Sprintf("127.0.0.1:%d", p.IR.Runtime.MixedPort)
			startup, startupCancel := context.WithTimeout(ctx, 5*time.Second)
			err = waitClientReady(startup, address, marker, done)
			startupCancel()
			if err != nil {
				t.Fatal(err)
			}
			proxyScheme := "http"
			if target.AdapterID == "xray" {
				proxyScheme = "socks5"
			}
			proxy := &url.URL{Scheme: proxyScheme, Host: address}
			transport := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
			if tlsOrigin != nil {
				pool := x509.NewCertPool()
				pool.AddCert(tlsOrigin.Certificate())
				transport.TLSClientConfig = &tls.Config{RootCAs: pool, ServerName: "example.com"}
			}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
			fetch := func(label, destination string, want bool) {
				t.Helper()
				phase = label
				r, e := client.Get(destination)
				if e != nil {
					if want {
						t.Fatal(e)
					}
					return
				}
				defer r.Body.Close()
				body, e := io.ReadAll(r.Body)
				success := e == nil && r.StatusCode == 200 && string(body) == "client-feed-loopback-proof"
				if success != want {
					t.Fatalf("unexpected traffic result status=%d body=%q err=%v", r.StatusCode, body, e)
				}
			}
			fetch("initial-ip", origin.URL, true)
			fetch("delegated-domain", "http://route.example.invalid:"+originURL.Port()+"/", true)
			if relay.domains.Load() != 1 {
				t.Fatal("domain destination was not delegated to the required peer")
			}
			// Earlier fetches have completed their SOCKS handshakes and HTTP
			// responses, so both counters already include those requests. Count
			// attempts before allowlisting: a refused peer request is still a
			// routing failure, not evidence that the client applied its rule.
			beforeConnections, beforeRequests := relay.connections.Load(), relay.requests.Load()
			if beforeConnections != 2 || beforeRequests != 2 || relay.accepted.Load() != 2 {
				t.Fatal("positive IP/domain requests did not each use exactly one required peer connection")
			}
			fetch("reject-rule", "http://blocked.example.invalid:"+originURL.Port()+"/", false)
			if inlineRules {
				fetch("reject-rule-file-suffix", "http://child.blocked-suffix.invalid:"+originURL.Port()+"/", false)
				fetch("reject-rule-file-subdomain", "http://nested.child.route.example.invalid:"+originURL.Port()+"/", false)
				fetch("reject-rule-file-ipv4", "http://192.0.2.12:"+originURL.Port()+"/", false)
				fetch("reject-rule-file-ipv6", "http://[2001:db8::12]:"+originURL.Port()+"/", false)
				fetch("reject-classical-file-ipv4", "http://198.51.100.12:"+originURL.Port()+"/", false)
				fetch("reject-classical-file-ipv6", "http://[2001:db8:1::12]:"+originURL.Port()+"/", false)
				fetch("reject-singbox-source-domain", "http://blocked-source.invalid:"+originURL.Port()+"/", false)
				fetch("reject-singbox-source-ip", "http://203.0.113.12:"+originURL.Port()+"/", false)
			}
			if relay.connections.Load() != beforeConnections || relay.requests.Load() != beforeRequests {
				t.Fatal("rejected rule reached upstream peer")
			}
			if directOrigin != nil {
				fetch("direct-port", directOrigin.URL, true)
				phase = "udp-policy"
				checkDeliveryUDPPolicy(t, address, allowedUDP.LocalAddr().(*net.UDPAddr).Port, blockedUDP.LocalAddr().(*net.UDPAddr).Port)
				if tlsOrigin != nil {
					phase = "reject-quic"
					payload := captureDeliveryQUICInitial(t)
					if _, err := exchangeDeliveryUDP(t, address, allowedUDP.LocalAddr().(*net.UDPAddr).Port, payload, 200*time.Millisecond); !errors.Is(err, os.ErrDeadlineExceeded) {
						t.Fatalf("QUIC request should receive no echo: %v", err)
					}
				}
				directRequests := originRequests.Load()
				requestFromSource := func(source string, sourcePort int) (*http.Response, error) {
					dialer, err := socksproxy.SOCKS5("tcp", address, nil, &net.Dialer{Timeout: time.Second,
						LocalAddr: &net.TCPAddr{IP: net.ParseIP(source), Port: sourcePort}})
					if err != nil {
						t.Fatal(err)
					}
					return (&http.Client{Transport: &http.Transport{
						DialContext: dialer.(socksproxy.ContextDialer).DialContext, DisableKeepAlives: true,
					}, Timeout: time.Second}).Get(directOrigin.URL)
				}
				phase = "reject-bound-source"
				for _, sourcePort := range sourcePorts {
					response, err := requestFromSource("127.0.0.1", sourcePort)
					if err == nil {
						response.Body.Close()
						t.Fatalf("source port %d did not override the direct rule", sourcePort)
					}
					var operation *net.OpError
					if errors.As(err, &operation) && operation.Op == "dial" {
						t.Fatalf("could not bind source port %d: %v", sourcePort, err)
					}
				}
				if relay.connections.Load() != beforeConnections || originRequests.Load() != directRequests {
					t.Fatal("port-specific routes reached an unexpected backend")
				}
				phase = "direct-from-other-source-ip"
				response, err := requestFromSource("127.0.0.2", sourcePorts[0])
				if err != nil {
					t.Fatalf("non-matching source IP could not reach the direct origin: %v", err)
				}
				body, err := io.ReadAll(response.Body)
				response.Body.Close()
				if err != nil || response.StatusCode != http.StatusOK || string(body) != "client-feed-loopback-proof" {
					t.Fatalf("non-matching source IP did not use the direct origin: HTTP %d, %v", response.StatusCode, err)
				}
			}
			if tlsOrigin != nil {
				fetch("direct-tls", tlsOrigin.URL, true)
				observed := tlsConnections.Load()
				fetch("reject-non-tls", strings.Replace(tlsOrigin.URL, "https://", "http://", 1), false)
				if observed != 1 || tlsConnections.Load() != observed {
					t.Fatal("TLS-specific rule allowed a plaintext connection to reach the TLS backend")
				}
			}
			if ipv6Origin != nil {
				fetch("direct-ipv6", ipv6Origin.URL, true)
				observed := originRequests.Load()
				fetch("reject-ipv4", ipv4Peer.URL, false)
				if originRequests.Load() != observed {
					t.Fatal("IPv4 request reached the backend on the IPv6-only route")
				}
			}
			// Rotation revokes the download capability, not already downloaded credentials.
			code, out, raw = req(t, user.c, "POST", srv.URL+"/api/me/outputs/delivery/rotate", user.csrf, map[string]any{})
			if code != 200 {
				t.Fatalf("rotate: %d %s", code, raw)
			}
			second := explicitSingBoxPath(out["feedPath"].(string))
			if code, _ = download(first); code != 404 {
				t.Fatal("old feed remains readable")
			}
			code, rotated := download(second)
			if code != 200 || rotated != feed {
				t.Fatal("rotation changed frozen configuration")
			}
			fetch("after-rotation", origin.URL, true)
			relay.close()
			fetch("closed-peer", origin.URL, false) // The direct origin is still reachable; fallback is forbidden.
			direct, err := http.Get(origin.URL)
			if err != nil {
				t.Fatal(err)
			}
			direct.Body.Close()
			if code, _, _ = req(t, user.c, "POST", srv.URL+"/api/me/outputs/delivery/revoke", user.csrf, map[string]any{}); code != 200 {
				t.Fatal("feed revoke failed")
			}
			if code, _ = download(second); code != 404 {
				t.Fatal("revoked feed remains readable")
			}
			t.Logf("%s %s: invitation, frozen download, actual client traffic, delegated domain, reject rule, rotation, peer failure without direct fallback and feed revocation", target.AdapterID, target.Version)
		})
	}
}

func deliveryUDPEcho(t *testing.T, port int) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		var payload [2048]byte
		for {
			n, peer, err := conn.ReadFromUDP(payload[:])
			if err != nil {
				return
			}
			_, _ = conn.WriteToUDP(payload[:n], peer)
		}
	}()
	return conn
}

func checkDeliveryUDPPolicy(t *testing.T, address string, allowed, blocked int) {
	t.Helper()
	if data, err := exchangeDeliveryUDP(t, address, allowed, []byte("ping"), time.Second); err != nil || !bytes.HasSuffix(data, []byte("ping")) {
		t.Fatalf("allowed UDP packet did not round-trip: %v", err)
	}
	if _, err := exchangeDeliveryUDP(t, address, blocked, []byte("ping"), 200*time.Millisecond); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("blocked UDP packet should receive no response: %v", err)
	}
}

func captureDeliveryQUICInitial(t *testing.T) []byte {
	t.Helper()
	socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = quic.DialAddr(ctx, socket.LocalAddr().String(), &tls.Config{
			ServerName: "quic.example", NextProtos: []string{"h3"}, CurvePreferences: []tls.CurveID{tls.X25519},
		}, nil)
	}()
	defer func() { cancel(); <-done }()
	_ = socket.SetReadDeadline(time.Now().Add(time.Second))
	buffer := make([]byte, 2048)
	n, _, err := socket.ReadFromUDP(buffer)
	if err != nil || n < 1200 {
		t.Fatalf("capture local QUIC Initial: %d bytes, %v", n, err)
	}
	return buffer[:n]
}

func exchangeDeliveryUDP(t *testing.T, address string, port int, payload []byte, timeout time.Duration) ([]byte, error) {
	t.Helper()
	control, err := net.DialTimeout("tcp4", address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	_ = control.SetDeadline(time.Now().Add(time.Second))
	send := func(request, reply []byte) {
		t.Helper()
		if _, err := control.Write(request); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(control, reply); err != nil {
			t.Fatal(err)
		}
	}
	var method [2]byte
	send([]byte{5, 1, 0}, method[:])
	if method != [2]byte{5, 0} {
		t.Fatal("unexpected SOCKS authentication response")
	}
	var reply [10]byte
	send([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}, reply[:])
	if !bytes.Equal(reply[:4], []byte{5, 0, 0, 1}) {
		t.Fatalf("SOCKS UDP association failed: %v", reply)
	}
	relay, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(binary.BigEndian.Uint16(reply[8:]))})
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	_ = relay.SetDeadline(time.Now().Add(timeout))
	packet := append([]byte{0, 0, 0, 1, 127, 0, 0, 1, 0, 0}, payload...)
	binary.BigEndian.PutUint16(packet[8:], uint16(port))
	if _, err := relay.Write(packet); err != nil {
		t.Fatal(err)
	}
	var buf [2048]byte
	n, err := relay.Read(buf[:])
	return buf[:n], err
}

// A deliberately narrow SOCKS5 peer. It only connects to the test-owned HTTP
// origin and rejects all destinations except its exact IP or reserved test name.
type deliverySOCKS struct {
	listener              net.Listener
	accepted, domains     atomic.Int64
	connections, requests atomic.Int64
	stop                  sync.Once
	workers               sync.WaitGroup
	done                  chan struct{}
	traceMu               sync.Mutex
	trace                 []string
}

func (s *deliverySOCKS) record(event string) {
	s.traceMu.Lock()
	defer s.traceMu.Unlock()
	if len(s.trace) < 32 {
		s.trace = append(s.trace, event)
	}
}

func (s *deliverySOCKS) diagnostics() []string {
	s.traceMu.Lock()
	defer s.traceMu.Unlock()
	return append([]string(nil), s.trace...)
}

func (s *deliverySOCKS) close() { s.stop.Do(func() { s.listener.Close(); <-s.done; s.workers.Wait() }) }
func newDeliverySOCKS(t *testing.T, origin string) *deliverySOCKS {
	t.Helper()
	return newDeliverySOCKSAt(t, origin, "127.0.0.1")
}

func newDeliverySOCKSAt(t *testing.T, origin, bindIP string) *deliverySOCKS {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort(bindIP, "0"))
	if err != nil {
		t.Fatal(err)
	}
	s := &deliverySOCKS{listener: ln, done: make(chan struct{})}
	t.Cleanup(s.close)
	host, port, _ := net.SplitHostPort(origin)
	go func() {
		defer close(s.done)
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			s.connections.Add(1)
			s.record("connected " + c.RemoteAddr().String())
			s.workers.Add(1)
			go func() {
				defer s.workers.Done()
				defer c.Close()
				c.SetDeadline(time.Now().Add(3 * time.Second))
				h := make([]byte, 2)
				if _, e := io.ReadFull(c, h); e != nil || h[0] != 5 {
					s.record(fmt.Sprintf("greeting rejected version=%d error=%v", h[0], e))
					return
				}
				methods := make([]byte, int(h[1]))
				if _, e := io.ReadFull(c, methods); e != nil {
					s.record("methods read failed: " + e.Error())
					return
				}
				if _, e := c.Write([]byte{5, 0}); e != nil {
					s.record("method reply failed: " + e.Error())
					return
				}
				head := make([]byte, 4)
				if _, e := io.ReadFull(c, head); e != nil || head[0] != 5 || head[1] != 1 {
					s.record(fmt.Sprintf("connect header rejected version=%d command=%d error=%v", head[0], head[1], e))
					return
				}
				var requested string
				switch head[3] {
				case 1:
					ip := make([]byte, 4)
					if _, e := io.ReadFull(c, ip); e != nil {
						return
					}
					requested = net.IP(ip).String()
				case 3:
					n := make([]byte, 1)
					if _, e := io.ReadFull(c, n); e != nil {
						return
					}
					name := make([]byte, int(n[0]))
					if _, e := io.ReadFull(c, name); e != nil {
						return
					}
					requested = string(name)
				default:
					s.record(fmt.Sprintf("address type rejected: %d", head[3]))
					return
				}
				pb := make([]byte, 2)
				if _, e := io.ReadFull(c, pb); e != nil {
					return
				}
				requestedPort := fmt.Sprint(int(pb[0])<<8 | int(pb[1]))
				s.requests.Add(1)
				s.record("requested " + net.JoinHostPort(requested, requestedPort))
				if (requested != host && requested != "route.example.invalid") || requestedPort != port {
					s.record("destination rejected")
					return
				}
				s.accepted.Add(1)
				if requested == "route.example.invalid" {
					s.domains.Add(1)
				}
				up, e := net.DialTimeout("tcp", origin, time.Second)
				if e != nil {
					s.record("origin dial failed: " + e.Error())
					return
				}
				defer up.Close()
				up.SetDeadline(time.Now().Add(3 * time.Second))
				if _, e = c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0}); e != nil {
					s.record("connect reply failed: " + e.Error())
					return
				}
				s.record("forwarding")
				copied := make(chan struct{})
				go func() { io.Copy(up, c); up.(*net.TCPConn).CloseWrite(); close(copied) }()
				io.Copy(c, up)
				c.Close()
				<-copied
			}()
		}
	}()
	return s
}

// Validate the fixture itself through its public wire protocol without starting
// either native binary. This is not a substitute for the opt-in native cases.
func TestClientDeliverySOCKSFixtureIsDestinationBounded(t *testing.T) {
	var originRequests atomic.Int64
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originRequests.Add(1)
		io.WriteString(w, "owned-origin")
	}))
	defer origin.Close()
	u, _ := url.Parse(origin.URL)
	relay := newDeliverySOCKS(t, u.Host)
	proxy, _ := url.Parse("socks5://" + relay.listener.Addr().String())
	tr := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: time.Second}
	for _, host := range []string{"127.0.0.1", "route.example.invalid"} {
		r, e := client.Get("http://" + net.JoinHostPort(host, u.Port()))
		if e != nil {
			t.Fatal(e)
		}
		body, e := io.ReadAll(r.Body)
		r.Body.Close()
		if e != nil || string(body) != "owned-origin" {
			t.Fatalf("fixture traffic %q %v", body, e)
		}
	}
	if relay.accepted.Load() != 2 || relay.domains.Load() != 1 {
		t.Fatal("fixture did not record expected traffic")
	}
	for i, address := range []string{"http://blocked.example.invalid:" + u.Port(), "http://192.0.2.1:" + u.Port(), "http://127.0.0.1:1"} {
		r, e := client.Get(address)
		if e == nil {
			r.Body.Close()
			t.Fatal("fixture accepted foreign destination")
		}
		// In particular, forwarding the blocked name must be observable even
		// though the bounded peer refuses it. This catches the old false proof
		// based only on the count of allowlisted/forwarded requests.
		if relay.connections.Load() != int64(3+i) || relay.requests.Load() != int64(3+i) {
			t.Fatal("refused upstream attempt was not recorded")
		}
		if originRequests.Load() != 2 {
			t.Fatal("refused upstream attempt contacted the owned origin")
		}
	}
	if relay.accepted.Load() != 2 {
		t.Fatal("foreign request counted as authorized")
	}
	relay.close()
	if r, e := client.Get(origin.URL); e == nil {
		r.Body.Close()
		t.Fatal("closed fixture still available")
	}
}
