package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"net"
	"net/http"
	"reflect"
	"routeweaver/internal/auth"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/fleet"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
	"sort"
	"strconv"
	"strings"
	"time"
)

type instanceDeploymentSummary struct {
	InstanceID         string               `json:"instanceId"`
	InstanceName       string               `json:"instanceName"`
	HostID             string               `json:"hostId"`
	HostName           string               `json:"hostName"`
	HostAddress        string               `json:"hostAddress"`
	AdapterID          string               `json:"adapterId"`
	Version            string               `json:"version"`
	DeploymentID       string               `json:"deploymentId"`
	Status             string               `json:"status" enum:"unconfigured,error,pending,queued,up-to-date"`
	Enrolled           bool                 `json:"enrolled"`
	ObservedPhase      string               `json:"observedPhase,omitempty"`
	ObservedGeneration string               `json:"observedGeneration,omitempty"`
	DesiredGeneration  string               `json:"desiredGeneration,omitempty"`
	ObservedAt         *time.Time           `json:"observedAt,omitempty"`
	Paths              []compiledPathChange `json:"paths"`
	ListenerCount      int                  `json:"listenerCount"`
	PendingPathCount   int                  `json:"pendingPathCount"`
	DiffCount          int                  `json:"diffCount"`
	Diagnostics        []string             `json:"diagnostics"`
	Fingerprint        string               `json:"fingerprint,omitempty"`
}

type compiledListenerDebugView struct {
	ListenerID         string `json:"listenerId"`
	ListenerName       string `json:"listenerName"`
	PathID             string `json:"pathId"`
	PathName           string `json:"pathName"`
	Protocol           string `json:"protocol"`
	ListenHost         string `json:"listenHost"`
	Port               int    `json:"port"`
	PrincipalCount     int    `json:"principalCount"`
	RuleCount          int    `json:"ruleCount"`
	ConnectorCount     int    `json:"connectorCount"`
	DefaultActionKind  string `json:"defaultActionKind,omitempty"`
	DefaultActionRef   string `json:"defaultActionRef,omitempty"`
	DefaultActionLabel string `json:"defaultActionLabel,omitempty"`
}

type materializedOutboundView struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Kind           string `json:"kind" enum:"transit,external,direct"`
	Protocol       string `json:"protocol"`
	Address        string `json:"address"`
	SourcePathID   string `json:"sourcePathId,omitempty"`
	SourcePathName string `json:"sourcePathName,omitempty"`
	ListenerName   string `json:"listenerName,omitempty"`
	Via            string `json:"via,omitempty"`
}

type instanceDeploymentPreview struct {
	instanceDeploymentSummary
	Artifacts              []domain.Artifact           `json:"artifacts"`
	Diff                   []fleet.ConfigChange        `json:"diff"`
	Listeners              []compiledListenerDebugView `json:"listeners"`
	Outbounds              []materializedOutboundView  `json:"outbounds"`
	CohostedUnchangedPaths []compiledPathChange        `json:"cohostedUnchangedPaths"`
	PathRevisions          map[string]string           `json:"pathRevisions"`
	IRSummary              any                         `json:"irSummary,omitempty"`
}

type instanceDeployRequest struct {
	OperationID          string            `json:"operationId"`
	LeaseSeconds         int               `json:"leaseSeconds"`
	AccessAllowed        *bool             `json:"accessAllowed"`
	QuotaCertain         *bool             `json:"quotaCertain"`
	ExpectedFingerprints map[string]string `json:"expectedFingerprints"`
}

type instanceDeployResponse struct {
	OperationID string                `json:"operationId"`
	Status      string                `json:"status"`
	Code        string                `json:"code,omitempty"`
	Detail      string                `json:"detail,omitempty"`
	Instances   []publicationInstance `json:"instances"`
}

func (h *server) registerInstanceDeployments(r chi.Router) {
	r.Get("/instance-deployments", h.listInstanceDeployments)
	r.Get("/instance-deployments/{instanceId}/preview", h.previewInstanceDeployment)
	r.Post("/instance-deployments/deploy", h.deployInstanceDeployments)
}

