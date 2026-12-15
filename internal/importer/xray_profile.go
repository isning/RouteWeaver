package importer

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"reflect"
	"strings"
	"time"

	"routeweaver/internal/domain"
)

// ParseXrayProfile imports the portable part of an Xray client configuration
// into the shared profile model. Rules that cannot be represented are rejected
// instead of being silently changed.
func ParseXrayProfile(req ClientProfileImportRequest) (domain.ClientProfileIR, []Diagnostic, error) {
	profile := domain.ClientProfileIR{}
	if !domain.ValidID(req.ProfileID) || !domain.ValidID(req.OwnerID) || strings.TrimSpace(req.Name) == "" || req.Revision == "" || len(req.Content) == 0 || len(req.Content) > 16<<20 {
		return profile, nil, ErrInput
	}
	if err := validateJSON(req.Content); err != nil {
		return profile, nil, err
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(req.Content, &root) != nil || root["outbounds"] == nil {
		return profile, nil, ErrInput
	}
	parsed, err := Parse(Request{
		SourceID:   stableImportedID("source", req.OwnerID+"\x00"+req.ProfileID),
		SourceName: req.Name, OwnerID: req.OwnerID, SnapshotID: stableImportedID("snapshot", req.ProfileID),
		Format: "xray-config", Data: req.Content,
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
	dnsIntent, importedDNS, dnsWarnings, err := parseXrayProfileDNS(root["dns"], req.ProfileID)
	if err != nil {
		return domain.ClientProfileIR{}, nil, err
	}
	profile.Runtime.DNS = dnsIntent
	for i := range profile.Endpoints {
		profile.Endpoints[i].Provenance = nil
	}

	var outboundRows []json.RawMessage
	if json.Unmarshal(root["outbounds"], &outboundRows) != nil || outboundRows == nil || len(outboundRows) == 0 || len(outboundRows) > 10000 {
		return domain.ClientProfileIR{}, nil, ErrInput
	}
	actions := make(map[string]domain.ActionRef, len(profile.Endpoints)+len(outboundRows))
	seenTags := make(map[string]bool, len(outboundRows))
	unsupportedOutbounds := false
	for _, endpoint := range profile.Endpoints {
		if _, exists := actions[endpoint.Name]; exists {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: outbound tags must be unique to import references", ErrInput)
		}
		actions[endpoint.Name] = domain.ActionRef{Kind: "endpoint", Ref: endpoint.ID}
	}
	firstOutbound := ""
	for i, row := range outboundRows {
		var meta struct {
			Tag      string `json:"tag"`
			Protocol string `json:"protocol"`
		}
		if rejectAliasedJSONFields(row, reflect.TypeOf(meta)) != nil || json.Unmarshal(row, &meta) != nil || meta.Tag == "" {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: outbound %d needs a unique tag", ErrInput, i+1)
		}
		if i == 0 {
			firstOutbound = meta.Tag
		}
		if seenTags[meta.Tag] {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: outbound tags must be unique", ErrInput)
		}
		seenTags[meta.Tag] = true
		switch meta.Protocol {
		case "freedom":
			if !xrayOutboundSettingsEmpty(row) {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray freedom outbound settings cannot be preserved", ErrInput)
			}
			if _, exists := actions[meta.Tag]; exists {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: outbound tags must be unique to import references", ErrInput)
			}
			actions[meta.Tag] = domain.ActionRef{Kind: "direct"}
		case "blackhole":
			if !xrayOutboundSettingsEmpty(row) {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray blackhole outbound settings cannot be preserved", ErrInput)
			}
			if _, exists := actions[meta.Tag]; exists {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: outbound tags must be unique to import references", ErrInput)
			}
			actions[meta.Tag] = domain.ActionRef{Kind: "reject"}
		default:
			// Unsupported, unreferenced outbounds remain visible in warnings;
			// a routing rule or default that references one will be rejected.
			if action, ok := actions[meta.Tag]; !ok || action.Kind != "endpoint" {
				unsupportedOutbounds = true
			}
		}
	}
	if firstOutbound != "" {
		action, ok := actions[firstOutbound]
		if !ok {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: the default outbound cannot be represented", ErrInput)
		}
		profile.DefaultAction = action
	}

	balancers := []json.RawMessage{}
	burstObservatoryConsumed := false
	var routing struct {
		Rules []json.RawMessage `json:"rules"`
	}
	if len(root["routing"]) > 0 {
		var shape map[string]json.RawMessage
		if json.Unmarshal(root["routing"], &shape) != nil || shape == nil {
			return domain.ClientProfileIR{}, nil, ErrInput
		}
		if raw := shape["balancers"]; len(raw) > 0 {
			if json.Unmarshal(raw, &balancers) != nil || len(balancers) > 10000 {
				return domain.ClientProfileIR{}, nil, ErrInput
			}
		}
		if raw := shape["rules"]; len(raw) > 0 {
			if json.Unmarshal(raw, &routing.Rules) != nil || len(routing.Rules) > 100000 {
				return domain.ClientProfileIR{}, nil, ErrInput
			}
		}
		for key, rawVal := range shape {
			if key == "domainStrategy" {
				var ds string
				if json.Unmarshal(rawVal, &ds) == nil && ds == "AsIs" {
					continue
				}
			}
			if key != "rules" && key != "balancers" {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray routing settings cannot be preserved", ErrInput)
			}
		}
	}
	hasObservatory := len(root["observatory"]) > 0
	if len(balancers) > 0 {
		if len(balancers) > 256 {
			return domain.ClientProfileIR{}, nil, ErrInput
		}
		var observatory struct {
			SubjectSelector []string
			ProbeURL        string
		}
		var interval time.Duration
		if hasObservatory {
			var rawObs struct {
				SubjectSelector []string `json:"subjectSelector"`
				ProbeURL        string   `json:"probeUrl"`
				ProbeInterval   string   `json:"probeInterval"`
			}
			if strictDecode(root["observatory"], &rawObs) != nil || len(rawObs.SubjectSelector) == 0 || rawObs.ProbeURL == "" {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray leastPing balancers require a representable observatory", ErrInput)
			}
			var err error
			interval, err = time.ParseDuration(rawObs.ProbeInterval)
			if err != nil || interval <= 0 || interval%time.Second != 0 {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray observatory interval is invalid", ErrInput)
			}
			observatory.SubjectSelector = rawObs.SubjectSelector
			observatory.ProbeURL = rawObs.ProbeURL
		} else if len(root["burstObservatory"]) > 0 {
			var rawBurst struct {
				SubjectSelector []string `json:"subjectSelector"`
				PingConfig      struct {
					Destination string `json:"destination"`
					Interval    string `json:"interval"`
					Sampling    int    `json:"sampling"`
					Timeout     string `json:"timeout"`
					HTTPMethod  string `json:"httpMethod"`
				} `json:"pingConfig"`
			}
			if strictDecode(root["burstObservatory"], &rawBurst) != nil || len(rawBurst.SubjectSelector) == 0 || rawBurst.PingConfig.Destination == "" {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: leastLoad requires the standard Xray burstObservatory settings", ErrInput)
			}
			var err error
			interval, err = time.ParseDuration(rawBurst.PingConfig.Interval)
			if err != nil || interval < 10*time.Second || interval%time.Second != 0 {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: leastLoad burstObservatory options cannot be preserved", ErrInput)
			}
			observatory.SubjectSelector = rawBurst.SubjectSelector
			observatory.ProbeURL = rawBurst.PingConfig.Destination
		} else {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray leastPing balancers require a representable observatory", ErrInput)
		}
		tags := outboundTags(outboundRows)
		probeMembers := map[string]bool{}
		burstMembers := map[string]bool{}
		totalSelectors := 0
		for index, row := range balancers {
			var imported struct {
				Tag         string   `json:"tag"`
				Selector    []string `json:"selector"`
				FallbackTag string   `json:"fallbackTag"`
				Strategy    struct {
					Type     string          `json:"type"`
					Settings json.RawMessage `json:"settings"`
				} `json:"strategy"`
			}
			if strictDecode(row, &imported) != nil || imported.Tag == "" || len(imported.Selector) == 0 || len(imported.Selector) > 1000 {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray balancer %d has unsupported or invalid fields", ErrInput, index+1)
			}
			totalSelectors += len(imported.Selector)
			if totalSelectors > 4096 {
				return domain.ClientProfileIR{}, nil, ErrInput
			}
			if _, exists := actions[imported.Tag]; exists {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray balancer tags must be unique", ErrInput)
			}
			kind, strategy := "url-test", ""
			var leastLoad *domain.XrayLeastLoad
			switch imported.Strategy.Type {
			case "leastPing":
				if len(imported.Strategy.Settings) != 0 && string(imported.Strategy.Settings) != "null" && string(imported.Strategy.Settings) != "{}" {
					return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray leastPing settings cannot be represented", ErrInput)
				}
			case "leastLoad":
				kind, strategy = "load-balance", "least-load"
				settings, err := parseXrayLeastLoad(imported.Strategy.Settings)
				if err != nil {
					return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray leastLoad settings cannot be represented", ErrInput)
				}
				leastLoad = settings
			default:
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray balancer %d strategy cannot be represented", ErrInput, index+1)
			}
			selected := make(map[string]bool)
			members := make([]domain.ActionRef, 0)
			for _, prefix := range imported.Selector {
				matched := false
				for _, tag := range tags {
					if !strings.HasPrefix(tag, prefix) {
						continue
					}
					matched = true
					action, ok := actions[tag]
					if !ok || action.Kind != "endpoint" {
						return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray balancer %d selects an outbound the profile cannot represent", ErrInput, index+1)
					}
					if !selected[action.Ref] {
						selected[action.Ref] = true
						members = append(members, action)
					}
				}
				if !matched {
					return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray balancer %d has an unresolved selector", ErrInput, index+1)
				}
			}
			group := domain.PolicyGroup{
				ID: stableImportedID("group", req.ProfileID+"\x00"+imported.Tag), Name: imported.Tag,
				Kind: kind, Strategy: strategy, XrayLeastLoad: leastLoad, Members: members,
				TestURL: observatory.ProbeURL, IntervalSeconds: int(interval / time.Second),
			}
			if imported.FallbackTag != "" {
				fallback, ok := actions[imported.FallbackTag]
				if !ok || fallback.Kind != "endpoint" {
					return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray balancer %d fallback cannot be represented", ErrInput, index+1)
				}
				group.XrayFallbackEndpointID = fallback.Ref
			}
			profile.Groups = append(profile.Groups, group)
			actions[imported.Tag] = domain.ActionRef{Kind: "group", Ref: group.ID}
			for _, member := range members {
				probeMembers[member.Ref] = true
				if imported.Strategy.Type == "leastLoad" {
					burstMembers[member.Ref] = true
				}
			}
			if imported.Strategy.Type == "leastLoad" {
				burstObservatoryConsumed = true
			}
		}
		if !hasObservatory && !burstObservatoryConsumed {
			return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray leastPing balancers require a representable observatory", ErrInput)
		}
		if hasObservatory {
			observedMembers, err := expandXraySelectorRefs(observatory.SubjectSelector, tags, actions)
			if err != nil || !sameStringSet(observedMembers, probeMembers) {
				return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: Xray observatory targets do not match imported balancer members", ErrInput)
			}
			if burstObservatoryConsumed {
				if err := validateXrayBurstObservatory(root["burstObservatory"], tags, actions, burstMembers, observatory.ProbeURL, int(interval/time.Second)); err != nil {
					return domain.ClientProfileIR{}, nil, err
				}
			}
		} else {
			if err := validateXrayBurstObservatory(root["burstObservatory"], tags, actions, probeMembers, observatory.ProbeURL, int(interval/time.Second)); err != nil {
				return domain.ClientProfileIR{}, nil, err
			}
		}
	}
	for i, row := range routing.Rules {
		rule, err := parseXrayProfileRule(row, i, req.ProfileID, actions)
		if err != nil {
			return domain.ClientProfileIR{}, nil, err
		}
		profile.Rules = append(profile.Rules, rule)
	}

	// Only report top-level sections that this import does not carry into the
	// routing profile. The routing section is partially imported above.
	sectionsRoot := make(map[string]json.RawMessage, len(root))
	for key, value := range root {
		if key != "routing" && !(key == "observatory" && len(balancers) > 0 && hasObservatory) && !(key == "burstObservatory" && burstObservatoryConsumed) && !(key == "dns" && importedDNS) {
			sectionsRoot[key] = value
		}
	}
	warnings := []Diagnostic{}
	warnings = append(warnings, dnsWarnings...)
	sections := nativeConfigSections(sectionsRoot, "outbounds", "xray")
	if len(sections) > 0 {
		warnings = append(warnings, Diagnostic{Code: "profile-options", Message: "部分 Xray 运行配置未导入。", Sections: sections})
	}
	if unsupportedOutbounds {
		warnings = append(warnings, Diagnostic{Code: "profile-options", Message: "未引用的出站类型未导入。", Sections: []string{"不支持的出站"}})
	}
	if err := domain.ValidateClientProfile(profile); err != nil {
		return domain.ClientProfileIR{}, nil, fmt.Errorf("%w: imported routing profile is invalid", ErrInput)
	}
	return profile, warnings, nil
}

func xrayOutboundSettingsEmpty(row json.RawMessage) bool {
	var outbound struct {
		Settings json.RawMessage `json:"settings"`
	}
	if json.Unmarshal(row, &outbound) != nil || len(outbound.Settings) == 0 || string(outbound.Settings) == "null" {
		return true
	}
	var settings map[string]json.RawMessage
	return json.Unmarshal(outbound.Settings, &settings) == nil && len(settings) == 0
}

func parseXrayLeastLoad(raw json.RawMessage) (*domain.XrayLeastLoad, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var fields struct {
		Expected  int                        `json:"expected"`
		MaxRTT    string                     `json:"maxRTT"`
		Tolerance float64                    `json:"tolerance"`
		Baselines []string                   `json:"baselines"`
		Costs     []domain.XrayLeastLoadCost `json:"costs"`
	}
	if strictDecode(raw, &fields) != nil {
		return nil, ErrInput
	}
	settings := &domain.XrayLeastLoad{Expected: fields.Expected, FailureTolerance: fields.Tolerance, Costs: fields.Costs}
	if fields.MaxRTT != "" {
		value, err := parseXrayMillis(fields.MaxRTT)
		if err != nil {
			return nil, err
		}
		settings.MaxRTTMS = value
	}
	for _, rawBaseline := range fields.Baselines {
		value, err := parseXrayMillis(rawBaseline)
		if err != nil {
			return nil, err
		}
		settings.BaselinesMS = append(settings.BaselinesMS, value)
	}
	if err := domain.ValidateXrayLeastLoadSettings(settings); err != nil {
		return nil, err
	}
	return settings, nil
}

func parseXrayMillis(value string) (int, error) {
	duration, err := time.ParseDuration(value)
	if err != nil || duration < 0 || duration%time.Millisecond != 0 || duration/time.Millisecond > 600000 {
		return 0, ErrInput
	}
	return int(duration / time.Millisecond), nil
}

func validateXrayBurstObservatory(raw json.RawMessage, tags []string, actions map[string]domain.ActionRef, expectedMembers map[string]bool, probeURL string, probeInterval int) error {
	var imported struct {
		SubjectSelector []string `json:"subjectSelector"`
		PingConfig      struct {
			Destination string `json:"destination"`
			Interval    string `json:"interval"`
			Sampling    int    `json:"sampling"`
			Timeout     string `json:"timeout"`
			HTTPMethod  string `json:"httpMethod"`
		} `json:"pingConfig"`
	}
	if len(raw) == 0 || strictDecode(raw, &imported) != nil {
		return fmt.Errorf("%w: leastLoad requires the standard Xray burstObservatory settings", ErrInput)
	}
	actualMembers, err := expandXraySelectorRefs(imported.SubjectSelector, tags, actions)
	if err != nil || !sameStringSet(actualMembers, expectedMembers) {
		return fmt.Errorf("%w: leastLoad burstObservatory targets do not match imported balancer members", ErrInput)
	}
	interval := probeInterval
	if interval < 10 {
		interval = 10
	}
	want := imported
	want.PingConfig.Destination = probeURL
	want.PingConfig.Interval = fmt.Sprintf("%ds", interval)
	want.PingConfig.Sampling = 2
	want.PingConfig.Timeout = "5s"
	want.PingConfig.HTTPMethod = "HEAD"
	want.SubjectSelector = append([]string(nil), imported.SubjectSelector...)
	if !reflect.DeepEqual(imported, want) {
		return fmt.Errorf("%w: leastLoad burstObservatory options cannot be preserved", ErrInput)
	}
	return nil
}

func expandXraySelectorRefs(selectors, tags []string, actions map[string]domain.ActionRef) (map[string]bool, error) {
	if len(selectors) == 0 {
		return nil, ErrInput
	}
	result := map[string]bool{}
	for _, prefix := range selectors {
		if prefix == "" {
			return nil, ErrInput
		}
		matched := false
		for _, tag := range tags {
			if !strings.HasPrefix(tag, prefix) {
				continue
			}
			matched = true
			action, ok := actions[tag]
			if !ok || action.Kind != "endpoint" {
				return nil, ErrInput
			}
			result[action.Ref] = true
		}
		if !matched {
			return nil, ErrInput
		}
	}
	return result, nil
}

func sameStringSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for value := range a {
		if !b[value] {
			return false
		}
	}
	return true
}

func outboundTags(rows []json.RawMessage) []string {
	tags := make([]string, 0, len(rows))
	for _, row := range rows {
		var meta struct {
			Tag string `json:"tag"`
		}
		if json.Unmarshal(row, &meta) == nil && meta.Tag != "" {
			tags = append(tags, meta.Tag)
		}
	}
	return tags
}

func parseXrayProfileRule(raw json.RawMessage, index int, profileID string, actions map[string]domain.ActionRef) (domain.PolicyRule, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return domain.PolicyRule{}, fmt.Errorf("%w: Xray routing rule %d is invalid", ErrInput, index+1)
	}
	allowed := map[string]bool{"type": true, "domain": true, "ip": true, "port": true, "network": true, "outboundTag": true, "balancerTag": true}
	for key := range fields {
		if !allowed[key] {
			return domain.PolicyRule{}, fmt.Errorf("%w: Xray routing rule %d uses fields the profile model cannot preserve", ErrInput, index+1)
		}
	}
	var kind, target, balancer string
	if json.Unmarshal(fields["type"], &kind) != nil || kind != "field" {
		return domain.PolicyRule{}, fmt.Errorf("%w: Xray routing rule %d requires a field rule", ErrInput, index+1)
	}
	if len(fields["outboundTag"]) > 0 {
		if json.Unmarshal(fields["outboundTag"], &target) != nil || target == "" || len(fields["balancerTag"]) > 0 {
			return domain.PolicyRule{}, fmt.Errorf("%w: Xray routing rule %d has an invalid target", ErrInput, index+1)
		}
	} else if json.Unmarshal(fields["balancerTag"], &balancer) != nil || balancer == "" {
		return domain.PolicyRule{}, fmt.Errorf("%w: Xray routing rule %d requires an outboundTag or balancerTag", ErrInput, index+1)
	}
	var terms []domain.MatchExpression
	for _, entry := range []struct {
		key string
		op  string
	}{{"domain", "domain"}, {"ip", "ip-cidr"}} {
		if len(fields[entry.key]) == 0 {
			continue
		}
		var values []string
		if json.Unmarshal(fields[entry.key], &values) != nil || len(values) == 0 || len(values) > 10000 {
			return domain.PolicyRule{}, fmt.Errorf("%w: Xray routing rule %d has an invalid %s list", ErrInput, index+1, entry.key)
		}
		alternatives := make([]domain.MatchExpression, 0, len(values))
		for _, value := range values {
			match, err := parseXrayProfileMatch(entry.op, value)
			if err != nil {
				return domain.PolicyRule{}, fmt.Errorf("%w: Xray routing rule %d contains an unsupported matcher", ErrInput, index+1)
			}
			alternatives = append(alternatives, match)
		}
		if len(alternatives) == 1 {
			terms = append(terms, alternatives[0])
		} else {
			terms = append(terms, domain.MatchExpression{Op: "or", Children: alternatives})
		}
	}
	if len(fields["port"]) > 0 {
		var value string
		if json.Unmarshal(fields["port"], &value) != nil || value == "" {
			return domain.PolicyRule{}, fmt.Errorf("%w: Xray routing rule %d has an invalid port", ErrInput, index+1)
		}
		terms = append(terms, domain.MatchExpression{Op: "destination-port", Value: value})
	}
	if len(fields["network"]) > 0 {
		var value string
		if json.Unmarshal(fields["network"], &value) != nil || (value != "tcp" && value != "udp" && value != "tcp,udp") {
			return domain.PolicyRule{}, fmt.Errorf("%w: Xray routing rule %d has an unsupported network", ErrInput, index+1)
		}
		if value != "tcp,udp" {
			terms = append(terms, domain.MatchExpression{Op: "network", Value: value})
		}
	}
	if len(terms) == 0 {
		return domain.PolicyRule{}, fmt.Errorf("%w: Xray routing rule %d has no supported match", ErrInput, index+1)
	}
	match := terms[0]
	if len(terms) > 1 {
		match = domain.MatchExpression{Op: "and", Children: terms}
	}
	if balancer != "" {
		target = balancer
	}
	action, ok := actions[target]
	if !ok {
		return domain.PolicyRule{}, fmt.Errorf("%w: Xray routing rule %d targets an unresolved outbound", ErrInput, index+1)
	}
	return domain.PolicyRule{ID: stableImportedID("rule", profileID+"\x00"+fmt.Sprint(index)), Match: match, Action: action}, nil
}

func parseXrayProfileMatch(defaultOp, value string) (domain.MatchExpression, error) {
	switch defaultOp {
	case "ip-cidr":
		if body, ok := strings.CutPrefix(value, "geoip:"); ok {
			return domain.MatchExpression{Op: "geoip", Value: body}, nil
		}
		if strings.HasPrefix(value, "ext:") {
			return domain.MatchExpression{}, ErrInput
		}
		if _, err := netip.ParsePrefix(value); err == nil {
			return domain.MatchExpression{Op: "ip-cidr", Value: value}, nil
		}
		return domain.MatchExpression{}, ErrInput
	case "domain":
		if prefix, body, found := strings.Cut(value, ":"); found {
			switch prefix {
			case "full":
				return domain.MatchExpression{Op: "domain", Value: body}, nil
			case "domain":
				return domain.MatchExpression{Op: "domain-suffix", Value: body}, nil
			case "keyword":
				return domain.MatchExpression{Op: "domain-keyword", Value: body}, nil
			case "regexp":
				return domain.MatchExpression{Op: "domain-regex", Value: body}, nil
			case "geosite":
				return domain.MatchExpression{Op: "geosite", Value: body}, nil
			case "ext":
				return domain.MatchExpression{}, ErrInput
			default:
				return domain.MatchExpression{}, ErrInput
			}
		}
		return domain.MatchExpression{Op: "domain-keyword", Value: value}, nil
	default:
		return domain.MatchExpression{}, ErrInput
	}
}
