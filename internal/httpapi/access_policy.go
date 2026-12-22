package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/go-chi/chi/v5"
	"io"
	"net/http"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
	"time"
)

func (h *server) registerAccessPolicyAdmin(r chi.Router) {
	r.Get("/access-policy/edit-context/service/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		context, err := h.s.ServicePolicyEditContext(chi.URLParam(r, "id"))
		if err != nil {
			writePolicyEditError(w, err, "service")
			return
		}
		writeJSON(w, 200, context)
	})
	r.Get("/access-policy/edit-context/group/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		context, err := h.s.GroupPolicyEditContext(chi.URLParam(r, "id"))
		if err != nil {
			writePolicyEditError(w, err, "group")
			return
		}
		writeJSON(w, 200, context)
	})
	r.Get("/access-policy/edit-context/entitlement/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		context, err := h.s.EntitlementPolicyEditContext(chi.URLParam(r, "id"), time.Now().UTC())
		if err != nil {
			writePolicyEditError(w, err, "entitlement")
			return
		}
		writeJSON(w, 200, context)
	})
	r.Get("/users/{id}/admission-status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		status, e := h.s.AdmissionStatus(chi.URLParam(r, "id"), time.Now().UTC())
		if e != nil {
			storeError(w, e)
			return
		}
		writeJSON(w, 200, status)
	})
	r.Get("/user-groups", func(w http.ResponseWriter, r *http.Request) { h.listGlobal(w, "user-groups") })
	r.Delete("/user-groups/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if !domain.ValidID(id) {
			fail(w, 400, "invalid user group id")
			return
		}
		var existing service.Group
		if err := h.s.Get("user-groups", id, &existing); err != nil {
			storeError(w, err)
			return
		}
		if err := h.s.Remove("user-groups", id); err != nil {
			storeError(w, err)
			return
		}
		_ = h.s.Audit(current(r).Account.ID, "user-group.deleted", id)
		writeJSON(w, 200, map[string]any{"deleted": true, "id": id})
	})
	r.Get("/users/{id}/effective-policy", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		policy, e := h.s.EffectivePolicy(chi.URLParam(r, "id"), time.Now().UTC())
		if e != nil {
			storeError(w, e)
			return
		}
		writeJSON(w, 200, policy)
	})
	r.Post("/access-policy/preview", func(w http.ResponseWriter, r *http.Request) {
		change, editEnvelope, ok := decodePolicyPreviewRequest(w, r)
		if !ok {
			return
		}
		now := time.Now().UTC()
		var result service.PolicyPreview
		var e error
		if editEnvelope {
			result, e = h.previewPolicyEditLWW(change, now)
		} else {
			result, e = h.s.PreviewPolicyChange(change, now)
		}
		if e != nil {
			writePolicyEditError(w, e, policyEditErrorKind(change))
			return
		}
		writeJSON(w, 200, result)
	})
	r.Post("/access-policy/apply", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Change   service.PolicyChange `json:"change"`
			Revision string               `json:"revision"`
		}
		if !decode(w, r, &in) {
			return
		}
		result, e := h.applyPolicyChangeLWW(in.Change, time.Now().UTC())
		if e != nil {
			storeError(w, e)
			return
		}
		target := ""
		if in.Change.Group != nil {
			target = "group:" + in.Change.Group.ID
		}
		if in.Change.Service != nil {
			target = "service:" + in.Change.Service.ID
		}
		if in.Change.Entitlement != nil {
			target = "user:" + in.Change.Entitlement.UserID
		}
		if e = h.s.Audit(current(r).Account.ID, "access-policy.applied", target); e != nil {
			fail(w, 500, "policy applied; audit could not be recorded")
			return
		}
		switch {
		case in.Change.Group != nil:
			h.ensureEntitledForwardingPathGrantsForUsers(current(r).Account.ID, in.Change.Group.MemberIDs)
		case in.Change.Entitlement != nil:
			h.ensureEntitledForwardingPathGrantsForUsers(current(r).Account.ID, []string{in.Change.Entitlement.UserID})
		case in.Change.Service != nil:
			h.ensureEntitledForwardingPathGrantsForUsers(current(r).Account.ID, nil)
		}
		writeJSON(w, 200, result)
	})
}

