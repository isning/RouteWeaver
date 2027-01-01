package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"routeweaver/internal/domain"
	"sort"
	"strings"
)

// Compatibility targets are independent from managed server runtimes.
const (
	MihomoVersion        = "1.19.32"
	SingBoxVersion       = "1.14.3"
	ClientSingBoxVersion = "1.14.4"
	ClientXrayVersion    = "26.10.31"
	SurgeVersion         = "5.0"
	LoonVersion          = "3.2"
	QuanXVersion         = "1.5.5"
	ShadowrocketVersion  = "2.2"
)

type OutputMode string

const (
	FullConfig OutputMode = "full"
	NodesOnly  OutputMode = "nodes-only"
)

type Target struct {
	AdapterID string `json:"adapterId"`
	Version   string `json:"version"`
}
type ClientCapability struct {
	NativeOverride  *NativeCapability `json:"nativeOverride,omitempty"`
	AdapterID       string            `json:"adapterId"`
	Versions        []string          `json:"versions"`
	Protocols       []string          `json:"protocols"`
	Groups          []string          `json:"groups"`
	MatchOps        []string          `json:"matchOps"`
	RuleActions     []string          `json:"ruleActions,omitempty"`
	ResourceFormats []string          `json:"resourceFormats"`
	Runtime         []string          `json:"runtime"`
	ReservedNames   []string          `json:"reservedNames,omitempty"`
	TLSFingerprints []string          `json:"tlsFingerprints,omitempty"`
}
type ClientResult struct {
	Semantics       *SemanticSnapshot                `json:"-"`
	NativeOverride  *NativeOverrideReport            `json:"nativeOverride,omitempty"`
	Artifacts       []domain.Artifact                `json:"artifacts"`
	Resources       []domain.RuleResource            `json:"resources"`
	Names           map[string]string                `json:"names"`
	NameAllocations map[string]domain.NameAllocation `json:"nameAllocations,omitempty"`
}
type ClientRenderer interface {
	ClientCapability() ClientCapability
	NormalizeName(string) string
	RenderClient(domain.ClientProfileIR, Target, OutputMode, map[string]string) (ClientResult, error)
}
type ClientRegistry struct{ adapters map[string]ClientRenderer }

