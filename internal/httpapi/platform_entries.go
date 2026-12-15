package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"net/http"
	"routeweaver/internal/auth"
	"routeweaver/internal/domain"
	"routeweaver/internal/store"
	"strings"
	"time"
)

// PublicEntryGrant is an explicitly provisioned user-facing connection. It is
// never inferred from a route's transit chain or a node's server credentials.
// Configuration records do not establish that a node has applied credentials.
type PublicEntryGrant struct {
	StaticPrincipal          bool                       `json:"staticPrincipal,omitempty"`
	ParentGrantID            string                     `json:"parentGrantId,omitempty"`
	OutputID                 string                     `json:"outputId,omitempty"`
	OutputRevision           string                     `json:"outputRevision,omitempty"`
	PublishedRouteID         string                     `json:"publishedRouteId,omitempty"`
	SubjectID                string                     `json:"subjectId,omitempty"`
	DeploymentID             string                     `json:"deploymentId,omitempty"`
	Revoked                  bool                       `json:"revoked,omitempty"`
	ID                       string                     `json:"id"`
	UserID                   string                     `json:"userId"`
	RouteID                  string                     `json:"routeId"`
	Name                     string                     `json:"name"`
	CredentialVersion        string                     `json:"credentialVersion"`
	Connection               domain.Connection          `json:"connection"`
	RouteAction              domain.ActionRef           `json:"routeAction,omitempty"`
	TransitCredentials       []TransitCredentialBinding `json:"transitCredentials,omitempty"`
	OpenVPNClientCertificate string                     `json:"openVpnClientCertificate,omitempty"`
	OpenVPNClientKey         string                     `json:"openVpnClientKey,omitempty"`
}

// TransitCredentialBinding is tenant-private server-to-server authentication.
// It is never projected into a client profile or the public entry reveal view.
type TransitCredentialBinding struct {
	EndpointID string                     `json:"endpointId"`
	Credential domain.PrincipalCredential `json:"credential"`
	Action     domain.ActionRef           `json:"action"`
}

type entryRevocationResponse struct {
	OK                 bool   `json:"ok"`
	Status             string `json:"status" enum:"revoked"`
	DeploymentRequired bool   `json:"deploymentRequired,omitempty" doc:"Apply the deployment to revoke access on the running core."`
}

type entrySecretReveal struct {
	StaticPrincipal          bool              `json:"staticPrincipal,omitempty"`
	ParentGrantID            string            `json:"parentGrantId,omitempty"`
	OutputID                 string            `json:"outputId,omitempty"`
	OutputRevision           string            `json:"outputRevision,omitempty"`
	PublishedRouteID         string            `json:"publishedRouteId,omitempty"`
	SubjectID                string            `json:"subjectId,omitempty"`
	DeploymentID             string            `json:"deploymentId,omitempty"`
	Revoked                  bool              `json:"revoked,omitempty"`
	ID                       string            `json:"id"`
	UserID                   string            `json:"userId"`
	RouteID                  string            `json:"routeId"`
	Name                     string            `json:"name"`
	CredentialVersion        string            `json:"credentialVersion"`
	Connection               domain.Connection `json:"connection"`
	OpenVPNClientCertificate string            `json:"openVpnClientCertificate,omitempty"`
	OpenVPNClientKey         string            `json:"openVpnClientKey,omitempty"`
}

func revealEntrySecret(v PublicEntryGrant) entrySecretReveal {
	return entrySecretReveal{
		StaticPrincipal: v.StaticPrincipal, ParentGrantID: v.ParentGrantID, OutputID: v.OutputID, OutputRevision: v.OutputRevision,
		PublishedRouteID: v.PublishedRouteID, SubjectID: v.SubjectID, DeploymentID: v.DeploymentID,
		Revoked: v.Revoked, ID: v.ID, UserID: v.UserID, RouteID: v.RouteID, Name: v.Name,
		CredentialVersion: v.CredentialVersion, Connection: v.Connection,
		OpenVPNClientCertificate: v.OpenVPNClientCertificate, OpenVPNClientKey: v.OpenVPNClientKey,
	}
}

