package render

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"routeweaver/internal/domain"
)

// XrayFullConfig exports a single executable configuration when the complete
// intent can be expressed by the Xray client adapter.
func XrayFullConfig(p domain.ClientProfileIR, names map[string]string) string {
	body, _ := compileXrayFullConfig(p, names)
	return body
}

func compileXrayFullConfig(p domain.ClientProfileIR, names map[string]string) (string, error) {
	if p.NativeOverride != nil || len(p.Resources) != 0 || domain.RuntimeHasEnabledTUN(p.Runtime) {
		return "", fmt.Errorf("XRAY_RUNTIME_UNSUPPORTED: remove native overrides, rule resources or TUN before exporting Xray")
	}
	if len(p.Groups) > 256 || len(p.Endpoints) > 256 || len(p.Rules) > 256 {
		return "", fmt.Errorf("XRAY_CONFIGURATION_LIMIT: use up to 256 endpoints, groups and rules each")
	}
	if !p.Runtime.Sniff {
		for i, rule := range p.Rules {
			if matchUsesOperator(rule.Match, "application-protocol") || matchUsesOperator(rule.Match, "http-header") {
				return "", fmt.Errorf("RULE_SNIFF_REQUIRED: rules[%d] requires protocol sniffing", i)
			}
		}
	}
	var upstream domain.CoreDNSUpstream
	if p.Runtime.DNS != nil {
		for _, resolver := range p.Runtime.DNS.Servers {
			if resolver.ID == p.Runtime.DNS.Final {
				if resolver.Type == "http3" {
					return "", fmt.Errorf("XRAY_DNS_UNSUPPORTED: select a different final DNS transport or use sing-box or Mihomo for HTTP/3")
				}
				if resolver.ServerName != "" || resolver.VerifyName != "" {
					return "", fmt.Errorf("XRAY_DNS_UNSUPPORTED: clear the final DNS resolver certificate name or choose a compatible client")
				}
				upstream = domain.CoreDNSUpstream{Address: resolver.Address, Port: resolver.Port, Transport: resolver.Type, Path: resolver.Path}
				break
			}
		}
		if upstream.Address == "" || upstream.Transport != "udp" && upstream.Transport != "tcp" && upstream.Transport != "https" && upstream.Transport != "quic" {
			return "", fmt.Errorf("XRAY_DNS_UNSUPPORTED: select a UDP, TCP, HTTPS or QUIC final DNS resolver")
		}
	}
	direct := map[string]any{"tag": "rw-direct", "protocol": "freedom"}
	if upstream.Address != "" {
		direct["settings"] = map[string]any{"domainStrategy": "ForceIP"}
	}
	tags := make(map[string]string, len(p.Endpoints))
	outbounds := []any{
		map[string]any{"tag": "rw-reject", "protocol": "blackhole"},
		direct,
	}
	for i, endpoint := range p.Endpoints {
		if !supportsXrayClientOutbound(endpoint.Connection) || names[endpoint.ID] == "" {
			return "", fmt.Errorf("XRAY_ENDPOINT_UNSUPPORTED: endpoints[%d] cannot be exported", i)
		}
	}
	tags, err := xrayClientEndpointTags(p.Endpoints)
	if err != nil {
		return "", err
	}
	for _, endpoint := range p.Endpoints {
		tag := tags[endpoint.ID]
		outbound := xrayConnection(endpoint.Connection, tag)
		if upstream.Address != "" {
			stream, ok := outbound["streamSettings"].(map[string]any)
			if !ok {
				stream = map[string]any{}
				outbound["streamSettings"] = stream
			}
			stream["sockopt"] = map[string]any{"domainStrategy": "ForceIP"}
		}
		outbounds = append(outbounds, outbound)
	}
	balancers, observatory, burstObservatory, err := compileXrayClientGroups(p, tags)
	if err != nil {
		return "", err
	}
	const inboundTag = "rw-mixed"
	rules, resolveIP, ok := xrayClientFlatRules(p, tags, inboundTag)
	if !ok {
		rules, ok = xrayClientDomainRules(p, tags, inboundTag)
	}
	if !ok {
		return "", fmt.Errorf("XRAY_RULE_COMBINATION_UNSUPPORTED: simplify the rule conditions while preserving their order")
	}
	defaultXrayListen := p.Runtime.BindAddress
	if defaultXrayListen == "" {
		if p.Runtime.AllowLan != nil && *p.Runtime.AllowLan {
			defaultXrayListen = "0.0.0.0"
		} else {
			defaultXrayListen = "127.0.0.1"
		}
	} else if defaultXrayListen == "*" {
		defaultXrayListen = "0.0.0.0"
	}
	inbounds := []any{}
	if p.Runtime.MixedPort > 0 {
		inbound := map[string]any{
			"listen": defaultXrayListen, "port": p.Runtime.MixedPort, "tag": inboundTag, "protocol": "socks",
			"settings": map[string]any{"auth": "noauth", "udp": true},
		}
		if p.Runtime.Sniff {
			inbound["sniffing"] = map[string]any{"enabled": true, "routeOnly": true, "destOverride": []string{"http", "tls", "quic"}}
		}
		inbounds = append(inbounds, inbound)
	}
	for _, inb := range p.Runtime.Inbounds {
		if inb.Type != "mixed" && inb.Type != "socks" && inb.Type != "http" {
			continue
		}
		l := inb.Listen
		if l == "" {
			l = defaultXrayListen
		} else if l == "*" {
			l = "0.0.0.0"
		}
		proto := "socks"
		settings := map[string]any{"auth": "noauth", "udp": true}
		if inb.Type == "http" {
			proto = "http"
			settings = map[string]any{}
		}
		entry := map[string]any{
			"listen": l, "port": inb.Port, "tag": inb.EffectiveTag(), "protocol": proto,
		}
		if len(settings) > 0 {
			entry["settings"] = settings
		}
		if p.Runtime.Sniff || (inb.Sniff != nil && *inb.Sniff) {
			entry["sniffing"] = map[string]any{"enabled": true, "routeOnly": true, "destOverride": []string{"http", "tls", "quic"}}
		}
		inbounds = append(inbounds, entry)
	}
	strategy := "AsIs"
	if resolveIP {
		strategy = "IPOnDemand"
	}
	config := map[string]any{
		"outbounds": outbounds,
		"routing":   map[string]any{"domainStrategy": strategy, "rules": rules},
	}
	if p.Runtime.LogLevel != "" {
		lvl := p.Runtime.LogLevel
		switch lvl {
		case "warn":
			lvl = "warning"
		case "silent":
			lvl = "none"
		}
		config["log"] = map[string]any{"loglevel": lvl}
	}
	if len(inbounds) > 0 {
		config["inbounds"] = inbounds
	}
	if len(balancers) > 0 {
		routing := config["routing"].(map[string]any)
		routing["balancers"] = balancers
		if burstObservatory != nil {
			config["burstObservatory"] = burstObservatory
		} else if observatory != nil {
			config["observatory"] = observatory
		}
	}
	if upstream.Address != "" {
		addXrayDNSUpstream(config, upstream, "", false, domain.CoreDNSCacheRefresh{})
		if len(p.Runtime.DNS.Rules) > 0 {
			dnsConfig := config["dns"].(map[string]any)
			hosts := map[string]any{}
			resolverByID := make(map[string]domain.DNSResolver, len(p.Runtime.DNS.Servers))
			for _, resolver := range p.Runtime.DNS.Servers {
				resolverByID[resolver.ID] = resolver
			}
			entries := dnsConfig["servers"].([]any)
			for _, rule := range domain.OrderedDNSRules(p.Runtime.DNS.Rules) {
				if len(rule.Addresses) > 0 {
					hosts[strings.ToLower(strings.TrimSuffix(rule.Domain, "."))] = rule.Addresses
					continue
				}
				prefix := "full:"
				switch rule.Match {
				case "domain-suffix":
					prefix = "domain:"
				case "domain-keyword":
					prefix = "keyword:"
				case "domain-regex":
					prefix = "regexp:"
				}
				resolver := resolverByID[rule.Server]
				entry, err := xrayClientDNSResolver(resolver)
				if err != nil {
					return "", err
				}
				value := strings.ToLower(strings.TrimSuffix(rule.Domain, "."))
				if rule.Match == "domain-regex" {
					value = rule.Domain
				}
				entry["domains"] = []string{prefix + value}
				entries = append(entries, entry)
			}
			dnsConfig["servers"] = entries
			if len(hosts) > 0 {
				dnsConfig["hosts"] = hosts
			}
		}
	}
	body, err := marshalCompactJSONNoHTMLEscape(config)
	if err != nil || len(body) > maxXrayNodesBytes {
		return "", fmt.Errorf("XRAY_ARTIFACT_LIMIT: configuration exceeds the export size limit")
	}
	return string(body), nil
}

