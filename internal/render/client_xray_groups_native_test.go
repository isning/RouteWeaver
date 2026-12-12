package render_test

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestNativeXrayClientHealthGroupConfiguration(t *testing.T) {
	for _, target := range []nativeTarget{nativeClientXrayTarget()} {
		t.Run(target.Version, func(t *testing.T) {
			binary := target.binary(t)
			for _, strategy := range []string{"url-test", "least-load"} {
				t.Run(strategy, func(t *testing.T) {
					p := clientProfile()
					kind, balanceStrategy := "url-test", ""
					if strategy == "url-test" {
						p.Endpoints = append(p.Endpoints, domain.ClientEndpoint{ID: "backup", Name: "Backup", OwnerID: p.OwnerID, Origin: "imported", Connection: domain.Connection{Host: "192.0.2.30", Port: 1080, Protocol: "socks"}})
					}
					if strategy == "least-load" {
						kind, balanceStrategy = "load-balance", "least-load"
					}
					p.Groups = []domain.PolicyGroup{{ID: "automatic", Name: "Automatic", Kind: kind, Strategy: balanceStrategy, Members: []domain.ActionRef{{Kind: "endpoint", Ref: "uk"}, {Kind: "endpoint", Ref: "us"}}, TestURL: "https://probe.example/health", IntervalSeconds: 60}}
					if strategy == "url-test" {
						p.Groups[0].XrayFallbackEndpointID = "backup"
					}
					if strategy == "least-load" {
						p.Groups[0].XrayLeastLoad = &domain.XrayLeastLoad{Expected: 2, MaxRTTMS: 900, FailureTolerance: 0.02, BaselinesMS: []int{80, 150}, Costs: []domain.XrayLeastLoadCost{{Match: "rw-.*", Regexp: true, Value: 0.8}}}
					}
					p.DefaultAction = domain.ActionRef{Kind: "group", Ref: "automatic"}
					p.Rules = []domain.PolicyRule{{ID: "keyword", Match: domain.MatchExpression{Op: "domain-keyword", Value: "video"}, Action: domain.ActionRef{Kind: "reject"}}}
					result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "xray", Version: target.Version}, render.FullConfig)
					if err != nil {
						t.Fatal(err)
					}
					path := filepath.Join(t.TempDir(), "xray-client.json")
					if err = os.WriteFile(path, []byte(result.Artifacts[0].Content), 0600); err != nil {
						t.Fatal(err)
					}
					if output, err := exec.Command(binary, "run", "-test", "-format", "json", "-config", path).CombinedOutput(); err != nil {
						t.Fatalf("Xray rejected %s client config: %v\n%s\n%s", strategy, err, output, result.Artifacts[0].Content)
					}
				})
			}
		})
	}
}

