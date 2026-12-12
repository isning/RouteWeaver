package importer

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"

	"routeweaver/internal/domain"
)

func parseSingBoxProfileDNS(raw json.RawMessage, profileID string) (*domain.DNSIntent, bool, []Diagnostic, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, false, nil, nil
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(raw, &root) != nil || root == nil {
		return nil, false, nil, ErrInput
	}
	warnings := []Diagnostic{}
	var servers []json.RawMessage
	if len(root["servers"]) == 0 || json.Unmarshal(root["servers"], &servers) != nil || len(servers) == 0 || len(servers) > 10000 {
		return nil, false, warnings, nil
	}
	intent := &domain.DNSIntent{Servers: []domain.DNSResolver{}, Rules: []domain.DNSRule{}}
	idsByTag := make(map[string]string, len(servers))
	unsupportedTags := make(map[string]bool)
	firstID := ""
	for i, row := range servers {
		var server map[string]json.RawMessage
		if json.Unmarshal(row, &server) != nil || server == nil {
			return nil, false, nil, ErrInput
		}
		var tag, kind string
		if json.Unmarshal(server["tag"], &tag) != nil || json.Unmarshal(server["type"], &kind) != nil {
			return nil, false, nil, ErrInput
		}
		if tag != "" {
			if _, duplicate := idsByTag[tag]; duplicate || unsupportedTags[tag] {
				return nil, false, nil, fmt.Errorf("%w: DNS server tags must be unique", ErrInput)
			}
		}
		resolverType := kind
		switch kind {
		case "udp", "tcp", "tls", "https", "quic":
		case "h3":
			resolverType = "http3"
		default:
			if tag != "" {
				unsupportedTags[tag] = true
			}
			warnings = appendProfileWarning(warnings, "DNS 服务器类型未导入到分流配置。", "DNS 服务器")
			continue
		}
		var address string
		if json.Unmarshal(server["server"], &address) != nil {
			return nil, false, nil, ErrInput
		}
		parsedAddress, err := netip.ParseAddr(address)
		if err != nil {
			return nil, false, nil, fmt.Errorf("%w: sing-box DNS server names must be IP literals to preserve resolver bootstrap behavior", ErrInput)
		}
		port := 0
		if len(server["server_port"]) > 0 && json.Unmarshal(server["server_port"], &port) != nil {
			return nil, false, nil, ErrInput
		}
		if port == 0 {
			switch resolverType {
			case "tls", "quic":
				port = 853
			case "https", "http3":
				port = 443
			default:
				port = 53
			}
		}
		resolver := domain.DNSResolver{
			ID:   stableImportedID("dns", fmt.Sprintf("%s\x00%s\x00%d", profileID, tag, i)),
			Type: resolverType, Address: parsedAddress.String(), Port: port,
		}
		if len(server["path"]) > 0 {
			if json.Unmarshal(server["path"], &resolver.Path) != nil || (resolverType != "https" && resolverType != "http3") {
				return nil, false, nil, ErrInput
			}
		}
		if len(server["tls"]) > 0 {
			if resolverType != "tls" && resolverType != "https" && resolverType != "quic" && resolverType != "http3" {
				return nil, false, nil, fmt.Errorf("%w: TLS options on a non-TLS DNS server cannot be preserved", ErrInput)
			}
			var tls map[string]json.RawMessage
			if json.Unmarshal(server["tls"], &tls) != nil || tls == nil {
				return nil, false, nil, ErrInput
			}
			for key := range tls {
				if key != "enabled" && key != "server_name" {
					return nil, false, nil, fmt.Errorf("%w: sing-box DNS TLS options cannot be preserved", ErrInput)
				}
			}
			var enabled bool
			if value := tls["enabled"]; len(value) > 0 && (json.Unmarshal(value, &enabled) != nil || !enabled) {
				return nil, false, nil, fmt.Errorf("%w: disabled DNS TLS cannot be represented", ErrInput)
			}
			if len(tls["server_name"]) > 0 && json.Unmarshal(tls["server_name"], &resolver.ServerName) != nil {
				return nil, false, nil, ErrInput
			}
		}
		mapped := map[string]bool{"type": true, "tag": true, "server": true, "server_port": true, "path": true, "tls": true}
		for key := range server {
			if !mapped[key] {
				warnings = appendProfileWarning(warnings, "DNS 服务器拨号选项未导入到分流配置。", "DNS 服务器拨号设置")
				break
			}
		}
		if tag != "" {
			idsByTag[tag] = resolver.ID
		}
		if i == 0 {
			firstID = resolver.ID
		}
		intent.Servers = append(intent.Servers, resolver)
	}
	var finalTag string
	if len(root["final"]) > 0 && json.Unmarshal(root["final"], &finalTag) != nil {
		return nil, false, nil, ErrInput
	}
	if finalTag == "" {
		intent.Final = firstID
	} else if id, ok := idsByTag[finalTag]; ok {
		intent.Final = id
	} else {
		return nil, false, nil, fmt.Errorf("%w: sing-box DNS final server cannot be represented", ErrInput)
	}
	if intent.Final == "" {
		return nil, false, nil, fmt.Errorf("%w: first sing-box DNS server cannot be represented as the default", ErrInput)
	}
	if len(root["rules"]) > 0 {
		var rules []json.RawMessage
		if json.Unmarshal(root["rules"], &rules) != nil || len(rules) > 100000 {
			return nil, false, nil, ErrInput
		}
		for index, row := range rules {
			mapped, err := parseSingBoxDNSProfileRule(row, index, idsByTag)
			if err != nil {
				return nil, false, nil, err
			}
			intent.Rules = append(intent.Rules, mapped...)
		}
	}
	for key := range root {
		if key != "servers" && key != "rules" && key != "final" {
			warnings = appendProfileWarning(warnings, "DNS 运行选项未导入到分流配置。", "DNS 运行选项")
			break
		}
	}
	if err := validateDNSRuleOrder(intent.Rules); err != nil {
		return nil, false, nil, err
	}
	return intent, true, warnings, nil
}

