//go:build linux

package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

// Independently owned processes exercise named connectors, not flattened
// egress. Restarting the entry after stopping transit discards AnyTLS sessions.
func TestNativeAnyTLSViaSOCKSLoopback(t *testing.T)     { nativeAnyTLSViaLoopback(t, "socks") }
func TestNativeAnyTLSViaTrojanLoopback(t *testing.T)    { nativeAnyTLSViaLoopback(t, "trojan") }
func TestNativeAnyTLSViaTwoTrojanLoopback(t *testing.T) { nativeAnyTLSViaLoopback(t, "trojan2") }
func TestNativeAnyTLSViaVLESSLoopback(t *testing.T)     { nativeAnyTLSViaLoopback(t, "vless") }
func nativeAnyTLSViaLoopback(t *testing.T, relay string) {
	t.Helper()
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	if relay != "socks" && !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("requires explicit Xray relay process opt-in")
	}
	binary := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	if binary == "" {
		t.Skip("requires ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	}
	caPath, certificate, key := loopbackCertificate(t)
	port := func() int {
		l, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	entryPort, transitPort, exitPort := port(), port(), port()
	socks := func(p int) domain.Connection {
		return domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: p, Username: "fixture", Password: "local-only"}
	}
	anytls := domain.Connection{Protocol: "anytls", Host: "127.0.0.1", Port: exitPort, Password: "synthetic-chain-password", TLS: &domain.TLSOptions{Enabled: true, ServerName: "localhost"}}
	program := func(id string, c domain.Connection) domain.ServerProgram {
		return domain.ServerProgram{
			Instance:          domain.CoreInstance{ID: id, HostID: "local-host", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
			Listener:          domain.ManagedEndpoint{ID: id + "-listener", InstanceID: id, Name: id, Connection: c},
			DefaultAction:     domain.ActionRef{Kind: "direct"},
			DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
		}
	}
	exit := program("exit", anytls)
	exit.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: certificate, PrivateKeyPEM: key}
	transit := program("transit", socks(transitPort))
	if relay != "socks" {
		transit.Listener.Connection = domain.Connection{Protocol: "trojan", Host: "127.0.0.1", Port: transitPort, Password: "synthetic-relay-password", TLS: &domain.TLSOptions{Enabled: true, ServerName: "localhost"}}
		transit.Instance.AdapterID = render.ServerAdapterManagedXray
		transit.Instance.Version = render.ManagedXrayVersion
		transit.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: certificate, PrivateKeyPEM: key}
		// Only this loopback fixture permits the private AnyTLS endpoint.
		transit.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
	}
	if relay == "vless" {
		transit.Listener.Connection.Protocol = "vless"
		transit.Listener.Connection.Password = ""
		transit.Listener.Connection.UUID = "00000000-0000-4000-8000-000000000091"
	}
	entry := program("entry", socks(entryPort))
	entry.Connectors = []domain.ServerConnector{{ID: "a-anytls", Via: "z-relay", Connection: anytls}, {ID: "z-relay", Connection: transit.Listener.Connection}}
	entry.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "a-anytls"}
	programs := []domain.ServerProgram{exit, transit}
	if relay == "trojan2" {
		first := transit
		first.Instance.ID = "first-relay"
		first.Listener.ID = "first-relay-listener"
		first.Listener.InstanceID = "first-relay"
		first.Listener.Connection.Port = port()
		first.Listener.Connection.Password = "synthetic-first-relay-password"
		entry.Connectors[1].Via = "m-first-relay"
		entry.Connectors = append(entry.Connectors, domain.ServerConnector{ID: "m-first-relay", Connection: first.Listener.Connection})
		programs = append(programs, first)
	}
	programs = append(programs, entry)
	material, err := renderNativeServer(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "anytls-chain", TopologyRevision: "1", Programs: programs})
	if err != nil {
		t.Fatal(err)
	}
	grouped := map[string][]domain.Artifact{}
	for _, a := range material {
		id, path, ok := strings.Cut(a.Path, "/")
		if !ok {
			t.Fatal("unscoped artifact")
		}
		grouped[id] = append(grouped[id], domain.Artifact{Path: path, Content: a.Content})
	}
	ca, err := os.ReadFile(caPath)
	if err != nil {
		t.Fatal(err)
	}
	for i, a := range grouped["entry"] {
		if a.Path != "config.json" {
			continue
		}
		var config map[string]any
		if err = json.Unmarshal([]byte(a.Content), &config); err != nil {
			t.Fatal(err)
		}
		for _, raw := range config["outbounds"].([]any) {
			out := raw.(map[string]any)
			if out["type"] == "anytls" {
				if out["detour"] != "z-relay" {
					t.Fatal("named detour lost")
				}
			}
			if out["type"] == "anytls" || out["type"] == "trojan" || out["type"] == "vless" {
				out["tls"].(map[string]any)["certificate_path"] = "fixture-ca.pem"
			}
		}
		b, e := json.Marshal(config)
		if e != nil {
			t.Fatal(e)
		}
		grouped["entry"][i].Content = string(b)
	}
	grouped["entry"] = append(grouped["entry"], domain.Artifact{Path: "fixture-ca.pem", Content: string(ca)})
	transitBinary := binary
	if relay != "socks" {
		transitBinary = os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN")
		if transitBinary == "" {
			t.Skip("requires ROUTEWEAVER_MANAGED_XRAY_BIN")
		}
	}
	// Start Xray relays before sing-box so their own parser/startup is checked.
	stages := []string{"transit"}
	if relay == "trojan2" {
		stages = append(stages, "first-relay")
	}
	stages = append(stages, "exit")
	startStage := func(id string) func() {
		if id == "exit" {
			return passwordTLSRunOwned(t, id, render.ManagedSingBoxVersion, binary, grouped[id])
		}
		return passwordTLSRunOwnedAdapter(t, id, transit.Instance.AdapterID, transit.Instance.Version, transitBinary, grouped[id])
	}
	stops := map[string]func(){}
	for _, id := range stages {
		stops[id] = startStage(id)
	}
	stopEntry := passwordTLSRunOwned(t, "entry", render.ManagedSingBoxVersion, binary, grouped["entry"])
	var hits atomic.Int64
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		io.WriteString(w, "anytls-via-relay-payload")
	}))
	defer origin.Close()
	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(_ context.Context, network, address string) (net.Conn, error) {
		host, p, e := net.SplitHostPort(address)
		if e != nil {
			return nil, e
		}
		n, e := strconv.Atoi(p)
		if e != nil {
			return nil, e
		}
		return socksConnectDestination(fmt.Sprintf("127.0.0.1:%d", entryPort), host, n)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 4 * time.Second}
	request := func() (string, error) {
		r, e := client.Get(origin.URL)
		if e != nil {
			return "", e
		}
		defer r.Body.Close()
		b, e := io.ReadAll(r.Body)
		return string(b), e
	}
	if body, e := request(); e != nil || body != "anytls-via-relay-payload" || hits.Load() != 1 {
		t.Fatalf("named chain roundtrip: body=%q error=%v hits=%d", body, e, hits.Load())
	}
	anyTLSChainUDP(t, fmt.Sprintf("127.0.0.1:%d", entryPort))
	// Each stopped peer must independently break the route. Fresh entries
	// discard AnyTLS sessions; full restoration proves no prior failure lingers.
	for i, id := range stages {
		before := hits.Load()
		stopEntry()
		stops[id]()
		stopEntry = passwordTLSRunOwned(t, fmt.Sprintf("negative-entry-%d", i), render.ManagedSingBoxVersion, binary, grouped["entry"])
		if body, e := request(); e == nil || hits.Load() != before {
			t.Fatalf("stopped %s bypassed: body=%q error=%v hits=%d", id, body, e, hits.Load())
		}
		stopEntry()
		stops[id] = startStage(id)
		stopEntry = passwordTLSRunOwned(t, fmt.Sprintf("restored-entry-%d", i), render.ManagedSingBoxVersion, binary, grouped["entry"])
		if body, e := request(); e != nil || body != "anytls-via-relay-payload" || hits.Load() != before+1 {
			t.Fatalf("restored %s chain: body=%q error=%v hits=%d", id, body, e, hits.Load())
		}
		anyTLSChainUDP(t, fmt.Sprintf("127.0.0.1:%d", entryPort))
	}
}

