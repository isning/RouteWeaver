package render

import (
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"maps"
	"net/netip"
	"routeweaver/internal/domain"
	"strconv"
	"strings"
)

func isLocalOrOverlayResolverAddress(addr string) bool {
	ip, err := netip.ParseAddr(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip)
}

type SingBoxClient struct{}

func (SingBoxClient) NormalizeName(name string) string { return name }

func (SingBoxClient) ClientCapability() ClientCapability {
	return ClientCapability{NativeOverride: nativeCapability("upstream-json-schema-and-references"), AdapterID: "sing-box", Versions: []string{SingBoxVersion, ClientSingBoxVersion}, Protocols: []string{"socks", "socks4", "socks4a", "ssh", "snell", "naive", "http", "shadowsocks", "vless", "trojan", "vmess", "hysteria", "hysteria2", "anytls", "tuic", "openvpn", "wireguard"}, Groups: []string{"manual", "url-test", "fallback", "load-balance"}, MatchOps: []string{"domain", "domain-suffix", "domain-keyword", "domain-regex", "ip-cidr", "source-ip-cidr", "source-ip-private", "destination-ip-private", "interface-address", "inbound", "ip-version", "destination-port", "source-port", "network", "network-icmp", "application-protocol", "resource", "and", "or", "not"}, RuleActions: []string{"hijack-dns"}, ResourceFormats: []string{"sing-box-source", "srs"}, Runtime: []string{"dns", "sniff", "tun"}, TLSFingerprints: []string{"chrome", "firefox", "safari", "ios", "android", "edge", "360", "qq", "random", "randomized"}, ReservedNames: []string{"rw-direct"}}
}
func (a SingBoxClient) RenderClient(p domain.ClientProfileIR, target Target, mode OutputMode, names map[string]string) (ClientResult, error) {
	return a.renderClient(p, target, mode, names, nil)
}
func (SingBoxClient) renderClient(p domain.ClientProfileIR, target Target, mode OutputMode, names map[string]string, budget *renderBudget) (ClientResult, error) {
	semantics := newSemanticCapture(mode)
	outbounds := []any{}
	endpoints := []any{}
	occupied := map[string]bool{"rw-direct": true}
	for _, name := range names {
		occupied[name] = true
	}
	openVPNDNSServers := []any{}
	openVPNDefaultDNS := ""
	for _, e := range p.Endpoints {
		if e.Connection.Protocol == "wireguard" {
			if e.WireGuard == nil {
				return ClientResult{}, fmt.Errorf("endpoints[%s]: WireGuard settings are required", e.ID)
			}
			connector := domain.ServerConnector{ID: names[e.ID], WireGuard: e.WireGuard}
			if err := validateWireGuardConnector(connector, singBoxClientConnectorInstance(target.Version)); err != nil {
				return ClientResult{}, fmt.Errorf("endpoints[%s]: %w", e.ID, err)
			}
			node := wireGuardSingBox(connector)
			endpoints = append(endpoints, node)
			semantics.node("sing-box", e.ID, node)
			continue
		}
		if err := validateClientConnection(e.Connection, (SingBoxClient{}).ClientCapability()); err != nil {
			return ClientResult{}, err
		}
		var node map[string]any
		if e.Connection.Protocol == "openvpn" {
			connector := domain.ServerConnector{ID: names[e.ID], Connection: e.Connection, OpenVPN: e.OpenVPN, OpenVPNDNS: e.OpenVPNDNS}
			if err := validateOpenVPNClientConnector(connector, singBoxClientConnectorInstance(target.Version)); err != nil {
				return ClientResult{}, fmt.Errorf("endpoints[%s]: %w", e.ID, err)
			}
			var err error
			node, err = openVPNClientSingBox(connector)
			if err != nil {
				return ClientResult{}, err
			}
			if e.OpenVPNDNS != nil && e.OpenVPNDNS.Enabled {
				dnsTag := "rw-openvpn-dns-" + e.ID
				server := map[string]any{"type": "openvpn", "tag": dnsTag, "endpoint": names[e.ID]}
				if e.OpenVPNDNS.AcceptDefaultResolvers != nil {
					server["accept_default_resolvers"] = *e.OpenVPNDNS.AcceptDefaultResolvers
				}
				if e.OpenVPNDNS.AcceptSearchDomain != nil {
					server["accept_search_domain"] = *e.OpenVPNDNS.AcceptSearchDomain
				}
				openVPNDNSServers = append(openVPNDNSServers, server)
				if e.OpenVPNDNS.UseAsDefault {
					if openVPNDefaultDNS != "" && openVPNDefaultDNS != dnsTag {
						return ClientResult{}, fmt.Errorf("multiple OpenVPN endpoints cannot both provide default DNS")
					}
					openVPNDefaultDNS = dnsTag
				}
			}
			endpoints = append(endpoints, node)
			semantics.node("sing-box", e.ID, node)
			continue
		} else {
			node = singboxConnection(e.Connection, names[e.ID])
		}
		if shadow := e.Connection.ShadowTLS; shadow != nil {
			tag := "rw-shadowtls-" + e.ID
			for occupied[tag] {
				tag += "~"
			}
			occupied[tag] = true
			outer := singboxConnection(shadow.Connection(e.Connection.Host, e.Connection.Port), tag)
			node["detour"] = tag
			if e.Connection.UDPOverTCPVersion == 0 {
				node["network"] = "tcp"
			}
			outbounds = append(outbounds, outer)
			observed := maps.Clone(node)
			observed["shadowtls"] = outer
			semantics.node("sing-box", e.ID, observed)
		} else {
			semantics.node("sing-box", e.ID, node)
		}
		outbounds = append(outbounds, node)
	}
	if mode == NodesOnly {
		nodes := map[string]any{"outbounds": outbounds}
		if len(endpoints) > 0 {
			nodes["endpoints"] = endpoints
		}
		result, err := clientResult("sing-box-nodes.json", nodes, p, names, budget)
		if err != nil {
			return ClientResult{}, err
		}
		result.Semantics = semantics.snapshot()
		return result, nil
	}
	outbounds = append(outbounds, map[string]any{"type": "direct", "tag": "rw-direct"})
	for _, g := range p.Groups {
		if g.XrayLeastLoad != nil {
			return ClientResult{}, fmt.Errorf("GROUP_STRATEGY_SETTINGS_UNSUPPORTED: sing-box cannot preserve Xray least-load settings")
		}
		if g.Kind == "load-balance" && g.Strategy == "least-load" {
			return ClientResult{}, fmt.Errorf("GROUP_STRATEGY_UNSUPPORTED: sing-box does not support Xray least-load balancing")
		}
		kind := "selector"
		if g.Kind == "url-test" || g.Kind == "fallback" || g.Kind == "load-balance" {
			kind = "urltest"
		}
		members := []string{}
		resolved := domain.ResolveGroupMembers(g, p.Endpoints)
		for _, m := range resolved {
			members = append(members, actionName(m, names, "rw-direct", ""))
		}
		group := map[string]any{"type": kind, "tag": names[g.ID], "outbounds": members}
		if kind == "urltest" {
			testURL := g.TestURL
			if testURL == "" {
				testURL = "https://www.gstatic.com/generate_204"
			}
			interval := g.IntervalSeconds
			if interval <= 0 {
				interval = 300
			}
			tolerance := g.ToleranceMS
			if g.Kind == "fallback" && tolerance <= 0 {
				tolerance = 5000
			}
			group["url"] = testURL
			group["interval"] = fmt.Sprintf("%ds", interval)
			group["tolerance"] = tolerance
		}
		semantics.group("sing-box", g.ID, g.Kind, resolved, group)
		outbounds = append(outbounds, group)
	}
	hasRuntimeTailscale := domain.RuntimeHasEnabledTailscale(p.Runtime)
	var tsDotSuffixes []string
	tsSuffixSet := map[string]bool{}
	if hasRuntimeTailscale {
		ts := *p.Runtime.Tailscale
		tsNodeTag := names[domain.RuntimeTailscaleNodeID]
		tsGroupTag := names[domain.RuntimeTailscaleGroupID]
		for _, suf := range ts.EffectiveMagicDNSSuffixes() {
			tsSuffixSet[suf] = true
			tsDotSuffixes = append(tsDotSuffixes, "."+suf)
		}
		tsBootstrapResolver := ""
		if p.Runtime.DNS != nil {
			definedResolvers := map[string]bool{}
			for _, srv := range p.Runtime.DNS.Servers {
				if srv.ID != "" {
					definedResolvers[srv.ID] = true
				}
			}
			for _, candidate := range []string{p.Runtime.DNS.Bootstrap, p.Runtime.DNS.Direct, p.Runtime.DNS.Final} {
				if candidate != "" && definedResolvers[candidate] {
					tsBootstrapResolver = candidate
					break
				}
			}
		}
		tsEndpoint := map[string]any{"type": "tailscale", "tag": tsNodeTag}
		if ts.AuthKey != "" {
			tsEndpoint["auth_key"] = ts.AuthKey
		}
		if ts.ControlURL != "" {
			tsEndpoint["control_url"] = ts.ControlURL
		}
		if ts.Hostname != "" {
			tsEndpoint["hostname"] = ts.Hostname
		}
		if ts.StateDirectory != "" {
			tsEndpoint["state_directory"] = ts.StateDirectory
		}
		if ts.Ephemeral {
			tsEndpoint["ephemeral"] = true
		}
		if ts.AcceptRoutes {
			tsEndpoint["accept_routes"] = true
		}
		if ts.ExitNode != "" {
			tsEndpoint["exit_node"] = ts.ExitNode
		}
		if ts.ExitNodeAllowLANAccess {
			tsEndpoint["exit_node_allow_lan_access"] = true
		}
		if tsBootstrapResolver != "" {
			tsEndpoint["domain_resolver"] = tsBootstrapResolver
		}
		endpoints = append(endpoints, tsEndpoint)
		semantics.node("sing-box", domain.RuntimeTailscaleNodeID, tsEndpoint)

		tsMembers := []string{tsNodeTag, "rw-direct"}
		tsResolved := []domain.ActionRef{{Kind: "endpoint", Ref: domain.RuntimeTailscaleNodeID}, {Kind: "direct"}}
		if ts.PreferDirect {
			tsMembers = []string{"rw-direct", tsNodeTag}
			tsResolved = []domain.ActionRef{{Kind: "direct"}, {Kind: "endpoint", Ref: domain.RuntimeTailscaleNodeID}}
		}
		tsGroup := map[string]any{"type": "selector", "tag": tsGroupTag, "outbounds": tsMembers}
		semantics.group("sing-box", domain.RuntimeTailscaleGroupID, "manual", tsResolved, tsGroup)
		outbounds = append(outbounds, tsGroup)
	}
	defaultListen := p.Runtime.BindAddress
	if defaultListen == "" {
		if p.Runtime.AllowLan != nil && *p.Runtime.AllowLan {
			defaultListen = "0.0.0.0"
		} else {
			defaultListen = "127.0.0.1"
		}
	} else if defaultListen == "*" {
		defaultListen = "0.0.0.0"
	}
	proxyInboundTags := []string{}
	tunInboundTags := []string{}
	perInboundSniffTags := []string{}
	firstHTTPProxyServer := ""
	firstHTTPProxyPort := 0
	recordLocalHTTPProxy := func(listen string, port int) {
		if firstHTTPProxyPort != 0 || port <= 0 {
			return
		}
		host := listen
		if host == "" || host == "*" || host == "0.0.0.0" || host == "::" {
			host = "127.0.0.1"
		}
		firstHTTPProxyServer = host
		firstHTTPProxyPort = port
	}
	if p.Runtime.MixedPort > 0 {
		proxyInboundTags = append(proxyInboundTags, "rw-mixed")
		recordLocalHTTPProxy(defaultListen, p.Runtime.MixedPort)
	}
	if t := p.Runtime.TUN; t != nil && t.Enabled {
		tunInboundTags = append(tunInboundTags, "rw-tun")
	}
	for _, inb := range p.Runtime.Inbounds {
		tag := inb.EffectiveTag()
		if !p.Runtime.Sniff && inb.Sniff != nil && *inb.Sniff {
			perInboundSniffTags = append(perInboundSniffTags, tag)
		}
		switch inb.Type {
		case "mixed", "http":
			proxyInboundTags = append(proxyInboundTags, tag)
			l := inb.Listen
			if l == "" {
				l = defaultListen
			}
			recordLocalHTTPProxy(l, inb.Port)
		case "socks":
			proxyInboundTags = append(proxyInboundTags, tag)
		case "tun":
			tunInboundTags = append(tunInboundTags, tag)
		}
	}
	splitPlan := deriveSplitDNSPlan(p, names, "rw-direct")
	hasTUNDNSHijack := p.Runtime.TUN != nil && p.Runtime.TUN.Enabled && len(p.Runtime.TUN.DNSHijack) > 0
	for _, inb := range p.Runtime.Inbounds {
		if inb.Type == "tun" && inb.TUN != nil && len(inb.TUN.DNSHijack) > 0 {
			hasTUNDNSHijack = true
		}
	}
	rules := []any{}
	hasGlobalOrPerInboundSniff := false
	if p.Runtime.Sniff {
		rules = append(rules, map[string]any{"action": "sniff"})
		hasGlobalOrPerInboundSniff = true
	} else if len(perInboundSniffTags) > 0 {
		rules = append(rules, map[string]any{"inbound": perInboundSniffTags, "action": "sniff"})
		hasGlobalOrPerInboundSniff = true
	}
	if len(tunInboundTags) > 0 && p.Runtime.DNS != nil && (hasTUNDNSHijack || p.Runtime.DNS.Mode == "fake-ip" || splitPlan.Active) {
		if hasGlobalOrPerInboundSniff {
			rules = append(rules, map[string]any{"protocol": []string{"dns"}, "action": "hijack-dns"})
		} else {
			rules = append(rules, map[string]any{"port": []int{53}, "action": "hijack-dns"})
		}
	}
	if hasRuntimeTailscale && p.Runtime.DNS != nil && len(tsDotSuffixes) > 0 {
		rules = append(rules, map[string]any{"domain_suffix": tsDotSuffixes, "action": "resolve"})
	}
	if p.Runtime.DNS != nil {
		for _, dnsRule := range domain.OrderedDNSRules(p.Runtime.DNS.Rules) {
			normDom := strings.ToLower(strings.TrimSuffix(dnsRule.Domain, "."))
			if hasRuntimeTailscale && dnsRule.Match == "domain-suffix" && tsSuffixSet[normDom] {
				continue
			}
			field := "domain"
			value := normDom
			switch dnsRule.Match {
			case "domain-suffix":
				field = "domain_suffix"
				value = "." + value
			case "domain-keyword":
				field = "domain_keyword"
			case "domain-regex":
				field = "domain_regex"
				value = dnsRule.Domain
			}
			rules = append(rules, map[string]any{field: []string{value}, "action": "resolve"})
		}
	}
	if hasRuntimeTailscale {
		tsGroupTag := names[domain.RuntimeTailscaleGroupID]
		if len(tsDotSuffixes) > 0 {
			rules = append(rules, map[string]any{"domain_suffix": tsDotSuffixes, "outbound": tsGroupTag})
		}
		rules = append(rules, map[string]any{"ip_cidr": []string{"100.64.0.0/10", "fd7a:115c:a1e0::/48"}, "outbound": tsGroupTag})
	}
	wantsFakeIP := p.Runtime.DNS != nil && p.Runtime.DNS.Mode == "fake-ip"
	emittedStage4Resolve := false
	for _, r := range p.Rules {
		isIPMatch := r.Match.Op == "ip-cidr" || (r.Match.Op == "resource" && splitPlan.IPResources[r.Match.Value])
		if !emittedStage4Resolve && splitPlan.Active && !r.NoResolve && isIPMatch {
			emittedStage4Resolve = true
			if wantsFakeIP && len(tunInboundTags) > 0 {
				if len(proxyInboundTags) > 0 {
					rules = append(rules, map[string]any{"inbound": proxyInboundTags, "action": "resolve", "server": splitPlan.DomesticResolverID})
				}
			} else {
				rules = append(rules, map[string]any{"action": "resolve", "server": splitPlan.DomesticResolverID})
			}
		}
		rule := singboxMatchWithInbounds(r.Match, proxyInboundTags, tunInboundTags)
		singboxAction(rule, r.Action, names)
		rules = append(rules, rule)
	}
	route := map[string]any{"rules": rules}
	if p.DefaultAction.Kind == "reject" {
		rules = append(rules, map[string]any{"action": "reject"})
		route["rules"] = rules
		route["final"] = "rw-direct"
	} else {
		route["final"] = actionName(p.DefaultAction, names, "rw-direct", "")
	}
	sets, remote, err := singboxRuleSets(p.Resources)
	if err != nil {
		return ClientResult{}, err
	}
	for i, resource := range p.Resources {
		if resource.PrimaryFormat().Location != "remote" || resource.DownloadVia == nil && resource.DownloadHTTP == nil {
			continue
		}
		set, ok := sets[i].(map[string]any)
		if !ok {
			return ClientResult{}, fmt.Errorf("RULE_RESOURCE_INTERNAL: resources[%d] is not a mapping", i)
		}
		httpEngine := "go"
		if resource.DownloadHTTP != nil && resource.DownloadHTTP.Engine != "" {
			httpEngine = resource.DownloadHTTP.Engine
		}
		httpClient := map[string]any{"engine": httpEngine}
		if resource.DownloadVia != nil && resource.DownloadVia.Kind != "direct" {
			httpClient["detour"] = actionName(*resource.DownloadVia, names, "rw-direct", "")
		}
		if options := resource.DownloadHTTP; options != nil {
			if tlsOptions := options.TLS; tlsOptions != nil {
				tls := map[string]any{"enabled": true}
				if tlsOptions.DisableSNI {
					tls["disable_sni"] = true
				}
				if tlsOptions.ServerName != "" {
					tls["server_name"] = tlsOptions.ServerName
				}
				if tlsOptions.UTLSFingerprint != "" {
					tls["utls"] = map[string]any{"enabled": true, "fingerprint": strings.ToLower(tlsOptions.UTLSFingerprint)}
				}
				if len(tlsOptions.ALPN) > 0 {
					tls["alpn"] = tlsOptions.ALPN
				}
				if tlsOptions.Certificate != "" {
					tls["certificate"] = tlsOptions.Certificate
				}
				if tlsOptions.CertificatePath != "" {
					tls["certificate_path"] = tlsOptions.CertificatePath
				}
				if len(tlsOptions.CertificatePublicKeySHA256) > 0 {
					tls["certificate_public_key_sha256"] = tlsOptions.CertificatePublicKeySHA256
				}
				if tlsOptions.ClientCertificate != "" {
					tls["client_certificate"] = tlsOptions.ClientCertificate
					tls["client_key"] = tlsOptions.ClientKey
				}
				if tlsOptions.ClientCertificatePath != "" {
					tls["client_certificate_path"] = tlsOptions.ClientCertificatePath
					tls["client_key_path"] = tlsOptions.ClientKeyPath
				}
				if tlsOptions.MinVersion != "" {
					tls["min_version"] = tlsOptions.MinVersion
				}
				if tlsOptions.MaxVersion != "" {
					tls["max_version"] = tlsOptions.MaxVersion
				}
				if echOptions := tlsOptions.ECH; echOptions != nil {
					ech := map[string]any{"enabled": true}
					if echOptions.Config != "" {
						for key, value := range singBoxPublicECH(echOptions.Config) {
							ech[key] = value
						}
					}
					if echOptions.ConfigPath != "" {
						ech["config_path"] = echOptions.ConfigPath
					}
					if echOptions.QueryServerName != "" {
						ech["query_server_name"] = echOptions.QueryServerName
					}
					tls["ech"] = ech
				}
				httpClient["tls"] = tls
			}
			if len(options.Headers) > 0 {
				headers := make(map[string]any, len(options.Headers))
				for name, values := range options.Headers {
					if len(values) == 1 {
						headers[name] = values[0]
					} else {
						headers[name] = values
					}
				}
				httpClient["headers"] = headers
			}
			if options.NetworkStrategy != "" && options.NetworkStrategy != "default" || len(options.NetworkType) > 0 || len(options.FallbackNetworkType) > 0 || options.FallbackDelaySeconds > 0 {
				// sing-box's network selection fields only work in Android/Apple
				// graphical clients when automatic interface detection is enabled.
				route["auto_detect_interface"] = true
			}
			if options.Version != 0 {
				httpClient["version"] = options.Version
			}
			if options.DisableVersionFallback {
				httpClient["disable_version_fallback"] = true
			}
			if options.BindInterface != "" {
				httpClient["bind_interface"] = options.BindInterface
			}
			if options.NetworkNamespace != "" {
				httpClient["netns"] = options.NetworkNamespace
			}
			if options.ProtectPath != "" {
				httpClient["protect_path"] = options.ProtectPath
			}
			if options.IPv4BindAddress != "" {
				httpClient["inet4_bind_address"] = options.IPv4BindAddress
			}
			if options.IPv6BindAddress != "" {
				httpClient["inet6_bind_address"] = options.IPv6BindAddress
			}
			if options.BindAddressNoPort {
				httpClient["bind_address_no_port"] = true
			}
			if options.RoutingMark != 0 {
				httpClient["routing_mark"] = options.RoutingMark
			}
			if options.ReuseAddress {
				httpClient["reuse_addr"] = true
			}
			if options.TCPFastOpen {
				httpClient["tcp_fast_open"] = true
			}
			if options.TCPMultiPath {
				httpClient["tcp_multi_path"] = true
			}
			if options.DisableTCPKeepAlive {
				httpClient["disable_tcp_keep_alive"] = true
			}
			if options.TCPKeepAliveSeconds > 0 {
				httpClient["tcp_keep_alive"] = fmt.Sprintf("%ds", options.TCPKeepAliveSeconds)
			}
			if options.TCPKeepAliveIntervalSeconds > 0 {
				httpClient["tcp_keep_alive_interval"] = fmt.Sprintf("%ds", options.TCPKeepAliveIntervalSeconds)
			}
			if options.UDPFragment {
				httpClient["udp_fragment"] = true
			}
			if options.ConnectTimeoutSeconds != 0 {
				httpClient["connect_timeout"] = fmt.Sprintf("%ds", options.ConnectTimeoutSeconds)
			}
			if options.NetworkStrategy != "" {
				httpClient["network_strategy"] = options.NetworkStrategy
			}
			if len(options.NetworkType) > 0 {
				httpClient["network_type"] = options.NetworkType
			}
			if len(options.FallbackNetworkType) > 0 {
				httpClient["fallback_network_type"] = options.FallbackNetworkType
			}
			if options.FallbackDelaySeconds > 0 {
				httpClient["fallback_delay"] = fmt.Sprintf("%ds", options.FallbackDelaySeconds)
			}
			if options.DomainResolver != "" {
				httpClient["domain_resolver"] = options.DomainResolver
			}
			if options.IdleTimeoutSeconds > 0 {
				httpClient["idle_timeout"] = fmt.Sprintf("%ds", options.IdleTimeoutSeconds)
			}
			if options.KeepAlivePeriodSeconds > 0 {
				httpClient["keep_alive_period"] = fmt.Sprintf("%ds", options.KeepAlivePeriodSeconds)
			}
			if options.StreamReceiveWindowBytes > 0 {
				httpClient["stream_receive_window"] = options.StreamReceiveWindowBytes
			}
			if options.ConnectionReceiveWindowBytes > 0 {
				httpClient["connection_receive_window"] = options.ConnectionReceiveWindowBytes
			}
			if options.MaxConcurrentStreams > 0 {
				httpClient["max_concurrent_streams"] = options.MaxConcurrentStreams
			}
			if options.InitialPacketSize > 0 {
				httpClient["initial_packet_size"] = options.InitialPacketSize
			}
			if options.DisablePathMTUDiscovery {
				httpClient["disable_path_mtu_discovery"] = true
			}
		}
		set["http_client"] = httpClient
	}
	if len(sets) > 0 {
		route["rule_set"] = sets
	}
	buildTUNInbound := func(tag string, t domain.TUNIntent, httpProxy *bool) map[string]any {
		addrs := t.Addresses
		if len(addrs) == 0 {
			addrs = []string{"172.19.0.1/30"}
		}
		tunInb := map[string]any{"type": "tun", "tag": tag, "address": addrs, "auto_route": t.AutoRoute}
		if t.Stack != "" {
			tunInb["stack"] = t.Stack
		}
		if t.MTU > 0 {
			tunInb["mtu"] = t.MTU
		}
		if t.StrictRoute != nil {
			tunInb["strict_route"] = *t.StrictRoute
		}
		if t.EndpointIndependentNat != nil {
			tunInb["endpoint_independent_nat"] = *t.EndpointIndependentNat
		}
		if t.AutoDetectInterface != nil {
			route["auto_detect_interface"] = *t.AutoDetectInterface
		}
		if httpProxy != nil && *httpProxy && firstHTTPProxyPort > 0 {
			tunInb["platform"] = map[string]any{
				"http_proxy": map[string]any{
					"enabled":     true,
					"server":      firstHTTPProxyServer,
					"server_port": firstHTTPProxyPort,
				},
			}
		}
		return tunInb
	}
	inbounds := []any{}
	if p.Runtime.MixedPort > 0 {
		inbounds = append(inbounds, map[string]any{"type": "mixed", "tag": "rw-mixed", "listen": defaultListen, "listen_port": p.Runtime.MixedPort})
	}
	if t := p.Runtime.TUN; t != nil && t.Enabled {
		inbounds = append(inbounds, buildTUNInbound("rw-tun", *t, nil))
	}
	for _, inb := range p.Runtime.Inbounds {
		tag := inb.EffectiveTag()
		switch inb.Type {
		case "mixed", "http", "socks":
			listen := inb.Listen
			if listen == "" {
				listen = defaultListen
			} else if listen == "*" {
				listen = "0.0.0.0"
			}
			item := map[string]any{"type": inb.Type, "tag": tag, "listen": listen, "listen_port": inb.Port}
			if (inb.Type == "mixed" || inb.Type == "http") && inb.SetSystemProxy != nil {
				item["set_system_proxy"] = *inb.SetSystemProxy
			}
			inbounds = append(inbounds, item)
		case "tun":
			tunCfg := domain.TUNIntent{Enabled: true, Addresses: []string{"172.19.0.1/30"}, AutoRoute: true}
			if inb.TUN != nil {
				tunCfg = *inb.TUN
				tunCfg.Enabled = true
			}
			inbounds = append(inbounds, buildTUNInbound(tag, tunCfg, inb.HTTPProxy))
		}
	}
	config := map[string]any{"outbounds": outbounds, "route": route}
	if p.Runtime.LogLevel != "" {
		lvl := p.Runtime.LogLevel
		switch lvl {
		case "warning":
			lvl = "warn"
		case "silent":
			lvl = "panic"
		}
		config["log"] = map[string]any{"level": lvl}
	}
	if len(inbounds) > 0 {
		config["inbounds"] = inbounds
	}
	if len(endpoints) > 0 {
		config["endpoints"] = endpoints
	}
	dnsServers := []any{}
	finalDNS := ""
	if p.Runtime.DNS != nil {
		finalDNS = p.Runtime.DNS.Final
		for _, s := range p.Runtime.DNS.Servers {
			if s.VerifyName != "" {
				return ClientResult{}, fmt.Errorf("SINGBOX_DNS_UNSUPPORTED: use the TLS server name or select Mihomo for a verification-only name")
			}
			server := map[string]any{"type": s.Type, "tag": s.ID, "server": s.Address}
			if s.Type == "http3" {
				server["type"] = "h3"
			}
			if s.Port != 0 {
				server["server_port"] = s.Port
			}
			if s.Path != "" {
				server["path"] = s.Path
			}
			if s.ServerName != "" {
				server["tls"] = map[string]any{"enabled": true, "server_name": s.ServerName}
			}
			if splitPlan.ProxyDetourTag != "" && s.ID != p.Runtime.DNS.Bootstrap && s.ID != p.Runtime.DNS.Direct && !isLocalOrOverlayResolverAddress(s.Address) {
				server["detour"] = splitPlan.ProxyDetourTag
			}
			dnsServers = append(dnsServers, server)
		}
	}
	usedDNSTags := map[string]bool{}
	for _, server := range dnsServers {
		if value, ok := server.(map[string]any); ok {
			if tag, ok := value["tag"].(string); ok {
				usedDNSTags[tag] = true
			}
		}
	}
	for _, server := range openVPNDNSServers {
		if value, ok := server.(map[string]any); ok {
			if baseTag, ok := value["tag"].(string); ok {
				tag := baseTag
				for suffix := 2; usedDNSTags[tag]; suffix++ {
					tag = fmt.Sprintf("%s-%d", baseTag, suffix)
				}
				if openVPNDefaultDNS == baseTag {
					openVPNDefaultDNS = tag
				}
				value["tag"] = tag
				usedDNSTags[tag] = true
			}
		}
		dnsServers = append(dnsServers, server)
	}
	if openVPNDefaultDNS != "" {
		finalDNS = openVPNDefaultDNS
	}
	tailscaleDNSTag := ""
	if hasRuntimeTailscale && (p.Runtime.DNS != nil || len(dnsServers) > 0) {
		tailscaleDNSTag = "rw-tailscale-dns"
		for suffix := 2; usedDNSTags[tailscaleDNSTag]; suffix++ {
			tailscaleDNSTag = fmt.Sprintf("rw-tailscale-dns-%d", suffix)
		}
		usedDNSTags[tailscaleDNSTag] = true
		dnsServers = append(dnsServers, map[string]any{
			"type":     "tailscale",
			"tag":      tailscaleDNSTag,
			"endpoint": names[domain.RuntimeTailscaleNodeID],
		})
	}
	staticHostTag := ""
	staticHosts := map[string]any{}
	if p.Runtime.DNS != nil {
		for _, rule := range p.Runtime.DNS.Rules {
			if len(rule.Addresses) > 0 {
				staticHosts[strings.ToLower(strings.TrimSuffix(rule.Domain, "."))] = rule.Addresses
			}
		}
	}
	if len(staticHosts) > 0 {
		staticHostTag = "rw-static-hosts"
		for suffix := 2; usedDNSTags[staticHostTag]; suffix++ {
			staticHostTag = fmt.Sprintf("rw-static-hosts-%d", suffix)
		}
		usedDNSTags[staticHostTag] = true
		dnsServers = append(dnsServers, map[string]any{"type": "hosts", "tag": staticHostTag, "predefined": staticHosts})
	}
	fakeIPServerTag := ""
	if p.Runtime.DNS != nil && p.Runtime.DNS.Mode == "fake-ip" {
		fakeIPServerTag = "rw-fakeip"
		for suffix := 2; usedDNSTags[fakeIPServerTag]; suffix++ {
			fakeIPServerTag = fmt.Sprintf("rw-fakeip-%d", suffix)
		}
		usedDNSTags[fakeIPServerTag] = true
		fakeipServer := map[string]any{"type": "fakeip", "tag": fakeIPServerTag}
		fakeRange := strings.TrimSpace(p.Runtime.DNS.FakeIPRange)
		if fakeRange == "" {
			fakeRange = "198.18.0.0/15"
		}
		if strings.Contains(fakeRange, ":") {
			fakeipServer["inet6_range"] = fakeRange
		} else {
			fakeipServer["inet4_range"] = fakeRange
			if p.Runtime.DNS.IPv6 == nil || *p.Runtime.DNS.IPv6 {
				fakeipServer["inet6_range"] = "fc00::/18"
			}
		}
		dnsServers = append(dnsServers, fakeipServer)
	}
	if len(dnsServers) > 0 {
		dnsConfig := map[string]any{"servers": dnsServers}
		if finalDNS != "" {
			dnsConfig["final"] = finalDNS
		}
		if p.Runtime.DNS != nil && p.Runtime.DNS.Strategy != "" {
			dnsConfig["strategy"] = strings.ReplaceAll(p.Runtime.DNS.Strategy, "-", "_")
		}
		dnsRules := []any{}
		if tailscaleDNSTag != "" && len(tsDotSuffixes) > 0 {
			dnsRules = append(dnsRules, map[string]any{"domain_suffix": tsDotSuffixes, "action": "route", "server": tailscaleDNSTag})
		}
		if p.Runtime.DNS != nil && len(p.Runtime.DNS.Rules) > 0 {
			for _, rule := range domain.OrderedDNSRules(p.Runtime.DNS.Rules) {
				normDom := strings.ToLower(strings.TrimSuffix(rule.Domain, "."))
				if tailscaleDNSTag != "" && rule.Match == "domain-suffix" && tsSuffixSet[normDom] {
					continue
				}
				matchField := map[string]any{"domain": []string{normDom}}
				switch rule.Match {
				case "domain-suffix":
					matchField = map[string]any{"domain_suffix": []string{"." + normDom}}
				case "domain-keyword":
					matchField = map[string]any{"domain_keyword": []string{strings.ToLower(strings.TrimSuffix(rule.Domain, "."))}}
				case "domain-regex":
					matchField = map[string]any{"domain_regex": []string{rule.Domain}}
				}
				dnsRule := map[string]any{"action": "route", "server": rule.Server}
				if len(rule.Addresses) > 0 {
					dnsRule["server"] = staticHostTag
				}
				for key, value := range matchField {
					dnsRule[key] = value
				}
				dnsRules = append(dnsRules, dnsRule)
			}
		}
		if p.Runtime.DNS != nil && fakeIPServerTag != "" && len(p.Runtime.DNS.FakeIPFilter) > 0 {
			fDoms, fSufs := parseFakeIPFilterLiterals(p.Runtime.DNS.FakeIPFilter)
			realIPServer := finalDNS
			if splitPlan.Active {
				realIPServer = splitPlan.DomesticResolverID
			}
			if realIPServer != "" {
				if len(fDoms) > 0 {
					dnsRules = append(dnsRules, map[string]any{"domain": fDoms, "action": "route", "server": realIPServer})
				}
				if len(fSufs) > 0 {
					dnsRules = append(dnsRules, map[string]any{"domain_suffix": fSufs, "action": "route", "server": realIPServer})
				}
			}
		}
		if p.Runtime.DNS != nil && (splitPlan.Active || fakeIPServerTag != "") {
			for _, step := range splitPlan.Steps {
				switch step.Category {
				case "reject":
					dnsRules = append(dnsRules, map[string]any{step.Field: step.Values, "action": "reject"})
				case "direct":
					targetSrv := finalDNS
					if splitPlan.Active {
						targetSrv = splitPlan.DomesticResolverID
					}
					if targetSrv != "" {
						dnsRules = append(dnsRules, map[string]any{step.Field: step.Values, "action": "route", "server": targetSrv})
					}
				case "proxy":
					if fakeIPServerTag != "" {
						dnsRules = append(dnsRules, map[string]any{step.Field: step.Values, "query_type": []string{"A", "AAAA"}, "action": "route", "server": fakeIPServerTag})
						if finalDNS != "" {
							dnsRules = append(dnsRules, map[string]any{step.Field: step.Values, "action": "route", "server": finalDNS})
						}
					} else if splitPlan.Active && finalDNS != "" {
						dnsRules = append(dnsRules, map[string]any{step.Field: step.Values, "action": "route", "server": finalDNS})
					}
				}
			}
			if splitPlan.Active && splitPlan.CNIPResourceID != "" {
				dnsRules = append(dnsRules, map[string]any{"query_type": []string{"A", "AAAA"}, "action": "evaluate", "server": splitPlan.DomesticResolverID})
				dnsRules = append(dnsRules, map[string]any{"match_response": true, "rule_set": []string{splitPlan.CNIPResourceID}, "action": "respond"})
			}
			if fakeIPServerTag != "" {
				dnsRules = append(dnsRules, map[string]any{"query_type": []string{"A", "AAAA"}, "action": "route", "server": fakeIPServerTag})
			}
		}
		if len(dnsRules) > 0 {
			dnsConfig["rules"] = dnsRules
		}
		config["dns"] = dnsConfig
		defaultResolver := finalDNS
		if p.Runtime.DNS != nil && p.Runtime.DNS.Bootstrap != "" {
			defaultResolver = p.Runtime.DNS.Bootstrap
		}
		if defaultResolver != "" {
			route["default_domain_resolver"] = defaultResolver
		}
	}
	if p.Runtime.StoreSelected != nil || p.Runtime.StoreFakeIP != nil {
		cacheFile := map[string]any{}
		if p.Runtime.StoreSelected != nil {
			cacheFile["enabled"] = *p.Runtime.StoreSelected
		}
		if p.Runtime.StoreFakeIP != nil {
			cacheFile["store_fakeip"] = *p.Runtime.StoreFakeIP
			if _, ok := cacheFile["enabled"]; !ok {
				cacheFile["enabled"] = true
			}
		}
		config["experimental"] = map[string]any{"cache_file": cacheFile}
	}
	_ = remote
	result, err := clientResult("sing-box.json", config, p, names, budget)
	result.Semantics = semantics.snapshot()
	return result, err
}
func singBoxUDPOverTCP(version int) map[string]any {
	return map[string]any{"enabled": true, "version": version}
}

