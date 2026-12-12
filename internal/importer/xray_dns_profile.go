package importer

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"

	"routeweaver/internal/domain"
)

// parseXrayProfileDNS imports one unambiguous DNS upstream. Xray's ordered
// fallback and domain-selection behavior cannot be represented by a single
// Profile default resolver, so multiple servers are rejected.
func parseXrayProfileDNS(raw json.RawMessage, profileID string) (*domain.DNSIntent, bool, []Diagnostic, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, false, nil, nil
	}
	var config map[string]json.RawMessage
	if json.Unmarshal(raw, &config) != nil || config == nil {
		return nil, false, nil, ErrInput
	}
	var servers []json.RawMessage
	if len(config["servers"]) == 0 {
		return nil, false, nil, nil
	}
	if json.Unmarshal(config["servers"], &servers) != nil {
		return nil, false, nil, ErrInput
	}
	if len(servers) == 0 {
		return nil, false, nil, nil
	}
	if len(servers) != 1 {
		return nil, false, nil, fmt.Errorf("%w: Xray DNS import requires exactly one upstream to preserve fallback behavior", ErrInput)
	}
	var source string
	if json.Unmarshal(servers[0], &source) != nil {
		var server map[string]json.RawMessage
		if json.Unmarshal(servers[0], &server) != nil || server == nil {
			return nil, false, nil, ErrInput
		}
		for key := range server {
			if key != "address" && key != "port" {
				return nil, false, nil, fmt.Errorf("%w: Xray DNS server selection options cannot be preserved", ErrInput)
			}
		}
		var address string
		if json.Unmarshal(server["address"], &address) != nil {
			return nil, false, nil, ErrInput
		}
		if len(server["port"]) != 0 {
			var port int
			if json.Unmarshal(server["port"], &port) != nil || port < 1 || port > 65535 {
				return nil, false, nil, ErrInput
			}
			if _, err := netip.ParseAddr(address); err != nil {
				return nil, false, nil, fmt.Errorf("%w: Xray DNS server names must be IP literals to preserve resolver bootstrap behavior", ErrInput)
			}
			source = net.JoinHostPort(address, fmt.Sprint(port))
		} else {
			source = address
		}
	}
	resolver, err := parseDNSResolverAddress(source, stableImportedID("dns", profileID+"\x00"+source))
	if err != nil {
		return nil, false, nil, err
	}
	switch resolver.Type {
	case "udp", "tcp", "https", "quic":
	default:
		return nil, false, nil, fmt.Errorf("%w: DNS transport cannot be rendered by the imported Xray target", ErrInput)
	}
	if _, err := netip.ParseAddr(resolver.Address); err != nil {
		return nil, false, nil, fmt.Errorf("%w: Xray DNS server names must be IP literals to preserve resolver bootstrap behavior", ErrInput)
	}
	intent := &domain.DNSIntent{Servers: []domain.DNSResolver{resolver}, Final: resolver.ID, Rules: []domain.DNSRule{}}
	warnings := []Diagnostic{}
	for key := range config {
		if key != "servers" {
			warnings = appendProfileWarning(warnings, "部分 Xray DNS 运行选项未导入到分流配置。", "DNS 运行选项")
			break
		}
	}
	return intent, true, warnings, nil
}
