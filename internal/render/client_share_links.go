package render

import (
	"encoding/base64"
	"encoding/json"
	"net"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"routeweaver/internal/domain"
)

// ClientShareLinks emits an all-or-nothing node list. Share links cannot
// represent policy, local resources, native overrides or arbitrary options.
func ClientShareLinks(profile domain.ClientProfileIR, names map[string]string) string {
	return clientShareLinks(profile, names, false)
}

// ShadowrocketShareLinks emits the same all-or-nothing node list, with
// Shadowrocket-compatible userinfo encoding for Shadowsocks 2022 credentials.
func ShadowrocketShareLinks(profile domain.ClientProfileIR, names map[string]string) string {
	return clientShareLinks(profile, names, true)
}

func clientShareLinks(profile domain.ClientProfileIR, names map[string]string, shadowrocket bool) string {
	if profile.NativeOverride != nil || len(profile.Endpoints) == 0 || len(profile.Endpoints) > 256 {
		return ""
	}
	var links strings.Builder
	for _, endpoint := range profile.Endpoints {
		link := clientShareLinkForClient(endpoint.Connection, names[endpoint.ID], shadowrocket)
		if link == "" || links.Len()+len(link)+1 > 256<<10 {
			return ""
		}
		links.WriteString(link)
		links.WriteByte('\n')
	}
	return links.String()
}

func clientShareLink(connection domain.Connection, label string) string {
	return clientShareLinkForClient(connection, label, false)
}

