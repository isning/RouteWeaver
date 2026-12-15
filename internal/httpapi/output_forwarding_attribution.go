package httpapi

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"routeweaver/internal/auth"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

type plannedOutputAttribution struct {
	Attribution         *outputAttribution
	Overlay             map[string]PublicEntryGrant
	BestEffortUnapplied bool
	ExpectedPolicy      *service.EffectivePolicy
	NewBindings         []store.EntryAdmissionBinding
	ExtraCompares       []store.RecordCompare
	ExtraWrites         []store.RecordWrite
	AffectedInstances   []string
}

type eligibleAttributionTarget struct {
	baseID       string
	baseGrant    PublicEntryGrant
	pathID       string
	deploymentID string
	route        domain.PublishedRoute
	entryEP      domain.ManagedEndpoint
	entryInst    domain.CoreInstance
	epList       []domain.ManagedEndpoint
}

type mutablePathState struct {
	fp      domain.ForwardingPath
	raw     json.RawMessage
	changed bool
}

func (h *server) planOutputAttribution(owner string, candidate Output, existing *outputAttribution, inputs *templateInputs) (*plannedOutputAttribution, error) {
	plan := &plannedOutputAttribution{}
	if !domain.ValidID(owner) || !domain.ValidID(candidate.ID) {
		return plan, nil
	}
	var p Profile
	if err := inputs.TenantGet(owner, "profiles", candidate.ProfileID, &p); err != nil {
		return plan, nil
	}
	if len(p.PlatformEntryIDs) == 0 && (existing == nil || len(existing.Grants) == 0) {
		return plan, nil
	}

	hosts, instances, endpoints, hostRaws, instanceRaws, endpointRaws, err := h.loadPathInventoryMapsWithRaws()
	if err != nil {
		return nil, err
	}
	existingPathRaws, err := h.s.List("forwarding-paths")
	if err != nil {
		return nil, err
	}
	siblingRawByID := map[string]json.RawMessage{}
	siblingEndpointsByID := map[string][]string{}
	usedCredOwners := map[string]map[string]string{}
	recordCredOwner := func(endpointID, credKey, ownerKey string) {
		if endpointID == "" || credKey == "" {
			return
		}
		if usedCredOwners[endpointID] == nil {
			usedCredOwners[endpointID] = map[string]string{}
		}
		usedCredOwners[endpointID][credKey] = ownerKey
	}
	for _, pRaw := range existingPathRaws {
		var fp domain.ForwardingPath
		if err := json.Unmarshal(pRaw, &fp); err != nil {
			return nil, err
		}
		if fp.ID == "" {
			continue
		}
		siblingRawByID[fp.ID] = pRaw
		for _, hop := range fp.Hops {
			if hop.Kind != domain.PublishedHopManaged || hop.EndpointID == "" {
				continue
			}
			siblingEndpointsByID[fp.ID] = append(siblingEndpointsByID[fp.ID], hop.EndpointID)
			if ep, ok := endpoints[hop.EndpointID]; ok {
				for _, pr := range hop.Principals {
					key := principalCredentialIdentityKey(ep.Connection.Protocol, pr.Credential)
					recordCredOwner(ep.ID, key, fp.ID+"\x00"+pr.SubjectID)
				}
			}
		}
	}

	pathsByID := map[string]*mutablePathState{}
	loadPath := func(pathID string) (*mutablePathState, error) {
		if st, ok := pathsByID[pathID]; ok {
			return st, nil
		}
		raw, ok := siblingRawByID[pathID]
		if !ok {
			return nil, store.ErrNotFound
		}
		var fp domain.ForwardingPath
		if err := json.Unmarshal(raw, &fp); err != nil {
			return nil, err
		}
		st := &mutablePathState{fp: fp, raw: raw}
		pathsByID[pathID] = st
		return st, nil
	}

	seenBase := map[string]bool{}
	eligible := []eligibleAttributionTarget{}
	for _, baseID := range p.PlatformEntryIDs {
		if !domain.ValidID(baseID) || seenBase[baseID] {
			continue
		}
		seenBase[baseID] = true
		var baseGrant PublicEntryGrant
		if err := inputs.TenantGet(owner, "platform-entries", baseID, &baseGrant); err != nil {
			return plan, nil
		}
		if baseGrant.Revoked || baseGrant.OutputID != "" || baseGrant.StaticPrincipal || baseGrant.PublishedRouteID == "" {
			continue
		}
		routeID := baseGrant.PublishedRouteID
		st, err := loadPath(routeID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return nil, err
		}
		fp := resolveForwardingPathAddresses(st.fp, endpoints, instances, hosts)
		if fp.Exposure != "" && fp.Exposure != domain.ForwardingPathExposurePublic {
			continue
		}
		route := fp.ToPublishedRoute()
		if len(route.EndpointIDs) == 0 {
			continue
		}
		epList := make([]domain.ManagedEndpoint, 0, len(route.EndpointIDs))
		allFound := true
		for _, eid := range route.EndpointIDs {
			ep, ok := endpoints[eid]
			if !ok {
				allFound = false
				break
			}
			epList = append(epList, ep)
		}
		if !allFound {
			continue
		}
		entryEP := epList[0]
		entryInst, ok := instances[entryEP.InstanceID]
		if !ok {
			continue
		}
		if !supportsManagedMultiPrincipal(entryInst, entryEP) {
			continue
		}
		eligible = append(eligible, eligibleAttributionTarget{
			baseID:       baseID,
			baseGrant:    baseGrant,
			pathID:       fp.ID,
			deploymentID: domain.PathDeploymentID(fp.ID),
			route:        route,
			entryEP:      entryEP,
			entryInst:    entryInst,
			epList:       epList,
		})
	}

	// Check if existing per-subscription sub-grants can be reused without churn.
	if existing != nil && domain.ValidID(existing.Revision) && len(existing.Grants) > 0 && len(existing.Grants) == len(eligible) {
		reusable := true
		seenSub := map[string]bool{}
		for _, target := range eligible {
			subID, ok := existing.Grants[target.baseID]
			if !ok || !domain.ValidID(subID) || seenSub[subID] {
				reusable = false
				break
			}
			seenSub[subID] = true
			var subGrant PublicEntryGrant
			if err := inputs.TenantGet(owner, "platform-entries", subID, &subGrant); err != nil {
				reusable = false
				break
			}
			if subGrant.Revoked || subGrant.ID != subID || subGrant.UserID != owner ||
				subGrant.OutputID != candidate.ID || subGrant.OutputRevision != existing.Revision ||
				subGrant.RouteID != target.baseGrant.RouteID || subGrant.PublishedRouteID != target.baseGrant.PublishedRouteID ||
				(subGrant.ParentGrantID != "" && subGrant.ParentGrantID != target.baseID) {
				reusable = false
				break
			}
			st, err := loadPath(target.pathID)
			if err != nil || len(st.fp.Hops) == 0 || !principalExists(st.fp.Hops[0].Principals, subGrant.SubjectID, subGrant.RouteID) {
				reusable = false
				break
			}
		}
		if reusable {
			plan.Attribution = existing
			plan.BestEffortUnapplied = true
			return plan, nil
		}
	}

	now := time.Now().UTC()
	fencedCompares := map[string]bool{}
	addCompare := func(c store.RecordCompare) {
		k := c.Kind + "\x00" + c.ID
		if !fencedCompares[k] {
			fencedCompares[k] = true
			plan.ExtraCompares = append(plan.ExtraCompares, c)
		}
	}

	tenantEntryKind := store.TenantKind(owner, "platform-entries")
	versionKind := store.TenantKind(owner, "entry-versions")

	// 1. Revoke any superseded sub-grants from existing.Attribution.
	if existing != nil && len(existing.Grants) > 0 {
		oldSubIDs := make([]string, 0, len(existing.Grants))
		seenOld := map[string]bool{}
		for _, subID := range existing.Grants {
			if domain.ValidID(subID) && !seenOld[subID] {
				seenOld[subID] = true
				oldSubIDs = append(oldSubIDs, subID)
			}
		}
		sort.Strings(oldSubIDs)
		for _, subID := range oldSubIDs {
			var raw json.RawMessage
			if err := h.s.Get(tenantEntryKind, subID, &raw); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					continue
				}
				return nil, err
			}
			var oldGrant PublicEntryGrant
			if err := json.Unmarshal(raw, &oldGrant); err != nil {
				return nil, err
			}
			if oldGrant.OutputID != candidate.ID {
				continue
			}
			addCompare(store.RecordCompare{Kind: tenantEntryKind, ID: subID, Expected: raw})
			if oldGrant.PublishedRouteID != "" && !oldGrant.Revoked && oldGrant.SubjectID != "" {
				if st, err := loadPath(oldGrant.PublishedRouteID); err == nil {
					if stripPrincipalFromForwardingPath(&st.fp, oldGrant.SubjectID, oldGrant.RouteID, oldGrant.TransitCredentials) {
						st.changed = true
						st.fp.UpdatedAt = now
					}
				} else if !errors.Is(err, store.ErrNotFound) {
					return nil, err
				}
			}
			if !oldGrant.Revoked {
				oldGrant.Revoked = true
				auditCmp, auditWr, err := newAuditWrite(owner, "entry.revoked", owner+":"+oldGrant.ID)
				if err != nil {
					return nil, err
				}
				addCompare(auditCmp)
				plan.ExtraWrites = append(plan.ExtraWrites,
					store.RecordWrite{Kind: tenantEntryKind, ID: oldGrant.ID, Value: oldGrant},
					auditWr,
				)
			}
		}
	}

	// 2. Mint fresh isolated per-output sub-grants for all eligible ForwardingPath entries.
	if len(eligible) > 0 {
		overview, err := h.overview(owner, now)
		if err != nil {
			return nil, err
		}
		if overview.Status != "active" {
			return nil, fmt.Errorf("platform service access is inactive")
		}
		policy := overview.EffectivePolicy
		plan.ExpectedPolicy = &policy

		revTok, err := auth.Token()
		if err != nil {
			return nil, err
		}
		attrRev := "or_" + revTok
		grantsMap := make(map[string]string, len(eligible))
		overlay := make(map[string]PublicEntryGrant, len(eligible))

		nodes, err := h.loadNodeMap()
		if err != nil {
			return nil, err
		}
		rates, err := h.s.Rates()
		if err != nil {
			return nil, err
		}
		issuedCredSeen := map[string]string{}
		cycleID := "cycle_" + auth.Digest(overview.Cycle.Start.UTC().Format(time.RFC3339Nano))[:32]

		for _, target := range eligible {
			if !policy.AllowsRoute(target.route.ID) {
				return nil, fmt.Errorf("platform route is not entitled")
			}
			tok, err := auth.Token()
			if err != nil {
				return nil, err
			}
			subGrantID := "og_" + tok[:24]
			credVer := "out_" + tok[:24]
			subTok, err := auth.Token()
			if err != nil {
				return nil, err
			}
			subjectID := "sub_" + subTok

			cred, err := generateFreshPrincipalCredential(target.entryEP)
			if err != nil {
				return nil, err
			}
			if domain.PrincipalUsesUsername(target.entryEP.Connection.Protocol) && cred.Username == "" {
				cred.Username = subjectID
			}
			issuedID := target.entryInst.ID + ":" + auth.Digest(issuedPrincipalCredentialIdentityKey(target.entryEP.Connection.Protocol, cred))
			if issuedCredSeen[issuedID] != "" {
				return nil, fmt.Errorf("duplicate generated principal credential")
			}
			var prevIssued string
			if err := h.s.Get("issued-principal-credentials", issuedID, &prevIssued); err == nil {
				return nil, fmt.Errorf("generated principal credential collided with prior credential")
			} else if !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
			issuedCredSeen[issuedID] = subjectID

			st, err := loadPath(target.pathID)
			if err != nil {
				return nil, err
			}
			selfOwnerKey := st.fp.ID + "\x00" + subjectID
			if entryKey := principalCredentialIdentityKey(target.entryEP.Connection.Protocol, cred); entryKey != "" {
				if prior, taken := usedCredOwners[target.entryEP.ID][entryKey]; taken && prior != selfOwnerKey {
					return nil, fmt.Errorf("entry listener credential collision")
				}
				recordCredOwner(target.entryEP.ID, entryKey, selfOwnerKey)
			}

			hopOwnedConnectors := make([]map[string]bool, len(st.fp.Hops))
			for i, hop := range st.fp.Hops {
				if hop.Kind != domain.PublishedHopManaged {
					continue
				}
				owned := make(map[string]bool, len(hop.Connectors))
				for _, c := range hop.Connectors {
					if strings.HasPrefix(c.ID, "hop_") {
						continue
					}
					if _, isGlobal := nodes[c.ID]; isGlobal {
						continue
					}
					owned[c.ID] = true
				}
				hopOwnedConnectors[i] = owned
			}

			resolvedFP := resolveForwardingPathAddresses(st.fp, endpoints, instances, hosts)
			synthesized, err := synthesizePathPrograms(resolvedFP, instances, endpoints, hosts, nodes)
			if err != nil {
				return nil, err
			}
			tempIR := domain.ServerDeploymentIR{
				SchemaVersion:    "1.0",
				ID:               domain.PathDeploymentID(st.fp.ID),
				TopologyRevision: "temp",
				Programs:         synthesized,
			}
			defaultAction := tempIR.Programs[0].DefaultAction
			if defaultAction.Kind == "" {
				defaultAction = domain.ActionRef{Kind: "direct"}
			}
			policyRev := "pathpol_" + auth.Digest(st.fp.ID + "\x00" + credVer)[:24]
			principal := domain.ServerPrincipal{
				SubjectID:         subjectID,
				AccountID:         owner,
				RouteID:           target.route.ID,
				CredentialVersion: credVer,
				Credential:        cred,
				Action:            defaultAction,
				PolicyRevision:    policyRev,
				CycleID:           cycleID,
			}
			clientConn, err := domain.PublicPrincipalConnectionForPrograms(target.route, target.entryEP, tempIR.Programs, principal)
			if err != nil {
				return nil, err
			}
			var transitBindings []TransitCredentialBinding
			var transitRecords []issuedTransitCredential
			if len(target.epList) >= 2 {
				entryAction, err := resolveForwardingPathTransitEntryAction(tempIR, target.epList, subjectID, defaultAction)
				if err != nil {
					return nil, err
				}
				action, bindings, issued, err := h.provisionPublishedTransit(&tempIR, target.route, target.epList, principal, entryAction)
				if err != nil {
					return nil, err
				}
				lastProg := &tempIR.Programs[len(tempIR.Programs)-1]
				if lastProg.Listener.Authentication == "principals" {
					exitAction := lastProg.DefaultAction
					if exitAction.Kind == "" {
						exitAction = domain.ActionRef{Kind: "direct"}
					}
					setRoutePrincipalAction(lastProg, principal, exitAction)
					for bi := range bindings {
						if bindings[bi].EndpointID == lastProg.Listener.ID {
							bindings[bi].Action = exitAction
						}
					}
				}
				for _, rec := range issued {
					if tEP, ok := endpoints[rec.EndpointID]; ok {
						if tKey := principalCredentialIdentityKey(tEP.Connection.Protocol, rec.Credential); tKey != "" {
							if prior, taken := usedCredOwners[tEP.ID][tKey]; taken && prior != selfOwnerKey {
								return nil, fmt.Errorf("transit listener credential collision")
							}
							recordCredOwner(tEP.ID, tKey, selfOwnerKey)
						}
					}
				}
				principal.Action = action
				transitBindings = bindings
				transitRecords = issued
			}
			tempIR.Programs[0].Principals = append(tempIR.Programs[0].Principals, principal)

			progByEndpoint := map[string]domain.ServerProgram{}
			for _, prog := range tempIR.Programs {
				progByEndpoint[prog.Listener.ID] = prog
			}
			for i := range st.fp.Hops {
				if st.fp.Hops[i].Kind != domain.PublishedHopManaged {
					continue
				}
				if prog, ok := progByEndpoint[st.fp.Hops[i].EndpointID]; ok {
					st.fp.Hops[i].Principals = prog.Principals
					owned := hopOwnedConnectors[i]
					persisted := make([]domain.ServerConnector, 0, len(prog.Connectors))
					for _, c := range prog.Connectors {
						if strings.HasPrefix(c.ID, "hop_") {
							continue
						}
						if _, isGlobal := nodes[c.ID]; isGlobal {
							continue
						}
						if transitConnector(c.ID) || owned[c.ID] {
							persisted = append(persisted, c)
						}
					}
					if len(persisted) == 0 {
						persisted = nil
					}
					st.fp.Hops[i].Connectors = persisted
				}
			}
			st.fp.UpdatedAt = now
			st.changed = true
			routeAction := principal.Action

			grantName := target.baseGrant.Name
			if grantName == "" {
				grantName = target.route.Name
			}
			subGrant := PublicEntryGrant{
				ID:                 subGrantID,
				ParentGrantID:      target.baseID,
				OutputID:           candidate.ID,
				OutputRevision:     attrRev,
				PublishedRouteID:   target.route.ID,
				SubjectID:          subjectID,
				DeploymentID:       target.deploymentID,
				UserID:             owner,
				RouteID:            target.route.ID,
				Name:               grantName,
				CredentialVersion:  credVer,
				Connection:         clientConn,
				RouteAction:        routeAction,
				TransitCredentials: transitBindings,
			}
			grantsMap[target.baseID] = subGrantID
			overlay[subGrantID] = subGrant

			plan.NewBindings = append(plan.NewBindings, store.EntryAdmissionBinding{
				ID:                subjectID,
				InstanceID:        target.entryInst.ID,
				EntryID:           target.entryEP.ID,
				SubjectID:         subjectID,
				UserID:            owner,
				RouteID:           target.route.ID,
				GrantID:           subGrant.ID,
				CredentialVersion: credVer,
				OutputID:          candidate.ID,
				OutputRevision:    attrRev,
			})

			rateID := ""
			rateAt := time.Time{}
			for _, rate := range rates {
				if rate.RouteID == target.route.ID && !rate.EffectiveAt.After(now) && rate.EffectiveAt.After(rateAt) {
					rateID = rate.ID
					rateAt = rate.EffectiveAt
				}
			}
			meter := store.MeterBinding{
				ID:               subjectID,
				InstanceID:       target.entryInst.ID,
				SubjectID:        subjectID,
				UserID:           owner,
				RouteID:          target.route.ID,
				PolicyRevision:   policyRev,
				CycleID:          cycleID,
				MeasurementLayer: entrypolicy.MeasurementLayer,
				LedgerMode:       "admission-budget",
				RateID:           rateID,
				EffectiveAt:      now,
			}
			meterRecord, err := store.MeterBindingRecord(meter)
			if err != nil {
				return nil, err
			}
			versionID := subGrant.ID + ":" + credVer
			addCompare(store.RecordCompare{Kind: tenantEntryKind, ID: subGrant.ID, Expected: nil})
			addCompare(store.RecordCompare{Kind: versionKind, ID: versionID, Expected: nil})
			addCompare(store.RecordCompare{Kind: meterRecord.Kind, ID: meterRecord.ID, Expected: nil})
			addCompare(store.RecordCompare{Kind: "issued-principal-credentials", ID: issuedID, Expected: nil})

			plan.ExtraWrites = append(plan.ExtraWrites,
				store.RecordWrite{Kind: tenantEntryKind, ID: subGrant.ID, Value: subGrant},
				store.RecordWrite{Kind: versionKind, ID: versionID, Value: connectionDigest(clientConn)},
				meterRecord,
				store.RecordWrite{Kind: "issued-principal-credentials", ID: issuedID, Value: subjectID},
			)

			for _, rec := range transitRecords {
				transitProto := ""
				if tEP, ok := endpoints[rec.EndpointID]; ok {
					transitProto = tEP.Connection.Protocol
				}
				keys := []string{issuedPrincipalCredentialIdentityKey(transitProto, rec.Credential)}
				if domain.PrincipalUsesUsername(transitProto) && rec.Credential.Password != "" {
					keys = append(keys, "password:"+rec.Credential.Password)
				}
				for _, k := range keys {
					transitID := rec.InstanceID + ":" + auth.Digest(k)
					if seenSub := issuedCredSeen[transitID]; seenSub != "" {
						if seenSub != subjectID {
							return nil, fmt.Errorf("duplicate generated transit credential")
						}
						continue
					}
					var prevTransit string
					if err := h.s.Get("issued-principal-credentials", transitID, &prevTransit); err == nil {
						return nil, fmt.Errorf("generated transit credential collided with prior credential")
					} else if !errors.Is(err, store.ErrNotFound) {
						return nil, err
					}
					issuedCredSeen[transitID] = subjectID
					addCompare(store.RecordCompare{Kind: "issued-principal-credentials", ID: transitID, Expected: nil})
					plan.ExtraWrites = append(plan.ExtraWrites, store.RecordWrite{Kind: "issued-principal-credentials", ID: transitID, Value: subjectID})
				}
				if rec.Managed {
					plan.NewBindings = append(plan.NewBindings, store.EntryAdmissionBinding{
						ID:                subjectID,
						InstanceID:        rec.InstanceID,
						EntryID:           rec.EndpointID,
						SubjectID:         subjectID,
						UserID:            owner,
						RouteID:           target.route.ID,
						GrantID:           subGrant.ID,
						CredentialVersion: credVer,
						OutputID:          candidate.ID,
						OutputRevision:    attrRev,
						TransitRelay:      true,
					})
				}
			}
		}

		plan.Attribution = &outputAttribution{
			Revision: attrRev,
			Grants:   grantsMap,
		}
		plan.Overlay = overlay
		plan.BestEffortUnapplied = true
	}

	// 3. Emit compares/writes for modified ForwardingPaths (+ inventory fences).
	affectedInstances := map[string]bool{}
	affectedEndpoints := map[string]bool{}
	modifiedPaths := map[string]bool{}
	pathKeys := make([]string, 0, len(pathsByID))
	for pid := range pathsByID {
		pathKeys = append(pathKeys, pid)
	}
	sort.Strings(pathKeys)
	for _, pid := range pathKeys {
		st := pathsByID[pid]
		if !st.changed {
			continue
		}
		modifiedPaths[pid] = true
		addCompare(store.RecordCompare{Kind: "forwarding-paths", ID: pid, Expected: st.raw})
		resolved := resolveForwardingPathAddresses(st.fp, endpoints, instances, hosts)
		st.fp.PublicHost = resolved.PublicHost
		st.fp.PublicPort = resolved.PublicPort
		plan.ExtraWrites = append(plan.ExtraWrites, store.RecordWrite{Kind: "forwarding-paths", ID: pid, Value: st.fp})
		if st.fp.Enabled && (st.fp.Exposure == "" || st.fp.Exposure == domain.ForwardingPathExposurePublic) {
			var existingRouteRaw json.RawMessage
			var expectedRoute any
			if err := h.s.Get("published-routes", pid, &existingRouteRaw); err == nil {
				expectedRoute = existingRouteRaw
			} else if !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
			addCompare(store.RecordCompare{Kind: "published-routes", ID: pid, Expected: expectedRoute})
			plan.ExtraWrites = append(plan.ExtraWrites, store.RecordWrite{Kind: "published-routes", ID: pid, Value: st.fp.ToPublishedRoute()})
		}
		for _, epID := range siblingEndpointsByID[pid] {
			affectedEndpoints[epID] = true
			if ep, ok := endpoints[epID]; ok && ep.InstanceID != "" && st.fp.Enabled {
				affectedInstances[ep.InstanceID] = true
			}
		}
	}

	for epID := range affectedEndpoints {
		if epRaw, ok := endpointRaws[epID]; ok {
			addCompare(store.RecordCompare{Kind: "managed-endpoints", ID: epID, Expected: epRaw})
		}
		if ep, ok := endpoints[epID]; ok && ep.InstanceID != "" {
			if instRaw, ok := instanceRaws[ep.InstanceID]; ok {
				addCompare(store.RecordCompare{Kind: "core-instances", ID: ep.InstanceID, Expected: instRaw})
			}
			if inst, ok := instances[ep.InstanceID]; ok && inst.HostID != "" {
				if hostRaw, ok := hostRaws[inst.HostID]; ok {
					addCompare(store.RecordCompare{Kind: "hosts", ID: inst.HostID, Expected: hostRaw})
				}
			}
		}
	}
	for otherID, otherRaw := range siblingRawByID {
		if modifiedPaths[otherID] {
			continue
		}
		for _, epID := range siblingEndpointsByID[otherID] {
			if affectedEndpoints[epID] {
				addCompare(store.RecordCompare{Kind: "forwarding-paths", ID: otherID, Expected: otherRaw})
				break
			}
		}
	}

	for instID := range affectedInstances {
		plan.AffectedInstances = append(plan.AffectedInstances, instID)
	}
	sort.Strings(plan.AffectedInstances)
	return plan, nil
}

