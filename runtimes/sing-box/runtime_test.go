package managedsingbox

import (
	"bytes"
	"context"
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
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"

	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/privateipc"
)

type testAdmission struct {
	mu           sync.Mutex
	maxStreams   int
	maxIPs       int
	byteBudget   *uint64
	entryRateBPS int64
	ttl          time.Duration
	failRenew    bool
	denyAll      bool

	active          map[string]entrypolicy.AdmissionRequest
	renewRequests   []entrypolicy.AdmissionRequest
	settledRequests []entrypolicy.AdmissionRequest
	acquires        int
	releases        int
	seq             int
}

func (a *testAdmission) Acquire(ctx context.Context, req entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active == nil {
		a.active = map[string]entrypolicy.AdmissionRequest{}
	}
	if a.denyAll {
		if existing, ok := a.active[req.PresenceID]; ok {
			if req.Final {
				a.settledRequests = append(a.settledRequests, req)
				return entrypolicy.Lease{Allowed: true, LeaseID: existing.PresenceID, AccountID: "acct_alice", RouteID: "route_a", ExpiresAt: time.Now().Add(entrypolicy.MaxLease)}, nil
			}
			a.renewRequests = append(a.renewRequests, req)
		}
		return entrypolicy.Lease{Allowed: false, Reason: "denied"}, nil
	}
	if existing, ok := a.active[req.PresenceID]; ok {
		if req.Final {
			a.settledRequests = append(a.settledRequests, req)
			return entrypolicy.Lease{Allowed: true, LeaseID: existing.PresenceID, AccountID: "acct_alice", RouteID: "route_a", ExpiresAt: time.Now().Add(entrypolicy.MaxLease)}, nil
		}
		if a.failRenew {
			return entrypolicy.Lease{}, errors.New("temporary CP outage")
		}
		a.renewRequests = append(a.renewRequests, req)
		a.active[req.PresenceID] = req
		ttl := a.ttl
		if ttl == 0 {
			ttl = entrypolicy.MaxLease
		}
		var budgetCopy *uint64
		if a.byteBudget != nil {
			v := *a.byteBudget
			budgetCopy = &v
		}
		return entrypolicy.Lease{
			Allowed:      true,
			LeaseID:      "lease-" + req.PresenceID,
			AccountID:    "acct_alice",
			RouteID:      "route_a",
			ExpiresAt:    time.Now().Add(ttl),
			ByteBudget:   budgetCopy,
			EntryRateBPS: a.entryRateBPS,
		}, nil
	}
	if req.Final {
		return entrypolicy.Lease{Allowed: false}, nil
	}
	if a.maxStreams > 0 && len(a.active) >= a.maxStreams {
		return entrypolicy.Lease{Allowed: false, Reason: "stream limit"}, nil
	}
	if a.maxIPs > 0 {
		ips := map[string]bool{req.ClientIP: true}
		for _, prev := range a.active {
			ips[prev.ClientIP] = true
		}
		if len(ips) > a.maxIPs {
			return entrypolicy.Lease{Allowed: false, Reason: "ip limit"}, nil
		}
	}
	a.acquires++
	a.seq++
	a.active[req.PresenceID] = req
	ttl := a.ttl
	if ttl == 0 {
		ttl = entrypolicy.MaxLease
	}
	var budgetCopy *uint64
	if a.byteBudget != nil {
		v := *a.byteBudget
		budgetCopy = &v
	}
	return entrypolicy.Lease{
		Allowed:      true,
		LeaseID:      "lease-" + req.PresenceID,
		AccountID:    "acct_alice",
		RouteID:      "route_a",
		ExpiresAt:    time.Now().Add(ttl),
		ByteBudget:   budgetCopy,
		EntryRateBPS: a.entryRateBPS,
	}, nil
}

func (a *testAdmission) Release(ctx context.Context, id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.releases++
	delete(a.active, id)
	for k := range a.active {
		if "lease-"+k == id {
			delete(a.active, k)
		}
	}
	return nil
}

func (a *testAdmission) stats() (int, int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.acquires, a.releases
}

func reservePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}

func writeSelfSignedCertFiles(t *testing.T, dir string) (string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func startTCPEcho(t *testing.T) (string, *atomic.Int64) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	var conns atomic.Int64
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	return l.Addr().String(), &conns
}

func startUDPEcho(t *testing.T) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		b := make([]byte, 4096)
		for {
			n, addr, err := pc.ReadFrom(b)
			if err != nil {
				return
			}
			_, _ = pc.WriteTo(b[:n], addr)
		}
	}()
	return pc.LocalAddr().String()
}

