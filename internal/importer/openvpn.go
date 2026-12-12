package importer

import (
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"routeweaver/internal/domain"
)

// The importer deliberately accepts a bounded, explicit subset of OpenVPN
// client profiles. Directives that cannot be represented by our typed model
// fail closed instead of being silently discarded.
func looksLikeOpenVPN(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "client" || strings.HasPrefix(line, "remote ") || strings.HasPrefix(line, "<ca>") {
			return true
		}
	}
	return false
}

func parseOpenVPN(data []byte) ([]candidate, error) {
	if len(data) > 1<<20 {
		return nil, ErrInput
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	options := &domain.OpenVPNClientOptions{}
	tls := &domain.OpenVPNClientTLS{}
	staticKeySeen := false
	keyDirection := ""
	remotes := []domain.OpenVPNRemote{}
	username, password := "", ""
	defaultPort := 1194
	inline := ""
	inlineLines := []string{}
	for index, line := range lines {
		line = strings.TrimSpace(line)
		if inline != "" {
			end := "</" + inline + ">"
			if strings.EqualFold(line, end) {
				value := strings.Join(inlineLines, "\n")
				switch inline {
				case "ca":
					tls.Certificate = []string{value}
				case "cert":
					tls.ClientCertificate = []string{value}
				case "key":
					tls.ClientKey = []string{value}
				case "secret":
					if staticKeySeen {
						return nil, fmt.Errorf("%w: multiple static-key blocks", ErrInput)
					}
					options.Mode = "static_key"
					options.StaticKey = []string{value}
					staticKeySeen = true
				case "auth-user-pass":
					credentials := strings.Fields(value)
					if len(credentials) != 2 {
						return nil, fmt.Errorf("%w: inline auth-user-pass must contain username and password", ErrInput)
					}
					username, password = credentials[0], credentials[1]
				case "tls-auth", "tls-crypt", "tls-crypt-v2":
					kind := "tls_auth"
					if inline == "tls-crypt" {
						kind = "tls_crypt"
					} else if inline == "tls-crypt-v2" {
						kind = "tls_crypt_v2"
					}
					tls.ControlWrap = &domain.OpenVPNControlWrap{Type: kind, Key: []string{value}}
				case "peer-fingerprint":
					for _, fingerprint := range inlineLines {
						normalized, err := normalizeOpenVPNPeerFingerprint(fingerprint)
						if err != nil {
							return nil, fmt.Errorf("%w: invalid peer-fingerprint at line %d", ErrInput, index+1)
						}
						tls.PeerFingerprint = append(tls.PeerFingerprint, normalized)
					}
				}
				inline, inlineLines = "", nil
				continue
			}
			inlineLines = append(inlineLines, line)
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "<") && strings.HasSuffix(line, ">") && !strings.HasPrefix(line, "</") {
			inline = strings.TrimSuffix(strings.TrimPrefix(line, "<"), ">")
			switch inline {
			case "ca", "cert", "key", "secret", "auth-user-pass", "tls-auth", "tls-crypt", "tls-crypt-v2", "peer-fingerprint":
				inlineLines = nil
				continue
			default:
				return nil, fmt.Errorf("%w: unsupported inline block at line %d", ErrInput, index+1)
			}
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		arg := func() (string, error) {
			if len(fields) != 2 {
				return "", fmt.Errorf("%w: invalid %s at line %d", ErrInput, fields[0], index+1)
			}
			return fields[1], nil
		}
		switch strings.ToLower(fields[0]) {
		case "client", "pull", "nobind", "persist-key", "persist-tun", "resolv-retry", "remote-random", "auth-nocache", "tls-client", "verb", "connect-retry", "connect-retry-max", "connect-timeout":
			// These either select client mode or do not change the imported
			// endpoint's connection semantics.
			if len(fields) > 2 {
				return nil, fmt.Errorf("%w: invalid %s at line %d", ErrInput, fields[0], index+1)
			}
			if strings.EqualFold(fields[0], "remote-random") {
				options.RemoteRandom = boolPointer(true)
			}
		case "dev":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			if value != "tun" {
				return nil, fmt.Errorf("%w: only tun OpenVPN profiles are supported", ErrInput)
			}
		case "remote":
			if len(fields) < 2 || len(fields) > 4 || len(remotes) >= 32 {
				return nil, fmt.Errorf("%w: invalid remote at line %d", ErrInput, index+1)
			}
			remote := domain.OpenVPNRemote{Server: fields[1], ServerPort: defaultPort}
			protoIndex := 0
			if len(fields) >= 3 {
				if port, err := strconv.Atoi(fields[2]); err == nil {
					if port < 1 || port > 65535 {
						return nil, fmt.Errorf("%w: invalid remote port at line %d", ErrInput, index+1)
					}
					remote.ServerPort = port
				} else {
					protoIndex = 2
				}
			}
			if len(fields) == 4 {
				protoIndex = 3
			}
			if protoIndex != 0 {
				remote.Network, _ = openVPNNetwork(fields[protoIndex])
				if remote.Network == "" {
					return nil, fmt.Errorf("%w: unsupported remote transport at line %d", ErrInput, index+1)
				}
			}
			remotes = append(remotes, remote)
		case "proto":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			network, _ := openVPNNetwork(value)
			if network == "" {
				return nil, fmt.Errorf("%w: unsupported proto at line %d", ErrInput, index+1)
			}
			options.Network = network
		case "port":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			port, err := strconv.Atoi(value)
			if err != nil || port < 1 || port > 65535 {
				return nil, fmt.Errorf("%w: invalid port at line %d", ErrInput, index+1)
			}
			defaultPort = port
		case "key-direction":
			value, err := arg()
			if err != nil || (value != "0" && value != "1") {
				return nil, fmt.Errorf("%w: invalid key-direction at line %d", ErrInput, index+1)
			}
			keyDirection = value
		case "auth-user-pass":
			if len(fields) == 1 {
				continue
			}
			return nil, fmt.Errorf("%w: external auth-user-pass files are not imported", ErrInput)
		case "auth-retry":
			value, err := arg()
			if err != nil || (value != "none" && value != "nointeract" && value != "interact") {
				return nil, fmt.Errorf("%w: invalid auth-retry at line %d", ErrInput, index+1)
			}
			options.AuthRetry = value
		case "static-challenge":
			challenge, echo, err := parseOpenVPNStaticChallenge(line)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid static-challenge at line %d", ErrInput, index+1)
			}
			options.StaticChallenge = challenge
			options.StaticChallengeEcho = boolPointer(echo)
		case "ca", "cert", "key", "secret", "tls-auth", "tls-crypt", "tls-crypt-v2":
			return nil, fmt.Errorf("%w: %s must use an inline block", ErrInput, fields[0])
		case "remote-cert-tls":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			tls.RemoteCertificateTLS = value
		case "pull-filter":
			rest := strings.TrimSpace(strings.TrimPrefix(line, fields[0]))
			parts := strings.Fields(rest)
			if len(parts) < 2 {
				return nil, fmt.Errorf("%w: invalid pull-filter at line %d", ErrInput, index+1)
			}
			action := parts[0]
			value := strings.TrimSpace(strings.TrimPrefix(rest, action))
			if (action != "accept" && action != "ignore" && action != "reject") || value == "" {
				return nil, fmt.Errorf("%w: invalid pull-filter at line %d", ErrInput, index+1)
			}
			if strings.HasPrefix(value, "\"") {
				unquoted, err := strconv.Unquote(value)
				if err != nil {
					return nil, fmt.Errorf("%w: invalid pull-filter at line %d", ErrInput, index+1)
				}
				value = unquoted
			}
			if value == "" || strings.ContainsAny(value, "\x00\r\n") {
				return nil, fmt.Errorf("%w: invalid pull-filter at line %d", ErrInput, index+1)
			}
			options.PullFilters = append(options.PullFilters, domain.OpenVPNPullFilter{Action: action, Text: value})
		case "route-nopull":
			if len(fields) != 1 {
				return nil, fmt.Errorf("%w: invalid route-nopull at line %d", ErrInput, index+1)
			}
			options.RouteNoPull = boolPointer(true)
		case "route-gateway":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			gateway, err := netip.ParseAddr(value)
			if err != nil || !gateway.Is4() {
				return nil, fmt.Errorf("%w: sing-box OpenVPN route-gateway requires an IPv4 address at line %d", ErrInput, index+1)
			}
			options.RouteGateway = value
		case "route-metric":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			metric, err := strconv.Atoi(value)
			if err != nil || metric < 0 || metric > 65535 {
				return nil, fmt.Errorf("%w: invalid route-metric at line %d", ErrInput, index+1)
			}
			options.RouteMetric = &metric
		case "redirect-private":
			if len(fields) != 1 {
				return nil, fmt.Errorf("%w: redirect-private flags are not represented by the current endpoint model", ErrInput)
			}
			options.RedirectPrivate = boolPointer(true)
		case "block-ipv6":
			if len(fields) != 1 {
				return nil, fmt.Errorf("%w: invalid block-ipv6 at line %d", ErrInput, index+1)
			}
			options.BlockIPv6 = boolPointer(true)
		case "ping", "ping-restart", "reneg-sec", "tls-timeout", "hand-window":
			if len(fields) != 2 {
				return nil, fmt.Errorf("%w: invalid %s at line %d", ErrInput, fields[0], index+1)
			}
			seconds, err := strconv.ParseUint(fields[1], 10, 32)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid %s at line %d", ErrInput, fields[0], index+1)
			}
			duration := fmt.Sprintf("%ds", seconds)
			switch strings.ToLower(fields[0]) {
			case "ping":
				options.PingInterval = duration
			case "ping-restart":
				if seconds == 0 {
					options.PingRestartDisabled = boolPointer(true)
				} else {
					options.PingRestart = duration
				}
			case "reneg-sec":
				if seconds == 0 {
					options.RenegotiateDisabled = boolPointer(true)
				} else {
					options.RenegotiateInterval = duration
				}
			case "tls-timeout":
				options.TLSTimeout = duration
			case "hand-window":
				options.HandshakeWindow = duration
			}
		case "reneg-bytes", "reneg-pkts":
			if len(fields) != 2 {
				return nil, fmt.Errorf("%w: invalid %s at line %d", ErrInput, fields[0], index+1)
			}
			value, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid %s at line %d", ErrInput, fields[0], index+1)
			}
			if strings.ToLower(fields[0]) == "reneg-bytes" {
				options.RenegotiateBytes = &value
			} else {
				options.RenegotiatePackets = &value
			}
		case "explicit-exit-notify":
			if len(fields) > 2 {
				return nil, fmt.Errorf("%w: invalid explicit-exit-notify at line %d", ErrInput, index+1)
			}
			count := uint64(1)
			if len(fields) == 2 {
				parsedCount, parseErr := strconv.ParseUint(fields[1], 10, 32)
				if parseErr != nil {
					return nil, fmt.Errorf("%w: invalid explicit-exit-notify at line %d", ErrInput, index+1)
				}
				count = parsedCount
			}
			value := uint32(count)
			options.ExplicitExitNotify = &value
		case "remote-cert-ku":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			tls.RemoteCertificateKU = append(tls.RemoteCertificateKU, value)
		case "remote-cert-eku":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			tls.RemoteCertificateEKU = value
		case "tls-cert-profile":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			tls.CertificateProfile = value
		case "tls-cipher":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			tls.Cipher = value
		case "tls-groups":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			tls.Groups = value
		case "peer-fingerprint":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			normalized, err := normalizeOpenVPNPeerFingerprint(value)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid peer-fingerprint at line %d", ErrInput, index+1)
			}
			tls.PeerFingerprint = append(tls.PeerFingerprint, normalized)
		case "verify-x509-name":
			if len(fields) < 2 || len(fields) > 3 {
				return nil, fmt.Errorf("%w: invalid verify-x509-name at line %d", ErrInput, index+1)
			}
			tls.ServerName = fields[1]
			if len(fields) == 3 {
				tls.ServerNameType = fields[2]
			}
		case "cipher":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			options.Cipher = value
		case "data-ciphers":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			options.DataCiphers = strings.Split(value, ":")
		case "data-ciphers-fallback":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			options.DataCiphersFallback = value
		case "fragment":
			if len(fields) != 2 {
				return nil, fmt.Errorf("%w: fragment MTU mode is not represented at line %d", ErrInput, index+1)
			}
			value, err := strconv.ParseUint(fields[1], 10, 32)
			if err != nil || value < 68 || value > 65535 {
				return nil, fmt.Errorf("%w: invalid fragment size at line %d", ErrInput, index+1)
			}
			fragment := uint32(value)
			options.Fragment = &fragment
		case "replay-window":
			if len(fields) < 2 || len(fields) > 3 {
				return nil, fmt.Errorf("%w: invalid replay-window at line %d", ErrInput, index+1)
			}
			window, err := strconv.ParseUint(fields[1], 10, 32)
			if err != nil || window == 0 || window > 65536 {
				return nil, fmt.Errorf("%w: invalid replay-window size at line %d", ErrInput, index+1)
			}
			windowSize := uint32(window)
			options.ReplayWindow = &windowSize
			if len(fields) == 3 {
				seconds, err := strconv.ParseUint(fields[2], 10, 32)
				if err != nil || seconds == 0 || seconds > 600 {
					return nil, fmt.Errorf("%w: invalid replay-window time at line %d", ErrInput, index+1)
				}
				options.ReplayWindowTime = fmt.Sprintf("%ds", seconds)
			}
		case "compress", "comp-lzo", "allow-compression":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			switch strings.ToLower(fields[0]) {
			case "compress":
				options.Compression = value
			case "comp-lzo":
				options.CompressionLZO = value
			case "allow-compression":
				options.AllowCompression = value
			}
		case "auth":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			options.Auth = value
		case "tls-version-min":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			tls.VersionMin = value
		case "tls-version-max":
			value, err := arg()
			if err != nil {
				return nil, err
			}
			tls.VersionMax = value
		case "dhcp-option":
			return nil, fmt.Errorf("%w: client-side dhcp-option is not represented by the current endpoint model", ErrInput)
		case "redirect-gateway":
			options.RedirectGateway = boolPointer(true)
			options.RedirectGatewayFlags = append(options.RedirectGatewayFlags, fields[1:]...)
		case "route":
			prefix, err := parseOpenVPNIPv4Route(fields[1:])
			if err != nil {
				return nil, fmt.Errorf("%w: invalid or unsupported route at line %d", ErrInput, index+1)
			}
			options.Routes = append(options.Routes, prefix.String())
		case "route-ipv6":
			if len(fields) != 2 {
				return nil, fmt.Errorf("%w: route-ipv6 gateway and metric overrides are not represented at line %d", ErrInput, index+1)
			}
			prefix, err := netip.ParsePrefix(fields[1])
			if err != nil || !prefix.Addr().Is6() || prefix.Addr().Is4In6() {
				return nil, fmt.Errorf("%w: invalid route-ipv6 at line %d", ErrInput, index+1)
			}
			options.Routes = append(options.Routes, prefix.Masked().String())
		default:
			return nil, fmt.Errorf("%w: unsupported OpenVPN directive %s at line %d", ErrInput, fields[0], index+1)
		}
	}
	if inline != "" || len(remotes) == 0 {
		return nil, fmt.Errorf("%w: incomplete OpenVPN profile", ErrInput)
	}
	if keyDirection != "" {
		if staticKeySeen {
			if keyDirection == "0" {
				options.KeyDirection = "server"
			} else {
				options.KeyDirection = "client"
			}
		} else if tls.ControlWrap != nil && tls.ControlWrap.Type == "tls_auth" {
			if keyDirection == "0" {
				tls.ControlWrap.Direction = "server"
			} else {
				tls.ControlWrap.Direction = "client"
			}
		} else {
			return nil, fmt.Errorf("%w: key-direction requires tls-auth or an inline static key", ErrInput)
		}
	}
	if staticKeySeen && (username != "" || password != "" || len(options.PullFilters) != 0 || tls.RemoteCertificateTLS != "" || tls.ServerName != "" || len(tls.PeerFingerprint) != 0 || len(tls.RemoteCertificateKU) != 0 || tls.RemoteCertificateEKU != "" || tls.CertificateProfile != "" || tls.Cipher != "" || tls.Groups != "" ||
		len(tls.Certificate) != 0 || len(tls.ClientCertificate) != 0 || len(tls.ClientKey) != 0 || tls.ControlWrap != nil ||
		tls.VersionMin != "" || tls.VersionMax != "") {
		return nil, fmt.Errorf("%w: static-key and TLS/authentication options cannot be combined", ErrInput)
	}
	// The endpoint's primary host/port lives in Connection. OpenVPNClientOptions.Servers
	// contains only the failover remotes; the renderer prepends the primary endpoint.
	if len(remotes) > 1 {
		options.Servers = append([]domain.OpenVPNRemote(nil), remotes[1:]...)
	}
	if options.Network == "" {
		options.Network = remotes[0].Network
		if options.Network == "" {
			options.Network = "udp"
		}
	}
	for i := range options.Servers {
		if options.Servers[i].Network == "" {
			options.Servers[i].Network = options.Network
		}
	}
	tlsPresent := tls.RemoteCertificateTLS != "" || tls.ServerName != "" || len(tls.Certificate) > 0 || len(tls.ClientCertificate) > 0 || len(tls.ClientKey) > 0 || len(tls.PeerFingerprint) > 0 || len(tls.RemoteCertificateKU) > 0 || tls.RemoteCertificateEKU != "" || tls.CertificateProfile != "" || tls.Cipher != "" || tls.Groups != "" || tls.ControlWrap != nil || tls.VersionMin != "" || tls.VersionMax != ""
	if tlsPresent {
		options.TLS = tls
	}
	return []candidate{{Name: "OpenVPN " + remotes[0].Server, Connection: domain.Connection{Protocol: "openvpn", Host: remotes[0].Server, Port: remotes[0].ServerPort, Username: username, Password: password}, OpenVPN: options}}, nil
}