// planOutputAttributionRevocation builds atomic compare/write records to mark
// all isolated sub-grants owned by out as Revoked and strip their principals
// and transit connectors from ForwardingPaths.
func (h *server) planOutputAttributionRevocation(owner string, out Output) ([]store.RecordCompare, []store.RecordWrite, []string, error) {
	if out.Attribution == nil || len(out.Attribution.Grants) == 0 {
		return nil, nil, nil, nil
	}
	tenantEntryKind := store.TenantKind(owner, "platform-entries")
	subIDs := make([]string, 0, len(out.Attribution.Grants))
	seen := map[string]bool{}
	for _, subID := range out.Attribution.Grants {
		if domain.ValidID(subID) && !seen[subID] {
			seen[subID] = true
			subIDs = append(subIDs, subID)
		}
	}
	sort.Strings(subIDs)

	var compares []store.RecordCompare
	var writes []store.RecordWrite
	pathsByID := map[string]*mutablePathState{}
	now := time.Now().UTC()

	for _, subID := range subIDs {
		var raw json.RawMessage
		if err := h.s.Get(tenantEntryKind, subID, &raw); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return nil, nil, nil, err
		}
		var g PublicEntryGrant
		if err := json.Unmarshal(raw, &g); err != nil {
			return nil, nil, nil, err
		}
		if g.OutputID != out.ID {
			continue
		}
		compares = append(compares, store.RecordCompare{Kind: tenantEntryKind, ID: subID, Expected: raw})
		if g.PublishedRouteID != "" && !g.Revoked && g.SubjectID != "" {
			st := pathsByID[g.PublishedRouteID]
			if st == nil {
				var pRaw json.RawMessage
				if err := h.s.Get("forwarding-paths", g.PublishedRouteID, &pRaw); err == nil {
					var fp domain.ForwardingPath
					if err := json.Unmarshal(pRaw, &fp); err != nil {
						return nil, nil, nil, err
					}
					st = &mutablePathState{fp: fp, raw: pRaw}
					pathsByID[g.PublishedRouteID] = st
				} else if !errors.Is(err, store.ErrNotFound) {
					return nil, nil, nil, err
				}
			}
			if st != nil {
				if stripPrincipalFromForwardingPath(&st.fp, g.SubjectID, g.RouteID, g.TransitCredentials) {
					st.changed = true
					st.fp.UpdatedAt = now
				}
			}
		}
		if !g.Revoked {
			g.Revoked = true
			auditCmp, auditWr, err := newAuditWrite(owner, "entry.revoked", owner+":"+g.ID)
			if err != nil {
				return nil, nil, nil, err
			}
			compares = append(compares, auditCmp)
			writes = append(writes,
				store.RecordWrite{Kind: tenantEntryKind, ID: g.ID, Value: g},
				auditWr,
			)
		}
	}

	affectedInstances := map[string]bool{}
	pathKeys := make([]string, 0, len(pathsByID))
	for pid := range pathsByID {
		pathKeys = append(pathKeys, pid)
	}
	sort.Strings(pathKeys)
	for _, pid := range pathKeys {
		st := pathsByID[pid]
		compares = append(compares, store.RecordCompare{Kind: "forwarding-paths", ID: pid, Expected: st.raw})
		if st.changed {
			writes = append(writes, store.RecordWrite{Kind: "forwarding-paths", ID: pid, Value: st.fp})
			if st.fp.Enabled && (st.fp.Exposure == "" || st.fp.Exposure == domain.ForwardingPathExposurePublic) {
				var existingRouteRaw json.RawMessage
				if err := h.s.Get("published-routes", pid, &existingRouteRaw); err == nil {
					compares = append(compares, store.RecordCompare{Kind: "published-routes", ID: pid, Expected: existingRouteRaw})
					writes = append(writes, store.RecordWrite{Kind: "published-routes", ID: pid, Value: st.fp.ToPublishedRoute()})
				} else if !errors.Is(err, store.ErrNotFound) {
					return nil, nil, nil, err
				}
			}
			if st.fp.Enabled {
				for _, hop := range st.fp.Hops {
					if hop.Kind != domain.PublishedHopManaged || hop.EndpointID == "" {
						continue
					}
					var ep domain.ManagedEndpoint
					if h.s.Get("managed-endpoints", hop.EndpointID, &ep) == nil && ep.InstanceID != "" {
						affectedInstances[ep.InstanceID] = true
					}
				}
			}
		}
	}

	instList := make([]string, 0, len(affectedInstances))
	for id := range affectedInstances {
		instList = append(instList, id)
	}
	sort.Strings(instList)
	return compares, writes, instList, nil
}

