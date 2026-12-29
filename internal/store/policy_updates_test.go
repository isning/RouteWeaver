package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/service"
)

func TestCycleAndEffectivePolicyEqualAcrossTimeLocations(t *testing.T) {
	utc := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	shanghai := utc.In(time.FixedZone("UTC+8", 8*3600))
	expUTC := utc.Add(24 * time.Hour)
	expShanghai := expUTC.In(time.FixedZone("UTC+8", 8*3600))

	c1 := service.CyclePolicy{Mode: "monthly", Day: 1, Anchor: utc, Timezone: "UTC+8"}
	c2 := service.CyclePolicy{Mode: "monthly", Day: 1, Anchor: shanghai, Timezone: "UTC+8"}
	if !cyclePolicyEqual(c1, c2) {
		t.Fatal("cyclePolicyEqual must treat equal instants in different locations as equal")
	}

	c3 := service.CyclePolicy{Mode: "monthly", Day: 1, Anchor: utc.Add(time.Second), Timezone: "UTC+8"}
	if cyclePolicyEqual(c1, c3) {
		t.Fatal("cyclePolicyEqual must detect different anchor instants")
	}

	p1 := service.EffectivePolicy{
		UserID: "u1",
		Status: "active",
		Entitlement: service.Entitlement{
			UserID:    "u1",
			StartsAt:  utc,
			ExpiresAt: &expUTC,
			Cycle:     c1,
		},
		Service: &service.Plan{ID: "plan-1", Cycle: c1},
	}
	p2 := service.EffectivePolicy{
		UserID: "u1",
		Status: "active",
		Entitlement: service.Entitlement{
			UserID:    "u1",
			StartsAt:  shanghai,
			ExpiresAt: &expShanghai,
			Cycle:     c2,
		},
		Service: &service.Plan{ID: "plan-1", Cycle: c2},
	}
	if !effectivePolicyEqual(p1, p2) {
		t.Fatal("effectivePolicyEqual must treat equal time instants in different locations as equal")
	}
}

func TestCompareAndRemoveWithTokenScopesDeleteByRecordID(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "state.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	rec := map[string]string{"id": "out-a", "tokenDigest": "shared-digest"}
	if err := s.Put(TenantKind("alice", "outputs"), "out-a", rec); err != nil {
		t.Fatal(err)
	}
	// Token digest in token_index actually belongs to bob/out-b.
	if _, err := s.db.Exec(`INSERT INTO token_index(kind,digest,record_id) VALUES(?,?,?)`, "feeds", "shared-digest", "bob/out-b"); err != nil {
		t.Fatal(err)
	}
	if err := s.CompareAndRemoveWithToken(TenantKind("alice", "outputs"), "out-a", rec, "feeds", "shared-digest", nil); err != nil {
		t.Fatalf("CompareAndRemoveWithToken failed: %v", err)
	}
	got, err := s.LookupToken("feeds", "shared-digest")
	if err != nil || got != "bob/out-b" {
		t.Fatalf("foreign token_index entry was deleted or altered: got=%q err=%v", got, err)
	}

	// Own token_index entry IS deleted when record_id matches.
	recBob := map[string]string{"id": "out-b", "tokenDigest": "shared-digest"}
	if err := s.Put(TenantKind("bob", "outputs"), "out-b", recBob); err != nil {
		t.Fatal(err)
	}
	if err := s.CompareAndRemoveWithToken(TenantKind("bob", "outputs"), "out-b", recBob, "feeds", "shared-digest", nil); err != nil {
		t.Fatalf("CompareAndRemoveWithToken for bob failed: %v", err)
	}
	if _, err := s.LookupToken("feeds", "shared-digest"); err != ErrNotFound {
		t.Fatalf("expected own token_index entry to be deleted, got err=%v", err)
	}
}

