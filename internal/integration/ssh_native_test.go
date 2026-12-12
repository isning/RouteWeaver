//go:build linux

package integration_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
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

	"golang.org/x/crypto/ssh"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

const fixtureSSHVersion = "SSH-2.0-RouteWeaver_Fixture"

func TestNativeSingBoxSSHForwarding(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	var requests atomic.Int64
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, "ssh-fixture-response")
	}))
	t.Cleanup(backend.Close)
	signer := fixtureSSHSigner(t)
	_, clientKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientSigner, err := ssh.NewSignerFromKey(clientKey)
	if err != nil {
		t.Fatal(err)
	}
	keyBlock, err := ssh.MarshalPrivateKeyWithPassphrase(clientKey, "", []byte("fixture-passphrase"))
	if err != nil {
		t.Fatal(err)
	}
	privateKey := string(pem.EncodeToMemory(keyBlock))
	listener := serveFixtureSSH(t, signer, clientSigner.PublicKey(), strings.TrimPrefix(backend.URL, "http://"))
	for _, mode := range []string{"client", "server", "client-key", "server-key", "client-fallback", "server-fallback"} {
		t.Run(mode, func(t *testing.T) {
			path, _, _ := strings.Cut(mode, "-")
			type targetSpec struct {
				name, version, binary string
			}
			var targets []targetSpec
			if path == "server" {
				targets = []targetSpec{{
					name:    render.ManagedSingBoxVersion,
					version: render.ManagedSingBoxVersion,
					binary:  os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN"),
				}}
			} else {
				targets = []targetSpec{
					{name: "client-" + render.ClientSingBoxVersion, version: render.ClientSingBoxVersion, binary: os.Getenv("ROUTEWEAVER_SINGBOX_1_14_4_BIN")},
					{name: "client-" + render.SingBoxVersion, version: render.SingBoxVersion, binary: os.Getenv("ROUTEWEAVER_SINGBOX_BIN")},
				}
			}
			for _, target := range targets {
				t.Run(target.name, func(t *testing.T) {
					if target.binary == "" {
						t.Skip("sing-box binary is not configured")
					}
					type handshakeCase struct {
						name         string
						wrongHostKey bool
						alter        func(*domain.SSHAlgorithms)
					}
					cases := []handshakeCase{{name: "matching host key"}, {name: "wrong host key", wrongHostKey: true}}
					if mode == "client" {
						cases = append(cases,
							handshakeCase{name: "incompatible host key algorithm", alter: func(a *domain.SSHAlgorithms) { a.HostKeyAlgorithms = []string{"rsa-sha2-256"} }},
							handshakeCase{name: "incompatible cipher", alter: func(a *domain.SSHAlgorithms) { a.Ciphers = []string{"aes256-ctr"} }},
							handshakeCase{name: "incompatible MAC", alter: func(a *domain.SSHAlgorithms) { a.MACs = []string{"hmac-sha2-512"} }},
							handshakeCase{name: "incompatible key exchange", alter: func(a *domain.SSHAlgorithms) { a.KeyExchanges = []string{"ecdh-sha2-nistp256"} }},
						)
					}
					for _, tc := range cases {
						name := tc.name
						mismatch := tc.wrongHostKey || tc.alter != nil
						hostKeys := []string{strings.TrimSpace(string(ssh.MarshalAuthorizedKey(fixtureSSHSigner(t).PublicKey())))}
						if !tc.wrongHostKey {
							hostKeys = append(hostKeys, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))+" local fixture")
						}
						t.Run(name, func(t *testing.T) {
							portReservation, err := net.Listen("tcp4", "127.0.0.1:0")
							if err != nil {
								t.Fatal(err)
							}
							port := portReservation.Addr().(*net.TCPAddr).Port
							c := domain.Connection{Protocol: "ssh", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
								Username: "fixture", Password: "fixture-only", SSHHostKey: strings.Join(hostKeys, "\n"),
								SSHAlgorithms: &domain.SSHAlgorithms{
									HostKeyAlgorithms: []string{"ssh-ed25519"}, Ciphers: []string{"aes128-ctr"},
									MACs: []string{"hmac-sha2-256"}, KeyExchanges: []string{"curve25519-sha256"},
									ClientVersion: fixtureSSHVersion,
								}}
							if tc.alter != nil {
								tc.alter(c.SSHAlgorithms)
							}
							if strings.HasSuffix(mode, "-key") || strings.HasSuffix(mode, "-fallback") {
								c.Password = ""
								if strings.HasSuffix(mode, "-fallback") {
									c.Password = "incorrect-fixture-password"
								}
								c.SSHPrivateKey = privateKey
								c.SSHPrivateKeyPassphrase = "fixture-passphrase"
							}
							material := renderSSHFixture(t, path, target.version, port, c)
							if err := portReservation.Close(); err != nil {
								t.Fatal(err)
							}
							if path == "server" {
								passwordTLSRunOwned(t, "ssh-"+mode, target.version, target.binary, material)
							} else {
								passwordTLSRunClient(t, target.binary, material)
							}
							proxy := &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", port)}
							if strings.HasPrefix(mode, "server") {
								proxy.User = url.UserPassword("entry", "fixture-only")
							}
							var ready net.Conn
							var readyErr error
							readyDeadline := time.Now().Add(5 * time.Second)
							for time.Now().Before(readyDeadline) {
								ready, readyErr = net.DialTimeout("tcp4", proxy.Host, 100*time.Millisecond)
								if readyErr == nil {
									break
								}
								time.Sleep(25 * time.Millisecond)
							}
							if readyErr != nil {
								t.Fatal("activated SSH forwarding listener is unavailable:", readyErr)
							}
							ready.Close()
							client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}, Timeout: 3 * time.Second}
							before := requests.Load()
							if mismatch {
								defer func() {
									if requests.Load() != before {
										t.Error("incompatible SSH handshake allowed a request to reach the backend")
									}
								}()
							}
							response, err := client.Get(backend.URL)
							if err != nil {
								if mismatch {
									return
								}
								t.Fatal(err)
							}
							defer response.Body.Close()
							body, err := io.ReadAll(response.Body)
							success := err == nil && response.StatusCode == http.StatusOK && string(body) == "ssh-fixture-response"
							if success == mismatch {
								t.Fatalf("unexpected forwarding result for %s: status=%d body=%q err=%v", name, response.StatusCode, body, err)
							}
						})
					}
				})
			}
		})
	}
}