func TestNativeSingBoxClientDomainKeywordConfiguration(t *testing.T) {
	target := nativeProtocolTargets()[1]
	binary := target.binary(t)
	p := clientProfile()
	p.Rules = []domain.PolicyRule{{ID: "keyword", Match: domain.MatchExpression{Op: "domain-keyword", Value: "video"}, Action: domain.ActionRef{Kind: "reject"}}}
	result, err := render.DefaultClients().Render(p, render.Target{AdapterID: "sing-box", Version: target.Version}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sing-box-client.json")
	if err = os.WriteFile(path, []byte(result.Artifacts[0].Content), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(binary, "check", "-c", path).CombinedOutput(); err != nil {
		t.Fatalf("sing-box rejected the domain-keyword subscription config: %v\n%s\n%s", err, output, result.Artifacts[0].Content)
	}
}

func TestNativeSingBoxClientDNSHijackConfiguration(t *testing.T) {
	target := nativeProtocolTargets()[1]
	binary := target.binary(t)
	profile := clientProfile()
	profile.Rules = []domain.PolicyRule{{ID: "dns", Match: domain.MatchExpression{Op: "destination-port", Value: "53"}, Action: domain.ActionRef{Kind: "hijack-dns"}}}
	result, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: target.Version}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sing-box-client.json")
	if err := os.WriteFile(path, []byte(result.Artifacts[0].Content), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(binary, "check", "-c", path).CombinedOutput(); err != nil {
		t.Fatalf("sing-box rejected DNS hijack client config: %v\n%s\n%s", err, output, result.Artifacts[0].Content)
	}
}

func TestNativeSingBoxClientInterfaceAddressConfiguration(t *testing.T) {
	target := nativeProtocolTargets()[1]
	binary := target.binary(t)
	profile := clientProfile()
	profile.Rules = []domain.PolicyRule{{ID: "wifi", Match: domain.MatchExpression{Op: "interface-address", Value: "en0=2001:db8::/64"}, Action: domain.ActionRef{Kind: "reject"}}}
	result, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: target.Version}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sing-box-client.json")
	if err := os.WriteFile(path, []byte(result.Artifacts[0].Content), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(binary, "check", "-c", path).CombinedOutput(); err != nil {
		t.Fatalf("sing-box rejected interface address route condition: %v\n%s\n%s", err, output, result.Artifacts[0].Content)
	}
}

func TestNativeSingBoxClientInboundRouteConfiguration(t *testing.T) {
	target := nativeProtocolTargets()[1]
	binary := target.binary(t)
	for _, tc := range []struct {
		name  string
		value string
		tun   bool
	}{{"mixed", "mixed", false}, {"tun", "tun", true}} {
		t.Run(tc.name, func(t *testing.T) {
			profile := clientProfile()
			profile.Rules = []domain.PolicyRule{{ID: "ingress", Match: domain.MatchExpression{Op: "inbound", Value: tc.value}, Action: domain.ActionRef{Kind: "reject"}}}
			if tc.tun {
				profile.Runtime.TUN = &domain.TUNIntent{Enabled: true, Addresses: []string{"172.19.0.1/30"}}
			}
			result, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: target.Version}, render.FullConfig)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "sing-box-client.json")
			if err := os.WriteFile(path, []byte(result.Artifacts[0].Content), 0600); err != nil {
				t.Fatal(err)
			}
			if output, err := exec.Command(binary, "check", "-c", path).CombinedOutput(); err != nil {
				t.Fatalf("sing-box rejected %s inbound route config: %v\n%s\n%s", tc.name, err, output, result.Artifacts[0].Content)
			}
		})
	}
}

