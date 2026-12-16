package httpapi

import (
	"encoding/json"
	"fmt"
	"errors"
	"github.com/go-chi/chi/v5"
	"net/http"
	"reflect"
	"strings"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
	"sort"
	"time"
)

type ServerDeployment struct {
	ID          string                    `json:"id"`
	Name        string                    `json:"name"`
	IR          domain.ServerDeploymentIR `json:"ir"`
	Status      string                    `json:"status"`
	Diagnostics []string                  `json:"diagnostics"`
	UpdatedAt   time.Time                 `json:"updatedAt"`
}

type serverDeploymentSave struct {
	ServerDeployment
	CertificateIDs map[string]string `json:"certificateIds,omitempty"`
}

func refreshServerDeploymentDiagnostics(v *ServerDeployment) {
	v.Diagnostics = []string{}
	if e := serverTLSPlatformDiagnostic(v.IR); e != nil {
		v.Diagnostics = append(v.Diagnostics, e.Error())
	} else if _, e := render.DefaultServers().Render(v.IR); e != nil {
		v.Diagnostics = append(v.Diagnostics, e.Error())
	}
}

type serverDeploymentValidation struct {
	Valid         bool              `json:"valid"`
	NativeChecked bool              `json:"nativeChecked"`
	Diagnostics   []string          `json:"diagnostics" nullable:"false"`
	Artifacts     []domain.Artifact `json:"artifacts" nullable:"false"`
	Fingerprint   string            `json:"fingerprint,omitempty"`
}

