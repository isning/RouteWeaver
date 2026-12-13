package render

import (
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode"

	"routeweaver/internal/domain"
)

// RenderOpenVPNClientProfile exports a saved, user-owned OpenVPN endpoint as a
// native OpenVPN client configuration. It embeds only material already present
// in that endpoint and rejects fields that cannot be represented faithfully.
func RenderOpenVPNClientProfile(endpoint domain.ClientEndpoint) (domain.Artifact, error) {
	if endpoint.Origin == "platform-entry" || endpoint.Connection.Protocol != "openvpn" || endpoint.OpenVPN == nil {
		return domain.Artifact{}, fmt.Errorf("OpenVPN profile export requires an imported OpenVPN endpoint")
	}
	if err := domain.ValidateClientEndpointConnection(endpoint); err != nil {
		return domain.Artifact{}, fmt.Errorf("invalid OpenVPN endpoint: %w", err)
	}
	connector := domain.ServerConnector{ID: endpoint.ID, Connection: endpoint.Connection, OpenVPN: endpoint.OpenVPN, OpenVPNDNS: endpoint.OpenVPNDNS}
	if err := validateOpenVPNClientConnector(connector, domain.CoreInstance{AdapterID: ServerAdapterManagedSingBox, Version: ManagedSingBoxVersion}); err != nil {
		return domain.Artifact{}, fmt.Errorf("invalid OpenVPN endpoint: %w", err)
	}
	options := endpoint.OpenVPN
	if unsupportedOpenVPNFileOptions(options) {
		return domain.Artifact{}, fmt.Errorf("OpenVPN endpoint contains settings that cannot be exported to an .ovpn file")
	}
	network := options.Network
	if network == "" {
		network = "udp"
	}
	proto, err := openVPNFileProtocol(network)
	if err != nil {
		return domain.Artifact{}, err
	}
	var b strings.Builder
	b.WriteString("client\ndev tun\nproto ")
	b.WriteString(proto)
	b.WriteByte('\n')
	writeRemote := func(host string, port int, remoteNetwork string) error {
		if strings.ContainsAny(host, " \t\r\n\x00") || host == "" || port < 1 || port > 65535 {
			return fmt.Errorf("invalid OpenVPN remote")
		}
		remoteProto := ""
		if remoteNetwork != "" {
			remoteProto, err = openVPNFileProtocol(remoteNetwork)
			if err != nil {
				return err
			}
		}
		b.WriteString("remote ")
		b.WriteString(host)
		b.WriteByte(' ')
		b.WriteString(strconv.Itoa(port))
		if remoteProto != "" && remoteProto != proto {
			b.WriteByte(' ')
			b.WriteString(remoteProto)
		}
		b.WriteByte('\n')
		return nil
	}
	if err := writeRemote(endpoint.Connection.Host, endpoint.Connection.Port, network); err != nil {
		return domain.Artifact{}, err
	}
	for _, remote := range options.Servers {
		if err := writeRemote(remote.Server, remote.ServerPort, remote.Network); err != nil {
			return domain.Artifact{}, err
		}
	}
	b.WriteString("resolv-retry infinite\nnobind\npersist-key\npersist-tun\n")
	if options.RemoteRandom != nil && *options.RemoteRandom {
		b.WriteString("remote-random\n")
	}
	if endpoint.OpenVPNDNS != nil {
		if !endpoint.OpenVPNDNS.Enabled || endpoint.OpenVPNDNS.AcceptDefaultResolvers != nil && !*endpoint.OpenVPNDNS.AcceptDefaultResolvers {
			b.WriteString("pull-filter ignore \"dhcp-option DNS\"\n")
		}
		if !endpoint.OpenVPNDNS.Enabled || endpoint.OpenVPNDNS.AcceptSearchDomain != nil && !*endpoint.OpenVPNDNS.AcceptSearchDomain {
			b.WriteString("pull-filter ignore \"dhcp-option DOMAIN\"\n")
		}
	}
	for _, filter := range options.PullFilters {
		if filter.Action != "accept" && filter.Action != "ignore" && filter.Action != "reject" {
			return domain.Artifact{}, fmt.Errorf("invalid OpenVPN pull filter action")
		}
		if err := writeOpenVPNQuotedDirective(&b, "pull-filter", filter.Action, filter.Text); err != nil {
			return domain.Artifact{}, err
		}
	}
	if options.RouteNoPull != nil && *options.RouteNoPull {
		b.WriteString("route-nopull\n")
	}
	if options.RouteGateway != "" {
		if err := writeOpenVPNDirective(&b, "route-gateway", options.RouteGateway); err != nil {
			return domain.Artifact{}, err
		}
	}
	if options.RouteMetric != nil {
		if *options.RouteMetric < 0 || *options.RouteMetric > 65535 {
			return domain.Artifact{}, fmt.Errorf("invalid OpenVPN route metric")
		}
		if err := writeOpenVPNDirective(&b, "route-metric", strconv.Itoa(*options.RouteMetric)); err != nil {
			return domain.Artifact{}, err
		}
	}
	for _, route := range options.Routes {
		prefix, err := netip.ParsePrefix(route)
		if err != nil || prefix != prefix.Masked() {
			return domain.Artifact{}, fmt.Errorf("invalid OpenVPN route prefix")
		}
		if prefix.Addr().Is4() {
			mask := net.CIDRMask(prefix.Bits(), 32)
			if err := writeOpenVPNDirective(&b, "route", prefix.Addr().String(), net.IP(mask).String()); err != nil {
				return domain.Artifact{}, err
			}
		} else if prefix.Addr().Is6() && !prefix.Addr().Is4In6() {
			if err := writeOpenVPNDirective(&b, "route-ipv6", prefix.String()); err != nil {
				return domain.Artifact{}, err
			}
		} else {
			return domain.Artifact{}, fmt.Errorf("invalid OpenVPN route prefix")
		}
	}
	for _, timer := range []struct{ name, value string }{
		{"ping", options.PingInterval}, {"ping-restart", options.PingRestart},
		{"reneg-sec", options.RenegotiateInterval}, {"tls-timeout", options.TLSTimeout}, {"hand-window", options.HandshakeWindow},
	} {
		if timer.value == "" {
			continue
		}
		seconds, err := openVPNProfileSeconds(timer.value)
		if err != nil {
			return domain.Artifact{}, fmt.Errorf("invalid OpenVPN %s", timer.name)
		}
		if err := writeOpenVPNDirective(&b, timer.name, strconv.FormatInt(seconds, 10)); err != nil {
			return domain.Artifact{}, err
		}
	}
	if options.PingRestartDisabled != nil && *options.PingRestartDisabled {
		if options.PingRestart != "" {
			return domain.Artifact{}, fmt.Errorf("OpenVPN ping-restart cannot be both set and disabled")
		}
		b.WriteString("ping-restart 0\n")
	}
	if options.RenegotiateDisabled != nil && *options.RenegotiateDisabled {
		if options.RenegotiateInterval != "" {
			return domain.Artifact{}, fmt.Errorf("OpenVPN renegotiation cannot be both set and disabled")
		}
		b.WriteString("reneg-sec 0\n")
	}
	if options.RenegotiateBytes != nil {
		if err := writeOpenVPNDirective(&b, "reneg-bytes", strconv.FormatUint(*options.RenegotiateBytes, 10)); err != nil {
			return domain.Artifact{}, err
		}
	}
	if options.RenegotiatePackets != nil {
		if err := writeOpenVPNDirective(&b, "reneg-pkts", strconv.FormatUint(*options.RenegotiatePackets, 10)); err != nil {
			return domain.Artifact{}, err
		}
	}
	if options.ExplicitExitNotify != nil {
		if err := writeOpenVPNDirective(&b, "explicit-exit-notify", strconv.FormatUint(uint64(*options.ExplicitExitNotify), 10)); err != nil {
			return domain.Artifact{}, err
		}
	}
	if options.RedirectGateway != nil && *options.RedirectGateway {
		if len(options.RedirectGatewayFlags) == 0 {
			b.WriteString("redirect-gateway\n")
		} else {
			for _, flag := range options.RedirectGatewayFlags {
				if !validOpenVPNToken(flag) {
					return domain.Artifact{}, fmt.Errorf("invalid OpenVPN redirect-gateway flag")
				}
			}
			if err := writeOpenVPNDirective(&b, "redirect-gateway", options.RedirectGatewayFlags...); err != nil {
				return domain.Artifact{}, err
			}
		}
	} else if len(options.RedirectGatewayFlags) != 0 {
		return domain.Artifact{}, fmt.Errorf("OpenVPN redirect-gateway flags require redirect-gateway to be enabled")
	}
	if options.RedirectPrivate != nil && *options.RedirectPrivate {
		b.WriteString("redirect-private\n")
	}
	if options.BlockIPv6 != nil && *options.BlockIPv6 {
		b.WriteString("block-ipv6\n")
	}
	if options.AuthRetry != "" {
		if options.AuthRetry != "none" && options.AuthRetry != "nointeract" && options.AuthRetry != "interact" {
			return domain.Artifact{}, fmt.Errorf("invalid OpenVPN authentication retry policy")
		}
		if err := writeOpenVPNDirective(&b, "auth-retry", options.AuthRetry); err != nil {
			return domain.Artifact{}, err
		}
	}
	if options.StaticChallenge != "" {
		if strings.ContainsAny(options.StaticChallenge, "\x00\r\n") || endpoint.Connection.Username == "" {
			return domain.Artifact{}, fmt.Errorf("invalid OpenVPN static challenge")
		}
		echo := "0"
		if options.StaticChallengeEcho != nil && *options.StaticChallengeEcho {
			echo = "1"
		}
		b.WriteString("static-challenge ")
		b.WriteString(strconv.Quote(options.StaticChallenge))
		b.WriteByte(' ')
		b.WriteString(echo)
		b.WriteByte('\n')
	} else if options.StaticChallengeEcho != nil {
		return domain.Artifact{}, fmt.Errorf("OpenVPN static challenge echo requires challenge text")
	}
	if options.Mode == "static_key" {
		if err := writeOpenVPNInline(&b, "secret", options.StaticKey); err != nil {
			return domain.Artifact{}, err
		}
		if options.KeyDirection != "" {
			if options.KeyDirection == "server" {
				b.WriteString("key-direction 0\n")
			} else {
				b.WriteString("key-direction 1\n")
			}
		}
	} else {
		if endpoint.Connection.Username != "" {
			if strings.ContainsAny(endpoint.Connection.Username+endpoint.Connection.Password, "\r\n\x00") || strings.Contains(endpoint.Connection.Username, ":") {
				return domain.Artifact{}, fmt.Errorf("invalid OpenVPN credentials")
			}
			b.WriteString("auth-user-pass\n")
			if err := writeOpenVPNInline(&b, "auth-user-pass", []string{endpoint.Connection.Username, endpoint.Connection.Password}); err != nil {
				return domain.Artifact{}, fmt.Errorf("invalid OpenVPN credentials")
			}
		}
		tls := options.TLS
		if tls == nil {
			return domain.Artifact{}, fmt.Errorf("OpenVPN TLS settings are unavailable")
		}
		if err := writeOpenVPNInline(&b, "ca", tls.Certificate); err != nil {
			return domain.Artifact{}, err
		}
		if err := writeOpenVPNInline(&b, "cert", tls.ClientCertificate); err != nil {
			return domain.Artifact{}, err
		}
		if err := writeOpenVPNInline(&b, "key", tls.ClientKey); err != nil {
			return domain.Artifact{}, err
		}
		fingerprints := make([]string, 0, len(tls.PeerFingerprint))
		for _, fingerprint := range tls.PeerFingerprint {
			normalized, err := normalizeOpenVPNPeerFingerprint(fingerprint)
			if err != nil {
				return domain.Artifact{}, err
			}
			fingerprints = append(fingerprints, normalized)
		}
		if err := writeOpenVPNInline(&b, "peer-fingerprint", fingerprints); err != nil {
			return domain.Artifact{}, err
		}
		if len(tls.ClientCertificate) != 0 || len(tls.ClientKey) != 0 {
			if len(tls.ClientCertificate) == 0 || len(tls.ClientKey) == 0 {
				return domain.Artifact{}, fmt.Errorf("OpenVPN client certificate and key must be exported together")
			}
		}
		if tls.RemoteCertificateTLS != "" {
			if err := writeOpenVPNDirective(&b, "remote-cert-tls", tls.RemoteCertificateTLS); err != nil {
				return domain.Artifact{}, err
			}
		}
		for _, usage := range tls.RemoteCertificateKU {
			if err := writeOpenVPNDirective(&b, "remote-cert-ku", usage); err != nil {
				return domain.Artifact{}, err
			}
		}
		if tls.RemoteCertificateEKU != "" {
			if err := writeOpenVPNDirective(&b, "remote-cert-eku", tls.RemoteCertificateEKU); err != nil {
				return domain.Artifact{}, err
			}
		}
		if tls.CertificateProfile != "" {
			if err := writeOpenVPNDirective(&b, "tls-cert-profile", tls.CertificateProfile); err != nil {
				return domain.Artifact{}, err
			}
		}
		if tls.Cipher != "" {
			if err := writeOpenVPNDirective(&b, "tls-cipher", tls.Cipher); err != nil {
				return domain.Artifact{}, err
			}
		}
		if tls.Groups != "" {
			if err := writeOpenVPNDirective(&b, "tls-groups", tls.Groups); err != nil {
				return domain.Artifact{}, err
			}
		}
		if tls.ServerName != "" {
			typeName := tls.ServerNameType
			if typeName == "" {
				typeName = "name"
			}
			if typeName != "name" && typeName != "subject" {
				return domain.Artifact{}, fmt.Errorf("unsupported OpenVPN certificate name type")
			}
			if err := writeOpenVPNDirective(&b, "verify-x509-name", tls.ServerName, typeName); err != nil {
				return domain.Artifact{}, err
			}
		}
		if tls.VersionMin != "" {
			if err := writeOpenVPNDirective(&b, "tls-version-min", tls.VersionMin); err != nil {
				return domain.Artifact{}, err
			}
		}
		if tls.VersionMax != "" {
			if err := writeOpenVPNDirective(&b, "tls-version-max", tls.VersionMax); err != nil {
				return domain.Artifact{}, err
			}
		}
		if tls.ControlWrap != nil {
			name := ""
			switch tls.ControlWrap.Type {
			case "tls_auth":
				name = "tls-auth"
			case "tls_crypt":
				name = "tls-crypt"
			case "tls_crypt_v2":
				name = "tls-crypt-v2"
			}
			if name == "" {
				return domain.Artifact{}, fmt.Errorf("unsupported OpenVPN control-wrap type")
			}
			if err := writeOpenVPNInline(&b, name, tls.ControlWrap.Key); err != nil {
				return domain.Artifact{}, err
			}
			if tls.ControlWrap.Direction != "" {
				direction := "1"
				if tls.ControlWrap.Direction == "server" {
					direction = "0"
				}
				b.WriteString("key-direction ")
				b.WriteString(direction)
				b.WriteByte('\n')
			}
		}
	}
	if options.Cipher != "" {
		if err := writeOpenVPNDirective(&b, "cipher", options.Cipher); err != nil {
			return domain.Artifact{}, err
		}
	}
	if len(options.DataCiphers) != 0 {
		if err := writeOpenVPNDirective(&b, "data-ciphers", strings.Join(options.DataCiphers, ":")); err != nil {
			return domain.Artifact{}, err
		}
	}
	if options.DataCiphersFallback != "" {
		if err := writeOpenVPNDirective(&b, "data-ciphers-fallback", options.DataCiphersFallback); err != nil {
			return domain.Artifact{}, err
		}
	}
	if options.Fragment != nil && *options.Fragment != 0 {
		if *options.Fragment < 68 || *options.Fragment > 65535 || network == "tcp" || network == "tcp4" || network == "tcp6" {
			return domain.Artifact{}, fmt.Errorf("invalid OpenVPN fragment setting")
		}
		if err := writeOpenVPNDirective(&b, "fragment", strconv.FormatUint(uint64(*options.Fragment), 10)); err != nil {
			return domain.Artifact{}, err
		}
	}
	if options.ReplayWindow != nil || options.ReplayWindowTime != "" {
		window := uint32(64)
		if options.ReplayWindow != nil && *options.ReplayWindow != 0 {
			window = *options.ReplayWindow
		}
		args := []string{strconv.FormatUint(uint64(window), 10)}
		if options.ReplayWindowTime != "" {
			seconds, err := openVPNProfileSeconds(options.ReplayWindowTime)
			if err != nil || seconds == 0 || seconds > 600 || window > 65536 {
				return domain.Artifact{}, fmt.Errorf("invalid OpenVPN replay window")
			}
			args = append(args, strconv.FormatInt(seconds, 10))
		}
		if err := writeOpenVPNDirective(&b, "replay-window", args...); err != nil {
			return domain.Artifact{}, err
		}
	}
	for _, option := range []struct{ name, value string }{
		{"compress", options.Compression}, {"comp-lzo", options.CompressionLZO}, {"allow-compression", options.AllowCompression},
	} {
		if option.value != "" {
			if err := writeOpenVPNDirective(&b, option.name, option.value); err != nil {
				return domain.Artifact{}, err
			}
		}
	}
	if options.Auth != "" {
		if err := writeOpenVPNDirective(&b, "auth", options.Auth); err != nil {
			return domain.Artifact{}, err
		}
	}
	b.WriteString("verb 3\n")
	return domain.Artifact{Path: "openvpn.ovpn", Content: b.String()}, nil
}

