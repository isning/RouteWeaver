package render

import (
	"strings"

	"routeweaver/internal/domain"
)

type dnsPipelineStep struct {
	Category string // "direct", "reject", "proxy"
	Field    string // "rule_set", "domain", "domain_suffix"
	Values   []string
}

type splitDNSPlan struct {
	Active             bool
	DomesticResolverID string
	ProxyDetourTag     string
	CNIPResourceID     string
	IPResources        map[string]bool
	DirectRuleSets     []string
	RejectRuleSets     []string
	ProxyRuleSets      []string
	DirectDomains      []string
	DirectSuffixes     []string
	ProxyDomains       []string
	ProxySuffixes      []string
	Steps              []dnsPipelineStep
}

func resolveProfileActionCategory(p domain.ClientProfileIR, groupsByID map[string]domain.PolicyGroup, action domain.ActionRef, visited map[string]bool) string {
	switch action.Kind {
	case "direct":
		return "direct"
	case "reject":
		return "reject"
	case "endpoint":
		return "proxy"
	case "group":
		if visited[action.Ref] {
			return ""
		}
		g, ok := groupsByID[action.Ref]
		if !ok {
			return ""
		}
		visited[action.Ref] = true
		defer delete(visited, action.Ref)
		resolved := domain.ResolveGroupMembers(g, p.Endpoints)
		if len(resolved) == 0 {
			return ""
		}
		return resolveProfileActionCategory(p, groupsByID, resolved[0], visited)
	default:
		return ""
	}
}

