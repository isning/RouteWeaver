package render

import (
	"fmt"
	"net"
	"net/netip"
	"routeweaver/internal/domain"
	"strconv"
	"strings"
)

func sanitizePolicyItemName(name string) string {
	r := strings.NewReplacer(",", "，", "=", "＝", "\r", " ", "\n", " ")
	return strings.TrimSpace(r.Replace(name))
}

func quoteConfVal(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return `"` + v + `"`
}

func quoteIfNeeded(v string) string {
	if strings.ContainsAny(v, `, ";`) {
		return quoteConfVal(v)
	}
	return v
}

func isCGNATResolverAddress(addr string) bool {
	ip, err := netip.ParseAddr(strings.TrimSpace(addr))
	return err == nil && netip.MustParsePrefix("100.64.0.0/10").Contains(ip.Unmap())
}

func generalDNSLine(runtime domain.ClientRuntime) (plain []string, doh []string) {
	if runtime.DNS == nil {
		return []string{"system", "223.5.5.5", "1.1.1.1"}, nil
	}
	globalIDs := map[string]bool{}
	for _, id := range []string{runtime.DNS.Final, runtime.DNS.Bootstrap, runtime.DNS.Direct} {
		if id != "" {
			globalIDs[id] = true
		}
	}
	for _, id := range runtime.DNS.Fallback {
		if id != "" {
			globalIDs[id] = true
		}
	}
	ruleScopedOnly := map[string]bool{}
	for _, r := range runtime.DNS.Rules {
		if r.Server != "" && !globalIDs[r.Server] {
			ruleScopedOnly[r.Server] = true
		}
	}
	for _, s := range runtime.DNS.Servers {
		addr := strings.TrimSpace(s.Address)
		if addr == "" || ruleScopedOnly[s.ID] || isCGNATResolverAddress(addr) {
			continue
		}
		switch s.Type {
		case "https", "http3":
			port := s.Port
			if port == 0 {
				port = 443
			}
			path := s.Path
			if path == "" {
				path = "/dns-query"
			}
			hostPort := addr
			if port != 443 {
				hostPort = net.JoinHostPort(addr, strconv.Itoa(port))
			}
			doh = append(doh, "https://"+hostPort+path)
		case "udp", "tcp", "":
			if s.Port != 0 && s.Port != 53 {
				plain = append(plain, net.JoinHostPort(addr, strconv.Itoa(s.Port)))
			} else {
				plain = append(plain, addr)
			}
		}
	}
	if len(plain) == 0 {
		plain = []string{"system", "223.5.5.5"}
	}
	return plain, doh
}

type SurgeClient struct{}

func (SurgeClient) NormalizeName(name string) string { return sanitizePolicyItemName(name) }

func textNativeCapability() *NativeCapability {
	return &NativeCapability{SchemaVersion: "1", Namespace: "routeweaver/native-client", Formats: []string{"text"}, RuleModes: []string{"prepend", "append", "replace"}, Scope: "full", Validation: "section-and-rule-envelope"}
}

func (SurgeClient) ClientCapability() ClientCapability {
	return ClientCapability{
		NativeOverride:  textNativeCapability(),
		AdapterID:       "surge",
		Versions:        []string{SurgeVersion},
		Protocols:       []string{"socks", "http", "shadowsocks", "vless", "trojan", "vmess", "hysteria2", "anytls", "tuic"},
		Groups:          []string{"manual", "url-test", "fallback"},
		MatchOps:        []string{"domain", "domain-suffix", "domain-keyword", "ip-cidr", "source-ip-cidr", "destination-port", "source-port", "network", "resource", "and", "or", "not"},
		ResourceFormats: []string{"surge-list", "mihomo-text"},
		Runtime:         []string{"dns", "sniff", "tun"},
		TLSFingerprints: []string{"chrome", "firefox", "safari", "ios", "android", "edge", "360", "qq", "random"},
		ReservedNames:   []string{"DIRECT", "REJECT", "REJECT-TINYGIF", "REJECT-DROP"},
	}
}

func (a SurgeClient) RenderClient(p domain.ClientProfileIR, target Target, mode OutputMode, names map[string]string) (ClientResult, error) {
	return a.renderClient(p, target, mode, names, nil)
}

func (SurgeClient) renderClient(p domain.ClientProfileIR, _ Target, mode OutputMode, names map[string]string, budget *renderBudget) (ClientResult, error) {
	return renderSurgeLikeClient(p, mode, names, budget, false)
}

type ShadowrocketClient struct{}

func (ShadowrocketClient) NormalizeName(name string) string { return sanitizePolicyItemName(name) }

func (ShadowrocketClient) ClientCapability() ClientCapability {
	return ClientCapability{
		NativeOverride:  textNativeCapability(),
		AdapterID:       "shadowrocket",
		Versions:        []string{ShadowrocketVersion},
		Protocols:       []string{"socks", "http", "shadowsocks", "vless", "trojan", "vmess", "hysteria2", "anytls", "tuic"},
		Groups:          []string{"manual", "url-test", "fallback", "load-balance"},
		MatchOps:        []string{"domain", "domain-suffix", "domain-keyword", "ip-cidr", "source-ip-cidr", "destination-port", "source-port", "network", "resource", "and", "or", "not"},
		ResourceFormats: []string{"surge-list", "mihomo-text"},
		Runtime:         []string{"dns", "sniff", "tun"},
		TLSFingerprints: []string{"chrome", "firefox", "safari", "ios", "android", "edge", "360", "qq", "random"},
		ReservedNames:   []string{"DIRECT", "REJECT", "REJECT-TINYGIF", "REJECT-DROP", "PROXY"},
	}
}

func (a ShadowrocketClient) RenderClient(p domain.ClientProfileIR, target Target, mode OutputMode, names map[string]string) (ClientResult, error) {
	return a.renderClient(p, target, mode, names, nil)
}

