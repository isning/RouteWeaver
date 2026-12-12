package managedsingbox

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	M "github.com/sagernet/sing/common/metadata"

	"routeweaver/internal/entrypolicy"
)

var excludedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

type compiledDestinationPolicy struct {
	allowCIDRs []netip.Prefix
}

func compileDestinationPolicy(p entrypolicy.DestinationPolicy) (compiledDestinationPolicy, error) {
	prefixes := make([]netip.Prefix, 0, len(p.AllowCIDRs))
	for _, raw := range p.AllowCIDRs {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			return compiledDestinationPolicy{}, err
		}
		if prefix.Bits() == 0 {
			return compiledDestinationPolicy{}, errors.New("wildcard destination CIDR is forbidden")
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return compiledDestinationPolicy{allowCIDRs: prefixes}, nil
}

func (p compiledDestinationPolicy) allows(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	for _, prefix := range p.allowCIDRs {
		if prefix.Contains(ip) {
			return true
		}
	}
	return isPublicAddress(ip)
}

func isPublicAddress(addr netip.Addr) bool {
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() || addr.IsMulticast() {
		return false
	}
	if addr.Is6() && !netip.MustParsePrefix("2000::/3").Contains(addr) {
		return false
	}
	for _, prefix := range excludedPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

func buildDestinationResolver(dns entrypolicy.DestinationDNS) (*net.Resolver, string) {
	network := "ip"
	switch dns.AddressFamily {
	case "ipv4":
		network = "ip4"
	case "ipv6":
		network = "ip6"
	}
	if dns.Address == "" {
		return net.DefaultResolver, network
	}
	port := dns.Port
	if port == 0 {
		port = 53
	}
	transport := dns.Transport
	if transport == "" {
		transport = "udp"
	}
	server := net.JoinHostPort(dns.Address, strconv.Itoa(port))
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, transport, server)
		},
	}, network
}

// resolveAndPin validates literal IPs directly against policy or resolves FQDN
// once via resolver and returns the pinned allowed IP address so no secondary
// unpinned DNS lookup can swap in a forbidden target.
func resolveAndPin(ctx context.Context, dest M.Socksaddr, policy compiledDestinationPolicy, resolver *net.Resolver, network string) (pinned M.Socksaddr, origDomain string, err error) {
	if !dest.IsValid() || dest.Port == 0 {
		return M.Socksaddr{}, "", errors.New("destination address and port required")
	}
	if dest.Addr.IsValid() {
		ip := dest.Addr.Unmap()
		if !policy.allows(ip) {
			return M.Socksaddr{}, "", errors.New("destination IP denied by entry policy")
		}
		return M.SocksaddrFrom(ip, dest.Port), "", nil
	}
	host := strings.TrimSuffix(strings.TrimSpace(dest.Fqdn), ".")
	if host == "" {
		return M.Socksaddr{}, "", errors.New("destination domain empty")
	}
	if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
		ip = ip.Unmap()
		if !policy.allows(ip) {
			return M.Socksaddr{}, "", errors.New("destination IP denied by entry policy")
		}
		return M.SocksaddrFrom(ip, dest.Port), "", nil
	}
	resolveCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	addrs, err := resolver.LookupNetIP(resolveCtx, network, host)
	if err != nil || len(addrs) == 0 {
		return M.Socksaddr{}, "", errors.New("destination domain resolution failed")
	}
	for _, candidate := range addrs {
		if !policy.allows(candidate.Unmap()) {
			return M.Socksaddr{}, "", errors.New("resolved destination IPs denied by entry policy")
		}
	}
	return M.SocksaddrFrom(addrs[0].Unmap(), dest.Port), host, nil
}
