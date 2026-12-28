package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"routeweaver/internal/auth"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/store"
)

type Enrollment struct {
	HostEnrollmentEpoch string                `json:"hostEnrollmentEpoch,omitempty"`
	Scope               controlprotocol.Scope `json:"scope"`
	TokenDigest         string                `json:"tokenDigest"`
	ExpiresAt           time.Time             `json:"expiresAt"`
	Revoked             bool                  `json:"revoked"`
}

func (h *server) agentIdentity(w http.ResponseWriter, r *http.Request) (Enrollment, bool) {
	var e Enrollment
	bearer := r.Header.Get("Authorization")
	if !strings.HasPrefix(bearer, "Bearer ") {
		fail(w, 401, "agent authentication required")
		return e, false
	}
	digest := auth.Digest(strings.TrimPrefix(bearer, "Bearer "))
	if err := h.s.Get("agent-enrollments", digest, &e); err != nil || e.Revoked || !time.Now().Before(e.ExpiresAt) || e.TokenDigest != digest || e.Scope.InstanceID != chi.URLParam(r, "instanceId") || e.Scope.NodeID != r.Header.Get("X-RouteWeaver-Node") || e.Scope.EnrollmentEpoch != r.Header.Get("X-RouteWeaver-Enrollment") {
		fail(w, 401, "agent scope invalid or expired")
		return e, false
	}
	if e.HostEnrollmentEpoch != "" {
		parent, err := h.readHostEnrollment(e.Scope.NodeID)
		if err != nil || parent.Revoked || parent.EnrollmentEpoch != e.HostEnrollmentEpoch || !time.Now().Before(parent.ExpiresAt) {
			fail(w, 401, "host agent enrollment superseded")
			return e, false
		}
	}
	var registered domain.CoreInstance
	if h.s.Get("core-instances", e.Scope.InstanceID, &registered) != nil || registered.HostID != e.Scope.NodeID {
		fail(w, 401, "core no longer belongs to enrolled host")
		return e, false
	}
	var latest Enrollment
	if err := h.s.Get("instance-enrollments", e.Scope.InstanceID, &latest); err != nil || latest.Scope != e.Scope || latest.Revoked || latest.TokenDigest != digest {
		fail(w, 401, "agent enrollment superseded")
		return e, false
	}
	return e, true
}
func (h *server) registerAgent(r chi.Router) {
	h.sweepConformantSupersededBudgets(time.Now().UTC())
	h.registerHostAgent(r)
	h.registerDiagnosticAgent(r)
	h.registerCoreDiagnosticAgent(r)
	h.registerRawCoreLogAgent(r)
	h.registerNodeObservationAgent(r)
	h.registerAdmissionAgent(r)
	h.registerServiceHeartbeat(r)
	r.Get("/agent/instances/{instanceId}/desired", func(w http.ResponseWriter, r *http.Request) {
		enrollment, ok := h.agentIdentity(w, r)
		if !ok {
			return
		}
		after, e := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
		if r.URL.Query().Get("after") == "" {
			after = 0
			e = nil
		}
		if e != nil {
			fail(w, 400, "invalid generation")
			return
		}
		var waitDur time.Duration
		if waitStr := r.URL.Query().Get("wait"); waitStr != "" {
			if d, err := time.ParseDuration(waitStr); err == nil && d > 0 {
				if d > 25*time.Second {
					d = 25 * time.Second
				}
				waitDur = d
			}
		}
		seq := h.wakeup.desiredVersion(enrollment.Scope.InstanceID)
		var v controlprotocol.Desired
		if e := h.s.Get("agent-desired", enrollment.Scope.InstanceID, &v); e == nil {
			if v.Scope != enrollment.Scope {
				fail(w, 409, "desired state belongs to another enrollment")
				return
			}
			if v.Generation > after {
				writeJSON(w, 200, v)
				return
			}
		} else if e != store.ErrNotFound {
			fail(w, 500, "cannot read desired state")
			return
		}
		if waitDur > 0 {
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(waitDur + 15*time.Second))
			deadline := time.Now().Add(waitDur)
			for {
				remaining := time.Until(deadline)
				if remaining <= 0 {
					break
				}
				if !h.wakeup.waitDesiredSince(r.Context(), enrollment.Scope.InstanceID, seq, remaining) {
					break
				}
				seq = h.wakeup.desiredVersion(enrollment.Scope.InstanceID)
				if e := h.s.Get("agent-desired", enrollment.Scope.InstanceID, &v); e == nil && v.Scope == enrollment.Scope && v.Generation > after {
					writeJSON(w, 200, v)
					return
				}
			}
		}
		w.WriteHeader(204)
	})
	r.Post("/agent/instances/{instanceId}/observations", func(w http.ResponseWriter, r *http.Request) {
		enrollment, ok := h.agentIdentity(w, r)
		if !ok {
			return
		}
		var state controlprotocol.State
		if !decode(w, r, &state) {
			return
		}
		if len(state.ErrorDetail) > 2048 {
			state.ErrorDetail = strings.TrimSpace(state.ErrorDetail[len(state.ErrorDetail)-2048:])
		}
		if state.Desired == nil || state.Desired.Scope != enrollment.Scope || state.Observed != nil && state.Observed.Scope != enrollment.Scope || state.LastKnownValid != nil && state.LastKnownValid.Scope != enrollment.Scope {
			fail(w, 403, "observation scope mismatch")
			return
		}
		var desired controlprotocol.Desired
		if e := h.s.Get("agent-desired", enrollment.Scope.InstanceID, &desired); e != nil {
			fail(w, 409, "no accepted desired state")
			return
		}
		if *state.Desired != desired.Identity() {
			fail(w, 409, "observation does not match current desired generation")
			return
		}
		if state.Phase == controlprotocol.ObservedConformant && (state.Observed == nil || !state.Observed.Known || state.Observed.Identity != desired.Identity()) {
			fail(w, 400, "conformant phase requires matching observation")
			return
		}
		if e := h.recordAgentObservation(desired, enrollment, state); e != nil {
			if errors.Is(e, store.ErrConflict) {
				fail(w, 409, "observation is stale or conflicts with current state")
				return
			}
			fail(w, 500, "cannot persist observation")
			return
		}
		w.WriteHeader(204)
	})
	r.Post("/agent/instances/{instanceId}/meter-batches", func(w http.ResponseWriter, r *http.Request) {
		enrollment, ok := h.agentIdentity(w, r)
		if !ok {
			return
		}
		var batch controlprotocol.MeterBatch
		if !decode(w, r, &batch) {
			return
		}
		if batch.Scope != enrollment.Scope || batch.Sequence == 0 || batch.StreamEpoch == store.SingBoxNativeCounterStream || batch.StreamEpoch == store.XrayNativeCounterStream || (len(batch.Samples) == 0 && batch.TerminalEvidence == nil) || len(batch.Samples) > 1000 || len(batch.StreamEpoch) > 128 || strings.ContainsAny(batch.StreamEpoch, ":/\\") || batch.StreamEpoch == "" {
			fail(w, 400, "invalid meter envelope")
			return
		}
		digest := batch.Digest
		batch.Digest = ""
		raw, _ := json.Marshal(batch)
		sum := sha256.Sum256(raw)
		batch.Digest = digest
		if digest != hex.EncodeToString(sum[:]) {
			fail(w, 400, "meter digest mismatch")
			return
		}
		counterBatch := store.CounterBatch{InstanceID: batch.Scope.InstanceID, EnrollmentEpoch: batch.Scope.EnrollmentEpoch, StreamEpoch: batch.StreamEpoch, Sequence: batch.Sequence, Digest: batch.Digest, TerminalEvidence: batch.TerminalEvidence}
		for _, sample := range batch.Samples {
			counterBatch.Samples = append(counterBatch.Samples, store.CounterSample{LedgerMode: sample.LedgerMode, SampleID: sample.SampleID, CounterEpoch: sample.CounterEpoch, SubjectID: sample.SubjectID, RouteID: sample.RouteID, PolicyRevision: sample.PolicyRevision, CycleID: sample.CycleID, MeasurementLayer: sample.MeasurementLayer, CumulativeBytes: sample.CumulativeBytes, UploadBytes: sample.UploadBytes, DownloadBytes: sample.DownloadBytes, DirectionsKnown: sample.DirectionsKnown, ObservedAt: sample.ObservedAt})
		}
		if e := h.s.AcceptCounterBatch(counterBatch, batch); e != nil {
			if isCounterBatchConflict(e) {
				fail(w, 409, e.Error())
				return
			}
			fail(w, http.StatusInternalServerError, "cannot record usage batch")
			return
		}
		receipt := controlprotocol.MeterReceipt{StreamEpoch: batch.StreamEpoch, Sequence: batch.Sequence, Digest: batch.Digest}
		if batch.TerminalEvidence != nil {
			receipt.CustodyVersion = 1
			receipt.TerminalEvidenceDigest = batch.TerminalEvidence.Digest
		}
		writeJSON(w, 200, receipt)
	})
}