func (ShadowrocketClient) renderClient(p domain.ClientProfileIR, _ Target, mode OutputMode, names map[string]string, budget *renderBudget) (ClientResult, error) {
	if mode == NodesOnly {
		links := ShadowrocketShareLinks(p, names)
		if len(p.Endpoints) > 0 && links == "" {
			return ClientResult{}, fmt.Errorf("PROTOCOL_UNSUPPORTED: endpoints cannot be represented as Shadowrocket share links")
		}
		if err := budget.artifact(links, "generated-base"); err != nil {
			return ClientResult{}, err
		}
		return ClientResult{
			Artifacts:       []domain.Artifact{{Path: "shadowrocket-nodes.txt", Content: links}},
			Names:           names,
			NameAllocations: p.NameAllocations,
		}, nil
	}
	return renderSurgeLikeClient(p, mode, names, budget, true)
}

func renderSurgeProxyLine(name string, c domain.Connection, allowLoadBalance bool) (string, error) {
	_ = allowLoadBalance
	var parts []string
	addKV := func(k, v string) {
		if v != "" {
			parts = append(parts, k+"="+quoteIfNeeded(v))
		}
	}
	if c.Masque != nil || c.ShadowTLS != nil || c.Multiplex != nil || c.UDPOverTCPVersion != 0 {
		return "", fmt.Errorf("SURGE_WRAPPER_UNSUPPORTED: connection wrapper is not supported")
	}
	if c.ShadowsocksPlugin != nil {
		return "", fmt.Errorf("SURGE_PLUGIN_UNSUPPORTED: Shadowsocks plugin is not supported")
	}
	if c.TLS != nil && c.TLS.ECHConfig != "" {
		return "", fmt.Errorf("SURGE_ECH_UNSUPPORTED: explicit ECH config is not supported")
	}
	if c.Transport != nil && c.Transport.Type == "grpc" && c.Protocol != "vless" {
		return "", fmt.Errorf("SURGE_GRPC_UNSUPPORTED: Surge supports gRPC transport on VLESS only")
	}
	switch c.Protocol {
	case "socks":
		kind := "socks5"
		if c.TLS != nil && c.TLS.Enabled {
			kind = "socks5-tls"
		}
		parts = append(parts, fmt.Sprintf("%s = %s, %s, %d", name, kind, c.Host, c.Port))
		if c.Username != "" {
			parts = append(parts, quoteIfNeeded(c.Username), quoteIfNeeded(c.Password))
		}
		parts = append(parts, "udp-relay=true")
	case "http":
		kind := "http"
		if c.TLS != nil && c.TLS.Enabled {
			kind = "https"
		}
		parts = append(parts, fmt.Sprintf("%s = %s, %s, %d", name, kind, c.Host, c.Port))
		if c.Username != "" {
			parts = append(parts, quoteIfNeeded(c.Username), quoteIfNeeded(c.Password))
		}
	case "shadowsocks":
		parts = append(parts, fmt.Sprintf("%s = ss, %s, %d", name, c.Host, c.Port))
		addKV("encrypt-method", c.Method)
		addKV("password", c.Password)
		parts = append(parts, "udp-relay=true")
	case "vmess":
		parts = append(parts, fmt.Sprintf("%s = vmess, %s, %d", name, c.Host, c.Port))
		addKV("username", c.UUID)
		parts = append(parts, "vmess-aead=true", "udp-relay=true")
		if c.TLS != nil && c.TLS.Enabled {
			parts = append(parts, "tls=true")
		}
	case "trojan":
		parts = append(parts, fmt.Sprintf("%s = trojan, %s, %d", name, c.Host, c.Port))
		addKV("password", c.Password)
		parts = append(parts, "udp-relay=true")
	case "vless":
		parts = append(parts, fmt.Sprintf("%s = vless, %s, %d", name, c.Host, c.Port))
		addKV("username", c.UUID)
		if c.Flow != "" {
			addKV("flow", c.Flow)
		}
		if c.TLS != nil && c.TLS.Enabled {
			if c.TLS.Reality != nil {
				addKV("reality-public-key", c.TLS.Reality.PublicKey)
				if c.TLS.Reality.ShortID != "" {
					addKV("reality-short-id", c.TLS.Reality.ShortID)
				}
			} else {
				parts = append(parts, "tls=true")
			}
		}
		parts = append(parts, "udp-relay=true")
	case "anytls":
		parts = append(parts, fmt.Sprintf("%s = anytls, %s, %d", name, c.Host, c.Port))
		addKV("password", c.Password)
	case "hysteria2":
		parts = append(parts, fmt.Sprintf("%s = hysteria2, %s, %d", name, c.Host, c.Port))
		addKV("password", c.Password)
		if h := c.Hysteria2; h != nil {
			if h.DownMbps > 0 {
				parts = append(parts, fmt.Sprintf("download-bandwidth=%d", h.DownMbps))
			}
			if len(h.ServerPorts) > 0 {
				hopping := strings.ReplaceAll(strings.Join(h.ServerPorts, ";"), ":", "-")
				addKV("port-hopping", hopping)
			}
			if h.HopIntervalSeconds > 0 {
				parts = append(parts, fmt.Sprintf("port-hopping-interval=%d", h.HopIntervalSeconds))
			}
			if h.Obfs != nil {
				switch h.Obfs.Type {
				case "salamander":
					addKV("salamander-password", h.Obfs.Password)
				case "gecko":
					addKV("gecko-password", h.Obfs.Password)
				default:
					return "", fmt.Errorf("SURGE_OBFS_UNSUPPORTED: hysteria2 obfs %s", h.Obfs.Type)
				}
			}
		}
	case "tuic":
		parts = append(parts, fmt.Sprintf("%s = tuic-v5, %s, %d", name, c.Host, c.Port))
		addKV("password", c.Password)
		addKV("uuid", c.UUID)
	default:
		return "", fmt.Errorf("PROTOCOL_UNSUPPORTED: %s", c.Protocol)
	}

	if c.TLS != nil && c.TLS.Enabled {
		if c.TLS.ServerName != "" {
			addKV("sni", c.TLS.ServerName)
		}
		if c.TLS.CertFingerprint != "" {
			addKV("server-cert-fingerprint-sha256", strings.ToLower(c.TLS.CertFingerprint))
		}
		if len(c.TLS.ALPN) > 0 && c.TLS.Reality == nil {
			addKV("alpn", strings.Join(c.TLS.ALPN, ","))
		}
	}
	if tr := c.Transport; tr != nil {
		switch tr.Type {
		case "tcp", "":
		case "ws", "httpupgrade":
			parts = append(parts, "ws=true")
			if tr.Type == "httpupgrade" {
				parts = append(parts, "ws-http-upgrade=true")
			}
			if tr.Path != "" {
				addKV("ws-path", tr.Path)
			}
			headers := transportHeaders(tr, true)
			if len(headers) > 0 {
				var hlist []string
				for k, v := range headers {
					hlist = append(hlist, fmt.Sprintf("%s:%s", k, v))
				}
				addKV("ws-headers", strings.Join(hlist, "|"))
			}
		case "grpc":
			parts = append(parts, "grpc=true")
			if tr.ServiceName != "" {
				addKV("grpc-service-name", tr.ServiceName)
			}
		default:
			return "", fmt.Errorf("TRANSPORT_UNSUPPORTED: %s", tr.Type)
		}
	}
	return strings.Join(parts, ", "), nil
}