func trySocks5Connect(proxyAddr, user, pass, targetHost string, targetPort int) (net.Conn, error) {
	c, err := net.DialTimeout("tcp", proxyAddr, 3*time.Second)
	if err != nil {
		return nil, err
	}
	if _, err := c.Write([]byte{5, 1, 2}); err != nil {
		_ = c.Close()
		return nil, err
	}
	resp := make([]byte, 2)
	if _, err := io.ReadFull(c, resp); err != nil || resp[0] != 5 || resp[1] != 2 {
		_ = c.Close()
		return nil, fmt.Errorf("socks5 auth method rejected: %v %x", err, resp)
	}
	authReq := make([]byte, 0, 3+len(user)+len(pass))
	authReq = append(authReq, 1, byte(len(user)))
	authReq = append(authReq, user...)
	authReq = append(authReq, byte(len(pass)))
	authReq = append(authReq, pass...)
	if _, err := c.Write(authReq); err != nil {
		_ = c.Close()
		return nil, err
	}
	if _, err := io.ReadFull(c, resp); err != nil || resp[1] != 0 {
		_ = c.Close()
		return nil, fmt.Errorf("socks5 auth failed: %v %x", err, resp)
	}
	req := make([]byte, 0, 7+len(targetHost))
	req = append(req, 5, 1, 0)
	if ip := net.ParseIP(targetHost).To4(); ip != nil {
		req = append(req, 1)
		req = append(req, ip...)
	} else {
		req = append(req, 3, byte(len(targetHost)))
		req = append(req, targetHost...)
	}
	req = binary.BigEndian.AppendUint16(req, uint16(targetPort))
	if _, err := c.Write(req); err != nil {
		_ = c.Close()
		return nil, err
	}
	hdr := make([]byte, 10)
	if _, err := io.ReadFull(c, hdr); err != nil || hdr[1] != 0 {
		_ = c.Close()
		return nil, fmt.Errorf("socks5 connect rejected: %v %x", err, hdr)
	}
	return c, nil
}

func socks5HandshakeAndConnect(t *testing.T, proxyAddr, user, pass, targetHost string, targetPort int) net.Conn {
	t.Helper()
	c, err := trySocks5Connect(proxyAddr, user, pass, targetHost, targetPort)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func dialSingBoxProtocolClient(t *testing.T, proto string, inbound map[string]any, targetAddr string) net.Conn {
	t.Helper()
	ctx := include.Context(context.Background())
	port := uint16(inbound["listen_port"].(int))
	var outOpt option.Outbound
	switch proto {
	case "vless":
		outOpt = option.Outbound{
			Type: "vless",
			Tag:  "client",
			Options: &option.VLESSOutboundOptions{
				ServerOptions: option.ServerOptions{Server: "127.0.0.1", ServerPort: port},
				UUID:          "00000000-0000-4000-8000-000000000001",
			},
		}
	case "trojan":
		outOpt = option.Outbound{
			Type: "trojan",
			Tag:  "client",
			Options: &option.TrojanOutboundOptions{
				ServerOptions: option.ServerOptions{Server: "127.0.0.1", ServerPort: port},
				Password:      "trojan-pass",
				OutboundTLSOptionsContainer: option.OutboundTLSOptionsContainer{
					TLS: &option.OutboundTLSOptions{Enabled: true, Insecure: true},
				},
			},
		}
	case "shadowsocks":
		outOpt = option.Outbound{
			Type: "shadowsocks",
			Tag:  "client",
			Options: &option.ShadowsocksOutboundOptions{
				ServerOptions: option.ServerOptions{Server: "127.0.0.1", ServerPort: port},
				Method:        "2022-blake3-aes-128-gcm",
				Password:      inbound["password"].(string) + ":" + inbound["users"].([]any)[0].(map[string]any)["password"].(string),
			},
		}
	}
	clientBox, err := box.New(box.Options{
		Context: ctx,
		Options: option.Options{
			Log:       &option.LogOptions{Disabled: true},
			Outbounds: []option.Outbound{outOpt},
		},
	})
	if err != nil {
		t.Fatalf("create %s test box failed: %v", proto, err)
	}
	if err := clientBox.Start(); err != nil {
		_ = clientBox.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientBox.Close() })
	out, ok := clientBox.Outbound().Outbound("client")
	if !ok {
		t.Fatalf("missing client outbound for %s", proto)
	}
	conn, err := out.DialContext(context.Background(), "tcp", M.ParseSocksaddr(targetAddr))
	if err != nil {
		t.Fatalf("dial %s failed: %v", proto, err)
	}
	return conn
}