func unsupportedOpenVPNFileOptions(options *domain.OpenVPNClientOptions) bool {
	return options.BindAddressNoPort != nil || options.ProtectPath != "" || options.RoutingMark != "" || options.ReuseAddr != nil ||
		options.NetworkNamespace != "" || options.TCPMultiPath != nil || options.NetworkStrategy != "" || len(options.NetworkType) != 0 ||
		len(options.FallbackNetworkType) != 0 || options.FallbackDelay != "" || options.DomainResolver != nil || options.UDPMapping != "" ||
		options.UDPFiltering != "" || options.UDPNATMax != nil || options.Name != "" || options.System != nil || options.MTU != nil ||
		len(options.Address) != 0 || options.PeerAddress != "" || options.PeerAddressIPv6 != "" || options.Topology != "" ||
		options.StaticKeyPath != "" ||
		options.MSSFix != nil || options.MSSFixDisabled != nil || options.MSSFixMode != "" ||
		options.UDPTimeout != "" || openVPNFileHasUnsupportedTLS(options)
}

func openVPNProfileSeconds(value string) (int64, error) {
	duration, err := time.ParseDuration(value)
	if err != nil || duration < 0 || duration%time.Second != 0 {
		return 0, fmt.Errorf("duration must use whole seconds")
	}
	return int64(duration / time.Second), nil
}

