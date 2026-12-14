package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"routeweaver/internal/auth"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/fleet"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
)

type exitChangeInput struct {
	ReplacementEndpointID      string                   `json:"replacementEndpointId"`
	TLS                        *domain.ServerTLSOptions `json:"tls,omitempty" writeOnly:"true"`
	ExpectedRouteRevision      string                   `json:"expectedRouteRevision"`
	ExpectedDeploymentRevision string                   `json:"expectedDeploymentRevision"`
	ReviewToken                string                   `json:"reviewToken,omitempty"`
	OperationID                string                   `json:"operationId,omitempty"`
}
type exitEndpointView struct {
	EndpointID  string `json:"endpointId"`
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Protocol    string `json:"protocol"`
	Security    string `json:"security"`
	Transport   string `json:"transport"`
	TLSMaterial string `json:"tlsMaterial"`
}
type exitApplicationReadiness struct {
	State       string   `json:"state"`
	Code        string   `json:"code,omitempty"`
	EndpointIDs []string `json:"endpointIds,omitempty"`
}
type exitChangeReview struct {
	BeforePath           *publishedPathSummary    `json:"beforePath,omitempty"`
	AfterPath            *publishedPathSummary    `json:"afterPath,omitempty"`
	ApplicationReadiness exitApplicationReadiness `json:"applicationReadiness"`
	SecurityChanges      []string                 `json:"securityChanges"`
	RouteID              string                   `json:"routeId"`
	RouteName            string                   `json:"routeName"`
	ReviewToken          string                   `json:"reviewToken"`
	Before               exitEndpointView         `json:"before"`
	After                exitEndpointView         `json:"after"`
	AffectedUsers        int                      `json:"affectedUsers"`
	AddedProgram         bool                     `json:"addedProgram"`
	IsolatedConnector    bool                     `json:"isolatedConnector"`
	LegacyNormalized     bool                     `json:"legacyNormalized"`
	NativeChecked        bool                     `json:"nativeChecked"`
	PublicEntryPreserved bool                     `json:"publicEntryPreserved"`
	CredentialsPreserved bool                     `json:"credentialsPreserved"`
	OldProgramRetained   bool                     `json:"oldProgramRetained"`
}
type exitChangeResult struct {
	OperationID        string `json:"operationId"`
	RouteID            string `json:"routeId"`
	Status             string `json:"status"`
	RouteRevision      string `json:"routeRevision,omitempty"`
	DeploymentRevision string `json:"deploymentRevision,omitempty"`
	Code               string `json:"code,omitempty"`
	Detail             string `json:"detail,omitempty"`
}
type exitChangeReceipt struct {
	Actor        string           `json:"actor"`
	RouteID      string           `json:"routeId"`
	RequestToken string           `json:"requestToken"`
	Result       exitChangeResult `json:"result"`
}
type preparedExitChange struct {
	mixedFence       *store.MixedRetargetFence
	proof            preparedFleet
	deployment       ServerDeployment
	changed          domain.ExitRetarget
	review           exitChangeReview
	grantWrites      []store.RecordWrite
	credentialWrites []store.RecordWrite
}
type exitChangeError struct {
	status int
	code   string
	detail string
}