func NewClients(adapters ...ClientRenderer) *ClientRegistry {
	r := &ClientRegistry{adapters: map[string]ClientRenderer{}}
	for _, a := range adapters {
		if err := r.Register(a); err != nil {
			panic(err)
		}
	}
	return r
}
func (r *ClientRegistry) Register(a ClientRenderer) error {
	c := a.ClientCapability()
	if !validAdapterID(c.AdapterID) || len(c.Versions) == 0 {
		return fmt.Errorf("invalid client adapter descriptor")
	}
	if _, ok := r.adapters[c.AdapterID]; ok {
		return fmt.Errorf("client adapter already registered")
	}
	r.adapters[c.AdapterID] = a
	return nil
}
func (r *ClientRegistry) Capabilities() []ClientCapability {
	out := []ClientCapability{}
	for _, a := range r.adapters {
		out = append(out, a.ClientCapability())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AdapterID < out[j].AdapterID })
	return out
}
func (r *ClientRegistry) Render(p domain.ClientProfileIR, target Target, mode OutputMode) (ClientResult, error) {
	return r.render(p, target, mode, nil)
}
func (r *ClientRegistry) render(p domain.ClientProfileIR, target Target, mode OutputMode, budget *renderBudget) (ClientResult, error) {
	if mode != FullConfig && mode != NodesOnly {
		return ClientResult{}, fmt.Errorf("OUTPUT_MODE_UNSUPPORTED: select full or nodes-only")
	}
	a, ok := r.adapters[target.AdapterID]
	if !ok {
		return ClientResult{}, fmt.Errorf("TARGET_UNSUPPORTED: client adapter not registered")
	}
	c := a.ClientCapability()
	if !has(c.Versions, target.Version) {
		return ClientResult{}, fmt.Errorf("TARGET_VERSION_UNVERIFIED: select an explicitly supported version")
	}
	if p.NativeOverride != nil {
		if c.NativeOverride == nil {
			return ClientResult{}, nativeError("UNSUPPORTED", "/nativeOverride/target", "adapter does not declare native editing")
		}
		if err := validateNativeEnvelope(p.NativeOverride, target, mode); err != nil {
			return ClientResult{}, err
		}
	}
	if len(p.NativeOverrides) > 0 {
		if len(p.NativeOverrides) > 8 {
			return ClientResult{}, nativeError("ENVELOPE", "/nativeOverrides", "too many per-client overrides")
		}
		for adapterKey, ov := range p.NativeOverrides {
			if ov == nil {
				continue
			}
			candAdapter, exists := r.adapters[adapterKey]
			if !exists || candAdapter.ClientCapability().NativeOverride == nil {
				return ClientResult{}, nativeError("UNSUPPORTED", "/nativeOverrides/"+safeField(adapterKey), "adapter does not support client overrides")
			}
			if ov.RuleMode != "" && ov.RuleMode != "prepend" && ov.RuleMode != "append" && ov.RuleMode != "replace" {
				return ClientResult{}, nativeError("RULE_MODE", "/nativeOverrides/"+safeField(adapterKey)+"/ruleMode", "select prepend, append or replace")
			}
		}
	}
	// Nodes-only exports intentionally omit policy and runtime. Invalid endpoint
	// ownership/connection data remains fatal; unsupported full policy is irrelevant.
	if mode == NodesOnly {
		p.StickyOptions = nil
		p.Groups = nil
		p.Rules = nil
		p.Resources = nil
		p.Runtime = domain.ClientRuntime{}
		p.DefaultAction = domain.ActionRef{Kind: "direct"}
	}
	if err := domain.ValidateClientProfile(p); err != nil {
		return ClientResult{}, err
	}
	namesInput := []domain.NamedIdentity{}
	supportedEndpoints := make([]domain.ClientEndpoint, 0, len(p.Endpoints))
	survivingEndpoints := make(map[string]bool, len(p.Endpoints))
	var firstEndpointErr error
	for i, e := range p.Endpoints {
		if e.Connection.Protocol != "wireguard" && e.WireGuard != nil {
			return ClientResult{}, fmt.Errorf("endpoints[%d]: WireGuard settings require a WireGuard connection", i)
		}
		if err := validateEndpointForClientTarget(e, target, c); err != nil {
			if firstEndpointErr == nil {
				firstEndpointErr = fmt.Errorf("endpoints[%d]: %w", i, err)
			}
			continue
		}
		supportedEndpoints = append(supportedEndpoints, e)
		survivingEndpoints[e.ID] = true
		namesInput = append(namesInput, domain.NamedIdentity{ID: e.ID, Name: a.NormalizeName(e.Name)})
	}
	if len(p.Endpoints) > 0 && len(supportedEndpoints) == 0 {
		if firstEndpointErr != nil {
			return ClientResult{}, firstEndpointErr
		}
		return ClientResult{}, fmt.Errorf("PROTOCOL_UNSUPPORTED: no compatible endpoints for selected client target")
	}
	droppedAny := len(supportedEndpoints) < len(p.Endpoints)
	p.Endpoints = supportedEndpoints
	p = domain.ExpandStickyGroups(p)
	if droppedAny {
		filteredGroups := make([]domain.PolicyGroup, len(p.Groups))
		for i, g := range p.Groups {
			if len(g.Members) > 0 {
				kept := make([]domain.ActionRef, 0, len(g.Members))
				for _, m := range g.Members {
					if m.Kind == "endpoint" && !survivingEndpoints[m.Ref] {
						continue
					}
					kept = append(kept, m)
				}
				g.Members = kept
			}
			if g.XrayFallbackEndpointID != "" && !survivingEndpoints[g.XrayFallbackEndpointID] {
				g.XrayFallbackEndpointID = ""
			}
			resolved := domain.ResolveGroupMembers(g, p.Endpoints)
			if len(resolved) == 0 && g.EmptyFallback != "omit" {
				g.Dynamic = nil
				g.Members = []domain.ActionRef{{Kind: "direct"}}
				resolved = g.Members
			}
			if c.AdapterID == "xray" && (g.Kind == "url-test" || g.Kind == "load-balance") && len(resolved) == 1 {
				g.Kind = "manual"
				g.Dynamic = nil
				g.Members = []domain.ActionRef{resolved[0]}
				g.TestURL = ""
				g.IntervalSeconds = 0
				g.ToleranceMS = 0
				g.Strategy = ""
				g.XrayFallbackEndpointID = ""
				g.XrayLeastLoad = nil
			}
			filteredGroups[i] = g
		}
		p.Groups = filteredGroups
		if len(p.Rules) > 0 {
			filteredRules := make([]domain.PolicyRule, len(p.Rules))
			for i, rule := range p.Rules {
				if rule.Action.Kind == "endpoint" && !survivingEndpoints[rule.Action.Ref] {
					rule.Action = domain.ActionRef{Kind: "direct"}
				}
				filteredRules[i] = rule
			}
			p.Rules = filteredRules
		}
		if p.DefaultAction.Kind == "endpoint" && !survivingEndpoints[p.DefaultAction.Ref] {
			p.DefaultAction = domain.ActionRef{Kind: "direct"}
		}
		if len(p.Resources) > 0 {
			filteredResources := make([]domain.RuleResource, len(p.Resources))
			for i, res := range p.Resources {
				if res.DownloadVia != nil && res.DownloadVia.Kind == "endpoint" && !survivingEndpoints[res.DownloadVia.Ref] {
					res.DownloadVia = nil
				}
				filteredResources[i] = res
			}
			p.Resources = filteredResources
		}
	}
	p = domain.PruneOmittedGroups(p)
	for i, g := range p.Groups {
		if g.XrayFallbackEndpointID != "" && c.AdapterID != "xray" {
			return ClientResult{}, fmt.Errorf("GROUP_FALLBACK_UNSUPPORTED: groups[%d] use an Xray-only fallback endpoint", i)
		}
		if g.XrayLeastLoad != nil && c.AdapterID != "xray" {
			return ClientResult{}, fmt.Errorf("GROUP_STRATEGY_SETTINGS_UNSUPPORTED: groups[%d] contain Xray-only least-load settings", i)
		}
		if !has(c.Groups, g.Kind) {
			return ClientResult{}, fmt.Errorf("GROUP_STRATEGY_UNSUPPORTED: groups[%d] target cannot preserve %s", i, g.Kind)
		}
		namesInput = append(namesInput, domain.NamedIdentity{ID: g.ID, Name: a.NormalizeName(g.Name)})
	}
	if mode == FullConfig && domain.RuntimeHasEnabledTailscale(p.Runtime) && (c.AdapterID == "mihomo" || c.AdapterID == "sing-box") {
		namesInput = append(namesInput,
			domain.NamedIdentity{ID: domain.RuntimeTailscaleNodeID, Name: a.NormalizeName(p.Runtime.Tailscale.EffectiveEndpointName())},
			domain.NamedIdentity{ID: domain.RuntimeTailscaleGroupID, Name: a.NormalizeName(p.Runtime.Tailscale.EffectiveGroupName())},
		)
	}
	// Validate the IR as written, then compile dataset categories that this
	// target can only express as rule-set files.
	p, err := lowerClientGeodata(p, c)
	if err != nil {
		return ClientResult{}, err
	}
	for i, rule := range p.Rules {
		if rule.Action.Kind == "hijack-dns" && !has(c.RuleActions, rule.Action.Kind) {
			return ClientResult{}, fmt.Errorf("RULE_ACTION_UNSUPPORTED: rules[%d] action %s", i, rule.Action.Kind)
		}
		if !matchSupported(rule.Match, c.MatchOps) {
			return ClientResult{}, fmt.Errorf("RULE_SEMANTICS_UNSUPPORTED: rules[%d]", i)
		}
		if !domain.RuntimeHasAnySniff(p.Runtime) && (matchUsesOperator(rule.Match, "application-protocol") || matchUsesOperator(rule.Match, "http-header")) {
			return ClientResult{}, fmt.Errorf("RULE_SNIFF_REQUIRED: rules[%d] requires protocol sniffing", i)
		}
	}
	resolvedResources := make([]domain.RuleResource, len(p.Resources))
	for i, res := range p.Resources {
		selected, ok := res.ResolveForFormats(c.ResourceFormats)
		if !ok {
			return ClientResult{}, fmt.Errorf("RULE_FORMAT_UNSUPPORTED: resources[%d]; select a compatible file, no inline conversion is performed", i)
		}
		if selected.Visibility != "public" && selected.PrimaryFormat().Location == "remote" {
			return ClientResult{}, fmt.Errorf("PRIVATE_RESOURCE_DELIVERY_UNSUPPORTED: resources[%d] requires authorized local packaging", i)
		}
		resolvedResources[i] = selected
	}
	p.Resources = resolvedResources
	for name, required := range map[string]bool{"dns": p.Runtime.DNS != nil, "sniff": domain.RuntimeHasAnySniff(p.Runtime), "tun": domain.RuntimeHasEnabledTUN(p.Runtime)} {
		if required && !has(c.Runtime, name) {
			return ClientResult{}, fmt.Errorf("RUNTIME_OPTION_UNSUPPORTED: runtime.%s", name)
		}
	}
	previous := map[string]domain.NameAllocation{}
	for id, allocation := range p.NameAllocations {
		if a.NormalizeName(allocation.OutputName) == allocation.OutputName {
			previous[id] = allocation
		}
	}
	allocations, err := domain.AllocateNames(namesInput, previous, c.ReservedNames...)
	if err != nil {
		return ClientResult{}, err
	}
	p.NameAllocations = allocations
	names := map[string]string{}
	for id, allocation := range allocations {
		names[id] = allocation.OutputName
	}
	var result ClientResult
	var errRender error
	if budget == nil {
		result, errRender = a.RenderClient(p, target, mode, names)
	} else {
		switch adapter := a.(type) {
		case MihomoClient:
			result, errRender = adapter.renderClient(p, target, mode, names, budget)
		case SingBoxClient:
			result, errRender = adapter.renderClient(p, target, mode, names, budget)
		case XrayClient:
			result, errRender = adapter.renderClient(p, target, mode, names, budget)
		case SurgeClient:
			result, errRender = adapter.renderClient(p, target, mode, names, budget)
		case LoonClient:
			result, errRender = adapter.renderClient(p, target, mode, names, budget)
		case QuanXClient:
			result, errRender = adapter.renderClient(p, target, mode, names, budget)
		case ShadowrocketClient:
			result, errRender = adapter.renderClient(p, target, mode, names, budget)
		default:
			return ClientResult{}, &RenderBudgetError{Stage: "adapter"}
		}
	}
	err = errRender
	if err != nil {
		return ClientResult{}, err
	}
	return applyNativeOverride(p, target, mode, result, budget)
}
func validateEndpointForClientTarget(e domain.ClientEndpoint, target Target, c ClientCapability) error {
	if e.Connection.Protocol == "wireguard" {
		if c.AdapterID != "sing-box" || e.WireGuard == nil {
			return fmt.Errorf("PROTOCOL_UNSUPPORTED: selected client target")
		}
		connector := domain.ServerConnector{ID: e.ID, WireGuard: e.WireGuard}
		return validateWireGuardConnector(connector, singBoxClientConnectorInstance(target.Version))
	}
	if e.Connection.Protocol == "openvpn" {
		if c.AdapterID != "sing-box" {
			return fmt.Errorf("PROTOCOL_UNSUPPORTED: selected client target")
		}
		connector := domain.ServerConnector{ID: e.ID, Connection: e.Connection, OpenVPN: e.OpenVPN, OpenVPNDNS: e.OpenVPNDNS}
		return validateOpenVPNClientConnector(connector, singBoxClientConnectorInstance(target.Version))
	}
	if err := validateClientConnection(e.Connection, c); err != nil {
		return err
	}
	if c.AdapterID == "xray" {
		if target.Version != ClientXrayVersion && e.Connection.Protocol == "masque" {
			return fmt.Errorf("MASQUE_TARGET_UNSUPPORTED: select Xray %s", ClientXrayVersion)
		}
		if !supportsXrayClientOutbound(e.Connection) {
			return fmt.Errorf("XRAY_ENDPOINT_UNSUPPORTED: endpoint cannot be exported")
		}
	}
	return nil
}

