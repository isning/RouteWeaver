package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
)

// The API accepts the selected endpoint sequence, never a client chain. Links
// are generated from stable pairs only after inventory and native forwarding
// intent have both been checked.
type publishedRouteInput struct {
	ID           string                     `json:"id,omitempty" doc:"For updates this must match the path ID."`
	Name         string                     `json:"name"`
	DeploymentID string                     `json:"deploymentId"`
	EndpointIDs  []string                   `json:"endpointIds,omitempty" doc:"Ordered managed listeners. May be derived from explicit hops."`
	Hops         []domain.PublishedRouteHop `json:"hops,omitempty"`
	PublicHost   string                     `json:"publicHost"`
	PublicPort   int                        `json:"publicPort"`
}

func (h *server) registerPublishedRouteAdmin(r chi.Router) {
	r.Get("/published-routes", func(w http.ResponseWriter, r *http.Request) {
		records, e := h.s.List("published-routes")
		if e != nil {
			storeError(w, e)
			return
		}
		out := []publishedRouteView{}
		for _, raw := range records {
			var route domain.PublishedRoute
			if e = json.Unmarshal(raw, &route); e != nil {
				storeError(w, e)
				return
			}
			out = append(out, h.publishedRouteSummary(route, raw))
		}
		writeJSON(w, 200, out)
	})
	save := func(preview bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var in publishedRouteInput
			if !decode(w, r, &in) {
				return
			}
			if e := ensureID(&in.ID); e != nil {
				storeError(w, e)
				return
			}
			if !pathMatches(r, in.ID) {
				fail(w, 400, "id mismatch")
				return
			}
			proof := &preparedFleet{}
			var expected *store.RecordCompare
			if !preview {
				var err error
				expected, err = h.expectedRecord(r, "published-routes", in.ID)
				if err != nil {
					storeError(w, err)
					return
				}
				proof.Compares = append(proof.Compares, *expected)
				if expected.Expected != nil {
					raw, err := json.Marshal(expected.Expected)
					var previous domain.PublishedRoute
					if err != nil {
						fail(w, 500, "cannot read the previous published path")
						return
					}
					// This writer reconstructs the supported route shape. Refuse
					// unknown persisted intent rather than silently dropping it,
					// including fields nested inside paths or connector hops.
					if strictSupported(raw, &previous) != nil {
						fail(w, 422, "stored route contains unsupported fields or shape")
						return
					}
					if len(in.Hops) == 0 && domain.HasExternalHops(previous) {
						fail(w, 422, "explicit hops are required when editing a mixed path; reopen the complete path before saving")
						return
					}
				}
			}
			route, links, e := h.preparePublishedRouteWithProof(in, proof)
			if e != nil {
				fail(w, 422, e.Error())
				return
			}
			if !preview {
				// No legacy chain can share a service identity with a managed published path.
				var legacy domain.Route
				if e = h.fleetRead(proof, "routes", route.ID, &legacy, true); e == nil && legacy.ID != "" {
					fail(w, 409, "identity already belongs to a legacy route")
					return
				} else if e != nil {
					storeError(w, e)
					return
				}
				writes := []store.RecordWrite{{Kind: "published-routes", ID: route.ID, Value: route}}
				for _, link := range links {
					writes = append(writes, store.RecordWrite{Kind: "links", ID: link.ID, Value: link})
				}
				auditCompare, auditWrite, err := newAuditWrite(current(r).Account.ID, "published-route.saved", route.ID)
				if err != nil {
					fail(w, http.StatusServiceUnavailable, "required audit unavailable")
					return
				}
				proof.Compares = append(proof.Compares, auditCompare)
				writes = append(writes, auditWrite)
				if e = h.s.CompareSetsAndPutRecords(proof.Compares, proof.Sets, writes); e != nil {
					storeError(w, e)
					return
				}
			}
			out := h.publishedRouteSummary(route)
			out.Preview = &preview
			writeJSON(w, 200, out)
		}
	}
	r.Post("/published-routes/preview", save(true))
	r.Post("/published-routes", save(false))
	r.Put("/published-routes/{id}", save(false))
	r.Get("/published-routes/{id}/resolve", func(w http.ResponseWriter, r *http.Request) {
		var raw json.RawMessage
		if e := h.s.Get("published-routes", chi.URLParam(r, "id"), &raw); e != nil {
			storeError(w, e)
			return
		}
		var v domain.PublishedRoute
		if e := json.Unmarshal(raw, &v); e != nil {
			storeError(w, e)
			return
		}
		writeJSON(w, 200, h.publishedRouteSummary(v, raw))
	})
	r.Post("/published-routes/{id}/principals", h.savePublishedPrincipal)
	r.Post("/published-routes/{id}/principals/batch", h.savePublishedPrincipalBatch)
	r.Post("/published-routes/{id}/principals/revoke-batch", h.revokePublishedPrincipalBatch)
	h.registerRouteRetarget(r)
	h.registerPathSelection(r)
}

