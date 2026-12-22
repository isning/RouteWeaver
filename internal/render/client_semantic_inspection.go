package render

import (
	"encoding/json"
	"io"
	"net/url"
	"strconv"
	"strings"

	"routeweaver/internal/domain"
)

// InspectFullConfigSecrets supplies private redaction context only. It does not
// reconstruct missing historical semantics or validate/apply a client config.
// Only the two exact portable emitters and their known node/group shapes are
// understood. Any unverified identity or credential-bearing shape fails closed.
func InspectFullConfigSecrets(target Target, artifacts []domain.Artifact, allocations map[string]domain.NameAllocation) ([]string, error) {
	fail := func() ([]string, error) { return nil, ErrNodeInspectionUnavailable }
	path, nameKey, nodesKey, groupsKey, direct := "", "", "", "", ""
	switch {
	case target.AdapterID == "mihomo" && target.Version == MihomoVersion:
		path, nameKey, nodesKey, groupsKey, direct = "mihomo.json", "name", "proxies", "proxy-groups", "DIRECT"
	case target.AdapterID == "sing-box" && (target.Version == SingBoxVersion || target.Version == ClientSingBoxVersion):
		path, nameKey, nodesKey, groupsKey, direct = "sing-box.json", "tag", "outbounds", "outbounds", "rw-direct"
	default:
		return fail()
	}
	if len(artifacts) != 1 || artifacts[0].Path != path || len(artifacts[0].Content) > maxInspectedArtifactBytes || len(allocations) > MaxInspectedNodes {
		return fail()
	}
	names := map[string]string{}
	for id, allocation := range allocations {
		if !domain.ValidID(id) || !inspectionName(allocation.OutputName) || allocation.OutputName == direct || names[allocation.OutputName] != "" {
			return fail()
		}
		names[allocation.OutputName] = id
	}
	d := json.NewDecoder(strings.NewReader(artifacts[0].Content))
	d.UseNumber()
	remaining := maxInspectedValues
	value, err := inspectionValue(d, 1, &remaining)
	if err != nil {
		return fail()
	}
	if _, err = d.Token(); err != io.EOF {
		return fail()
	}
	root, ok := value.(map[string]any)
	if !ok {
		return fail()
	}
	if target.AdapterID == "mihomo" {
		if !keysOnly(root, "mixed-port", "port", "socks-port", "redir-port", "tproxy-port", "listeners", "bind-address", "allow-lan", "mode", "log-level", "ipv6", "tcp-concurrent", "unified-delay", "global-client-fingerprint", "find-process-mode", "profile", "tun", "proxies", "proxy-groups", "rules", "rule-providers", "dns", "sniffer", "hosts") {
			return fail()
		}
		if _, ok := root["rules"].([]any); !ok {
			return fail()
		}
	} else {
		if !keysOnly(root, "log", "inbounds", "outbounds", "endpoints", "route", "dns", "experimental") {
			return fail()
		}
		if _, ok := root["route"].(map[string]any); !ok {
			return fail()
		}
	}
	nodes, ok := root[nodesKey].([]any)
	maxNodes := MaxInspectedNodes + 1
	if target.AdapterID == "sing-box" {
		maxNodes = 2*MaxInspectedNodes + 1
	}
	if !ok || len(nodes) > maxNodes {
		return fail()
	}
	var endpointItems []any
	if target.AdapterID == "sing-box" && present(root, "endpoints") {
		endpointItems, ok = root["endpoints"].([]any)
		if !ok || len(endpointItems) > MaxInspectedNodes || len(nodes)+len(endpointItems) > maxNodes {
			return fail()
		}
	}
	groups := []any{}
	if groupsKey != nodesKey {
		groups, ok = root[groupsKey].([]any)
		if !ok || len(groups) > MaxInspectedNodes {
			return fail()
		}
	}
	shadowHelpers := map[string]map[string]any{}
	usedHelpers := map[string]bool{}
	if target.AdapterID == "sing-box" {
		for _, rawNode := range nodes {
			obj, ok := rawNode.(map[string]any)
			if !ok {
				return fail()
			}
			name, ok := obj[nameKey].(string)
			if !ok || !inspectionName(name) {
				return fail()
			}
			if obj["type"] == "shadowtls" && names[name] == "" {
				if shadowHelpers[name] != nil || !validShadowTLSInspection(obj) {
					return fail()
				}
				shadowHelpers[name] = obj
			}
		}
	}
	secrets := []string{}
	seen := map[string]bool{}
	seenDirect := false
	inspect := func(value any, group bool, endpoint bool) bool {
		obj, ok := value.(map[string]any)
		if !ok {
			return false
		}
		name, ok := obj[nameKey].(string)
		if !ok || !inspectionName(name) {
			return false
		}
		kind, ok := obj["type"].(string)
		if !ok {
			return false
		}
		if !endpoint && target.AdapterID == "sing-box" && kind == "direct" {
			if group || name != direct || seenDirect || !keysOnly(obj, "type", "tag") {
				return false
			}
			seenDirect = true
			return true
		}
		if !endpoint && !group && target.AdapterID == "sing-box" && kind == "shadowtls" && shadowHelpers[name] != nil {
			return true
		}
		if names[name] == "" || seen[name] {
			return false
		}
		if !endpoint && target.AdapterID == "sing-box" {
			group = kind == "selector" || kind == "urltest"
		}
		var outer map[string]any
		if !endpoint && !group && target.AdapterID == "sing-box" && present(obj, "detour") {
			tag, valid := obj["detour"].(string)
			outer = shadowHelpers[tag]
			if kind != "shadowsocks" || !valid || outer == nil || usedHelpers[tag] || outer["server"] != obj["server"] || outer["server_port"] != obj["server_port"] {
				return false
			}
			if netVal, hasNet := obj["network"]; hasNet && (netVal != "tcp" || present(obj, "udp_over_tcp")) {
				return false
			}
			cloned := make(map[string]any, len(obj))
			for k, v := range obj {
				if k != "detour" && k != "network" {
					cloned[k] = v
				}
			}
			obj = cloned
			usedHelpers[tag] = true
		}
		var protected []string
		if endpoint {
			protected, ok = inspectionEndpointShape(obj)
		} else if group {
			protected, ok = inspectionGroupSecrets(target.AdapterID, obj, names, direct)
		} else {
			protected, ok = inspectionNodeShape(target.AdapterID, obj)
		}
		if !ok {
			return false
		}
		if outer != nil {
			if pw, _ := outer["password"].(string); pw != "" {
				protected = append(protected, pw)
			}
		}
		secrets = append(secrets, protected...)
		seen[name] = true
		return true
	}
	for _, node := range nodes {
		if !inspect(node, false, false) {
			return fail()
		}
	}
	if len(usedHelpers) != len(shadowHelpers) {
		return fail()
	}
	for _, ep := range endpointItems {
		if !inspect(ep, false, true) {
			return fail()
		}
	}
	for _, group := range groups {
		if !inspect(group, true, false) {
			return fail()
		}
	}
	if len(seen) != len(allocations) || target.AdapterID == "sing-box" && !seenDirect {
		return fail()
	}
	return secrets, nil
}