func normalizedHysteriaPorts(values []string) []string {
	ports := make([]string, len(values))
	for i, value := range values {
		ports[i] = value
		if !strings.Contains(value, ":") {
			ports[i] = value + ":" + value
		}
	}
	return ports
}

func singboxConnection(c domain.Connection, tag string) map[string]any {
	if c.Protocol == "shadowtls" {
		tls := map[string]any{"enabled": true}
		if c.TLS.ServerName != "" {
			tls["server_name"] = c.TLS.ServerName
		}
		out := map[string]any{"type": "shadowtls", "tag": tag, "server": c.Host,
			"server_port": c.Port, "version": c.ShadowTLSVersion, "tls": tls}
		if c.Password != "" {
			out["password"] = c.Password
		}
		return out
	}
	if c.Protocol == "naive" {
		tls := map[string]any{"enabled": true}
		if c.TLS.ServerName != "" {
			tls["server_name"] = c.TLS.ServerName
		}
		if c.TLS.ECHConfig != "" {
			tls["ech"] = singBoxPublicECH(c.TLS.ECHConfig)
		}
		out := map[string]any{"type": "naive", "tag": tag, "server": c.Host, "server_port": c.Port,
			"username": c.Username, "password": c.Password, "tls": tls}
		if len(c.NaiveHeaders) != 0 {
			out["extra_headers"] = c.NaiveHeaders
		}
		if c.NaiveConcurrency != 0 {
			out["insecure_concurrency"] = c.NaiveConcurrency
		}
		if c.NaiveReceiveWindow != 0 {
			out["stream_receive_window"] = c.NaiveReceiveWindow
		}
		if c.NaiveQUIC {
			if c.NaiveQUICSessionReceiveWindow != 0 {
				out["quic_session_receive_window"] = c.NaiveQUICSessionReceiveWindow
			}
			out["quic"] = true
			if c.NaiveQUICCongestionControl != "" {
				out["quic_congestion_control"] = c.NaiveQUICCongestionControl
			}
		}
		if c.UDPOverTCPVersion != 0 {
			out["udp_over_tcp"] = singBoxUDPOverTCP(c.UDPOverTCPVersion)
		}
		return out
	}
	if c.Protocol == "snell" {
		out := map[string]any{"type": "snell", "tag": tag, "server": c.Host, "server_port": c.Port,
			"version": c.Snell.Version, "psk": c.Password}
		for key, value := range map[string]string{"network": c.Snell.Network, "obfs_mode": c.Snell.ObfsMode,
			"obfs_host": c.Snell.ObfsHost, "mode": c.Snell.Mode} {
			if value != "" {
				out[key] = value
			}
		}
		if c.Snell.UserKey != "" {
			out["userkey"] = c.Snell.UserKey
		}
		if c.Snell.Reuse {
			out["reuse"] = true
		}
		return out
	}
	if c.Protocol == "ssh" {
		out := map[string]any{"type": "ssh", "tag": tag, "server": c.Host, "server_port": c.Port, "user": c.Username,
			"host_key": c.SSHHostKeys()}
		if c.SSHPrivateKey != "" {
			out["private_key"] = c.SSHPrivateKey
			if c.SSHPrivateKeyPassphrase != "" {
				out["private_key_passphrase"] = c.SSHPrivateKeyPassphrase
			}
		}
		if c.Password != "" {
			out["password"] = c.Password
		}
		if a := c.SSHAlgorithms; a != nil {
			for name, values := range map[string][]string{"host_key_algorithms": a.HostKeyAlgorithms,
				"cipher": a.Ciphers, "mac": a.MACs, "kex_algorithm": a.KeyExchanges} {
				if len(values) != 0 {
					out[name] = values
				}
			}
			if a.ClientVersion != "" {
				out["client_version"] = a.ClientVersion
			}
		}
		return out
	}
	o := map[string]any{"type": c.Protocol, "tag": tag, "server": c.Host, "server_port": c.Port}
	if c.Protocol == "hysteria" {
		o["auth_str"] = c.Password
	}
	if c.Protocol == "hysteria" && c.Hysteria != nil {
		h := c.Hysteria
		if h.Obfs != "" {
			o["obfs"] = h.Obfs
		}
		if h.UpMbps > 0 {
			o["up_mbps"] = h.UpMbps
		}
		if h.DownMbps > 0 {
			o["down_mbps"] = h.DownMbps
		}
		if len(h.Network) > 0 {
			o["network"] = h.Network
		}
		if len(h.ServerPorts) > 0 {
			o["server_ports"] = normalizedHysteriaPorts(h.ServerPorts)
		}
		if h.HopIntervalSeconds > 0 {
			o["hop_interval"] = fmt.Sprintf("%ds", h.HopIntervalSeconds)
		}
	}
	if c.Hysteria2 != nil {
		h := c.Hysteria2
		applySingBoxQUICPackets(o, h.InitialPacketSize, h.DisablePathMTUDiscovery)
		if h.BBRProfile != "" {
			o["bbr_profile"] = h.BBRProfile
		}
		if h.Obfs != nil {
			o["obfs"] = singboxHysteriaObfuscation(h.Obfs)
		}
		if h.UpMbps > 0 {
			o["up_mbps"] = h.UpMbps
		}
		if h.DownMbps > 0 {
			o["down_mbps"] = h.DownMbps
		}
		if len(h.ServerPorts) > 0 {
			o["server_ports"] = normalizedHysteriaPorts(h.ServerPorts)
		}
		if h.HopIntervalSeconds > 0 {
			o["hop_interval"] = fmt.Sprintf("%ds", h.HopIntervalSeconds)
		}
	}
	if c.Protocol == "tuic" {
		o["uuid"] = c.UUID
		if o2 := c.TUIC; o2 != nil {
			if o2.CongestionControl != "" {
				o["congestion_control"] = o2.CongestionControl
			}
			if o2.UDPRelayMode != "" {
				o["udp_relay_mode"] = o2.UDPRelayMode
			}
			if o2.Network != "" {
				o["network"] = o2.Network
			}
			if o2.UDPOverStream {
				o["udp_over_stream"] = true
			}
			if o2.ZeroRTTHandshake {
				o["zero_rtt_handshake"] = true
			}
			applySingBoxQUICPackets(o, o2.InitialPacketSize, o2.DisablePathMTUDiscovery)
			if o2.Heartbeat != "" {
				o["heartbeat"] = o2.Heartbeat
			}
		}
	}
	if c.Protocol == "socks4" || c.Protocol == "socks4a" {
		o["type"] = "socks"
		o["version"] = strings.TrimPrefix(c.Protocol, "socks")
		o["network"] = "tcp"
		if c.Username != "" {
			o["username"] = c.Username
		}
	} else if c.Protocol == "socks" || c.Protocol == "http" {
		if c.Protocol == "socks" {
			o["version"] = "5"
		}
		if c.Username != "" {
			o["username"] = c.Username
			o["password"] = c.Password
		}
		if c.Protocol == "http" && c.TLS != nil {
			tls := map[string]any{"enabled": true}
			if c.TLS.ServerName != "" {
				tls["server_name"] = c.TLS.ServerName
			}
			applySingBoxOutboundTLSAdvanced(tls, c.TLS)
			o["tls"] = tls
		}
	} else if c.Protocol == "vless" || c.Protocol == "trojan" || c.Protocol == "vmess" || (c.Protocol == "hysteria" || c.Protocol == "hysteria2" || c.Protocol == "anytls" || c.Protocol == "tuic") {
		if c.Protocol == "hysteria" {
			// Hysteria v1 uses auth_str, unlike Hysteria2's password field.
		} else if c.Protocol == "trojan" || c.Protocol == "hysteria2" || c.Protocol == "anytls" || c.Protocol == "tuic" {
			o["password"] = c.Password
		} else {
			o["uuid"] = c.UUID
		}
		if c.Protocol == "vmess" {
			o["security"] = vmessSecurity(c)
			o["alter_id"] = 0
		}
		if c.PacketEncoding != "" {
			o["packet_encoding"] = c.PacketEncoding
		}
		if c.Flow != "" {
			o["flow"] = c.Flow
		}
		if c.TLS != nil && c.TLS.Enabled {
			tls := map[string]any{"enabled": true}
			if c.TLS.ServerName != "" {
				tls["server_name"] = c.TLS.ServerName
			}
			if len(c.TLS.ALPN) > 0 {
				tls["alpn"] = c.TLS.ALPN
			}
			if c.TLS.Fingerprint != "" {
				tls["utls"] = map[string]any{"enabled": true, "fingerprint": strings.ToLower(c.TLS.Fingerprint)}
			}
			if c.TLS.ECHConfig != "" {
				tls["ech"] = singBoxPublicECH(c.TLS.ECHConfig)
			}
			if c.TLS.Reality != nil {
				tls["reality"] = map[string]any{"enabled": true, "public_key": c.TLS.Reality.PublicKey, "short_id": c.TLS.Reality.ShortID}
			}
			applySingBoxOutboundTLSAdvanced(tls, c.TLS)
			o["tls"] = tls
		}
		if c.Transport != nil && c.Transport.Type != "tcp" {
			tr := c.Transport
			transport := map[string]any{"type": tr.Type}
			switch tr.Type {
			case "ws":
				transport["path"] = tr.Path
				if tr.MaxEarlyData != 0 {
					transport["max_early_data"] = tr.MaxEarlyData
					if tr.EarlyDataHeaderName != "" {
						transport["early_data_header_name"] = tr.EarlyDataHeaderName
					}
				}
				if headers := transportHeaders(tr, true); len(headers) > 0 {
					transport["headers"] = headers
				}
			case "http":
				if tr.Path != "" {
					transport["path"] = tr.Path
				}
				if len(tr.HTTPHosts) > 0 {
					transport["host"] = tr.HTTPHosts
				} else if tr.Host != "" {
					transport["host"] = []string{tr.Host}
				}
				if tr.HTTPMethod != "" {
					transport["method"] = tr.HTTPMethod
				}
				if tr.HTTPIdleTimeoutSeconds != 0 {
					transport["idle_timeout"] = fmt.Sprintf("%ds", tr.HTTPIdleTimeoutSeconds)
				}
				if tr.HTTPPingTimeoutSeconds != 0 {
					transport["ping_timeout"] = fmt.Sprintf("%ds", tr.HTTPPingTimeoutSeconds)
				}
				if len(tr.Headers) > 0 {
					transport["headers"] = transportHeaders(tr, false)
				}
			case "httpupgrade":
				transport["path"] = tr.Path
				transport["host"] = tr.Host
				if headers := transportHeaders(tr, false); len(headers) > 0 {
					transport["headers"] = headers
				}
			case "grpc":
				transport["service_name"] = tr.ServiceName
				if k := tr.GRPCKeepalive; k != nil {
					transport["idle_timeout"] = fmt.Sprintf("%ds", k.IdleSeconds)
					if k.TimeoutSeconds != 0 {
						transport["ping_timeout"] = fmt.Sprintf("%ds", k.TimeoutSeconds)
					}
					if k.PermitWithoutStream {
						transport["permit_without_stream"] = true
					}
				}
			}
			o["transport"] = transport
		}
	} else {
		o["method"] = c.Method
		o["password"] = c.Password
		if c.Protocol == "shadowsocks" && c.ShadowsocksPlugin != nil {
			o["plugin"] = c.ShadowsocksPlugin.Type
			options := "obfs=" + c.ShadowsocksPlugin.Mode
			if c.ShadowsocksPlugin.Host != "" {
				options += ";obfs-host=" + c.ShadowsocksPlugin.Host
			}
			o["plugin_opts"] = options
		}
	}
	if c.UDPOverTCPVersion != 0 {
		o["udp_over_tcp"] = singBoxUDPOverTCP(c.UDPOverTCPVersion)
	}
	if mux := c.Multiplex; mux != nil {
		options := map[string]any{"enabled": true, "padding": mux.Padding}
		if mux.Protocol != "" {
			options["protocol"] = mux.Protocol
		}
		for name, value := range map[string]int{"max_connections": mux.MaxConnections, "min_streams": mux.MinStreams, "max_streams": mux.MaxStreams} {
			if value != 0 {
				options[name] = value
			}
		}
		if brutal := mux.Brutal; brutal != nil {
			options["brutal"] = map[string]any{"enabled": true, "up_mbps": brutal.UpMbps, "down_mbps": brutal.DownMbps}
		}
		o["multiplex"] = options
	}
	return o
}
func singboxMatch(m domain.MatchExpression) map[string]any {
	return singboxMatchWithInbounds(m, nil, nil)
}