func clientShareLinkForClient(connection domain.Connection, label string, shadowrocket bool) string {
	if label == "" {
		return ""
	}
	projection := domain.Connection{Host: connection.Host, Port: connection.Port, Protocol: connection.Protocol}
	link := url.URL{Host: net.JoinHostPort(connection.Host, strconv.Itoa(connection.Port)), Scheme: connection.Protocol, Fragment: label}
	query := url.Values{}
	switch connection.Protocol {
	case "vmess":
		return vmessShareLink(connection, label)
	case "hysteria":
		return hysteriaShareLink(connection, label)
	case "naive":
		return naiveShareLink(connection, label)
	case "hysteria2", "tuic", "anytls":
		if connection.TLS == nil || !connection.TLS.Enabled {
			return ""
		}
		projection.Password = connection.Password
		projection.TLS = &domain.TLSOptions{Enabled: true, ServerName: connection.TLS.ServerName}
		link.User = url.User(connection.Password)
		setShareParameter(query, "sni", connection.TLS.ServerName)
		switch connection.Protocol {
		case "hysteria2":
			projection.TLS.ALPN = connection.TLS.ALPN
			setShareParameter(query, "alpn", strings.Join(connection.TLS.ALPN, ","))
			if options := connection.Hysteria2; options != nil {
				hysteria := domain.Hysteria2Options{Obfs: options.Obfs}
				if options.Obfs != nil {
					if options.Obfs.MinPacketSize != 0 || options.Obfs.MaxPacketSize != 0 {
						return ""
					}
					setShareParameter(query, "obfs", options.Obfs.Type)
					setShareParameter(query, "obfs-password", options.Obfs.Password)
				}
				if len(options.ServerPorts) != 0 {
					first, _, _ := strings.Cut(options.ServerPorts[0], ":")
					ports := strings.ReplaceAll(strings.Join(options.ServerPorts, ","), ":", "-")
					// The URI has no independent base port. Only export when
					// re-import will recover the original base port and list.
					if first != strconv.Itoa(connection.Port) || !strings.ContainsAny(ports, ",-") {
						return ""
					}
					hysteria.ServerPorts = options.ServerPorts
					link.Host = net.JoinHostPort(connection.Host, ports)
				}
				if hysteria.Obfs != nil || len(hysteria.ServerPorts) != 0 {
					projection.Hysteria2 = &hysteria
				}
			}
		case "tuic":
			projection.UUID = connection.UUID
			projection.TLS.ALPN = connection.TLS.ALPN
			link.User = url.UserPassword(connection.UUID, connection.Password)
			setShareParameter(query, "alpn", strings.Join(connection.TLS.ALPN, ","))
			if options := connection.TUIC; options != nil && (options.CongestionControl != "" || options.UDPRelayMode != "") {
				projection.TUIC = &domain.TUICOptions{CongestionControl: options.CongestionControl, UDPRelayMode: options.UDPRelayMode}
				setShareParameter(query, "congestion_control", options.CongestionControl)
				setShareParameter(query, "udp_relay_mode", options.UDPRelayMode)
			}
		}
	case "socks4", "socks4a":
		if strings.ContainsAny(connection.Username, ":\x00") {
			return ""
		}
		projection.Username = connection.Username
		if projection.Username != "" {
			link.User = url.User(projection.Username)
		}
	case "http":
		if connection.TLS != nil && (!connection.TLS.Enabled || connection.TLS.Reality != nil || connection.TLS.Fingerprint != "" || len(connection.TLS.ALPN) > 0 || connection.TLS.ECHConfig != "") {
			return ""
		}
		if connection.Username != "" || connection.Password != "" {
			link.User = url.UserPassword(connection.Username, connection.Password)
		}
		projection.Username, projection.Password = connection.Username, connection.Password
		if connection.TLS != nil {
			link.Scheme = "https"
			projection.TLS = &domain.TLSOptions{Enabled: true, ServerName: connection.TLS.ServerName}
			setShareParameter(query, "sni", connection.TLS.ServerName)
		}
	case "socks":
		// SOCKS 5 URIs use a colon to delimit credentials in clients that
		// decode the entire userinfo before splitting.
		if strings.Contains(connection.Username, ":") {
			return ""
		}
		projection.Username, projection.Password = connection.Username, connection.Password
		if projection.Username != "" || projection.Password != "" {
			link.User = url.UserPassword(projection.Username, projection.Password)
		}
	case "shadowsocks":
		projection.Method, projection.Password = connection.Method, connection.Password
		projection.ShadowsocksPlugin = connection.ShadowsocksPlugin
		link.Scheme = "ss"
		if plugin := connection.ShadowsocksPlugin; plugin != nil {
			if plugin.Type != "obfs-local" || plugin.Mode != "http" {
				return ""
			}
			value := "obfs-local;obfs=http"
			if plugin.Host != "" {
				value += ";obfs-host=" + plugin.Host
			}
			query.Set("plugin", value)
		}
		if strings.HasPrefix(connection.Method, "2022-") && !shadowrocket {
			// SIP002 requires percent-encoded, non-Base64 userinfo for AEAD-2022.
			link.User = url.UserPassword(connection.Method, connection.Password)
		} else {
			link.User = url.User(base64.RawURLEncoding.EncodeToString([]byte(connection.Method + ":" + connection.Password)))
		}
	case "vless", "trojan":
		if connection.Protocol == "vless" {
			projection.UUID, projection.Flow = connection.UUID, connection.Flow
			link.User = url.User(connection.UUID)
			query.Set("encryption", "none")
			setShareParameter(query, "flow", connection.Flow)
		} else {
			projection.Password = connection.Password
			link.User = url.User(connection.Password)
			if connection.TLS == nil || !connection.TLS.Enabled || connection.TLS.Reality != nil {
				return ""
			}
		}
		if transport := connection.Transport; transport != nil {
			switch transport.Type {
			case "tcp", "ws", "grpc", "httpupgrade", "xhttp":
			default:
				return ""
			}
			projection.Transport = &domain.TransportOptions{
				Type: transport.Type, Path: transport.Path, Host: transport.Host,
				ServiceName: transport.ServiceName, Authority: transport.Authority, Mode: transport.Mode, FinalMask: transport.FinalMask,
			}
			if transport.FinalMask != nil {
				encoded, err := json.Marshal(transport.FinalMask)
				if err != nil {
					return ""
				}
				query.Set("fm", string(encoded))
			}
			setShareParameter(query, "type", transport.Type)
			path := transport.Path
			if transport.Type == "ws" {
				var err error
				path, err = xrayWebSocketPath(transport)
				if err != nil {
					return ""
				}
				projection.Transport.MaxEarlyData = transport.MaxEarlyData
				if transport.MaxEarlyData != 0 {
					projection.Transport.EarlyDataHeaderName = transport.EarlyDataHeaderName
				}
			}
			setShareParameter(query, "path", path)
			setShareParameter(query, "host", transport.Host)
			setShareParameter(query, "serviceName", transport.ServiceName)
			setShareParameter(query, "mode", transport.Mode)
			setShareParameter(query, "authority", transport.Authority)
			if transport.Type == "xhttp" {
				extra := map[string]any{}
				if transport.Mode != "" {
					extra["mode"] = transport.Mode
				}
				if transport.XHTTPPaddingBytes != nil {
					value := xhttpRangeShareValue(transport.XHTTPPaddingBytes)
					extra["xPaddingBytes"] = value
					query.Set("x_padding_bytes", value)
				}
				if transport.XHTTPUplinkHTTPMethod != "" {
					extra["uplinkHTTPMethod"] = transport.XHTTPUplinkHTTPMethod
				}
				if len(transport.Headers) != 0 {
					extra["headers"] = transport.Headers
				}
				if transport.XHTTPMaxEachPostBytes != nil {
					extra["scMaxEachPostBytes"] = xhttpRangeShareValue(transport.XHTTPMaxEachPostBytes)
				}
				if transport.XHTTPMinPostsIntervalMs != nil {
					extra["scMinPostsIntervalMs"] = xhttpRangeShareValue(transport.XHTTPMinPostsIntervalMs)
				}
				if transport.XHTTPNoGRPCHeader {
					extra["noGRPCHeader"] = true
				}
				if transport.XHTTPPaddingObfsMode {
					extra["xPaddingObfsMode"] = true
				}
				if transport.XHTTPPaddingKey != "" {
					extra["xPaddingKey"] = transport.XHTTPPaddingKey
				}
				if transport.XHTTPPaddingHeader != "" {
					extra["xPaddingHeader"] = transport.XHTTPPaddingHeader
				}
				if transport.XHTTPPaddingPlacement != "" {
					extra["xPaddingPlacement"] = transport.XHTTPPaddingPlacement
				}
				if transport.XHTTPPaddingMethod != "" {
					extra["xPaddingMethod"] = transport.XHTTPPaddingMethod
				}
				for key, value := range map[string]string{
					"sessionIDPlacement": transport.XHTTPSessionIDPlacement, "sessionIDKey": transport.XHTTPSessionIDKey,
					"sessionIDTable": transport.XHTTPSessionIDTable, "seqPlacement": transport.XHTTPSeqPlacement,
					"seqKey": transport.XHTTPSeqKey, "uplinkDataPlacement": transport.XHTTPUplinkDataPlacement,
					"uplinkDataKey": transport.XHTTPUplinkDataKey,
				} {
					if value != "" {
						extra[key] = value
					}
				}
				if transport.XHTTPSessionIDLength != nil {
					extra["sessionIDLength"] = xhttpRangeShareValue(transport.XHTTPSessionIDLength)
				}
				if transport.XHTTPUplinkChunkSize != 0 {
					extra["uplinkChunkSize"] = transport.XHTTPUplinkChunkSize
				}
				projection.Transport.XHTTPPaddingBytes = transport.XHTTPPaddingBytes
				projection.Transport.XHTTPUplinkHTTPMethod = transport.XHTTPUplinkHTTPMethod
				projection.Transport.Headers = transport.Headers
				projection.Transport.XHTTPMaxEachPostBytes = transport.XHTTPMaxEachPostBytes
				projection.Transport.XHTTPMinPostsIntervalMs = transport.XHTTPMinPostsIntervalMs
				projection.Transport.XHTTPNoGRPCHeader = transport.XHTTPNoGRPCHeader
				projection.Transport.XHTTPPaddingObfsMode = transport.XHTTPPaddingObfsMode
				projection.Transport.XHTTPPaddingKey = transport.XHTTPPaddingKey
				projection.Transport.XHTTPPaddingHeader = transport.XHTTPPaddingHeader
				projection.Transport.XHTTPPaddingPlacement = transport.XHTTPPaddingPlacement
				projection.Transport.XHTTPPaddingMethod = transport.XHTTPPaddingMethod
				projection.Transport.XHTTPSessionIDPlacement = transport.XHTTPSessionIDPlacement
				projection.Transport.XHTTPSessionIDKey = transport.XHTTPSessionIDKey
				projection.Transport.XHTTPSessionIDTable = transport.XHTTPSessionIDTable
				projection.Transport.XHTTPSessionIDLength = transport.XHTTPSessionIDLength
				projection.Transport.XHTTPSeqPlacement = transport.XHTTPSeqPlacement
				projection.Transport.XHTTPSeqKey = transport.XHTTPSeqKey
				projection.Transport.XHTTPUplinkDataPlacement = transport.XHTTPUplinkDataPlacement
				projection.Transport.XHTTPUplinkDataKey = transport.XHTTPUplinkDataKey
				projection.Transport.XHTTPUplinkChunkSize = transport.XHTTPUplinkChunkSize
				if len(extra) != 0 {
					data, err := json.Marshal(extra)
					if err != nil {
						return ""
					}
					query.Set("extra", string(data))
				}
			}
			if transport.GRPCMultiMode {
				projection.Transport.GRPCMultiMode = true
				query.Set("mode", "multi")
			}
			if transport.TCPHTTPHeader {
				projection.Transport.TCPHTTPHeader = true
				projection.Transport.TCPHTTPPath = transport.TCPHTTPPath
				query.Set("headerType", "http")
				setShareParameter(query, "path", transport.TCPHTTPPath)
			}
		}
		if tls := connection.TLS; tls != nil && tls.Enabled {
			projection.TLS = &domain.TLSOptions{
				Enabled: true, ServerName: tls.ServerName, Fingerprint: tls.Fingerprint, ALPN: tls.ALPN, Reality: tls.Reality,
			}
			query.Set("security", "tls")
			setShareParameter(query, "sni", tls.ServerName)
			setShareParameter(query, "fp", tls.Fingerprint)
			setShareParameter(query, "alpn", strings.Join(tls.ALPN, ","))
			if tls.Reality != nil {
				query.Set("security", "reality")
				setShareParameter(query, "pbk", tls.Reality.PublicKey)
				setShareParameter(query, "sid", tls.Reality.ShortID)
			}
		} else {
			query.Set("security", "none")
		}
	default:
		return ""
	}
	if !reflect.DeepEqual(connection, projection) {
		return ""
	}
	link.RawQuery = query.Encode()
	return link.String()
}