func xrayClientDNSResolver(resolver domain.DNSResolver) (map[string]any, error) {
	if resolver.ServerName != "" || resolver.VerifyName != "" || resolver.Type == "http3" || resolver.Type == "tls" {
		return nil, fmt.Errorf("XRAY_DNS_UNSUPPORTED: domain-specific resolvers require UDP, TCP, HTTPS or QUIC without a custom certificate name")
	}
	port := resolver.Port
	if port == 0 {
		port = 53
		switch resolver.Type {
		case "https":
			port = 443
		case "quic":
			port = 853
		}
	}
	address := resolver.Address
	switch resolver.Type {
	case "udp":
	case "tcp":
		address = "tcp://" + net.JoinHostPort(address, strconv.Itoa(port))
	case "quic":
		address = "quic+local://" + net.JoinHostPort(address, strconv.Itoa(port))
	case "https":
		path := resolver.Path
		if path == "" {
			path = "/dns-query"
		}
		address = "https+local://" + net.JoinHostPort(address, strconv.Itoa(port)) + path
	default:
		return nil, fmt.Errorf("XRAY_DNS_UNSUPPORTED: domain-specific resolver transport is unsupported")
	}
	return map[string]any{"address": address, "port": port}, nil
}

func compileXrayClientGroups(profile domain.ClientProfileIR, tags map[string]string) ([]any, map[string]any, map[string]any, error) {
	groups := make(map[string]domain.ActionRef, len(profile.Groups))
	for _, group := range profile.Groups {
		if group.XrayFallbackEndpointID != "" {
			if group.Kind != "url-test" && group.Kind != "load-balance" {
				return nil, nil, nil, fmt.Errorf("XRAY_GROUP_FALLBACK_UNSUPPORTED: fallback requires a health-tested group")
			}
			if tags[group.XrayFallbackEndpointID] == "" {
				return nil, nil, nil, fmt.Errorf("XRAY_GROUP_FALLBACK_UNSUPPORTED: fallback endpoint is unavailable")
			}
		}
		if group.XrayLeastLoad != nil && (group.Kind != "load-balance" || group.Strategy != "least-load") {
			return nil, nil, nil, fmt.Errorf("XRAY_GROUP_LEAST_LOAD_SETTINGS_UNSUPPORTED: settings require the least-load strategy")
		}
		if _, exists := groups[group.ID]; exists {
			return nil, nil, nil, fmt.Errorf("XRAY_GROUP_IDENTITY_COLLISION: duplicate group ID %q", group.ID)
		}
		switch group.Kind {
		case "manual":
			members := domain.ResolveGroupMembers(group, profile.Endpoints)
			if len(members) != 1 {
				return nil, nil, nil, fmt.Errorf("XRAY_GROUP_UNSUPPORTED: manual groups must resolve to one fixed member")
			}
			groups[group.ID] = members[0]
		case "url-test", "load-balance":
			if group.Kind == "load-balance" && group.Strategy != "round-robin" && group.Strategy != "least-load" {
				return nil, nil, nil, fmt.Errorf("XRAY_GROUP_STRATEGY_UNSUPPORTED: Xray supports round-robin and least-load balancing")
			}
			if group.ToleranceMS != 0 {
				return nil, nil, nil, fmt.Errorf("XRAY_GROUP_TOLERANCE_UNSUPPORTED: Xray does not support latency tolerance")
			}
			members := domain.ResolveGroupMembers(group, profile.Endpoints)
			if len(members) < 2 {
				return nil, nil, nil, fmt.Errorf("XRAY_GROUP_MEMBERS_REQUIRED: automatic groups need at least two endpoints")
			}
			for _, member := range members {
				if member.Kind != "endpoint" || tags[member.Ref] == "" {
					return nil, nil, nil, fmt.Errorf("XRAY_GROUP_NESTING_UNSUPPORTED: automatic groups can contain endpoints only")
				}
			}
			tags[group.ID] = xrayClientBalancerTag(group.ID)
		default:
			return nil, nil, nil, fmt.Errorf("XRAY_GROUP_UNSUPPORTED: Xray cannot preserve %s groups", group.Kind)
		}
	}
	for id := range groups {
		path := []string{}
		current := id
		for tags[current] == "" {
			member, exists := groups[current]
			if !exists || len(path) >= len(groups) {
				return nil, nil, nil, fmt.Errorf("XRAY_GROUP_REFERENCE_UNSUPPORTED: cannot flatten manual group")
			}
			path = append(path, current)
			if member.Kind != "group" {
				tags[current] = actionName(member, tags, "rw-direct", "rw-reject")
				if tags[current] == "" {
					return nil, nil, nil, fmt.Errorf("XRAY_GROUP_REFERENCE_UNSUPPORTED: missing fixed group member")
				}
				break
			}
			current = member.Ref
		}
		for _, groupID := range path {
			tags[groupID] = tags[current]
		}
	}
	balancers := []any{}
	probeSelectors := map[string]bool{}
	burstProbeSelectors := map[string]bool{}
	probeURL, probeInterval := "", 0
	needsBurstObservatory := false
	for _, group := range profile.Groups {
		if group.Kind != "url-test" && group.Kind != "load-balance" {
			continue
		}
		url := group.TestURL
		interval := group.IntervalSeconds
		if probeURL != "" && (probeURL != url || probeInterval != interval) {
			return nil, nil, nil, fmt.Errorf("XRAY_GROUP_PROBE_CONFLICT: Xray groups must share one probe URL and interval")
		}
		probeURL, probeInterval = url, interval
		selector := []string{}
		groupSelectors := map[string]bool{}
		for _, member := range domain.ResolveGroupMembers(group, profile.Endpoints) {
			tag := tags[member.Ref]
			for _, endpoint := range profile.Endpoints {
				other := tags[endpoint.ID]
				if other != tag && strings.HasPrefix(other, tag) {
					return nil, nil, nil, fmt.Errorf("XRAY_GROUP_SELECTOR_AMBIGUOUS: endpoint tag %q also selects %q", tag, other)
				}
			}
			if groupSelectors[tag] {
				return nil, nil, nil, fmt.Errorf("XRAY_GROUP_SELECTOR_AMBIGUOUS: duplicate endpoint selector %q", tag)
			}
			groupSelectors[tag] = true
			if group.Kind == "load-balance" && group.Strategy == "least-load" {
				burstProbeSelectors[tag] = true
			} else {
				probeSelectors[tag] = true
			}
			selector = append(selector, tag)
		}
		strategy := "leastPing"
		if group.Kind == "load-balance" {
			strategy = "roundRobin"
			if group.Strategy == "least-load" {
				strategy = "leastLoad"
				needsBurstObservatory = true
			}
		}
		strategyConfig := map[string]any{"type": strategy}
		if settings := group.XrayLeastLoad; group.Kind == "load-balance" && group.Strategy == "least-load" && settings != nil {
			config := map[string]any{}
			if settings.Expected > 0 {
				config["expected"] = settings.Expected
			}
			if settings.MaxRTTMS > 0 {
				config["maxRTT"] = fmt.Sprintf("%dms", settings.MaxRTTMS)
			}
			if settings.FailureTolerance > 0 {
				config["tolerance"] = settings.FailureTolerance
			}
			if len(settings.BaselinesMS) > 0 {
				baselines := make([]string, 0, len(settings.BaselinesMS))
				for _, value := range settings.BaselinesMS {
					baselines = append(baselines, fmt.Sprintf("%dms", value))
				}
				config["baselines"] = baselines
			}
			if len(settings.Costs) > 0 {
				costs := make([]map[string]any, 0, len(settings.Costs))
				for _, cost := range settings.Costs {
					costs = append(costs, map[string]any{"match": cost.Match, "regexp": cost.Regexp, "value": cost.Value})
				}
				config["costs"] = costs
			}
			if len(config) > 0 {
				strategyConfig["settings"] = config
			}
		}
		balancer := map[string]any{
			"tag": xrayClientBalancerTag(group.ID), "selector": selector,
			"strategy": strategyConfig,
		}
		if group.XrayFallbackEndpointID != "" {
			balancer["fallbackTag"] = tags[group.XrayFallbackEndpointID]
		}
		balancers = append(balancers, balancer)
	}
	if len(balancers) == 0 {
		return balancers, nil, nil, nil
	}
	var observatory map[string]any
	var burstObservatory map[string]any
	if needsBurstObservatory {
		// Xray registers both observatory and burstObservatory under the same
		// extension.ObservatoryType key, so emitting ordinary observatory alongside
		// burstObservatory shadows leastLoad statistics. burstObservatory supplies
		// both Alive/Delay (for leastPing) and HealthPing (for leastLoad).
		interval := max(probeInterval, 10) // Xray enforces a 10-second minimum.
		mergedSelectors := make(map[string]bool, len(probeSelectors)+len(burstProbeSelectors))
		for tag := range probeSelectors {
			mergedSelectors[tag] = true
		}
		for tag := range burstProbeSelectors {
			mergedSelectors[tag] = true
		}
		burstTags := make([]string, 0, len(mergedSelectors))
		for tag := range mergedSelectors {
			burstTags = append(burstTags, tag)
		}
		sort.Strings(burstTags)
		burstObservatory = map[string]any{
			"subjectSelector": burstTags,
			"pingConfig": map[string]any{
				"destination": probeURL,
				"interval":    fmt.Sprintf("%ds", interval),
				"sampling":    2,
				"timeout":     "5s",
				"httpMethod":  "HEAD",
			},
		}
	} else if len(probeSelectors) > 0 {
		probeTags := make([]string, 0, len(probeSelectors))
		for tag := range probeSelectors {
			probeTags = append(probeTags, tag)
		}
		sort.Strings(probeTags)
		observatory = map[string]any{
			"subjectSelector": probeTags,
			"probeUrl":        probeURL,
			"probeInterval":   fmt.Sprintf("%ds", probeInterval),
		}
	}
	return balancers, observatory, burstObservatory, nil
}

