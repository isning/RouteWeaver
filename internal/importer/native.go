package importer

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"routeweaver/internal/domain"
)

type mihomoNode struct {
	UDPOverTCP        bool `json:"udp-over-tcp"`
	UDPOverTCPVersion int  `json:"udp-over-tcp-version"`
	ECH               *struct {
		Enabled bool   `json:"enable"`
		Config  string `json:"config"`
	} `json:"ech-opts"`
	CongestionControl        string          `json:"congestion-controller"`
	UDPRelayMode             string          `json:"udp-relay-mode"`
	ReduceRTT                bool            `json:"reduce-rtt"`
	IdleSessionCheckInterval int             `json:"idle-session-check-interval"`
	IdleSessionTimeout       int             `json:"idle-session-timeout"`
	MinIdleSession           int             `json:"min-idle-session"`
	UDP                      *bool           `json:"udp"`
	SkipCertVerify           *bool           `json:"skip-cert-verify"`
	Obfs                     string          `json:"obfs"`
	ObfsPassword             string          `json:"obfs-password"`
	ObfsMinPacketSize        int             `json:"obfs-min-packet-size"`
	ObfsMaxPacketSize        int             `json:"obfs-max-packet-size"`
	Up                       json.RawMessage `json:"up"`
	Down                     json.RawMessage `json:"down"`
	Ports                    string          `json:"ports"`
	HopInterval              int             `json:"hop-interval"`

	AlterID           *int     `json:"alterId"`
	PacketEncoding    string   `json:"packet-encoding"`
	Name              string   `json:"name"`
	Type              string   `json:"type"`
	Server            string   `json:"server"`
	Port              int      `json:"port"`
	Username          string   `json:"username"`
	Password          string   `json:"password"`
	Cipher            string   `json:"cipher"`
	UUID              string   `json:"uuid"`
	Flow              string   `json:"flow"`
	TLS               bool     `json:"tls"`
	ServerName        string   `json:"servername"`
	SNI               string   `json:"sni"`
	ClientFingerprint string   `json:"client-fingerprint"`
	Fingerprint       string   `json:"fingerprint"`
	ALPN              []string `json:"alpn"`
	Reality           *struct {
		PublicKey string `json:"public-key"`
		ShortID   string `json:"short-id"`
	} `json:"reality-opts"`
	Network string `json:"network"`
	WS      *struct {
		Path                string            `json:"path"`
		HTTPUpgrade         bool              `json:"v2ray-http-upgrade"`
		MaxEarlyData        int               `json:"max-early-data"`
		EarlyDataHeaderName string            `json:"early-data-header-name"`
		Headers             map[string]string `json:"headers"`
	} `json:"ws-opts"`
	GRPC *struct {
		ServiceName string `json:"grpc-service-name"`
	} `json:"grpc-opts"`
	Plugin     string          `json:"plugin"`
	PluginOpts json.RawMessage `json:"plugin-opts"`
}

type singboxNode struct {
	NaiveHeaders                  map[string]json.RawMessage `json:"extra_headers"`
	NaiveConcurrency              *uint32                    `json:"insecure_concurrency"`
	NaiveReceiveWindow            json.RawMessage            `json:"stream_receive_window"`
	NaiveQUICSessionReceiveWindow json.RawMessage            `json:"quic_session_receive_window"`
	NaiveQUICCongestionControl    string                     `json:"quic_congestion_control"`
	NaiveQUIC                     *bool                      `json:"quic"`
	UDPOverTCP                    json.RawMessage            `json:"udp_over_tcp"`
	Multiplex                     *struct {
		Enabled        bool   `json:"enabled"`
		Protocol       string `json:"protocol"`
		Padding        bool   `json:"padding"`
		MaxConnections int    `json:"max_connections"`
		MinStreams     int    `json:"min_streams"`
		Brutal         *struct {
			Enabled  bool `json:"enabled"`
			UpMbps   int  `json:"up_mbps"`
			DownMbps int  `json:"down_mbps"`
		} `json:"brutal"`
		MaxStreams int `json:"max_streams"`
	} `json:"multiplex"`
	CongestionControl       string          `json:"congestion_control"`
	UDPRelayMode            string          `json:"udp_relay_mode"`
	Network                 json.RawMessage `json:"network"`
	UDPOverStream           bool            `json:"udp_over_stream"`
	ZeroRTTHandshake        bool            `json:"zero_rtt_handshake"`
	InitialPacketSize       int             `json:"initial_packet_size"`
	DisablePathMTUDiscovery bool            `json:"disable_path_mtu_discovery"`
	BBRProfile              string          `json:"bbr_profile"`
	Heartbeat               string          `json:"heartbeat"`
	Obfs                    json.RawMessage `json:"obfs"`
	ObfsV2                  *struct {
		Type          string `json:"type"`
		Password      string `json:"password"`
		MinPacketSize int    `json:"min_packet_size"`
		MaxPacketSize int    `json:"max_packet_size"`
	} `json:"-"`
	UpMbps      int      `json:"up_mbps"`
	DownMbps    int      `json:"down_mbps"`
	ServerPorts []string `json:"server_ports"`
	HopInterval string   `json:"hop_interval"`

	AlterID        *int   `json:"alter_id"`
	Security       string `json:"security"`
	PacketEncoding string `json:"packet_encoding"`
	Type           string `json:"type"`
	Tag            string `json:"tag"`
	Server         string `json:"server"`
	Port           int    `json:"server_port"`
	Username       string `json:"username"`
	Password       string `json:"password"`
	AuthStr        string `json:"auth_str"`
	Method         string `json:"method"`
	Version        string `json:"version"`
	UUID           string `json:"uuid"`
	Flow           string `json:"flow"`
	TLS            *struct {
		Enabled    bool     `json:"enabled"`
		ServerName string   `json:"server_name"`
		ALPN       []string `json:"alpn"`
		ECH        *struct {
			Enabled bool     `json:"enabled"`
			Config  []string `json:"config"`
		} `json:"ech"`
		UTLS *struct {
			Enabled     bool   `json:"enabled"`
			Fingerprint string `json:"fingerprint"`
		} `json:"utls"`
		Reality *struct {
			Enabled   bool   `json:"enabled"`
			PublicKey string `json:"public_key"`
			ShortID   string `json:"short_id"`
		} `json:"reality"`
		Fragment              bool   `json:"fragment"`
		FragmentFallbackDelay string `json:"fragment_fallback_delay"`
		RecordFragment        bool   `json:"record_fragment"`
		KernelTX              bool   `json:"kernel_tx"`
		KernelRX              bool   `json:"kernel_rx"`
		Spoof                 string `json:"spoof"`
		SpoofMethod           string `json:"spoof_method"`
	} `json:"tls"`
	Transport *struct {
		Type                string            `json:"type"`
		Path                string            `json:"path"`
		HTTPMethod          string            `json:"method"`
		Host                json.RawMessage   `json:"host"`
		ServiceName         string            `json:"service_name"`
		MaxEarlyData        int               `json:"max_early_data"`
		EarlyDataHeaderName string            `json:"early_data_header_name"`
		Headers             map[string]string `json:"headers"`
		IdleTimeout         string            `json:"idle_timeout"`
		PingTimeout         string            `json:"ping_timeout"`
		PermitWithoutStream bool              `json:"permit_without_stream"`
	} `json:"transport"`
	Plugin     string `json:"plugin"`
	PluginOpts string `json:"plugin_opts"`
}