// naiveShareLink follows the NaiveProxy URI convention. Its URI cannot carry
// the sing-box tuning fields, so fail closed when any are configured.
func naiveShareLink(connection domain.Connection, label string) string {
	tls := connection.TLS
	if tls == nil || !tls.Enabled || tls.ServerName != "" && tls.ServerName != connection.Host {
		return ""
	}
	projection := domain.Connection{
		Protocol:     "naive",
		Host:         connection.Host,
		Port:         connection.Port,
		Username:     connection.Username,
		Password:     connection.Password,
		NaiveQUIC:    connection.NaiveQUIC,
		NaiveHeaders: connection.NaiveHeaders,
		TLS:          &domain.TLSOptions{Enabled: true, ServerName: tls.ServerName},
	}
	if !reflect.DeepEqual(connection, projection) {
		return ""
	}
	link := url.URL{Host: net.JoinHostPort(connection.Host, strconv.Itoa(connection.Port)), Fragment: label}
	if connection.NaiveQUIC {
		link.Scheme = "naive+quic"
	} else {
		link.Scheme = "naive+https"
	}
	if connection.Username != "" || connection.Password != "" {
		link.User = url.UserPassword(connection.Username, connection.Password)
	}
	query := url.Values{}
	if len(connection.NaiveHeaders) != 0 {
		// Sort to keep output stable, and use the URI convention's CRLF pairs.
		headers := make([]string, 0, len(connection.NaiveHeaders))
		for name, value := range connection.NaiveHeaders {
			headers = append(headers, name+": "+value)
		}
		sort.Strings(headers)
		query.Set("extra-headers", strings.Join(headers, "\r\n"))
	}
	link.RawQuery = query.Encode()
	return link.String()
}