func surgeMatch(m domain.MatchExpression, resourceURLs map[string]domain.RuleResourceFormat) (string, error) {
	switch m.Op {
	case "domain":
		return "DOMAIN," + m.Value, nil
	case "domain-suffix":
		return "DOMAIN-SUFFIX," + m.Value, nil
	case "domain-keyword":
		return "DOMAIN-KEYWORD," + m.Value, nil
	case "ip-cidr":
		if strings.Contains(m.Value, ":") {
			return "IP-CIDR6," + m.Value, nil
		}
		return "IP-CIDR," + m.Value, nil
	case "source-ip-cidr":
		return "SRC-IP," + m.Value, nil
	case "destination-port", "source-port":
		kind := "DEST-PORT"
		if m.Op == "source-port" {
			kind = "IN-PORT"
		}
		ports := strings.Split(m.Value, ",")
		if len(ports) == 1 {
			return kind + "," + strings.ReplaceAll(ports[0], ":", "-"), nil
		}
		var sub []string
		for _, p := range ports {
			sub = append(sub, "("+kind+","+strings.ReplaceAll(p, ":", "-")+")")
		}
		return "OR,(" + strings.Join(sub, ",") + ")", nil
	case "network":
		return "PROTOCOL," + strings.ToUpper(m.Value), nil
	case "resource":
		f, ok := resourceURLs[m.Value]
		if !ok || f.URL == "" {
			return "", fmt.Errorf("RULE_RESOURCE_REMOTE_REQUIRED: %s", m.Value)
		}
		if f.Format == "mihomo-text" && f.Behavior == "domain" {
			return "DOMAIN-SET," + f.URL, nil
		}
		return "RULE-SET," + f.URL, nil
	case "and", "or", "not":
		var children []string
		for _, ch := range m.Children {
			cStr, err := surgeMatch(ch, resourceURLs)
			if err != nil {
				return "", err
			}
			children = append(children, "("+cStr+")")
		}
		return strings.ToUpper(m.Op) + ",(" + strings.Join(children, ",") + ")", nil
	default:
		return "", fmt.Errorf("RULE_SEMANTICS_UNSUPPORTED: %s", m.Op)
	}
}