func parseOpenVPNStaticChallenge(line string) (string, bool, error) {
	rest := strings.TrimSpace(strings.TrimPrefix(line, strings.Fields(line)[0]))
	if rest == "" {
		return "", false, fmt.Errorf("missing challenge")
	}
	var message, suffix string
	if rest[0] == '"' {
		end, escaped := -1, false
		for i := 1; i < len(rest); i++ {
			if escaped {
				escaped = false
				continue
			}
			if rest[i] == '\\' {
				escaped = true
				continue
			}
			if rest[i] == '"' {
				end = i + 1
				break
			}
		}
		if end < 0 {
			return "", false, fmt.Errorf("unterminated challenge")
		}
		var err error
		message, err = strconv.Unquote(rest[:end])
		if err != nil {
			return "", false, err
		}
		suffix = strings.TrimSpace(rest[end:])
	} else {
		parts := strings.Fields(rest)
		if len(parts) < 1 || len(parts) > 2 {
			return "", false, fmt.Errorf("invalid challenge fields")
		}
		message = parts[0]
		if len(parts) == 2 {
			suffix = parts[1]
		}
	}
	if message == "" || strings.ContainsAny(message, "\x00\r\n") {
		return "", false, fmt.Errorf("invalid challenge text")
	}
	echo := false
	if suffix != "" {
		if suffix != "0" && suffix != "1" {
			return "", false, fmt.Errorf("invalid challenge echo")
		}
		echo = suffix == "1"
	}
	return message, echo, nil
}

