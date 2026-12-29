package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/service"
	"sync"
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

func TestPruneOperationalHistoryCompactsClosedBudgetsWithoutInvalidatingQuotaCoverage(t *testing.T) {
	s, now := quotaWindowFixture(t)
	initialGen := quotaCheckpoint(t, s, "account").Generation

	// Issue and close budgets across 7 days, pruning old closed budgets mid-window.
	for day := 0; day < 7; day++ {
		at := now.Add(time.Duration(day)*24*time.Hour + time.Minute)
		b := quotaBudget("account", fmt.Sprintf("closed-day-%d", day), at)
		if err := s.Put("admission-budgets", b.LeaseID, b); err != nil {
			t.Fatalf("put budget day %d: %v", day, err)
		}
		b.SettledRaw = 15
		b.recordCoverageReceipt(at.Add(10*time.Second), true, "agent")
		b.Closed = true
		if err := s.Put("admission-budgets", b.LeaseID, b); err != nil {
			t.Fatalf("close budget day %d: %v", day, err)
		}
		if day >= 1 {
			stats, err := s.PruneOperationalHistory(context.Background(), at.Add(3*time.Hour), 2*time.Hour, 10)
			if err != nil {
				t.Fatalf("prune day %d: %v", day, err)
			}
			if stats.BudgetsDeleted == 0 {
				t.Fatalf("expected closed expired budget pruned on day %d while quota coverage active, got %+v", day, stats)
			}
		}
	}

	got, err := s.ObserveQuotaCoverageContext(context.Background(), "account", now.Add(quotaCoverageDuration+2*time.Hour))
	if err != nil || !got.Available || got.RawBytes != 7*15 || got.WeightedBytes != 7*30 {
		t.Fatalf("expected intact sealed 7-day coverage after closed-budget pruning, got %+v err=%v", got, err)
	}
	cp := quotaCheckpoint(t, s, "account")
	if cp.Invalid || cp.Generation != initialGen {
		t.Fatalf("closed-budget pruning unexpectedly invalidated or restarted checkpoint: %+v (want gen=%d)", cp, initialGen)
	}

	// Removing an unclosed budget must still invalidate the active checkpoint.
	openAt := now.Add(quotaCoverageDuration + 3*time.Hour)
	openBudget := quotaBudget("account", "open-must-invalidate", openAt)
	if err := s.Put("admission-budgets", openBudget.LeaseID, openBudget); err != nil {
		t.Fatalf("put open budget: %v", err)
	}
	stats, err := s.PruneOperationalHistory(context.Background(), openAt.Add(5*time.Hour), 2*time.Hour, 10)
	if err != nil {
		t.Fatalf("prune with open budget: %v", err)
	}
	var checkOpen admissionBudget
	if err := s.Get("admission-budgets", openBudget.LeaseID, &checkOpen); err != nil {
		t.Fatalf("expected unclosed budget preserved by PruneOperationalHistory (stats=%+v), got %v", stats, err)
	}
	if err := s.Remove("admission-budgets", openBudget.LeaseID); err != nil {
		t.Fatalf("remove open budget: %v", err)
	}
	if !quotaCheckpoint(t, s, "account").Invalid {
		t.Fatal("deleting an unclosed budget failed to invalidate active quota coverage checkpoint")
	}
}

