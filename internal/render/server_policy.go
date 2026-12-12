package render

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"routeweaver/internal/domain"
	"sort"
	"strconv"
	"strings"
)

// normalizeServerProgram adapts the earlier ordered egress contract into named
// connectors, then validates policy in server scope, never via ClientProfileIR.
func normalizeServerProgram(p domain.ServerProgram) (domain.ServerProgram, error) {
	if len(p.Egress) > 0 && len(p.Connectors) > 0 {
		return p, fmt.Errorf("choose named connectors or legacy ordered egress, not both")
	}
	legacy := len(p.Egress) > 0
	if legacy {
		p.Connectors = make([]domain.ServerConnector, len(p.Egress))
		for i, c := range p.Egress {
			if c.Protocol == "anytls" && len(p.Egress) > 1 {
				return p, fmt.Errorf("ANYTLS_DETOUR_UNSUPPORTED: use supported named AnyTLS connectors")
			}
			id := fmt.Sprintf("egress-%d", i+1)
			via := ""
			if i > 0 {
				via = fmt.Sprintf("egress-%d", i)
			}
			p.Connectors[i] = domain.ServerConnector{ID: id, Connection: c, Via: via}
		}
		p.Egress = nil
	}
	connectors := map[string]domain.ServerConnector{}
	for _, c := range p.Connectors {
		if !domain.ValidID(c.ID) || c.ID == "rw-direct" || c.ID == "rw-reject" || connectors[c.ID].ID != "" {
			return p, fmt.Errorf("connector identity invalid, reserved or duplicated")
		}
		if c.BindAddressNoPort || c.ReuseAddress || c.NetworkNamespace != "" {
			if err := validateServerConnectorDial(c, p.Instance); err != nil {
				return p, fmt.Errorf("connector %s: %w", c.ID, err)
			}
		}
		connectors[c.ID] = c
	}
	balancers := map[string]domain.ServerBalancer{}
	for i, balancer := range p.Balancers {
		if !domain.ValidID(balancer.ID) || len(balancer.ID) > 53 || balancers[balancer.ID].ID != "" || balancer.Name == "" || balancer.Kind != "url-test" || len(balancer.ConnectorIDs) < 2 {
			return p, fmt.Errorf("balancers[%d]: invalid identity, kind or members", i)
		}
		strategy := balancer.Strategy
		if strategy == "" {
			strategy = "leastPing"
		}
		if IsXrayServerAdapter(p.Instance.AdapterID) {
			if strategy != "leastPing" && strategy != "leastLoad" {
				return p, fmt.Errorf("balancers[%d]: unsupported Xray strategy", i)
			}
		} else if balancer.Strategy != "" || balancer.XrayLeastLoad != nil {
			return p, fmt.Errorf("balancers[%d]: Xray balancing options are unsupported by this core", i)
		}
		if balancer.XrayLeastLoad != nil {
			if strategy != "leastLoad" {
				return p, fmt.Errorf("balancers[%d]: leastLoad settings require the leastLoad strategy", i)
			}
			if err := domain.ValidateXrayLeastLoadSettings(balancer.XrayLeastLoad); err != nil {
				return p, fmt.Errorf("balancers[%d]: %w", i, err)
			}
		}
		seen := map[string]bool{}
		for _, id := range balancer.ConnectorIDs {
			connector, ok := connectors[id]
			if !ok || seen[id] || connector.Connection.Protocol == "shadowtls" || connector.WireGuard != nil || connector.Tailscale != nil || connector.OpenVPN != nil || connector.OpenConnect != nil {
				return p, fmt.Errorf("balancers[%d]: members must be distinct supported proxy connectors", i)
			}
			seen[id] = true
		}
		if settings := balancer.XrayLeastLoad; settings != nil {
			for _, cost := range settings.Costs {
				re, err := regexp.Compile(cost.Match)
				if err != nil {
					return p, fmt.Errorf("balancers[%d]: invalid leastLoad cost selector", i)
				}
				matched := false
				for member := range seen {
					if cost.Regexp && re.MatchString(member) || !cost.Regexp && member == cost.Match {
						matched = true
					}
				}
				if !matched {
					return p, fmt.Errorf("balancers[%d]: leastLoad cost must match a group connector", i)
				}
			}
		}
		sourceIDs := map[string]bool{}
		for _, source := range balancer.Sources {
			if !domain.ValidID(source.SourceID) || !domain.ValidID(source.SnapshotID) || len(source.ConnectorIDs) == 0 {
				return p, fmt.Errorf("balancers[%d]: imported source identity or members are invalid", i)
			}
			if source.Filter != nil {
				if source.Filter.SourceID != "" || domain.ValidateFilter(*source.Filter) != nil {
					return p, fmt.Errorf("balancers[%d]: imported source filter is invalid", i)
				}
			}
			// Source IDs are scoped to their owner. Empty OwnerID remains the
			// legacy namespace and cannot alias an explicitly owned source.
			sourceIdentity := source.OwnerID + "\x00" + source.SourceID
			if sourceIDs[sourceIdentity] {
				return p, fmt.Errorf("balancers[%d]: imported source identity or members are invalid", i)
			}
			sourceIDs[sourceIdentity] = true
			for _, connectorID := range source.ConnectorIDs {
				if !seen[connectorID] {
					return p, fmt.Errorf("balancers[%d]: imported source connector is not a health-group member", i)
				}
			}
		}
		if IsSingBoxServerAdapter(p.Instance.AdapterID) && balancer.FallbackID != "" {
			return p, fmt.Errorf("balancers[%d]: this sing-box target cannot express an explicit fallback connector", i)
		}
		if balancer.FallbackID != "" && (connectors[balancer.FallbackID].ID == "" || connectors[balancer.FallbackID].Connection.Protocol == "shadowtls" || seen[balancer.FallbackID]) {
			return p, fmt.Errorf("balancers[%d]: fallback must be a separate existing connector", i)
		}
		if IsXrayServerAdapter(p.Instance.AdapterID) {
			for member := range seen {
				for id := range connectors {
					if strings.HasPrefix(id, member) && !seen[id] {
						return p, fmt.Errorf("balancers[%d]: Xray selector %q would also select connector %q", i, member, id)
					}
				}
			}
		}
		if balancer.ProbeURL != "" {
			probe, err := url.Parse(balancer.ProbeURL)
			if err != nil || probe.Scheme != "https" || probe.Host == "" || probe.User != nil || probe.Fragment != "" {
				return p, fmt.Errorf("balancers[%d]: probe URL must be HTTPS without user info or fragment", i)
			}
		}
		if balancer.IntervalSeconds != 0 && (balancer.IntervalSeconds < 10 || balancer.IntervalSeconds > 3600) || balancer.ToleranceMS < 0 || balancer.ToleranceMS > 2000 {
			return p, fmt.Errorf("balancers[%d]: invalid health-check interval or tolerance", i)
		}
		balancers[balancer.ID] = balancer
	}
	for _, balancer := range p.Balancers {
		if connectors[serverBalancerTag(balancer.ID)].ID != "" || balancers[balancer.ID].ID == "" {
			return p, fmt.Errorf("balancer tag is reserved or invalid")
		}
	}
	if IsXrayServerAdapter(p.Instance.AdapterID) && len(p.Balancers) > 0 {
		if err := validateXrayBalancerProbes(p.Balancers); err != nil {
			return p, err
		}
	}
	state := map[string]int{}
	var visit func(string) error
	visit = func(id string) error {
		if state[id] == 1 {
			return fmt.Errorf("connector cycle at %s", id)
		}
		if state[id] == 2 {
			return nil
		}
		c, ok := connectors[id]
		if !ok {
			return fmt.Errorf("connector reference missing")
		}
		state[id] = 1
		if c.Via != "" {
			if err := visit(c.Via); err != nil {
				return err
			}
		}
		state[id] = 2
		return nil
	}
	for _, c := range p.Connectors {
		if err := visit(c.ID); err != nil {
			return p, err
		}
	}
	if p.DefaultAction.Kind == "" {
		if !legacy && len(p.Connectors) > 0 {
			return p, fmt.Errorf("named connectors require an explicit default action")
		}
		p.DefaultAction = domain.ActionRef{Kind: "direct"}
		if legacy {
			p.DefaultAction = domain.ActionRef{Kind: "forward", Ref: p.Connectors[len(p.Connectors)-1].ID}
		}
	}
	action := func(a domain.ActionRef) error {
		switch a.Kind {
		case "forward":
			if connectors[a.Ref].ID == "" {
				return fmt.Errorf("forward action references missing connector")
			}
			if connectors[a.Ref].Connection.Protocol == "shadowtls" {
				return fmt.Errorf("ShadowTLS must be used as the upstream of a forwarding connector")
			}
		case "balancer":
			if balancers[a.Ref].ID == "" {
				return fmt.Errorf("balancer action references missing group")
			}
		case "direct", "reject":
			if a.Ref != "" {
				return fmt.Errorf("built-in action cannot have reference")
			}
		default:
			return fmt.Errorf("unsupported server action")
		}
		return nil
	}
	for _, principal := range p.Principals {
		if err := action(principal.Action); err != nil {
			return p, fmt.Errorf("principal action: %w", err)
		}
	}
	if err := action(p.DefaultAction); err != nil {
		return p, err
	}
	resources := map[string]bool{}
	for i, r := range p.Resources {
		if !domain.ValidID(r.ID) || resources[r.ID] {
			return p, fmt.Errorf("resources[%d]: invalid or duplicate identity", i)
		}
		resources[r.ID] = true
		if r.OwnerID != "" {
			return p, fmt.Errorf("resources[%d]: private client resources are not administrator server policy", i)
		}
		if r.DownloadVia != nil {
			return p, fmt.Errorf("resources[%d]: client rule-resource download routes are not valid in server policy", i)
		}
		if err := domain.ValidateRuleResource(r); err != nil {
			return p, fmt.Errorf("resources[%d]: %w", i, err)
		}
	}
	ids := map[string]bool{}
	for i, r := range p.Rules {
		if !domain.ValidID(r.ID) || ids[r.ID] {
			return p, fmt.Errorf("rules[%d]: invalid or duplicate rule identity", i)
		}
		ids[r.ID] = true
		if err := domain.ValidateMatch(r.Match, p.Resources); err != nil {
			return p, fmt.Errorf("rules[%d]: %w", i, err)
		}
		if containsMatchOperator(r.Match, "server-principal") {
			if len(p.Principals) == 0 {
				return p, fmt.Errorf("rules[%d]: server principal condition requires authenticated users", i)
			}
			if err := validateServerPrincipalMatch(p, r.Match); err != nil {
				return p, fmt.Errorf("rules[%d]: %w", i, err)
			}
		}
		if IsSingBoxServerAdapter(p.Instance.AdapterID) && containsMatchOperator(r.Match, "local-ip-cidr") {
			return p, fmt.Errorf("rules[%d]: RULE_SEMANTICS_UNSUPPORTED: local inbound IP matching is Xray-specific", i)
		}
		if IsSingBoxServerAdapter(p.Instance.AdapterID) && containsMatchOperator(r.Match, "vless-route") {
			return p, fmt.Errorf("rules[%d]: RULE_SEMANTICS_UNSUPPORTED: VLESS route matching is Xray-specific", i)
		}
		if IsSingBoxServerAdapter(p.Instance.AdapterID) && containsMatchOperator(r.Match, "http-header") {
			return p, fmt.Errorf("rules[%d]: RULE_SEMANTICS_UNSUPPORTED: HTTP header matching is not available in sing-box server routing", i)
		}
		if needsClientIngress(r.Match) {
			return p, fmt.Errorf("rules[%d]: client inbound tags cannot be used in server listener policy", i)
		}
		if !p.Listener.Sniff && needsProtocolRecognition(r.Match) {
			return p, fmt.Errorf("rules[%d]: application protocol matching requires listener sniffing", i)
		}
		if err := action(r.Action); err != nil {
			return p, fmt.Errorf("rules[%d]: %w", i, err)
		}
	}
	return p, nil
}

