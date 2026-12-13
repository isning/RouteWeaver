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
	rawServers, ok := root["servers"]
	if !ok || len(rawServers) == 0 {
		return nil, false, warnings, nil
	}
	var servers []json.RawMessage
	if json.Unmarshal(rawServers, &servers) != nil || servers == nil || len(servers) > 10000 {
		return nil, false, nil, ErrInput
	}
	if len(servers) == 0 {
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

type dnsServerSeen struct {
	server string
	count  int
}

func (s *dnsServerSeen) add(server string) {
	if s.count == 0 {
		s.server = server
		s.count = 1
	} else if s.count == 1 && s.server != server {
		s.count = 2
	}
}

func (s dnsServerSeen) hasOther(server string) bool {
	return s.count >= 2 || (s.count == 1 && s.server != server)
}

type dnsMinLenTracker struct {
	has1    bool
	len1    int
	server1 string
	has2    bool
	len2    int
}

func (t *dnsMinLenTracker) add(length int, server string) {
	if !t.has1 {
		t.has1, t.len1, t.server1 = true, length, server
		return
	}
	if server == t.server1 {
		if length < t.len1 {
			t.len1 = length
		}
		return
	}
	if length < t.len1 {
		t.has2, t.len2 = true, t.len1
		t.len1, t.server1 = length, server
		return
	}
	if !t.has2 || length < t.len2 {
		t.has2, t.len2 = true, length
	}
}

func (t dnsMinLenTracker) hasShorterOther(length int, server string) bool {
	if !t.has1 {
		return false
	}
	if t.server1 != server {
		return t.len1 < length
	}
	return t.has2 && t.len2 < length
}

func validateDNSRuleOrder(rules []domain.DNSRule) error {
	conflictErr := fmt.Errorf("%w: overlapping sing-box DNS rules select different resolvers and cannot preserve source order", ErrInput)
	seenSuffixes := map[string]dnsServerSeen{}
	var seenKeyword, seenRegex dnsServerSeen
	var minKeywordLen, minRegexLen dnsMinLenTracker

	for _, r := range rules {
		norm := strings.ToLower(strings.TrimSuffix(r.Domain, "."))
		switch r.Match {
		case "domain":
			if seenKeyword.hasOther(r.Server) || seenRegex.hasOther(r.Server) {
				return conflictErr
			}
			for s := norm; ; {
				if seen, ok := seenSuffixes[s]; ok && seen.hasOther(r.Server) {
					return conflictErr
				}
				dot := strings.IndexByte(s, '.')
				if dot < 0 {
					break
				}
				s = s[dot+1:]
			}
		case "domain-suffix":
			if seenKeyword.hasOther(r.Server) || seenRegex.hasOther(r.Server) {
				return conflictErr
			}
			for s := norm; ; {
				dot := strings.IndexByte(s, '.')
				if dot < 0 {
					break
				}
				s = s[dot+1:]
				if seen, ok := seenSuffixes[s]; ok && seen.hasOther(r.Server) {
					return conflictErr
				}
			}
			entry := seenSuffixes[norm]
			entry.add(r.Server)
			seenSuffixes[norm] = entry
		case "domain-keyword":
			if seenRegex.hasOther(r.Server) || minKeywordLen.hasShorterOther(len(norm), r.Server) {
				return conflictErr
			}
			seenKeyword.add(r.Server)
			minKeywordLen.add(len(norm), r.Server)
		default:
			if minRegexLen.hasShorterOther(len(norm), r.Server) {
				return conflictErr
			}
			seenRegex.add(r.Server)
			minRegexLen.add(len(norm), r.Server)
		}
	}
	return nil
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
