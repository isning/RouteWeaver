package httpapi

import (
	"encoding/json"
	"errors"
	"reflect"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/fleet"
	"routeweaver/internal/store"
	"time"
)

// Current state follows ordered reports; the operation archive retains its
// first exact success so a later process stop cannot rewrite rollout history.
func (h *server) recordAgentObservation(desired controlprotocol.Desired, enrollment Enrollment, state controlprotocol.State) error {
	var current controlprotocol.State
	var currentRaw json.RawMessage
	var expectedCurrent any
	if err := h.s.Get("agent-observations", desired.InstanceID, &currentRaw); err == nil {
		if err := json.Unmarshal(currentRaw, &current); err != nil {
			return err
		}
		expectedCurrent = currentRaw
	} else if err != store.ErrNotFound {
		return err
	}
	compares := []store.RecordCompare{{Kind: "agent-desired", ID: desired.InstanceID, Expected: desired}, {Kind: "instance-enrollments", ID: desired.InstanceID, Expected: enrollment}, {Kind: "agent-observations", ID: desired.InstanceID, Expected: expectedCurrent}}
	if current.Desired != nil && current.Desired.Scope == enrollment.Scope && current.ReportSequence != 0 {
		if state.ReportSequence < current.ReportSequence {
			return store.ErrConflict
		}
		if state.ReportSequence == current.ReportSequence {
			if !reflect.DeepEqual(state, current) {
				return store.ErrConflict
			}
			// An exact retry neither refreshes receipt time nor rewrites history.
			return h.s.CompareAndPutRecords(compares, nil)
		}
	}
	var archived controlprotocol.State
	e := h.s.Get("agent-operation-observations", desired.OperationID, &archived)
	if e != nil && e != store.ErrNotFound {
		return e
	}
	var expected any
	if e == nil {
		expected = archived
	}
	retained := state
	identity := desired.Identity()
	success := fleet.Outcome(desired.Action, fleet.Attempt{Identity: &identity}, &archived, time.Now().UTC()).Status == "succeeded"
	if success {
		retained = archived
	}
	writes := []store.RecordWrite{{Kind: "agent-observations", ID: desired.InstanceID, Value: state}, {Kind: "agent-operation-observations", ID: desired.OperationID, Value: retained}}
	if !success {
		writes = append(writes, store.RecordWrite{Kind: "agent-operation-received", ID: desired.OperationID, Value: time.Now().UTC()})
	}
	compares = append(compares, store.RecordCompare{Kind: "agent-operation-observations", ID: desired.OperationID, Expected: expected})
	if err := h.s.CompareAndPutRecords(compares, writes); err != nil {
		return err
	}
	h.wakeup.notifyObservation(desired.InstanceID)
	if state.Phase == controlprotocol.ObservedConformant && state.NativeChecked && !state.RecoveryRequired {
		h.reconcileAppliedInstanceDeployment(desired)
	}
	return nil
}

// closeSupersededBudgetsForDesired settles expired unclosed connection leases
// from prior runtime generations on desired.InstanceID once desired.OperationID
// has been confirmed active.
func (h *server) closeSupersededBudgetsForDesired(desired controlprotocol.Desired, now time.Time) {
	if h == nil || h.s == nil {
		return
	}
	var activatedAt time.Time
	if err := h.s.Get("agent-operation-received", desired.OperationID, &activatedAt); err == nil && !activatedAt.IsZero() {
		_ = h.s.CloseSupersededInstanceBudgets(desired.InstanceID, activatedAt, now)
	}
}

func (h *server) sweepConformantSupersededBudgets(now time.Time) {
	if h == nil || h.s == nil {
		return
	}
	raws, err := h.s.List("agent-desired")
	if err != nil {
		return
	}
	for _, raw := range raws {
		var desired controlprotocol.Desired
		if json.Unmarshal(raw, &desired) != nil || desired.InstanceID == "" {
			continue
		}
		var obs controlprotocol.State
		if h.s.Get("agent-observations", desired.InstanceID, &obs) != nil {
			continue
		}
		if obs.Phase == controlprotocol.ObservedConformant && obs.NativeChecked && !obs.RecoveryRequired && obs.Desired != nil && *obs.Desired == desired.Identity() {
			h.closeSupersededBudgetsForDesired(desired, now)
		}
	}
}