func xrayClientBalancerTag(id string) string { return "rw-balance-" + id }

// Xray balancer selectors are prefixes, so colliding endpoint IDs need fixed-length tags.
func xrayClientEndpointTags(endpoints []domain.ClientEndpoint) (map[string]string, error) {
	tags := make(map[string]string, len(endpoints))
	for _, endpoint := range endpoints {
		if _, exists := tags[endpoint.ID]; exists {
			return nil, fmt.Errorf("XRAY_ENDPOINT_TAG_COLLISION: duplicate endpoint identity %q", endpoint.ID)
		}
		tags[endpoint.ID] = "node-" + endpoint.ID
	}
	colliding := map[string]bool{}
	for endpointID, tag := range tags {
		for otherID, otherTag := range tags {
			if endpointID != otherID && strings.HasPrefix(otherTag, tag) {
				colliding[endpointID], colliding[otherID] = true, true
			}
		}
	}
	for endpointID := range colliding {
		digest := sha256.Sum256([]byte(endpointID))
		tags[endpointID] = "rw-endpoint-" + hex.EncodeToString(digest[:])
	}
	seen := map[string]string{}
	for endpointID, tag := range tags {
		if otherID, exists := seen[tag]; exists {
			return nil, fmt.Errorf("XRAY_ENDPOINT_TAG_COLLISION: endpoints %q and %q map to the same outbound tag", otherID, endpointID)
		}
		seen[tag] = endpointID
	}
	return tags, nil
}

