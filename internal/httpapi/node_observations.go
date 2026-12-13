package httpapi

import (
	"context"
	"errors"
	"github.com/go-chi/chi/v5"
	"net/http"
	"routeweaver/internal/notifications"
	"routeweaver/internal/observability"
	"routeweaver/internal/store"
	"strings"
	"time"
)

func isNodeObservationValidationError(e error) bool {
	switch e.Error() {
	case "configuration revision exhausted",
		"current cycle, nonnegative used bytes and reconciliation reason required",
		"explicit billed interfaces required for a NIC baseline",
		"provider statement requires matching cycle, valid observed time, nonnegative used bytes and source reference",
		"positive allowance with explicit bytes, GB, TB, GiB or TiB unit required",
		"invalid node observer kind",
		"host agent observation does not select a core instance",
		"invalid observer instance",
		"at most 32 explicitly billed interfaces allowed",
		"select unique provider-facing billed interfaces, not loopback/container interfaces",
		"provider name required",
		"limited allowance requires explicit cycle identity/start/end within 366 days",
		"provider mode must be limited or unlimited",
		"unlimited allowance must not contain a numeric limit",
		"select an explicit notification source",
		"NIC estimate requires explicit billed interfaces",
		"select advisory or suspend-managed; automatic route or exit changes are unsupported",
		"managed suspension requires limited quota and an explicit usage source",
		"valid node scope, observer epochs and sequence required",
		"node observation time outside accepted window",
		"invalid or excessive node resource measurements",
		"invalid load measurement",
		"invalid or duplicate NIC measurement",
		"node observation digest mismatch",
		"node counter exceeds supported byte range":
		return true
	default:
		return false
	}
}

func nodeObservationError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, store.ErrNotFound):
		fail(w, 404, "node or observer instance not found")
	case errors.Is(e, observability.ErrScope):
		fail(w, 403, "only the designated enrolled instance may observe this node")
	case errors.Is(e, observability.ErrConflict):
		fail(w, 409, e.Error())
	case errors.Is(e, store.ErrConflict):
		fail(w, 409, "node observation conflict")
	case isNodeObservationValidationError(e):
		fail(w, 400, e.Error())
	default:
		fail(w, 500, "node observation operation failed")
	}
}
func (h *server) registerNodeObservationAgent(r chi.Router) {
	r.Post("/agent/instances/{instanceId}/node-observations", func(w http.ResponseWriter, r *http.Request) {
		enrollment, ok := h.agentIdentity(w, r)
		if !ok {
			return
		}
		var report observability.Report
		if !decode(w, r, &report) {
			return
		}
		if report.Scope != observability.Scope(enrollment.Scope) {
			fail(w, 403, "node observation enrollment scope mismatch")
			return
		}
		now := time.Now().UTC()
		if e := observability.ValidateReport(report, now); e != nil {
			fail(w, 400, e.Error())
			return
		}
		receipt, e := h.s.AcceptNodeObservation(report, now)
		if e != nil {
			nodeObservationError(w, e)
			return
		}
		writeJSON(w, 200, receipt)
	})
}

const nodeObservabilityPath = "/admin/nodes/{nodeId}/observability"