func (e *exitChangeError) Error() string     { return e.detail }
func exitBlocked(code, detail string) error  { return &exitChangeError{422, code, detail} }
func exitConflict(code, detail string) error { return &exitChangeError{409, code, detail} }
func writeExitError(w http.ResponseWriter, err error) {
	var safe *exitChangeError
	if errors.As(err, &safe) {
		writeJSON(w, safe.status, map[string]string{"code": safe.code, "detail": safe.detail})
		return
	}
	if errors.Is(err, store.ErrConflict) {
		writeJSON(w, 409, map[string]string{"code": "EXIT_REVIEW_CHANGED", "detail": "线路或相关设置已变化，请重新检查。当前选择已保留。"})
		return
	}
	// Never return raw renderer, private-record, credential, or key errors.
	writeJSON(w, 422, map[string]string{"code": "EXIT_CHECK_UNAVAILABLE", "detail": "暂时无法核对出口变更，请刷新相关线路和服务器后重试。"})
}
func (h *server) strictExitRead(p *preparedFleet, kind, id string, out any) error {
	var raw json.RawMessage
	if e := h.fleetRead(p, kind, id, &raw, false); e != nil {
		return e
	}
	if e := strictSupported(raw, out); e != nil {
		return exitBlocked("EXIT_UNSUPPORTED_INTENT", "已保存设置包含此操作不支持的字段，原设置保持不变。")
	}
	return nil
}
func (h *server) registerRouteRetarget(r chi.Router) {
	handle := func(commit bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var in exitChangeInput
			if !decode(w, r, &in) {
				return
			}
			routeID := chi.URLParam(r, "id")
			actor := current(r).Account.ID
			if !domain.ValidID(routeID) || !domain.ValidID(in.ReplacementEndpointID) || (commit && !domain.ValidID(in.OperationID)) {
				fail(w, 400, "invalid route, endpoint or operation identity")
				return
			}
			// Handler is registered under requireAdmin. Receipt binding is checked before
			// looking at mutable baselines, allowing a lost success response to recover.
			requestInput := in
			requestInput.OperationID = ""
			requestToken, e := h.s.ReviewToken("exit-request/v1/"+actor+"/"+routeID, requestInput)
			if e != nil {
				writeExitError(w, e)
				return
			}
			receiptID := actor + ":" + in.OperationID
			if commit {
				var receipt exitChangeReceipt
				e = h.s.Get("route-exit-receipts", receiptID, &receipt)
				if e == nil {
					if receipt.Actor != actor || receipt.RouteID != routeID || !sameReviewToken(receipt.RequestToken, requestToken) {
						writeExitError(w, exitConflict("EXIT_OPERATION_REUSED", "此保存标识已用于其他变更，请重新检查。"))
						return
					}
					writeJSON(w, 200, receipt.Result)
					return
				}
				if e != store.ErrNotFound {
					writeExitError(w, e)
					return
				}
			}
			replayReceipt := func() bool {
				var prior exitChangeReceipt
				if commit && h.s.Get("route-exit-receipts", receiptID, &prior) == nil && prior.Actor == actor && prior.RouteID == routeID && sameReviewToken(prior.RequestToken, requestToken) {
					writeJSON(w, 200, prior.Result)
					return true
				}
				return false
			}
			// A durable negative outcome arbitrates against every original commit
			// using the same absence fence. Unknown/transient errors never claim it.
			rejectReceipt := func(cause error) bool {
				if !commit {
					return false
				}
				detail := ""
				var safe *exitChangeError
				switch {
				case errors.As(cause, &safe) && (safe.status == 409 || safe.status == 422):
					detail = safe.detail
				case errors.Is(cause, store.ErrConflict):
					detail = "线路或相关设置已变化，本次未保存。请重新检查当前选择。"
				case errors.Is(cause, store.ErrNotFound):
					detail = "线路或相关设置已不存在，本次未保存。请刷新后重新选择。"
				default:
					return false
				}
				result := exitChangeResult{OperationID: in.OperationID, RouteID: routeID, Status: "draft-rejected", Code: "EXIT_DRAFT_REJECTED", Detail: detail}
				receipt := exitChangeReceipt{Actor: actor, RouteID: routeID, RequestToken: requestToken, Result: result}
				err := h.s.CompareAndPutRecords([]store.RecordCompare{{Kind: "route-exit-receipts", ID: receiptID}}, []store.RecordWrite{{Kind: "route-exit-receipts", ID: receiptID, Value: receipt}})
				if err != nil {
					return replayReceipt()
				}
				writeJSON(w, 200, result)
				return true
			}
			prepared, e := h.prepareExitChange(r.Context(), actor, routeID, in)
			if e != nil {
				if replayReceipt() || rejectReceipt(e) {
					return
				}
				writeExitError(w, e)
				return
			}
			if !commit {
				writeJSON(w, 200, prepared.review)
				return
			}

			prepared.deployment.IR = prepared.changed.IR
			prepared.deployment.Status = "draft"
			prepared.deployment.Diagnostics = []string{}
			prepared.deployment.UpdatedAt = time.Now().UTC()
			result := exitChangeResult{OperationID: in.OperationID, RouteID: routeID, Status: "draft-saved", RouteRevision: h.recordRevision("published-routes", routeID, prepared.changed.Route), DeploymentRevision: h.recordRevision("server-deployments", prepared.deployment.ID, prepared.deployment)}
			receipt := exitChangeReceipt{Actor: actor, RouteID: routeID, RequestToken: requestToken, Result: result}
			prepared.proof.Compares = append(prepared.proof.Compares, store.RecordCompare{Kind: "route-exit-receipts", ID: receiptID})
			writes := []store.RecordWrite{{Kind: "server-deployments", ID: prepared.deployment.ID, Value: prepared.deployment}, {Kind: "published-routes", ID: routeID, Value: prepared.changed.Route}, {Kind: "links", ID: prepared.changed.Link.ID, Value: prepared.changed.Link}, {Kind: "route-exit-receipts", ID: receiptID, Value: receipt}}
			writes = append(writes, prepared.grantWrites...)
			writes = append(writes, prepared.credentialWrites...)
			auditCompare, auditWrite, err := newAuditWrite(actor, "published-route.exit-draft-saved", routeID)
			if err != nil {
				fail(w, http.StatusServiceUnavailable, "required audit unavailable")
				return
			}
			prepared.proof.Compares = append(prepared.proof.Compares, auditCompare)
			writes = append(writes, auditWrite)
			if prepared.mixedFence != nil {
				e = h.s.CompareMixedRetargetAndPutRecords(r.Context(), prepared.mixedFence, prepared.proof.Compares, prepared.proof.Sets, writes)
			} else {
				e = h.s.CompareSetsAndPutRecords(prepared.proof.Compares, prepared.proof.Sets, writes)
			}
			if e != nil {
				// Concurrent exact retries may race to the same transaction. Resolve only an
				// exact committed receipt; never turn another actor/request into a success.
				if replayReceipt() || rejectReceipt(e) {
					return
				}
				writeExitError(w, e)
				return
			}
			writeJSON(w, 200, result)
		}
	}
	r.Post("/published-routes/{id}/retarget/preview", handle(false))
	r.Post("/published-routes/{id}/retarget", handle(true))
}