// pushForwardingPathInstancesBestEffort compiles and queues updated Desired
// manifests for enrolled CoreInstances affected by a subscription credential
// addition or revocation, waking connected node agents immediately without
// failing if an instance is offline or unenrolled.
func mergeCompiledAndOwnerFences(compiled *compiledInstanceResult, ownerProof *preparedFleet) ([]store.RecordCompare, []store.RecordSetCompare) {
	seenCompares := map[string]int{}
	compares := make([]store.RecordCompare, 0, len(ownerProof.Compares)+len(compiled.Compares))
	addCmp := func(c store.RecordCompare) {
		if c.Kind == "agent-observations" {
			c.AllowObservationHeartbeatAdvance = true
		}
		k := c.Kind + "\x00" + c.ID
		if idx, exists := seenCompares[k]; exists {
			if c.AllowObservationHeartbeatAdvance {
				compares[idx].AllowObservationHeartbeatAdvance = true
			}
			return
		}
		seenCompares[k] = len(compares)
		compares = append(compares, c)
	}
	for _, c := range ownerProof.Compares {
		addCmp(c)
	}
	for _, c := range compiled.Compares {
		addCmp(c)
	}
	seenSets := map[string]bool{}
	sets := make([]store.RecordSetCompare, 0, len(ownerProof.Sets)+len(compiled.Sets))
	for _, s := range ownerProof.Sets {
		if !seenSets[s.Kind] {
			seenSets[s.Kind] = true
			sets = append(sets, s)
		}
	}
	for _, s := range compiled.Sets {
		if !seenSets[s.Kind] {
			seenSets[s.Kind] = true
			sets = append(sets, s)
		}
	}
	return compares, sets
}

