package httpapi

import (
	"crypto/rand"
	"encoding/base64"
	"bytes"
	"encoding/json"
	"log"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"routeweaver/internal/auth"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
)

type forwardingPathHopView struct {
	Kind              string                     `json:"kind"`
	EndpointID        string                     `json:"endpointId,omitempty"`
	IngressID         string                     `json:"ingressId,omitempty"`
	IngressName       string                     `json:"ingressName,omitempty"`
	DialHost          string                     `json:"dialHost,omitempty"`
	DialPort          int                        `json:"dialPort,omitempty"`
	ConnectorID       string                     `json:"connectorId,omitempty"`
	ServerID          string                     `json:"serverId,omitempty"`
	ServerName        string                     `json:"serverName,omitempty"`
	ServerAddress     string                     `json:"serverAddress,omitempty"`
	InstanceID        string                     `json:"instanceId,omitempty"`
	InstanceName      string                     `json:"instanceName,omitempty"`
	AdapterID         string                     `json:"adapterId,omitempty"`
	EndpointName      string                     `json:"endpointName,omitempty"`
	Protocol          string                     `json:"protocol,omitempty"`
	ListenHost        string                     `json:"listenHost,omitempty"`
	Port              int                        `json:"port,omitempty"`
	Authentication    string                     `json:"authentication,omitempty"`
	DefaultAction     domain.ActionRef           `json:"defaultAction,omitempty"`
	Rules             []domain.PolicyRule        `json:"rules,omitempty"`
	Resources         []domain.RuleResource      `json:"resources,omitempty"`
	Connectors        any                        `json:"connectors,omitempty"`
	Balancers         []domain.ServerBalancer    `json:"balancers,omitempty"`
	DestinationPolicy *domain.DestinationPolicy  `json:"destinationPolicy,omitempty"`
	XrayFreedom       *domain.XrayFreedomOptions `json:"xrayFreedom,omitempty"`
	HasTLS            bool                       `json:"hasTls,omitempty"`
	RuleCount         int                        `json:"ruleCount"`
	ConnectorCount    int                        `json:"connectorCount"`
	PrincipalCount    int                        `json:"principalCount"`
	Principals        []forwardingPathPrincipal  `json:"principals,omitempty"`
}

type forwardingPathPrincipal struct {
	SubjectID         string           `json:"subjectId"`
	AccountID         string           `json:"accountId"`
	RouteID           string           `json:"routeId"`
	CredentialVersion string           `json:"credentialVersion"`
	Action            domain.ActionRef `json:"action,omitempty"`
}

type forwardingPathView struct {
	RevisionToken  string                  `json:"revisionToken"`
	ID             string                  `json:"id"`
	Name           string                  `json:"name"`
	Enabled        bool                    `json:"enabled"`
	PublicHost     string                  `json:"publicHost,omitempty"`
	PublicPort     int                     `json:"publicPort,omitempty"`
	Hops           []forwardingPathHopView `json:"hops"`
	InstanceIDs    []string                `json:"instanceIds"`
	Status         string                  `json:"status" enum:"disabled,draft,pending,queued,effective"`
	PendingChanges bool                    `json:"pendingChanges"`
	PrincipalCount int                     `json:"principalCount"`
	PathRevision   string                  `json:"pathRevision,omitempty"`
	Diagnostics    []string                `json:"diagnostics"`
	UpdatedAt      time.Time               `json:"updatedAt,omitempty"`
}

func (h *server) registerForwardingPaths(r chi.Router) {
	r.Get("/forwarding-paths", h.listForwardingPaths)
	r.Get("/forwarding-paths/{id}", h.getForwardingPath)
	r.Get("/forwarding-paths/{id}/reveal", h.revealForwardingPath)
	r.Post("/forwarding-paths", h.saveForwardingPath)
	r.Put("/forwarding-paths/{id}", h.saveForwardingPath)
	r.Delete("/forwarding-paths/{id}", h.deleteForwardingPath)
	r.Post("/forwarding-paths/{id}/principals", h.saveForwardingPathPrincipal)
	r.Post("/forwarding-paths/{id}/principals/batch", h.saveForwardingPathPrincipalBatch)
	r.Post("/forwarding-paths/repair-principals", h.repairForwardingPathPrincipals)
}

func (h *server) loadPathInventoryMaps() (map[string]domain.Host, map[string]domain.CoreInstance, map[string]domain.ManagedEndpoint, error) {
	hosts, instances, endpoints, _, err := h.loadPathInventoryMapsWithEndpointRaws()
	return hosts, instances, endpoints, err
}

func (h *server) loadPathInventoryMapsWithEndpointRaws() (map[string]domain.Host, map[string]domain.CoreInstance, map[string]domain.ManagedEndpoint, map[string]json.RawMessage, error) {
	hosts, instances, endpoints, _, _, epRawByID, err := h.loadPathInventoryMapsWithRaws()
	return hosts, instances, endpoints, epRawByID, err
}

func (h *server) loadPathInventoryMapsWithRaws() (map[string]domain.Host, map[string]domain.CoreInstance, map[string]domain.ManagedEndpoint, map[string]json.RawMessage, map[string]json.RawMessage, map[string]json.RawMessage, error) {
	hosts := map[string]domain.Host{}
	hostRawByID := map[string]json.RawMessage{}
	hostRaws, err := h.s.List("hosts")
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	for _, raw := range hostRaws {
		var ho domain.Host
		if err := json.Unmarshal(raw, &ho); err != nil {
			return nil, nil, nil, nil, nil, nil, err
		}
		if ho.ID != "" {
			hosts[ho.ID] = ho
			hostRawByID[ho.ID] = raw
		}
	}
	instances := map[string]domain.CoreInstance{}
	instRawByID := map[string]json.RawMessage{}
	instRaws, err := h.s.List("core-instances")
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	for _, raw := range instRaws {
		var ci domain.CoreInstance
		if err := json.Unmarshal(raw, &ci); err != nil {
			return nil, nil, nil, nil, nil, nil, err
		}
		if ci.ID != "" {
			instances[ci.ID] = ci
			instRawByID[ci.ID] = raw
		}
	}
	endpoints := map[string]domain.ManagedEndpoint{}
	epRawByID := map[string]json.RawMessage{}
	epRaws, err := h.s.List("managed-endpoints")
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	for _, raw := range epRaws {
		var ep domain.ManagedEndpoint
		if err := json.Unmarshal(raw, &ep); err != nil {
			return nil, nil, nil, nil, nil, nil, err
		}
		if ep.ID != "" {
			endpoints[ep.ID] = ep
			epRawByID[ep.ID] = raw
		}
	}
	return hosts, instances, endpoints, hostRawByID, instRawByID, epRawByID, nil
}

func (h *server) loadNodeMap() (map[string]domain.Node, error) {
	nodes := map[string]domain.Node{}
	raws, err := h.s.List("nodes")
	if err != nil {
		return nil, err
	}
	for _, raw := range raws {
		var n domain.Node
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		if n.ID != "" {
			nodes[n.ID] = n
		}
	}
	return nodes, nil
}

func resolveForwardingPathAddresses(
	fp domain.ForwardingPath,
	endpoints map[string]domain.ManagedEndpoint,
	instances map[string]domain.CoreInstance,
	hosts map[string]domain.Host,
) domain.ForwardingPath {
	if len(fp.Hops) == 0 || fp.Hops[0].Kind != domain.PublishedHopManaged {
		return fp
	}
	ep, ok := endpoints[fp.Hops[0].EndpointID]
	if !ok {
		return fp
	}
	var hostAddr string
	if ci, ok := instances[ep.InstanceID]; ok {
		if ho, ok := hosts[ci.HostID]; ok {
			hostAddr = ho.Address
		}
	}
	conn, resolvedIng, err := domain.ResolveEndpointIngressConnection(ep, hostAddr, fp.Hops[0].IngressID)
	if err == nil {
		fp.PublicHost = conn.Host
		fp.PublicPort = conn.Port
		if !resolvedIng.Builtin && fp.Hops[0].IngressID == "" {
			hopsCopy := make([]domain.ForwardingPathHop, len(fp.Hops))
			copy(hopsCopy, fp.Hops)
			hopsCopy[0].IngressID = resolvedIng.ID
			fp.Hops = hopsCopy
		}
	}
	return fp
}