func (h *server) registerEntryAdmin(r chi.Router) {
	r.Get("/users/{id}/entries", func(w http.ResponseWriter, r *http.Request) {
		raw, e := h.s.TenantList(chi.URLParam(r, "id"), "platform-entries")
		if e != nil {
			storeError(w, e)
			return
		}
		out := []platformEntrySummary{}
		for _, b := range raw {
			var v PublicEntryGrant
			if e = json.Unmarshal(b, &v); e != nil {
				storeError(w, e)
				return
			}
			if v.OutputID != "" || v.ParentGrantID != "" {
				continue
			}
			summary := entrySummary(v)
			if v.PublishedRouteID != "" && !v.Revoked {
				if _, err := h.effectivePublishedGrant(v); err == nil {
					summary.Status = "effective"
				}
			}
			out = append(out, summary)
		}
		writeJSON(w, 200, out)
	})
	r.Get("/users/{id}/entries/{entryId}/reveal", func(w http.ResponseWriter, r *http.Request) {
		var v PublicEntryGrant
		if e := h.s.TenantGet(chi.URLParam(r, "id"), "platform-entries", chi.URLParam(r, "entryId"), &v); e != nil {
			storeError(w, e)
			return
		}
		if v.OutputID != "" || v.ParentGrantID != "" {
			fail(w, 409, "independently metered credentials must be managed through their output lifecycle")
			return
		}
		if v.Revoked {
			fail(w, 404, "entry revoked")
			return
		}
		if v.PublishedRouteID != "" {
			connection, err := h.effectivePublishedGrant(v)
			if err != nil {
				fail(w, 409, err.Error())
				return
			}
			v.Connection = connection
		}
		w.Header().Set("Cache-Control", "no-store")
		if e := h.s.Audit(current(r).Account.ID, "entry.secret-revealed", v.UserID+"/"+v.ID); e != nil {
			fail(w, 503, "required audit unavailable")
			return
		}
		writeJSON(w, 200, revealEntrySecret(v))
	})
	r.Delete("/users/{id}/entries/{entryId}", func(w http.ResponseWriter, r *http.Request) {
		user, id := chi.URLParam(r, "id"), chi.URLParam(r, "entryId")
		kind := store.TenantKind(user, "platform-entries")
		var raw json.RawMessage
		if err := h.s.Get(kind, id, &raw); err != nil {
			storeError(w, err)
			return
		}
		var grant PublicEntryGrant
		if err := json.Unmarshal(raw, &grant); err != nil {
			storeError(w, err)
			return
		}
		if grant.OutputID != "" || grant.ParentGrantID != "" {
			fail(w, 409, "independently metered credentials must be managed through their output lifecycle")
			return
		}
		hasForwardingPath := false
		if grant.PublishedRouteID != "" {
			var pathProbe domain.ForwardingPath
			if err := h.s.Get("forwarding-paths", grant.PublishedRouteID, &pathProbe); err == nil {
				hasForwardingPath = true
			} else if !errors.Is(err, store.ErrNotFound) {
				storeError(w, err)
				return
			}
		}
		if _, err := h.revokeEntries([]entryRevocation{{kind: kind, raw: raw, grant: grant}}, current(r).Account.ID, nil); err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, entryRevocationResponse{
			OK:                 true,
			Status:             "revoked",
			DeploymentRequired: grant.StaticPrincipal || hasForwardingPath,
		})
	})
	r.Post("/users/{id}/entries", func(w http.ResponseWriter, r *http.Request) {
		var v PublicEntryGrant
		if !decode(w, r, &v) {
			return
		}
		if v.StaticPrincipal || v.ParentGrantID != "" || v.PublishedRouteID != "" || v.SubjectID != "" || v.DeploymentID != "" || v.OutputID != "" || v.OutputRevision != "" {
			fail(w, 400, "managed grants must be provisioned through their published route")
			return
		}
		v.UserID = chi.URLParam(r, "id")
		if e := ensureID(&v.ID); e != nil {
			storeError(w, e)
			return
		}
		if v.Name == "" || !domain.ValidID(v.CredentialVersion) {
			fail(w, 400, "name and credential version required")
			return
		}
		if e := domain.ValidateConnection(v.Connection); e != nil {
			storeError(w, e)
			return
		}
		var published domain.PublishedRoute
		if e := h.s.Get("published-routes", v.RouteID, &published); e == nil {
			fail(w, 409, "published routes require their managed principal provisioning workflow")
			return
		} else if e != store.ErrNotFound {
			storeError(w, e)
			return
		}
		var fpProbe domain.ForwardingPath
		if e := h.s.Get("forwarding-paths", v.RouteID, &fpProbe); e == nil {
			fail(w, 409, "forwarding paths require their managed principal provisioning workflow")
			return
		} else if e != store.ErrNotFound {
			storeError(w, e)
			return
		}
		o, e := h.overview(v.UserID, time.Now())
		if e != nil {
			storeError(w, e)
			return
		}
		if o.Status != "active" {
			fail(w, 403, "account service is not active")
			return
		}
		authorized := false
		for _, entry := range o.Routes {
			authorized = authorized || entry.ID == v.RouteID
		}
		if !authorized {
			fail(w, 403, "route is not assigned to this user")
			return
		}
		v.Revoked = false
		kind := store.TenantKind(v.UserID, "platform-entries")
		var previousRaw json.RawMessage
		var expected any
		var previous PublicEntryGrant
		if e := h.s.Get(kind, v.ID, &previousRaw); e == nil {
			expected = previousRaw
			if e = json.Unmarshal(previousRaw, &previous); e != nil {
				storeError(w, e)
				return
			}
			if previous.PublishedRouteID != "" || previous.StaticPrincipal || previous.OutputID != "" || previous.ParentGrantID != "" {
				fail(w, 409, "managed entry must be changed through its published route")
				return
			}
			if previous.CredentialVersion == v.CredentialVersion && (previous.Revoked || previous.RouteID != v.RouteID || connectionDigest(previous.Connection) != connectionDigest(v.Connection)) {
				fail(w, 409, "credential changes or reactivation require a new credential version")
				return
			}
		} else if e != store.ErrNotFound {
			storeError(w, e)
			return
		}
		compares := []store.RecordCompare{{Kind: kind, ID: v.ID, Expected: expected}}
		writes := []store.RecordWrite{{Kind: kind, ID: v.ID, Value: v}}
		versionsKind := store.TenantKind(v.UserID, "entry-versions")
		for _, grant := range []PublicEntryGrant{previous, v} {
			if grant.CredentialVersion == "" {
				continue
			}
			versionID := grant.ID + ":" + grant.CredentialVersion
			var marker string
			e := h.s.Get(versionsKind, versionID, &marker)
			if e == nil {
				if grant.CredentialVersion == v.CredentialVersion && previous.CredentialVersion != v.CredentialVersion {
					fail(w, 409, "credential version has already been retired")
					return
				}
				continue
			} else if e != store.ErrNotFound {
				storeError(w, e)
				return
			}
			compares = append(compares, store.RecordCompare{Kind: versionsKind, ID: versionID, Expected: nil})
			writes = append(writes, store.RecordWrite{Kind: versionsKind, ID: versionID, Value: connectionDigest(grant.Connection)})
		}
		auditCompare, auditWrite, err := newAuditWrite(current(r).Account.ID, "entry.granted", v.ID)
		if err != nil {
			fail(w, http.StatusServiceUnavailable, "required audit unavailable")
			return
		}
		compares = append(compares, auditCompare)
		writes = append(writes, auditWrite)
		if e := h.s.ComparePolicyAndPutRecords(o.EffectivePolicy, compares, writes); e != nil {
			storeError(w, e)
			return
		}
		writeJSON(w, 201, entrySummary(v))
	})
}

