package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"routeweaver/internal/domain"
	"routeweaver/internal/store"
)

const sharedResourceKind = "shared-rule-resources"

func (h *server) registerSharedResources(r chi.Router) {
	r.Get("/shared-resources", h.listSharedResources)
	r.Get("/shared-resources/{id}", h.getSharedResource)
	r.With(requireAdmin).Post("/admin/shared-resources", h.saveSharedResource)
	r.With(requireAdmin).Put("/admin/shared-resources/{id}", h.saveSharedResource)
	r.With(requireAdmin).Delete("/admin/shared-resources/{id}", h.deleteSharedResource)
}

func (h *server) listSharedResources(w http.ResponseWriter, r *http.Request) {
	all, err := h.s.List(sharedResourceKind)
	if err != nil {
		storeError(w, err)
		return
	}
	out := make([]domain.RuleResource, 0, len(all))
	for _, raw := range all {
		var item domain.RuleResource
		if json.Unmarshal(raw, &item) != nil {
			fail(w, 500, "cannot read shared rule resources")
			return
		}
		item.OwnerID = ""
		item.Visibility = "public"
		out = append(out, item)
	}
	writeJSON(w, 200, out)
}

func (h *server) getSharedResource(w http.ResponseWriter, r *http.Request) {
	var item domain.RuleResource
	if err := h.s.Get(sharedResourceKind, chi.URLParam(r, "id"), &item); err != nil {
		storeError(w, err)
		return
	}
	item.OwnerID = ""
	item.Visibility = "public"
	writeJSON(w, 200, item)
}

func (h *server) saveSharedResource(w http.ResponseWriter, r *http.Request) {
	var v domain.RuleResource
	if !decode(w, r, &v) {
		return
	}
	if paramID := chi.URLParam(r, "id"); paramID != "" {
		v.ID = paramID
	}
	v.OwnerID = ""
	if v.Visibility == "" {
		v.Visibility = "public"
	}
	if v.UpdatePolicy == "" {
		v.UpdatePolicy = "follow"
	}
	if v.IntervalSeconds <= 0 {
		v.IntervalSeconds = 86400
	}
	if v.HasAcceptedVersion() || v.HasLocation("local") || v.Visibility != "public" || v.UpdatePolicy == "pinned" {
		fail(w, 422, "platform shared rule resources must be public remote follow references")
		return
	}
	if err := domain.ValidateRuleResource(v); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if err := h.s.UpdateRecords(sharedResourceKind, v.ID, func(_ json.RawMessage) ([]store.RecordWrite, error) {
		return []store.RecordWrite{{Kind: sharedResourceKind, ID: v.ID, Value: v}}, nil
	}); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (h *server) deleteSharedResource(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var raw json.RawMessage
	if err := h.s.Get(sharedResourceKind, id, &raw); err != nil {
		storeError(w, err)
		return
	}
	if err := h.s.CompareSetsAndRemoveRecord(sharedResourceKind, id, []store.RecordCompare{{Kind: sharedResourceKind, ID: id, Expected: raw}}, nil); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": true, "id": id})
}
