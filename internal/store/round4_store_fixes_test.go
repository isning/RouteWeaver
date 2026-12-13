package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestCompareMixedRetargetAndPutRecordsAllowsAtomicAudit(t *testing.T) {
	s, _ := mixedFenceStore(t)
	f := mixedFenceCapture(t, s)

	auditID := "retarget-audit-1"
	auditEvent := AuditEvent{
		ID:       auditID,
		ActorID:  "operator",
		Action:   "published-route.exit-draft-saved",
		TargetID: "target",
		At:       time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC),
	}

	compares := []RecordCompare{
		{Kind: "published-routes", ID: "target", Expected: map[string]int{"version": 1}},
		{Kind: "server-deployments", ID: "target", Expected: map[string]int{"version": 1}},
		{Kind: "audit", ID: auditID, Expected: nil},
	}
	writes := []RecordWrite{
		{Kind: "published-routes", ID: "target", Value: map[string]int{"version": 2}},
		{Kind: "server-deployments", ID: "target", Value: map[string]int{"version": 2}},
		{Kind: "audit", ID: auditID, Value: auditEvent},
	}

	if err := s.CompareMixedRetargetAndPutRecords(context.Background(), f, compares, nil, writes); err != nil {
		t.Fatalf("expected atomic audit write to succeed, got %v", err)
	}

	var gotAudit AuditEvent
	if err := s.Get("audit", auditID, &gotAudit); err != nil {
		t.Fatalf("expected committed audit record, got %v", err)
	}
	if gotAudit.Action != auditEvent.Action || gotAudit.ActorID != auditEvent.ActorID || gotAudit.TargetID != auditEvent.TargetID {
		t.Fatalf("unexpected audit record: %+v", gotAudit)
	}

	// Audit write without matching compare must still be rejected.
	f2 := mixedFenceCapture(t, s)
	uncomparedCompares := []RecordCompare{
		{Kind: "published-routes", ID: "target", Expected: map[string]int{"version": 2}},
		{Kind: "server-deployments", ID: "target", Expected: map[string]int{"version": 2}},
	}
	uncomparedWrites := []RecordWrite{
		{Kind: "published-routes", ID: "target", Value: map[string]int{"version": 3}},
		{Kind: "server-deployments", ID: "target", Value: map[string]int{"version": 3}},
		{Kind: "audit", ID: "retarget-audit-2", Value: auditEvent},
	}
	if err := s.CompareMixedRetargetAndPutRecords(context.Background(), f2, uncomparedCompares, nil, uncomparedWrites); !errors.Is(err, ErrMixedRetargetUnavailable) {
		t.Fatalf("expected ErrMixedRetargetUnavailable for uncompared audit write, got %v", err)
	}

	// Unallowed write kind must still be rejected even when compared.
	disallowedCompares := append(uncomparedCompares, RecordCompare{Kind: "users", ID: "u1", Expected: nil})
	disallowedWrites := []RecordWrite{
		{Kind: "published-routes", ID: "target", Value: map[string]int{"version": 3}},
		{Kind: "server-deployments", ID: "target", Value: map[string]int{"version": 3}},
		{Kind: "users", ID: "u1", Value: map[string]string{"id": "u1"}},
	}
	if err := s.CompareMixedRetargetAndPutRecords(context.Background(), f2, disallowedCompares, nil, disallowedWrites); !errors.Is(err, ErrMixedRetargetUnavailable) {
		t.Fatalf("expected ErrMixedRetargetUnavailable for disallowed write kind, got %v", err)
	}
}

func TestTenantSummaryRejectsInvalidOwner(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"), bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if err := s.TenantPut("alice", "outputs", "secret", map[string]string{"token": "private"}); err != nil {
		t.Fatal(err)
	}

	badOwners := []string{"", "/", "alice/outputs", "alice/other", "../alice", "a/b"}
	for _, owner := range badOwners {
		rows, partial, err := s.TenantSummaryPage(context.Background(), owner, "outputs", 10, 4096)
		if err == nil || len(rows) != 0 || partial {
			t.Fatalf("TenantSummaryPage(%q) unexpectedly succeeded: rows=%d partial=%v err=%v", owner, len(rows), partial, err)
		}
		var raw json.RawMessage
		if err := s.TenantSummaryGet(owner, "outputs", "secret", 4096, &raw); err == nil || len(raw) != 0 {
			t.Fatalf("TenantSummaryGet(%q) unexpectedly succeeded: raw=%q err=%v", owner, string(raw), err)
		}
	}

	rows, partial, err := s.TenantSummaryPage(context.Background(), "alice", "outputs", 10, 4096)
	if err != nil || len(rows) != 1 || partial {
		t.Fatalf("TenantSummaryPage(alice) failed: rows=%d partial=%v err=%v", len(rows), partial, err)
	}
	var raw json.RawMessage
	if err := s.TenantSummaryGet("alice", "outputs", "secret", 4096, &raw); err != nil || len(raw) == 0 {
		t.Fatalf("TenantSummaryGet(alice) failed: raw=%q err=%v", string(raw), err)
	}
}

