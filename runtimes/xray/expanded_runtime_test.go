package managedxray_test

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf"
	"github.com/xtls/xray-core/transport/internet/grpc/encoding"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"routeweaver/internal/entrypolicy"
	managed "routeweaver/runtimes/xray"
)

func startTCPEchoServer(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func startUDPEchoServer(t *testing.T) int {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 65535)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = pc.WriteTo(buf[:n], addr)
		}
	}()
	return pc.LocalAddr().(*net.UDPAddr).Port
}

func startXrayClientAndRoundtrip(t *testing.T, outbound map[string]any, targetHost string, targetPort int, payload []byte) error {
	t.Helper()
	socksPort := freePort(t)
	clientJSON, err := json.Marshal(map[string]any{
		"log":       map[string]any{"loglevel": "none"},
		"inbounds":  []any{map[string]any{"tag": "local", "listen": "127.0.0.1", "port": socksPort, "protocol": "socks", "settings": map[string]any{"auth": "noauth", "udp": false}}},
		"outbounds": []any{outbound},
	})
	if err != nil {
		return err
	}
	var clientConf conf.Config
	if err := json.Unmarshal(clientJSON, &clientConf); err != nil {
		return err
	}
	built, err := clientConf.Build()
	if err != nil {
		return err
	}
	client, err := core.New(built)
	if err != nil {
		return err
	}
	defer client.Close()
	if err := client.Start(); err != nil {
		return err
	}

	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", socksPort), 3*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		return err
	}
	var greet [2]byte
	if _, err := io.ReadFull(conn, greet[:]); err != nil || greet != [2]byte{5, 0} {
		return fmt.Errorf("socks greet failed %v %v", greet, err)
	}
	ip := net.ParseIP(targetHost).To4()
	if ip == nil {
		return fmt.Errorf("expected ipv4 host, got %s", targetHost)
	}
	req := []byte{5, 1, 0, 1, ip[0], ip[1], ip[2], ip[3], byte(targetPort >> 8), byte(targetPort)}
	if _, err := conn.Write(req); err != nil {
		return err
	}
	var resp [10]byte
	if _, err := io.ReadFull(conn, resp[:]); err != nil || resp[1] != 0 {
		return fmt.Errorf("socks connect failed %v %v", resp, err)
	}
	if _, err := conn.Write(payload); err != nil {
		return err
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil {
		return err
	}
	if !bytes.Equal(got, payload) {
		return fmt.Errorf("echo mismatch: got %q want %q", got, payload)
	}
	return nil
}

