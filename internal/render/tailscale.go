package render

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"routeweaver/internal/domain"
)

func validateTailscaleConnector(connector domain.ServerConnector, instance domain.CoreInstance) error {
	if !IsSingBoxServerVersion(instance.AdapterID, instance.Version) {
		return fmt.Errorf("Tailscale endpoint requires a verified sing-box version")
	}
	if connector.Tailscale == nil || connector.Connection.Protocol != "tailscale" {
		return fmt.Errorf("Tailscale connector requires endpoint settings")
	}
	if err := domain.ValidateConnection(connector.Connection); err != nil {
		return fmt.Errorf("Tailscale endpoint: %w", err)
	}
	o := connector.Tailscale
	if o.ControlURL != "" {
		u, err := url.Parse(o.ControlURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("Tailscale control URL must be an HTTPS URL without credentials, query, or fragment")
		}
	}
	if o.Hostname != "" && (strings.ContainsAny(o.Hostname, " /\\\t\r\n\x00") || len(o.Hostname) > 253) {
		return fmt.Errorf("invalid Tailscale hostname")
	}
	if o.ExitNode != "" && strings.ContainsAny(o.ExitNode, " /\\\t\r\n\x00") {
		return fmt.Errorf("invalid Tailscale exit node")
	}
	for _, route := range o.AdvertiseRoutes {
		if _, err := netip.ParsePrefix(route); err != nil {
			return fmt.Errorf("invalid Tailscale advertised route %q", route)
		}
	}
	for _, tag := range o.AdvertiseTags {
		if !strings.HasPrefix(tag, "tag:") || len(tag) <= 4 || strings.ContainsAny(tag, " ,\t\r\n\x00") {
			return fmt.Errorf("invalid Tailscale advertised tag")
		}
	}
	if o.ListenPort < 0 || o.ListenPort > 65535 || o.RelayServerPort < 0 || o.RelayServerPort > 65535 {
		return fmt.Errorf("Tailscale ports must be between 0 and 65535")
	}
	for _, endpoint := range o.RelayServerStaticEndpoints {
		host, port, err := net.SplitHostPort(endpoint)
		if err != nil || host == "" {
			return fmt.Errorf("invalid Tailscale relay endpoint")
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("invalid Tailscale relay endpoint port")
		}
	}
	if o.SystemInterfaceMTU > 1<<20 {
		return fmt.Errorf("Tailscale interface MTU is out of range")
	}
	if !o.SystemInterface && (o.SystemInterfaceName != "" || o.SystemInterfaceMTU != 0) {
		return fmt.Errorf("Tailscale system interface name and MTU require system interface mode")
	}
	if o.SystemInterfaceName != "" && !validNetworkInterfaceName(o.SystemInterfaceName) {
		return fmt.Errorf("invalid Tailscale system interface name")
	}
	for _, dir := range []string{o.StateDirectory, o.TaildropDirectory} {
		if dir == "" {
			continue
		}
		clean := path.Clean(dir)
		if path.IsAbs(dir) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.ContainsAny(dir, "\\\x00\r\n") {
			return fmt.Errorf("Tailscale state and Taildrop paths must stay relative to the core state directory")
		}
	}
	if o.UDPTimeout != "" {
		if _, err := time.ParseDuration(o.UDPTimeout); err != nil || strings.HasPrefix(o.UDPTimeout, "-") {
			return fmt.Errorf("invalid Tailscale UDP timeout")
		}
	}
	if o.NetworkStrategy != "" && o.NetworkStrategy != "default" && o.NetworkStrategy != "fallback" && o.NetworkStrategy != "hybrid" {
		return fmt.Errorf("invalid Tailscale network strategy")
	}
	for _, network := range append(append([]string(nil), o.NetworkType...), o.FallbackNetworkType...) {
		if network != "cellular" && network != "ethernet" && network != "other" && network != "wifi" {
			return fmt.Errorf("invalid Tailscale network type")
		}
	}
	if o.FallbackDelay != "" {
		if _, err := time.ParseDuration(o.FallbackDelay); err != nil || strings.HasPrefix(o.FallbackDelay, "-") {
			return fmt.Errorf("invalid Tailscale fallback delay")
		}
	}
	if resolver := o.DomainResolver; resolver != nil {
		if resolver.Server == "" || resolver.Timeout != "" && !validDuration(resolver.Timeout) || !has([]string{"", "as_is", "prefer_ipv4", "prefer_ipv6", "ipv4_only", "ipv6_only"}, resolver.Strategy) {
			return fmt.Errorf("invalid Tailscale domain resolver")
		}
		if resolver.ClientSubnet != "" {
			if _, err := netip.ParsePrefix(resolver.ClientSubnet); err != nil {
				return fmt.Errorf("invalid Tailscale domain resolver client subnet")
			}
		}
	}
	if connector.ConnectTimeoutSeconds < 0 || connector.ConnectTimeoutSeconds > 2147483647 {
		return fmt.Errorf("Tailscale connect timeout is out of range")
	}
	if err := validateEndpointNetworkStrategyDialConflict(o.NetworkStrategy, connector); err != nil {
		return fmt.Errorf("Tailscale: %w", err)
	}
	if err := validateServerConnectorDial(connector, instance); err != nil {
		return fmt.Errorf("Tailscale dial settings: %w", err)
	}
	return nil
}

func validDuration(value string) bool {
	_, err := time.ParseDuration(value)
	return err == nil && !strings.HasPrefix(value, "-")
}

func tailscaleSingBox(connector domain.ServerConnector) (map[string]any, error) {
	raw, err := json.Marshal(connector.Tailscale)
	if err != nil {
		return nil, err
	}
	endpoint := map[string]any{}
	if err := json.Unmarshal(raw, &endpoint); err != nil {
		return nil, err
	}
	endpoint = singBoxSnakeCase(endpoint).(map[string]any)
	endpoint["type"] = "tailscale"
	endpoint["tag"] = connector.ID
	if connector.Via != "" {
		endpoint["detour"] = connector.Via
	}
	if connector.TCP != nil {
		addSingBoxTCPOptions(endpoint, connector.TCP)
	}
	if connector.ConnectTimeoutSeconds > 0 {
		endpoint["connect_timeout"] = fmt.Sprintf("%ds", connector.ConnectTimeoutSeconds)
	}
	if connector.BindInterface != "" {
		endpoint["bind_interface"] = connector.BindInterface
	}
	if connector.SourceAddress != "" {
		field := "inet6_bind_address"
		if net.ParseIP(connector.SourceAddress).To4() != nil {
			field = "inet4_bind_address"
		}
		endpoint[field] = connector.SourceAddress
	}
	if connector.UDPFragment != nil {
		endpoint["udp_fragment"] = *connector.UDPFragment
	}
	return endpoint, nil
}