// sing-box models endpoint routes as address prefixes. Preserve route prefixes
// from OpenVPN profiles and reject per-route gateway/metric overrides that the
// endpoint model cannot express.
func parseOpenVPNIPv4Route(fields []string) (netip.Prefix, error) {
	if len(fields) < 1 || len(fields) > 2 {
		return netip.Prefix{}, fmt.Errorf("unsupported route arguments")
	}
	if prefix, err := netip.ParsePrefix(fields[0]); err == nil {
		if len(fields) != 1 {
			return netip.Prefix{}, fmt.Errorf("unsupported route arguments")
		}
		if !prefix.Addr().Is4() {
			return netip.Prefix{}, fmt.Errorf("route requires IPv4")
		}
		return prefix.Masked(), nil
	}
	address, err := netip.ParseAddr(fields[0])
	if err != nil || !address.Is4() {
		return netip.Prefix{}, fmt.Errorf("invalid IPv4 network")
	}
	if len(fields) == 1 {
		return netip.PrefixFrom(address, 32).Masked(), nil
	}
	maskIP := net.ParseIP(fields[1]).To4()
	if maskIP == nil {
		return netip.Prefix{}, fmt.Errorf("invalid IPv4 netmask")
	}
	ones, bits := net.IPMask(maskIP).Size()
	if bits != 32 || ones < 0 {
		return netip.Prefix{}, fmt.Errorf("non-contiguous IPv4 netmask")
	}
	return netip.PrefixFrom(address, ones).Masked(), nil
}

