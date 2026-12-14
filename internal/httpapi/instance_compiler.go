package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/fleet"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

type compiledLogicalProgram struct {
	PathID           string
	PathName         string
	NextManagedHopID string
	Program          domain.ServerProgram
}

type compiledPathChange struct {
	PathID       string   `json:"pathId"`
	Name         string   `json:"name"`
	Exposure     string   `json:"exposure"`
	Change       string   `json:"change" enum:"added,modified,unchanged,removed"`
	ListenerIDs  []string `json:"listenerIds"`
	Revision     string   `json:"revision,omitempty"`
	AppliedRev   string   `json:"appliedRevision,omitempty"`
	PrincipalCnt int      `json:"principalCount"`
}

type compiledInstanceResult struct {
	Instance         domain.CoreInstance
	Host             domain.Host
	DeploymentID     string
	IR               domain.ServerDeploymentIR
	PathRevisions    map[string]string
	Routes           []domain.PublishedRoute
	Paths            []compiledPathChange
	Artifacts        []domain.Artifact
	GeoData          []domain.Artifact
	Diff             []fleet.ConfigChange
	Diagnostics      []string
	Fingerprint      string
	Status           string // unconfigured, error, pending, queued, up-to-date
	Enrolled         bool
	Enrollment       Enrollment
	Desired          *controlprotocol.Desired
	Observation      *controlprotocol.State
	ObservedManifest *domain.PublishedManifest
	DesiredManifest  *domain.PublishedManifest
	Compares         []store.RecordCompare
	Sets             []store.RecordSetCompare
	Policies         map[string]service.EffectivePolicy
	Nodes            map[string]domain.Node
	Endpoints        map[string]domain.ManagedEndpoint
	Hosts            map[string]domain.Host
	NextManagedHop   map[string]string
	LogicalPrograms  []compiledLogicalProgram
	PathSnapshots    map[string]domain.ForwardingPath
}

type compiledInventorySnapshot struct {
	Instances       map[string]domain.CoreInstance
	Endpoints       map[string]domain.ManagedEndpoint
	Hosts           map[string]domain.Host
	Nodes           map[string]domain.Node
	Paths           []domain.ForwardingPath
	PathDiagnostics []string
}

func (h *server) preloadCompiledInventory() (*compiledInventorySnapshot, error) {
	inv := &compiledInventorySnapshot{
		Instances: map[string]domain.CoreInstance{},
		Endpoints: map[string]domain.ManagedEndpoint{},
		Hosts:     map[string]domain.Host{},
		Nodes:     map[string]domain.Node{},
	}
	instanceRaws, err := h.s.List("core-instances")
	if err != nil {
		return nil, err
	}
	for _, raw := range instanceRaws {
		var ci domain.CoreInstance
		if err := json.Unmarshal(raw, &ci); err != nil {
			return nil, err
		}
		if ci.ID != "" {
			inv.Instances[ci.ID] = ci
		}
	}
	endpointRaws, err := h.s.List("managed-endpoints")
	if err != nil {
		return nil, err
	}
	for _, raw := range endpointRaws {
		var ep domain.ManagedEndpoint
		if err := json.Unmarshal(raw, &ep); err != nil {
			return nil, err
		}
		if ep.ID != "" {
			inv.Endpoints[ep.ID] = ep
		}
	}
	hostRaws, err := h.s.List("hosts")
	if err != nil {
		return nil, err
	}
	for _, raw := range hostRaws {
		var ho domain.Host
		if err := json.Unmarshal(raw, &ho); err != nil {
			return nil, err
		}
		if ho.ID != "" {
			inv.Hosts[ho.ID] = ho
		}
	}
	nodeRaws, err := h.s.List("nodes")
	if err != nil {
		return nil, err
	}
	for _, raw := range nodeRaws {
		var n domain.Node
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		if n.ID != "" {
			inv.Nodes[n.ID] = n
		}
	}
	pathRaws, err := h.s.List("forwarding-paths")
	if err != nil {
		return nil, err
	}
	inv.Paths = make([]domain.ForwardingPath, 0, len(pathRaws))
	for _, raw := range pathRaws {
		var fp domain.ForwardingPath
		if err := json.Unmarshal(raw, &fp); err != nil {
			inv.PathDiagnostics = append(inv.PathDiagnostics, fmt.Sprintf("invalid forwarding path record: %v", err))
			continue
		}
		inv.Paths = append(inv.Paths, fp)
	}
	sort.Slice(inv.Paths, func(i, j int) bool { return inv.Paths[i].ID < inv.Paths[j].ID })
	return inv, nil
}

func cloneServerProgramSlice[T any](in []T) []T {
	if len(in) == 0 {
		return nil
	}
	out := make([]T, len(in))
	copy(out, in)
	return out
}

func boundedHopConnectorID(endpointID string) string {
	candidate := "hop_" + endpointID
	if len(candidate) <= 64 {
		return candidate
	}
	sum := sha256.Sum256([]byte(endpointID))
	return "hop_" + hex.EncodeToString(sum[:16])
}

func boundedHopConnectorIDForIngress(endpointID, ingressID string) string {
	if ingressID == "" || ingressID == domain.DefaultEndpointIngressID {
		return boundedHopConnectorID(endpointID)
	}
	candidate := "hop_" + endpointID + "__" + ingressID
	if len(candidate) <= 64 && domain.ValidID(candidate) {
		return candidate
	}
	sum := sha256.Sum256([]byte(endpointID + "\x00" + ingressID))
	return "hop_" + hex.EncodeToString(sum[:16])
}

func isHopConnectorForEndpoint(connectorID, endpointID string) bool {
	return connectorID == boundedHopConnectorID(endpointID) || strings.HasPrefix(connectorID, "hop_"+endpointID+"__")
}