func (h *server) preparePublishedRouteWithProof(in publishedRouteInput, proof *preparedFleet) (domain.PublishedRoute, []domain.Link, error) {
	if len(in.Hops) > 0 && len(in.EndpointIDs) == 0 {
		for _, hop := range in.Hops {
			if hop.Kind == "managed" {
				in.EndpointIDs = append(in.EndpointIDs, hop.EndpointID)
			}
		}
	}
	route := domain.PublishedRoute{ID: in.ID, Name: in.Name, DeploymentID: in.DeploymentID, EndpointIDs: in.EndpointIDs, Hops: in.Hops, PublicHost: in.PublicHost, PublicPort: in.PublicPort}
	if !domain.ValidID(in.ID) || strings.TrimSpace(in.Name) == "" || !domain.ValidID(in.DeploymentID) || len(in.EndpointIDs) == 0 || len(in.EndpointIDs) > 32 {
		return route, nil, fmt.Errorf("stable route identity, name, deployment and selected endpoint path required")
	}
	// Validate the public network address without accepting any user/transit secret.
	if err := domain.ValidateConnection(domain.Connection{Protocol: "socks", Host: in.PublicHost, Port: in.PublicPort}); err != nil {
		return route, nil, err
	}
	var deployment ServerDeployment
	if err := h.fleetRead(proof, "server-deployments", in.DeploymentID, &deployment, false); err != nil {
		return route, nil, err
	}
	graph := domain.RouteGraph{}
	links := []domain.Link{}
	for i, id := range in.EndpointIDs {
		var endpoint domain.ManagedEndpoint
		if err := h.fleetRead(proof, "managed-endpoints", id, &endpoint, false); err != nil {
			return route, nil, fmt.Errorf("selected endpoint missing: %s", id)
		}
		var instance domain.CoreInstance
		if err := h.fleetRead(proof, "core-instances", endpoint.InstanceID, &instance, false); err != nil {
			return route, nil, err
		}
		var host domain.Host
		if err := h.fleetRead(proof, "hosts", instance.HostID, &host, false); err != nil {
			return route, nil, err
		}
		graph.Endpoints = append(graph.Endpoints, endpoint)
		if i > 0 {
			sum := sha256.Sum256([]byte(in.EndpointIDs[i-1] + "\x00" + id))
			links = append(links, domain.Link{ID: "path_" + hex.EncodeToString(sum[:16]), From: in.EndpointIDs[i-1], To: id})
		}
	}
	route.Path = domain.RoutePath{ID: route.ID, Entry: in.EndpointIDs[0], Exit: in.EndpointIDs[len(in.EndpointIDs)-1], Links: []string{}}
	for _, link := range links {
		route.Path.Links = append(route.Path.Links, link.ID)
	}
	if _, err := domain.ResolvePublishedRouteHops(route); err != nil {
		return route, nil, err
	}
	for _, link := range links {
		var existing domain.Link
		if err := h.fleetRead(proof, "links", link.ID, &existing, true); err != nil {
			return route, nil, err
		}
		if existing.ID != "" && existing != link {
			return route, nil, store.ErrConflict
		}
	}
	graph.Links = links
	endpoints, err := domain.ResolvePath(graph, route.Path)
	if err != nil {
		return route, nil, err
	}
	for _, endpoint := range endpoints {
		if endpoint.RequiresTLSClientCertificate() {
			return route, nil, fmt.Errorf("published routes do not support listener client certificate authentication")
		}
	}
	if err = domain.ValidatePublishedEntrySecurity(route, endpoints[0].Connection); err != nil {
		return route, nil, err
	}

	if _, err = h.publishedPathActionWithProof(deployment.IR, route, endpoints, proof); err != nil {
		return route, nil, err
	}
	return route, links, nil
}