// reconcileAppliedInstanceDeployment synchronizes user PublicEntryGrants and
// same-credential published Outputs once a ForwardingPath's InstanceDeployment
// manifest is confirmed applied across all hops. Credential rotations (where
// CredentialVersion changed) remain strictly gated on explicit user review.
func (h *server) reconcileAppliedInstanceDeployment(desired controlprotocol.Desired) {
	h.closeSupersededBudgetsForDesired(desired, time.Now().UTC())
	var manifest domain.PublishedManifest
	if err := h.s.Get("published-manifests", desired.RevisionID, &manifest); err != nil || len(manifest.PathRevisions) == 0 {
		return
	}
	appliedBundles := map[string]appliedPathBundle{}
	for _, route := range manifest.Routes {
		if _, seen := appliedBundles[route.ID]; seen {
			continue
		}
		if bundle, err := h.appliedPublishedPathBundle(route.ID); err == nil {
			appliedBundles[route.ID] = bundle
		}
	}
	if len(appliedBundles) == 0 {
		return
	}
	userRaws, err := h.s.List("users")
	if err != nil {
		return
	}
	for _, uRaw := range userRaws {
		var u domain.User
		if json.Unmarshal(uRaw, &u) != nil || u.ID == "" {
			continue
		}
		entryRaws, err := h.s.TenantList(u.ID, "platform-entries")
		if err != nil {
			continue
		}
		tenantKind := store.TenantKind(u.ID, "platform-entries")
		versionKind := store.TenantKind(u.ID, "entry-versions")
		grantsByID := map[string]PublicEntryGrant{}
		for _, eRaw := range entryRaws {
			var grant PublicEntryGrant
			if json.Unmarshal(eRaw, &grant) != nil || grant.ID == "" || grant.Revoked {
				continue
			}
			if grant.PublishedRouteID != "" {
				if bundle, ok := appliedBundles[grant.PublishedRouteID]; ok {
					if conn, route, rErr := domain.ResolvePublishedPrincipal(bundle.Entry, grant.SubjectID, grant.UserID, grant.RouteID, grant.CredentialVersion); rErr == nil {
						nextName := grant.Name
						if route.Name != "" && grant.OutputID == "" {
							nextName = route.Name
						}
						if !reflect.DeepEqual(grant.Connection, conn) || grant.Name != nextName {
							updated := grant
							updated.Connection = conn
							updated.Name = nextName
							compares := []store.RecordCompare{{Kind: tenantKind, ID: grant.ID, Expected: eRaw}}
							writes := []store.RecordWrite{{Kind: tenantKind, ID: grant.ID, Value: updated}}
							verID := grant.ID + ":" + grant.CredentialVersion
							var exactVerRaw json.RawMessage
							verErr := h.s.Get(versionKind, verID, &exactVerRaw)
							if verErr == nil {
								compares = append(compares, store.RecordCompare{Kind: versionKind, ID: verID, Expected: exactVerRaw})
								writes = append(writes, store.RecordWrite{Kind: versionKind, ID: verID, Value: connectionDigest(conn)})
							} else if errors.Is(verErr, store.ErrNotFound) {
								compares = append(compares, store.RecordCompare{Kind: versionKind, ID: verID, Expected: nil})
								writes = append(writes, store.RecordWrite{Kind: versionKind, ID: verID, Value: connectionDigest(conn)})
							}
							if (verErr == nil || errors.Is(verErr, store.ErrNotFound)) && h.s.CompareAndPutRecords(compares, writes) == nil {
								grant = updated
							}
						}
					}
				}
			}
			grantsByID[grant.ID] = grant
		}

		outRaws, err := h.s.TenantList(u.ID, "outputs")
		if err != nil {
			continue
		}
		for _, oRaw := range outRaws {
			var out Output
			if json.Unmarshal(oRaw, &out) != nil || out.ID == "" || out.Status != "published" || out.Token == "" || len(out.PlatformDependencies) == 0 {
				continue
			}
			touchesAppliedRoute := false
			sameCredentials := true
			needsConnectionRefresh := false
			for _, dep := range out.PlatformDependencies {
				g, ok := grantsByID[dep.ID]
				if !ok || g.Revoked || g.RouteID != dep.RouteID || g.CredentialVersion != dep.CredentialVersion {
					sameCredentials = false
					break
				}
				if _, applied := appliedBundles[dep.RouteID]; applied {
					touchesAppliedRoute = true
				}
				if connectionDigest(g.Connection) != dep.ConnectionDigest {
					needsConnectionRefresh = true
				}
			}
			if !touchesAppliedRoute || !sameCredentials || !needsConnectionRefresh {
				continue
			}
			inputs := newTemplateInputs(h.s)
			prepared, prepErr := h.prepareOutput(u.ID, out, inputs)
			if prepErr != nil {
				continue
			}
			refreshed := out
			refreshed.PlatformDependencies = prepared.output.PlatformDependencies
			_ = h.s.CompareInputsAndPutWithToken(
				store.TenantKind(u.ID, "outputs"),
				out.ID,
				out,
				refreshed,
				"feeds",
				out.TokenDigest,
				refreshed.TokenDigest,
				u.ID+"/"+out.ID,
				inputs.compares(),
				inputs.sets,
			)
		}
	}
}