func reprojectTransitPrincipalDial(baseDial, existing domain.Connection) (domain.Connection, bool) {
	if existing.Protocol != baseDial.Protocol {
		return domain.Connection{}, false
	}
	var cred domain.PrincipalCredential
	if baseDial.Protocol == "shadowsocks" && domain.ShadowsocksUserKeySize(baseDial.Method) > 0 {
		_, userKey, ok := strings.Cut(existing.Password, ":")
		if !ok || userKey == "" {
			return domain.Connection{}, false
		}
		cred.Password = userKey
	} else if baseDial.Protocol == "snell" {
		if existing.Snell == nil || existing.Snell.UserKey == "" {
			return domain.Connection{}, false
		}
		cred.Password = existing.Snell.UserKey
	} else {
		cred = domain.PrincipalCredential{
			UUID:     existing.UUID,
			Flow:     existing.Flow,
			Password: existing.Password,
			Username: existing.Username,
		}
	}
	out, err := domain.ConnectionWithPrincipalCredential(baseDial, cred)
	if err != nil {
		return domain.Connection{}, false
	}
	return out, true
}

// withDeterministicTemplateCredential populates an unprovisioned template
// credential on a shared transit connector template targeting a principal-auth
// listener. Because this template credential is never provisioned on the target
// listener, only per-user transit_<hash> connectors can authenticate.
func withDeterministicTemplateCredential(base domain.Connection, endpointID string) domain.Connection {
	needsUUID, needsPassword := domain.PrincipalCredentialFields(base.Protocol)
	if !needsUUID && !needsPassword {
		return base
	}
	sum := sha256.Sum256([]byte("rw-transit-template\x00" + endpointID))
	var cred domain.PrincipalCredential
	if needsUUID {
		b := sum[:16]
		b[6] = (b[6] & 0x0f) | 0x40
		b[8] = (b[8] & 0x3f) | 0x80
		cred.UUID = fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
	}
	if needsPassword {
		if size := domain.ShadowsocksUserKeySize(base.Method); base.Protocol == "shadowsocks" && size > 0 {
			// Use valid base64 of exact byte length for SS2022.
			keySum := sha256.Sum256([]byte("rw-ss2022-template\x00" + endpointID))
			cred.Password = base64.StdEncoding.EncodeToString(keySum[:size])
		} else {
			cred.Password = "tpl_" + hex.EncodeToString(sum[16:28])
		}
	}
	if domain.PrincipalUsesUsername(base.Protocol) {
		cred.Username = "tpl_" + hex.EncodeToString(sum[16:24])
	}
	if out, err := domain.ConnectionWithPrincipalCredential(base, cred); err == nil {
		return out
	}
	return base
}

