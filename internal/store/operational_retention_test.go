package store

import (
	"context"
	"path/filepath"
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