func (h *server) buildInstanceDeploymentSummary(res *compiledInstanceResult) instanceDeploymentSummary {
	instName := res.Instance.Name
	if instName == "" {
		instName = res.Instance.ID
	}
	hostName := res.Host.Name
	if hostName == "" {
		hostName = res.Instance.HostID
	}
	pendingCount := 0
	for _, p := range res.Paths {
		if p.Change != "unchanged" {
			pendingCount++
		}
	}
	s := instanceDeploymentSummary{
		InstanceID:       res.Instance.ID,
		InstanceName:     instName,
		HostID:           res.Instance.HostID,
		HostName:         hostName,
		HostAddress:      res.Host.Address,
		AdapterID:        res.Instance.AdapterID,
		Version:          res.Instance.Version,
		DeploymentID:     res.DeploymentID,
		Status:           res.Status,
		Enrolled:         res.Enrolled,
		Paths:            res.Paths,
		ListenerCount:    len(res.IR.Programs),
		PendingPathCount: pendingCount,
		DiffCount:        len(res.Diff),
		Diagnostics:      res.Diagnostics,
		Fingerprint:      res.Fingerprint,
	}
	if res.Desired != nil && res.Desired.Generation > 0 {
		s.DesiredGeneration = fmt.Sprintf("%d", res.Desired.Generation)
	}
	if res.Observation != nil {
		s.ObservedPhase = res.Observation.Phase
		if res.Observation.Observed != nil {
			s.ObservedGeneration = fmt.Sprintf("%d", res.Observation.Observed.Generation)
			at := res.Observation.Observed.ObservedAt
			s.ObservedAt = &at
		}
	}
	return s
}

func (h *server) listInstanceDeployments(w http.ResponseWriter, r *http.Request) {
	inv, err := h.preloadCompiledInventory()
	if err != nil {
		storeError(w, err)
		return
	}
	instances := make([]domain.CoreInstance, 0, len(inv.Instances))
	for _, ci := range inv.Instances {
		instances = append(instances, ci)
	}
	sort.Slice(instances, func(i, j int) bool {
		if instances[i].HostID != instances[j].HostID {
			return instances[i].HostID < instances[j].HostID
		}
		return instances[i].ID < instances[j].ID
	})
	out := make([]instanceDeploymentSummary, 0, len(instances))
	for _, ci := range instances {
		compiled, err := h.compileInstanceDeploymentWithInventory(ci.ID, inv)
		if err != nil {
			storeError(w, err)
			return
		}
		out = append(out, h.buildInstanceDeploymentSummary(compiled))
	}
	writeJSON(w, 200, out)
}

func resolveHopTemplateEndpoint(connectorID, nextManagedID string, endpoints map[string]domain.ManagedEndpoint) (domain.ManagedEndpoint, bool) {
	if strings.HasPrefix(connectorID, "hop_") {
		rest := strings.TrimPrefix(connectorID, "hop_")
		epID, _, _ := strings.Cut(rest, "__")
		if ep, ok := endpoints[epID]; ok {
			return ep, true
		}
	}
	if nextManagedID != "" {
		if ep, ok := endpoints[nextManagedID]; ok {
			return ep, true
		}
	}
	return domain.ManagedEndpoint{}, false
}