func hysteriaShareLink(connection domain.Connection, label string) string {
	if connection.Password == "" || connection.TLS == nil || !connection.TLS.Enabled {
		return ""
	}
	projection := domain.Connection{
		Protocol: "hysteria", Host: connection.Host, Port: connection.Port,
		Password: connection.Password,
		TLS:      &domain.TLSOptions{Enabled: true, ServerName: connection.TLS.ServerName, ALPN: connection.TLS.ALPN},
	}
	query := url.Values{}
	setShareParameter(query, "auth", connection.Password)
	setShareParameter(query, "peer", connection.TLS.ServerName)
	setShareParameter(query, "alpn", strings.Join(connection.TLS.ALPN, ","))
	if options := connection.Hysteria; options != nil {
		if len(options.Network) > 1 || len(options.Network) == 1 && options.Network[0] != "tcp" && options.Network[0] != "udp" {
			return ""
		}
		projection.Hysteria = &domain.HysteriaOptions{
			UpMbps: options.UpMbps, DownMbps: options.DownMbps, Obfs: options.Obfs,
			Network: options.Network, ServerPorts: options.ServerPorts,
			HopIntervalSeconds: options.HopIntervalSeconds,
		}
		setShareParameter(query, "obfs", options.Obfs)
		if options.UpMbps > 0 {
			setShareParameter(query, "upmbps", strconv.Itoa(options.UpMbps))
		}
		if options.DownMbps > 0 {
			setShareParameter(query, "downmbps", strconv.Itoa(options.DownMbps))
		}
		if len(options.Network) == 1 {
			setShareParameter(query, "protocol", options.Network[0])
		}
		if options.HopIntervalSeconds > 0 {
			setShareParameter(query, "hopInterval", strconv.Itoa(options.HopIntervalSeconds))
		}
		if len(options.ServerPorts) > 0 {
			first, _, _ := strings.Cut(options.ServerPorts[0], ":")
			ports := strings.ReplaceAll(strings.Join(options.ServerPorts, ","), ":", "-")
			if first != strconv.Itoa(connection.Port) || !strings.ContainsAny(ports, ",-") {
				return ""
			}
		}
	}
	if !reflect.DeepEqual(connection, projection) {
		return ""
	}
	link := url.URL{
		Scheme: "hysteria", Host: net.JoinHostPort(connection.Host, strconv.Itoa(connection.Port)),
		Fragment: label, RawQuery: query.Encode(),
	}
	if connection.Hysteria != nil && len(connection.Hysteria.ServerPorts) > 0 {
		ports := strings.ReplaceAll(strings.Join(connection.Hysteria.ServerPorts, ","), ":", "-")
		link.Host = net.JoinHostPort(connection.Host, ports)
	}
	return link.String()
}

