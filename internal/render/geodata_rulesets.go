package render

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"routeweaver/internal/domain"
)

// GeoIP and GeoSite are dataset categories in the IR, not Xray-only syntax.
// Targets without native category matching receive the same category as a
// published rule-set file. Mihomo MRS and sing-box SRS both come from one
// upstream dataset (MetaCubeX meta-rules-dat, built from the v2fly/Loyalsoldier
// lists), so a category name selects the same published list on either target.
//
// The files are remote follow-update references fetched by the receiving core.
// The control plane does not download or accept these bytes, so the generated
// descriptors carry no accepted digest and are never packaged as local files.
// An unknown category is not rewritten or dropped; the receiving core reports
// the failed download.
const (
	geodataRuleSetBaseURL  = "https://github.com/MetaCubeX/meta-rules-dat/raw/"
	geodataRuleSetInterval = 86400
	geodataRuleSetRevision = "upstream-follow"
	// Observed header version of the upstream SRS files at integration time.
	// sing-box reads the binary header; this field is descriptive metadata.
	geodataSRSFormatVersion = 2
	geodataResourcePrefix   = "rw-geo-"
)

type geodataLowering struct {
	format        string
	branch        string
	extension     string
	formatVersion int
	taken         map[string]bool
	byKey         map[string]string
	added         []domain.RuleResource
}

// newGeodataLowering selects the rule-set encoding for a target. It returns
// false when the target accepts neither MRS nor SRS files.
func newGeodataLowering(formats []string, existing []domain.RuleResource) (*geodataLowering, bool) {
	l := &geodataLowering{taken: map[string]bool{}, byKey: map[string]string{}}
	switch {
	case has(formats, "mrs"):
		l.format, l.branch, l.extension = "mrs", "meta", "mrs"
	case has(formats, "srs"):
		l.format, l.branch, l.extension, l.formatVersion = "srs", "sing", "srs", geodataSRSFormatVersion
	case has(formats, "surge-list"):
		l.format, l.branch, l.extension = "surge-list", "meta", "list"
	default:
		return nil, false
	}
	for _, r := range existing {
		l.taken[r.ID] = true
	}
	return l, true
}

func matchUsesGeodata(m domain.MatchExpression) bool {
	return matchUsesOperator(m, "geoip") || matchUsesOperator(m, "geosite")
}

// lower replaces every GeoIP/GeoSite leaf with an equivalent rule-set
// reference. GeoIP negation ("!cn") becomes NOT over the rule-set reference.
func (l *geodataLowering) lower(m domain.MatchExpression) (domain.MatchExpression, error) {
	switch m.Op {
	case "geoip":
		code, negated := strings.CutPrefix(m.Value, "!")
		id, err := l.resource("geoip", code, "ipcidr")
		if err != nil {
			return m, err
		}
		ref := domain.MatchExpression{Op: "resource", Value: id}
		if negated {
			return domain.MatchExpression{Op: "not", Children: []domain.MatchExpression{ref}}, nil
		}
		return ref, nil
	case "geosite":
		id, err := l.resource("geosite", m.Value, "domain")
		if err != nil {
			return m, err
		}
		return domain.MatchExpression{Op: "resource", Value: id}, nil
	}
	if len(m.Children) == 0 {
		return m, nil
	}
	out := m
	out.Children = make([]domain.MatchExpression, len(m.Children))
	for i, child := range m.Children {
		lowered, err := l.lower(child)
		if err != nil {
			return m, err
		}
		out.Children[i] = lowered
	}
	return out, nil
}

func (l *geodataLowering) resource(kind, category, behavior string) (string, error) {
	if category == "" {
		return "", fmt.Errorf("RULE_SEMANTICS_UNSUPPORTED: empty %s category", kind)
	}
	key := kind + ":" + category
	if id, ok := l.byKey[key]; ok {
		return id, nil
	}
	id := geodataResourcePrefix + kind + "-" + strings.ReplaceAll(category, "@", "_at_")
	if !domain.ValidID(id) {
		sum := sha256.Sum256([]byte(key))
		id = geodataResourcePrefix + kind + "-" + hex.EncodeToString(sum[:6])
	}
	if l.taken[id] {
		return "", fmt.Errorf("RULE_RESOURCE_CONFLICT: resource identity %q is reserved for the %s category %q", id, kind, category)
	}
	l.taken[id] = true
	l.byKey[key] = id
	label := "GeoIP"
	if kind == "geosite" {
		label = "GeoSite"
	}
	l.added = append(l.added, domain.RuleResource{
		ID:              id,
		Name:            label + " " + category,
		Visibility:      "public",
		UpdatePolicy:    "follow",
		IntervalSeconds: geodataRuleSetInterval,
		Formats: []domain.RuleResourceFormat{{
			Revision:      geodataRuleSetRevision,
			Format:        l.format,
			FormatVersion: l.formatVersion,
			Behavior:      func() string { if l.format == "surge-list" { return "classical" }; return behavior }(),
			Location:      "remote",
			URL: func() string {
				if l.format == "surge-list" {
					return geodataRuleSetBaseURL + l.branch + "/geo/" + kind + "/classical/" + category + "." + l.extension
				}
				return geodataRuleSetBaseURL + l.branch + "/geo/" + kind + "/" + category + "." + l.extension
			}(),
		}},
	})
	return id, nil
}

// lowerClientGeodata compiles GeoIP/GeoSite matches for client targets that
// accept rule-set files but have no native category matching.
func lowerClientGeodata(p domain.ClientProfileIR, c ClientCapability) (domain.ClientProfileIR, error) {
	if has(c.MatchOps, "geoip") && has(c.MatchOps, "geosite") {
		return p, nil
	}
	uses := false
	for _, rule := range p.Rules {
		if matchUsesGeodata(rule.Match) {
			uses = true
			break
		}
	}
	if !uses || !has(c.MatchOps, "resource") {
		return p, nil
	}
	l, ok := newGeodataLowering(c.ResourceFormats, p.Resources)
	if !ok {
		return p, nil
	}
	rules := make([]domain.PolicyRule, len(p.Rules))
	for i, rule := range p.Rules {
		lowered, err := l.lower(rule.Match)
		if err != nil {
			return p, fmt.Errorf("rules[%d]: %w", i, err)
		}
		rule.Match = lowered
		rules[i] = rule
	}
	p.Rules = rules
	p.Resources = append(append([]domain.RuleResource{}, p.Resources...), l.added...)
	return p, nil
}

// lowerServerGeodata compiles GeoIP/GeoSite matches for managed sing-box
// servers, which route with SRS rule sets instead of named categories.
func lowerServerGeodata(p domain.ServerProgram) (domain.ServerProgram, error) {
	uses := false
	for _, rule := range p.Rules {
		if matchUsesGeodata(rule.Match) {
			uses = true
			break
		}
	}
	if !uses {
		return p, nil
	}
	l, _ := newGeodataLowering([]string{"srs"}, p.Resources)
	rules := make([]domain.PolicyRule, len(p.Rules))
	for i, rule := range p.Rules {
		lowered, err := l.lower(rule.Match)
		if err != nil {
			return p, fmt.Errorf("rules[%d]: %w", i, err)
		}
		rule.Match = lowered
		rules[i] = rule
	}
	p.Rules = rules
	p.Resources = append(append([]domain.RuleResource{}, p.Resources...), l.added...)
	return p, nil
}
