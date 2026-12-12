package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
)

const wireGuardClientKind = "wireguard-clients"

type wireGuardClientRecord struct {
	ID     string                        `json:"id"`
	Name   string                        `json:"name"`
	Tunnel domain.WireGuardClientOptions `json:"tunnel"`
}

func (h *server) saveWireGuardClient(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID      string                         `json:"id"`
		Name    string                         `json:"name"`
		Tunnel  *domain.WireGuardClientOptions `json:"tunnel"`
		Content *string                        `json:"content"`
	}
	if !decode(w, r, &input) {
		return
	}
	if (input.Tunnel == nil) == (input.Content == nil) {
		fail(w, http.StatusBadRequest, "provide one WireGuard configuration")
		return
	}
	record := wireGuardClientRecord{ID: input.ID, Name: strings.TrimSpace(input.Name)}
	if input.Content != nil {
		options, err := importer.ParseWireGuardClient(*input.Content)
		if err != nil {
			fail(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		record.Tunnel = options
	} else {
		record.Tunnel = *input.Tunnel
	}
	if err := ensureID(&record.ID); err != nil || !pathMatches(r, record.ID) || record.Name == "" || len(record.Name) > 256 {
		fail(w, http.StatusBadRequest, "invalid WireGuard configuration name or ID")
		return
	}
	if err := domain.ValidateWireGuardClient(record.Tunnel); err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	owner := current(r).Account.ID
	kind := store.TenantKind(owner, wireGuardClientKind)
	expected, err := h.expectedRecord(r, kind, record.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	if err := h.s.CompareAndPutRecords([]store.RecordCompare{*expected}, []store.RecordWrite{{Kind: kind, ID: record.ID, Value: record}}); err != nil {
		storeError(w, err)
		return
	}
	raw, _ := json.Marshal(record)
	writeJSON(w, http.StatusOK, h.tenantRecordView(owner, wireGuardClientKind, raw, false))
}

func (h *server) downloadWireGuardClient(w http.ResponseWriter, r *http.Request) {
	owner := current(r).Account.ID
	id := chi.URLParam(r, "id")
	var record wireGuardClientRecord
	if err := h.s.TenantGet(owner, wireGuardClientKind, id, &record); err != nil {
		storeError(w, err)
		return
	}
	artifact, err := render.RenderWireGuardClient(record.Tunnel)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := h.s.Audit(owner, "tenant.secret-revealed", wireGuardClientKind+"/"+id); err != nil {
		fail(w, http.StatusServiceUnavailable, "required audit unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="wireguard.conf"`)
	_, _ = w.Write([]byte(artifact.Content))
}

func (h *server) removeWireGuardClient(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	kind := store.TenantKind(current(r).Account.ID, wireGuardClientKind)
	expected, err := h.expectedRecord(r, kind, id)
	if err != nil {
		storeError(w, err)
		return
	}
	if err := h.s.CompareSetsAndRemoveRecords([]store.RecordDelete{{Kind: kind, ID: id}}, []store.RecordCompare{*expected}, nil); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *server) importNativeWireGuard(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Content string `json:"content"`
		Format  string `json:"format"`
	}
	if !decode(w, r, &input) {
		return
	}
	var options domain.WireGuardOptions
	var err error
	switch input.Format {
	case "", "xray":
		options, err = importer.ParseXrayWireGuardSettings(input.Content)
	case "sing-box":
		options, err = importer.ParseSingBoxWireGuardEndpoint(input.Content)
	default:
		fail(w, http.StatusBadRequest, "invalid WireGuard import format")
		return
	}
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, options)
}