func xrayClientAction(action domain.ActionRef, groups map[string]bool, tags map[string]string) (string, bool) {
	if action.Kind == "group" && (groups[action.Ref] || strings.HasPrefix(tags[action.Ref], "rw-balance-")) {
		return tags[action.Ref], true
	}
	return actionName(action, tags, "rw-direct", "rw-reject"), false
}

func xrayClientDynamicGroups(profile domain.ClientProfileIR) map[string]bool {
	out := map[string]bool{}
	for _, group := range profile.Groups {
		if group.Kind == "url-test" || group.Kind == "load-balance" {
			out[group.ID] = true
		}
	}
	return out
}

func setXrayClientAction(rule map[string]any, action domain.ActionRef, groups map[string]bool, tags map[string]string) bool {
	tag, balancer := xrayClientAction(action, groups, tags)
	if tag == "" {
		return false
	}
	if balancer {
		rule["balancerTag"] = tag
	} else {
		rule["outboundTag"] = tag
	}
	return true
}

// Native field rules can be emitted in intent order without expanding domain regions.
func xrayClientFlatRules(p domain.ClientProfileIR, tags map[string]string, inboundTag string) ([]any, bool, bool) {
	dynamicGroups := xrayClientDynamicGroups(p)
	policy, defaultAction, ok := xrayClientGuardedPolicy(p.Rules, p.DefaultAction)
	if !ok {
		return nil, false, false
	}
	fallback := map[string]any{"type": "field", "inboundTag": []string{inboundTag}}
	if !setXrayClientAction(fallback, defaultAction, dynamicGroups, tags) {
		return nil, false, false
	}
	resolveIP := false
	rules := make([]any, 0, len(p.Rules)+1)
	for _, rule := range policy {
		action := map[string]any{"type": "field", "inboundTag": []string{inboundTag}}
		if !setXrayClientAction(action, rule.Action, dynamicGroups, tags) {
			return nil, false, false
		}
		work := 256
		branches, ok := xrayClientBranches(rule.Match, 0, &work)
		if !ok {
			return nil, false, false
		}
		if len(branches) == 0 {
			continue
		}
		for _, fields := range branches {
			entry := make(map[string]any, len(action)+len(fields))
			for key, value := range action {
				entry[key] = value
			}
			attrs := map[string]string{}
			for field, values := range fields {
				if strings.HasPrefix(field, "attr:") {
					parts := make([]string, 0, len(values))
					for _, value := range values {
						parts = append(parts, "(?:"+value+")")
					}
					attrs[strings.TrimPrefix(field, "attr:")] = strings.Join(parts, "|")
					continue
				}
				if field == "port" || field == "sourcePort" || field == "network" {
					entry[field] = strings.Join(values, ",")
				} else {
					entry[field] = values
				}
			}
			if len(attrs) != 0 {
				entry["attrs"] = attrs
			}
			resolveIP = resolveIP || entry["ip"] != nil
			rules = append(rules, entry)
		}
	}
	return append(rules, fallback), resolveIP, true
}