type entryRevocation struct {
	kind  string
	raw   json.RawMessage
	grant PublicEntryGrant
}

type publishedPrincipalRevocationResponse struct {
	Status        string   `json:"status" enum:"revoked"`
	Count         int      `json:"count"`
	DeploymentIDs []string `json:"deploymentIds"`
}

type publishedPrincipalRevocationRequest struct {
	Entries []struct {
		AccountID         string `json:"accountId"`
		RouteID           string `json:"routeId,omitempty"`
		EntryID           string `json:"entryId"`
		CredentialVersion string `json:"credentialVersion"`
	} `json:"entries"`
}

func (h *server) revokePublishedPrincipalBatch(w http.ResponseWriter, r *http.Request) {
	var in publishedPrincipalRevocationRequest
	if !decode(w, r, &in) {
		return
	}
	if len(in.Entries) < 2 || len(in.Entries) > 100 {
		fail(w, 400, "select 2 to 100 entries")
		return
	}
	routeID := chi.URLParam(r, "id")
	var scope []store.RecordCompare
	validatedRoutes := map[string]string{}
	for _, entry := range in.Entries {
		if entry.RouteID != "" && entry.RouteID != routeID {
			var err error
			validatedRoutes, scope, err = h.batchRevocationScope(routeID, entry.RouteID, validatedRoutes, scope)
			if err != nil {
				storeError(w, err)
				return
			}
		}
	}
	seen := make(map[[2]string]bool, len(in.Entries))
	revocations := make([]entryRevocation, 0, len(in.Entries))
	for _, entry := range in.Entries {
		key := [2]string{entry.AccountID, entry.EntryID}
		if seen[key] || !domain.ValidID(entry.AccountID) || !domain.ValidID(entry.EntryID) || !domain.ValidID(entry.CredentialVersion) {
			fail(w, 400, "each entry must have a distinct account and entry pair and a valid version")
			return
		}
		seen[key] = true
		target := entryRevocation{kind: store.TenantKind(entry.AccountID, "platform-entries")}
		if err := h.s.Get(target.kind, entry.EntryID, &target.raw); err != nil {
			storeError(w, err)
			return
		}
		if err := json.Unmarshal(target.raw, &target.grant); err != nil {
			storeError(w, err)
			return
		}
		grant := target.grant
		selectedRoute := entry.RouteID
		if selectedRoute == "" {
			selectedRoute = routeID
		}
		if expectedDeployment := validatedRoutes[selectedRoute]; expectedDeployment != "" && grant.DeploymentID != expectedDeployment {
			fail(w, 409, "entry deployment no longer matches the selected route")
			return
		}
		if grant.ID != entry.EntryID || grant.UserID != entry.AccountID || grant.PublishedRouteID != selectedRoute || grant.RouteID != selectedRoute || grant.OutputID != "" || grant.CredentialVersion != entry.CredentialVersion {
			fail(w, 409, "entry no longer matches the selected published route and credential version")
			return
		}
		revocations = append(revocations, target)
	}
	deployments, err := h.revokeEntries(revocations, current(r).Account.ID, scope)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, 200, publishedPrincipalRevocationResponse{Status: "revoked", Count: len(revocations), DeploymentIDs: deployments})
}