func policyEditErrorKind(change service.PolicyChange) string {
	if change.Group != nil {
		return "group"
	}
	if change.Entitlement != nil {
		return "entitlement"
	}
	return "service"
}

func (h *server) previewPolicyEditLWW(change service.PolicyChange, now time.Time) (service.PolicyPreview, error) {
	var lastErr error
	for range 3 {
		var ctx service.PolicyEditContext
		var err error
		switch {
		case change.Service != nil:
			ctx, err = h.s.ServicePolicyEditContext(change.Service.ID)
		case change.Group != nil:
			ctx, err = h.s.GroupPolicyEditContext(change.Group.ID)
		case change.Entitlement != nil:
			ctx, err = h.s.EntitlementPolicyEditContext(change.Entitlement.UserID, now)
		default:
			return h.s.PreviewPolicyChange(change, now)
		}
		if err != nil {
			return service.PolicyPreview{}, err
		}
		preview, err := h.s.PreviewPolicyEdit(change, ctx.Precondition, now)
		if err == nil {
			return preview, nil
		}
		if !errors.Is(err, store.ErrConflict) {
			return service.PolicyPreview{}, err
		}
		lastErr = err
	}
	return service.PolicyPreview{}, lastErr
}

func (h *server) applyPolicyChangeLWW(change service.PolicyChange, now time.Time) (service.PolicyPreview, error) {
	var lastErr error
	for range 3 {
		preview, err := h.s.PreviewPolicyChange(change, now)
		if err != nil {
			return service.PolicyPreview{}, err
		}
		result, err := h.s.ApplyPolicyChange(change, preview.Revision, now)
		if err == nil {
			return result, nil
		}
		if !errors.Is(err, store.ErrConflict) {
			return service.PolicyPreview{}, err
		}
		lastErr = err
	}
	return service.PolicyPreview{}, lastErr
}

func writePolicyEditError(w http.ResponseWriter, err error, kind string) {
	object := "方案"
	if kind == "group" {
		object = "用户组"
	} else if kind == "entitlement" {
		object = "个人授权"
	}
	switch {
	case errors.Is(err, store.ErrPolicyEditUnsupportedRecord):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"code": "POLICY_EDIT_UNSUPPORTED_RECORD", "detail": "已保存的" + object + "包含当前编辑器不支持的字段或格式，无法安全编辑。"})
	default:
		storeError(w, err)
	}
}

func decodePolicyValue(raw json.RawMessage, value any) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(value) != nil {
		return false
	}
	var extra any
	return decoder.Decode(&extra) == io.EOF
}

func decodePolicyPreviewRequest(w http.ResponseWriter, r *http.Request) (service.PolicyChange, bool, bool) {
	var change service.PolicyChange
	var raw json.RawMessage
	if !decode(w, r, &raw) {
		return change, false, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		fail(w, 400, "invalid policy preview request")
		return change, false, false
	}
	_, hasChange := fields["change"]
	_, hasPrecondition := fields["precondition"]
	if hasChange || hasPrecondition {
		for key := range fields {
			if key != "change" && key != "precondition" {
				fail(w, 400, "guarded and replacement policy shapes cannot be mixed")
				return change, true, false
			}
		}
		if !hasChange || bytes.Equal(bytes.TrimSpace(fields["change"]), []byte("null")) || !decodePolicyValue(fields["change"], &change) {
			fail(w, 400, "invalid guarded policy change")
			return change, true, false
		}
		return change, true, true
	}
	if !decodePolicyValue(raw, &change) {
		fail(w, 400, "invalid policy replacement")
		return change, false, false
	}
	return change, false, true
}
