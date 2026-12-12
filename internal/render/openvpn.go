package render

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/netip"
	"reflect"
	"strings"
	"time"

	"routeweaver/internal/domain"
)

func validateOpenVPNClientConnector(connector domain.ServerConnector, instance domain.CoreInstance) error {
	if !IsSingBoxServerVersion(instance.AdapterID, instance.Version) {
		return fmt.Errorf("OpenVPN client endpoint requires a verified sing-box version")
	}
	if connector.OpenVPN == nil || connector.WireGuard != nil {
		return fmt.Errorf("OpenVPN connector requires dedicated client endpoint settings")
	}
	if connector.OpenVPNDNS != nil && !connector.OpenVPNDNS.Enabled && (connector.OpenVPNDNS.UseAsDefault || connector.OpenVPNDNS.AcceptDefaultResolvers != nil || connector.OpenVPNDNS.AcceptSearchDomain != nil) {
		return fmt.Errorf("OpenVPN DNS options require pushed DNS to be enabled")
	}
	if connector.OpenVPNDNS != nil && connector.OpenVPNDNS.UseAsDefault && (connector.OpenVPNDNS.AcceptDefaultResolvers == nil || !*connector.OpenVPNDNS.AcceptDefaultResolvers) {
		return fmt.Errorf("OpenVPN default DNS requires accepting pushed default resolvers")
	}
	if connector.OpenVPNDNS != nil && !connector.OpenVPNDNS.Enabled && (connector.OpenVPNDNS.UseAsDefault || connector.OpenVPNDNS.AcceptDefaultResolvers != nil || connector.OpenVPNDNS.AcceptSearchDomain != nil) {
		return fmt.Errorf("OpenVPN DNS options require pushed DNS to be enabled")
	}
	connection := connector.Connection
	if err := domain.ValidateConnection(domain.Connection{Protocol: "socks", Host: connection.Host, Port: connection.Port}); err != nil {
		return fmt.Errorf("OpenVPN server: %w", err)
	}
	if (connection.Username == "") != (connection.Password == "") {
		return fmt.Errorf("OpenVPN username and password must be provided together")
	}
	plain := domain.Connection{Protocol: "openvpn", Host: connection.Host, Port: connection.Port,
		Username: connection.Username, Password: connection.Password}
	if !reflect.DeepEqual(connection, plain) {
		return fmt.Errorf("OpenVPN connector contains unsupported generic connection options")
	}
	if connector.TLSMinVersion != "" || connector.TLSMaxVersion != "" || connector.TLSHandshakeTimeoutSeconds != 0 ||
		connector.TLSCAPEM != "" || connector.TLSSessionResumption {
		return fmt.Errorf("OpenVPN uses its endpoint-specific TLS settings")
	}
	dial := connector
	dial.Connection = domain.Connection{Protocol: "socks", Host: connection.Host, Port: connection.Port}
	dial.UDPFragment = nil
	if err := validateServerConnectorDial(dial, instance); err != nil {
		return fmt.Errorf("OpenVPN dial settings: %w", err)
	}
	if connector.UDPFragment != nil && !IsSingBoxServerAdapter(instance.AdapterID) {
		return fmt.Errorf("OpenVPN UDP fragmentation requires sing-box")
	}
	options := connector.OpenVPN
	if options.Mode != "" && options.Mode != "tls" && options.Mode != "static_key" {
		return fmt.Errorf("invalid OpenVPN mode")
	}
	mode := options.Mode
	if mode == "" {
		mode = "tls"
	}
	if mode == "tls" && (options.TLS == nil || (len(options.TLS.Certificate) == 0 && options.TLS.CertificatePath == "" && len(options.TLS.PeerFingerprint) == 0)) {
		return fmt.Errorf("OpenVPN TLS mode requires a CA certificate or peer fingerprint")
	}
	if options.TLS != nil {
		tlsOptions := options.TLS
		if (len(tlsOptions.ClientCertificate) == 0) != (len(tlsOptions.ClientKey) == 0) || (tlsOptions.ClientCertificatePath == "") != (tlsOptions.ClientKeyPath == "") {
			return fmt.Errorf("OpenVPN client certificate and key must be provided together")
		}
		if len(tlsOptions.ClientCertificate) > 0 && tlsOptions.ClientCertificatePath != "" || len(tlsOptions.ClientKey) > 0 && tlsOptions.ClientKeyPath != "" {
			return fmt.Errorf("OpenVPN client certificate must use either inline material or file paths")
		}
		if len(tlsOptions.ClientCertificate) > 0 {
			if _, err := tls.X509KeyPair([]byte(strings.Join(tlsOptions.ClientCertificate, "\n")), []byte(strings.Join(tlsOptions.ClientKey, "\n"))); err != nil {
				return fmt.Errorf("invalid OpenVPN client certificate or key")
			}
		}
	}
	if mode == "static_key" && len(options.StaticKey) == 0 && options.StaticKeyPath == "" {
		return fmt.Errorf("OpenVPN static-key mode requires static key material")
	}
	if mode == "static_key" && (connection.Username != "" || connection.Password != "" || options.TLS != nil || len(options.PullFilters) != 0 || options.AuthRetry != "" || options.StaticChallenge != "" || options.StaticChallengeEcho != nil || connector.OpenVPNDNS != nil && (connector.OpenVPNDNS.Enabled || connector.OpenVPNDNS.UseAsDefault || connector.OpenVPNDNS.AcceptDefaultResolvers != nil || connector.OpenVPNDNS.AcceptSearchDomain != nil)) {
		return fmt.Errorf("OpenVPN static-key mode does not support TLS, DNS push, pull filters, or user credentials")
	}
	if options.AuthRetry != "" && options.AuthRetry != "none" && options.AuthRetry != "nointeract" && options.AuthRetry != "interact" {
		return fmt.Errorf("invalid OpenVPN authentication retry policy")
	}
	if (options.StaticChallenge != "" || options.StaticChallengeEcho != nil) && (mode != "tls" || connection.Username == "" || options.StaticChallenge == "") {
		return fmt.Errorf("OpenVPN static challenge requires TLS mode, a challenge, and user credentials")
	}
	if mode == "tls" && (len(options.StaticKey) != 0 || options.StaticKeyPath != "" || options.KeyDirection != "") {
		return fmt.Errorf("OpenVPN TLS mode cannot include static-key settings")
	}
	if options.Network != "" && options.Network != "udp" && options.Network != "udp4" && options.Network != "udp6" && options.Network != "tcp" && options.Network != "tcp4" && options.Network != "tcp6" {
		return fmt.Errorf("invalid OpenVPN network")
	}
	if options.Fragment != nil && *options.Fragment != 0 {
		if *options.Fragment < 68 || *options.Fragment > 65535 || strings.HasPrefix(options.Network, "tcp") {
			return fmt.Errorf("OpenVPN fragmentation requires a valid UDP fragment size")
		}
		for _, server := range options.Servers {
			if strings.HasPrefix(server.Network, "tcp") {
				return fmt.Errorf("OpenVPN fragmentation cannot be used with a TCP failover server")
			}
		}
	}
	if options.ReplayWindow != nil && *options.ReplayWindow > 65536 {
		return fmt.Errorf("invalid OpenVPN replay window size")
	}
	if options.ReplayWindowTime != "" {
		duration, err := time.ParseDuration(options.ReplayWindowTime)
		if err != nil || duration <= 0 || duration%time.Second != 0 || duration > 10*time.Minute {
			return fmt.Errorf("invalid OpenVPN replay window time")
		}
	}
	for _, compression := range []struct {
		value   string
		allowed []string
	}{
		{options.Compression, []string{"none", "no", "lz4", "lz4-v2", "stub", "stub-v2", "disabled", "off"}},
		{options.CompressionLZO, []string{"none", "no", "yes", "adaptive", "asym", "disabled", "off"}},
		{options.AllowCompression, []string{"no", "asym", "yes"}},
	} {
		if compression.value == "" {
			continue
		}
		valid := false
		for _, allowed := range compression.allowed {
			valid = valid || compression.value == allowed
		}
		if !valid {
			return fmt.Errorf("invalid OpenVPN compression setting")
		}
	}
	if mode == "static_key" && options.DataCiphersFallback != "" {
		return fmt.Errorf("OpenVPN data-ciphers-fallback requires TLS mode")
	}
	if options.Topology != "" && options.Topology != "net30" && options.Topology != "p2p" && options.Topology != "subnet" {
		return fmt.Errorf("invalid OpenVPN topology")
	}
	if options.NetworkStrategy != "" && options.NetworkStrategy != "default" && options.NetworkStrategy != "fallback" && options.NetworkStrategy != "hybrid" {
		return fmt.Errorf("invalid OpenVPN network strategy")
	}
	for _, mapping := range []string{options.UDPMapping, options.UDPFiltering} {
		if mapping != "" && mapping != "endpoint_independent" && mapping != "address_dependent" && mapping != "address_and_port_dependent" {
			return fmt.Errorf("invalid OpenVPN UDP NAT policy")
		}
	}
	if options.DomainResolver != nil {
		resolver := options.DomainResolver
		if resolver.Server == "" {
			return fmt.Errorf("OpenVPN domain resolver requires a DNS server tag")
		}
		if resolver.Strategy != "" && resolver.Strategy != "prefer_ipv4" && resolver.Strategy != "prefer_ipv6" && resolver.Strategy != "ipv4_only" && resolver.Strategy != "ipv6_only" {
			return fmt.Errorf("invalid OpenVPN domain resolver strategy")
		}
	}
	if options.TLS != nil && options.TLS.ControlWrap != nil {
		wrap := options.TLS.ControlWrap
		if wrap.Type != "tls_auth" && wrap.Type != "tls_crypt" && wrap.Type != "tls_crypt_v2" {
			return fmt.Errorf("invalid OpenVPN TLS control-wrap type")
		}
		if (len(wrap.Key) == 0) == (wrap.KeyPath == "") {
			return fmt.Errorf("OpenVPN TLS control-wrap requires key content or a key path")
		}
		if wrap.Direction != "" && wrap.Direction != "server" && wrap.Direction != "client" {
			return fmt.Errorf("invalid OpenVPN TLS control-wrap direction")
		}
	}
	for _, filter := range options.PullFilters {
		if filter.Text == "" || (filter.Action != "accept" && filter.Action != "ignore" && filter.Action != "reject") {
			return fmt.Errorf("invalid OpenVPN pull filter")
		}
	}
	for _, route := range options.Routes {
		prefix, err := netip.ParsePrefix(route)
		if err != nil || prefix != prefix.Masked() || (!prefix.Addr().Is4() && (!prefix.Addr().Is6() || prefix.Addr().Is4In6())) {
			return fmt.Errorf("OpenVPN routes must be canonical IPv4 or IPv6 prefixes")
		}
	}
	if options.RouteMetric != nil && (*options.RouteMetric < 0 || *options.RouteMetric > 65535) {
		return fmt.Errorf("invalid OpenVPN route metric")
	}
	if options.RouteGateway != "" {
		gateway, err := netip.ParseAddr(options.RouteGateway)
		if err != nil || !gateway.Is4() {
			return fmt.Errorf("OpenVPN route gateway must be an IPv4 address")
		}
	}
	for _, server := range options.Servers {
		if server.Server == "" || server.ServerPort < 1 || server.ServerPort > 65535 {
			return fmt.Errorf("OpenVPN alternate server requires a host and port from 1 to 65535")
		}
		if server.Network != "" && server.Network != "udp" && server.Network != "udp4" && server.Network != "udp6" && server.Network != "tcp" && server.Network != "tcp4" && server.Network != "tcp6" {
			return fmt.Errorf("invalid OpenVPN alternate server network")
		}
	}
	return nil
}

