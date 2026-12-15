// Package importer extracts connection options from untrusted source material.
// It does not fetch resources, publish subscriptions or mutate accepted snapshots.
package importer

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"routeweaver/internal/domain"
)

type Request struct {
	Previous                                          *domain.SourceSnapshot
	SourceID, SourceName, OwnerID, SnapshotID, Format string
	Data                                              []byte
}
type Diagnostic struct {
	Code     string   `json:"code"`
	Index    int      `json:"index,omitempty"`
	Message  string   `json:"message"`
	Sections []string `json:"sections,omitempty"`
}
type Result struct {
	Snapshot          domain.SourceSnapshot `json:"snapshot"`
	Warnings          []Diagnostic          `json:"warnings"`
	IdentityConflicts []IdentityConflict    `json:"identityConflicts,omitempty"`
	Complete          bool                  `json:"complete"`
}
type IdentityConflict struct {
	Previous []IdentityOption `json:"previous"`
	Incoming []IdentityOption `json:"incoming"`
}
type IdentityOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type candidate struct {
	Name       string
	Connection domain.Connection
	WireGuard  *domain.WireGuardOptions
	OpenVPN    *domain.OpenVPNClientOptions
	OpenVPNDNS *domain.OpenVPNDNSOptions
}

const utf8BOM = "\uFEFF"

var ErrSSHPrivateKeyPath = errors.New("SSH key file references require an inline private_key")

var ErrInput = errors.New("subscription input is invalid or contains unsupported connection settings")

func Parse(req Request) (Result, error) {
	result := Result{Snapshot: domain.SourceSnapshot{SourceID: req.SourceID, SourceName: req.SourceName, OwnerID: req.OwnerID, SnapshotID: req.SnapshotID, Endpoints: []domain.ClientEndpoint{}}, Warnings: []Diagnostic{}}
	if !domain.ValidID(req.SourceID) || !domain.ValidID(req.OwnerID) || !domain.ValidID(req.SnapshotID) || len(req.Data) == 0 || len(req.Data) > 16<<20 {
		return result, ErrInput
	}
	autoDetect := req.Format == "" || req.Format == "auto"
	req.Data = bytes.TrimPrefix(req.Data, []byte(utf8BOM))
	if req.Format == "" || req.Format == "auto" {
		text := strings.TrimSpace(string(req.Data))
		switch {
		case strings.HasPrefix(text, "{"):
			var meta map[string]json.RawMessage
			if json.Unmarshal(req.Data, &meta) != nil {
				return result, ErrInput
			}
			_, hasProxies := meta["proxies"]
			_, hasProxyProviders := meta["proxy-providers"]
			hasMihomo := hasProxies || hasProxyProviders
			outbounds, hasOutbounds := meta["outbounds"]
			if hasMihomo == hasOutbounds {
				return result, ErrInput
			}
			if hasMihomo {
				req.Format = "mihomo"
			} else if hasXrayOutbound(outbounds) {
				req.Format = "xray-nodes"
			} else {
				req.Format = "sing-box"
			}
		case strings.HasPrefix(text, "["):
			req.Format = "xray-nodes"
		case firstContentIsURI(text):
			req.Format = "uri-list"
		case looksLikeOpenVPN(text):
			req.Format = "openvpn"
		default:
			if decoded, e := decode64(strings.Join(strings.Fields(text), "")); e == nil && strings.Contains(string(decoded), "://") {
				req.Format = "base64"
			} else {
				req.Format = "mihomo"
			}
		}
	}
	if req.Format == "mihomo-json" {
		req.Format = "mihomo"
	}
	if req.Format == "sing-box-json" {
		req.Format = "sing-box"
	}
	if autoDetect && req.Format == "xray-nodes" && isXrayFullConfig(req.Data) {
		req.Format = "xray-config"
	}
	var nodes []candidate
	var warnings []Diagnostic
	var err error
	switch req.Format {
	case "uri-list", "uri", "base64":
		nodes, warnings, err = parseURIs(string(req.Data), req.Format == "base64")
	case "xray-nodes":
		nodes, warnings, err = parseXrayNodes(req.Data)
	case "xray-config":
		nodes, warnings, err = parseXrayConfig(req.Data)
	case "openvpn", "ovpn":
		nodes, err = parseOpenVPN(req.Data)
	case "mihomo", "sing-box":
		nodes, warnings, err = parseNative(req.Data, req.Format)
	default:
		return result, fmt.Errorf("%w: unsupported import format", ErrInput)
	}
	if err != nil {
		return result, err
	}
	if (len(nodes) == 0 && req.Format != "mihomo" && req.Format != "sing-box" && req.Format != "xray-config") || len(nodes) > 10000 {
		return result, fmt.Errorf("%w: connection count must be at most 10000; empty input requires an explicit native array", ErrInput)
	}
	validNodes := make([]candidate, 0, len(nodes))
	var firstValidationErr error
	for i, node := range nodes {
		endpoint := domain.ClientEndpoint{Connection: node.Connection, WireGuard: node.WireGuard, OpenVPN: node.OpenVPN, OpenVPNDNS: node.OpenVPNDNS}
		if err := domain.ValidateClientEndpointConnection(endpoint); err != nil {
			if firstValidationErr == nil {
				firstValidationErr = fmt.Errorf("%w: connection %d failed validation", ErrInput, i+1)
			}
			warnings = append(warnings, Diagnostic{Code: "skipped-node", Index: i + 1, Message: fmt.Sprintf("skipped invalid node at index %d", i+1)})
			continue
		}
		if node.Name == "" {
			node.Name = fmt.Sprintf("%s:%d", node.Connection.Host, node.Connection.Port)
		}
		if len(node.Name) > 160 || strings.ContainsAny(node.Name, "\r\n\x00") {
			if firstValidationErr == nil {
				firstValidationErr = fmt.Errorf("%w: connection %d has invalid display name", ErrInput, i+1)
			}
			warnings = append(warnings, Diagnostic{Code: "skipped-node", Index: i + 1, Message: fmt.Sprintf("skipped node with invalid name at index %d", i+1)})
			continue
		}
		validNodes = append(validNodes, node)
	}
	if len(nodes) > 0 && len(validNodes) == 0 {
		return result, firstValidationErr
	}
	nodes = validNodes
	identities, conflicts, identityErr := assignIdentities(req, nodes)
	if identityErr != nil {
		return result, identityErr
	}
	endpoints := make([]domain.ClientEndpoint, 0, len(nodes))
	for i, node := range nodes {
		id := identities[i]
		endpoints = append(endpoints, domain.ClientEndpoint{ID: id, Name: node.Name, OwnerID: req.OwnerID, Origin: "imported", Connection: node.Connection, WireGuard: node.WireGuard, OpenVPN: node.OpenVPN, OpenVPNDNS: node.OpenVPNDNS, Provenance: []domain.SourceRef{{SourceID: req.SourceID, SourceName: req.SourceName, SnapshotID: req.SnapshotID, EndpointID: id}}})
	}
	result.Snapshot.Endpoints = endpoints
	result.IdentityConflicts = conflicts
	result.Warnings = append(result.Warnings, warnings...)
	result.Complete = true
	return result, nil
}
func decode64(s string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		b, err := enc.DecodeString(s)
		if err == nil {
			return b, nil
		}
	}
	return nil, ErrInput
}
func parseURIs(text string, encoded bool) ([]candidate, []Diagnostic, error) {
	text = strings.TrimSpace(text)
	if encoded || !strings.Contains(text, "://") {
		b, err := decode64(strings.Join(strings.Fields(text), ""))
		if err != nil {
			return nil, nil, ErrInput
		}
		text = strings.TrimPrefix(string(b), utf8BOM)
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	nodes := []candidate{}
	warnings := []Diagnostic{}
	if len(lines) > 20000 {
		return nil, nil, ErrInput
	}
	var firstErr error
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(line) > 65536 {
			if firstErr == nil {
				firstErr = fmt.Errorf("%w: line %d", ErrInput, i+1)
			}
			warnings = append(warnings, Diagnostic{Code: "skipped-node", Index: i + 1, Message: fmt.Sprintf("skipped oversized line %d", i+1)})
			continue
		}
		node, err := parseURI(line)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%w: line %d", ErrInput, i+1)
			}
			warnings = append(warnings, Diagnostic{Code: "skipped-node", Index: i + 1, Message: fmt.Sprintf("skipped invalid node on line %d", i+1)})
			continue
		}
		nodes = append(nodes, node)
	}
	if len(nodes) == 0 && firstErr != nil {
		return nil, nil, firstErr
	}
	return nodes, warnings, nil
}