func renderSurgeLikeClient(p domain.ClientProfileIR, mode OutputMode, names map[string]string, budget *renderBudget, shadowrocket bool) (ClientResult, error) {
	cap := (SurgeClient{}).ClientCapability()
	if shadowrocket {
		cap = (ShadowrocketClient{}).ClientCapability()
	}
	var proxyLines []string
	kept := make(map[string]bool, len(p.Endpoints))
	var firstErr error
	for _, e := range p.Endpoints {
		if err := validateClientConnection(e.Connection, cap); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		line, err := renderSurgeProxyLine(names[e.ID], e.Connection, shadowrocket)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		kept[e.ID] = true
		proxyLines = append(proxyLines, line)
	}
	if len(p.Endpoints) > 0 && len(proxyLines) == 0 {
		if firstErr != nil {
			return ClientResult{}, firstErr
		}
		return ClientResult{}, fmt.Errorf("PROTOCOL_UNSUPPORTED: no compatible endpoints")
	}
	if mode == NodesOnly {
		content := strings.Join(proxyLines, "\n") + "\n"
		if err := budget.artifact(content, "generated-base"); err != nil {
			return ClientResult{}, err
		}
		return ClientResult{
			Artifacts:       []domain.Artifact{{Path: "surge-nodes.list", Content: content}},
			Names:           names,
			NameAllocations: p.NameAllocations,
		}, nil
	}

	var b strings.Builder
	b.WriteString("[General]\n")
	lvl := "notify"
	if p.Runtime.LogLevel == "debug" {
		lvl = "verbose"
	} else if p.Runtime.LogLevel == "error" || p.Runtime.LogLevel == "silent" {
		lvl = "warning"
	}
	b.WriteString("loglevel = " + lvl + "\n")
	plainDNS, dohDNS := generalDNSLine(p.Runtime)
	b.WriteString("dns-server = " + strings.Join(plainDNS, ", ") + "\n")
	if len(dohDNS) > 0 {
		b.WriteString("doh-server = " + dohDNS[0] + "\n")
	}
	if p.Runtime.IPv6 != nil && *p.Runtime.IPv6 {
		b.WriteString("ipv6 = true\n")
	} else {
		b.WriteString("ipv6 = false\n")
	}
	var surgeHTTPListen, surgeSOCKSListen string
	resolveSurgeHost := func(listen string) string {
		if listen == "*" {
			return "0.0.0.0"
		}
		if listen != "" {
			return listen
		}
		if p.Runtime.BindAddress == "*" {
			return "0.0.0.0"
		}
		if p.Runtime.BindAddress != "" {
			return p.Runtime.BindAddress
		}
		if p.Runtime.AllowLan != nil && *p.Runtime.AllowLan {
			return "0.0.0.0"
		}
		return "127.0.0.1"
	}
	for _, inb := range p.Runtime.Inbounds {
		switch inb.Type {
		case "http":
			if surgeHTTPListen == "" && inb.Port > 0 {
				surgeHTTPListen = net.JoinHostPort(resolveSurgeHost(inb.Listen), strconv.Itoa(inb.Port))
			}
		case "socks":
			if surgeSOCKSListen == "" && inb.Port > 0 {
				surgeSOCKSListen = net.JoinHostPort(resolveSurgeHost(inb.Listen), strconv.Itoa(inb.Port))
			}
		case "mixed":
			if surgeHTTPListen == "" && inb.Port > 0 {
				surgeHTTPListen = net.JoinHostPort(resolveSurgeHost(inb.Listen), strconv.Itoa(inb.Port))
			}
		}
	}
	if surgeHTTPListen != "" {
		b.WriteString("http-listen = " + surgeHTTPListen + "\n")
	}
	if surgeSOCKSListen != "" {
		b.WriteString("socks5-listen = " + surgeSOCKSListen + "\n")
	}
	b.WriteString("bypass-system = true\n")
	b.WriteString("skip-proxy = 127.0.0.1, 192.168.0.0/16, 10.0.0.0/8, 172.16.0.0/12, 100.64.0.0/10, fd7a:115c:a1e0::/48, localhost, *.local, *.ts.net\n\n")

	b.WriteString("[Proxy]\n")
	b.WriteString("DIRECT = direct\n")
	b.WriteString("REJECT = reject\n")
	for _, line := range proxyLines {
		b.WriteString(line + "\n")
	}
	b.WriteString("\n[Proxy Group]\n")
	for _, g := range p.Groups {
		kind := g.Kind
		switch kind {
		case "manual":
			kind = "select"
		case "load-balance":
			if !shadowrocket {
				return ClientResult{}, fmt.Errorf("GROUP_STRATEGY_UNSUPPORTED: Surge does not support load-balance groups")
			}
		}
		resolved := domain.ResolveGroupMembers(g, p.Endpoints)
		var members []string
		for _, m := range resolved {
			if m.Kind == "endpoint" && !kept[m.Ref] {
				continue
			}
			members = append(members, actionName(m, names, "DIRECT", "REJECT"))
		}
		if len(members) == 0 {
			members = []string{"DIRECT"}
		}
		line := fmt.Sprintf("%s = %s, %s", names[g.ID], kind, strings.Join(members, ", "))
		if g.Kind != "manual" {
			testURL := g.TestURL
			if testURL == "" {
				testURL = "http://www.gstatic.com/generate_204"
			}
			interval := g.IntervalSeconds
			if interval <= 0 {
				interval = 300
			}
			line += fmt.Sprintf(", url=%s, interval=%d", testURL, interval)
			if g.Kind == "url-test" && g.ToleranceMS > 0 {
				line += fmt.Sprintf(", tolerance=%d", g.ToleranceMS)
			}
		}
		b.WriteString(line + "\n")
	}

	resourceFormats := make(map[string]domain.RuleResourceFormat, len(p.Resources))
	for i, r := range p.Resources {
		if r.DownloadHTTP != nil {
			return ClientResult{}, fmt.Errorf("RULE_DOWNLOAD_HTTP_UNSUPPORTED: resources[%d]", i)
		}
		f := r.PrimaryFormat()
		if f.Location != "remote" || f.URL == "" {
			return ClientResult{}, fmt.Errorf("PRIVATE_RESOURCE_DELIVERY_UNSUPPORTED: resources[%d] requires remote HTTPS URL", i)
		}
		resourceFormats[r.ID] = f
	}

	b.WriteString("\n[Rule]\n")
	for _, r := range p.Rules {
		mStr, err := surgeMatch(r.Match, resourceFormats)
		if err != nil {
			return ClientResult{}, err
		}
		act := actionName(r.Action, names, "DIRECT", "REJECT")
		line := mStr + "," + act
		if r.NoResolve && (r.Match.Op == "ip-cidr" || r.Match.Op == "source-ip-cidr" || (r.Match.Op == "resource" && resourceFormats[r.Match.Value].Behavior != "domain")) {
			line += ",no-resolve"
		}
		b.WriteString(line + "\n")
	}
	defAct := actionName(p.DefaultAction, names, "DIRECT", "REJECT")
	if shadowrocket {
		b.WriteString("FINAL," + defAct + "\n")
	} else {
		b.WriteString("FINAL," + defAct + ",dns-failed\n")
	}

	content := b.String()
	if err := budget.artifact(content, "generated-base"); err != nil {
		return ClientResult{}, err
	}
	path := "surge.conf"
	if shadowrocket {
		path = "shadowrocket.conf"
	}
	return ClientResult{
		Artifacts:       []domain.Artifact{{Path: path, Content: content}},
		Resources:       append([]domain.RuleResource{}, p.Resources...),
		Names:           names,
		NameAllocations: p.NameAllocations,
	}, nil
}

type LoonClient struct{}

func (LoonClient) NormalizeName(name string) string { return sanitizePolicyItemName(name) }

func (LoonClient) ClientCapability() ClientCapability {
	return ClientCapability{
		NativeOverride:  textNativeCapability(),
		AdapterID:       "loon",
		Versions:        []string{LoonVersion},
		Protocols:       []string{"socks", "http", "shadowsocks", "vless", "trojan", "vmess", "hysteria2", "anytls"},
		Groups:          []string{"manual", "url-test", "fallback", "load-balance"},
		MatchOps:        []string{"domain", "domain-suffix", "domain-keyword", "ip-cidr", "source-ip-cidr", "destination-port", "resource", "and", "or", "not"},
		ResourceFormats: []string{"surge-list", "mihomo-text"},
		Runtime:         []string{"dns", "sniff", "tun"},
		TLSFingerprints: []string{"chrome", "firefox", "safari", "ios", "android", "edge", "360", "qq", "random"},
		ReservedNames:   []string{"DIRECT", "REJECT", "REJECT-DROP"},
	}
}

func (a LoonClient) RenderClient(p domain.ClientProfileIR, target Target, mode OutputMode, names map[string]string) (ClientResult, error) {
	return a.renderClient(p, target, mode, names, nil)
}