func strictDecode(data []byte, out any) error {
	if err := validateJSON(data); err != nil {
		return err
	}
	if err := rejectAliasedJSONFields(data, reflect.TypeOf(out)); err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return ErrInput
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return ErrInput
	}
	return nil
}
func parseNative(data []byte, format string) ([]candidate, []Diagnostic, error) {
	root := map[string]json.RawMessage{}
	if format == "mihomo" {
		var err error
		root, err = decodeMihomoDocument(data)
		if err != nil {
			return nil, nil, err
		}
	} else {
		if err := validateJSON(data); err != nil {
			return nil, nil, err
		}
		if err := json.Unmarshal(data, &root); err != nil {
			return nil, nil, ErrInput
		}
	}
	key := "outbounds"
	if format == "mihomo" {
		key = "proxies"
	}
	var rows []json.RawMessage
	if raw, ok := root[key]; ok && string(bytes.TrimSpace(raw)) != "null" {
		if err := json.Unmarshal(raw, &rows); err != nil || rows == nil || len(rows) > 10000 {
			return nil, nil, ErrInput
		}
	} else if format == "mihomo" && len(bytes.TrimSpace(root["proxy-providers"])) > 0 && string(bytes.TrimSpace(root["proxy-providers"])) != "null" {
		rows = []json.RawMessage{}
	} else {
		return nil, nil, ErrInput
	}
	var endpointRows []json.RawMessage
	if format == "sing-box" {
		if raw, ok := root["endpoints"]; ok {
			if json.Unmarshal(raw, &endpointRows) != nil || len(endpointRows) > 10000 || len(rows)+len(endpointRows) > 10000 {
				return nil, nil, ErrInput
			}
		}
	}
	warnings := []Diagnostic{}
	keys := []string{}
	for k := range root {
		if k != key {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(keys) > 0 {
		warnings = append(warnings, Diagnostic{
			Code: "connection-extraction", Message: "Only connection options are imported; full-configuration settings are not migrated.",
			Sections: nativeConfigSections(root, key, format),
		})
	}
	shadows := map[string]domain.Connection{}
	tagCounts := map[string]int{}
	usedShadows := map[string]bool{}
	if format == "sing-box" {
		for _, row := range rows {
			var meta struct {
				Type string `json:"type"`
				Tag  string `json:"tag"`
			}
			if rejectAliasedJSONFields(row, reflect.TypeOf(meta)) != nil || json.Unmarshal(row, &meta) != nil {
				continue
			}
			tagCounts[meta.Tag]++
			if meta.Type == "shadowtls" {
				shadow, err := fromSingBoxShadowTLS(row)
				if err != nil || meta.Tag == "" {
					continue
				}
				shadows[meta.Tag] = shadow
			}
		}
	}
	nodes := []candidate{}
	var firstErr error
	recordErr := func(index int, err error) {
		if firstErr == nil {
			firstErr = err
		}
		warnings = append(warnings, Diagnostic{Code: "skipped-node", Index: index, Message: fmt.Sprintf("skipped invalid connection %d", index)})
	}
	for i, row := range rows {
		var c candidate
		var err error
		if format == "mihomo" {
			c, err = fromMihomo(row)
		} else {
			var meta struct {
				Type string `json:"type"`
				Tag  string `json:"tag"`
			}
			// Resolve the discriminator only after checking its typed aliases;
			// otherwise a shadowed type can omit a connection as a built-in policy.
			if rejectAliasedJSONFields(row, reflect.TypeOf(meta)) != nil || json.Unmarshal(row, &meta) != nil {
				recordErr(i+1, fmt.Errorf("%w: connection %d", ErrInput, i+1))
				continue
			}
			switch meta.Type {
			case "shadowtls":
				if meta.Tag == "" {
					recordErr(i+1, fmt.Errorf("%w: connection %d", ErrInput, i+1))
				} else if _, ok := shadows[meta.Tag]; !ok {
					recordErr(i+1, fmt.Errorf("%w: connection %d", ErrInput, i+1))
				}
				continue
			case "shadowsocks":
				c, err = fromSingBoxShadowTLSPair(row, shadows, tagCounts, usedShadows)
			case "ssh":
				c, err = fromSingBoxSSH(row)
			case "snell":
				c, err = fromSingBoxSnell(row)
			case "direct", "block", "dns", "selector", "urltest":
				warnings = append(warnings, Diagnostic{Code: "non-connection-outbound", Index: i + 1, Message: "A policy or built-in outbound was not imported as a connection option."})
				continue
			default:
				c, err = fromSingBox(row)
			}
		}
		if err == ErrSSHPrivateKeyPath {
			return nil, nil, fmt.Errorf("%w: connection %d: %w", ErrInput, i+1, err)
		}
		if err != nil {
			recordErr(i+1, fmt.Errorf("%w: connection %d", ErrInput, i+1))
			continue
		}
		nodes = append(nodes, c)
	}
	openVPNEndpoints := []candidate{}
	for i, row := range endpointRows {
		var meta struct {
			Type string `json:"type"`
			Tag  string `json:"tag"`
		}
		if rejectAliasedJSONFields(row, reflect.TypeOf(meta)) != nil || json.Unmarshal(row, &meta) != nil {
			recordErr(i+1, fmt.Errorf("%w: endpoint %d", ErrInput, i+1))
			continue
		}
		if meta.Type == "wireguard" {
			options, err := ParseSingBoxWireGuardEndpoint(string(row))
			if err != nil {
				recordErr(i+1, fmt.Errorf("%w: endpoint %d", ErrInput, i+1))
				continue
			}
			peerHost, peerPort, err := net.SplitHostPort(options.Peers[0].Endpoint)
			port, portErr := strconv.Atoi(peerPort)
			if err != nil || portErr != nil {
				recordErr(i+1, fmt.Errorf("%w: endpoint %d", ErrInput, i+1))
				continue
			}
			nodes = append(nodes, candidate{
				Name:       meta.Tag,
				Connection: domain.Connection{Protocol: "wireguard", Host: peerHost, Port: port},
				WireGuard:  &options,
			})
			continue
		}
		if meta.Type != "openvpn-client" {
			warnings = append(warnings, Diagnostic{Code: "non-connection-endpoint", Index: i + 1, Message: "A sing-box endpoint was not imported as a connection option; this endpoint type is not supported by the source importer."})
			continue
		}
		node, err := fromSingBoxOpenVPNEndpoint(row)
		if err != nil {
			recordErr(i+1, fmt.Errorf("%w: endpoint %d", ErrInput, i+1))
			continue
		}
		openVPNEndpoints = append(openVPNEndpoints, node)
	}
	if len(openVPNEndpoints) > 0 {
		if err := attachOpenVPNDNS(root["dns"], openVPNEndpoints); err != nil {
			return nil, nil, ErrInput
		}
		nodes = append(nodes, openVPNEndpoints...)
	}
	if len(nodes) == 0 && firstErr != nil {
		return nil, nil, firstErr
	}
	if len(usedShadows) != len(shadows) {
		return nil, nil, ErrInput
	}
	return nodes, warnings, nil
}

// nativeConfigSections reports only canonical section labels. It deliberately
// never echoes arbitrary input keys or their values into tenant-visible diagnostics.
func nativeConfigSections(root map[string]json.RawMessage, extractedKey, format string) []string {
	labels := map[string]string{}
	if format == "sing-box" {
		labels = map[string]string{
			"certificate": "证书", "dns": "DNS", "endpoints": "端点", "experimental": "实验设置",
			"inbounds": "入站", "log": "日志", "ntp": "时间同步", "route": "路由",
			"services": "服务",
		}
	} else if format == "mihomo" {
		labels = map[string]string{
			"allow-lan": "网络监听", "bind-address": "网络监听", "dns": "DNS", "geodata-mode": "地理数据",
			"geox-url": "地理数据", "hosts": "DNS 映射", "ipv6": "网络设置", "log-level": "日志",
			"mode": "运行模式", "mixed-port": "监听端口", "port": "监听端口", "profile": "运行配置",
			"proxy-groups": "策略组", "redir-port": "监听端口", "rule-providers": "规则集",
			"rules": "路由规则", "sniffer": "流量识别", "socks-port": "监听端口", "tproxy-port": "监听端口", "tun": "虚拟网卡",
		}
	} else if format == "xray" {
		labels = map[string]string{
			"api": "控制 API", "dns": "DNS", "inbounds": "入站", "log": "日志", "observatory": "线路探测",
			"outbound": "出站设置", "policy": "策略", "reverse": "反向代理", "routing": "路由",
		}
	}
	seen := map[string]bool{}
	for key := range root {
		if key == extractedKey || key == "remarks" {
			continue
		}
		label, ok := labels[key]
		if !ok {
			label = "其他配置"
		}
		seen[label] = true
	}
	sections := make([]string, 0, len(seen))
	for label := range seen {
		sections = append(sections, label)
	}
	sort.Strings(sections)
	return sections
}

func fromSingBoxShadowTLS(raw []byte) (domain.Connection, error) {
	var node struct {
		Tag      string `json:"tag"`
		Type     string `json:"type"`
		Host     string `json:"server"`
		Port     int    `json:"server_port"`
		Version  int    `json:"version"`
		Password string `json:"password"`
		TLS      struct {
			Enabled    bool   `json:"enabled"`
			ServerName string `json:"server_name"`
		} `json:"tls"`
	}
	if err := strictDecode(raw, &node); err != nil {
		return domain.Connection{}, ErrInput
	}
	if node.Version == 0 {
		node.Version = 1
	}
	settings := domain.ShadowTLSClient{Version: node.Version, Password: node.Password, ServerName: node.TLS.ServerName}
	c := settings.Connection(node.Host, node.Port)
	if !node.TLS.Enabled || domain.ValidateConnection(c) != nil {
		return domain.Connection{}, ErrInput
	}
	return c, nil
}

func fromSingBoxShadowTLSPair(raw []byte, shadows map[string]domain.Connection, tagCounts map[string]int, used map[string]bool) (candidate, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return candidate{}, ErrInput
	}
	ref, present := fields["detour"]
	if !present {
		return fromSingBox(raw)
	}
	var tag string
	if json.Unmarshal(ref, &tag) != nil || tagCounts[tag] != 1 {
		return candidate{}, ErrInput
	}
	outer, found := shadows[tag]
	if !found {
		return candidate{}, ErrInput
	}
	var network string
	if value, present := fields["network"]; present && (json.Unmarshal(value, &network) != nil || network != "tcp") {
		return candidate{}, ErrInput
	}
	delete(fields, "detour")
	delete(fields, "network")
	inner, err := json.Marshal(fields)
	if err != nil {
		return candidate{}, ErrInput
	}
	node, err := fromSingBox(inner)
	if err != nil || network == "tcp" && node.Connection.UDPOverTCPVersion != 0 {
		return candidate{}, ErrInput
	}
	node.Connection.Host = outer.Host
	node.Connection.Port = outer.Port
	node.Connection.ShadowTLS = &domain.ShadowTLSClient{Version: outer.ShadowTLSVersion, Password: outer.Password, ServerName: outer.TLS.ServerName}
	used[tag] = true
	return node, nil
}

func fromMihomo(raw []byte) (candidate, error) {
	var n mihomoNode
	if strictDecode(raw, &n) != nil {
		return candidate{}, ErrInput
	}
	if n.UDP != nil && !*n.UDP {
		return candidate{}, ErrInput
	}
	if n.SkipCertVerify != nil && *n.SkipCertVerify {
		return candidate{}, ErrInput
	}
	c := domain.Connection{Host: n.Server, Port: n.Port, Username: n.Username, Password: n.Password, Method: n.Cipher, UUID: n.UUID, Flow: n.Flow, PacketEncoding: n.PacketEncoding}
	if n.UDPOverTCP {
		if n.Type != "ss" {
			return candidate{}, ErrInput
		}
		c.UDPOverTCPVersion = n.UDPOverTCPVersion
		if c.UDPOverTCPVersion == 0 {
			c.UDPOverTCPVersion = 1
		}
	} else if n.UDPOverTCPVersion != 0 {
		return candidate{}, ErrInput
	}

	if n.CongestionControl != "" || n.UDPRelayMode != "" {
		c.TUIC = &domain.TUICOptions{CongestionControl: n.CongestionControl, UDPRelayMode: n.UDPRelayMode}
	}
	if n.Obfs != "" || n.ObfsPassword != "" || n.ObfsMinPacketSize != 0 || n.ObfsMaxPacketSize != 0 || len(n.Up) > 0 || len(n.Down) > 0 || n.Ports != "" || n.HopInterval != 0 {
		up, err := mihomoMbps(n.Up)
		if err != nil {
			return candidate{}, err
		}
		down, err := mihomoMbps(n.Down)
		if err != nil {
			return candidate{}, err
		}
		ports := []string(nil)
		if n.Ports != "" {
			ports = strings.Split(strings.ReplaceAll(n.Ports, "-", ":"), ",")
		}
		if n.Type == "hysteria" {
			if n.ObfsPassword != "" || n.ObfsMinPacketSize != 0 || n.ObfsMaxPacketSize != 0 {
				return candidate{}, ErrInput
			}
			h := &domain.HysteriaOptions{UpMbps: up, DownMbps: down, Obfs: n.Obfs, ServerPorts: ports, HopIntervalSeconds: n.HopInterval}
			if n.Network != "" {
				if n.Network != "tcp" && n.Network != "udp" {
					return candidate{}, ErrInput
				}
				h.Network = []string{n.Network}
			}
			c.Hysteria = h
		} else {
			h := &domain.Hysteria2Options{UpMbps: up, DownMbps: down, HopIntervalSeconds: n.HopInterval, ServerPorts: ports}
			if n.Obfs != "" || n.ObfsPassword != "" {
				h.Obfs = &domain.ObfuscationOptions{Type: n.Obfs, Password: n.ObfsPassword, MinPacketSize: n.ObfsMinPacketSize, MaxPacketSize: n.ObfsMaxPacketSize}
			} else if n.ObfsMinPacketSize != 0 || n.ObfsMaxPacketSize != 0 {
				return candidate{}, ErrInput
			}
			c.Hysteria2 = h
		}
	}
	if n.Plugin != "" || len(n.PluginOpts) > 0 {
		if n.Type != "ss" || (n.Plugin != "obfs-local" && n.Plugin != "obfs") || len(n.PluginOpts) == 0 {
			return candidate{}, ErrInput
		}
		var opts struct {
			Mode string `json:"mode"`
			Host string `json:"host"`
		}
		if strictDecode(n.PluginOpts, &opts) != nil || opts.Mode != "http" {
			return candidate{}, ErrInput
		}
		c.ShadowsocksPlugin = &domain.ShadowsocksPluginOptions{Type: "obfs-local", Mode: "http", Host: opts.Host}
	}
	switch n.Type {
	case "ss":
		c.Protocol = "shadowsocks"
	case "socks5":
		c.Protocol = "socks"
	case "http", "vless", "trojan", "vmess", "hysteria", "hysteria2", "anytls", "tuic":
		c.Protocol = n.Type
	default:
		return candidate{}, ErrInput
	}
	if n.AlterID != nil && (*n.AlterID != 0 || n.Type != "vmess") {
		return candidate{}, ErrInput
	}
	if n.Type == "vmess" {
		c.VMessSecurity = n.Cipher
		c.Method = ""
	}
	if n.Type == "http" || n.Type == "trojan" || n.Type == "hysteria" || n.Type == "hysteria2" || n.Type == "anytls" || n.Type == "tuic" {
		if n.ServerName != "" || n.Reality != nil {
			return candidate{}, ErrInput
		}
		n.ServerName = n.SNI
	} else if n.SNI != "" {
		return candidate{}, ErrInput
	}
	if n.TLS || n.Type == "trojan" || n.Type == "hysteria" || n.Type == "hysteria2" || n.Type == "anytls" || n.Type == "tuic" {
		if n.Reality != nil && n.Fingerprint != "" {
			return candidate{}, ErrInput
		}
		c.TLS = &domain.TLSOptions{
			Enabled:         true,
			ServerName:      n.ServerName,
			Fingerprint:     n.ClientFingerprint,
			CertFingerprint: strings.ToLower(strings.ReplaceAll(strings.TrimSpace(n.Fingerprint), ":", "")),
			ALPN:            n.ALPN,
		}
		if n.Fingerprint != "" && len(c.TLS.CertFingerprint) != 64 {
			return candidate{}, ErrInput
		}
		if n.Reality != nil {
			c.TLS.Reality = &domain.RealityOptions{PublicKey: n.Reality.PublicKey, ShortID: n.Reality.ShortID}
		}
	} else if n.Reality != nil || n.ServerName != "" || n.ClientFingerprint != "" || n.Fingerprint != "" || len(n.ALPN) > 0 {
		return candidate{}, ErrInput
	}
	if n.ECH != nil {
		if c.TLS == nil || !n.ECH.Enabled || n.ECH.Config == "" {
			return candidate{}, ErrInput
		}
		c.TLS.ECHConfig = n.ECH.Config
	}

	network := n.Network
	if network == "" {
		network = "tcp"
	}
	if c.Protocol == "vless" || c.Protocol == "trojan" || c.Protocol == "vmess" {
		c.Transport = &domain.TransportOptions{Type: network}
	} else if (n.Network != "" && c.Protocol != "hysteria") || n.WS != nil || n.GRPC != nil {
		return candidate{}, ErrInput
	}
	if n.WS != nil {
		if network != "ws" {
			return candidate{}, ErrInput
		}
		if n.WS.HTTPUpgrade {
			c.Transport.Type = "httpupgrade"
		}
		c.Transport.Path = n.WS.Path
		c.Transport.MaxEarlyData = n.WS.MaxEarlyData
		c.Transport.EarlyDataHeaderName = n.WS.EarlyDataHeaderName
		if err := importTransportHeaders(c.Transport, n.WS.Headers); err != nil {
			return candidate{}, err
		}
	}
	if n.GRPC != nil {
		if network != "grpc" {
			return candidate{}, ErrInput
		}
		c.Transport.ServiceName = n.GRPC.ServiceName
	}
	return candidate{Name: n.Name, Connection: c}, nil
}

// singBoxSSHStrings accepts native scalar and ordered list forms.
type singBoxSSHStrings []string

func (s *singBoxSSHStrings) UnmarshalJSON(raw []byte) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return ErrInput
	}
	if raw[0] == '"' {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return ErrInput
		}
		*s = []string{value}
		return nil
	}
	if raw[0] != '[' {
		return ErrInput
	}
	var values []*string
	if err := json.Unmarshal(raw, &values); err != nil {
		return ErrInput
	}
	list := make([]string, 0, len(values))
	for _, value := range values {
		if value == nil {
			return ErrInput
		}
		list = append(list, *value)
	}
	*s = list
	return nil
}