// publishedPathAction proves the selected simple path against the actual server
// default forwarding. Per-user branching is at the public ingress; transit
// must have one explicit, unambiguous next hop. Arbitrary policy graphs cannot
// silently masquerade as the selected linear route.
func (h *server) publishedPathAction(ir domain.ServerDeploymentIR, route domain.PublishedRoute, endpoints []domain.ManagedEndpoint) (domain.ActionRef, error) {
	return h.publishedPathActionWithProof(ir, route, endpoints, &preparedFleet{})
}

// publishedPathRefusal marks only a completed pure path proof's refusal.
// Dependency read failures retain their original operational error identity.
type publishedPathRefusal struct{ cause error }

func (e *publishedPathRefusal) Error() string { return e.cause.Error() }
func (e *publishedPathRefusal) Unwrap() error { return e.cause }

func (h *server) publishedPathActionWithProof(ir domain.ServerDeploymentIR, route domain.PublishedRoute, endpoints []domain.ManagedEndpoint, proof *preparedFleet) (domain.ActionRef, error) {
	dialConnections := make([]domain.Connection, len(endpoints))
	for i, endpoint := range endpoints {
		dialConnections[i] = endpoint.Connection
		if i == 0 || endpoint.Connection.Host != "0.0.0.0" && endpoint.Connection.Host != "::" {
			continue
		}
		// A wildcard is a listener bind, never a dial destination. Only the
		// endpoint's registered host may replace it, as in the UI path compiler.
		var instance domain.CoreInstance
		if err := h.fleetRead(proof, "core-instances", endpoint.InstanceID, &instance, false); err != nil {
			return domain.ActionRef{}, err
		}
		var host domain.Host
		if err := h.fleetRead(proof, "hosts", instance.HostID, &host, false); err != nil {
			return domain.ActionRef{}, err
		}
		dialConnections[i].Host = host.Address
	}
	action, err := verifyPublishedPath(ir, route, endpoints, dialConnections)
	if err != nil {
		return action, &publishedPathRefusal{cause: err}
	}
	return action, nil
}

// PublishedPathPrincipalActionMatches accepts the verified shared path action
// or its credential-isolated per-user connector to a principal-authenticated
// terminal listener.
func PublishedPathPrincipalActionMatches(ir domain.ServerDeploymentIR, route domain.PublishedRoute, action domain.ActionRef, principal domain.ServerPrincipal) bool {
	return PublishedPathPrincipalActionMatchesAtEndpoint(ir, route, route.Path.Entry, action, principal)
}

