package importer

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"routeweaver/internal/domain"
)

type singBoxProfileGroup struct {
	Type      string   `json:"type"`
	Tag       string   `json:"tag"`
	Outbounds []string `json:"outbounds"`
	Default   string   `json:"default"`
	URL       string   `json:"url"`
	Interval  string   `json:"interval"`
	Tolerance string   `json:"tolerance"`
}

type SingBoxProfileRuleSet struct {
	Type            string
	Tag             string
	Format          string
	URL             string
	Path            string
	IntervalSeconds int
}

// SingBoxProfileUsedRuleSets identifies route rule-set references and the
// matching external resource declarations. It never fetches referenced URLs.
func SingBoxProfileUsedRuleSets(content []byte) ([]string, map[string]SingBoxProfileRuleSet, error) {
	if err := validateJSON(content); err != nil {
		return nil, nil, err
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(content, &root) != nil || root == nil {
		return nil, nil, ErrInput
	}
	var route map[string]json.RawMessage
	if len(root["route"]) == 0 {
		return nil, map[string]SingBoxProfileRuleSet{}, nil
	}
	if json.Unmarshal(root["route"], &route) != nil || route == nil {
		return nil, nil, ErrInput
	}
	var rules []json.RawMessage
	if len(route["rules"]) > 0 && (json.Unmarshal(route["rules"], &rules) != nil || len(rules) > 100000) {
		return nil, nil, ErrInput
	}
	used := map[string]bool{}
	var collect func(json.RawMessage, int) error
	collect = func(raw json.RawMessage, depth int) error {
		if depth > 32 {
			return ErrInput
		}
		var shape map[string]json.RawMessage
		if json.Unmarshal(raw, &shape) != nil || shape == nil {
			return ErrInput
		}
		if value := shape["rule_set"]; len(value) > 0 {
			tags, err := singBoxDNSStrings(value)
			if err != nil || len(tags) == 0 || len(tags) > 10000 {
				return ErrInput
			}
			for _, tag := range tags {
				used[tag] = true
			}
		}
		var children []json.RawMessage
		if len(shape["rules"]) > 0 && json.Unmarshal(shape["rules"], &children) == nil {
			if len(children) > 10000 {
				return ErrInput
			}
			for _, child := range children {
				if err := collect(child, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, rule := range rules {
		if err := collect(rule, 0); err != nil {
			return nil, nil, err
		}
	}
	if len(used) == 0 {
		return nil, map[string]SingBoxProfileRuleSet{}, nil
	}
	var declarations []json.RawMessage
	if len(route["rule_set"]) == 0 || json.Unmarshal(route["rule_set"], &declarations) != nil || len(declarations) > 10000 {
		return nil, nil, fmt.Errorf("%w: referenced sing-box rule sets must have external declarations", ErrInput)
	}
	providers := make(map[string]SingBoxProfileRuleSet)
	for _, raw := range declarations {
		var identity struct {
			Type string          `json:"type"`
			Tag  json.RawMessage `json:"tag"`
		}
		if json.Unmarshal(raw, &identity) != nil {
			return nil, nil, ErrInput
		}
		tags, err := singBoxDNSStrings(identity.Tag)
		if err != nil || len(tags) == 0 || len(tags) > 10000 {
			return nil, nil, fmt.Errorf("%w: sing-box rule set has invalid tags", ErrInput)
		}
		needed := false
		for _, tag := range tags {
			needed = needed || used[tag]
		}
		if !needed {
			continue
		}
		var declaration struct {
			Type           string          `json:"type"`
			Tag            json.RawMessage `json:"tag"`
			Format         string          `json:"format"`
			URL            string          `json:"url"`
			Path           string          `json:"path"`
			UpdateInterval string          `json:"update_interval"`
			InitialPath    string          `json:"initial_path"`
			DownloadDetour string          `json:"download_detour"`
			HTTPClient     json.RawMessage `json:"http_client"`
		}
		if err := strictDecode(raw, &declaration); err != nil || declaration.Type != "remote" && declaration.Type != "local" || declaration.InitialPath != "" || declaration.DownloadDetour != "" || len(declaration.HTTPClient) > 0 && string(declaration.HTTPClient) != "null" {
			return nil, nil, fmt.Errorf("%w: referenced sing-box rule set uses unsupported download settings", ErrInput)
		}
		if declaration.Format == "" {
			pathOrURL := declaration.Path
			if declaration.Type == "remote" {
				parsedURL, err := url.Parse(declaration.URL)
				if err != nil {
					return nil, nil, fmt.Errorf("%w: sing-box rule set URL is invalid", ErrInput)
				}
				pathOrURL = parsedURL.Path
			}
			switch {
			case strings.EqualFold(path.Ext(pathOrURL), ".srs"):
				declaration.Format = "binary"
			case strings.EqualFold(path.Ext(pathOrURL), ".json"):
				declaration.Format = "source"
			default:
				return nil, nil, fmt.Errorf("%w: sing-box rule set format cannot be inferred", ErrInput)
			}
		}
		if declaration.Format != "source" && declaration.Format != "binary" {
			return nil, nil, fmt.Errorf("%w: sing-box rule set format is unsupported", ErrInput)
		}
		if declaration.Type == "remote" && declaration.URL == "" || declaration.Type == "local" && declaration.Path == "" {
			return nil, nil, fmt.Errorf("%w: sing-box rule set is missing its URL or path", ErrInput)
		}
		interval := 0
		if declaration.Type == "remote" {
			interval = 86400
			if declaration.UpdateInterval != "" {
				parsed, err := parseSingBoxProfileDuration(declaration.UpdateInterval)
				if err != nil || parsed <= 0 || parsed%time.Second != 0 {
					return nil, nil, fmt.Errorf("%w: sing-box rule set has an invalid update interval", ErrInput)
				}
				interval = int(parsed / time.Second)
			}
		}
		for _, tag := range tags {
			provider := SingBoxProfileRuleSet{Type: declaration.Type, Tag: tag, Format: declaration.Format, URL: declaration.URL, Path: declaration.Path, IntervalSeconds: interval}
			if len(tags) > 1 {
				if !strings.Contains(provider.URL+provider.Path, "{tag}") {
					return nil, nil, fmt.Errorf("%w: shared sing-box rule set declaration must include {tag}", ErrInput)
				}
				provider.URL = strings.ReplaceAll(provider.URL, "{tag}", tag)
				provider.Path = strings.ReplaceAll(provider.Path, "{tag}", tag)
			}
			if _, exists := providers[tag]; exists {
				return nil, nil, fmt.Errorf("%w: sing-box rule-set tags must be unique", ErrInput)
			}
			providers[tag] = provider
		}
	}
	usedNames := make([]string, 0, len(used))
	for tag := range used {
		if _, exists := providers[tag]; !exists {
			return nil, nil, fmt.Errorf("%w: sing-box route references undeclared rule set %q", ErrInput, tag)
		}
		usedNames = append(usedNames, tag)
	}
	sort.Strings(usedNames)
	usedProviders := make(map[string]SingBoxProfileRuleSet, len(usedNames))
	for _, tag := range usedNames {
		usedProviders[tag] = providers[tag]
	}
	return usedNames, usedProviders, nil
}

func SingBoxRuleSetResourceMatches(provider SingBoxProfileRuleSet, resource domain.RuleResource) bool {
	expectedFormat := "sing-box-source"
	if provider.Format == "binary" {
		expectedFormat = "srs"
	}
	if resource.Format != expectedFormat {
		return false
	}
	switch provider.Type {
	case "remote":
		return resource.Location == "remote" && resource.URL == provider.URL && resource.IntervalSeconds == provider.IntervalSeconds && domain.ValidateRuleResource(resource) == nil
	case "local":
		// The path in the imported client config is relative to that client's
		// filesystem. Accepted RouteWeaver files use content-addressed paths, so
		// the user maps local resources explicitly by their native format.
		return resource.Location == "local" && domain.ValidateRuleResource(resource) == nil
	default:
		return false
	}
}

func parseSingBoxProfileDuration(value string) (time.Duration, error) {
	if strings.HasSuffix(value, "d") {
		days, err := strconv.ParseInt(strings.TrimSuffix(value, "d"), 10, 32)
		if err != nil || days <= 0 || days > int64((1<<63-1)/int64(24*time.Hour)) {
			return 0, ErrInput
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	return time.ParseDuration(value)
}

// ParseSingBoxProfile imports portable outbound groups and simple ordered
// route rules. It never fetches rule sets or invents semantics for options the
// shared profile model cannot represent.
func ParseSingBoxProfile(req ClientProfileImportRequest) (domain.ClientProfileIR, []Diagnostic, error) {
	profile := domain.ClientProfileIR{}
	if !domain.ValidID(req.ProfileID) || !domain.ValidID(req.OwnerID) || strings.TrimSpace(req.Name) == "" || req.Revision == "" || len(req.Content) == 0 || len(req.Content) > 16<<20 {
		return profile, nil, ErrInput
	}
	if err := validateJSON(req.Content); err != nil {
		return profile, nil, err
	}
	root := map[string]json.RawMessage{}
	if err := json.Unmarshal(req.Content, &root); err != nil || root["outbounds"] == nil {
		return profile, nil, ErrInput
	}
	parsed, err := Parse(Request{
		SourceID:   stableImportedID("source", req.OwnerID+"\x00"+req.ProfileID),
		SourceName: req.Name, OwnerID: req.OwnerID, SnapshotID: stableImportedID("snapshot", req.ProfileID),
		Format: "sing-box", Data: req.Content,
	})
	if err != nil {
		return profile, nil, err
	}
	profile = domain.ClientProfileIR{
		SchemaVersion: "1.0", ID: req.ProfileID, Name: strings.TrimSpace(req.Name),
		OwnerID: req.OwnerID, Revision: req.Revision, Endpoints: parsed.Snapshot.Endpoints,
		Groups: []domain.PolicyGroup{}, Rules: []domain.PolicyRule{}, Resources: []domain.RuleResource{},
		DefaultAction: domain.ActionRef{Kind: "direct"},
	}
	dnsIntent, dnsImported, dnsWarnings, err := parseSingBoxProfileDNS(root["dns"], req.ProfileID)
	if err != nil {
		return domain.ClientProfileIR{}, nil, err
	}
	profile.Runtime.DNS = dnsIntent
	usedRuleSetNames, ruleSetProviders, err := SingBoxProfileUsedRuleSets(req.Content)
	if err != nil {
		return domain.ClientProfileIR{}, nil, err
	}
	if len(usedRuleSetNames) > len(req.Resources) {
		return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: select an already accepted resource for each referenced sing-box rule set", ErrInput)
	}
	for _, tag := range usedRuleSetNames {
		resource, exists := req.Resources[tag]
		provider := ruleSetProviders[tag]
		if !exists || resource.OwnerID != req.OwnerID || !SingBoxRuleSetResourceMatches(provider, resource) {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: sing-box rule set %q does not match an accepted resource owned by this account", ErrInput, tag)
		}
		found := false
		for _, existing := range profile.Resources {
			if existing.ID == resource.ID {
				found = true
				break
			}
		}
		if !found {
			profile.Resources = append(profile.Resources, resource)
		}
	}
	for tag := range req.Resources {
		if _, used := ruleSetProviders[tag]; !used {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: resource mapping %q is not used by this sing-box configuration", ErrInput, tag)
		}
	}
	for i := range profile.Endpoints {
		profile.Endpoints[i].Provenance = nil
	}
	actions := make(map[string]domain.ActionRef, len(profile.Endpoints))
	for _, endpoint := range profile.Endpoints {
		if _, exists := actions[endpoint.Name]; exists {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: outbound tags must be unique to import references", ErrInput)
		}
		actions[endpoint.Name] = domain.ActionRef{Kind: "endpoint", Ref: endpoint.ID}
	}

	var outboundRows []json.RawMessage
	if err := json.Unmarshal(root["outbounds"], &outboundRows); err != nil || outboundRows == nil || len(outboundRows) > 10000 {
		return domain.ClientProfileIR{}, nil, ErrInput
	}
	groups := make(map[string]string)
	importedGroupIndexes := make(map[int]bool)
	var importedGroups []singBoxProfileGroup
	groupDefaultOmitted := false
	routeSettingsOmitted := false
	for i, row := range outboundRows {
		var meta struct {
			Type string `json:"type"`
			Tag  string `json:"tag"`
		}
		if rejectAliasedJSONFields(row, reflect.TypeOf(meta)) != nil || json.Unmarshal(row, &meta) != nil {
			return domain.ClientProfileIR{}, nil, ErrInput
		}
		if meta.Type != "selector" && meta.Type != "urltest" {
			if (meta.Type == "direct" || meta.Type == "block") && meta.Tag != "" {
				if _, exists := actions[meta.Tag]; exists {
					return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: outbound tags must be unique to import references", ErrInput)
				}
				kind := "direct"
				if meta.Type == "block" {
					kind = "reject"
				}
				actions[meta.Tag] = domain.ActionRef{Kind: kind}
			}
			continue
		}
		var group singBoxProfileGroup
		if err := strictDecode(row, &group); err != nil || group.Tag == "" || len(group.Tag) > 160 || len(group.Outbounds) == 0 {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: outbound group %d has unsupported or invalid fields", ErrInput, i+1)
		}
		if _, exists := groups[group.Tag]; exists {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: outbound group tags must be unique", ErrInput)
		}
		groups[group.Tag] = stableImportedID("group", req.ProfileID+"\x00"+group.Tag)
		if _, exists := actions[group.Tag]; exists {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: outbound tags must be unique to import references", ErrInput)
		}
		actions[group.Tag] = domain.ActionRef{Kind: "group", Ref: groups[group.Tag]}
		importedGroupIndexes[i+1] = true
		importedGroups = append(importedGroups, group)
		groupDefaultOmitted = groupDefaultOmitted || group.Default != ""
	}
	for i, imported := range importedGroups {
		kind := "manual"
		group := domain.PolicyGroup{ID: groups[imported.Tag], Name: imported.Tag, Kind: kind, Members: []domain.ActionRef{}}
		if imported.Type == "urltest" {
			group.Kind = "url-test"
			group.TestURL = imported.URL
			interval, err := time.ParseDuration(imported.Interval)
			if err != nil || interval <= 0 || interval%time.Second != 0 {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: urltest group %d has an invalid interval", ErrInput, i+1)
			}
			group.IntervalSeconds = int(interval / time.Second)
			if imported.Tolerance != "" {
				tolerance, err := time.ParseDuration(imported.Tolerance)
				if err != nil || tolerance < 0 || tolerance%time.Millisecond != 0 {
					return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: urltest group %d has an invalid tolerance", ErrInput, i+1)
				}
				group.ToleranceMS = int(tolerance / time.Millisecond)
			}
		} else if imported.URL != "" || imported.Interval != "" || imported.Tolerance != "" {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: selector group %d contains urltest settings", ErrInput, i+1)
		}
		for _, member := range imported.Outbounds {
			action, err := resolveSingBoxAction(member, actions)
			if err != nil {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: outbound group %d has a member the profile model cannot represent", ErrInput, i+1)
			}
			if action.Kind == "reject" {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: outbound group %d cannot contain a block member", ErrInput, i+1)
			}
			group.Members = append(group.Members, action)
		}
		if imported.Default != "" {
			defaultAction, err := resolveSingBoxAction(imported.Default, actions)
			if err != nil || !containsAction(group.Members, defaultAction) {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: outbound group %d has an invalid default", ErrInput, i+1)
			}
			if group.Members[0] != defaultAction {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: outbound group %d default selection cannot be preserved", ErrInput, i+1)
			}
		}
		profile.Groups = append(profile.Groups, group)
	}

	if raw := root["route"]; len(raw) != 0 {
		var routeShape map[string]json.RawMessage
		if json.Unmarshal(raw, &routeShape) != nil || routeShape == nil {
			return domain.ClientProfileIR{}, nil, ErrInput
		}
		var route struct {
			Rules []json.RawMessage `json:"rules"`
			Final string            `json:"final"`
		}
		if err := json.Unmarshal(raw, &route); err != nil || len(route.Rules) > 100000 {
			return domain.ClientProfileIR{}, nil, ErrInput
		}
		for key := range routeShape {
			if key != "rules" && key != "final" && (key != "rule_set" || len(usedRuleSetNames) == 0) {
				routeSettingsOmitted = true
			}
		}
		if route.Final != "" {
			profile.DefaultAction, err = resolveSingBoxAction(route.Final, actions)
			if err != nil {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: route final is unresolved", ErrInput)
			}
		}
		for i, row := range route.Rules {
			rule, err := parseSingBoxProfileRule(row, i, req.ProfileID, actions, req.Resources)
			if err != nil {
				return domain.ClientProfileIR{}, nil, err
			}
			if singBoxProfileRuleUsesProtocol(row) {
				profile.Runtime.Sniff = true
			}
			profile.Rules = append(profile.Rules, rule)
		}
	}

	warnings := importedSingBoxWarnings(parsed.Warnings, importedGroupIndexes, dnsImported)
	warnings = append(warnings, dnsWarnings...)
	if groupDefaultOmitted {
		warnings = append(warnings, Diagnostic{Code: "profile-options", Message: "策略组的默认选中项未导入。", Sections: []string{"策略组默认项"}})
	}
	if routeSettingsOmitted {
		warnings = append(warnings, Diagnostic{Code: "profile-options", Message: "部分路由运行设置未导入。", Sections: []string{"路由运行设置"}})
	}
	if err := domain.ValidateClientProfile(profile); err != nil {
		return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: imported routing profile is invalid", ErrInput)
	}
	return profile, warnings, nil
}

func parseSingBoxProfileRule(row json.RawMessage, index int, profileID string, actions map[string]domain.ActionRef, resources map[string]domain.RuleResource) (domain.PolicyRule, error) {
	return parseSingBoxProfileRuleDepth(row, index, profileID, actions, resources, 0)
}

func parseSingBoxProfileRuleDepth(row json.RawMessage, index int, profileID string, actions map[string]domain.ActionRef, resources map[string]domain.RuleResource, depth int) (domain.PolicyRule, error) {
	var shape map[string]json.RawMessage
	if err := json.Unmarshal(row, &shape); err != nil || shape == nil {
		return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d is invalid", ErrInput, index+1)
	}
	if ruleType := strings.Trim(string(shape["type"]), `"`); ruleType != "" && ruleType != "logical" {
		return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d uses an unsupported rule type", ErrInput, index+1)
	}
	if string(shape["type"]) == `"logical"` {
		if depth >= 32 {
			return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d exceeds the logical rule depth limit", ErrInput, index+1)
		}
		for key := range shape {
			if key != "type" && key != "mode" && key != "rules" && key != "outbound" && key != "action" && key != "invert" {
				return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d uses unsupported logical rule fields", ErrInput, index+1)
			}
		}
		var mode string
		var children []json.RawMessage
		if json.Unmarshal(shape["mode"], &mode) != nil || mode != "and" && mode != "or" ||
			json.Unmarshal(shape["rules"], &children) != nil || len(children) == 0 || len(children) > 10000 {
			return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d has an invalid logical rule", ErrInput, index+1)
		}
		matches := make([]domain.MatchExpression, 0, len(children))
		for _, child := range children {
			var childShape map[string]json.RawMessage
			if json.Unmarshal(child, &childShape) != nil || childShape == nil || len(childShape["outbound"]) != 0 || len(childShape["action"]) != 0 {
				return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d has an invalid logical child", ErrInput, index+1)
			}
			childShape["action"] = json.RawMessage(`"reject"`)
			childRow, _ := json.Marshal(childShape)
			childRule, err := parseSingBoxProfileRuleDepth(childRow, index, profileID, actions, resources, depth+1)
			if err != nil {
				return domain.PolicyRule{}, err
			}
			matches = append(matches, childRule.Match)
		}
		match := domain.MatchExpression{Op: mode, Children: matches}
		if raw := shape["invert"]; len(raw) != 0 {
			var invert bool
			if json.Unmarshal(raw, &invert) != nil {
				return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d has an invalid invert value", ErrInput, index+1)
			}
			if invert {
				match = domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{match}}
			}
		}
		resolved, err := singBoxProfileRuleAction(shape, actions)
		if err != nil {
			return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d has an unsupported or unresolved action", ErrInput, index+1)
		}
		return domain.PolicyRule{ID: stableImportedID("rule", profileID+"\x00"+fmt.Sprint(index)), Match: match, Action: resolved}, nil
	}
	allowed := map[string]bool{
		"action": true, "outbound": true, "domain": true, "domain_suffix": true, "domain_keyword": true,
		"domain_regex": true, "ip_cidr": true, "ip_is_private": true, "source_ip_cidr": true,
		"source_ip_is_private": true, "network": true, "ip_version": true,
		"port": true, "port_range": true, "source_port": true, "source_port_range": true, "protocol": true,
		"interface_address": true, "rule_set": true, "rule_set_ip_cidr_match_source": true, "rule_set_ipcidr_match_source": true, "invert": true,
	}
	for key := range shape {
		if !allowed[key] {
			return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d uses fields the profile model cannot preserve", ErrInput, index+1)
		}
	}
	var conditions []domain.MatchExpression
	var domainMatches, destinationIPMatches, sourceIPMatches []domain.MatchExpression
	for _, field := range []struct{ key, op string }{
		{"domain", "domain"}, {"domain_suffix", "domain-suffix"}, {"domain_keyword", "domain-keyword"},
		{"domain_regex", "domain-regex"}, {"ip_cidr", "ip-cidr"}, {"source_ip_cidr", "source-ip-cidr"},
		{"network", "network"}, {"protocol", "application-protocol"},
	} {
		key, op := field.key, field.op
		raw := shape[key]
		if len(raw) == 0 {
			continue
		}
		values, err := singBoxDNSStrings(raw)
		if err != nil || len(values) == 0 || len(values) > 10000 {
			return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d has an invalid match list", ErrInput, index+1)
		}
		var sameFieldMatches []domain.MatchExpression
		if op == "network" {
			for _, value := range values {
				if value != "tcp" && value != "udp" && value != "icmp" {
					return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d uses a network type the profile model cannot preserve", ErrInput, index+1)
				}
			}
		}
		if op == "application-protocol" {
			for _, value := range values {
				if value != "http" && value != "tls" && value != "quic" {
					return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d uses a sniffed protocol the profile model cannot preserve", ErrInput, index+1)
				}
			}
		}
		for _, value := range values {
			condition := domain.MatchExpression{Op: op, Value: value}
			if op == "network" && value == "icmp" {
				condition = domain.MatchExpression{Op: "network-icmp"}
			}
			switch key {
			case "domain", "domain_suffix", "domain_keyword", "domain_regex":
				domainMatches = append(domainMatches, condition)
			case "ip_cidr":
				destinationIPMatches = append(destinationIPMatches, condition)
			case "source_ip_cidr":
				sourceIPMatches = append(sourceIPMatches, condition)
			default:
				sameFieldMatches = append(sameFieldMatches, condition)
			}
		}
		if len(sameFieldMatches) > 0 {
			conditions = append(conditions, conditionGroup(sameFieldMatches))
		}
	}
	for _, key := range []string{"rule_set_ip_cidr_match_source", "rule_set_ipcidr_match_source"} {
		if len(shape[key]) == 0 {
			continue
		}
		var matchSource bool
		if json.Unmarshal(shape[key], &matchSource) != nil || matchSource {
			return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d uses a rule-set IP source matcher the profile cannot preserve", ErrInput, index+1)
		}
	}
	if raw := shape["rule_set"]; len(raw) > 0 {
		tags, err := singBoxDNSStrings(raw)
		if err != nil || len(tags) == 0 || len(tags) > 10000 {
			return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d has invalid rule-set tags", ErrInput, index+1)
		}
		matches := make([]domain.MatchExpression, 0, len(tags))
		for _, tag := range tags {
			resource, ok := resources[tag]
			if !ok {
				return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d references an unmapped rule set %q", ErrInput, index+1, tag)
			}
			matches = append(matches, domain.MatchExpression{Op: "resource", Value: resource.ID})
		}
		conditions = append(conditions, conditionGroup(matches))
	}
	for _, field := range []struct {
		keys []string
		op   string
	}{
		{[]string{"port", "port_range"}, "destination-port"},
		{[]string{"source_port", "source_port_range"}, "source-port"},
	} {
		var values []string
		for _, key := range field.keys {
			if len(shape[key]) == 0 {
				continue
			}
			parsed, err := singBoxProfilePortValues(shape[key], strings.HasSuffix(key, "range"))
			if err != nil || len(parsed) == 0 {
				return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d has invalid port matches", ErrInput, index+1)
			}
			values = append(values, parsed...)
			if len(values) > 10000 {
				return domain.PolicyRule{}, ErrInput
			}
		}
		if len(values) == 0 {
			continue
		}
		conditions = append(conditions, domain.MatchExpression{Op: field.op, Value: strings.Join(values, ",")})
	}
	for _, field := range []struct {
		key string
		op  string
		to  *[]domain.MatchExpression
	}{
		{"ip_is_private", "destination-ip-private", &destinationIPMatches},
		{"source_ip_is_private", "source-ip-private", &sourceIPMatches},
	} {
		if len(shape[field.key]) == 0 {
			continue
		}
		var matches bool
		if json.Unmarshal(shape[field.key], &matches) != nil || !matches {
			return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d has an invalid private IP match", ErrInput, index+1)
		}
		*field.to = append(*field.to, domain.MatchExpression{Op: field.op})
	}
	if len(domainMatches) > 0 {
		conditions = append(conditions, conditionGroup(domainMatches))
	}
	if len(destinationIPMatches) > 0 {
		conditions = append(conditions, conditionGroup(destinationIPMatches))
	}
	if len(sourceIPMatches) > 0 {
		conditions = append(conditions, conditionGroup(sourceIPMatches))
	}
	if raw := shape["interface_address"]; len(raw) != 0 {
		var addresses map[string]json.RawMessage
		if json.Unmarshal(raw, &addresses) != nil || len(addresses) == 0 || len(addresses) > 10000 {
			return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d has invalid interface address matches", ErrInput, index+1)
		}
		interfaces := make([]string, 0, len(addresses))
		for name := range addresses {
			interfaces = append(interfaces, name)
		}
		sort.Strings(interfaces)
		var interfaceMatches []domain.MatchExpression
		for _, name := range interfaces {
			prefixes, err := singBoxDNSStrings(addresses[name])
			if err != nil || len(prefixes) == 0 || len(prefixes) > 10000-len(interfaceMatches) {
				return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d has invalid interface address matches", ErrInput, index+1)
			}
			for _, prefix := range prefixes {
				interfaceMatches = append(interfaceMatches, domain.MatchExpression{Op: "interface-address", Value: name + "=" + prefix})
			}
		}
		conditions = append(conditions, conditionGroup(interfaceMatches))
	}
	if raw := shape["ip_version"]; len(raw) != 0 {
		var version int
		if json.Unmarshal(raw, &version) != nil || version != 4 && version != 6 {
			return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d has an invalid IP version", ErrInput, index+1)
		}
		conditions = append(conditions, domain.MatchExpression{Op: "ip-version", Value: strconv.Itoa(version)})
	}
	if len(conditions) == 0 {
		return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d has no supported match", ErrInput, index+1)
	}
	match := domain.MatchExpression{Op: "and", Children: conditions}
	if len(conditions) == 1 {
		match = conditions[0]
	}
	if raw := shape["invert"]; len(raw) != 0 {
		var invert bool
		if json.Unmarshal(raw, &invert) != nil {
			return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d has an invalid invert value", ErrInput, index+1)
		}
		if invert {
			match = domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{match}}
		}
	}
	action, err := singBoxProfileRuleAction(shape, actions)
	if err != nil {
		return domain.PolicyRule{}, fmt.Errorf("%w: route rule %d has an unsupported or unresolved action", ErrInput, index+1)
	}
	return domain.PolicyRule{ID: stableImportedID("rule", profileID+"\x00"+fmt.Sprint(index)), Match: match, Action: action}, nil
}

func singBoxProfileRuleAction(shape map[string]json.RawMessage, actions map[string]domain.ActionRef) (domain.ActionRef, error) {
	var action, target string
	if raw := shape["action"]; len(raw) != 0 && json.Unmarshal(raw, &action) != nil {
		return domain.ActionRef{}, ErrInput
	}
	if raw := shape["outbound"]; len(raw) != 0 && json.Unmarshal(raw, &target) != nil {
		return domain.ActionRef{}, ErrInput
	}
	switch action {
	case "reject", "hijack-dns":
		if target != "" {
			return domain.ActionRef{}, ErrInput
		}
		return domain.ActionRef{Kind: action}, nil
	case "", "route":
		if target == "" {
			return domain.ActionRef{}, ErrInput
		}
		return resolveSingBoxAction(target, actions)
	default:
		return domain.ActionRef{}, ErrInput
	}
}

func singBoxProfileRuleUsesProtocol(raw json.RawMessage) bool {
	var shape map[string]json.RawMessage
	if json.Unmarshal(raw, &shape) != nil || shape == nil {
		return false
	}
	if len(shape["protocol"]) != 0 && string(shape["protocol"]) != "null" {
		return true
	}
	var children []json.RawMessage
	if json.Unmarshal(shape["rules"], &children) == nil {
		for _, child := range children {
			if singBoxProfileRuleUsesProtocol(child) {
				return true
			}
		}
	}
	return false
}

func conditionGroup(matches []domain.MatchExpression) domain.MatchExpression {
	if len(matches) == 1 {
		return matches[0]
	}
	return domain.MatchExpression{Op: "or", Children: matches}
}

func singBoxProfilePortValues(raw json.RawMessage, ranges bool) ([]string, error) {
	if ranges {
		values, err := singBoxDNSStrings(raw)
		if err != nil {
			return nil, err
		}
		if len(values) == 0 || len(values) > 10000 {
			return nil, ErrInput
		}
		result := make([]string, len(values))
		for i, value := range values {
			start, end, ok := strings.Cut(value, ":")
			if !ok || strings.Contains(end, ":") {
				return nil, ErrInput
			}
			if start == "" {
				start = "1"
			}
			if end == "" {
				end = "65535"
			}
			first, firstErr := strconv.Atoi(start)
			last, lastErr := strconv.Atoi(end)
			if firstErr != nil || lastErr != nil || first < 1 || last > 65535 || first > last {
				return nil, ErrInput
			}
			if first == last {
				result[i] = strconv.Itoa(first)
			} else {
				result[i] = fmt.Sprintf("%d-%d", first, last)
			}
		}
		return result, nil
	}
	var single int
	if json.Unmarshal(raw, &single) == nil {
		if single < 1 || single > 65535 {
			return nil, ErrInput
		}
		return []string{strconv.Itoa(single)}, nil
	}
	var values []int
	if json.Unmarshal(raw, &values) != nil || len(values) == 0 {
		return nil, ErrInput
	}
	result := make([]string, len(values))
	for i, value := range values {
		if value < 1 || value > 65535 {
			return nil, ErrInput
		}
		result[i] = strconv.Itoa(value)
	}
	return result, nil
}

func importedSingBoxWarnings(warnings []Diagnostic, importedGroupIndexes map[int]bool, importedDNS bool) []Diagnostic {
	result := make([]Diagnostic, 0, len(warnings))
	for _, warning := range warnings {
		if warning.Code == "non-connection-outbound" && importedGroupIndexes[warning.Index] {
			continue
		}
		if len(warning.Sections) == 0 {
			result = append(result, warning)
			continue
		}
		sections := make([]string, 0, len(warning.Sections))
		for _, section := range warning.Sections {
			if section == "路由" || section == "DNS" && importedDNS {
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

func resolveSingBoxAction(name string, actions map[string]domain.ActionRef) (domain.ActionRef, error) {
	if action, ok := actions[name]; ok {
		return action, nil
	}
	return domain.ActionRef{}, ErrInput
}

func containsAction(actions []domain.ActionRef, target domain.ActionRef) bool {
	for _, action := range actions {
		if action == target {
			return true
		}
	}
	return false
}
