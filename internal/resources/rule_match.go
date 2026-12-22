package resources

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
	"routeweaver/internal/domain"
)

// MihomoRuleMatch projects an accepted Mihomo rule file onto the
// portable predicates used by the Xray routing compiler.
func MihomoRuleMatch(file RuleFile) (domain.MatchExpression, error) {
	resource := file.Resource
	if (resource.PrimaryFormat().Behavior != "classical" && resource.PrimaryFormat().Behavior != "domain" && resource.PrimaryFormat().Behavior != "ipcidr") || (resource.PrimaryFormat().Format != "mihomo-text" && resource.PrimaryFormat().Format != "surge-list" && resource.PrimaryFormat().Format != "mihomo-yaml") {
		return domain.MatchExpression{}, fmt.Errorf("expected a Mihomo domain, ipcidr or classical text or YAML rule file")
	}
	if err := VerifyRuleFile(file); err != nil {
		return domain.MatchExpression{}, err
	}
	var entries []string
	if resource.PrimaryFormat().Format == "mihomo-yaml" {
		var doc struct {
			Payload []string `yaml:"payload"`
		}
		if err := yaml.Unmarshal(file.Body, &doc); err != nil {
			return domain.MatchExpression{}, fmt.Errorf("invalid Mihomo rule payload")
		}
		entries = doc.Payload
	} else {
		entries = strings.Split(string(file.Body), "\n")
	}
	combined := domain.MatchExpression{Op: "or"}
	for i, entry := range entries {
		entry = strings.TrimSpace(entry)
		if (resource.PrimaryFormat().Format == "mihomo-text" || resource.PrimaryFormat().Format == "surge-list") && (entry == "" || strings.HasPrefix(entry, "#") || strings.HasPrefix(entry, "//")) {
			continue
		}
		match, err := mihomoRuleEntry(resource.PrimaryFormat().Behavior, entry)
		if err != nil {
			return domain.MatchExpression{}, fmt.Errorf("rule entry %d: %w", i+1, err)
		}
		// A flat list leaves one node in the Xray compiler's work budget for OR.
		if len(combined.Children) == 255 {
			return domain.MatchExpression{}, fmt.Errorf("rule file exceeds 255 entries")
		}
		combined.Children = append(combined.Children, match)
	}
	switch len(combined.Children) {
	case 0:
		return domain.MatchExpression{}, fmt.Errorf("rule file has no entries")
	case 1:
		return combined.Children[0], nil
	default:
		return combined, nil
	}
}

func mihomoRuleEntry(behavior, entry string) (domain.MatchExpression, error) {
	kind, value := "DOMAIN", entry
	subdomainsOnly := false
	if behavior == "ipcidr" {
		match := domain.MatchExpression{Op: "ip-cidr", Value: entry}
		return match, domain.ValidateMatch(match, nil)
	}
	if behavior == "domain" {
		if suffix, ok := strings.CutPrefix(entry, "+."); ok {
			kind, value = "DOMAIN-SUFFIX", suffix
		} else if suffix, ok := strings.CutPrefix(entry, "."); ok {
			kind, value = "DOMAIN-SUFFIX", suffix
			subdomainsOnly = true
		}
	} else {
		var ok bool
		kind, value, ok = strings.Cut(entry, ",")
		if !ok {
			return domain.MatchExpression{}, fmt.Errorf("expected one condition value")
		}
		kind = strings.ToUpper(strings.TrimSpace(kind))
		payload, params, hasParams := strings.Cut(value, ",")
		value = strings.TrimSpace(payload)
		if hasParams {
			if (kind != "IP-CIDR" && kind != "IP-CIDR6") || !mihomoSourceCIDRParams(params) {
				return domain.MatchExpression{}, fmt.Errorf("additional condition parameters are unsupported")
			}
			kind = "SRC-IP-CIDR"
		}
	}
	match := domain.MatchExpression{Value: value}
	switch kind {
	case "DOMAIN":
		match.Op = "domain"
	case "DOMAIN-SUFFIX":
		match.Op = "domain-suffix"
	case "DOMAIN-REGEX":
		match.Op = "domain-regex"
	case "IP-CIDR", "IP-CIDR6":
		match.Op = "ip-cidr"
	case "SRC-IP-CIDR":
		match.Op = "source-ip-cidr"
	case "SRC-PORT":
		match.Op = "source-port"
		match.Value = strings.ReplaceAll(value, "/", ",")
	case "DST-PORT":
		match.Op = "destination-port"
		match.Value = strings.ReplaceAll(value, "/", ",")
	case "NETWORK":
		match.Op = "network"
		match.Value = strings.ToLower(value)
	default:
		return domain.MatchExpression{}, fmt.Errorf("unsupported condition")
	}
	if match.Op == "domain" || match.Op == "domain-suffix" {
		if !portableRuleDomain(value) {
			return domain.MatchExpression{}, fmt.Errorf("expected a literal domain or supported domain suffix")
		}
		match.Value = strings.ToLower(value)
	}
	if err := domain.ValidateMatch(match, nil); err != nil {
		return domain.MatchExpression{}, err
	}
	if subdomainsOnly {
		return excludeDomainRoot(match), nil
	}
	return match, nil
}

// Mihomo source IP predicates do not resolve the destination, so an
// accompanying no-resolve is redundant when src is present.
func mihomoSourceCIDRParams(params string) bool {
	first, second, pair := strings.Cut(params, ",")
	first = strings.TrimSpace(first)
	if !pair {
		return first == "src"
	}
	second = strings.TrimSpace(second)
	return first == "src" && second == "no-resolve" || first == "no-resolve" && second == "src"
}

func excludeDomainRoot(suffix domain.MatchExpression) domain.MatchExpression {
	return domain.MatchExpression{Op: "and", Children: []domain.MatchExpression{
		suffix,
		{Op: "not", Children: []domain.MatchExpression{{Op: "domain", Value: suffix.Value}}},
	}}
}

func portableRuleDomain(value string) bool {
	if len(value) == 0 || len(value) > 253 {
		return false
	}
	for _, label := range strings.Split(value, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, char := range label {
			if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-') {
				return false
			}
		}
	}
	return true
}
