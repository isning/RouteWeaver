package render

import (
	"fmt"
	"net"
	"net/url"
	"routeweaver/internal/domain"
	"slices"
	"strconv"
	"strings"
)

type MihomoClient struct{}

// Mihomo action syntax splits commas; a fullwidth comma is a readable,
// deterministic representation, and all references use the allocated name.
func (MihomoClient) NormalizeName(name string) string { return strings.ReplaceAll(name, ",", "，") }

func (MihomoClient) ClientCapability() ClientCapability {
	return ClientCapability{NativeOverride: nativeCapability("bounded-schema-and-references"), AdapterID: "mihomo", Versions: []string{MihomoVersion}, Protocols: []string{"socks", "http", "shadowsocks", "vless", "trojan", "vmess", "hysteria", "hysteria2", "anytls", "tuic"}, Groups: []string{"manual", "url-test", "fallback", "load-balance"}, MatchOps: []string{"domain", "domain-suffix", "domain-keyword", "domain-regex", "ip-cidr", "source-ip-cidr", "destination-port", "source-port", "network", "resource", "and", "or", "not"}, ResourceFormats: []string{"mihomo-yaml", "mihomo-text", "mrs"}, Runtime: []string{"dns", "sniff", "tun"}, TLSFingerprints: []string{"chrome", "firefox", "safari", "ios", "android", "edge", "360", "qq", "random"}, ReservedNames: []string{"DIRECT", "REJECT", "REJECT-DROP", "PASS", "COMPATIBLE", "GLOBAL"}}
}
func (a MihomoClient) RenderClient(p domain.ClientProfileIR, target Target, mode OutputMode, names map[string]string) (ClientResult, error) {
	return a.renderClient(p, target, mode, names, nil)
}
func (MihomoClient) renderClient(p domain.ClientProfileIR, _ Target, mode OutputMode, names map[string]string, budget *renderBudget) (ClientResult, error) {
	semantics := newSemanticCapture(mode)
	proxies := []any{}
	keptEndpoints := make(map[string]bool, len(p.Endpoints))
	var firstEndpointErr error
	for _, e := range p.Endpoints {
		if err := validateClientConnection(e.Connection, (MihomoClient{}).ClientCapability()); err != nil {
			if firstEndpointErr == nil {
				firstEndpointErr = err
			}
			continue
		}
		c := e.Connection
		proxy := map[string]any{"name": names[e.ID], "server": c.Host, "port": c.Port}
		if c.Protocol != "http" {
			proxy["udp"] = true
		}
		switch c.Protocol {
		case "socks", "http":
			proxy["type"] = c.Protocol
			if c.Protocol == "socks" {
				proxy["type"] = "socks5"
			}
			if c.Username != "" {
				proxy["username"] = c.Username
				proxy["password"] = c.Password
			}
			if c.Protocol == "http" && c.TLS != nil {
				proxy["tls"] = true
				if c.TLS.ServerName != "" {
					proxy["sni"] = c.TLS.ServerName
				}
				if c.TLS.CertFingerprint != "" {
					proxy["fingerprint"] = strings.ToLower(c.TLS.CertFingerprint)
				}
			}
		case "vless", "trojan", "vmess", "hysteria", "hysteria2", "anytls", "tuic":
			proxy["type"] = c.Protocol
			if c.Protocol == "vmess" {
				proxy["alterId"] = 0
				proxy["cipher"] = vmessSecurity(c)
			}
			if c.Protocol == "trojan" || c.Protocol == "hysteria" || c.Protocol == "hysteria2" || c.Protocol == "anytls" || c.Protocol == "tuic" {
				proxy["password"] = c.Password
			} else {
				proxy["uuid"] = c.UUID
			}
			if c.PacketEncoding != "" {
				proxy["packet-encoding"] = c.PacketEncoding
			}
			if c.Flow != "" {
				proxy["flow"] = c.Flow
			}
			if c.TLS != nil && c.TLS.Enabled {
				if c.Protocol != "trojan" && c.Protocol != "hysteria" && c.Protocol != "hysteria2" && c.Protocol != "anytls" && c.Protocol != "tuic" {
					proxy["tls"] = true
				}
				if c.TLS.ServerName != "" {
					if c.Protocol == "trojan" || c.Protocol == "hysteria" || c.Protocol == "hysteria2" || c.Protocol == "anytls" || c.Protocol == "tuic" {
						proxy["sni"] = c.TLS.ServerName
					} else {
						proxy["servername"] = c.TLS.ServerName
					}
				}
				if c.TLS.Fingerprint != "" {
					proxy["client-fingerprint"] = strings.ToLower(c.TLS.Fingerprint)
				}
				if c.TLS.CertFingerprint != "" {
					proxy["fingerprint"] = strings.ToLower(c.TLS.CertFingerprint)
				}
				if len(c.TLS.ALPN) > 0 {
					proxy["alpn"] = c.TLS.ALPN
				}
				if c.TLS.ECHConfig != "" {
					proxy["ech-opts"] = map[string]any{"enable": true, "config": c.TLS.ECHConfig}
				}
				if c.TLS.Reality != nil {
					proxy["reality-opts"] = map[string]any{"public-key": c.TLS.Reality.PublicKey, "short-id": c.TLS.Reality.ShortID}
				}
			}
			if c.Transport != nil {
				tr := c.Transport
				proxy["network"] = tr.Type
				switch tr.Type {
				case "ws", "httpupgrade":
					proxy["network"] = "ws"
					opts := map[string]any{"path": tr.Path}
					if tr.MaxEarlyData != 0 {
						opts["max-early-data"] = tr.MaxEarlyData
						if tr.EarlyDataHeaderName != "" {
							opts["early-data-header-name"] = tr.EarlyDataHeaderName
						}
					}
					if headers := transportHeaders(tr, true); len(headers) > 0 {
						opts["headers"] = headers
					}
					if tr.Type == "httpupgrade" {
						opts["v2ray-http-upgrade"] = true
					}
					proxy["ws-opts"] = opts
				case "grpc":
					proxy["grpc-opts"] = map[string]any{"grpc-service-name": tr.ServiceName}
				}
			}
		case "shadowsocks":
			proxy["type"] = "ss"
			proxy["cipher"] = c.Method
			proxy["password"] = c.Password
			if c.ShadowsocksPlugin != nil {
				proxy["plugin"] = c.ShadowsocksPlugin.Type
				pluginOptions := map[string]any{"mode": c.ShadowsocksPlugin.Mode}
				if c.ShadowsocksPlugin.Host != "" {
					pluginOptions["host"] = c.ShadowsocksPlugin.Host
				}
				proxy["plugin-opts"] = pluginOptions
			}
		}
		if c.Protocol == "tuic" {
			proxy["uuid"] = c.UUID
			if o := c.TUIC; o != nil {
				if o.ZeroRTTHandshake {
					proxy["reduce-rtt"] = true
				}
				if o.CongestionControl != "" {
					proxy["congestion-controller"] = o.CongestionControl
				}
				if o.UDPRelayMode != "" {
					proxy["udp-relay-mode"] = o.UDPRelayMode
				}
			}
		}
		if h := c.Hysteria2; h != nil {
			if h.Obfs != nil {
				proxy["obfs"] = h.Obfs.Type
				proxy["obfs-password"] = h.Obfs.Password
				if h.Obfs.Type == "gecko" {
					if h.Obfs.MinPacketSize > 0 {
						proxy["obfs-min-packet-size"] = h.Obfs.MinPacketSize
					}
					if h.Obfs.MaxPacketSize > 0 {
						proxy["obfs-max-packet-size"] = h.Obfs.MaxPacketSize
					}
				}
			}
			if h.UpMbps > 0 {
				proxy["up"] = h.UpMbps
			}
			if h.DownMbps > 0 {
				proxy["down"] = h.DownMbps
			}
			if len(h.ServerPorts) > 0 {
				proxy["ports"] = strings.ReplaceAll(strings.Join(h.ServerPorts, ","), ":", "-")
			}
			if h.HopIntervalSeconds > 0 {
				proxy["hop-interval"] = h.HopIntervalSeconds
			}
		}
		if h := c.Hysteria; h != nil {
			if h.Obfs != "" {
				proxy["obfs"] = h.Obfs
			}
			if h.UpMbps > 0 {
				proxy["up"] = h.UpMbps
			}
			if h.DownMbps > 0 {
				proxy["down"] = h.DownMbps
			}
			if len(h.Network) == 1 {
				proxy["network"] = h.Network[0]
			}
			if len(h.ServerPorts) > 0 {
				proxy["ports"] = strings.ReplaceAll(strings.Join(h.ServerPorts, ","), ":", "-")
			}
			if h.HopIntervalSeconds > 0 {
				proxy["hop-interval"] = h.HopIntervalSeconds
			}
		}
		if c.UDPOverTCPVersion != 0 {
			proxy["udp"] = true
			proxy["udp-over-tcp"] = true
			proxy["udp-over-tcp-version"] = c.UDPOverTCPVersion
		}
		keptEndpoints[e.ID] = true
		semantics.node("mihomo", e.ID, proxy)
		proxies = append(proxies, proxy)
	}
	if len(p.Endpoints) > 0 && len(proxies) == 0 {
		if firstEndpointErr != nil {
			return ClientResult{}, firstEndpointErr
		}
		return ClientResult{}, fmt.Errorf("PROTOCOL_UNSUPPORTED: no compatible endpoints for Mihomo")
	}
	if mode == NodesOnly {
		result, err := clientResult("mihomo-nodes.json", map[string]any{"proxies": proxies}, p, names, budget)
		if err != nil {
			return ClientResult{}, err
		}
		result.Semantics = semantics.snapshot()
		return result, nil
	}
	hasRuntimeTailscale := domain.RuntimeHasEnabledTailscale(p.Runtime)
	if hasRuntimeTailscale {
		ts := *p.Runtime.Tailscale
		tsNodeName := names[domain.RuntimeTailscaleNodeID]
		tsProxy := map[string]any{"name": tsNodeName, "type": "tailscale", "udp": true}
		if ts.AuthKey != "" {
			tsProxy["auth-key"] = ts.AuthKey
		}
		if ts.ControlURL != "" {
			tsProxy["control-url"] = ts.ControlURL
		}
		if ts.Hostname != "" {
			tsProxy["hostname"] = ts.Hostname
		}
		if ts.StateDirectory != "" {
			tsProxy["state-dir"] = ts.StateDirectory
		}
		if ts.AcceptRoutes {
			tsProxy["accept-routes"] = true
		}
		if ts.ExitNode != "" {
			tsProxy["exit-node"] = ts.ExitNode
		}
		if ts.ExitNodeAllowLANAccess {
			tsProxy["exit-node-allow-lan-access"] = true
		}
		semantics.node("mihomo", domain.RuntimeTailscaleNodeID, tsProxy)
		proxies = append(proxies, tsProxy)
	}
	groups := []any{}
	for _, g := range p.Groups {
		if g.XrayLeastLoad != nil {
			return ClientResult{}, fmt.Errorf("GROUP_STRATEGY_SETTINGS_UNSUPPORTED: Mihomo cannot preserve Xray least-load settings")
		}
		if g.Kind == "load-balance" && g.Strategy == "least-load" {
			return ClientResult{}, fmt.Errorf("GROUP_STRATEGY_UNSUPPORTED: Mihomo does not support Xray least-load balancing")
		}
		kind := g.Kind
		if kind == "manual" {
			kind = "select"
		}
		members := []string{}
		resolved := domain.ResolveGroupMembers(g, p.Endpoints)
		filteredResolved := make([]domain.ActionRef, 0, len(resolved))
		for _, m := range resolved {
			if m.Kind == "endpoint" && !keptEndpoints[m.Ref] {
				continue
			}
			filteredResolved = append(filteredResolved, m)
			members = append(members, actionName(m, names, "DIRECT", "REJECT"))
		}
		if len(members) == 0 {
			filteredResolved = []domain.ActionRef{{Kind: "direct"}}
			members = []string{"DIRECT"}
		}
		resolved = filteredResolved
		group := map[string]any{"name": names[g.ID], "type": kind, "proxies": members}
		if g.Icon != "" {
			group["icon"] = g.Icon
		}
		if g.Kind != "manual" {
			testURL := g.TestURL
			if testURL == "" {
				testURL = "https://www.gstatic.com/generate_204"
			}
			interval := g.IntervalSeconds
			if interval <= 0 {
				interval = 300
			}
			group["url"] = testURL
			group["interval"] = interval
		}
		if g.Kind == "url-test" {
			group["tolerance"] = g.ToleranceMS
		}
		if g.Kind == "load-balance" {
			group["strategy"] = g.Strategy
		}
		semantics.group("mihomo", g.ID, g.Kind, resolved, group)
		groups = append(groups, group)
	}
	if hasRuntimeTailscale {
		ts := *p.Runtime.Tailscale
		tsNodeName := names[domain.RuntimeTailscaleNodeID]
		tsGroupName := names[domain.RuntimeTailscaleGroupID]
		tsMembers := []string{tsNodeName, "DIRECT"}
		tsResolved := []domain.ActionRef{{Kind: "endpoint", Ref: domain.RuntimeTailscaleNodeID}, {Kind: "direct"}}
		if ts.PreferDirect {
			tsMembers = []string{"DIRECT", tsNodeName}
			tsResolved = []domain.ActionRef{{Kind: "direct"}, {Kind: "endpoint", Ref: domain.RuntimeTailscaleNodeID}}
		}
		tsGroup := map[string]any{"name": tsGroupName, "type": "select", "proxies": tsMembers}
		if ts.GroupIcon != "" {
			tsGroup["icon"] = ts.GroupIcon
		}
		semantics.group("mihomo", domain.RuntimeTailscaleGroupID, "manual", tsResolved, tsGroup)
		groups = append(groups, tsGroup)
	}
	resourceBehaviors := make(map[string]string, len(p.Resources))
	for _, r := range p.Resources {
		resourceBehaviors[r.ID] = r.PrimaryFormat().Behavior
	}
	rules := []string{}
	if hasRuntimeTailscale {
		tsGroupName := names[domain.RuntimeTailscaleGroupID]
		for _, suf := range p.Runtime.Tailscale.EffectiveMagicDNSSuffixes() {
			rules = append(rules, "DOMAIN-SUFFIX,"+suf+","+tsGroupName)
		}
		rules = append(rules,
			"IP-CIDR,100.64.0.0/10,"+tsGroupName+",no-resolve",
			"IP-CIDR6,fd7a:115c:a1e0::/48,"+tsGroupName+",no-resolve",
		)
	}
	for _, r := range p.Rules {
		line := mihomoMatch(r.Match) + "," + actionName(r.Action, names, "DIRECT", "REJECT")
		if r.NoResolve && (r.Match.Op == "ip-cidr" || r.Match.Op == "source-ip-cidr" || (r.Match.Op == "resource" && resourceBehaviors[r.Match.Value] != "domain")) {
			line += ",no-resolve"
		}
		rules = append(rules, line)
	}
	rules = append(rules, "MATCH,"+actionName(p.DefaultAction, names, "DIRECT", "REJECT"))
	providers := map[string]any{}
	for i, r := range p.Resources {
		if r.DownloadHTTP != nil {
			return ClientResult{}, fmt.Errorf("RULE_DOWNLOAD_HTTP_UNSUPPORTED: Mihomo cannot apply sing-box HTTP client options at resources[%d]", i)
		}
		f := r.PrimaryFormat()
		if f.Behavior != "domain" && f.Behavior != "ipcidr" && f.Behavior != "classical" {
			return ClientResult{}, fmt.Errorf("RULE_BEHAVIOR_UNSUPPORTED: resources[%d]", i)
		}
		format := strings.TrimPrefix(f.Format, "mihomo-")
		if format == "mrs" && f.Behavior == "classical" {
			return ClientResult{}, fmt.Errorf("RULE_FORMAT_UNSUPPORTED: MRS cannot represent classical rules at resources[%d]", i)
		}
		provider := map[string]any{"behavior": f.Behavior, "format": format}
		if f.Location == "local" {
			provider["type"] = "file"
			provider["path"] = f.Path
		} else {
			provider["type"] = "http"
			provider["url"] = f.URL
			provider["interval"] = r.IntervalSeconds
			provider["path"] = "./rules/" + r.ID + "." + format
			if r.DownloadVia != nil {
				via := actionName(*r.DownloadVia, names, "DIRECT", "REJECT")
				if via != "DIRECT" {
					provider["proxy"] = via
				}
			}
		}
		providers[r.ID] = provider
	}
	config := map[string]any{"proxies": proxies, "proxy-groups": groups, "rules": rules}
	if p.Runtime.MixedPort > 0 {
		config["mixed-port"] = p.Runtime.MixedPort
	}
	if p.Runtime.BindAddress != "" {
		config["bind-address"] = p.Runtime.BindAddress
	}
	if p.Runtime.AllowLan != nil {
		config["allow-lan"] = *p.Runtime.AllowLan
	}
	if p.Runtime.Mode != "" {
		config["mode"] = p.Runtime.Mode
	}
	if p.Runtime.LogLevel != "" {
		lvl := p.Runtime.LogLevel
		if lvl == "warn" {
			lvl = "warning"
		}
		config["log-level"] = lvl
	}
	if p.Runtime.IPv6 != nil {
		config["ipv6"] = *p.Runtime.IPv6
	}
	if p.Runtime.UnifiedDelay != nil {
		config["unified-delay"] = *p.Runtime.UnifiedDelay
	}
	if p.Runtime.TCPConcurrent != nil {
		config["tcp-concurrent"] = *p.Runtime.TCPConcurrent
	}
	if p.Runtime.GlobalClientFingerprint != "" {
		config["global-client-fingerprint"] = p.Runtime.GlobalClientFingerprint
	}
	if p.Runtime.FindProcessMode != "" {
		config["find-process-mode"] = p.Runtime.FindProcessMode
	}
	if p.Runtime.StoreSelected != nil || p.Runtime.StoreFakeIP != nil {
		prof := map[string]any{}
		if p.Runtime.StoreSelected != nil {
			prof["store-selected"] = *p.Runtime.StoreSelected
		}
		if p.Runtime.StoreFakeIP != nil {
			prof["store-fake-ip"] = *p.Runtime.StoreFakeIP
		}
		config["profile"] = prof
	}
	if len(providers) > 0 {
		config["rule-providers"] = providers
	}
	splitPlan := deriveSplitDNSPlan(p, names, "DIRECT")
	if p.Runtime.DNS != nil {
		resolvers := map[string]string{}
		resolverAddr := map[string]string{}
		for _, s := range p.Runtime.DNS.Servers {
			if s.ServerName != "" && !strings.EqualFold(s.ServerName, strings.TrimSpace(s.Address)) {
				return ClientResult{}, fmt.Errorf("MIHOMO_DNS_UNSUPPORTED: custom TLS server names are not supported for Mihomo DNS resolvers")
			}
			resolverAddr[s.ID] = s.Address
			port := s.Port
			if port == 0 {
				port = 53
				switch s.Type {
				case "tls", "quic":
					port = 853
				case "https", "http3":
					port = 443
				}
			}
			scheme := s.Type
			if scheme == "http3" {
				scheme = "https"
			}
			params := url.Values{}
			nameserver := scheme + "://" + net.JoinHostPort(s.Address, strconv.Itoa(port))
			if scheme == "https" {
				path := s.Path
				if path == "" {
					path = "/dns-query"
				}
				nameserver += path
				if s.Type == "http3" {
					params.Set("h3", "true")
				}
			}
			if s.VerifyName != "" {
				params.Set("name-cert-verify", s.VerifyName)
			}
			if len(params) != 0 {
				nameserver += "#" + params.Encode()
			}
			resolvers[s.ID] = nameserver
		}
		final, ok := resolvers[p.Runtime.DNS.Final]
		if !ok {
			return ClientResult{}, fmt.Errorf("MIHOMO_DNS_UNSUPPORTED: selected resolver is missing")
		}
		dnsConfig := map[string]any{
			"enable":     true,
			"nameserver": []string{final},
		}
		if p.Runtime.DNS.Bootstrap != "" {
			if addr := resolverAddr[p.Runtime.DNS.Bootstrap]; addr != "" {
				dnsConfig["default-nameserver"] = []string{addr}
			}
			if rs, exists := resolvers[p.Runtime.DNS.Bootstrap]; exists {
				dnsConfig["proxy-server-nameserver"] = []string{rs}
			}
		}
		if p.Runtime.DNS.Direct != "" {
			if rs, exists := resolvers[p.Runtime.DNS.Direct]; exists {
				dnsConfig["direct-nameserver"] = []string{rs}
			}
		} else if splitPlan.Active {
			if rs, exists := resolvers[splitPlan.DomesticResolverID]; exists {
				dnsConfig["direct-nameserver"] = []string{rs}
			}
		}
		if len(p.Runtime.DNS.Fallback) > 0 {
			fallbacks := make([]string, 0, len(p.Runtime.DNS.Fallback))
			for _, id := range p.Runtime.DNS.Fallback {
				if rs, exists := resolvers[id]; exists {
					fallbacks = append(fallbacks, rs)
				}
			}
			if len(fallbacks) > 0 {
				dnsConfig["fallback"] = fallbacks
			}
		}
		if p.Runtime.DNS.RespectRules {
			dnsConfig["respect-rules"] = true
		}
		if p.Runtime.DNS.Mode != "" {
			dnsConfig["enhanced-mode"] = p.Runtime.DNS.Mode
		}
		if p.Runtime.DNS.FakeIPRange != "" {
			dnsConfig["fake-ip-range"] = p.Runtime.DNS.FakeIPRange
		}
		fakeIPFilter := slices.Clone(p.Runtime.DNS.FakeIPFilter)
		if p.Runtime.DNS.Mode == "fake-ip" && splitPlan.Active {
			seenFilter := make(map[string]bool, len(fakeIPFilter)+len(splitPlan.DirectRuleSets))
			for _, entry := range fakeIPFilter {
				seenFilter[entry] = true
			}
			proxyDomSet := make(map[string]bool, len(splitPlan.ProxyDomains))
			for _, d := range splitPlan.ProxyDomains {
				proxyDomSet[d] = true
			}
			proxySufSet := make(map[string]bool, len(splitPlan.ProxySuffixes))
			for _, s := range splitPlan.ProxySuffixes {
				proxySufSet[s] = true
			}
			for _, resID := range splitPlan.DirectRuleSets {
				token := "rule-set:" + resID
				if !seenFilter[token] {
					seenFilter[token] = true
					fakeIPFilter = append(fakeIPFilter, token)
				}
			}
			for _, d := range splitPlan.DirectDomains {
				if !proxyDomSet[d] && !seenFilter[d] {
					seenFilter[d] = true
					fakeIPFilter = append(fakeIPFilter, d)
				}
			}
			for _, s := range splitPlan.DirectSuffixes {
				token := "+." + s
				if !proxySufSet[s] && !seenFilter[token] {
					seenFilter[token] = true
					fakeIPFilter = append(fakeIPFilter, token)
				}
			}
		}
		if p.Runtime.DNS.Mode == "fake-ip" && hasRuntimeTailscale {
			for _, suf := range p.Runtime.Tailscale.EffectiveMagicDNSSuffixes() {
				token := "+." + suf
				if !slices.Contains(fakeIPFilter, token) {
					fakeIPFilter = append(fakeIPFilter, token)
				}
			}
		}
		if len(fakeIPFilter) > 0 {
			dnsConfig["fake-ip-filter"] = fakeIPFilter
		}
		if p.Runtime.DNS.IPv6 != nil {
			dnsConfig["ipv6"] = *p.Runtime.DNS.IPv6
		}
		if p.Runtime.DNS.UseHosts != nil {
			dnsConfig["use-hosts"] = *p.Runtime.DNS.UseHosts
		}
		if p.Runtime.DNS.UseSystemHosts != nil {
			dnsConfig["use-system-hosts"] = *p.Runtime.DNS.UseSystemHosts
		}
		policy := map[string]any{}
		staticHosts := map[string]any{}
		if splitPlan.Active {
			if domesticRS, exists := resolvers[splitPlan.DomesticResolverID]; exists {
				for _, resID := range splitPlan.DirectRuleSets {
					policy["rule-set:"+resID] = domesticRS
				}
				for _, d := range splitPlan.DirectDomains {
					policy[d] = domesticRS
				}
				for _, s := range splitPlan.DirectSuffixes {
					policy["+."+s] = domesticRS
				}
			}
			for _, d := range splitPlan.ProxyDomains {
				policy[d] = final
			}
			for _, s := range splitPlan.ProxySuffixes {
				policy["+."+s] = final
			}
		}
		for _, rule := range p.Runtime.DNS.Rules {
			if len(rule.Addresses) > 0 {
				staticHosts[strings.ToLower(strings.TrimSuffix(rule.Domain, "."))] = rule.Addresses
				continue
			}
			resolver, exists := resolvers[rule.Server]
			if !exists {
				return ClientResult{}, fmt.Errorf("MIHOMO_DNS_UNSUPPORTED: DNS rule resolver %q is missing", rule.Server)
			}
			if rule.Match == "domain-regex" || rule.Match == "domain-keyword" {
				continue
			}
			key := strings.ToLower(strings.TrimSuffix(rule.Domain, "."))
			if rule.Match == "domain-suffix" {
				key = "+." + key
			}
			policy[key] = resolver
		}
		if hasRuntimeTailscale {
			tsResolver := "tailscale://" + names[domain.RuntimeTailscaleNodeID]
			for _, suf := range p.Runtime.Tailscale.EffectiveMagicDNSSuffixes() {
				policy["+."+suf] = tsResolver
			}
		}
		if len(staticHosts) > 0 {
			config["hosts"] = staticHosts
		}
		if len(policy) > 0 {
			dnsConfig["nameserver-policy"] = policy
		}
		config["dns"] = dnsConfig
	}
	if domain.RuntimeHasAnySniff(p.Runtime) {
		sniffer := map[string]any{"enable": true, "sniff": map[string]any{"HTTP": map[string]any{"ports": []int{80, 8080}}, "TLS": map[string]any{"ports": []int{443}}, "QUIC": map[string]any{"ports": []int{443}}}}
		o := p.Runtime.SniffOptions
		if o != nil && o.OverrideDestination != nil {
			sniffer["override-destination"] = *o.OverrideDestination
		} else if splitPlan.Active {
			sniffer["override-destination"] = false
		}
		if o != nil {
			if o.ForceDNSMapping != nil {
				sniffer["force-dns-mapping"] = *o.ForceDNSMapping
			}
			if o.ParsePureIP != nil {
				sniffer["parse-pure-ip"] = *o.ParsePureIP
			}
			if len(o.SkipDomain) > 0 {
				sniffer["skip-domain"] = o.SkipDomain
			}
			if len(o.ForceDomain) > 0 {
				sniffer["force-domain"] = o.ForceDomain
			}
		}
		config["sniffer"] = sniffer
	}
	buildMihomoTUN := func(t domain.TUNIntent) map[string]any {
		tunCfg := map[string]any{"enable": true, "auto-route": t.AutoRoute}
		if len(t.Addresses) > 0 {
			var v4, v6 []string
			for _, addr := range t.Addresses {
				if strings.Contains(addr, ":") {
					v6 = append(v6, addr)
				} else {
					v4 = append(v4, addr)
				}
			}
			if len(v4) > 0 {
				tunCfg["inet4-address"] = v4
			}
			if len(v6) > 0 {
				tunCfg["inet6-address"] = v6
			}
		}
		if t.Stack != "" {
			tunCfg["stack"] = t.Stack
		}
		if t.MTU > 0 {
			tunCfg["mtu"] = t.MTU
		}
		if t.AutoDetectInterface != nil {
			tunCfg["auto-detect-interface"] = *t.AutoDetectInterface
		}
		if t.StrictRoute != nil {
			tunCfg["strict-route"] = *t.StrictRoute
		}
		if len(t.DNSHijack) > 0 {
			tunCfg["dns-hijack"] = t.DNSHijack
		}
		if t.EndpointIndependentNat != nil {
			tunCfg["endpoint-independent-nat"] = *t.EndpointIndependentNat
		}
		return tunCfg
	}
	if t := p.Runtime.TUN; t != nil && t.Enabled {
		config["tun"] = buildMihomoTUN(*t)
	}
	if len(p.Runtime.Inbounds) > 0 {
		listeners := []any{}
		for _, inb := range p.Runtime.Inbounds {
			switch inb.Type {
			case "mixed", "http", "socks":
				entry := map[string]any{
					"name": inb.EffectiveTag(),
					"type": inb.Type,
					"port": inb.Port,
				}
				if inb.Listen != "" {
					listen := inb.Listen
					if listen == "*" {
						listen = "0.0.0.0"
					}
					entry["listen"] = listen
				}
				if inb.Type != "http" {
					entry["udp"] = true
				}
				listeners = append(listeners, entry)
			case "tun":
				if config["tun"] == nil {
					tunCfg := domain.TUNIntent{Enabled: true, Addresses: []string{"172.19.0.1/30"}, AutoRoute: true}
					if inb.TUN != nil {
						tunCfg = *inb.TUN
						tunCfg.Enabled = true
					}
					config["tun"] = buildMihomoTUN(tunCfg)
				}
			}
		}
		if len(listeners) > 0 {
			config["listeners"] = listeners
		}
	}
	result, err := clientResult("mihomo.json", config, p, names, budget)
	result.Semantics = semantics.snapshot()
	return result, err
}
func mihomoMatch(m domain.MatchExpression) string {
	switch m.Op {
	case "domain":
		return "DOMAIN," + m.Value
	case "domain-suffix":
		return "DOMAIN-SUFFIX," + m.Value
	case "domain-keyword":
		return "DOMAIN-KEYWORD," + m.Value
	case "domain-regex":
		return "DOMAIN-REGEX," + m.Value
	case "ip-cidr":
		if strings.Contains(m.Value, ":") {
			return "IP-CIDR6," + m.Value
		}
		return "IP-CIDR," + m.Value
	case "source-ip-cidr":
		return "SRC-IP-CIDR," + m.Value
	case "destination-port", "source-port":
		rule := "DST-PORT,"
		if m.Op == "source-port" {
			rule = "SRC-PORT,"
		}
		ports := strings.Split(m.Value, ",")
		const maxRangesPerRule = 28
		if len(ports) <= maxRangesPerRule {
			return rule + strings.Join(ports, "/")
		}
		var alternatives []string
		for chunk := range slices.Chunk(ports, maxRangesPerRule) {
			alternatives = append(alternatives, "("+rule+strings.Join(chunk, "/")+")")
		}
		return "OR,(" + strings.Join(alternatives, ",") + ")"
	case "network":
		return "NETWORK," + m.Value
	case "resource":
		return "RULE-SET," + m.Value
	default:
		children := []string{}
		for _, child := range m.Children {
			children = append(children, "("+mihomoMatch(child)+")")
		}
		return strings.ToUpper(m.Op) + ",(" + strings.Join(children, ",") + ")"
	}
}