func fromSingBoxSSH(raw []byte) (candidate, error) {
	var n struct {
		Type              string            `json:"type"`
		Tag               string            `json:"tag"`
		Server            string            `json:"server"`
		Port              int               `json:"server_port"`
		User              string            `json:"user"`
		Password          string            `json:"password"`
		HostKeys          singBoxSSHStrings `json:"host_key"`
		PrivateKey        singBoxSSHStrings `json:"private_key"`
		PrivateKeyPath    json.RawMessage   `json:"private_key_path"`
		Passphrase        string            `json:"private_key_passphrase"`
		HostKeyAlgorithms singBoxSSHStrings `json:"host_key_algorithms"`
		Ciphers           singBoxSSHStrings `json:"cipher"`
		MACs              singBoxSSHStrings `json:"mac"`
		KeyExchanges      singBoxSSHStrings `json:"kex_algorithm"`
		ClientVersion     string            `json:"client_version"`
	}
	if strictDecode(raw, &n) != nil {
		return candidate{}, ErrInput
	}
	if n.PrivateKeyPath != nil {
		return candidate{}, ErrSSHPrivateKeyPath
	}
	if len(n.HostKeys) == 0 {
		return candidate{}, ErrInput
	}
	if n.Port == 0 {
		n.Port = 22
	}
	if n.User == "" {
		n.User = "root"
	}
	for _, key := range n.HostKeys {
		if strings.ContainsAny(key, "\r\n") || len(strings.Fields(key)) < 2 {
			return candidate{}, ErrInput
		}
	}
	var algorithms *domain.SSHAlgorithms
	if len(n.HostKeyAlgorithms)+len(n.Ciphers)+len(n.MACs)+len(n.KeyExchanges) > 0 || n.ClientVersion != "" {
		algorithms = &domain.SSHAlgorithms{HostKeyAlgorithms: n.HostKeyAlgorithms, Ciphers: n.Ciphers,
			MACs: n.MACs, KeyExchanges: n.KeyExchanges, ClientVersion: n.ClientVersion}
	}
	return candidate{Name: n.Tag, Connection: domain.Connection{
		SSHAlgorithms: algorithms, Protocol: "ssh", Host: n.Server, Port: n.Port, Username: n.User,
		Password: n.Password, SSHHostKey: strings.Join(n.HostKeys, "\n"),
		SSHPrivateKey: strings.Join(n.PrivateKey, "\n"), SSHPrivateKeyPassphrase: n.Passphrase,
	}}, nil
}