const agentInstanceStatePath = "/agent/instances/{instanceId}/state"

type agentInstanceStateView struct {
	InstanceID            string                      `json:"instanceId"`
	Phase                 string                      `json:"phase"`
	Accounting            string                      `json:"accounting"`
	Desired               *controlprotocol.Identity   `json:"desired,omitempty"`
	State                 *controlprotocol.State      `json:"state,omitempty"`
	ServiceIntent         *serviceIntentStatusView    `json:"serviceIntent,omitempty"`
	MaterializedListeners []compiledListenerDebugView `json:"materializedListeners,omitempty"`
	MaterializedOutbounds []materializedOutboundView  `json:"materializedOutbounds,omitempty"`
}

func (h *server) registerAgentAdmin(r chi.Router) {
	h.registerHostAgentAdmin(r)
	h.registerDiagnosticAdmin(r)
	h.registerAdmissionAdmin(r)
	r.Get("/agent/instances/{instanceId}/meter-terminal-evidence/receipts", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		page, err := h.s.DiscoverMeterTerminalEvidence(r.Context(), chi.URLParam(r, "instanceId"), q.Get("enrollmentEpoch"), q.Get("cursor"))
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, page)
	})
	r.Get("/agent/instances/{instanceId}/meter-terminal-evidence", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		sequence, err := strconv.ParseUint(q.Get("sequence"), 10, 64)
		if err != nil {
			fail(w, 400, "invalid terminal evidence sequence")
			return
		}
		evidence, err := h.s.MeterTerminalEvidence(chi.URLParam(r, "instanceId"), q.Get("enrollmentEpoch"), q.Get("streamEpoch"), sequence)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, evidence)
	})
	r.Post("/agent/instances/{instanceId}/meter-bindings", func(w http.ResponseWriter, r *http.Request) {
		var binding store.MeterBinding
		if !decode(w, r, &binding) {
			return
		}
		binding.InstanceID = chi.URLParam(r, "instanceId")
		var instance domain.CoreInstance
		if e := h.s.Get("core-instances", binding.InstanceID, &instance); e != nil {
			storeError(w, e)
			return
		}
		if e := h.s.SetMeterBinding(binding); e != nil {
			storeError(w, e)
			return
		}
		writeJSON(w, 201, binding)
	})

	r.Post("/agent/enrollments", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			NodeID     string    `json:"nodeId"`
			InstanceID string    `json:"instanceId"`
			ExpiresAt  time.Time `json:"expiresAt"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !domain.ValidID(in.NodeID) || !domain.ValidID(in.InstanceID) || !in.ExpiresAt.After(time.Now()) || in.ExpiresAt.After(time.Now().Add(365*24*time.Hour)) {
			fail(w, 400, "valid scope and expiry within one year required")
			return
		}
		if parent, err := h.readHostEnrollment(in.NodeID); err == nil && parent.NodeID != "" {
			fail(w, 409, "agent belongs to this host; renew its host enrollment instead")
			return
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			storeError(w, err)
			return
		}
		var instRaw json.RawMessage
		if e := h.s.Get("core-instances", in.InstanceID, &instRaw); e != nil {
			if errors.Is(e, store.ErrNotFound) {
				fail(w, 400, "instance does not belong to this host")
				return
			}
			storeError(w, e)
			return
		}
		var instance domain.CoreInstance
		if e := json.Unmarshal(instRaw, &instance); e != nil {
			storeError(w, e)
			return
		}
		if instance.HostID != in.NodeID {
			fail(w, 400, "instance does not belong to this host")
			return
		}
		var prevEnrollRaw json.RawMessage
		var prevEnrollExpected any
		var previous Enrollment
		hasPrevious := false
		if e := h.s.Get("instance-enrollments", in.InstanceID, &prevEnrollRaw); e == nil {
			prevEnrollExpected = prevEnrollRaw
			if e := json.Unmarshal(prevEnrollRaw, &previous); e != nil {
				storeError(w, e)
				return
			}
			hasPrevious = true
		} else if !errors.Is(e, store.ErrNotFound) {
			storeError(w, e)
			return
		}
		token, e := auth.Token()
		if e != nil {
			fail(w, 500, "cannot create enrollment")
			return
		}
		epoch, e := auth.Token()
		if e != nil {
			fail(w, 500, "cannot create enrollment")
			return
		}
		v := Enrollment{Scope: controlprotocol.Scope{NodeID: in.NodeID, InstanceID: in.InstanceID, EnrollmentEpoch: "enr_" + epoch}, TokenDigest: auth.Digest(token), ExpiresAt: in.ExpiresAt}
		compares := []store.RecordCompare{
			{Kind: "host-enrollments", ID: in.NodeID, Expected: nil},
			{Kind: "core-instances", ID: in.InstanceID, Expected: instRaw},
			{Kind: "instance-enrollments", ID: in.InstanceID, Expected: prevEnrollExpected},
		}
		writes := []store.RecordWrite{}
		if hasPrevious {
			previous.Revoked = true
			writes = append(writes, store.RecordWrite{Kind: "agent-enrollments", ID: previous.TokenDigest, Value: previous})
		}
		writes = append(writes,
			store.RecordWrite{Kind: "agent-enrollments", ID: v.TokenDigest, Value: v},
			store.RecordWrite{Kind: "instance-enrollments", ID: in.InstanceID, Value: v},
		)
		if e = h.s.CompareAndPutRecords(compares, writes); e != nil {
			storeError(w, e)
			return
		}
		writeJSON(w, 201, map[string]any{"scope": v.Scope, "token": token, "expiresAt": v.ExpiresAt})
	})
	r.Get(agentInstanceStatePath, func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "instanceId")
		var desired controlprotocol.Desired
		var state controlprotocol.State
		de := h.s.Get("agent-desired", id, &desired)
		se := h.s.Get("agent-observations", id, &state)
		if de != nil && !errors.Is(de, store.ErrNotFound) {
			fail(w, http.StatusInternalServerError, "无法读取核心的下发记录")
			return
		}
		if se != nil && !errors.Is(se, store.ErrNotFound) {
			fail(w, http.StatusInternalServerError, "无法读取 Agent 的核心状态上报")
			return
		}
		out := agentInstanceStateView{InstanceID: id, Phase: "unregistered", Accounting: "verified-bindings-required; accepted-batches-accounted-atomically"}
		if de == nil {
			identity := desired.Identity()
			out.Desired = &identity
			out.Phase = "queued"
		}
		if se == nil {
			out.State = &state
			if de == nil && state.Desired != nil && *state.Desired == desired.Identity() {
				out.Phase = state.Phase
			} else {
				out.Phase = "pending-new-generation"
			}
		}
		if view, e := h.serviceIntentView(id, desired.Identity()); e == nil && view != nil {
			out.ServiceIntent = view
		} else if e != nil {
			storeError(w, e)
			return
		}
		compiled, err := h.compileInstanceDeployment(id)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				storeError(w, err)
				return
			}
		} else {
			listeners, outbounds, _ := buildMaterializedInstanceViews(compiled)
			out.MaterializedListeners = listeners
			out.MaterializedOutbounds = outbounds
		}
		writeJSON(w, 200, out)
	})
}

func isCounterBatchConflict(err error) bool {
	if errors.Is(err, store.ErrConflict) {
		return true
	}
	msg := err.Error()
	for _, known := range []string{
		"invalid counter batch",
		"conflicting meter replay",
		"terminal replay differs",
		"meter sequence gap",
		"invalid counter sample",
		"duplicate sample id",
		"verified meter binding required",
		"directional counters",
		"directional byte values",
		"directional counter decreased",
		"sing-box native counter",
		"Xray native counter",
		"meter ledger mode differs",
		"counter decreased",
		"counter delta exceeds",
		"counter observation order",
		"conflicting native cycle binding",
		"bound immutable rate revision is missing",
		"terminal evidence",
		"terminal custody",
		"terminal observation time",
		"verified terminal meter binding",
		"terminal account or ledger",
		"terminal counters require",
		"terminal counter differs",
	} {
		if strings.Contains(msg, known) {
			return true
		}
	}
	return false
}