func PublishedPathPrincipalActionMatchesAtEndpoint(ir domain.ServerDeploymentIR, route domain.PublishedRoute, endpointID string, entryAction domain.ActionRef, principal domain.ServerPrincipal) bool {
	if principal.RouteID != route.ID {
		return false
	}
	endpoints := make([]domain.ManagedEndpoint, 0, len(route.EndpointIDs))
	for _, id := range route.EndpointIDs {
		var found *domain.ManagedEndpoint
		for i := range ir.Programs {
			if ir.Programs[i].Listener.ID == id {
				copy := ir.Programs[i].Listener
				found = &copy
				break
			}
		}
		if found == nil {
			return false
		}
		endpoints = append(endpoints, *found)
	}
	index := -1
	for i, endpoint := range endpoints {
		if endpoint.ID == endpointID {
			index = i
			break
		}
	}
	if index < 0 {
		return false
	}
	if index == len(endpoints)-1 {
		return principal.Action == (domain.ActionRef{Kind: "direct"})
	}
	baseAction := entryAction
	if index > 0 {
		var err error
		baseAction, err = routeActionAtEndpoint(ir, endpoints, index, principal.SubjectID)
		if err != nil {
			return false
		}
	}
	var source *domain.ServerProgram
	for i := range ir.Programs {
		if ir.Programs[i].Listener.ID == endpointID {
			source = &ir.Programs[i]
			break
		}
	}
	if source == nil {
		return false
	}
	target := endpoints[index+1]
	if target.Authentication != "principals" {
		return principal.Action == baseAction && !transitConnector(principal.Action.Ref)
	}
	if principal.Action.Kind != "forward" || principal.Action.Ref != transitConnectorID(principal.SubjectID, target.ID) || baseAction.Kind != "forward" {
		return false
	}
	connectors := source.Connectors
	if len(source.Egress) > 0 {
		if len(source.Egress) != 1 || len(source.Connectors) != 0 {
			return false
		}
		connectors = []domain.ServerConnector{{ID: "egress-1", Connection: source.Egress[0]}}
	}
	var base, perUser *domain.ServerConnector
	for i := range connectors {
		if connectors[i].ID == baseAction.Ref {
			base = &connectors[i]
		}
		if connectors[i].ID == principal.Action.Ref {
			perUser = &connectors[i]
		}
	}
	if base == nil || perUser == nil || perUser.Via != base.Via || !sameTransitEndpointOrIngress(base.Connection, target) {
		return false
	}
	var targetProgram *domain.ServerProgram
	for i := range ir.Programs {
		if ir.Programs[i].Listener.ID == target.ID {
			targetProgram = &ir.Programs[i]
			break
		}
	}
	if targetProgram == nil {
		return false
	}
	var targetPrincipal *domain.ServerPrincipal
	for i := range targetProgram.Principals {
		candidate := &targetProgram.Principals[i]
		if candidate.SubjectID == principal.SubjectID && candidate.AccountID == principal.AccountID && candidate.RouteID == principal.RouteID && candidate.CredentialVersion == principal.CredentialVersion {
			targetPrincipal = candidate
			break
		}
	}
	if targetPrincipal == nil {
		return false
	}
	expected, err := domain.ConnectionWithPrincipalCredential(stripTransitPrincipalCredential(base.Connection), targetPrincipal.Credential)
	return err == nil && reflect.DeepEqual(expected, perUser.Connection)
}

func stripTransitPrincipalCredential(c domain.Connection) domain.Connection {
	c.UUID = ""
	c.Flow = ""
	c.Username = ""
	if c.Protocol == "shadowsocks" && domain.ShadowsocksUserKeySize(c.Method) > 0 {
		if sharedKey, _, ok := strings.Cut(c.Password, ":"); ok {
			c.Password = sharedKey
		}
	} else if c.Protocol != "shadowsocks" && c.Protocol != "snell" {
		c.Password = ""
	}
	if c.Snell != nil {
		options := *c.Snell
		options.UserKey = ""
		c.Snell = &options
	}
	return c
}