func buildMaterializedInstanceViews(compiled *compiledInstanceResult) ([]compiledListenerDebugView, []materializedOutboundView, []compiledPathChange) {
	cohosted := []compiledPathChange{}
	for _, p := range compiled.Paths {
		if p.Change == "unchanged" {
			cohosted = append(cohosted, p)
		}
	}
	sourcePrograms := compiled.LogicalPrograms
	if len(sourcePrograms) == 0 && len(compiled.IR.Programs) > 0 {
		pathByListener := map[string]compiledPathChange{}
		for _, p := range compiled.Paths {
			for _, lid := range p.ListenerIDs {
				pathByListener[lid] = p
			}
		}
		sourcePrograms = make([]compiledLogicalProgram, 0, len(compiled.IR.Programs))
		for _, prog := range compiled.IR.Programs {
			pi := pathByListener[prog.Listener.ID]
			sourcePrograms = append(sourcePrograms, compiledLogicalProgram{
				PathID:           pi.PathID,
				PathName:         pi.Name,
				NextManagedHopID: compiled.NextManagedHop[prog.Listener.ID],
				Program:          prog,
			})
		}
	}
	listeners := make([]compiledListenerDebugView, 0, len(sourcePrograms))
	outbounds := []materializedOutboundView{}
	seenOutbound := map[string]bool{}
	describeConnector := func(c domain.ServerConnector) (proto string, addr string) {
		if c.WireGuard != nil {
			if len(c.WireGuard.Peers) > 0 {
				return "WireGuard", c.WireGuard.Peers[0].Endpoint
			}
			return "WireGuard", "—"
		}
		if c.OpenVPN != nil {
			if c.Connection.Host != "" && c.Connection.Port > 0 {
				return "OpenVPN", net.JoinHostPort(c.Connection.Host, strconv.Itoa(c.Connection.Port))
			}
			return "OpenVPN", "—"
		}
		if c.OpenConnect != nil {
			if c.OpenConnect.Server != "" {
				return "OpenConnect", c.OpenConnect.Server
			}
			if c.Connection.Host != "" && c.Connection.Port > 0 {
				return "OpenConnect", net.JoinHostPort(c.Connection.Host, strconv.Itoa(c.Connection.Port))
			}
			return "OpenConnect", "—"
		}
		if c.Tailscale != nil {
			if c.Tailscale.Hostname != "" {
				return "Tailscale", c.Tailscale.Hostname
			}
			return "Tailscale", "Tailnet"
		}
		proto = c.Connection.Protocol
		if c.Connection.Host != "" && c.Connection.Port > 0 {
			addr = net.JoinHostPort(c.Connection.Host, strconv.Itoa(c.Connection.Port))
		}
		return proto, addr
	}
	for _, lp := range sourcePrograms {
		prog := lp.Program
		nextManagedID := lp.NextManagedHopID
		actionKind := prog.DefaultAction.Kind
		if actionKind == "" {
			actionKind = "direct"
		}
		actionLabel := "直连"
		switch actionKind {
		case "reject":
			if nextManagedID != "" && len(prog.Principals) > 0 {
				actionKind = "forward"
				if targetEP, ok := compiled.Endpoints[nextManagedID]; ok && targetEP.Name != "" {
					actionLabel = "自动中转 → " + targetEP.Name
				} else {
					actionLabel = "自动中转"
				}
			} else {
				actionLabel = "拒绝"
			}
		case "forward":
			if node, ok := compiled.Nodes[prog.DefaultAction.Ref]; ok {
				actionLabel = "外部出站 → " + node.Name
			} else if targetEP, ok := resolveHopTemplateEndpoint(prog.DefaultAction.Ref, nextManagedID, compiled.Endpoints); ok {
				actionLabel = "自动中转 → " + targetEP.Name
			} else if nextManagedID != "" {
				actionLabel = "自动中转"
			} else if prog.DefaultAction.Ref != "" {
				actionLabel = "转发 → " + prog.DefaultAction.Ref
			}
		}
		listeners = append(listeners, compiledListenerDebugView{
			ListenerID:         prog.Listener.ID,
			ListenerName:       prog.Listener.Name,
			PathID:             lp.PathID,
			PathName:           lp.PathName,
			Protocol:           prog.Listener.Connection.Protocol,
			ListenHost:         prog.Listener.Connection.Host,
			Port:               prog.Listener.Connection.Port,
			PrincipalCount:     len(prog.Principals),
			RuleCount:          len(prog.Rules),
			ConnectorCount:     len(prog.Connectors),
			DefaultActionKind:  actionKind,
			DefaultActionRef:   prog.DefaultAction.Ref,
			DefaultActionLabel: actionLabel,
		})
		for _, c := range prog.Connectors {
			if transitConnector(c.ID) {
				continue // skip per-user cloned transit_xxx entries; show the logical hop outbound
			}
			dedupeKey := lp.PathID + "\x00" + c.ID
			if seenOutbound[dedupeKey] {
				continue
			}
			seenOutbound[dedupeKey] = true
			proto, addr := describeConnector(c)
			kind := "external"
			name := c.Name
			if node, ok := compiled.Nodes[c.ID]; ok {
				kind = "external"
				name = node.Name
			} else if len(c.ID) > 4 && c.ID[:4] == "hop_" {
				kind = "transit"
				if targetEP, ok := resolveHopTemplateEndpoint(c.ID, nextManagedID, compiled.Endpoints); ok && targetEP.Name != "" {
					name = "中转 → " + targetEP.Name
				} else if name == "" {
					name = "链式中转出站"
				}
			} else if nextManagedID != "" {
				if targetEP, ok := compiled.Endpoints[nextManagedID]; ok &&
					(sameTransitEndpointOrIngress(c.Connection, targetEP) ||
						(len(c.Name) >= 20 && c.Name[:20] == "Transit template to ")) {
					kind = "transit"
					if targetEP.Name != "" {
						name = "中转 → " + targetEP.Name
					} else {
						name = "链式中转出站"
					}
				}
			}
			if name == "" {
				name = c.ID
			}
			outbounds = append(outbounds, materializedOutboundView{
				ID:             c.ID,
				Name:           name,
				Kind:           kind,
				Protocol:       proto,
				Address:        addr,
				SourcePathID:   lp.PathID,
				SourcePathName: lp.PathName,
				ListenerName:   prog.Listener.Name,
				Via:            c.Via,
			})
		}
	}
	return listeners, outbounds, cohosted
}

