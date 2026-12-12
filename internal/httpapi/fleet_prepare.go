package httpapi

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"routeweaver/internal/auth"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/fleet"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

type fleetRecord struct {
	Batch                   fleet.Batch                          `json:"batch"`
	Deployment              ServerDeployment                     `json:"deployment"`
	Baselines               map[string]*controlprotocol.Identity `json:"baselines"`
	Enrollments             map[string]Enrollment                `json:"enrollments"`
	ContinuousAuthorityHash string                               `json:"continuousAuthorityHash,omitempty"`
	AuthorizationHash       string                               `json:"authorizationHash"`
	Requests                map[string]string                    `json:"requests"`
}
type preparedFleet struct {
	Rollback                bool
	overlay                 map[string]store.RecordWrite
	Policies                map[string]service.EffectivePolicy
	OwnershipWrites         map[string]instanceOwnership
	LiveDeployment          ServerDeployment
	Plan                    fleet.Plan
	Deployment              ServerDeployment
	Baselines               map[string]*controlprotocol.Desired
	Enrollments             map[string]Enrollment
	Artifacts               map[string][]domain.Artifact
	Routes                  []domain.PublishedRoute
	PathRevisions           map[string]string
	Compares                []store.RecordCompare
	Sets                    []store.RecordSetCompare
	ContinuousAuthorityHash string
	AuthorizationHash       string
}

func (h *server) fleetRead(p *preparedFleet, kind, id string, out any, optional bool) error {
	var raw json.RawMessage
	e := h.s.Get(kind, id, &raw)
	if e == store.ErrNotFound {
		if value, ok := p.overlay[kind+"\x00"+id]; ok {
			p.Compares = append(p.Compares, store.RecordCompare{Kind: kind, ID: id})
			raw, e = json.Marshal(value.Value)
			if e != nil {
				return e
			}
			return json.Unmarshal(raw, out)
		}
	}
	if e == store.ErrNotFound && optional {
		p.Compares = append(p.Compares, store.RecordCompare{Kind: kind, ID: id})
		return nil
	}
	if e != nil {
		return e
	}
	p.Compares = append(p.Compares, store.RecordCompare{Kind: kind, ID: id, Expected: raw, AllowObservationHeartbeatAdvance: kind == "agent-observations"})
	if value, ok := p.overlay[kind+"\x00"+id]; ok {
		raw, e = json.Marshal(value.Value)
		if e != nil {
			return e
		}
	}
	return json.Unmarshal(raw, out)
}
func (h *server) fleetList(p *preparedFleet, kind string) ([]json.RawMessage, error) {
	all, err := h.s.List(kind)
	if err != nil {
		return nil, err
	}
	originals := map[string]json.RawMessage{}
	ids := []string{}
	for _, raw := range all {
		var identity struct {
			ID string `json:"id"`
		}
		if err = json.Unmarshal(raw, &identity); err != nil {
			return nil, err
		}
		if identity.ID == "" {
			return nil, fmt.Errorf("record identity missing in %s", kind)
		}
		originals[identity.ID] = raw
		ids = append(ids, identity.ID)
	}
	p.Sets = append(p.Sets, store.RecordSetCompare{Kind: kind, IDs: ids})
	effective := map[string]json.RawMessage{}
	for id, raw := range originals {
		effective[id] = raw
	}
	for _, write := range p.overlay {
		if write.Kind == kind {
			raw, e := json.Marshal(write.Value)
			if e != nil {
				return nil, e
			}
			effective[write.ID] = raw
		}
	}
	order := make([]string, 0, len(effective))
	for id := range effective {
		order = append(order, id)
	}
	sort.Strings(order)
	result := []json.RawMessage{}
	for _, id := range order {
		var expected any
		if raw, ok := originals[id]; ok {
			expected = raw
		}
		p.Compares = append(p.Compares, store.RecordCompare{Kind: kind, ID: id, Expected: expected})
		result = append(result, effective[id])
	}
	return result, nil
}

func (h *server) prepareFleet(in fleet.Input) (preparedFleet, error) {
	return h.prepareFleetWithOverlay(in, nil)
}