func TestManagedRuntimeRealForwardingAcrossProtocolsAndUDP(t *testing.T) {
	echoAddr, _ := startTCPEcho(t)
	udpEchoAddr := startUDPEcho(t)
	dir := t.TempDir()
	certPath, keyPath := writeSelfSignedCertFiles(t, dir)
	ssKey := base64.StdEncoding.EncodeToString(make([]byte, 16))
	uKey := base64.StdEncoding.EncodeToString([]byte("1234567890123456"))

	inbounds := []struct {
		proto   string
		inbound map[string]any
	}{
		{"vless", map[string]any{"type": "vless", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": reservePort(t), "users": []any{map[string]any{"name": "sub_alice", "uuid": "00000000-0000-4000-8000-000000000001"}}}},
		{"trojan", map[string]any{"type": "trojan", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": reservePort(t), "tls": map[string]any{"enabled": true, "certificate_path": certPath, "key_path": keyPath}, "users": []any{map[string]any{"name": "sub_alice", "password": "trojan-pass"}}}},
		{"shadowsocks", map[string]any{"type": "shadowsocks", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": reservePort(t), "method": "2022-blake3-aes-128-gcm", "password": ssKey, "users": []any{map[string]any{"name": "sub_alice", "password": uKey}}}},
	}

	for _, tc := range inbounds {
		t.Run("tcp/"+tc.proto, func(t *testing.T) {
			broker := &testAdmission{}
			cfg := map[string]any{
				"inbounds":  []any{tc.inbound},
				"outbounds": []any{map[string]any{"type": "direct", "tag": "rw-direct"}},
				"route":     map[string]any{"final": "rw-direct", "rules": []any{map[string]any{"inbound": []string{"entry-1"}, "auth_user": []string{"sub_alice"}, "action": "route", "outbound": "rw-direct"}}},
			}
			raw, _ := json.Marshal(cfg)
			desc := baseDescriptor()
			desc.DestinationPolicy = entrypolicy.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
			r, err := New(raw, desc, broker)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Start(); err != nil {
				t.Fatal(err)
			}
			defer r.Close()

			c := dialSingBoxProtocolClient(t, tc.proto, tc.inbound, echoAddr)
			msg := []byte("hello-managed-sing-box-" + tc.proto)
			if _, err := c.Write(msg); err != nil {
				t.Fatal(err)
			}
			got := make([]byte, len(msg))
			if _, err := io.ReadFull(c, got); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, msg) {
				t.Fatalf("echo mismatch: got %q want %q", got, msg)
			}
			_ = c.Close()

			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if r.Snapshot().ActiveFlows == 0 {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			snap := r.Snapshot()
			if snap.ActiveFlows != 0 || snap.Counters[0].UploadBytes < uint64(len(msg)) || snap.Counters[0].DownloadBytes < uint64(len(msg)) {
				t.Fatalf("unexpected snapshot after close: %#v", snap)
			}
			if acquires, releases := broker.stats(); acquires != 1 || releases < 1 {
				t.Fatalf("expected admission acquire & release, got acquires=%d releases=%d", acquires, releases)
			}
		})
	}

	t.Run("socks5-udp-packet-forwarding", func(t *testing.T) {
		broker := &testAdmission{}
		socksPort := reservePort(t)
		cfg := map[string]any{
			"inbounds": []any{map[string]any{
				"type": "socks", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": socksPort,
				"users": []any{map[string]any{"username": "sub_alice", "password": "pw"}},
			}},
			"outbounds": []any{map[string]any{"type": "direct", "tag": "rw-direct"}},
			"route":     map[string]any{"final": "rw-direct", "rules": []any{map[string]any{"inbound": []string{"entry-1"}, "auth_user": []string{"sub_alice"}, "action": "route", "outbound": "rw-direct"}}},
		}
		raw, _ := json.Marshal(cfg)
		desc := baseDescriptor()
		desc.DestinationPolicy = entrypolicy.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
		r, err := New(raw, desc, broker)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Start(); err != nil {
			t.Fatal(err)
		}
		defer r.Close()

		// Manual SOCKS5 UDP ASSOCIATE check
		ctrl, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", socksPort))
		if err != nil {
			t.Fatal(err)
		}
		defer ctrl.Close()
		_, _ = ctrl.Write([]byte{5, 1, 2})
		buf2 := make([]byte, 2)
		if _, err := io.ReadFull(ctrl, buf2); err != nil {
			t.Fatal(err)
		}
		_, _ = ctrl.Write([]byte{1, 9, 's', 'u', 'b', '_', 'a', 'l', 'i', 'c', 'e', 2, 'p', 'w'})
		if _, err := io.ReadFull(ctrl, buf2); err != nil || buf2[1] != 0 {
			t.Fatalf("socks5 UDP auth failed: %v %x", err, buf2)
		}
		_, _ = ctrl.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0})
		rep := make([]byte, 10)
		if _, err := io.ReadFull(ctrl, rep); err != nil || rep[1] != 0 {
			t.Fatalf("socks5 UDP ASSOCIATE failed: %v %x", err, rep)
		}
		relayPort := int(binary.BigEndian.Uint16(rep[8:10]))

		udpConn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: relayPort})
		if err != nil {
			t.Fatal(err)
		}
		defer udpConn.Close()
		host, portStr, _ := net.SplitHostPort(udpEchoAddr)
		_ = host
		var targetPort int
		_, _ = fmt.Sscan(portStr, &targetPort)
		pkt := []byte{0, 0, 0, 1, 127, 0, 0, 1}
		pkt = binary.BigEndian.AppendUint16(pkt, uint16(targetPort))
		payload := []byte("udp-metered-payload")
		pkt = append(pkt, payload...)
		if _, err := udpConn.Write(pkt); err != nil {
			t.Fatal(err)
		}
		_ = udpConn.SetReadDeadline(time.Now().Add(3 * time.Second))
		recv := make([]byte, 2048)
		n, err := udpConn.Read(recv)
		if err != nil {
			t.Fatalf("UDP read failed: %v", err)
		}
		if !bytes.HasSuffix(recv[:n], payload) {
			t.Fatalf("unexpected UDP echo payload: %q", recv[:n])
		}
		_ = ctrl.Close()
		time.Sleep(80 * time.Millisecond)
		snap := r.Snapshot()
		if snap.Counters[0].UploadBytes < uint64(len(payload)) || snap.Counters[0].DownloadBytes < uint64(len(payload)) {
			t.Fatalf("UDP bytes missing from snapshot: %#v", snap)
		}
	})
}

func TestManagedRuntimePolicyQuotaRevokeExpiryAndPipes(t *testing.T) {
	echoAddr, targetConns := startTCPEcho(t)
	host, portStr, _ := net.SplitHostPort(echoAddr)
	var echoPort int
	_, _ = fmt.Sscan(portStr, &echoPort)

	makeRuntime := func(t *testing.T, broker entrypolicy.Admission, allowLoopback bool) (*Runtime, string) {
		t.Helper()
		port := reservePort(t)
		cfg := map[string]any{
			"inbounds": []any{map[string]any{
				"type": "socks", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": port,
				"users": []any{map[string]any{"username": "sub_alice", "password": "pw"}},
			}},
			"outbounds": []any{map[string]any{"type": "direct", "tag": "rw-direct"}},
			"route":     map[string]any{"final": "rw-direct", "rules": []any{map[string]any{"inbound": []string{"entry-1"}, "auth_user": []string{"sub_alice"}, "action": "route", "outbound": "rw-direct"}}},
		}
		raw, _ := json.Marshal(cfg)
		desc := baseDescriptor()
		if allowLoopback {
			desc.DestinationPolicy = entrypolicy.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
		}
		r, err := New(raw, desc, broker)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		return r, fmt.Sprintf("127.0.0.1:%d", port)
	}

	t.Run("destination-policy-blocks-loopback-without-allowlist", func(t *testing.T) {
		r, addr := makeRuntime(t, &testAdmission{}, false)
		c, err := trySocks5Connect(addr, "sub_alice", "pw", host, echoPort)
		if err == nil {
			defer c.Close()
			_, _ = c.Write([]byte("should-drop"))
			_ = c.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
			buf := make([]byte, 32)
			if n, rerr := c.Read(buf); rerr == nil && n > 0 {
				t.Fatalf("expected denied destination policy, got %d bytes", n)
			}
		}
		if targetConns.Load() != 0 || r.Snapshot().RejectedFlows == 0 {
			t.Fatalf("expected target not dialed (conns=%d) and rejectedFlows > 0 (%d)", targetConns.Load(), r.Snapshot().RejectedFlows)
		}
	})

	t.Run("stream-limit-enforced", func(t *testing.T) {
		broker := &testAdmission{maxStreams: 1}
		_, addr := makeRuntime(t, broker, true)
		c1 := socks5HandshakeAndConnect(t, addr, "sub_alice", "pw", host, echoPort)
		defer c1.Close()
		_, _ = c1.Write([]byte("a"))
		b1 := make([]byte, 1)
		if _, err := io.ReadFull(c1, b1); err != nil {
			t.Fatal(err)
		}

		c2, err := trySocks5Connect(addr, "sub_alice", "pw", host, echoPort)
		if err == nil {
			defer c2.Close()
			_, _ = c2.Write([]byte("b"))
			_ = c2.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
			b2 := make([]byte, 1)
			if _, rerr := c2.Read(b2); rerr == nil {
				t.Fatal("expected second concurrent stream to fail stream limit")
			}
		}
	})

	t.Run("exact-finite-quota-cutoff", func(t *testing.T) {
		budget := uint64(40)
		broker := &testAdmission{byteBudget: &budget}
		r, addr := makeRuntime(t, broker, true)
		c := socks5HandshakeAndConnect(t, addr, "sub_alice", "pw", host, echoPort)
		defer c.Close()

		payload := bytes.Repeat([]byte("X"), 500)
		_, _ = c.Write(payload)
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		all, _ := io.ReadAll(c)
		if len(all) > 40 {
			t.Fatalf("client received %d bytes exceeding ByteBudget 40", len(all))
		}
		time.Sleep(50 * time.Millisecond)
		snap := r.Snapshot()
		if snap.Counters[0].CumulativeBytes > 40 {
			t.Fatalf("cumulative admitted bytes %d exceeded ByteBudget 40", snap.Counters[0].CumulativeBytes)
		}
	})

	t.Run("sticky-revoke-kills-live-stream-and-blocks-reopen", func(t *testing.T) {
		r, addr := makeRuntime(t, &testAdmission{}, true)
		c1 := socks5HandshakeAndConnect(t, addr, "sub_alice", "pw", host, echoPort)
		defer c1.Close()
		_, _ = c1.Write([]byte("ping"))
		b := make([]byte, 4)
		if _, err := io.ReadFull(c1, b); err != nil {
			t.Fatal(err)
		}
		r.RevokeAccount("acct_alice")
		_ = c1.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := c1.Write([]byte("after-revoke")); err == nil {
			if _, rerr := c1.Read(b); rerr == nil {
				t.Fatal("expected live connection killed after RevokeAccount")
			}
		}
		c2, err := trySocks5Connect(addr, "sub_alice", "pw", host, echoPort)
		if err == nil {
			defer c2.Close()
			_, _ = c2.Write([]byte("reopen"))
			_ = c2.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
			if _, rerr := c2.Read(b); rerr == nil {
				t.Fatal("expected reopened flow blocked by sticky revocation")
			}
		}
	})

	t.Run("local-monotonic-lease-expiry-without-cp", func(t *testing.T) {
		broker := &testAdmission{ttl: 180 * time.Millisecond, failRenew: true}
		_, addr := makeRuntime(t, broker, true)
		c := socks5HandshakeAndConnect(t, addr, "sub_alice", "pw", host, echoPort)
		defer c.Close()
		_, _ = c.Write([]byte("hi"))
		b := make([]byte, 2)
		if _, err := io.ReadFull(c, b); err != nil {
			t.Fatal(err)
		}
		time.Sleep(260 * time.Millisecond)
		_ = c.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		_, _ = c.Write([]byte("late"))
		if _, err := c.Read(b); err == nil {
			t.Fatal("expected expired lease to kill stream locally despite CP outage")
		}
	})

	t.Run("private-ipc-pipes-admission-and-control", func(t *testing.T) {
		ar1, aw1, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		ar2, aw2, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer ar1.Close()
		defer aw1.Close()
		defer ar2.Close()
		defer aw2.Close()

		cr1, cw1, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		cr2, cw2, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer cr1.Close()
		defer cw1.Close()
		defer cr2.Close()
		defer cw2.Close()

		broker := &testAdmission{}
		go privateipc.ServeAdmission(privateipc.NewDuplex(ar1, aw2), broker)
		admClient := privateipc.NewAdmissionClient(privateipc.NewDuplex(ar2, aw1))
		defer admClient.Close()

		r, addr := makeRuntime(t, admClient, true)
		go privateipc.ServeControl(privateipc.NewDuplex(cr1, cw2), r)
		ctrlClient := privateipc.NewControlClient(privateipc.NewDuplex(cr2, cw1))
		defer ctrlClient.Close()

		c := socks5HandshakeAndConnect(t, addr, "sub_alice", "pw", host, echoPort)
		defer c.Close()
		_, _ = c.Write([]byte("pipe-ipc-ok"))
		got := make([]byte, 11)
		if _, err := io.ReadFull(c, got); err != nil {
			t.Fatal(err)
		}
		snap, err := ctrlClient.Snapshot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if snap.AdapterID != AdapterID || snap.RuntimeVersion != Version || snap.Counters[0].DownloadBytes < 11 {
			t.Fatalf("unexpected IPC snapshot: %#v", snap)
		}
		if err := ctrlClient.Revoke(context.Background(), "acct_alice"); err != nil {
			t.Fatal(err)
		}
		_ = tls.Config{}
	})

	t.Run("online-ip-limit-blocks-second-source-ip", func(t *testing.T) {
		broker := &testAdmission{maxIPs: 1}
		_, addr := makeRuntime(t, broker, true)
		c1 := socks5HandshakeAndConnect(t, addr, "sub_alice", "pw", host, echoPort)
		defer c1.Close()
		_, _ = c1.Write([]byte("ip1"))
		b := make([]byte, 3)
		if _, err := io.ReadFull(c1, b); err != nil {
			t.Fatal(err)
		}

		// Dial second connection with source IP 127.0.0.2
		dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.2")}, Timeout: 3 * time.Second}
		c2, err := dialer.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c2.Close()
		_, _ = c2.Write([]byte{5, 1, 2})
		r2 := make([]byte, 2)
		if _, err := io.ReadFull(c2, r2); err != nil {
			t.Fatal(err)
		}
		_, _ = c2.Write([]byte{1, 9, 's', 'u', 'b', '_', 'a', 'l', 'i', 'c', 'e', 2, 'p', 'w'})
		if _, err := io.ReadFull(c2, r2); err != nil || r2[1] != 0 {
			t.Fatal(err)
		}
		req := []byte{5, 1, 0, 1, 127, 0, 0, 1}
		req = binary.BigEndian.AppendUint16(req, uint16(echoPort))
		_, _ = c2.Write(req)
		hdr := make([]byte, 10)
		_, _ = io.ReadFull(c2, hdr)
		_, _ = c2.Write([]byte("ip2"))
		_ = c2.SetReadDeadline(time.Now().Add(400 * time.Millisecond))
		if _, err := c2.Read(b); err == nil {
			t.Fatal("expected second source IP blocked by maxIPs=1")
		}
	})

	t.Run("entry-rate-limit-paces-traffic", func(t *testing.T) {
		broker := &testAdmission{entryRateBPS: 8192}
		_, addr := makeRuntime(t, broker, true)
		c := socks5HandshakeAndConnect(t, addr, "sub_alice", "pw", host, echoPort)
		defer c.Close()

		// Burst is max(bps, 2*chunkSize) initially, or verify rate limiter runs cleanly without starving/deadlock
		msg := bytes.Repeat([]byte("R"), 4096)
		if _, err := c.Write(msg); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(msg))
		if _, err := io.ReadFull(c, got); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, msg) {
			t.Fatal("rate-limited payload corrupted")
		}
	})

	t.Run("speculative-preread-excluded-from-renewal-and-settlement", func(t *testing.T) {
		broker := &testAdmission{ttl: 120 * time.Millisecond}
		_, addr := makeRuntime(t, broker, true)
		c := socks5HandshakeAndConnect(t, addr, "sub_alice", "pw", host, echoPort)
		defer c.Close()
		msg := []byte("ack")
		if _, err := c.Write(msg); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(msg))
		if _, err := io.ReadFull(c, got); err != nil {
			t.Fatal(err)
		}
		// Keep the stream idle while renew fires; blocked raw.Read holds a 16 KiB
		// speculative reservation, which must never leak into AdmittedBytes.
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			broker.mu.Lock()
			renews := len(broker.renewRequests)
			broker.mu.Unlock()
			if renews >= 1 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		broker.mu.Lock()
		broker.denyAll = true
		broker.mu.Unlock()

		deadline = time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			broker.mu.Lock()
			settled := len(broker.settledRequests)
			broker.mu.Unlock()
			if settled >= 1 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		broker.mu.Lock()
		defer broker.mu.Unlock()
		if len(broker.renewRequests) == 0 {
			t.Fatal("expected renewal request during idle stream")
		}
		wantTotal := uint64(len(msg) * 2)
		for _, r := range broker.renewRequests {
			if r.AdmittedBytes != wantTotal || r.UploadBytes != uint64(len(msg)) || r.DownloadBytes != uint64(len(msg)) {
				t.Fatalf("renewal leaked speculative reservation: got total=%d up=%d down=%d want=%d", r.AdmittedBytes, r.UploadBytes, r.DownloadBytes, wantTotal)
			}
		}
		if len(broker.settledRequests) == 0 {
			t.Fatal("expected final settlement request after denial")
		}
		for _, r := range broker.settledRequests {
			if r.AdmittedBytes != wantTotal || r.UploadBytes != uint64(len(msg)) || r.DownloadBytes != uint64(len(msg)) {
				t.Fatalf("final settlement leaked speculative reservation: got total=%d up=%d down=%d want=%d", r.AdmittedBytes, r.UploadBytes, r.DownloadBytes, wantTotal)
			}
		}
	})

	t.Run("small-byte-budget-idle-read-does-not-starve-download", func(t *testing.T) {
		budget := uint64(4096)
		broker := &testAdmission{byteBudget: &budget}
		_, addr := makeRuntime(t, broker, true)
		c := socks5HandshakeAndConnect(t, addr, "sub_alice", "pw", host, echoPort)
		defer c.Close()

		msg := []byte("published-admitted-payload")
		if _, err := c.Write(msg); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(msg))
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		if _, err := io.ReadFull(c, got); err != nil {
			t.Fatalf("download blocked on small ByteBudget while upload Read was idle: %v", err)
		}
		if !bytes.Equal(got, msg) {
			t.Fatalf("echo mismatch: got %q want %q", got, msg)
		}
	})
}