// synthesizePathPrograms compiles one ForwardingPath's hops into ServerPrograms
// using live CoreInstance, ManagedEndpoint, and Host inventory.
func synthesizePathPrograms(
	fp domain.ForwardingPath,
	instances map[string]domain.CoreInstance,
	endpoints map[string]domain.ManagedEndpoint,
	hosts map[string]domain.Host,
	nodes map[string]domain.Node,
) ([]domain.ServerProgram, error) {
	programs := make([]domain.ServerProgram, 0, len(fp.Hops))
	for i, hop := range fp.Hops {
		if hop.Kind != domain.PublishedHopManaged {
			continue
		}
		ep, ok := endpoints[hop.EndpointID]
		if !ok {
			return nil, fmt.Errorf("forwarding path %q references missing endpoint %q", fp.Name, hop.EndpointID)
		}
		inst, ok := instances[ep.InstanceID]
		if !ok {
			return nil, fmt.Errorf("endpoint %q references missing core instance %q", ep.Name, ep.InstanceID)
		}
		prog := domain.ServerProgram{
			Instance:          inst,
			Listener:          ep,
			Rules:             cloneServerProgramSlice(hop.Rules),
			Resources:         cloneServerProgramSlice(hop.Resources),
			Connectors:        cloneServerProgramSlice(hop.Connectors),
			Balancers:         cloneServerProgramSlice(hop.Balancers),
			Principals:        cloneServerProgramSlice(hop.Principals),
			DefaultAction:     hop.DefaultAction,
			DestinationPolicy: hop.DestinationPolicy,
			XrayFreedom:       hop.XrayFreedom,
		}
		if prog.DestinationPolicy == nil && inst.DestinationPolicy != nil {
			prog.DestinationPolicy = inst.DestinationPolicy
		}
		if prog.XrayFreedom == nil && inst.XrayFreedom != nil {
			prog.XrayFreedom = inst.XrayFreedom
		}
		if prog.DirectOutbound == nil && inst.DirectOutbound != nil {
			prog.DirectOutbound = inst.DirectOutbound
		}
		if hop.TLS != nil {
			copied := *hop.TLS
			prog.TLS = &copied
		}
		// Auto-wire hop i -> hop i+1 when the operator used high-level hop selection.
		if i+1 < len(fp.Hops) {
			nextHop := fp.Hops[i+1]
			switch nextHop.Kind {
			case domain.PublishedHopConnector:
				// Attach inline connector definitions for trailing connector chain.
				prevID := ""
				for k := len(fp.Hops) - 1; k >= i+1; k-- {
					ch := fp.Hops[k]
					if ch.Kind != domain.PublishedHopConnector {
						break
					}
					if ch.Connection != nil {
						exists := false
						for _, c := range prog.Connectors {
							if c.ID == ch.ConnectorID {
								exists = true
								break
							}
						}
						if !exists {
							sc := domain.ServerConnector{ID: ch.ConnectorID, Connection: *ch.Connection}
							if prevID != "" {
								sc.Via = prevID
							}
							prog.Connectors = append(prog.Connectors, sc)
						}
					}
					prevID = ch.ConnectorID
				}
				if prog.DefaultAction.Kind == "" {
					prog.DefaultAction = domain.ActionRef{Kind: "forward", Ref: nextHop.ConnectorID}
				}
			case domain.PublishedHopManaged:
				nextEP, ok := endpoints[nextHop.EndpointID]
				if !ok {
					return nil, fmt.Errorf("forwarding path %q references missing transit endpoint %q", fp.Name, nextHop.EndpointID)
				}
				nextInst, ok := instances[nextEP.InstanceID]
				if !ok {
					return nil, fmt.Errorf("forwarding path %q hop %d -> %d: transit endpoint %q references missing core instance %q", fp.Name, i+1, i+2, nextEP.ID, nextEP.InstanceID)
				}
				nextHost, ok := hosts[nextInst.HostID]
				if !ok {
					return nil, fmt.Errorf("forwarding path %q hop %d -> %d: transit instance %q references missing host %q", fp.Name, i+1, i+2, nextInst.ID, nextInst.HostID)
				}
				baseDial, resolvedIng, err := domain.ResolveEndpointIngressConnection(nextEP, nextHost.Address, nextHop.IngressID)
				if err != nil {
					return nil, fmt.Errorf("forwarding path %q hop %d -> %d: %w", fp.Name, i+1, i+2, err)
				}
				dial := baseDial
				if nextEP.Authentication == "principals" {
					tplKey := nextEP.ID
					if !resolvedIng.Builtin && resolvedIng.ID != "" && resolvedIng.ID != domain.DefaultEndpointIngressID {
						tplKey = nextEP.ID + "\x00" + resolvedIng.ID
					}
					dial = withDeterministicTemplateCredential(baseDial, tplKey)
				}
				hopTemplateID := boundedHopConnectorIDForIngress(nextEP.ID, resolvedIng.ID)
				matchedID := ""
				for ci := range prog.Connectors {
					c := &prog.Connectors[ci]
					if !transitConnector(c.ID) && (c.ID == hopTemplateID || isHopConnectorForEndpoint(c.ID, nextEP.ID) || sameTransitListenerNetwork(c.Connection, dial)) {
						if isHopConnectorForEndpoint(c.ID, nextEP.ID) {
							c.ID = hopTemplateID
							c.Connection = dial
						} else if nextEP.Authentication == "principals" && c.ID == hopTemplateID {
							c.Connection = dial
						}
						matchedID = c.ID
						break
					}
				}
				if matchedID == "" {
					matchedID = hopTemplateID
					prog.Connectors = append(prog.Connectors, domain.ServerConnector{
						ID:         matchedID,
						Connection: dial,
					})
				}
				if prog.DefaultAction.Kind == "" || (prog.DefaultAction.Kind == "forward" && isHopConnectorForEndpoint(prog.DefaultAction.Ref, nextEP.ID)) {
					prog.DefaultAction = domain.ActionRef{Kind: "forward", Ref: matchedID}
				}
				if nextEP.Authentication == "principals" {
					activeTransitRefs := map[string]bool{}
					for _, pr := range prog.Principals {
						if (pr.RouteID == "" || pr.RouteID == fp.ID) && pr.Action.Kind == "forward" && transitConnector(pr.Action.Ref) {
							activeTransitRefs[pr.Action.Ref] = true
						}
					}
					for ci := range prog.Connectors {
						if activeTransitRefs[prog.Connectors[ci].ID] {
							if reprojected, ok := reprojectTransitPrincipalDial(baseDial, prog.Connectors[ci].Connection); ok {
								prog.Connectors[ci].Connection = reprojected
							}
						}
					}
				}
			}
		} else if prog.DefaultAction.Kind == "" {
			prog.DefaultAction = domain.ActionRef{Kind: "direct"}
		}
		if err := resolveNodeOutboundsForProgram(&prog, nodes); err != nil {
			return nil, fmt.Errorf("forwarding path %q hop %d: %w", fp.Name, i+1, err)
		}

		// When this hop does not dial a downstream principals-authenticated relay
		// with per-user transit connectors, keep all principals belonging to this
		// path aligned with the hop's current DefaultAction.
		hasPerUserTransitNext := i+1 < len(fp.Hops) &&
			fp.Hops[i+1].Kind == domain.PublishedHopManaged &&
			endpoints[fp.Hops[i+1].EndpointID].Authentication == "principals"
		if !hasPerUserTransitNext {
			for j := range prog.Principals {
				pr := &prog.Principals[j]
				if pr.RouteID == "" || pr.RouteID == fp.ID {
					pr.Action = prog.DefaultAction
				}
			}
		} else {
			for j := range prog.Principals {
				if prog.Principals[j].Action.Kind == "" {
					prog.Principals[j].Action = prog.DefaultAction
				}
			}
		}

		programs = append(programs, prog)
	}
	return programs, nil
}

func matchHasServerPrincipal(m domain.MatchExpression) bool {
	if m.Op == "server-principal" {
		return true
	}
	for _, c := range m.Children {
		if matchHasServerPrincipal(c) {
			return true
		}
	}
	return false
}

func buildPrincipalsMatchExpr(principals []domain.ServerPrincipal) (domain.MatchExpression, bool) {
	seen := map[string]bool{}
	subjects := make([]string, 0, len(principals))
	for _, pr := range principals {
		if pr.SubjectID != "" && !seen[pr.SubjectID] {
			seen[pr.SubjectID] = true
			subjects = append(subjects, pr.SubjectID)
		}
	}
	if len(subjects) == 0 {
		return domain.MatchExpression{}, false
	}
	if len(subjects) == 1 {
		return domain.MatchExpression{Op: "server-principal", Value: subjects[0]}, true
	}
	children := make([]domain.MatchExpression, 0, len(subjects))
	for _, sub := range subjects {
		children = append(children, domain.MatchExpression{Op: "server-principal", Value: sub})
	}
	return domain.MatchExpression{Op: "or", Children: children}, true
}

func scopeMatchToPrincipals(match domain.MatchExpression, principals []domain.ServerPrincipal, forceFence bool) domain.MatchExpression {
	if !forceFence && matchHasServerPrincipal(match) {
		return match
	}
	principalExpr, ok := buildPrincipalsMatchExpr(principals)
	if !ok {
		return match
	}
	if match.Op == "and" && len(match.Children) == 2 && reflect.DeepEqual(match.Children[0], principalExpr) {
		return match
	}
	return domain.MatchExpression{
		Op:       "and",
		Children: []domain.MatchExpression{principalExpr, match},
	}
}

