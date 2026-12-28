package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"testing"
	"time"
)

func TestPruneOperationalHistoryPreservesActiveAndTerminalEvidence(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	s, err := Open(filepath.Join(t.TempDir(), "retention.db"), key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-48 * time.Hour)
	recentTime := now.Add(-2 * time.Hour)

	if err := s.Put("entry-admission-leases", "lease-old", map[string]any{"id": "lease-old", "expiresAt": oldTime}); err != nil {
		t.Fatalf("put old lease: %v", err)
	}
	if err := s.Put("entry-admission-leases", "budget-open-old", map[string]any{"id": "budget-open-old", "expiresAt": oldTime}); err != nil {
		t.Fatalf("put open-budget lease: %v", err)
	}
	if err := s.Put("entry-admission-leases", "lease-recent", map[string]any{"id": "lease-recent", "expiresAt": recentTime}); err != nil {
		t.Fatalf("put recent lease: %v", err)
	}
	if err := s.Put("admission-budgets", "budget-closed-old", map[string]any{"leaseId": "budget-closed-old", "closed": true, "expiresAt": oldTime}); err != nil {
		t.Fatalf("put closed old budget: %v", err)
	}
	if err := s.Put("admission-budgets", "budget-open-old", map[string]any{"leaseId": "budget-open-old", "closed": false, "expiresAt": oldTime}); err != nil {
		t.Fatalf("put open old budget: %v", err)
	}
	if err := s.Put("meter-inbox", "inst:enr:s:1", map[string]any{
		"samples": []map[string]any{{"observedAt": oldTime}},
	}); err != nil {
		t.Fatalf("put old inbox: %v", err)
	}
	if err := s.Put("meter-inbox", "inst:enr:s:2", map[string]any{
		"terminalEvidence": map[string]any{"instanceId": "inst"},
		"samples":          []map[string]any{},
	}); err != nil {
		t.Fatalf("put terminal inbox: %v", err)
	}
	if err := s.Put("meter-inbox", "inst:enr:s:3", map[string]any{
		"samples": []map[string]any{{"observedAt": recentTime}},
	}); err != nil {
		t.Fatalf("put recent inbox: %v", err)
	}

	stats, err := s.PruneOperationalHistory(context.Background(), now, 24*time.Hour, 2)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if stats.LeasesDeleted != 1 || stats.BudgetsDeleted != 1 || stats.InboxDeleted != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	var out map[string]any
	if err := s.Get("entry-admission-leases", "lease-old", &out); err != ErrNotFound {
		t.Fatalf("expected lease-old deleted, got %v", err)
	}
	if err := s.Get("entry-admission-leases", "lease-recent", &out); err != nil {
		t.Fatalf("expected lease-recent preserved, got %v", err)
	}
	if err := s.Get("entry-admission-leases", "budget-open-old", &out); err != nil {
		t.Fatalf("expected lease for open budget preserved, got %v", err)
	}
	if err := s.Get("admission-budgets", "budget-open-old", &out); err != nil {
		t.Fatalf("expected open budget preserved, got %v", err)
	}
	if err := s.Get("meter-inbox", "inst:enr:s:2", &out); err != nil {
		t.Fatalf("expected terminal evidence preserved, got %v", err)
	}
	if err := s.Get("meter-inbox", "inst:enr:s:3", &out); err != nil {
		t.Fatalf("expected recent inbox preserved, got %v", err)
	}
}