func (h *server) buildForwardingPathView(
	fp domain.ForwardingPath,
	raw json.RawMessage,
	hosts map[string]domain.Host,
	instances map[string]domain.CoreInstance,
	endpoints map[string]domain.ManagedEndpoint,
) forwardingPathView {
	fp = resolveForwardingPathAddresses(fp, endpoints, instances, hosts)
	hops := make([]forwardingPathHopView, 0, len(fp.Hops))
	instanceIDs := []string{}
	seenInstances := map[string]bool{}
	diagnostics := []string{}

	for i, hop := range fp.Hops {
		hv := forwardingPathHopView{
			Kind:          hop.Kind,
			EndpointID:    hop.EndpointID,
			IngressID:     hop.IngressID,
			ConnectorID:   hop.ConnectorID,
			DefaultAction: hop.DefaultAction,
			Rules:         hop.Rules,
			Resources: func() []domain.RuleResource {
				if len(hop.Resources) == 0 {
					return nil
				}
				out := make([]domain.RuleResource, len(hop.Resources))
				for j := range hop.Resources {
					out[j] = redactRuleResource(hop.Resources[j])
				}
				return out
			}(),
			Balancers:         hop.Balancers,
			DestinationPolicy: hop.DestinationPolicy,
			XrayFreedom:       hop.XrayFreedom,
			HasTLS:            hop.TLS != nil,
			RuleCount:         len(hop.Rules),
			ConnectorCount:    len(hop.Connectors),
			PrincipalCount:    0,
		}
		if len(hop.Connectors) > 0 {
			hv.Connectors = serverSummary(hop.Connectors)
		}
		if len(hop.Principals) > 0 {
			visible := make([]forwardingPathPrincipal, 0, len(hop.Principals))
			for _, pr := range hop.Principals {
				if strings.HasPrefix(pr.CredentialVersion, "out_") {
					continue
				}
				visible = append(visible, forwardingPathPrincipal{
					SubjectID:         pr.SubjectID,
					AccountID:         pr.AccountID,
					RouteID:           pr.RouteID,
					CredentialVersion: pr.CredentialVersion,
					Action:            pr.Action,
				})
			}
			if len(visible) > 0 {
				hv.Principals = visible
			}
			hv.PrincipalCount = len(visible)
		}
		if hop.Kind == domain.PublishedHopManaged {
			ep, ok := endpoints[hop.EndpointID]
			if !ok {
				diagnostics = append(diagnostics, fmt.Sprintf("端点 %s 不存在", hop.EndpointID))
			} else {
				hv.EndpointName = ep.Name
				hv.Protocol = ep.Connection.Protocol
				hv.ListenHost = ep.Connection.Host
				hv.Port = ep.Connection.Port
				hv.Authentication = ep.Authentication
				hv.InstanceID = ep.InstanceID
				if !seenInstances[ep.InstanceID] {
					seenInstances[ep.InstanceID] = true
					instanceIDs = append(instanceIDs, ep.InstanceID)
				}
				if ci, ok := instances[ep.InstanceID]; ok {
					hv.InstanceName = ci.Name
					if hv.InstanceName == "" {
						hv.InstanceName = ci.ID
					}
					hv.AdapterID = ci.AdapterID
					hv.ServerID = ci.HostID
					if ho, ok := hosts[ci.HostID]; ok {
						hv.ServerName = ho.Name
						hv.ServerAddress = ho.Address
					}
					if true {
						if _, resolvedIng, ingErr := domain.ResolveEndpointIngressConnection(ep, hv.ServerAddress, hop.IngressID); ingErr == nil {
							hv.IngressID = resolvedIng.ID
							hv.IngressName = resolvedIng.Name
							hv.DialHost = resolvedIng.Host
							hv.DialPort = resolvedIng.Port
							if i == 0 && hop.IngressID == "" && strings.TrimSpace(fp.PublicHost) != "" && fp.PublicPort > 0 &&
								(!strings.EqualFold(fp.PublicHost, resolvedIng.Host) || fp.PublicPort != resolvedIng.Port) {
								hv.DialHost = fp.PublicHost
								hv.DialPort = fp.PublicPort
							}
						} else {
							diagnostics = append(diagnostics, ingErr.Error())
						}
					}
				} else {
					diagnostics = append(diagnostics, fmt.Sprintf("核心实例 %s 不存在", ep.InstanceID))
				}
			}
		}
		hops = append(hops, hv)
	}

	pathRev := domain.ForwardingPathRevision(fp, endpoints)
	status := "draft"
	pendingChanges := false

	if !fp.Enabled {
		status = "disabled"
		// Still pending if any instance's observed manifest still serves this path.
		for _, instID := range instanceIDs {
			var obs controlprotocol.State
			if h.s.Get("agent-observations", instID, &obs) == nil && obs.Observed != nil && obs.Observed.RevisionID != "" {
				var m domain.PublishedManifest
				if h.s.Get("published-manifests", obs.Observed.RevisionID, &m) == nil && m.PathRevisions[fp.ID] != "" {
					pendingChanges = true
					break
				}
			}
		}
	} else if len(instanceIDs) > 0 {
		allObservedCurrent := true
		allObservedAny := true
		allQueuedCurrent := true
		for _, instID := range instanceIDs {
			var obs controlprotocol.State
			obsOK := h.s.Get("agent-observations", instID, &obs) == nil &&
				obs.Phase == controlprotocol.ObservedConformant &&
				obs.NativeChecked && !obs.RecoveryRequired &&
				obs.Observed != nil && obs.Observed.Known && obs.Observed.Quiescent
			var om domain.PublishedManifest
			omOK := obsOK && obs.Observed.RevisionID != "" &&
				h.s.Get("published-manifests", obs.Observed.RevisionID, &om) == nil &&
				time.Now().Before(om.PolicyExpiresAt)
			if !omOK {
				allObservedAny = false
				allObservedCurrent = false
			} else if om.PathRevisions[fp.ID] != "" {
				if om.PathRevisions[fp.ID] != pathRev {
					allObservedCurrent = false
				}
			} else {
				allObservedAny = false
				allObservedCurrent = false
			}

			var desired controlprotocol.Desired
			desOK := h.s.Get("agent-desired", instID, &desired) == nil && desired.Lease.AccessAllowed && desired.RevisionID != ""
			var dm domain.PublishedManifest
			dmOK := desOK && h.s.Get("published-manifests", desired.RevisionID, &dm) == nil
			if !dmOK || dm.PathRevisions[fp.ID] != pathRev {
				allQueuedCurrent = false
			}
		}
		switch {
		case allObservedCurrent:
			status = "effective"
			pendingChanges = false
		case allObservedAny:
			status = "effective"
			pendingChanges = true
		case allQueuedCurrent:
			status = "queued"
			pendingChanges = false
		default:
			status = "pending"
			pendingChanges = true
		}
	}

	principalCount := 0
	if len(hops) > 0 {
		principalCount = hops[0].PrincipalCount
	}
	var revSource any = fp
	if len(raw) > 0 {
		revSource = raw
	}
	return forwardingPathView{
		RevisionToken:  h.recordRevision("forwarding-paths", fp.ID, revSource),
		ID:             fp.ID,
		Name:           fp.Name,
		Enabled:        fp.Enabled,
		PublicHost:     fp.PublicHost,
		PublicPort:     fp.PublicPort,
		Hops:           hops,
		InstanceIDs:    instanceIDs,
		Status:         status,
		PendingChanges: pendingChanges,
		PrincipalCount: principalCount,
		PathRevision:   pathRev,
		Diagnostics:    diagnostics,
		UpdatedAt:      fp.UpdatedAt,
	}
}

func (h *server) listForwardingPaths(w http.ResponseWriter, r *http.Request) {
	hosts, instances, endpoints, err := h.loadPathInventoryMaps()
	if err != nil {
		storeError(w, err)
		return
	}
	raws, err := h.s.List("forwarding-paths")
	if err != nil {
		storeError(w, err)
		return
	}
	views := make([]forwardingPathView, 0, len(raws))
	for _, raw := range raws {
		var fp domain.ForwardingPath
		if err := json.Unmarshal(raw, &fp); err != nil {
			fail(w, 500, "cannot read forwarding path")
			return
		}
		views = append(views, h.buildForwardingPathView(fp, raw, hosts, instances, endpoints))
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].Name != views[j].Name {
			return views[i].Name < views[j].Name
		}
		return views[i].ID < views[j].ID
	})
	writeJSON(w, 200, views)
}

func (h *server) getForwardingPath(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var raw json.RawMessage
	if err := h.s.Get("forwarding-paths", id, &raw); err != nil {
		storeError(w, err)
		return
	}
	var fp domain.ForwardingPath
	if err := json.Unmarshal(raw, &fp); err != nil {
		storeError(w, err)
		return
	}
	hosts, instances, endpoints, err := h.loadPathInventoryMaps()
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, 200, h.buildForwardingPathView(fp, raw, hosts, instances, endpoints))
}