func TestNativeSingBoxClientDNSHijackTraffic(t *testing.T) {
	target := nativeProtocolTargets()[1]
	binaryPath := target.binary(t)
	resolver, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer resolver.Close()
	resolverHits := make(chan struct{}, 1)
	go func() {
		buffer := make([]byte, 4096)
		for {
			n, peer, readErr := resolver.ReadFromUDP(buffer)
			if readErr != nil {
				return
			}
			var query dnsmessage.Message
			if query.Unpack(buffer[:n]) != nil || query.Header.Response || len(query.Questions) != 1 {
				continue
			}
			select {
			case resolverHits <- struct{}{}:
			default:
			}
			question := query.Questions[0]
			reply := dnsmessage.Message{Header: dnsmessage.Header{ID: query.ID, Response: true, RecursionDesired: query.RecursionDesired, RecursionAvailable: true}, Questions: query.Questions,
				Answers: []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: question.Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 30}, Body: &dnsmessage.AResource{A: [4]byte{203, 0, 113, 9}}}}}
			wire, packErr := reply.Pack()
			if packErr == nil {
				_, _ = resolver.WriteToUDP(wire, peer)
			}
		}
	}()
	proxyReservation, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	proxyPort := proxyReservation.Addr().(*net.TCPAddr).Port
	_ = proxyReservation.Close()
	profile := clientProfile()
	profile.Groups, profile.Endpoints = nil, nil
	profile.DefaultAction = domain.ActionRef{Kind: "direct"}
	profile.Runtime.MixedPort = proxyPort
	profile.Runtime.DNS = &domain.DNSIntent{Servers: []domain.DNSResolver{{ID: "fixture", Type: "udp", Address: "127.0.0.1", Port: resolver.LocalAddr().(*net.UDPAddr).Port}}, Final: "fixture"}
	profile.Rules = []domain.PolicyRule{{ID: "dns", Match: domain.MatchExpression{Op: "destination-port", Value: "53"}, Action: domain.ActionRef{Kind: "hijack-dns"}}}
	rendered, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: target.Version}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "sing-box-client.json")
	if err := os.WriteFile(configPath, []byte(rendered.Artifacts[0].Content), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binaryPath, "run", "-c", configPath)
	logPath := filepath.Join(filepath.Dir(configPath), "sing-box.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		logFile.Close()
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	defer func() {
		cancel()
		<-done
		_ = logFile.Close()
		if t.Failed() {
			logs, _ := os.ReadFile(logPath)
			t.Logf("sing-box logs: %s", logs)
		}
	}()
	proxyAddress := net.JoinHostPort("127.0.0.1", fmt.Sprint(proxyPort))
	var control net.Conn
	for {
		control, err = net.DialTimeout("tcp4", proxyAddress, 50*time.Millisecond)
		if err == nil {
			break
		}
		select {
		case <-done:
			t.Fatalf("sing-box exited before opening mixed listener")
		case <-ctx.Done():
			t.Fatal("sing-box did not open mixed listener")
		case <-time.After(20 * time.Millisecond):
		}
	}
	defer control.Close()
	_ = control.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := control.Write([]byte{5, 1, 0}); err != nil {
		t.Fatal(err)
	}
	var greeting [2]byte
	if _, err := io.ReadFull(control, greeting[:]); err != nil || greeting != [2]byte{5, 0} {
		t.Fatalf("SOCKS greeting = %v, %v", greeting, err)
	}
	if _, err := control.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	var bound [10]byte
	if _, err := io.ReadFull(control, bound[:]); err != nil || bound[1] != 0 || bound[3] != 1 {
		t.Fatalf("UDP associate response = %v, %v", bound, err)
	}
	udpAddress := net.JoinHostPort("127.0.0.1", fmt.Sprint(binary.BigEndian.Uint16(bound[8:10])))
	relay, err := net.DialTimeout("udp4", udpAddress, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	_ = relay.SetDeadline(time.Now().Add(3 * time.Second))
	name := dnsmessage.MustNewName("hijack.fixture.test.")
	query := dnsmessage.Message{Header: dnsmessage.Header{ID: 91, RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
	queryWire, err := query.Pack()
	if err != nil {
		t.Fatal(err)
	}
	packet := append([]byte{0, 0, 0, 1, 8, 8, 8, 8, 0, 53}, queryWire...)
	if _, err := relay.Write(packet); err != nil {
		t.Fatal(err)
	}
	response := make([]byte, 4096)
	n, err := relay.Read(response)
	if err != nil {
		t.Fatal(err)
	}
	if len(response) < 10 || response[0] != 0 || response[1] != 0 || response[2] != 0 || binary.BigEndian.Uint16(response[8:10]) != 53 {
		t.Fatalf("unexpected SOCKS UDP reply header: %v", response[:min(n, 16)])
	}
	var answer dnsmessage.Message
	if err := answer.Unpack(response[10:n]); err != nil {
		t.Fatal(err)
	}
	if !answer.Header.Response || len(answer.Answers) != 1 || answer.Answers[0].Body.(*dnsmessage.AResource).A != [4]byte{203, 0, 113, 9} {
		t.Fatalf("unexpected DNS hijack answer: %+v", answer)
	}
	select {
	case <-resolverHits:
	case <-time.After(time.Second):
		t.Fatal("DNS module did not send the hijacked request to the configured resolver")
	}
}

func TestNativeSingBoxRouteConditionsBlockLocalHTTP(t *testing.T) {
	target := nativeProtocolTargets()[1]
	binary := target.binary(t)
	upstreamHits := make(chan struct{}, 4)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamHits <- struct{}{}
		_, _ = w.Write([]byte("unexpected"))
	}))
	defer upstream.Close()
	for _, condition := range []struct {
		name, op, value string
	}{{"source", "source-ip-private", ""}, {"destination", "destination-ip-private", ""}, {"interface", "interface-address", "lo=127.0.0.1/8"}, {"inbound", "inbound", "mixed"}} {
		t.Run(condition.name, func(t *testing.T) {
			reservation, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			port := reservation.Addr().(*net.TCPAddr).Port
			_ = reservation.Close()
			profile := clientProfile()
			profile.Groups, profile.Endpoints = nil, nil
			profile.DefaultAction = domain.ActionRef{Kind: "direct"}
			profile.Runtime.MixedPort = port
			profile.Rules = []domain.PolicyRule{{ID: condition.name, Match: domain.MatchExpression{Op: condition.op, Value: condition.value}, Action: domain.ActionRef{Kind: "reject"}}}
			rendered, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: target.Version}, render.FullConfig)
			if err != nil {
				t.Fatal(err)
			}
			configPath := filepath.Join(t.TempDir(), "sing-box-client.json")
			if err := os.WriteFile(configPath, []byte(rendered.Artifacts[0].Content), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, "run", "-c", configPath)
			logPath := filepath.Join(filepath.Dir(configPath), "sing-box.log")
			logFile, err := os.Create(logPath)
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stdout, cmd.Stderr = logFile, logFile
			if err := cmd.Start(); err != nil {
				logFile.Close()
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() { _ = cmd.Wait(); close(done) }()
			defer func() {
				cancel()
				<-done
				_ = logFile.Close()
				if t.Failed() {
					logs, _ := os.ReadFile(logPath)
					t.Logf("sing-box logs: %s", logs)
				}
			}()
			address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
			for {
				conn, err := net.DialTimeout("tcp4", address, 50*time.Millisecond)
				if err == nil {
					_ = conn.Close()
					break
				}
				select {
				case <-done:
					logs, _ := os.ReadFile(logPath)
					if strings.Contains(string(logs), "netlink") && strings.Contains(string(logs), "operation not permitted") {
						t.Skip("host denies stock sing-box netlink startup")
					}
					t.Fatalf("sing-box did not open mixed listener: %s", logs)
				case <-ctx.Done():
					t.Fatal("sing-box did not open mixed listener before timeout")
				case <-time.After(20 * time.Millisecond):
				}
			}
			proxyURL, _ := url.Parse("http://" + address)
			client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}, Timeout: time.Second}
			response, err := client.Get(upstream.URL)
			if response != nil {
				_ = response.Body.Close()
			}
			if err == nil && response.StatusCode == http.StatusOK {
				status := response.StatusCode
				t.Fatalf("%s route condition did not reject local HTTP request (status %d, hits %d); config: %s", condition.name, status, len(upstreamHits), rendered.Artifacts[0].Content)
			}
		})
	}
	if len(upstreamHits) != 0 {
		t.Fatalf("private IP route conditions forwarded %d requests", len(upstreamHits))
	}
}

