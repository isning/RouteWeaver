package render

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode"

	"routeweaver/internal/domain"
)

// Optional inspection limits, not import/profile/publication limits. Larger
// published outputs remain usable; their node comparison is unavailable.
const MaxInspectedNodes = 10000
const maxInspectedArtifactBytes = 24 << 20
const maxInspectedDepth = 16

// A byte-small array can still expand into many Go values. This optional
// comparison budget is checked before any recursive value allocation.
const maxInspectedValues = 1_000_000

var ErrNodeInspectionUnavailable = errors.New("exported node comparison unavailable")

// InspectedNode is private comparison material, never an API representation.
// Unexported fields ensure accidental JSON serialization cannot expose secrets.
type InspectedNode struct {
	id, name string
	settings []byte
	secrets  []string
}

func (n InspectedNode) ID() string   { return n.id }
func (n InspectedNode) Name() string { return n.name }
func (n InspectedNode) SameSettings(other InspectedNode) bool {
	return bytes.Equal(n.settings, other.settings)
}
func (n InspectedNode) ProtectedStrings() []string { return append([]string(nil), n.secrets...) }

// InspectNodesOnly joins each emitted object to this artifact's own verified
// allocation. It never identifies endpoints by current/source display names.
func InspectNodesOnly(target Target, mode OutputMode, artifacts []domain.Artifact, allocations map[string]domain.NameAllocation) ([]InspectedNode, error) {
	fail := func() ([]InspectedNode, error) { return nil, ErrNodeInspectionUnavailable }
	if mode != NodesOnly || len(artifacts) != 1 || len(allocations) > MaxInspectedNodes {
		return fail()
	}
	root, path, nameKey := "", "", ""
	switch {
	case target.AdapterID == "mihomo" && target.Version == MihomoVersion:
		root, path, nameKey = "proxies", "mihomo-nodes.json", "name"
	case target.AdapterID == "sing-box" && (target.Version == SingBoxVersion || target.Version == ClientSingBoxVersion):
		root, path, nameKey = "outbounds", "sing-box-nodes.json", "tag"
	default:
		return fail()
	}
	a := artifacts[0]
	if a.Path != path || len(a.Content) > maxInspectedArtifactBytes {
		return fail()
	}
	names := map[string]string{}
	for id, allocation := range allocations {
		if !domain.ValidID(id) || !inspectionName(allocation.OutputName) || names[allocation.OutputName] != "" {
			return fail()
		}
		names[allocation.OutputName] = id
	}
	d := json.NewDecoder(strings.NewReader(a.Content))
	d.UseNumber()
	token := func(want any) bool { v, e := d.Token(); return e == nil && v == want }
	if !token(json.Delim('{')) {
		return fail()
	}
	remainingValues := maxInspectedValues
	nodes := make([]InspectedNode, 0, len(allocations))
	objects := map[string]map[string]any{}
	fromEndpoint := map[string]bool{}
	order := make([]string, 0, len(allocations))
	seenSections := map[string]bool{}
	for d.More() {
		rawKey, err := d.Token()
		if err != nil {
			return fail()
		}
		section, ok := rawKey.(string)
		if !ok || seenSections[section] {
			return fail()
		}
		if section != root && !(target.AdapterID == "sing-box" && section == "endpoints") {
			return fail()
		}
		seenSections[section] = true
		if !token(json.Delim('[')) {
			return fail()
		}
		for d.More() {
			if len(objects) >= 2*len(allocations) {
				return fail()
			}
			value, err := inspectionValue(d, 2, &remainingValues)
			if err != nil {
				return fail()
			}
			obj, ok := value.(map[string]any)
			if !ok {
				return fail()
			}
			name, ok := obj[nameKey].(string)
			if !ok || !inspectionName(name) || objects[name] != nil {
				return fail()
			}
			objects[name] = obj
			if section == "endpoints" {
				fromEndpoint[name] = true
			}
			order = append(order, name)
		}
		if !token(json.Delim(']')) {
			return fail()
		}
	}
	if !seenSections[root] || !token(json.Delim('}')) {
		return fail()
	}
	if _, err := d.Token(); err != io.EOF {
		return fail()
	}
	used := map[string]bool{}
	for _, name := range order {
		id := names[name]
		if id == "" {
			continue
		}
		obj := objects[name]
		var outer map[string]any
		var network any
		if present(obj, "detour") {
			if fromEndpoint[name] {
				return fail()
			}
			tag, valid := obj["detour"].(string)
			outer = objects[tag]
			if target.AdapterID != "sing-box" || obj["type"] != "shadowsocks" || !valid ||
				outer == nil || fromEndpoint[tag] || used[tag] || names[tag] != "" || !validShadowTLSInspection(outer) ||
				outer["server"] != obj["server"] || outer["server_port"] != obj["server_port"] {
				return fail()
			}
			if value, exists := obj["network"]; exists {
				if value != "tcp" || present(obj, "udp_over_tcp") {
					return fail()
				}
				network = value
			}
			delete(obj, "detour")
			delete(obj, "network")
			used[tag] = true
		}
		var secrets []string
		var ok bool
		if fromEndpoint[name] {
			secrets, ok = inspectionEndpointShape(obj)
		} else {
			secrets, ok = inspectionNodeShape(target.AdapterID, obj)
		}
		if !ok {
			return fail()
		}
		if outer != nil {
			if password, _ := outer["password"].(string); password != "" {
				secrets = append(secrets, password)
			}
			delete(outer, nameKey)
			obj["shadowtls"] = outer
			if network != nil {
				obj["network"] = network
			}
		}
		delete(obj, nameKey)
		canonical, err := json.Marshal(obj)
		if err != nil {
			return fail()
		}
		nodes = append(nodes, InspectedNode{id: id, name: name, settings: canonical, secrets: secrets})
	}
	if len(nodes) != len(allocations) || len(nodes)+len(used) != len(objects) {
		return fail()
	}
	return nodes, nil
}
func validShadowTLSInspection(node map[string]any) bool {
	if node["type"] != "shadowtls" || !keysOnly(node, "tag", "type", "server", "server_port", "version", "password", "tls") ||
		!str(node, "server", true) || !str(node, "password", false) {
		return false
	}
	tls, ok := object(node, "tls")
	if !ok || !keysOnly(tls, "enabled", "server_name") || !truth(tls, "enabled", true) || !str(tls, "server_name", false) {
		return false
	}
	version, _ := node["version"].(json.Number)
	port, _ := node["server_port"].(json.Number)
	versionNumber, verr := strconv.Atoi(string(version))
	portNumber, perr := strconv.Atoi(string(port))
	password, _ := node["password"].(string)
	serverName, _ := tls["server_name"].(string)
	shadow := domain.ShadowTLSClient{Version: versionNumber, Password: password, ServerName: serverName}
	return verr == nil && perr == nil && domain.ValidateConnection(shadow.Connection(node["server"].(string), portNumber)) == nil
}