func (h *server) revealForwardingPath(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var raw json.RawMessage
	if err := h.s.Get("forwarding-paths", id, &raw); err != nil {
		storeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if err := h.s.Audit(current(r).Account.ID, "inventory.secret-revealed", "forwarding-paths/"+id); err != nil {
		fail(w, 503, "required audit unavailable")
		return
	}
	writeJSON(w, 200, h.revisionView("forwarding-paths", id, raw, true))
}

type forwardingPathSaveInput struct {
	domain.ForwardingPath
	PreserveExistingSecrets bool `json:"preserveExistingSecrets,omitempty"`
}

func preserveManagedHopPrincipalsAndTransit(existing, incoming domain.ForwardingPath) domain.ForwardingPath {
	existingByEndpoint := map[string]domain.ForwardingPathHop{}
	existingNextManaged := map[string]string{}
	for i, hop := range existing.Hops {
		if hop.Kind == domain.PublishedHopManaged && hop.EndpointID != "" {
			existingByEndpoint[hop.EndpointID] = hop
			if i+1 < len(existing.Hops) && existing.Hops[i+1].Kind == domain.PublishedHopManaged {
				existingNextManaged[hop.EndpointID] = existing.Hops[i+1].EndpointID
			}
		}
	}
	for i := range incoming.Hops {
		hop := &incoming.Hops[i]
		if hop.Kind != domain.PublishedHopManaged {
			continue
		}
		prior, ok := existingByEndpoint[hop.EndpointID]
		if !ok {
			continue
		}
		sameNextManaged := i+1 < len(incoming.Hops) &&
			incoming.Hops[i+1].Kind == domain.PublishedHopManaged &&
			incoming.Hops[i+1].EndpointID != "" &&
			incoming.Hops[i+1].EndpointID == existingNextManaged[hop.EndpointID]
		if len(prior.Principals) > 0 && (i == 0 || sameNextManaged || i == len(incoming.Hops)-1) {
			hop.Principals = preserveHopPrincipals(prior.Principals, hop.Principals)
		}
		if sameNextManaged {
			seen := map[string]bool{}
			for _, c := range hop.Connectors {
				seen[c.ID] = true
			}
			for _, c := range prior.Connectors {
				if transitConnector(c.ID) && !seen[c.ID] {
					hop.Connectors = append(hop.Connectors, c)
				}
			}
		}
	}
	return incoming
}


func principalCredentialEmpty(c domain.PrincipalCredential) bool {
	return c.UUID == "" && c.Password == "" && c.Username == ""
}

// preserveHopPrincipals restores redacted/empty principal credentials from prior
// state and retains any existing managed or per-subscription (out_*) principals
// that were hidden from redacted views.
func preserveHopPrincipals(prior, incoming []domain.ServerPrincipal) []domain.ServerPrincipal {
	if len(incoming) == 0 {
		return prior
	}
	if len(prior) == 0 {
		return incoming
	}
	type key struct {
		subject string
		route   string
		ver     string
	}
	byExact := make(map[key]int, len(prior))
	bySub := make(map[string]int, len(prior))
	for i, pr := range prior {
		byExact[key{pr.SubjectID, pr.RouteID, pr.CredentialVersion}] = i
		if _, ok := bySub[pr.SubjectID]; !ok {
			bySub[pr.SubjectID] = i
		}
	}
	usedPrior := make([]bool, len(prior))
	out := make([]domain.ServerPrincipal, 0, len(incoming)+len(prior))
	for _, pr := range incoming {
		idx, ok := byExact[key{pr.SubjectID, pr.RouteID, pr.CredentialVersion}]
		if !ok {
			idx, ok = bySub[pr.SubjectID]
		}
		if ok {
			usedPrior[idx] = true
			old := prior[idx]
			if principalCredentialEmpty(pr.Credential) {
				pr.Credential = old.Credential
			}
			if pr.CycleID == "" {
				pr.CycleID = old.CycleID
			}
			if pr.PolicyRevision == "" {
				pr.PolicyRevision = old.PolicyRevision
			}
			if !pr.TransitRelay && old.TransitRelay {
				pr.TransitRelay = true
			}
			if pr.Action.Kind == "" {
				pr.Action = old.Action
			}
		}
		out = append(out, pr)
	}
	for i, pr := range prior {
		if !usedPrior[i] {
			out = append(out, pr)
		}
	}
	return out
}

func managedHopTopologyChanged(a, b domain.ForwardingPath) bool {
	if len(a.Hops) != len(b.Hops) {
		return true
	}
	for i := range a.Hops {
		if a.Hops[i].Kind != b.Hops[i].Kind ||
			a.Hops[i].EndpointID != b.Hops[i].EndpointID ||
			a.Hops[i].IngressID != b.Hops[i].IngressID ||
			a.Hops[i].ConnectorID != b.Hops[i].ConnectorID ||
			a.Hops[i].DefaultAction != b.Hops[i].DefaultAction {
			return true
		}
	}
	return false
}

func mergePreservedHopSecrets(existing, incoming domain.ForwardingPath) domain.ForwardingPath {
	existingByEndpoint := map[string]domain.ForwardingPathHop{}
	existingConnectorByID := map[string]domain.ForwardingPathHop{}
	existingNextManaged := map[string]string{}
	for i, hop := range existing.Hops {
		if hop.Kind == domain.PublishedHopManaged && hop.EndpointID != "" {
			existingByEndpoint[hop.EndpointID] = hop
			if i+1 < len(existing.Hops) && existing.Hops[i+1].Kind == domain.PublishedHopManaged {
				existingNextManaged[hop.EndpointID] = existing.Hops[i+1].EndpointID
			}
		} else if hop.Kind == domain.PublishedHopConnector && hop.ConnectorID != "" {
			existingConnectorByID[hop.ConnectorID] = hop
		}
	}
	for i := range incoming.Hops {
		hop := &incoming.Hops[i]
		if hop.Kind == domain.PublishedHopConnector {
			var priorConn domain.ForwardingPathHop
			foundPrior := false
			if hop.ConnectorID != "" {
				priorConn, foundPrior = existingConnectorByID[hop.ConnectorID]
			} else if i < len(existing.Hops) && existing.Hops[i].Kind == domain.PublishedHopConnector && existing.Hops[i].ConnectorID == "" {
				priorConn, foundPrior = existing.Hops[i], true
			}
			if foundPrior && priorConn.Connection != nil {
				if hop.Connection == nil {
					connCopy := *priorConn.Connection
					hop.Connection = &connCopy
				} else {
					preserved := preserveServerConnectorSecrets(
						domain.ServerConnector{Connection: *priorConn.Connection},
						domain.ServerConnector{Connection: *hop.Connection},
					)
					hop.Connection = &preserved.Connection
				}
			}
			continue
		}
		if hop.Kind != domain.PublishedHopManaged {
			continue
		}
		prior, ok := existingByEndpoint[hop.EndpointID]
		if !ok {
			continue
		}
		sameNextManaged := i+1 < len(incoming.Hops) &&
			incoming.Hops[i+1].Kind == domain.PublishedHopManaged &&
			incoming.Hops[i+1].EndpointID != "" &&
			incoming.Hops[i+1].EndpointID == existingNextManaged[hop.EndpointID]

		// Preserve existing principals & transit connectors when saving from a
		// high-level redacted view that does not supply raw principal secrets.
		if len(prior.Principals) > 0 {
			hop.Principals = preserveHopPrincipals(prior.Principals, hop.Principals)
		}
		if hop.TLS == nil && prior.TLS != nil {
			hop.TLS = prior.TLS
		}
		if hop.DestinationPolicy == nil && prior.DestinationPolicy != nil {
			hop.DestinationPolicy = prior.DestinationPolicy
		}
		if hop.XrayFreedom == nil && prior.XrayFreedom != nil {
			hop.XrayFreedom = prior.XrayFreedom
		}
		if i < len(incoming.Hops)-1 && len(hop.Rules) == 0 && len(prior.Rules) > 0 {
			hop.Rules = prior.Rules
		}
		if len(hop.Resources) == 0 && len(prior.Resources) > 0 {
			hop.Resources = prior.Resources
		} else if len(hop.Resources) > 0 && len(prior.Resources) > 0 {
			priorResByID := make(map[string]domain.RuleResource, len(prior.Resources))
			for _, pr := range prior.Resources {
				priorResByID[pr.ID] = pr
			}
			for j := range hop.Resources {
				if oldRes, exists := priorResByID[hop.Resources[j].ID]; exists {
					hop.Resources[j] = preserveRuleResourceSecrets(oldRes, hop.Resources[j])
				}
			}
		}
		if len(hop.Balancers) == 0 && len(prior.Balancers) > 0 {
			hop.Balancers = prior.Balancers
		}
		if sameNextManaged && hop.DefaultAction.Kind == "" && prior.DefaultAction.Kind != "" {
			hop.DefaultAction = prior.DefaultAction
		}
		// Preserve auto-generated transit_* connectors, unchanged managed transit
		// template connectors, and any secret fields on connectors when redacted
		// input omitted them.
		existingConnByID := map[string]domain.ServerConnector{}
		for _, c := range prior.Connectors {
			existingConnByID[c.ID] = c
		}
		seenIDs := map[string]bool{}
		for j := range hop.Connectors {
			seenIDs[hop.Connectors[j].ID] = true
			if old, found := existingConnByID[hop.Connectors[j].ID]; found {
				hop.Connectors[j] = preserveServerConnectorSecrets(old, hop.Connectors[j])
			}
		}
		for _, c := range prior.Connectors {
			if seenIDs[c.ID] {
				continue
			}
			isCustomConnector := !transitConnector(c.ID) && !strings.HasPrefix(c.ID, "hop_")
			if sameNextManaged || isCustomConnector {
				hop.Connectors = append(hop.Connectors, c)
			}
		}
	}
	return incoming
}

func (h *server) saveForwardingPath(w http.ResponseWriter, r *http.Request) {
	var in forwardingPathSaveInput
	if !decode(w, r, &in) {
		return
	}
	fp := in.ForwardingPath
	if err := ensureID(&fp.ID); err != nil {
		storeError(w, err)
		return
	}
	if !pathMatches(r, fp.ID) {
		fail(w, 400, "path id mismatch")
		return
	}
	if !domain.ValidID(fp.ID) || strings.TrimSpace(fp.Name) == "" {
		fail(w, 422, "valid path id and name required")
		return
	}
	if len(fp.Hops) == 0 || len(fp.Hops) > 32 {
		fail(w, 422, "forwarding path requires between 1 and 32 hops")
		return
	}
	if fp.Hops[0].Kind != domain.PublishedHopManaged {
		fail(w, 422, "forwarding path must start with a managed endpoint hop")
		return
	}

	expected, err := h.expectedRecord(r, "forwarding-paths", fp.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	var existing domain.ForwardingPath
	hasExisting := false
	if expected.Expected != nil {
		if raw, ok := expected.Expected.(json.RawMessage); ok && json.Unmarshal(raw, &existing) == nil && existing.ID != "" {
			hasExisting = true
			if in.PreserveExistingSecrets || r.Header.Get("X-Preserve-Path-Secrets") == "1" {
				fp = mergePreservedHopSecrets(existing, fp)
			} else {
				fp = preserveManagedHopPrincipalsAndTransit(existing, fp)
			}
		}
	}

	proof := &preparedFleet{}
	proof.Compares = append(proof.Compares, *expected)

	var activePathGrants []struct {
		kind  string
		raw   json.RawMessage
		grant PublicEntryGrant
	}
	if hasExisting {
		users, err := h.fleetList(proof, "users")
		if err != nil {
			storeError(w, err)
			return
		}
		for _, uRaw := range users {
			var u domain.User
			if err := json.Unmarshal(uRaw, &u); err != nil {
				storeError(w, err)
				return
			}
			if u.ID == "" {
				continue
			}
			kind := store.TenantKind(u.ID, "platform-entries")
			eRaws, err := h.fleetList(proof, kind)
			if err != nil {
				storeError(w, err)
				return
			}
			for _, eRaw := range eRaws {
				var g PublicEntryGrant
				if err := json.Unmarshal(eRaw, &g); err != nil {
					storeError(w, err)
					return
				}
				if !g.Revoked && (g.PublishedRouteID == fp.ID || g.RouteID == fp.ID) {
					activePathGrants = append(activePathGrants, struct {
						kind  string
						raw   json.RawMessage
						grant PublicEntryGrant
					}{kind: kind, raw: eRaw, grant: g})
				}
			}
		}
		if len(activePathGrants) > 0 {
			if len(existing.Hops) > 0 && existing.Hops[0].EndpointID != "" && fp.Hops[0].EndpointID != existing.Hops[0].EndpointID {
				fail(w, 409, "此转发路径存在未吊销的用户入口凭证，不能直接更换首跳监听端点")
				return
			}
		}
	}

	// Verify all referenced endpoints & core instances exist.
	endpoints := map[string]domain.ManagedEndpoint{}
	instances := map[string]domain.CoreInstance{}
	hosts := map[string]domain.Host{}
	for idx, hop := range fp.Hops {
		if hop.Kind != domain.PublishedHopManaged {
			continue
		}
		if !domain.ValidID(hop.EndpointID) || hop.ConnectorID != "" {
			fail(w, 422, fmt.Sprintf("hops[%d]: managed hop requires a valid endpointId", idx))
			return
		}
		if hop.IngressID != "" && !domain.ValidID(hop.IngressID) {
			fail(w, 422, fmt.Sprintf("hops[%d]: invalid ingressId %q", idx, hop.IngressID))
			return
		}
		var ep domain.ManagedEndpoint
		if err := h.fleetRead(proof, "managed-endpoints", hop.EndpointID, &ep, false); err != nil {
			fail(w, 422, fmt.Sprintf("所选监听端点 %s 不存在", hop.EndpointID))
			return
		}
		if err := domain.ValidateListenerCredentialOwnership(ep); err != nil {
			fail(w, 422, err.Error())
			return
		}
		if ep.RequiresTLSClientCertificate() {
			fail(w, 422, "转发路径不支持需要客户端证书认证的监听端点")
			return
		}
		var ci domain.CoreInstance
		if err := h.fleetRead(proof, "core-instances", ep.InstanceID, &ci, false); err != nil {
			fail(w, 422, fmt.Sprintf("端点 %s 所属核心实例不存在", ep.Name))
			return
		}
		var ho domain.Host
		if err := h.fleetRead(proof, "hosts", ci.HostID, &ho, true); err != nil {
			storeError(w, err)
			return
		}
		endpoints[ep.ID] = ep
		instances[ci.ID] = ci
		hosts[ho.ID] = ho
	}

	// Resolve (endpointId, ingressId) 2-tuple on every managed hop and derive
	// public entry address + security projection on Hop 0.
	var entryConnForSecurity domain.Connection
	for idx := range fp.Hops {
		hop := &fp.Hops[idx]
		if hop.Kind != domain.PublishedHopManaged {
			continue
		}
		ep := endpoints[hop.EndpointID]
		ci := instances[ep.InstanceID]
		ho := hosts[ci.HostID]

		if idx == 0 {
			entryConn, resolvedIng, err := domain.ResolveEndpointIngressConnection(ep, ho.Address, hop.IngressID)
			if err != nil {
				fail(w, 422, err.Error())
				return
			}
			fp.PublicHost = entryConn.Host
			fp.PublicPort = entryConn.Port
			if !resolvedIng.Builtin {
				hop.IngressID = resolvedIng.ID
			} else {
				hop.IngressID = domain.DefaultEndpointIngressID
			}
			entryConnForSecurity = entryConn
			continue
		}

		_, resolvedIng, err := domain.ResolveEndpointIngressConnection(ep, ho.Address, hop.IngressID)
		if err != nil {
			fail(w, 422, err.Error())
			return
		}
		if !resolvedIng.Builtin {
			hop.IngressID = resolvedIng.ID
		} else {
			hop.IngressID = domain.DefaultEndpointIngressID
		}
	}

	var transitRefreshWrites []store.RecordWrite
	if hasExisting && len(fp.Hops[0].Principals) > 0 && managedHopTopologyChanged(existing, fp) {
		nodes, nErr := h.loadNodeMap()
		if nErr != nil {
			storeError(w, nErr)
			return
		}
		entryPrincipals := append([]domain.ServerPrincipal(nil), fp.Hops[0].Principals...)
		for i := range fp.Hops {
			if i > 0 {
				fp.Hops[i].Principals = nil
			}
			if len(fp.Hops[i].Connectors) > 0 {
				kept := make([]domain.ServerConnector, 0, len(fp.Hops[i].Connectors))
				for _, c := range fp.Hops[i].Connectors {
					if !transitConnector(c.ID) {
						kept = append(kept, c)
					}
				}
				if len(kept) == 0 {
					kept = nil
				}
				fp.Hops[i].Connectors = kept
			}
		}
		fp.Hops[0].Principals = nil
		hopOwned := make([]map[string]bool, len(fp.Hops))
		for i, hop := range fp.Hops {
			if hop.Kind != domain.PublishedHopManaged {
				continue
			}
			owned := map[string]bool{}
			for _, c := range hop.Connectors {
				if !strings.HasPrefix(c.ID, "hop_") {
					if _, isGlobal := nodes[c.ID]; !isGlobal {
						owned[c.ID] = true
					}
				}
			}
			hopOwned[i] = owned
		}
		synthesized, sErr := synthesizePathPrograms(fp, instances, endpoints, hosts, nodes)
		if sErr != nil {
			fail(w, 422, sErr.Error())
			return
		}
		tempIR := domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: domain.PathDeploymentID(fp.ID), TopologyRevision: "temp", Programs: synthesized}
		route := fp.ToPublishedRoute()
		epList := make([]domain.ManagedEndpoint, 0, len(route.EndpointIDs))
		for _, eid := range route.EndpointIDs {
			epList = append(epList, endpoints[eid])
		}
		defaultAction := tempIR.Programs[0].DefaultAction
		if defaultAction.Kind == "" {
			defaultAction = domain.ActionRef{Kind: "direct"}
		}
		grantBySubject := map[string]int{}
		for gi, ag := range activePathGrants {
			if ag.grant.SubjectID != "" {
				grantBySubject[ag.grant.SubjectID] = gi
			}
		}
		for _, pr := range entryPrincipals {
			pr.Action = defaultAction
			var bindings []TransitCredentialBinding
			var issued []issuedTransitCredential
			if len(epList) >= 2 {
				entryAction, entryErr := resolveForwardingPathTransitEntryAction(tempIR, epList, pr.SubjectID, defaultAction)
				if entryErr != nil {
					fail(w, 422, entryErr.Error())
					return
				}
				act, b, recs, pErr := h.provisionPublishedTransit(&tempIR, route, epList, pr, entryAction)
				if pErr != nil {
					fail(w, 422, pErr.Error())
					return
				}
				lastProg := &tempIR.Programs[len(tempIR.Programs)-1]
				if lastProg.Listener.Authentication == "principals" {
					exitAction := lastProg.DefaultAction
					if exitAction.Kind == "" {
						exitAction = domain.ActionRef{Kind: "direct"}
					}
					setRoutePrincipalAction(lastProg, pr, exitAction)
					for bi := range b {
						if b[bi].EndpointID == lastProg.Listener.ID {
							b[bi].Action = exitAction
						}
					}
				}
				pr.Action = act
				bindings = b
				issued = recs
			}
			tempIR.Programs[0].Principals = append(tempIR.Programs[0].Principals, pr)
			if gi, ok := grantBySubject[pr.SubjectID]; ok {
				ag := activePathGrants[gi]
				updatedGrant := ag.grant
				updatedGrant.RouteAction = pr.Action
				updatedGrant.TransitCredentials = bindings
				transitRefreshWrites = append(transitRefreshWrites, store.RecordWrite{Kind: ag.kind, ID: updatedGrant.ID, Value: updatedGrant})
				transitSeen := map[string]string{}
				for _, rec := range issued {
					transitProto := endpoints[rec.EndpointID].Connection.Protocol
					keys := []string{issuedPrincipalCredentialIdentityKey(transitProto, rec.Credential)}
					if domain.PrincipalUsesUsername(transitProto) && rec.Credential.Password != "" {
						keys = append(keys, "password:"+rec.Credential.Password)
					}
					for _, k := range keys {
						transitID := rec.InstanceID + ":" + auth.Digest(k)
						if prevOwner := transitSeen[transitID]; prevOwner != "" {
							if prevOwner != pr.SubjectID {
								fail(w, 409, "中转监听端点上生成的用户凭据发生冲突，请重试")
								return
							}
							continue
						}
						var priorIssuedRaw json.RawMessage
						var expectedIssued any
						if err := h.s.Get("issued-principal-credentials", transitID, &priorIssuedRaw); err == nil {
							var priorSubject string
							if json.Unmarshal(priorIssuedRaw, &priorSubject) != nil || priorSubject != pr.SubjectID {
								fail(w, 409, "generated transit credential was already used; retry path save")
								return
							}
							expectedIssued = priorIssuedRaw
						} else if !errors.Is(err, store.ErrNotFound) {
							storeError(w, err)
							return
						}
						transitSeen[transitID] = pr.SubjectID
						proof.Compares = append(proof.Compares, store.RecordCompare{Kind: "issued-principal-credentials", ID: transitID, Expected: expectedIssued})
						transitRefreshWrites = append(transitRefreshWrites, store.RecordWrite{Kind: "issued-principal-credentials", ID: transitID, Value: pr.SubjectID})
					}
					if rec.Managed {
						tb := store.EntryAdmissionBinding{
							ID:                pr.SubjectID,
							InstanceID:        rec.InstanceID,
							EntryID:           rec.EndpointID,
							SubjectID:         pr.SubjectID,
							UserID:            updatedGrant.UserID,
							RouteID:           updatedGrant.RouteID,
							GrantID:           updatedGrant.ID,
							CredentialVersion: updatedGrant.CredentialVersion,
							OutputID:          updatedGrant.OutputID,
							OutputRevision:    updatedGrant.OutputRevision,
							TransitRelay:      true,
						}
						tbRec, tbErr := store.EntryAdmissionBindingRecord(tb)
						if tbErr != nil {
							storeError(w, tbErr)
							return
						}
						var priorBinding json.RawMessage
						var expectedBinding any
						if err := h.s.Get(tbRec.Kind, tbRec.ID, &priorBinding); err == nil {
							expectedBinding = priorBinding
						} else if !errors.Is(err, store.ErrNotFound) {
							storeError(w, err)
							return
						}
						proof.Compares = append(proof.Compares, store.RecordCompare{Kind: tbRec.Kind, ID: tbRec.ID, Expected: expectedBinding})
						transitRefreshWrites = append(transitRefreshWrites, tbRec)
						if tb.OutputID != "" || tb.OutputRevision != "" {
							var priorClaim json.RawMessage
							var expectedClaim any
							if err := h.s.Get("output-attribution-claims", tbRec.ID, &priorClaim); err == nil {
								expectedClaim = priorClaim
							} else if !errors.Is(err, store.ErrNotFound) {
								storeError(w, err)
								return
							}
							proof.Compares = append(proof.Compares, store.RecordCompare{Kind: "output-attribution-claims", ID: tbRec.ID, Expected: expectedClaim})
							transitRefreshWrites = append(transitRefreshWrites, store.RecordWrite{Kind: "output-attribution-claims", ID: tbRec.ID, Value: store.OutputAttributionClaim{Binding: tb}})
						}
					}
				}
			}
		}
		progByEP := map[string]domain.ServerProgram{}
		for _, prog := range tempIR.Programs {
			progByEP[prog.Listener.ID] = prog
		}
		for i := range fp.Hops {
			if fp.Hops[i].Kind != domain.PublishedHopManaged {
				continue
			}
			if prog, ok := progByEP[fp.Hops[i].EndpointID]; ok {
				fp.Hops[i].Principals = prog.Principals
				owned := hopOwned[i]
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
				fp.Hops[i].Connectors = persisted
			}
		}
	}

	if err := domain.ValidateForwardingPath(fp); err != nil {
		fail(w, 422, err.Error())
		return
	}

	// Validate entry security against the resolved ingress connection.
	route := fp.ToPublishedRoute()
	if err := domain.ValidatePublishedEntrySecurity(route, entryConnForSecurity); err != nil {
		fail(w, 422, err.Error())
		return
	}

	// Enforce active listener exclusivity only for endpoints that do not use
	// per-user principal authentication. Endpoints with authentication == "principals"
	// can be safely shared across multiple enabled forwarding paths.
	if fp.Enabled {
		allRaws, err := h.fleetList(proof, "forwarding-paths")
		if err != nil {
			storeError(w, err)
			return
		}
		exclusiveClaimed := map[string]bool{}
		for _, id := range fp.ManagedEndpointIDs() {
			if ep, ok := endpoints[id]; !ok || ep.Authentication != "principals" {
				exclusiveClaimed[id] = true
			}
		}
		if len(exclusiveClaimed) > 0 {
			for _, raw := range allRaws {
				var other domain.ForwardingPath
				if err := json.Unmarshal(raw, &other); err != nil {
					storeError(w, err)
					return
				}
				if other.ID == fp.ID || !other.Enabled {
					continue
				}
				for _, id := range other.ManagedEndpointIDs() {
					if exclusiveClaimed[id] {
						epName := id
						if ep, ok := endpoints[id]; ok && ep.Name != "" {
							epName = ep.Name
						}
						fail(w, 409, fmt.Sprintf("监听端点「%s」未启用按用户分配凭据，已被启用的线路「%s」独占使用", epName, other.Name))
						return
					}
				}
			}
		}
	}

	fp.UpdatedAt = time.Now().UTC()
	writes := append([]store.RecordWrite{{Kind: "forwarding-paths", ID: fp.ID, Value: fp}}, transitRefreshWrites...)
	if hasExisting && len(activePathGrants) > 0 && fp.Name != existing.Name {
		alreadyWritten := map[string]bool{}
		for _, w := range transitRefreshWrites {
			alreadyWritten[w.Kind+"\x00"+w.ID] = true
		}
		for _, ag := range activePathGrants {
			if alreadyWritten[ag.kind+"\x00"+ag.grant.ID] || ag.grant.Name == fp.Name {
				continue
			}
			updatedGrant := ag.grant
			updatedGrant.Name = fp.Name
			writes = append(writes, store.RecordWrite{Kind: ag.kind, ID: updatedGrant.ID, Value: updatedGrant})
		}
	}
	// Inspect and fence any existing published-routes projection before committing.
	var existingPubRaw json.RawMessage
	if err := h.fleetRead(proof, "published-routes", fp.ID, &existingPubRaw, true); err != nil {
		storeError(w, err)
		return
	}
	pubRoute := fp.ToPublishedRoute()
	writes = append(writes, store.RecordWrite{Kind: "published-routes", ID: pubRoute.ID, Value: pubRoute})

	if err := h.s.CompareSetsAndMutateRecords(proof.Compares, proof.Sets, writes, nil); err != nil {
		storeError(w, err)
		return
	}
	h.s.Audit(current(r).Account.ID, "forwarding-path.saved", fp.ID)
	raw, _ := json.Marshal(fp)
	writeJSON(w, 200, h.buildForwardingPathView(fp, raw, hosts, instances, endpoints))
}

func (h *server) deleteForwardingPath(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	proof := &preparedFleet{}
	var fp domain.ForwardingPath
	if err := h.fleetRead(proof, "forwarding-paths", id, &fp, false); err != nil {
		storeError(w, err)
		return
	}
	// Check whether any active non-revoked user entries still depend on this path,
	// fencing the users set and every tenant's platform-entries set and records.
	users, err := h.fleetList(proof, "users")
	if err != nil {
		storeError(w, err)
		return
	}
	for _, userRaw := range users {
		var u domain.User
		if err := json.Unmarshal(userRaw, &u); err != nil {
			storeError(w, err)
			return
		}
		if u.ID == "" {
			continue
		}
		entries, err := h.fleetList(proof, store.TenantKind(u.ID, "platform-entries"))
		if err != nil {
			storeError(w, err)
			return
		}
		for _, eraw := range entries {
			var g PublicEntryGrant
			if err := json.Unmarshal(eraw, &g); err != nil {
				storeError(w, err)
				return
			}
			if !g.Revoked && (g.PublishedRouteID == id || g.RouteID == id) {
				fail(w, 409, "此转发路径仍有未吊销的用户入口凭证，请先吊销相关用户入口或先停用该路径")
				return
			}
		}
	}

	removals := []store.RecordDelete{{Kind: "forwarding-paths", ID: id}}
	var pr domain.PublishedRoute
	if err := h.fleetRead(proof, "published-routes", id, &pr, true); err != nil {
		storeError(w, err)
		return
	}
	if pr.ID != "" && pr.DeploymentID == domain.PathDeploymentID(id) {
		removals = append(removals, store.RecordDelete{Kind: "published-routes", ID: id})
	}

	if err := h.s.CompareSetsAndRemoveRecords(removals, proof.Compares, proof.Sets); err != nil {
		storeError(w, err)
		return
	}
	h.s.Audit(current(r).Account.ID, "forwarding-path.deleted", id)
	writeJSON(w, 200, map[string]any{"ok": true, "id": id})
}

func (h *server) saveForwardingPathPrincipal(w http.ResponseWriter, r *http.Request) {
	var in publishedPrincipalInput
	if decode(w, r, &in) {
		h.provisionForwardingPathPrincipals(w, r, []string{chi.URLParam(r, "id")}, []publishedPrincipalInput{in}, false)
	}
}

func (h *server) saveForwardingPathPrincipalBatch(w http.ResponseWriter, r *http.Request) {
	var in publishedPrincipalBatchRequest
	if !decode(w, r, &in) {
		return
	}
	if !domain.ValidID(in.RequestID) {
		fail(w, 400, "batch request ID required")
		return
	}
	primaryID := chi.URLParam(r, "id")
	rawPathIDs := append([]string{primaryID}, in.RouteIDs...)
	pathIDs := make([]string, 0, len(rawPathIDs))
	seenPaths := make(map[string]bool, len(rawPathIDs))
	for _, pid := range rawPathIDs {
		if !domain.ValidID(pid) {
			fail(w, 400, "each path must have a valid ID")
			return
		}
		if seenPaths[pid] {
			continue
		}
		seenPaths[pid] = true
		pathIDs = append(pathIDs, pid)
	}
	if len(in.AccountIDs) == 0 || len(pathIDs)*len(in.AccountIDs) < 2 || len(pathIDs)*len(in.AccountIDs) > 100 {
		fail(w, 400, "select a total of 2 to 100 account and path assignments")
		return
	}
	inputs := make([]publishedPrincipalInput, 0, len(in.AccountIDs))
	seen := map[string]bool{}
	for _, aid := range in.AccountIDs {
		if !domain.ValidID(aid) || seen[aid] {
			fail(w, 400, "each account must have a valid, distinct ID")
			return
		}
		seen[aid] = true
		inputs = append(inputs, publishedPrincipalInput{AccountID: aid, CredentialVersion: in.RequestID})
	}
	h.provisionForwardingPathPrincipals(w, r, pathIDs, inputs, true)
}

// provisionForwardingPathPrincipals provisions per-user credentials and multi-hop
// transit bindings directly onto standalone ForwardingPath record(s) and tenant
// platform-entries without coupling them to a monolithic ServerDeployment.
type captureResponseWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *captureResponseWriter) Header() http.Header {
	if c.header == nil {
		c.header = http.Header{}
	}
	return c.header
}