func (h *server) previewInstanceDeployment(w http.ResponseWriter, r *http.Request) {
	instanceID := chi.URLParam(r, "instanceId")
	compiled, err := h.compileInstanceDeployment(instanceID)
	if err != nil {
		storeError(w, err)
		return
	}
	redactedArtifacts := make([]domain.Artifact, 0, len(compiled.Artifacts))
	for _, a := range compiled.Artifacts {
		if a.Encoding != "" {
			redactedArtifacts = append(redactedArtifacts, domain.Artifact{Path: a.Path, Content: "[Binary artifact]", Encoding: a.Encoding})
		} else {
			redactedArtifacts = append(redactedArtifacts, domain.Artifact{Path: a.Path, Content: redactArtifact(a.Content)})
		}
	}
	listeners, outbounds, cohosted := buildMaterializedInstanceViews(compiled)
	preview := instanceDeploymentPreview{
		instanceDeploymentSummary: h.buildInstanceDeploymentSummary(compiled),
		Artifacts:                 redactedArtifacts,
		Diff:                      compiled.Diff,
		Listeners:                 listeners,
		Outbounds:                 outbounds,
		CohostedUnchangedPaths:    cohosted,
		PathRevisions:             compiled.PathRevisions,
		IRSummary:                 serverSummary(compiled.IR),
	}
	writeJSON(w, 200, preview)
}