func (h *server) batchRevocationScope(anchorID, selectedID string, validated map[string]string, compares []store.RecordCompare) (map[string]string, []store.RecordCompare, error) {
	if _, ok := validated[selectedID]; ok {
		return validated, compares, nil
	}
	if !domain.ValidID(selectedID) {
		return nil, nil, store.ErrConflict
	}
	var anchor, selected domain.PublishedRoute
	var anchorRaw, selectedRaw, deploymentRaw json.RawMessage
	for _, item := range []struct {
		id    string
		raw   *json.RawMessage
		route *domain.PublishedRoute
	}{{anchorID, &anchorRaw, &anchor}, {selectedID, &selectedRaw, &selected}} {
		if err := h.s.Get("published-routes", item.id, item.raw); err != nil {
			return nil, nil, err
		}
		if err := json.Unmarshal(*item.raw, item.route); err != nil {
			return nil, nil, err
		}
	}
	if strings.HasPrefix(anchor.DeploymentID, "path_") || strings.HasPrefix(selected.DeploymentID, "path_") {
		if !strings.HasPrefix(anchor.DeploymentID, "path_") || !strings.HasPrefix(selected.DeploymentID, "path_") {
			return nil, nil, store.ErrConflict
		}
		var anchorPathRaw, selectedPathRaw json.RawMessage
		if err := h.s.Get("forwarding-paths", anchorID, &anchorPathRaw); err != nil {
			return nil, nil, err
		}
		if err := h.s.Get("forwarding-paths", selectedID, &selectedPathRaw); err != nil {
			return nil, nil, err
		}
		var anchorEP, selectedEP domain.ManagedEndpoint
		var anchorEPRaw, selectedEPRaw json.RawMessage
		if err := h.s.Get("managed-endpoints", anchor.Path.Entry, &anchorEPRaw); err != nil {
			return nil, nil, err
		}
		if err := json.Unmarshal(anchorEPRaw, &anchorEP); err != nil {
			return nil, nil, err
		}
		if err := h.s.Get("managed-endpoints", selected.Path.Entry, &selectedEPRaw); err != nil {
			return nil, nil, err
		}
		if err := json.Unmarshal(selectedEPRaw, &selectedEP); err != nil {
			return nil, nil, err
		}
		if anchorEP.InstanceID == "" || anchorEP.InstanceID != selectedEP.InstanceID {
			return nil, nil, store.ErrConflict
		}
		if validated[anchorID] == "" {
			compares = append(compares,
				store.RecordCompare{Kind: "published-routes", ID: anchorID, Expected: anchorRaw},
				store.RecordCompare{Kind: "forwarding-paths", ID: anchorID, Expected: anchorPathRaw},
				store.RecordCompare{Kind: "managed-endpoints", ID: anchor.Path.Entry, Expected: anchorEPRaw},
			)
		}
		validated[anchorID], validated[selectedID] = anchor.DeploymentID, selected.DeploymentID
		compares = append(compares,
			store.RecordCompare{Kind: "published-routes", ID: selectedID, Expected: selectedRaw},
			store.RecordCompare{Kind: "forwarding-paths", ID: selectedID, Expected: selectedPathRaw},
		)
		if selected.Path.Entry != anchor.Path.Entry {
			compares = append(compares, store.RecordCompare{Kind: "managed-endpoints", ID: selected.Path.Entry, Expected: selectedEPRaw})
		}
		return validated, compares, nil
	}
	if anchor.DeploymentID != selected.DeploymentID {
		return nil, nil, store.ErrConflict
	}
	if err := h.s.Get("server-deployments", anchor.DeploymentID, &deploymentRaw); err != nil {
		return nil, nil, err
	}
	var deployment ServerDeployment
	if err := json.Unmarshal(deploymentRaw, &deployment); err != nil {
		return nil, nil, err
	}
	coreByListener := make(map[string]string, len(deployment.IR.Programs))
	for _, program := range deployment.IR.Programs {
		coreByListener[program.Listener.ID] = program.Instance.ID
	}
	core := coreByListener[anchor.Path.Entry]
	if core == "" || core != coreByListener[selected.Path.Entry] {
		return nil, nil, store.ErrConflict
	}
	if validated[anchorID] == "" {
		compares = append(compares, store.RecordCompare{Kind: "published-routes", ID: anchorID, Expected: anchorRaw},
			store.RecordCompare{Kind: "server-deployments", ID: anchor.DeploymentID, Expected: deploymentRaw})
	}
	validated[anchorID], validated[selectedID] = anchor.DeploymentID, selected.DeploymentID
	compares = append(compares, store.RecordCompare{Kind: "published-routes", ID: selectedID, Expected: selectedRaw})
	return validated, compares, nil
}