func startManagedServer(t *testing.T, inbound map[string]any, bindings []entrypolicy.Binding, a entrypolicy.Admission) *managed.Runtime {
	t.Helper()
	native, err := json.Marshal(map[string]any{
		"log":       map[string]any{"loglevel": "none"},
		"inbounds":  []any{inbound},
		"outbounds": []any{map[string]any{"tag": "direct", "protocol": "freedom"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	d := entrypolicy.Descriptor{
		SchemaVersion:     entrypolicy.SchemaVersion,
		AdapterID:         managed.AdapterID,
		RuntimeVersion:    managed.Version,
		CoreVersion:       managed.CoreVersion,
		DestinationPolicy: entrypolicy.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
		Bindings:          bindings,
	}
	r, err := managed.New(native, d, a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestManagedVLESSVisionOverTLSDisablesSpliceAndEnforcesQuota(t *testing.T) {
	echoPort := startTCPEchoServer(t)
	entryPort := freePort(t)
	certs, keys, _ := tlsFixture(t)
	a := &fixedBudgetAdmission{base: newLeaseService(0), budget: 24}

	inbound := map[string]any{
		"tag": "public", "listen": "127.0.0.1", "port": entryPort, "protocol": "vless",
		"settings": map[string]any{
			"decryption": "none",
			"clients":    []any{map[string]any{"id": "00112233-4455-6677-8899-aabbccddeeff", "email": "opaque-subject", "flow": "xtls-rprx-vision"}},
		},
		"streamSettings": map[string]any{
			"network":  "tcp",
			"security": "tls",
			"tlsSettings": map[string]any{
				"serverName": "localhost",
				"minVersion": "1.3",
				"certificates": []any{
					map[string]any{"certificate": certs, "key": keys},
				},
			},
		},
	}
	r := startManagedServer(t, inbound, descriptor().Bindings, a)

	outbound := map[string]any{
		"tag": "proxy", "protocol": "vless",
		"settings": map[string]any{
			"vnext": []any{map[string]any{
				"address": "127.0.0.1", "port": entryPort,
				"users": []any{map[string]any{"id": "00112233-4455-6677-8899-aabbccddeeff", "encryption": "none", "flow": "xtls-rprx-vision"}},
			}},
		},
		"streamSettings": map[string]any{
			"network":  "tcp",
			"security": "tls",
			"tlsSettings": map[string]any{
				"serverName":        "localhost",
				"fingerprint":       "chrome",
				"disableSystemRoot": true,
				"certificates":      []any{map[string]any{"usage": "verify", "certificate": certs}},
			},
		},
	}
	if err := startXrayClientAndRoundtrip(t, outbound, "127.0.0.1", echoPort, []byte("vision-12B")); err != nil {
		t.Fatalf("Vision over TLS roundtrip failed: %v", err)
	}
	eventually(t, func() bool { return total(r) >= 20 })

	if err := startXrayClientAndRoundtrip(t, outbound, "127.0.0.1", echoPort, []byte("exceeds-quota-16")); err == nil {
		t.Fatal("Vision bypassed byte quota via raw splice")
	}
}

func TestManagedVLESSREALITYHandshakeAndMetering(t *testing.T) {
	privKey, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privB64 := base64.RawURLEncoding.EncodeToString(privKey.Bytes())
	pubB64 := base64.RawURLEncoding.EncodeToString(privKey.PublicKey().Bytes())

	certs, keys, _ := tlsFixture(t)
	certPair, err := tls.X509KeyPair([]byte(strings.Join(certs, "\n")), []byte(strings.Join(keys, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	targetLn, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{certPair}, MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatal(err)
	}
	defer targetLn.Close()
	targetProbes := make(chan struct{}, 8)
	go func() {
		for {
			c, err := targetLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
				_ = conn.(*tls.Conn).Handshake()
				select {
				case targetProbes <- struct{}{}:
				default:
				}
				_, _ = io.Copy(io.Discard, conn)
			}(c)
		}
	}()
	realityTarget := targetLn.Addr().String()

	echoPort := startTCPEchoServer(t)
	entryPort := freePort(t)
	a := newLeaseService(0)
	r := startManagedServer(t, map[string]any{
		"tag": "public", "listen": "127.0.0.1", "port": entryPort, "protocol": "vless",
		"settings": map[string]any{
			"decryption": "none",
			"clients":    []any{map[string]any{"id": "00112233-4455-6677-8899-aabbccddeeff", "email": "opaque-subject", "flow": "xtls-rprx-vision"}},
		},
		"streamSettings": map[string]any{
			"network":  "tcp",
			"security": "reality",
			"realitySettings": map[string]any{
				"target":      realityTarget,
				"serverNames": []string{"localhost"},
				"privateKey":  privB64,
				"shortIds":    []string{"01234567"},
			},
		},
	}, descriptor().Bindings, a)

	// Wait for REALITY's initial 3 ALPN DetectPostHandshakeRecordsLens probes (0,1,2) so
	// GlobalPostHandshakeRecordsLens is populated before dialing the test client.
	for range 3 {
		select {
		case <-targetProbes:
		case <-time.After(2 * time.Second):
		}
	}
	time.Sleep(25 * time.Millisecond)

	outbound := map[string]any{
		"tag": "proxy", "protocol": "vless",
		"settings": map[string]any{
			"address": "127.0.0.1", "port": entryPort,
			"id": "00112233-4455-6677-8899-aabbccddeeff", "encryption": "none", "flow": "xtls-rprx-vision",
		},
		"streamSettings": map[string]any{
			"network":  "tcp",
			"security": "reality",
			"realitySettings": map[string]any{
				"fingerprint": "chrome",
				"serverName":  "localhost",
				"publicKey":   pubB64,
				"shortId":     "01234567",
			},
		},
	}
	if err := startXrayClientAndRoundtrip(t, outbound, "127.0.0.1", echoPort, []byte("reality-ok")); err != nil {
		t.Fatalf("REALITY Vision roundtrip failed: %v", err)
	}
	eventually(t, func() bool { return total(r) >= 20 })
}

func TestManagedTransportsPreservePhysicalPeerIPDespiteForgedXFF(t *testing.T) {
	echoPort := startTCPEchoServer(t)
	cases := []struct {
		name     string
		network  string
		settings map[string]any
		extraHdr bool
	}{
		{name: "ws", network: "ws", settings: map[string]any{"path": "/ws", "headers": map[string]any{"X-Forwarded-For": "203.0.113.99"}}},
		{name: "httpupgrade", network: "httpupgrade", settings: map[string]any{"path": "/up", "headers": map[string]any{"X-Forwarded-For": "203.0.113.99"}}},
		{name: "xhttp", network: "xhttp", settings: map[string]any{"path": "/xhttp", "mode": "packet-up", "headers": map[string]any{"X-Forwarded-For": "203.0.113.99"}}},
		{name: "grpc", network: "grpc", settings: map[string]any{"serviceName": "TunService"}},
		{name: "mkcp", network: "kcp", settings: map[string]any{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entryPort := freePort(t)
			a := newDetourAdmission()
			streamKey := tc.network + "Settings"
			inStreamSettings := map[string]any{}
			if tc.network == "ws" || tc.network == "httpupgrade" || tc.network == "xhttp" {
				inStreamSettings = map[string]any{"path": tc.settings["path"]}
				if tc.network == "xhttp" {
					inStreamSettings["mode"] = "packet-up"
				}
			} else {
				inStreamSettings = tc.settings
			}
			inbound := map[string]any{
				"tag": "public", "listen": "127.0.0.1", "port": entryPort, "protocol": "vless",
				"settings": map[string]any{
					"decryption": "none",
					"clients":    []any{map[string]any{"id": "00112233-4455-6677-8899-aabbccddeeff", "email": "opaque-subject"}},
				},
				"streamSettings": map[string]any{
					"network":  tc.network,
					"security": "none",
					streamKey:  inStreamSettings,
				},
			}
			r := startManagedServer(t, inbound, descriptor().Bindings, a)

			if tc.name == "grpc" {
				cc, err := grpc.NewClient(fmt.Sprintf("127.0.0.1:%d", entryPort), grpc.WithTransportCredentials(insecure.NewCredentials()))
				if err != nil {
					t.Fatal(err)
				}
				defer cc.Close()
				ctx := metadata.AppendToOutgoingContext(context.Background(), "x-forwarded-for", "203.0.113.99")
				stream, err := encoding.NewGRPCServiceClient(cc).(encoding.GRPCServiceClientX).TunCustomName(ctx, "TunService", "Tun")
				if err != nil {
					t.Fatal(err)
				}
				conn := encoding.NewHunkConn(stream, nil, nil)
				defer conn.Close()
				hdr := append([]byte{0}, uuidBytes...)
				hdr = append(hdr, 0, 1, byte(echoPort>>8), byte(echoPort), 1, 127, 0, 0, 1)
				if _, err := conn.Write(hdr); err != nil {
					t.Fatal(err)
				}
				if err := roundtrip(conn, []byte("transport-grpc"), true); err != nil {
					t.Fatalf("grpc forged metadata roundtrip failed: %v", err)
				}
			} else {
				outbound := map[string]any{
					"tag": "proxy", "protocol": "vless",
					"settings": map[string]any{
						"vnext": []any{map[string]any{
							"address": "127.0.0.1", "port": entryPort,
							"users": []any{map[string]any{"id": "00112233-4455-6677-8899-aabbccddeeff", "encryption": "none"}},
						}},
					},
					"streamSettings": map[string]any{
						"network":  tc.network,
						"security": "none",
						streamKey:  tc.settings,
					},
				}
				if err := startXrayClientAndRoundtrip(t, outbound, "127.0.0.1", echoPort, []byte("transport-"+tc.name)); err != nil {
					t.Fatalf("%s roundtrip failed: %v", tc.name, err)
				}
			}
			wantBytes := uint64(len("transport-"+tc.name) * 2)
			eventually(t, func() bool { return total(r) == wantBytes })
			a.mu.Lock()
			defer a.mu.Unlock()
			if len(a.requests) == 0 {
				t.Fatal("missing admission request")
			}
			for _, req := range a.requests {
				if req.ClientIP != "127.0.0.1" {
					t.Fatalf("forged IP leaked into admission ClientIP=%q", req.ClientIP)
				}
			}
		})
	}
}

func TestManagedShadowsocksSOCKSAndHTTPMultiPrincipal(t *testing.T) {
	echoPort := startTCPEchoServer(t)

	t.Run("ss2022_multi_user", func(t *testing.T) {
		entryPort := freePort(t)
		serverKey := base64.StdEncoding.EncodeToString(make([]byte, 16))
		userKey := make([]byte, 16)
		userKey[0] = 1
		userKeyB64 := base64.StdEncoding.EncodeToString(userKey)
		inbound := map[string]any{
			"tag": "public", "listen": "127.0.0.1", "port": entryPort, "protocol": "shadowsocks",
			"settings": map[string]any{
				"method":   "2022-blake3-aes-128-gcm",
				"password": serverKey,
				"network":  "tcp",
				"clients":  []any{map[string]any{"email": "opaque-subject", "password": userKeyB64}},
			},
		}
		r := startManagedServer(t, inbound, descriptor().Bindings, newLeaseService(0))
		outbound := map[string]any{
			"tag": "proxy", "protocol": "shadowsocks",
			"settings": map[string]any{
				"address": "127.0.0.1", "port": entryPort,
				"method":   "2022-blake3-aes-128-gcm",
				"password": serverKey + ":" + userKeyB64,
			},
		}
		if err := startXrayClientAndRoundtrip(t, outbound, "127.0.0.1", echoPort, []byte("ss2022-ok")); err != nil {
			t.Fatalf("SS2022 failed: %v", err)
		}
		eventually(t, func() bool { return total(r) == 18 })
	})

	t.Run("ss_legacy_aead_multi_user", func(t *testing.T) {
		entryPort := freePort(t)
		inbound := map[string]any{
			"tag": "public", "listen": "127.0.0.1", "port": entryPort, "protocol": "shadowsocks",
			"settings": map[string]any{
				"network": "tcp",
				"clients": []any{map[string]any{"email": "opaque-subject", "method": "aes-128-gcm", "password": "pw-1"}},
			},
		}
		r := startManagedServer(t, inbound, descriptor().Bindings, newLeaseService(0))
		outbound := map[string]any{
			"tag": "proxy", "protocol": "shadowsocks",
			"settings": map[string]any{"address": "127.0.0.1", "port": entryPort, "method": "aes-128-gcm", "password": "pw-1"},
		}
		if err := startXrayClientAndRoundtrip(t, outbound, "127.0.0.1", echoPort, []byte("aead-ok")); err != nil {
			t.Fatalf("SS legacy AEAD failed: %v", err)
		}
		eventually(t, func() bool { return total(r) == 14 })
	})

	t.Run("socks5_password", func(t *testing.T) {
		entryPort := freePort(t)
		inbound := map[string]any{
			"tag": "public", "listen": "127.0.0.1", "port": entryPort, "protocol": "socks",
			"settings": map[string]any{
				"auth":     "password",
				"udp":      false,
				"accounts": []any{map[string]any{"user": "opaque-subject", "pass": "pw-1"}},
			},
		}
		r := startManagedServer(t, inbound, descriptor().Bindings, newLeaseService(0))
		outbound := map[string]any{
			"tag": "proxy", "protocol": "socks",
			"settings": map[string]any{"address": "127.0.0.1", "port": entryPort, "user": "opaque-subject", "pass": "pw-1"},
		}
		if err := startXrayClientAndRoundtrip(t, outbound, "127.0.0.1", echoPort, []byte("socks-ok")); err != nil {
			t.Fatalf("SOCKS5 failed: %v", err)
		}
		eventually(t, func() bool { return total(r) == 16 })
	})

	t.Run("http_basic_connect", func(t *testing.T) {
		entryPort := freePort(t)
		inbound := map[string]any{
			"tag": "public", "listen": "127.0.0.1", "port": entryPort, "protocol": "http",
			"settings": map[string]any{
				"allowTransparent": false,
				"accounts":         []any{map[string]any{"user": "opaque-subject", "pass": "pw-1"}},
			},
		}
		r := startManagedServer(t, inbound, descriptor().Bindings, newLeaseService(0))
		outbound := map[string]any{
			"tag": "proxy", "protocol": "http",
			"settings": map[string]any{"address": "127.0.0.1", "port": entryPort, "user": "opaque-subject", "pass": "pw-1"},
		}
		if err := startXrayClientAndRoundtrip(t, outbound, "127.0.0.1", echoPort, []byte("http-ok")); err != nil {
			t.Fatalf("HTTP CONNECT failed: %v", err)
		}
		eventually(t, func() bool { return total(r) == 14 })
	})

	// Negative protocol validation cases
	for name, inbound := range map[string]map[string]any{
		"ss_udp":            {"tag": "public", "listen": "127.0.0.1", "port": 22001, "protocol": "shadowsocks", "settings": map[string]any{"method": "2022-blake3-aes-128-gcm", "password": "AAAAAAAAAAAAAAAAAAAAAA==", "network": "tcp,udp", "clients": []any{map[string]any{"email": "opaque-subject", "password": "AQAAAAAAAAAAAAAAAAAAAA=="}}}},
		"ss2022_chacha20":   {"tag": "public", "listen": "127.0.0.1", "port": 22001, "protocol": "shadowsocks", "settings": map[string]any{"method": "2022-blake3-chacha20-poly1305", "password": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", "network": "tcp", "clients": []any{map[string]any{"email": "opaque-subject", "password": "AQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}}}},
		"ss_client_address": {"tag": "public", "listen": "127.0.0.1", "port": 22001, "protocol": "shadowsocks", "settings": map[string]any{"method": "2022-blake3-aes-128-gcm", "password": "AAAAAAAAAAAAAAAAAAAAAA==", "network": "tcp", "clients": []any{map[string]any{"email": "opaque-subject", "password": "AQAAAAAAAAAAAAAAAAAAAA==", "address": "127.0.0.1"}}}},
		"socks_udp_enabled": {"tag": "public", "listen": "127.0.0.1", "port": 22001, "protocol": "socks", "settings": map[string]any{"auth": "password", "udp": true, "accounts": []any{map[string]any{"user": "opaque-subject", "pass": "pw-1"}}}},
		"socks_users_alias": {"tag": "public", "listen": "127.0.0.1", "port": 22001, "protocol": "socks", "settings": map[string]any{"auth": "password", "udp": false, "users": []any{map[string]any{"user": "opaque-subject", "pass": "pw-1"}}}},
		"http_transparent":  {"tag": "public", "listen": "127.0.0.1", "port": 22001, "protocol": "http", "settings": map[string]any{"allowTransparent": true, "accounts": []any{map[string]any{"user": "opaque-subject", "pass": "pw-1"}}}},
		"http_users_alias":  {"tag": "public", "listen": "127.0.0.1", "port": 22001, "protocol": "http", "settings": map[string]any{"users": []any{map[string]any{"user": "opaque-subject", "pass": "pw-1"}}}},
	} {
		t.Run("reject/"+name, func(t *testing.T) {
			native, _ := json.Marshal(map[string]any{
				"log":       map[string]any{"loglevel": "none"},
				"inbounds":  []any{inbound},
				"outbounds": []any{map[string]any{"tag": "direct", "protocol": "freedom"}},
			})
			if managed.Validate(native, descriptor()) == nil {
				t.Fatalf("unsafe inbound %s accepted", name)
			}
		})
	}
}

func TestManagedUDPPerDatagramPinningAndLargeDatagramPacing(t *testing.T) {
	udpPort := startUDPEchoServer(t)

	t.Run("trojan_udp_pinning_and_large_datagram", func(t *testing.T) {
		entryPort := freePort(t)
		certs, keys, _ := tlsFixture(t)
		a := newLeaseService(128 * 1024)
		r := startManagedServer(t, map[string]any{
			"tag": "public", "listen": "127.0.0.1", "port": entryPort, "protocol": "trojan",
			"settings": map[string]any{
				"clients": []any{map[string]any{"password": "pw-1", "email": "opaque-subject"}},
			},
			"streamSettings": map[string]any{
				"network":  "tcp",
				"security": "tls",
				"tlsSettings": map[string]any{
					"serverName":   "localhost",
					"certificates": []any{map[string]any{"certificate": certs, "key": keys}},
				},
			},
		}, descriptor().Bindings, a)

		clientPort := freePort(t)
		clientJSON, _ := json.Marshal(map[string]any{
			"log":      map[string]any{"loglevel": "none"},
			"inbounds": []any{map[string]any{"tag": "local", "listen": "127.0.0.1", "port": clientPort, "protocol": "socks", "settings": map[string]any{"auth": "noauth", "udp": true, "ip": "127.0.0.1"}}},
			"outbounds": []any{map[string]any{
				"tag": "proxy", "protocol": "trojan",
				"settings": map[string]any{"servers": []any{map[string]any{"address": "127.0.0.1", "port": entryPort, "password": "pw-1"}}},
				"streamSettings": map[string]any{
					"network":  "tcp",
					"security": "tls",
					"tlsSettings": map[string]any{
						"serverName":        "localhost",
						"fingerprint":       "unsafe",
						"disableSystemRoot": true,
						"certificates":      []any{map[string]any{"usage": "verify", "certificate": certs}},
					},
				},
			}},
		})
		var clientConf conf.Config
		if err := json.Unmarshal(clientJSON, &clientConf); err != nil {
			t.Fatal(err)
		}
		built, err := clientConf.Build()
		if err != nil {
			t.Fatal(err)
		}
		client, err := core.New(built)
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		if err := client.Start(); err != nil {
			t.Fatal(err)
		}

		tcpConn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", clientPort), 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer tcpConn.Close()
		_ = tcpConn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := tcpConn.Write([]byte{5, 1, 0}); err != nil {
			t.Fatal(err)
		}
		var greet [2]byte
		if _, err := io.ReadFull(tcpConn, greet[:]); err != nil || greet != [2]byte{5, 0} {
			t.Fatalf("socks greet failed %v %v", greet, err)
		}
		if _, err := tcpConn.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
			t.Fatal(err)
		}
		var assocResp [10]byte
		if _, err := io.ReadFull(tcpConn, assocResp[:]); err != nil || assocResp[1] != 0 {
			t.Fatalf("UDP associate failed %v %v", assocResp, err)
		}
		relayPort := int(assocResp[8])<<8 | int(assocResp[9])
		udpConn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: relayPort})
		if err != nil {
			t.Fatal(err)
		}
		defer udpConn.Close()
		_ = udpConn.SetDeadline(time.Now().Add(5 * time.Second))

		sendUDP := func(ip net.IP, port int, data []byte) error {
			pkt := append([]byte{0, 0, 0, 1}, ip.To4()...)
			pkt = append(pkt, byte(port>>8), byte(port))
			pkt = append(pkt, data...)
			_, err := udpConn.Write(pkt)
			return err
		}

		// Send a datagram larger than chunkSize (4096) to verify waitRate chunking and intact delivery.
		largePayload := bytes.Repeat([]byte("U"), 5120)
		if err := sendUDP(net.IPv4(127, 0, 0, 1), udpPort, largePayload); err != nil {
			t.Fatal(err)
		}
		reply := make([]byte, 8192)
		n, err := udpConn.Read(reply)
		if err != nil {
			t.Fatalf("large UDP read failed: %v", err)
		}
		if n < 10+len(largePayload) || !bytes.Equal(reply[10:10+len(largePayload)], largePayload) {
			t.Fatalf("large UDP echo truncated or mismatched: n=%d", n)
		}
		eventually(t, func() bool { return total(r) >= uint64(len(largePayload)*2) })

		// Send a datagram to an ungranted private IP (10.0.0.1:53) on the SAME UDP session:
		// per-datagram ResolveDestination must drop it and reject the flow.
		if err := sendUDP(net.IPv4(10, 0, 0, 1), 53, []byte("blocked-udp")); err != nil {
			t.Fatal(err)
		}
		_ = udpConn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		_, err = udpConn.Read(reply)
		if err == nil {
			t.Fatal("forbidden private UDP datagram produced a reply")
		}
		eventually(t, func() bool { return r.Snapshot().RejectedFlows > 0 })
	})

	t.Run("xudp_denied", func(t *testing.T) {
		entryPort := freePort(t)
		a := newLeaseService(0)
		r := startManagedServer(t, map[string]any{
			"tag": "public", "listen": "127.0.0.1", "port": entryPort, "protocol": "vless",
			"settings": map[string]any{
				"decryption": "none",
				"clients":    []any{map[string]any{"id": "00112233-4455-6677-8899-aabbccddeeff", "email": "opaque-subject"}},
			},
			"streamSettings": map[string]any{"network": "tcp", "security": "none"},
		}, descriptor().Bindings, a)

		clientPort := freePort(t)
		clientJSON, _ := json.Marshal(map[string]any{
			"log":      map[string]any{"loglevel": "none"},
			"inbounds": []any{map[string]any{"tag": "local", "listen": "127.0.0.1", "port": clientPort, "protocol": "socks", "settings": map[string]any{"auth": "noauth", "udp": true, "ip": "127.0.0.1"}}},
			"outbounds": []any{map[string]any{
				"tag": "proxy", "protocol": "vless",
				"settings": map[string]any{"vnext": []any{map[string]any{"address": "127.0.0.1", "port": entryPort, "users": []any{map[string]any{"id": "00112233-4455-6677-8899-aabbccddeeff", "encryption": "none"}}}}},
			}},
		})
		var clientConf conf.Config
		if err := json.Unmarshal(clientJSON, &clientConf); err != nil {
			t.Fatal(err)
		}
		built, err := clientConf.Build()
		if err != nil {
			t.Fatal(err)
		}
		client, err := core.New(built)
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		if err := client.Start(); err != nil {
			t.Fatal(err)
		}

		tcpConn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", clientPort), 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer tcpConn.Close()
		_ = tcpConn.SetDeadline(time.Now().Add(3 * time.Second))
		_, _ = tcpConn.Write([]byte{5, 1, 0})
		var greet [2]byte
		_, _ = io.ReadFull(tcpConn, greet[:])
		_, _ = tcpConn.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0})
		var assocResp [10]byte
		_, _ = io.ReadFull(tcpConn, assocResp[:])
		relayPort := int(assocResp[8])<<8 | int(assocResp[9])
		udpConn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: relayPort})
		if err != nil {
			t.Fatal(err)
		}
		defer udpConn.Close()
		pkt := []byte{0, 0, 0, 1, 127, 0, 0, 1, byte(udpPort >> 8), byte(udpPort), 'x', 'u', 'd', 'p'}
		_, _ = udpConn.Write(pkt)
		_ = udpConn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		buf := make([]byte, 1024)
		if _, err := udpConn.Read(buf); err == nil {
			t.Fatal("XUDP GlobalID flow succeeded on managed ingress")
		}
		eventually(t, func() bool { return r.Snapshot().RejectedFlows > 0 })
		if total(r) != 0 {
			t.Fatalf("denied XUDP flow recorded metered bytes: %d", total(r))
		}
	})
}