func principalCredentialIdentityKey(protocol string, cred domain.PrincipalCredential) string {
	if domain.PrincipalUsesUsername(protocol) {
		if cred.Username == "" {
			return ""
		}
		return "user:" + cred.Username
	}
	needsUUID, needsPassword := domain.PrincipalCredentialFields(protocol)
	if needsUUID {
		if cred.UUID == "" {
			return ""
		}
		return "uuid:" + strings.ToLower(cred.UUID)
	}
	if needsPassword {
		if cred.Password == "" {
			return ""
		}
		return "pass:" + cred.Password
	}
	return ""
}

func issuedPrincipalCredentialIdentityKey(protocol string, cred domain.PrincipalCredential) string {
	if key := principalCredentialIdentityKey(protocol, cred); key != "" {
		return key
	}
	if cred.UUID != "" {
		return strings.ToLower(cred.UUID)
	}
	return "password:" + cred.Password
}

func scopedSharedRuleID(pathID, ruleID string, used map[string]bool) string {
	if ruleID != "" && domain.ValidID(ruleID) && !used[ruleID] {
		used[ruleID] = true
		return ruleID
	}
	candidate := pathID + "_" + ruleID
	if domain.ValidID(candidate) && !used[candidate] {
		used[candidate] = true
		return candidate
	}
	for salt := 0; ; salt++ {
		raw := fmt.Sprintf("%s\x00%s\x00%d", pathID, ruleID, salt)
		sum := sha256.Sum256([]byte(raw))
		hashed := "rule_" + hex.EncodeToString(sum[:12])
		if !used[hashed] {
			used[hashed] = true
			return hashed
		}
	}
}