func renderSSHFixture(t *testing.T, mode, version string, port int, c domain.Connection) []domain.Artifact {
	t.Helper()
	if mode == "server" {
		instance := domain.CoreInstance{ID: "ssh-server", HostID: "local-host", AdapterID: render.ServerAdapterManagedSingBox, Version: version}
		listener := domain.ManagedEndpoint{ID: "entry", InstanceID: instance.ID, Name: "Entry",
			Connection: domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: port, Username: "entry", Password: "fixture-only"}}
		program := domain.ServerProgram{
			Instance:          instance,
			Listener:          listener,
			Connectors:        []domain.ServerConnector{{ID: "ssh-exit", Connection: c}},
			DefaultAction:     domain.ActionRef{Kind: "forward", Ref: "ssh-exit"},
			DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
		}
		material, err := renderNativeServer(domain.ServerDeploymentIR{
			SchemaVersion: "1.0", ID: "ssh", TopologyRevision: "1", Programs: []domain.ServerProgram{program},
		})
		if err != nil {
			t.Fatal(err)
		}
		for i := range material {
			material[i].Path = strings.TrimPrefix(material[i].Path, instance.ID+"/")
		}
		return material
	}

	profile := domain.ClientProfileIR{SchemaVersion: "1.0", ID: "ssh", OwnerID: "user", Name: "SSH", Revision: "1",
		Endpoints:     []domain.ClientEndpoint{{ID: "ssh", Name: "SSH", OwnerID: "user", Origin: "imported", Connection: c}},
		DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "ssh"}, Runtime: domain.ClientRuntime{MixedPort: port}}
	result, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: version}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	result.Artifacts[0].Path = "config.json"
	return result.Artifacts
}

func fixtureSSHSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func serveFixtureSSH(t *testing.T, signer ssh.Signer, clientKey ssh.PublicKey, backend string) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	config := &ssh.ServerConfig{Config: ssh.Config{
		Ciphers: []string{"aes128-ctr"}, MACs: []string{"hmac-sha2-256"}, KeyExchanges: []string{"curve25519-sha256"},
	}, PasswordCallback: func(user ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if user.User() != "fixture" || string(user.ClientVersion()) != fixtureSSHVersion || string(password) != "fixture-only" {
			return nil, fmt.Errorf("incorrect fixture credentials")
		}
		return nil, nil
	}}
	config.PublicKeyCallback = func(user ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if user.User() != "fixture" || string(user.ClientVersion()) != fixtureSSHVersion || !bytes.Equal(key.Marshal(), clientKey.Marshal()) {
			return nil, fmt.Errorf("incorrect fixture key")
		}
		return nil, nil
	}
	config.AddHostKey(signer)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(5 * time.Second))
				_, channels, requests, err := ssh.NewServerConn(conn, config)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(requests)
				for incoming := range channels {
					if incoming.ChannelType() != "direct-tcpip" {
						incoming.Reject(ssh.UnknownChannelType, "fixture only supports TCP forwarding")
						continue
					}
					var target struct {
						Host       string
						Port       uint32
						OriginHost string
						OriginPort uint32
					}
					if ssh.Unmarshal(incoming.ExtraData(), &target) != nil || fmt.Sprintf("%s:%d", target.Host, target.Port) != backend {
						incoming.Reject(ssh.Prohibited, "fixture only forwards to its local backend")
						continue
					}
					channel, requests, err := incoming.Accept()
					if err != nil {
						continue
					}
					go ssh.DiscardRequests(requests)
					go func() {
						defer channel.Close()
						upstream, err := net.DialTimeout("tcp", backend, time.Second)
						if err != nil {
							return
						}
						defer upstream.Close()
						go func() { io.Copy(upstream, channel); upstream.(*net.TCPConn).CloseWrite() }()
						io.Copy(channel, upstream)
					}()
				}
			}()
		}
	}()
	return listener
}

func TestNativeSingBoxMultiListenerSSHKeyFiles(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit local sing-box process opt-in")
	}
	binary := os.Getenv("ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	if binary == "" {
		t.Skip("requires ROUTEWEAVER_MANAGED_SINGBOX_BIN")
	}
	instance := domain.CoreInstance{ID: "ssh-multi", HostID: "local-host", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	deployment := domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "ssh-multi", TopologyRevision: "1"}
	backends := map[string]string{}
	bindings := []net.Listener{}
	for _, id := range []string{"entry-one", "entry-two"} {
		backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, id)
		}))
		t.Cleanup(backend.Close)
		backends[id] = backend.URL

		_, privateKey, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		clientKey, err := ssh.NewSignerFromKey(privateKey)
		if err != nil {
			t.Fatal(err)
		}
		block, err := ssh.MarshalPrivateKeyWithPassphrase(privateKey, "", []byte(id))
		if err != nil {
			t.Fatal(err)
		}
		hostKey := fixtureSSHSigner(t)
		remote := serveFixtureSSH(t, hostKey, clientKey.PublicKey(), strings.TrimPrefix(backend.URL, "http://"))
		binding, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { binding.Close() })
		bindings = append(bindings, binding)
		program := domain.ServerProgram{Instance: instance,
			Listener: domain.ManagedEndpoint{ID: id, InstanceID: instance.ID, Name: id,
				Connection: domain.Connection{Protocol: "http", Host: "127.0.0.1", Port: binding.Addr().(*net.TCPAddr).Port,
					Username: "entry-" + id, Password: "fixture-only"}},
			Connectors: []domain.ServerConnector{{ID: "ssh-exit", Connection: domain.Connection{
				Protocol: "ssh", Host: "127.0.0.1", Port: remote.Addr().(*net.TCPAddr).Port, Username: "fixture",
				SSHHostKey:    strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hostKey.PublicKey()))),
				SSHPrivateKey: string(pem.EncodeToMemory(block)), SSHPrivateKeyPassphrase: id,
				SSHAlgorithms: &domain.SSHAlgorithms{ClientVersion: fixtureSSHVersion},
			}}},
			DefaultAction:     domain.ActionRef{Kind: "forward", Ref: "ssh-exit"},
			DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}}
		deployment.Programs = append(deployment.Programs, program)
	}
	material, err := renderNativeServer(deployment)
	if err != nil {
		t.Fatal(err)
	}
	for i := range material {
		material[i].Path = strings.TrimPrefix(material[i].Path, instance.ID+"/")
	}
	for _, binding := range bindings {
		if err := binding.Close(); err != nil {
			t.Fatal(err)
		}
	}
	passwordTLSRunOwned(t, instance.ID, render.ManagedSingBoxVersion, binary, material)
	for _, program := range deployment.Programs {
		listener := program.Listener
		t.Run(listener.ID, func(t *testing.T) {
			proxy := &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", listener.Connection.Port),
				User: url.UserPassword("entry-"+listener.ID, "fixture-only")}
			client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}, Timeout: 3 * time.Second}
			response, err := client.Get(backends[listener.ID])
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if err != nil || response.StatusCode != http.StatusOK || string(body) != listener.ID {
				t.Fatalf("SSH forwarding returned status %d, body %q, err %v", response.StatusCode, body, err)
			}
		})
	}
}
