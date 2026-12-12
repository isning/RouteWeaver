package render_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/net/proxy"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestNativeXrayNodeConfigurations(t *testing.T) {
	tls := &domain.TLSOptions{Enabled: true, ServerName: "proxy.example"}
	profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{
		{ID: "socks", Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.1", Port: 1080}},
		{ID: "http", Connection: domain.Connection{Protocol: "http", Host: "192.0.2.1", Port: 1080, TLS: tls}},
		{ID: "ss", Connection: domain.Connection{Protocol: "shadowsocks", Host: "192.0.2.1", Port: 443, Method: "aes-128-gcm", Password: "synthetic-fixture"}},
		{ID: "trojan", Connection: domain.Connection{Protocol: "trojan", Host: "192.0.2.1", Port: 443, Password: "synthetic-fixture", TLS: tls}},
		{ID: "vless", Connection: domain.Connection{Protocol: "vless", Host: "192.0.2.1", Port: 443, UUID: "00000000-0000-4000-8000-000000000004", TLS: tls}},
		{ID: "vmess", Connection: domain.Connection{Protocol: "vmess", Host: "192.0.2.1", Port: 443, UUID: "00000000-0000-4000-8000-000000000005", TLS: tls, Transport: &domain.TransportOptions{Type: "ws", Path: "/ws", MaxEarlyData: 2048, EarlyDataHeaderName: "Sec-WebSocket-Protocol"}}},
	}}
	names := make(map[string]string)
	for _, endpoint := range profile.Endpoints {
		names[endpoint.ID] = endpoint.ID
	}
	var configs []json.RawMessage
	if err := json.Unmarshal([]byte(render.XrayNodeConfigs(profile, names)), &configs); err != nil || len(configs) != len(profile.Endpoints) {
		t.Fatalf("invalid Xray node export: %v", err)
	}
	target := nativeClientXrayTarget()
	t.Run(target.Version, func(t *testing.T) {
		binary := target.binary(t)
		t.Run("SOCKS relay", func(t *testing.T) { checkXrayNodeSOCKSRelay(t, binary) })
		t.Run("WebSocket early data", func(t *testing.T) {
			checkXrayNodeWebSocketEarlyData(t, nativeManagedServerTargets()[0].binary(t))
		})
		for index, config := range configs {
			t.Run(profile.Endpoints[index].ID, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "client.json")
				if err := os.WriteFile(path, config, 0600); err != nil {
					t.Fatal(err)
				}
				if output, err := exec.Command(binary, "run", "-test", "-config", path).CombinedOutput(); err != nil {
					t.Fatalf("Xray rejected client config: %v %s", err, output)
				}
			})
		}
	})
}