func fromSingBoxSnell(raw []byte) (candidate, error) {
	var n struct {
		Type     string `json:"type"`
		Tag      string `json:"tag"`
		Server   string `json:"server"`
		Port     int    `json:"server_port"`
		Version  int    `json:"version"`
		PSK      string `json:"psk"`
		UserKey  string `json:"userkey"`
		Reuse    bool   `json:"reuse"`
		Network  string `json:"network"`
		ObfsMode string `json:"obfs_mode"`
		ObfsHost string `json:"obfs_host"`
		Mode     string `json:"mode"`
	}
	if strictDecode(raw, &n) != nil {
		return candidate{}, ErrInput
	}
	return candidate{Name: n.Tag, Connection: domain.Connection{
		Protocol: "snell", Host: n.Server, Port: n.Port, Password: n.PSK,
		Snell: &domain.SnellOptions{Version: n.Version, UserKey: n.UserKey, Reuse: n.Reuse,
			Network: n.Network, ObfsMode: n.ObfsMode, ObfsHost: n.ObfsHost, Mode: n.Mode},
	}}, nil
}

func parseNaiveWindow(raw json.RawMessage) (uint32, error) {
	if len(raw) == 0 {
		return 0, nil
	}
	var value uint32
	if json.Unmarshal(raw, &value) == nil {
		return value, nil
	}
	var quantity string
	if json.Unmarshal(raw, &quantity) != nil {
		return 0, ErrInput
	}
	digits := strings.TrimRightFunc(quantity, func(r rune) bool { return r < '0' || r > '9' })
	number, err := strconv.ParseUint(digits, 10, 31)
	if err != nil {
		return 0, ErrInput
	}
	var shift uint
	switch strings.ToLower(strings.TrimSpace(quantity[len(digits):])) {
	case "b":
	case "k", "kb":
		shift = 10
	case "m", "mb":
		shift = 20
	case "g", "gb":
		shift = 30
	default:
		return 0, ErrInput
	}
	if number > domain.MaxNaiveReceiveWindow>>shift {
		return 0, ErrInput
	}
	return uint32(number << shift), nil
}