func renderLoonProxyLine(name string, c domain.Connection) (string, error) {
	if c.Masque != nil || c.ShadowTLS != nil || c.Multiplex != nil || c.UDPOverTCPVersion != 0 {
		return "", fmt.Errorf("LOON_WRAPPER_UNSUPPORTED: connection wrapper not supported")
	}
	if c.ShadowsocksPlugin != nil {
		return "", fmt.Errorf("LOON_PLUGIN_UNSUPPORTED: Shadowsocks plugin not supported")
	}
	var parts []string
	switch c.Protocol {
	case "socks":
		overTLS := c.TLS != nil && c.TLS.Enabled
		parts = append(parts, fmt.Sprintf("%s = socks5, %s, %d", name, c.Host, c.Port))
		if c.Username != "" {
			parts = append(parts, quoteConfVal(c.Username), quoteConfVal(c.Password))
		}
		if overTLS {
			parts = append(parts, "over-tls=true")
		}
		parts = append(parts, "udp=true")
	case "http":
		kind := "http"
		if c.TLS != nil && c.TLS.Enabled {
			kind = "https"
		}
		parts = append(parts, fmt.Sprintf("%s = %s, %s, %d", name, kind, c.Host, c.Port))
		if c.Username != "" {
			parts = append(parts, quoteConfVal(c.Username), quoteConfVal(c.Password))
		}
	case "shadowsocks":
		parts = append(parts, fmt.Sprintf("%s = Shadowsocks, %s, %d, %s, %s, udp=true", name, c.Host, c.Port, c.Method, quoteConfVal(c.Password)))
	case "vmess":
		parts = append(parts, fmt.Sprintf("%s = vmess, %s, %d, %s, %s", name, c.Host, c.Port, vmessSecurity(c), quoteConfVal(c.UUID)))
		if c.TLS != nil && c.TLS.Enabled {
			parts = append(parts, "over-tls=true")
		}
		parts = append(parts, "udp=true")
	case "trojan":
		parts = append(parts, fmt.Sprintf("%s = trojan, %s, %d, %s, udp=true", name, c.Host, c.Port, quoteConfVal(c.Password)))
	case "vless":
		parts = append(parts, fmt.Sprintf("%s = VLESS, %s, %d, %s", name, c.Host, c.Port, quoteConfVal(c.UUID)))
		if c.Flow != "" {
			parts = append(parts, "flow="+c.Flow)
		}
		if c.TLS != nil && c.TLS.Enabled {
			parts = append(parts, "over-tls=true")
			if c.TLS.Reality != nil {
				parts = append(parts, "public-key="+quoteConfVal(c.TLS.Reality.PublicKey))
				if c.TLS.Reality.ShortID != "" {
					parts = append(parts, "short-id="+c.TLS.Reality.ShortID)
				}
			}
		}
		parts = append(parts, "udp=true")
	case "anytls":
		parts = append(parts, fmt.Sprintf("%s = AnyTLS, %s, %d, %s, udp=true", name, c.Host, c.Port, quoteConfVal(c.Password)))
	case "hysteria2":
		parts = append(parts, fmt.Sprintf("%s = Hysteria2, %s, %d, %s, udp=true", name, c.Host, c.Port, quoteConfVal(c.Password)))
		if h := c.Hysteria2; h != nil {
			if h.DownMbps > 0 {
				parts = append(parts, fmt.Sprintf("download-bandwidth=%d", h.DownMbps))
			}
			if h.Obfs != nil {
				if h.Obfs.Type != "salamander" {
					return "", fmt.Errorf("LOON_OBFS_UNSUPPORTED: %s", h.Obfs.Type)
				}
				parts = append(parts, "salamander-password="+quoteConfVal(h.Obfs.Password))
			}
		}
	default:
		return "", fmt.Errorf("PROTOCOL_UNSUPPORTED: %s", c.Protocol)
	}
	if c.TLS != nil && c.TLS.Enabled && c.TLS.ServerName != "" {
		if c.Protocol == "trojan" || c.Protocol == "hysteria2" {
			parts = append(parts, "tls-name="+c.TLS.ServerName)
		} else {
			parts = append(parts, "sni="+c.TLS.ServerName)
		}
	}
	if tr := c.Transport; tr != nil {
		switch tr.Type {
		case "tcp", "":
			if c.Protocol == "vless" || c.Protocol == "vmess" {
				parts = append(parts, "transport=tcp")
			}
		case "ws", "httpupgrade":
			parts = append(parts, "transport=ws")
			if tr.Path != "" {
				parts = append(parts, "path="+quoteConfVal(tr.Path))
			}
			headers := transportHeaders(tr, true)
			if host := headers["Host"]; host != "" {
				parts = append(parts, "host="+quoteConfVal(host))
			}
		case "grpc":
			parts = append(parts, "transport=grpc")
			if tr.ServiceName != "" {
				parts = append(parts, "service-name="+quoteConfVal(tr.ServiceName))
			}
		default:
			return "", fmt.Errorf("TRANSPORT_UNSUPPORTED: %s", tr.Type)
		}
	} else if c.Protocol == "vless" || c.Protocol == "vmess" {
		parts = append(parts, "transport=tcp")
	}
	return strings.Join(parts, ", "), nil
}