func principalTransitConnectionMatches(source, target *domain.ServerProgram, route domain.PublishedRoute, principal domain.ServerPrincipal, targetEndpoint domain.ManagedEndpoint, baseAction domain.ActionRef) bool {
	if source == nil || target == nil || target.Listener.Authentication != "principals" || principal.RouteID != route.ID || principal.Action.Kind != "forward" || principal.Action.Ref != transitConnectorID(principal.SubjectID, targetEndpoint.ID) {
		return false
	}
	var perUser *domain.ServerConnector
	for i := range source.Connectors {
		if source.Connectors[i].ID == principal.Action.Ref {
			perUser = &source.Connectors[i]
			break
		}
	}
	if perUser == nil || !sameTransitEndpointOrIngress(perUser.Connection, target.Listener) || baseAction.Kind != "forward" {
		return false
	}
	var base *domain.ServerConnector
	for i := range source.Connectors {
		if source.Connectors[i].ID == baseAction.Ref {
			base = &source.Connectors[i]
			break
		}
	}
	if base == nil && baseAction.Ref == "egress-1" && len(source.Egress) == 1 {
		base = &domain.ServerConnector{ID: "egress-1", Connection: source.Egress[0]}
	}
	if base == nil || base.Via != perUser.Via || !sameTransitEndpointOrIngress(base.Connection, target.Listener) {
		return false
	}
	var targetPrincipal *domain.ServerPrincipal
	for i := range target.Principals {
		candidate := &target.Principals[i]
		if candidate.SubjectID == principal.SubjectID && candidate.AccountID == principal.AccountID && candidate.RouteID == principal.RouteID && candidate.CredentialVersion == principal.CredentialVersion {
			targetPrincipal = candidate
			break
		}
	}
	if targetPrincipal == nil {
		return false
	}
	expected, err := domain.ConnectionWithPrincipalCredential(stripTransitPrincipalCredential(base.Connection), targetPrincipal.Credential)
	match := err == nil && reflect.DeepEqual(expected, perUser.Connection)
	return match
}