func clampLeaseToPolicies(leaseExpires time.Time, policies map[string]service.EffectivePolicy) time.Time {
	for _, pol := range policies {
		if pol.Entitlement.ExpiresAt != nil && pol.Entitlement.ExpiresAt.Before(leaseExpires) {
			leaseExpires = *pol.Entitlement.ExpiresAt
		}
	}
	return leaseExpires
}

// reconcileOutputAttributionIfNeeded transparently re-mints or revokes isolated
// per-output sub-grants when a ForwardingPath base grant has been rotated or
// when the profile's ForwardingPath entries were added/removed while the base
// grants remain active and entitled.
func (h *server) reconcileOutputAttributionIfNeeded(owner string, out *Output) bool {
	if out == nil || out.Status != "published" || out.Token == "" {
		return false
	}
	var p Profile
	if err := h.s.TenantGet(owner, "profiles", out.ProfileID, &p); err != nil {
		return false
	}
	needsReconcile := false
	eligibleBases := map[string]bool{}
	seenBase := map[string]bool{}
	for _, baseID := range p.PlatformEntryIDs {
		if !domain.ValidID(baseID) || seenBase[baseID] {
			continue
		}
		seenBase[baseID] = true
		var baseGrant PublicEntryGrant
		if err := h.s.TenantGet(owner, "platform-entries", baseID, &baseGrant); err != nil || baseGrant.Revoked {
			return false
		}
		if !h.isDynamicForwardingPathBaseGrant(baseGrant) {
			continue
		}
		eligibleBases[baseID] = true
		if out.Attribution == nil {
			needsReconcile = true
			continue
		}
		subID, ok := out.Attribution.Grants[baseID]
		if !ok || !domain.ValidID(subID) {
			needsReconcile = true
			continue
		}
		var subGrant PublicEntryGrant
		if err := h.s.TenantGet(owner, "platform-entries", subID, &subGrant); err != nil ||
			subGrant.Revoked ||
			subGrant.OutputID != out.ID ||
			subGrant.OutputRevision != out.Attribution.Revision ||
			subGrant.RouteID != baseGrant.RouteID ||
			subGrant.PublishedRouteID != baseGrant.PublishedRouteID {
			needsReconcile = true
			continue
		}
		var fp domain.ForwardingPath
		if err := h.s.Get("forwarding-paths", baseGrant.PublishedRouteID, &fp); err != nil || len(fp.Hops) == 0 || !principalExists(fp.Hops[0].Principals, subGrant.SubjectID, subGrant.RouteID) {
			needsReconcile = true
		}
	}
	if !needsReconcile && out.Attribution != nil {
		for baseID := range out.Attribution.Grants {
			if !eligibleBases[baseID] {
				needsReconcile = true
				break
			}
		}
	}
	if !needsReconcile && len(p.PlatformEntryIDs) == 0 && len(out.PlatformDependencies) > 0 && out.PublishedAt != nil && p.UpdatedAt.After(*out.PublishedAt) {
		needsReconcile = true
	}
	if !needsReconcile {
		return false
	}

	for attempt := 0; attempt < 3; attempt++ {
		inputs := newTemplateInputs(h.s)
		var expected Output
		if err := inputs.TenantGet(owner, "outputs", out.ID, &expected); err != nil || expected.Status != "published" || expected.Token == "" {
			return false
		}
		attrPlan, err := h.planOutputAttribution(owner, expected, expected.Attribution, inputs)
		if err != nil {
			return false
		}
		candidate := expected
		candidate.Attribution = attrPlan.Attribution
		prepared, err := h.prepareOutputWithAttribution(owner, candidate, inputs, attrPlan.Overlay, attrPlan.BestEffortUnapplied)
		if err != nil {
			return false
		}
		next := expected
		next.Attribution = prepared.output.Attribution
		next.PlatformDependencies = prepared.output.PlatformDependencies
		attrRev := ""
		if next.Attribution != nil {
			attrRev = next.Attribution.Revision
		}
		allCompares := append(inputs.compares(), attrPlan.ExtraCompares...)
		err = h.s.CompareOutputWithAttributionAndToken(owner, next.ID, expected, next, "feeds", "", "", owner+"/"+next.ID, attrPlan.ExpectedPolicy, attrRev, attrPlan.NewBindings, allCompares, inputs.sets, attrPlan.ExtraWrites)
		if err == nil {
			h.pushForwardingPathInstancesBestEffort(attrPlan.AffectedInstances)
			*out = next
			return true
		}
		if !errors.Is(err, store.ErrConflict) {
			return false
		}
	}
	return false
}