func (h *server) deployInstanceDeployments(w http.ResponseWriter, r *http.Request) {
	var in instanceDeployRequest
	if !decode(w, r, &in) {
		return
	}
	if in.AccessAllowed == nil || in.QuotaCertain == nil {
		fail(w, 400, "explicit boolean acknowledgements are required")
		return
	}
	if !domain.ValidID(in.OperationID) || in.LeaseSeconds < 30 || in.LeaseSeconds > 3600 || len(in.ExpectedFingerprints) == 0 {
		fail(w, 400, "valid operationId, leaseSeconds (30-3600), and expectedFingerprints are required")
		return
	}
	actor := current(r).Account.ID
	reqDigest, err := instanceDeployRequestDigest(actor, in)
	if err != nil {
		fail(w, 500, "cannot hash deploy request")
		return
	}
	receiptID := "instdeploy_" + in.OperationID
	var priorReceipt instanceDeployReceipt
	if err := h.s.Get("publication-receipts", receiptID, &priorReceipt); err == nil {
		if priorReceipt.RequestDigest != reqDigest {
			writeJSON(w, http.StatusConflict, map[string]any{
				"code":   "PUBLICATION_OPERATION_REUSED",
				"detail": "此下发操作 ID 已被不同的请求参数占用，请使用新的 operationId 重试",
			})
			return
		}
		writeJSON(w, 200, priorReceipt.Response)
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		storeError(w, err)
		return
	}

	instanceIDs := sortedKeys(in.ExpectedFingerprints)
	compiledByID := map[string]*compiledInstanceResult{}
	allCompares := []store.RecordCompare{{Kind: "publication-receipts", ID: receiptID}}
	allSets := []store.RecordSetCompare{}
	seenCompare := map[string]bool{"publication-receipts\x00" + receiptID: true}
	seenSet := map[string]bool{}
	desireds := map[string]controlprotocol.Desired{}
	manifests := map[string]domain.PublishedManifest{}
	serviceIntents := map[string]serviceIntent{}
	ownerships := map[string]instanceOwnership{}
	compiledDeployments := map[string]ServerDeployment{}

	action := "configure"
	if !*in.AccessAllowed {
		action = "stop"
	}
	if *in.AccessAllowed && *in.QuotaCertain {
		authority := serviceIntent{ActorID: actor}
		if actor == "operator" {
			authority.AuthorityDigest = auth.Digest(h.opts.AdminToken)
		}
		authorityProof := &preparedFleet{}
		if err := h.checkServiceAuthority(authorityProof, authority); err != nil {
			writeJSON(w, 200, instanceDeployResponse{
				OperationID: in.OperationID,
				Status:      "definitively-rejected",
				Code:        "PUBLICATION_REJECTED",
				Detail:      "持续服务需要有效的管理员授权",
				Instances:   []publicationInstance{},
			})
			return
		}
		for _, c := range authorityProof.Compares {
			k := c.Kind + "\x00" + c.ID
			if !seenCompare[k] {
				seenCompare[k] = true
				allCompares = append(allCompares, c)
			}
		}
	}

	now := time.Now().UTC()
	for _, id := range instanceIDs {
		if !domain.ValidID(id) {
			fail(w, 400, fmt.Sprintf("invalid instance id %q", id))
			return
		}
		compiled, err := h.compileInstanceDeployment(id)
		if err != nil {
			storeError(w, err)
			return
		}
		if compiled.Status == "error" || len(compiled.Diagnostics) > 0 {
			writeJSON(w, 200, instanceDeployResponse{
				OperationID: in.OperationID,
				Status:      "definitively-rejected",
				Code:        "PUBLICATION_REJECTED",
				Detail:      fmt.Sprintf("实例 %s 编译失败: %s", id, compiled.Diagnostics[0]),
				Instances:   []publicationInstance{},
			})
			return
		}
		if action != "stop" {
			if len(compiled.IR.Programs) == 0 {
				writeJSON(w, 200, instanceDeployResponse{
					OperationID: in.OperationID,
					Status:      "definitively-rejected",
					Code:        "PUBLICATION_REJECTED",
					Detail:      fmt.Sprintf("实例 %s 当前没有启用的转发路径可下发；如需停用核心请在执行任务中执行停止操作", id),
					Instances:   []publicationInstance{},
				})
				return
			}
			if expected := in.ExpectedFingerprints[id]; expected == "" || expected != compiled.Fingerprint {
				writeJSON(w, 200, instanceDeployResponse{
					OperationID: in.OperationID,
					Status:      "definitively-rejected",
					Code:        "SERVER_DRAFT_CHANGED",
					Detail:      fmt.Sprintf("实例 %s 的转发路径或端点配置已变化，请重新检查编译预览后再下发", id),
					Instances:   []publicationInstance{},
				})
				return
			}
		} else if compiled.Fingerprint != "" {
			if expected := in.ExpectedFingerprints[id]; expected == "" || expected != compiled.Fingerprint {
				writeJSON(w, 200, instanceDeployResponse{
					OperationID: in.OperationID,
					Status:      "definitively-rejected",
					Code:        "SERVER_DRAFT_CHANGED",
					Detail:      fmt.Sprintf("实例 %s 的转发路径或端点配置已变化，请重新检查编译预览后再下发", id),
					Instances:   []publicationInstance{},
				})
				return
			}
		}
		if !compiled.Enrolled {
			writeJSON(w, 200, instanceDeployResponse{
				OperationID: in.OperationID,
				Status:      "definitively-rejected",
				Code:        "PUBLICATION_REJECTED",
				Detail:      fmt.Sprintf("实例 %s 未接入有效 Agent 或授权已过期，请先恢复节点接入", id),
				Instances:   []publicationInstance{},
			})
			return
		}
		ownerProof := &preparedFleet{}
		ownership, err := h.prepareInstanceOwnership(ownerProof, id, compiled.DeploymentID, action)
		if err != nil {
			var conflict *ownershipConflict
			if errors.As(err, &conflict) {
				writeJSON(w, 200, instanceDeployResponse{
					OperationID: in.OperationID,
					Status:      "definitively-rejected",
					Code:        "INSTANCE_OWNERSHIP_CONFLICT",
					Detail:      conflict.Error(),
					Instances:   []publicationInstance{},
				})
				return
			}
			storeError(w, err)
			return
		}
		ownerships[id] = ownership
		for _, c := range ownerProof.Compares {
			k := c.Kind + "\x00" + c.ID
			if !seenCompare[k] {
				seenCompare[k] = true
				allCompares = append(allCompares, c)
			}
		}

		var prevDepRaw json.RawMessage
		var prevDepExpected any
		if err := h.s.Get("server-deployments", compiled.DeploymentID, &prevDepRaw); err == nil {
			prevDepExpected = prevDepRaw
		} else if !errors.Is(err, store.ErrNotFound) {
			storeError(w, err)
			return
		}
		if !seenCompare["server-deployments\x00"+compiled.DeploymentID] {
			seenCompare["server-deployments\x00"+compiled.DeploymentID] = true
			allCompares = append(allCompares, store.RecordCompare{Kind: "server-deployments", ID: compiled.DeploymentID, Expected: prevDepExpected})
		}

		var prevServiceRaw json.RawMessage
		var prevService serviceIntent
		var prevServiceExpected any
		if err := h.s.Get("agent-service-intents", id, &prevServiceRaw); err == nil {
			prevServiceExpected = prevServiceRaw
			if err := json.Unmarshal(prevServiceRaw, &prevService); err != nil {
				storeError(w, err)
				return
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			storeError(w, err)
			return
		}
		if !seenCompare["agent-service-intents\x00"+id] {
			seenCompare["agent-service-intents\x00"+id] = true
			allCompares = append(allCompares, store.RecordCompare{Kind: "agent-service-intents", ID: id, Expected: prevServiceExpected})
		}
		serviceIntents[id] = prevService

		entryFile := "config.json"
		artifacts := compiled.Artifacts
		if action == "stop" && compiled.Desired != nil {
			if compiled.Desired.EntryFile != "" {
				entryFile = compiled.Desired.EntryFile
			}
			if len(artifacts) == 0 && len(compiled.Desired.Artifacts) > 0 {
				artifacts = compiled.Desired.Artifacts
			}
		}
		digest := ""
		if len(artifacts) > 0 {
			digest, err = controlprotocol.ArtifactDigest(artifacts)
			if err != nil {
				writeJSON(w, 200, instanceDeployResponse{
					OperationID: in.OperationID,
					Status:      "definitively-rejected",
					Code:        "PUBLICATION_REJECTED",
					Detail:      "编译产物校验失败",
					Instances:   []publicationInstance{},
				})
				return
			}
		} else if action == "stop" && compiled.Desired != nil {
			digest = compiled.Desired.Digest
		}
		revToken, err := auth.Token()
		if err != nil {
			fail(w, 500, "cannot create revision")
			return
		}
		opToken, err := auth.Token()
		if err != nil {
			fail(w, 500, "cannot create operation")
			return
		}
		leaseExpires := now.Add(time.Duration(in.LeaseSeconds) * time.Second)
		if compiled.Enrollment.ExpiresAt.Before(leaseExpires) {
			leaseExpires = compiled.Enrollment.ExpiresAt
		}
		leaseRevision := compiled.IR.TopologyRevision
		if leaseRevision == "" && action == "stop" && compiled.Desired != nil {
			leaseRevision = compiled.Desired.Lease.Revision
		}
		desired := controlprotocol.Desired{
			Action:      action,
			Scope:       compiled.Enrollment.Scope,
			AdapterID:   compiled.Instance.AdapterID,
			CoreVersion: compiled.Instance.Version,
			RevisionID:  "rev_" + revToken,
			OperationID: "op_" + opToken,
			Digest:      digest,
			EntryFile:   entryFile,
			Artifacts:   artifacts,
			Lease: controlprotocol.PolicyLease{
				Revision:      leaseRevision,
				IssuedAt:      now,
				ExpiresAt:     leaseExpires,
				AccessAllowed: *in.AccessAllowed,
				QuotaCertain:  *in.QuotaCertain,
			},
		}
		if action != "stop" {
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
			manifests[id] = manifest
			allCompares = append(allCompares, store.RecordCompare{Kind: "published-manifests", ID: desired.RevisionID})

			// Persist compiled ServerDeployment snapshot so Fleet operations (stop,
			// upgrade, rollback) remain compatible with this instance deployment unit.
			instName := compiled.Instance.Name
			if instName == "" {
				instName = compiled.Instance.ID
			}
			compiledDeployments[id] = ServerDeployment{
				ID:          compiled.DeploymentID,
				Name:        instName + "（实例部署单元）",
				IR:          compiled.IR,
				Status:      "compiled",
				Diagnostics: []string{},
				UpdatedAt:   now,
			}
		}

		for _, c := range compiled.Compares {
			k := c.Kind + "\x00" + c.ID
			if !seenCompare[k] {
				seenCompare[k] = true
				allCompares = append(allCompares, c)
			}
		}
		for _, s := range compiled.Sets {
			if !seenSet[s.Kind] {
				seenSet[s.Kind] = true
				allSets = append(allSets, s)
			}
		}

		compiledByID[id] = compiled
		desireds[id] = desired
	}

	// Keep published-routes and forwarding-paths public address projections
	// aligned with the compiled routes when configuring/serving traffic. User
	// PublicEntryGrants and active same-credential Outputs advance atomically
	// upon ObservedConformant in reconcileAppliedInstanceDeployment so in-flight
	// admission is never broken during reload.
	var routeSyncWrites []store.RecordWrite
	if action != "stop" {
		syncedRoutes := map[string]bool{}
		for _, id := range instanceIDs {
			for _, route := range manifests[id].Routes {
				if route.ID == "" || syncedRoutes[route.ID] {
					continue
				}
				syncedRoutes[route.ID] = true
				var existingRouteRaw json.RawMessage
				var expectedRoute any
				var existingRoute domain.PublishedRoute
				if err := h.s.Get("published-routes", route.ID, &existingRouteRaw); err == nil {
					expectedRoute = existingRouteRaw
					if err := json.Unmarshal(existingRouteRaw, &existingRoute); err != nil {
						storeError(w, err)
						return
					}
				} else if !errors.Is(err, store.ErrNotFound) {
					storeError(w, err)
					return
				}
				if expectedRoute == nil || !reflect.DeepEqual(existingRoute, route) {
					rk := "published-routes\x00" + route.ID
					if !seenCompare[rk] {
						seenCompare[rk] = true
						allCompares = append(allCompares, store.RecordCompare{Kind: "published-routes", ID: route.ID, Expected: expectedRoute})
					}
					routeSyncWrites = append(routeSyncWrites, store.RecordWrite{Kind: "published-routes", ID: route.ID, Value: route})
				}
				if fp, ok := compiledByID[id].PathSnapshots[route.ID]; ok && fp.Enabled &&
					(fp.Exposure == "" || fp.Exposure == domain.ForwardingPathExposurePublic) &&
					(fp.PublicHost != route.PublicHost || fp.PublicPort != route.PublicPort) {
					fp.PublicHost = route.PublicHost
					fp.PublicPort = route.PublicPort
					fp.UpdatedAt = now
					routeSyncWrites = append(routeSyncWrites, store.RecordWrite{Kind: "forwarding-paths", ID: fp.ID, Value: fp})
				}
			}
		}
	}

	deadline := now.Add(15 * time.Second)
	for _, id := range instanceIDs {
		if desireds[id].Lease.ExpiresAt.Before(deadline) {
			deadline = desireds[id].Lease.ExpiresAt
		}
		if compiledByID[id].Enrollment.ExpiresAt.Before(deadline) {
			deadline = compiledByID[id].Enrollment.ExpiresAt
		}
	}
	fence := store.ServicePolicyFence{ValidUntil: deadline}
	if action != "stop" {
		routesByAccount := map[string]map[string]bool{}
		policyByAccount := map[string]service.EffectivePolicy{}
		for _, id := range instanceIDs {
			compiled := compiledByID[id]
			for accID, pol := range compiled.Policies {
				policyByAccount[accID] = pol
			}
			for _, prog := range compiled.IR.Programs {
				for _, pr := range prog.Principals {
					if routesByAccount[pr.AccountID] == nil {
						routesByAccount[pr.AccountID] = map[string]bool{}
					}
					routesByAccount[pr.AccountID][pr.RouteID] = true
				}
			}
		}
		accountIDs := make([]string, 0, len(routesByAccount))
		for accID := range routesByAccount {
			accountIDs = append(accountIDs, accID)
		}
		sort.Strings(accountIDs)
		for _, accID := range accountIDs {
			check := store.ServicePolicyCheck{Policy: policyByAccount[accID]}
			for rid := range routesByAccount[accID] {
				check.RouteIDs = append(check.RouteIDs, rid)
			}
			sort.Strings(check.RouteIDs)
			fence.Checks = append(fence.Checks, check)
		}
	}

	result := instanceDeployResponse{
		OperationID: in.OperationID,
		Status:      "publication-accepted",
		Instances:   make([]publicationInstance, 0, len(instanceIDs)),
	}
	_, err = h.s.CompareServicePolicyAndGenerateRecords(fence, "agent-desired", instanceIDs, allCompares, allSets, func(generations map[string]uint64) ([]store.RecordWrite, error) {
		result.Instances = result.Instances[:0]
		writes := []store.RecordWrite{}
		for _, id := range instanceIDs {
			desired := desireds[id]
			desired.Generation = generations[id]
			compiled := compiledByID[id]

			ownerWrites, err := ownerships[id].queueWrites(id, desired.Action, generations[id])
			if err != nil {
				return nil, err
			}
			writes = append(writes, ownerWrites...)
			writes = append(writes, store.RecordWrite{Kind: "agent-desired", ID: id, Value: desired})
			if action != "stop" {
				manifest := manifests[id]
				manifest.Identity.Generation = generations[id]
				writes = append(writes,
					store.RecordWrite{Kind: "server-deployments", ID: compiled.DeploymentID, Value: compiledDeployments[id]},
					store.RecordWrite{Kind: "published-manifests", ID: desired.RevisionID, Value: manifest},
				)
			}
			if *in.AccessAllowed && *in.QuotaCertain {
				nextService := serviceIntent{
					ID:           "service_" + desired.OperationID,
					BatchID:      compiled.DeploymentID,
					ActorID:      actor,
					Current:      desired.Identity(),
					Running:      true,
					Status:       "awaiting_observation",
					LeaseSeconds: in.LeaseSeconds,
					Lease:        desired.Lease,
				}
				if actor == "operator" {
					nextService.AuthorityDigest = auth.Digest(h.opts.AdminToken)
				}
				writes = append(writes, store.RecordWrite{Kind: "agent-service-intents", ID: id, Value: nextService})
			} else if prev := serviceIntents[id]; prev.ID != "" {
				prev.Running = false
				prev.Status = "disabled"
				prev.Current = desired.Identity()
				prev.PendingRefresh = nil
				writes = append(writes, store.RecordWrite{Kind: "agent-service-intents", ID: id, Value: prev})
			}
			result.Instances = append(result.Instances, publicationInstance{
				InstanceID:  id,
				Generation:  fmt.Sprintf("%d", generations[id]),
				OperationID: desired.OperationID,
				RevisionID:  desired.RevisionID,
			})
		}
		writes = append(writes, routeSyncWrites...)
		writes = append(writes, store.RecordWrite{Kind: "publication-receipts", ID: receiptID, Value: instanceDeployReceipt{
			RequestDigest: reqDigest,
			Response:      result,
		}})
		return writes, nil
	})
	if err != nil {
		if h.s.Get("publication-receipts", receiptID, &priorReceipt) == nil {
			if priorReceipt.RequestDigest != reqDigest {
				writeJSON(w, http.StatusConflict, map[string]any{
					"code":   "PUBLICATION_OPERATION_REUSED",
					"detail": "此下发操作 ID 已被不同的请求参数占用，请使用新的 operationId 重试",
				})
				return
			}
			writeJSON(w, 200, priorReceipt.Response)
			return
		}
		var conflict *ownershipConflict
		if errors.As(err, &conflict) {
			writeJSON(w, 200, instanceDeployResponse{
				OperationID: in.OperationID,
				Status:      "definitively-rejected",
				Code:        "INSTANCE_OWNERSHIP_CONFLICT",
				Detail:      conflict.Error(),
				Instances:   []publicationInstance{},
			})
			return
		}
		if errors.Is(err, store.ErrConflict) {
			writeJSON(w, 200, instanceDeployResponse{
				OperationID: in.OperationID,
				Status:      "definitively-rejected",
				Code:        "PUBLICATION_REJECTED",
				Detail:      "下发期间输入路径或实例状态已变化，请重新检查预览后再提交",
				Instances:   []publicationInstance{},
			})
			return
		}
		storeError(w, err)
		return
	}
	h.s.Audit(current(r).Account.ID, "instance-deployment.queued", in.OperationID)
	h.wakeup.notifyDesired(instanceIDs...)
	expectedRevs := make(map[string]string, len(result.Instances))
	for _, inst := range result.Instances {
		if inst.RevisionID != "" {
			expectedRevs[inst.InstanceID] = inst.RevisionID
		}
	}
	if len(expectedRevs) > 0 {
		_, _ = h.waitForInstancesApplied(r.Context(), expectedRevs, 5*time.Second)
	}
	writeJSON(w, 200, result)
}

type instanceDeployReceipt struct {
	RequestDigest string                 `json:"requestDigest"`
	Response      instanceDeployResponse `json:"response"`
}

func instanceDeployRequestDigest(actor string, in instanceDeployRequest) (string, error) {
	payload := struct {
		Actor                string            `json:"actor"`
		ExpectedFingerprints map[string]string `json:"expectedFingerprints"`
		LeaseSeconds         int               `json:"leaseSeconds"`
		AccessAllowed        bool              `json:"accessAllowed"`
		QuotaCertain         bool              `json:"quotaCertain"`
	}{
		Actor:                actor,
		ExpectedFingerprints: in.ExpectedFingerprints,
		LeaseSeconds:         in.LeaseSeconds,
		AccessAllowed:        *in.AccessAllowed,
		QuotaCertain:         *in.QuotaCertain,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return auth.Digest(string(raw)), nil
}