// reconcileForwardingPathOutputIfEligible refreshes a published Output in place
// when all changed platform dependencies are confirmed ForwardingPath routes
// whose CredentialVersion is unchanged (i.e. an operator updated endpoint
// port/host/ingress without rotating user credentials).
func (h *server) reconcileForwardingPathOutputIfEligible(owner string, out *Output) bool {
	if out == nil || out.Status != "published" || out.Token == "" || len(out.PlatformDependencies) == 0 {
		return false
	}
	grants := make([]PublicEntryGrant, len(out.PlatformDependencies))
	grantRaws := make([]json.RawMessage, len(out.PlatformDependencies))
	fpRoutes := map[string]domain.ForwardingPath{}
	fpInstanceIDs := map[string]bool{}
	for i, dep := range out.PlatformDependencies {
		var gRaw json.RawMessage
		if h.s.TenantGet(owner, "platform-entries", dep.ID, &gRaw) != nil {
			return false
		}
		var g PublicEntryGrant
		if json.Unmarshal(gRaw, &g) != nil {
			return false
		}
		if g.Revoked || g.RouteID != dep.RouteID || g.CredentialVersion != dep.CredentialVersion || g.PublishedRouteID == "" {
			return false
		}
		grants[i] = g
		grantRaws[i] = gRaw
		if _, seen := fpRoutes[dep.RouteID]; !seen {
			var fp domain.ForwardingPath
			if h.s.Get("forwarding-paths", dep.RouteID, &fp) == nil {
				fpRoutes[dep.RouteID] = fp
				for _, epID := range fp.ManagedEndpointIDs() {
					var ep domain.ManagedEndpoint
					if h.s.Get("managed-endpoints", epID, &ep) == nil && ep.InstanceID != "" {
						fpInstanceIDs[ep.InstanceID] = true
					}
				}
			}
		}
	}
	if len(fpRoutes) == 0 {
		return false
	}
	now := time.Now().UTC()
	for instID := range fpInstanceIDs {
		var d controlprotocol.Desired
		if h.s.Get("agent-desired", instID, &d) != nil || d.InstanceID == "" {
			continue
		}
		var obs controlprotocol.State
		if h.s.Get("agent-observations", instID, &obs) == nil &&
			obs.Phase == controlprotocol.ObservedConformant &&
			obs.NativeChecked &&
			!obs.RecoveryRequired &&
			obs.Observed != nil &&
			obs.Observed.Identity == d.Identity() {
			h.closeSupersededBudgetsForDesired(d, now)
		}
	}
	needsRefresh := false
	for i, dep := range out.PlatformDependencies {
		g := grants[i]
		resolved, err := h.probeEffectivePublishedGrant(g)
		if err != nil {
			return false
		}
		if connectionDigest(resolved) != dep.ConnectionDigest {
			if _, ok := fpRoutes[dep.RouteID]; !ok {
				return false
			}
			needsRefresh = true
			if connectionDigest(g.Connection) != connectionDigest(resolved) {
				tenantKind := store.TenantKind(owner, "platform-entries")
				versionKind := store.TenantKind(owner, "entry-versions")
				updated := g
				updated.Connection = resolved
				compares := []store.RecordCompare{{Kind: tenantKind, ID: g.ID, Expected: grantRaws[i]}}
				writes := []store.RecordWrite{{Kind: tenantKind, ID: g.ID, Value: updated}}
				verID := g.ID + ":" + g.CredentialVersion
				var exactVerRaw json.RawMessage
				verErr := h.s.Get(versionKind, verID, &exactVerRaw)
				if verErr == nil {
					compares = append(compares, store.RecordCompare{Kind: versionKind, ID: verID, Expected: exactVerRaw})
					writes = append(writes, store.RecordWrite{Kind: versionKind, ID: verID, Value: connectionDigest(resolved)})
				} else if errors.Is(verErr, store.ErrNotFound) {
					compares = append(compares, store.RecordCompare{Kind: versionKind, ID: verID, Expected: nil})
					writes = append(writes, store.RecordWrite{Kind: versionKind, ID: verID, Value: connectionDigest(resolved)})
				}
				if verErr == nil || errors.Is(verErr, store.ErrNotFound) {
					_ = h.s.CompareAndPutRecords(compares, writes)
				}
			}
		}
	}
	if !needsRefresh {
		return false
	}
	inputs := newTemplateInputs(h.s)
	prepared, err := h.prepareOutput(owner, *out, inputs)
	if err != nil {
		return false
	}
	refreshed := *out
	refreshed.PlatformDependencies = prepared.output.PlatformDependencies
	if h.s.CompareInputsAndPutWithToken(
		store.TenantKind(owner, "outputs"),
		out.ID,
		*out,
		refreshed,
		"feeds",
		out.TokenDigest,
		refreshed.TokenDigest,
		owner+"/"+out.ID,
		inputs.compares(),
		inputs.sets,
	) != nil {
		return false
	}
	*out = refreshed
	return true
}