func normalizeOpenVPNPeerFingerprint(value string) (string, error) {
	compact := value
	if strings.Contains(value, ":") {
		if len(value) != 95 {
			return "", fmt.Errorf("invalid SHA-256 fingerprint")
		}
		for i, r := range value {
			if (i+1)%3 == 0 && r != ':' || (i+1)%3 != 0 && r == ':' {
				return "", fmt.Errorf("invalid SHA-256 fingerprint")
			}
		}
		compact = strings.ReplaceAll(value, ":", "")
	}
	if len(compact) != 64 {
		return "", fmt.Errorf("invalid SHA-256 fingerprint")
	}
	decoded, err := hex.DecodeString(compact)
	if err != nil || len(decoded) != 32 {
		return "", fmt.Errorf("invalid SHA-256 fingerprint")
	}
	parts := make([]string, len(decoded))
	for i, b := range decoded {
		parts[i] = fmt.Sprintf("%02x", b)
	}
	return strings.Join(parts, ""), nil
}

func boolPointer(value bool) *bool { return &value }

func openVPNNetwork(value string) (string, bool) {
	switch strings.ToLower(value) {
	case "udp", "udp4", "udp6":
		return "udp", true
	case "tcp", "tcp-client", "tcp4-client", "tcp6-client":
		return "tcp", true
	default:
		return "", false
	}
}
