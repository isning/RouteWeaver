package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"routeweaver/internal/auth"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
	"time"
)

func (h *server) saveInventory(w http.ResponseWriter, r *http.Request, kind string) {
	var value any
	var id string
	switch kind {
	case "hosts":
		var v domain.Host
		if !decode(w, r, &v) {
			return
		}
		if e := validateHostLabels(v); e != nil {
			fail(w, 400, e.Error())
			return
		}
		if v.Name == "" || v.Address == "" {
			fail(w, 400, "host name and address required")
			return
		}
		id = v.ID
		value = v
	case "core-instances":
		var v domain.CoreInstance
		if !decode(w, r, &v) {
			return
		}
		var host domain.Host
		if e := h.s.Get("hosts", v.HostID, &host); e != nil {
			fail(w, 400, "host does not exist")
			return
		}
		if !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/-]{0,127}$`).MatchString(v.AdapterID) || v.Version == "" {
			fail(w, 400, "valid adapter identity and version required; publication checks registry capability")
			return
		}
		if r.Method == http.MethodPut {
			var existing domain.CoreInstance
			if e := h.s.Get("core-instances", v.ID, &existing); e == nil {
				if v.NativeOverride != nil && v.NativeOverride.Redacted && v.NativeOverride.Content == "" && existing.NativeOverride != nil {
					preserved := *v.NativeOverride
					preserved.Content = existing.NativeOverride.Content
					preserved.Redacted = false
					v.NativeOverride = &preserved
				}
			}
		}
		if err := normalizeAndValidateCoreDirectPolicy(&v); err != nil {
			fail(w, 422, err.Error())
			return
		}
		if err := render.ValidateCoreSettings(v); err != nil {
			fail(w, 422, err.Error())
			return
		}
		id = v.ID
		value = v
	case "managed-endpoints":
		var v domain.ManagedEndpoint
		if !decode(w, r, &v) {
			return
		}
		var instance domain.CoreInstance
		if e := h.s.Get("core-instances", v.InstanceID, &instance); e != nil {
			fail(w, 400, "core instance does not exist")
			return
		}
		if v.Name == "" {
			fail(w, 400, "endpoint name required")
			return
		}
		if e := domain.ValidateManagedEndpoint(v); e != nil {
			fail(w, 400, e.Error())
			return
		}
		if e := validateProtocolEndpointTarget(v, instance); e != nil {
			fail(w, 400, e.Error())
			return
		}
		if e := render.ValidateListenerNetworkOptions(v, instance); e != nil {
			fail(w, http.StatusUnprocessableEntity, e.Error())
			return
		}
		if e := render.ValidateEndpointReality(v, instance); e != nil {
			fail(w, http.StatusUnprocessableEntity, e.Error())
			return
		}
		if v.CertificateID != "" {
			ir := domain.ServerDeploymentIR{Programs: []domain.ServerProgram{{Listener: v}}}
			ok, err := h.useEndpointSecurity(&ir, nil)
			if err != nil {
				storeError(w, err)
				return
			}
			if !ok {
				fail(w, http.StatusUnprocessableEntity, "所选平台证书不可用，请重新选择")
				return
			}
		}
		id = v.ID
		value = v
	case "links":
		var v domain.Link
		if !decode(w, r, &v) {
			return
		}
		if v.From == v.To {
			fail(w, 400, "link cannot loop to itself")
			return
		}
		for _, id := range []string{v.From, v.To} {
			var endpoint domain.ManagedEndpoint
			if e := h.s.Get("managed-endpoints", id, &endpoint); e != nil {
				fail(w, 400, "link endpoint missing")
				return
			}
		}
		id = v.ID
		value = v
	}
	if !domain.ValidID(id) || !pathMatches(r, id) {
		fail(w, 400, "valid stable id required")
		return
	}
	auditCompare, auditWrite, err := newAuditWrite(current(r).Account.ID, "inventory.saved", kind+"/"+id)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "required audit unavailable")
		return
	}
	var saveErr error
	if kind == "core-instances" {
		saveErr = h.saveHostCore(value.(domain.CoreInstance), auditCompare, auditWrite)
	} else if kind == "managed-endpoints" {
		saveErr = h.saveReviewedEndpoint(r, value.(domain.ManagedEndpoint), auditCompare, auditWrite)
	} else {
		saveErr = h.s.CompareAndPutRecords([]store.RecordCompare{auditCompare}, []store.RecordWrite{{Kind: kind, ID: id, Value: value}, auditWrite})
	}
	if e := saveErr; e != nil {
		if kind == "managed-endpoints" && r.Method == http.MethodPut && errors.Is(e, store.ErrConflict) {
			fail(w, http.StatusConflict, "端点或引用已变化，请重新检查影响后再保存。当前输入仍保留。")
			return
		}
		storeError(w, e)
		return
	}
	if kind == "managed-endpoints" {
		raw, _ := json.Marshal(value)
		value = h.revisionView(kind, id, raw, false)
	} else if kind == "core-instances" {
		value = redactCoreInstanceView(value.(domain.CoreInstance))
	}
	writeJSON(w, 200, value)
}

// A scoped recovery identity is emitted only by the existing administrator routes.
// Never attach inventory records or underlying store errors to this response.
type serverInventoryMismatch struct{ kind, id string }

func (e *serverInventoryMismatch) Error() string {
	if e.kind == "instance" {
		return "program instance must match registered inventory"
	}
	return "program listener must match registered endpoint inventory"
}
func writeServerInventoryError(w http.ResponseWriter, err error) {
	var mismatch *serverInventoryMismatch
	if !errors.As(err, &mismatch) {
		fail(w, 422, "server inventory does not match saved intent")
		return
	}
	body := map[string]any{"detail": mismatch.Error(), "code": "SERVER_INVENTORY_MISMATCH"}
	if domain.ValidID(mismatch.id) {
		switch mismatch.kind {
		case "instance":
			body["code"] = "SERVER_INSTANCE_CHANGED"
			body["instanceId"] = mismatch.id
		case "listener":
			body["code"] = "SERVER_LISTENER_CHANGED"
			body["endpointId"] = mismatch.id
		}
	}
	writeJSON(w, 422, body)
}

func (h *server) verifyServerInventory(ir domain.ServerDeploymentIR) error {
	for _, p := range ir.Programs {
		var instance domain.CoreInstance
		if e := h.s.Get("core-instances", p.Instance.ID, &instance); e != nil && e != store.ErrNotFound {
			return e
		} else if e == store.ErrNotFound || instance.ID != p.Instance.ID {
			return &serverInventoryMismatch{kind: "instance"}
		}
		if !reflect.DeepEqual(instance, p.Instance) {
			return &serverInventoryMismatch{kind: "instance", id: instance.ID}
		}
		var listener domain.ManagedEndpoint
		if e := h.s.Get("managed-endpoints", p.Listener.ID, &listener); e != nil && e != store.ErrNotFound {
			return e
		} else if e == store.ErrNotFound || listener.ID != p.Listener.ID {
			return &serverInventoryMismatch{kind: "listener"}
		}
		if !reflect.DeepEqual(listener, p.Listener) {
			return &serverInventoryMismatch{kind: "listener", id: listener.ID}
		}
	}
	return nil
}

func newAuditWrite(actor, action, target string) (store.RecordCompare, store.RecordWrite, error) {
	id, err := auth.Token()
	if err != nil {
		return store.RecordCompare{}, store.RecordWrite{}, err
	}
	ev := store.AuditEvent{
		ID:       id,
		ActorID:  actor,
		Action:   action,
		TargetID: target,
		At:       time.Now().UTC(),
	}
	return store.RecordCompare{Kind: "audit", ID: id, Expected: nil}, store.RecordWrite{Kind: "audit", ID: id, Value: ev}, nil
}
