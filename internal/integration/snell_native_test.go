//go:build linux

package integration_test

import (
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

func TestNativeSingBoxSnellPrincipalTraffic(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	serverBinary := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	if serverBinary == "" {
		t.Skip("requires ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	}
	var requests atomic.Int64
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, "snell")
	}))
	t.Cleanup(backend.Close)
	for _, clientTarget := range []struct{ version, binary string }{
		{render.ClientSingBoxVersion, os.Getenv("ROUTEWEAVER_SINGBOX_1_14_4_BIN")},
		{render.SingBoxVersion, os.Getenv("ROUTEWEAVER_SINGBOX_BIN")},
	} {
		t.Run("client-"+clientTarget.version, func(t *testing.T) {
			if clientTarget.binary == "" {
				t.Skip("requires client sing-box binary")
			}
			for _, tc := range []struct {
				name         string
				listener     domain.SnellOptions
				reuse        bool
				obfsHost     string
				network      string
				measureReuse bool
			}{
				{name: "v4", listener: domain.SnellOptions{Version: 4}, measureReuse: true},
				{name: "v4-reuse", listener: domain.SnellOptions{Version: 4}, reuse: true, measureReuse: true},
				{name: "v4-tcp-only", listener: domain.SnellOptions{Version: 4}, network: "tcp"},
				{name: "v4-udp-only", listener: domain.SnellOptions{Version: 4}, network: "udp"},
				{name: "v4-http", listener: domain.SnellOptions{Version: 4, ObfsMode: "http"}, reuse: true, obfsHost: "fixture.example"},
				{name: "v6", listener: domain.SnellOptions{Version: 6, Mode: "default"}, measureReuse: true},
				{name: "v6-reuse", listener: domain.SnellOptions{Version: 6, Mode: "default"}, reuse: true, measureReuse: true},
				{name: "v6-tcp-only", listener: domain.SnellOptions{Version: 6}, network: "tcp"},
				{name: "v6-udp-only", listener: domain.SnellOptions{Version: 6}, network: "udp"},
				{name: "v6-unshaped", listener: domain.SnellOptions{Version: 6, Mode: "unshaped"}, reuse: true},
				{name: "v6-unsafe-raw", listener: domain.SnellOptions{Version: 6, Mode: "unsafe-raw"}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					instance := domain.CoreInstance{ID: "snell", HostID: "loopback", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
					c := domain.Connection{Protocol: "snell", Host: "127.0.0.1", Port: reservedUoTTestPort(t), Password: "fixture-endpoint-key",
						Snell: &tc.listener}
					entry := domain.ManagedEndpoint{ID: "entry", InstanceID: instance.ID, Name: "Snell", Authentication: "principals", Connection: c}
					user := domain.ServerPrincipal{SubjectID: "alice", AccountID: "alice", RouteID: "route", CredentialVersion: "v1",
						Credential: domain.PrincipalCredential{Password: "fixture-independent-key"}, Action: domain.ActionRef{Kind: "direct"}}
					program := domain.ServerProgram{
						Instance:          instance,
						Listener:          entry,
						Principals:        []domain.ServerPrincipal{user},
						DefaultAction:     domain.ActionRef{Kind: "reject"},
						DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
					}
					artifacts, err := renderNativeServer(domain.ServerDeploymentIR{
						SchemaVersion: "1.0", ID: "snell", TopologyRevision: "1", Programs: []domain.ServerProgram{program},
					})
					if err != nil {
						t.Fatal(err)
					}
					for i := range artifacts {
						artifacts[i].Path = strings.TrimPrefix(artifacts[i].Path, instance.ID+"/")
					}
					passwordTLSRunOwned(t, instance.ID, render.ManagedSingBoxVersion, serverBinary, artifacts)
					route := domain.PublishedRoute{ID: user.RouteID, Path: domain.RoutePath{Entry: entry.ID}, PublicHost: c.Host, PublicPort: c.Port}
					published, err := domain.PublicPrincipalConnection(route, entry, user)
					if err != nil {
						t.Fatal(err)
					}
					authorization := []bool{true, false}
					if tc.network != "" {
						authorization = []bool{true}
					}
					for _, allowed := range authorization {
						t.Run(fmt.Sprintf("authorized-%t", allowed), func(t *testing.T) {
							connection := published
							if !allowed {
								connection = c
							}
							options := *connection.Snell
							options.Reuse, options.ObfsHost, options.Network = tc.reuse, tc.obfsHost, tc.network
							connection.Snell = &options
							var upstreamConnections atomic.Int64
							if allowed && tc.measureReuse {
								relay, err := net.Listen("tcp4", "127.0.0.1:0")
								if err != nil {
									t.Fatal(err)
								}
								t.Cleanup(func() { relay.Close() })
								upstream := net.JoinHostPort(connection.Host, fmt.Sprint(connection.Port))
								connection.Port = relay.Addr().(*net.TCPAddr).Port
								go func() {
									for {
										accepted, err := relay.Accept()
										if err != nil {
											return
										}
										upstreamConnections.Add(1)
										go relayUoTTestConnection(accepted, upstream)
									}
								}()
							}
							port := reservedUoTTestPort(t)
							profile := domain.ClientProfileIR{SchemaVersion: "1.0", ID: "snell", OwnerID: "user", Name: "Snell", Revision: "1",
								Endpoints:     []domain.ClientEndpoint{{ID: "snell", Name: "Snell", OwnerID: "user", Origin: "imported", Connection: connection}},
								DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "snell"}, Runtime: domain.ClientRuntime{MixedPort: port}}
							client, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: clientTarget.version}, render.FullConfig)
							if err != nil {
								t.Fatal(err)
							}
							client.Artifacts[0].Path = "config.json"
							runUoTCore(t, clientTarget.binary, port, client.Artifacts, []string{"run", "-c", "config.json"})
							address := net.JoinHostPort("127.0.0.1", fmt.Sprint(port))
							proxy := &url.URL{Scheme: "http", Host: address}
							httpClient := &http.Client{Transport: &http.Transport{
								Proxy: http.ProxyURL(proxy), DisableKeepAlives: true,
							}, Timeout: 2 * time.Second}

							tcpRequests := 1
							if allowed && tc.measureReuse {
								tcpRequests = 3
							}
							for range tcpRequests {
								before := requests.Load()
								response, err := httpClient.Get(backend.URL)
								success := false
								if err == nil {
									body, readErr := io.ReadAll(response.Body)
									response.Body.Close()
									success = readErr == nil && response.StatusCode == http.StatusOK && string(body) == "snell"
								}
								tcpAllowed := allowed && tc.network != "udp"
								if success != tcpAllowed || !tcpAllowed && requests.Load() != before {
									t.Fatalf("unexpected Snell TCP result: forwarding=%t request error=%v", success, err)
								}
							}
							if allowed && tc.measureReuse {
								expected := int64(tcpRequests)
								if tc.reuse {
									expected = 1
								}
								if got := upstreamConnections.Load(); got != expected {
									t.Fatalf("Snell opened %d TCP connections for %d requests, want %d", got, tcpRequests, expected)
								}
							}
							assertSOCKSUDPEchoOutcome(t, address, "", "", allowed && tc.network != "tcp")
						})
					}
				})
			}
		})
	}
}