func TestSameObservationHeartbeatAdvanceTightensObservedAt(t *testing.T) {
	baseWant := map[string]any{
		"reportSequence": "1",
		"observed": map[string]any{
			"observedAt": "2026-05-01T00:00:00Z",
			"phase":      "ready",
		},
	}
	validActual := map[string]any{
		"reportSequence": "2",
		"observed": map[string]any{
			"observedAt": "2026-05-01T00:01:00Z",
			"phase":      "ready",
		},
	}
	if !sameObservationHeartbeatAdvance(validActual, baseWant) {
		t.Fatal("expected valid heartbeat advance to match")
	}

	// Non-string observedAt must be rejected even if both are non-strings.
	nonStringActual := map[string]any{
		"reportSequence": "2",
		"observed": map[string]any{
			"observedAt": 12345,
			"phase":      "ready",
		},
	}
	nonStringWant := map[string]any{
		"reportSequence": "1",
		"observed": map[string]any{
			"observedAt": 99999,
			"phase":      "ready",
		},
	}
	if sameObservationHeartbeatAdvance(nonStringActual, nonStringWant) {
		t.Fatal("expected non-string observedAt to be rejected")
	}

	// Missing vs empty-string observedAt must be rejected.
	missingActual := map[string]any{
		"reportSequence": "2",
		"observed": map[string]any{
			"phase": "ready",
		},
	}
	emptyWant := map[string]any{
		"reportSequence": "1",
		"observed": map[string]any{
			"observedAt": "",
			"phase":      "ready",
		},
	}
	if sameObservationHeartbeatAdvance(missingActual, emptyWant) {
		t.Fatal("expected missing vs present observedAt to be rejected")
	}
}

func TestTokenIndexMutationsScopeDeleteByRecordID(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "state.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Seed a foreign token entry owned by bob/out-b.
	if _, err := s.db.Exec(`INSERT INTO token_index(kind,digest,record_id) VALUES(?,?,?)`, "feeds", "shared-digest", "bob/out-b"); err != nil {
		t.Fatal(err)
	}

	// PutWithToken revoking (recordID == "") for alice/out-a must not delete bob/out-b's entry.
	recA := map[string]string{"id": "out-a", "tokenDigest": "shared-digest"}
	if err := s.PutWithToken(TenantKind("alice", "outputs"), "out-a", recA, "feeds", "shared-digest", "", ""); err != nil {
		t.Fatalf("PutWithToken failed: %v", err)
	}
	if got, err := s.LookupToken("feeds", "shared-digest"); err != nil || got != "bob/out-b" {
		t.Fatalf("PutWithToken deleted foreign token_index entry: got=%q err=%v", got, err)
	}

	// CompareInputsAndPutWithToken revoking (recordID == "") for alice/out-a must not delete bob/out-b's entry.
	recARevoked := map[string]string{"id": "out-a", "tokenDigest": ""}
	if err := s.CompareInputsAndPutWithToken(TenantKind("alice", "outputs"), "out-a", recA, recARevoked, "feeds", "shared-digest", "", "", nil, nil); err != nil {
		t.Fatalf("CompareInputsAndPutWithToken failed: %v", err)
	}
	if got, err := s.LookupToken("feeds", "shared-digest"); err != nil || got != "bob/out-b" {
		t.Fatalf("CompareInputsAndPutWithToken deleted foreign token_index entry: got=%q err=%v", got, err)
	}

	// Revoking bob/out-b's own entry via CompareInputsAndPutWithToken with empty recordID DOES delete it.
	recB := map[string]string{"id": "out-b", "tokenDigest": "shared-digest"}
	if err := s.Put(TenantKind("bob", "outputs"), "out-b", recB); err != nil {
		t.Fatal(err)
	}
	recBRevoked := map[string]string{"id": "out-b", "tokenDigest": ""}
	if err := s.CompareInputsAndPutWithToken(TenantKind("bob", "outputs"), "out-b", recB, recBRevoked, "feeds", "shared-digest", "", "", nil, nil); err != nil {
		t.Fatalf("CompareInputsAndPutWithToken for bob failed: %v", err)
	}
	if _, err := s.LookupToken("feeds", "shared-digest"); err != ErrNotFound {
		t.Fatalf("expected bob's own token_index entry to be deleted, got err=%v", err)
	}
}

