package importer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"routeweaver/internal/domain"
)

func hasXrayOutbound(data json.RawMessage) bool {
	var outbounds []map[string]json.RawMessage
	if json.Unmarshal(data, &outbounds) != nil {
		return false
	}
	for _, outbound := range outbounds {
		if _, ok := outbound["protocol"]; ok {
			return true
		}
	}
	return false
}

func xraySourceConnectionProtocol(protocol string) bool {
	switch protocol {
	case "http", "socks", "shadowsocks", "vless", "vmess", "trojan", "masque":
		return true
	default:
		return false
	}
}

// Xray node subscriptions contain independent client documents. Only extract
// single-hop configurations whose settings this importer can represent.
func parseXrayNodes(data []byte) ([]candidate, []Diagnostic, error) {
	if err := validateJSON(data); err != nil {
		return nil, nil, err
	}
	var rows []json.RawMessage
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		rows = []json.RawMessage{data}
	} else if err := json.Unmarshal(data, &rows); err != nil || len(rows) == 0 || len(rows) > 256 {
		return nil, nil, ErrInput
	}
	nodes := make([]candidate, 0, len(rows))
	warnings := []Diagnostic{}
	var firstErr error
	for i, row := range rows {
		node, err := parseXrayNode(row)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%w: Xray node %d: %v", ErrInput, i+1, err)
			}
			warnings = append(warnings, Diagnostic{Code: "skipped-node", Index: i + 1, Message: fmt.Sprintf("skipped invalid Xray node %d", i+1)})
			continue
		}
		nodes = append(nodes, node)
	}
	if len(nodes) == 0 && firstErr != nil {
		return nil, nil, firstErr
	}
	return nodes, warnings, nil
}

func isXrayFullConfig(data []byte) bool {
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) || validateJSON(data) != nil {
		return false
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(data, &root) != nil {
		return false
	}
	var rows []json.RawMessage
	if json.Unmarshal(root["outbounds"], &rows) != nil || len(rows) == 0 {
		return false
	}
	if len(rows) != 1 {
		return true
	}
	if _, err := parseXrayNode(data); err == nil {
		return false
	}
	for key := range root {
		if key != "outbounds" && key != "remarks" {
			return true
		}
	}
	var meta struct {
		Protocol string `json:"protocol"`
	}
	if rejectAliasedJSONFields(rows[0], reflect.TypeOf(meta)) != nil || json.Unmarshal(rows[0], &meta) != nil {
		return true
	}
	return !xraySourceConnectionProtocol(meta.Protocol)
}