func validateServerPrincipalMatch(p domain.ServerProgram, match domain.MatchExpression) error {
	if match.Op == "server-principal" {
		for _, principal := range p.Principals {
			if principal.SubjectID == match.Value {
				return nil
			}
		}
		return fmt.Errorf("server principal condition references an account not attached to this listener")
	}
	for _, child := range match.Children {
		if err := validateServerPrincipalMatch(p, child); err != nil {
			return err
		}
	}
	return nil
}

func resolveServerPrincipalMatch(p domain.ServerProgram, match domain.MatchExpression) (domain.MatchExpression, error) {
	resolved := match
	if match.Op == "server-principal" {
		for _, principal := range p.Principals {
			if principal.SubjectID != match.Value {
				continue
			}
			resolved.Value = principal.SubjectID
			if domain.PrincipalUsesUsername(p.Listener.Connection.Protocol) {
				resolved.Value = principal.Credential.Username
			}
			return resolved, nil
		}
		return domain.MatchExpression{}, fmt.Errorf("server principal condition references an account not attached to this listener")
	}
	if len(match.Children) > 0 {
		resolved.Children = make([]domain.MatchExpression, len(match.Children))
		for i, child := range match.Children {
			var err error
			resolved.Children[i], err = resolveServerPrincipalMatch(p, child)
			if err != nil {
				return domain.MatchExpression{}, err
			}
		}
	}
	return resolved, nil
}
func containsMatchOperator(match domain.MatchExpression, op string) bool {
	if match.Op == op {
		return true
	}
	for _, child := range match.Children {
		if containsMatchOperator(child, op) {
			return true
		}
	}
	return false
}
func needsClientIngress(match domain.MatchExpression) bool {
	if match.Op == "inbound" {
		return true
	}
	for _, child := range match.Children {
		if needsClientIngress(child) {
			return true
		}
	}
	return false
}
func needsProtocolRecognition(match domain.MatchExpression) bool {
	if match.Op == "application-protocol" {
		return true
	}
	for _, child := range match.Children {
		if needsProtocolRecognition(child) {
			return true
		}
	}
	return false
}