func fromSingBox(raw []byte) (candidate, error) {
	var n singboxNode
	if strictDecode(raw, &n) != nil {
		return candidate{}, ErrInput
	}
	c := domain.Connection{Host: n.Server, Port: n.Port, Protocol: n.Type, Username: n.Username, Password: n.Password, Method: n.Method, UUID: n.UUID, Flow: n.Flow, PacketEncoding: n.PacketEncoding}
	if n.Type == "hysteria" {
		if n.Password != "" || n.AuthStr == "" {
			return candidate{}, ErrInput
		}
		c.Password = n.AuthStr
	} else if n.AuthStr != "" {
		return candidate{}, ErrInput
	}
	if (len(n.NaiveReceiveWindow) != 0 || len(n.NaiveQUICSessionReceiveWindow) != 0) && n.Type != "naive" {
		return candidate{}, ErrInput
	}
	if len(n.NaiveHeaders) > 0 {
		if n.Type != "naive" {
			return candidate{}, ErrInput
		}
		c.NaiveHeaders = make(map[string]string, len(n.NaiveHeaders))
		for name, raw := range n.NaiveHeaders {
			var value *string
			if json.Unmarshal(raw, &value) != nil || value == nil {
				var values []string
				if json.Unmarshal(raw, &values) != nil || len(values) != 1 {
					return candidate{}, ErrInput
				}
				value = &values[0]
			}
			c.NaiveHeaders[name] = *value
		}
	}
	if n.NaiveConcurrency != nil {
		if n.Type != "naive" || *n.NaiveConcurrency > domain.MaxNaiveConcurrency {
			return candidate{}, ErrInput
		}
		c.NaiveConcurrency = *n.NaiveConcurrency
	}
	var err error
	c.NaiveReceiveWindow, err = parseNaiveWindow(n.NaiveReceiveWindow)
	if err != nil {
		return candidate{}, err
	}
	c.NaiveQUICSessionReceiveWindow, err = parseNaiveWindow(n.NaiveQUICSessionReceiveWindow)
	if err != nil {
		return candidate{}, err
	}
	if n.NaiveQUICCongestionControl != "" && n.Type != "naive" {
		return candidate{}, ErrInput
	}
	c.NaiveQUICCongestionControl = n.NaiveQUICCongestionControl
	if n.NaiveQUIC != nil {
		if n.Type != "naive" {
			return candidate{}, ErrInput
		}
		c.NaiveQUIC = *n.NaiveQUIC
	}
	if len(n.UDPOverTCP) != 0 {
		switch string(bytes.TrimSpace(n.UDPOverTCP)) {
		case "true":
			c.UDPOverTCPVersion = 2
		case "false":
		default:
			var settings struct {
				Enabled bool `json:"enabled"`
				Version int  `json:"version"`
			}
			raw := bytes.TrimSpace(n.UDPOverTCP)
			if len(raw) == 0 || raw[0] != '{' || strictDecode(raw, &settings) != nil || !settings.Enabled && settings.Version != 0 {
				return candidate{}, ErrInput
			}
			if settings.Enabled {
				c.UDPOverTCPVersion = settings.Version
				if c.UDPOverTCPVersion == 0 {
					c.UDPOverTCPVersion = 2
				}
			}
		}
	}

	if mux := n.Multiplex; mux != nil {
		if mux.Enabled || mux.Protocol != "" || mux.Padding || mux.MaxConnections != 0 || mux.MinStreams != 0 || mux.MaxStreams != 0 || mux.Brutal != nil {
			c.Multiplex = &domain.OutboundMultiplexOptions{
				Enabled: mux.Enabled, Protocol: mux.Protocol, Padding: mux.Padding,
				MaxConnections: mux.MaxConnections, MinStreams: mux.MinStreams, MaxStreams: mux.MaxStreams,
			}
			if brutal := mux.Brutal; brutal != nil {
				if brutal.Enabled {
					c.Multiplex.Brutal = &domain.TCPBrutalOptions{UpMbps: brutal.UpMbps, DownMbps: brutal.DownMbps}
				} else if brutal.UpMbps != 0 || brutal.DownMbps != 0 {
					return candidate{}, ErrInput
				}
			}
		}
	}

	var tuicNetwork string
	if n.Type == "tuic" {
		var err error
		tuicNetwork, err = singBoxTUICNetwork(n.Network)
		if err != nil {
			return candidate{}, ErrInput
		}
	}
	if n.CongestionControl != "" || n.UDPRelayMode != "" || n.UDPOverStream || n.ZeroRTTHandshake || n.Heartbeat != "" || tuicNetwork != "" || (n.Type == "tuic" && (n.InitialPacketSize != 0 || n.DisablePathMTUDiscovery)) {
		c.TUIC = &domain.TUICOptions{CongestionControl: n.CongestionControl, UDPRelayMode: n.UDPRelayMode, Network: tuicNetwork,
			UDPOverStream: n.UDPOverStream, ZeroRTTHandshake: n.ZeroRTTHandshake, Heartbeat: n.Heartbeat, InitialPacketSize: n.InitialPacketSize, DisablePathMTUDiscovery: n.DisablePathMTUDiscovery}
	}
	if n.Type == "hysteria" {
		var obfs string
		if len(n.Obfs) > 0 && string(n.Obfs) != "null" {
			if err := json.Unmarshal(n.Obfs, &obfs); err != nil {
				return candidate{}, ErrInput
			}
		}
		var networks []string
		if len(n.Network) > 0 {
			if err := json.Unmarshal(n.Network, &networks); err != nil {
				var single string
				if json.Unmarshal(n.Network, &single) != nil {
					return candidate{}, ErrInput
				}
				networks = []string{single}
			}
		}
		h := &domain.HysteriaOptions{UpMbps: n.UpMbps, DownMbps: n.DownMbps, Obfs: obfs, Network: networks, ServerPorts: append([]string(nil), n.ServerPorts...)}
		if n.HopInterval != "" {
			d, err := time.ParseDuration(n.HopInterval)
			if err != nil || d%time.Second != 0 {
				return candidate{}, ErrInput
			}
			h.HopIntervalSeconds = int(d / time.Second)
		}
		c.Hysteria = h
	} else if n.Obfs != nil || n.UpMbps != 0 || n.DownMbps != 0 || len(n.ServerPorts) > 0 || n.HopInterval != "" || (n.Type == "hysteria2" && (n.InitialPacketSize != 0 || n.DisablePathMTUDiscovery || n.BBRProfile != "")) {
		h := &domain.Hysteria2Options{BBRProfile: n.BBRProfile, InitialPacketSize: n.InitialPacketSize, DisablePathMTUDiscovery: n.DisablePathMTUDiscovery, UpMbps: n.UpMbps, DownMbps: n.DownMbps, ServerPorts: append([]string(nil), n.ServerPorts...)}
		if n.Obfs != nil {
			var obfs struct {
				Type          string `json:"type"`
				Password      string `json:"password"`
				MinPacketSize int    `json:"min_packet_size"`
				MaxPacketSize int    `json:"max_packet_size"`
			}
			if strictDecode(n.Obfs, &obfs) != nil {
				return candidate{}, ErrInput
			}
			h.Obfs = &domain.ObfuscationOptions{Type: obfs.Type, Password: obfs.Password, MinPacketSize: obfs.MinPacketSize, MaxPacketSize: obfs.MaxPacketSize}
		}
		for i, p := range h.ServerPorts {
			parts := strings.Split(p, ":")
			if len(parts) == 2 && parts[0] == parts[1] {
				h.ServerPorts[i] = parts[0]
			}
		}
		if n.HopInterval != "" {
			d, err := time.ParseDuration(n.HopInterval)
			if err != nil || d%time.Second != 0 {
				return candidate{}, ErrInput
			}
			h.HopIntervalSeconds = int(d / time.Second)
		}
		c.Hysteria2 = h
		if c.Port == 0 && len(h.ServerPorts) > 0 {
			v := strings.Split(h.ServerPorts[0], ":")[0]
			c.Port, _ = strconv.Atoi(v)
		}
	}
	if n.Type != "socks" && n.Type != "http" && n.Type != "shadowsocks" && n.Type != "vless" && n.Type != "trojan" && n.Type != "vmess" && n.Type != "hysteria" && n.Type != "hysteria2" && n.Type != "anytls" && n.Type != "tuic" && n.Type != "naive" {
		return candidate{}, ErrInput
	}
	if n.AlterID != nil && (*n.AlterID != 0 || n.Type != "vmess") || n.Type != "vmess" && n.Security != "" {
		return candidate{}, ErrInput
	}
	c.VMessSecurity = n.Security
	if n.Version != "" {
		if n.Type != "socks" {
			return candidate{}, ErrInput
		}
		switch n.Version {
		case "5":
		case "4", "4a":
			c.Protocol = "socks" + n.Version
		default:
			return candidate{}, ErrInput
		}
	}
	if n.Plugin != "" || n.PluginOpts != "" {
		if n.Type != "shadowsocks" || n.Plugin != "obfs-local" || n.PluginOpts == "" {
			return candidate{}, ErrInput
		}
		options := map[string]string{}
		for _, part := range strings.Split(n.PluginOpts, ";") {
			key, value, ok := strings.Cut(part, "=")
			if !ok || value == "" || (key != "obfs" && key != "obfs-host") || options[key] != "" {
				return candidate{}, ErrInput
			}
			options[key] = value
		}
		if options["obfs"] != "http" {
			return candidate{}, ErrInput
		}
		c.ShadowsocksPlugin = &domain.ShadowsocksPluginOptions{Type: "obfs-local", Mode: "http", Host: options["obfs-host"]}
	}
	if n.TLS != nil {
		c.TLS = &domain.TLSOptions{
			Enabled:               n.TLS.Enabled,
			ServerName:            n.TLS.ServerName,
			ALPN:                  n.TLS.ALPN,
			Fragment:              n.TLS.Fragment,
			FragmentFallbackDelay: n.TLS.FragmentFallbackDelay,
			RecordFragment:        n.TLS.RecordFragment,
			KernelTX:              n.TLS.KernelTX,
			KernelRX:              n.TLS.KernelRX,
			Spoof:                 n.TLS.Spoof,
			SpoofMethod:           n.TLS.SpoofMethod,
		}
		if ech := n.TLS.ECH; ech != nil {
			text := strings.TrimSpace(strings.Join(ech.Config, "\n"))
			block, rest := pem.Decode([]byte(text))
			if !ech.Enabled || !strings.HasPrefix(text, "-----BEGIN ECH CONFIGS-----") ||
				strings.Count(text, "-----BEGIN ") != 1 || block == nil || block.Type != "ECH CONFIGS" ||
				len(block.Headers) != 0 || len(bytes.TrimSpace(rest)) != 0 {
				return candidate{}, ErrInput
			}
			c.TLS.ECHConfig = base64.StdEncoding.EncodeToString(block.Bytes)
		}

		if n.TLS.UTLS != nil {
			if n.Type == "hysteria2" || n.Type == "anytls" || n.Type == "tuic" {
				return candidate{}, ErrInput
			}
			if !n.TLS.UTLS.Enabled {
				return candidate{}, ErrInput
			}
			c.TLS.Fingerprint = n.TLS.UTLS.Fingerprint
		}
		if n.TLS.Reality != nil {
			if !n.TLS.Reality.Enabled {
				return candidate{}, ErrInput
			}
			c.TLS.Reality = &domain.RealityOptions{PublicKey: n.TLS.Reality.PublicKey, ShortID: n.TLS.Reality.ShortID}
		}
	}
	if n.Transport != nil {
		var host string
		var httpHosts []string
		if len(n.Transport.Host) > 0 {
			if n.Transport.Type == "http" {
				var hosts []string
				if err := json.Unmarshal(n.Transport.Host, &hosts); err == nil {
					if len(hosts) == 1 {
						host = hosts[0]
					} else {
						httpHosts = hosts
					}
				} else if err := json.Unmarshal(n.Transport.Host, &host); err != nil {
					return candidate{}, ErrInput
				}
			} else if err := json.Unmarshal(n.Transport.Host, &host); err != nil {
				return candidate{}, ErrInput
			}
		}
		c.Transport = &domain.TransportOptions{Type: n.Transport.Type, Path: n.Transport.Path, Host: host, HTTPHosts: httpHosts, HTTPMethod: n.Transport.HTTPMethod, ServiceName: n.Transport.ServiceName, MaxEarlyData: n.Transport.MaxEarlyData, EarlyDataHeaderName: n.Transport.EarlyDataHeaderName}
		if n.Transport.IdleTimeout != "" || n.Transport.PingTimeout != "" || n.Transport.PermitWithoutStream {
			parseSeconds := func(raw string) (int, error) {
				if raw == "" {
					return 0, nil
				}
				d, err := time.ParseDuration(raw)
				if err != nil || d <= 0 || d%time.Second != 0 {
					return 0, ErrInput
				}
				return int(d / time.Second), nil
			}
			idleSec, err := parseSeconds(n.Transport.IdleTimeout)
			if err != nil {
				return candidate{}, err
			}
			pingSec, err := parseSeconds(n.Transport.PingTimeout)
			if err != nil {
				return candidate{}, err
			}
			switch n.Transport.Type {
			case "http":
				if n.Transport.PermitWithoutStream {
					return candidate{}, ErrInput
				}
				c.Transport.HTTPIdleTimeoutSeconds = idleSec
				c.Transport.HTTPPingTimeoutSeconds = pingSec
			case "grpc":
				if idleSec == 0 {
					return candidate{}, ErrInput
				}
				c.Transport.GRPCKeepalive = &domain.GRPCKeepaliveOptions{
					IdleSeconds:         idleSec,
					TimeoutSeconds:      pingSec,
					PermitWithoutStream: n.Transport.PermitWithoutStream,
				}
			default:
				return candidate{}, ErrInput
			}
		}
		if err := importTransportHeaders(c.Transport, n.Transport.Headers); err != nil {
			return candidate{}, err
		}
	}
	return candidate{Name: n.Tag, Connection: c}, nil
}