func singboxMatchWithInbounds(m domain.MatchExpression, proxyTags, tunTags []string) map[string]any {
	switch m.Op {
	case "and", "or":
		children := []any{}
		for _, c := range m.Children {
			children = append(children, singboxMatchWithInbounds(c, proxyTags, tunTags))
		}
		return map[string]any{"type": "logical", "mode": m.Op, "rules": children}
	case "not":
		r := singboxMatchWithInbounds(m.Children[0], proxyTags, tunTags)
		r["invert"] = r["invert"] != true
		return r
	case "resource":
		return map[string]any{"rule_set": []string{m.Value}}
	case "domain":
		return map[string]any{"domain": []string{m.Value}}
	case "domain-suffix":
		return map[string]any{"domain_suffix": []string{m.Value}}
	case "domain-keyword":
		return map[string]any{"domain_keyword": []string{m.Value}}
	case "domain-regex":
		return map[string]any{"domain_regex": []string{m.Value}}
	case "server-principal":
		return map[string]any{"auth_user": []string{m.Value}}
	case "ip-version":
		version, _ := strconv.Atoi(m.Value)
		return map[string]any{"ip_version": version}
	case "application-protocol":
		return map[string]any{"protocol": []string{m.Value}}
	case "network":
		return map[string]any{"network": []string{m.Value}}
	case "network-icmp":
		return map[string]any{"network": []string{"icmp"}}
	case "destination-port", "source-port":
		key := "port"
		if m.Op == "source-port" {
			key = "source_port"
		}
		var ports []int
		var ranges []string
		parts := strings.Split(m.Value, ",")
		for _, part := range parts {
			if start, end, ok := strings.Cut(part, "-"); ok {
				ranges = append(ranges, start+":"+end)
			} else {
				port, _ := strconv.Atoi(part)
				ports = append(ports, port)
			}
		}
		fields := map[string]any{}
		if len(ranges) != 0 {
			if len(ports) != 0 {
				combined := make([]string, 0, len(parts))
				for _, part := range parts {
					if start, end, ok := strings.Cut(part, "-"); ok {
						combined = append(combined, start+":"+end)
					} else {
						port, _ := strconv.Atoi(part)
						p := strconv.Itoa(port)
						combined = append(combined, p+":"+p)
					}
				}
				fields[key+"_range"] = combined
			} else {
				fields[key+"_range"] = ranges
			}
		} else if len(ports) != 0 {
			fields[key] = ports
		}
		return fields
	case "source-ip-cidr":
		return map[string]any{"source_ip_cidr": []string{m.Value}}
	case "source-ip-private":
		return map[string]any{"source_ip_is_private": true}
	case "destination-ip-private":
		return map[string]any{"ip_is_private": true}
	case "interface-address":
		name, prefix, _ := strings.Cut(m.Value, "=")
		return map[string]any{"interface_address": map[string][]string{name: {prefix}}}
	case "inbound":
		switch m.Value {
		case "mixed":
			if len(proxyTags) > 0 {
				return map[string]any{"inbound": append([]string{}, proxyTags...)}
			}
			return map[string]any{"inbound": []string{"rw-mixed"}}
		case "tun":
			if len(tunTags) > 0 {
				return map[string]any{"inbound": append([]string{}, tunTags...)}
			}
			return map[string]any{"inbound": []string{"rw-tun"}}
		default:
			return map[string]any{"inbound": []string{m.Value}}
		}
	default:
		return map[string]any{"ip_cidr": []string{m.Value}}
	}
}
func applySingBoxQUICPackets(config map[string]any, size int, disableDiscovery bool) {
	if size != 0 {
		config["initial_packet_size"] = size
	}
	if disableDiscovery {
		config["disable_path_mtu_discovery"] = true
	}
}