func connectorNames(p domain.ServerProgram) map[string]string {
	out := map[string]string{}
	for _, c := range p.Connectors {
		out[c.ID] = c.ID
	}
	return out
}

func serverBalancerTag(id string) string { return "rw-balance-" + id }

func xrayServerAction(rule map[string]any, action domain.ActionRef, names map[string]string) {
	if action.Kind == "balancer" {
		rule["balancerTag"] = serverBalancerTag(action.Ref)
		return
	}
	rule["outboundTag"] = actionName(action, names, "rw-direct", "rw-reject")
}

func singBoxServerAction(rule map[string]any, action domain.ActionRef, names map[string]string) {
	if action.Kind == "balancer" {
		rule["action"] = "route"
		rule["outbound"] = serverBalancerTag(action.Ref)
		return
	}
	singboxAction(rule, action, names)
}

func singBoxServerOutbound(action domain.ActionRef, names map[string]string) string {
	if action.Kind == "balancer" {
		return serverBalancerTag(action.Ref)
	}
	return actionName(action, names, "rw-direct", "")
}

func validateXrayBalancerProbes(groups []domain.ServerBalancer) error {
	probeURL, interval := "", 0
	for _, group := range groups {
		if group.ToleranceMS != 0 {
			return fmt.Errorf("Xray url-test balancers do not support a latency tolerance")
		}
		currentURL := group.ProbeURL
		if currentURL == "" {
			currentURL = "https://www.gstatic.com/generate_204"
		}
		currentInterval := group.IntervalSeconds
		if currentInterval == 0 {
			currentInterval = 60
		}
		if probeURL != "" && currentURL != probeURL {
			return fmt.Errorf("Xray balancers must share one probe URL")
		}
		if interval != 0 && currentInterval != interval {
			return fmt.Errorf("Xray balancers must share one probe interval")
		}
		probeURL, interval = currentURL, currentInterval
	}
	return nil
}