func verifyPublishedPath(ir domain.ServerDeploymentIR, route domain.PublishedRoute, endpoints []domain.ManagedEndpoint, dialConnections []domain.Connection) (domain.ActionRef, error) {
	if domain.HasExternalHops(route) {
		return verifyExplicitPublishedPath(ir, route, endpoints, dialConnections)
	}
	action := domain.ActionRef{Kind: "direct"}
	for i, endpoint := range endpoints {
		var program *domain.ServerProgram
		for j := range ir.Programs {
			if ir.Programs[j].Listener.ID == endpoint.ID {
				program = &ir.Programs[j]
				break
			}
		}
		if program == nil || program.Listener.InstanceID != endpoint.InstanceID {
			return action, fmt.Errorf("selected endpoint has no deployment program")
		}
		if !sameListenerNetwork(program.Listener.Connection, endpoint.Connection) {
			return action, fmt.Errorf("deployment listener differs from registered endpoint")
		}
		nextAction := program.DefaultAction
		connectors := program.Connectors
		if len(program.Egress) > 0 {
			if len(connectors) > 0 || len(program.Egress) != 1 {
				return action, fmt.Errorf("selected path requires a single next-hop connector per program")
			}
			connectors = []domain.ServerConnector{{ID: "egress-1", Connection: program.Egress[0]}}
			nextAction = domain.ActionRef{Kind: "forward", Ref: "egress-1"}
		} else if nextAction.Kind == "" {
			nextAction = domain.ActionRef{Kind: "direct"}
		}
		for _, rule := range program.Rules {
			// Rules that only reject traffic do not change the selected forwarding
			// path. Other conditional actions are representable only when they keep
			// the same next hop as the listener default.
			if rule.Action.Kind == "reject" || rule.Action == nextAction {
				continue
			}
			return action, fmt.Errorf("selected path has conditional forwarding; use an explicit unambiguous path")
		}
		if i == len(endpoints)-1 {
			for _, principal := range program.Principals {
				if principal.RouteID == route.ID && principal.Action != (domain.ActionRef{Kind: "direct"}) {
					return action, fmt.Errorf("terminal transit principal must use direct egress")
				}
			}
		}
		// Authenticated listeners select the next hop per principal. Transit
		// connectors are account-specific; an unreferenced shared template can
		// establish the route before the first account is provisioned.
		managedAdapter := render.IsManagedServerAdapter(program.Instance.AdapterID)
		if len(endpoints) == 1 && i == 0 && managedAdapter {
			nextAction = domain.ActionRef{Kind: "direct"}
		} else if i < len(endpoints)-1 && (i == 0 || program.Listener.Authentication == "principals") && managedAdapter {
			sharedMatches := []domain.ServerConnector{}
			principalMatches := []domain.ServerConnector{}
			for _, connector := range connectors {
				if connector.Via == "" && sameTransitListenerNetwork(connector.Connection, dialConnections[i+1]) {
					if transitConnector(connector.ID) {
						principalMatches = append(principalMatches, connector)
					} else {
						sharedMatches = append(sharedMatches, connector)
					}
				}
			}
			if len(sharedMatches) == 1 {
				nextAction = domain.ActionRef{Kind: "forward", Ref: sharedMatches[0].ID}
			} else if len(sharedMatches) == 0 && len(principalMatches) > 0 {
				sort.Slice(principalMatches, func(a, b int) bool { return principalMatches[a].ID < principalMatches[b].ID })
				nextAction = domain.ActionRef{Kind: "forward", Ref: principalMatches[0].ID}
			} else {
				return action, fmt.Errorf("selected public path requires exactly one matching next-hop connector")
			}
		}
		if i == len(endpoints)-1 {
			if nextAction.Kind != "direct" || nextAction.Ref != "" {
				return action, fmt.Errorf("selected exit must terminate at direct egress")
			}
		} else {
			if nextAction.Kind != "forward" {
				return action, fmt.Errorf("selected hop does not forward to next endpoint")
			}
			found := false
			for _, connector := range connectors {
				if connector.ID == nextAction.Ref && connector.Via == "" && sameTransitListenerNetwork(connector.Connection, dialConnections[i+1]) {
					found = true
				}
			}
			if !found {
				return action, fmt.Errorf("selected next hop does not match deployed connector or has hidden detour")
			}
			if len(program.Principals) > 0 {
				var targetProgram *domain.ServerProgram
				for j := range ir.Programs {
					if ir.Programs[j].Listener.ID == endpoints[i+1].ID {
						targetProgram = &ir.Programs[j]
						break
					}
				}
				for _, principal := range program.Principals {
					if principal.RouteID != route.ID {
						continue
					}
					if targetProgram != nil && targetProgram.Listener.Authentication == "principals" {
						if !principalTransitConnectionMatches(program, targetProgram, route, principal, endpoints[i+1], nextAction) {
							return action, fmt.Errorf("route principal has no matching per-user connector for the next listener")
						}
					} else if principal.Action != nextAction {
						return action, fmt.Errorf("route principal action differs from the selected next hop")
					}
				}
			}
		}
		if i == 0 {
			action = nextAction
		}
	}
	return action, nil
}
func sameListenerNetwork(a, b domain.Connection) bool {
	if a.Protocol == "shadowsocks" && b.Protocol == "shadowsocks" {
		if a.Method != b.Method {
			return false
		}
		if domain.ShadowsocksUserKeySize(a.Method) > 0 {
			aShared, _, _ := strings.Cut(a.Password, ":")
			bShared, _, _ := strings.Cut(b.Password, ":")
			if aShared == "" || aShared != bShared {
				return false
			}
			a.Password = ""
			b.Password = ""
		}
	}
	a.UUID = ""
	a.Flow = ""
	a.Username = ""
	if a.Protocol != "shadowsocks" {
		a.Password = ""
	}
	if a.Snell != nil {
		copy := *a.Snell
		copy.UserKey = ""
		a.Snell = &copy
	}
	b.UUID = ""
	b.Flow = ""
	b.Username = ""
	if b.Protocol != "shadowsocks" {
		b.Password = ""
	}
	if b.Snell != nil {
		copy := *b.Snell
		copy.UserKey = ""
		b.Snell = &copy
	}
	return reflect.DeepEqual(a, b)
}