func inspectionGroupSecrets(adapter string, obj map[string]any, names map[string]string, direct string) ([]string, bool) {
	nameKey, membersKey := "name", "proxies"
	if adapter == "sing-box" {
		nameKey, membersKey = "tag", "outbounds"
	}
	if !str(obj, nameKey, true) || !str(obj, "type", true) {
		return nil, false
	}
	kind := obj["type"].(string)
	manual, test, balance := kind == "select", kind == "url-test", kind == "load-balance"
	if adapter == "sing-box" {
		manual, test, balance = kind == "selector", kind == "urltest", false
	}
	if !manual && !test && !balance && !(adapter == "mihomo" && kind == "fallback") {
		return nil, false
	}
	allowed := []string{nameKey, "type", membersKey}
	if adapter == "mihomo" {
		allowed = append(allowed, "icon")
	}
	if !manual {
		allowed = append(allowed, "url", "interval")
	}
	if test {
		allowed = append(allowed, "tolerance")
	}
	if balance {
		allowed = append(allowed, "strategy")
	}
	if !keysOnly(obj, allowed...) {
		return nil, false
	}
	members, ok := obj[membersKey].([]any)
	if !ok || len(members) == 0 || len(members) > MaxInspectedNodes {
		return nil, false
	}
	seen := map[string]bool{}
	for _, value := range members {
		member, ok := value.(string)
		if !ok || seen[member] || member != direct && names[member] == "" {
			return nil, false
		}
		seen[member] = true
	}
	if manual {
		return nil, true
	}
	if !str(obj, "url", true) {
		return nil, false
	}
	u, err := url.Parse(obj["url"].(string))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, false
	}
	if adapter == "sing-box" {
		interval, ok := obj["interval"].(string)
		if !ok || !strings.HasSuffix(interval, "s") {
			return nil, false
		}
		if n, err := strconv.ParseUint(strings.TrimSuffix(interval, "s"), 10, 64); err != nil || n == 0 {
			return nil, false
		}
	} else if !inspectionNonnegativeInteger(obj["interval"], true) {
		return nil, false
	}
	if test && !inspectionNonnegativeInteger(obj["tolerance"], false) {
		return nil, false
	}
	if balance {
		strategy, _ := obj["strategy"].(string)
		if strategy != "round-robin" && strategy != "consistent-hashing" && strategy != "sticky-sessions" {
			return nil, false
		}
	}
	// Test URLs are not API fields, but query/fragment tokens may have been used
	// as a display name. Protect them across old and new artifacts as well.
	protected := []string{}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, false
	}
	for _, values := range query {
		for _, value := range values {
			if value != "" {
				protected = append(protected, value)
			}
		}
	}
	if u.Fragment != "" {
		protected = append(protected, u.Fragment)
	}
	return protected, true
}

func inspectionNonnegativeInteger(value any, positive bool) bool {
	n, ok := value.(json.Number)
	if !ok {
		return false
	}
	parsed, err := strconv.ParseUint(string(n), 10, 64)
	return err == nil && (!positive || parsed > 0)
}