func xrayServerBalancerStrategy(group domain.ServerBalancer) map[string]any {
	typeName := group.Strategy
	if typeName == "" {
		typeName = "leastPing"
	}
	strategy := map[string]any{"type": typeName}
	settings := group.XrayLeastLoad
	if typeName != "leastLoad" || settings == nil {
		return strategy
	}
	values := map[string]any{}
	if settings.Expected > 0 {
		values["expected"] = settings.Expected
	}
	if settings.MaxRTTMS > 0 {
		values["maxRTT"] = fmt.Sprintf("%dms", settings.MaxRTTMS)
	}
	if settings.FailureTolerance > 0 {
		values["tolerance"] = settings.FailureTolerance
	}
	if len(settings.BaselinesMS) > 0 {
		baselines := make([]string, 0, len(settings.BaselinesMS))
		for _, value := range settings.BaselinesMS {
			baselines = append(baselines, fmt.Sprintf("%dms", value))
		}
		values["baselines"] = baselines
	}
	if len(settings.Costs) > 0 {
		costs := make([]map[string]any, 0, len(settings.Costs))
		for _, cost := range settings.Costs {
			costs = append(costs, map[string]any{"match": cost.Match, "regexp": cost.Regexp, "value": cost.Value})
		}
		values["costs"] = costs
	}
	if len(values) > 0 {
		strategy["settings"] = values
	}
	return strategy
}

func xrayPolicyMatch(m domain.MatchExpression) (map[string]any, error) {
	switch m.Op {
	case "domain":
		return map[string]any{"domain": []string{"full:" + m.Value}}, nil
	case "domain-suffix":
		return map[string]any{"domain": []string{"domain:" + m.Value}}, nil
	case "domain-keyword":
		return map[string]any{"domain": []string{"keyword:" + m.Value}}, nil
	case "domain-regex":
		return map[string]any{"domain": []string{"regexp:" + m.Value}}, nil
	case "application-protocol":
		return map[string]any{"protocol": []string{m.Value}}, nil
	case "network":
		return map[string]any{"network": m.Value}, nil
	case "source-port":
		return map[string]any{"sourcePort": m.Value}, nil
	case "destination-port":
		return map[string]any{"port": m.Value}, nil
	case "source-ip-cidr":
		return map[string]any{"source": []string{m.Value}}, nil
	case "local-ip-cidr":
		return map[string]any{"localIP": []string{m.Value}}, nil
	case "vless-route":
		return map[string]any{"vlessRoute": m.Value}, nil
	case "server-principal":
		return map[string]any{"user": []string{m.Value}}, nil
	case "ip-cidr":
		return map[string]any{"ip": []string{m.Value}}, nil
	case "geoip":
		value := strings.TrimPrefix(m.Value, "!")
		encoded := "geoip:" + value
		if strings.HasPrefix(m.Value, "!") {
			encoded = "geoip:!" + value
		}
		return map[string]any{"ip": []string{encoded}}, nil
	case "geosite":
		return map[string]any{"domain": []string{"geosite:" + m.Value}}, nil
	case "ip-version":
		switch m.Value {
		case "4":
			return map[string]any{"ip": []string{"0.0.0.0/0"}}, nil
		case "6":
			return map[string]any{"ip": []string{"::/0"}}, nil
		default:
			return nil, fmt.Errorf("invalid destination IP version")
		}
	default:
		return nil, fmt.Errorf("XRAY_RULE_SEMANTICS_UNSUPPORTED: this match has no proven server mapping")
	}
}

// xrayPolicyMatches expands boolean conditions into adjacent Xray field rules.
// Xray's multi-value fields have OR semantics, so same-field AND conditions
// are normalized only when their exact intersection is representable.
func xrayPolicyMatches(m domain.MatchExpression) ([]map[string]any, error) {
	return xrayPolicyMatchesPolarity(m, false)
}