func (h *server) prepareExitChange(ctx context.Context, actor, routeID string, in exitChangeInput) (preparedExitChange, error) {
	out := preparedExitChange{}
	proof := &out.proof
	var route domain.PublishedRoute
	if e := h.strictExitRead(proof, "published-routes", routeID, &route); e != nil {
		return out, e
	}
	if strings.HasPrefix(route.DeploymentID, "path_") {
		return out, exitBlocked("EXIT_USE_FORWARDING_PATH_API", "此转发路径由新模型管理，请使用转发路径编辑接口（PUT /api/forwarding-paths/{id}）修改出口设置。")
	}
	if e := h.strictExitRead(proof, "server-deployments", route.DeploymentID, &out.deployment); e != nil {
		return out, e
	}

	if _, err := domain.ManagedExitConnectorPrefix(route); err != nil {
		return out, exitBlocked("EXIT_PATH_UNSUPPORTED", "此操作不能省略外部代理。请保留完整链路后再修改。")
	}
	if len(route.EndpointIDs) != 2 || route.Path.Entry != route.EndpointIDs[0] || route.Path.Exit != route.EndpointIDs[1] {
		return out, exitBlocked("EXIT_PATH_UNSUPPORTED", "此操作支持保留入口、更换两段线路的直连出口。当前路径没有被改写。")
	}
	// Every retained snapshot remains exact. A separate listener refresh is never
	// smuggled into an exit change, including changes on unrelated programs.
	for _, program := range out.deployment.IR.Programs {
		var instance domain.CoreInstance
		var endpoint domain.ManagedEndpoint
		if e := h.strictExitRead(proof, "core-instances", program.Instance.ID, &instance); e != nil {
			return out, e
		}
		if e := h.strictExitRead(proof, "managed-endpoints", program.Listener.ID, &endpoint); e != nil {
			return out, e
		}
		if !reflect.DeepEqual(instance, program.Instance) || !reflect.DeepEqual(endpoint, program.Listener) {
			return out, exitConflict("EXIT_LISTENER_CHANGED", "路径中的监听或核心设置已变化，请先核对监听更新。")
		}
	}
	oldEndpoints := []domain.ManagedEndpoint{}
	for _, id := range route.EndpointIDs {
		var e domain.ManagedEndpoint
		if err := h.strictExitRead(proof, "managed-endpoints", id, &e); err != nil {
			return out, err
		}
		oldEndpoints = append(oldEndpoints, e)
	}
	action, e := h.publishedPathActionWithProof(out.deployment.IR, route, oldEndpoints, proof)
	if e != nil {
		var refusal *publishedPathRefusal
		if !errors.As(e, &refusal) {
			return out, e
		}
		return out, exitBlocked("EXIT_PATH_AMBIGUOUS", "此操作仅适用于固定两段转发路径，请先核对当前转发设置。")
	}
	principalCount := 0
	for _, p := range out.deployment.IR.Programs {
		if p.Listener.ID == route.Path.Entry {
			for _, principal := range p.Principals {
				if principal.RouteID == routeID {
					principalCount++
					if !PublishedPathPrincipalActionMatches(out.deployment.IR, route, action, principal) {
						return out, exitBlocked("EXIT_PRINCIPAL_MISMATCH", "线路的用户入口与已保存路径不一致，请先核对用户入口。")
					}
				}
			}
		}
	}
	if principalCount == 0 {
		return out, exitBlocked("EXIT_NO_PRINCIPALS", "此线路尚未配置托管用户入口，请先完成用户入口配置。")
	}
	var endpoint domain.ManagedEndpoint
	var instance domain.CoreInstance
	var host domain.Host
	if e = h.strictExitRead(proof, "managed-endpoints", in.ReplacementEndpointID, &endpoint); e != nil {
		return out, e
	}
	if e = h.strictExitRead(proof, "core-instances", endpoint.InstanceID, &instance); e != nil {
		return out, e
	}
	if e = h.strictExitRead(proof, "hosts", instance.HostID, &host); e != nil {
		return out, e
	}
	if !render.IsManagedServerAdapter(instance.AdapterID) {
		return out, exitBlocked("EXIT_TRANSIT_PRINCIPAL_UNSUPPORTED", "所选出口核心不受支持，请选择受管 Xray 或受管 sing-box 监听。")
	}
	if endpoint.Authentication != "principals" {
		return out, exitBlocked("EXIT_TRANSIT_PRINCIPAL_REQUIRED", "所选受管出口需要启用独立用户凭据。")
	}
	if endpoint.Connection.Protocol != "vless" || (endpoint.Connection.Transport != nil && endpoint.Connection.Transport.Type != "tcp") {
		return out, exitBlocked("EXIT_TARGET_UNSUPPORTED", "此出口变更目前支持具备连接凭据的 VLESS TCP 端点。请选择兼容端点。")
	}
	target := domain.ServerProgram{Instance: instance, Listener: endpoint, Egress: []domain.Connection{}, Rules: []domain.PolicyRule{}, Resources: []domain.RuleResource{}, DefaultAction: domain.ActionRef{Kind: "direct"}, TLS: in.TLS}
	existing := false
	for _, p := range out.deployment.IR.Programs {
		if p.Listener.ID == endpoint.ID {
			target = p
			existing = true
		}
	}
	if existing && in.TLS != nil {
		return out, exitBlocked("EXIT_TARGET_ALREADY_PREPARED", "所选出口已包含服务端设置；此操作不替换它的安全参数。")
	}
	if !existing && (endpoint.CertificateID != "" || endpoint.Reality != nil) {
		if endpoint.CertificateID != "" && !endpoint.HasTLSCertificateProvider() {
			var certRaw json.RawMessage
			if err := h.fleetRead(proof, "server-tls-certificates", endpoint.CertificateID, &certRaw, true); err != nil {
				return out, err
			}
			if len(certRaw) == 0 {
				return out, exitBlocked("EXIT_TLS_REQUIRED", "所选平台证书不可用，请在监听端点重新选择。")
			}
		}
		candidate := domain.ServerDeploymentIR{Programs: []domain.ServerProgram{target}}
		ok, err := h.useEndpointSecurity(&candidate, nil)
		if err != nil {
			return out, err
		}
		if !ok {
			return out, exitBlocked("EXIT_TLS_REQUIRED", "所选平台证书不可用，请在监听端点重新选择。")
		}
		target = candidate.Programs[0]
	}
	if target.Listener.Connection.TLS != nil && target.Listener.Connection.TLS.Enabled && !target.Listener.HasTLSCertificateProvider() && target.TLS == nil {
		return out, exitBlocked("EXIT_TLS_REQUIRED", "所选出口需要服务端证书与密钥设置，请补充该端点的现有 TLS 材料后重新检查。")
	}
	dial := endpoint.Connection
	if dial.Host == "0.0.0.0" || dial.Host == "::" {
		dial.Host = host.Address
	}
	validationDial := dial
	if endpoint.Authentication == "principals" && validationDial.Protocol == "vless" {
		// The listener intentionally stores no fixed UUID. Validate the protocol
		// shape with a throwaway syntactically valid value; each account receives
		// its actual credential in the transit binding below.
		validationDial.UUID = "00000000-0000-4000-8000-000000000001"
	}
	if e = domain.ValidateConnection(validationDial); e != nil {
		return out, exitBlocked("EXIT_CONNECTION_INVALID", "所选端点的连接参数不完整，请先在服务器中修正该端点。")
	}
	tokenInput := in
	tokenInput.ReviewToken = ""
	tokenInput.OperationID = ""
	changeToken, e := h.s.ReviewToken("exit-intent/v1/"+actor+"/"+routeID, tokenInput)
	if e != nil {
		return out, e
	}
	changed, e := domain.RetargetManagedExit(out.deployment.IR, route, target, dial, "exit_"+changeToken[4:28], "topology_"+changeToken[4:28])
	if e != nil {
		return out, exitBlocked("EXIT_INTENT_UNSUPPORTED", "此变更无法保留当前路径的独立转发设置。请选择未占用核心上的直连出口，或先核对转发设置。")
	}
	if e = h.prepareExitTransitBindings(&out, &changed, routeID, oldEndpoints[1].ID); e != nil {
		return out, e
	}
	if _, e = render.DefaultServers().Render(changed.IR); e != nil {
		return out, exitBlocked("EXIT_CONFIG_INVALID", "所选出口无法生成有效的服务端配置，请检查端口、协议或安全设置。")
	}
	all, e := h.fleetList(proof, "published-routes")
	if e != nil {
		return out, e
	}
	for _, raw := range all {
		// Classify safely before imposing this operation's preservation schema.
		// Unrelated future fields remain untouched; full membership/raw CAS and
		// candidate-instance ownership proofs are still retained.
		var identity struct {
			ID           string `json:"id"`
			DeploymentID string `json:"deploymentId"`
		}
		if json.Unmarshal(raw, &identity) != nil || !domain.ValidID(identity.ID) || !domain.ValidID(identity.DeploymentID) {
			return out, exitBlocked("EXIT_UNSUPPORTED_INTENT", "线路归属无法确认，原设置保持不变。")
		}
		if identity.DeploymentID != route.DeploymentID {
			continue
		}
		var other domain.PublishedRoute
		if strictSupported(raw, &other) != nil {
			return out, exitBlocked("EXIT_UNSUPPORTED_INTENT", "相关线路包含不支持的字段，原设置保持不变。")
		}
		if other.ID == routeID {
			other = changed.Route
		}
		endpoints := []domain.ManagedEndpoint{}
		for _, id := range other.EndpointIDs {
			found := false
			for _, p := range changed.IR.Programs {
				if p.Listener.ID == id {
					endpoints = append(endpoints, p.Listener)
					found = true
					break
				}
			}
			if !found {
				return out, exitBlocked("EXIT_RELATED_ROUTE_INVALID", "同一路径中的其他线路缺少监听端点，请先核对。")
			}
		}
		expected, err := h.publishedPathActionWithProof(changed.IR, other, endpoints, proof)
		if err != nil {
			var refusal *publishedPathRefusal
			if !errors.As(err, &refusal) {
				return out, err
			}
			return out, exitBlocked("EXIT_RELATED_ROUTE_INVALID", "变更不能保留同一路径中其他线路的转发，请核对相关线路。")
		}
		for _, p := range changed.IR.Programs {
			if p.Listener.ID == other.Path.Entry {
				for _, principal := range p.Principals {
					if principal.RouteID == other.ID && !PublishedPathPrincipalActionMatches(changed.IR, other, expected, principal) {
						return out, exitBlocked("EXIT_RELATED_PRINCIPAL_INVALID", "变更不能保留相关线路的用户入口，请先核对。")
					}
				}
			}
		}
	}
	for _, p := range changed.IR.Programs {
		if _, e = h.prepareInstanceOwnership(proof, p.Instance.ID, route.DeploymentID, "configure"); e != nil {
			var conflict *ownershipConflict
			if !errors.As(e, &conflict) {
				return out, e
			}
			return out, exitConflict("EXIT_INSTANCE_OWNERSHIP", "所选核心已有其他路径或无法确认的运行配置，请选择其他核心或先核对归属。")
		}
	}
	if e = h.exitActivationFence(proof, changed.IR); e != nil {
		return out, e
	}
	var existingLink domain.Link
	var existingLinkRaw json.RawMessage
	if e = h.fleetRead(proof, "links", changed.Link.ID, &existingLinkRaw, true); e != nil {
		return out, e
	}
	if existingLinkRaw != nil && strictSupported(existingLinkRaw, &existingLink) != nil {
		return out, exitBlocked("EXIT_UNSUPPORTED_INTENT", "相关连接包含不支持的字段，原设置保持不变。")
	}
	if existingLinkRaw != nil && existingLink != changed.Link {
		return out, store.ErrConflict
	}
	out.changed = changed
	view := func(e domain.ManagedEndpoint, address string, material *domain.ServerTLSOptions) exitEndpointView {
		security := "none"
		if e.Connection.TLS != nil && e.Connection.TLS.Enabled {
			security = "tls"
		}
		transport := "tcp"
		if e.Connection.Transport != nil && e.Connection.Transport.Type != "" {
			transport = e.Connection.Transport.Type
		}
		materialState := "none"
		if security == "tls" {
			materialState = "paths-only"
			if material != nil && material.CertificatePEM != "" && material.PrivateKeyPEM != "" {
				materialState = "provided"
			}
		}
		return exitEndpointView{TLSMaterial: materialState, EndpointID: e.ID, Name: e.Name, Host: address, Port: e.Connection.Port, Protocol: e.Connection.Protocol, Security: security, Transport: transport}
	}
	beforeAddress := oldEndpoints[1].Connection.Host
	if beforeAddress == "0.0.0.0" || beforeAddress == "::" {
		var core domain.CoreInstance
		var oldHost domain.Host
		if e = h.fleetRead(proof, "core-instances", oldEndpoints[1].InstanceID, &core, false); e != nil {
			return out, e
		}
		if e = h.fleetRead(proof, "hosts", core.HostID, &oldHost, false); e != nil {
			return out, e
		}
		beforeAddress = oldHost.Address
	}
	mixedFingerprint := ""
	if domain.HasExternalHops(route) {
		out.mixedFence, e = h.mixedExitFence(ctx, route, changed.IR)
		if e != nil {
			return out, e
		}
		mixedFingerprint = out.mixedFence.Fingerprint()
	}
	reviewCandidate, e := exitReviewCandidate(changed)
	if e != nil {
		return out, e
	}
	reviewInput := struct {
		MixedFingerprint string
		Actor            string
		RouteID          string
		Input            exitChangeInput
		Compares         []store.RecordCompare
		Sets             []store.RecordSetCompare
		Candidate        domain.ExitRetarget
	}{mixedFingerprint, actor, routeID, tokenInput, semanticExitReviewCompares(proof.Compares), proof.Sets, reviewCandidate}
	reviewToken, e := h.s.ReviewToken("exit-review/v1", reviewInput)
	if e != nil {
		return out, e
	}
	var beforeTLS *domain.ServerTLSOptions
	for _, program := range out.deployment.IR.Programs {
		if program.Listener.ID == oldEndpoints[1].ID {
			beforeTLS = program.TLS
		}
	}
	readiness := exitApplicationReadiness{State: "requires-apply-check"}
	for _, program := range changed.IR.Programs {
		if program.Listener.Connection.TLS != nil && program.Listener.Connection.TLS.Enabled && program.Listener.Connection.TLS.Reality == nil && !program.Listener.HasTLSCertificateProvider() && (program.TLS == nil || program.TLS.CertificatePEM == "" || program.TLS.PrivateKeyPEM == "") {
			readiness.State = "blocked"
			readiness.Code = "tls-material-required"
			readiness.EndpointIDs = append(readiness.EndpointIDs, program.Listener.ID)
		}
	}
	oldProgramRetained := false
	for _, program := range changed.IR.Programs {
		if program.Listener.ID == oldEndpoints[1].ID {
			oldProgramRetained = true
			break
		}
	}
	out.review = exitChangeReview{SecurityChanges: exitSecurityChanges(oldEndpoints[1].Connection, endpoint.Connection), ApplicationReadiness: readiness, RouteID: routeID, RouteName: route.Name, ReviewToken: reviewToken, Before: view(oldEndpoints[1], beforeAddress, beforeTLS), After: view(endpoint, dial.Host, target.TLS), AffectedUsers: changed.AffectedUsers, AddedProgram: changed.AddedProgram, IsolatedConnector: true, LegacyNormalized: changed.LegacyNormalized, PublicEntryPreserved: true, CredentialsPreserved: true, OldProgramRetained: oldProgramRetained}
	if out.mixedFence != nil {
		beforePath := summarizePublishedRoute(route, out.deployment.IR.Programs)
		afterPath := summarizePublishedRoute(changed.Route, changed.IR.Programs)
		out.review.BeforePath, out.review.AfterPath = &beforePath, &afterPath
	}
	return out, nil
}