func checkXrayNodeSOCKSRelay(t *testing.T, binary string) {
	t.Helper()
	upstream, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	go serveSocketOptionsSOCKSEcho(upstream, make(chan net.TCPAddr, 1))
	profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "node", Connection: domain.Connection{
		Protocol: "socks", Host: "127.0.0.1", Port: upstream.Addr().(*net.TCPAddr).Port,
	}}}}
	address := startXrayNodeClient(t, binary, profile)
	dialer, err := proxy.SOCKS5("tcp", address, nil, &net.Dialer{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := dialer.Dial("tcp", "192.0.2.17:443")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := conn.Write([]byte("echo")); err != nil {
		t.Fatal(err)
	}
	var echo [4]byte
	if _, err := io.ReadFull(conn, echo[:]); err != nil || string(echo[:]) != "echo" {
		t.Fatalf("Xray did not relay through the published outbound: %v", err)
	}
}

func checkXrayNodeWebSocketEarlyData(t *testing.T, managedBinary string) {
	ir := stockDestinationProgram("vless")
	program := &ir.Programs[0]
	program.Listener.Connection.Transport = &domain.TransportOptions{Type: "ws", Path: "/relay"}
	program.Egress = nil
	program.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
	reservation, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener := reservation.Addr().String()
	program.Listener.Connection.Port = reservation.Addr().(*net.TCPAddr).Port
	reservation.Close()
	artifacts, err := renderNativeServer(ir)
	if err != nil || len(artifacts) != 2 {
		t.Fatalf("cannot render managed Xray WebSocket listener: %v", err)
	}
	startManagedServerProcess(t, managedBinary, artifacts, listener)
	forward := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: listener})
	echo, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		conn, err := echo.Accept()
		if err == nil {
			defer conn.Close()
			_, _ = io.Copy(conn, conn)
		}
	}()
	requests := make(chan *http.Request, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case requests <- r.Clone(context.Background()):
		default:
		}
		forward.ServeHTTP(w, r)
	}))
	defer server.Close()
	connection := domain.Connection{
		Protocol: "vless", Host: "127.0.0.1", Port: server.Listener.Addr().(*net.TCPAddr).Port,
		UUID: "00000000-0000-4000-8000-000000000001",
		Transport: &domain.TransportOptions{Type: "ws", Path: "/relay?channel=example",
			MaxEarlyData: 2048, EarlyDataHeaderName: "Sec-WebSocket-Protocol"},
	}
	egress := stockDestinationProgram("socks")
	exit := &egress.Programs[0]
	exit.Egress = nil
	exit.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
	exit.Connectors = []domain.ServerConnector{{ID: "ws-upstream", Connection: connection}}
	exit.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "ws-upstream"}
	exit.Principals[0].Action = exit.DefaultAction
	reservation, err = net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reservation.Addr().String()
	exit.Listener.Connection.Port = reservation.Addr().(*net.TCPAddr).Port
	reservation.Close()
	artifacts, err = renderNativeServer(egress)
	if err != nil || len(artifacts) != 2 {
		t.Fatalf("cannot render managed Xray WebSocket connector: %v", err)
	}
	startManagedServerProcess(t, managedBinary, artifacts, address)
	auth := &proxy.Auth{User: exit.Principals[0].Credential.Username, Password: exit.Principals[0].Credential.Password}
	dialer, err := proxy.SOCKS5("tcp", address, auth, &net.Dialer{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := dialer.Dial("tcp", echo.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := conn.Write([]byte("early-fixture")); err != nil {
		t.Fatal(err)
	}
	select {
	case request := <-requests:
		if request.URL.RequestURI() != "/relay?channel=example" || request.Header.Get("Upgrade") != "websocket" {
			t.Fatal("unexpected WebSocket upgrade request")
		}
		earlyData, err := base64.RawURLEncoding.DecodeString(request.Header.Get("Sec-WebSocket-Protocol"))
		if err != nil || !bytes.HasSuffix(earlyData, []byte("early-fixture")) {
			t.Fatal("Xray did not send the payload in the WebSocket upgrade")
		}
	case <-time.After(time.Second):
		t.Fatal("Xray did not attempt the WebSocket upgrade")
	}
	reply := make([]byte, len("early-fixture"))
	if _, err := io.ReadFull(conn, reply); err != nil || string(reply) != "early-fixture" {
		t.Fatalf("early payload did not complete a round trip: %v", err)
	}
}

func startXrayNodeClient(t *testing.T, binary string, profile domain.ClientProfileIR) string {
	t.Helper()
	var configs []map[string]any
	if err := json.Unmarshal([]byte(render.XrayNodeConfigs(profile, map[string]string{"node": "Local echo"})), &configs); err != nil || len(configs) != 1 {
		t.Fatalf("cannot render echo client: %v", err)
	}
	return startXrayNodeProcess(t, binary, configs[0])
}

func startXrayNodeProcess(t *testing.T, binary string, config map[string]any) string {
	t.Helper()
	portReservation, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := portReservation.Addr().String()
	config["inbounds"].([]any)[0].(map[string]any)["port"] = portReservation.Addr().(*net.TCPAddr).Port
	portReservation.Close()
	body, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "client.json")
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, binary, "run", "-config", path)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = cmd.Wait() })
	for ctx.Err() == nil {
		probe, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			probe.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if ctx.Err() != nil {
		t.Fatal("Xray listener did not start")
	}
	return address
}
