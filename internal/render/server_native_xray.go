package render

import (
	"fmt"
	"routeweaver/internal/domain"
	"strings"
)

var xrayNativeTopLevelSections = []string{
	"log",
	"dns",
	"outbounds",
	"routing",
	"policy",
	"observatory",
	"burstObservatory",
}

var xrayNativeAllowedOutboundProtocols = []string{
	"freedom",
	"blackhole",
	"socks",
	"http",
	"shadowsocks",
	"vless",
	"vmess",
	"trojan",
	"wireguard",
	"masque",
	"dns",
}

var xrayNativeSafeSockoptKeys = map[string]bool{
	"mark":                 true,
	"tcpfastopen":          true,
	"tcpkeepaliveidle":     true,
	"tcpkeepaliveinterval": true,
	"tcpcongestion":        true,
	"tcpwindowclamp":       true,
	"tcpmaxseg":            true,
	"tcpusertimeout":       true,
	"v6only":               true,
	"interface":            true,
	"domainstrategy":       true,
	"happyeyeballs":        true,
	"dialerproxy":          true,
}

func validateServerNativeCore(instance domain.CoreInstance) error {
	if instance.NativeOverride == nil {
		return nil
	}
	if IsXrayServerAdapter(instance.AdapterID) {
		return validateServerXrayNativeCore(instance)
	}
	return validateServerSingBoxNativeCore(instance)
}

func validateServerXrayNativeCore(instance domain.CoreInstance) error {
	o := instance.NativeOverride
	if o == nil {
		return nil
	}
	if instance.AdapterID != ServerAdapterManagedXray || instance.Version != ManagedXrayVersion {
		return serverNativeError("UNSUPPORTED", "/nativeOverride", "server native Xray overrides require managed Xray "+ManagedXrayVersion)
	}
	if o.Redacted && o.Content == "" {
		return serverNativeError("REDACTED", "/nativeOverride/content", "reveal redacted native configuration before saving changes")
	}
	ruleMode, err := normalizeServerNativeEnvelope(o)
	if err != nil {
		return err
	}
	patch, err := decodeBoundedNative(o.Content, "json", "/nativeOverride/content", 256*1024, serverNativeError)
	if err != nil {
		return err
	}
	if err := validateXrayServerPatchScope(patch); err != nil {
		return err
	}
	base := minimalServerXrayBase(instance)
	if err := composeXrayServerPatch(base, patch, ruleMode); err != nil {
		return err
	}
	merged, err := mergeSingBoxObjects(base, patch, "/nativeOverride/content", serverNativeError)
	if err != nil {
		return err
	}
	return validateXrayMergedReferencesAndCycles(merged, false)
}

func applyServerXrayNative(config map[string]any, programs []domain.ServerProgram) error {
	if len(programs) == 0 {
		return nil
	}
	instance := programs[0].Instance
	o := instance.NativeOverride
	if o == nil {
		return nil
	}
	if instance.AdapterID != ServerAdapterManagedXray || instance.Version != ManagedXrayVersion {
		return serverNativeError("UNSUPPORTED", "/nativeOverride", "server native Xray overrides require managed Xray "+ManagedXrayVersion)
	}
	if o.Redacted && o.Content == "" {
		return serverNativeError("REDACTED", "/nativeOverride/content", "cannot render redacted native configuration without full stored content")
	}
	ruleMode, err := normalizeServerNativeEnvelope(o)
	if err != nil {
		return err
	}
	patch, err := decodeBoundedNative(o.Content, "json", "/nativeOverride/content", 256*1024, serverNativeError)
	if err != nil {
		return err
	}
	if err := validateXrayServerPatchScope(patch); err != nil {
		return err
	}
	if err := composeXrayServerPatch(config, patch, ruleMode); err != nil {
		return err
	}
	merged, err := mergeSingBoxObjects(config, patch, "/nativeOverride/content", serverNativeError)
	if err != nil {
		return err
	}
	if err := validateXrayMergedReferencesAndCycles(merged, true); err != nil {
		return err
	}
	for key := range config {
		delete(config, key)
	}
	for key, value := range merged {
		config[key] = value
	}
	return nil
}