func normalizedAllowCIDRs(p *domain.DestinationPolicy) []string {
	if p == nil || len(p.AllowCIDRs) == 0 {
		return nil
	}
	out := make([]string, 0, len(p.AllowCIDRs))
	for _, cidr := range p.AllowCIDRs {
		if trimmed := strings.TrimSpace(cidr); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// mergeSharedListenerPrograms folds multiple logical ServerPrograms targeting
// the same principals-authenticated ManagedEndpoint on one CoreInstance into a
// single physical ServerProgram with per-principal routing isolation.
func mergeSharedListenerPrograms(logical []compiledLogicalProgram) ([]domain.ServerProgram, []string) {
	if len(logical) == 0 {
		return nil, nil
	}
	order := []string{}
	byListener := map[string][]compiledLogicalProgram{}
	for _, lp := range logical {
		lid := lp.Program.Listener.ID
		if _, exists := byListener[lid]; !exists {
			order = append(order, lid)
		}
		byListener[lid] = append(byListener[lid], lp)
	}

	mergedPrograms := make([]domain.ServerProgram, 0, len(order))
	diagnostics := []string{}

	for _, lid := range order {
		group := byListener[lid]
		if len(group) == 1 {
			mergedPrograms = append(mergedPrograms, group[0].Program)
			continue
		}

		base := group[0].Program
		merged := domain.ServerProgram{
			Instance:      base.Instance,
			Listener:      base.Listener,
			DefaultAction: domain.ActionRef{Kind: "reject"},
		}

		baseAllowCIDRs := normalizedAllowCIDRs(base.DestinationPolicy)
		hasDestPolicy := base.DestinationPolicy != nil

		seenSubjects := map[string]string{} // subjectID -> pathName
		seenCredKeys := map[string]string{} // credKey -> pathName
		connectorsByID := map[string]domain.ServerConnector{}
		resourcesByID := map[string]domain.RuleResource{}
		balancersByID := map[string]domain.ServerBalancer{}
		usedRuleIDs := map[string]bool{}

		proto := base.Listener.Connection.Protocol

		for idx, lp := range group {
			prog := lp.Program
			if prog.TLS != nil {
				if merged.TLS == nil {
					copied := *prog.TLS
					merged.TLS = &copied
				} else if !reflect.DeepEqual(merged.TLS, prog.TLS) {
					diagnostics = append(diagnostics, fmt.Sprintf("共享监听「%s」上的 TLS 配置在不同线路间冲突", base.Listener.Name))
				}
			}
			if prog.XrayFreedom != nil {
				if merged.XrayFreedom == nil {
					copied := *prog.XrayFreedom
					merged.XrayFreedom = &copied
				} else if !reflect.DeepEqual(merged.XrayFreedom, prog.XrayFreedom) {
					diagnostics = append(diagnostics, fmt.Sprintf("共享监听「%s」上的 Xray Freedom 出站配置在不同线路间冲突", base.Listener.Name))
				}
			}
			if prog.DirectOutbound != nil {
				if merged.DirectOutbound == nil {
					copied := *prog.DirectOutbound
					merged.DirectOutbound = &copied
				} else if !reflect.DeepEqual(merged.DirectOutbound, prog.DirectOutbound) {
					diagnostics = append(diagnostics, fmt.Sprintf("共享监听「%s」上的直连出站配置在不同线路间冲突", base.Listener.Name))
				}
			}
			if prog.DestinationPolicy != nil {
				hasDestPolicy = true
			}
			if idx > 0 && !slices.Equal(baseAllowCIDRs, normalizedAllowCIDRs(prog.DestinationPolicy)) {
				diagnostics = append(diagnostics, fmt.Sprintf("共享监听「%s」上的目标访问策略在不同线路间冲突", base.Listener.Name))
			}

			for _, c := range prog.Connectors {
				if prior, exists := connectorsByID[c.ID]; exists {
					if !reflect.DeepEqual(prior, c) {
						diagnostics = append(diagnostics, fmt.Sprintf("共享监听「%s」上的出站连接器 %s 在不同线路间配置冲突", base.Listener.Name, c.ID))
					}
					continue
				}
				connectorsByID[c.ID] = c
				merged.Connectors = append(merged.Connectors, c)
			}

			for _, res := range prog.Resources {
				if prior, exists := resourcesByID[res.ID]; exists {
					if !reflect.DeepEqual(prior, res) {
						diagnostics = append(diagnostics, fmt.Sprintf("共享监听「%s」上的规则资源 %s 在不同线路间配置冲突", base.Listener.Name, res.ID))
					}
					continue
				}
				resourcesByID[res.ID] = res
				merged.Resources = append(merged.Resources, res)
			}

			for _, bal := range prog.Balancers {
				if prior, exists := balancersByID[bal.ID]; exists {
					if !reflect.DeepEqual(prior, bal) {
						diagnostics = append(diagnostics, fmt.Sprintf("共享监听「%s」上的负载均衡组 %s 在不同线路间配置冲突", base.Listener.Name, bal.ID))
					}
					continue
				}
				balancersByID[bal.ID] = bal
				merged.Balancers = append(merged.Balancers, bal)
			}

			for _, pr := range prog.Principals {
				if priorPath, dup := seenSubjects[pr.SubjectID]; dup {
					diagnostics = append(diagnostics, fmt.Sprintf("共享监听「%s」在路径「%s」与「%s」中存在重复的主体 ID %s", base.Listener.Name, priorPath, lp.PathName, pr.SubjectID))
					continue
				}
				seenSubjects[pr.SubjectID] = lp.PathName

				if credKey := principalCredentialIdentityKey(proto, pr.Credential); credKey != "" {
					if priorPath, dup := seenCredKeys[credKey]; dup {
						diagnostics = append(diagnostics, fmt.Sprintf("共享监听「%s」在路径「%s」与「%s」中存在重复的用户凭据", base.Listener.Name, priorPath, lp.PathName))
						continue
					}
					seenCredKeys[credKey] = lp.PathName
				}

				if pr.Action.Kind == "" {
					pr.Action = prog.DefaultAction
					if pr.Action.Kind == "" {
						pr.Action = domain.ActionRef{Kind: "direct"}
					}
				}
				merged.Principals = append(merged.Principals, pr)
			}

			// Only emit split-routing rules for a shared-listener path when that
			// path has at least one active principal on this hop; fence every rule
			// strictly to that path's principals.
			if len(prog.Principals) > 0 {
				for _, r := range prog.Rules {
					scoped := r
					scoped.ID = scopedSharedRuleID(lp.PathID, r.ID, usedRuleIDs)
					scoped.Match = scopeMatchToPrincipals(r.Match, prog.Principals, true)
					merged.Rules = append(merged.Rules, scoped)
				}
			}
		}

		if hasDestPolicy {
			merged.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: baseAllowCIDRs}
		}

		mergedPrograms = append(mergedPrograms, merged)
	}

	return mergedPrograms, diagnostics
}

// compileInstanceDeployment gathers every enabled ForwardingPath touching
// instanceID, synthesizes their ServerPrograms using live CoreInstance and
// ManagedEndpoint definitions, compiles them via renderInstanceListeners into
// one complete deployment unit, and computes diff/status against desired and
// observed runtime state.
func (h *server) compileInstanceDeployment(instanceID string) (*compiledInstanceResult, error) {
	return h.compileInstanceDeploymentWithInventory(instanceID, nil)
}

func (h *server) compileInstanceDeploymentWithInventory(instanceID string, inv *compiledInventorySnapshot) (*compiledInstanceResult, error) {
	proof := &preparedFleet{}
	res := &compiledInstanceResult{
		DeploymentID:   domain.InstanceDeploymentID(instanceID),
		PathRevisions:  map[string]string{},
		Routes:         []domain.PublishedRoute{},
		Paths:          []compiledPathChange{},
		Artifacts:      []domain.Artifact{},
		GeoData:        []domain.Artifact{},
		Diff:           []fleet.ConfigChange{},
		Diagnostics:    []string{},
		NextManagedHop: map[string]string{},
		PathSnapshots:  map[string]domain.ForwardingPath{},
		Policies:       map[string]service.EffectivePolicy{},
	}
	now := time.Now().UTC()

	var instances map[string]domain.CoreInstance
	var endpoints map[string]domain.ManagedEndpoint
	var hosts map[string]domain.Host
	var nodes map[string]domain.Node
	var allPaths []domain.ForwardingPath

	if inv != nil {
		instance, ok := inv.Instances[instanceID]
		if !ok {
			return nil, store.ErrNotFound
		}
		res.Instance = instance
		res.Host = inv.Hosts[instance.HostID]
		instances = inv.Instances
		endpoints = inv.Endpoints
		hosts = inv.Hosts
		nodes = inv.Nodes
		allPaths = inv.Paths
		res.Diagnostics = append(res.Diagnostics, inv.PathDiagnostics...)
	} else {
		var instance domain.CoreInstance
		if err := h.fleetRead(proof, "core-instances", instanceID, &instance, false); err != nil {
			return nil, err
		}
		res.Instance = instance

		var host domain.Host
		if err := h.fleetRead(proof, "hosts", instance.HostID, &host, true); err != nil {
			return nil, err
		}
		res.Host = host

		// Load full inventory snapshots needed for cross-hop dial resolution & fencing.
		instanceRaws, err := h.fleetList(proof, "core-instances")
		if err != nil {
			return nil, err
		}
		instances = map[string]domain.CoreInstance{}
		for _, raw := range instanceRaws {
			var ci domain.CoreInstance
			if err := json.Unmarshal(raw, &ci); err != nil {
				return nil, err
			}
			if ci.ID != "" {
				instances[ci.ID] = ci
			}
		}

		endpointRaws, err := h.fleetList(proof, "managed-endpoints")
		if err != nil {
			return nil, err
		}
		endpoints = map[string]domain.ManagedEndpoint{}
		for _, raw := range endpointRaws {
			var ep domain.ManagedEndpoint
			if err := json.Unmarshal(raw, &ep); err != nil {
				return nil, err
			}
			if ep.ID != "" {
				endpoints[ep.ID] = ep
			}
		}

		hostRaws, err := h.fleetList(proof, "hosts")
		if err != nil {
			return nil, err
		}
		hosts = map[string]domain.Host{}
		for _, raw := range hostRaws {
			var ho domain.Host
			if err := json.Unmarshal(raw, &ho); err != nil {
				return nil, err
			}
			if ho.ID != "" {
				hosts[ho.ID] = ho
			}
		}
		nodeRaws, err := h.fleetList(proof, "nodes")
		if err != nil {
			return nil, err
		}
		nodes = map[string]domain.Node{}
		for _, raw := range nodeRaws {
			var n domain.Node
			if err := json.Unmarshal(raw, &n); err != nil {
				return nil, err
			}
			if n.ID != "" {
				nodes[n.ID] = n
			}
		}

		pathRaws, err := h.fleetList(proof, "forwarding-paths")
		if err != nil {
			return nil, err
		}
		allPaths = make([]domain.ForwardingPath, 0, len(pathRaws))
		for _, raw := range pathRaws {
			var fp domain.ForwardingPath
			if err := json.Unmarshal(raw, &fp); err != nil {
				res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("invalid forwarding path record: %v", err))
				continue
			}
			allPaths = append(allPaths, fp)
		}
		sort.Slice(allPaths, func(i, j int) bool { return allPaths[i].ID < allPaths[j].ID })
	}
	res.Nodes = nodes
	res.Endpoints = endpoints
	res.Hosts = hosts
	for _, fp := range allPaths {
		if fp.ID != "" {
			res.PathSnapshots[fp.ID] = fp
		}
	}

	// Read enrollment, desired, and observation state.
	var enrollment Enrollment
	if err := h.fleetRead(proof, "instance-enrollments", instanceID, &enrollment, true); err != nil {
		return nil, err
	}
	if enrollment.Scope.InstanceID != "" && !enrollment.Revoked && time.Now().Before(enrollment.ExpiresAt) {
		res.Enrolled = true
		res.Enrollment = enrollment
	}

	var desired controlprotocol.Desired
	if err := h.fleetRead(proof, "agent-desired", instanceID, &desired, true); err != nil {
		return nil, err
	}
	if desired.Generation > 0 {
		copied := desired
		res.Desired = &copied
		var dm domain.PublishedManifest
		if desired.RevisionID != "" {
			if err := h.s.Get("published-manifests", desired.RevisionID, &dm); err == nil {
				res.DesiredManifest = &dm
			} else if !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
		}
	}

	var obs controlprotocol.State
	if err := h.fleetRead(proof, "agent-observations", instanceID, &obs, true); err != nil {
		return nil, err
	}
	if obs.Phase != "" || obs.Observed != nil || obs.HighestAccepted > 0 {
		copied := obs
		res.Observation = &copied
		if obs.Observed != nil && obs.Observed.RevisionID != "" {
			var om domain.PublishedManifest
			if err := h.s.Get("published-manifests", obs.Observed.RevisionID, &om); err == nil {
				res.ObservedManifest = &om
			} else if !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
		}
	}

	// Collect all enabled paths touching this core instance.
	listenerOwner := map[string]string{} // endpointId -> path name
	logicalPrograms := []compiledLogicalProgram{}
	includedPaths := map[string]bool{}
	pathInfos := map[string]*compiledPathChange{}

	for _, fp := range allPaths {
		if !fp.Enabled {
			continue
		}
		touches := false
		listenerIDs := []string{}
		for _, hop := range fp.Hops {
			if hop.Kind != domain.PublishedHopManaged {
				continue
			}
			ep, ok := endpoints[hop.EndpointID]
			if !ok {
				continue
			}
			if ep.InstanceID == instanceID {
				touches = true
				listenerIDs = append(listenerIDs, ep.ID)
			}
		}
		if !touches {
			continue
		}
		fp = resolveForwardingPathAddresses(fp, endpoints, instances, hosts)
		if err := domain.ValidateForwardingPath(fp); err != nil {
			res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("路径「%s」配置无效: %v", fp.Name, err))
			continue
		}
		conflict := false
		for _, lid := range listenerIDs {
			ep := endpoints[lid]
			if prior, exists := listenerOwner[lid]; exists && ep.Authentication != "principals" {
				res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("监听 %s 未启用按用户分配凭据，不能同时被路径「%s」与「%s」共享", lid, prior, fp.Name))
				conflict = true
			} else if !exists {
				listenerOwner[lid] = fp.Name
			}
		}
		if conflict {
			continue
		}
		synthesized, err := synthesizePathPrograms(fp, instances, endpoints, hosts, nodes)
		if err != nil {
			res.Diagnostics = append(res.Diagnostics, err.Error())
			continue
		}
		rev := domain.ForwardingPathRevision(fp, endpoints)
		res.PathRevisions[fp.ID] = rev
		includedPaths[fp.ID] = true
		nextManagedByHop := map[string]string{}
		for idx := 0; idx+1 < len(fp.Hops); idx++ {
			if fp.Hops[idx].Kind == domain.PublishedHopManaged && fp.Hops[idx+1].Kind == domain.PublishedHopManaged {
				res.NextManagedHop[fp.Hops[idx].EndpointID] = fp.Hops[idx+1].EndpointID
				nextManagedByHop[fp.Hops[idx].EndpointID] = fp.Hops[idx+1].EndpointID
			}
		}
		principalCount := 0
		for _, prog := range synthesized {
			if prog.Instance.ID == instanceID {
				if err := h.filterInstanceProgramPrincipals(proof, res.Policies, &prog, fp.ID, now); err != nil {
					return nil, err
				}
				if len(prog.Connectors) > 0 {
					referenced := map[string]bool{}
					if prog.DefaultAction.Kind == "forward" && prog.DefaultAction.Ref != "" {
						referenced[prog.DefaultAction.Ref] = true
					}
					for _, pr := range prog.Principals {
						if pr.Action.Kind == "forward" && pr.Action.Ref != "" {
							referenced[pr.Action.Ref] = true
						}
					}
					for _, rl := range prog.Rules {
						if rl.Action.Kind == "forward" && rl.Action.Ref != "" {
							referenced[rl.Action.Ref] = true
						}
					}
					for _, bal := range prog.Balancers {
						for _, cid := range bal.ConnectorIDs {
							referenced[cid] = true
						}
					}
					for _, c := range prog.Connectors {
						if c.Via != "" {
							referenced[c.Via] = true
						}
					}
					kept := make([]domain.ServerConnector, 0, len(prog.Connectors))
					for _, c := range prog.Connectors {
						if transitConnector(c.ID) && !referenced[c.ID] {
							continue
						}
						kept = append(kept, c)
					}
					if len(kept) == 0 {
						kept = nil
					}
					prog.Connectors = kept
				}
				if prog.Listener.Authentication == "principals" && len(prog.Rules) > 0 {
					if len(prog.Principals) > 0 {
						for j := range prog.Rules {
							prog.Rules[j].Match = scopeMatchToPrincipals(prog.Rules[j].Match, prog.Principals, false)
						}
					} else {
						prog.Rules = nil
					}
				}
				logicalPrograms = append(logicalPrograms, compiledLogicalProgram{
					PathID:           fp.ID,
					PathName:         fp.Name,
					NextManagedHopID: nextManagedByHop[prog.Listener.ID],
					Program:          prog,
				})
				principalCount += len(prog.Principals)
			}
		}
		if fp.Exposure == "" || fp.Exposure == domain.ForwardingPathExposurePublic {
			res.Routes = append(res.Routes, fp.ToPublishedRoute())
		}
		appliedRev := ""
		if res.ObservedManifest != nil {
			appliedRev = res.ObservedManifest.PathRevisions[fp.ID]
		}
		change := "added"
		if appliedRev != "" {
			if appliedRev == rev {
				change = "unchanged"
			} else {
				change = "modified"
			}
		}
		info := &compiledPathChange{
			PathID:       fp.ID,
			Name:         fp.Name,
			Exposure:     fp.Exposure,
			Change:       change,
			ListenerIDs:  listenerIDs,
			Revision:     rev,
			AppliedRev:   appliedRev,
			PrincipalCnt: principalCount,
		}
		pathInfos[fp.ID] = info
		res.Paths = append(res.Paths, *info)
	}

	// Detect paths previously present on the observed manifest that were removed or disabled.
	if res.ObservedManifest != nil {
		removedIDs := []string{}
		for pid := range res.ObservedManifest.PathRevisions {
			if !includedPaths[pid] {
				removedIDs = append(removedIDs, pid)
			}
		}
		sort.Strings(removedIDs)
		for _, pid := range removedIDs {
			name := pid
			for _, r := range res.ObservedManifest.Routes {
				if r.ID == pid && r.Name != "" {
					name = r.Name
					break
				}
			}
			res.Paths = append(res.Paths, compiledPathChange{
				PathID:     pid,
				Name:       name,
				Exposure:   domain.ForwardingPathExposurePublic,
				Change:     "removed",
				AppliedRev: res.ObservedManifest.PathRevisions[pid],
			})
		}
	}

	res.LogicalPrograms = logicalPrograms
	programs, mergeDiagnostics := mergeSharedListenerPrograms(logicalPrograms)
	res.Diagnostics = append(res.Diagnostics, mergeDiagnostics...)

	res.Compares = proof.Compares
	res.Sets = proof.Sets

	if len(programs) == 0 && len(res.Diagnostics) == 0 {
		res.Status = "unconfigured"
		if res.ObservedManifest != nil && len(res.ObservedManifest.PathRevisions) > 0 {
			res.Status = "pending"
		}
		return res, nil
	}
	if len(res.Diagnostics) > 0 {
		res.Status = "error"
		return res, nil
	}

	// Build deterministic ServerDeploymentIR for this single CoreInstance.
	ir := domain.ServerDeploymentIR{
		SchemaVersion: "1.0",
		ID:            res.DeploymentID,
		Programs:      programs,
	}
	selected, err := h.useEndpointSecurity(&ir, nil)
	if err != nil {
		return nil, err
	}
	if !selected {
		res.Diagnostics = append(res.Diagnostics, "所选平台证书不可用，请重新选择")
		res.Status = "error"
		return res, nil
	}
	// Ensure every principal on a managed adapter has non-empty accounting
	// identity (e.g. for migrated legacy principals that lacked explicit values).
	for i := range ir.Programs {
		for j := range ir.Programs[i].Principals {
			pr := &ir.Programs[i].Principals[j]
			if pr.PolicyRevision == "" {
				pr.PolicyRevision = res.DeploymentID
			}
			if pr.CycleID == "" {
				pr.CycleID = "uncycled"
			}
		}
	}

	// Compute deterministic TopologyRevision from compiled programs + path revisions.
	revPayload, _ := json.Marshal(struct {
		Programs      []domain.ServerProgram `json:"programs"`
		PathRevisions map[string]string      `json:"pathRevisions"`
	}{Programs: ir.Programs, PathRevisions: res.PathRevisions})
	revSum := sha256.Sum256(revPayload)
	ir.TopologyRevision = "comp_" + hex.EncodeToString(revSum[:16])
	res.IR = ir

	if err := serverTLSPlatformDiagnostic(ir); err != nil {
		res.Diagnostics = append(res.Diagnostics, err.Error())
		res.Status = "error"
		return res, nil
	}
	if err := serverTLSValidityDiagnostic(ir, time.Now()); err != nil {
		res.Diagnostics = append(res.Diagnostics, err.Error())
		res.Status = "error"
		return res, nil
	}

	rendered, err := render.DefaultServers().Render(ir)
	if err != nil {
		res.Diagnostics = append(res.Diagnostics, err.Error())
		res.Status = "error"
		return res, nil
	}
	proof.PathRevisions = res.PathRevisions
	if err := h.verifyServerTLSArtifactsWithProof(ir, rendered, proof); err != nil {
		var refusal *publicationRefusal
		if errors.As(err, &refusal) {
			res.Diagnostics = append(res.Diagnostics, refusal.detail)
			res.Status = "error"
			return res, nil
		}
		return nil, err
	}
	geo, err := h.xrayGeoDataForDeployment(ir)
	if err != nil {
		res.Diagnostics = append(res.Diagnostics, err.Error())
		res.Status = "error"
		return res, nil
	}

	// Strip instanceID/ prefix to match controlprotocol.Desired.Artifacts format.
	parts := make([]domain.Artifact, 0, len(rendered)+len(geo[instanceID]))
	prefix := instanceID + "/"
	for _, a := range rendered {
		if strings.HasPrefix(a.Path, prefix) {
			parts = append(parts, domain.Artifact{Path: strings.TrimPrefix(a.Path, prefix), Content: a.Content, Encoding: a.Encoding})
		}
	}
	parts = append(parts, geo[instanceID]...)
	res.Artifacts = parts
	res.GeoData = geo[instanceID]
	res.Compares = proof.Compares
	res.Sets = proof.Sets

	draftFP := serverFingerprint(ir)
	res.Fingerprint = serverPublicationGeoFingerprint(draftFP, ir, geo)

	// Compute diff vs currently desired/observed artifacts.
	var baselineArtifacts []domain.Artifact
	if res.Desired != nil {
		baselineArtifacts = res.Desired.Artifacts
	}
	res.Diff = fleetConfigDiff(baselineArtifacts, parts)

	// Determine status: up-to-date vs queued vs pending.
	nextDigest, err := controlprotocol.ArtifactDigest(parts)
	if err != nil {
		return nil, err
	}
	observedMatches := res.Observation != nil &&
		res.Observation.Phase == controlprotocol.ObservedConformant &&
		res.Observation.NativeChecked &&
		!res.Observation.RecoveryRequired &&
		res.Observation.Observed != nil &&
		res.Observation.Observed.Known &&
		res.Observation.Observed.Quiescent &&
		res.Observation.Observed.Digest == nextDigest &&
		res.ObservedManifest != nil &&
		mapsEqualString(res.ObservedManifest.PathRevisions, res.PathRevisions)

	desiredMatches := res.Desired != nil &&
		res.Desired.Lease.AccessAllowed &&
		res.Desired.Digest == nextDigest &&
		res.DesiredManifest != nil &&
		mapsEqualString(res.DesiredManifest.PathRevisions, res.PathRevisions)

	applyFailed := res.Observation != nil && (res.Observation.Phase == controlprotocol.ApplyFailed ||
		res.Observation.Phase == controlprotocol.ValidationFailed ||
		res.Observation.Phase == controlprotocol.Blocked)

	switch {
	case observedMatches:
		res.Status = "up-to-date"
	case applyFailed:
		res.Status = "apply_failed"
	case desiredMatches:
		res.Status = "queued"
	default:
		res.Status = "pending"
	}

	return res, nil
}

