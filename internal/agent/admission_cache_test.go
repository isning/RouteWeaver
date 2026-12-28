package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routeweaver/internal/entrypolicy"
)

type stubAdmission struct {
	mu          sync.Mutex
	allowed     bool
	reason      string
	accountID   string
	reqs        []entrypolicy.AdmissionRequest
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
	s.reqs = append(s.reqs, req)
	allowed := s.allowed
	reason := s.reason
	accountID := s.accountID
	s.mu.Unlock()
	budget := uint64(1 << 30)
	return entrypolicy.Lease{
		Allowed:      allowed,
		Reason:       reason,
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

	// Second connection from same credential + client IP must hit local cache without inheriting probe ByteBudget.
	req2 := req1
	req2.PresenceID = "p2"
	l2, err := cache.Acquire(context.Background(), req2)
	if err != nil || !l2.Allowed || l2.LeaseID != "cached-p2" || l2.ByteBudget != nil {
		t.Fatalf("cached acquire mismatch: lease=%+v err=%v", l2, err)
	}
	if upstream.acquireHits.Load() != 1 {
		t.Fatalf("expected cached acquire to skip upstream, hits=%d", upstream.acquireHits.Load())
	}

	// Zero-byte Final report and release for synthetic lease must stay local.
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

func TestCachedAdmissionGenerationDropsStaleRefreshAndBoundsMemory(t *testing.T) {
	block := make(chan struct{})
	upstream := &stubAdmission{allowed: false, accountID: "acct-race", blockCh: block}
	cache := NewCachedAdmission(upstream, 10*time.Minute)
	defer cache.Close()
	baseNow := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	cache.now = func() time.Time { return baseNow }

	binding := []entrypolicy.Binding{{
		EntryID:           "entry-1",
		SubjectID:         "sub-race",
		AccountID:         "acct-race",
		RouteID:           "route-1",
		CredentialVersion: "v1",
	}}
	cache.SyncBindings(binding)

	req := entrypolicy.AdmissionRequest{
		EntryID: "entry-1", SubjectID: "sub-race", CredentialVersion: "v1", ClientIP: "1.1.1.1", PresenceID: "p-race",
	}
	// Triggers background refreshAsync that blocks on `block` and will return Allowed=false.
	if lease, err := cache.Acquire(context.Background(), req); err != nil || !lease.Allowed {
		t.Fatalf("cold local binding failed: %+v %v", lease, err)
	}
	// Wait until refreshAsync is in-flight.
	for upstream.acquireHits.Load() == 0 {
		time.Sleep(time.Millisecond)
	}

	// Revoke and then re-enable via SyncBindings (bumping generation).
	cache.InvalidateAccount("acct-race")
	cache.SyncBindings(binding)

	// Unblock the stale refreshAsync returning Allowed=false; it must be discarded.
	close(block)
	time.Sleep(30 * time.Millisecond)

	// Account must remain allowed because the stale denial belonged to an older generation.
	lease, err := cache.Acquire(context.Background(), req)
	if err != nil || !lease.Allowed {
		t.Fatalf("stale refreshAsync overwrote newer generation: lease=%+v err=%v", lease, err)
	}

	// Verify capacity bounds for entries and synthetic maps.
	cache.maxEntries = 10
	cache.maxSynthetic = 10
	for i := 0; i < 30; i++ {
		r := req
		r.ClientIP = fmt.Sprintf("10.0.0.%d", i)
		r.PresenceID = fmt.Sprintf("pres-%d", i)
		if _, err := cache.Acquire(context.Background(), r); err != nil {
			t.Fatalf("bounded acquire %d failed: %v", i, err)
		}
	}
	cache.mu.Lock()
	entriesLen := len(cache.entries)
	syntheticLen := len(cache.synthetic)
	cache.mu.Unlock()
	if entriesLen > 10 || syntheticLen > 10 {
		t.Fatalf("cache maps exceeded bounds: entries=%d synthetic=%d", entriesLen, syntheticLen)
	}
}

func TestCachedAdmissionRefreshProbeClosesWithFinalZeroAndHandlesTransientDenialsAndRouteSwitch(t *testing.T) {
	upstream := &stubAdmission{allowed: true, accountID: "acct-1"}
	cache := NewCachedAdmission(upstream, 10*time.Minute)
	defer cache.Close()
	baseNow := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	cache.now = func() time.Time { return baseNow }

	cache.SyncBindings([]entrypolicy.Binding{{
		EntryID:           "entry-1",
		SubjectID:         "sub-1",
		AccountID:         "acct-1",
		RouteID:           "route-1",
		CredentialVersion: "v1",
	}})

	req := entrypolicy.AdmissionRequest{
		EntryID: "entry-1", SubjectID: "sub-1", CredentialVersion: "v1", ClientIP: "1.2.3.4", PresenceID: "p-1",
	}
	if l, err := cache.Acquire(context.Background(), req); err != nil || !l.Allowed {
		t.Fatalf("initial acquire failed: %+v %v", l, err)
	}

	// Wait for refreshAsync probe + Final=true close call.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		upstream.mu.Lock()
		n := len(upstream.reqs)
		upstream.mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	upstream.mu.Lock()
	reqs := append([]entrypolicy.AdmissionRequest(nil), upstream.reqs...)
	upstream.mu.Unlock()
	if len(reqs) < 2 || reqs[0].Final || !reqs[1].Final || reqs[1].AdmittedBytes != 0 || reqs[0].PresenceID != reqs[1].PresenceID {
		t.Fatalf("expected refresh probe followed by Final=true AdmittedBytes=0 with same PresenceID, got %+v", reqs)
	}
	if upstream.releaseHits.Load() != 0 {
		t.Fatalf("expected refresh probe to close via Final Acquire instead of Release, got %d releases", upstream.releaseHits.Load())
	}

	// Transient denial (ip-limit / quota-budget-pending) must NOT revoke the account.
	for _, reason := range []string{"ip-limit", "connection-limit", "presence-capacity", "quota-budget-pending"} {
		upstream.mu.Lock()
		upstream.allowed = false
		upstream.reason = reason
		upstream.mu.Unlock()
		baseNow = baseNow.Add(6 * time.Minute)
		if l, err := cache.Acquire(context.Background(), req); err != nil || !l.Allowed {
			t.Fatalf("acquire triggering %s failed: %+v %v", reason, l, err)
		}
		time.Sleep(25 * time.Millisecond)
		if l, err := cache.Acquire(context.Background(), req); err != nil || !l.Allowed {
			t.Fatalf("transient denial %s must not revoke account: %+v %v", reason, l, err)
		}
	}

	// Account-level revocation revokes locally and auto-recovers after 60s TTL.
	upstream.mu.Lock()
	upstream.allowed = false
	upstream.reason = "disabled"
	upstream.mu.Unlock()
	baseNow = baseNow.Add(6 * time.Minute)
	if _, err := cache.Acquire(context.Background(), req); err != nil {
		t.Fatalf("acquire triggering disabled failed: %v", err)
	}
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		l, err := cache.Acquire(context.Background(), req)
		if err == nil && !l.Allowed {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if l, err := cache.Acquire(context.Background(), req); err != nil || l.Allowed {
		t.Fatalf("expected local revocation on disabled, got %+v %v", l, err)
	}
	// Advance past 60s revocation TTL -> should auto-recover locally.
	upstream.mu.Lock()
	upstream.allowed = true
	upstream.reason = ""
	upstream.mu.Unlock()
	baseNow = baseNow.Add(61 * time.Second)
	if l, err := cache.Acquire(context.Background(), req); err != nil || !l.Allowed {
		t.Fatalf("expected revocation TTL auto-recovery, got %+v %v", l, err)
	}

	// Route switch in SyncBindings evicts stale cache entry immediately.
	cache.SyncBindings([]entrypolicy.Binding{{
		EntryID:           "entry-1",
		SubjectID:         "sub-1",
		AccountID:         "acct-1",
		RouteID:           "route-2",
		CredentialVersion: "v1",
	}})
	if l, err := cache.Acquire(context.Background(), req); err != nil || !l.Allowed || l.RouteID != "route-2" {
		t.Fatalf("expected new route-2 after SyncBindings, got %+v %v", l, err)
	}

	// Removing binding in SyncBindings disables stale fallback cache hit.
	upstream.mu.Lock()
	upstream.allowed = false
	upstream.reason = "entry-not-bound"
	upstream.mu.Unlock()
	cache.SyncBindings(nil)
	if l, err := cache.Acquire(context.Background(), req); err != nil || l.Allowed {
		t.Fatalf("expected removed binding to bypass stale fallback cache and deny, got %+v %v", l, err)
	}
}

func TestCachedAdmissionBindingDenialDoesNotRevokeOtherAccountEntries(t *testing.T) {
	upstream := &stubAdmission{allowed: false, reason: "deployment-unverified", accountID: "acct-shared"}
	cache := NewCachedAdmission(upstream, 10*time.Minute)
	defer cache.Close()
	baseNow := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	cache.now = func() time.Time { return baseNow }

	bindings := []entrypolicy.Binding{
		{EntryID: "entry-hy2", SubjectID: "sub-hy2", AccountID: "acct-shared", RouteID: "route-hy2", CredentialVersion: "v1"},
		{EntryID: "entry-reality", SubjectID: "sub-reality", AccountID: "acct-shared", RouteID: "route-reality", CredentialVersion: "v1"},
	}
	cache.SyncBindings(bindings)

	hy2Req := entrypolicy.AdmissionRequest{
		EntryID: "entry-hy2", SubjectID: "sub-hy2", CredentialVersion: "v1", ClientIP: "1.2.3.4", PresenceID: "p-hy2-1",
	}
	realityReq := entrypolicy.AdmissionRequest{
		EntryID: "entry-reality", SubjectID: "sub-reality", CredentialVersion: "v1", ClientIP: "1.2.3.4", PresenceID: "p-reality-1",
	}

	if l, err := cache.Acquire(context.Background(), hy2Req); err != nil || !l.Allowed {
		t.Fatalf("cold hy2 acquire failed: %+v %v", l, err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		l, err := cache.Acquire(context.Background(), hy2Req)
		if err == nil && !l.Allowed {
			if l.Reason != "deployment-unverified" {
				t.Fatalf("expected deployment-unverified reason, got %q", l.Reason)
			}
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if l, err := cache.Acquire(context.Background(), hy2Req); err != nil || l.Allowed {
		t.Fatalf("expected entry-hy2 to be denied locally, got %+v %v", l, err)
	}

	upstream.mu.Lock()
	upstream.allowed = true
	upstream.reason = ""
	upstream.mu.Unlock()
	if l, err := cache.Acquire(context.Background(), realityReq); err != nil || !l.Allowed {
		t.Fatalf("binding-level denial on entry-hy2 poisoned sibling entry-reality: %+v %v", l, err)
	}

	cache.SyncBindings(bindings)
	if l, err := cache.Acquire(context.Background(), hy2Req); err != nil || !l.Allowed {
		t.Fatalf("expected SyncBindings to clear binding denial, got %+v %v", l, err)
	}
}

type chunkedQuotaAuthority struct {
	mu          sync.Mutex
	chunk       uint64
	quota       uint64
	consumed    uint64
	anomalies   int
	grantedByID map[string]uint64
	settledByID map[string]uint64
	closedByID  map[string]bool
	settledUp   map[string]uint64
	settledDown map[string]uint64
}

func (a *chunkedQuotaAuthority) Acquire(_ context.Context, req entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.grantedByID == nil {
		a.grantedByID = make(map[string]uint64)
		a.settledByID = make(map[string]uint64)
		a.closedByID = make(map[string]bool)
		a.settledUp = make(map[string]uint64)
		a.settledDown = make(map[string]uint64)
	}
	granted, exists := a.grantedByID[req.PresenceID]
	settled := a.settledByID[req.PresenceID]
	if !exists && req.AdmittedBytes > 0 {
		a.anomalies++
		return entrypolicy.Lease{}, fmt.Errorf("admitted bytes without prior upstream budget")
	}
	if exists && req.AdmittedBytes > granted {
		a.anomalies++
		return entrypolicy.Lease{}, fmt.Errorf("admitted bytes %d exceeded granted %d", req.AdmittedBytes, granted)
	}
	if req.AdmittedBytes < settled {
		a.anomalies++
		return entrypolicy.Lease{}, fmt.Errorf("regressing admitted bytes")
	}
	if req.DirectionsKnown && req.UploadBytes+req.DownloadBytes != req.AdmittedBytes {
		a.anomalies++
		return entrypolicy.Lease{}, fmt.Errorf("directional mismatch")
	}
	delta := req.AdmittedBytes - settled
	a.consumed += delta
	settled = req.AdmittedBytes
	a.settledByID[req.PresenceID] = settled
	if req.DirectionsKnown {
		a.settledUp[req.PresenceID] = req.UploadBytes
		a.settledDown[req.PresenceID] = req.DownloadBytes
	}
	if req.Final {
		a.closedByID[req.PresenceID] = true
		return entrypolicy.Lease{Allowed: false, Reason: "presence-closed", LeaseID: "real-" + req.PresenceID, AccountID: "acct-finite", RouteID: "route-finite"}, nil
	}
	outstanding := uint64(0)
	for id, g := range a.grantedByID {
		if !a.closedByID[id] && g > a.settledByID[id] {
			outstanding += g - a.settledByID[id]
		}
	}
	available := uint64(0)
	if a.quota > a.consumed+outstanding {
		available = a.quota - a.consumed - outstanding
	}
	rem := uint64(0)
	if granted > settled {
		rem = granted - settled
	}
	add := uint64(0)
	if rem < a.chunk {
		add = min(a.chunk-rem, available)
	}
	granted += add
	a.grantedByID[req.PresenceID] = granted
	if granted == settled {
		return entrypolicy.Lease{Allowed: false, Reason: "exhausted", LeaseID: "real-" + req.PresenceID, AccountID: "acct-finite", RouteID: "route-finite"}, nil
	}
	budget := granted
	return entrypolicy.Lease{
		Allowed:    true,
		LeaseID:    "real-" + req.PresenceID,
		AccountID:  "acct-finite",
		RouteID:    "route-finite",
		ExpiresAt:  time.Now().Add(entrypolicy.MaxLease),
		ByteBudget: &budget,
	}, nil
}

func (a *chunkedQuotaAuthority) Release(_ context.Context, _ string) error { return nil }

func TestCachedAdmissionSettlesMultiChunkFiniteQuotaAndNeverCapsAtOneMiB(t *testing.T) {
	const oneMiB = uint64(1 << 20)
	authority := &chunkedQuotaAuthority{chunk: oneMiB, quota: 4 * oneMiB}
	cache := NewCachedAdmission(authority, 10*time.Minute)
	baseNow := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	cache.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return baseNow
	}

	cache.SyncBindings([]entrypolicy.Binding{{
		EntryID: "entry-1", SubjectID: "sub-1", AccountID: "acct-finite", RouteID: "route-finite", CredentialVersion: "v1",
	}})

	req := entrypolicy.AdmissionRequest{
		EntryID: "entry-1", SubjectID: "sub-1", CredentialVersion: "v1", ClientIP: "203.0.113.7", PresenceID: "flow-long",
		DirectionsKnown: true,
	}
	// Initial 0-RTT acquire must NOT carry a 1 MiB ByteBudget cap, even after refreshAsync populates cache.entries.
	l0, err := cache.Acquire(context.Background(), req)
	if err != nil || !l0.Allowed || l0.ByteBudget != nil {
		t.Fatalf("expected uncapped local lease, got %+v err=%v", l0, err)
	}
	time.Sleep(30 * time.Millisecond)

	// Simulate long-lived (>15m) connection renewing with 2.5 MiB and closing at 3.5 MiB (> 1 MiB chunk).
	nowMu.Lock()
	baseNow = baseNow.Add(15 * time.Minute)
	nowMu.Unlock()

	renew := req
	renew.AdmittedBytes = 2*oneMiB + oneMiB/2
	renew.UploadBytes = oneMiB / 2
	renew.DownloadBytes = 2 * oneMiB
	l1, err := cache.Acquire(context.Background(), renew)
	if err != nil || !l1.Allowed || l1.ByteBudget != nil {
		t.Fatalf("renewal >1MiB must stay allowed without 1MiB cap: %+v err=%v", l1, err)
	}

	finalReq := req
	finalReq.AdmittedBytes = 3*oneMiB + oneMiB/2
	finalReq.UploadBytes = oneMiB
	finalReq.DownloadBytes = 2*oneMiB + oneMiB/2
	finalReq.Final = true
	if _, err := cache.Acquire(context.Background(), finalReq); err != nil {
		t.Fatalf("final settlement acquire failed: %v", err)
	}

	// Close drains in-flight settlements deterministically.
	if err := cache.Close(); err != nil {
		t.Fatal(err)
	}

	authority.mu.Lock()
	defer authority.mu.Unlock()
	if authority.anomalies != 0 {
		t.Fatalf("expected 0 upstream budget anomalies, got %d", authority.anomalies)
	}
	for id := range authority.grantedByID {
		if strings.HasPrefix(id, "cache-refresh-") && !authority.closedByID[id] {
			t.Fatalf("refresh probe %s left unclosed", id)
		}
	}
	if got := authority.settledByID["flow-long"]; got != finalReq.AdmittedBytes {
		t.Fatalf("settled bytes = %d, want %d", got, finalReq.AdmittedBytes)
	}
	if !authority.closedByID["flow-long"] {
		t.Fatalf("expected flow-long upstream budget to be closed on Final")
	}
	if authority.settledUp["flow-long"] != finalReq.UploadBytes || authority.settledDown["flow-long"] != finalReq.DownloadBytes {
		t.Fatalf("directional settlement mismatch: up=%d down=%d", authority.settledUp["flow-long"], authority.settledDown["flow-long"])
	}
}

type boundaryQuotaAuthority struct {
	mu           sync.Mutex
	rotateNext   bool
	denialReason string
	reqs         []entrypolicy.AdmissionRequest
}

func (a *boundaryQuotaAuthority) Acquire(_ context.Context, req entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reqs = append(a.reqs, req)
	if a.denialReason != "" {
		reason := a.denialReason
		a.denialReason = ""
		return entrypolicy.Lease{Allowed: false, Reason: reason, AccountID: "acct-b", RouteID: "route-b"}, nil
	}
	if a.rotateNext && !strings.Contains(req.PresenceID, "-r") && !strings.HasPrefix(req.PresenceID, "cache-refresh-") {
		a.rotateNext = false
		return entrypolicy.Lease{Allowed: false, Reason: "policy-boundary-reconnect", AccountID: "acct-b", RouteID: "route-b"}, nil
	}
	return entrypolicy.Lease{
		Allowed:   true,
		LeaseID:   "real-" + req.PresenceID,
		AccountID: "acct-b",
		RouteID:   "route-b",
		ExpiresAt: time.Now().Add(entrypolicy.MaxLease),
	}, nil
}

func (a *boundaryQuotaAuthority) Release(_ context.Context, _ string) error { return nil }

func TestCachedAdmissionTransientDenialsBoundaryRotationAndIdleKeepalive(t *testing.T) {
	authority := &boundaryQuotaAuthority{}
	cache := NewCachedAdmission(authority, 10*time.Minute)
	baseNow := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	cache.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return baseNow
	}

	// Non-unicast ClientIP must be rejected immediately before cache lookup.
	for _, badIP := range []string{"0.0.0.0", "224.0.0.1", "255.255.255.255", "::", "fe80::1%eth0"} {
		denied, err := cache.Acquire(context.Background(), entrypolicy.AdmissionRequest{
			EntryID: "entry-1", SubjectID: "sub-b", CredentialVersion: "v1", ClientIP: badIP, PresenceID: "bad-ip",
		})
		if err != nil || denied.Allowed {
			t.Fatalf("expected non-unicast client IP %q to be denied, got lease=%+v err=%v", badIP, denied, err)
		}
	}

	cache.SyncBindings([]entrypolicy.Binding{{
		EntryID: "entry-1", SubjectID: "sub-b", AccountID: "acct-b", RouteID: "route-b", CredentialVersion: "v1",
	}})

	// Transient "quota-reserved" during refresh probe must NOT revoke the account locally.
	authority.mu.Lock()
	authority.denialReason = "quota-reserved"
	authority.mu.Unlock()
	baseReq := entrypolicy.AdmissionRequest{
		EntryID: "entry-1", SubjectID: "sub-b", CredentialVersion: "v1", ClientIP: "198.51.100.10", PresenceID: "flow-cycle",
		DirectionsKnown: true,
	}
	if l, err := cache.Acquire(context.Background(), baseReq); err != nil || !l.Allowed {
		t.Fatalf("initial local acquire failed: %+v err=%v", l, err)
	}
	time.Sleep(30 * time.Millisecond)
	if l, err := cache.Acquire(context.Background(), baseReq); err != nil || !l.Allowed {
		t.Fatalf("transient quota-reserved wrongly revoked account locally: %+v err=%v", l, err)
	}

	// Settle initial 1024 bytes on flow-cycle so pres.openedUpstream == true.
	step1 := baseReq
	step1.AdmittedBytes = 1024
	step1.UploadBytes = 256
	step1.DownloadBytes = 768
	if _, err := cache.Acquire(context.Background(), step1); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)

	// Idle keep-alive (> RenewInterval with zero new bytes) must trigger an upstream sync.
	authority.mu.Lock()
	beforeIdleCount := len(authority.reqs)
	authority.mu.Unlock()
	nowMu.Lock()
	baseNow = baseNow.Add(entrypolicy.RenewInterval + time.Second)
	nowMu.Unlock()
	if _, err := cache.Acquire(context.Background(), step1); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	authority.mu.Lock()
	afterIdleCount := len(authority.reqs)
	authority.rotateNext = true
	authority.mu.Unlock()
	if afterIdleCount <= beforeIdleCount {
		t.Fatalf("expected idle keep-alive to trigger upstream renewal, reqs stayed at %d", afterIdleCount)
	}

	// Cycle boundary ("policy-boundary-reconnect") on mid-stream renewal settles 1536 on flow-cycle,
	// rotates sub-presence in-place (%s-r1) with watermark 1536 (384/1152), and settles subsequent delta 2048 (512/1536) without revoking.
	step2 := baseReq
	step2.AdmittedBytes = 1536
	step2.UploadBytes = 384
	step2.DownloadBytes = 1152
	if l, err := cache.Acquire(context.Background(), step2); err != nil || !l.Allowed {
		t.Fatalf("step2 acquire failed: %+v err=%v", l, err)
	}
	time.Sleep(30 * time.Millisecond)

	finalReq := baseReq
	finalReq.AdmittedBytes = 3584
	finalReq.UploadBytes = 896
	finalReq.DownloadBytes = 2688
	finalReq.Final = true
	if _, err := cache.Acquire(context.Background(), finalReq); err != nil {
		t.Fatal(err)
	}
	if err := cache.Close(); err != nil {
		t.Fatal(err)
	}

	authority.mu.Lock()
	defer authority.mu.Unlock()
	var sawRotated bool
	for _, r := range authority.reqs {
		if r.PresenceID == "flow-cycle-r1" && r.AdmittedBytes == 2048 && r.UploadBytes == 512 && r.DownloadBytes == 1536 {
			sawRotated = true
		}
	}
	if !sawRotated {
		t.Fatalf("expected rotated sub-presence flow-cycle-r1 with delta 2048 (512/1536), got reqs=%+v", authority.reqs)
	}
}

func TestCachedAdmissionIdleSweepFinalizesAndRotatesUpstreamPresence(t *testing.T) {
	var nowMu sync.Mutex
	baseNow := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	authority := &boundaryQuotaAuthority{}
	cache := NewCachedAdmission(authority, 10*time.Minute)
	defer cache.Close()
	cache.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return baseNow
	}
	cache.SyncBindings([]entrypolicy.Binding{{
		EntryID:           "ep-us-hy2",
		SubjectID:         "sub-1",
		CredentialVersion: "v1",
		AccountID:         "admin",
		RouteID:           "pub-us-hy2",
	}})

	req := entrypolicy.AdmissionRequest{
		EntryID:           "ep-us-hy2",
		SubjectID:         "sub-1",
		CredentialVersion: "v1",
		ClientIP:          "198.51.100.10",
		PresenceID:        "idle-flow",
		DirectionsKnown:   true,
		AdmittedBytes:     2048,
		UploadBytes:       512,
		DownloadBytes:     1536,
	}
	if l, err := cache.Acquire(context.Background(), req); err != nil || !l.Allowed {
		t.Fatalf("initial acquire: %+v %v", l, err)
	}
	time.Sleep(30 * time.Millisecond)

	// Flow sits completely idle past RenewInterval (no new Acquire calls from sing-box).
	nowMu.Lock()
	baseNow = baseNow.Add(entrypolicy.RenewInterval + 2*time.Second)
	nowMu.Unlock()
	cache.sweepIdlePresences()
	time.Sleep(30 * time.Millisecond)

	authority.mu.Lock()
	var sawIdleFinal bool
	for _, r := range authority.reqs {
		if r.PresenceID == "idle-flow" && r.Final && r.AdmittedBytes == 2048 {
			sawIdleFinal = true
		}
	}
	authority.mu.Unlock()
	if !sawIdleFinal {
		t.Fatalf("expected idle sweep to finalize upstream presence idle-flow at 2048, got %+v", authority.reqs)
	}

	// Flow wakes up minutes later and transfers 1024 more bytes (total 3072).
	nowMu.Lock()
	baseNow = baseNow.Add(3 * time.Minute)
	nowMu.Unlock()
	req2 := req
	req2.AdmittedBytes = 3072
	req2.UploadBytes = 1024
	req2.DownloadBytes = 2048
	req2.Final = true
	if l, err := cache.Acquire(context.Background(), req2); err != nil || !l.Allowed {
		t.Fatalf("resumed acquire: %+v %v", l, err)
	}
	time.Sleep(30 * time.Millisecond)

	authority.mu.Lock()
	defer authority.mu.Unlock()
	var sawResumedRotated bool
	for _, r := range authority.reqs {
		if r.PresenceID == "idle-flow-r1" && r.Final && r.AdmittedBytes == 1024 && r.UploadBytes == 512 && r.DownloadBytes == 512 {
			sawResumedRotated = true
		}
	}
	if !sawResumedRotated {
		t.Fatalf("expected resumed flow to open idle-flow-r1 with delta 1024 (512/512), got %+v", authority.reqs)
	}
}