func minimalServerXrayBase(instance domain.CoreInstance) map[string]any {
	outbounds := []any{
		map[string]any{"tag": "rw-direct", "protocol": "freedom", "settings": map[string]any{}},
		map[string]any{"tag": "rw-reject", "protocol": "blackhole", "settings": map[string]any{}},
	}
	base := map[string]any{
		"log":       xrayLogConfig(instance),
		"inbounds":  []any{},
		"outbounds": outbounds,
		"routing":   map[string]any{"rules": []any{}},
	}
	if instance.DNSUpstream.Address != "" {
		addXrayDNSUpstream(base, instance.DNSUpstream, instance.DNSClientSubnet, instance.DNSCacheDisabled, instance.DNSCacheRefresh)
	}
	if len(instance.DNSRoutes) > 0 {
		addXrayDNSRoutes(base, instance.DNSRoutes)
	}
	if len(instance.DNSHosts) > 0 {
		addXrayDNSHostMappings(base, instance.DNSHosts)
	}
	return base
}

var xrayNativeKnownFields = map[string]bool{
	"log": true, "dns": true, "outbounds": true, "routing": true, "policy": true,
	"observatory": true, "burstObservatory": true, "inbounds": true, "api": true,
	"stats": true, "reverse": true, "fakedns": true, "settings": true,
	"streamSettings": true, "sockopt": true, "finalmask": true, "tlsSettings": true,
	"realitySettings": true, "xhttpSettings": true, "splithttpSettings": true,
	"downloadSettings": true, "proxySettings": true, "echSockopt": true,
	"pinnedPeerCertSha256": true, "allowInsecure": true, "redirect": true,
	"target": true, "dest": true, "address": true, "listen": true,
	"tag": true, "protocol": true, "rules": true, "balancers": true,
	"servers": true, "inboundTag": true, "outboundTag": true, "balancerTag": true,
	"selector": true, "fallbackTag": true, "dialerProxy": true,
	"acceptProxyProtocol": true, "trustedXForwardedFor": true, "tcpMptcp": true,
	"tproxy": true, "tcp": true, "udp": true, "type": true,
}

func safeXrayField(key string) string {
	if knownNativeFields()[key] || xrayNativeKnownFields[key] {
		return key
	}
	return "[field]"
}

func validateXrayServerPatchScope(patch map[string]any) error {
	for key := range patch {
		lower := strings.ToLower(key)
		switch lower {
		case "inbounds":
			return serverNativeError("PROTECTED_FIELD", "/inbounds", "managed Xray listeners must be declared as RouteWeaver endpoints so all traffic passes admission")
		case "api", "stats", "reverse", "fakedns":
			return serverNativeError("PROTECTED_FIELD", "/"+lower, lower+" is unsupported on managed Xray")
		default:
			if !has(xrayNativeTopLevelSections, key) {
				return serverNativeError("PROTECTED_FIELD", "/"+safeXrayField(key), "unknown or protected top-level Xray field")
			}
		}
	}
	return walkXrayServerSafetyTree(patch, "", false)
}