func TestRestoreBackupFreshCleanupOnErrorAndSuccess(t *testing.T) {
	dir := t.TempDir()
	key := bytes.Repeat([]byte{11}, 32)
	src, err := Open(filepath.Join(dir, "source.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if err := src.Put("settings", "platform", map[string]string{"timezone": "UTC"}); err != nil {
		t.Fatal(err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := RestoreBackupFresh(canceled, filepath.Join(dir, "canceled.db"), key, src, BackupLimits{MaxBytes: 1 << 20, MaxRows: 1000, MaxRecordBytes: 1 << 20}); err == nil {
		t.Fatal("expected error for canceled context")
	}

	target := filepath.Join(dir, "restored.db")
	if err := RestoreBackupFresh(context.Background(), target, key, src, BackupLimits{MaxBytes: 1 << 20, MaxRows: 1000, MaxRecordBytes: 1 << 20}); err != nil {
		t.Fatalf("RestoreBackupFresh failed: %v", err)
	}
	restored, err := Open(target, key)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var got map[string]string
	if err := restored.Get("settings", "platform", &got); err != nil || got["timezone"] != "UTC" {
		t.Fatalf("unexpected restored data: %+v err=%v", got, err)
	}
}

func TestAdmissionBudgetReviewsAtomicSnapshotConsistency(t *testing.T) {
	path := filepath.Join(t.TempDir(), "admission.db")
	key := bytes.Repeat([]byte{13}, 32)
	reader, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	writer, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()

	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	scope := AdmissionScope{NodeID: "node-1", InstanceID: "inst-1", EnrollmentEpoch: "ep-1"}

	writeVersion := func(ver uint64) error {
		writer.mu.Lock()
		defer writer.mu.Unlock()
		tx, err := writer.beginWriteTx()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		lease := admissionLease{
			ID: "lease-1",
			Binding: EntryAdmissionBinding{
				UserID:    "acct-1",
				RouteID:   "route-1",
				EntryID:   "entry-1",
				SubjectID: fmt.Sprintf("subj-%d", ver),
			},
			Scope:     scope,
			ExpiresAt: now.Add(time.Duration(ver) * time.Second),
		}
		budget := admissionBudget{
			LeaseID:    "lease-1",
			AccountID:  "acct-1",
			RouteID:    "route-1",
			GrantedRaw: ver,
			Finite:     true,
			ExpiresAt:  now.Add(time.Duration(ver) * time.Second),
		}
		if err := writer.putTx(tx, "entry-admission-leases", lease.ID, lease); err != nil {
			return err
		}
		if err := writer.putTx(tx, "admission-budgets", budget.LeaseID, budget); err != nil {
			return err
		}
		return tx.Commit()
	}

	if err := writeVersion(1); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	var writeErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		for v := uint64(2); v <= 80; v++ {
			select {
			case <-stop:
				return
			default:
			}
			if err := writeVersion(v); err != nil {
				writeErr = err
				return
			}
		}
	}()

	for i := 0; i < 80; i++ {
		reviews, err := reader.AdmissionBudgetReviews(scope.InstanceID, now)
		if err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("AdmissionBudgetReviews failed: %v", err)
		}
		if len(reviews) != 1 {
			close(stop)
			wg.Wait()
			t.Fatalf("expected 1 review, got %d", len(reviews))
		}
		wantSubject := fmt.Sprintf("subj-%d", reviews[0].GrantedRaw)
		if reviews[0].SubjectID != wantSubject {
			close(stop)
			wg.Wait()
			t.Fatalf("torn review snapshot: lease SubjectID=%q != budget GrantedRaw=%d", reviews[0].SubjectID, reviews[0].GrantedRaw)
		}
	}
	close(stop)
	wg.Wait()
	if writeErr != nil {
		t.Fatalf("concurrent writer failed: %v", writeErr)
	}
}