func (h *server) registerNodeObservationAdmin(r chi.Router) {
	const base = nodeObservabilityPath
	r.Get(base, func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "nodeId")
		state, e := h.s.NodeObservations(id)
		if e != nil {
			nodeObservationError(w, e)
			return
		}
		writeJSON(w, 200, observability.ViewOf(id, state, time.Now().UTC()))
	})
	r.Get(base+"/history", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		window := r.URL.Query().Get("window")
		if window == "" {
			window = "24h"
		}
		if window != "1h" && window != "24h" && window != "7d" {
			fail(w, 400, "invalid history window")
			return
		}
		view, err := h.s.NodeResourceHistory(ctx, chi.URLParam(r, "nodeId"), time.Now().UTC(), window)
		if errors.Is(err, store.ErrNotFound) {
			fail(w, 404, "node not found")
			return
		}
		if err != nil {
			fail(w, 503, "resource history unavailable; retry later")
			return
		}
		writeJSON(w, 200, view)
	})
	r.Put(base+"/config", func(w http.ResponseWriter, r *http.Request) {
		var in observability.Config
		if !decode(w, r, &in) {
			return
		}
		if e := observability.ValidateConfig(in); e != nil {
			fail(w, 400, e.Error())
			return
		}
		id := chi.URLParam(r, "nodeId")
		var state observability.State
		var e error
		for attempt := 0; attempt < 4; attempt++ {
			cur, readErr := h.s.NodeObservations(id)
			if readErr != nil {
				nodeObservationError(w, readErr)
				return
			}
			in.Revision = cur.Config.Revision
			state, e = h.s.ConfigureNodeObservations(id, in)
			if !errors.Is(e, observability.ErrConflict) && !errors.Is(e, store.ErrConflict) {
				break
			}
		}
		if e != nil {
			nodeObservationError(w, e)
			return
		}
		if e = h.s.Audit(current(r).Account.ID, "node-observer.configured", id); e != nil {
			fail(w, 500, "configuration saved; audit could not be recorded")
			return
		}
		writeJSON(w, 200, observability.ViewOf(id, state, time.Now().UTC()))
	})
	r.Post(base+"/baseline", func(w http.ResponseWriter, r *http.Request) {
		var in observability.BaselineInput
		if !decode(w, r, &in) {
			return
		}
		if strings.TrimSpace(in.CycleID) == "" || in.UsedBytes < 0 || strings.TrimSpace(in.Reason) == "" {
			fail(w, 400, "current cycle, nonnegative used bytes and reconciliation reason required")
			return
		}
		id := chi.URLParam(r, "nodeId")
		now := time.Now().UTC()
		state, e := h.s.ReconcileNodeProvider(id, in, current(r).Account.ID, now)
		if e != nil {
			nodeObservationError(w, e)
			return
		}
		writeJSON(w, 200, observability.ViewOf(id, state, now))
	})
	r.Post(base+"/provider-statement", func(w http.ResponseWriter, r *http.Request) {
		var in observability.StatementInput
		if !decode(w, r, &in) {
			return
		}
		id := chi.URLParam(r, "nodeId")
		now := time.Now().UTC()
		state, e := h.s.RecordNodeProviderStatement(id, in, current(r).Account.ID, now)
		if e != nil {
			nodeObservationError(w, e)
			return
		}
		writeJSON(w, 200, observability.ViewOf(id, state, now))
	})
}

// Only an explicit, complete and fresh configured provider source reaches the
// notification evaluator. User/route accounting and multipliers are never read.
func (h *server) evaluateProviderAllowances(now time.Time) error {
	return h.evaluateProviderAllowancesContext(context.Background(), now)
}
func (h *server) evaluateProviderAllowancesContext(ctx context.Context, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	inputs, e := h.s.NotificationProviderInputs(ctx)
	if e != nil {
		return e
	}
	for _, input := range inputs {
		if err := ctx.Err(); err != nil {
			return err
		}
		host, state := input.Host, input.State
		view := observability.ViewOf(host.ID, state, now)
		if !view.Provider.NotificationEligible {
			continue
		}
		c, p := state.Config.Provider, view.Provider
		snapshot := notifications.ProviderSnapshot{Source: p.Source, ID: host.ID, Name: c.Name, CycleID: c.CycleID, RemainingBytes: *p.RemainingBytes, TotalBytes: *p.TotalBytes, ExpiresAt: c.ExpiresAt, ObservedAt: *p.ObservedAt}
		if e = h.notificationService().EvaluateProviderContext(ctx, snapshot, now); e != nil {
			return e
		}
	}
	return nil
}