func openVPNFileHasUnsupportedTLS(options *domain.OpenVPNClientOptions) bool {
	if options.TLS == nil {
		return false
	}
	tls := options.TLS
	return tls.CertificatePath != "" || tls.ClientCertificatePath != "" || tls.ClientKeyPath != "" ||
		tls.CRLPath != "" || tls.NSCertificateType != "" ||
		(tls.ControlWrap != nil && tls.ControlWrap.KeyPath != "")
}

func normalizeOpenVPNPeerFingerprint(value string) (string, error) {
	compact := value
	if strings.Contains(value, ":") {
		if len(value) != 95 {
			return "", fmt.Errorf("OpenVPN peer fingerprint must be a SHA-256 fingerprint")
		}
		for i, r := range value {
			if (i+1)%3 == 0 && r != ':' || (i+1)%3 != 0 && r == ':' {
				return "", fmt.Errorf("OpenVPN peer fingerprint must be a SHA-256 fingerprint")
			}
		}
		compact = strings.ReplaceAll(value, ":", "")
	}
	if len(compact) != 64 {
		return "", fmt.Errorf("OpenVPN peer fingerprint must be a SHA-256 fingerprint")
	}
	decoded, err := hex.DecodeString(compact)
	if err != nil || len(decoded) != 32 {
		return "", fmt.Errorf("OpenVPN peer fingerprint must be a SHA-256 fingerprint")
	}
	parts := make([]string, len(decoded))
	for i, b := range decoded {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":"), nil
}