func (h *server) prepareFleetWithOverlay(in fleet.Input, writes []store.RecordWrite) (preparedFleet, error) {
	p := preparedFleet{Rollback: in.Action == "rollback", Policies: map[string]service.EffectivePolicy{}, OwnershipWrites: map[string]instanceOwnership{}, Plan: fleet.Plan{Input: in, Targets: []fleet.Target{}, Supported: true, Diagnostics: []string{}}, Baselines: map[string]*controlprotocol.Desired{}, Enrollments: map[string]Enrollment{}, Artifacts: map[string][]domain.Artifact{}}
	p.overlay = map[string]store.RecordWrite{}
	for _, write := range writes {
		key := write.Kind + "\x00" + write.ID
		if _, exists := p.overlay[key]; exists {
			return p, fmt.Errorf("duplicate overlay record")
		}
		p.overlay[key] = write
	}
	stages, e := fleet.Stages(in)
	if e != nil {
		return p, e
	}
	var live ServerDeployment
	if e = h.fleetRead(&p, "server-deployments", in.DeploymentID, &live, false); e != nil {
		return p, e
	}
	p.LiveDeployment = live
	p.Deployment = live
	historicalGeo := map[string]string{}
	if in.Action == "rollback" {
		var source fleetRecord
		if e = h.fleetRead(&p, "fleet-batches", in.SourceBatchID, &source, false); e != nil {
			return p, e
		}
		if source.Deployment.ID != live.ID || source.Batch.Action == "stop" {
			return p, fmt.Errorf("rollback source must contain configuration for this deployment")
		}
		historical, err := h.fleetView(source)
		if err != nil {
			return p, err
		}
		for _, id := range in.TargetIDs {
			verified := false
			for _, target := range historical.Targets {
				if target.InstanceID == id && target.Status == "succeeded" {
					historicalGeo[id] = target.GeoDataDigest
					verified = true
				}
			}
			if !verified {
				return p, fmt.Errorf("rollback source target %s has no verified successful configuration", id)
			}
		}
		// History supplies topology, never historic grants, credentials or policy leases.
		p.Deployment = source.Deployment
		for i := range p.Deployment.IR.Programs {
			p.Deployment.IR.Programs[i].Principals = nil
			for _, current := range live.IR.Programs {
				if current.Instance.ID == p.Deployment.IR.Programs[i].Instance.ID &&
					current.Listener.ID == p.Deployment.IR.Programs[i].Listener.ID {
					p.Deployment.IR.Programs[i].Principals = append([]domain.ServerPrincipal{}, current.Principals...)
					break
				}
			}
		}
	}
	isInstDeploy := strings.HasPrefix(in.DeploymentID, "instdeploy_")
	deploymentListeners := map[string]bool{}
	for _, prog := range p.Deployment.IR.Programs {
		if prog.Listener.ID != "" {
			deploymentListeners[prog.Listener.ID] = true
		}
	}
	allRoutes, e := h.fleetList(&p, "published-routes")
	if e != nil {
		return p, e
	}
	for _, raw := range allRoutes {
		var route domain.PublishedRoute
		if e = json.Unmarshal(raw, &route); e != nil {
			return p, e
		}
		matched := route.DeploymentID == in.DeploymentID
		if !matched && isInstDeploy {
			for _, epID := range route.EndpointIDs {
				if deploymentListeners[epID] {
					matched = true
					break
				}
			}
		}
		if matched {
			p.Routes = append(p.Routes, route)
		}
	}
	if isInstDeploy && in.Action != "stop" {
		p.PathRevisions, e = h.computeDeploymentPathRevisions(&p, p.Deployment)
		if e != nil {
			return p, e
		}
	}
	// Principal eligibility and resolved forwarding-path inputs form one authority
	// projection for both reviewed creation and subsequent service renewal.
	authStart := len(p.Compares)
	if in.Action != "stop" {
		if e = h.refreshFleetPrincipals(&p); e != nil {
			return p, e
		}
	}
	authorityCompares := fleetOverlayCompares(p.Compares[authStart:], p.overlay)
	p.AuthorizationHash = fleet.Fingerprint(authorityCompares)
	p.ContinuousAuthorityHash, e = continuousAuthorityFingerprint(authorityCompares, p.Policies)
	if e != nil {
		return p, e
	}
	allArtifacts := []domain.Artifact{}
	if in.Action != "stop" {
		if e = serverTLSValidityDiagnostic(p.Deployment.IR, time.Now()); e != nil {
			return p, e
		}
		allArtifacts, e = render.DefaultServers().Render(p.Deployment.IR)
		if e != nil {
			return p, e
		}
		if e = h.verifyServerTLSArtifactsWithProof(p.Deployment.IR, allArtifacts, &p); e != nil {
			return p, e
		}
	}
	geo := map[string][]domain.Artifact{}
	if in.Action != "stop" {
		geo, e = h.xrayGeoDataForDeployment(p.Deployment.IR)
		if e != nil {
			return p, e
		}
	}
	now := time.Now().UTC()
	allUsers := map[string]bool{}
	users, e := h.fleetList(&p, "users")
	if e != nil {
		return p, e
	}
	impacted := map[string]map[string]bool{}
	for _, raw := range users {
		var user domain.User
		if e = json.Unmarshal(raw, &user); e != nil {
			return p, e
		}
		overview, e := h.overview(user.ID, now)
		if e != nil {
			return p, e
		}
		for _, r := range overview.Routes {
			if impacted[r.ID] == nil {
				impacted[r.ID] = map[string]bool{}
			}
			impacted[r.ID][user.ID] = true
		}
	}
	for _, id := range in.TargetIDs {
		var program *domain.ServerProgram
		for i := range p.Deployment.IR.Programs {
			if p.Deployment.IR.Programs[i].Instance.ID == id {
				program = &p.Deployment.IR.Programs[i]
				break
			}
		}
		if program == nil {
			return p, fmt.Errorf("target %s is absent from deployment", id)
		}
		target := fleet.Target{InstanceID: id, NodeID: program.Instance.HostID, Name: program.Instance.Name, AdapterID: program.Instance.AdapterID, CoreVersion: program.Instance.Version, Stage: stages[id], Supported: true, Status: "planned", AffectedRouteIDs: []string{}, Changes: []string{}, Diagnostics: []string{}, Attempts: []fleet.Attempt{}}
		var instance domain.CoreInstance
		if e = h.fleetRead(&p, "core-instances", id, &instance, false); e != nil {
			return p, e
		}
		var host domain.Host
		if e = h.fleetRead(&p, "hosts", instance.HostID, &host, false); e != nil {
			return p, e
		}
		if in.Action == "stop" {
			program.Instance = instance
			target.NodeID = instance.HostID
			target.Name = instance.Name
			target.AdapterID = instance.AdapterID
			target.CoreVersion = instance.Version
		}
		registered := instance
		if !reflect.DeepEqual(registered, program.Instance) {
			return p, fmt.Errorf("target %s no longer matches registered instance; review inventory before rollout", id)
		}
		listenerIDs := map[string]bool{}
		for _, listenerProgram := range p.Deployment.IR.Programs {
			if listenerProgram.Instance.ID != id {
				continue
			}
			listenerIDs[listenerProgram.Listener.ID] = true
			var endpoint domain.ManagedEndpoint
			if e = h.fleetRead(&p, "managed-endpoints", listenerProgram.Listener.ID, &endpoint, in.Action == "stop"); e != nil {
				return p, e
			}
			if in.Action != "stop" && (!reflect.DeepEqual(registered, listenerProgram.Instance) || !reflect.DeepEqual(endpoint, listenerProgram.Listener)) {
				return p, fmt.Errorf("target %s listener %s differs from registered inventory", id, listenerProgram.Listener.ID)
			}
		}
		var enrollment Enrollment
		if e = h.fleetRead(&p, "instance-enrollments", id, &enrollment, true); e != nil {
			return p, e
		}
		p.Enrollments[id] = enrollment
		if enrollment.Revoked || enrollment.Scope.InstanceID != id || enrollment.Scope.NodeID != instance.HostID || !now.Before(enrollment.ExpiresAt) {
			target.Supported = false
			target.Diagnostics = append(target.Diagnostics, "Active scoped enrollment required")
		}
		var old controlprotocol.Desired
		if e = h.fleetRead(&p, "agent-desired", id, &old, true); e != nil {
			return p, e
		}
		ownership, err := h.prepareInstanceOwnership(&p, id, in.DeploymentID, in.Action)
		if err != nil {
			return p, err
		}
		p.OwnershipWrites[id] = ownership
		if old.Generation > 0 {
			copy := old
			p.Baselines[id] = &copy
		}
		parts := []domain.Artifact{}
		for _, a := range allArtifacts {
			if strings.HasPrefix(a.Path, id+"/") {
				parts = append(parts, domain.Artifact{Path: strings.TrimPrefix(a.Path, id+"/"), Content: a.Content})
			}
		}
		if in.Action == "stop" {
			if old.Generation == 0 {
				target.Supported = false
				target.Diagnostics = append(target.Diagnostics, "No accepted runtime package exists for this target")
			} else {
				parts = append([]domain.Artifact{}, old.Artifacts...)
				program.Instance.AdapterID = old.AdapterID
				program.Instance.Version = old.CoreVersion
				target.AdapterID = old.AdapterID
				target.CoreVersion = old.CoreVersion
			}
		}
		if len(geo[id]) != 0 {
			target.GeoDataDigest, e = controlprotocol.ArtifactDigest(geo[id])
			if e != nil {
				return p, e
			}
			parts = append(parts, geo[id]...)
		}
		if in.Action == "rollback" && historicalGeo[id] != target.GeoDataDigest {
			target.Supported = false
			target.Diagnostics = append(target.Diagnostics, "历史 Geo 数据与当前配置不同，请先恢复该版本的数据文件")
		}
		p.Artifacts[id] = parts
		target.Changes = fleet.ChangedArtifacts(old.Artifacts, parts)
		target.ConfigDiff = fleetConfigDiff(old.Artifacts, parts)
		target.CurrentVersion = old.CoreVersion
		affectedRoutes := map[string]string{}
		for _, route := range p.Routes {
			for _, endpointID := range route.EndpointIDs {
				if listenerIDs[endpointID] {
					affectedRoutes[route.ID] = route.Name
					break
				}
			}
		}
		var state controlprotocol.State
		if old.RevisionID != "" {
			if e = h.addFleetManifestRouteImpact(&p, in.DeploymentID, old.Identity(), affectedRoutes); e != nil {
				return p, e
			}
			if e = h.fleetRead(&p, "agent-observations", id, &state, true); e != nil {
				return p, e
			}
			if observed := state.Observed; observed != nil && observed.Known && observed.Scope == enrollment.Scope &&
				state.Phase == controlprotocol.ObservedConformant && state.NativeChecked && !state.RecoveryRequired &&
				observed.RevisionID != old.RevisionID {
				if e = h.addFleetManifestRouteImpact(&p, in.DeploymentID, observed.Identity, affectedRoutes); e != nil {
					return p, e
				}
			}
		}
		target.AffectedRouteNames = affectedRoutes
		affected := map[string]bool{}
		for routeID := range affectedRoutes {
			target.AffectedRouteIDs = append(target.AffectedRouteIDs, routeID)
			for user := range impacted[routeID] {
				affected[user] = true
				allUsers[user] = true
			}
		}
		sort.Strings(target.AffectedRouteIDs)
		target.AffectedUsers = len(affected)
		p.Plan.Supported = p.Plan.Supported && target.Supported
		p.Plan.Targets = append(p.Plan.Targets, target)
	}
	p.Plan.AffectedUsers = len(allUsers)
	p.Plan.Disruption = "Each selected core restarts; existing connections on that core may close. Later stages wait for successful observations."
	if in.Action == "stop" {
		p.Plan.Disruption = "Each selected core stops; all routes using that core become unavailable until an explicitly reviewed start."
	}
	p.Plan.Fingerprint = fleet.Fingerprint(struct {
		Input       fleet.Input
		IR          domain.ServerDeploymentIR
		Baselines   map[string]*controlprotocol.Desired
		Enrollments map[string]Enrollment
		Auth        string
		Targets     []fleet.Target
		Routes      []domain.PublishedRoute
	}{in, p.Deployment.IR, p.Baselines, p.Enrollments, p.AuthorizationHash, p.Plan.Targets, p.Routes})
	return p, nil
}

