package store

import (
	"path/filepath"
	"testing"
	"time"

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
	if err := s.SwapToken("feeds", "", "shared-digest", "bob/out-b"); err != nil {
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
