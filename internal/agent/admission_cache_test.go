package agent

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routeweaver/internal/entrypolicy"
)

type stubAdmission struct {
	mu          sync.Mutex
	allowed     bool
	accountID   string
	acquireHits atomic.Int64
	releaseHits atomic.Int64
	blockCh     chan struct{}
}

func (s *stubAdmission) Acquire(ctx context.Context, req entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	s.acquireHits.Add(1)
	if s.blockCh != nil {
		select {
		case <-s.blockCh:
		case <-ctx.Done():
			return entrypolicy.Lease{}, ctx.Err()
		}
	}
	s.mu.Lock()
	allowed := s.allowed
	accountID := s.accountID
	s.mu.Unlock()
	budget := uint64(1 << 30)
	return entrypolicy.Lease{
		Allowed:      allowed,
		LeaseID:      fmt.Sprintf("real-%s", req.PresenceID),
		AccountID:    accountID,
		RouteID:      "route-1",
		ExpiresAt:    time.Now().Add(entrypolicy.MaxLease),
		ByteBudget:   &budget,
		EntryRateBPS: 100_000_000,
	}, nil
}

func (s *stubAdmission) Release(_ context.Context, _ string) error {
	s.releaseHits.Add(1)
	return nil
}

func TestCachedAdmissionSkipsUpstreamAndHandlesSyntheticLifecycle(t *testing.T) {
	upstream := &stubAdmission{allowed: true, accountID: "acct-1"}
	cache := NewCachedAdmission(upstream, 10*time.Minute)
	baseNow := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	cache.now = func() time.Time { return baseNow }

	req1 := entrypolicy.AdmissionRequest{
		EntryID: "entry-1", SubjectID: "sub-1", CredentialVersion: "v1", ClientIP: "1.2.3.4", PresenceID: "p1",
	}
	l1, err := cache.Acquire(context.Background(), req1)
	if err != nil || !l1.Allowed || l1.LeaseID != "real-p1" {
		t.Fatalf("first acquire mismatch: lease=%+v err=%v", l1, err)
	}
	if upstream.acquireHits.Load() != 1 {
		t.Fatalf("expected 1 upstream acquire, got %d", upstream.acquireHits.Load())
	}

	// Second connection from same credential + client IP must hit local cache.
	req2 := req1
	req2.PresenceID = "p2"
	l2, err := cache.Acquire(context.Background(), req2)
	if err != nil || !l2.Allowed || l2.LeaseID != "cached-p2" {
		t.Fatalf("cached acquire mismatch: lease=%+v err=%v", l2, err)
	}
	if upstream.acquireHits.Load() != 1 {
		t.Fatalf("expected cached acquire to skip upstream, hits=%d", upstream.acquireHits.Load())
	}

	// Final report and release for synthetic lease must stay local.
	req2Final := req2
	req2Final.Final = true
	if _, err := cache.Acquire(context.Background(), req2Final); err != nil {
		t.Fatalf("synthetic final failed: %v", err)
	}
	if err := cache.Release(context.Background(), l2.LeaseID); err != nil {
		t.Fatalf("synthetic release failed: %v", err)
	}
	if upstream.acquireHits.Load() != 1 || upstream.releaseHits.Load() != 0 {
		t.Fatalf("synthetic lifecycle hit upstream: acquires=%d releases=%d", upstream.acquireHits.Load(), upstream.releaseHits.Load())
	}

	// Real lease release still reaches upstream.
	if err := cache.Release(context.Background(), l1.LeaseID); err != nil {
		t.Fatalf("real release failed: %v", err)
	}
	if upstream.releaseHits.Load() != 1 {
		t.Fatalf("expected real release to reach upstream, got %d", upstream.releaseHits.Load())
	}
}

func TestCachedAdmissionCoalescesColdBurstAndEvictsOnRevoke(t *testing.T) {
	block := make(chan struct{})
	upstream := &stubAdmission{allowed: true, accountID: "acct-burst", blockCh: block}
	cache := NewCachedAdmission(upstream, 10*time.Minute)

	const concurrency = 8
	var wg sync.WaitGroup
	errs := make(chan error, concurrency)
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req := entrypolicy.AdmissionRequest{
				EntryID: "entry-1", SubjectID: "sub-burst", CredentialVersion: "v1", ClientIP: "5.6.7.8", PresenceID: fmt.Sprintf("p-%d", idx),
			}
			lease, err := cache.Acquire(context.Background(), req)
			if err != nil {
				errs <- err
				return
			}
			if !lease.Allowed {
				errs <- fmt.Errorf("expected allowed lease")
			}
		}(i)
	}

	time.Sleep(30 * time.Millisecond)
	close(block)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent acquire error: %v", err)
	}
	if got := upstream.acquireHits.Load(); got != 1 {
		t.Fatalf("expected singleflight coalescing to 1 upstream acquire, got %d", got)
	}

	// Revocation must immediately evict cached entry and surface upstream denial.
	upstream.mu.Lock()
	upstream.allowed = false
	upstream.mu.Unlock()
	cache.InvalidateAccount("acct-burst")

	denied, err := cache.Acquire(context.Background(), entrypolicy.AdmissionRequest{
		EntryID: "entry-1", SubjectID: "sub-burst", CredentialVersion: "v1", ClientIP: "5.6.7.8", PresenceID: "after-revoke",
	})
	if err != nil {
		t.Fatalf("acquire after revoke failed: %v", err)
	}
	if denied.Allowed {
		t.Fatalf("expected denied lease after account revocation")
	}
}

func TestCachedAdmissionLocalBindingsZeroSyncRPCAndFailOpen(t *testing.T) {
	upstream := &stubAdmission{allowed: true, accountID: "acct-local", blockCh: make(chan struct{})}
	cache := NewCachedAdmission(upstream, 10*time.Minute)
	cache.SyncBindings([]entrypolicy.Binding{{
		EntryID:           "entry-1",
		SubjectID:         "sub-local",
		AccountID:         "acct-local",
		RouteID:           "route-local",
		CredentialVersion: "v1",
	}})

	// Even with upstream completely blocked (simulating control-plane outage),
	// cold-start Acquire must return immediately with zero synchronous RPCs.
	req := entrypolicy.AdmissionRequest{
		EntryID: "entry-1", SubjectID: "sub-local", CredentialVersion: "v1", ClientIP: "9.9.9.9", PresenceID: "cold-1",
	}
	lease, err := cache.Acquire(context.Background(), req)
	if err != nil || !lease.Allowed || lease.AccountID != "acct-local" || lease.RouteID != "route-local" {
		t.Fatalf("expected immediate local binding admission, got lease=%+v err=%v", lease, err)
	}

	// Revocation immediately denies locally without contacting upstream.
	cache.InvalidateAccount("acct-local")
	denied, err := cache.Acquire(context.Background(), req)
	if err != nil || denied.Allowed {
		t.Fatalf("expected immediate local denial after revocation, got lease=%+v err=%v", denied, err)
	}

	// Re-syncing bindings re-enables the account cleanly.
	cache.SyncBindings([]entrypolicy.Binding{{
		EntryID:           "entry-1",
		SubjectID:         "sub-local",
		AccountID:         "acct-local",
		RouteID:           "route-local",
		CredentialVersion: "v1",
	}})
	reallowed, err := cache.Acquire(context.Background(), req)
	if err != nil || !reallowed.Allowed {
		t.Fatalf("expected re-synced binding to re-allow, got lease=%+v err=%v", reallowed, err)
	}
	close(upstream.blockCh)
}
