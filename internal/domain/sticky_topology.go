package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var defaultLandingIncludeIn = []string{
	"proxy",
	"ai",
	"openai",
	"gemini",
	"claude",
	"copilot",
	"perplexity",
	"grok",
	"ms-copilot",
}

var landingProtocolTokens = map[string]bool{
	"vless":       true,
	"vmess":       true,
	"trojan":      true,
	"shadowsocks": true,
	"ss":          true,
	"ssr":         true,
	"hysteria2":   true,
	"hysteria":    true,
	"hy2":         true,
	"hy":          true,
	"anytls":      true,
	"tuic":        true,
	"naive":       true,
	"snell":       true,
	"masque":      true,
	"wireguard":   true,
	"wg":          true,
	"openvpn":     true,
	"socks5":      true,
	"socks4a":     true,
	"socks4":      true,
	"socks":       true,
	"https":       true,
	"http":        true,
	"reality":     true,
	"xtls":        true,
	"tls":         true,
	"utls":        true,
	"ech":         true,
	"ws":          true,
	"wss":         true,
	"grpc":        true,
	"xhttp":       true,
	"splithttp":   true,
	"httpupgrade": true,
	"quic":        true,
	"h3":          true,
	"h2":          true,
	"kcp":         true,
	"mkcp":        true,
	"tcp":         true,
	"udp":         true,
	"obfs":        true,
}

func ValidateStickyOptions(opts *StickyOptions) error {
	if opts == nil {
		return nil
	}
	switch opts.RegionMode {
	case "", "sticky", "url-test":
	default:
		return fmt.Errorf("stickyOptions.regionMode: unsupported mode %q", opts.RegionMode)
	}
	seen := make(map[string]bool, len(opts.LandingIncludeIn))
	for i, id := range opts.LandingIncludeIn {
		if !ValidID(id) || seen[id] {
			return fmt.Errorf("stickyOptions.landingIncludeIn[%d]: invalid or duplicate group identity %q", i, id)
		}
		seen[id] = true
	}
	return nil
}

func isRegionalIndicator(r rune) bool {
	return r >= 0x1F1E6 && r <= 0x1F1FF
}

func splitLeadingFlagEmoji(s string) (flag string, rest string) {
	trimmed := strings.TrimSpace(s)
	r1, w1 := utf8.DecodeRuneInString(trimmed)
	if !isRegionalIndicator(r1) {
		return "", trimmed
	}
	r2, w2 := utf8.DecodeRuneInString(trimmed[w1:])
	if !isRegionalIndicator(r2) {
		return "", trimmed
	}
	return trimmed[:w1+w2], strings.TrimSpace(trimmed[w1+w2:])
}