// Compile from the end, keeping the completed suffix in reverse order.
// A NOT or an exclusion can then condition the suffix without duplicating
// any uncompiled negative predicates.
func xrayClientGuardedPolicy(rules []domain.PolicyRule, fallback domain.ActionRef) ([]domain.PolicyRule, domain.ActionRef, bool) {
	const maxExpandedRules = 1024
	compiled := make([]domain.PolicyRule, 0, len(rules))
	for i := len(rules) - 1; i >= 0; i-- {
		rule := rules[i]
		work := 256
		rule.Match = normalizeXrayClientMatch(rule.Match, 0, &work)
		work = 256
		alternatives, hasGuard := xrayClientGuardedAlternatives(rule.Match, 0, &work)
		if !hasGuard {
			alternatives = []domain.MatchExpression{rule.Match}
		}
		for j := len(alternatives) - 1; j >= 0; j-- {
			rule.Match = alternatives[j]
			work = 256
			switch guard, ok := xrayClientPositiveGuard(rule.Match, 0, &work); {
			case ok:
				for k := range compiled {
					compiled[k].Match = xrayClientBoth(guard, compiled[k].Match)
				}
				compiled = append([]domain.PolicyRule{{Match: guard, Action: fallback}}, compiled...)
				fallback = rule.Action
			default:
				positive, excluded, hasExclusion := xrayClientExclusion(rule.Match)
				if !hasExclusion {
					compiled = append(compiled, rule)
					break
				}
				if len(compiled)*2+2 > maxExpandedRules {
					return nil, domain.ActionRef{}, false
				}
				exception := xrayClientBoth(positive, excluded)
				suffixLength := len(compiled)
				compiled = append(compiled, domain.PolicyRule{Match: positive, Action: rule.Action}, domain.PolicyRule{Match: exception, Action: fallback})
				for k := 0; k < suffixLength; k++ {
					later := compiled[k]
					later.Match = xrayClientBoth(exception, later.Match)
					compiled = append(compiled, later)
				}
			}
			if len(compiled) > maxExpandedRules {
				return nil, domain.ActionRef{}, false
			}
		}
	}
	slices.Reverse(compiled)
	return compiled, fallback, true
}

func xrayClientBoth(left, right domain.MatchExpression) domain.MatchExpression {
	return domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{left, right}}
}

func xrayClientExclusion(match domain.MatchExpression) (positive, excluded domain.MatchExpression, ok bool) {
	if match.Op != "and" {
		return positive, excluded, false
	}
	return xrayClientSplitGuardedGroup(match, "or")
}

func xrayClientSplitGuardedGroup(match domain.MatchExpression, opposite string) (positive, excluded domain.MatchExpression, ok bool) {
	if opposite == "" || len(match.Children) < 2 || len(match.Children) > 256 {
		return positive, excluded, false
	}
	positive.Op = match.Op
	excluded.Op = opposite
	work := 256
	for _, child := range match.Children {
		if guard, negated := xrayClientPositiveGuard(child, 0, &work); negated {
			excluded.Children = append(excluded.Children, guard)
		} else {
			positive.Children = append(positive.Children, child)
		}
	}
	if len(positive.Children) == 0 || len(excluded.Children) == 0 {
		return domain.MatchExpression{}, domain.MatchExpression{}, false
	}
	if len(positive.Children) == 1 {
		positive = positive.Children[0]
	}
	if len(excluded.Children) == 1 {
		excluded = excluded.Children[0]
	}
	return positive, excluded, true
}

// Split a mixed disjunction into adjacent policy rules only if an
// alternative needs a guard. Positive unions can use a single native list.
func xrayClientGuardedAlternatives(match domain.MatchExpression, depth int, work *int) ([]domain.MatchExpression, bool) {
	if depth > 32 || *work <= 0 {
		return []domain.MatchExpression{match}, false
	}
	(*work)--
	guardWork := *work
	if _, ok := xrayClientPositiveGuard(match, depth, &guardWork); ok {
		*work = guardWork
		return []domain.MatchExpression{match}, true
	}
	if match.Op == "and" {
		return xrayClientGuardedConjunctions(match, depth, work)
	}
	if match.Op != "or" || len(match.Children) == 0 {
		return []domain.MatchExpression{match}, false
	}
	var alternatives []domain.MatchExpression
	hasGuard := false
	for _, child := range match.Children {
		part, guarded := xrayClientGuardedAlternatives(child, depth+1, work)
		alternatives = append(alternatives, part...)
		hasGuard = hasGuard || guarded
	}
	return alternatives, hasGuard
}

// Distribute only unions that need policy-level guards. Native positive
// field lists stay grouped, and each product consumes the expansion budget.
func xrayClientGuardedConjunctions(match domain.MatchExpression, depth int, work *int) ([]domain.MatchExpression, bool) {
	groups := make([][]domain.MatchExpression, 0, len(match.Children))
	split := false
	for _, child := range match.Children {
		part, guarded := xrayClientGuardedAlternatives(child, depth+1, work)
		if !guarded {
			part = []domain.MatchExpression{child}
		}
		groups = append(groups, part)
		split = split || len(part) > 1
	}
	if !split {
		_, _, excluded := xrayClientExclusion(match)
		return []domain.MatchExpression{match}, excluded
	}
	products := []domain.MatchExpression{{Op: "and"}}
	for _, group := range groups {
		if len(products)*len(group) > *work {
			return []domain.MatchExpression{match}, false
		}
		*work -= len(products) * len(group)
		var next []domain.MatchExpression
		for _, product := range products {
			for _, option := range group {
				children := slices.Clone(product.Children)
				if option.Op == "and" && len(option.Children) != 0 {
					children = append(children, option.Children...)
				} else {
					children = append(children, option)
				}
				next = append(next, domain.MatchExpression{Op: "and", Children: children})
			}
		}
		products = next
	}
	return products, true
}