func (h *server) refreshFleetPrincipals(p *preparedFleet) error {
	var users []domain.User
	if p.Rollback {
		records, err := h.fleetList(p, "users")
		if err != nil {
			return err
		}
		for _, raw := range records {
			var user domain.User
			if err := json.Unmarshal(raw, &user); err != nil {
				return err
			}
			users = append(users, user)
		}
	}
	for i := range p.Deployment.IR.Programs {
		program := &p.Deployment.IR.Programs[i]
		if p.Rollback {
			if err := h.restoreCurrentFleetPrincipals(p, program, users); err != nil {
				return err
			}
		}
		accepted := []domain.ServerPrincipal{}
		for _, principal := range program.Principals {
			// Rebuild from the currently eligible grant. A removed/revoked/replaced
			// historical principal is excluded, never revived by a configuration rollback.
			entries, e := h.fleetList(p, store.TenantKind(principal.AccountID, "platform-entries"))
			if e != nil {
				return e
			}
			var grant *PublicEntryGrant
			for _, raw := range entries {
				var v PublicEntryGrant
				if e = json.Unmarshal(raw, &v); e != nil {
					return e
				}
				if v.SubjectID == principal.SubjectID && v.CredentialVersion == principal.CredentialVersion && !v.Revoked {
					vCopy := v
					grant = &vCopy
				}
			}
			if grant == nil {
				continue
			}
			var user domain.User
			if e = h.fleetRead(p, "users", principal.AccountID, &user, false); e != nil {
				return e
			}
			var account store.Account
			if e = h.fleetRead(p, "accounts", principal.AccountID, &account, true); e != nil {
				return e
			}
			var entitlement json.RawMessage
			if e = h.fleetRead(p, "entitlements", principal.AccountID, &entitlement, true); e != nil {
				return e
			}
			overview, e := h.overview(principal.AccountID, time.Now().UTC())
			if e != nil {
				return e
			}
			if overview.Service != nil {
				var raw json.RawMessage
				if e = h.fleetRead(p, "services", overview.Service.ID, &raw, false); e != nil {
					return e
				}
			}
			allowed := false
			for _, r := range overview.Routes {
				allowed = allowed || r.ID == principal.RouteID
			}
			if overview.Status != "active" || !allowed {
				continue
			}
			var route *domain.PublishedRoute
			for n := range p.Routes {
				if p.Routes[n].ID == principal.RouteID {
					route = &p.Routes[n]
				}
			}
			isInstDeploy := strings.HasPrefix(p.Deployment.ID, "instdeploy_")
			grantMatchesDeployment := grant.DeploymentID == p.Deployment.ID ||
				(isInstDeploy && grant.RouteID == principal.RouteID && grant.PublishedRouteID == principal.RouteID)
			if route == nil || grant.UserID != principal.AccountID || !grantMatchesDeployment {
				return fmt.Errorf("principal has no current published route grant")
			}
			endpoints := []domain.ManagedEndpoint{}
			for _, id := range route.EndpointIDs {
				found := false
				for _, pr := range p.Deployment.IR.Programs {
					if pr.Listener.ID == id {
						endpoints = append(endpoints, pr.Listener)
						found = true
						break
					}
				}
				if !found && isInstDeploy {
					var remoteEP domain.ManagedEndpoint
					if h.fleetRead(p, "managed-endpoints", id, &remoteEP, false) == nil {
						endpoints = append(endpoints, remoteEP)
					}
				}
			}
			if len(endpoints) != len(route.EndpointIDs) {
				return fmt.Errorf("historic configuration no longer contains the authorized published route")
			}
			if isInstDeploy && len(route.EndpointIDs) > 1 {
				// Per-instance deployments compile only the subset of hops hosted on this
				// core instance; validate the grant against this core's local hop directly.
				if program.Listener.ID == route.Path.Entry {
					if grant.RouteAction.Kind != "" {
						principal.Action = grant.RouteAction
					}
					connection, err := domain.PublicPrincipalConnectionForPrograms(*route, program.Listener, p.Deployment.IR.Programs, principal)
					if err != nil {
						return err
					}
					if connectionDigest(connection) != connectionDigest(grant.Connection) {
						return fmt.Errorf("principal credential no longer matches current grant")
					}
				} else {
					var transit *TransitCredentialBinding
					for j := range grant.TransitCredentials {
						if grant.TransitCredentials[j].EndpointID == program.Listener.ID {
							transit = &grant.TransitCredentials[j]
							break
						}
					}
					if transit == nil || !reflect.DeepEqual(transit.Credential, principal.Credential) {
						continue
					}
					principal.Action = transit.Action
				}
				p.Policies[principal.AccountID] = overview.EffectivePolicy
				accepted = append(accepted, principal)
				continue
			}
			action, e := h.publishedPathActionWithProof(p.Deployment.IR, *route, endpoints, p)
			if e != nil {
				return e
			}
			if program.Listener.ID == route.Path.Entry {
				principal.Action = action
				if grant.RouteAction.Kind != "" {
					principal.Action = grant.RouteAction
				}
				if !PublishedPathPrincipalActionMatchesAtEndpoint(p.Deployment.IR, *route, program.Listener.ID, action, principal) {
					return fmt.Errorf("entry principal has no current transit binding")
				}
				connection, err := domain.PublicPrincipalConnectionForPrograms(*route, program.Listener, p.Deployment.IR.Programs, principal)
				if err != nil {
					return err
				}
				if connectionDigest(connection) != connectionDigest(grant.Connection) {
					return fmt.Errorf("principal credential no longer matches current grant")
				}
			} else {
				var transit *TransitCredentialBinding
				for j := range grant.TransitCredentials {
					if grant.TransitCredentials[j].EndpointID == program.Listener.ID {
						transit = &grant.TransitCredentials[j]
						break
					}
				}
				if transit == nil || !reflect.DeepEqual(transit.Credential, principal.Credential) {
					continue
				}
				principal.Action = transit.Action
			}
			if program.Listener.ID != route.Path.Entry && !PublishedPathPrincipalActionMatchesAtEndpoint(p.Deployment.IR, *route, program.Listener.ID, action, principal) {
				return fmt.Errorf("transit principal has no current per-user connector")
			}
			p.Policies[principal.AccountID] = overview.EffectivePolicy
			accepted = append(accepted, principal)
		}
		program.Principals = accepted
		usedTransit := map[string]bool{}
		for _, principal := range accepted {
			if transitConnector(principal.Action.Ref) {
				usedTransit[principal.Action.Ref] = true
			}
		}
		connectors := program.Connectors[:0]
		for _, connector := range program.Connectors {
			if !transitConnector(connector.ID) || usedTransit[connector.ID] {
				connectors = append(connectors, connector)
			}
		}
		program.Connectors = connectors
	}
	return nil
}