func hasSubstantiveLabelRune(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// ExtractLandingHostStem extracts the landing host stem from an endpoint display
// name (taking the final hop after "->"/"→" and stripping trailing bracketed
// ingress tags and transport/protocol tokens). stripped reports whether at least
// one protocol or bracket suffix was removed.
func ExtractLandingHostStem(name string) (stem string, stripped bool) {
	s := strings.TrimSpace(name)
	if s == "" {
		return "", false
	}
	for _, arrow := range []string{"->", "→", "⇒"} {
		if idx := strings.LastIndex(s, arrow); idx >= 0 {
			candidate := strings.TrimSpace(s[idx+len(arrow):])
			if hasSubstantiveLabelRune(candidate) {
				s = candidate
			}
		}
	}
	changed := true
	for changed {
		changed = false
		s = strings.TrimSpace(s)
		for _, pair := range [][2]string{{"[", "]"}, {"(", ")"}, {"【", "】"}, {"（", "）"}} {
			if strings.HasSuffix(s, pair[1]) {
				if open := strings.LastIndex(s, pair[0]); open > 0 {
					cand := strings.TrimRight(strings.TrimSpace(s[:open]), "-_|/· ")
					if hasSubstantiveLabelRune(cand) {
						s = cand
						stripped = true
						changed = true
						break
					}
				}
			}
		}
		if changed {
			continue
		}
		if sep := strings.LastIndexAny(s, " \t-_|/"); sep > 0 {
			lastTok := strings.ToLower(strings.TrimSpace(s[sep+1:]))
			if landingProtocolTokens[lastTok] {
				cand := strings.TrimRight(strings.TrimSpace(s[:sep]), "-_|/· ")
				if hasSubstantiveLabelRune(cand) {
					s = cand
					stripped = true
					changed = true
				}
			}
		}
	}
	return s, stripped
}

func normalizeLandingKey(stem string) string {
	_, rest := splitLeadingFlagEmoji(stem)
	if rest == "" {
		rest = stem
	}
	fields := strings.Fields(strings.ToLower(rest))
	return strings.Join(fields, " ")
}

func landingHostGroupID(normKey string, occupied map[string]bool) string {
	var b strings.Builder
	b.WriteString("host-")
	lastDash := true
	asciiSlugLen := 0
	for _, r := range normKey {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
			asciiSlugLen++
		default:
			if !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	id := strings.TrimRight(b.String(), "-")
	if asciiSlugLen < 2 || len(id) > 56 || !ValidID(id) {
		sum := sha256.Sum256([]byte(normKey))
		id = "host-" + hex.EncodeToString(sum[:6])
	}
	base := id
	for suffix := 2; occupied[id]; suffix++ {
		id = fmt.Sprintf("%s-%d", base, suffix)
	}
	return id
}

func isRegionalPolicyGroup(g PolicyGroup) bool {
	return strings.HasPrefix(g.ID, "reg-") || strings.HasPrefix(g.Name, "地区 · ")
}

// ExpandStickyGroups materializes declarative StickyOptions into concrete
// per-landing-host url-test groups and regional fallback/url-test groups.
// It is pure and idempotent: when p.StickyOptions == nil, p is returned as-is.
func ExpandStickyGroups(p ClientProfileIR) ClientProfileIR {
	if p.StickyOptions == nil {
		return p
	}
	opts := *p.StickyOptions
	out := p
	out.StickyOptions = nil
	out.Groups = make([]PolicyGroup, len(p.Groups))
	for i := range p.Groups {
		g := p.Groups[i]
		if g.Members != nil {
			g.Members = slices.Clone(g.Members)
		}
		if g.Dynamic != nil {
			dyn := *g.Dynamic
			dyn.Tags = slices.Clone(g.Dynamic.Tags)
			g.Dynamic = &dyn
		}
		out.Groups[i] = g
	}

	occupiedIDs := make(map[string]bool, len(out.Groups)+len(out.Endpoints))
	occupiedNames := make(map[string]bool, len(out.Groups))
	for _, e := range out.Endpoints {
		occupiedIDs[e.ID] = true
	}
	for _, g := range out.Groups {
		occupiedIDs[g.ID] = true
		occupiedNames[g.Name] = true
	}

	endpointsByID := make(map[string]ClientEndpoint, len(out.Endpoints))
	for _, e := range out.Endpoints {
		endpointsByID[e.ID] = e
	}

	type landingCluster struct {
		normKey          string
		displayStem      string
		endpoints        []string
		anyPlatformEntry bool
		anyStripped      bool
		groupID          string
	}

	var allLandingRefs []ActionRef
	var allLandingGroups []PolicyGroup
	globalLandingByNorm := map[string]string{} // normKey -> synthesized groupID
	lastRegionalIdx := -1

	for i := range out.Groups {
		g := &out.Groups[i]
		if !isRegionalPolicyGroup(*g) {
			continue
		}
		lastRegionalIdx = i

		switch opts.RegionMode {
		case "sticky":
			g.Kind = "fallback"
			g.ToleranceMS = 0
			if g.TestURL == "" {
				g.TestURL = "https://www.gstatic.com/generate_204"
			}
			if g.IntervalSeconds <= 0 {
				g.IntervalSeconds = 300
			}
		case "url-test":
			g.Kind = "url-test"
			if g.ToleranceMS <= 0 {
				g.ToleranceMS = 50
			}
			if g.TestURL == "" {
				g.TestURL = "https://www.gstatic.com/generate_204"
			}
			if g.IntervalSeconds <= 0 {
				g.IntervalSeconds = 300
			}
		}

		if !opts.LandingGroups || len(out.Endpoints) == 0 {
			continue
		}

		resolved := ResolveGroupMembers(*g, out.Endpoints)
		if len(resolved) == 0 {
			continue
		}

		var fixedNonEndpoints []ActionRef
		var regionEndpointIDs []string
		for _, m := range resolved {
			if m.Kind == "endpoint" {
				if _, ok := endpointsByID[m.Ref]; ok {
					regionEndpointIDs = append(regionEndpointIDs, m.Ref)
				}
			} else {
				fixedNonEndpoints = append(fixedNonEndpoints, m)
			}
		}
		if len(regionEndpointIDs) == 0 {
			continue
		}

		clustersByNorm := map[string]*landingCluster{}
		var clusterOrder []*landingCluster
		epToNorm := make(map[string]string, len(regionEndpointIDs))

		for _, epID := range regionEndpointIDs {
			ep := endpointsByID[epID]
			stem, stripped := ExtractLandingHostStem(ep.Name)
			norm := normalizeLandingKey(stem)
			if norm == "" {
				continue
			}
			epToNorm[epID] = norm
			cl, exists := clustersByNorm[norm]
			if !exists {
				cl = &landingCluster{
					normKey:     norm,
					displayStem: stem,
				}
				clustersByNorm[norm] = cl
				clusterOrder = append(clusterOrder, cl)
			}
			cl.endpoints = append(cl.endpoints, epID)
			if ep.Origin == "platform-entry" {
				cl.anyPlatformEntry = true
			}
			if stripped {
				cl.anyStripped = true
			}
		}

		regFlag, _ := splitLeadingFlagEmoji(g.Name)
		clusteredEndpointSet := map[string]bool{}
		var regLandingRefs []ActionRef

		for _, cl := range clusterOrder {
			qualifies := len(cl.endpoints) >= 2 || (len(cl.endpoints) == 1 && cl.anyPlatformEntry && cl.anyStripped)
			if !qualifies {
				continue
			}
			if existingID, already := globalLandingByNorm[cl.normKey]; already {
				regLandingRefs = append(regLandingRefs, ActionRef{Kind: "group", Ref: existingID})
				for _, epID := range cl.endpoints {
					clusteredEndpointSet[epID] = true
				}
				continue
			}

			stemFlag, stemRest := splitLeadingFlagEmoji(cl.displayStem)
			displayName := cl.displayStem
			if stemFlag == "" && regFlag != "" && stemRest != "" {
				displayName = regFlag + " " + stemRest
			}
			if occupiedNames[displayName] {
				displayName = displayName + " (节点粘性)"
			}
			if occupiedNames[displayName] {
				continue
			}

			gid := landingHostGroupID(cl.normKey, occupiedIDs)
			occupiedIDs[gid] = true
			occupiedNames[displayName] = true
			cl.groupID = gid
			globalLandingByNorm[cl.normKey] = gid

			members := make([]ActionRef, 0, len(cl.endpoints))
			for _, epID := range cl.endpoints {
				members = append(members, ActionRef{Kind: "endpoint", Ref: epID})
				clusteredEndpointSet[epID] = true
			}

			hostGrp := PolicyGroup{
				ID:              gid,
				Name:            displayName,
				Kind:            "url-test",
				Members:         members,
				EmptyFallback:   "omit",
				Icon:            g.Icon,
				TestURL:         "https://www.gstatic.com/generate_204",
				IntervalSeconds: 300,
				ToleranceMS:     50,
			}
			allLandingGroups = append(allLandingGroups, hostGrp)
			ref := ActionRef{Kind: "group", Ref: gid}
			allLandingRefs = append(allLandingRefs, ref)
			regLandingRefs = append(regLandingRefs, ref)
		}

		if len(regLandingRefs) > 0 {
			nextMembers := make([]ActionRef, 0, len(fixedNonEndpoints)+len(regLandingRefs)+len(regionEndpointIDs))
			nextMembers = append(nextMembers, fixedNonEndpoints...)
			nextMembers = append(nextMembers, regLandingRefs...)
			for _, epID := range regionEndpointIDs {
				if !clusteredEndpointSet[epID] {
					nextMembers = append(nextMembers, ActionRef{Kind: "endpoint", Ref: epID})
				}
			}
			g.Members = nextMembers
			g.Dynamic = nil
		}
	}

	if len(allLandingGroups) > 0 {
		insertAt := lastRegionalIdx + 1
		if insertAt <= 0 || insertAt > len(out.Groups) {
			insertAt = len(out.Groups)
		}
		combined := make([]PolicyGroup, 0, len(out.Groups)+len(allLandingGroups))
		combined = append(combined, out.Groups[:insertAt]...)
		combined = append(combined, allLandingGroups...)
		combined = append(combined, out.Groups[insertAt:]...)
		out.Groups = combined

		includeTargets := opts.LandingIncludeIn
		if len(includeTargets) == 0 {
			includeTargets = defaultLandingIncludeIn
		}
		targetSet := make(map[string]bool, len(includeTargets))
		for _, id := range includeTargets {
			targetSet[id] = true
		}

		for i := range out.Groups {
			if !targetSet[out.Groups[i].ID] || out.Groups[i].Kind != "manual" {
				continue
			}
			existingRefs := make(map[ActionRef]bool, len(out.Groups[i].Members))
			for _, m := range out.Groups[i].Members {
				existingRefs[m] = true
			}
			for _, ref := range allLandingRefs {
				if !existingRefs[ref] {
					out.Groups[i].Members = append(out.Groups[i].Members, ref)
					existingRefs[ref] = true
				}
			}
		}
	}

	return out
}