// Only names and stable identities cross this read-model boundary. Programs
// contain credentials and server-only material and must never be serialized.
type publishedPathHopSummary struct {
	EndpointID        string `json:"endpointId,omitempty"`
	Kind              string `json:"kind,omitempty"`
	ConnectorID       string `json:"connectorId,omitempty"`
	ProgramEndpointID string `json:"programEndpointId,omitempty"`
	Name              string `json:"name,omitempty"`
	MetadataState     string `json:"metadataState"`
}
type publishedPathSummary struct {
	Hops []publishedPathHopSummary `json:"hops"`
}

func summarizePublishedPath(ids []string, programs []domain.ServerProgram) publishedPathSummary {
	summary := publishedPathSummary{Hops: make([]publishedPathHopSummary, 0, len(ids))}
	for _, id := range ids {
		hop := publishedPathHopSummary{EndpointID: id, MetadataState: "unavailable"}
		matches := 0
		for _, program := range programs {
			if program.Listener.ID == id {
				matches++
				hop.Name = program.Listener.Name
			}
		}
		if matches == 1 {
			hop.MetadataState = "snapshot"
		} else {
			hop.Name = ""
		}
		summary.Hops = append(summary.Hops, hop)
	}
	return summary
}

// Mixed summaries preserve every declared hop without serializing dial values.
func summarizePublishedRoute(route domain.PublishedRoute, programs []domain.ServerProgram) publishedPathSummary {
	if len(route.Hops) == 0 {
		return summarizePublishedPath(route.EndpointIDs, programs)
	}
	summary := publishedPathSummary{Hops: []publishedPathHopSummary{}}
	owner := ""
	for _, selected := range route.Hops {
		if selected.Kind == "managed" {
			owner = selected.EndpointID
			hop := summarizePublishedPath([]string{owner}, programs).Hops[0]
			hop.Kind = "managed"
			summary.Hops = append(summary.Hops, hop)
			continue
		}
		hop := publishedPathHopSummary{Kind: selected.Kind, ConnectorID: selected.ConnectorID, ProgramEndpointID: owner, MetadataState: "unavailable"}
		matches := 0
		for _, program := range programs {
			if program.Listener.ID != owner {
				continue
			}
			connectors, _, err := publishedProgramConnectors(program)
			if err == nil && connectors[selected.ConnectorID].ID != "" {
				matches++
			}
		}
		if matches == 1 {
			hop.MetadataState = "snapshot"
			hop.Name = selected.ConnectorID
		}
		summary.Hops = append(summary.Hops, hop)
	}
	return summary
}

type effectivePublishedRouteView struct {
	PublicHost  string                     `json:"publicHost"`
	PublicPort  int                        `json:"publicPort"`
	EndpointIDs []string                   `json:"endpointIds"`
	Fingerprint string                     `json:"fingerprint"`
	Hops        []domain.PublishedRouteHop `json:"hops"`
	Path        publishedPathSummary       `json:"path"`
}

type publishedRouteView struct {
	RevisionToken  string                       `json:"revisionToken"`
	ID             string                       `json:"id"`
	Name           string                       `json:"name"`
	DeploymentID   string                       `json:"deploymentId"`
	Path           domain.RoutePath             `json:"path"`
	EndpointIDs    []string                     `json:"endpointIds"`
	Hops           []domain.PublishedRouteHop   `json:"hops"`
	SavedPath      publishedPathSummary         `json:"savedPath"`
	PublicHost     string                       `json:"publicHost"`
	PublicPort     int                          `json:"publicPort"`
	Status         string                       `json:"status" enum:"draft,queued,effective"`
	Diagnostics    []string                     `json:"diagnostics"`
	Fingerprint    string                       `json:"fingerprint"`
	PendingChanges bool                         `json:"pendingChanges"`
	Effective      *effectivePublishedRouteView `json:"effective"`
	Preview        *bool                        `json:"preview,omitempty"`
}