func TestOrphanSupersededBudgetsAndPurgedAccountMetersDoNotDeadlock(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 7)
	}
	s, err := Open(filepath.Join(t.TempDir(), "recovery.db"), key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()

	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	if err := s.PutUser(domain.User{ID: "admin", Name: "Admin", Enabled: true}); err != nil {
		t.Fatalf("put user: %v", err)
	}

	// 1. Orphan expired unclosed admission-budget (lease record absent) closes once all desired instances activated later.
	orphan := admissionBudget{
		LeaseID:        "orphan-lease-1",
		AccountID:      "admin",
		RouteID:        "pub-us-hy2",
		GrantedRaw:     1048576,
		SettledRaw:     4096,
		Finite:         false,
		Closed:         false,
		IssuedAt:       now.Add(-48 * time.Hour),
		ExpiresAt:      now.Add(-47 * time.Hour),
		LastSettlement: now.Add(-48 * time.Hour),
	}
	if err := s.Put("admission-budgets", orphan.LeaseID, orphan); err != nil {
		t.Fatalf("put orphan budget: %v", err)
	}
	if hold, err := s.HasUnresolvedBudgetHold("admin", now); err != nil || !hold {
		t.Fatalf("expected unresolved hold before sweep, got hold=%v err=%v", hold, err)
	}
	if err := s.Put("agent-desired", "core-us-1", map[string]any{"instanceId": "core-us-1", "operationId": "op-us-new"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("agent-operation-received", "op-us-new", now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseSupersededInstanceBudgets("core-us-1", now.Add(-time.Hour), now); err != nil {
		t.Fatalf("CloseSupersededInstanceBudgets: %v", err)
	}
	if hold, err := s.HasUnresolvedBudgetHold("admin", now); err != nil || hold {
		t.Fatalf("expected orphan budget finalized and hold cleared, got hold=%v err=%v", hold, err)
	}

	// 2. ResolveAdmissionAnomaly removes both anomaly and paired accounting hold.
	anomID := "admission:test-anom-1"
	if err := s.Put("admission-anomalies", anomID, AdmissionAnomaly{
		ID:      anomID,
		Scope:   AdmissionScope{NodeID: "host-us-1", InstanceID: "core-us-1", EnrollmentEpoch: "enr-1"},
		Binding: EntryAdmissionBinding{UserID: "admin", InstanceID: "core-us-1"},
		LeaseID: "lease-x",
		Reason:  "conflict",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("accounting-holds", "admin:"+anomID, AccountingHold{UserID: "admin", ReceiptID: anomID, Reason: "conflict", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if hold, err := s.HasAccountingHold("admin"); err != nil || !hold {
		t.Fatalf("expected accounting hold active, got %v %v", hold, err)
	}
	if err := s.ResolveAdmissionAnomaly("core-us-1", anomID, "admin", "cleared false-positive retry split", now); err != nil {
		t.Fatalf("ResolveAdmissionAnomaly: %v", err)
	}
	if hold, err := s.HasAccountingHold("admin"); err != nil || hold {
		t.Fatalf("expected accounting hold cleared, got %v %v", hold, err)
	}

	// 3. Purged-account samples and 0-byte instdeploy_* terminal counters do not block live accounts in admission-budget mode.
	liveBinding := MeterBinding{
		ID:               "sub_live",
		InstanceID:       "core-us-1",
		SubjectID:        "sub_live",
		UserID:           "admin",
		RouteID:          "pub-us-hy2",
		PolicyRevision:   "pathpol_1",
		CycleID:          "cycle_1",
		MeasurementLayer: entrypolicy.MeasurementLayer,
		LedgerMode:       "admission-budget",
	}
	if err := s.SetMeterBinding(liveBinding); err != nil {
		t.Fatalf("SetMeterBinding: %v", err)
	}
	t0 := now.Add(-10 * time.Minute)
	t1 := now.Add(-9 * time.Minute)
	sampleBatch := CounterBatch{
		InstanceID:      "core-us-1",
		EnrollmentEpoch: "enr_1",
		StreamEpoch:     "host-meter-v1",
		Sequence:        1,
		Digest:          "d1",
		Samples: []CounterSample{
			{
				LedgerMode:       "admission-budget",
				SampleID:         "s_purged",
				CounterEpoch:     "ep1-purged",
				SubjectID:        "sub_purged",
				RouteID:          "pub-us-hy2",
				PolicyRevision:   "instdeploy_core-us-1",
				CycleID:          "uncycled",
				MeasurementLayer: entrypolicy.MeasurementLayer,
				CumulativeBytes:  0,
				DirectionsKnown:  true,
				ObservedAt:       t0,
			},
			{
				LedgerMode:       "admission-budget",
				SampleID:         "s_live",
				CounterEpoch:     "ep1-live",
				SubjectID:        "sub_live",
				RouteID:          "pub-us-hy2",
				PolicyRevision:   "pathpol_1",
				CycleID:          "cycle_1",
				MeasurementLayer: entrypolicy.MeasurementLayer,
				CumulativeBytes:  512,
				UploadBytes:      128,
				DownloadBytes:    384,
				DirectionsKnown:  true,
				ObservedAt:       t1,
			},
		},
	}
	if err := s.AcceptCounterBatch(sampleBatch, sampleBatch); err != nil {
		t.Fatalf("AcceptCounterBatch with purged admission-budget sample failed: %v", err)
	}

	baseSnap := entrypolicy.Snapshot{
		LedgerMode:     "admission-budget",
		ObservedAt:     t0,
		AdapterID:      "routeweaver/managed-sing-box",
		RuntimeVersion: "1.14.4-rw1",
		CounterEpoch:   "ep1",
		Counters: []entrypolicy.Counter{
			{
				CounterEpoch: "ep1-purged",
				Binding: entrypolicy.Binding{
					SubjectID:         "sub_purged",
					AccountID:         "u_deleted_user",
					RouteID:           "pub-us-hy2",
					EntryID:           "ep-us-hy2",
					InboundTag:        "ep-us-hy2",
					CredentialVersion: "v1",
					PolicyRevision:    "instdeploy_core-us-1",
					CycleID:           "uncycled",
				},
				MeasurementLayer: entrypolicy.MeasurementLayer,
			},
			{
				CounterEpoch: "ep1-inst0",
				Binding: entrypolicy.Binding{
					SubjectID:         "sub_admin_inst0",
					AccountID:         "admin",
					RouteID:           "pub-us-ws",
					EntryID:           "ep-us-ws",
					InboundTag:        "ep-us-ws",
					CredentialVersion: "v1",
					PolicyRevision:    "instdeploy_core-us-1",
					CycleID:           "uncycled",
				},
				MeasurementLayer: entrypolicy.MeasurementLayer,
			},
			{
				CounterEpoch: "ep1-live",
				Binding: entrypolicy.Binding{
					SubjectID:         "sub_live",
					AccountID:         "admin",
					RouteID:           "pub-us-hy2",
					EntryID:           "ep-us-hy2",
					InboundTag:        "ep-us-hy2",
					CredentialVersion: "v1",
					PolicyRevision:    "pathpol_1",
					CycleID:           "cycle_1",
				},
				MeasurementLayer: entrypolicy.MeasurementLayer,
			},
		},
	}
	finalSnap := baseSnap
	finalSnap.ObservedAt = t1
	finalSnap.Counters = append([]entrypolicy.Counter(nil), baseSnap.Counters...)
	finalSnap.Counters[2].UploadBytes = 128
	finalSnap.Counters[2].DownloadBytes = 384
	finalSnap.Counters[2].CumulativeBytes = 512
	ev := &entrypolicy.TerminalEvidence{
		Version:         1,
		NodeID:          "host-us-1",
		InstanceID:      "core-us-1",
		EnrollmentEpoch: "enr_1",
		RuntimeEpoch:    "ep1",
		Baseline:        baseSnap,
		Final:           finalSnap,
	}
	ev.Digest = ev.ComputeDigest()
	wire := terminalWireBatch{
		TerminalEvidence: ev,
		Scope:            domain.InstanceScope{NodeID: "host-us-1", InstanceID: "core-us-1", EnrollmentEpoch: "enr_1"},
		StreamEpoch:      "host-meter-v1",
		Sequence:         2,
		Samples:          []CounterSample{},
	}
	rawCanonical, _ := marshalCanonicalWireForTest(wire)
	wire.Digest = rawCanonical
	termBatch := CounterBatch{
		TerminalEvidence: ev,
		InstanceID:       "core-us-1",
		EnrollmentEpoch:  "enr_1",
		StreamEpoch:      "host-meter-v1",
		Sequence:         2,
		Digest:           wire.Digest,
		Samples:          []CounterSample{},
	}
	if err := s.AcceptCounterBatch(termBatch, wire); err != nil {
		t.Fatalf("AcceptCounterBatch terminal custody with purged/0-byte counters failed: %v", err)
	}
}

func marshalCanonicalWireForTest(wire terminalWireBatch) (string, error) {
	wire.Digest = ""
	raw, err := json.Marshal(wire)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