// Rollback restores listener topology from the reviewed historic deployment,
// but credentials come only from current, active tenant grants. This allows a
// removed listener to regain still-authorized users without reviving old keys.
func (h *server) restoreCurrentFleetPrincipals(p *preparedFleet, program *domain.ServerProgram, users []domain.User) error {
	known := map[string]bool{}
	for _, principal := range program.Principals {
		known[principal.SubjectID] = true
	}
	routes := map[string]domain.PublishedRoute{}
	for _, route := range p.Routes {
		routes[route.ID] = route
	}
	for _, user := range users {
		overview, err := h.overview(user.ID, time.Now().UTC())
		if err != nil || overview.Status != "active" {
			continue
		}
		allowedRoutes := map[string]bool{}
		for _, route := range overview.Routes {
			allowedRoutes[route.ID] = true
		}
		entries, err := h.fleetList(p, store.TenantKind(user.ID, "platform-entries"))
		if err != nil {
			return err
		}
		for _, raw := range entries {
			var grant PublicEntryGrant
			if err := json.Unmarshal(raw, &grant); err != nil {
				return err
			}
			route, ok := routes[grant.RouteID]
			isInstDeploy := strings.HasPrefix(p.Deployment.ID, "instdeploy_")
			grantMatchesDeployment := grant.DeploymentID == p.Deployment.ID ||
				(isInstDeploy && grant.RouteID == route.ID && grant.PublishedRouteID == route.ID)
			if !ok || grant.Revoked || grant.UserID != user.ID || !grantMatchesDeployment || !allowedRoutes[route.ID] {
				continue
			}
			containsEndpoint := false
			for _, endpointID := range route.EndpointIDs {
				containsEndpoint = containsEndpoint || endpointID == program.Listener.ID
			}
			if !containsEndpoint {
				continue
			}
			credential := domain.PrincipalCredential{}
			var action domain.ActionRef
			if route.Path.Entry == program.Listener.ID {
				credential = principalCredentialFromConnection(grant.Connection, program.Listener.Connection)
				action = grant.RouteAction
			} else {
				var binding *TransitCredentialBinding
				for j := range grant.TransitCredentials {
					if grant.TransitCredentials[j].EndpointID == program.Listener.ID {
						binding = &grant.TransitCredentials[j]
						break
					}
				}
				if binding == nil {
					continue
				}
				credential, action = binding.Credential, binding.Action
			}
			if grant.SubjectID == "" || grant.CredentialVersion == "" || known[grant.SubjectID] {
				continue
			}
			cycleID := "cycle_" + auth.Digest(overview.Cycle.Start.UTC().Format(time.RFC3339Nano))[:32]
			principal := domain.ServerPrincipal{
				SubjectID: grant.SubjectID, AccountID: user.ID, RouteID: route.ID,
				CredentialVersion: grant.CredentialVersion, Credential: credential,
				Action: action, PolicyRevision: p.Deployment.IR.TopologyRevision, CycleID: cycleID,
			}
			program.Principals = append(program.Principals, principal)
			known[principal.SubjectID] = true
		}
	}
	return nil
}