func (h *server) pushForwardingPathInstancesBestEffort(instanceIDs []string) {
	if len(instanceIDs) == 0 {
		return
	}
	pushed := make([]string, 0, len(instanceIDs))
	seen := map[string]bool{}
	for _, id := range instanceIDs {
		if !domain.ValidID(id) || seen[id] {
			continue
		}
		seen[id] = true
		for attempt := 0; attempt < 3; attempt++ {
			now := time.Now().UTC()
			compiled, err := h.compileInstanceDeployment(id)
			if err != nil || compiled.Status == "error" || len(compiled.Diagnostics) > 0 || len(compiled.IR.Programs) == 0 || !compiled.Enrolled {
				break
			}
			if compiled.Desired == nil ||
				(compiled.Desired.Action != "configure" && compiled.Desired.Action != "start") ||
				!compiled.Desired.Lease.AccessAllowed ||
				!compiled.Desired.Lease.QuotaCertain ||
				compiled.Enrollment.Revoked ||
				!now.Before(compiled.Enrollment.ExpiresAt) {
				break
			}
			ownerProof := &preparedFleet{}
			ownership, err := h.prepareInstanceOwnership(ownerProof, id, compiled.DeploymentID, "configure")
			if err != nil {
				break
			}
			var prevService serviceIntent
			if err := h.fleetRead(ownerProof, "agent-service-intents", id, &prevService, true); err != nil {
				break
			}
			hasPrevService := prevService.ID != ""
			activeLeaseUntil := compiled.Desired.Lease.ExpiresAt
			if hasPrevService {
				if !prevService.Running || prevService.Current != compiled.Desired.Identity() || h.checkServiceAuthority(ownerProof, prevService) != nil {
					break
				}
				if prevService.Lease.ExpiresAt.After(activeLeaseUntil) {
					activeLeaseUntil = prevService.Lease.ExpiresAt
				}
				if prevService.PendingRefresh != nil && prevService.PendingRefresh.Lease.ExpiresAt.After(activeLeaseUntil) {
					activeLeaseUntil = prevService.PendingRefresh.Lease.ExpiresAt
				}
			}
			if !now.Before(activeLeaseUntil) {
				break
			}
			digest, err := controlprotocol.ArtifactDigest(compiled.Artifacts)
			if err != nil {
				break
			}
			revToken, err := auth.Token()
			if err != nil {
				break
			}
			opToken, err := auth.Token()
			if err != nil {
				break
			}
			leaseSeconds := prevService.LeaseSeconds
			leaseExpires := activeLeaseUntil
			if compiled.Enrollment.ExpiresAt.Before(leaseExpires) {
				leaseExpires = compiled.Enrollment.ExpiresAt
			}
			leaseExpires = clampLeaseToPolicies(leaseExpires, compiled.Policies)
			if !now.Before(leaseExpires) {
				break
			}
			desired := controlprotocol.Desired{
				Action:      "configure",
				Scope:       compiled.Enrollment.Scope,
				AdapterID:   compiled.Instance.AdapterID,
				CoreVersion: compiled.Instance.Version,
				RevisionID:  "rev_" + revToken,
				OperationID: "op_" + opToken,
				Digest:      digest,
				EntryFile:   "config.json",
				Artifacts:   compiled.Artifacts,
				Lease: controlprotocol.PolicyLease{
					Revision:      compiled.IR.TopologyRevision,
					IssuedAt:      now,
					ExpiresAt:     leaseExpires,
					AccessAllowed: true,
					QuotaCertain:  true,
				},
			}
			identity := domain.DeploymentIdentity{
				NodeID:          desired.NodeID,
				InstanceID:      desired.InstanceID,
				EnrollmentEpoch: desired.EnrollmentEpoch,
				AdapterID:       desired.AdapterID,
				CoreVersion:     desired.CoreVersion,
				RevisionID:      desired.RevisionID,
				OperationID:     desired.OperationID,
				Digest:          desired.Digest,
			}
			manifest := domain.PublishedManifest{
				PolicyExpiresAt: desired.Lease.ExpiresAt,
				DeploymentID:    compiled.DeploymentID,
				Fingerprint:     serverFingerprint(compiled.IR),
				PathRevisions:   compiled.PathRevisions,
				Identity:        identity,
				Program:         compiled.IR.Programs[0],
				Routes:          compiled.Routes,
			}
			if len(compiled.IR.Programs) > 1 {
				manifest.Programs = compiled.IR.Programs
			}
			instName := compiled.Instance.Name
			if instName == "" {
				instName = compiled.Instance.ID
			}
			compiledDep := ServerDeployment{
				ID:          compiled.DeploymentID,
				Name:        instName + "（实例部署单元）",
				IR:          compiled.IR,
				Status:      "compiled",
				Diagnostics: []string{},
				UpdatedAt:   now,
			}

			compares, sets := mergeCompiledAndOwnerFences(compiled, ownerProof)
			compares = append(compares, store.RecordCompare{Kind: "published-manifests", ID: desired.RevisionID})
			fence := servicePolicyFence(preparedFleet{Deployment: compiledDep, Policies: compiled.Policies}, id, leaseExpires)
			_, err = h.s.CompareServicePolicyAndGenerateRecords(fence, "agent-desired", []string{id}, compares, sets, func(generations map[string]uint64) ([]store.RecordWrite, error) {
				gen := generations[id]
				desiredCopy := desired
				desiredCopy.Generation = gen
				manifestCopy := manifest
				manifestCopy.Identity.Generation = gen
				writes, qErr := ownership.queueWrites(id, desiredCopy.Action, gen)
				if qErr != nil {
					return nil, qErr
				}
				writes = append(writes,
					store.RecordWrite{Kind: "agent-desired", ID: id, Value: desiredCopy},
					store.RecordWrite{Kind: "server-deployments", ID: compiled.DeploymentID, Value: compiledDep},
					store.RecordWrite{Kind: "published-manifests", ID: desiredCopy.RevisionID, Value: manifestCopy},
				)
				if hasPrevService && prevService.ActorID != "" {
					nextService := prevService
					nextService.ID = "service_" + desiredCopy.OperationID
					nextService.BatchID = compiled.DeploymentID
					nextService.Current = desiredCopy.Identity()
					nextService.Running = true
					nextService.Status = "awaiting_observation"
					nextService.LeaseSeconds = leaseSeconds
					nextService.Lease = desiredCopy.Lease
					nextService.PendingRefresh = nil
					writes = append(writes, store.RecordWrite{Kind: "agent-service-intents", ID: id, Value: nextService})
				}
				return writes, nil
			})
			if err == nil {
				pushed = append(pushed, id)
				break
			}
			if !errors.Is(err, store.ErrConflict) {
				break
			}
		}
	}
	if len(pushed) > 0 {
		h.wakeup.notifyDesired(pushed...)
	}
}