// prepareExitTransitBindings keeps published user credentials scoped to the
// account when the replacement listener requires authentication. These tenant
// grant writes and issued-credential fences commit with the deployment draft.
func (h *server) prepareExitTransitBindings(out *preparedExitChange, changed *domain.ExitRetarget, routeID, oldExitID string) error {
	proof := &out.proof
	entryIndex := -1
	targetIndex := -1
	for i := range changed.IR.Programs {
		switch changed.IR.Programs[i].Listener.ID {
		case changed.Route.Path.Entry:
			entryIndex = i
		case changed.Route.Path.Exit:
			targetIndex = i
		}
	}
	if entryIndex < 0 || targetIndex < 0 {
		return exitBlocked("EXIT_TRANSIT_BINDING_INVALID", "无法定位线路入口和出口，原设置保持不变。")
	}
	entry := &changed.IR.Programs[entryIndex]
	target := changed.IR.Programs[targetIndex].Listener
	type grantRecord struct {
		grant PublicEntryGrant
	}
	grants := map[string]grantRecord{}
	loaded := map[string]bool{}
	identities := map[string]domain.ServerPrincipal{}
	for _, principal := range entry.Principals {
		if principal.RouteID == routeID {
			identities[principal.SubjectID] = principal
		}
	}
	for i := range entry.Principals {
		principal := entry.Principals[i]
		if principal.RouteID != routeID {
			continue
		}
		if principal.SubjectID == "" || principal.AccountID == "" || principal.CredentialVersion == "" {
			return exitBlocked("EXIT_TRANSIT_BINDING_INVALID", "线路用户授权信息不完整，原设置保持不变。")
		}
		if !loaded[principal.AccountID] {
			loaded[principal.AccountID] = true
			kind := store.TenantKind(principal.AccountID, "platform-entries")
			records, err := h.s.TenantList(principal.AccountID, "platform-entries")
			if err != nil {
				return err
			}
			ids := make([]string, 0, len(records))
			for _, raw := range records {
				var recordIdentity struct {
					ID string `json:"id"`
				}
				if json.Unmarshal(raw, &recordIdentity) != nil || !domain.ValidID(recordIdentity.ID) {
					return exitBlocked("EXIT_TRANSIT_GRANT_INVALID", "线路授权记录无法核对，原设置保持不变。")
				}
				ids = append(ids, recordIdentity.ID)
				proof.Compares = append(proof.Compares, store.RecordCompare{Kind: kind, ID: recordIdentity.ID, Expected: raw})
				var grant PublicEntryGrant
				if strictSupported(raw, &grant) != nil {
					return exitBlocked("EXIT_TRANSIT_GRANT_INVALID", "线路授权包含不支持的设置，原设置保持不变。")
				}
				identity, assigned := identities[grant.SubjectID]
				if assigned && identity.AccountID == principal.AccountID && grant.UserID == principal.AccountID && grant.RouteID == routeID && grant.PublishedRouteID == routeID && grant.DeploymentID == changed.Route.DeploymentID && grant.CredentialVersion == identity.CredentialVersion {
					if _, duplicate := grants[grant.SubjectID]; duplicate {
						return exitBlocked("EXIT_TRANSIT_GRANT_AMBIGUOUS", "线路存在重复用户授权，原设置保持不变。")
					}
					grants[grant.SubjectID] = grantRecord{grant: grant}
				}
			}
			sort.Strings(ids)
			proof.Sets = append(proof.Sets, store.RecordSetCompare{Kind: kind, IDs: ids})
		}
		record, ok := grants[principal.SubjectID]
		if !ok || record.grant.Revoked {
			return exitBlocked("EXIT_TRANSIT_GRANT_MISSING", "线路用户授权已不存在或已撤销，原设置保持不变。")
		}
		removeTransitBindings(&changed.IR, principal.SubjectID, record.grant.TransitCredentials)
		if target.Authentication == "principals" {
			pair := changed.Route
			pair.EndpointIDs = []string{changed.Route.Path.Entry, changed.Route.Path.Exit}
			endpoints := []domain.ManagedEndpoint{entry.Listener, target}
			baseAction := principal.Action
			action, binding, issued, err := provisionTransitBinding(&changed.IR, pair, endpoints, principal, baseAction)
			if err != nil || binding == nil || issued == nil {
				return exitBlocked("EXIT_TRANSIT_BINDING_UNSUPPORTED", "无法为所选出口建立独立的用户中转凭据；原设置保持不变。")
			}
			entry = nil
			for j := range changed.IR.Programs {
				if changed.IR.Programs[j].Listener.ID == pair.Path.Entry {
					entry = &changed.IR.Programs[j]
					break
				}
			}
			if entry == nil {
				return exitBlocked("EXIT_TRANSIT_BINDING_INVALID", "无法定位线路入口，原设置保持不变。")
			}
			updated := false
			for j := range entry.Principals {
				if entry.Principals[j].SubjectID == principal.SubjectID && entry.Principals[j].RouteID == routeID && entry.Principals[j].CredentialVersion == principal.CredentialVersion {
					entry.Principals[j].Action = action
					updated = true
				}
			}
			if !updated {
				return exitBlocked("EXIT_TRANSIT_BINDING_INVALID", "无法更新线路用户的出口绑定，原设置保持不变。")
			}
			record.grant.TransitCredentials = []TransitCredentialBinding{*binding}
			keys := []string{issuedPrincipalCredentialIdentityKey(target.Connection.Protocol, issued.Credential)}
			if domain.PrincipalUsesUsername(target.Connection.Protocol) && issued.Credential.Password != "" {
				keys = append(keys, "password:"+issued.Credential.Password)
			}
			for _, k := range keys {
				issuedID := issued.InstanceID + ":" + auth.Digest(k)
				var priorRaw json.RawMessage
				var expectedIssued any
				if err := h.s.Get("issued-principal-credentials", issuedID, &priorRaw); err == nil {
					var previous string
					if json.Unmarshal(priorRaw, &previous) != nil || previous != principal.SubjectID {
						return exitBlocked("EXIT_TRANSIT_CREDENTIAL_REUSED", "新出口凭据已被使用，请重新检查后重试。")
					}
					expectedIssued = priorRaw
				} else if err != store.ErrNotFound {
					return err
				}
				proof.Compares = append(proof.Compares, store.RecordCompare{Kind: "issued-principal-credentials", ID: issuedID, Expected: expectedIssued})
				out.credentialWrites = append(out.credentialWrites, store.RecordWrite{Kind: "issued-principal-credentials", ID: issuedID, Value: principal.SubjectID})
			}
			if issued.Managed {
				transitBinding := store.EntryAdmissionBinding{
					ID:                principal.SubjectID,
					InstanceID:        issued.InstanceID,
					EntryID:           issued.EndpointID,
					SubjectID:         principal.SubjectID,
					UserID:            principal.AccountID,
					RouteID:           routeID,
					GrantID:           record.grant.ID,
					CredentialVersion: principal.CredentialVersion,
					OutputID:          record.grant.OutputID,
					OutputRevision:    record.grant.OutputRevision,
					TransitRelay:      true,
				}
				transitBindingRecord, err := store.EntryAdmissionBindingRecord(transitBinding)
				if err != nil {
					return err
				}
				var existingBinding json.RawMessage
				var expectedBinding any
				if err := h.s.Get(transitBindingRecord.Kind, transitBindingRecord.ID, &existingBinding); err == nil {
					expectedBinding = existingBinding
				} else if !errors.Is(err, store.ErrNotFound) {
					return err
				}
				proof.Compares = append(proof.Compares, store.RecordCompare{Kind: transitBindingRecord.Kind, ID: transitBindingRecord.ID, Expected: expectedBinding})
				out.credentialWrites = append(out.credentialWrites, transitBindingRecord)
				if transitBinding.OutputID != "" || transitBinding.OutputRevision != "" {
					var existingClaim json.RawMessage
					var expectedClaim any
					if err := h.s.Get("output-attribution-claims", transitBindingRecord.ID, &existingClaim); err == nil {
						expectedClaim = existingClaim
					} else if !errors.Is(err, store.ErrNotFound) {
						return err
					}
					proof.Compares = append(proof.Compares, store.RecordCompare{Kind: "output-attribution-claims", ID: transitBindingRecord.ID, Expected: expectedClaim})
					out.credentialWrites = append(out.credentialWrites, store.RecordWrite{Kind: "output-attribution-claims", ID: transitBindingRecord.ID, Value: store.OutputAttributionClaim{Binding: transitBinding}})
				}
			}
		} else {
			record.grant.TransitCredentials = nil
		}
		record.grant.RouteAction = principal.Action
		if target.Authentication == "principals" {
			for _, candidate := range entry.Principals {
				if candidate.SubjectID == principal.SubjectID && candidate.RouteID == routeID {
					record.grant.RouteAction = candidate.Action
					break
				}
			}
		}
		kind := store.TenantKind(principal.AccountID, "platform-entries")
		out.grantWrites = append(out.grantWrites, store.RecordWrite{Kind: kind, ID: record.grant.ID, Value: record.grant})
		grants[principal.SubjectID] = record
	}
	if oldExitID != "" && oldExitID != changed.Route.Path.Entry && oldExitID != changed.Route.Path.Exit {
		pruned := changed.IR.Programs[:0]
		for _, program := range changed.IR.Programs {
			if program.Listener.ID == oldExitID && render.IsManagedServerAdapter(program.Instance.AdapterID) && len(program.Principals) == 0 {
				continue
			}
			pruned = append(pruned, program)
		}
		changed.IR.Programs = pruned
	}
	return nil
}