func rejectXrayNilValues(value any, path string) error {
	switch v := value.(type) {
	case nil:
		return serverNativeError("DELETE_CONFLICT", path, "null deletion is not supported; omit the field instead")
	case map[string]any:
		for key, child := range v {
			if err := rejectXrayNilValues(child, path+"/"+safeXrayField(key)); err != nil {
				return err
			}
		}
	case []any:
		for i, item := range v {
			if err := rejectXrayNilValues(item, fmt.Sprintf("%s/%d", path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func lookupFieldCI(obj map[string]any, target string) (any, bool) {
	for k, v := range obj {
		if strings.ToLower(k) == target {
			return v, true
		}
	}
	return nil, false
}

func walkXrayServerSafetyTree(value any, path string, inOutboundSettings bool) error {
	switch v := value.(type) {
	case nil:
		return serverNativeError("DELETE_CONFLICT", path, "null deletion is not supported; omit the field instead")
	case map[string]any:
		if path == "/dns" {
			if tag, ok := lookupFieldCI(v, "tag"); ok && tag != nil {
				return serverNativeError("PROTECTED_FIELD", path+"/tag", "dns.tag is reserved for RouteWeaver DNS routing")
			}
		}
		for key, child := range v {
			lower := strings.ToLower(key)
			next := path + "/" + safeXrayField(key)
			if child == nil {
				return serverNativeError("DELETE_CONFLICT", next, "null deletion is not supported; omit the field instead")
			}
			nextOutboundSettings := inOutboundSettings || (strings.HasPrefix(path, "/outbounds/") && strings.Count(path, "/") == 2 && lower == "settings")
			switch lower {
			case "proxysettings":
				return serverNativeError("PROTECTED_FIELD", next, "managed outbound proxySettings is unsupported; use sockopt.dialerProxy")
			case "reverse":
				return serverNativeError("PROTECTED_FIELD", next, "reverse tunnels are unsupported on managed Xray")
			case "echsockopt":
				return serverNativeError("PROTECTED_FIELD", next, "echSockopt is unsupported on managed Xray")
			case "pinnedpeercertsha256":
				return serverNativeError("PROTECTED_FIELD", next, "certificate pinning is unsupported on managed Xray")
			case "allowinsecure":
				if enabled, ok := child.(bool); ok && enabled {
					return serverNativeError("PROTECTED_FIELD", next, "allowInsecure TLS is unsupported on managed Xray")
				}
			case "redirect":
				if inOutboundSettings {
					return serverNativeError("PROTECTED_FIELD", next, "freedom redirect is unsupported on managed Xray")
				}
			case "sockopt":
				if err := validateXrayNativeSockopt(child, next); err != nil {
					return err
				}
				continue
			case "finalmask":
				if err := validateXrayNativeFinalMask(child, next); err != nil {
					return err
				}
				continue
			case "target", "dest", "address", "listen":
				if s, ok := child.(string); ok && (strings.HasPrefix(s, "/") || strings.HasPrefix(s, "@")) {
					return serverNativeError("PROTECTED_FIELD", next, "Unix domain socket targets are unsupported on managed Xray")
				}
			case "inboundtag":
				if err := validateXrayNativeInboundTagRef(child, next); err != nil {
					return err
				}
			}
			if err := walkXrayServerSafetyTree(child, next, nextOutboundSettings); err != nil {
				return err
			}
		}
	case []any:
		for i, item := range v {
			next := fmt.Sprintf("%s/%d", path, i)
			if item == nil {
				return serverNativeError("DELETE_CONFLICT", next, "null deletion is not supported; omit the field instead")
			}
			if path == "/outbounds" {
				if err := validateXrayNativeOutboundItem(item, next); err != nil {
					return err
				}
			}
			if err := walkXrayServerSafetyTree(item, next, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateXrayNativeSockopt(raw any, path string) error {
	obj, ok := raw.(map[string]any)
	if !ok {
		return serverNativeError("SYNTAX", path, "sockopt must be a JSON object")
	}
	for key, val := range obj {
		next := path + "/" + safeField(key)
		if err := rejectXrayNilValues(val, next); err != nil {
			return err
		}
		lower := strings.ToLower(key)
		if !xrayNativeSafeSockoptKeys[lower] {
			return serverNativeError("PROTECTED_FIELD", next, "unsupported managed Xray sockopt option")
		}
		if lower == "dialerproxy" {
			tag, ok := val.(string)
			if !ok || strings.TrimSpace(tag) == "" {
				return serverNativeError("REFERENCE", path+"/dialerProxy", "dialerProxy must name a valid outbound tag")
			}
		}
	}
	return nil
}

func validateXrayNativeFinalMask(raw any, path string) error {
	obj, ok := raw.(map[string]any)
	if !ok {
		return serverNativeError("SYNTAX", path, "finalmask must be a JSON object")
	}
	for key, val := range obj {
		if err := rejectXrayNilValues(val, path+"/"+safeXrayField(key)); err != nil {
			return err
		}
		lower := strings.ToLower(key)
		if lower != "tcp" && lower != "udp" {
			continue
		}
		items, ok := val.([]any)
		if !ok {
			continue
		}
		for i, item := range items {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if rawKind, exists := lookupFieldCI(m, "type"); exists {
				kind, _ := rawKind.(string)
				if isDisallowedManagedFinalMask(kind) {
					return serverNativeError("PROTECTED_FIELD", fmt.Sprintf("%s/%s/%d/type", path, lower, i), "unsupported managed Xray finalmask type")
				}
			}
		}
	}
	return nil
}

func validateXrayNativeInboundTagRef(raw any, path string) error {
	refs, ok := raw.([]any)
	if !ok {
		if s, ok := raw.(string); ok {
			refs = []any{s}
		}
	}
	for _, ref := range refs {
		s, _ := ref.(string)
		if s == "rw:dns-upstream" || s == "rw:dns-routes" {
			return serverNativeError("PROTECTED_FIELD", path, "system DNS inbound tags are reserved for RouteWeaver")
		}
	}
	return nil
}

func validateXrayNativeOutboundItem(raw any, path string) error {
	obj, ok := raw.(map[string]any)
	if !ok {
		return serverNativeError("SYNTAX", path, "each outbound must be a JSON object")
	}
	var tagVal, protoVal any
	var hasTag, hasProto bool
	for k, v := range obj {
		switch strings.ToLower(k) {
		case "tag":
			if hasTag {
				return serverNativeError("IDENTITY_CONFLICT", path+"/tag", "duplicate outbound tag field")
			}
			tagVal, hasTag = v, true
		case "protocol":
			if hasProto {
				return serverNativeError("PROTECTED_FIELD", path+"/protocol", "duplicate outbound protocol field")
			}
			protoVal, hasProto = v, true
		}
	}
	tag, ok := tagVal.(string)
	if !hasTag || !ok || !domain.ValidID(tag) {
		return serverNativeError("IDENTITY_CONFLICT", path+"/tag", "every custom outbound requires a valid unique tag")
	}
	proto, ok := protoVal.(string)
	if !hasProto || !ok || !has(xrayNativeAllowedOutboundProtocols, strings.ToLower(proto)) {
		return serverNativeError("PROTECTED_FIELD", path+"/protocol", "unsupported managed Xray outbound protocol")
	}
	return nil
}

func composeXrayServerPatch(base, patch map[string]any, ruleMode string) error {
	for _, key := range []string{"outbounds", "routing"} {
		if val, exists := patch[key]; exists && val == nil {
			return serverNativeError("PROTECTED_FIELD", "/"+key, key+" cannot be deleted")
		}
	}
	if rawOut, exists := patch["outbounds"]; exists && rawOut != nil {
		if err := composeXrayOutbounds(base, patch, rawOut); err != nil {
			return err
		}
	}
	if rawDNS, exists := patch["dns"]; exists && rawDNS != nil {
		composeXrayDNSBase(base, rawDNS)
	}
	if rawRouting, exists := patch["routing"]; exists && rawRouting != nil {
		if err := composeXrayRouting(base, rawRouting, ruleMode); err != nil {
			return err
		}
	}
	return nil
}

func composeXrayOutbounds(base, patch map[string]any, raw any) error {
	patchItems, ok := raw.([]any)
	if !ok {
		return serverNativeError("SYNTAX", "/outbounds", "outbounds must be a JSON array")
	}
	baseItems, _ := base["outbounds"].([]any)
	occupied := map[string]bool{
		"rw-direct":         true,
		"rw-reject":         true,
		"rw-unmatched":      true,
		"rw:dns-upstream":   true,
		"rw-dns-routes-out": true,
	}
	for _, item := range baseItems {
		if m, ok := item.(map[string]any); ok {
			if tag, _ := m["tag"].(string); tag != "" {
				occupied[tag] = true
			}
		}
	}
	combined := append([]any{}, baseItems...)
	seen := map[string]bool{}
	for i, item := range patchItems {
		m := item.(map[string]any)
		rawTag, _ := lookupFieldCI(m, "tag")
		tag, _ := rawTag.(string)
		if occupied[tag] || seen[tag] {
			return serverNativeError("IDENTITY_CONFLICT", fmt.Sprintf("/outbounds/%d/tag", i), "outbound tag conflicts with a managed or duplicate tag")
		}
		seen[tag] = true
		combined = append(combined, m)
	}
	patch["outbounds"] = combined
	return nil
}

func composeXrayDNSBase(base map[string]any, raw any) {
	patchDNS, ok := raw.(map[string]any)
	if !ok {
		return
	}
	baseDNS, _ := base["dns"].(map[string]any)
	if baseDNS == nil {
		return
	}
	if tag, ok := baseDNS["tag"]; ok {
		patchDNS["tag"] = tag
	}
	baseServers, _ := baseDNS["servers"].([]any)
	patchServers, hasServers := patchDNS["servers"].([]any)
	if hasServers && len(baseServers) > 0 {
		combined := make([]any, 0, len(baseServers)+len(patchServers))
		combined = append(combined, baseServers...)
		combined = append(combined, patchServers...)
		patchDNS["servers"] = combined
	}
}

func composeXrayRouting(base map[string]any, raw any, ruleMode string) error {
	patchRouting, ok := raw.(map[string]any)
	if !ok {
		return serverNativeError("SYNTAX", "/routing", "routing must be a JSON object")
	}
	baseRouting, _ := base["routing"].(map[string]any)
	if rawBalancers, exists := patchRouting["balancers"]; exists && rawBalancers != nil {
		patchBalancers, ok := rawBalancers.([]any)
		if !ok {
			return serverNativeError("SYNTAX", "/routing/balancers", "routing.balancers must be a JSON array")
		}
		var baseBalancers []any
		if baseRouting != nil {
			baseBalancers, _ = baseRouting["balancers"].([]any)
		}
		occupied := map[string]bool{}
		for _, item := range baseBalancers {
			if m, ok := item.(map[string]any); ok {
				if tag, _ := m["tag"].(string); tag != "" {
					occupied[tag] = true
				}
			}
		}
		combined := append([]any{}, baseBalancers...)
		seen := map[string]bool{}
		for i, item := range patchBalancers {
			m, ok := item.(map[string]any)
			if !ok {
				return serverNativeError("SYNTAX", fmt.Sprintf("/routing/balancers/%d", i), "each balancer must be a JSON object")
			}
			tag, ok := m["tag"].(string)
			if !ok || !domain.ValidID(tag) {
				return serverNativeError("IDENTITY_CONFLICT", fmt.Sprintf("/routing/balancers/%d/tag", i), "every balancer requires a valid unique tag")
			}
			if occupied[tag] || seen[tag] {
				return serverNativeError("IDENTITY_CONFLICT", fmt.Sprintf("/routing/balancers/%d/tag", i), "balancer tag conflicts with a managed or duplicate tag")
			}
			seen[tag] = true
			combined = append(combined, m)
		}
		patchRouting["balancers"] = combined
	}

	rawRules, exists := patchRouting["rules"]
	if !exists {
		return nil
	}
	var userRules []any
	if rawRules != nil {
		arr, ok := rawRules.([]any)
		if !ok {
			return serverNativeError("SYNTAX", "/routing/rules", "routing.rules must be a JSON array")
		}
		for i, item := range arr {
			if _, ok := item.(map[string]any); !ok {
				return serverNativeError("SYNTAX", fmt.Sprintf("/routing/rules/%d", i), "each routing rule must be a JSON object")
			}
		}
		userRules = arr
	}
	var generatedRules []any
	if baseRouting != nil {
		generatedRules, _ = baseRouting["rules"].([]any)
	}
	patchRouting["rules"] = combineServerXrayRules(generatedRules, userRules, ruleMode)
	return nil
}

func combineServerXrayRules(generated, userRules []any, ruleMode string) []any {
	var head, body, mandatory, tail []any
	for _, item := range generated {
		rule, ok := item.(map[string]any)
		if !ok {
			body = append(body, item)
			continue
		}
		if isXraySystemDNSRule(rule) {
			head = append(head, item)
			continue
		}
		if isXrayMandatoryUserRule(rule) {
			mandatory = append(mandatory, item)
			continue
		}
		if isXrayDefaultTailRule(rule) {
			tail = append(tail, item)
			continue
		}
		body = append(body, item)
	}
	out := append([]any{}, head...)
	out = append(out, mandatory...)
	switch ruleMode {
	case "prepend":
		out = append(out, userRules...)
		out = append(out, body...)
	case "append":
		out = append(out, body...)
		out = append(out, userRules...)
	case "replace":
		out = append(out, userRules...)
	}
	return append(out, tail...)
}

func isXraySystemDNSRule(rule map[string]any) bool {
	return ruleInboundMatchesOnly(rule, "rw:dns-upstream") || ruleInboundMatchesOnly(rule, "rw:dns-routes")
}

func ruleInboundMatchesOnly(rule map[string]any, target string) bool {
	switch in := rule["inboundTag"].(type) {
	case []string:
		return len(in) == 1 && in[0] == target
	case []any:
		return len(in) == 1 && in[0] == target
	default:
		return false
	}
}

func isXrayMandatoryUserRule(rule map[string]any) bool {
	switch u := rule["user"].(type) {
	case []string:
		return len(u) > 0
	case []any:
		return len(u) > 0
	default:
		return false
	}
}

func isXrayDefaultTailRule(rule map[string]any) bool {
	if isXrayMandatoryUserRule(rule) {
		return false
	}
	if _, hasInbound := rule["inboundTag"]; !hasInbound {
		return false
	}
	for key := range rule {
		switch key {
		case "type", "inboundTag", "outboundTag", "balancerTag":
		default:
			return false
		}
	}
	return true
}

func validateXrayMergedReferencesAndCycles(doc map[string]any, checkDeployedRefs bool) error {
	outbounds := map[string]string{}
	dialerProxy := map[string]string{}
	if rawOut, ok := doc["outbounds"].([]any); ok {
		for _, item := range rawOut {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rawTag, _ := lookupFieldCI(m, "tag")
			rawProto, _ := lookupFieldCI(m, "protocol")
			tag, _ := rawTag.(string)
			proto, _ := rawProto.(string)
			proto = strings.ToLower(proto)
			if tag != "" {
				outbounds[tag] = proto
				if via := extractXrayDialerProxy(m); via != "" {
					dialerProxy[tag] = via
				}
			}
		}
	}
	for tag, target := range dialerProxy {
		proto, exists := outbounds[target]
		if exists && (proto == "freedom" || proto == "blackhole" || proto == "dns") {
			return serverNativeError("REFERENCE", "/outbounds/"+safeField(tag)+"/streamSettings/sockopt/dialerProxy", "dialerProxy must target a proxy outbound, not "+proto)
		}
		if checkDeployedRefs && !exists {
			return serverNativeError("REFERENCE", "/outbounds/"+safeField(tag)+"/streamSettings/sockopt/dialerProxy", "dialerProxy references missing outbound "+target)
		}
	}
	for start := range dialerProxy {
		visiting := map[string]bool{}
		curr := start
		for curr != "" {
			if visiting[curr] {
				return serverNativeError("GROUP_CYCLE", "/outbounds/"+safeField(start)+"/streamSettings/sockopt/dialerProxy", "cyclic dialerProxy outbound reference")
			}
			visiting[curr] = true
			curr = dialerProxy[curr]
		}
	}
	if !checkDeployedRefs {
		return nil
	}
	inbounds := map[string]bool{"rw:dns-upstream": true, "rw:dns-routes": true}
	if rawIn, ok := doc["inbounds"].([]any); ok {
		for _, item := range rawIn {
			if m, ok := item.(map[string]any); ok {
				if tag, _ := m["tag"].(string); tag != "" {
					inbounds[tag] = true
				}
			}
		}
	}
	balancers := map[string]bool{}
	routing, _ := doc["routing"].(map[string]any)
	if rawBal, ok := routing["balancers"].([]any); ok {
		for i, item := range rawBal {
			m, _ := item.(map[string]any)
			if tag, _ := m["tag"].(string); tag != "" {
				balancers[tag] = true
			}
			if fb, ok := m["fallbackTag"].(string); ok && fb != "" {
				if _, exists := outbounds[fb]; !exists {
					return serverNativeError("REFERENCE", fmt.Sprintf("/routing/balancers/%d/fallbackTag", i), "balancer fallbackTag references missing outbound "+fb)
				}
			}
			if selectors, ok := m["selector"].([]any); ok {
				for j, rawPrefix := range selectors {
					prefix, _ := rawPrefix.(string)
					if !hasOutboundPrefix(outbounds, prefix) {
						return serverNativeError("REFERENCE", fmt.Sprintf("/routing/balancers/%d/selector/%d", i, j), "balancer selector matches no configured outbound")
					}
				}
			}
		}
	}
	if rawRules, ok := routing["rules"].([]any); ok {
		for i, item := range rawRules {
			m, _ := item.(map[string]any)
			if tag, ok := m["outboundTag"].(string); ok && tag != "" {
				if _, exists := outbounds[tag]; !exists {
					return serverNativeError("REFERENCE", fmt.Sprintf("/routing/rules/%d/outboundTag", i), "rule outboundTag references missing outbound "+tag)
				}
			}
			if tag, ok := m["balancerTag"].(string); ok && tag != "" {
				if !balancers[tag] {
					return serverNativeError("REFERENCE", fmt.Sprintf("/routing/rules/%d/balancerTag", i), "rule balancerTag references missing balancer "+tag)
				}
			}
			if rawInTags, ok := m["inboundTag"].([]any); ok {
				for _, rawTag := range rawInTags {
					inTag, _ := rawTag.(string)
					if inTag != "" && !inbounds[inTag] {
						return serverNativeError("REFERENCE", fmt.Sprintf("/routing/rules/%d/inboundTag", i), "rule inboundTag references missing inbound "+inTag)
					}
				}
			}
		}
	}
	return nil
}

func extractXrayDialerProxy(outbound map[string]any) string {
	rawStream, _ := lookupFieldCI(outbound, "streamsettings")
	stream, _ := rawStream.(map[string]any)
	if stream == nil {
		return ""
	}
	rawSockopt, _ := lookupFieldCI(stream, "sockopt")
	sockopt, _ := rawSockopt.(map[string]any)
	if sockopt == nil {
		return ""
	}
	rawVia, _ := lookupFieldCI(sockopt, "dialerproxy")
	via, _ := rawVia.(string)
	return via
}

func hasOutboundPrefix(outbounds map[string]string, prefix string) bool {
	if prefix == "" {
		return false
	}
	for tag := range outbounds {
		if strings.HasPrefix(tag, prefix) {
			return true
		}
	}
	return false
}