func supportsManagedMultiPrincipal(inst domain.CoreInstance, ep domain.ManagedEndpoint) bool {
	if ep.Authentication != "principals" {
		return false
	}
	managedXray := inst.AdapterID == render.ServerAdapterManagedXray && inst.Version == render.ManagedXrayVersion
	managedSingBox := inst.AdapterID == render.ServerAdapterManagedSingBox && inst.Version == render.ManagedSingBoxVersion
	if !managedXray && !managedSingBox {
		return false
	}
	proto := ep.Connection.Protocol
	needsUUID, needsPassword := domain.PrincipalCredentialFields(proto)
	if !needsUUID && !needsPassword {
		return false
	}
	var supported []string
	if managedXray {
		supported = (render.ManagedXrayServer{}).ServerCapability().MultiPrincipalProtocols
	} else {
		supported = (render.ManagedSingBoxServer{}).ServerCapability().MultiPrincipalProtocols
	}
	return slices.Contains(supported, proto)
}

func generateFreshPrincipalCredential(ep domain.ManagedEndpoint) (domain.PrincipalCredential, error) {
	var cred domain.PrincipalCredential
	proto := ep.Connection.Protocol
	needsUUID, needsPassword := domain.PrincipalCredentialFields(proto)
	if needsUUID {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			return cred, err
		}
		b[6] = (b[6] & 0x0f) | 0x40
		b[8] = (b[8] & 0x3f) | 0x80
		cred.UUID = fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
	}
	if needsPassword {
		if size := domain.ShadowsocksUserKeySize(ep.Connection.Method); proto == "shadowsocks" && size > 0 {
			key := make([]byte, size)
			if _, err := rand.Read(key); err != nil {
				return cred, err
			}
			cred.Password = base64.StdEncoding.EncodeToString(key)
		} else {
			tok, err := auth.Token()
			if err != nil {
				return cred, err
			}
			cred.Password = tok
		}
	}
	return cred, nil
}