func (h *server) revokeEntries(targets []entryRevocation, actor string, compares []store.RecordCompare) ([]string, error) {
	type deploymentUpdate struct {
		ServerDeployment
		previous json.RawMessage
		changed  bool
	}
	type pathUpdate struct {
		domain.ForwardingPath
		previous json.RawMessage
		changed  bool
	}
	deployments := make(map[string]*deploymentUpdate)
	deploymentIDs := []string{}
	paths := make(map[string]*pathUpdate)
	pathIDs := []string{}
	// Cascade revocation to any unrevoked per-subscription sub-grants derived from
	// revoked base entries so subscription traffic stops when the base grant is revoked.
	seenTargets := make(map[string]bool, len(targets))
	baseByOwner := map[string]map[string]PublicEntryGrant{}
	for _, t := range targets {
		seenTargets[t.kind+"\x00"+t.grant.ID] = true
		if t.grant.OutputID == "" && !t.grant.Revoked && t.grant.UserID != "" {
			if baseByOwner[t.grant.UserID] == nil {
				baseByOwner[t.grant.UserID] = map[string]PublicEntryGrant{}
			}
			baseByOwner[t.grant.UserID][t.grant.ID] = t.grant
		}
	}
	for userID, baseGrants := range baseByOwner {
		kind := store.TenantKind(userID, "platform-entries")
		raws, err := h.s.TenantList(userID, "platform-entries")
		if err != nil {
			return nil, err
		}
		outputsCache := map[string]*Output{}
		for _, cRaw := range raws {
			var child PublicEntryGrant
			if json.Unmarshal(cRaw, &child) != nil || child.ID == "" || child.Revoked || child.OutputID == "" {
				continue
			}
			if seenTargets[kind+"\x00"+child.ID] {
				continue
			}
			matched := false
			if child.ParentGrantID != "" {
				_, matched = baseGrants[child.ParentGrantID]
			} else {
				outPtr, loaded := outputsCache[child.OutputID]
				if !loaded {
					var o Output
					if h.s.TenantGet(userID, "outputs", child.OutputID, &o) == nil {
						outPtr = &o
					}
					outputsCache[child.OutputID] = outPtr
				}
				if outPtr != nil && outPtr.Attribution != nil {
					for baseID := range baseGrants {
						if outPtr.Attribution.Grants[baseID] == child.ID {
							matched = true
							break
						}
					}
				}
			}
			if matched {
				seenTargets[kind+"\x00"+child.ID] = true
				targets = append(targets, entryRevocation{kind: kind, raw: cRaw, grant: child})
			}
		}
	}
	var writes []store.RecordWrite
	now := time.Now().UTC()
	for _, target := range targets {
		grant := target.grant
		compares = append(compares, store.RecordCompare{Kind: target.kind, ID: grant.ID, Expected: target.raw})
		if grant.PublishedRouteID != "" && !grant.Revoked {
			pu := paths[grant.PublishedRouteID]
			if pu == nil {
				var prev json.RawMessage
				if err := h.s.Get("forwarding-paths", grant.PublishedRouteID, &prev); err == nil {
					var fp domain.ForwardingPath
					if err := json.Unmarshal(prev, &fp); err != nil {
						return nil, err
					}
					pu = &pathUpdate{ForwardingPath: fp, previous: prev}
					paths[grant.PublishedRouteID] = pu
					pathIDs = append(pathIDs, grant.PublishedRouteID)
				} else if !errors.Is(err, store.ErrNotFound) {
					return nil, err
				}
			}
			if pu != nil && grant.SubjectID != "" {
				if stripPrincipalFromForwardingPath(&pu.ForwardingPath, grant.SubjectID, grant.RouteID, grant.TransitCredentials) {
					pu.changed = true
					pu.UpdatedAt = now
				}
			}
		}
		if grant.StaticPrincipal && grant.DeploymentID != "" && !strings.HasPrefix(grant.DeploymentID, "path_") {
			update := deployments[grant.DeploymentID]
			if update == nil {
				update = &deploymentUpdate{}
				if err := h.s.Get("server-deployments", grant.DeploymentID, &update.previous); err != nil {
					return nil, err
				}
				if err := json.Unmarshal(update.previous, &update.ServerDeployment); err != nil {
					return nil, err
				}
				deployments[grant.DeploymentID] = update
				deploymentIDs = append(deploymentIDs, grant.DeploymentID)
			}
			if !grant.Revoked {
				for i := range update.IR.Programs {
					program := &update.IR.Programs[i]
					kept := make([]domain.ServerPrincipal, 0, len(program.Principals))
					for _, principal := range program.Principals {
						if principal.SubjectID == grant.SubjectID &&
							principal.AccountID == grant.UserID &&
							principal.RouteID == grant.RouteID &&
							principal.CredentialVersion == grant.CredentialVersion {
							continue
						}
						kept = append(kept, principal)
					}
					if len(kept) == 0 {
						kept = nil
					}
					program.Principals = kept
				}
				removeTransitBindings(&update.IR, grant.SubjectID, grant.TransitCredentials)
				update.changed = true
				update.Status, update.UpdatedAt = "draft", now
			}
		}
		if grant.Revoked {
			continue
		}
		grant.Revoked = true
		auditID, err := auth.Token()
		if err != nil {
			return nil, err
		}
		audit := store.AuditEvent{ID: auditID, ActorID: actor, Action: "entry.revoked", TargetID: grant.UserID + ":" + grant.ID, At: now}
		writes = append(writes, store.RecordWrite{Kind: target.kind, ID: grant.ID, Value: grant}, store.RecordWrite{Kind: "audit", ID: audit.ID, Value: audit})
	}
	for _, id := range deploymentIDs {
		update := deployments[id]
		compares = append(compares, store.RecordCompare{Kind: "server-deployments", ID: id, Expected: update.previous})
		if update.changed {
			refreshServerDeploymentDiagnostics(&update.ServerDeployment)
			writes = append(writes, store.RecordWrite{Kind: "server-deployments", ID: id, Value: update.ServerDeployment})
		}
	}
	seenDepIDs := make(map[string]bool, len(deploymentIDs))
	for _, id := range deploymentIDs {
		seenDepIDs[id] = true
	}
	for _, id := range pathIDs {
		pu := paths[id]
		compares = append(compares, store.RecordCompare{Kind: "forwarding-paths", ID: id, Expected: pu.previous})
		if pu.changed {
			writes = append(writes, store.RecordWrite{Kind: "forwarding-paths", ID: id, Value: pu.ForwardingPath})
			if pu.Enabled {
				var existingRouteRaw json.RawMessage
				if err := h.s.Get("published-routes", id, &existingRouteRaw); err == nil {
					compares = append(compares, store.RecordCompare{Kind: "published-routes", ID: id, Expected: existingRouteRaw})
					writes = append(writes, store.RecordWrite{Kind: "published-routes", ID: id, Value: pu.ForwardingPath.ToPublishedRoute()})
				} else if !errors.Is(err, store.ErrNotFound) {
					return nil, err
				}
			}
			for _, hop := range pu.Hops {
				if hop.Kind != domain.PublishedHopManaged || hop.EndpointID == "" {
					continue
				}
				var ep domain.ManagedEndpoint
				if err := h.s.Get("managed-endpoints", hop.EndpointID, &ep); err == nil && ep.InstanceID != "" {
					instDepID := domain.InstanceDeploymentID(ep.InstanceID)
					if !seenDepIDs[instDepID] {
						seenDepIDs[instDepID] = true
						deploymentIDs = append(deploymentIDs, instDepID)
					}
				} else if err != nil && !errors.Is(err, store.ErrNotFound) {
					return nil, err
				}
			}
		}
	}
	if err := h.s.CompareAndPutRecords(compares, writes); err != nil {
		return nil, err
	}
	return deploymentIDs, nil
}