func fromSingBoxOpenVPNEndpoint(raw []byte) (candidate, error) {
	if err := validateJSON(raw); err != nil {
		return candidate{}, ErrInput
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return candidate{}, ErrInput
	}
	var meta struct {
		Type     string `json:"type"`
		Tag      string `json:"tag"`
		Server   string `json:"server"`
		Port     int    `json:"server_port"`
		Username string `json:"username"`
		Password string `json:"password"`
		Servers  []struct {
			Server  string `json:"server"`
			Port    int    `json:"server_port"`
			Network string `json:"network"`
		} `json:"servers"`
	}
	if rejectAliasedJSONFields(raw, reflect.TypeOf(meta)) != nil || json.Unmarshal(raw, &meta) != nil || meta.Type != "openvpn-client" || meta.Tag == "" {
		return candidate{}, ErrInput
	}
	if (meta.Username == "") != (meta.Password == "") {
		return candidate{}, ErrInput
	}
	connection := domain.Connection{Protocol: "openvpn", Host: meta.Server, Port: meta.Port, Username: meta.Username, Password: meta.Password}
	var alternate []domain.OpenVPNRemote
	var firstNetwork string
	if serverData, ok := fields["servers"]; ok {
		_, hasServer := fields["server"]
		_, hasPort := fields["server_port"]
		if hasServer || hasPort {
			return candidate{}, ErrInput
		}
		var servers []struct {
			Server  string `json:"server"`
			Port    int    `json:"server_port"`
			Network string `json:"network"`
		}
		if strictDecode(serverData, &servers) != nil || len(servers) == 0 {
			return candidate{}, ErrInput
		}
		first := servers[0]
		connection.Host, connection.Port = first.Server, first.Port
		firstNetwork = first.Network
		alternate = make([]domain.OpenVPNRemote, 0, len(servers)-1)
		for _, server := range servers[1:] {
			alternate = append(alternate, domain.OpenVPNRemote{Server: server.Server, ServerPort: server.Port, Network: server.Network})
		}
	}
	for _, key := range []string{"type", "tag", "server", "server_port", "username", "password", "servers"} {
		delete(fields, key)
	}
	optionsJSON, err := singBoxCamelCase(fields)
	if err != nil {
		return candidate{}, ErrInput
	}
	var options domain.OpenVPNClientOptions
	if len(optionsJSON) > 2 && strictDecode(optionsJSON, &options) != nil {
		return candidate{}, ErrInput
	}
	if firstNetwork != "" {
		if options.Network != "" && options.Network != firstNetwork {
			return candidate{}, ErrInput
		}
		options.Network = firstNetwork
	}
	if len(alternate) > 0 {
		options.Servers = alternate
	}
	return candidate{Name: meta.Tag, Connection: connection, OpenVPN: &options}, nil
}