func openVPNClientSingBox(connector domain.ServerConnector) (map[string]any, error) {
	rawOptions, err := json.Marshal(connector.OpenVPN)
	if err != nil {
		return nil, err
	}
	endpoint := map[string]any{}
	if err := json.Unmarshal(rawOptions, &endpoint); err != nil {
		return nil, err
	}
	endpoint = singBoxSnakeCase(endpoint).(map[string]any)
	endpoint["type"] = "openvpn-client"
	endpoint["tag"] = connector.ID
	endpoint["server"] = connector.Connection.Host
	endpoint["server_port"] = connector.Connection.Port
	if len(connector.OpenVPN.Servers) > 0 {
		servers, _ := endpoint["servers"].([]any)
		primary := map[string]any{"server": connector.Connection.Host, "server_port": connector.Connection.Port}
		if connector.OpenVPN.Network != "" {
			primary["network"] = connector.OpenVPN.Network
		}
		endpoint["servers"] = append([]any{primary}, servers...)
		delete(endpoint, "server")
		delete(endpoint, "server_port")
	}
	if connector.Connection.Username != "" {
		endpoint["username"] = connector.Connection.Username
		endpoint["password"] = connector.Connection.Password
	}
	if connector.Via != "" {
		endpoint["detour"] = connector.Via
	}
	addSingBoxTCPOptions(endpoint, connector.TCP)
	if connector.ConnectTimeoutSeconds != 0 {
		endpoint["connect_timeout"] = fmt.Sprintf("%ds", connector.ConnectTimeoutSeconds)
	}
	if connector.UDPFragment != nil {
		endpoint["udp_fragment"] = *connector.UDPFragment
	}
	if connector.BindInterface != "" {
		endpoint["bind_interface"] = connector.BindInterface
	}
	if connector.SourceAddress != "" {
		field, strategy := "inet6_bind_address", "ipv6_only"
		if netip.MustParseAddr(connector.SourceAddress).Is4() {
			field, strategy = "inet4_bind_address", "ipv4_only"
		}
		endpoint[field] = connector.SourceAddress
		if _, err := netip.ParseAddr(connector.Connection.Host); err != nil && connector.OpenVPN.DomainResolver == nil {
			endpoint["domain_resolver"] = map[string]string{"server": "rw-system-dns", "strategy": strategy}
		}
	}
	options := connector.OpenVPN
	if options.BindAddressNoPort != nil {
		endpoint["bind_address_no_port"] = *options.BindAddressNoPort
	}
	if options.ProtectPath != "" {
		endpoint["protect_path"] = options.ProtectPath
	}
	if options.RoutingMark != "" {
		endpoint["routing_mark"] = options.RoutingMark
	}
	if options.ReuseAddr != nil {
		endpoint["reuse_addr"] = *options.ReuseAddr
	}
	if options.NetworkNamespace != "" {
		endpoint["netns"] = options.NetworkNamespace
	}
	if options.TCPMultiPath != nil {
		endpoint["tcp_multi_path"] = *options.TCPMultiPath
	}
	if options.NetworkStrategy != "" {
		endpoint["network_strategy"] = options.NetworkStrategy
	}
	if len(options.NetworkType) != 0 {
		endpoint["network_type"] = options.NetworkType
	}
	if len(options.FallbackNetworkType) != 0 {
		endpoint["fallback_network_type"] = options.FallbackNetworkType
	}
	if options.FallbackDelay != "" {
		endpoint["fallback_delay"] = options.FallbackDelay
	}
	if options.DomainResolver != nil {
		endpoint["domain_resolver"] = options.DomainResolver
	}
	if options.UDPMapping != "" {
		endpoint["udp_mapping"] = options.UDPMapping
	}
	if options.UDPFiltering != "" {
		endpoint["udp_filtering"] = options.UDPFiltering
	}
	if options.UDPNATMax != nil {
		endpoint["udp_nat_max"] = *options.UDPNATMax
	}
	return endpoint, nil
}

func singBoxSnakeCase(value any) any {
	switch value := value.(type) {
	case map[string]any:
		converted := make(map[string]any, len(value))
		for key, item := range value {
			var name strings.Builder
			for _, character := range key {
				if character >= 'A' && character <= 'Z' {
					name.WriteByte('_')
					name.WriteByte(byte(character + ('a' - 'A')))
				} else {
					name.WriteRune(character)
				}
			}
			converted[name.String()] = singBoxSnakeCase(item)
		}
		return converted
	case []any:
		for index, item := range value {
			value[index] = singBoxSnakeCase(item)
		}
		return value
	default:
		return value
	}
}