func (c *captureResponseWriter) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	return c.body.Write(p)
}

func (c *captureResponseWriter) WriteHeader(code int) {
	c.status = code
}

func (h *server) provisionForwardingPathPrincipals(w http.ResponseWriter, r *http.Request, pathIDs []string, inputs []publishedPrincipalInput, batch bool) {
	h.provisionForwardingPathPrincipalsWithActor(w, current(r).Account.ID, pathIDs, inputs, batch)
}

func (h *server) provisionForwardingPathPrincipalsWithActor(w http.ResponseWriter, actorID string, pathIDs []string, inputs []publishedPrincipalInput, batch bool) []string {
	for _, in := range inputs {
		if !domain.ValidID(in.AccountID) || !domain.ValidID(in.CredentialVersion) {
			fail(w, 400, "account and new credential version required")
			return nil
		}
	}
	hosts, instances, endpoints, hostRaws, instanceRaws, endpointRaws, err := h.loadPathInventoryMapsWithRaws()
	if err != nil {
		storeError(w, err)
		return nil
	}
	// Index existing principal credential keys per endpoint across all saved
	// forwarding paths so shared-listener paths never issue or accept colliding
	// user credentials on the same listener.
	existingPathRaws, err := h.s.List("forwarding-paths")
	if err != nil {
		storeError(w, err)
		return nil
	}
	usedCredOwners := map[string]map[string]string{} // endpointId -> credKey -> "pathId\x00subjectId"
	siblingRawByID := map[string]json.RawMessage{}
	siblingEndpointsByID := map[string][]string{}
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
		var other domain.ForwardingPath
		if err := json.Unmarshal(pRaw, &other); err != nil {
			storeError(w, err)
			return nil
		}
		if other.ID == "" {
			continue
		}
		siblingRawByID[other.ID] = pRaw
		for _, hop := range other.Hops {
			if hop.Kind != domain.PublishedHopManaged || hop.EndpointID == "" {
				continue
			}
			siblingEndpointsByID[other.ID] = append(siblingEndpointsByID[other.ID], hop.EndpointID)
			ep, ok := endpoints[hop.EndpointID]
			if !ok {
				continue
			}
			for _, pr := range hop.Principals {
				key := principalCredentialIdentityKey(ep.Connection.Protocol, pr.Credential)
				recordCredOwner(ep.ID, key, other.ID+"\x00"+pr.SubjectID)
			}
		}
	}

	nodes, err := h.loadNodeMap()
	if err != nil {
		storeError(w, err)
		return nil
	}
	rates, err := h.s.Rates()
	if err != nil {
		storeError(w, err)
		return nil
	}

	var compares []store.RecordCompare
	var writes []store.RecordWrite
	results := make([]publishedPrincipalResult, 0, len(inputs)*len(pathIDs))
	policyChecks := map[string]*store.ServicePolicyCheck{}
	policyCheckOrder := make([]string, 0, len(inputs))
	issuedCredSeen := map[string]string{}
	now := time.Now().UTC()

	for _, pathID := range pathIDs {
		raw, ok := siblingRawByID[pathID]
		if !ok {
			storeError(w, store.ErrNotFound)
			return nil
		}
		var fp domain.ForwardingPath
		if err := json.Unmarshal(raw, &fp); err != nil {
			storeError(w, err)
			return nil
		}
		compares = append(compares, store.RecordCompare{Kind: "forwarding-paths", ID: fp.ID, Expected: raw})

		fp = resolveForwardingPathAddresses(fp, endpoints, instances, hosts)
		route := fp.ToPublishedRoute()
		epList := make([]domain.ManagedEndpoint, 0, len(route.EndpointIDs))
		for _, eid := range route.EndpointIDs {
			ep, ok := endpoints[eid]
			if !ok {
				fail(w, 422, fmt.Sprintf("监听端点 %s 不存在", eid))
				return nil
			}
			epList = append(epList, ep)
		}
		if len(epList) == 0 {
			fail(w, 422, "转发路径缺少入口监听端点")
			return nil
		}
		entryEP := epList[0]
		entryInst, ok := instances[entryEP.InstanceID]
		if !ok {
			fail(w, 422, "入口核心实例不存在")
			return nil
		}
		managedXray := entryInst.AdapterID == render.ServerAdapterManagedXray && entryInst.Version == render.ManagedXrayVersion
		managedSingBox := entryInst.AdapterID == render.ServerAdapterManagedSingBox && entryInst.Version == render.ManagedSingBoxVersion
		if !managedXray && !managedSingBox {
			fail(w, 422, "此核心不支持平台用户凭据")
			return nil
		}
		proto := entryEP.Connection.Protocol
		needsUUID, needsPassword := domain.PrincipalCredentialFields(proto)
		var supported []string
		if managedXray {
			supported = (render.ManagedXrayServer{}).ServerCapability().MultiPrincipalProtocols
		} else {
			supported = (render.ManagedSingBoxServer{}).ServerCapability().MultiPrincipalProtocols
		}
		if entryEP.Authentication != "principals" || !slices.Contains(supported, proto) || (!needsUUID && !needsPassword) {
			fail(w, 422, "请先为入口监听启用受支持的按用户分配凭据协议")
			return nil
		}

		// Record originally persisted hop-owned connector IDs so global Node
		// connectors and ephemeral hop_* template connectors synthesized below
		// are never persisted back onto fp.Hops[i].Connectors.
		hopOwnedConnectors := make([]map[string]bool, len(fp.Hops))
		for i, hop := range fp.Hops {
			if hop.Kind != domain.PublishedHopManaged {
				continue
			}
			owned := make(map[string]bool, len(hop.Connectors))
			for _, c := range hop.Connectors {
				if strings.HasPrefix(c.ID, "hop_") {
					continue
				}
				if _, isGlobalNode := nodes[c.ID]; isGlobalNode {
					continue
				}
				owned[c.ID] = true
			}
			hopOwnedConnectors[i] = owned
		}
		// Synthesize a temporary IR containing all managed hops of this path so
		// we can reuse provisionPublishedTransit verbatim!
		synthesized, err := synthesizePathPrograms(fp, instances, endpoints, hosts, nodes)
		if err != nil {
			fail(w, 422, err.Error())
			return nil
		}
		tempIR := domain.ServerDeploymentIR{
			SchemaVersion:    "1.0",
			ID:               domain.PathDeploymentID(fp.ID),
			TopologyRevision: "temp",
			Programs:         synthesized,
		}
		defaultAction := tempIR.Programs[0].DefaultAction
		if defaultAction.Kind == "" {
			defaultAction = domain.ActionRef{Kind: "direct"}
		}

		for _, in := range inputs {
			if batch {
				in.EntryID = "batch_" + auth.Digest(route.ID + "\x00" + in.AccountID + "\x00" + in.CredentialVersion)[:32]
			}
			overview, err := h.overview(in.AccountID, now)
			if err != nil {
				storeError(w, err)
				return nil
			}
			if overview.Status != "active" {
				fail(w, 403, "account service is not active")
				return nil
			}
			allowed := false
			for _, v := range overview.Routes {
				allowed = allowed || v.ID == route.ID
			}
			if !allowed {
				fail(w, 403, "forwarding path is not assigned to this account")
				return nil
			}
			if !batch && in.EntryID == "" {
				if existingEntries, lErr := h.s.TenantList(in.AccountID, "platform-entries"); lErr == nil {
					for _, eRaw := range existingEntries {
						var existingGrant PublicEntryGrant
						if json.Unmarshal(eRaw, &existingGrant) == nil &&
							!existingGrant.Revoked &&
							existingGrant.OutputID == "" &&
							existingGrant.ParentGrantID == "" &&
							existingGrant.PublishedRouteID == route.ID &&
							existingGrant.RouteID == route.ID &&
							domain.ValidID(existingGrant.ID) {
							in.EntryID = existingGrant.ID
							break
						}
					}
				}
			}
			if err := ensureID(&in.EntryID); err != nil {
				storeError(w, err)
				return nil
			}
			tenantKind := store.TenantKind(in.AccountID, "platform-entries")
			var previousRaw json.RawMessage
			var expected any
			var previous PublicEntryGrant
			if err := h.s.Get(tenantKind, in.EntryID, &previousRaw); err == nil {
				if batch {
					fail(w, 409, "batch request has already been used")
					return nil
				}
				expected = previousRaw
				if err := json.Unmarshal(previousRaw, &previous); err != nil {
					storeError(w, err)
					return nil
				}
				if previous.OutputID != "" {
					fail(w, 409, "independently metered credentials must be managed through their output lifecycle")
					return nil
				}
				if previous.PublishedRouteID == "" || previous.RouteID != route.ID {
					fail(w, 409, "entry identity belongs to a different route or authentication workflow")
					return nil
				}
				if previous.CredentialVersion == in.CredentialVersion {
					fail(w, 409, "credential version must change when rotating credentials")
					return nil
				}
			} else if !errors.Is(err, store.ErrNotFound) {
				storeError(w, err)
				return nil
			}
			versionKind := store.TenantKind(in.AccountID, "entry-versions")
			versionID := in.EntryID + ":" + in.CredentialVersion
			var versionMarker string
			if err := h.s.Get(versionKind, versionID, &versionMarker); err == nil {
				fail(w, 409, "credential version has already been used")
				return nil
			} else if !errors.Is(err, store.ErrNotFound) {
				storeError(w, err)
				return nil
			}

			cred := in.Credential
			if needsUUID && cred.UUID == "" {
				b := make([]byte, 16)
				if _, err := rand.Read(b); err != nil {
					fail(w, 500, "cannot generate credential")
					return nil
				}
				b[6] = (b[6] & 0x0f) | 0x40
				b[8] = (b[8] & 0x3f) | 0x80
				cred.UUID = fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
			}
			if needsPassword && cred.Password == "" {
				if size := domain.ShadowsocksUserKeySize(entryEP.Connection.Method); proto == "shadowsocks" && size > 0 {
					key := make([]byte, size)
					if _, err := rand.Read(key); err != nil {
						fail(w, 500, "cannot generate credential")
						return nil
					}
					cred.Password = base64.StdEncoding.EncodeToString(key)
				} else {
					token, err := auth.Token()
					if err != nil {
						fail(w, 500, "cannot generate credential")
						return nil
					}
					cred.Password = token
				}
			}
			tok, err := auth.Token()
			if err != nil {
				fail(w, 500, "cannot generate subject id")
				return nil
			}
			subjectID := "sub_" + tok
			if domain.PrincipalUsesUsername(proto) && cred.Username == "" {
				cred.Username = subjectID
			}
			issuedCredentialID := entryInst.ID + ":" + auth.Digest(issuedPrincipalCredentialIdentityKey(proto, cred))
			var issuedSubject string
			if issuedCredSeen[issuedCredentialID] != "" {
				fail(w, 409, "此监听端点上已存在相同的用户凭据，请更换凭据或留空由系统自动生成")
				return nil
			}
			if err := h.s.Get("issued-principal-credentials", issuedCredentialID, &issuedSubject); err == nil {
				fail(w, 409, "credential has already been used; generate a fresh credential instead of reviving it")
				return nil
			} else if !errors.Is(err, store.ErrNotFound) {
				storeError(w, err)
				return nil
			}
			selfOwnerKey := fp.ID + "\x00" + subjectID
			if entryCredKey := principalCredentialIdentityKey(proto, cred); entryCredKey != "" {
				if priorOwner, taken := usedCredOwners[entryEP.ID][entryCredKey]; taken && priorOwner != selfOwnerKey {
					fail(w, 409, "此监听端点上已存在相同的用户凭据，请更换凭据或留空由系统自动生成")
					return nil
				}
				recordCredOwner(entryEP.ID, entryCredKey, selfOwnerKey)
			}
			issuedCredSeen[issuedCredentialID] = subjectID
			cycleID := "cycle_" + auth.Digest(overview.Cycle.Start.UTC().Format(time.RFC3339Nano))[:32]
			policyRev := "pathpol_" + auth.Digest(fp.ID + "\x00" + in.CredentialVersion)[:24]
			principal := domain.ServerPrincipal{
				SubjectID:         subjectID,
				AccountID:         in.AccountID,
				RouteID:           route.ID,
				CredentialVersion: in.CredentialVersion,
				Credential:        cred,
				Action:            defaultAction,
				PolicyRevision:    policyRev,
				CycleID:           cycleID,
			}
			clientConn, err := domain.PublicPrincipalConnectionForPrograms(route, entryEP, tempIR.Programs, principal)
			if err != nil {
				fail(w, 422, err.Error())
				return nil
			}

			// Provision per-user transit credentials when this is a multi-hop path.
			var transitBindings []TransitCredentialBinding
			var transitRecords []issuedTransitCredential
			if len(epList) >= 2 {
				removeTransitBindings(&tempIR, previous.SubjectID, previous.TransitCredentials)
				entryAction, err := resolveForwardingPathTransitEntryAction(tempIR, epList, subjectID, defaultAction)
				if err != nil {
					fail(w, 422, err.Error())
					return nil
				}
				action, bindings, issued, err := h.provisionPublishedTransit(&tempIR, route, epList, principal, entryAction)
				if err != nil {
					fail(w, 422, err.Error())
					return nil
				}
				// Ensure the final managed hop's transit principal follows that hop's
				// own DefaultAction (e.g., direct or external outbound node).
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
							if priorOwner, taken := usedCredOwners[tEP.ID][tKey]; taken && priorOwner != selfOwnerKey {
								fail(w, 409, "中转监听端点上生成的用户凭据发生冲突，请重试")
								return nil
							}
							recordCredOwner(tEP.ID, tKey, selfOwnerKey)
						}
					}
				}
				principal.Action = action
				transitBindings = bindings
				transitRecords = issued
			}

			revokedChildSubjects := map[string]bool{}
			if previous.ID != "" {
				childRaws, err := h.s.List(tenantKind)
				if err != nil {
					storeError(w, err)
					return nil
				}
				for _, childRaw := range childRaws {
					var child PublicEntryGrant
					if err := json.Unmarshal(childRaw, &child); err != nil {
						storeError(w, err)
						return nil
					}
					if child.OutputID == "" || child.Revoked || child.ParentGrantID != in.EntryID || child.RouteID != route.ID {
						continue
					}
					if len(epList) >= 2 && child.SubjectID != "" {
						removeTransitBindings(&tempIR, child.SubjectID, child.TransitCredentials)
					}
					if child.SubjectID != "" {
						revokedChildSubjects[child.SubjectID] = true
					}
					compares = append(compares, store.RecordCompare{Kind: tenantKind, ID: child.ID, Expected: childRaw})
					child.Revoked = true
					writes = append(writes, store.RecordWrite{Kind: tenantKind, ID: child.ID, Value: child})
				}
			}

			// Replace previous entry principal (and any cascade-revoked per-output sub-grants) and append the new principal on tempIR.Programs[0].
			entryProg := &tempIR.Programs[0]
			retainedPrincipals := make([]domain.ServerPrincipal, 0, len(entryProg.Principals)+1)
			for _, existingPr := range entryProg.Principals {
				if existingPr.RouteID == route.ID && ((previous.SubjectID != "" && existingPr.SubjectID == previous.SubjectID) || revokedChildSubjects[existingPr.SubjectID]) {
					continue
				}
				retainedPrincipals = append(retainedPrincipals, existingPr)
			}
			entryProg.Principals = append(retainedPrincipals, principal)

			grant := PublicEntryGrant{
				ID:                 in.EntryID,
				UserID:             in.AccountID,
				RouteID:            route.ID,
				PublishedRouteID:   route.ID,
				SubjectID:          subjectID,
				DeploymentID:       domain.PathDeploymentID(fp.ID),
				Name:               route.Name,
				CredentialVersion:  in.CredentialVersion,
				Connection:         clientConn,
				RouteAction:        principal.Action,
				TransitCredentials: transitBindings,
			}
			binding := store.EntryAdmissionBinding{
				ID:                principal.SubjectID,
				InstanceID:        entryInst.ID,
				EntryID:           entryEP.ID,
				SubjectID:         principal.SubjectID,
				UserID:            in.AccountID,
				RouteID:           route.ID,
				GrantID:           grant.ID,
				CredentialVersion: in.CredentialVersion,
			}
			bindingRecord, err := store.EntryAdmissionBindingRecord(binding)
			if err != nil {
				storeError(w, err)
				return nil
			}
			rateID := ""
			rateAt := time.Time{}
			for _, rate := range rates {
				if rate.RouteID == route.ID && !rate.EffectiveAt.After(now) && rate.EffectiveAt.After(rateAt) {
					rateID = rate.ID
					rateAt = rate.EffectiveAt
				}
			}
			meter := store.MeterBinding{
				ID:               principal.SubjectID,
				InstanceID:       entryInst.ID,
				SubjectID:        principal.SubjectID,
				UserID:           in.AccountID,
				RouteID:          route.ID,
				PolicyRevision:   principal.PolicyRevision,
				CycleID:          principal.CycleID,
				MeasurementLayer: entrypolicy.MeasurementLayer,
				LedgerMode:       "admission-budget",
				RateID:           rateID,
				EffectiveAt:      now,
			}
			meterRecord, err := store.MeterBindingRecord(meter)
			if err != nil {
				storeError(w, err)
				return nil
			}
			compares = append(compares,
				store.RecordCompare{Kind: tenantKind, ID: grant.ID, Expected: expected},
				store.RecordCompare{Kind: versionKind, ID: versionID, Expected: nil},
				store.RecordCompare{Kind: bindingRecord.Kind, ID: bindingRecord.ID, Expected: nil},
				store.RecordCompare{Kind: meterRecord.Kind, ID: meterRecord.ID, Expected: nil},
				store.RecordCompare{Kind: "issued-principal-credentials", ID: issuedCredentialID, Expected: nil},
			)
			writes = append(writes,
				store.RecordWrite{Kind: tenantKind, ID: grant.ID, Value: grant},
				store.RecordWrite{Kind: versionKind, ID: versionID, Value: connectionDigest(clientConn)},
				bindingRecord,
				meterRecord,
				store.RecordWrite{Kind: "issued-principal-credentials", ID: issuedCredentialID, Value: principal.SubjectID},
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
						if seenSub != principal.SubjectID {
							fail(w, 409, "中转监听端点上生成的用户凭据发生冲突，请重试")
							return nil
						}
						continue
					}
					var previousTransitSubject string
					if err := h.s.Get("issued-principal-credentials", transitID, &previousTransitSubject); err == nil {
						fail(w, 409, "generated transit credential was already used; issue a new route credential")
						return nil
					} else if !errors.Is(err, store.ErrNotFound) {
						storeError(w, err)
						return nil
					}
					issuedCredSeen[transitID] = principal.SubjectID
					compares = append(compares, store.RecordCompare{Kind: "issued-principal-credentials", ID: transitID, Expected: nil})
					writes = append(writes, store.RecordWrite{Kind: "issued-principal-credentials", ID: transitID, Value: principal.SubjectID})
				}
				if !rec.Managed {
					continue
				}
				transitBinding := store.EntryAdmissionBinding{
					ID:                principal.SubjectID,
					InstanceID:        rec.InstanceID,
					EntryID:           rec.EndpointID,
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
					return nil
				}
				compares = append(compares, store.RecordCompare{Kind: transitBindingRecord.Kind, ID: transitBindingRecord.ID, Expected: nil})
				writes = append(writes, transitBindingRecord)
			}
			check, ok := policyChecks[overview.EffectivePolicy.UserID]
			if !ok {
				check = &store.ServicePolicyCheck{Policy: overview.EffectivePolicy}
				policyChecks[overview.EffectivePolicy.UserID] = check
				policyCheckOrder = append(policyCheckOrder, overview.EffectivePolicy.UserID)
			}
			if !slices.Contains(check.RouteIDs, route.ID) {
				check.RouteIDs = append(check.RouteIDs, route.ID)
			}
			results = append(results, publishedPrincipalResult{
				EntryID:           grant.ID,
				SubjectID:         subjectID,
				AccountID:         in.AccountID,
				RouteID:           route.ID,
				CredentialVersion: in.CredentialVersion,
				Status:            "pending-deployment",
			})
		}

		// Sync updated principals and transit connectors back onto fp.Hops.
		progByEndpoint := map[string]domain.ServerProgram{}
		for _, prog := range tempIR.Programs {
			progByEndpoint[prog.Listener.ID] = prog
		}
		for i := range fp.Hops {
			if fp.Hops[i].Kind != domain.PublishedHopManaged {
				continue
			}
			if prog, ok := progByEndpoint[fp.Hops[i].EndpointID]; ok {
				fp.Hops[i].Principals = prog.Principals
				owned := hopOwnedConnectors[i]
				persisted := make([]domain.ServerConnector, 0, len(prog.Connectors))
				for _, c := range prog.Connectors {
					if strings.HasPrefix(c.ID, "hop_") {
						continue
					}
					if _, isGlobalNode := nodes[c.ID]; isGlobalNode {
						continue
					}
					if transitConnector(c.ID) || owned[c.ID] {
						persisted = append(persisted, c)
					}
				}
				if len(persisted) == 0 {
					persisted = nil
				}
				fp.Hops[i].Connectors = persisted
			}
		}
		fp.UpdatedAt = now
		writes = append(writes, store.RecordWrite{Kind: "forwarding-paths", ID: fp.ID, Value: fp})
		if fp.Enabled {
			var existingRouteRaw json.RawMessage
			var expectedRoute any
			if err := h.s.Get("published-routes", fp.ID, &existingRouteRaw); err == nil {
				expectedRoute = existingRouteRaw
			} else if !errors.Is(err, store.ErrNotFound) {
				storeError(w, err)
				return nil
			}
			compares = append(compares, store.RecordCompare{Kind: "published-routes", ID: fp.ID, Expected: expectedRoute})
			writes = append(writes, store.RecordWrite{Kind: "published-routes", ID: fp.ID, Value: fp.ToPublishedRoute()})
		}
	}

	targetPathSet := make(map[string]bool, len(pathIDs))
	for _, pid := range pathIDs {
		targetPathSet[pid] = true
	}
	affectedEndpointSet := map[string]bool{}
	for _, pid := range pathIDs {
		for _, epID := range siblingEndpointsByID[pid] {
			affectedEndpointSet[epID] = true
		}
	}
	fencedCompare := make(map[string]bool, len(compares))
	for _, c := range compares {
		fencedCompare[c.Kind+"\x00"+c.ID] = true
	}
	for epID := range affectedEndpointSet {
		k := "managed-endpoints\x00" + epID
		if !fencedCompare[k] {
			epRaw, ok := endpointRaws[epID]
			if !ok {
				storeError(w, store.ErrNotFound)
				return nil
			}
			fencedCompare[k] = true
			compares = append(compares, store.RecordCompare{Kind: "managed-endpoints", ID: epID, Expected: epRaw})
		}
		ep, ok := endpoints[epID]
		if !ok {
			continue
		}
		if ep.InstanceID != "" {
			ik := "core-instances\x00" + ep.InstanceID
			if !fencedCompare[ik] {
				instRaw, ok := instanceRaws[ep.InstanceID]
				if !ok {
					storeError(w, store.ErrNotFound)
					return nil
				}
				fencedCompare[ik] = true
				compares = append(compares, store.RecordCompare{Kind: "core-instances", ID: ep.InstanceID, Expected: instRaw})
			}
			if inst, ok := instances[ep.InstanceID]; ok && inst.HostID != "" {
				hk := "hosts\x00" + inst.HostID
				if !fencedCompare[hk] {
					hostRaw, ok := hostRaws[inst.HostID]
					if !ok {
						storeError(w, store.ErrNotFound)
						return nil
					}
					fencedCompare[hk] = true
					compares = append(compares, store.RecordCompare{Kind: "hosts", ID: inst.HostID, Expected: hostRaw})
				}
			}
		}
	}
	for otherID, otherRaw := range siblingRawByID {
		if targetPathSet[otherID] {
			continue
		}
		sharesEndpoint := false
		for _, epID := range siblingEndpointsByID[otherID] {
			if affectedEndpointSet[epID] {
				sharesEndpoint = true
				break
			}
		}
		if !sharesEndpoint {
			continue
		}
		k := "forwarding-paths\x00" + otherID
		if !fencedCompare[k] {
			fencedCompare[k] = true
			compares = append(compares, store.RecordCompare{Kind: "forwarding-paths", ID: otherID, Expected: otherRaw})
		}
	}

	allPathIDs := make([]string, 0, len(siblingRawByID))
	for pid := range siblingRawByID {
		allPathIDs = append(allPathIDs, pid)
	}
	sets := []store.RecordSetCompare{{Kind: "forwarding-paths", IDs: allPathIDs}}
	checks := make([]store.ServicePolicyCheck, 0, len(policyCheckOrder))
	for _, uid := range policyCheckOrder {
		checks = append(checks, *policyChecks[uid])
	}
	fence := store.ServicePolicyFence{ValidUntil: time.Now().UTC().Add(30 * time.Second), Checks: checks}
	auditID, err := auth.Token()
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "required audit unavailable")
		return nil
	}
	compares = append(compares, store.RecordCompare{Kind: "audit", ID: auditID, Expected: nil})
	writes = append(writes, store.RecordWrite{Kind: "audit", ID: auditID, Value: store.AuditEvent{
		ID:       auditID,
		ActorID:  actorID,
		Action:   "forwarding-path.principals.provisioned",
		TargetID: strings.Join(pathIDs, ","),
		At:       now,
	}})
	if err := h.s.CompareServicePolicyAndPutRecords(fence, compares, sets, writes); err != nil {
		storeError(w, err)
		return nil
	}
	affectedInstances := make([]string, 0, len(affectedEndpointSet))
	seenInst := map[string]bool{}
	for epID := range affectedEndpointSet {
		if ep, ok := endpoints[epID]; ok && ep.InstanceID != "" && !seenInst[ep.InstanceID] {
			seenInst[ep.InstanceID] = true
			affectedInstances = append(affectedInstances, ep.InstanceID)
		}
	}
	if batch {
		writeJSON(w, 201, publishedPrincipalBatchResponse{Entries: results})
		return affectedInstances
	}
	writeJSON(w, 201, results[0])
	return affectedInstances
}