func (h *server) registerServerAdmin(r chi.Router) {
	for _, kind := range []string{"hosts", "core-instances", "managed-endpoints", "links"} {
		kind := kind
		if kind == "managed-endpoints" {
			h.registerManagedEndpointRead(r)
		} else {
			r.Get("/"+kind, func(w http.ResponseWriter, r *http.Request) { h.listGlobal(w, kind) })
		}
		save := func(w http.ResponseWriter, r *http.Request) { h.saveInventory(w, r, kind) }
		r.Post("/"+kind, save)
		r.Put("/"+kind+"/{id}", save)
		r.Delete("/"+kind+"/{id}", func(w http.ResponseWriter, r *http.Request) { h.deleteInventory(w, r, kind) })
	}
	r.Get("/core-instances/{id}/reveal", func(w http.ResponseWriter, r *http.Request) {
		var instance domain.CoreInstance
		id := chi.URLParam(r, "id")
		if e := h.s.Get("core-instances", id, &instance); e != nil {
			storeError(w, e)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if e := h.s.Audit(current(r).Account.ID, "core-instance.native.reveal", id); e != nil {
			fail(w, 503, "required audit unavailable")
			return
		}
		if instance.NativeOverride != nil {
			copied := *instance.NativeOverride
			copied.Redacted = false
			instance.NativeOverride = &copied
		}
		writeJSON(w, 200, map[string]any{
			"nativeOverride": instance.NativeOverride,
		})
	})
	r.Post("/managed-endpoints/{id}/impact", h.previewEndpointImpact)
	r.Post("/managed-endpoints/reality-keys", h.generateRealityKeys)
	r.Post("/managed-endpoints/ech-keys", h.generateListenerECHKeys)
	h.registerSecretInventoryRead(r, "server-deployments")
	r.Get(serverCertificatesPath, h.listServerCertificates)
	r.Post(serverCertificatesPath, h.uploadServerCertificate)
	save := func(w http.ResponseWriter, r *http.Request) {
		var input serverDeploymentSave
		if !decode(w, r, &input) {
			return
		}
		v := input.ServerDeployment
		if e := ensureID(&v.ID); e != nil {
			storeError(w, e)
			return
		}
		if !pathMatches(r, v.ID) || v.Name == "" {
			fail(w, 400, "id and name required")
			return
		}
		expected, err := h.expectedRecord(r, "server-deployments", v.ID)
		if err != nil {
			storeError(w, err)
			return
		}
		v.IR.ID = v.ID
		if v.IR.SchemaVersion == "" {
			v.IR.SchemaVersion = "1.0"
		}
		for i := range v.IR.Programs {
			if v.IR.Programs[i].TLS != nil && reflect.DeepEqual(*v.IR.Programs[i].TLS, domain.ServerTLSOptions{}) {
				v.IR.Programs[i].TLS = nil
			}
			if e := domain.ValidateListenerCredentialOwnership(v.IR.Programs[i].Listener); e != nil {
				fail(w, http.StatusUnprocessableEntity, e.Error())
				return
			}
		}
		selected, err := h.useEndpointSecurity(&v.IR, input.CertificateIDs)
		if err != nil {
			storeError(w, err)
			return
		}
		if !selected {
			fail(w, http.StatusConflict, "所选平台证书不可用，请重新选择")
			return
		}
		v.Status = "draft"
		refreshServerDeploymentDiagnostics(&v)
		v.UpdatedAt = time.Now().UTC()
		writes := []store.RecordWrite{{Kind: "server-deployments", ID: v.ID, Value: v}}
		writes = append(writes, serverCertificateWrites(v.IR)...)
		if e := h.s.CompareAndPutRecords([]store.RecordCompare{*expected}, writes); e != nil {
			storeError(w, e)
			return
		}
		raw, _ := json.Marshal(v)
		writeJSON(w, 200, h.revisionView("server-deployments", v.ID, raw, false))
	}
	r.Post("/server-deployments", save)
	r.Post("/server-deployments/wireguard/import", h.importNativeWireGuard)
	r.Post("/server-deployments/{id}/copy", h.copyServerDeployment)
	r.Put("/server-deployments/{id}", save)
	r.Post("/server-deployments/{id}/validate", func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		var raw json.RawMessage
		if e := h.s.Get("server-deployments", id, &raw); e != nil {
			storeError(w, e)
			return
		}
		// Review exactly the record the operator opened, including secret-only
		// changes. Never attach a newer fingerprint to an older visible draft.
		_ = r.Header.Get("If-Match")
		var v ServerDeployment
		if e := json.Unmarshal(raw, &v); e != nil {
			storeError(w, e)
			return
		}
		if e := h.verifyServerInventory(v.IR); e != nil {
			writeServerInventoryError(w, e)
			return
		}
		if e := serverTLSPlatformDiagnostic(v.IR); e != nil {
			writeJSON(w, 200, serverDeploymentValidation{Diagnostics: []string{e.Error()}, Artifacts: []domain.Artifact{}})
			return
		}
		if e := serverTLSValidityDiagnostic(v.IR, time.Now()); e != nil {
			writeJSON(w, 200, serverDeploymentValidation{Diagnostics: []string{e.Error()}, Artifacts: []domain.Artifact{}})
			return
		}
		draftFingerprint := serverFingerprint(v.IR)
		artifacts, e := render.DefaultServers().Render(v.IR)
		if e != nil {
			writeJSON(w, 200, serverDeploymentValidation{Diagnostics: []string{e.Error()}, Artifacts: []domain.Artifact{}})
			return
		}
		if e := h.verifyServerTLSArtifacts(v.IR, artifacts); e != nil {
			var refusal *publicationRefusal
			if errors.As(e, &refusal) {
				writeJSON(w, 200, serverDeploymentValidation{Diagnostics: []string{refusal.detail}, Artifacts: []domain.Artifact{}})
			} else {
				storeError(w, e)
			}
			return
		}
		geo, e := h.xrayGeoDataForDeployment(v.IR)
		if e != nil {
			writeJSON(w, 200, serverDeploymentValidation{Diagnostics: []string{e.Error()}, Artifacts: []domain.Artifact{}})
			return
		}
		for i := range artifacts {
			artifacts[i].Content = redactArtifact(artifacts[i].Content)
		}
		writeJSON(w, 200, serverDeploymentValidation{Valid: true, Diagnostics: []string{}, Artifacts: artifacts, Fingerprint: serverPublicationGeoFingerprint(draftFingerprint, v.IR, geo)})
	})
	r.Post("/server-deployments/{id}/publish", h.publishServer)
	r.Get("/server-deployments/{id}/publication-requests/{operationId}", h.lookupPublicationRequest)
	h.registerForwardingPaths(r)
	h.registerInstanceDeployments(r)
}