func xrayPolicyMatchesPolarity(m domain.MatchExpression, negate bool) ([]map[string]any, error) {
	const maxExpandedRules = 128
	switch m.Op {
	case "not":
		return xrayPolicyMatchesPolarity(m.Children[0], !negate)
	case "or", "and":
		if m.Op == "or" && !negate && len(m.Children) > 0 {
			allPrincipals := true
			users := make([]string, 0, len(m.Children))
			for _, child := range m.Children {
				if child.Op != "server-principal" {
					allPrincipals = false
					break
				}
				users = append(users, child.Value)
			}
			if allPrincipals {
				return []map[string]any{{"user": uniqueStrings(users)}}, nil
			}
		}
		joinAsOr := (m.Op == "or") != negate
		if joinAsOr {
			var out []map[string]any
			for _, child := range m.Children {
				branches, err := xrayPolicyMatchesPolarity(child, negate)
				if err != nil {
					return nil, err
				}
				if len(out)+len(branches) > maxExpandedRules {
					return nil, fmt.Errorf("XRAY_RULE_EXPANSION_LIMIT: boolean rule expands beyond %d field rules", maxExpandedRules)
				}
				out = append(out, branches...)
			}
			return out, nil
		}
		out := []map[string]any{{}}
		for _, child := range m.Children {
			constraints, err := xrayPolicyMatchesPolarity(child, negate)
			if err != nil {
				return nil, err
			}
			if len(out)*len(constraints) > maxExpandedRules {
				return nil, fmt.Errorf("XRAY_RULE_EXPANSION_LIMIT: boolean rule expands beyond %d field rules", maxExpandedRules)
			}
			combined := make([]map[string]any, 0, len(out)*len(constraints))
			for _, left := range out {
				for _, right := range constraints {
					merged := make(map[string]any, len(left)+len(right))
					for key, value := range left {
						merged[key] = value
					}
					for key, value := range right {
						if previous, exists := merged[key]; exists {
							leftValues, leftOK := previous.([]string)
							rightValues, rightOK := value.([]string)
							if key == "ip" && leftOK && rightOK {
								if intersection, supported := intersectXrayCIDRValues(leftValues, rightValues); supported {
									merged[key] = intersection
									continue
								}
								if allXrayInverseValues(leftValues) && allXrayInverseValues(rightValues) {
									merged[key] = append(leftValues, rightValues...)
									continue
								}
							}
							if leftOK && rightOK {
								intersection, supported := intersectXrayFieldValues(key, leftValues, rightValues)
								if supported {
									merged[key] = intersection
									continue
								}
							}
							leftScalar, leftScalarOK := previous.(string)
							rightScalar, rightScalarOK := value.(string)
							if leftScalarOK && rightScalarOK {
								switch key {
								case "port", "sourcePort":
									intersection, supported := intersectXrayServerPorts(leftScalar, rightScalar)
									if supported {
										merged[key] = intersection
										continue
									}
								case "network":
									if leftScalar == rightScalar {
										merged[key] = leftScalar
									} else {
										merged[key] = ""
									}
									continue
								case "vlessRoute":
									intersection, supported := intersectXrayVLESSRouteRanges(leftScalar, rightScalar)
									if supported {
										merged[key] = intersection
										continue
									}
								}
							}
							return nil, fmt.Errorf("XRAY_RULE_BOOLEAN_UNSUPPORTED: AND constraints on this field have no proven intersection mapping")
						}
						merged[key] = value
					}
					impossible := false
					for _, value := range merged {
						if values, ok := value.([]string); ok && len(values) == 0 {
							impossible = true
							break
						}
						if scalar, ok := value.(string); ok && scalar == "" {
							impossible = true
							break
						}
					}
					if !impossible {
						combined = append(combined, merged)
					}
				}
			}
			out = combined
		}
		return out, nil
	default:
		if negate {
			return xrayPolicyInverseMatch(m)
		}
		rule, err := xrayPolicyMatch(m)
		if err != nil {
			return nil, err
		}
		return []map[string]any{rule}, nil
	}
}

func intersectXrayVLESSRouteRanges(left, right string) (string, bool) {
	parse := func(value string) ([]xrayServerPortRange, bool) {
		ranges := make([]xrayServerPortRange, 0, strings.Count(value, ",")+1)
		for _, item := range strings.Split(value, ",") {
			lowText, highText, ranged := strings.Cut(item, "-")
			low, err := strconv.ParseUint(lowText, 10, 16)
			if err != nil {
				return nil, false
			}
			high := low
			if ranged {
				high, err = strconv.ParseUint(highText, 10, 16)
				if err != nil || high < low {
					return nil, false
				}
			}
			ranges = append(ranges, xrayServerPortRange{low: int(low), high: int(high)})
		}
		return ranges, true
	}
	leftRanges, ok := parse(left)
	if !ok {
		return "", false
	}
	rightRanges, ok := parse(right)
	if !ok {
		return "", false
	}
	intersections := make([]xrayServerPortRange, 0)
	for _, a := range leftRanges {
		for _, b := range rightRanges {
			low, high := max(a.low, b.low), min(a.high, b.high)
			if low <= high {
				intersections = append(intersections, xrayServerPortRange{low: low, high: high})
			}
		}
	}
	sort.Slice(intersections, func(i, j int) bool {
		if intersections[i].low == intersections[j].low {
			return intersections[i].high < intersections[j].high
		}
		return intersections[i].low < intersections[j].low
	})
	merged := make([]xrayServerPortRange, 0, len(intersections))
	for _, current := range intersections {
		if len(merged) == 0 || current.low > merged[len(merged)-1].high+1 {
			merged = append(merged, current)
			continue
		}
		if current.high > merged[len(merged)-1].high {
			merged[len(merged)-1].high = current.high
		}
	}
	values := make([]string, 0, len(merged))
	for _, current := range merged {
		if current.low == current.high {
			values = append(values, strconv.Itoa(current.low))
		} else {
			values = append(values, fmt.Sprintf("%d-%d", current.low, current.high))
		}
	}
	return strings.Join(values, ","), true
}

