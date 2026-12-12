package render

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"routeweaver/internal/domain"
)

func validateOpenConnectConnector(connector domain.ServerConnector, instance domain.CoreInstance) error {
	if !IsSingBoxServerVersion(instance.AdapterID, instance.Version) {
		return fmt.Errorf("OpenConnect endpoint requires a verified sing-box version")
	}
	options := connector.OpenConnect
	if options == nil || connector.Connection.Protocol != "openconnect" {
		return fmt.Errorf("OpenConnect connector requires endpoint settings")
	}
	if err := domain.ValidateConnection(connector.Connection); err != nil {
		return fmt.Errorf("OpenConnect server: %w", err)
	}
	server := strings.TrimSpace(options.Server)
	if !strings.Contains(server, "://") {
		server = "https://" + server
	}
	u, err := url.Parse(server)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(server, "\r\n\x00 ") {
		return fmt.Errorf("OpenConnect server must be an HTTPS URL without user information, query, or fragment")
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	parsedPort, parseErr := strconv.Atoi(port)
	if parseErr != nil || parsedPort != connector.Connection.Port || !strings.EqualFold(u.Hostname(), connector.Connection.Host) {
		return fmt.Errorf("OpenConnect URL host and port must match the connector address")
	}
	if options.Flavor != "" && options.Flavor != "anyconnect" && options.Flavor != "gp" && options.Flavor != "fortinet" && options.Flavor != "f5" && options.Flavor != "pulse" && options.Flavor != "nc" {
		return fmt.Errorf("invalid OpenConnect protocol flavor")
	}
	if options.Username == "" && options.Password != "" || options.Username != "" && options.Password == "" {
		return fmt.Errorf("OpenConnect username and password must be provided together")
	}
	if options.Token != nil {
		token := options.Token
		if token.Mode != "totp" && token.Mode != "hotp" && token.Mode != "stoken" && token.Mode != "oidc" {
			return fmt.Errorf("invalid OpenConnect token mode")
		}
		if token.Secret == "" && token.SecretPath == "" {
			return fmt.Errorf("OpenConnect token requires a secret")
		}
		if token.Secret != "" && token.SecretPath != "" {
			return fmt.Errorf("OpenConnect token secret and secret path are mutually exclusive")
		}
	}
	if options.Mobile != nil {
		mobile := []string{options.Mobile.PlatformVersion, options.Mobile.DeviceType, options.Mobile.DeviceUniqueID}
		configured := false
		missing := false
		for _, value := range mobile {
			configured = configured || value != ""
			missing = missing || value == ""
		}
		if configured && missing {
			return fmt.Errorf("OpenConnect mobile identity requires platform version, device type, and device ID")
		}
	}
	if options.Name != "" && !options.System {
		return fmt.Errorf("OpenConnect interface name requires system interface mode")
	}
	if options.Name != "" && !validNetworkInterfaceName(options.Name) {
		return fmt.Errorf("invalid OpenConnect system interface name")
	}
	if options.NetworkStrategy != "" && options.NetworkStrategy != "default" && options.NetworkStrategy != "fallback" && options.NetworkStrategy != "hybrid" {
		return fmt.Errorf("invalid OpenConnect network strategy")
	}
	for _, network := range append(append([]string(nil), options.NetworkType...), options.FallbackNetworkType...) {
		if network != "cellular" && network != "ethernet" && network != "other" && network != "wifi" {
			return fmt.Errorf("invalid OpenConnect network type")
		}
	}
	if options.FallbackDelay != "" && !validDuration(options.FallbackDelay) {
		return fmt.Errorf("invalid OpenConnect fallback delay")
	}
	if resolver := options.DomainResolver; resolver != nil {
		if resolver.Server == "" || resolver.Timeout != "" && !validDuration(resolver.Timeout) || !has([]string{"", "as_is", "prefer_ipv4", "prefer_ipv6", "ipv4_only", "ipv6_only"}, resolver.Strategy) {
			return fmt.Errorf("invalid OpenConnect domain resolver")
		}
		if resolver.ClientSubnet != "" {
			if _, err := netip.ParsePrefix(resolver.ClientSubnet); err != nil {
				return fmt.Errorf("invalid OpenConnect domain resolver client subnet")
			}
		}
	}
	for _, entry := range options.FormEntries {
		if entry.SubmissionKey == "" && (entry.FormID == "" || entry.Name == "") {
			return fmt.Errorf("OpenConnect authentication form entries require a submission key or both form ID and field name")
		}
		if entry.Promote && entry.Value != "" {
			return fmt.Errorf("OpenConnect interactive authentication form entries cannot include a fixed value")
		}
	}
	if options.DTLSLocalPort < 0 || options.DTLSLocalPort > 65535 || options.MTU < 0 || options.MTU > 65535 || options.BaseMTU < 0 || options.BaseMTU > 65535 || options.QueueLength < 0 || options.QueueLength > 1<<20 {
		return fmt.Errorf("invalid OpenConnect port, MTU, or queue length")
	}
	if options.CompressionMode != "" && options.CompressionMode != "stateless" && options.CompressionMode != "all" {
		return fmt.Errorf("invalid OpenConnect compression mode")
	}
	for _, value := range []string{options.UDPTimeout, options.DPDInterval, options.ReconnectTimeout, options.TrojanInterval} {
		if value != "" {
			if _, err := time.ParseDuration(value); err != nil || strings.HasPrefix(value, "-") {
				return fmt.Errorf("invalid OpenConnect duration")
			}
		}
	}
	if options.AllowInsecureCrypto {
		return fmt.Errorf("OpenConnect allowInsecureCrypto is unsupported")
	}
	if options.TLS.Insecure {
		return fmt.Errorf("OpenConnect insecure TLS is unsupported")
	}
	if (options.TLS.ClientCertificatePath == "") != (options.TLS.ClientKeyPath == "") || len(options.TLS.ClientCertificate) != 0 && len(options.TLS.ClientKey) == 0 || len(options.TLS.ClientKey) != 0 && len(options.TLS.ClientCertificate) == 0 {
		return fmt.Errorf("OpenConnect client certificate and key must be provided together")
	}
	if len(options.TLS.MCACertificate) != 0 && len(options.TLS.MCAKey) == 0 || len(options.TLS.MCAKey) != 0 && len(options.TLS.MCACertificate) == 0 {
		return fmt.Errorf("OpenConnect MCA certificate and key must be provided together")
	}
	if options.TNCC != nil && len(options.TNCC.Certificates) > 0 && !options.TNCC.MachineIdentificationEnabled {
		return fmt.Errorf("OpenConnect TNCC certificates require machine identification")
	}
	if len(options.TLS.ClientCertificate) != 0 && len(options.TLS.ClientKey) != 0 {
		if _, err := tls.X509KeyPair([]byte(strings.Join(options.TLS.ClientCertificate, "\n")), []byte(strings.Join(options.TLS.ClientKey, "\n"))); err != nil {
			return fmt.Errorf("invalid OpenConnect client certificate and key")
		}
	}
	if len(options.TLS.CertificateAuthority) != 0 {
		if err := validateCABundle(strings.Join(options.TLS.CertificateAuthority, "\n")); err != nil {
			return fmt.Errorf("OpenConnect TLS CA: %w", err)
		}
	}
	if options.TLS.ClientCertificatePath != "" || options.TLS.ClientKeyPath != "" || options.TLS.CertificateAuthorityPath != "" || options.TLS.MCACertificatePath != "" || options.TLS.MCAKeyPath != "" || options.Token != nil && options.Token.SecretPath != "" || options.CSD != nil && options.CSD.WrapperPath != "" || options.HIP != nil && options.HIP.WrapperPath != "" || options.TNCC != nil && options.TNCC.WrapperPath != "" {
		return fmt.Errorf("OpenConnect node-local file paths are unavailable; provide inline material")
	}
	if connector.Via != "" {
		return fmt.Errorf("OpenConnect endpoint chaining is not supported by the selected sing-box endpoint")
	}
	if err := validateEndpointNetworkStrategyDialConflict(options.NetworkStrategy, connector); err != nil {
		return fmt.Errorf("OpenConnect: %w", err)
	}
	if err := validateServerConnectorDial(connector, instance); err != nil {
		return fmt.Errorf("OpenConnect dial settings: %w", err)
	}
	return nil
}

func openConnectSingBox(connector domain.ServerConnector) (map[string]any, error) {
	raw, err := json.Marshal(connector.OpenConnect)
	if err != nil {
		return nil, err
	}
	endpoint := map[string]any{}
	if err := json.Unmarshal(raw, &endpoint); err != nil {
		return nil, err
	}
	endpoint = singBoxSnakeCase(endpoint).(map[string]any)
	endpoint["type"] = "openconnect"
	endpoint["tag"] = connector.ID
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
