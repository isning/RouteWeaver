package resources

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"routeweaver/internal/domain"
)

// SingBoxSourceRuleMatch projects the supported headless rules
// onto portable predicates without discarding unmodeled conditions.
func SingBoxSourceRuleMatch(file RuleFile) (domain.MatchExpression, error) {
	if file.Resource.PrimaryFormat().Format != "sing-box-source" {
		return domain.MatchExpression{}, fmt.Errorf("expected a sing-box source rule file")
	}
	if err := VerifyRuleFile(file); err != nil {
		return domain.MatchExpression{}, err
	}
	var doc struct {
		Version int                          `json:"version"`
		Rules   []map[string]json.RawMessage `json:"rules"`
	}
	decoder := json.NewDecoder(bytes.NewReader(file.Body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&doc); err != nil {
		return domain.MatchExpression{}, fmt.Errorf("unsupported sing-box source envelope")
	}
	match := domain.MatchExpression{Op: "or"}
	remaining := 255
	for i, rule := range doc.Rules {
		projected, err := singBoxHeadlessRuleMatch(rule, 0, &remaining)
		if err != nil {
			return domain.MatchExpression{}, fmt.Errorf("sing-box rule %d: %w", i+1, err)
		}
		if projected.Op == "or" {
			match.Children = append(match.Children, projected.Children...)
		} else {
			match.Children = append(match.Children, projected)
		}
	}
	switch len(match.Children) {
	case 0:
		return domain.MatchExpression{}, fmt.Errorf("sing-box rule file has no entries")
	case 1:
		return match.Children[0], nil
	default:
		return match, nil
	}
}

func singBoxHeadlessRuleMatch(rule map[string]json.RawMessage, depth int, remaining *int) (domain.MatchExpression, error) {
	if depth > 16 || *remaining <= 0 {
		return domain.MatchExpression{}, fmt.Errorf("rule file exceeds conversion bounds")
	}
	var inverted bool
	if raw, ok := rule["invert"]; ok {
		if string(raw) != "true" && string(raw) != "false" {
			return domain.MatchExpression{}, fmt.Errorf("invert requires a boolean")
		}
		inverted = string(raw) == "true"
		delete(rule, "invert")
	}
	var kind string
	if raw, ok := rule["type"]; ok {
		if err := json.Unmarshal(raw, &kind); err != nil || (kind != "default" && kind != "logical") {
			return domain.MatchExpression{}, fmt.Errorf("unsupported rule type")
		}
		delete(rule, "type")
	}
	var match domain.MatchExpression
	var err error
	if kind == "logical" {
		(*remaining)--
		match, err = singBoxLogicalRuleMatch(rule, depth, remaining)
	} else {
		match, err = singBoxDefaultRuleMatch(rule, remaining)
	}
	if err != nil {
		return domain.MatchExpression{}, err
	}
	if inverted {
		return domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{match}}, nil
	}
	return match, nil
}

func singBoxLogicalRuleMatch(rule map[string]json.RawMessage, depth int, remaining *int) (domain.MatchExpression, error) {
	var mode string
	var children []map[string]json.RawMessage
	if len(rule) != 2 || json.Unmarshal(rule["mode"], &mode) != nil || (mode != "and" && mode != "or") ||
		json.Unmarshal(rule["rules"], &children) != nil || len(children) == 0 || len(children) > *remaining {
		return domain.MatchExpression{}, fmt.Errorf("logical rule requires and/or mode and a bounded nonempty rules list")
	}
	group := domain.MatchExpression{Op: mode}
	for i, child := range children {
		match, err := singBoxHeadlessRuleMatch(child, depth+1, remaining)
		if err != nil {
			return domain.MatchExpression{}, fmt.Errorf("logical child %d: %w", i+1, err)
		}
		group.Children = append(group.Children, match)
	}
	return singBoxRuleGroup(group), nil
}