func (LoonClient) renderClient(p domain.ClientProfileIR, _ Target, mode OutputMode, names map[string]string, budget *renderBudget) (ClientResult, error) {
	cap := (LoonClient{}).ClientCapability()
	var proxyLines []string
	kept := make(map[string]bool, len(p.Endpoints))
	var firstErr error
	for _, e := range p.Endpoints {
		if err := validateClientConnection(e.Connection, cap); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		line, err := renderLoonProxyLine(names[e.ID], e.Connection)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		kept[e.ID] = true
		proxyLines = append(proxyLines, line)
	}
	if len(p.Endpoints) > 0 && len(proxyLines) == 0 {
		if firstErr != nil {
			return ClientResult{}, firstErr
		}
		return ClientResult{}, fmt.Errorf("PROTOCOL_UNSUPPORTED: no compatible endpoints for Loon")
	}
	if mode == NodesOnly {
		content := strings.Join(proxyLines, "\n") + "\n"
		if err := budget.artifact(content, "generated-base"); err != nil {
			return ClientResult{}, err
		}
		return ClientResult{
			Artifacts:       []domain.Artifact{{Path: "loon-nodes.txt", Content: content}},
			Names:           names,
			NameAllocations: p.NameAllocations,
		}, nil
	}

	var b strings.Builder
	plainDNS, dohDNS := generalDNSLine(p.Runtime)
	b.WriteString("[General]\n")
	b.WriteString("dns-server = " + strings.Join(plainDNS, ", ") + "\n")
	if len(dohDNS) > 0 {
		b.WriteString("doh-server = " + strings.Join(dohDNS, ", ") + "\n")
	}
	if p.Runtime.IPv6 != nil && *p.Runtime.IPv6 {
		b.WriteString("ipv6 = true\n")
	} else {
		b.WriteString("ipv6 = false\n")
	}
	b.WriteString("skip-proxy = 127.0.0.1, 192.168.0.0/16, 10.0.0.0/8, 172.16.0.0/12, 100.64.0.0/10, fd7a:115c:a1e0::/48, localhost, *.local, *.ts.net\n\n")

	b.WriteString("[Proxy]\n")
	for _, line := range proxyLines {
		b.WriteString(line + "\n")
	}
	b.WriteString("\n[Proxy Group]\n")
	for _, g := range p.Groups {
		kind := g.Kind
		if kind == "manual" {
			kind = "select"
		}
		resolved := domain.ResolveGroupMembers(g, p.Endpoints)
		var members []string
		for _, m := range resolved {
			if m.Kind == "endpoint" && !kept[m.Ref] {
				continue
			}
			members = append(members, actionName(m, names, "DIRECT", "REJECT"))
		}
		if len(members) == 0 {
			members = []string{"DIRECT"}
		}
		line := fmt.Sprintf("%s = %s, %s", names[g.ID], kind, strings.Join(members, ", "))
		if g.Kind != "manual" {
			testURL := g.TestURL
			if testURL == "" {
				testURL = "http://www.gstatic.com/generate_204"
			}
			interval := g.IntervalSeconds
			if interval <= 0 {
				interval = 300
			}
			line += fmt.Sprintf(", url=%s, interval=%d", testURL, interval)
		}
		b.WriteString(line + "\n")
	}

	resourceByID := make(map[string]domain.RuleResource, len(p.Resources))
	for i, r := range p.Resources {
		if r.DownloadHTTP != nil {
			return ClientResult{}, fmt.Errorf("RULE_DOWNLOAD_HTTP_UNSUPPORTED: resources[%d]", i)
		}
		f := r.PrimaryFormat()
		if f.Location != "remote" || f.URL == "" {
			return ClientResult{}, fmt.Errorf("PRIVATE_RESOURCE_DELIVERY_UNSUPPORTED: resources[%d] requires remote HTTPS URL", i)
		}
		resourceByID[r.ID] = r
	}

	var remoteRules []string
	var localRules []string
	for _, r := range p.Rules {
		act := actionName(r.Action, names, "DIRECT", "REJECT")
		if r.Match.Op == "resource" {
			res, ok := resourceByID[r.Match.Value]
			if !ok {
				return ClientResult{}, fmt.Errorf("RULE_RESOURCE_MISSING: %s", r.Match.Value)
			}
			tag := sanitizePolicyItemName(res.Name)
			if tag == "" {
				tag = res.ID
			}
			line := fmt.Sprintf("%s, policy=%s, tag=%s, enabled=true", res.PrimaryFormat().URL, act, tag)
			if r.NoResolve && res.PrimaryFormat().Behavior != "domain" {
				line += ", no-resolve=true"
			}
			remoteRules = append(remoteRules, line)
			continue
		}
		resMap := make(map[string]domain.RuleResourceFormat, len(resourceByID))
		for id, item := range resourceByID {
			resMap[id] = item.PrimaryFormat()
		}
		mStr, err := surgeMatch(r.Match, resMap)
		if err != nil {
			return ClientResult{}, err
		}
		line := strings.Replace(mStr, "SRC-IP,", "SRC-IP-CIDR,", 1) + "," + act
		if r.NoResolve && (r.Match.Op == "ip-cidr" || r.Match.Op == "source-ip-cidr") {
			line += ",no-resolve"
		}
		localRules = append(localRules, line)
	}

	if len(remoteRules) > 0 {
		b.WriteString("\n[Remote Rule]\n")
		for _, line := range remoteRules {
			b.WriteString(line + "\n")
		}
	}
	b.WriteString("\n[Rule]\n")
	for _, line := range localRules {
		b.WriteString(line + "\n")
	}
	b.WriteString("FINAL," + actionName(p.DefaultAction, names, "DIRECT", "REJECT") + "\n")

	content := b.String()
	if err := budget.artifact(content, "generated-base"); err != nil {
		return ClientResult{}, err
	}
	return ClientResult{
		Artifacts:       []domain.Artifact{{Path: "loon.conf", Content: content}},
		Resources:       append([]domain.RuleResource{}, p.Resources...),
		Names:           names,
		NameAllocations: p.NameAllocations,
	}, nil
}

type QuanXClient struct{}

func (QuanXClient) NormalizeName(name string) string { return sanitizePolicyItemName(name) }

func (QuanXClient) ClientCapability() ClientCapability {
	return ClientCapability{
		NativeOverride:  textNativeCapability(),
		AdapterID:       "quanx",
		Versions:        []string{QuanXVersion},
		Protocols:       []string{"socks", "http", "shadowsocks", "vless", "trojan", "vmess", "hysteria2", "anytls"},
		Groups:          []string{"manual", "url-test", "fallback", "load-balance"},
		MatchOps:        []string{"domain", "domain-suffix", "domain-keyword", "ip-cidr", "destination-port", "resource"},
		ResourceFormats: []string{"surge-list", "mihomo-text"},
		Runtime:         []string{"dns", "sniff", "tun"},
		TLSFingerprints: []string{"chrome", "firefox", "safari", "ios", "android", "edge", "360", "qq", "random"},
		ReservedNames:   []string{"direct", "reject", "DIRECT", "REJECT", "PROXY"},
	}
}

func (a QuanXClient) RenderClient(p domain.ClientProfileIR, target Target, mode OutputMode, names map[string]string) (ClientResult, error) {
	return a.renderClient(p, target, mode, names, nil)
}

