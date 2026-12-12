package importer

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"routeweaver/internal/domain"
)

func parseMihomoProfileDNS(raw json.RawMessage, profileID string) (*domain.DNSIntent, bool, []Diagnostic, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, false, nil, nil
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return nil, false, nil, ErrInput
	}
	var enabled bool
	if value := object["enable"]; len(value) > 0 && json.Unmarshal(value, &enabled) != nil {
		return nil, false, nil, ErrInput
	}
	var nameservers []string
	if value := object["nameserver"]; len(value) > 0 && json.Unmarshal(value, &nameservers) != nil {
		return nil, false, nil, ErrInput
	}
	if !enabled || len(nameservers) == 0 {
		return nil, false, nil, nil
	}
	if len(nameservers) != 1 {
		return nil, false, nil, fmt.Errorf("%w: multiple Mihomo default DNS servers cannot be represented without changing selection behavior", ErrInput)
	}

	intent := &domain.DNSIntent{}
	resolverBySource := make(map[string]domain.DNSResolver)
	addResolver := func(source string) (domain.DNSResolver, error) {
		if resolver, ok := resolverBySource[source]; ok {
			return resolver, nil
		}
		resolver, err := parseDNSResolverAddress(source, stableImportedID("dns", profileID+"\x00"+source))
		if err != nil {
			return domain.DNSResolver{}, err
		}
		resolverBySource[source] = resolver
		intent.Servers = append(intent.Servers, resolver)
		return resolver, nil
	}
	primary, err := addResolver(nameservers[0])
	if err != nil {
		return nil, false, nil, err
	}
	intent.Final = primary.ID

	var omissions []Diagnostic
	if policyRaw := object["nameserver-policy"]; len(policyRaw) > 0 {
		var policies map[string]json.RawMessage
		if json.Unmarshal(policyRaw, &policies) != nil || policies == nil || len(policies) > 10000 {
			return nil, false, nil, ErrInput
		}
		keys := make([]string, 0, len(policies))
		for key := range policies {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		omittedPolicy := false
		for _, selector := range keys {
			match, ok := mihomoDNSMatch(selector)
			if !ok {
				omittedPolicy = true
				continue
			}
			var server string
			if json.Unmarshal(policies[selector], &server) != nil {
				var servers []string
				if json.Unmarshal(policies[selector], &servers) != nil || len(servers) != 1 {
					omittedPolicy = true
					continue
				}
				server = servers[0]
			}
			resolver, err := addResolver(server)
			if err != nil {
				return nil, false, nil, err
			}
			match.Server = resolver.ID
			intent.Rules = append(intent.Rules, match)
		}
		if omittedPolicy {
			omissions = append(omissions, Diagnostic{Code: "profile-options", Message: "部分 DNS 域名策略未导入到分流配置。", Sections: []string{"DNS 域名策略"}})
		}
	}
	for key := range object {
		if key != "enable" && key != "nameserver" && key != "nameserver-policy" {
			omissions = append(omissions, Diagnostic{Code: "profile-options", Message: "部分 DNS 运行选项未导入到分流配置。", Sections: []string{"DNS 运行选项"}})
			break
		}
	}
	return intent, true, omissions, nil
}

func mihomoDNSMatch(selector string) (domain.DNSRule, bool) {
	if strings.HasPrefix(selector, "+.") {
		return domain.DNSRule{Match: "domain-suffix", Domain: strings.TrimPrefix(selector, "+.")}, true
	}
	if strings.ContainsAny(selector, "*?[]") || selector == "" || net.ParseIP(selector) != nil ||
		strings.HasPrefix(selector, "geosite:") || strings.HasPrefix(selector, "geoip:") || strings.HasPrefix(selector, "rule-set:") {
		return domain.DNSRule{}, false
	}
	return domain.DNSRule{Match: "domain", Domain: selector}, true
}

func parseDNSResolverAddress(source, id string) (domain.DNSResolver, error) {
	resolver := domain.DNSResolver{ID: id, Type: "udp", Port: 53}
	var host, portText string
	if strings.Contains(source, "://") {
		parsed, err := url.Parse(source)
		if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Opaque != "" {
			return domain.DNSResolver{}, fmt.Errorf("%w: DNS upstream URL uses unsupported options", ErrInput)
		}
		switch parsed.Scheme {
		case "udp":
			resolver.Type, resolver.Port = "udp", 53
		case "tcp":
			resolver.Type, resolver.Port = "tcp", 53
		case "tls":
			resolver.Type, resolver.Port = "tls", 853
		case "https":
			resolver.Type, resolver.Port = "https", 443
			resolver.Path = parsed.EscapedPath()
			if resolver.Path == "" {
				resolver.Path = "/dns-query"
			}
		case "quic":
			resolver.Type, resolver.Port = "quic", 853
		default:
			return domain.DNSResolver{}, fmt.Errorf("%w: DNS transport cannot be represented", ErrInput)
		}
		host, portText = parsed.Hostname(), parsed.Port()
	} else {
		if address, err := netip.ParseAddr(source); err == nil {
			host = address.String()
		} else {
			var err error
			host, portText, err = net.SplitHostPort(source)
			if err != nil {
				return domain.DNSResolver{}, fmt.Errorf("%w: DNS upstream must use an IP literal", ErrInput)
			}
		}
	}
	address, err := netip.ParseAddr(host)
	if err != nil {
		return domain.DNSResolver{}, fmt.Errorf("%w: DNS upstream must use an IP literal", ErrInput)
	}
	resolver.Address = address.String()
	if portText != "" {
		port, err := strconv.Atoi(portText)
		if err != nil || port < 1 || port > 65535 {
			return domain.DNSResolver{}, fmt.Errorf("%w: DNS upstream port is invalid", ErrInput)
		}
		resolver.Port = port
	}
	if resolver.Path != "" {
		path, err := url.PathUnescape(resolver.Path)
		if err != nil || strings.ContainsAny(path, "?#\\ \r\n\t") || strings.HasPrefix(path, "//") || !strings.HasPrefix(path, "/") {
			return domain.DNSResolver{}, fmt.Errorf("%w: DNS HTTPS path is invalid", ErrInput)
		}
		resolver.Path = path
	}
	return resolver, nil
}