func validOpenVPNToken(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r <= 0x20 || r == 0x7f || unicode.IsSpace(r) || r == '"' || r == '\'' || r == '\\' {
			return false
		}
	}
	return true
}

func writeOpenVPNDirective(b *strings.Builder, name string, args ...string) error {
	if !validOpenVPNToken(name) || len(args) == 0 {
		return fmt.Errorf("invalid OpenVPN directive value")
	}
	for _, arg := range args {
		if !validOpenVPNToken(arg) {
			return fmt.Errorf("invalid OpenVPN directive value")
		}
	}
	b.WriteString(name)
	for _, arg := range args {
		b.WriteByte(' ')
		b.WriteString(arg)
	}
	b.WriteByte('\n')
	return nil
}

func writeOpenVPNQuotedDirective(b *strings.Builder, name, first, value string) error {
	if name == "" || first == "" || strings.TrimSpace(first) != first || strings.ContainsAny(first, " \t\x00\r\n") || value == "" ||
		strings.TrimSpace(value) != value || strings.ContainsAny(value, "\x00\r\n") {
		return fmt.Errorf("invalid OpenVPN directive value")
	}
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(first)
	b.WriteByte(' ')
	b.WriteString(strconv.Quote(value))
	b.WriteByte('\n')
	return nil
}

func writeOpenVPNInline(b *strings.Builder, name string, lines []string) error {
	if len(lines) == 0 {
		return nil
	}
	closeLine := "</" + name + ">"
	for _, value := range lines {
		if strings.ContainsAny(value, "\x00\r") {
			return fmt.Errorf("invalid OpenVPN inline material")
		}
		for _, line := range strings.Split(value, "\n") {
			if strings.EqualFold(strings.TrimSpace(line), closeLine) {
				return fmt.Errorf("invalid OpenVPN inline material")
			}
		}
	}
	b.WriteByte('<')
	b.WriteString(name)
	b.WriteString(">\n")
	b.WriteString(strings.Join(lines, "\n"))
	b.WriteByte('\n')
	b.WriteString(closeLine)
	b.WriteByte('\n')
	return nil
}

func openVPNFileProtocol(network string) (string, error) {
	switch network {
	case "udp", "udp4", "udp6":
		return network, nil
	case "tcp":
		return "tcp-client", nil
	case "tcp4":
		return "tcp4-client", nil
	case "tcp6":
		return "tcp6-client", nil
	default:
		return "", fmt.Errorf("unsupported OpenVPN transport")
	}
}