func setShareParameter(query url.Values, key, value string) {
	if value != "" {
		query.Set(key, value)
	}
}

func xhttpRangeShareValue(value *domain.XHTTPRange) string {
	if value == nil {
		return ""
	}
	if value.From == value.To {
		return strconv.Itoa(value.From)
	}
	return strconv.Itoa(value.From) + "-" + strconv.Itoa(value.To)
}

func vmessShareLink(connection domain.Connection, label string) string {
	projection := domain.Connection{
		Protocol: "vmess", Host: connection.Host, Port: connection.Port,
		UUID: connection.UUID, VMessSecurity: connection.VMessSecurity,
	}
	fields := map[string]any{
		"v": "2", "ps": label, "add": connection.Host, "port": strconv.Itoa(connection.Port),
		"id": connection.UUID, "aid": "0", "type": "none", "net": "tcp",
	}
	if connection.VMessSecurity != "" {
		fields["scy"] = connection.VMessSecurity
	}
	if transport := connection.Transport; transport != nil {
		projection.Transport = &domain.TransportOptions{Type: transport.Type}
		projection.Transport.FinalMask = transport.FinalMask
		if transport.FinalMask != nil {
			fields["fm"] = transport.FinalMask
		}
		fields["net"] = transport.Type
		switch transport.Type {
		case "tcp":
			if transport.TCPHTTPHeader {
				projection.Transport.TCPHTTPHeader = true
				projection.Transport.TCPHTTPPath = transport.TCPHTTPPath
				fields["type"], fields["path"] = "http", transport.TCPHTTPPath
			}
		case "ws", "httpupgrade", "xhttp":
			projection.Transport.Host, projection.Transport.Path = transport.Host, transport.Path
			fields["host"], fields["path"] = transport.Host, transport.Path
			if transport.Type == "ws" {
				path, err := xrayWebSocketPath(transport)
				if err != nil {
					return ""
				}
				fields["path"] = path
				projection.Transport.MaxEarlyData = transport.MaxEarlyData
				if transport.MaxEarlyData != 0 {
					projection.Transport.EarlyDataHeaderName = transport.EarlyDataHeaderName
				}
			}
			if transport.Type == "xhttp" {
				projection.Transport.Mode = transport.Mode
				fields["type"] = transport.Mode
				projection.Transport.XHTTPPaddingBytes = transport.XHTTPPaddingBytes
				projection.Transport.XHTTPUplinkHTTPMethod = transport.XHTTPUplinkHTTPMethod
				projection.Transport.Headers = transport.Headers
				projection.Transport.XHTTPMaxEachPostBytes = transport.XHTTPMaxEachPostBytes
				projection.Transport.XHTTPMinPostsIntervalMs = transport.XHTTPMinPostsIntervalMs
				projection.Transport.XHTTPNoGRPCHeader = transport.XHTTPNoGRPCHeader
				if padding := transport.XHTTPPaddingBytes; padding != nil {
					rangeValue := xhttpRangeShareValue(padding)
					fields["x_padding_bytes"] = rangeValue
					fields["xPaddingBytes"] = rangeValue
				}
				if transport.Mode != "" {
					fields["mode"] = transport.Mode
				}
				if transport.XHTTPUplinkHTTPMethod != "" {
					fields["uplinkHTTPMethod"] = transport.XHTTPUplinkHTTPMethod
				}
				if len(transport.Headers) != 0 {
					fields["headers"] = transport.Headers
				}
				if transport.XHTTPMaxEachPostBytes != nil {
					fields["scMaxEachPostBytes"] = xhttpRangeShareValue(transport.XHTTPMaxEachPostBytes)
				}
				if transport.XHTTPMinPostsIntervalMs != nil {
					fields["scMinPostsIntervalMs"] = xhttpRangeShareValue(transport.XHTTPMinPostsIntervalMs)
				}
				if transport.XHTTPNoGRPCHeader {
					fields["noGRPCHeader"] = true
				}
				if transport.XHTTPPaddingObfsMode {
					fields["xPaddingObfsMode"] = true
				}
				if transport.XHTTPPaddingKey != "" {
					fields["xPaddingKey"] = transport.XHTTPPaddingKey
				}
				if transport.XHTTPPaddingHeader != "" {
					fields["xPaddingHeader"] = transport.XHTTPPaddingHeader
				}
				if transport.XHTTPPaddingPlacement != "" {
					fields["xPaddingPlacement"] = transport.XHTTPPaddingPlacement
				}
				if transport.XHTTPPaddingMethod != "" {
					fields["xPaddingMethod"] = transport.XHTTPPaddingMethod
				}
				for key, value := range map[string]string{
					"sessionIDPlacement": transport.XHTTPSessionIDPlacement, "sessionIDKey": transport.XHTTPSessionIDKey,
					"sessionIDTable": transport.XHTTPSessionIDTable, "seqPlacement": transport.XHTTPSeqPlacement,
					"seqKey": transport.XHTTPSeqKey, "uplinkDataPlacement": transport.XHTTPUplinkDataPlacement,
					"uplinkDataKey": transport.XHTTPUplinkDataKey,
				} {
					if value != "" {
						fields[key] = value
					}
				}
				if transport.XHTTPSessionIDLength != nil {
					fields["sessionIDLength"] = xhttpRangeShareValue(transport.XHTTPSessionIDLength)
				}
				if transport.XHTTPUplinkChunkSize != 0 {
					fields["uplinkChunkSize"] = transport.XHTTPUplinkChunkSize
				}
				projection.Transport.XHTTPPaddingObfsMode = transport.XHTTPPaddingObfsMode
				projection.Transport.XHTTPPaddingKey = transport.XHTTPPaddingKey
				projection.Transport.XHTTPPaddingHeader = transport.XHTTPPaddingHeader
				projection.Transport.XHTTPPaddingPlacement = transport.XHTTPPaddingPlacement
				projection.Transport.XHTTPPaddingMethod = transport.XHTTPPaddingMethod
				projection.Transport.XHTTPSessionIDPlacement = transport.XHTTPSessionIDPlacement
				projection.Transport.XHTTPSessionIDKey = transport.XHTTPSessionIDKey
				projection.Transport.XHTTPSessionIDTable = transport.XHTTPSessionIDTable
				projection.Transport.XHTTPSessionIDLength = transport.XHTTPSessionIDLength
				projection.Transport.XHTTPSeqPlacement = transport.XHTTPSeqPlacement
				projection.Transport.XHTTPSeqKey = transport.XHTTPSeqKey
				projection.Transport.XHTTPUplinkDataPlacement = transport.XHTTPUplinkDataPlacement
				projection.Transport.XHTTPUplinkDataKey = transport.XHTTPUplinkDataKey
				projection.Transport.XHTTPUplinkChunkSize = transport.XHTTPUplinkChunkSize
			}
		case "grpc":
			projection.Transport.ServiceName = transport.ServiceName
			projection.Transport.Authority = transport.Authority
			fields["path"], fields["host"] = transport.ServiceName, transport.Authority
			if transport.GRPCMultiMode {
				projection.Transport.GRPCMultiMode = true
				fields["type"] = "multi"
			}
		default:
			return ""
		}
	}
	if tls := connection.TLS; tls != nil && tls.Enabled {
		projection.TLS = &domain.TLSOptions{Enabled: true, ServerName: tls.ServerName, Fingerprint: tls.Fingerprint, ALPN: tls.ALPN}
		fields["tls"], fields["sni"], fields["fp"] = "tls", tls.ServerName, tls.Fingerprint
		fields["alpn"] = strings.Join(tls.ALPN, ",")
	}
	if !reflect.DeepEqual(connection, projection) {
		return ""
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return ""
	}
	return "vmess://" + base64.StdEncoding.EncodeToString(body)
}