func TestUsageAndInsightsOwnerDeltaChainMatchesFreshCanonicalReduction(t *testing.T) {
	key := bytes.Repeat([]byte{23}, 32)
	dbPath := filepath.Join(t.TempDir(), "delta-chain.db")
	s, err := Open(dbPath, key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()

	baseNow := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	cycle := service.CyclePolicy{
		Mode:     "monthly",
		Day:      1,
		Timezone: "UTC+8",
		Anchor:   time.Date(2026, 12, 1, 0, 0, 0, 0, service.DefaultLocation),
	}
	if err := s.Put("services", "plan", service.Plan{
		ID:         "plan",
		Name:       "Plan",
		QuotaBytes: 1 << 40,
		RouteIDs:   []string{"r1", "r2"},
		Cycle:      cycle,
	}); err != nil {
		t.Fatal(err)
	}
	for _, uid := range []string{"u1", "u2", "u3"} {
		if err := s.PutUser(domain.User{ID: uid, Name: uid, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		if err := s.Put("entitlements", uid, service.Entitlement{
			UserID:    uid,
			ServiceID: "plan",
			StartsAt:  baseNow.AddDate(0, 0, -30),
			Cycle:     cycle,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Seed baseline history for u1 across multiple days, routes, fractional rates, and outputs.
	tx, err := s.beginWriteTx()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 60; i++ {
		at := baseNow.Add(-time.Duration(60-i) * 4 * time.Hour)
		route := "r1"
		outID, outRev := "outA", "rev1"
		rate := int64(333333)
		if i%2 == 1 {
			route = "r2"
			outID, outRev = "outB", "rev2"
			rate = 1500000
		}
		if i%5 == 0 {
			outID, outRev = "", ""
		}
		rec := MeterRecord{
			OutputID:       outID,
			OutputRevision: outRev,
			BudgetID:       fmt.Sprintf("b-%d", i),
			MeterBatch: MeterBatch{
				UserID:          "u1",
				RouteID:         route,
				MeterID:         "admission-budget",
				Epoch:           "ep",
				Sequence:        uint64(i + 1),
				RawBytes:        int64(i*7 + 3),
				UploadBytes:     int64(i*2 + 1),
				DownloadBytes:   int64(i*5 + 2),
				DirectionsKnown: true,
				ProviderBytes:   int64(i*7 + 5),
				ObservedAt:      at,
			},
			RateMicros: rate,
		}
		if err := s.putTx(tx, "ledger", fmt.Sprintf("seed-%03d", i), rec); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	win, err := cycle.Window(baseNow)
	if err != nil {
		t.Fatal(err)
	}

	// Warm u1, u2 (empty), and u3 (empty) caches.
	for _, uid := range []string{"u1", "u2", "u3"} {
		if _, err := s.UsageContext(context.Background(), uid, win.Start, baseNow.Add(time.Nanosecond)); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := s.UsageDirections(context.Background(), uid, win.Start, baseNow.Add(time.Nanosecond)); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := s.UserInsightsContext(context.Background(), uid, baseNow, 30); err != nil {
			t.Fatal(err)
		}
		if _, err := s.OutputUsageInsightsContext(context.Background(), uid, baseNow); err != nil {
			t.Fatal(err)
		}
		if _, err := s.OutputUsage14DayInsightsContext(context.Background(), uid, baseNow); err != nil {
			t.Fatal(err)
		}
	}

	// Interleave rolled-back writes, peer writes (u2), and fractional-rate appends (u1).
	curNow := baseNow
	for step := 1; step <= 24; step++ {
		curNow = curNow.Add(5 * time.Second)
		if step%4 == 0 {
			// Rolled-back transaction must leave uncommitted stamps ignored by backward chain walk.
			rollbackRec := MeterRecord{
				OutputID:       "outA",
				OutputRevision: "rev1",
				BudgetID:       "rb",
				MeterBatch: MeterBatch{
					UserID:          "u1",
					RouteID:         "r1",
					MeterID:         "admission-budget",
					RawBytes:        999999,
					UploadBytes:     999999,
					DirectionsKnown: true,
					ObservedAt:      curNow,
				},
				RateMicros: service.RateScale,
			}
			if err := s.CompareAndPutRecords(nil, []RecordWrite{
				{Kind: "ledger", ID: fmt.Sprintf("rb-%d", step), Value: rollbackRec},
				{Kind: "bad", ID: "bad", Value: make(chan int)},
			}); err == nil {
				t.Fatal("expected rollback")
			}
		}
		owner := "u1"
		if step%3 == 0 {
			owner = "u2"
		}
		raw := int64(step*3 + 1)
		up := int64(step)
		down := raw - up
		rec := MeterRecord{
			OutputID:       "outA",
			OutputRevision: "rev3",
			BudgetID:       fmt.Sprintf("live-%d", step),
			MeterBatch: MeterBatch{
				UserID:          owner,
				RouteID:         "r1",
				MeterID:         "admission-budget",
				RawBytes:        raw,
				UploadBytes:     up,
				DownloadBytes:   down,
				DirectionsKnown: true,
				ProviderBytes:   raw + 2,
				ObservedAt:      curNow.Add(-time.Second),
			},
			RateMicros: 333333,
		}
		if err := s.Put("ledger", fmt.Sprintf("live-%03d", step), rec); err != nil {
			t.Fatal(err)
		}
	}

	// Open an independent cold Store on the same DB as ground-truth differential oracle.
	oracle, err := Open(dbPath, key)
	if err != nil {
		t.Fatalf("open oracle: %v", err)
	}
	defer oracle.Close()

	checkTime := curNow.Add(time.Second)
	for _, uid := range []string{"u1", "u2", "u3"} {
		gotUsage, err := s.UsageContext(context.Background(), uid, win.Start, checkTime.Add(time.Nanosecond))
		if err != nil {
			t.Fatalf("%s warm usage: %v", uid, err)
		}
		wantUsage, err := oracle.UsageContext(context.Background(), uid, win.Start, checkTime.Add(time.Nanosecond))
		if err != nil || gotUsage != wantUsage {
			t.Fatalf("%s usage mismatch: got %+v want %+v err=%v", uid, gotUsage, wantUsage, err)
		}

		gotUp, gotDown, gotKnown, err := s.UsageDirections(context.Background(), uid, win.Start, checkTime.Add(time.Nanosecond))
		if err != nil {
			t.Fatalf("%s warm directions: %v", uid, err)
		}
		wantUp, wantDown, wantKnown, err := oracle.UsageDirections(context.Background(), uid, win.Start, checkTime.Add(time.Nanosecond))
		if err != nil || gotUp != wantUp || gotDown != wantDown || gotKnown != wantKnown {
			t.Fatalf("%s directions mismatch: got (%d,%d,%v) want (%d,%d,%v)", uid, gotUp, gotDown, gotKnown, wantUp, wantDown, wantKnown)
		}

		gotIns, _, _, err := s.UserInsightsContext(context.Background(), uid, checkTime, 30)
		if err != nil {
			t.Fatalf("%s warm insights: %v", uid, err)
		}
		wantIns, _, _, err := oracle.UserInsightsContext(context.Background(), uid, checkTime, 30)
		if err != nil || !reflect.DeepEqual(gotIns, wantIns) {
			t.Fatalf("%s insights mismatch:\ngot:  %+v\nwant: %+v", uid, gotIns, wantIns)
		}

		gotOut, err := s.OutputUsageInsightsContext(context.Background(), uid, checkTime)
		if err != nil {
			t.Fatalf("%s warm output insights: %v", uid, err)
		}
		wantOut, err := oracle.OutputUsageInsightsContext(context.Background(), uid, checkTime)
		if err != nil || !reflect.DeepEqual(gotOut, wantOut) {
			t.Fatalf("%s output insights mismatch:\ngot:  %+v\nwant: %+v", uid, gotOut, wantOut)
		}

		gotOut14, err := s.OutputUsage14DayInsightsContext(context.Background(), uid, checkTime)
		if err != nil {
			t.Fatalf("%s warm 14d output insights: %v", uid, err)
		}
		wantOut14, err := oracle.OutputUsage14DayInsightsContext(context.Background(), uid, checkTime)
		if err != nil || !reflect.DeepEqual(gotOut14, wantOut14) {
			t.Fatalf("%s 14d output insights mismatch:\ngot:  %+v\nwant: %+v", uid, gotOut14, wantOut14)
		}
	}

	// Dynamic cap lowering must immediately fail warm cached insights without returning stale partial data.
	oldRowLimit := insightsRowLimit
	insightsRowLimit = 10
	_, _, _, capErr := s.UserInsightsContext(context.Background(), "u1", checkTime, 30)
	_, outCapErr := s.OutputUsageInsightsContext(context.Background(), "u1", checkTime)
	insightsRowLimit = oldRowLimit
	if !errors.Is(capErr, ErrInsightsUnavailable) || !errors.Is(outCapErr, ErrInsightsUnavailable) {
		t.Fatalf("expected ErrInsightsUnavailable under lowered row limit, got %v / %v", capErr, outCapErr)
	}
}

func TestConcurrentZeroTimeAdmissionPreservesLiveWindowWatermark(t *testing.T) {
	s, now := quotaWindowFixture(t)
	realNow := time.Now().UTC()
	if err := s.PutUser(domain.User{ID: "account", Name: "Concurrent", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("services", "plan", service.Plan{
		ID:         "plan",
		Name:       "Plan",
		QuotaBytes: 1 << 30,
		RouteIDs:   []string{"route"},
		Cycle:      service.CyclePolicy{Mode: "none", Timezone: "UTC+8"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("entitlements", "account", service.Entitlement{
		UserID:    "account",
		ServiceID: "plan",
		StartsAt:  now.Add(-time.Hour),
		Cycle:     service.CyclePolicy{Mode: "none", Timezone: "UTC+8"},
	}); err != nil {
		t.Fatal(err)
	}
	var m domain.PublishedManifest
	if err := s.Get("published-manifests", "revision", &m); err != nil {
		t.Fatal(err)
	}
	m.PolicyExpiresAt = realNow.Add(24 * time.Hour)
	if err := s.Put("published-manifests", "revision", m); err != nil {
		t.Fatal(err)
	}
	scope := AdmissionScope{NodeID: "node", InstanceID: "core", EnrollmentEpoch: "epoch"}
	if err := s.Put("instance-enrollments", "core", map[string]any{
		"scope":     scope,
		"expiresAt": realNow.Add(24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 48)
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			in := AdmissionRequest{
				EntryID:           "entry",
				SubjectID:         "subject",
				CredentialVersion: "v1",
				ClientIP:          "192.0.2.10",
				PresenceID:        fmt.Sprintf("p-%d", idx),
			}
			dec, err := s.AcquireAdmission(scope, in, time.Time{})
			if err != nil {
				errs <- err
				return
			}
			if !dec.Allowed {
				errs <- fmt.Errorf("unexpected deny: %+v", dec)
				return
			}
			if err := s.CloseSupersededInstanceBudgets("core", realNow.Add(-time.Minute), time.Now().UTC()); err != nil {
				errs <- err
				return
			}
			in.AdmittedBytes = 64
			in.Final = true
			if _, err := s.AcquireAdmission(scope, in, time.Time{}); err != nil {
				errs <- err
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent zero-time admission error: %v", err)
	}

	rtx, err := s.readDB().BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rtx.Rollback()
	for _, dom := range []admissionLiveDomain{leaseLive, budgetLive} {
		if _, ok, err := s.readAdmissionLiveWindowRO(rtx, dom, "account", time.Now().UTC()); err != nil || !ok {
			t.Fatalf("expected live window %s clean and readable after concurrent zero-time admissions, ok=%v err=%v", dom, ok, err)
		}
	}
}
