package managedsingbox

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"testing"

	M "github.com/sagernet/sing/common/metadata"

	"routeweaver/internal/entrypolicy"
)

func TestDestinationPolicyAndPinning(t *testing.T) {
	restricted, err := compileDestinationPolicy(entrypolicy.DestinationPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	allowLoopback, err := compileDestinationPolicy(entrypolicy.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}})
	if err != nil {
		t.Fatal(err)
	}

	for _, blocked := range []string{"127.0.0.1:80", "10.0.0.1:80", "192.168.1.1:80", "169.254.169.254:80", "100.64.0.1:80", "0.0.0.0:80", "[::1]:80", "[fc00::1]:80"} {
		if _, _, err := resolveAndPin(context.Background(), M.ParseSocksaddr(blocked), restricted, net.DefaultResolver, "ip"); err == nil {
			t.Fatalf("expected blocked literal destination %s", blocked)
		}
	}

	pinned, _, err := resolveAndPin(context.Background(), M.ParseSocksaddr("1.1.1.1:443"), restricted, net.DefaultResolver, "ip")
	if err != nil || pinned.Addr != netip.MustParseAddr("1.1.1.1") || pinned.Port != 443 {
		t.Fatalf("expected public IP allowed and pinned, got %v err=%v", pinned, err)
	}

	if _, _, err := resolveAndPin(context.Background(), M.ParseSocksaddr("127.0.0.1:8080"), allowLoopback, net.DefaultResolver, "ip"); err != nil {
		t.Fatalf("expected AllowCIDRs loopback allowed: %v", err)
	}
}

func TestDestinationCustomDNSResolutionAndPolicyFilter(t *testing.T) {
	// Serve minimal UDP DNS A response on localhost:answer = 93.184.216.34 or 127.0.0.1
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	addr := pc.LocalAddr().(*net.UDPAddr)

	var ipMu sync.Mutex
	replyIP := []byte{93, 184, 216, 34}
	go func() {
		buf := make([]byte, 512)
		for {
			n, remote, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 12 {
				continue
			}
			resp := make([]byte, 0, n+16)
			resp = append(resp, buf[0], buf[1], 0x81, 0x80, 0, 1, 0, 1, 0, 0, 0, 0)
			// Find end of QNAME
			idx := 12
			for idx < n && buf[idx] != 0 {
				idx += int(buf[idx]) + 1
			}
			idx += 5 // null + qtype(2) + qclass(2)
			if idx > n {
				continue
			}
			resp = append(resp, buf[12:idx]...)
			// Answer: pointer 0xc00c, Type A (1), Class IN (1), TTL 60, RDLEN 4, IP
			resp = append(resp, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4)
			ipMu.Lock()
			resp = append(resp, replyIP...)
			ipMu.Unlock()
			_, _ = pc.WriteTo(resp, remote)
		}
	}()

	resolver, network := buildDestinationResolver(entrypolicy.DestinationDNS{
		Address:       "127.0.0.1",
		Port:          addr.Port,
		Transport:     "udp",
		AddressFamily: "ipv4",
	})
	restricted, _ := compileDestinationPolicy(entrypolicy.DestinationPolicy{})

	pinned, domain, err := resolveAndPin(context.Background(), M.ParseSocksaddr("example.com:443"), restricted, resolver, network)
	if err != nil {
		t.Fatalf("custom DNS pin failed: %v", err)
	}
	if domain != "example.com" || pinned.Addr != netip.MustParseAddr("93.184.216.34") || pinned.Port != 443 {
		t.Fatalf("unexpected resolved pin: domain=%q pinned=%v", domain, pinned)
	}

	// Poisoned private answer must be blocked by policy
	ipMu.Lock()
	replyIP = []byte{10, 0, 0, 5}
	ipMu.Unlock()
	if _, _, err := resolveAndPin(context.Background(), M.ParseSocksaddr("evil.example:443"), restricted, resolver, network); err == nil {
		t.Fatal("expected poisoned private DNS answer to be blocked")
	}
}