// Normalize associative groups and pairs of negations on a copy, keeping
// the stored profile's expression intact.
func normalizeXrayClientMatch(match domain.MatchExpression, depth int, work *int) domain.MatchExpression {
	if depth > 32 || *work <= 0 || len(match.Children) == 0 {
		return match
	}
	(*work)--
	children := make([]domain.MatchExpression, 0, len(match.Children))
	for _, child := range match.Children {
		child = normalizeXrayClientMatch(child, depth+1, work)
		if (match.Op == "and" || match.Op == "or") && child.Op == match.Op && len(child.Children) != 0 {
			children = append(children, child.Children...)
		} else {
			children = append(children, child)
		}
	}
	if match.Op == "not" && len(children) == 1 {
		child := children[0]
		if child.Op == "not" && len(child.Children) == 1 {
			return child.Children[0]
		}
		// Apply De Morgan to mixed groups so the resulting guard can be compiled.
		opposite := ""
		switch child.Op {
		case "and":
			opposite = "or"
		case "or":
			opposite = "and"
		}
		if positive, excluded, ok := xrayClientSplitGuardedGroup(child, opposite); ok {
			return domain.MatchExpression{Op: opposite, Children: []domain.MatchExpression{
				{Op: "not", Children: []domain.MatchExpression{positive}},
				excluded,
			}}
		}
	}
	match.Children = children
	return match
}

// De Morgan's laws turn a group of negative predicates into one guard.
func xrayClientPositiveGuard(match domain.MatchExpression, depth int, work *int) (domain.MatchExpression, bool) {
	if depth > 32 || *work <= 0 {
		return domain.MatchExpression{}, false
	}
	(*work)--
	if match.Op == "not" && len(match.Children) == 1 {
		return match.Children[0], true
	}
	if (match.Op != "and" && match.Op != "or") || len(match.Children) == 0 {
		return domain.MatchExpression{}, false
	}
	guard := domain.MatchExpression{Op: "or"}
	if match.Op == "or" {
		guard.Op = "and"
	}
	for _, child := range match.Children {
		positive, ok := xrayClientPositiveGuard(child, depth+1, work)
		if !ok {
			return domain.MatchExpression{}, false
		}
		guard.Children = append(guard.Children, positive)
	}
	return guard, true
}

// Each branch is a conjunction of native fields. Adjacent branches with the
// same action form a disjunction without crossing policy rule boundaries.
func xrayClientBranches(match domain.MatchExpression, depth int, work *int) ([]map[string][]string, bool) {
	if depth > 32 || *work <= 0 {
		return nil, false
	}
	if match.Op == "and" {
		(*work)--
		if len(match.Children) == 0 {
			return nil, false
		}
		branches := []map[string][]string{{}}
		for _, child := range match.Children {
			part, ok := xrayClientBranches(child, depth+1, work)
			if !ok {
				return nil, false
			}
			var next []map[string][]string
			for _, left := range branches {
				for _, right := range part {
					if *work <= 0 {
						return nil, false
					}
					(*work)--
					merged := make(map[string][]string, len(left)+len(right))
					for field, values := range left {
						merged[field] = values
					}
					possible := true
					for field, values := range right {
						if previous := merged[field]; previous != nil {
							if strings.HasPrefix(field, "attr:") {
								return nil, false
							}
							switch field {
							case "domain":
								if hasXrayRegexDomain(previous) || hasXrayRegexDomain(values) {
									// Xray evaluates regular expressions separately from the
									// domain list. Treating a mixed intersection as empty would
									// silently drop the rule and fall through to its default.
									return nil, false
								}
								values, ok = intersectXrayClientDomains(previous, values, work)
							case "ip":
								values, ok = intersectXrayClientCIDRs(previous, values, work)
							case "source":
								values, ok = intersectXrayClientSourcePrefixes(previous, values, work)
							case "port", "sourcePort":
								values, ok = intersectXrayClientPorts(previous, values, work)
							case "network", "protocol":
								values = slices.DeleteFunc(slices.Clone(values), func(value string) bool {
									return !slices.Contains(previous, value)
								})
							}
							if !possible {
								break
							}
							if !ok {
								return nil, false
							}
							possible = possible && len(values) != 0
						}
						merged[field] = values
					}
					if possible {
						next = append(next, merged)
					}
				}
			}
			branches = next
		}
		return branches, true
	}

	fields := map[string][]string{}
	groupWork := *work
	if collectXrayClientFields(match, fields, depth, &groupWork) {
		*work = groupWork
		var branches []map[string][]string
		// An exact domain match can avoid a routing DNS lookup.
		for _, field := range []string{"domain", "ip", "source", "port", "sourcePort", "network", "protocol"} {
			if values := fields[field]; len(values) != 0 {
				branches = append(branches, map[string][]string{field: values})
			}
		}
		attrFields := make([]string, 0, len(fields))
		for field := range fields {
			if strings.HasPrefix(field, "attr:") {
				attrFields = append(attrFields, field)
			}
		}
		slices.Sort(attrFields)
		for _, field := range attrFields {
			if values := fields[field]; len(values) != 0 {
				branches = append(branches, map[string][]string{field: values})
			}
		}
		return branches, true
	}
	if match.Op != "or" || len(match.Children) == 0 {
		return nil, false
	}
	(*work)--
	var branches []map[string][]string
	for _, child := range match.Children {
		part, ok := xrayClientBranches(child, depth+1, work)
		if !ok {
			return nil, false
		}
		branches = append(branches, part...)
	}
	return branches, true
}