func singboxHysteriaObfuscation(options *domain.ObfuscationOptions) map[string]any {
	obfs := map[string]any{"type": options.Type, "password": options.Password}
	if options.MinPacketSize > 0 {
		obfs["min_packet_size"] = options.MinPacketSize
	}
	if options.MaxPacketSize > 0 {
		obfs["max_packet_size"] = options.MaxPacketSize
	}
	return obfs
}

func singboxAction(rule map[string]any, a domain.ActionRef, names map[string]string) {
	if a.Kind == "hijack-dns" {
		rule["action"] = "hijack-dns"
	} else if a.Kind == "reject" {
		rule["action"] = "reject"
	} else {
		rule["action"] = "route"
		rule["outbound"] = actionName(a, names, "rw-direct", "")
	}
}

func transportHeaders(t *domain.TransportOptions, includeHost bool) map[string]string {
	headers := make(map[string]string, len(t.Headers)+1)
	for key, value := range t.Headers {
		headers[key] = value
	}
	if includeHost && t.Host != "" {
		headers["Host"] = t.Host
	}
	return headers
}

func vmessSecurity(c domain.Connection) string {
	if c.VMessSecurity == "" {
		return "auto"
	}
	return c.VMessSecurity
}

func singBoxPublicECH(encoded string) map[string]any {
	raw, _ := base64.StdEncoding.DecodeString(encoded)
	config := pem.EncodeToMemory(&pem.Block{Type: "ECH CONFIGS", Bytes: raw})
	return map[string]any{"enabled": true, "config": strings.Split(strings.TrimSpace(string(config)), "\n")}
}

func applySingBoxOutboundTLSAdvanced(target map[string]any, tls *domain.TLSOptions) {
	if tls == nil {
		return
	}
	if tls.Fragment {
		target["fragment"] = true
		if tls.FragmentFallbackDelay != "" {
			target["fragment_fallback_delay"] = tls.FragmentFallbackDelay
		}
	}
	if tls.RecordFragment {
		target["record_fragment"] = true
	}
	if tls.KernelTX {
		target["kernel_tx"] = true
	}
	if tls.KernelRX {
		target["kernel_rx"] = true
	}
	if tls.Spoof != "" {
		target["spoof"] = tls.Spoof
		if tls.SpoofMethod != "" {
			target["spoof_method"] = tls.SpoofMethod
		}
	}
}

func singBoxClientConnectorInstance(version string) domain.CoreInstance {
	if version == SingBoxVersion || version == ClientSingBoxVersion {
		return domain.CoreInstance{AdapterID: ServerAdapterManagedSingBox, Version: ManagedSingBoxVersion}
	}
	return domain.CoreInstance{AdapterID: ServerAdapterManagedSingBox, Version: version}
}