func (h *server) resolveEntry(owner, id string) (domain.ClientEndpoint, error) {
	return h.resolveEntryWithReader(owner, id, h.s)
}
func (h *server) resolveEntryWithReader(owner, id string, reader tenantRecordReader) (domain.ClientEndpoint, error) {
	if attributed, ok := reader.(attributedOutputReader); ok && attributed.inputs != nil && attributed.inputs.platform != nil {
		return h.resolveAttributedComparisonEntry(owner, id, Output{ID: attributed.outputID, Attribution: attributed.attribution}, attributed.inputs.platform)
	}
	if inputs, ok := reader.(*templateInputs); ok && inputs.platform != nil {
		return h.resolveComparisonEntry(owner, id, inputs.platform)
	}
	var grant PublicEntryGrant
	if e := reader.TenantGet(owner, "platform-entries", id, &grant); e != nil {
		return domain.ClientEndpoint{}, fmt.Errorf("platform entry is missing or not owned")
	}
	if grant.OutputID != "" {
		if _, ok := reader.(attributedOutputReader); !ok {
			return domain.ClientEndpoint{}, fmt.Errorf("this credential is reserved for its independently metered subscription")
		}
	}
	overview, e := h.overview(owner, time.Now())
	if e != nil {
		return domain.ClientEndpoint{}, e
	}
	if grant.Revoked {
		return domain.ClientEndpoint{}, fmt.Errorf("platform entry is revoked")
	}
	if grant.PublishedRouteID == "" {
		var published domain.PublishedRoute
		if e := h.s.Get("published-routes", grant.RouteID, &published); e == nil {
			return domain.ClientEndpoint{}, fmt.Errorf("published route requires an applied managed principal")
		} else if e != store.ErrNotFound {
			return domain.ClientEndpoint{}, e
		}
	}
	if grant.StaticPrincipal && overview.EffectivePolicy.RequiresRuntimeLimits() {
		return domain.ClientEndpoint{}, fmt.Errorf("this account requires runtime limits that the entry does not enforce")
	}
	if overview.Status != "active" {
		return domain.ClientEndpoint{}, fmt.Errorf("platform service access is inactive")
	}
	authorized := false
	for _, route := range overview.Routes {
		authorized = authorized || route.ID == grant.RouteID
	}
	if !authorized || grant.UserID != owner {
		return domain.ClientEndpoint{}, fmt.Errorf("platform route is not entitled")
	}
	endpointName := grant.Name
	pathID := grant.PublishedRouteID
	if pathID == "" {
		pathID = grant.RouteID
	}
	if pathID != "" {
		var fp domain.ForwardingPath
		if err := h.s.Get("forwarding-paths", pathID, &fp); err == nil && strings.TrimSpace(fp.Name) != "" {
			endpointName = fp.Name
		}
	}
	if grant.PublishedRouteID != "" {
		bundle, err := h.appliedPublishedPathBundle(grant.PublishedRouteID)
		if err != nil {
			if !allowsUnappliedGrantFallback(reader) {
				return domain.ClientEndpoint{}, err
			}
		} else {
			connection, err := connectionForPublishedGrant(grant, bundle.Entry)
			if err != nil {
				if !allowsUnappliedGrantFallback(reader) {
					return domain.ClientEndpoint{}, err
				}
			} else {
				grant.Connection = connection
			}
		}
		return domain.ClientEndpoint{ID: grant.ID, Name: endpointName, OwnerID: owner, Origin: "platform-entry", Connection: grant.Connection, Provenance: []domain.SourceRef{{SourceID: grant.RouteID, SnapshotID: grant.CredentialVersion, EndpointID: grant.ID}}}, nil
	}
	return domain.ClientEndpoint{ID: grant.ID, Name: endpointName, OwnerID: owner, Origin: "platform-entry", Connection: grant.Connection, Provenance: []domain.SourceRef{{SourceID: grant.RouteID, SnapshotID: grant.CredentialVersion, EndpointID: grant.ID}}}, nil
}