func hasXrayRegexDomain(values []string) bool {
	for _, value := range values {
		if strings.HasPrefix(value, "regexp:") {
			return true
		}
	}
	return false
}

func intersectXrayClientDomains(left, right []string, work *int) ([]string, bool) {
	var intersection []string
	for _, a := range left {
		for _, b := range right {
			if *work <= 0 {
				return nil, false
			}
			(*work)--
			aGeoSite := strings.HasPrefix(a, "geosite:")
			bGeoSite := strings.HasPrefix(b, "geosite:")
			if aGeoSite || bGeoSite {
				if aGeoSite && bGeoSite && a == b {
					intersection = append(intersection, a)
					continue
				}
				return nil, false
			}
			if strings.HasPrefix(a, "keyword:") || strings.HasPrefix(b, "keyword:") {
				if a != b {
					return nil, false
				}
				intersection = append(intersection, a)
				continue
			}
			switch {
			case xrayDomainContains(a, b):
				intersection = append(intersection, b)
			case xrayDomainContains(b, a):
				intersection = append(intersection, a)
			}
		}
	}
	return intersection, true
}

func intersectXrayClientPorts(left, right []string, work *int) ([]string, bool) {
	var intersection []string
	for _, a := range left {
		aLow, aHigh := xrayClientPortRange(a)
		for _, b := range right {
			if *work <= 0 {
				return nil, false
			}
			(*work)--
			bLow, bHigh := xrayClientPortRange(b)
			low, high := max(aLow, bLow), min(aHigh, bHigh)
			if low > high {
				continue
			}
			value := strconv.Itoa(low)
			if low != high {
				value += "-" + strconv.Itoa(high)
			}
			intersection = append(intersection, value)
		}
	}
	return intersection, true
}

func xrayClientPortRange(value string) (int, int) {
	first, last, ranged := strings.Cut(value, "-")
	low, _ := strconv.Atoi(first)
	if !ranged {
		return low, low
	}
	high, _ := strconv.Atoi(last)
	return low, high
}

func intersectXrayClientSourcePrefixes(left, right []string, work *int) ([]string, bool) {
	var intersection []string
	for _, a := range left {
		first := netip.MustParsePrefix(a)
		for _, b := range right {
			if *work <= 0 {
				return nil, false
			}
			(*work)--
			second := netip.MustParsePrefix(b)
			switch {
			case first.Bits() <= second.Bits() && first.Contains(second.Addr()):
				intersection = append(intersection, b)
			case second.Bits() <= first.Bits() && second.Contains(first.Addr()):
				intersection = append(intersection, a)
			}
		}
	}
	return intersection, true
}

// Xray may test each CIDR condition against a different DNS answer. Only
// set containment is safe to collapse into one alternative list; a partial or
// disjoint overlap could otherwise change an AND across multiple answers.
func intersectXrayClientCIDRs(left, right []string, work *int) ([]string, bool) {
	for _, value := range append(slices.Clone(left), right...) {
		if _, err := netip.ParsePrefix(value); err != nil {
			return nil, false
		}
	}
	covered := func(inner, outer []string) (bool, bool) {
		innerPrefixes := coalesceXrayClientCIDRs(inner)
		outerPrefixes := coalesceXrayClientCIDRs(outer)
		for _, prefix := range innerPrefixes {
			if *work <= 0 {
				return false, false
			}
			(*work)--
			contained := false
			for _, parent := range outerPrefixes {
				if *work <= 0 {
					return false, false
				}
				(*work)--
				if parent.Bits() <= prefix.Bits() && parent.Contains(prefix.Addr()) {
					contained = true
					break
				}
			}
			if !contained {
				return false, true
			}
		}
		return true, true
	}
	leftCovered, ok := covered(left, right)
	if !ok {
		return nil, false
	}
	if leftCovered {
		return slices.Clone(left), true
	}
	rightCovered, ok := covered(right, left)
	if !ok {
		return nil, false
	}
	if rightCovered {
		return slices.Clone(right), true
	}
	return nil, false
}

// Two distinct children cover their parent. Keep the original prefixes as
// candidates too so a direct match retains its existing comparison cost.
func coalesceXrayClientCIDRs(values []string) []netip.Prefix {
	prefixes := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		prefixes = append(prefixes, netip.MustParsePrefix(value))
	}
	seen := make(map[netip.Prefix]bool, len(values))
	children := make(map[netip.Prefix]int, len(values))
	for _, prefix := range prefixes {
		for !seen[prefix] {
			seen[prefix] = true
			if prefix.Bits() == 0 {
				break
			}
			parent := netip.PrefixFrom(prefix.Addr(), prefix.Bits()-1).Masked()
			children[parent]++
			if children[parent] != 2 || seen[parent] {
				break
			}
			prefixes = append(prefixes, parent)
			prefix = parent
		}
	}
	return prefixes
}