func renderQuanXServerLine(name string, c domain.Connection) (string, error) {
	if c.Masque != nil || c.ShadowTLS != nil || c.Multiplex != nil || c.UDPOverTCPVersion != 0 {
		return "", fmt.Errorf("QUANX_WRAPPER_UNSUPPORTED: connection wrapper not supported")
	}
	if c.ShadowsocksPlugin != nil {
		return "", fmt.Errorf("QUANX_PLUGIN_UNSUPPORTED: Shadowsocks plugin not supported")
	}
	if c.Transport != nil && c.Transport.Type != "" && c.Transport.Type != "tcp" && c.Transport.Type != "ws" && c.Transport.Type != "httpupgrade" {
		return "", fmt.Errorf("QUANX_TRANSPORT_UNSUPPORTED: %s", c.Transport.Type)
	}
	hostPort := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	var parts []string
	switch c.Protocol {
	case "socks":
		parts = append(parts, "socks5="+hostPort)
		if c.Username != "" {
			parts = append(parts, "username="+c.Username, "password="+c.Password)
		}
		if c.TLS != nil && c.TLS.Enabled {
			parts = append(parts, "over-tls=true")
			if c.TLS.ServerName != "" {
				parts = append(parts, "tls-host="+c.TLS.ServerName)
			}
		}
		parts = append(parts, "udp-relay=true")
	case "http":
		parts = append(parts, "http="+hostPort)
		if c.Username != "" {
			parts = append(parts, "username="+c.Username, "password="+c.Password)
		}
		if c.TLS != nil && c.TLS.Enabled {
			parts = append(parts, "over-tls=true")
			if c.TLS.ServerName != "" {
				parts = append(parts, "tls-host="+c.TLS.ServerName)
			}
		}
	case "shadowsocks":
		parts = append(parts, "shadowsocks="+hostPort, "method="+c.Method, "password="+c.Password, "udp-relay=true")
	case "vmess":
		method := vmessSecurity(c)
		if method == "auto" {
			method = "chacha20-ietf-poly1305"
		}
		parts = append(parts, "vmess="+hostPort, "method="+method, "password="+c.UUID)
		parts = appendQuanXTransportAndTLS(parts, c)
		parts = append(parts, "aead=true", "udp-relay=true")
	case "trojan":
		parts = append(parts, "trojan="+hostPort, "password="+c.Password)
		if c.Transport != nil && (c.Transport.Type == "ws" || c.Transport.Type == "httpupgrade") {
			parts = appendQuanXTransportAndTLS(parts, c)
		} else if c.TLS != nil && c.TLS.Enabled {
			parts = append(parts, "over-tls=true")
			if c.TLS.ServerName != "" {
				parts = append(parts, "tls-host="+c.TLS.ServerName)
			}
		}
		parts = append(parts, "udp-relay=true")
	case "vless":
		parts = append(parts, "vless="+hostPort, "method=none", "password="+c.UUID)
		parts = appendQuanXTransportAndTLS(parts, c)
		if c.Flow != "" {
			parts = append(parts, "vless-flow="+c.Flow)
		}
		if c.TLS != nil && c.TLS.Reality != nil {
			parts = append(parts, "reality-base64-pubkey="+c.TLS.Reality.PublicKey)
			if c.TLS.Reality.ShortID != "" {
				parts = append(parts, "reality-hex-shortid="+c.TLS.Reality.ShortID)
			}
		}
		parts = append(parts, "udp-relay=true")
	case "anytls":
		parts = append(parts, "anytls="+hostPort, "password="+c.Password, "over-tls=true")
		if c.TLS != nil && c.TLS.ServerName != "" {
			parts = append(parts, "tls-host="+c.TLS.ServerName)
		}
		parts = append(parts, "udp-relay=true")
	case "hysteria2":
		parts = append(parts, "hysteria2="+hostPort, "password="+c.Password)
		if c.TLS != nil && c.TLS.ServerName != "" {
			parts = append(parts, "tls-host="+c.TLS.ServerName)
		}
		if h := c.Hysteria2; h != nil && h.Obfs != nil {
			if h.Obfs.Type != "salamander" {
				return "", fmt.Errorf("QUANX_OBFS_UNSUPPORTED: %s", h.Obfs.Type)
			}
			parts = append(parts, "salamander-password="+h.Obfs.Password)
		}
		parts = append(parts, "udp-relay=true")
	default:
		return "", fmt.Errorf("PROTOCOL_UNSUPPORTED: %s", c.Protocol)
	}
	parts = append(parts, "tag="+name)
	return strings.Join(parts, ", "), nil
}

func appendQuanXTransportAndTLS(parts []string, c domain.Connection) []string {
	tr := c.Transport
	tlsOn := c.TLS != nil && c.TLS.Enabled
	sni := ""
	if c.TLS != nil {
		sni = c.TLS.ServerName
	}
	if tr != nil && (tr.Type == "ws" || tr.Type == "httpupgrade") {
		if tlsOn {
			parts = append(parts, "obfs=wss")
		} else {
			parts = append(parts, "obfs=ws")
		}
		if tr.Path != "" {
			parts = append(parts, "obfs-uri="+tr.Path)
		}
		headers := transportHeaders(tr, true)
		host := headers["Host"]
		if host == "" {
			host = sni
		}
		if host != "" {
			parts = append(parts, "obfs-host="+host)
		}
		return parts
	}
	if tlsOn {
		parts = append(parts, "obfs=over-tls")
		if sni != "" {
			parts = append(parts, "obfs-host="+sni)
		}
	}
	return parts
}

