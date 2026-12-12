//go:build linux

package integration_test

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestNativeXraySS2022PrincipalTraffic(t *testing.T) {
	testNativeSS2022PrincipalTraffic(t, "xray", render.ServerAdapterManagedXray, render.ManagedXrayVersion,
		os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN"))
}

func TestNativeSingBoxSS2022PrincipalTraffic(t *testing.T) {
	testNativeSS2022PrincipalTraffic(t, "sing-box", render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion,
		os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN"))
}

func testNativeSS2022PrincipalTraffic(t *testing.T, core, adapter, version, binary string) {
	t.Helper()
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ","+core+",") {
		t.Skipf("requires explicit local %s process opt-in", core)
	}
	if binary == "" {
		t.Skipf("requires managed %s binary", core)
	}
	clientVersion := render.ClientSingBoxVersion
	clientBinary := os.Getenv("ROUTEWEAVER_SINGBOX_1_14_4_BIN")
	if clientBinary == "" {
		clientVersion = render.SingBoxVersion
		clientBinary = os.Getenv("ROUTEWEAVER_SINGBOX_BIN")
	}
	if clientBinary == "" {
		t.Skip("requires client sing-box binary (ROUTEWEAVER_SINGBOX_1_14_4_BIN or ROUTEWEAVER_SINGBOX_BIN)")
	}
	var requests atomic.Int64
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, "ss2022")
	}))
	t.Cleanup(backend.Close)
	for _, size := range []int{16, 32} {
		method := fmt.Sprintf("2022-blake3-aes-%d-gcm", size*8)
		t.Run(method, func(t *testing.T) {
			key := func(index byte) string {
				raw := make([]byte, size)
				raw[0] = index
				return base64.StdEncoding.EncodeToString(raw)
			}
			instance := domain.CoreInstance{ID: "ss2022", HostID: "loopback", AdapterID: adapter, Version: version}
			connection := domain.Connection{Protocol: "shadowsocks", Host: "127.0.0.1", Port: reservedUoTTestPort(t), Method: method, Password: key(0)}
			program := domain.ServerProgram{Instance: instance,
				Listener:          domain.ManagedEndpoint{ID: "entry", InstanceID: instance.ID, Name: "SS2022", Authentication: "principals", Connection: connection},
				DefaultAction:     domain.ActionRef{Kind: "direct"},
				DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}}
			for i, subject := range []string{"alice", "bob"} {
				program.Principals = append(program.Principals, domain.ServerPrincipal{SubjectID: subject, AccountID: subject, RouteID: "ss", CredentialVersion: "v1",
					Credential: domain.PrincipalCredential{Password: key(byte(i + 1))}, Action: domain.ActionRef{Kind: "direct"}})
			}
			sibling := program
			sibling.Listener.ID = "sibling"
			sibling.Listener.Connection.Port = reservedUoTTestPort(t)
			for sibling.Listener.Connection.Port == connection.Port {
				sibling.Listener.Connection.Port = reservedUoTTestPort(t)
			}
			sibling.Listener.Connection.Password = key(4)
			sibling.Principals = []domain.ServerPrincipal{{
				SubjectID: "carol", AccountID: "carol", RouteID: "ss-sibling", CredentialVersion: "v1",
				Credential: domain.PrincipalCredential{Password: key(5)}, Action: domain.ActionRef{Kind: "direct"},
			}}
			apply, _ := openOwnedFixtureCore(t, instance.ID, instance.AdapterID, instance.Version, binary)
			applyProgram := func(generation uint64) {
				t.Helper()
				material, err := renderNativeServer(domain.ServerDeploymentIR{
					SchemaVersion: "1.0", ID: "ss2022", TopologyRevision: fmt.Sprintf("topology-%d", generation), Programs: []domain.ServerProgram{program, sibling},
				})
				if err != nil {
					t.Fatal(err)
				}
				for i := range material {
					material[i].Path = strings.TrimPrefix(material[i].Path, instance.ID+"/")
				}
				state, err := apply(generation, material)
				requireOwnedActivation(t, instance.ID, state, err)
			}
			startClient := func(t *testing.T, c domain.Connection, index byte) *url.URL {
				t.Helper()
				if index != 0 {
					c.Password += ":" + key(index)
				}
				port := reservedUoTTestPort(t)
				profile := domain.ClientProfileIR{SchemaVersion: "1.0", ID: "ss", OwnerID: "user", Name: "SS2022", Revision: "1",
					Endpoints:     []domain.ClientEndpoint{{ID: "ss", Name: "SS2022", OwnerID: "user", Origin: "imported", Connection: c}},
					DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "ss"}, Runtime: domain.ClientRuntime{MixedPort: port}}
				result, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: clientVersion}, render.FullConfig)
				if err != nil {
					t.Fatal(err)
				}
				result.Artifacts[0].Path = "config.json"
				runUoTCore(t, clientBinary, port, result.Artifacts, []string{"run", "-c", "config.json"})
				return &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", port)}
			}
			checkCredential := func(name string, c domain.Connection, index byte, allowed bool) {
				t.Run(name, func(t *testing.T) {
					proxy := startClient(t, c, index)
					client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}, Timeout: 2 * time.Second}
					before := requests.Load()
					response, err := client.Get(backend.URL)
					success := false
					if err == nil {
						defer response.Body.Close()
						body, readErr := io.ReadAll(response.Body)
						success = readErr == nil && response.StatusCode == http.StatusOK && string(body) == "ss2022"
					}
					if !allowed && requests.Load() != before {
						t.Fatal("unauthorized credential reached the backend")
					}
					if success != allowed {
						t.Fatalf("unexpected principal forwarding outcome: success=%t request error=%v", success, err)
					}
					assertSOCKSUDPEchoOutcome(t, proxy.Host, "", "", core == "sing-box" && allowed)
				})
			}
			applyProgram(1)
			checkCredential("alice", connection, 1, true)
			checkCredential("bob", connection, 2, true)
			checkCredential("unknown", connection, 3, false)
			checkCredential("endpoint-only", connection, 0, false)
			checkCredential("sibling-carol", sibling.Listener.Connection, 5, true)
			checkCredential("sibling-key-at-entry", connection, 5, false)
			checkCredential("entry-key-at-sibling", sibling.Listener.Connection, 2, false)
			bobProxy := startClient(t, connection, 2)
			tunnel, reader := openSS2022TestTunnel(t, bobProxy.Host, strings.TrimPrefix(backend.URL, "http://"))
			var bobUDP func(string, bool)
			if core == "sing-box" {
				bobUDP = openSOCKSUDPEcho(t, bobProxy.Host, "", "")
				bobUDP("before-revocation", true)
			}
			program.Principals = program.Principals[:1]
			applyProgram(2)
			if err := tunnel.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := reader.Peek(1); err != io.EOF {
				t.Fatalf("revocation did not close Bob's existing TCP tunnel: %v", err)
			}
			if bobUDP != nil {
				bobUDP("after-revocation", false)
			}
			checkCredential("retained-alice", connection, 1, true)
			checkCredential("revoked-bob", connection, 2, false)
			checkCredential("retained-sibling-carol", sibling.Listener.Connection, 5, true)
		})
	}
}

func openSS2022TestTunnel(t *testing.T, proxy, destination string) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", proxy, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", destination, destination); err != nil {
		t.Fatal(err)
	}
	connected, err := http.ReadResponse(reader, &http.Request{Method: "CONNECT"})
	if err != nil || connected.StatusCode != http.StatusOK {
		t.Fatalf("proxy did not establish TCP tunnel: %v", err)
	}
	if _, err := fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s\r\n\r\n", destination); err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(reader, &http.Request{Method: "GET"})
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK || string(body) != "ss2022" || response.Close {
		t.Fatal("Bob's pre-revocation tunnel did not carry an open HTTP connection")
	}
	if err := conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Peek(1); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("Bob's TCP tunnel did not stay open before revocation: %v", err)
	}
	return conn, reader
}