func DefaultClients() *ClientRegistry {
	return NewClients(MihomoClient{}, SingBoxClient{}, XrayClient{}, SurgeClient{}, LoonClient{}, QuanXClient{}, ShadowrocketClient{})
}
func validAdapterID(s string) bool {
	parts := strings.Split(s, "/")
	if len(parts) > 2 {
		return false
	}
	for _, p := range parts {
		if !domain.ValidID(p) {
			return false
		}
	}
	return true
}
func has(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
func matchUsesOperator(match domain.MatchExpression, operator string) bool {
	if match.Op == operator {
		return true
	}
	for _, child := range match.Children {
		if matchUsesOperator(child, operator) {
			return true
		}
	}
	return false
}

func matchSupported(m domain.MatchExpression, ops []string) bool {
	if !has(ops, m.Op) {
		return false
	}
	for _, c := range m.Children {
		if !matchSupported(c, ops) {
			return false
		}
	}
	return true
}
func marshalIndentedJSONNoHTMLEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func marshalCompactJSONNoHTMLEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func clientResult(path string, config any, p domain.ClientProfileIR, names map[string]string, budget *renderBudget) (ClientResult, error) {
	if err := budget.tree(config, "generated-base"); err != nil {
		return ClientResult{}, err
	}
	encoded, err := marshalIndentedJSONNoHTMLEscape(config)
	if err != nil {
		return ClientResult{}, err
	}
	content := string(encoded)
	if err := budget.artifact(content, "generated-base"); err != nil {
		return ClientResult{}, err
	}
	return ClientResult{Artifacts: []domain.Artifact{{Path: path, Content: content}}, Resources: append([]domain.RuleResource{}, p.Resources...), Names: names, NameAllocations: p.NameAllocations}, nil
}
func actionName(a domain.ActionRef, names map[string]string, direct, reject string) string {
	switch a.Kind {
	case "direct":
		return direct
	case "reject":
		return reject
	default:
		return names[a.Ref]
	}
}
