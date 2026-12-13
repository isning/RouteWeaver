package importer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
	"routeweaver/internal/domain"
)

// ClientProfileImportRequest imports a structured portion of a native client
// configuration. Unsupported policy is rejected; unrelated top-level settings
// are returned as diagnostics instead of being implied to have migrated.
type ClientProfileImportRequest struct {
	ProfileID string
	Name      string
	OwnerID   string
	Revision  string
	Content   []byte
	// Resources maps native rule-provider names to already accepted, owned
	// resources. The HTTP boundary resolves and verifies ownership before use.
	Resources map[string]domain.RuleResource
}

type MihomoRuleProvider struct {
	Type     string `json:"type"`
	Behavior string `json:"behavior"`
	Format   string `json:"format"`
	URL      string `json:"url"`
	Path     string `json:"path"`
	Interval int    `json:"interval"`
}

// MihomoRuleProviders returns the rule-provider declarations from a validated
// native document so the API can bind them to resources owned by the caller.
func MihomoRuleProviders(content []byte) (map[string]MihomoRuleProvider, error) {
	root, err := decodeMihomoDocument(content)
	if err != nil {
		return nil, err
	}
	providers := map[string]MihomoRuleProvider{}
	if raw, ok := root["rule-providers"]; ok {
		if err := json.Unmarshal(raw, &providers); err != nil || len(providers) > 10000 {
			return nil, fmt.Errorf("%w: rule-providers are invalid", ErrInput)
		}
	}
	return providers, nil
}