// ensureEntitledForwardingPathGrantsForUsers best-effort provisions base
// PublicEntryGrant records for enabled forwarding paths that each active user
// is entitled to via their effective policy (service plan / user group / custom
// routes) but does not yet have a base grant for.
func (h *server) ensureEntitledForwardingPathGrantsForUsers(actorID string, userIDs []string) {
	pathRaws, err := h.s.List("forwarding-paths")
	if err != nil || len(pathRaws) == 0 {
		return
	}
	endpoints := map[string]domain.ManagedEndpoint{}
	if epRaws, epErr := h.s.List("managed-endpoints"); epErr == nil {
		for _, raw := range epRaws {
			var ep domain.ManagedEndpoint
			if json.Unmarshal(raw, &ep) == nil && ep.ID != "" {
				endpoints[ep.ID] = ep
			}
		}
	}
	enabledPaths := map[string]bool{}
	allEnabledInstances := map[string]bool{}
	for _, raw := range pathRaws {
		var fp domain.ForwardingPath
		if json.Unmarshal(raw, &fp) == nil && fp.ID != "" && fp.Enabled {
			enabledPaths[fp.ID] = true
			for _, hop := range fp.Hops {
				if hop.Kind == domain.PublishedHopManaged && hop.EndpointID != "" {
					if ep, ok := endpoints[hop.EndpointID]; ok && ep.InstanceID != "" {
						allEnabledInstances[ep.InstanceID] = true
					}
				}
			}
		}
	}
	if len(enabledPaths) == 0 {
		return
	}
	if len(userIDs) == 0 {
		userRaws, err := h.s.List("users")
		if err != nil {
			return
		}
		for _, raw := range userRaws {
			var u domain.User
			if json.Unmarshal(raw, &u) == nil && u.ID != "" && u.Enabled {
				userIDs = append(userIDs, u.ID)
			}
		}
	}
	now := time.Now().UTC()
	seenUser := map[string]bool{}
	affectedInstances := map[string]bool{}
	for _, uid := range userIDs {
		if !domain.ValidID(uid) || seenUser[uid] {
			continue
		}
		seenUser[uid] = true
		var u domain.User
		if err := h.s.Get("users", uid, &u); err != nil || !u.Enabled {
			continue
		}
		policy, err := h.s.EffectivePolicy(uid, now)
		if err != nil || len(policy.RouteIDs) == 0 {
			continue
		}
		existingRaws, err := h.s.TenantList(uid, "platform-entries")
		if err != nil {
			continue
		}
		hasBase := map[string]bool{}
		for _, raw := range existingRaws {
			var g PublicEntryGrant
			if json.Unmarshal(raw, &g) == nil && !g.Revoked && g.OutputID == "" && g.ParentGrantID == "" && g.PublishedRouteID != "" {
				hasBase[g.RouteID] = true
			}
		}
		missing := []string{}
		for _, rid := range policy.RouteIDs {
			if enabledPaths[rid] && !hasBase[rid] {
				missing = append(missing, rid)
			}
		}
		if len(missing) > 0 {
			sort.Strings(missing)
			verTok, err := auth.Token()
			if err == nil {
				if len(verTok) > 12 {
					verTok = verTok[:12]
				}
				credVer := "auto-" + verTok
				var rec captureResponseWriter
				insts := h.provisionForwardingPathPrincipalsWithActor(&rec, actorID, missing, []publishedPrincipalInput{{
					AccountID:         uid,
					CredentialVersion: credVer,
				}}, false)
				if rec.status != http.StatusCreated {
					log.Printf("auto-provision forwarding paths failed user=%s paths=%d status=%d body=%s", uid, len(missing), rec.status, strings.TrimSpace(rec.body.String()))
				} else {
					for _, instID := range insts {
						affectedInstances[instID] = true
					}
				}
			}
		}
		if outRaws, outErr := h.s.TenantList(uid, "outputs"); outErr == nil {
			for _, raw := range outRaws {
				var out Output
				if json.Unmarshal(raw, &out) == nil && out.Status == "published" && out.Token != "" {
					h.reconcileOutputAttributionIfNeeded(uid, &out)
				}
			}
		}
	}
	for instID := range allEnabledInstances {
		affectedInstances[instID] = true
	}
	if len(affectedInstances) > 0 {
		instList := make([]string, 0, len(affectedInstances))
		for instID := range affectedInstances {
			instList = append(instList, instID)
		}
		sort.Strings(instList)
		h.enqueueForwardingPathInstances(instList)
	}
}

