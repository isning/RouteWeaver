package httpapi

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"net/http"
	"reflect"
	"routeweaver/internal/auth"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
	"slices"
	"time"
)

type publishedPrincipalInput struct {
	AccountID         string                     `json:"accountId"`
	CredentialVersion string                     `json:"credentialVersion"`
	Credential        domain.PrincipalCredential `json:"credential,omitempty" writeOnly:"true"`
	EntryID           string                     `json:"entryId,omitempty"`
}

type publishedPrincipalResult struct {
	EntryID           string `json:"entryId"`
	SubjectID         string `json:"subjectId"`
	AccountID         string `json:"accountId"`
	RouteID           string `json:"routeId"`
	CredentialVersion string `json:"credentialVersion"`
	Status            string `json:"status"`
}

func (h *server) savePublishedPrincipal(w http.ResponseWriter, r *http.Request) {
	var in publishedPrincipalInput
	if decode(w, r, &in) {
		h.provisionPublishedPrincipals(w, r, []string{chi.URLParam(r, "id")}, []publishedPrincipalInput{in}, false)
	}
}

type publishedPrincipalBatchResponse struct {
	Entries []publishedPrincipalResult `json:"entries"`
}

type publishedPrincipalBatchRequest struct {
	AccountIDs []string `json:"accountIds"`
	RequestID  string   `json:"requestId"`
	RouteIDs   []string `json:"routeIds"`
}

func (h *server) savePublishedPrincipalBatch(w http.ResponseWriter, r *http.Request) {
	var in publishedPrincipalBatchRequest
	if !decode(w, r, &in) {
		return
	}
	if !domain.ValidID(in.RequestID) {
		fail(w, 400, "batch request ID required")
		return
	}
	primaryRouteID := chi.URLParam(r, "id")
	routeIDs := append([]string{primaryRouteID}, in.RouteIDs...)
	if len(in.AccountIDs) == 0 || len(routeIDs)*len(in.AccountIDs) < 2 || len(routeIDs)*len(in.AccountIDs) > 100 {
		fail(w, 400, "select a total of 2 to 100 account and route assignments")
		return
	}
	seenRoutes := make(map[string]bool, len(routeIDs))
	for _, id := range routeIDs {
		if !domain.ValidID(id) || seenRoutes[id] {
			fail(w, 400, "each route must have a valid, distinct ID")
			return
		}
		seenRoutes[id] = true
	}
	inputs := make([]publishedPrincipalInput, 0, len(in.AccountIDs))
	seen := make(map[string]bool, len(in.AccountIDs))
	for _, id := range in.AccountIDs {
		if !domain.ValidID(id) || seen[id] {
			fail(w, 400, "each account must have a valid, distinct ID")
			return
		}
		seen[id] = true
		inputs = append(inputs, publishedPrincipalInput{
			AccountID: id, CredentialVersion: in.RequestID,
		})
	}
	h.provisionPublishedPrincipals(w, r, routeIDs, inputs, true)
}