// MihomoUsedRuleProviders returns only provider names referenced by RULE-SET
// entries, preserving first-use order for a compact import review.
func MihomoUsedRuleProviders(content []byte) ([]string, map[string]MihomoRuleProvider, error) {
	providers, err := MihomoRuleProviders(content)
	if err != nil {
		return nil, nil, err
	}
	root, err := decodeMihomoDocument(content)
	if err != nil {
		return nil, nil, err
	}
	var rules []string
	if raw, ok := root["rules"]; ok {
		if err := json.Unmarshal(raw, &rules); err != nil || len(rules) > 100000 {
			return nil, nil, fmt.Errorf("%w: rules are invalid", ErrInput)
		}
	}
	seen := map[string]bool{}
	names := make([]string, 0)
	for _, rule := range rules {
		parts := strings.Split(rule, ",")
		if len(parts) >= 2 && strings.TrimSpace(parts[0]) == "RULE-SET" {
			name := strings.TrimSpace(parts[1])
			if !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	return names, providers, nil
}

type mihomoProfileGroup struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	Proxies    []string `json:"proxies"`
	URL        string   `json:"url"`
	Interval   int      `json:"interval"`
	Tolerance  int      `json:"tolerance"`
	Strategy   string   `json:"strategy"`
	Icon       string   `json:"icon"`
	Hidden     bool     `json:"hidden"`
	IncludeAll bool     `json:"include-all"`
	Use        []string `json:"use"`
}

// ParseMihomoProfile converts proxy definitions, proxy groups and the ordered
// basic rule set into the portable client profile model. Rule providers,
// extensions and non-portable Mihomo policy are not silently approximated.
func ParseMihomoProfile(req ClientProfileImportRequest) (domain.ClientProfileIR, []Diagnostic, error) {
	profile := domain.ClientProfileIR{}
	if !domain.ValidID(req.ProfileID) || !domain.ValidID(req.OwnerID) || strings.TrimSpace(req.Name) == "" || req.Revision == "" || len(req.Content) == 0 || len(req.Content) > 16<<20 {
		return profile, nil, ErrInput
	}
	root, err := decodeMihomoDocument(req.Content)
	if err != nil {
		return profile, nil, err
	}
	proxyProvidersOmitted := len(root["proxy-providers"]) != 0
	providers, err := MihomoRuleProviders(req.Content)
	if err != nil {
		return profile, nil, err
	}
	sourceID := stableImportedID("source", req.OwnerID+"\x00"+req.ProfileID)
	snapshotID := stableImportedID("snapshot", req.ProfileID)
	parsed, err := Parse(Request{
		SourceID: sourceID, SourceName: req.Name, OwnerID: req.OwnerID,
		SnapshotID: snapshotID, Format: "mihomo", Data: req.Content,
	})
	if err != nil {
		return profile, nil, err
	}
	profile = domain.ClientProfileIR{
		SchemaVersion: "1.0", ID: req.ProfileID, Name: strings.TrimSpace(req.Name),
		OwnerID: req.OwnerID, Revision: req.Revision,
		Endpoints: parsed.Snapshot.Endpoints,
		Groups:    []domain.PolicyGroup{}, Rules: []domain.PolicyRule{},
		Resources: []domain.RuleResource{}, DefaultAction: domain.ActionRef{Kind: "direct"},
	}
	dnsIntent, dnsImported, dnsWarnings, err := parseMihomoProfileDNS(root["dns"], req.ProfileID)
	if err != nil {
		return domain.ClientProfileIR{}, nil, err
	}
	profile.Runtime.DNS = dnsIntent
	for i := range profile.Endpoints {
		profile.Endpoints[i].Provenance = nil
	}
	endpointIDs := make(map[string]string, len(profile.Endpoints))
	for _, endpoint := range profile.Endpoints {
		if _, exists := endpointIDs[endpoint.Name]; exists {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: proxy names must be unique to import group references", ErrInput)
		}
		endpointIDs[endpoint.Name] = endpoint.ID
	}

	var groupRows []json.RawMessage
	if raw, ok := root["proxy-groups"]; ok {
		if err := json.Unmarshal(raw, &groupRows); err != nil || len(groupRows) > 10000 {
			return domain.ClientProfileIR{}, nil, ErrInput
		}
	}
	groupsByName := make(map[string]string, len(groupRows))
	groupModels := make([]mihomoProfileGroup, len(groupRows))
	omittedGroupAppearance := false
	for i, row := range groupRows {
		var group mihomoProfileGroup
		if err := validateJSON(row); err != nil {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: proxy group %d has unsupported or invalid fields", ErrInput, i+1)
		}
		if err := rejectAliasedJSONFields(row, reflect.TypeOf(&group)); err != nil {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: proxy group %d has unsupported or invalid fields", ErrInput, i+1)
		}
		if err := json.Unmarshal(row, &group); err != nil || group.Name == "" || len(group.Name) > 160 {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: proxy group %d has unsupported or invalid fields", ErrInput, i+1)
		}
		if _, exists := groupsByName[group.Name]; exists {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: proxy group names must be unique", ErrInput)
		}
		groupsByName[group.Name] = stableImportedID("group", req.ProfileID+"\x00"+group.Name)
		omittedGroupAppearance = omittedGroupAppearance || group.Icon != "" || group.Hidden
		groupModels[i] = group
	}
	for i, imported := range groupModels {
		kind := ""
		switch imported.Type {
		case "select":
			kind = "manual"
		case "url-test":
			kind = "url-test"
		case "fallback":
			kind = "fallback"
		case "load-balance":
			kind = "load-balance"
		default:
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: proxy group %d uses unsupported type", ErrInput, i+1)
		}
		group := domain.PolicyGroup{
			ID: groupsByName[imported.Name], Name: imported.Name, Kind: kind,
			Members: []domain.ActionRef{}, TestURL: imported.URL,
			IntervalSeconds: imported.Interval, ToleranceMS: imported.Tolerance,
		}
		if imported.IncludeAll {
			group.Dynamic = &domain.EndpointFilter{}
			if len(profile.Endpoints) == 0 || proxyProvidersOmitted {
				group.EmptyFallback = "direct"
			}
		}
		if kind == "load-balance" {
			switch imported.Strategy {
			case "", "round-robin":
				group.Strategy = "round-robin"
			case "consistent-hashing":
				group.Strategy = "consistent-hashing"
			default:
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: proxy group %d uses unsupported load-balance strategy", ErrInput, i+1)
			}
		} else if imported.Strategy != "" {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: proxy group %d has a strategy for a non-load-balance type", ErrInput, i+1)
		}
		for _, member := range imported.Proxies {
			action, err := resolveMihomoAction(member, endpointIDs, groupsByName)
			if err != nil {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: proxy group %d has an unresolved member", ErrInput, i+1)
			}
			group.Members = append(group.Members, action)
		}
		if len(imported.Use) > 0 {
			proxyProvidersOmitted = true
			if len(group.Members) == 0 && group.Dynamic == nil {
				group.Members = []domain.ActionRef{{Kind: "direct"}}
			}
		}
		profile.Groups = append(profile.Groups, group)
	}

	var ruleRows []string
	if raw, ok := root["rules"]; ok {
		if err := json.Unmarshal(raw, &ruleRows); err != nil || len(ruleRows) > 100000 {
			return domain.ClientProfileIR{}, nil, ErrInput
		}
	}
	for i, rawRule := range ruleRows {
		parts := strings.Split(rawRule, ",")
		if len(parts) < 2 {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: rule %d has invalid syntax", ErrInput, i+1)
		}
		kind := strings.TrimSpace(parts[0])
		if kind == "MATCH" {
			if i != len(ruleRows)-1 || len(parts) != 2 {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: MATCH must be the final rule without extra options", ErrInput)
			}
			action, err := resolveMihomoAction(strings.TrimSpace(parts[1]), endpointIDs, groupsByName)
			if err != nil {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: MATCH target is unresolved", ErrInput)
			}
			profile.DefaultAction = action
			continue
		}
		if len(parts) != 3 {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: rule %d uses options that the profile model cannot preserve", ErrInput, i+1)
		}
		if kind == "RULE-SET" {
			providerName := strings.TrimSpace(parts[1])
			provider, exists := providers[providerName]
			resource, mapped := req.Resources[providerName]
			if !exists || !mapped || !MihomoProviderResourceMatches(provider, resource) {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: RULE-SET %q requires a matching rule file already imported into this account", ErrInput, providerName)
			}
			resource.DownloadVia, resource.DownloadHTTP = nil, nil
			// Imported accepted files are delivered as local, immutable bundle
			// members; the source provider's refresh interval is not a client-side
			// field on that local reference.
			if resource.Location == "local" {
				resource.Visibility = "private"
				resource.IntervalSeconds = 0
			}
			resourceID := ""
			for _, existing := range profile.Resources {
				if existing.ID == resource.ID {
					resourceID = existing.ID
					break
				}
			}
			if resourceID == "" {
				profile.Resources = append(profile.Resources, resource)
				resourceID = resource.ID
			}
			action, err := resolveMihomoAction(strings.TrimSpace(parts[2]), endpointIDs, groupsByName)
			if err != nil {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: rule %d has an unresolved target", ErrInput, i+1)
			}
			profile.Rules = append(profile.Rules, domain.PolicyRule{
				ID:    stableImportedID("rule", req.ProfileID+"\x00"+fmt.Sprint(i)),
				Match: domain.MatchExpression{Op: "resource", Value: resourceID}, Action: action,
			})
			continue
		}
		match, ok := mihomoProfileMatch(kind, strings.TrimSpace(parts[1]))
		if !ok {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: rule %d uses an unsupported rule type", ErrInput, i+1)
		}
		action, err := resolveMihomoAction(strings.TrimSpace(parts[2]), endpointIDs, groupsByName)
		if err != nil {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: rule %d has an unresolved target", ErrInput, i+1)
		}
		profile.Rules = append(profile.Rules, domain.PolicyRule{
			ID: stableImportedID("rule", req.ProfileID+"\x00"+fmt.Sprint(i)), Match: match, Action: action,
		})
	}
	warnings := importedMihomoWarnings(parsed.Warnings, dnsImported)
	warnings = append(warnings, dnsWarnings...)
	if omittedGroupAppearance {
		warnings = append(warnings, Diagnostic{
			Code: "profile-presentation", Message: "策略组的显示设置未导入。", Sections: []string{"策略组外观"},
		})
	}
	if proxyProvidersOmitted {
		warnings = append(warnings, Diagnostic{Code: "profile-options", Message: "部分 proxy-providers 无法静态展开，已忽略。", Sections: []string{"proxy-providers"}})
	}
	if err := domain.ValidateClientProfile(profile); err != nil {
		return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: imported routing profile is invalid", ErrInput)
	}
	return profile, warnings, nil
}

func MihomoProviderResourceMatches(provider MihomoRuleProvider, resource domain.RuleResource) bool {
	if resource.ID == "" || (provider.Type != "http" && provider.Type != "file") ||
		(provider.Type == "http" && (provider.URL == "" || provider.Interval < 1)) ||
		(provider.Type == "file" && provider.Path == "") {
		return false
	}
	format := provider.Format
	if format == "" {
		format = "yaml"
	}
	if format == "yaml" {
		format = "mihomo-yaml"
	} else if format == "text" {
		format = "mihomo-text"
	}
	if resource.Format != format || resource.Behavior != provider.Behavior || resource.OwnerID == "" || resource.Digest == "" || resource.Revision == "" {
		return false
	}
	if provider.Type == "http" && resource.Location == "remote" {
		return resource.URL == provider.URL && resource.IntervalSeconds == provider.Interval &&
			resource.UpdatePolicy == "follow" && resource.Visibility == "public" && resource.AcceptedVersion == ""
	}
	if resource.Location != "local" || resource.AcceptedVersion == "" {
		return false
	}
	return (provider.Type != "http" || resource.IntervalSeconds == provider.Interval) &&
		(resource.UpdatePolicy == "follow" || provider.Type == "file" && resource.UpdatePolicy == "pinned")
}

func importedMihomoWarnings(warnings []Diagnostic, importedDNS bool) []Diagnostic {
	result := make([]Diagnostic, 0, len(warnings))
	for _, warning := range warnings {
		if len(warning.Sections) == 0 {
			result = append(result, warning)
			continue
		}
		sections := make([]string, 0, len(warning.Sections))
		for _, section := range warning.Sections {
			if section == "策略组" || section == "路由规则" || section == "DNS" && importedDNS {
				continue
			}
			sections = append(sections, section)
		}
		if len(sections) == 0 {
			continue
		}
		warning.Message = "部分核心设置未导入到分流配置。"
		warning.Sections = sections
		result = append(result, warning)
	}
	return result
}

func decodeMihomoDocument(data []byte) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(data, []byte(utf8BOM)))
	if len(trimmed) > 0 && trimmed[0] == '{' {
		if err := validateJSON(trimmed); err != nil {
			return nil, err
		}
	}
	var document yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte(utf8BOM))))
	if err := decoder.Decode(&document); err != nil || len(document.Content) != 1 {
		return nil, ErrInput
	}
	if err := validateMihomoYAMLNode(&document); err != nil {
		return nil, err
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, ErrInput
	}
	var tree map[string]any
	if err := document.Decode(&tree); err != nil || tree == nil {
		return nil, ErrInput
	}
	normalized, err := json.Marshal(tree)
	if err != nil {
		return nil, ErrInput
	}
	root := map[string]json.RawMessage{}
	if err := json.Unmarshal(normalized, &root); err != nil {
		return nil, ErrInput
	}
	return root, nil
}