func (h *server) repairForwardingPathPrincipals(w http.ResponseWriter, r *http.Request) {
	users, err := h.s.List("users")
	if err != nil {
		storeError(w, err)
		return
	}
	grantsByPath := map[string][]PublicEntryGrant{}
	for _, uRaw := range users {
		var u domain.User
		if json.Unmarshal(uRaw, &u) != nil || u.ID == "" {
			continue
		}
		eRaws, err := h.s.List(store.TenantKind(u.ID, "platform-entries"))
		if err != nil {
			storeError(w, err)
			return
		}
		for _, eRaw := range eRaws {
			var g PublicEntryGrant
			if json.Unmarshal(eRaw, &g) != nil || g.Revoked || g.PublishedRouteID == "" || g.SubjectID == "" {
				continue
			}
			grantsByPath[g.PublishedRouteID] = append(grantsByPath[g.PublishedRouteID], g)
		}
	}
	pathRaws, err := h.s.List("forwarding-paths")
	if err != nil {
		storeError(w, err)
		return
	}
	// Index existing meter-bindings by (subjectId, routeId) so repaired principals
	// inherit a verified PolicyRevision and CycleID whenever available.
	type meterIdentity struct {
		policyRevision string
		cycleID        string
		effectiveAt    time.Time
	}
	meterBySubRoute := map[string]meterIdentity{}
	if meterRaws, err := h.s.List("meter-bindings"); err == nil {
		for _, mRaw := range meterRaws {
			var mb store.MeterBinding
			if json.Unmarshal(mRaw, &mb) != nil || mb.SubjectID == "" || mb.RouteID == "" || mb.PolicyRevision == "" || mb.CycleID == "" {
				continue
			}
			key := mb.SubjectID + "\x00" + mb.RouteID
			if cur, ok := meterBySubRoute[key]; !ok || mb.EffectiveAt.After(cur.effectiveAt) {
				meterBySubRoute[key] = meterIdentity{policyRevision: mb.PolicyRevision, cycleID: mb.CycleID, effectiveAt: mb.EffectiveAt}
			}
		}
	}
	repairedPaths := 0
	restoredPrincipals := 0
	now := time.Now().UTC()
	for _, raw := range pathRaws {
		var fp domain.ForwardingPath
		if json.Unmarshal(raw, &fp) != nil || fp.ID == "" || len(fp.Hops) == 0 {
			continue
		}
		grants := grantsByPath[fp.ID]
		if len(grants) == 0 {
			continue
		}
		changed := false
		for _, g := range grants {
			entryCred := domain.PrincipalCredential{
				UUID:     g.Connection.UUID,
				Password: g.Connection.Password,
				Username: g.Connection.Username,
			}
			if principalCredentialEmpty(entryCred) {
				continue
			}
			found := false
			for idx := range fp.Hops[0].Principals {
				pr := &fp.Hops[0].Principals[idx]
				if pr.SubjectID == g.SubjectID && pr.RouteID == g.RouteID && pr.CredentialVersion == g.CredentialVersion {
					found = true
					if principalCredentialEmpty(pr.Credential) {
						pr.Credential = entryCred
						if pr.Action.Kind == "" && g.RouteAction.Kind != "" {
							pr.Action = g.RouteAction
						}
						changed = true
						restoredPrincipals++
					}
					if mi, ok := meterBySubRoute[g.SubjectID+"\x00"+g.RouteID]; ok {
						if pr.PolicyRevision == "" {
							pr.PolicyRevision = mi.policyRevision
							changed = true
						}
						if pr.CycleID == "" {
							pr.CycleID = mi.cycleID
							changed = true
						}
					}
					break
				}
			}
			if !found {
				act := g.RouteAction
				if act.Kind == "" {
					act = fp.Hops[0].DefaultAction
					if act.Kind == "" {
						act = domain.ActionRef{Kind: "direct"}
					}
				}
				mi := meterBySubRoute[g.SubjectID+"\x00"+g.RouteID]
				fp.Hops[0].Principals = append(fp.Hops[0].Principals, domain.ServerPrincipal{
					SubjectID:         g.SubjectID,
					AccountID:         g.UserID,
					RouteID:           g.RouteID,
					CredentialVersion: g.CredentialVersion,
					Credential:        entryCred,
					Action:            act,
					PolicyRevision:    mi.policyRevision,
					CycleID:           mi.cycleID,
				})
				changed = true
				restoredPrincipals++
			}
			for _, tb := range g.TransitCredentials {
				if principalCredentialEmpty(tb.Credential) {
					continue
				}
				for hi := 1; hi < len(fp.Hops); hi++ {
					if fp.Hops[hi].Kind != domain.PublishedHopManaged || fp.Hops[hi].EndpointID != tb.EndpointID {
						continue
					}
					tFound := false
					for idx := range fp.Hops[hi].Principals {
						pr := &fp.Hops[hi].Principals[idx]
						if pr.SubjectID == g.SubjectID && pr.RouteID == g.RouteID && pr.CredentialVersion == g.CredentialVersion {
							tFound = true
							if principalCredentialEmpty(pr.Credential) {
								pr.Credential = tb.Credential
								pr.TransitRelay = true
								if pr.Action.Kind == "" && tb.Action.Kind != "" {
									pr.Action = tb.Action
								}
								changed = true
								restoredPrincipals++
							}
							break
						}
					}
					if !tFound {
						act := tb.Action
						if act.Kind == "" {
							act = domain.ActionRef{Kind: "direct"}
						}
						fp.Hops[hi].Principals = append(fp.Hops[hi].Principals, domain.ServerPrincipal{
							SubjectID:         g.SubjectID,
							AccountID:         g.UserID,
							RouteID:           g.RouteID,
							CredentialVersion: g.CredentialVersion,
							Credential:        tb.Credential,
							Action:            act,
							TransitRelay:      true,
						})
						changed = true
						restoredPrincipals++
					}
				}
			}
		}
		if changed {
			fp.UpdatedAt = now
			if err := h.s.Put("forwarding-paths", fp.ID, fp); err != nil {
				storeError(w, err)
				return
			}
			if err := h.s.Put("published-routes", fp.ID, fp.ToPublishedRoute()); err != nil {
				storeError(w, err)
				return
			}
			repairedPaths++
		}
	}
	writeJSON(w, 200, map[string]any{"repairedPaths": repairedPaths, "restoredPrincipals": restoredPrincipals})
}