func TestNativeClientDomainRegexConfiguration(t *testing.T) {
	for _, target := range nativeProtocolTargets()[:2] {
		t.Run(target.AdapterID+"/"+target.Version, func(t *testing.T) {
			binary := target.binary(t)
			p := clientProfile()
			p.Rules = []domain.PolicyRule{{ID: "regex", Match: domain.MatchExpression{Op: "domain-regex", Value: `^video\.example$`}, Action: domain.ActionRef{Kind: "reject"}}}
			result, err := render.DefaultClients().Render(p, target.Target, render.FullConfig)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "client-config.json")
			if err := os.WriteFile(path, []byte(result.Artifacts[0].Content), 0600); err != nil {
				t.Fatal(err)
			}
			args := []string{"-t", "-d", filepath.Dir(path), "-f", path}
			if target.AdapterID == "sing-box" {
				args = []string{"check", "-c", path}
			}
			if output, err := exec.Command(binary, args...).CombinedOutput(); err != nil {
				t.Fatalf("native %s rejected client domain-regex rule: %v\n%s\n%s", target.AdapterID, err, output, result.Artifacts[0].Content)
			}
		})
	}
	target := nativeClientXrayTarget()
	t.Run("xray/"+target.Version, func(t *testing.T) {
		p := clientProfile()
		p.Groups = nil
		p.DefaultAction = domain.ActionRef{Kind: "direct"}
		p.Rules = []domain.PolicyRule{{ID: "regex", Match: domain.MatchExpression{Op: "domain-regex", Value: `^video\.example$`}, Action: domain.ActionRef{Kind: "reject"}}}
		result, err := render.DefaultClients().Render(p, target.Target, render.FullConfig)
		if err != nil {
			t.Fatal(err)
		}
		target.checkArtifacts(t, result.Artifacts)
	})
}