func intersectXrayFieldValues(field string, left, right []string) ([]string, bool) {
	if equalStringSets(left, right) {
		return append([]string(nil), left...), true
	}
	switch field {
	case "domain":
		result := []string{}
		for _, a := range left {
			for _, b := range right {
				value, overlaps, supported := intersectXrayDomainSelector(a, b)
				if !supported {
					return nil, false
				}
				if overlaps {
					result = append(result, value)
				}
			}
		}
		return uniqueStrings(result), true
	case "ip":
		// Xray may try multiple DNS answers for one host. Two CIDR
		// predicates can therefore match different answers; only a set
		// containment lets us reduce the conjunction without changing that.
		if xrayServerPrefixSetCovered(left, right) {
			return append([]string(nil), left...), true
		}
		if xrayServerPrefixSetCovered(right, left) {
			return append([]string(nil), right...), true
		}
		return nil, false
	case "source", "localIP":
		result := []string{}
		for _, a := range left {
			pa, err := netip.ParsePrefix(a)
			if err != nil {
				return nil, false
			}
			pa = pa.Masked()
			for _, b := range right {
				pb, err := netip.ParsePrefix(b)
				if err != nil {
					return nil, false
				}
				pb = pb.Masked()
				if pa.Contains(pb.Addr()) {
					result = append(result, pb.String())
				} else if pb.Contains(pa.Addr()) {
					result = append(result, pa.String())
				}
			}
		}
		return uniqueStrings(result), true
	case "protocol", "user":
		result := []string{}
		for _, a := range left {
			for _, b := range right {
				if a == b {
					result = append(result, a)
				}
			}
		}
		return uniqueStrings(result), true
	default:
		return nil, false
	}
}

type xrayServerPortRange struct{ low, high int }

func intersectXrayServerPorts(left, right string) (string, bool) {
	leftRanges, leftOK := parseXrayServerPorts(left)
	rightRanges, rightOK := parseXrayServerPorts(right)
	if !leftOK || !rightOK {
		return "", false
	}
	intersections := []xrayServerPortRange{}
	for _, a := range leftRanges {
		for _, b := range rightRanges {
			low, high := max(a.low, b.low), min(a.high, b.high)
			if low <= high {
				intersections = append(intersections, xrayServerPortRange{low: low, high: high})
			}
		}
	}
	sort.Slice(intersections, func(i, j int) bool {
		if intersections[i].low != intersections[j].low {
			return intersections[i].low < intersections[j].low
		}
		return intersections[i].high < intersections[j].high
	})
	merged := make([]xrayServerPortRange, 0, len(intersections))
	for _, current := range intersections {
		if len(merged) == 0 || current.low > merged[len(merged)-1].high+1 {
			merged = append(merged, current)
			continue
		}
		if current.high > merged[len(merged)-1].high {
			merged[len(merged)-1].high = current.high
		}
	}
	parts := make([]string, 0, len(merged))
	for _, current := range merged {
		if current.low == current.high {
			parts = append(parts, strconv.Itoa(current.low))
		} else {
			parts = append(parts, strconv.Itoa(current.low)+"-"+strconv.Itoa(current.high))
		}
	}
	return strings.Join(parts, ","), true
}

func parseXrayServerPorts(value string) ([]xrayServerPortRange, bool) {
	result := []xrayServerPortRange{}
	for _, part := range strings.Split(value, ",") {
		first, last, ranged := strings.Cut(part, "-")
		low, err := strconv.Atoi(first)
		if err != nil {
			return nil, false
		}
		high := low
		if ranged {
			high, err = strconv.Atoi(last)
			if err != nil {
				return nil, false
			}
		}
		if low < 1 || high > 65535 || low > high {
			return nil, false
		}
		result = append(result, xrayServerPortRange{low: low, high: high})
	}
	if len(result) == 0 {
		return nil, false
	}
	return result, true
}

func complementXrayServerPorts(value string) (string, bool) {
	ranges, ok := parseXrayServerPorts(value)
	if !ok {
		return "", false
	}
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].low != ranges[j].low {
			return ranges[i].low < ranges[j].low
		}
		return ranges[i].high < ranges[j].high
	})
	merged := make([]xrayServerPortRange, 0, len(ranges))
	for _, current := range ranges {
		if len(merged) == 0 || current.low > merged[len(merged)-1].high+1 {
			merged = append(merged, current)
			continue
		}
		if current.high > merged[len(merged)-1].high {
			merged[len(merged)-1].high = current.high
		}
	}
	complement := make([]xrayServerPortRange, 0, len(merged)+1)
	next := 1
	for _, current := range merged {
		if next < current.low {
			complement = append(complement, xrayServerPortRange{low: next, high: current.low - 1})
		}
		next = current.high + 1
	}
	if next <= 65535 {
		complement = append(complement, xrayServerPortRange{low: next, high: 65535})
	}
	parts := make([]string, 0, len(complement))
	for _, current := range complement {
		if current.low == current.high {
			parts = append(parts, strconv.Itoa(current.low))
		} else {
			parts = append(parts, strconv.Itoa(current.low)+"-"+strconv.Itoa(current.high))
		}
	}
	return strings.Join(parts, ","), true
}

func intersectXrayDomainSelector(a, b string) (string, bool, bool) {
	if a == b {
		return a, true, true
	}
	kindA, valueA, okA := strings.Cut(a, ":")
	kindB, valueB, okB := strings.Cut(b, ":")
	if !okA || !okB {
		return "", false, false
	}
	valueA, valueB = strings.ToLower(valueA), strings.ToLower(valueB)
	if kindA == "full" && kindB == "domain" {
		return a, domainSuffixContains(valueB, valueA), true
	}
	if kindA == "domain" && kindB == "full" {
		return b, domainSuffixContains(valueA, valueB), true
	}
	if kindA == "domain" && kindB == "domain" {
		switch {
		case domainSuffixContains(valueA, valueB):
			return b, true, true
		case domainSuffixContains(valueB, valueA):
			return a, true, true
		default:
			return "", false, true
		}
	}
	// GeoSite categories may overlap in data-dependent ways. Only exact
	// equality above is safe; all other selector combinations must be rejected.
	return "", false, false
}