func mapsEqualString(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// filterInstanceProgramPrincipals revalidates every principal on an instance
// program against live unrevoked grants and current account/service overview,
// mirroring refreshFleetPrincipals so disabled, retired, expired,
// quota-exhausted, or de-authorized users are excluded from compiled configs.
func (h *server) filterInstanceProgramPrincipals(
	proof *preparedFleet,
	policies map[string]service.EffectivePolicy,
	prog *domain.ServerProgram,
	pathID string,
	now time.Time,
) error {
	if len(prog.Principals) == 0 {
		return nil
	}
	entriesByAccount := map[string][]PublicEntryGrant{}
	overviewByAccount := map[string]Overview{}
	accepted := make([]domain.ServerPrincipal, 0, len(prog.Principals))
	for _, principal := range prog.Principals {
		if !domain.ValidID(principal.AccountID) || !domain.ValidID(principal.SubjectID) {
			continue
		}
		grants, cached := entriesByAccount[principal.AccountID]
		if !cached {
			rawEntries, err := h.fleetList(proof, store.TenantKind(principal.AccountID, "platform-entries"))
			if err != nil {
				return err
			}
			grants = make([]PublicEntryGrant, 0, len(rawEntries))
			for _, raw := range rawEntries {
				var g PublicEntryGrant
				if err := json.Unmarshal(raw, &g); err != nil {
					return err
				}
				grants = append(grants, g)
			}
			entriesByAccount[principal.AccountID] = grants
		}
		var grant *PublicEntryGrant
		for idx := range grants {
			g := &grants[idx]
			if g.SubjectID == principal.SubjectID && g.CredentialVersion == principal.CredentialVersion && !g.Revoked {
				grant = g
				break
			}
		}
		if grant == nil || grant.UserID != principal.AccountID {
			continue
		}
		routeID := principal.RouteID
		if routeID == "" {
			routeID = pathID
		}
		if routeID != "" && (grant.RouteID != routeID || (grant.PublishedRouteID != "" && grant.PublishedRouteID != routeID)) {
			continue
		}
		ov, cachedOv := overviewByAccount[principal.AccountID]
		if !cachedOv {
			var user domain.User
			if err := h.fleetRead(proof, "users", principal.AccountID, &user, true); err != nil {
				return err
			}
			var account store.Account
			if err := h.fleetRead(proof, "accounts", principal.AccountID, &account, true); err != nil {
				return err
			}
			var entitlement json.RawMessage
			if err := h.fleetRead(proof, "entitlements", principal.AccountID, &entitlement, true); err != nil {
				return err
			}
			if user.ID != principal.AccountID || !user.Enabled || account.Disabled || account.Retired {
				overviewByAccount[principal.AccountID] = Overview{Status: "disabled"}
				continue
			}
			var err error
			ov, err = h.overview(principal.AccountID, now)
			if err != nil {
				return err
			}
			if ov.Service != nil {
				var raw json.RawMessage
				if err := h.fleetRead(proof, "services", ov.Service.ID, &raw, true); err != nil {
					return err
				}
			}
			overviewByAccount[principal.AccountID] = ov
		}
		if ov.Status != "active" {
			continue
		}
		allowed := false
		for _, r := range ov.Routes {
			if r.ID == routeID {
				allowed = true
				break
			}
		}
		if !allowed {
			continue
		}
		policies[principal.AccountID] = ov.EffectivePolicy
		accepted = append(accepted, principal)
	}
	prog.Principals = accepted
	return nil
}