func inspectionName(s string) bool {
	if len(s) == 0 || len(s) > 240 || strings.TrimSpace(s) == "" {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// Token walk rejects duplicate keys before canonicalization, bounded in depth
// and per-object shape. Only one node object is materialized at a time.
func inspectionValue(d *json.Decoder, depth int, remaining *int) (any, error) {
	if depth > maxInspectedDepth || *remaining <= 0 {
		return nil, ErrNodeInspectionUnavailable
	}
	*remaining--
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch t {
	case json.Delim('{'):
		m := map[string]any{}
		for d.More() {
			if len(m) >= 32 {
				return nil, ErrNodeInspectionUnavailable
			}
			k, e := d.Token()
			if e != nil {
				return nil, e
			}
			key, ok := k.(string)
			if !ok {
				return nil, ErrNodeInspectionUnavailable
			}
			if _, exists := m[key]; exists {
				return nil, ErrNodeInspectionUnavailable
			}
			v, e := inspectionValue(d, depth+1, remaining)
			if e != nil {
				return nil, e
			}
			m[key] = v
		}
		end, e := d.Token()
		if e != nil || end != json.Delim('}') {
			return nil, ErrNodeInspectionUnavailable
		}
		return m, nil
	case json.Delim('['):
		a := []any{}
		for d.More() {
			v, e := inspectionValue(d, depth+1, remaining)
			if e != nil {
				return nil, e
			}
			a = append(a, v)
		}
		end, e := d.Token()
		if e != nil || end != json.Delim(']') {
			return nil, ErrNodeInspectionUnavailable
		}
		return a, nil
	default:
		if _, bad := t.(json.Delim); bad {
			return nil, ErrNodeInspectionUnavailable
		}
		return t, nil
	}
}
func keysOnly(m map[string]any, keys ...string) bool {
	for k := range m {
		found := false
		for _, allowed := range keys {
			if k == allowed {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
func str(m map[string]any, k string, required bool) bool {
	v, ok := m[k]
	if !ok {
		return !required
	}
	_, ok = v.(string)
	return ok
}
func truth(m map[string]any, k string, required bool) bool {
	v, ok := m[k]
	if !ok {
		return !required
	}
	return v == true
}
func stringsArray(m map[string]any, k string) bool {
	v, ok := m[k]
	if !ok {
		return true
	}
	a, ok := v.([]any)
	if !ok {
		return false
	}
	for _, x := range a {
		if _, ok := x.(string); !ok {
			return false
		}
	}
	return true
}
func object(m map[string]any, k string) (map[string]any, bool) {
	v, ok := m[k].(map[string]any)
	return v, ok
}
func optionalStrings(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if !str(m, k, false) {
			return false
		}
	}
	return true
}
func present(m map[string]any, k string) bool { _, ok := m[k]; return ok }
func portValue(v any) bool {
	n, ok := v.(json.Number)
	if !ok {
		return false
	}
	s := string(n)
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	p, e := strconv.Atoi(s)
	return e == nil && p >= 1 && p <= 65535
}
func headerShape(m map[string]any, k string) bool {
	if !present(m, k) {
		return true
	}
	h, ok := object(m, k)
	if !ok {
		return false
	}
	for _, value := range h {
		if _, ok := value.(string); !ok {
			return false
		}
	}
	return true
}

func inspectionNodeShape(adapter string, m map[string]any) ([]string, bool) {
	secrets := []string{}
	protect := func(o map[string]any, keys ...string) {
		for _, k := range keys {
			if v, ok := o[k].(string); ok && v != "" {
				secrets = append(secrets, v)
			}
		}
	}
	protectHeaders := func(o map[string]any) {
		if headers, ok := object(o, "headers"); ok {
			for key := range headers {
				if !strings.EqualFold(key, "Host") {
					protect(headers, key)
				}
			}
		}
	}
	name, port := "name", "port"
	if adapter == "sing-box" {
		name, port = "tag", "server_port"
	}
	if !str(m, name, true) || !str(m, "type", true) {
		return nil, false
	}
	kind := m["type"].(string)
	if kind == "tailscale" {
		if adapter != "mihomo" ||
			!keysOnly(m, "name", "type", "udp", "auth-key", "control-url", "hostname", "state-dir", "accept-routes", "exit-node", "exit-node-allow-lan-access") ||
			!optionalStrings(m, "auth-key", "control-url", "hostname", "state-dir", "exit-node") ||
			!optionalBools(m, "udp", "accept-routes", "exit-node-allow-lan-access") {
			return nil, false
		}
		protect(m, "auth-key")
		return secrets, true
	}
	if !str(m, "server", true) || !portValue(m[port]) {
		return nil, false
	}
	if kind == "snell" {
		if adapter != "sing-box" || !keysOnly(m, name, "type", "server", port, "version", "psk", "userkey", "reuse", "network", "obfs_mode", "obfs_host", "mode") ||
			!str(m, "psk", true) || !optionalStrings(m, "userkey", "network", "obfs_mode", "obfs_host", "mode") {
			return nil, false
		}
		version, ok := m["version"].(json.Number)
		if !ok {
			return nil, false
		}
		versionNumber, err := strconv.Atoi(string(version))
		if err != nil {
			return nil, false
		}
		var options domain.SnellOptions
		options.Version = versionNumber
		options.UserKey, _ = m["userkey"].(string)
		options.Network, _ = m["network"].(string)
		options.ObfsMode, _ = m["obfs_mode"].(string)
		options.ObfsHost, _ = m["obfs_host"].(string)
		options.Mode, _ = m["mode"].(string)
		if present(m, "reuse") {
			options.Reuse, ok = m["reuse"].(bool)
			if !ok {
				return nil, false
			}
		}
		portNumber, _ := strconv.Atoi(string(m[port].(json.Number)))
		connection := domain.Connection{Protocol: kind, Host: m["server"].(string), Port: portNumber,
			Password: m["psk"].(string), Snell: &options}
		if domain.ValidateConnection(connection) != nil {
			return nil, false
		}
		protect(m, "psk", "userkey")
		return secrets, true
	}
	if kind == "ssh" {
		if adapter != "sing-box" || !keysOnly(m, name, "type", "server", port, "user", "password", "host_key", "private_key", "private_key_passphrase", "host_key_algorithms", "cipher", "mac", "kex_algorithm", "client_version") {
			return nil, false
		}
		keys, ok := m["host_key"].([]any)
		if !ok || len(keys) == 0 || !str(m, "user", true) || !optionalStrings(m, "password", "private_key", "private_key_passphrase") {
			return nil, false
		}
		hostKeys := make([]string, 0, len(keys))
		for _, value := range keys {
			key, ok := value.(string)
			if !ok || strings.ContainsAny(key, "\r\n") || len(strings.Fields(key)) < 2 {
				return nil, false
			}
			hostKeys = append(hostKeys, key)
		}
		portNumber, _ := strconv.Atoi(string(m[port].(json.Number)))
		c := domain.Connection{Protocol: kind, Host: m["server"].(string), Port: portNumber,
			Username: m["user"].(string), SSHHostKey: strings.Join(hostKeys, "\n")}
		c.Password, _ = m["password"].(string)
		c.SSHPrivateKey, _ = m["private_key"].(string)
		c.SSHPrivateKeyPassphrase, _ = m["private_key_passphrase"].(string)
		algorithms := &domain.SSHAlgorithms{}
		for key, destination := range map[string]*[]string{"host_key_algorithms": &algorithms.HostKeyAlgorithms,
			"cipher": &algorithms.Ciphers, "mac": &algorithms.MACs, "kex_algorithm": &algorithms.KeyExchanges} {
			if !present(m, key) {
				continue
			}
			if !stringsArray(m, key) {
				return nil, false
			}
			for _, value := range m[key].([]any) {
				*destination = append(*destination, value.(string))
			}
		}
		if !str(m, "client_version", false) {
			return nil, false
		}
		algorithms.ClientVersion, _ = m["client_version"].(string)
		c.SSHAlgorithms = algorithms
		if domain.ValidateConnection(c) != nil {
			return nil, false
		}
		protect(m, "password", "private_key", "private_key_passphrase")
		return secrets, true
	}
	isUoTVersion := func(value any) bool {
		return value == json.Number("1") || value == json.Number("2")
	}
	if present(m, "udp_over_tcp") {
		option, ok := object(m, "udp_over_tcp")
		if adapter != "sing-box" || kind != "socks" && kind != "shadowsocks" && kind != "naive" || kind == "socks" && m["version"] != "5" ||
			!ok || !keysOnly(option, "enabled", "version") || !truth(option, "enabled", true) ||
			!isUoTVersion(option["version"]) || present(m, "multiplex") {
			return nil, false
		}
	}
	if present(m, "udp-over-tcp") || present(m, "udp-over-tcp-version") {
		if adapter != "mihomo" || kind != "ss" || !truth(m, "udp-over-tcp", true) ||
			!truth(m, "udp", true) || !isUoTVersion(m["udp-over-tcp-version"]) {
			return nil, false
		}
	}
	if present(m, "udp") {
		if adapter != "mihomo" || kind == "http" || !truth(m, "udp", false) {
			return nil, false
		}
	}

	if present(m, "multiplex") {
		mux, ok := object(m, "multiplex")
		if adapter != "sing-box" || !has([]string{"vless", "vmess", "trojan", "shadowsocks"}, kind) ||
			!ok || !keysOnly(mux, "enabled", "protocol", "padding", "max_connections", "min_streams", "max_streams", "brutal") ||
			!truth(mux, "enabled", true) || !truth(mux, "padding", false) && mux["padding"] != false ||
			!inspectionBoundedIntegers(mux, 65535, "max_connections", "min_streams", "max_streams") ||
			present(mux, "max_streams") && (present(mux, "max_connections") || present(mux, "min_streams")) {
			return nil, false
		}
		if present(mux, "brutal") {
			brutal, ok := object(mux, "brutal")
			if !ok || !keysOnly(brutal, "enabled", "up_mbps", "down_mbps") || !truth(brutal, "enabled", true) {
				return nil, false
			}
			up, upOK := brutal["up_mbps"].(json.Number)
			down, downOK := brutal["down_mbps"].(json.Number)
			upMbps, upErr := strconv.Atoi(string(up))
			downMbps, downErr := strconv.Atoi(string(down))
			if !upOK || !downOK || upErr != nil || downErr != nil ||
				!(domain.TCPBrutalOptions{UpMbps: upMbps, DownMbps: downMbps}).ValidBandwidth() {
				return nil, false
			}
		}

		if present(mux, "protocol") && mux["protocol"] != "smux" && mux["protocol"] != "yamux" && mux["protocol"] != "h2mux" {
			return nil, false
		}
	}
	if kind == "naive" {
		tls, ok := object(m, "tls")
		if adapter != "sing-box" || !keysOnly(m, name, "type", "server", port, "username", "password", "tls", "udp_over_tcp", "quic", "quic_congestion_control", "insecure_concurrency", "extra_headers", "stream_receive_window", "quic_session_receive_window") ||
			!ok || !keysOnly(tls, "enabled", "server_name", "ech") || !truth(tls, "enabled", true) || !str(tls, "server_name", false) ||
			!str(m, "username", true) || !str(m, "password", true) {
			return nil, false
		}
		portNumber, _ := strconv.Atoi(string(m[port].(json.Number)))
		serverName, _ := tls["server_name"].(string)
		c := domain.Connection{Protocol: kind, Host: m["server"].(string), Port: portNumber,
			Username: m["username"].(string), Password: m["password"].(string), TLS: &domain.TLSOptions{Enabled: true, ServerName: serverName}}
		if present(tls, "ech") {
			config, valid := singBoxInspectedECH(tls)
			if !valid {
				return nil, false
			}
			c.TLS.ECHConfig = config
		}
		if present(m, "extra_headers") {
			headers, ok := object(m, "extra_headers")
			if !ok {
				return nil, false
			}
			c.NaiveHeaders = make(map[string]string, len(headers))
			for name, value := range headers {
				text, ok := value.(string)
				if !ok {
					return nil, false
				}
				c.NaiveHeaders[name] = text
				protect(headers, name)
			}
		}
		if !str(m, "quic_congestion_control", false) {
			return nil, false
		}
		if !inspectionBoundedIntegers(m, domain.MaxNaiveReceiveWindow, "stream_receive_window", "quic_session_receive_window") {
			return nil, false
		}
		if !inspectionBoundedIntegers(m, domain.MaxNaiveConcurrency, "insecure_concurrency") {
			return nil, false
		}
		concurrency, _ := m["insecure_concurrency"].(json.Number)
		tunnels, _ := strconv.ParseUint(string(concurrency), 10, 31)
		c.NaiveConcurrency = uint32(tunnels)
		window, _ := m["stream_receive_window"].(json.Number)
		sessionWindow, _ := m["quic_session_receive_window"].(json.Number)
		streamBytes, _ := strconv.ParseUint(string(window), 10, 31)
		sessionBytes, _ := strconv.ParseUint(string(sessionWindow), 10, 31)
		c.NaiveReceiveWindow = uint32(streamBytes)
		c.NaiveQUICSessionReceiveWindow = uint32(sessionBytes)
		c.NaiveQUICCongestionControl, _ = m["quic_congestion_control"].(string)
		if present(m, "quic") {
			var valid bool
			c.NaiveQUIC, valid = m["quic"].(bool)
			if !valid {
				return nil, false
			}
		}
		if domain.ValidateConnection(c) != nil {
			return nil, false
		}
		protect(m, "password")
		return secrets, true
	}
	if kind == "http" || (adapter == "mihomo" && kind == "socks5") || (adapter == "sing-box" && kind == "socks") {
		allowed := []string{name, "type", "server", port, "username", "password"}
		pairedCredentials := present(m, "username") == present(m, "password")
		if kind == "http" {
			allowed = append(allowed, "tls")
			if adapter == "sing-box" && present(m, "tls") {
				tls, ok := object(m, "tls")
				if !ok || !keysOnly(tls, "enabled", "server_name", "fragment", "fragment_fallback_delay", "record_fragment", "kernel_tx", "kernel_rx", "spoof", "spoof_method") || !truth(tls, "enabled", true) || !str(tls, "server_name", false) || !validSingBoxTLSAdvanced(tls) {
					return nil, false
				}
			}
			if adapter == "mihomo" {
				allowed = append(allowed, "sni", "fingerprint")
				if !truth(m, "tls", false) || !str(m, "sni", false) || !str(m, "fingerprint", false) || (present(m, "sni") || present(m, "fingerprint")) && !present(m, "tls") {
					return nil, false
				}
			}
		} else if adapter == "mihomo" && kind == "socks5" {
			allowed = append(allowed, "udp")
		} else if adapter == "sing-box" {
			allowed = append(allowed, "version", "udp_over_tcp")
			switch m["version"] {
			case "5":
			case "4", "4a":
				allowed = append(allowed, "network")
				if m["network"] != "tcp" {
					return nil, false
				}
				pairedCredentials = !present(m, "password")
			default:
				return nil, false
			}
		}
		if !keysOnly(m, allowed...) || !optionalStrings(m, "username", "password") || !pairedCredentials {
			return nil, false
		}
		protect(m, "username", "password")
		return secrets, true
	}
	if (adapter == "mihomo" && kind == "ss") || (adapter == "sing-box" && kind == "shadowsocks") {
		method := "cipher"
		allowed := []string{name, "type", "server", port, method, "password", "udp", "udp-over-tcp", "udp-over-tcp-version", "plugin", "plugin-opts"}
		if adapter == "sing-box" {
			method = "method"
			allowed = []string{name, "type", "server", port, method, "password", "multiplex", "udp_over_tcp", "plugin", "plugin_opts"}
		}
		if !keysOnly(m, allowed...) || !str(m, method, true) || !str(m, "password", true) || !str(m, "plugin", false) {
			return nil, false
		}
		if adapter == "sing-box" {
			if present(m, "plugin_opts") && (!present(m, "plugin") || !str(m, "plugin_opts", true)) {
				return nil, false
			}
		} else if present(m, "plugin-opts") {
			opts, ok := object(m, "plugin-opts")
			if !present(m, "plugin") || !ok || !keysOnly(opts, "mode", "host") || !str(opts, "mode", true) || !str(opts, "host", false) {
				return nil, false
			}
		}
		protect(m, "password")
		return secrets, true
	}

	if kind == "hysteria" || kind == "hysteria2" || kind == "anytls" || kind == "tuic" {
		credKey := "password"
		if adapter == "sing-box" && kind == "hysteria" {
			credKey = "auth_str"
		}
		allowed := []string{name, "type", "server", port, credKey}
		if kind == "tuic" {
			if !str(m, "uuid", true) {
				return nil, false
			}
			allowed = append(allowed, "uuid")
			protect(m, "uuid")
		}

		if !str(m, credKey, true) {
			return nil, false
		}
		if adapter == "sing-box" {
			tls, ok := object(m, "tls")
			if !ok || !keysOnly(tls, "enabled", "server_name", "alpn", "ech", "fragment", "fragment_fallback_delay", "record_fragment", "kernel_tx", "kernel_rx", "spoof", "spoof_method") || !truth(tls, "enabled", true) || !str(tls, "server_name", false) || !stringsArray(tls, "alpn") || !validSingBoxTLSAdvanced(tls) {
				return nil, false
			}
			if present(tls, "ech") {
				if _, valid := singBoxInspectedECH(tls); !valid {
					return nil, false
				}
			}
			allowed = append(allowed, "tls")
			if kind == "tuic" {
				allowed = append(allowed, "congestion_control", "udp_relay_mode", "udp_over_stream", "heartbeat", "zero_rtt_handshake", "network", "initial_packet_size", "disable_path_mtu_discovery")
				if !optionalStrings(m, "congestion_control", "udp_relay_mode", "heartbeat", "network") || !truth(m, "udp_over_stream", false) || !truth(m, "zero_rtt_handshake", false) || !truth(m, "disable_path_mtu_discovery", false) || !inspectionBoundedIntegers(m, 1452, "initial_packet_size") {
					return nil, false
				}
			}
			if kind == "hysteria" {
				allowed = append(allowed, "obfs", "up_mbps", "down_mbps", "network", "server_ports", "hop_interval")
				if !str(m, "obfs", false) || !inspectionBoundedIntegers(m, 1000000, "up_mbps", "down_mbps") || !stringsArray(m, "network") || !stringsArray(m, "server_ports") || !str(m, "hop_interval", false) {
					return nil, false
				}
				protect(m, "obfs")
			}
			if kind == "hysteria2" {
				allowed = append(allowed, "obfs", "up_mbps", "down_mbps", "server_ports", "hop_interval", "initial_packet_size", "disable_path_mtu_discovery", "bbr_profile")
				if present(m, "obfs") {
					o, ok := object(m, "obfs")
					if !ok || !keysOnly(o, "type", "password", "min_packet_size", "max_packet_size") || !inspectionBoundedIntegers(o, 2048, "min_packet_size", "max_packet_size") || (o["type"] != "salamander" && o["type"] != "gecko") || !str(o, "password", true) {
						return nil, false
					}
					protect(o, "password")
				}
				if !inspectionBoundedIntegers(m, 1000000, "up_mbps", "down_mbps") || !inspectionBoundedIntegers(m, 1452, "initial_packet_size") || !truth(m, "disable_path_mtu_discovery", false) || !str(m, "hop_interval", false) || !str(m, "bbr_profile", false) || !stringsArray(m, "server_ports") {
					return nil, false
				}
			}
		} else {
			allowed = append(allowed, "udp", "sni", "alpn", "ech-opts", "fingerprint")
			if kind == "anytls" {
				allowed = append(allowed, "idle-session-check-interval", "idle-session-timeout", "min-idle-session")
				if !inspectionBoundedIntegers(m, 86400, "idle-session-check-interval", "idle-session-timeout", "min-idle-session") {
					return nil, false
				}
			}
			if kind == "tuic" {
				allowed = append(allowed, "congestion-controller", "udp-relay-mode", "reduce-rtt")
				if !optionalStrings(m, "congestion-controller", "udp-relay-mode") || !truth(m, "reduce-rtt", false) {
					return nil, false
				}
			}
			if !str(m, "sni", false) || !str(m, "fingerprint", false) || !stringsArray(m, "alpn") {
				return nil, false
			}
			if present(m, "ech-opts") {
				ech, ok := object(m, "ech-opts")
				config, _ := ech["config"].(string)
				if !ok || !keysOnly(ech, "enable", "config") || !truth(ech, "enable", true) || domain.ValidatePublicECHConfig(config) != nil {
					return nil, false
				}
			}
			if kind == "hysteria" {
				allowed = append(allowed, "obfs", "up", "down", "network", "ports", "hop-interval")
				if !optionalStrings(m, "obfs", "network", "ports") || !inspectionBoundedIntegers(m, 1000000, "up", "down") || !inspectionBoundedIntegers(m, 86400, "hop-interval") {
					return nil, false
				}
				protect(m, "obfs")
			}
			if kind == "hysteria2" {
				allowed = append(allowed, "obfs", "obfs-password", "obfs-min-packet-size", "obfs-max-packet-size", "up", "down", "ports", "hop-interval")
				if present(m, "obfs") || present(m, "obfs-password") {
					if (m["obfs"] != "salamander" && m["obfs"] != "gecko") || !str(m, "obfs-password", true) {
						return nil, false
					}
					if m["obfs"] == "gecko" {
						if !inspectionBoundedIntegers(m, 2048, "obfs-min-packet-size", "obfs-max-packet-size") {
							return nil, false
						}
						minValue, maxValue := int64(512), int64(1200)
						if min, ok := m["obfs-min-packet-size"].(json.Number); ok {
							minValue, _ = min.Int64()
						}
						if max, ok := m["obfs-max-packet-size"].(json.Number); ok {
							maxValue, _ = max.Int64()
						}
						if minValue < 1 || maxValue < minValue {
							return nil, false
						}
					} else if present(m, "obfs-min-packet-size") || present(m, "obfs-max-packet-size") {
						return nil, false
					}
					protect(m, "obfs-password")
				} else if present(m, "obfs-min-packet-size") || present(m, "obfs-max-packet-size") {
					return nil, false
				}
				if !inspectionBoundedIntegers(m, 1000000, "up", "down") || !inspectionBoundedIntegers(m, 86400, "hop-interval") || !str(m, "ports", false) {
					return nil, false
				}
			}
		}
		if !keysOnly(m, allowed...) {
			return nil, false
		}
		protect(m, credKey)
		return secrets, true
	}

	credential := "uuid"
	if kind == "trojan" {
		credential = "password"
	}
	if (kind != "vless" && kind != "trojan" && kind != "vmess") || !str(m, credential, true) {
		return nil, false
	}
	protect(m, credential)
	if adapter == "mihomo" {
		if kind == "vmess" {
			if m["alterId"] != json.Number("0") || !str(m, "cipher", true) || present(m, "flow") || present(m, "reality-opts") {
				return nil, false
			}
		} else if present(m, "alterId") || present(m, "cipher") {
			return nil, false
		}
		serverName := "servername"
		if kind == "trojan" {
			serverName = "sni"
			for _, k := range []string{"tls", "flow", "packet-encoding", "reality-opts"} {
				if present(m, k) {
					return nil, false
				}
			}
		}
		if !keysOnly(m, name, "type", "server", port, "udp", credential, "alterId", "cipher", "packet-encoding", "flow", "tls", serverName, "client-fingerprint", "fingerprint", "alpn", "reality-opts", "ech-opts", "network", "ws-opts", "grpc-opts") || !optionalStrings(m, "packet-encoding", "flow", serverName, "client-fingerprint", "fingerprint", "network") || !truth(m, "tls", false) || !stringsArray(m, "alpn") {
			return nil, false
		}
		for _, k := range []string{"servername", "client-fingerprint", "fingerprint", "alpn", "reality-opts", "ech-opts"} {
			if kind != "trojan" && present(m, k) && !present(m, "tls") {
				return nil, false
			}
		}
		if present(m, "ech-opts") {
			ech, ok := object(m, "ech-opts")
			config, _ := ech["config"].(string)
			if !ok || !keysOnly(ech, "enable", "config") || !truth(ech, "enable", true) ||
				present(m, "reality-opts") || domain.ValidatePublicECHConfig(config) != nil {
				return nil, false
			}
		}

		if present(m, "reality-opts") {
			r, ok := object(m, "reality-opts")
			if !ok || !keysOnly(r, "public-key", "short-id") || !str(r, "public-key", true) || !str(r, "short-id", true) {
				return nil, false
			}
			protect(r, "short-id")
		}
		network, _ := m["network"].(string)
		switch network {
		case "":
			if present(m, "network") || present(m, "ws-opts") || present(m, "grpc-opts") {
				return nil, false
			}
		case "tcp":
			if present(m, "ws-opts") || present(m, "grpc-opts") {
				return nil, false
			}
		case "ws":
			w, ok := object(m, "ws-opts")
			if !ok || present(m, "grpc-opts") || !keysOnly(w, "path", "headers", "v2ray-http-upgrade", "max-early-data", "early-data-header-name") || !inspectionBoundedIntegers(w, 65535, "max-early-data") || !str(w, "early-data-header-name", false) || !str(w, "path", true) || !headerShape(w, "headers") || !truth(w, "v2ray-http-upgrade", false) {
				return nil, false
			}
			protectHeaders(w)
		case "grpc":
			g, ok := object(m, "grpc-opts")
			if !ok || present(m, "ws-opts") || !keysOnly(g, "grpc-service-name") || !str(g, "grpc-service-name", true) {
				return nil, false
			}
		default:
			return nil, false
		}
	} else {
		if kind == "vmess" {
			if m["alter_id"] != json.Number("0") || !str(m, "security", true) || present(m, "flow") {
				return nil, false
			}
			if tls, ok := object(m, "tls"); ok && present(tls, "reality") {
				return nil, false
			}
		} else if present(m, "alter_id") || present(m, "security") {
			return nil, false
		}
		if kind == "trojan" {
			if !present(m, "tls") || present(m, "flow") || present(m, "packet_encoding") {
				return nil, false
			}
			if tls, ok := object(m, "tls"); ok && present(tls, "reality") {
				return nil, false
			}
		}
		if !keysOnly(m, name, "type", "server", port, credential, "alter_id", "security", "packet_encoding", "flow", "tls", "transport", "multiplex") || !optionalStrings(m, "packet_encoding", "flow") {
			return nil, false
		}
		if present(m, "tls") {
			t, ok := object(m, "tls")
			if !ok || !keysOnly(t, "enabled", "server_name", "alpn", "utls", "reality", "ech", "fragment", "fragment_fallback_delay", "record_fragment", "kernel_tx", "kernel_rx", "spoof", "spoof_method") || !truth(t, "enabled", true) || !str(t, "server_name", false) || !stringsArray(t, "alpn") || !validSingBoxTLSAdvanced(t) {
				return nil, false
			}
			if present(t, "ech") {
				if _, valid := singBoxInspectedECH(t); !valid || present(t, "reality") {
					return nil, false
				}
			}

			if present(t, "utls") {
				u, ok := object(t, "utls")
				if !ok || !keysOnly(u, "enabled", "fingerprint") || !truth(u, "enabled", true) || !str(u, "fingerprint", true) {
					return nil, false
				}
			}
			if present(t, "reality") {
				r, ok := object(t, "reality")
				if !ok || !keysOnly(r, "enabled", "public_key", "short_id") || !truth(r, "enabled", true) || !str(r, "public_key", true) || !str(r, "short_id", true) {
					return nil, false
				}
				protect(r, "short_id")
			}
		}
		if present(m, "transport") {
			t, ok := object(m, "transport")
			if !ok || !str(t, "type", true) {
				return nil, false
			}
			switch t["type"] {
			case "ws":
				if !keysOnly(t, "type", "path", "headers", "max_early_data", "early_data_header_name") || !inspectionBoundedIntegers(t, 65535, "max_early_data") || !str(t, "early_data_header_name", false) || !str(t, "path", true) || !headerShape(t, "headers") {
					return nil, false
				}
				protectHeaders(t)
			case "http":
				if !keysOnly(t, "type", "path", "host", "headers", "method", "idle_timeout", "ping_timeout") || !optionalStrings(t, "path", "method", "idle_timeout", "ping_timeout") || !stringsArray(t, "host") || !headerShape(t, "headers") {
					return nil, false
				}
				protectHeaders(t)
			case "quic":
				if !keysOnly(t, "type") {
					return nil, false
				}
			case "httpupgrade":
				if !keysOnly(t, "type", "path", "host", "headers") || !str(t, "path", true) || !str(t, "host", true) || !headerShape(t, "headers") {
					return nil, false
				}
				protectHeaders(t)
			case "grpc":
				if !keysOnly(t, "type", "service_name", "idle_timeout", "ping_timeout", "permit_without_stream") || !str(t, "service_name", true) || !optionalStrings(t, "idle_timeout", "ping_timeout") || !truth(t, "permit_without_stream", false) {
					return nil, false
				}
			default:
				return nil, false
			}
		}
	}
	return secrets, true
}

func inspectionBoundedIntegers(m map[string]any, max int, keys ...string) bool {
	for _, key := range keys {
		if v, exists := m[key]; exists {
			number, ok := v.(json.Number)
			if !ok {
				return false
			}
			n, err := strconv.Atoi(string(number))
			if err != nil || n < 0 || n > max {
				return false
			}
		}
	}
	return true
}

func singBoxInspectedECH(tls map[string]any) (string, bool) {
	ech, ok := object(tls, "ech")
	lines, valid := ech["config"].([]any)
	if !ok || !keysOnly(ech, "enabled", "config") || !truth(ech, "enabled", true) ||
		!valid || !stringsArray(ech, "config") {
		return "", false
	}
	pemLines := make([]string, 0, len(lines))
	for _, line := range lines {
		pemLines = append(pemLines, line.(string))
	}
	block, rest := pem.Decode([]byte(strings.Join(pemLines, "\n")))
	if block == nil || block.Type != "ECH CONFIGS" || len(block.Headers) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return "", false
	}
	config := base64.StdEncoding.EncodeToString(block.Bytes)
	return config, domain.ValidatePublicECHConfig(config) == nil
}

func validSingBoxTLSAdvanced(tls map[string]any) bool {
	if !truth(tls, "fragment", false) || !str(tls, "fragment_fallback_delay", false) ||
		!truth(tls, "record_fragment", false) || !truth(tls, "kernel_tx", false) || !truth(tls, "kernel_rx", false) ||
		!str(tls, "spoof", false) || !str(tls, "spoof_method", false) {
		return false
	}
	if present(tls, "fragment_fallback_delay") && !present(tls, "fragment") {
		return false
	}
	if present(tls, "spoof_method") && !present(tls, "spoof") {
		return false
	}
	return true
}

func optionalBools(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, exists := m[k]; exists {
			if _, ok := v.(bool); !ok {
				return false
			}
		}
	}
	return true
}

func optionalUint64s(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, exists := m[k]; exists {
			n, ok := v.(json.Number)
			if !ok {
				return false
			}
			if _, err := strconv.ParseUint(string(n), 10, 64); err != nil {
				return false
			}
		}
	}
	return true
}

func optionalInt64s(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, exists := m[k]; exists {
			n, ok := v.(json.Number)
			if !ok {
				return false
			}
			if _, err := strconv.ParseInt(string(n), 10, 64); err != nil {
				return false
			}
		}
	}
	return true
}

func optionalStringArrays(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if !stringsArray(m, k) {
			return false
		}
	}
	return true
}