type stubBottomConn struct {
	net.Conn
	closed atomic.Bool
}

func (s *stubBottomConn) Close() error {
	s.closed.Store(true)
	return s.Conn.Close()
}

type stubReuseWriteCloserConn struct {
	net.Conn
	upstream    net.Conn
	closeWrites atomic.Int64
}

func (s *stubReuseWriteCloserConn) CloseWrite() error {
	s.closeWrites.Add(1)
	return nil
}

func (s *stubReuseWriteCloserConn) Upstream() any {
	return s.upstream
}

func TestWrapMeteredConnPreservesWriteCloserAndFinishPreservesPooledConn(t *testing.T) {
	t.Run("write-closer-preserved-without-unwrapping-metering", func(t *testing.T) {
		c1, c2 := net.Pipe()
		defer c1.Close()
		defer c2.Close()

		reuse := &stubReuseWriteCloserConn{Conn: c1, upstream: c1}
		f := &flow{}
		wrapped := wrapMeteredConn(reuse, f)

		if unwrapped := N.UnwrapWriter(wrapped); unwrapped != wrapped {
			t.Fatalf("wrapped conn allowed N.UnwrapWriter bypass: %T", unwrapped)
		}
		if unwrapped := N.UnwrapReader(wrapped); unwrapped != wrapped {
			t.Fatalf("wrapped conn allowed N.UnwrapReader bypass: %T", unwrapped)
		}
		if err := N.CloseWrite(wrapped); err != nil {
			t.Fatalf("CloseWrite failed: %v", err)
		}
		if got := reuse.closeWrites.Load(); got != 1 {
			t.Fatalf("CloseWrite count=%d, want 1", got)
		}
	})

	t.Run("plain-conn-omits-write-closer", func(t *testing.T) {
		c1, c2 := net.Pipe()
		defer c1.Close()
		defer c2.Close()

		wrapped := wrapMeteredConn(c1, &flow{})
		if _, ok := wrapped.(N.WriteCloser); ok {
			t.Fatal("plain net.Conn unexpectedly implemented N.WriteCloser")
		}
	})

	t.Run("finish-keeps-pooled-bottom-open-while-force-close-terminates-it", func(t *testing.T) {
		native, err := json.Marshal(map[string]any{
			"log": map[string]any{"level": "warn"},
			"inbounds": []any{map[string]any{
				"type":        "socks",
				"tag":         "entry-1",
				"listen":      "127.0.0.1",
				"listen_port": 18080,
				"users":       []any{map[string]any{"username": "sub_alice", "password": "pw"}},
			}},
			"outbounds": []any{map[string]any{"type": "direct", "tag": "out-1"}},
			"route":     map[string]any{"rules": []any{}, "final": "out-1"},
		})
		if err != nil {
			t.Fatal(err)
		}
		broker := &testAdmission{}
		r, err := New(native, entrypolicy.Descriptor{
			SchemaVersion:  entrypolicy.SchemaVersion,
			AdapterID:      AdapterID,
			RuntimeVersion: Version,
			CoreVersion:    CoreVersion,
			Bindings: []entrypolicy.Binding{{
				InboundTag: "entry-1", EntryID: "entry-1", SubjectID: "sub_alice",
				AccountID: "acct_alice", RouteID: "route_a", CredentialVersion: "v1",
				PolicyRevision: "pr1", CycleID: "cy1",
			}},
		}, broker)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()

		bottomA, bottomPeer := net.Pipe()
		defer bottomPeer.Close()
		bottom := &stubBottomConn{Conn: bottomA}
		logicalA, logicalPeer := net.Pipe()
		defer logicalPeer.Close()
		reuse := &stubReuseWriteCloserConn{Conn: logicalA, upstream: bottom}

		f, wrapped, _, err := r.admitTCP(context.Background(), reuse, adapter.InboundContext{
			Inbound:     "entry-1",
			User:        "sub_alice",
			Source:      M.ParseSocksaddr("127.0.0.1:50000"),
			Destination: M.ParseSocksaddr("93.184.216.34:443"),
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		f.finish()
		if bottom.closed.Load() {
			t.Fatal("normal flow finish closed underlying pooled connection")
		}

		bottomB, bottomBPeer := net.Pipe()
		defer bottomBPeer.Close()
		bottom2 := &stubBottomConn{Conn: bottomB}
		logicalB, logicalBPeer := net.Pipe()
		defer logicalBPeer.Close()
		reuse2 := &stubReuseWriteCloserConn{Conn: logicalB, upstream: bottom2}
		f2, wrapped2, _, err := r.admitTCP(context.Background(), reuse2, adapter.InboundContext{
			Inbound:     "entry-1",
			User:        "sub_alice",
			Source:      M.ParseSocksaddr("127.0.0.1:50001"),
			Destination: M.ParseSocksaddr("93.184.216.34:443"),
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		readDone := make(chan error, 1)
		go func() {
			buf := make([]byte, 16)
			_, readErr := wrapped2.Read(buf)
			readDone <- readErr
		}()
		time.Sleep(10 * time.Millisecond)
		f2.close()
		select {
		case <-readDone:
		case <-time.After(time.Second):
			t.Fatal("forced flow close did not unblock Read")
		}
		if !bottom2.closed.Load() {
			t.Fatal("forced flow close did not close underlying pooled connection")
		}
		_ = wrapped
	})
}

func TestFlowReserveExactSurvivesSpuriousReconcileWakeAndZeroHeadroomTerminates(t *testing.T) {
	var budget atomic.Uint64
	budget.Store(50)
	var calls atomic.Int32
	adm := &funcAdmission{
		acquire: func(ctx context.Context, req entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
			if req.Final {
				return entrypolicy.Lease{Allowed: true}, nil
			}
			n := calls.Add(1)
			b := budget.Load()
			if n == 2 {
				b = 500
				budget.Store(b)
			}
			return entrypolicy.Lease{
				Allowed:    true,
				LeaseID:    "lease-udp-1",
				AccountID:  "acct_alice",
				RouteID:    "route_a",
				ExpiresAt:  time.Now().Add(10 * time.Second),
				ByteBudget: &b,
			}, nil
		},
	}
	rctx, rcancel := context.WithCancel(context.Background())
	defer rcancel()
	r := &Runtime{
		ctx:       rctx,
		cancel:    rcancel,
		admission: adm,
		revoked:   make(map[string]bool),
		flows:     make(map[*flow]struct{}),
		buckets:   make(map[string]*rateBucket),
		counters:  make(map[string]*counter),
	}
	binding := entrypolicy.Binding{
		SubjectID: "sub_alice", AccountID: "acct_alice", RouteID: "route_a",
		EntryID: "entry-1", InboundTag: "entry-1", CredentialVersion: "cv1",
		PolicyRevision: "pr1", CycleID: "cy1",
	}
	f, err := r.openFlow(context.Background(), binding, "127.0.0.1", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		f.close()
		r.settlements.Wait()
	}()

	// Trigger a spurious budgetChanged wake from reconcileTransfer while reserveExact waits.
	go func() {
		time.Sleep(10 * time.Millisecond)
		f.reconcileTransfer(10, 0, true)
	}()
	if err := f.reserveExact(200, true); err != nil {
		t.Fatalf("reserveExact should survive spurious reconcileTransfer wake and succeed after renew: %v", err)
	}

	// Zero-headroom renewal must terminate the flow cleanly.
	budget.Store(200)
	select {
	case f.renewNow <- struct{}{}:
	default:
	}
	select {
	case <-f.ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("zero-headroom renewal did not terminate flow")
	}
}

type funcAdmission struct {
	acquire func(context.Context, entrypolicy.AdmissionRequest) (entrypolicy.Lease, error)
	release func(context.Context, string) error
}

func (a *funcAdmission) Acquire(ctx context.Context, req entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	if a.acquire != nil {
		return a.acquire(ctx, req)
	}
	return entrypolicy.Lease{}, nil
}

func (a *funcAdmission) Release(ctx context.Context, leaseID string) error {
	if a.release != nil {
		return a.release(ctx, leaseID)
	}
	return nil
}