func (h *server) provisionPublishedPrincipals(w http.ResponseWriter, r *http.Request, routeIDs []string, inputs []publishedPrincipalInput, batch bool) {
	if len(routeIDs) > 0 {
		fpCount := 0
		for _, rid := range routeIDs {
			var probe domain.ForwardingPath
			if err := h.s.Get("forwarding-paths", rid, &probe); err == nil {
				fpCount++
			} else if !errors.Is(err, store.ErrNotFound) {
				storeError(w, err)
				return
			}
		}
		if fpCount == len(routeIDs) {
			h.provisionForwardingPathPrincipals(w, r, routeIDs, inputs, batch)
			return
		}
		if fpCount > 0 {
			fail(w, 422, "cannot mix forwarding paths and legacy published routes in one batch")
			return
		}
	}
	for _, in := range inputs {
		if !domain.ValidID(in.AccountID) || !domain.ValidID(in.CredentialVersion) {
			fail(w, 400, "account and new credential version required")
			return
		}
	}
	var e error
	var deployment ServerDeployment
	var compares []store.RecordCompare
	var writes []store.RecordWrite
	results := make([]publishedPrincipalResult, 0, len(inputs)*len(routeIDs))
	policies := make([]service.EffectivePolicy, 0, len(inputs)*len(routeIDs))
	rates, err := h.s.Rates()
	if err != nil {
		storeError(w, err)
		return
	}
	now := time.Now().UTC()
	seenListeners := make(map[string]bool, len(routeIDs))
	coreID := ""
	for routeIndex, routeID := range routeIDs {
		var route domain.PublishedRoute
		var routeRaw json.RawMessage
		if e := h.s.Get("published-routes", routeID, &routeRaw); e != nil {
			storeError(w, e)
			return
		}
		if e := json.Unmarshal(routeRaw, &route); e != nil {
			storeError(w, e)
			return
		}
		if routeIndex == 0 {
			var original json.RawMessage
			if e = h.s.Get("server-deployments", route.DeploymentID, &original); e != nil {
				storeError(w, e)
				return
			}
			if e = json.Unmarshal(original, &deployment); e != nil {
				storeError(w, e)
				return
			}
			compares = append(compares, store.RecordCompare{Kind: "server-deployments", ID: deployment.ID, Expected: original})
		} else if route.DeploymentID != deployment.ID {
			fail(w, 422, "请选择同一转发配置中的监听")
			return
		}
		var index = -1
		endpoints := []domain.ManagedEndpoint{}
		for _, id := range route.EndpointIDs {
			var endpoint domain.ManagedEndpoint
			if e = h.s.Get("managed-endpoints", id, &endpoint); e != nil {
				storeError(w, e)
				return
			}
			endpoints = append(endpoints, endpoint)
		}
		action, e := h.publishedPathAction(deployment.IR, route, endpoints)
		if e != nil {
			fail(w, 422, e.Error())
			return
		}
		for i := range deployment.IR.Programs {
			if deployment.IR.Programs[i].Listener.ID == route.Path.Entry {
				index = i
			}
		}
		if index < 0 {
			fail(w, 422, "public entry program missing")
			return
		}
		program := &deployment.IR.Programs[index]
		if routeIndex == 0 {
			coreID = program.Instance.ID
		}
		if coreID != program.Instance.ID || seenListeners[program.Listener.ID] {
			fail(w, 422, "请选择同一核心下不同的监听")
			return
		}
		seenListeners[program.Listener.ID] = true
		managedXray := program.Instance.AdapterID == render.ServerAdapterManagedXray && program.Instance.Version == render.ManagedXrayVersion
		managedSingBox := program.Instance.AdapterID == render.ServerAdapterManagedSingBox && program.Instance.Version == render.ManagedSingBoxVersion
		protocol := program.Listener.Connection.Protocol
		needsUUID, needsPassword := domain.PrincipalCredentialFields(protocol)
		if !managedXray && !managedSingBox {
			fail(w, 422, "此核心不支持平台用户凭据")
			return
		}
		if managedXray {
			supported := (render.ManagedXrayServer{}).ServerCapability().MultiPrincipalProtocols
			if program.Listener.Authentication != "principals" || !slices.Contains(supported, protocol) || (!needsUUID && !needsPassword) {
				fail(w, 422, "请先为受管 Xray 入口选择支持的按用户分配凭据协议")
				return
			}
		} else {
			supported := (render.ManagedSingBoxServer{}).ServerCapability().MultiPrincipalProtocols
			if program.Listener.Authentication != "principals" || !slices.Contains(supported, protocol) || (!needsUUID && !needsPassword) {
				fail(w, 422, "请先为受管 sing-box 入口选择支持的按用户分配凭据协议")
				return
			}
		}
		endpoint := program.Listener
		var endpointRaw json.RawMessage
		if e = h.s.Get("managed-endpoints", endpoint.ID, &endpointRaw); e != nil {
			storeError(w, e)
			return
		}
		var inventoryEndpoint domain.ManagedEndpoint
		if e = json.Unmarshal(endpointRaw, &inventoryEndpoint); e != nil {
			storeError(w, e)
			return
		}
		if !reflect.DeepEqual(inventoryEndpoint, endpoint) {
			fail(w, 409, "listener inventory changed; refresh the deployment first")
			return
		}
		endpoint.Authentication = "principals"
		endpoint.Connection.UUID = ""
		endpoint.Connection.Flow = ""
		endpoint.Connection.Username = ""
		if endpoint.Connection.Protocol != "shadowsocks" && endpoint.Connection.Protocol != "snell" {
			endpoint.Connection.Password = ""
			endpoint.Connection.Method = ""
		}
		program.Listener = endpoint
		compares = append(compares, store.RecordCompare{Kind: "published-routes", ID: route.ID, Expected: routeRaw},
			store.RecordCompare{Kind: "managed-endpoints", ID: endpoint.ID, Expected: endpointRaw})
		writes = append(writes, store.RecordWrite{Kind: "managed-endpoints", ID: endpoint.ID, Value: endpoint})
		for _, in := range inputs {
			if batch {
				in.EntryID = "batch_" + auth.Digest(route.ID + "\x00" + in.AccountID + "\x00" + in.CredentialVersion)[:32]
			}
			overview, e := h.overview(in.AccountID, now)
			if e != nil {
				storeError(w, e)
				return
			}
			if overview.Status != "active" {
				fail(w, 403, "account service is not active")
				return
			}
			allowed := false
			for _, v := range overview.Routes {
				allowed = allowed || v.ID == route.ID
			}
			if !allowed {
				fail(w, 403, "published route is not assigned to this account")
				return
			}
			if e = ensureID(&in.EntryID); e != nil {
				storeError(w, e)
				return
			}
			kind := store.TenantKind(in.AccountID, "platform-entries")
			var previousRaw json.RawMessage
			var expected any
			var previous PublicEntryGrant
			if e = h.s.Get(kind, in.EntryID, &previousRaw); e == nil {
				if batch {
					fail(w, 409, "batch request has already been used")
					return
				}
				expected = previousRaw
				if e = json.Unmarshal(previousRaw, &previous); e != nil {
					storeError(w, e)
					return
				}
				if previous.OutputID != "" {
					fail(w, 409, "independently metered credentials must be managed through their output lifecycle")
					return
				}
				if previous.PublishedRouteID == "" || previous.RouteID != route.ID {
					fail(w, 409, "entry identity belongs to a different route or authentication workflow")
					return
				}
				if previous.CredentialVersion == in.CredentialVersion {
					fail(w, 409, "credential replacement requires a new version")
					return
				}
			} else if e != store.ErrNotFound {
				storeError(w, e)
				return
			}
			versionKind := store.TenantKind(in.AccountID, "entry-versions")
			versionID := in.EntryID + ":" + in.CredentialVersion
			var marker string
			if e = h.s.Get(versionKind, versionID, &marker); e == nil {
				fail(w, 409, "credential version has already been used")
				return
			} else if e != store.ErrNotFound {
				storeError(w, e)
				return
			}
			if needsUUID && in.Credential.UUID == "" {
				b := make([]byte, 16)
				if _, e = rand.Read(b); e != nil {
					fail(w, 500, "cannot create credential")
					return
				}
				b[6] = (b[6] & 0x0f) | 0x40
				b[8] = (b[8] & 0x3f) | 0x80
				in.Credential.UUID = fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
			}
			if needsPassword && in.Credential.Password == "" {
				if size := domain.ShadowsocksUserKeySize(program.Listener.Connection.Method); program.Listener.Connection.Protocol == "shadowsocks" && size > 0 {
					key := make([]byte, size)
					_, e = rand.Read(key)
					in.Credential.Password = base64.StdEncoding.EncodeToString(key)
				} else {
					in.Credential.Password, e = auth.Token()
				}
				if e != nil {
					storeError(w, e)
					return
				}
			}
			token, e := auth.Token()
			if e != nil {
				storeError(w, e)
				return
			}
			if domain.PrincipalUsesUsername(program.Listener.Connection.Protocol) && in.Credential.Username == "" {
				in.Credential.Username = "sub_" + token
			}
			issuedCredentialID := program.Instance.ID + ":" + auth.Digest(issuedPrincipalCredentialIdentityKey(program.Listener.Connection.Protocol, in.Credential))
			var issuedSubject string
			if err := h.s.Get("issued-principal-credentials", issuedCredentialID, &issuedSubject); err == nil {
				fail(w, 409, "credential has already been used; generate a fresh credential instead of reviving it")
				return
			} else if err != store.ErrNotFound {
				storeError(w, err)
				return
			}
			principal := domain.ServerPrincipal{SubjectID: "sub_" + token, AccountID: in.AccountID, RouteID: route.ID, CredentialVersion: in.CredentialVersion, Credential: in.Credential, Action: action, PolicyRevision: deployment.IR.TopologyRevision, CycleID: "cycle_" + auth.Digest(overview.Cycle.Start.UTC().Format(time.RFC3339Nano))[:32]}
			// Replacement removes only this previously bound principal, not another
			// account/route sharing the public listener.
			principals := []domain.ServerPrincipal{}
			for _, v := range program.Principals {
				if previous.SubjectID == "" || v.SubjectID != previous.SubjectID {
					principals = append(principals, v)
				}
			}
			var transitBindings []TransitCredentialBinding
			var transitCredentialRecords []issuedTransitCredential
			needsTransit := false
			for i := 1; i < len(endpoints); i++ {
				needsTransit = needsTransit || endpoints[i].Authentication == "principals"
			}
			if len(endpoints) > 1 && needsTransit {
				transitBaseAction, err := h.publishedPathAction(deployment.IR, route, endpoints)
				if err != nil {
					fail(w, 422, err.Error())
					return
				}
				var transitErr error
				principal.Action, transitBindings, transitCredentialRecords, transitErr = h.provisionPublishedTransit(&deployment.IR, route, endpoints, principal, transitBaseAction)
				if transitErr != nil {
					fail(w, 422, transitErr.Error())
					return
				}
			}
			program.Principals = append(principals, principal)
			removeTransitBindings(&deployment.IR, previous.SubjectID, previous.TransitCredentials)
			connection, e := domain.PublicPrincipalConnectionForPrograms(route, endpoint, deployment.IR.Programs, principal)
			if e != nil {
				fail(w, 422, e.Error())
				return
			}
			grant := PublicEntryGrant{ID: in.EntryID, UserID: in.AccountID, RouteID: route.ID, PublishedRouteID: route.ID, SubjectID: principal.SubjectID, DeploymentID: route.DeploymentID, Name: route.Name, CredentialVersion: in.CredentialVersion, Connection: connection, RouteAction: principal.Action, TransitCredentials: transitBindings}
			compares = append(compares, store.RecordCompare{Kind: kind, ID: grant.ID, Expected: expected}, store.RecordCompare{Kind: versionKind, ID: versionID, Expected: nil})
			writes = append(writes, store.RecordWrite{Kind: kind, ID: grant.ID, Value: grant}, store.RecordWrite{Kind: versionKind, ID: versionID, Value: connectionDigest(connection)})
			compares = append(compares, store.RecordCompare{Kind: "users", ID: overview.User.ID, Expected: overview.User})
			binding := store.EntryAdmissionBinding{ID: principal.SubjectID, InstanceID: program.Instance.ID, EntryID: endpoint.ID, SubjectID: principal.SubjectID, UserID: in.AccountID, RouteID: route.ID, GrantID: grant.ID, CredentialVersion: in.CredentialVersion}
			bindingRecord, err := store.EntryAdmissionBindingRecord(binding)
			if err != nil {
				storeError(w, err)
				return
			}
			rateID := ""
			rateAt := time.Time{}
			for _, rate := range rates {
				if rate.RouteID == route.ID && !rate.EffectiveAt.After(now) && rate.EffectiveAt.After(rateAt) {
					rateID = rate.ID
					rateAt = rate.EffectiveAt
				}
			}
			meter := store.MeterBinding{ID: principal.SubjectID, InstanceID: program.Instance.ID, SubjectID: principal.SubjectID, UserID: in.AccountID, RouteID: route.ID, PolicyRevision: principal.PolicyRevision, CycleID: principal.CycleID, MeasurementLayer: entrypolicy.MeasurementLayer, LedgerMode: "admission-budget", RateID: rateID, EffectiveAt: now}
			meterRecord, err := store.MeterBindingRecord(meter)
			if err != nil {
				storeError(w, err)
				return
			}
			compares = append(compares, store.RecordCompare{Kind: bindingRecord.Kind, ID: bindingRecord.ID, Expected: nil}, store.RecordCompare{Kind: meterRecord.Kind, ID: meterRecord.ID, Expected: nil})
			writes = append(writes, bindingRecord, meterRecord)
			compares = append(compares, store.RecordCompare{Kind: "issued-principal-credentials", ID: issuedCredentialID, Expected: nil})
			writes = append(writes, store.RecordWrite{Kind: "issued-principal-credentials", ID: issuedCredentialID, Value: principal.SubjectID})
			transitSeen := map[string]string{issuedCredentialID: principal.SubjectID}
			for _, transitCredentialRecord := range transitCredentialRecords {
				transitProto := ""
				for _, ep := range endpoints {
					if ep.ID == transitCredentialRecord.EndpointID {
						transitProto = ep.Connection.Protocol
						break
					}
				}
				keys := []string{issuedPrincipalCredentialIdentityKey(transitProto, transitCredentialRecord.Credential)}
				if domain.PrincipalUsesUsername(transitProto) && transitCredentialRecord.Credential.Password != "" {
					keys = append(keys, "password:"+transitCredentialRecord.Credential.Password)
				}
				for _, k := range keys {
					transitID := transitCredentialRecord.InstanceID + ":" + auth.Digest(k)
					if seenSub := transitSeen[transitID]; seenSub != "" {
						if seenSub != principal.SubjectID {
							fail(w, 409, "generated transit credential was already used; issue a new route credential")
							return
						}
						continue
					}
					var previousSubject string
					if err := h.s.Get("issued-principal-credentials", transitID, &previousSubject); err == nil {
						fail(w, 409, "generated transit credential was already used; issue a new route credential")
						return
					} else if err != store.ErrNotFound {
						storeError(w, err)
						return
					}
					transitSeen[transitID] = principal.SubjectID
					compares = append(compares, store.RecordCompare{Kind: "issued-principal-credentials", ID: transitID, Expected: nil})
					writes = append(writes, store.RecordWrite{Kind: "issued-principal-credentials", ID: transitID, Value: principal.SubjectID})
				}
				if transitCredentialRecord.Managed {
					transitBinding := store.EntryAdmissionBinding{
						ID:                principal.SubjectID,
						InstanceID:        transitCredentialRecord.InstanceID,
						EntryID:           transitCredentialRecord.EndpointID,
						SubjectID:         principal.SubjectID,
						UserID:            in.AccountID,
						RouteID:           route.ID,
						GrantID:           grant.ID,
						CredentialVersion: in.CredentialVersion,
						TransitRelay:      true,
					}
					transitBindingRecord, err := store.EntryAdmissionBindingRecord(transitBinding)
					if err != nil {
						storeError(w, err)
						return
					}
					compares = append(compares, store.RecordCompare{Kind: transitBindingRecord.Kind, ID: transitBindingRecord.ID, Expected: nil})
					writes = append(writes, transitBindingRecord)
				}
			}
			policies = append(policies, overview.EffectivePolicy)
			results = append(results, publishedPrincipalResult{EntryID: grant.ID, SubjectID: principal.SubjectID, AccountID: in.AccountID, RouteID: route.ID, CredentialVersion: in.CredentialVersion, Status: "pending-deployment"})
		}
	}
	if _, e = render.DefaultServers().Render(deployment.IR); e != nil {
		fail(w, 422, e.Error())
		return
	}
	deployment.Status = "draft"
	refreshServerDeploymentDiagnostics(&deployment)
	deployment.UpdatedAt = time.Now().UTC()
	writes = append(writes, store.RecordWrite{Kind: "server-deployments", ID: deployment.ID, Value: deployment})
	actor := current(r).Account.ID
	if batch {
		batchID := "principal_batch_" + auth.Digest(routeIDs[0] + "\x00" + inputs[0].CredentialVersion)[:32]
		compares = append(compares, store.RecordCompare{Kind: "audit", ID: batchID, Expected: nil})
		writes = append(writes, store.RecordWrite{Kind: "audit", ID: batchID, Value: store.AuditEvent{
			ID: batchID, ActorID: actor, Action: "published-principal.batch-saved", TargetID: routeIDs[0], At: now,
		}})
		for _, result := range results {
			id := "principal_" + result.EntryID
			compares = append(compares, store.RecordCompare{Kind: "audit", ID: id, Expected: nil})
			writes = append(writes, store.RecordWrite{Kind: "audit", ID: id, Value: store.AuditEvent{
				ID: id, ActorID: actor, Action: "published-principal.saved", TargetID: result.EntryID, At: now,
			}})
		}
	} else {
		auditCompare, auditWrite, err := newAuditWrite(actor, "published-principal.saved", results[0].EntryID)
		if err != nil {
			fail(w, http.StatusServiceUnavailable, "required audit unavailable")
			return
		}
		compares = append(compares, auditCompare)
		writes = append(writes, auditWrite)
	}
	if e = h.s.ComparePoliciesAndPutRecords(policies, compares, writes); e != nil {
		storeError(w, e)
		return
	}
	if batch {
		writeJSON(w, 201, publishedPrincipalBatchResponse{Entries: results})
		return
	}
	writeJSON(w, 201, results[0])
}