type endpointBoundRouteView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
	HopCount  int    `json:"hopCount"`
	HopIndex  int    `json:"hopIndex"`
	ExitLabel string `json:"exitLabel"`
}

func (h *server) computeEndpointBoundRoutes(endpointNames map[string]string) map[string][]endpointBoundRouteView {
	pathRaws, err := h.s.List("forwarding-paths")
	if err != nil || len(pathRaws) == 0 {
		return nil
	}
	nodeNames := map[string]string{}
	if raws, nErr := h.s.List("nodes"); nErr == nil {
		for _, raw := range raws {
			var n domain.Node
			if json.Unmarshal(raw, &n) == nil && n.ID != "" {
				if n.Name != "" {
					nodeNames[n.ID] = n.Name
				} else {
					nodeNames[n.ID] = n.ID
				}
			}
		}
	}
	bound := map[string][]endpointBoundRouteView{}
	for _, raw := range pathRaws {
		var fp domain.ForwardingPath
		if json.Unmarshal(raw, &fp) != nil || fp.ID == "" || len(fp.Hops) == 0 {
			continue
		}
		pathName := fp.Name
		if pathName == "" {
			pathName = fp.ID
		}
		for idx, hop := range fp.Hops {
			if hop.Kind != domain.PublishedHopManaged || hop.EndpointID == "" {
				continue
			}
			exitLabel := "直连"
			if idx+1 < len(fp.Hops) {
				nextHop := fp.Hops[idx+1]
				if nextHop.Kind == domain.PublishedHopManaged {
					targetName := endpointNames[nextHop.EndpointID]
					if targetName == "" {
						targetName = nextHop.EndpointID
					}
					exitLabel = "中转 → " + targetName
				} else if nextHop.Kind == domain.PublishedHopConnector {
					targetName := nodeNames[nextHop.ConnectorID]
					if targetName == "" {
						targetName = nextHop.ConnectorID
					}
					exitLabel = targetName
				}
			} else {
				switch hop.DefaultAction.Kind {
				case "reject":
					exitLabel = "拒绝"
				case "forward":
					refName := nodeNames[hop.DefaultAction.Ref]
					if refName == "" {
						for _, c := range hop.Connectors {
							if c.ID == hop.DefaultAction.Ref && c.Name != "" {
								refName = c.Name
								break
							}
						}
					}
					if refName == "" {
						refName = hop.DefaultAction.Ref
					}
					exitLabel = refName
				default:
					exitLabel = "直连"
				}
			}
			bound[hop.EndpointID] = append(bound[hop.EndpointID], endpointBoundRouteView{
				ID:        fp.ID,
				Name:      pathName,
				Enabled:   fp.Enabled,
				HopCount:  len(fp.Hops),
				HopIndex:  idx,
				ExitLabel: exitLabel,
			})
		}
	}
	for eid, list := range bound {
		sort.Slice(list, func(i, j int) bool {
			if list[i].Enabled != list[j].Enabled {
				return list[i].Enabled
			}
			if list[i].Name != list[j].Name {
				return list[i].Name < list[j].Name
			}
			return list[i].ID < list[j].ID
		})
		bound[eid] = list
	}
	return bound
}