func singBoxCamelCase(value map[string]json.RawMessage) ([]byte, error) {
	converted := make(map[string]json.RawMessage, len(value))
	for key, item := range value {
		parts := strings.Split(key, "_")
		var builder strings.Builder
		builder.WriteString(parts[0])
		for _, part := range parts[1:] {
			if part == "" {
				return nil, ErrInput
			}
			builder.WriteString(strings.ToUpper(part[:1]))
			builder.WriteString(part[1:])
		}
		name := builder.String()
		if _, exists := converted[name]; exists {
			return nil, ErrInput
		}
		trimmed := bytes.TrimSpace(item)
		if len(trimmed) > 0 && trimmed[0] == '{' {
			var nested map[string]json.RawMessage
			if json.Unmarshal(trimmed, &nested) != nil {
				return nil, ErrInput
			}
			var err error
			item, err = singBoxCamelCase(nested)
			if err != nil {
				return nil, err
			}
		} else if len(trimmed) > 0 && trimmed[0] == '[' {
			var values []json.RawMessage
			if json.Unmarshal(trimmed, &values) != nil {
				return nil, ErrInput
			}
			for i, value := range values {
				object := bytes.TrimSpace(value)
				if len(object) > 0 && object[0] == '{' {
					var nested map[string]json.RawMessage
					if json.Unmarshal(object, &nested) != nil {
						return nil, ErrInput
					}
					converted, err := singBoxCamelCase(nested)
					if err != nil {
						return nil, err
					}
					values[i] = converted
				}
			}
			var err error
			item, err = json.Marshal(values)
			if err != nil {
				return nil, err
			}
		}
		converted[name] = item
	}
	return json.Marshal(converted)
}

