package domain

import (
	"fmt"
	"net/netip"
	"net/url"
	"strings"
	"unicode"
)

type DestinationPolicy struct {
	AllowCIDRs []string `json:"allowCidrs,omitempty"`
}

func ValidateDestinationPolicy(p *DestinationPolicy) error {
	if p == nil {
		return nil
	}
	if len(p.AllowCIDRs) > 64 {
		return fmt.Errorf("too many destination exceptions")
	}
	seen := map[string]bool{}
	for _, raw := range p.AllowCIDRs {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil || prefix != prefix.Masked() || prefix.Bits() == 0 || seen[raw] {
			return fmt.Errorf("destination exceptions must be unique canonical non-default CIDRs")
		}
		seen[raw] = true
	}
	return nil
}

func ValidateXrayFreedomOptions(p *XrayFreedomOptions) error {
	if p == nil {
		return nil
	}
	if p.ProxyProtocol < 0 || p.ProxyProtocol > 2 {
		return fmt.Errorf("Xray direct PROXY protocol version is invalid")
	}
	if p.DomainStrategy != "" && !validXrayDomainStrategy(p.DomainStrategy) {
		return fmt.Errorf("Xray direct domain strategy is unsupported")
	}
	if p.ProxyProtocol == 0 && p.DomainStrategy == "" {
		return fmt.Errorf("Xray direct options must set a domain strategy or PROXY protocol")
	}
	return nil
}

func validXrayDomainStrategy(strategy string) bool {
	switch strategy {
	case "AsIs", "UseIP", "UseIPv4", "UseIPv6", "UseIPv4v6", "UseIPv6v4", "ForceIP", "ForceIPv4", "ForceIPv6", "ForceIPv4v6", "ForceIPv6v4":
		return true
	default:
		return false
	}
}

func ValidateCoreDirectOutboundOptions(p *CoreDirectOutboundOptions) error {
	if p == nil {
		return nil
	}
	if p.BindInterface != "" {
		if len(p.BindInterface) > 15 || p.BindInterface == "." || p.BindInterface == ".." || strings.IndexFunc(p.BindInterface, func(r rune) bool {
			return r == '/' || r == ':' || unicode.IsSpace(r) || unicode.IsControl(r)
		}) >= 0 {
			return fmt.Errorf("direct outbound bind interface name is invalid")
		}
	}
	if p.RoutingMark > 0x7fffffff {
		return fmt.Errorf("direct outbound routing mark must not exceed 2147483647")
	}
	if p.SourceAddress != "" {
		source, err := netip.ParseAddr(p.SourceAddress)
		if err != nil || source.Zone() != "" || source.IsUnspecified() || source.IsMulticast() || source.Is4In6() {
			return fmt.Errorf("direct outbound source address requires an unscoped unicast IP")
		}
	}
	return nil
}

// Unencrypted VLESS is supported only for an explicitly addressed trusted
// private/loopback entry, never a public DNS name or public address.
func ValidatePublishedEntrySecurity(route PublishedRoute, connection Connection) error {
	if connection.Protocol != "vless" || connection.TLS != nil && connection.TLS.Enabled {
		return nil
	}
	address, err := netip.ParseAddr(route.PublicHost)
	if err != nil || !(address.IsPrivate() || address.IsLoopback()) {
		return fmt.Errorf("public VLESS entries require TLS; unencrypted entries are restricted to explicit private or loopback IPs")
	}
	return nil
}

// ValidateListenerTransport prevents dial-only intent from being reinterpreted
// as response headers or silently ignored by a server listener. Request headers
// belong to client endpoints/connectors, not the listener's public template.
func ValidateListenerTransport(c Connection) error {
	if c.ShadowTLS != nil {
		return fmt.Errorf("configure ShadowTLS on the listener, not its connection")
	}
	if c.Protocol == "vmess" && c.VMessSecurity != "" && c.VMessSecurity != "auto" {
		return fmt.Errorf("VMESS_SECURITY_OUTBOUND_ONLY: listener accepts automatic security negotiation")
	}
	if c.Transport == nil {
		return nil
	}
	if c.Transport.FinalMask != nil {
		for _, mask := range c.Transport.FinalMask.UDP {
			if mask.Type == "udphop" {
				return fmt.Errorf("FinalMask udphop is client-only")
			}
		}
	}
	if c.Transport.TCPHTTPMethod != "" {
		return fmt.Errorf("TCP HTTP request method belongs to an outbound connection")
	}
	if len(c.Transport.Headers) > 0 {
		return fmt.Errorf("HEADERS_OUTBOUND_ONLY: request headers cannot configure a server listener")
	}
	if c.Transport.Authority != "" {
		return fmt.Errorf("GRPC_AUTHORITY_OUTBOUND_ONLY: listener authority is not enforced")
	}
	if c.Transport.XHTTPMultiplex != nil {
		return fmt.Errorf("XHTTP_MULTIPLEX_OUTBOUND_ONLY")
	}
	if c.Transport.XHTTPUplinkChunkSize != 0 {
		return fmt.Errorf("XHTTP_UPLINK_CHUNK_SIZE_OUTBOUND_ONLY")
	}
	if c.Transport.GRPCKeepalive != nil {
		if c.Transport.Type != "grpc" {
			return fmt.Errorf("gRPC keepalive requires gRPC transport")
		}
		if err := validateGRPCKeepalive(c.Transport.GRPCKeepalive); err != nil {
			return err
		}
	}
	if err := validateHTTPTimeouts(c.Transport); err != nil {
		return err
	}
	if c.Transport.Type == "ws" || c.Transport.Type == "httpupgrade" || c.Transport.Type == "xhttp" || c.Transport.Type == "http" {
		path := c.Transport.Path
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		parsed, err := url.ParseRequestURI(path)
		if err != nil || strings.ContainsAny(path, "?#") || parsed.Path != path || c.Transport.Type == "ws" && parsed.EscapedPath() != path {
			return fmt.Errorf("LISTENER_PATH_UNSUPPORTED: enter a decoded path without query, fragment or percent escapes (WebSocket also requires URI-safe characters); configure request URL options on the client endpoint instead")
		}
	}
	return nil
}