func exitReviewCandidate(changed domain.ExitRetarget) (domain.ExitRetarget, error) {
	raw, err := json.Marshal(changed)
	if err != nil {
		return changed, err
	}
	var candidate domain.ExitRetarget
	if err = json.Unmarshal(raw, &candidate); err != nil {
		return changed, err
	}
	for i := range candidate.IR.Programs {
		program := &candidate.IR.Programs[i]
		if program.Listener.ID == candidate.Route.Path.Entry {
			for j := range program.Connectors {
				program.Connectors[j].Connection.UUID = ""
				program.Connectors[j].Connection.Password = ""
				program.Connectors[j].Connection.Username = ""
			}
		}
		if program.Listener.ID == candidate.Route.Path.Exit {
			for j := range program.Principals {
				if program.Principals[j].RouteID == candidate.Route.ID {
					program.Principals[j].Credential = domain.PrincipalCredential{}
				}
			}
		}
	}
	return candidate, nil
}

// Capture every activation baseline and pending Fleet membership. Direct apply
// and Fleet execute also compare the deployment, so either side of a race loses
// its old proof rather than scheduling an unseen intermediate intent.
func (h *server) exitActivationFence(proof *preparedFleet, ir domain.ServerDeploymentIR) error {
	instances := map[string]bool{}
	for _, p := range ir.Programs {
		instances[p.Instance.ID] = true
		var desired controlprotocol.Desired
		var state controlprotocol.State
		if e := h.fleetRead(proof, "agent-desired", p.Instance.ID, &desired, true); e != nil {
			return e
		}
		if e := h.fleetRead(proof, "agent-observations", p.Instance.ID, &state, true); e != nil {
			return e
		}
		if state.RecoveryRequired {
			return exitConflict("EXIT_RECOVERY_REQUIRED", "相关核心仍需恢复确认，请先在执行记录中处理。")
		}
		if desired.Generation > 0 {
			terminal := state.Phase == controlprotocol.ValidationFailed || state.Phase == controlprotocol.ApplyFailed || state.Phase == controlprotocol.Blocked
			complete := state.NativeChecked && state.Phase == controlprotocol.ObservedConformant && state.Observed != nil && state.Observed.Known && state.Observed.Quiescent && state.Observed.Identity == desired.Identity()
			if !complete && !(terminal && state.Desired != nil && *state.Desired == desired.Identity()) {
				return exitConflict("EXIT_APPLY_ACTIVE", "此路径仍有待执行或结果待确认的应用，请先在执行记录中处理，再更换出口。")
			}
		}
	}
	records, e := h.s.List("fleet-batches")
	if e != nil {
		return e
	}
	ids := []string{}
	for _, raw := range records {
		var record fleetRecord
		if json.Unmarshal(raw, &record) != nil || !domain.ValidID(record.Batch.ID) {
			return fmt.Errorf("cannot check execution records")
		}
		ids = append(ids, record.Batch.ID)
		proof.Compares = append(proof.Compares, store.RecordCompare{Kind: "fleet-batches", ID: record.Batch.ID, Expected: raw})
		touched, started, pending := false, len(record.Requests) > 0, false
		for _, target := range record.Batch.Targets {
			if instances[target.InstanceID] {
				touched = true
			}
			if len(target.Attempts) == 0 {
				pending = true
				continue
			}
			started = true
			attempt := target.Attempts[len(target.Attempts)-1]
			var state controlprotocol.State
			var observation *controlprotocol.State
			if attempt.Identity != nil {
				if e = h.fleetRead(proof, "agent-operation-observations", attempt.Identity.OperationID, &state, true); e != nil {
					return e
				}
				if state.Desired != nil || state.Observed != nil {
					observation = &state
				}
			}
			result := fleet.Outcome(record.Batch.Action, attempt, observation, time.Now())
			if result.Status != "succeeded" && result.Status != "failed" && result.Status != "superseded" {
				pending = true
			}
		}
		if touched && started && pending {
			return exitConflict("EXIT_FLEET_ACTIVE", "相关核心仍有未完成的批次，请先在执行记录中处理，再更换出口。")
		}
	}
	proof.Sets = append(proof.Sets, store.RecordSetCompare{Kind: "fleet-batches", IDs: ids})
	return nil
}