func attachOpenVPNDNS(raw json.RawMessage, endpoints []candidate) error {
	if len(raw) == 0 {
		return nil
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		return err
	}
	var final string
	if value := root["final"]; len(value) > 0 && json.Unmarshal(value, &final) != nil {
		return ErrInput
	}
	var rows []json.RawMessage
	if value := root["servers"]; len(value) > 0 && json.Unmarshal(value, &rows) != nil {
		return ErrInput
	}
	byTag := make(map[string]int, len(endpoints))
	for i, endpoint := range endpoints {
		byTag[endpoint.Name] = i
	}
	seen := map[string]bool{}
	for _, row := range rows {
		var kind struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(row, &kind) != nil {
			return ErrInput
		}
		if kind.Type != "openvpn" {
			continue
		}
		var server struct {
			Type                   string `json:"type"`
			Tag                    string `json:"tag"`
			Endpoint               string `json:"endpoint"`
			AcceptDefaultResolvers *bool  `json:"accept_default_resolvers"`
			AcceptSearchDomain     *bool  `json:"accept_search_domain"`
		}
		if strictDecode(row, &server) != nil {
			return ErrInput
		}
		index, ok := byTag[server.Endpoint]
		if !ok || server.Tag == "" || seen[server.Endpoint] {
			return ErrInput
		}
		seen[server.Endpoint] = true
		endpoints[index].OpenVPNDNS = &domain.OpenVPNDNSOptions{Enabled: true, UseAsDefault: final == server.Tag, AcceptDefaultResolvers: server.AcceptDefaultResolvers, AcceptSearchDomain: server.AcceptSearchDomain}
	}
	return nil
}

func importTransportHeaders(t *domain.TransportOptions, headers map[string]string) error {
	seen := map[string]bool{}
	for key, value := range headers {
		lower := strings.ToLower(key)
		if seen[lower] {
			return ErrInput
		}
		seen[lower] = true
		if lower == "host" {
			if t.Host != "" {
				return ErrInput
			}
			t.Host = value
			continue
		}
		if t.Headers == nil {
			t.Headers = map[string]string{}
		}
		t.Headers[key] = value
	}
	return nil
}

func mihomoMbps(raw json.RawMessage) (int, error) {
	if len(raw) == 0 {
		return 0, nil
	}
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return n, nil
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return 0, ErrInput
	}
	text = strings.TrimSpace(text)
	text = strings.TrimSpace(strings.TrimSuffix(text, "Mbps"))
	n, err := strconv.Atoi(text)
	if err != nil {
		return 0, ErrInput
	}
	return n, nil
}

func singBoxTUICNetwork(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var networks []string
	if err := json.Unmarshal(raw, &networks); err != nil {
		var name string
		if err := json.Unmarshal(raw, &name); err != nil {
			return "", ErrInput
		}
		networks = []string{name}
	}
	var tcp, udp bool
	for _, name := range networks {
		switch name {
		case "tcp":
			tcp = true
		case "udp":
			udp = true
		default:
			return "", ErrInput
		}
	}
	if tcp == udp {
		return "", nil
	}
	if tcp {
		return "tcp", nil
	}
	return "udp", nil
}