const (
	maxMihomoYAMLDepth = 64
	maxMihomoYAMLNodes = 20000
)

func validateMihomoYAMLNode(node *yaml.Node) error {
	nodes := 0
	return validateMihomoYAMLNodeBounded(node, 0, &nodes)
}

func validateMihomoYAMLNodeBounded(node *yaml.Node, depth int, nodes *int) error {
	if node == nil || node.Kind == yaml.AliasNode {
		return ErrInput
	}
	*nodes++
	if depth > maxMihomoYAMLDepth || *nodes > maxMihomoYAMLNodes {
		return ErrInput
	}
	if node.Kind == yaml.MappingNode {
		if len(node.Content)%2 != 0 {
			return ErrInput
		}
		seen := make(map[string]bool, len(node.Content)/2)
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode || seen[key.Value] {
				return ErrInput
			}
			seen[key.Value] = true
		}
	}
	for _, child := range node.Content {
		if err := validateMihomoYAMLNodeBounded(child, depth+1, nodes); err != nil {
			return err
		}
	}
	return nil
}

func stableImportedID(prefix, value string) string {
	sum := sha256.Sum256([]byte(value))
	return prefix + "-" + hex.EncodeToString(sum[:8])
}

func resolveMihomoAction(name string, endpoints, groups map[string]string) (domain.ActionRef, error) {
	switch name {
	case "DIRECT":
		return domain.ActionRef{Kind: "direct"}, nil
	case "REJECT":
		return domain.ActionRef{Kind: "reject"}, nil
	}
	if id, ok := groups[name]; ok {
		return domain.ActionRef{Kind: "group", Ref: id}, nil
	}
	if id, ok := endpoints[name]; ok {
		return domain.ActionRef{Kind: "endpoint", Ref: id}, nil
	}
	return domain.ActionRef{}, ErrInput
}

func mihomoProfileMatch(kind, value string) (domain.MatchExpression, bool) {
	ops := map[string]string{
		"DOMAIN": "domain", "DOMAIN-SUFFIX": "domain-suffix",
		"DOMAIN-KEYWORD": "domain-keyword", "DOMAIN-REGEX": "domain-regex",
		"IP-CIDR": "ip-cidr", "IP-CIDR6": "ip-cidr",
		"GEOIP": "geoip", "GEOSITE": "geosite",
	}
	op, ok := ops[kind]
	return domain.MatchExpression{Op: op, Value: value}, ok
}