// SOCKS UDP ASSOCIATE -> AnyTLS UoT -> UDP echo; either relay carries TCP only.
func anyTLSChainUDP(t *testing.T, entry string) {
	t.Helper()
	assertSOCKSUDPEcho(t, entry, "fixture", "local-only")
}

func assertSOCKSUDPEcho(t *testing.T, entry, username, password string) {
	t.Helper()
	assertSOCKSUDPEchoOutcome(t, entry, username, password, true)
}

func assertSOCKSUDPEchoOutcome(t *testing.T, entry, username, password string, allowed bool) {
	t.Helper()
	probe := openSOCKSUDPEcho(t, entry, username, password)
	probe("routed-udp-payload", allowed)
}

func openSOCKSUDPEcho(t *testing.T, entry, username, password string) func(string, bool) {
	t.Helper()
	probe := openSOCKSUDPBatchEcho(t, entry, username, password)
	return func(payload string, allowed bool) {
		t.Helper()
		probe([]string{payload}, allowed)
	}
}

func openSOCKSUDPBatchEcho(t *testing.T, entry, username, password string) func([]string, bool) {
	t.Helper()
	var received sync.Map
	echo, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { echo.Close() })
	go func() {
		b := make([]byte, 2048)
		for {
			n, address, err := echo.ReadFrom(b)
			if err != nil {
				return
			}
			received.Store(string(b[:n]), true)
			if _, err := echo.WriteTo(b[:n], address); err != nil {
				return
			}
		}
	}()
	control, err := net.DialTimeout("tcp", entry, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { control.Close() })
	control.SetDeadline(time.Now().Add(4 * time.Second))
	exchange := func(request []byte, n int) []byte {
		t.Helper()
		if _, e := control.Write(request); e != nil {
			t.Fatal(e)
		}
		b := make([]byte, n)
		if _, e := io.ReadFull(control, b); e != nil {
			t.Fatal(e)
		}
		return b
	}
	method := byte(0)
	if username != "" {
		method = 2
	}
	if b := exchange([]byte{5, 1, method}, 2); b[0] != 5 || b[1] != method {
		t.Fatalf("UDP SOCKS negotiation: %v", b)
	}
	if method == 2 {
		auth := append([]byte{1, byte(len(username))}, username...)
		auth = append(auth, byte(len(password)))
		auth = append(auth, password...)
		if b := exchange(auth, 2); b[1] != 0 {
			t.Fatalf("UDP SOCKS authentication: %v", b)
		}
	}
	reply := exchange([]byte{5, 3, 0, 1, 127, 0, 0, 1, 0, 0}, 4)
	if reply[0] != 5 || reply[1] != 0 {
		t.Fatalf("UDP associate rejected: %v", reply)
	}
	var host string
	switch reply[3] {
	case 1:
		b := make([]byte, 4)
		if _, err = io.ReadFull(control, b); err != nil {
			t.Fatal(err)
		}
		host = net.IP(b).String()
	case 4:
		b := make([]byte, 16)
		if _, err = io.ReadFull(control, b); err != nil {
			t.Fatal(err)
		}
		host = net.IP(b).String()
	default:
		t.Fatalf("unexpected UDP relay address type %d", reply[3])
	}
	p := make([]byte, 2)
	if _, err = io.ReadFull(control, p); err != nil {
		t.Fatal(err)
	}
	if net.ParseIP(host).IsUnspecified() {
		host = "127.0.0.1"
	}
	relay := net.JoinHostPort(host, strconv.Itoa(int(p[0])<<8|int(p[1])))
	c, err := net.DialTimeout("udp", relay, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if err := control.SetDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	target := echo.LocalAddr().(*net.UDPAddr)
	return func(payloads []string, allowed bool) {
		t.Helper()
		if err := c.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		packets := make(map[string]bool)
		ordered := make([]string, 0, len(payloads))
		for _, payload := range payloads {
			packet := string(append([]byte{0, 0, 0, 1, 127, 0, 0, 1, byte(target.Port >> 8), byte(target.Port)}, payload...))
			packets[packet] = false
			ordered = append(ordered, packet)
		}
		remaining := len(packets)
		response := make([]byte, 2048)
		timeout := 3 * time.Second
		if !allowed {
			timeout = 500 * time.Millisecond
		}
		deadline := time.Now().Add(timeout)
	probe:
		for {
			if err := c.SetReadDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
				t.Fatal(err)
			}
			for _, packet := range ordered {
				if _, err := c.Write([]byte(packet)); err != nil {
					if !allowed && errors.Is(err, syscall.ECONNREFUSED) {
						break probe
					}
					t.Fatal(err)
				}
			}
			n, err := c.Read(response)
			if err == nil {
				if !allowed {
					t.Fatal("unauthorized UDP traffic received a response")
				}
				packet := string(response[:n])
				seen, expected := packets[packet]
				if !expected {
					t.Fatalf("unexpected UDP payload/address (%d bytes)", n)
				}
				if !seen {
					remaining--
					packets[packet] = true
				}
				if remaining == 0 {
					return
				}
				continue
			}
			refused := errors.Is(err, syscall.ECONNREFUSED) && !allowed
			timeout, ok := err.(net.Error)
			if !refused && (!ok || !timeout.Timeout()) {
				t.Fatalf("proxied UDP roundtrip: %v", err)
			}
			if refused || time.Now().After(deadline) {
				if allowed {
					t.Fatalf("proxied UDP roundtrip: %v", err)
				}
				break
			}
			// UDP can drop the first datagram while the local proxy finishes startup.
		}
		for _, payload := range payloads {
			if _, exists := received.Load(payload); exists {
				t.Fatal("unauthorized UDP traffic reached the backend")
			}
		}
	}
}