func (h *server) publishedRouteSummary(route domain.PublishedRoute, stored ...json.RawMessage) publishedRouteView {
	var revisionValue any = route
	if len(stored) == 1 {
		revisionValue = stored[0]
	}
	status := "draft"
	diagnostics := []string{}
	fingerprint := ""
	pendingChanges := false
	var effective *effectivePublishedRouteView
	var deployment ServerDeployment
	var fp domain.ForwardingPath
	if err := h.s.Get("forwarding-paths", route.ID, &fp); err == nil {
		hosts, instances, endpoints, invErr := h.loadPathInventoryMaps()
		if invErr == nil {
			pv := h.buildForwardingPathView(fp, nil, hosts, instances, endpoints)
			fingerprint = pv.PathRevision
			diagnostics = append(diagnostics, pv.Diagnostics...)
			switch pv.Status {
			case "effective":
				status = "effective"
			case "queued":
				status = "queued"
			default:
				status = "draft"
			}
			pendingChanges = pv.PendingChanges
			nodes, _ := h.loadNodeMap()
			if progs, synthErr := synthesizePathPrograms(fp, instances, endpoints, hosts, nodes); synthErr == nil {
				deployment.IR.Programs = progs
			}
		}
	} else if e := h.s.Get("server-deployments", route.DeploymentID, &deployment); e == nil {
		fingerprint = serverFingerprint(deployment.IR)
		for _, program := range deployment.IR.Programs {
			if program.Listener.ID != route.Path.Entry {
				continue
			}
			var desired controlprotocol.Desired
			if h.s.Get("agent-desired", program.Instance.ID, &desired) != nil || !desired.Lease.AccessAllowed {
				continue
			}
			var queued domain.PublishedManifest
			if h.s.Get("published-manifests", desired.RevisionID, &queued) != nil || queued.DeploymentID != route.DeploymentID {
				continue
			}
			for _, listener := range queued.ListenerManifests() {
				if listener.Program.Listener.ID != route.Path.Entry {
					continue
				}
				for _, snapshot := range listener.Routes {
					if snapshot.ID == route.ID && snapshot.Path.Entry == route.Path.Entry {
						status = "queued"
						break
					}
				}
			}
		}
	} else {
		diagnostics = append(diagnostics, "Deployment is missing")
	}
	// Applied evidence is independent of the current deployment draft.
	if bundle, e := h.appliedPublishedPathBundle(route.ID); e == nil {
		applied := bundle.Entry
		for _, snapshot := range applied.Routes {
			if snapshot.ID != route.ID {
				continue
			}
			status = "effective"
			appliedFP := applied.Fingerprint
			if rev := applied.PathRevisions[route.ID]; rev != "" {
				appliedFP = rev
			}
			effective = &effectivePublishedRouteView{
				PublicHost: snapshot.PublicHost, PublicPort: snapshot.PublicPort, EndpointIDs: snapshot.EndpointIDs,
				Fingerprint: appliedFP, Hops: snapshot.Hops, Path: summarizePublishedRoute(snapshot, bundle.Programs),
			}
			pendingChanges = fingerprint != appliedFP || route.PublicHost != snapshot.PublicHost || route.PublicPort != snapshot.PublicPort || !samePublishedRouteSnapshot(route, snapshot)
			if len(applied.PathRevisions) == 0 && route.DeploymentID != snapshot.DeploymentID {
				pendingChanges = true
			}
		}
	}
	return publishedRouteView{
		RevisionToken: h.recordRevision("published-routes", route.ID, revisionValue),
		ID:            route.ID, Name: route.Name, DeploymentID: route.DeploymentID, Path: route.Path,
		EndpointIDs: route.EndpointIDs, Hops: route.Hops, SavedPath: summarizePublishedRoute(route, deployment.IR.Programs),
		PublicHost: route.PublicHost, PublicPort: route.PublicPort, Status: status, Diagnostics: diagnostics,
		Fingerprint: fingerprint, PendingChanges: pendingChanges, Effective: effective,
	}
}