func domainSuffixContains(suffix, host string) bool {
	return host == suffix || strings.HasSuffix(host, "."+suffix)
}

func xrayServerPrefixSetCovered(innerValues, outerValues []string) bool {
	inner, outer := make([]netip.Prefix, 0, len(innerValues)), make([]netip.Prefix, 0, len(outerValues))
	for _, value := range innerValues {
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return false
		}
		inner = append(inner, prefix.Masked())
	}
	for _, value := range outerValues {
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return false

		}
		outer = append(outer, prefix.Masked())
	}
	for _, prefix := range inner {
		covered := false
		for _, parent := range outer {
			if parent.Bits() <= prefix.Bits() && parent.Contains(prefix.Addr()) {
				covered = true
				break
			}
		}
		if !covered {
			return false
		}
	}
	return true
}

func equalStringSets(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	counts := make(map[string]int, len(a))
	for _, value := range a {
		counts[value]++
	}
	for _, value := range b {
		counts[value]--
	}
	for _, count := range counts {
		if count != 0 {
			return false
		}
	}
	return true
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}

func allXrayInverseValues(values []string) bool {
	if len(values) == 0 {
		return false
	}
	for _, value := range values {
		if !strings.HasPrefix(value, "!") {
			return false
		}
	}
	return true
}

func xrayPolicyInverseMatch(m domain.MatchExpression) ([]map[string]any, error) {
	switch m.Op {
	case "network":
		if m.Value == "tcp" {
			return []map[string]any{{"network": "udp"}}, nil
		}
		if m.Value == "udp" {
			return []map[string]any{{"network": "tcp"}}, nil
		}
	case "ip-version":
		if m.Value == "4" {
			return []map[string]any{{"ip": []string{"::/0"}}}, nil
		}
		if m.Value == "6" {
			return []map[string]any{{"ip": []string{"0.0.0.0/0"}}}, nil
		}
	case "ip-cidr":
		prefixes, err := inverseXrayCIDR(m.Value)
		if err != nil || len(prefixes) == 0 {
			if err != nil {
				return nil, err
			}
			return nil, nil
		}
		return []map[string]any{{"ip": prefixes}}, nil
	case "source-ip-cidr":
		prefixes, err := inverseXrayCIDR(m.Value)
		if err != nil || len(prefixes) == 0 {
			if err != nil {
				return nil, err
			}
			return nil, nil
		}
		return []map[string]any{{"source": prefixes}}, nil
	case "destination-port", "source-port":
		complement, ok := complementXrayServerPorts(m.Value)
		if !ok {
			return nil, fmt.Errorf("XRAY_RULE_BOOLEAN_UNSUPPORTED: NOT %s requires a valid port list", m.Op)
		}
		if complement == "" {
			return nil, nil
		}
		field := "port"
		if m.Op == "source-port" {
			field = "sourcePort"
		}
		return []map[string]any{{field: complement}}, nil
	case "geoip":
		value := strings.TrimPrefix(m.Value, "!")
		encoded := "geoip:" + value
		if !strings.HasPrefix(m.Value, "!") {
			encoded = "geoip:!" + value
		}
		return []map[string]any{{"ip": []string{encoded}}}, nil
	}
	return nil, fmt.Errorf("XRAY_RULE_BOOLEAN_UNSUPPORTED: NOT is supported only for source/target CIDR, ports, IP version, network and GeoIP conditions")
}

func inverseXrayCIDR(value string) ([]string, error) {
	prefix, err := netip.ParsePrefix(value)
	if err != nil {
		return nil, fmt.Errorf("XRAY_RULE_BOOLEAN_UNSUPPORTED: NOT CIDR requires a valid prefix")
	}
	prefix = prefix.Masked()
	result := make([]string, 0, prefix.Bits())
	for bit := prefix.Bits(); bit > 0; bit-- {
		if prefix.Addr().Is4() {
			v4 := prefix.Addr().As4()
			v4[(bit-1)/8] ^= 1 << (7 - uint((bit-1)%8))
			result = append(result, netip.PrefixFrom(netip.AddrFrom4(v4), bit).Masked().String())
			continue
		}
		v6 := prefix.Addr().As16()
		v6[(bit-1)/8] ^= 1 << (7 - uint((bit-1)%8))
		result = append(result, netip.PrefixFrom(netip.AddrFrom16(v6), bit).Masked().String())
	}
	if prefix.Addr().Is4() {
		result = append(result, netip.PrefixFrom(netip.IPv6Unspecified(), 0).String())
	} else {
		result = append(result, netip.PrefixFrom(netip.IPv4Unspecified(), 0).String())
	}
	return result, nil
}