func uint8Array(m map[string]any, k string) bool {
	v, ok := m[k]
	if !ok {
		return true
	}
	a, ok := v.([]any)
	if !ok {
		return false
	}
	for _, x := range a {
		n, ok := x.(json.Number)
		if !ok {
			return false
		}
		val, err := strconv.Atoi(string(n))
		if err != nil || val < 0 || val > 255 {
			return false
		}
	}
	return true
}

func inspectionEndpointShape(m map[string]any) ([]string, bool) {
	if !str(m, "tag", true) || !str(m, "type", true) {
		return nil, false
	}
	secrets := []string{}
	protect := func(o map[string]any, keys ...string) {
		for _, k := range keys {
			if v, ok := o[k].(string); ok && v != "" {
				secrets = append(secrets, v)
			} else if arr, ok := o[k].([]any); ok {
				for _, item := range arr {
					if s, ok := item.(string); ok && s != "" {
						secrets = append(secrets, s)
					}
				}
			}
		}
	}
	switch m["type"] {
	case "wireguard":
		if !keysOnly(m, "type", "tag", "system", "address", "private_key", "peers", "mtu") ||
			!present(m, "address") || !stringsArray(m, "address") ||
			!str(m, "private_key", true) ||
			!inspectionBoundedIntegers(m, 65535, "mtu") {
			return nil, false
		}
		if present(m, "system") {
			if b, ok := m["system"].(bool); !ok || b {
				return nil, false
			}
		}
		peers, ok := m["peers"].([]any)
		if !ok || len(peers) == 0 {
			return nil, false
		}
		protect(m, "private_key")
		for _, rawPeer := range peers {
			peer, ok := rawPeer.(map[string]any)
			if !ok ||
				!keysOnly(peer, "public_key", "address", "port", "allowed_ips", "reserved", "pre_shared_key", "persistent_keepalive_interval") ||
				!str(peer, "public_key", true) || !str(peer, "address", true) ||
				!portValue(peer["port"]) ||
				!present(peer, "allowed_ips") || !stringsArray(peer, "allowed_ips") ||
				!uint8Array(peer, "reserved") ||
				!str(peer, "pre_shared_key", false) ||
				!inspectionBoundedIntegers(peer, 65535, "persistent_keepalive_interval") {
				return nil, false
			}
			protect(peer, "pre_shared_key")
		}
		return secrets, true
	case "openvpn-client":
		if !keysOnly(m,
			"type", "tag", "server", "server_port", "servers", "username", "password", "detour",
			"disable_tcp_keep_alive", "tcp_fast_open", "tcp_keep_alive", "tcp_keep_alive_interval",
			"connect_timeout", "udp_fragment", "bind_interface", "inet4_bind_address", "inet6_bind_address",
			"bind_address_no_port", "protect_path", "routing_mark", "reuse_addr", "netns", "tcp_multi_path",
			"network_strategy", "network_type", "fallback_network_type", "fallback_delay", "domain_resolver",
			"udp_mapping", "udp_filtering", "udp_nat_max",
			"mode", "network", "name", "system", "mtu", "remote_random",
			"address", "peer_address", "peer_address_ipv6", "topology",
			"auth_retry", "static_challenge", "static_challenge_echo",
			"static_key", "static_key_path", "key_direction", "tls",
			"cipher", "data_ciphers", "data_ciphers_fallback", "auth",
			"mss_fix", "mss_fix_disabled", "mss_fix_mode", "fragment",
			"replay_window", "replay_window_time",
			"compression", "compression_lzo", "allow_compression",
			"route_no_pull", "pull_filters", "routes", "route_gateway", "route_metric",
			"redirect_gateway", "redirect_gateway_flags", "redirect_private", "block_ipv6",
			"ping_interval", "ping_restart", "ping_restart_disabled",
			"renegotiate_interval", "renegotiate_disabled", "renegotiate_bytes", "renegotiate_packets",
			"tls_timeout", "handshake_window", "explicit_exit_notify", "udp_timeout",
		) {
			return nil, false
		}
		hasServer := present(m, "server")
		hasServers := present(m, "servers")
		if hasServer == hasServers {
			return nil, false
		}
		if hasServer {
			if !str(m, "server", true) || !portValue(m["server_port"]) {
				return nil, false
			}
		} else {
			if present(m, "server_port") {
				return nil, false
			}
			servers, ok := m["servers"].([]any)
			if !ok || len(servers) == 0 {
				return nil, false
			}
			for _, rawSrv := range servers {
				srv, ok := rawSrv.(map[string]any)
				if !ok || !keysOnly(srv, "server", "server_port", "network") ||
					!str(srv, "server", true) || !str(srv, "network", false) ||
					(present(srv, "server_port") && !portValue(srv["server_port"])) {
					return nil, false
				}
			}
		}
		if !optionalStrings(m,
			"username", "password", "detour",
			"tcp_keep_alive", "tcp_keep_alive_interval", "connect_timeout",
			"bind_interface", "inet4_bind_address", "inet6_bind_address",
			"protect_path", "routing_mark", "netns", "network_strategy", "fallback_delay",
			"udp_mapping", "udp_filtering",
			"mode", "network", "name", "peer_address", "peer_address_ipv6", "topology",
			"auth_retry", "static_challenge", "static_key_path", "key_direction",
			"cipher", "data_ciphers_fallback", "auth", "mss_fix_mode",
			"replay_window_time", "compression", "compression_lzo", "allow_compression",
			"route_gateway", "ping_interval", "ping_restart", "renegotiate_interval",
			"tls_timeout", "handshake_window", "udp_timeout",
		) || !optionalBools(m,
			"disable_tcp_keep_alive", "tcp_fast_open", "udp_fragment",
			"bind_address_no_port", "reuse_addr", "tcp_multi_path",
			"system", "remote_random", "static_challenge_echo", "mss_fix_disabled",
			"route_no_pull", "redirect_gateway", "redirect_private", "block_ipv6",
			"ping_restart_disabled", "renegotiate_disabled",
		) || !optionalUint64s(m,
			"udp_nat_max", "mtu", "mss_fix", "fragment", "replay_window",
			"renegotiate_bytes", "renegotiate_packets", "explicit_exit_notify",
		) || !optionalInt64s(m, "route_metric") || !optionalStringArrays(m,
			"network_type", "fallback_network_type", "address", "static_key",
			"data_ciphers", "routes", "redirect_gateway_flags",
		) {
			return nil, false
		}
		if present(m, "pull_filters") {
			filters, ok := m["pull_filters"].([]any)
			if !ok {
				return nil, false
			}
			for _, rawPF := range filters {
				pf, ok := rawPF.(map[string]any)
				if !ok || !keysOnly(pf, "action", "text") || !str(pf, "action", true) || !str(pf, "text", true) {
					return nil, false
				}
			}
		}
		if present(m, "domain_resolver") {
			dr, ok := object(m, "domain_resolver")
			if !ok ||
				!keysOnly(dr, "server", "timeout", "strategy", "disable_cache", "disable_optimistic_cache", "rewrite_ttl", "client_subnet", "disableCache", "disableOptimisticCache", "rewriteTtl", "clientSubnet") ||
				!str(dr, "server", true) ||
				!optionalStrings(dr, "timeout", "strategy", "client_subnet", "clientSubnet") ||
				!optionalBools(dr, "disable_cache", "disable_optimistic_cache", "disableCache", "disableOptimisticCache") ||
				!optionalUint64s(dr, "rewrite_ttl", "rewriteTtl") {
				return nil, false
			}
		}
		protect(m, "password", "static_key")
		if present(m, "tls") {
			tls, ok := object(m, "tls")
			if !ok ||
				!keysOnly(tls,
					"server_name", "server_name_type",
					"certificate", "certificate_path",
					"client_certificate", "client_certificate_path",
					"client_key", "client_key_path",
					"peer_fingerprint", "crl_path",
					"remote_certificate_ku", "remote_certificate_eku", "remote_certificate_tls",
					"certificate_profile", "ns_certificate_type",
					"version_min", "version_max", "cipher", "groups", "control_wrap",
				) ||
				!optionalStrings(tls,
					"server_name", "server_name_type",
					"certificate_path", "client_certificate_path", "client_key_path", "crl_path",
					"remote_certificate_eku", "remote_certificate_tls",
					"certificate_profile", "ns_certificate_type",
					"version_min", "version_max", "cipher", "groups",
				) ||
				!optionalStringArrays(tls,
					"certificate", "client_certificate", "client_key", "peer_fingerprint", "remote_certificate_ku",
				) {
				return nil, false
			}
			protect(tls, "client_key")
			if present(tls, "control_wrap") {
				cw, ok := object(tls, "control_wrap")
				if !ok ||
					!keysOnly(cw, "type", "key", "key_path", "direction", "force_cookie") ||
					!optionalStrings(cw, "type", "key_path", "direction") ||
					!stringsArray(cw, "key") ||
					!optionalBools(cw, "force_cookie") {
					return nil, false
				}
				protect(cw, "key")
			}
		}
		return secrets, true
	case "tailscale":
		if !keysOnly(m,
			"type", "tag", "auth_key", "control_url", "hostname", "state_directory",
			"ephemeral", "accept_routes", "exit_node", "exit_node_allow_lan_access",
			"domain_resolver",
		) || !optionalStrings(m,
			"auth_key", "control_url", "hostname", "state_directory", "exit_node", "domain_resolver",
		) || !optionalBools(m,
			"ephemeral", "accept_routes", "exit_node_allow_lan_access",
		) {
			return nil, false
		}
		protect(m, "auth_key")
		return secrets, true
	default:
		return nil, false
	}
}