func principalExists(principals []domain.ServerPrincipal, subjectID, routeID string) bool {
	if subjectID == "" {
		return false
	}
	for _, pr := range principals {
		if pr.SubjectID == subjectID && pr.RouteID == routeID {
			return true
		}
	}
	return false
}

func stripPrincipalFromForwardingPath(fp *domain.ForwardingPath, subjectID, routeID string, transitBindings []TransitCredentialBinding) bool {
	if fp == nil || subjectID == "" {
		return false
	}
	removedTransitIDs := map[string]bool{}
	for _, tb := range transitBindings {
		if tb.EndpointID != "" {
			removedTransitIDs[transitConnectorID(subjectID, tb.EndpointID)] = true
		}
	}
	for _, hop := range fp.Hops {
		if hop.Kind == domain.PublishedHopManaged && hop.EndpointID != "" {
			removedTransitIDs[transitConnectorID(subjectID, hop.EndpointID)] = true
		}
	}
	changed := false
	for i := range fp.Hops {
		hop := &fp.Hops[i]
		filtered := make([]domain.ServerPrincipal, 0, len(hop.Principals))
		for _, pr := range hop.Principals {
			if pr.SubjectID == subjectID && (routeID == "" || pr.RouteID == routeID) {
				changed = true
				if pr.Action.Kind == "forward" && transitConnector(pr.Action.Ref) {
					removedTransitIDs[pr.Action.Ref] = true
				}
				continue
			}
			filtered = append(filtered, pr)
		}
		hop.Principals = filtered
		if len(hop.Connectors) > 0 {
			conns := make([]domain.ServerConnector, 0, len(hop.Connectors))
			for _, c := range hop.Connectors {
				if removedTransitIDs[c.ID] {
					changed = true
					continue
				}
				conns = append(conns, c)
			}
			if len(conns) == 0 {
				conns = nil
			}
			hop.Connectors = conns
		}
	}
	return changed
}