func intersectXrayCIDRValues(left, right []string) ([]string, bool) {
	leftPrefixes := make([]netip.Prefix, len(left))
	rightPrefixes := make([]netip.Prefix, len(right))
	for i, value := range left {
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return nil, false
		}
		leftPrefixes[i] = prefix.Masked()
	}
	for i, value := range right {
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return nil, false
		}
		rightPrefixes[i] = prefix.Masked()
	}
	intersections := make([]netip.Prefix, 0)
	for _, a := range leftPrefixes {
		for _, b := range rightPrefixes {
			if a.Addr().Is4() != b.Addr().Is4() {
				continue
			}
			switch {
			case a.Bits() <= b.Bits() && a.Contains(b.Addr()):
				intersections = append(intersections, b)
			case b.Bits() <= a.Bits() && b.Contains(a.Addr()):
				intersections = append(intersections, a)
			}
		}
	}
	intersections = normalizeXrayCIDRPrefixes(intersections)
	result := make([]string, len(intersections))
	for i, prefix := range intersections {
		result[i] = prefix.String()
	}
	return result, true
}

func normalizeXrayCIDRPrefixes(prefixes []netip.Prefix) []netip.Prefix {
	sort.Slice(prefixes, func(i, j int) bool {
		if cmp := prefixes[i].Addr().Compare(prefixes[j].Addr()); cmp != 0 {
			return cmp < 0
		}
		return prefixes[i].Bits() < prefixes[j].Bits()
	})
	result := make([]netip.Prefix, 0, len(prefixes))
	for _, candidate := range prefixes {
		covered := false
		for _, existing := range result {
			if existing.Addr().Is4() == candidate.Addr().Is4() && existing.Bits() <= candidate.Bits() && existing.Contains(candidate.Addr()) {
				covered = true
				break
			}
		}
		if !covered {
			result = append(result, candidate)
		}
	}
	return result
}

func singboxRuleSets(resources []domain.RuleResource) ([]any, bool, error) {
	sets := []any{}
	remote := false
	for i, r := range resources {
		if r.Format != "sing-box-source" && r.Format != "srs" {
			return nil, false, fmt.Errorf("RULE_FORMAT_UNSUPPORTED: resources[%d] requires sing-box source or SRS file", i)
		}
		if r.FormatVersion < 1 || r.FormatVersion > 5 {
			return nil, false, fmt.Errorf("RULE_FORMAT_VERSION_UNSUPPORTED: resources[%d]", i)
		}
		format := "source"
		if r.Format == "srs" {
			format = "binary"
		}
		set := map[string]any{"type": r.Location, "tag": r.ID, "format": format}
		if r.Location == "local" {
			set["path"] = r.Path
		} else {
			remote = true
			set["url"] = r.URL
			set["update_interval"] = fmt.Sprintf("%ds", r.IntervalSeconds)
			set["http_client"] = map[string]any{"engine": "go", "detour": "rw-direct"}
		}
		sets = append(sets, set)
	}
	return sets, remote, nil
}

// Hysteria2 remains direct-only. A terminal AnyTLS connector may dial through
// one direct SOCKS5/Trojan relay, or two ordinary TLS Trojan relays. Do not infer
// arbitrary-depth or reverse-direction support from the engine dialer API.
func validateDirectTLSConnectors(p domain.ServerProgram) error {
	for _, c := range p.Egress {
		if (c.Protocol == "hysteria2" || c.Protocol == "anytls" || c.Protocol == "tuic") && len(p.Egress) > 1 {
			return fmt.Errorf("%s_DETOUR_UNSUPPORTED: use supported named connectors", strings.ToUpper(c.Protocol))
		}
	}
	byID := map[string]domain.ServerConnector{}
	for _, c := range p.Connectors {
		byID[c.ID] = c
	}
	for _, c := range p.Connectors {
		if c.Via == "" {
			continue
		}
		upstream := byID[c.Via]
		if c.Connection.Protocol == "tuic" || upstream.Connection.Protocol == "tuic" {
			return fmt.Errorf("TUIC_DETOUR_UNSUPPORTED: TUIC must connect directly")
		}
		if c.Connection.Protocol == "hysteria2" || upstream.Connection.Protocol == "hysteria2" {
			return fmt.Errorf("HYSTERIA2_DETOUR_UNSUPPORTED: Hysteria2 must connect directly")
		}
		if upstream.Connection.Protocol == "anytls" {
			return fmt.Errorf("ANYTLS_DETOUR_UNSUPPORTED: AnyTLS cannot be an upstream relay")
		}
		if c.Connection.Protocol == "anytls" {
			allowed := supportedAnyTLSRelay(upstream.Connection)
			if upstream.Via != "" {
				first := byID[upstream.Via]
				allowed = allowed && upstream.Connection.Protocol == "trojan" && first.Connection.Protocol == "trojan" && supportedAnyTLSRelay(first.Connection) && first.Via == ""
			}
			if !allowed {
				return fmt.Errorf("ANYTLS_DETOUR_UNSUPPORTED: use one SOCKS5/VLESS/Trojan relay or two ordinary TLS Trojan relays")
			}
		}
	}
	return nil
}

func supportedAnyTLSRelay(c domain.Connection) bool {
	if c.Protocol == "socks" {
		return true
	}
	protocolOK := c.Protocol == "trojan" || (c.Protocol == "vless" && c.Flow == "" && c.PacketEncoding == "")
	return protocolOK && c.TLS != nil && c.TLS.Enabled && c.TLS.Reality == nil && c.TLS.Fingerprint == "" && (c.Transport == nil || c.Transport.Type == "tcp")
}