func parseSingBoxDNSProfileRule(raw json.RawMessage, index int, resolvers map[string]string) ([]domain.DNSRule, error) {
	var shape map[string]json.RawMessage
	if json.Unmarshal(raw, &shape) != nil || shape == nil {
		return nil, fmt.Errorf("%w: DNS rule %d is invalid", ErrInput, index+1)
	}
	allowed := map[string]bool{"action": true, "type": true, "server": true, "domain": true, "domain_suffix": true, "domain_keyword": true, "domain_regex": true}
	for key := range shape {
		if !allowed[key] {
			return nil, fmt.Errorf("%w: DNS rule %d uses fields the profile model cannot preserve", ErrInput, index+1)
		}
	}
	var action, ruleType, serverTag string
	if len(shape["action"]) > 0 && (json.Unmarshal(shape["action"], &action) != nil || action != "route") {
		return nil, fmt.Errorf("%w: DNS rule %d action cannot be represented", ErrInput, index+1)
	}
	if len(shape["type"]) > 0 && (json.Unmarshal(shape["type"], &ruleType) != nil || ruleType != "" && ruleType != "default") {
		return nil, fmt.Errorf("%w: DNS rule %d type cannot be represented", ErrInput, index+1)
	}
	if json.Unmarshal(shape["server"], &serverTag) != nil || serverTag == "" {
		return nil, fmt.Errorf("%w: DNS rule %d requires a resolver", ErrInput, index+1)
	}
	serverID, ok := resolvers[serverTag]
	if !ok {
		return nil, fmt.Errorf("%w: DNS rule %d references an unavailable resolver", ErrInput, index+1)
	}
	matchType, matchKind := "", ""
	for key, kind := range map[string]string{"domain": "domain", "domain_suffix": "domain-suffix", "domain_keyword": "domain-keyword", "domain_regex": "domain-regex"} {
		if len(shape[key]) == 0 {
			continue
		}
		if matchType != "" {
			return nil, fmt.Errorf("%w: DNS rule %d combines match fields the profile model cannot preserve", ErrInput, index+1)
		}
		matchType, matchKind = key, kind
	}
	if matchType == "" {
		return nil, fmt.Errorf("%w: DNS rule %d has no supported domain match", ErrInput, index+1)
	}
	values, err := singBoxDNSStrings(shape[matchType])
	if err != nil || len(values) == 0 || len(values) > 10000 {
		return nil, fmt.Errorf("%w: DNS rule %d has invalid match values", ErrInput, index+1)
	}
	result := make([]domain.DNSRule, len(values))
	for i, value := range values {
		result[i] = domain.DNSRule{Match: matchKind, Domain: value, Server: serverID}
	}
	return result, nil
}

func singBoxDNSStrings(raw json.RawMessage) ([]string, error) {
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return []string{single}, nil
	}
	var multiple []string
	if json.Unmarshal(raw, &multiple) == nil {
		return multiple, nil
	}
	return nil, ErrInput
}

func validateDNSRuleOrder(rules []domain.DNSRule) error {
	for i := range rules {
		for j := i + 1; j < len(rules); j++ {
			if rules[i].Server != rules[j].Server && dnsRulesMayOverlap(rules[i], rules[j]) {
				ordered := domain.OrderedDNSRules([]domain.DNSRule{rules[i], rules[j]})
				if ordered[0].Match != rules[i].Match || ordered[0].Domain != rules[i].Domain || ordered[0].Server != rules[i].Server {
					return fmt.Errorf("%w: overlapping sing-box DNS rules select different resolvers and cannot preserve source order", ErrInput)
				}
			}
		}
	}
	return nil
}

func dnsRulesMayOverlap(a, b domain.DNSRule) bool {
	if a.Match == "domain" && b.Match == "domain" {
		return strings.EqualFold(a.Domain, b.Domain)
	}
	if a.Match == "domain-suffix" && b.Match == "domain-suffix" {
		return dnsSuffixContains(a.Domain, b.Domain) || dnsSuffixContains(b.Domain, a.Domain)
	}
	if a.Match == "domain" && b.Match == "domain-suffix" {
		return dnsSuffixContains(a.Domain, b.Domain)
	}
	if a.Match == "domain-suffix" && b.Match == "domain" {
		return dnsSuffixContains(b.Domain, a.Domain)
	}
	return true
}

func dnsSuffixContains(domainName, suffix string) bool {
	domainName = strings.ToLower(strings.TrimSuffix(domainName, "."))
	suffix = strings.ToLower(strings.TrimSuffix(suffix, "."))
	return domainName == suffix || strings.HasSuffix(domainName, "."+suffix)
}

func appendProfileWarning(warnings []Diagnostic, message, section string) []Diagnostic {
	for _, warning := range warnings {
		for _, existing := range warning.Sections {
			if existing == section {
				return warnings
			}
		}
	}
	return append(warnings, Diagnostic{Code: "profile-options", Message: message, Sections: []string{section}})
}