func TestDestinationPolicyRejectsWildcardCIDRAndUnspecifiedMulticast(t *testing.T) {
	for _, wildcard := range []string{"0.0.0.0/0", "::/0"} {
		if _, err := compileDestinationPolicy(entrypolicy.DestinationPolicy{AllowCIDRs: []string{wildcard}}); err == nil {
			t.Fatalf("expected wildcard CIDR %s to be rejected", wildcard)
		}
	}
	policy, err := compileDestinationPolicy(entrypolicy.DestinationPolicy{
		AllowCIDRs: []string{"0.0.0.0/8", "224.0.0.0/4", "::/64", "ff00::/8"},
	})
	if err != nil {
		t.Fatalf("unexpected error compiling non-wildcard CIDRs: %v", err)
	}
	for _, addr := range []string{"0.0.0.0", "::", "224.0.0.1", "ff02::1"} {
		if policy.allows(netip.MustParseAddr(addr)) {
			t.Fatalf("expected %s to be denied even when covered by AllowCIDRs", addr)
		}
	}
}

func TestDestinationResolveAndPinFailsClosedOnMixedDNSAnswers(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	addr := pc.LocalAddr().(*net.UDPAddr)

	var ipMu sync.Mutex
	replyIPs := [][]byte{{93, 184, 216, 34}, {10, 0, 0, 5}}
	go func() {
		buf := make([]byte, 512)
		for {
			n, remote, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 12 {
				continue
			}
			idx := 12
			for idx < n && buf[idx] != 0 {
				idx += int(buf[idx]) + 1
			}
			idx += 5
			if idx > n {
				continue
			}
			ipMu.Lock()
			ips := append([][]byte(nil), replyIPs...)
			ipMu.Unlock()
			resp := make([]byte, 0, n+16*len(ips))
			resp = append(resp, buf[0], buf[1], 0x81, 0x80, 0, 1, 0, byte(len(ips)), 0, 0, 0, 0)
			resp = append(resp, buf[12:idx]...)
			for _, ip := range ips {
				resp = append(resp, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4)
				resp = append(resp, ip...)
			}
			_, _ = pc.WriteTo(resp, remote)
		}
	}()

	resolver, network := buildDestinationResolver(entrypolicy.DestinationDNS{
		Address:       "127.0.0.1",
		Port:          addr.Port,
		Transport:     "udp",
		AddressFamily: "ipv4",
	})
	restricted, _ := compileDestinationPolicy(entrypolicy.DestinationPolicy{})

	// Public IP first, private IP second: must fail closed.
	if _, _, err := resolveAndPin(context.Background(), M.ParseSocksaddr("mixed.example:443"), restricted, resolver, network); err == nil {
		t.Fatal("expected mixed public+private DNS answer set to fail closed")
	}

	// Private IP first, public IP second: must also fail closed.
	ipMu.Lock()
	replyIPs = [][]byte{{10, 0, 0, 5}, {93, 184, 216, 34}}
	ipMu.Unlock()
	if _, _, err := resolveAndPin(context.Background(), M.ParseSocksaddr("mixed2.example:443"), restricted, resolver, network); err == nil {
		t.Fatal("expected mixed private+public DNS answer set to fail closed")
	}

	// All public IPs: succeeds and pins the first IP.
	ipMu.Lock()
	replyIPs = [][]byte{{93, 184, 216, 34}, {1, 1, 1, 1}}
	ipMu.Unlock()
	pinned, domain, err := resolveAndPin(context.Background(), M.ParseSocksaddr("allpublic.example:443"), restricted, resolver, network)
	if err != nil {
		t.Fatalf("expected all-public DNS answer set to pass, got %v", err)
	}
	if domain != "allpublic.example" || pinned.Addr != netip.MustParseAddr("93.184.216.34") || pinned.Port != 443 {
		t.Fatalf("expected first pinned IP 93.184.216.34:443, got domain=%q pinned=%v", domain, pinned)
	}
}