func TestManagedConfigExpandedValidationMatrix(t *testing.T) {
	certs, keys, _ := tlsFixture(t)
	validBase := func() map[string]any {
		var m map[string]any
		_ = json.Unmarshal(config(22001), &m)
		return m
	}

	// Positive cases
	t.Run("accept_route_only_sniffing", func(t *testing.T) {
		m := validBase()
		m["inbounds"].([]any)[0].(map[string]any)["sniffing"] = map[string]any{"enabled": true, "routeOnly": true, "metadataOnly": false, "destOverride": []string{"http", "tls"}}
		encoded, _ := json.Marshal(m)
		if err := managed.Validate(encoded, descriptor()); err != nil {
			t.Fatalf("routeOnly sniffing rejected: %v", err)
		}
	})
	t.Run("accept_safe_inbound_sockopt", func(t *testing.T) {
		m := validBase()
		m["inbounds"].([]any)[0].(map[string]any)["streamSettings"].(map[string]any)["sockopt"] = map[string]any{"tcpFastOpen": true, "tcpcongestion": "bbr"}
		encoded, _ := json.Marshal(m)
		if err := managed.Validate(encoded, descriptor()); err != nil {
			t.Fatalf("safe inbound sockopt rejected: %v", err)
		}
	})
	t.Run("accept_safe_finalmask_fragment", func(t *testing.T) {
		m := validBase()
		m["outbounds"].([]any)[0].(map[string]any)["streamSettings"] = map[string]any{
			"finalmask": map[string]any{"tcp": []any{map[string]any{"type": "fragment", "settings": map[string]any{"packets": "tlshello", "length": "10-20", "interval": "1-2"}}}},
		}
		encoded, _ := json.Marshal(m)
		if err := managed.Validate(encoded, descriptor()); err != nil {
			t.Fatalf("safe fragment finalmask rejected: %v", err)
		}
	})
	t.Run("accept_wireguard_and_masque_outbound", func(t *testing.T) {
		m := validBase()
		m["outbounds"] = []any{
			map[string]any{"tag": "direct", "protocol": "freedom"},
			map[string]any{"tag": "wg", "protocol": "wireguard", "settings": map[string]any{"secretKey": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", "address": []string{"10.0.0.2/32"}, "peers": []any{map[string]any{"publicKey": "AQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", "endpoint": "198.51.100.1:51820"}}}},
			map[string]any{"tag": "mq", "protocol": "masque", "settings": map[string]any{"address": "198.51.100.2", "port": 443, "privateKey": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", "publicKey": "AQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}, "streamSettings": map[string]any{"network": "masque", "security": "tls", "tlsSettings": map[string]any{"serverName": "example.invalid", "certificates": []any{map[string]any{"usage": "verify", "certificate": certs}}, "fingerprint": "unsafe"}}},
		}
		_ = keys
		encoded, _ := json.Marshal(m)
		if err := managed.Validate(encoded, descriptor()); err != nil {
			t.Fatalf("wireguard/masque outbound rejected: %v", err)
		}
	})

	// Negative cases
	negatives := map[string]func(map[string]any){
		"sniff_no_route_only": func(m map[string]any) {
			m["inbounds"].([]any)[0].(map[string]any)["sniffing"] = map[string]any{"enabled": true, "routeOnly": false, "destOverride": []string{"tls"}}
		},
		"sniff_metadata_only": func(m map[string]any) {
			m["inbounds"].([]any)[0].(map[string]any)["sniffing"] = map[string]any{"enabled": true, "routeOnly": true, "metadataOnly": true, "destOverride": []string{"tls"}}
		},
		"sniff_fakedns_others": func(m map[string]any) {
			m["inbounds"].([]any)[0].(map[string]any)["sniffing"] = map[string]any{"enabled": true, "routeOnly": true, "destOverride": []string{"fakedns+others"}}
		},
		"inbound_xhttp_download_settings": func(m map[string]any) {
			m["inbounds"].([]any)[0].(map[string]any)["streamSettings"] = map[string]any{"network": "xhttp", "security": "none", "xhttpSettings": map[string]any{"path": "/x", "downloadSettings": map[string]any{"address": "127.0.0.1", "port": 443}}}
		},
		"inbound_xhttp_extra_nested_unsafe": func(m map[string]any) {
			m["inbounds"].([]any)[0].(map[string]any)["streamSettings"] = map[string]any{"network": "xhttp", "security": "none", "xhttpSettings": map[string]any{"path": "/x", "extra": map[string]any{"downloadSettings": map[string]any{"address": "127.0.0.1", "port": 443}}}}
		},
		"reality_unix_target": func(m map[string]any) {
			m["inbounds"].([]any)[0].(map[string]any)["streamSettings"] = map[string]any{"network": "tcp", "security": "reality", "realitySettings": map[string]any{"target": "/tmp/reality.sock", "serverNames": []string{"localhost"}, "privateKey": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", "shortIds": []string{""}}}
		},
		"allow_insecure_outbound": func(m map[string]any) {
			m["outbounds"].([]any)[0].(map[string]any)["streamSettings"] = map[string]any{"security": "tls", "tlsSettings": map[string]any{"allowInsecure": true}}
		},
		"xicmp_mask_inbound": func(m map[string]any) {
			m["inbounds"].([]any)[0].(map[string]any)["streamSettings"] = map[string]any{"network": "kcp", "finalmask": map[string]any{"udp": []any{map[string]any{"type": "xicmp", "settings": map[string]any{"ip": "127.0.0.1"}}}}}
		},
		"empty_sockopt_inbound": func(m map[string]any) {
			m["inbounds"].([]any)[0].(map[string]any)["streamSettings"].(map[string]any)["sockopt"] = map[string]any{}
		},
	}
	for name, mutate := range negatives {
		t.Run("reject/"+name, func(t *testing.T) {
			m := validBase()
			mutate(m)
			encoded, _ := json.Marshal(m)
			if err := managed.Validate(encoded, descriptor()); err == nil {
				t.Fatalf("unsafe config %s accepted", name)
			}
		})
	}
}