// Go's URL parser accepts only a single numeric port. Hysteria2 also
// supports a comma-separated list of ports and dash-separated ranges.
func hysteriaURIAddress(raw string) (string, []string) {
	scheme, body, _ := strings.Cut(raw, "://")
	if scheme != "hy2" && scheme != "hysteria2" && scheme != "hysteria" {
		return raw, nil
	}
	end := strings.IndexAny(body, "/?#")
	if end < 0 {
		end = len(body)
	}
	authority := body[:end]
	separator := strings.LastIndexByte(authority, ':')
	if separator <= strings.LastIndexByte(authority, '@') || separator <= strings.LastIndexByte(authority, ']') {
		return raw, nil
	}
	portList := authority[separator+1:]
	if !strings.ContainsAny(portList, ",-") {
		return raw, nil
	}
	ports := strings.Split(strings.ReplaceAll(portList, "-", ":"), ",")
	first, _, _ := strings.Cut(ports[0], ":")
	// ValidateConnection subsequently validates every token and range.
	return scheme + "://" + authority[:separator+1] + first + body[end:], ports
}

func parseURI(raw string) (candidate, error) {
	if strings.HasPrefix(raw, "vmess://") {
		return parseVMessShare(strings.TrimPrefix(raw, "vmess://"))
	}
	address, hoppingPorts := hysteriaURIAddress(raw)
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return candidate{}, ErrInput
	}
	portText := u.Port()
	if portText == "" && (u.Scheme == "hysteria" || u.Scheme == "hy2" || u.Scheme == "hysteria2" || u.Scheme == "anytls" || u.Scheme == "tuic" || u.Scheme == "naive+https" || u.Scheme == "naive+quic") && !strings.HasSuffix(u.Host, ":") {
		portText = "443"
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return candidate{}, ErrInput
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return candidate{}, ErrInput
	}
	for _, values := range q {
		if len(values) != 1 {
			return candidate{}, ErrInput
		}
	}
	c := domain.Connection{Host: u.Hostname(), Port: port}
	name := u.Fragment
	switch u.Scheme {
	case "naive+https", "naive+quic":
		if u.Path != "" && u.Path != "/" {
			return candidate{}, ErrInput
		}
		for key := range q {
			if key != "extra-headers" {
				return candidate{}, ErrInput
			}
		}
		c.Protocol = "naive"
		c.TLS = &domain.TLSOptions{Enabled: true, ServerName: c.Host}
		c.NaiveQUIC = u.Scheme == "naive+quic"
		if u.User != nil {
			c.Username = u.User.Username()
			c.Password, _ = u.User.Password()
		}
		if raw := q.Get("extra-headers"); raw != "" {
			c.NaiveHeaders = make(map[string]string)
			for _, line := range strings.Split(raw, "\r\n") {
				name, value, ok := strings.Cut(line, ":")
				if !ok || name == "" {
					return candidate{}, ErrInput
				}
				c.NaiveHeaders[name] = strings.TrimPrefix(value, " ")
			}
		}
	case "tuic":
		if u.User == nil || u.Path != "" && u.Path != "/" {
			return candidate{}, ErrInput
		}
		password, has := u.User.Password()
		if !has {
			return candidate{}, ErrInput
		}
		for key := range q {
			if key != "sni" && key != "alpn" && key != "congestion_control" && key != "udp_relay_mode" {
				return candidate{}, ErrInput
			}
		}
		c.Protocol = "tuic"
		c.UUID = u.User.Username()
		c.Password = password
		c.TLS = &domain.TLSOptions{Enabled: true, ServerName: q.Get("sni")}
		if q.Get("alpn") != "" {
			c.TLS.ALPN = strings.Split(q.Get("alpn"), ",")
		}
		if q.Has("congestion_control") || q.Has("udp_relay_mode") {
			c.TUIC = &domain.TUICOptions{CongestionControl: q.Get("congestion_control"), UDPRelayMode: q.Get("udp_relay_mode")}
		}
	case "anytls":
		if u.User == nil || u.Path != "" && u.Path != "/" {
			return candidate{}, ErrInput
		}
		if _, has := u.User.Password(); has {
			return candidate{}, ErrInput
		}
		for key := range q {
			if key != "sni" && key != "insecure" {
				return candidate{}, ErrInput
			}
		}
		if values, exists := q["insecure"]; exists && values[0] != "0" {
			return candidate{}, ErrInput
		}
		c.Protocol = "anytls"
		c.Password = u.User.Username()
		c.TLS = &domain.TLSOptions{Enabled: true, ServerName: q.Get("sni")}
	case "hysteria":
		if u.Path != "" && u.Path != "/" {
			return candidate{}, ErrInput
		}
		for key := range q {
			if key != "auth" && key != "peer" && key != "sni" && key != "alpn" && key != "obfs" && key != "obfsParam" && key != "upmbps" && key != "downmbps" && key != "protocol" && key != "ports" && key != "hopInterval" && key != "insecure" {
				return candidate{}, ErrInput
			}
		}
		if q.Has("insecure") && q.Get("insecure") != "0" {
			return candidate{}, ErrInput
		}
		auth := q.Get("auth")
		if u.User != nil {
			_, hasPassword := u.User.Password()
			if auth != "" || hasPassword {
				return candidate{}, ErrInput
			}
			auth = u.User.Username()
		}
		if auth == "" {
			return candidate{}, ErrInput
		}
		c.Protocol, c.Password = "hysteria", auth
		serverName := q.Get("peer")
		if serverName == "" {
			serverName = q.Get("sni")
		}
		c.TLS = &domain.TLSOptions{Enabled: true, ServerName: serverName}
		if value := q.Get("alpn"); value != "" {
			c.TLS.ALPN = strings.Split(value, ",")
		}
		obfs := q.Get("obfsParam")
		if obfs == "" {
			obfs = q.Get("obfs")
		}
		h := &domain.HysteriaOptions{Obfs: obfs, ServerPorts: hoppingPorts}
		for key, dst := range map[string]*int{"upmbps": &h.UpMbps, "downmbps": &h.DownMbps, "hopInterval": &h.HopIntervalSeconds} {
			if value := q.Get(key); value != "" {
				parsed, err := strconv.Atoi(value)
				if err != nil {
					return candidate{}, ErrInput
				}
				*dst = parsed
			}
		}
		if protocol := q.Get("protocol"); protocol != "" {
			if protocol != "udp" && protocol != "tcp" {
				return candidate{}, ErrInput
			}
			h.Network = []string{protocol}
		}
		if ports := q.Get("ports"); ports != "" {
			h.ServerPorts = append(h.ServerPorts, strings.Split(strings.ReplaceAll(ports, "-", ":"), ",")...)
		}
		if h.Obfs != "" || len(h.ServerPorts) > 0 || h.UpMbps > 0 || h.DownMbps > 0 || h.HopIntervalSeconds > 0 || len(h.Network) > 0 {
			c.Hysteria = h
		}
	case "hysteria2", "hy2":
		if u.User == nil || u.Path != "" && u.Path != "/" {
			return candidate{}, ErrInput
		}
		for key := range q {
			if key != "sni" && key != "alpn" && key != "obfs" && key != "obfs-password" && key != "insecure" && key != "pinSHA256" {
				return candidate{}, ErrInput
			}
		}
		if q.Has("insecure") && q.Get("insecure") != "0" {
			return candidate{}, ErrInput
		}
		c.Protocol = "hysteria2"
		if len(hoppingPorts) > 0 || q.Has("obfs") || q.Has("obfs-password") {
			c.Hysteria2 = &domain.Hysteria2Options{ServerPorts: hoppingPorts}
			if q.Has("obfs") || q.Has("obfs-password") {
				c.Hysteria2.Obfs = &domain.ObfuscationOptions{Type: q.Get("obfs"), Password: q.Get("obfs-password")}
			}
		}
		c.Password = u.User.Username()
		if password, has := u.User.Password(); has {
			c.Password += ":" + password
		}
		c.TLS = &domain.TLSOptions{Enabled: true, ServerName: q.Get("sni")}
		if q.Has("pinSHA256") {
			pin := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(q.Get("pinSHA256")), ":", ""))
			if len(pin) != 64 {
				return candidate{}, ErrInput
			}
			if _, err := hex.DecodeString(pin); err != nil {
				return candidate{}, ErrInput
			}
			c.TLS.CertFingerprint = pin
		}
		if value := q.Get("alpn"); value != "" {
			c.TLS.ALPN = strings.Split(value, ",")
		}
	case "http", "https":
		if u.Path != "" && u.Path != "/" {
			return candidate{}, ErrInput
		}
		for key := range q {
			if key != "sni" || u.Scheme != "https" {
				return candidate{}, ErrInput
			}
		}
		c.Protocol = "http"
		if u.User != nil {
			c.Username = u.User.Username()
			c.Password, _ = u.User.Password()
		}
		if u.Scheme == "https" {
			c.TLS = &domain.TLSOptions{Enabled: true, ServerName: q.Get("sni")}
		}
	case "socks", "socks5", "socks4", "socks4a":
		if len(q) != 0 {
			return candidate{}, ErrInput
		}
		c.Protocol = "socks"
		if u.Scheme == "socks4" || u.Scheme == "socks4a" {
			c.Protocol = u.Scheme
		}
		if u.User != nil {
			c.Username = u.User.Username()
			c.Password, _ = u.User.Password()
		}
	case "ss":
		if u.User == nil {
			return candidate{}, ErrInput
		}
		for key := range q {
			if key != "plugin" {
				return candidate{}, ErrInput
			}
		}
		c.Protocol = "shadowsocks"
		password, plain := u.User.Password()
		method := u.User.Username()
		if !plain {
			b, err := decode64(method)
			if err != nil {
				return candidate{}, ErrInput
			}
			var ok bool
			method, password, ok = strings.Cut(string(b), ":")
			if !ok {
				return candidate{}, ErrInput
			}
		}
		c.Method = method
		c.Password = password
		if q.Has("plugin") {
			parts := strings.Split(q.Get("plugin"), ";")
			if len(parts) == 0 || parts[0] != "obfs-local" {
				return candidate{}, ErrInput
			}
			options := map[string]string{}
			for _, part := range parts[1:] {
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
	case "vless", "trojan":
		if u.User == nil {
			return candidate{}, ErrInput
		}
		if _, ok := u.User.Password(); ok {
			return candidate{}, ErrInput
		}
		c.Protocol = u.Scheme
		if u.Scheme == "trojan" {
			c.Password = u.User.Username()
		} else {
			c.UUID = u.User.Username()
			c.Flow = q.Get("flow")
		}
		allowed := map[string]bool{"type": true, "security": true, "encryption": true, "flow": true, "sni": true, "fp": true, "alpn": true, "pbk": true, "sid": true, "path": true, "host": true, "serviceName": true, "authority": true, "headerType": true, "mode": true, "fm": true}
		if u.Scheme == "trojan" {
			for _, key := range []string{"encryption", "flow", "pbk", "sid"} {
				delete(allowed, key)
			}
		}
		if encryption := q.Get("encryption"); encryption != "" && encryption != "none" {
			return candidate{}, ErrInput
		}
		transport := q.Get("type")
		if transport == "" || transport == "raw" {
			transport = "tcp"
		}
		if transport == "xhttp" {
			allowed["extra"], allowed["x_padding_bytes"] = true, true
		}
		for key := range q {
			if !allowed[key] {
				return candidate{}, ErrInput
			}
		}
		c.Transport = &domain.TransportOptions{Type: transport, Mode: q.Get("mode"), Path: q.Get("path"), Host: q.Get("host"), ServiceName: q.Get("serviceName"), Authority: q.Get("authority")}
		if raw := q.Get("fm"); raw != "" {
			var finalMask domain.FinalMaskOptions
			if strictDecode([]byte(raw), &finalMask) != nil || domain.ValidateFinalMask(&finalMask) != nil {
				return candidate{}, ErrInput
			}
			c.Transport.FinalMask = &finalMask
		}
		if transport == "xhttp" {
			if raw := q.Get("extra"); raw != "" {
				var extra map[string]json.RawMessage
				if strictDecode([]byte(raw), &extra) != nil {
					return candidate{}, ErrInput
				}
				for key := range extra {
					switch key {
					case "mode", "xPaddingBytes", "uplinkHTTPMethod", "headers", "scMaxEachPostBytes", "scMinPostsIntervalMs", "noGRPCHeader", "xPaddingObfsMode", "xPaddingKey", "xPaddingHeader", "xPaddingPlacement", "xPaddingMethod", "sessionIDPlacement", "sessionIDKey", "sessionIDTable", "sessionIDLength", "seqPlacement", "seqKey", "uplinkDataPlacement", "uplinkDataKey", "uplinkChunkSize":
					default:
						return candidate{}, ErrInput
					}
				}
				var fields struct {
					Mode                string            `json:"mode"`
					Padding             string            `json:"xPaddingBytes"`
					Method              string            `json:"uplinkHTTPMethod"`
					Headers             map[string]string `json:"headers"`
					MaxEach             string            `json:"scMaxEachPostBytes"`
					MinInterval         string            `json:"scMinPostsIntervalMs"`
					NoGRPCHeader        bool              `json:"noGRPCHeader"`
					PaddingObfsMode     bool              `json:"xPaddingObfsMode"`
					PaddingKey          string            `json:"xPaddingKey"`
					PaddingHeader       string            `json:"xPaddingHeader"`
					PaddingPlacement    string            `json:"xPaddingPlacement"`
					PaddingMethod       string            `json:"xPaddingMethod"`
					SessionIDPlacement  string            `json:"sessionIDPlacement"`
					SessionIDKey        string            `json:"sessionIDKey"`
					SessionIDTable      string            `json:"sessionIDTable"`
					SessionIDLength     string            `json:"sessionIDLength"`
					SeqPlacement        string            `json:"seqPlacement"`
					SeqKey              string            `json:"seqKey"`
					UplinkDataPlacement string            `json:"uplinkDataPlacement"`
					UplinkDataKey       string            `json:"uplinkDataKey"`
					UplinkChunkSize     int               `json:"uplinkChunkSize"`
				}
				if json.Unmarshal([]byte(raw), &fields) != nil || fields.Mode != "" && c.Transport.Mode != "" && fields.Mode != c.Transport.Mode {
					return candidate{}, ErrInput
				}
				if c.Transport.Mode == "" {
					c.Transport.Mode = fields.Mode
				}
				c.Transport.XHTTPUplinkHTTPMethod, c.Transport.Headers, c.Transport.XHTTPNoGRPCHeader = fields.Method, fields.Headers, fields.NoGRPCHeader
				c.Transport.XHTTPPaddingObfsMode, c.Transport.XHTTPPaddingKey = fields.PaddingObfsMode, fields.PaddingKey
				c.Transport.XHTTPPaddingHeader, c.Transport.XHTTPPaddingPlacement, c.Transport.XHTTPPaddingMethod = fields.PaddingHeader, fields.PaddingPlacement, fields.PaddingMethod
				c.Transport.XHTTPSessionIDPlacement, c.Transport.XHTTPSessionIDKey = fields.SessionIDPlacement, fields.SessionIDKey
				c.Transport.XHTTPSessionIDTable, c.Transport.XHTTPSeqPlacement, c.Transport.XHTTPSeqKey = fields.SessionIDTable, fields.SeqPlacement, fields.SeqKey
				c.Transport.XHTTPUplinkDataPlacement, c.Transport.XHTTPUplinkDataKey = fields.UplinkDataPlacement, fields.UplinkDataKey
				c.Transport.XHTTPUplinkChunkSize = fields.UplinkChunkSize
				if fields.SessionIDLength != "" {
					bounds, e := parseXHTTPRangeShareValue(fields.SessionIDLength)
					if e != nil {
						return candidate{}, ErrInput
					}
					c.Transport.XHTTPSessionIDLength = bounds
				}
				if fields.Padding != "" {
					bounds, e := parseXHTTPRangeShareValue(fields.Padding)
					if e != nil {
						return candidate{}, ErrInput
					}
					c.Transport.XHTTPPaddingBytes = bounds
				}
				if fields.MaxEach != "" {
					bounds, e := parseXHTTPRangeShareValue(fields.MaxEach)
					if e != nil {
						return candidate{}, ErrInput
					}
					c.Transport.XHTTPMaxEachPostBytes = bounds
				}
				if fields.MinInterval != "" {
					bounds, e := parseXHTTPRangeShareValue(fields.MinInterval)
					if e != nil {
						return candidate{}, ErrInput
					}
					c.Transport.XHTTPMinPostsIntervalMs = bounds
				}
			}
			if value := q.Get("x_padding_bytes"); value != "" {
				bounds, e := parseXHTTPRangeShareValue(value)
				if e != nil || c.Transport.XHTTPPaddingBytes != nil && *bounds != *c.Transport.XHTTPPaddingBytes {
					return candidate{}, ErrInput
				}
				c.Transport.XHTTPPaddingBytes = bounds
			}
		}
		switch q.Get("headerType") {
		case "", "none":
		case "http":
			if transport != "tcp" || c.Transport.Host != "" {
				return candidate{}, ErrInput
			}
			c.Transport.TCPHTTPHeader = true
			c.Transport.TCPHTTPPath, c.Transport.Path = c.Transport.Path, ""
		default:
			return candidate{}, ErrInput
		}
		if transport == "grpc" && (c.Transport.Mode == "gun" || c.Transport.Mode == "multi") {
			c.Transport.GRPCMultiMode = c.Transport.Mode == "multi"
			c.Transport.Mode = ""
		}
		if err := extractXrayEarlyData(c.Transport); err != nil {
			return candidate{}, err
		}
		security := q.Get("security")
		if u.Scheme == "trojan" {
			if security == "" {
				security = "tls"
			}
			if security != "tls" {
				return candidate{}, ErrInput
			}
		}
		switch security {
		case "", "none":
			if q.Get("sni") != "" || q.Get("fp") != "" || q.Get("pbk") != "" || q.Get("sid") != "" || q.Get("alpn") != "" {
				return candidate{}, ErrInput
			}
		case "tls", "reality":
			c.TLS = &domain.TLSOptions{Enabled: true, ServerName: q.Get("sni"), Fingerprint: q.Get("fp")}
			if q.Get("alpn") != "" {
				c.TLS.ALPN = strings.Split(q.Get("alpn"), ",")
			}
			if security == "reality" {
				c.TLS.Reality = &domain.RealityOptions{PublicKey: q.Get("pbk"), ShortID: q.Get("sid")}
			} else if q.Get("pbk") != "" || q.Get("sid") != "" {
				return candidate{}, ErrInput
			}
		default:
			return candidate{}, ErrInput
		}
	default:
		return candidate{}, ErrInput
	}
	if u.Path != "" && u.Path != "/" {
		return candidate{}, ErrInput
	}
	if strings.Contains(c.Host, ":") && net.ParseIP(c.Host) == nil {
		return candidate{}, ErrInput
	}
	return candidate{Name: name, Connection: c}, nil
}