func (h *server) registerManagedEndpointRead(r chi.Router) {
	r.Get("/managed-endpoints", func(w http.ResponseWriter, r *http.Request) {
		records, e := h.s.List("managed-endpoints")
		if e != nil {
			storeError(w, e)
			return
		}
		endpointNames := make(map[string]string, len(records))
		for _, raw := range records {
			var ep struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			}
			if json.Unmarshal(raw, &ep) == nil && ep.ID != "" {
				if ep.Name != "" {
					endpointNames[ep.ID] = ep.Name
				} else {
					endpointNames[ep.ID] = ep.ID
				}
			}
		}
		boundByEndpoint := h.computeEndpointBoundRoutes(endpointNames)
		views := make([]any, 0, len(records))
		for _, raw := range records {
			var identity struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(raw, &identity) != nil {
				fail(w, 500, "cannot read inventory")
				return
			}
			view := h.revisionView("managed-endpoints", identity.ID, raw, false)
			if m, ok := view.(map[string]any); ok {
				if list := boundByEndpoint[identity.ID]; len(list) > 0 {
					m["boundRoute"] = list[0]
					m["boundRoutes"] = list
				}
			}
			views = append(views, view)
		}
		writeJSON(w, 200, views)
	})
	r.Get("/managed-endpoints/{id}", func(w http.ResponseWriter, r *http.Request) {
		var record json.RawMessage
		if e := h.s.Get("managed-endpoints", chi.URLParam(r, "id"), &record); e != nil {
			storeError(w, e)
			return
		}
		writeJSON(w, 200, h.revisionView("managed-endpoints", chi.URLParam(r, "id"), record, false))
	})
	r.Get("/managed-endpoints/{id}/reveal", func(w http.ResponseWriter, r *http.Request) {
		var record json.RawMessage
		id := chi.URLParam(r, "id")
		if e := h.s.Get("managed-endpoints", id, &record); e != nil {
			storeError(w, e)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if e := h.s.Audit(current(r).Account.ID, "inventory.secret-revealed", "managed-endpoints/"+id); e != nil {
			fail(w, 503, "required audit unavailable")
			return
		}
		writeJSON(w, 200, h.revisionView("managed-endpoints", id, record, true))
	})
}

func (h *server) deleteInventory(w http.ResponseWriter, r *http.Request, kind string) {
	id := chi.URLParam(r, "id")
	if !domain.ValidID(id) {
		fail(w, 400, "invalid "+kind+" id")
		return
	}
	var existing json.RawMessage
	if err := h.s.Get(kind, id, &existing); err != nil {
		storeError(w, err)
		return
	}
	switch kind {
	case "hosts":
		coreCount := 0
		if raws, err := h.s.List("core-instances"); err == nil {
			for _, raw := range raws {
				var ci domain.CoreInstance
				if json.Unmarshal(raw, &ci) == nil && ci.HostID == id {
					coreCount++
				}
			}
		}
		if coreCount > 0 {
			fail(w, http.StatusConflict, fmt.Sprintf("该服务器下仍有 %d 个核心实例，请先删除关联的核心实例", coreCount))
			return
		}
	case "core-instances":
		epCount := 0
		if raws, err := h.s.List("managed-endpoints"); err == nil {
			for _, raw := range raws {
				var ep domain.ManagedEndpoint
				if json.Unmarshal(raw, &ep) == nil && ep.InstanceID == id {
					epCount++
				}
			}
		}
		if epCount > 0 {
			fail(w, http.StatusConflict, fmt.Sprintf("该核心实例下仍有 %d 个监听端点，请先删除关联的监听端点", epCount))
			return
		}
	case "managed-endpoints":
		pathCount := 0
		if raws, err := h.s.List("forwarding-paths"); err == nil {
			for _, raw := range raws {
				var fp domain.ForwardingPath
				if json.Unmarshal(raw, &fp) == nil {
					for _, hop := range fp.Hops {
						if hop.EndpointID == id {
							pathCount++
							break
						}
					}
				}
			}
		}
		linkCount := 0
		if raws, err := h.s.List("links"); err == nil {
			for _, raw := range raws {
				var lk domain.Link
				if json.Unmarshal(raw, &lk) == nil && (lk.From == id || lk.To == id) {
					linkCount++
				}
			}
		}
		if pathCount > 0 || linkCount > 0 {
			var refs []string
			if pathCount > 0 {
				refs = append(refs, fmt.Sprintf("%d 条转发路径", pathCount))
			}
			if linkCount > 0 {
				refs = append(refs, fmt.Sprintf("%d 条链路", linkCount))
			}
			fail(w, http.StatusConflict, fmt.Sprintf("该监听端点仍被 %s 引用，请先解除关联后再删除", strings.Join(refs, "、")))
			return
		}
	}
	if err := h.s.Remove(kind, id); err != nil {
		storeError(w, err)
		return
	}
	_ = h.s.Audit(current(r).Account.ID, kind+".deleted", id)
	writeJSON(w, 200, map[string]any{"deleted": true, "id": id})
}