// The review binds semantic activation evidence, not a harmless observation
// timestamp. Commit still captures and CAS-checks the complete current records.
func semanticExitReviewCompares(compares []store.RecordCompare) []store.RecordCompare {
	out := make([]store.RecordCompare, 0, len(compares))
	for _, compare := range compares {
		// Generated transit credentials are intentionally fresh on commit and
		// scrubbed from the candidate token; their absence is still fenced by the
		// transaction's nil comparison.
		if compare.Kind == "issued-principal-credentials" {
			continue
		}
		if compare.Expected == nil || (compare.Kind != "agent-observations" && compare.Kind != "agent-operation-observations") {
			out = append(out, compare)
			continue
		}
		raw, err := json.Marshal(compare.Expected)
		if err != nil {
			out = append(out, compare)
			continue
		}
		var state controlprotocol.State
		if json.Unmarshal(raw, &state) != nil {
			out = append(out, compare)
			continue
		}
		// Sequence is transport freshness, not changed activation evidence.
		state.ReportSequence = 0
		if state.Observed != nil {
			state.Observed.ObservedAt = time.Time{}
			state.Observed.Evidence = ""
		}
		compare.Expected = state
		out = append(out, compare)
	}
	return out
}

// Describe adopted security differences without returning private parameters.
func exitSecurityChanges(before, after domain.Connection) []string {
	changes := []string{}
	oldTLS, newTLS := before.TLS != nil && before.TLS.Enabled, after.TLS != nil && after.TLS.Enabled
	if oldTLS && !newTLS {
		changes = append(changes, "tls-disabled")
	}
	if !oldTLS && newTLS {
		changes = append(changes, "tls-enabled")
	}
	oldName, newName := "", ""
	if before.TLS != nil {
		oldName = before.TLS.ServerName
	}
	if after.TLS != nil {
		newName = after.TLS.ServerName
	}
	if oldName != newName {
		changes = append(changes, "server-name-changed")
	}
	if before.TLS != nil && after.TLS != nil && (before.TLS.Fingerprint != after.TLS.Fingerprint || !reflect.DeepEqual(before.TLS.ALPN, after.TLS.ALPN) || !reflect.DeepEqual(before.TLS.Reality, after.TLS.Reality)) {
		changes = append(changes, "tls-options-changed")
	}
	if !reflect.DeepEqual(before.Transport, after.Transport) {
		changes = append(changes, "transport-settings-changed")
	}
	if before.Flow != after.Flow {
		changes = append(changes, "flow-changed")
	}
	if before.PacketEncoding != after.PacketEncoding {
		changes = append(changes, "packet-encoding-changed")
	}
	return changes
}