func firstContentIsURI(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		address, _ := hysteriaURIAddress(line)
		parsed, err := url.Parse(address)
		return err == nil && parsed.Scheme != "" && strings.HasPrefix(line, parsed.Scheme+"://")
	}
	return false
}

func parseXHTTPRangeShareValue(value string) (*domain.XHTTPRange, error) {
	left, right, hasRange := strings.Cut(value, "-")
	if hasRange && strings.Contains(right, "-") {
		return nil, ErrInput
	}
	from, err := strconv.Atoi(left)
	if err != nil {
		return nil, ErrInput
	}
	to := from
	if hasRange {
		to, err = strconv.Atoi(right)
		if err != nil {
			return nil, ErrInput
		}
	}
	return &domain.XHTTPRange{From: from, To: to}, nil
}

// parseVMessShare accepts the v2rayN version-2 AEAD share-link subset only.
// Unknown fields and legacy alter IDs fail rather than silently downgrade.
func parseVMessShare(encoded string) (candidate, error) {
	body, err := decode64(encoded)
	if err != nil {
		return candidate{}, ErrInput
	}
	var fields map[string]json.RawMessage
	if strictDecode(body, &fields) != nil {
		return candidate{}, ErrInput
	}
	allowed := map[string]bool{}
	for _, key := range []string{"v", "ps", "add", "port", "id", "aid", "scy", "net", "type", "host", "path", "tls", "sni", "alpn", "fp", "insecure", "x_padding_bytes", "extra", "mode", "xPaddingBytes", "uplinkHTTPMethod", "headers", "scMaxEachPostBytes", "scMinPostsIntervalMs", "noGRPCHeader", "xPaddingObfsMode", "xPaddingKey", "xPaddingHeader", "xPaddingPlacement", "xPaddingMethod", "sessionIDPlacement", "sessionIDKey", "sessionIDTable", "sessionIDLength", "seqPlacement", "seqKey", "uplinkDataPlacement", "uplinkDataKey", "uplinkChunkSize", "fm"} {
		allowed[key] = true
	}
	values := map[string]string{}
	for key, raw := range fields {
		if !allowed[key] {
			return candidate{}, ErrInput
		}
		if key == "headers" || key == "noGRPCHeader" || key == "xPaddingObfsMode" || key == "fm" {
			continue
		}
		var text string
		if json.Unmarshal(raw, &text) != nil {
			if key != "port" && key != "aid" && key != "v" && key != "insecure" && key != "extra" && key != "uplinkChunkSize" {
				return candidate{}, ErrInput
			}
			var number json.Number
			if json.Unmarshal(raw, &number) != nil {
				return candidate{}, ErrInput
			}
			text = number.String()
		}
		values[key] = text
	}
	if values["v"] != "2" || values["aid"] != "" && values["aid"] != "0" || values["insecure"] != "" && values["insecure"] != "0" {
		return candidate{}, ErrInput
	}
	port, err := strconv.Atoi(values["port"])
	if err != nil {
		return candidate{}, ErrInput
	}
	c := domain.Connection{Protocol: "vmess", Host: values["add"], Port: port, UUID: values["id"], VMessSecurity: values["scy"]}
	allFields := fields
	transport := values["net"]
	if transport == "" || transport == "raw" {
		transport = "tcp"
	}
	c.Transport = &domain.TransportOptions{Type: transport, Path: values["path"], Host: values["host"]}
	if raw := allFields["fm"]; raw != nil {
		var finalMask domain.FinalMaskOptions
		if strictDecode(raw, &finalMask) != nil || domain.ValidateFinalMask(&finalMask) != nil {
			return candidate{}, ErrInput
		}
		c.Transport.FinalMask = &finalMask
	}
	switch values["type"] {
	case "", "none":
	case "gun", "multi":
		if transport != "grpc" {
			return candidate{}, ErrInput
		}
		c.Transport.GRPCMultiMode = values["type"] == "multi"
	case "auto", "packet-up", "stream-up", "stream-one":
		if transport != "xhttp" {
			return candidate{}, ErrInput
		}
		c.Transport.Mode = values["type"]
	case "http":
		if transport != "tcp" || c.Transport.Host != "" {
			return candidate{}, ErrInput
		}
		c.Transport.TCPHTTPHeader = true
		c.Transport.TCPHTTPPath, c.Transport.Path = c.Transport.Path, ""
	default:
		return candidate{}, ErrInput
	}
	if padding := values["x_padding_bytes"]; padding != "" {
		if transport != "xhttp" {
			return candidate{}, ErrInput
		}
		bounds, err := parseXHTTPRangeShareValue(padding)
		if err != nil {
			return candidate{}, ErrInput
		}
		c.Transport.XHTTPPaddingBytes = bounds
	}
	if hasXHTTPFields := values["extra"] != "" || values["mode"] != "" || values["xPaddingBytes"] != "" || values["uplinkHTTPMethod"] != "" || fields["headers"] != nil || values["scMaxEachPostBytes"] != "" || values["scMinPostsIntervalMs"] != "" || fields["noGRPCHeader"] != nil || fields["xPaddingObfsMode"] != nil || values["xPaddingKey"] != "" || values["xPaddingHeader"] != "" || values["xPaddingPlacement"] != "" || values["xPaddingMethod"] != "" || values["sessionIDPlacement"] != "" || values["sessionIDKey"] != "" || values["sessionIDTable"] != "" || values["sessionIDLength"] != "" || values["seqPlacement"] != "" || values["seqKey"] != "" || values["uplinkDataPlacement"] != "" || values["uplinkDataKey"] != "" || values["uplinkChunkSize"] != ""; hasXHTTPFields {
		if transport != "xhttp" {
			return candidate{}, ErrInput
		}
		var fields struct {
			Mode                string            `json:"mode"`
			XPaddingBytes       string            `json:"xPaddingBytes"`
			UplinkHTTPMethod    string            `json:"uplinkHTTPMethod"`
			Headers             map[string]string `json:"headers"`
			MaxEachPostBytes    string            `json:"scMaxEachPostBytes"`
			MinPostsInterval    string            `json:"scMinPostsIntervalMs"`
			NoGRPCHeader        bool              `json:"noGRPCHeader"`
			PaddingObfsMode     bool              `json:"xPaddingObfsMode"`
			PaddingKey          string            `json:"xPaddingKey"`
			PaddingHeader       string            `json:"xPaddingHeader"`
			PaddingPlacement    string            `json:"xPaddingPlacement"`
			PaddingMethod       string            `json:"xPaddingMethod"`
			SessionIDPlacement  string            `json:"sessionIDPlacement"`
			SessionIDKey        string            `json:"sessionIDKey"`
			SessionIDTable      string            `json:"sessionIDTable"`
			SessionIDLength     string            `json:"sessionIDLength"`
			SeqPlacement        string            `json:"seqPlacement"`
			SeqKey              string            `json:"seqKey"`
			UplinkDataPlacement string            `json:"uplinkDataPlacement"`
			UplinkDataKey       string            `json:"uplinkDataKey"`
			UplinkChunkSize     int               `json:"uplinkChunkSize"`
		}
		if extra := values["extra"]; extra != "" {
			if err := strictDecode([]byte(extra), &fields); err != nil {
				return candidate{}, ErrInput
			}
		}
		var flat struct {
			Mode                string            `json:"mode"`
			XPaddingBytes       string            `json:"xPaddingBytes"`
			UplinkHTTPMethod    string            `json:"uplinkHTTPMethod"`
			Headers             map[string]string `json:"headers"`
			MaxEachPostBytes    string            `json:"scMaxEachPostBytes"`
			MinPostsInterval    string            `json:"scMinPostsIntervalMs"`
			NoGRPCHeader        *bool             `json:"noGRPCHeader"`
			PaddingObfsMode     *bool             `json:"xPaddingObfsMode"`
			PaddingKey          string            `json:"xPaddingKey"`
			PaddingHeader       string            `json:"xPaddingHeader"`
			PaddingPlacement    string            `json:"xPaddingPlacement"`
			PaddingMethod       string            `json:"xPaddingMethod"`
			SessionIDPlacement  string            `json:"sessionIDPlacement"`
			SessionIDKey        string            `json:"sessionIDKey"`
			SessionIDTable      string            `json:"sessionIDTable"`
			SessionIDLength     string            `json:"sessionIDLength"`
			SeqPlacement        string            `json:"seqPlacement"`
			SeqKey              string            `json:"seqKey"`
			UplinkDataPlacement string            `json:"uplinkDataPlacement"`
			UplinkDataKey       string            `json:"uplinkDataKey"`
			UplinkChunkSize     *int              `json:"uplinkChunkSize"`
		}
		for key, target := range map[string]any{"mode": &flat.Mode, "xPaddingBytes": &flat.XPaddingBytes, "uplinkHTTPMethod": &flat.UplinkHTTPMethod, "headers": &flat.Headers, "scMaxEachPostBytes": &flat.MaxEachPostBytes, "scMinPostsIntervalMs": &flat.MinPostsInterval, "noGRPCHeader": &flat.NoGRPCHeader, "xPaddingObfsMode": &flat.PaddingObfsMode, "xPaddingKey": &flat.PaddingKey, "xPaddingHeader": &flat.PaddingHeader, "xPaddingPlacement": &flat.PaddingPlacement, "xPaddingMethod": &flat.PaddingMethod, "sessionIDPlacement": &flat.SessionIDPlacement, "sessionIDKey": &flat.SessionIDKey, "sessionIDTable": &flat.SessionIDTable, "sessionIDLength": &flat.SessionIDLength, "seqPlacement": &flat.SeqPlacement, "seqKey": &flat.SeqKey, "uplinkDataPlacement": &flat.UplinkDataPlacement, "uplinkDataKey": &flat.UplinkDataKey, "uplinkChunkSize": &flat.UplinkChunkSize} {
			if raw := allFields[key]; raw != nil {
				if err := json.Unmarshal(raw, target); err != nil {
					return candidate{}, ErrInput
				}
			}
		}
		if flat.Mode != "" {
			fields.Mode = flat.Mode
		}
		if flat.XPaddingBytes != "" {
			fields.XPaddingBytes = flat.XPaddingBytes
		}
		if flat.UplinkHTTPMethod != "" {
			fields.UplinkHTTPMethod = flat.UplinkHTTPMethod
		}
		if flat.Headers != nil {
			fields.Headers = flat.Headers
		}
		if flat.MaxEachPostBytes != "" {
			fields.MaxEachPostBytes = flat.MaxEachPostBytes
		}
		if flat.MinPostsInterval != "" {
			fields.MinPostsInterval = flat.MinPostsInterval
		}
		if flat.NoGRPCHeader != nil {
			fields.NoGRPCHeader = *flat.NoGRPCHeader
		}
		if flat.PaddingObfsMode != nil {
			fields.PaddingObfsMode = *flat.PaddingObfsMode
		}
		if flat.PaddingKey != "" {
			fields.PaddingKey = flat.PaddingKey
		}
		if flat.PaddingHeader != "" {
			fields.PaddingHeader = flat.PaddingHeader
		}
		if flat.PaddingPlacement != "" {
			fields.PaddingPlacement = flat.PaddingPlacement
		}
		if flat.PaddingMethod != "" {
			fields.PaddingMethod = flat.PaddingMethod
		}
		if flat.SessionIDPlacement != "" {
			fields.SessionIDPlacement = flat.SessionIDPlacement
		}
		if flat.SessionIDKey != "" {
			fields.SessionIDKey = flat.SessionIDKey
		}
		if flat.SessionIDTable != "" {
			fields.SessionIDTable = flat.SessionIDTable
		}
		if flat.SessionIDLength != "" {
			fields.SessionIDLength = flat.SessionIDLength
		}
		if flat.SeqPlacement != "" {
			fields.SeqPlacement = flat.SeqPlacement
		}
		if flat.SeqKey != "" {
			fields.SeqKey = flat.SeqKey
		}
		if flat.UplinkDataPlacement != "" {
			fields.UplinkDataPlacement = flat.UplinkDataPlacement
		}
		if flat.UplinkDataKey != "" {
			fields.UplinkDataKey = flat.UplinkDataKey
		}
		if flat.UplinkChunkSize != nil {
			fields.UplinkChunkSize = *flat.UplinkChunkSize
		}
		if fields.Mode != "" && c.Transport.Mode != "" && fields.Mode != c.Transport.Mode {
			return candidate{}, ErrInput
		}
		if c.Transport.Mode == "" {
			c.Transport.Mode = fields.Mode
		}
		if fields.XPaddingBytes != "" {
			bounds, err := parseXHTTPRangeShareValue(fields.XPaddingBytes)
			if err != nil || c.Transport.XHTTPPaddingBytes != nil && *c.Transport.XHTTPPaddingBytes != *bounds {
				return candidate{}, ErrInput
			}
			c.Transport.XHTTPPaddingBytes = bounds
		}
		if fields.MaxEachPostBytes != "" {
			bounds, err := parseXHTTPRangeShareValue(fields.MaxEachPostBytes)
			if err != nil {
				return candidate{}, ErrInput
			}
			c.Transport.XHTTPMaxEachPostBytes = bounds
		}
		if fields.MinPostsInterval != "" {
			bounds, err := parseXHTTPRangeShareValue(fields.MinPostsInterval)
			if err != nil {
				return candidate{}, ErrInput
			}
			c.Transport.XHTTPMinPostsIntervalMs = bounds
		}
		c.Transport.XHTTPUplinkHTTPMethod = fields.UplinkHTTPMethod
		c.Transport.Headers = fields.Headers
		c.Transport.XHTTPNoGRPCHeader = fields.NoGRPCHeader
		c.Transport.XHTTPPaddingObfsMode = fields.PaddingObfsMode
		c.Transport.XHTTPPaddingKey = fields.PaddingKey
		c.Transport.XHTTPPaddingHeader = fields.PaddingHeader
		c.Transport.XHTTPPaddingPlacement = fields.PaddingPlacement
		c.Transport.XHTTPPaddingMethod = fields.PaddingMethod
		c.Transport.XHTTPSessionIDPlacement, c.Transport.XHTTPSessionIDKey = fields.SessionIDPlacement, fields.SessionIDKey
		c.Transport.XHTTPSessionIDTable, c.Transport.XHTTPSeqPlacement, c.Transport.XHTTPSeqKey = fields.SessionIDTable, fields.SeqPlacement, fields.SeqKey
		c.Transport.XHTTPUplinkDataPlacement, c.Transport.XHTTPUplinkDataKey = fields.UplinkDataPlacement, fields.UplinkDataKey
		c.Transport.XHTTPUplinkChunkSize = fields.UplinkChunkSize
		if fields.SessionIDLength != "" {
			bounds, err := parseXHTTPRangeShareValue(fields.SessionIDLength)
			if err != nil {
				return candidate{}, ErrInput
			}
			c.Transport.XHTTPSessionIDLength = bounds
		}
	}

	if transport == "grpc" {
		c.Transport.ServiceName, c.Transport.Path = c.Transport.Path, ""
		c.Transport.Authority, c.Transport.Host = c.Transport.Host, ""
	}
	if err := extractXrayEarlyData(c.Transport); err != nil {
		return candidate{}, err
	}
	if values["tls"] == "tls" {
		c.TLS = &domain.TLSOptions{Enabled: true, ServerName: values["sni"], Fingerprint: values["fp"]}
		if values["alpn"] != "" {
			c.TLS.ALPN = strings.Split(values["alpn"], ",")
		}
	} else if values["tls"] != "" && values["tls"] != "none" || values["sni"] != "" || values["fp"] != "" || values["alpn"] != "" {
		return candidate{}, ErrInput
	}
	return candidate{Name: values["ps"], Connection: c}, nil
}