type platformEntrySummary struct {
	ID                   string `json:"id"`
	Name                 string `json:"name"`
	RouteID              string `json:"routeId"`
	CredentialVersion    string `json:"credentialVersion"`
	Status               string `json:"status" enum:"configured-unverified,pending-deployment,effective,revoked"`
	Revoked              bool   `json:"revoked"`
	PublishedRouteID     string `json:"publishedRouteId"`
	SubjectID            string `json:"subjectId"`
	DeploymentID         string `json:"deploymentId"`
	StaticPrincipal      bool   `json:"staticPrincipal"`
	IndependentlyMetered bool   `json:"independentlyMetered"`
}

func entrySummary(v PublicEntryGrant) platformEntrySummary {
	status := "configured-unverified"
	if v.PublishedRouteID != "" {
		status = "pending-deployment"
	}
	if v.Revoked {
		status = "revoked"
	}
	return platformEntrySummary{
		ID: v.ID, Name: v.Name, RouteID: v.RouteID, CredentialVersion: v.CredentialVersion,
		Status: status, Revoked: v.Revoked, PublishedRouteID: v.PublishedRouteID, SubjectID: v.SubjectID,
		DeploymentID: v.DeploymentID, StaticPrincipal: v.StaticPrincipal, IndependentlyMetered: v.OutputID != "",
	}
}