func parseXrayConfig(data []byte) ([]candidate, []Diagnostic, error) {
	if err := validateJSON(data); err != nil {
		return nil, nil, err
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(data, &root) != nil {
		return nil, nil, ErrInput
	}
	var rows []json.RawMessage
	if json.Unmarshal(root["outbounds"], &rows) != nil || rows == nil || len(rows) == 0 || len(rows) > 10000 {
		return nil, nil, ErrInput
	}
	warnings := []Diagnostic{}
	sections := nativeConfigSections(root, "outbounds", "xray")
	for key := range root {
		if key != "outbounds" && key != "remarks" {
			warnings = append(warnings, Diagnostic{Code: "connection-extraction", Message: "Only connection options are imported; full-configuration settings are not migrated.", Sections: sections})
			break
		}
	}
	nodes := make([]candidate, 0, len(rows))
	var firstErr error
	recordErr := func(index int, err error) {
		if firstErr == nil {
			firstErr = err
		}
		warnings = append(warnings, Diagnostic{Code: "skipped-node", Index: index, Message: fmt.Sprintf("skipped invalid Xray outbound %d", index)})
	}
	for i, row := range rows {
		var meta struct {
			Tag      string `json:"tag"`
			Protocol string `json:"protocol"`
		}
		if rejectAliasedJSONFields(row, reflect.TypeOf(meta)) != nil || json.Unmarshal(row, &meta) != nil {
			recordErr(i+1, ErrInput)
			continue
		}
		if !xraySourceConnectionProtocol(meta.Protocol) {
			warnings = append(warnings, Diagnostic{Code: "non-connection-xray-outbound", Index: i + 1, Message: "An Xray direct, block or unsupported outbound was not imported as a connection option."})
			continue
		}
		outbounds, err := expandXrayUserOutbound(row)
		if err != nil {
			recordErr(i+1, fmt.Errorf("%w: Xray outbound %d: %v", ErrInput, i+1, err))
			continue
		}
		if len(nodes)+len(outbounds) > 10000 {
			return nil, nil, ErrInput
		}
		for alternativeIndex, outbound := range outbounds {
			wrapped, err := json.Marshal(struct {
				Remarks   string            `json:"remarks,omitempty"`
				Outbounds []json.RawMessage `json:"outbounds"`
			}{Remarks: meta.Tag, Outbounds: []json.RawMessage{outbound}})
			if err != nil {
				recordErr(i+1, ErrInput)
				continue
			}
			node, err := parseXrayNode(wrapped)
			if err != nil {
				recordErr(i+1, fmt.Errorf("%w: Xray outbound %d: %v", ErrInput, i+1, err))
				continue
			}
			if len(outbounds) > 1 {
				prefix := meta.Tag
				if prefix == "" {
					prefix = meta.Protocol
				}
				node.Name = fmt.Sprintf("%s · %s:%d (%d)", prefix, node.Connection.Host, node.Connection.Port, alternativeIndex+1)
			}
			nodes = append(nodes, node)
		}
	}
	if len(nodes) == 0 && firstErr != nil {
		return nil, nil, firstErr
	}
	return nodes, warnings, nil
}

// expandXrayUserOutbound turns supported Xray server and account alternatives
// into independent connection nodes. A single connection is left untouched so
// its original tag and identity behavior remain stable.
func expandXrayUserOutbound(raw json.RawMessage) ([]json.RawMessage, error) {
	var outbound map[string]json.RawMessage
	if err := json.Unmarshal(raw, &outbound); err != nil {
		return nil, ErrInput
	}
	var protocol string
	if err := json.Unmarshal(outbound["protocol"], &protocol); err != nil {
		return nil, ErrInput
	}
	serverField := ""
	switch protocol {
	case "vless", "vmess":
		serverField = "vnext"
	case "trojan", "shadowsocks", "http", "socks":
		serverField = "servers"
	default:
		return []json.RawMessage{raw}, nil
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(outbound["settings"], &settings); err != nil {
		return nil, ErrInput
	}
	servers, hasServers := settings[serverField]
	if !hasServers {
		return []json.RawMessage{raw}, nil
	}
	var alternatives []json.RawMessage
	if err := json.Unmarshal(servers, &alternatives); err != nil || len(alternatives) == 0 {
		return nil, ErrInput
	}
	result := make([]json.RawMessage, 0, len(alternatives))
	for _, alternative := range alternatives {
		var server map[string]json.RawMessage
		if err := json.Unmarshal(alternative, &server); err != nil {
			return nil, ErrInput
		}
		users := []json.RawMessage{nil}
		if usersRaw, hasUsers := server["users"]; hasUsers {
			var configured []json.RawMessage
			if err := json.Unmarshal(usersRaw, &configured); err != nil {
				return nil, ErrInput
			}
			if len(configured) > 0 {
				users = configured
			} else if serverField == "vnext" {
				return nil, ErrInput
			}
		} else if serverField == "vnext" {
			return nil, ErrInput
		}
		for _, user := range users {
			serverCopy := make(map[string]json.RawMessage, len(server))
			for key, value := range server {
				serverCopy[key] = value
			}
			if user != nil {
				encodedUsers, err := json.Marshal([]json.RawMessage{user})
				if err != nil {
					return nil, ErrInput
				}
				serverCopy["users"] = encodedUsers
			}
			settingsCopy := make(map[string]json.RawMessage, len(settings))
			for key, value := range settings {
				settingsCopy[key] = value
			}
			serverEncoded, err := json.Marshal(serverCopy)
			if err != nil {
				return nil, ErrInput
			}
			settingsCopy[serverField], err = json.Marshal([]json.RawMessage{serverEncoded})
			if err != nil {
				return nil, ErrInput
			}
			outboundCopy := make(map[string]json.RawMessage, len(outbound))
			for key, value := range outbound {
				outboundCopy[key] = value
			}
			outboundCopy["settings"], err = json.Marshal(settingsCopy)
			if err != nil {
				return nil, ErrInput
			}
			encoded, err := json.Marshal(outboundCopy)
			if err != nil {
				return nil, ErrInput
			}
			result = append(result, encoded)
			if len(result) > 10000 {
				return nil, ErrInput
			}
		}
	}
	if len(result) == 1 {
		return []json.RawMessage{raw}, nil
	}
	return result, nil
}

func parseXrayNode(data []byte) (candidate, error) {
	var config struct {
		Remarks string `json:"remarks"`
		Log     struct {
			Level string `json:"loglevel"`
		} `json:"log"`
		Inbounds []struct {
			Listen   string `json:"listen"`
			Port     int    `json:"port"`
			Protocol string `json:"protocol"`
			Settings struct {
				Auth string `json:"auth"`
				UDP  bool   `json:"udp"`
			} `json:"settings"`
		} `json:"inbounds"`
		Outbounds []struct {
			Tag      string          `json:"tag"`
			Protocol string          `json:"protocol"`
			Settings json.RawMessage `json:"settings"`
			Stream   json.RawMessage `json:"streamSettings"`
		} `json:"outbounds"`
	}
	if err := strictDecode(data, &config); err != nil || len(config.Outbounds) != 1 || len(config.Inbounds) > 1 {
		return candidate{}, ErrInput
	}
	if len(config.Inbounds) == 1 {
		in := config.Inbounds[0]
		if in.Protocol != "socks" || in.Listen != "127.0.0.1" || in.Port < 1 || in.Port > 65535 || (in.Settings.Auth != "" && in.Settings.Auth != "noauth") {
			return candidate{}, ErrInput
		}
	}
	out := config.Outbounds[0]
	c := domain.Connection{Protocol: out.Protocol}
	switch out.Protocol {
	case "http", "socks", "shadowsocks":
		if err := parseXrayProxyServer(out.Settings, &c); err != nil {
			return candidate{}, err
		}
	case "vless", "vmess", "trojan":
		if err := parseXrayUserServer(out.Settings, &c); err != nil {
			return candidate{}, err
		}
	case "masque":
		if err := parseXrayMasqueServer(out.Settings, &c); err != nil {
			return candidate{}, err
		}
	default:
		return candidate{}, ErrInput
	}
	if len(out.Stream) != 0 {
		if c.Protocol == "socks" || c.Protocol == "shadowsocks" {
			return candidate{}, ErrInput
		}
		if err := parseXrayNodeStream(out.Stream, &c); err != nil {
			return candidate{}, err
		}
	}
	if c.Protocol == "shadowsocks" {
		switch method := strings.ToLower(c.Method); method {
		case "aead_aes_128_gcm":
			c.Method = "aes-128-gcm"
		case "aead_aes_256_gcm":
			c.Method = "aes-256-gcm"
		case "chacha20-poly1305", "aead_chacha20_poly1305":
			c.Method = "chacha20-ietf-poly1305"
		case "aes-128-gcm", "aes-256-gcm", "chacha20-ietf-poly1305":
			c.Method = method
		}
	}
	return candidate{Name: config.Remarks, Connection: c}, nil
}

func parseXrayProxyServer(data json.RawMessage, c *domain.Connection) error {
	var settings struct {
		Address  string `json:"address"`
		Port     int    `json:"port"`
		User     string `json:"user"`
		Pass     string `json:"pass"`
		Method   string `json:"method"`
		Password string `json:"password"`
		Servers  []struct {
			Address  string `json:"address"`
			Port     int    `json:"port"`
			Method   string `json:"method"`
			Password string `json:"password"`
			Users    []struct {
				User string `json:"user"`
				Pass string `json:"pass"`
			} `json:"users"`
		} `json:"servers"`
	}
	if err := strictDecode(data, &settings); err != nil {
		return ErrInput
	}
	if settings.Address != "" || settings.Port != 0 || settings.User != "" || settings.Pass != "" ||
		settings.Method != "" || settings.Password != "" {
		if len(settings.Servers) != 0 || settings.Address == "" {
			return ErrInput
		}
		switch c.Protocol {
		case "shadowsocks":
			if settings.User != "" || settings.Pass != "" {
				return ErrInput
			}
			c.Method, c.Password = settings.Method, settings.Password
		case "http", "socks":
			if settings.Method != "" || settings.Password != "" || (settings.User == "") != (settings.Pass == "") {
				return ErrInput
			}
			c.Username, c.Password = settings.User, settings.Pass
		}
		c.Host, c.Port = settings.Address, settings.Port
		return nil
	}
	if len(settings.Servers) != 1 {
		return ErrInput
	}
	server := settings.Servers[0]
	c.Host, c.Port = server.Address, server.Port
	switch c.Protocol {
	case "shadowsocks":
		if len(server.Users) != 0 {
			return ErrInput
		}
		c.Method, c.Password = server.Method, server.Password
	default:
		if len(server.Users) > 1 || server.Method != "" || server.Password != "" {
			return ErrInput
		}
		if len(server.Users) == 1 {
			c.Username, c.Password = server.Users[0].User, server.Users[0].Pass
			if c.Username == "" || c.Password == "" {
				return ErrInput
			}
		}
	}
	return nil
}

func parseXrayUserServer(data json.RawMessage, c *domain.Connection) error {
	switch c.Protocol {
	case "vless":
		type account struct {
			ID         string `json:"id"`
			Encryption string `json:"encryption"`
			Flow       string `json:"flow"`
		}
		var settings struct {
			Address string `json:"address"`
			Port    int    `json:"port"`
			account
			Vnext []struct {
				Address string    `json:"address"`
				Port    int       `json:"port"`
				Users   []account `json:"users"`
			} `json:"vnext"`
		}
		if strictDecode(data, &settings) != nil {
			return ErrInput
		}
		address, port, user := settings.Address, settings.Port, settings.account
		if settings.Vnext != nil {
			if address != "" || port != 0 || (user != account{}) || len(settings.Vnext) != 1 || len(settings.Vnext[0].Users) != 1 {
				return ErrInput
			}
			server := settings.Vnext[0]
			address, port, user = server.Address, server.Port, server.Users[0]
		}
		if user.Encryption != "none" {
			return ErrInput
		}
		c.Host, c.Port, c.UUID, c.Flow = address, port, user.ID, user.Flow
	case "trojan":
		type server struct {
			Address  string `json:"address"`
			Port     int    `json:"port"`
			Password string `json:"password"`
		}
		var settings struct {
			server
			Servers []server `json:"servers"`
		}
		if strictDecode(data, &settings) != nil {
			return ErrInput
		}
		node := settings.server
		if settings.Servers != nil {
			if (node != server{}) || len(settings.Servers) != 1 {
				return ErrInput
			}
			node = settings.Servers[0]
		}
		c.Host, c.Port, c.Password = node.Address, node.Port, node.Password
	case "vmess":
		var settings struct {
			Servers []struct {
				Address string `json:"address"`
				Port    int    `json:"port"`
				Users   []struct {
					ID       string `json:"id"`
					Security string `json:"security"`
				} `json:"users"`
			} `json:"vnext"`
		}
		if strictDecode(data, &settings) != nil || len(settings.Servers) != 1 || len(settings.Servers[0].Users) != 1 {
			return ErrInput
		}
		server, user := settings.Servers[0], settings.Servers[0].Users[0]
		c.Host, c.Port, c.UUID, c.VMessSecurity = server.Address, server.Port, user.ID, user.Security
	}
	return nil
}

func parseXrayMasqueServer(data json.RawMessage, c *domain.Connection) error {
	var settings struct {
		Address   string   `json:"address"`
		Port      int      `json:"port"`
		RemoteDNS []string `json:"remoteDNS"`
	}
	if strictDecode(data, &settings) != nil || settings.Address == "" || settings.Port == 0 {
		return ErrInput
	}
	c.Host, c.Port = settings.Address, settings.Port
	c.Masque = &domain.MasqueOptions{RemoteDNS: settings.RemoteDNS}
	return nil
}

type xrayWebTransport struct {
	Path    string            `json:"path"`
	Host    string            `json:"host"`
	Headers map[string]string `json:"headers"`
}

type xrayTCPTransport struct {
	Header struct {
		Type    string `json:"type"`
		Request struct {
			Path    []string            `json:"path"`
			Method  string              `json:"method"`
			Headers map[string][]string `json:"headers"`
		} `json:"request"`
	} `json:"header"`
}

type xrayXHTTPTransport struct {
	Path               string                     `json:"path"`
	Host               string                     `json:"host"`
	Mode               string                     `json:"mode"`
	Multiplex          map[string]json.RawMessage `json:"xmux"`
	Padding            json.RawMessage            `json:"xPaddingBytes"`
	UplinkHTTPMethod   string                     `json:"uplinkHTTPMethod"`
	Headers            map[string]string          `json:"headers"`
	PaddingObfsMode    bool                       `json:"xPaddingObfsMode"`
	PaddingKey         string                     `json:"xPaddingKey"`
	PaddingHeader      string                     `json:"xPaddingHeader"`
	PaddingPlacement   string                     `json:"xPaddingPlacement"`
	PaddingMethod      string                     `json:"xPaddingMethod"`
	ServerMaxHeader    int                        `json:"serverMaxHeaderBytes"`
	SessionIDPlacement string                     `json:"sessionIDPlacement"`
	SessionIDKey       string                     `json:"sessionIDKey"`
	SessionIDTable     string                     `json:"sessionIDTable"`
	SessionIDLength    json.RawMessage            `json:"sessionIDLength"`
	SeqPlacement       string                     `json:"seqPlacement"`
	SeqKey             string                     `json:"seqKey"`
	UplinkPlacement    string                     `json:"uplinkDataPlacement"`
	UplinkKey          string                     `json:"uplinkDataKey"`
	UplinkChunkSize    int                        `json:"uplinkChunkSize"`
	MaxEachPostBytes   json.RawMessage            `json:"scMaxEachPostBytes"`
	MinPostsInterval   json.RawMessage            `json:"scMinPostsIntervalMs"`
	StreamUpSeconds    json.RawMessage            `json:"scStreamUpServerSecs"`
	MaxBufferedPosts   int                        `json:"scMaxBufferedPosts"`
	NoGRPCHeader       bool                       `json:"noGRPCHeader"`
	NoSSEHeader        bool                       `json:"noSSEHeader"`
}

func parseXrayXHTTPRange(raw json.RawMessage) (*domain.XHTTPRange, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var value domain.XHTTPRange
	if raw[0] == '{' {
		if err := strictDecode(raw, &value); err != nil {
			return nil, err
		}
		return &value, nil
	}
	var encoded string
	if json.Unmarshal(raw, &encoded) == nil {
		return parseXHTTPRangeShareValue(encoded)
	}
	var integer int
	if err := json.Unmarshal(raw, &integer); err != nil {
		return nil, ErrInput
	}
	return &domain.XHTTPRange{From: integer, To: integer}, nil
}

func parseXrayNodeStream(data json.RawMessage, c *domain.Connection) error {
	var stream struct {
		Network     string                   `json:"network"`
		Security    string                   `json:"security"`
		FinalMask   *domain.FinalMaskOptions `json:"finalmask"`
		Raw         *xrayTCPTransport        `json:"rawSettings"`
		TCP         *xrayTCPTransport        `json:"tcpSettings"`
		WebSocket   *xrayWebTransport        `json:"wsSettings"`
		HTTPUpgrade *xrayWebTransport        `json:"httpupgradeSettings"`

		MKCP *struct {
			MTU              int  `json:"mtu"`
			TTI              int  `json:"tti"`
			Uplink           *int `json:"uplinkCapacity"`
			Downlink         *int `json:"downlinkCapacity"`
			CwndMultiplier   int  `json:"cwndMultiplier"`
			MaxSendingWindow int  `json:"maxSendingWindow"`
		} `json:"kcpSettings"`
		XHTTP     *xrayXHTTPTransport `json:"xhttpSettings"`
		SplitHTTP *xrayXHTTPTransport `json:"splithttpSettings"`
		GRPC      *struct {
			ServiceName         string `json:"serviceName"`
			Authority           string `json:"authority"`
			MultiMode           bool   `json:"multiMode"`
			IdleSeconds         int    `json:"idle_timeout"`
			TimeoutSeconds      int    `json:"health_check_timeout"`
			PermitWithoutStream bool   `json:"permit_without_stream"`
		} `json:"grpcSettings"`
		Reality *struct {
			ServerName  string   `json:"serverName"`
			Fingerprint string   `json:"fingerprint"`
			ALPN        []string `json:"alpn"`
			Password    string   `json:"password"`
			PublicKey   string   `json:"publicKey"`
			ShortID     string   `json:"shortId"`
		} `json:"realitySettings"`
		TLS *struct {
			ServerName  string   `json:"serverName"`
			Fingerprint string   `json:"fingerprint"`
			ALPN        []string `json:"alpn"`
			ECH         string   `json:"echConfigList"`
		} `json:"tlsSettings"`
		MASQUE *struct {
			User    string            `json:"user"`
			Pass    string            `json:"pass"`
			Host    string            `json:"host"`
			Path    string            `json:"path"`
			Headers map[string]string `json:"headers"`
		} `json:"masqueSettings"`
	}
	if strictDecode(data, &stream) != nil {
		return ErrInput
	}
	if stream.Network == "" {
		stream.Network = "tcp"
	}
	if stream.Security == "" {
		stream.Security = "none"
	}
	if stream.Network == "splithttp" {
		stream.Network = "xhttp"
	}
	if (stream.Network == "masque") != (stream.MASQUE != nil) || stream.Network == "masque" && (c.Protocol != "masque" || stream.Security != "tls") || c.Protocol == "masque" && stream.Network != "masque" {
		return ErrInput
	}
	if stream.XHTTP != nil && stream.SplitHTTP != nil {
		return ErrInput
	}
	if stream.XHTTP == nil {
		stream.XHTTP = stream.SplitHTTP
	}
	if stream.Raw != nil && stream.Network != "raw" && stream.Network != "tcp" ||
		stream.TCP != nil && (stream.Raw != nil || stream.Network != "raw" && stream.Network != "tcp") ||
		(stream.Network == "ws") != (stream.WebSocket != nil) ||
		(stream.Network == "httpupgrade") != (stream.HTTPUpgrade != nil) ||
		(stream.Network == "grpc") != (stream.GRPC != nil) ||
		(stream.Network == "xhttp") != (stream.XHTTP != nil) ||
		(stream.Network == "mkcp") != (stream.MKCP != nil) ||
		stream.TLS != nil && stream.Security != "tls" ||
		(stream.Security == "reality") != (stream.Reality != nil) {
		return ErrInput
	}
	var web *xrayWebTransport
	switch stream.Network {
	case "raw", "tcp":
		raw := stream.Raw
		if raw == nil {
			raw = stream.TCP
		}
		if raw != nil {
			header := raw.Header
			if c.Protocol == "http" || header.Type != "http" || len(header.Request.Path) > 1 {
				return ErrInput
			}
			c.Transport = &domain.TransportOptions{
				Type: "tcp", TCPHTTPHeader: true, TCPHTTPMethod: header.Request.Method,
				TCPHTTPRequestHeaderValues: header.Request.Headers,
			}
			if len(header.Request.Path) == 1 {
				c.Transport.TCPHTTPPath = header.Request.Path[0]
			}
		}
	case "ws":
		web = stream.WebSocket
		explicitHost := web.Host != ""
		var hostHeaderSeen bool
		for name, value := range web.Headers {
			if !strings.EqualFold(name, "host") {
				continue
			}
			if !explicitHost {
				if hostHeaderSeen {
					return ErrInput
				}
				web.Host = value
				hostHeaderSeen = true
			}
			delete(web.Headers, name)
		}
	case "httpupgrade":
		web = stream.HTTPUpgrade
	case "mkcp":
		if c.Protocol == "http" {
			return ErrInput
		}
		k := stream.MKCP
		c.Transport = &domain.TransportOptions{Type: "mkcp"}
		if k.MTU != 0 || k.TTI != 0 || k.Uplink != nil || k.Downlink != nil || k.CwndMultiplier != 0 || k.MaxSendingWindow != 0 {
			c.Transport.MKCP = &domain.MKCPOptions{
				MTU: k.MTU, TTIMilliseconds: k.TTI, UplinkMBps: k.Uplink, DownlinkMBps: k.Downlink,
				CwndMultiplier: k.CwndMultiplier, MaxSendingWindow: k.MaxSendingWindow,
			}
		}
	case "xhttp":
		if c.Protocol == "http" {
			return ErrInput
		}
		x := stream.XHTTP
		multiplex, err := parseXrayNodeMultiplex(x.Multiplex)
		if err != nil {
			return err
		}
		padding, err := parseXrayXHTTPRange(x.Padding)
		if err != nil {
			return err
		}
		maxEach, err := parseXrayXHTTPRange(x.MaxEachPostBytes)
		if err != nil {
			return err
		}
		minInterval, err := parseXrayXHTTPRange(x.MinPostsInterval)
		if err != nil {
			return err
		}
		streamUp, err := parseXrayXHTTPRange(x.StreamUpSeconds)
		if err != nil {
			return err
		}
		sessionLength, err := parseXrayXHTTPRange(x.SessionIDLength)
		if err != nil {
			return err
		}
		c.Transport = &domain.TransportOptions{
			Type: "xhttp", Path: x.Path, Host: x.Host, Mode: x.Mode, Headers: x.Headers,
			XHTTPPaddingObfsMode: x.PaddingObfsMode, XHTTPPaddingKey: x.PaddingKey, XHTTPPaddingHeader: x.PaddingHeader,
			XHTTPPaddingPlacement: x.PaddingPlacement, XHTTPPaddingMethod: x.PaddingMethod, XHTTPServerMaxHeaderBytes: x.ServerMaxHeader,
			XHTTPSessionIDPlacement: x.SessionIDPlacement, XHTTPSessionIDKey: x.SessionIDKey, XHTTPSessionIDTable: x.SessionIDTable,
			XHTTPSessionIDLength: sessionLength, XHTTPSeqPlacement: x.SeqPlacement, XHTTPSeqKey: x.SeqKey,
			XHTTPUplinkDataPlacement: x.UplinkPlacement, XHTTPUplinkDataKey: x.UplinkKey, XHTTPUplinkChunkSize: x.UplinkChunkSize,
			XHTTPMultiplex: multiplex, XHTTPPaddingBytes: padding, XHTTPUplinkHTTPMethod: x.UplinkHTTPMethod,
			XHTTPMaxEachPostBytes: maxEach, XHTTPMinPostsIntervalMs: minInterval,
			XHTTPStreamUpServerSecs: streamUp, XHTTPMaxBufferedPosts: x.MaxBufferedPosts,
			XHTTPNoGRPCHeader: x.NoGRPCHeader, XHTTPNoSSEHeader: x.NoSSEHeader,
		}
	case "grpc":
		if c.Protocol == "http" {
			return ErrInput
		}
		g := stream.GRPC
		c.Transport = &domain.TransportOptions{Type: "grpc", ServiceName: g.ServiceName, Authority: g.Authority, GRPCMultiMode: g.MultiMode}
		if g.IdleSeconds != 0 || g.TimeoutSeconds != 0 || g.PermitWithoutStream {
			c.Transport.GRPCKeepalive = &domain.GRPCKeepaliveOptions{
				IdleSeconds: g.IdleSeconds, TimeoutSeconds: g.TimeoutSeconds, PermitWithoutStream: g.PermitWithoutStream,
			}
		}
	case "masque":
		if c.Protocol != "masque" {
			return ErrInput
		}
		m := stream.MASQUE
		c.Username, c.Password = m.User, m.Pass
		c.Masque.Path, c.Masque.Authority, c.Masque.Headers = m.Path, m.Host, m.Headers
	default:
		return ErrInput
	}
	if web != nil {
		if c.Protocol == "http" {
			return ErrInput
		}
		c.Transport = &domain.TransportOptions{Type: stream.Network, Path: web.Path, Host: web.Host, Headers: web.Headers}
		if err := extractXrayEarlyData(c.Transport); err != nil {
			return err
		}
	}
	if stream.FinalMask != nil {
		if c.Transport == nil {
			c.Transport = &domain.TransportOptions{Type: "tcp"}
		}
		c.Transport.FinalMask = stream.FinalMask
	}
	switch stream.Security {
	case "none":
	case "tls":
		c.TLS = &domain.TLSOptions{Enabled: true}
		if tls := stream.TLS; tls != nil {
			c.TLS.ServerName = tls.ServerName
			c.TLS.Fingerprint = tls.Fingerprint
			c.TLS.ALPN = tls.ALPN
			c.TLS.ECHConfig = tls.ECH
		}
	case "reality":
		reality := stream.Reality
		if reality.Password != "" && reality.PublicKey != "" && reality.Password != reality.PublicKey {
			return ErrInput
		}
		key := reality.Password
		if key == "" {
			key = reality.PublicKey
		}
		c.TLS = &domain.TLSOptions{
			Enabled: true, ServerName: reality.ServerName, Fingerprint: reality.Fingerprint, ALPN: reality.ALPN,
			Reality: &domain.RealityOptions{PublicKey: key, ShortID: reality.ShortID},
		}
	default:
		return ErrInput
	}
	return nil
}

func extractXrayEarlyData(transport *domain.TransportOptions) error {
	if transport.Type != "ws" && transport.Type != "httpupgrade" {
		return nil
	}
	path, err := url.Parse(transport.Path)
	if err != nil {
		return ErrInput
	}
	query, queryErr := url.ParseQuery(path.RawQuery)
	raw := query.Get("ed")
	if raw == "" {
		return nil
	}
	size, err := strconv.Atoi(raw)
	if queryErr != nil || len(query["ed"]) != 1 || err != nil || size < 0 || size > 65535 || size != 0 && transport.Type != "ws" {
		return ErrInput
	}
	query.Del("ed")
	path.RawQuery = query.Encode()
	transport.Path = path.String()
	if size != 0 {
		transport.MaxEarlyData = size
		transport.EarlyDataHeaderName = "Sec-WebSocket-Protocol"
	}
	return nil
}

func parseXrayNodeMultiplex(fields map[string]json.RawMessage) (*domain.XHTTPMultiplexOptions, error) {
	if len(fields) == 0 {
		return nil, nil
	}
	var options domain.XHTTPMultiplexOptions
	fixedFields := map[string]*int{
		"maxConnections": &options.MaxConnections, "maxConcurrency": &options.MaxConcurrency,
		"cMaxReuseTimes": &options.MaxReuseTimes, "hMaxRequestTimes": &options.MaxRequests,
		"hMaxReusableSecs": &options.MaxReusableSeconds, "hKeepAlivePeriod": &options.KeepaliveSeconds,
	}
	rangeFields := map[string]string{
		"maxConnections": "maxConnections", "maxConcurrency": "maxConcurrency",
		"cMaxReuseTimes": "maxReuseTimes", "hMaxRequestTimes": "maxRequests", "hMaxReusableSecs": "maxReusableSeconds",
	}
	for key, raw := range fields {
		field, ok := fixedFields[key]
		if !ok {
			return nil, ErrInput
		}
		if value, err := strconv.Atoi(string(raw)); err == nil {
			*field = value
			continue
		}
		var span string
		name, ok := rangeFields[key]
		if !ok || json.Unmarshal(raw, &span) != nil {
			return nil, ErrInput
		}
		low, high, ok := strings.Cut(span, "-")
		minimum, minErr := strconv.Atoi(low)
		maximum, maxErr := strconv.Atoi(high)
		if !ok || minErr != nil || maxErr != nil || low != strconv.Itoa(minimum) || high != strconv.Itoa(maximum) {
			return nil, ErrInput
		}
		if options.Ranges == nil {
			options.Ranges = make(map[string]domain.XHTTPMultiplexRange)
		}
		options.Ranges[name] = domain.XHTTPMultiplexRange{Min: minimum, Max: maximum}
	}
	return &options, nil
}