func principalCredentialFromConnection(connection, listener domain.Connection) domain.PrincipalCredential {
	credential := domain.PrincipalCredential{UUID: connection.UUID, Username: connection.Username, Password: connection.Password, Flow: connection.Flow}
	switch listener.Protocol {
	case "shadowsocks":
		credential.UUID, credential.Username, credential.Flow = "", "", ""
		credential.Password = strings.TrimPrefix(connection.Password, listener.Password+":")
	case "snell":
		credential.UUID, credential.Username, credential.Flow, credential.Password = "", "", "", ""
		if connection.Snell != nil {
			credential.Password = connection.Snell.UserKey
		}
	}
	return credential
}

func (h *server) addFleetManifestRouteImpact(p *preparedFleet, deploymentID string, identity controlprotocol.Identity, routes map[string]string) error {
	if identity.RevisionID == "" {
		return nil
	}
	var manifest domain.PublishedManifest
	if err := h.fleetRead(p, "published-manifests", identity.RevisionID, &manifest, true); err != nil {
		return err
	}
	expected := domain.DeploymentIdentity{
		NodeID: identity.NodeID, InstanceID: identity.InstanceID, EnrollmentEpoch: identity.EnrollmentEpoch,
		AdapterID: identity.AdapterID, CoreVersion: identity.CoreVersion, Generation: identity.Generation,
		RevisionID: identity.RevisionID, OperationID: identity.OperationID, Digest: identity.Digest,
	}
	if manifest.DeploymentID != deploymentID || manifest.Identity != expected {
		return nil
	}
	listeners := map[string]bool{}
	for _, listener := range manifest.ListenerManifests() {
		listeners[listener.Program.Listener.ID] = true
	}
	for _, route := range manifest.Routes {
		for _, endpointID := range route.EndpointIDs {
			if listeners[endpointID] {
				if routes[route.ID] == "" {
					routes[route.ID] = route.Name
				}
				break
			}
		}
	}
	return nil
}