// Values in each native field list are alternatives.
func collectXrayClientFields(match domain.MatchExpression, fields map[string][]string, depth int, work *int) bool {
	if depth > 32 || *work <= 0 {
		return false
	}
	(*work)--
	if match.Op == "or" {
		if len(match.Children) == 0 {
			return false
		}
		for _, child := range match.Children {
			if !collectXrayClientFields(child, fields, depth+1, work) {
				return false
			}
		}
		return true
	}
	if len(match.Children) != 0 {
		return false
	}
	switch match.Op {
	case "domain", "domain-suffix", "domain-keyword":
		fields["domain"] = append(fields["domain"], xrayDomainPredicate(match))
		return true
	case "geosite":
		if domain.ValidateMatch(match, nil) != nil {
			return false
		}
		fields["domain"] = append(fields["domain"], "geosite:"+match.Value)
		return true
	case "geoip":
		if domain.ValidateMatch(match, nil) != nil {
			return false
		}
		value := strings.TrimPrefix(match.Value, "!")
		encoded := "geoip:" + value
		if strings.HasPrefix(match.Value, "!") {
			encoded = "geoip:!" + value
		}
		fields["ip"] = append(fields["ip"], encoded)
		return true
	case "domain-regex":
		if domain.ValidateMatch(match, nil) != nil {
			return false
		}
		fields["domain"] = append(fields["domain"], "regexp:"+match.Value)
		return true
	case "application-protocol":
		if domain.ValidateMatch(match, nil) != nil {
			return false
		}
		if !slices.Contains(fields["protocol"], match.Value) {
			fields["protocol"] = append(fields["protocol"], match.Value)
		}
		return true
	case "http-header":
		if domain.ValidateMatch(match, nil) != nil {
			return false
		}
		field := "attr:" + strings.ToLower(match.Name)
		fields[field] = append(fields[field], regexp.QuoteMeta(match.Value))
		return true
	case "network":
		if match.Value != "tcp" && match.Value != "udp" {
			return false
		}
		if !slices.Contains(fields["network"], match.Value) {
			fields["network"] = append(fields["network"], match.Value)
		}
		return true
	case "destination-port", "source-port":
		if domain.ValidateMatch(match, nil) != nil {
			return false
		}
		field := "port"
		if match.Op == "source-port" {
			field = "sourcePort"
		}
		fields[field] = append(fields[field], strings.Split(match.Value, ",")...)
		return true
	case "ip-cidr", "source-ip-cidr":
		if prefix, err := netip.ParsePrefix(match.Value); err == nil {
			field := "ip"
			if match.Op == "source-ip-cidr" {
				field = "source"
			}
			fields[field] = append(fields[field], prefix.Masked().String())
			return true
		}
	}
	return false
}

// Domain expressions can only distinguish names mentioned by exact predicates,
// suffix regions, and everything outside those regions. Emit the most specific
// regions first and evaluate the original ordered rules for each region.
func xrayClientDomainRules(p domain.ClientProfileIR, tags map[string]string, inboundTag string) ([]any, bool) {
	dynamicGroups := xrayClientDynamicGroups(p)
	predicates := map[string]bool{}
	work := 32_768
	for _, rule := range p.Rules {
		if !collectXrayDomainPredicates(rule.Match, predicates, 0, &work) {
			return nil, false
		}
	}
	regions := make([]string, 0, len(predicates)+1)
	for predicate := range predicates {
		regions = append(regions, predicate)
	}
	sort.Slice(regions, func(i, j int) bool {
		a, b := regions[i], regions[j]
		if strings.HasPrefix(a, "full:") != strings.HasPrefix(b, "full:") {
			return strings.HasPrefix(a, "full:")
		}
		if len(a) != len(b) {
			return len(a) > len(b)
		}
		return a < b
	})
	rules := make([]any, 0, len(regions)+1)
	for _, region := range append(regions, "") {
		action := p.DefaultAction
		for _, rule := range p.Rules {
			matches, ok := xrayDomainRegionMatches(rule.Match, region, &work)
			if !ok {
				return nil, false
			}
			if matches {
				action = rule.Action
				break
			}
		}
		rule := map[string]any{"type": "field", "inboundTag": []string{inboundTag}}
		if !setXrayClientAction(rule, action, dynamicGroups, tags) {
			return nil, false
		}
		if region != "" {
			rule["domain"] = []string{region}
		}
		rules = append(rules, rule)
	}
	return rules, true
}

func collectXrayDomainPredicates(match domain.MatchExpression, predicates map[string]bool, depth int, work *int) bool {
	if *work <= 0 || depth > 32 {
		return false
	}
	(*work)--
	switch match.Op {
	case "domain", "domain-suffix":
		predicates[xrayDomainPredicate(match)] = true
		return len(predicates) <= 256
	case "not":
		if len(match.Children) != 1 {
			return false
		}
	case "and", "or":
		if len(match.Children) == 0 {
			return false
		}
	default:
		return false
	}
	for _, child := range match.Children {
		if !collectXrayDomainPredicates(child, predicates, depth+1, work) {
			return false
		}
	}
	return true
}

func xrayDomainPredicate(match domain.MatchExpression) string {
	prefix := "full:"
	if match.Op == "domain-suffix" {
		prefix = "domain:"
	} else if match.Op == "domain-keyword" {
		prefix = "keyword:"
	}
	return prefix + strings.ToLower(match.Value)
}

func xrayDomainRegionMatches(match domain.MatchExpression, region string, work *int) (bool, bool) {
	if *work <= 0 {
		return false, false
	}
	(*work)--
	switch match.Op {
	case "domain", "domain-suffix":
		return region != "" && xrayDomainContains(xrayDomainPredicate(match), region), true
	case "not":
		matched, ok := xrayDomainRegionMatches(match.Children[0], region, work)
		return !matched, ok
	}
	all := match.Op == "and"
	for _, child := range match.Children {
		matches, ok := xrayDomainRegionMatches(child, region, work)
		if !ok {
			return false, false
		}
		if matches != all {
			return matches, true
		}
	}
	return all, true
}

func xrayDomainContains(outer, inner string) bool {
	if outer == inner {
		return true
	}
	suffix, ok := strings.CutPrefix(outer, "domain:")
	if !ok {
		return false
	}
	_, name, _ := strings.Cut(inner, ":")
	return name == suffix || strings.HasSuffix(name, "."+suffix)
}