func TestCompareInputsAndRemoveWithTokenIsAtomic(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "state.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	outKind := TenantKind("alice", "outputs")
	devKind := TenantKind("alice", "output-devices")
	intentKind := TenantKind("alice", "output-metadata")
	outRec := map[string]string{"id": "out-1", "tokenDigest": "tok-1"}
	devRec := map[string]string{"id": "out-1", "count": "1"}
	intentRec := map[string]string{"id": "out-1", "state": "cancelled"}

	if err := s.PutWithToken(outKind, "out-1", outRec, "feeds", "", "tok-1", "alice/out-1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(devKind, "out-1", devRec); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(intentKind, "out-1", intentRec); err != nil {
		t.Fatal(err)
	}

	// Conflicting extra compare (stale output-devices) must fail with ErrConflict
	// and leave output, companions, and token_index completely untouched.
	staleDev := map[string]string{"id": "out-1", "count": "0"}
	err = s.CompareInputsAndRemoveWithToken(
		outKind, "out-1", outRec, "feeds", "tok-1",
		[]RecordDelete{{Kind: devKind, ID: "out-1"}, {Kind: intentKind, ID: "out-1"}},
		[]RecordCompare{{Kind: devKind, ID: "out-1", Expected: staleDev}, {Kind: intentKind, ID: "out-1", Expected: intentRec}},
		nil,
	)
	if err != ErrConflict {
		t.Fatalf("expected ErrConflict on stale output-devices, got %v", err)
	}
	if got, err := s.LookupToken("feeds", "tok-1"); err != nil || got != "alice/out-1" {
		t.Fatalf("token_index must stay intact after conflict, got=%q err=%v", got, err)
	}

	// Matching compares atomically remove output, devices, intent, and token_index.
	err = s.CompareInputsAndRemoveWithToken(
		outKind, "out-1", outRec, "feeds", "tok-1",
		[]RecordDelete{{Kind: devKind, ID: "out-1"}, {Kind: intentKind, ID: "out-1"}},
		[]RecordCompare{{Kind: devKind, ID: "out-1", Expected: devRec}, {Kind: intentKind, ID: "out-1", Expected: intentRec}},
		nil,
	)
	if err != nil {
		t.Fatalf("CompareInputsAndRemoveWithToken failed: %v", err)
	}
	if _, err := s.LookupToken("feeds", "tok-1"); err != ErrNotFound {
		t.Fatalf("expected token_index deleted, got err=%v", err)
	}
	var dummy map[string]any
	for _, k := range []string{outKind, devKind, intentKind} {
		if err := s.Get(k, "out-1", &dummy); err != ErrNotFound {
			t.Fatalf("expected %s deleted, got err=%v", k, err)
		}
	}
}