func deriveSplitDNSPlan(p domain.ClientProfileIR, names map[string]string, directBuiltin string) splitDNSPlan {
	var plan splitDNSPlan
	if p.Runtime.DNS == nil {
		return plan
	}

	resolverExists := map[string]bool{}
	for _, s := range p.Runtime.DNS.Servers {
		if s.ID != "" {
			resolverExists[s.ID] = true
		}
	}

	domesticID := p.Runtime.DNS.Direct
	if domesticID == "" && p.Runtime.DNS.Bootstrap != "" && p.Runtime.DNS.Bootstrap != p.Runtime.DNS.Final {
		domesticID = p.Runtime.DNS.Bootstrap
	}
	if domesticID != "" && resolverExists[domesticID] {
		plan.DomesticResolverID = domesticID
		plan.Active = domesticID != p.Runtime.DNS.Final
	}

	groupsByID := make(map[string]domain.PolicyGroup, len(p.Groups))
	for _, g := range p.Groups {
		groupsByID[g.ID] = g
	}
	actionCategory := func(a domain.ActionRef) string {
		return resolveProfileActionCategory(p, groupsByID, a, map[string]bool{})
	}

	if p.Runtime.DNS.RespectRules && p.Runtime.DNS.Bootstrap != "" && resolverExists[p.Runtime.DNS.Bootstrap] {
		var detour string
		if _, hasProxyGroup := groupsByID["proxy"]; hasProxyGroup && actionCategory(domain.ActionRef{Kind: "group", Ref: "proxy"}) == "proxy" {
			detour = names["proxy"]
		} else if actionCategory(p.DefaultAction) == "proxy" {
			detour = actionName(p.DefaultAction, names, directBuiltin, "")
		} else {
			for _, g := range p.Groups {
				if actionCategory(domain.ActionRef{Kind: "group", Ref: g.ID}) == "proxy" {
					detour = names[g.ID]
					break
				}
			}
			if detour == "" {
				for _, e := range p.Endpoints {
					if e.Connection.Protocol != "wireguard" && e.Connection.Protocol != "openvpn" {
						detour = names[e.ID]
						break
					}
				}
			}
		}
		if detour != "" && detour != directBuiltin {
			plan.ProxyDetourTag = detour
		}
	}

	noResolveRefs := map[string]bool{}
	for _, r := range p.Rules {
		if r.NoResolve && r.Match.Op == "resource" {
			noResolveRefs[r.Match.Value] = true
		}
	}

	domainResources := map[string]bool{}
	plan.IPResources = map[string]bool{}
	for _, res := range p.Resources {
		hasDomainFmt := false
		hasIPFmt := false
		hasNonClassicalFmt := false
		hasGeoIPURL := false
		hasCNGeoIPURL := false
		for _, f := range res.Formats {
			switch f.Behavior {
			case "domain":
				hasDomainFmt = true
				hasNonClassicalFmt = true
			case "ipcidr":
				hasIPFmt = true
				hasNonClassicalFmt = true
			case "classical":
			default:
				hasNonClassicalFmt = true
			}
			uLower := strings.ToLower(f.URL)
			if strings.Contains(uLower, "/geoip/") {
				hasGeoIPURL = true
			}
			if strings.HasSuffix(uLower, "/geoip/cn.mrs") || strings.HasSuffix(uLower, "/geoip/cn.srs") || strings.HasSuffix(uLower, "/geoip/classical/cn.list") {
				hasCNGeoIPURL = true
			}
		}
		isIP := hasIPFmt || (!hasDomainFmt && (noResolveRefs[res.ID] || strings.HasSuffix(res.ID, "-ip") || hasGeoIPURL))
		isDomain := hasDomainFmt || (!isIP && hasNonClassicalFmt)
		if isIP {
			plan.IPResources[res.ID] = true
		}
		if isDomain {
			domainResources[res.ID] = true
		}
		if isIP && plan.CNIPResourceID == "" && (res.ID == "cn-ip" || strings.HasSuffix(res.ID, "-cn-ip") || hasCNGeoIPURL) {
			plan.CNIPResourceID = res.ID
		}
	}

	if !plan.Active && p.Runtime.DNS.Mode != "fake-ip" {
		return plan
	}

	appendStep := func(cat, field, val string) {
		if n := len(plan.Steps); n > 0 && plan.Steps[n-1].Category == cat && plan.Steps[n-1].Field == field {
			plan.Steps[n-1].Values = append(plan.Steps[n-1].Values, val)
			return
		}
		plan.Steps = append(plan.Steps, dnsPipelineStep{
			Category: cat,
			Field:    field,
			Values:   []string{val},
		})
	}

	seenRes := map[string]bool{}
	seenDom := map[string]bool{}
	seenSuf := map[string]bool{}

	for _, r := range p.Rules {
		cat := actionCategory(r.Action)
		if cat == "" {
			continue
		}
		switch r.Match.Op {
		case "resource":
			id := r.Match.Value
			if !domainResources[id] || seenRes[id] {
				continue
			}
			seenRes[id] = true
			switch cat {
			case "direct":
				plan.DirectRuleSets = append(plan.DirectRuleSets, id)
			case "reject":
				plan.RejectRuleSets = append(plan.RejectRuleSets, id)
			case "proxy":
				plan.ProxyRuleSets = append(plan.ProxyRuleSets, id)
			}
			appendStep(cat, "rule_set", id)
		case "domain":
			d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(r.Match.Value), "."))
			if d == "" || seenDom[d] {
				continue
			}
			seenDom[d] = true
			switch cat {
			case "direct":
				plan.DirectDomains = append(plan.DirectDomains, d)
			case "proxy":
				plan.ProxyDomains = append(plan.ProxyDomains, d)
			}
			appendStep(cat, "domain", d)
		case "domain-suffix":
			s := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(r.Match.Value), "."), "."))
			if s == "" || seenSuf[s] {
				continue
			}
			seenSuf[s] = true
			switch cat {
			case "direct":
				plan.DirectSuffixes = append(plan.DirectSuffixes, s)
			case "proxy":
				plan.ProxySuffixes = append(plan.ProxySuffixes, s)
			}
			appendStep(cat, "domain_suffix", s)
		}
	}
	return plan
}

func parseFakeIPFilterLiterals(filters []string) (domains []string, suffixes []string) {
	seenDom := map[string]bool{}
	seenSuf := map[string]bool{}
	for _, raw := range filters {
		item := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
		if item == "" || strings.Contains(item, ":") {
			continue
		}
		if strings.HasPrefix(item, "+.") || strings.HasPrefix(item, ".") {
			suf := strings.TrimPrefix(strings.TrimPrefix(item, "+."), ".")
			if suf != "" && !strings.ContainsAny(suf, "*+") && !seenSuf[suf] {
				seenSuf[suf] = true
				suffixes = append(suffixes, suf)
			}
			continue
		}
		if strings.HasPrefix(item, "*.") {
			suf := strings.TrimPrefix(item, "*.")
			if suf != "" && !strings.ContainsAny(suf, "*+") {
				dotSuf := "." + suf
				if !seenSuf[dotSuf] {
					seenSuf[dotSuf] = true
					suffixes = append(suffixes, dotSuf)
				}
			}
			continue
		}
		if !strings.ContainsAny(item, "*+") && !seenDom[item] {
			seenDom[item] = true
			domains = append(domains, item)
		}
	}
	return domains, suffixes
}