func (QuanXClient) renderClient(p domain.ClientProfileIR, _ Target, mode OutputMode, names map[string]string, budget *renderBudget) (ClientResult, error) {
	cap := (QuanXClient{}).ClientCapability()
	var serverLines []string
	kept := make(map[string]bool, len(p.Endpoints))
	var firstErr error
	for _, e := range p.Endpoints {
		if err := validateClientConnection(e.Connection, cap); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		line, err := renderQuanXServerLine(names[e.ID], e.Connection)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		kept[e.ID] = true
		serverLines = append(serverLines, line)
	}
	if len(p.Endpoints) > 0 && len(serverLines) == 0 {
		if firstErr != nil {
			return ClientResult{}, firstErr
		}
		return ClientResult{}, fmt.Errorf("PROTOCOL_UNSUPPORTED: no compatible endpoints for Quantumult X")
	}
	if mode == NodesOnly {
		content := strings.Join(serverLines, "\n") + "\n"
		if err := budget.artifact(content, "generated-base"); err != nil {
			return ClientResult{}, err
		}
		return ClientResult{
			Artifacts:       []domain.Artifact{{Path: "quanx-nodes.txt", Content: content}},
			Names:           names,
			NameAllocations: p.NameAllocations,
		}, nil
	}

	var b strings.Builder
	b.WriteString("[general]\n")
	b.WriteString("network_check_url=http://www.gstatic.com/generate_204\n")
	b.WriteString("server_check_url=http://www.gstatic.com/generate_204\n\n")

	plainDNS, dohDNS := generalDNSLine(p.Runtime)
	b.WriteString("[dns]\n")
	if p.Runtime.IPv6 == nil || !*p.Runtime.IPv6 {
		b.WriteString("no-ipv6\n")
	}
	for _, s := range plainDNS {
		if s != "system" {
			b.WriteString("server=" + s + "\n")
		}
	}
	for _, s := range dohDNS {
		b.WriteString("doh-server=" + s + "\n")
	}
	b.WriteString("\n[policy]\n")
	for _, g := range p.Groups {
		kind := "static"
		switch g.Kind {
		case "url-test":
			kind = "url-latency-benchmark"
		case "fallback":
			kind = "available"
		case "load-balance":
			kind = "round-robin"
		}
		resolved := domain.ResolveGroupMembers(g, p.Endpoints)
		var members []string
		for _, m := range resolved {
			if m.Kind == "endpoint" && !kept[m.Ref] {
				continue
			}
			members = append(members, actionName(m, names, "direct", "reject"))
		}
		if len(members) == 0 {
			members = []string{"direct"}
		}
		line := fmt.Sprintf("%s=%s, %s", kind, names[g.ID], strings.Join(members, ", "))
		if g.Kind != "manual" {
			interval := g.IntervalSeconds
			if interval <= 0 {
				interval = 300
			}
			line += fmt.Sprintf(", check-interval=%d", interval)
			if g.Kind == "url-test" && g.ToleranceMS > 0 {
				line += fmt.Sprintf(", tolerance=%d", g.ToleranceMS)
			}
		}
		if g.Icon != "" {
			line += ", img-url=" + g.Icon
		}
		b.WriteString(line + "\n")
	}

	b.WriteString("\n[server_local]\n")
	for _, line := range serverLines {
		b.WriteString(line + "\n")
	}

	resourceByID := make(map[string]domain.RuleResource, len(p.Resources))
	for i, r := range p.Resources {
		if r.DownloadHTTP != nil {
			return ClientResult{}, fmt.Errorf("RULE_DOWNLOAD_HTTP_UNSUPPORTED: resources[%d]", i)
		}
		f := r.PrimaryFormat()
		if f.Location != "remote" || f.URL == "" {
			return ClientResult{}, fmt.Errorf("PRIVATE_RESOURCE_DELIVERY_UNSUPPORTED: resources[%d] requires remote HTTPS URL", i)
		}
		resourceByID[r.ID] = r
	}

	var filterRemote []string
	var filterLocal []string
	for _, r := range p.Rules {
		act := actionName(r.Action, names, "direct", "reject")
		switch r.Match.Op {
		case "resource":
			res, ok := resourceByID[r.Match.Value]
			if !ok {
				return ClientResult{}, fmt.Errorf("RULE_RESOURCE_MISSING: %s", r.Match.Value)
			}
			tag := sanitizePolicyItemName(res.Name)
			if tag == "" {
				tag = res.ID
			}
			interval := res.IntervalSeconds
			if interval <= 0 {
				interval = 86400
			}
			filterRemote = append(filterRemote, fmt.Sprintf("%s, tag=%s, force-policy=%s, update-interval=%d, opt-parser=true, enabled=true", res.PrimaryFormat().URL, tag, act, interval))
		case "domain":
			filterLocal = append(filterLocal, fmt.Sprintf("HOST, %s, %s", r.Match.Value, act))
		case "domain-suffix":
			filterLocal = append(filterLocal, fmt.Sprintf("HOST-SUFFIX, %s, %s", r.Match.Value, act))
		case "domain-keyword":
			filterLocal = append(filterLocal, fmt.Sprintf("HOST-KEYWORD, %s, %s", r.Match.Value, act))
		case "ip-cidr":
			kind := "IP-CIDR"
			if strings.Contains(r.Match.Value, ":") {
				kind = "IP6-CIDR"
			}
			line := fmt.Sprintf("%s, %s, %s", kind, r.Match.Value, act)
			if r.NoResolve {
				line += ", no-resolve"
			}
			filterLocal = append(filterLocal, line)
		case "destination-port":
			for _, port := range strings.Split(r.Match.Value, ",") {
				if strings.Contains(port, ":") {
					return ClientResult{}, fmt.Errorf("QUANX_PORT_RANGE_UNSUPPORTED: %s", port)
				}
				filterLocal = append(filterLocal, fmt.Sprintf("HOST-PORT, %s, %s", port, act))
			}
		default:
			return ClientResult{}, fmt.Errorf("RULE_SEMANTICS_UNSUPPORTED: %s", r.Match.Op)
		}
	}
	filterLocal = append(filterLocal, "FINAL, "+actionName(p.DefaultAction, names, "direct", "reject"))

	if len(filterRemote) > 0 {
		b.WriteString("\n[filter_remote]\n")
		for _, line := range filterRemote {
			b.WriteString(line + "\n")
		}
	}
	b.WriteString("\n[filter_local]\n")
	for _, line := range filterLocal {
		b.WriteString(line + "\n")
	}

	content := b.String()
	if err := budget.artifact(content, "generated-base"); err != nil {
		return ClientResult{}, err
	}
	return ClientResult{
		Artifacts:       []domain.Artifact{{Path: "quanx.conf", Content: content}},
		Resources:       append([]domain.RuleResource{}, p.Resources...),
		Names:           names,
		NameAllocations: p.NameAllocations,
	}, nil
}