func TestCompareSetsAndMutateRecordsIsAtomic(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "state.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	fpOld := map[string]string{"id": "fp-1", "exposure": "public"}
	prOld := map[string]string{"id": "fp-1", "deploymentId": "path_fp-1"}
	if err := s.Put("forwarding-paths", "fp-1", fpOld); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("published-routes", "fp-1", prOld); err != nil {
		t.Fatal(err)
	}

	fpNew := map[string]string{"id": "fp-1", "exposure": "internal"}
	// Stale compare on published-routes must roll back the forwarding-paths write too.
	err = s.CompareSetsAndMutateRecords(
		[]RecordCompare{
			{Kind: "forwarding-paths", ID: "fp-1", Expected: fpOld},
			{Kind: "published-routes", ID: "fp-1", Expected: map[string]string{"id": "fp-1", "deploymentId": "other"}},
		},
		nil,
		[]RecordWrite{{Kind: "forwarding-paths", ID: "fp-1", Value: fpNew}},
		[]RecordDelete{{Kind: "published-routes", ID: "fp-1"}},
	)
	if err != ErrConflict {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
	var gotFP map[string]string
	if err := s.Get("forwarding-paths", "fp-1", &gotFP); err != nil || gotFP["exposure"] != "public" {
		t.Fatalf("forwarding-paths should not have changed on conflict: %+v err=%v", gotFP, err)
	}

	// Matching compares commit write + removal atomically.
	err = s.CompareSetsAndMutateRecords(
		[]RecordCompare{
			{Kind: "forwarding-paths", ID: "fp-1", Expected: fpOld},
			{Kind: "published-routes", ID: "fp-1", Expected: prOld},
		},
		nil,
		[]RecordWrite{{Kind: "forwarding-paths", ID: "fp-1", Value: fpNew}},
		[]RecordDelete{{Kind: "published-routes", ID: "fp-1"}},
	)
	if err != nil {
		t.Fatalf("CompareSetsAndMutateRecords failed: %v", err)
	}
	if err := s.Get("forwarding-paths", "fp-1", &gotFP); err != nil || gotFP["exposure"] != "internal" {
		t.Fatalf("expected updated forwarding-paths, got %+v err=%v", gotFP, err)
	}
	var gotPR map[string]string
	if err := s.Get("published-routes", "fp-1", &gotPR); err != ErrNotFound {
		t.Fatalf("expected stale published-routes deleted, got err=%v", err)
	}
}

func TestCloseSupersededInstanceBudgetsWithDirectionsUnknown(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "state.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Now().UTC().Truncate(time.Second)
	lease := admissionLease{
		ID:        "lease-unknown-dir",
		ExpiresAt: now.Add(-time.Minute),
	}
	lease.Scope.InstanceID = "inst-1"
	budget := admissionBudget{
		LeaseID:         "lease-unknown-dir",
		AccountID:       "user-1",
		RouteID:         "route-1",
		IssuedAt:        now.Add(-5 * time.Minute),
		ExpiresAt:       now.Add(-time.Minute),
		LastSettlement:  now.Add(-2 * time.Minute),
		SettledRaw:      1000,
		SettledUpload:   400,
		SettledDownload: 600,
		DirectionsKnown: false,
		Closed:          false,
	}
	if err := s.Put("entry-admission-leases", lease.ID, lease); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("admission-budgets", budget.LeaseID, budget); err != nil {
		t.Fatal(err)
	}

	if err := s.CloseSupersededInstanceBudgets("inst-1", now.Add(-30*time.Second), now); err != nil {
		t.Fatalf("CloseSupersededInstanceBudgets failed: %v", err)
	}
	var got admissionBudget
	if err := s.Get("admission-budgets", budget.LeaseID, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Closed {
		t.Fatalf("expected superseded budget with DirectionsKnown=false to be closed, got %+v", got)
	}
}

func TestUncycledAccountCanAdoptBoundedCycleOnlyWhenAllHistoryFitsActiveWindow(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "cycle-adopt.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	decStart := time.Date(2026, 12, 1, 0, 0, 0, 0, service.DefaultLocation)
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, service.DefaultLocation)
	janReset := time.Date(2027, 1, 1, 0, 0, 0, 0, service.DefaultLocation)

	plan := service.Plan{
		ID:         "premium",
		Name:       "Premium",
		QuotaBytes: 700 << 30,
		RouteIDs:   []string{"pub-us-reality"},
		Cycle:      service.CyclePolicy{Mode: "monthly", Day: 1, Anchor: decStart, Timezone: "UTC+8"},
	}
	if err := s.Put("published-routes", "pub-us-reality", domain.PublishedRoute{ID: "pub-us-reality", Name: "US"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutServicePlan(plan); err != nil {
		t.Fatal(err)
	}
	for _, uid := range []string{"u_dec_only", "u_cross_month"} {
		if err := s.PutUser(domain.User{ID: uid, Name: uid, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		if err := s.Put("ledger", uid+":1", MeterRecord{
			MeterBatch: MeterBatch{
				UserID:     uid,
				RouteID:    "pub-us-reality",
				MeterID:    "m1",
				Epoch:      "e1",
				Sequence:   1,
				RawBytes:   1024,
				ObservedAt: time.Date(2026, 12, 16, 10, 0, 0, 0, service.DefaultLocation),
			},
			WeightedBytes: 1024,
			RateMicros:    service.RateScale,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Seed a November record on u_cross_month predating the December window start.
	if err := s.Put("ledger", "u_cross_month:nov", MeterRecord{
		MeterBatch: MeterBatch{
			UserID:     "u_cross_month",
			RouteID:    "pub-us-reality",
			MeterID:    "m1",
			Epoch:      "e0",
			Sequence:   1,
			RawBytes:   512,
			ObservedAt: decStart.Add(-time.Second),
		},
		WeightedBytes: 512,
		RateMicros:    service.RateScale,
	}); err != nil {
		t.Fatal(err)
	}

	applyEnt := func(ent service.Entitlement) error {
		prev, err := s.PreviewPolicyChange(service.PolicyChange{Entitlement: &ent}, now)
		if err != nil {
			return err
		}
		_, err = s.ApplyPolicyChange(service.PolicyChange{Entitlement: &ent}, prev.Revision, now)
		return err
	}

	// 1. Anchor after existing December usage would clamp window.Start and erase settled bytes -> MUST reject.
	lateAnchor := time.Date(2026, 12, 20, 0, 0, 0, 0, service.DefaultLocation)
	err = applyEnt(service.Entitlement{
		UserID:    "u_dec_only",
		ServiceID: "premium",
		StartsAt:  lateAnchor,
		Cycle:     service.CyclePolicy{Mode: "monthly", Day: 1, Anchor: lateAnchor, Timezone: "UTC+8"},
	})
	if !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), "不能更改周期起点") {
		t.Fatalf("expected rejection when anchor clamps past settled usage, got %v", err)
	}

	// 2. Account with November history outside active December window -> MUST reject.
	err = applyEnt(service.Entitlement{
		UserID:    "u_cross_month",
		ServiceID: "premium",
		StartsAt:  decStart,
		Cycle:     service.CyclePolicy{Mode: "monthly", Day: 1, Anchor: decStart, Timezone: "UTC+8"},
	})
	if !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), "不能更改周期起点") {
		t.Fatalf("expected rejection when prior-month history exists, got %v", err)
	}

	// 3. Uncycled account whose entire history lies inside [2026-12-01, 2027-01-01) -> MUST succeed, preserving 100% of current-period bytes and enabling Jan 1 rollover.
	err = applyEnt(service.Entitlement{
		UserID:    "u_dec_only",
		ServiceID: "premium",
		StartsAt:  decStart,
		Cycle:     service.CyclePolicy{Mode: "monthly", Day: 1, Anchor: decStart, Timezone: "UTC+8"},
	})
	if err != nil {
		t.Fatalf("expected safe none->monthly adoption to succeed, got %v", err)
	}
	eff, err := s.EffectivePolicy("u_dec_only", now)
	if err != nil {
		t.Fatal(err)
	}
	win, err := eff.Entitlement.Cycle.Window(now)
	if err != nil || !win.Start.Equal(decStart) || win.NextReset == nil || !win.NextReset.Equal(janReset) {
		t.Fatalf("unexpected adopted window: %+v err=%v", win, err)
	}
	curUsage, err := s.Usage("u_dec_only", win.Start, *win.NextReset)
	if err != nil || curUsage.WeightedBytes != 1024 {
		t.Fatalf("expected all 1024 settled bytes preserved in active window, got %+v err=%v", curUsage, err)
	}
	nextWin, err := eff.Entitlement.Cycle.Window(janReset.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	nextUsage, err := s.Usage("u_dec_only", nextWin.Start, *nextWin.NextReset)
	if err != nil || nextUsage.WeightedBytes != 0 {
		t.Fatalf("expected clean rollover to 0 on Jan 1, got %+v err=%v", nextUsage, err)
	}

	// 4. Once bounded cycle is established, subsequent Day/Anchor edits remain blocked.
	err = applyEnt(service.Entitlement{
		UserID:    "u_dec_only",
		ServiceID: "premium",
		StartsAt:  decStart,
		Cycle:     service.CyclePolicy{Mode: "monthly", Day: 15, Anchor: decStart, Timezone: "UTC+8"},
	})
	if !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), "不能更改周期起点") {
		t.Fatalf("expected subsequent cycle modification on already-cycled account to fail, got %v", err)
	}

	// 5. An account whose Mode="none" entitlement was ALREADY explicitly persisted cannot later rewrite its cycle once usage exists.
	if err := s.PutUser(domain.User{ID: "u_explicit_none", Name: "u_explicit_none", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := applyEnt(service.Entitlement{
		UserID:    "u_explicit_none",
		ServiceID: "premium",
		StartsAt:  decStart,
		Cycle:     service.CyclePolicy{Mode: "none", Timezone: "UTC+8"},
	}); err != nil {
		t.Fatalf("seed explicit none entitlement: %v", err)
	}
	if err := s.Put("ledger", "u_explicit_none:1", MeterRecord{
		MeterBatch: MeterBatch{
			UserID:     "u_explicit_none",
			RouteID:    "pub-us-reality",
			MeterID:    "m1",
			Epoch:      "e1",
			Sequence:   1,
			RawBytes:   1024,
			ObservedAt: time.Date(2026, 12, 18, 10, 0, 0, 0, service.DefaultLocation),
		},
		WeightedBytes: 1024,
		RateMicros:    service.RateScale,
	}); err != nil {
		t.Fatal(err)
	}
	err = applyEnt(service.Entitlement{
		UserID:    "u_explicit_none",
		ServiceID: "premium",
		StartsAt:  decStart,
		Cycle:     service.CyclePolicy{Mode: "monthly", Day: 1, Anchor: decStart, Timezone: "UTC+8"},
	})
	if !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), "不能更改周期起点") {
		t.Fatalf("expected persisted Mode=none entitlement with usage history to reject cycle rewrite, got %v", err)
	}
}