func singBoxDefaultRuleMatch(rule map[string]json.RawMessage, remaining *int) (domain.MatchExpression, error) {
	fields := []struct {
		key, op, union string
	}{
		{"domain", "domain", "destination"},
		{"domain_suffix", "domain-suffix", "destination"},
		{"domain_keyword", "domain-keyword", "destination"},
		{"domain_regex", "domain-regex", "destination"},
		{"ip_cidr", "ip-cidr", "destination"},
		{"source_ip_cidr", "source-ip-cidr", ""},
		{"network", "network", ""},
		{"port", "destination-port", "port"},
		{"port_range", "destination-port", "port"},
		{"source_port", "source-port", "source-port"},
		{"source_port_range", "source-port", "source-port"},
	}
	unions := make(map[string][]domain.MatchExpression, 3)
	conditions := domain.MatchExpression{Op: "and"}
	recognized := 0
	for _, field := range fields {
		raw, present := rule[field.key]
		if !present {
			continue
		}
		recognized++
		entries, err := singBoxRuleEntries(field.key, field.op, raw)
		if err != nil {
			return domain.MatchExpression{}, fmt.Errorf("%s: %w", field.key, err)
		}
		if len(entries) > *remaining {
			return domain.MatchExpression{}, fmt.Errorf("rule file exceeds 255 entries")
		}
		*remaining -= len(entries)
		if field.union != "" {
			unions[field.union] = append(unions[field.union], entries...)
		} else {
			conditions.Children = append(conditions.Children, singBoxRuleGroup(domain.MatchExpression{Op: "or", Children: entries}))
		}
	}
	if recognized == 0 || recognized != len(rule) {
		return domain.MatchExpression{}, fmt.Errorf("rule contains absent or unsupported conditions")
	}
	for _, key := range []string{"destination", "port", "source-port"} {
		if entries := unions[key]; len(entries) != 0 {
			conditions.Children = append(conditions.Children, singBoxRuleGroup(domain.MatchExpression{Op: "or", Children: entries}))
		}
	}
	return singBoxRuleGroup(conditions), nil
}

func singBoxRuleGroup(group domain.MatchExpression) domain.MatchExpression {
	if len(group.Children) == 1 {
		return group.Children[0]
	}
	return group
}

func singBoxRuleEntries(field, op string, raw json.RawMessage) ([]domain.MatchExpression, error) {
	var values []string
	if field == "port" || field == "source_port" {
		var ports []uint16
		if err := json.Unmarshal(raw, &ports); err != nil {
			var port uint16
			if err := json.Unmarshal(raw, &port); err != nil {
				return nil, fmt.Errorf("condition requires an integer port or list of ports")
			}
			ports = []uint16{port}
		}
		for _, port := range ports {
			values = append(values, strconv.Itoa(int(port)))
		}
	} else if err := json.Unmarshal(raw, &values); err != nil {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, fmt.Errorf("condition requires a string or list of strings")
		}
		values = []string{value}
	}
	if len(values) == 0 || len(values) > 255 {
		return nil, fmt.Errorf("condition requires 1 to 255 entries")
	}
	entries := make([]domain.MatchExpression, 0, len(values))
	for _, value := range values {
		subdomainsOnly := op == "domain-suffix" && strings.HasPrefix(value, ".")
		if subdomainsOnly {
			value = strings.TrimPrefix(value, ".")
		}
		switch op {
		case "domain", "domain-suffix", "domain-keyword":
			if !portableRuleDomain(value) {
				return nil, fmt.Errorf("expected a literal domain")
			}
			value = strings.ToLower(value)
		case "domain-regex":
			if err := domain.ValidateMatch(domain.MatchExpression{Op: "domain-regex", Value: value}, nil); err != nil {
				return nil, err
			}
		case "ip-cidr", "source-ip-cidr":
			if address, err := netip.ParseAddr(value); err == nil && address.Zone() == "" {
				value = netip.PrefixFrom(address, address.BitLen()).String()
			}
		}
		if field == "port_range" || field == "source_port_range" {
			first, last, ok := strings.Cut(value, ":")
			if !ok || first == "" {
				return nil, fmt.Errorf("expected a port range with a nonzero lower bound")
			}
			if last == "" {
				last = "65535"
			}
			value = first + "-" + last
		}
		entry := domain.MatchExpression{Op: op, Value: value}
		if err := domain.ValidateMatch(entry, nil); err != nil {
			return nil, err
		}
		if subdomainsOnly {
			entry = excludeDomainRoot(entry)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}
