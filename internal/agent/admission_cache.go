package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"routeweaver/internal/entrypolicy"
)

const (
	cachedLeasePrefix     = "cached-"
	admissionMaxEntries   = 10000
	admissionMaxSynthetic = 50000
	admissionCleanupEvery = time.Minute
	admissionRevokedTTL   = 60 * time.Second
)

type admissionCacheKey struct {
	entryID           string
	subjectID         string
	credentialVersion string
	clientIP          string
}

type admissionBindingKey struct {
	entryID           string
	subjectID         string
	credentialVersion string
}

type deniedBinding struct {
	until  time.Time
	reason string
}

type admissionCacheEntry struct {
	lease      entrypolicy.Lease
	cachedAt   time.Time
	expiresAt  time.Time
	refreshing bool
	nextRetry  time.Time
}

type admissionInflight struct {
	done  chan struct{}
	lease entrypolicy.Lease
	err   error
}

// CachedAdmission decouples the data plane from control-plane latency and
// outages. When local desired bindings are synced from entry-policy.json,
// every valid credential is admitted locally in microseconds with zero
// synchronous remote RPCs, while advisory quota/revocation checks run
// asynchronously in the background (fail-open on control-plane outages).
type CachedAdmission struct {
	upstream     entrypolicy.Admission
	ttl          time.Duration
	now          func() time.Time
	maxEntries   int
	maxSynthetic int
	ctx          context.Context
	cancel       context.CancelFunc

	mu                sync.Mutex
	closed            bool
	generation        uint64
	hasSyncedBindings bool
	lastCleanup       time.Time
	bindings          map[admissionBindingKey]entrypolicy.Binding
	revoked           map[string]time.Time
	deniedBindings    map[admissionBindingKey]deniedBinding
	entries           map[admissionCacheKey]*admissionCacheEntry
	inflight          map[admissionCacheKey]*admissionInflight
	synthetic         map[string]time.Time
	seq               atomic.Uint64
}

func NewCachedAdmission(upstream entrypolicy.Admission, ttl time.Duration) *CachedAdmission {
	ctx, cancel := context.WithCancel(context.Background())
	return &CachedAdmission{
		upstream:       upstream,
		ttl:            ttl,
		now:            time.Now,
		maxEntries:     admissionMaxEntries,
		maxSynthetic:   admissionMaxSynthetic,
		ctx:            ctx,
		cancel:         cancel,
		bindings:       make(map[admissionBindingKey]entrypolicy.Binding),
		revoked:        make(map[string]time.Time),
		deniedBindings: make(map[admissionBindingKey]deniedBinding),
		entries:        make(map[admissionCacheKey]*admissionCacheEntry),
		inflight:       make(map[admissionCacheKey]*admissionInflight),
		synthetic:      make(map[string]time.Time),
	}
}

// Close cancels the background lifecycle context so in-flight async refreshes
// and release calls stop promptly when the owning broker/driver shuts down.
func (c *CachedAdmission) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	c.closed = true
	cancel := c.cancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// SyncBindings updates the local authoritative binding table from the active
// desired entry-policy.json artifact. Accounts present in the newly synced
// bindings have any prior revocation cleared.
func (c *CachedAdmission) SyncBindings(bindings []entrypolicy.Binding) {
	if c == nil {
		return
	}
	next := make(map[admissionBindingKey]entrypolicy.Binding, len(bindings))
	activeAccounts := make(map[string]struct{}, len(bindings))
	for _, b := range bindings {
		key := admissionBindingKey{
			entryID:           b.EntryID,
			subjectID:         b.SubjectID,
			credentialVersion: b.CredentialVersion,
		}
		next[key] = b
		if b.AccountID != "" {
			activeAccounts[b.AccountID] = struct{}{}
		}
	}
	c.mu.Lock()
	c.generation++
	c.hasSyncedBindings = true
	c.bindings = next
	for k, e := range c.entries {
		bKey := admissionBindingKey{
			entryID:           k.entryID,
			subjectID:         k.subjectID,
			credentialVersion: k.credentialVersion,
		}
		b, ok := next[bKey]
		if !ok || e.lease.RouteID != b.RouteID || e.lease.AccountID != b.AccountID {
			delete(c.entries, k)
		}
	}
	for acct := range activeAccounts {
		delete(c.revoked, acct)
	}
	clear(c.deniedBindings)
	c.mu.Unlock()
}

func (c *CachedAdmission) maybeCleanupLocked(now time.Time) {
	maxEntries := c.maxEntries
	if maxEntries <= 0 {
		maxEntries = admissionMaxEntries
	}
	maxSynthetic := c.maxSynthetic
	if maxSynthetic <= 0 {
		maxSynthetic = admissionMaxSynthetic
	}
	needPeriodic := c.lastCleanup.IsZero() || now.Sub(c.lastCleanup) >= admissionCleanupEvery
	if !needPeriodic && len(c.entries) < maxEntries && len(c.synthetic) < maxSynthetic {
		return
	}
	c.lastCleanup = now

	// 1. Evict expired non-refreshing cache entries, then trim to capacity if needed.
	for k, e := range c.entries {
		if !e.refreshing && !now.Before(e.expiresAt) {
			delete(c.entries, k)
		}
	}
	if len(c.entries) >= maxEntries {
		target := maxEntries - max(1, maxEntries/10)
		for k, e := range c.entries {
			if len(c.entries) <= target {
				break
			}
			if !e.refreshing {
				delete(c.entries, k)
			}
		}
		// Hard cap fallback if refreshing entries still fill the table.
		for k := range c.entries {
			if len(c.entries) < maxEntries {
				break
			}
			delete(c.entries, k)
		}
	}

	// 2. Evict stale synthetic presence records, then trim to capacity if needed.
	syntheticTTL := entrypolicy.MaxLease
	if c.ttl > syntheticTTL {
		syntheticTTL = c.ttl
	}
	for id, createdAt := range c.synthetic {
		if now.Sub(createdAt) >= syntheticTTL {
			delete(c.synthetic, id)
		}
	}
	if len(c.synthetic) >= maxSynthetic {
		target := maxSynthetic - max(1, maxSynthetic/10)
		for id := range c.synthetic {
			if len(c.synthetic) <= target {
				break
			}
			delete(c.synthetic, id)
		}
	}

	// 3. Evict expired account revocation and per-binding denial entries.
	for acct, until := range c.revoked {
		if !now.Before(until) {
			delete(c.revoked, acct)
		}
	}
	for bk, d := range c.deniedBindings {
		if !now.Before(d.until) {
			delete(c.deniedBindings, bk)
		}
	}
}

func (c *CachedAdmission) Acquire(ctx context.Context, req entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	if c == nil || c.upstream == nil {
		return entrypolicy.Lease{}, fmt.Errorf("cached admission requires upstream authority")
	}
	if c.ttl <= 0 {
		return c.upstream.Acquire(ctx, req)
	}

	key := admissionCacheKey{
		entryID:           req.EntryID,
		subjectID:         req.SubjectID,
		credentialVersion: req.CredentialVersion,
		clientIP:          req.ClientIP,
	}
	bKey := admissionBindingKey{
		entryID:           req.EntryID,
		subjectID:         req.SubjectID,
		credentialVersion: req.CredentialVersion,
	}

	if req.Final {
		c.mu.Lock()
		_, isSynthetic := c.synthetic[req.PresenceID]
		if isSynthetic {
			delete(c.synthetic, req.PresenceID)
			var base entrypolicy.Lease
			if e, ok := c.entries[key]; ok {
				base = e.lease
			} else if b, ok := c.bindings[bKey]; ok {
				base = entrypolicy.Lease{AccountID: b.AccountID, RouteID: b.RouteID}
			}
			c.mu.Unlock()
			return c.syntheticLease(base, req.PresenceID, c.now()), nil
		}
		c.mu.Unlock()
		return c.upstream.Acquire(ctx, req)
	}

	now := c.now()
	c.mu.Lock()
	c.maybeCleanupLocked(now)

	// 1. Local authoritative binding fast-path: 0 synchronous remote RPCs even on cold start.
	if b, ok := c.bindings[bKey]; ok {
		if until, isRevoked := c.revoked[b.AccountID]; isRevoked {
			if now.Before(until) {
				c.mu.Unlock()
				return entrypolicy.Lease{Allowed: false, AccountID: b.AccountID, RouteID: b.RouteID, Reason: "account revoked"}, nil
			}
			delete(c.revoked, b.AccountID)
		}
		if d, isDenied := c.deniedBindings[bKey]; isDenied {
			if now.Before(d.until) {
				c.mu.Unlock()
				reason := d.reason
				if reason == "" {
					reason = "binding denied"
				}
				return entrypolicy.Lease{Allowed: false, AccountID: b.AccountID, RouteID: b.RouteID, Reason: reason}, nil
			}
			delete(c.deniedBindings, bKey)
		}
		e, hasEntry := c.entries[key]
		var base entrypolicy.Lease
		needRefresh := false
		if hasEntry {
			base = e.lease
			if now.Sub(e.cachedAt) >= c.ttl/2 && !e.refreshing && !now.Before(e.nextRetry) {
				e.refreshing = true
				needRefresh = true
			}
		} else {
			base = entrypolicy.Lease{
				Allowed:   true,
				AccountID: b.AccountID,
				RouteID:   b.RouteID,
			}
			c.entries[key] = &admissionCacheEntry{
				lease:      cloneLease(base),
				cachedAt:   now,
				expiresAt:  now.Add(c.ttl),
				refreshing: true,
			}
			needRefresh = true
		}
		if req.PresenceID != "" {
			c.synthetic[req.PresenceID] = now
		}
		gen := c.generation
		closed := c.closed
		c.mu.Unlock()
		if needRefresh && !closed {
			go c.refreshAsync(key, b.AccountID, req, gen)
		}
		return c.syntheticLease(base, req.PresenceID, now), nil
	}

	// 2. Fallback cache hit when bindings were not explicitly synced.
	if !c.hasSyncedBindings {
		if e, ok := c.entries[key]; ok && now.Before(e.expiresAt) {
			base := e.lease
			if req.PresenceID != "" {
				c.synthetic[req.PresenceID] = now
			}
			needRefresh := now.Sub(e.cachedAt) >= c.ttl/2 && !e.refreshing && !now.Before(e.nextRetry)
			if needRefresh {
				e.refreshing = true
			}
			gen := c.generation
			closed := c.closed
			c.mu.Unlock()
			if needRefresh && !closed {
				go c.refreshAsync(key, base.AccountID, req, gen)
			}
			return c.syntheticLease(base, req.PresenceID, now), nil
		}
	}

	// 3. Coalesce concurrent cold-cache misses into one upstream RPC.
	if call, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
		case <-ctx.Done():
			return entrypolicy.Lease{}, ctx.Err()
		}
		if call.err != nil {
			return entrypolicy.Lease{}, call.err
		}
		if !call.lease.Allowed {
			return cloneLease(call.lease), nil
		}
		now = c.now()
		c.mu.Lock()
		c.maybeCleanupLocked(now)
		if req.PresenceID != "" {
			c.synthetic[req.PresenceID] = now
		}
		c.mu.Unlock()
		return c.syntheticLease(call.lease, req.PresenceID, now), nil
	}

	call := &admissionInflight{done: make(chan struct{})}
	c.inflight[key] = call
	gen := c.generation
	c.mu.Unlock()

	lease, err := c.upstream.Acquire(ctx, req)
	fetchedAt := c.now()

	c.mu.Lock()
	delete(c.inflight, key)
	if err == nil && !c.closed && c.generation == gen {
		c.maybeCleanupLocked(fetchedAt)
		if lease.Allowed {
			c.entries[key] = &admissionCacheEntry{
				lease:     cloneLease(lease),
				cachedAt:  fetchedAt,
				expiresAt: fetchedAt.Add(c.ttl),
			}
		} else {
			delete(c.entries, key)
		}
	}
	c.mu.Unlock()

	call.lease = lease
	call.err = err
	close(call.done)
	return lease, err
}

func (c *CachedAdmission) Release(ctx context.Context, leaseID string) error {
	if strings.HasPrefix(leaseID, cachedLeasePrefix) {
		presenceID := strings.TrimPrefix(leaseID, cachedLeasePrefix)
		c.mu.Lock()
		delete(c.synthetic, presenceID)
		c.mu.Unlock()
		return nil
	}
	return c.upstream.Release(ctx, leaseID)
}

// InvalidateAccount immediately evicts all cached leases belonging to accountID
// and marks the account revoked locally until a newer desired binding re-enables it.
func (c *CachedAdmission) InvalidateAccount(accountID string) {
	if c == nil || accountID == "" {
		return
	}
	now := c.now()
	c.mu.Lock()
	c.generation++
	c.revoked[accountID] = now.Add(admissionRevokedTTL)
	for k, e := range c.entries {
		if e.lease.AccountID == accountID {
			delete(c.entries, k)
		}
	}
	c.mu.Unlock()
}

func (c *CachedAdmission) refreshAsync(key admissionCacheKey, accountID string, origReq entrypolicy.AdmissionRequest, gen uint64) {
	refreshCtx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
	defer cancel()

	probe := entrypolicy.AdmissionRequest{
		EntryID:           origReq.EntryID,
		SubjectID:         origReq.SubjectID,
		CredentialVersion: origReq.CredentialVersion,
		ClientIP:          origReq.ClientIP,
		PresenceID:        fmt.Sprintf("cache-refresh-%d", c.seq.Add(1)),
	}
	lease, err := c.upstream.Acquire(refreshCtx, probe)
	now := c.now()

	c.mu.Lock()
	if c.closed || c.generation != gen {
		closed := c.closed
		if !closed {
			if e, ok := c.entries[key]; ok {
				e.refreshing = false
			}
		}
		c.mu.Unlock()
		if !closed && err == nil && lease.Allowed {
			c.closeRefreshProbeAsync(probe)
		}
		return
	}
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if err != nil {
		// Fail-open on transient control-plane network errors: keep serving locally.
		if ok {
			e.refreshing = false
			e.nextRetry = now.Add(30 * time.Second)
		}
		return
	}
	bKey := admissionBindingKey{
		entryID:           key.entryID,
		subjectID:         key.subjectID,
		credentialVersion: key.credentialVersion,
	}
	if lease.Allowed {
		if lease.AccountID != "" {
			delete(c.revoked, lease.AccountID)
		}
		delete(c.deniedBindings, bKey)
		c.maybeCleanupLocked(now)
		c.entries[key] = &admissionCacheEntry{
			lease:     cloneLease(lease),
			cachedAt:  now,
			expiresAt: now.Add(c.ttl),
		}
		c.closeRefreshProbeAsync(probe)
		return
	}
	// Transient connection/capacity limits must not revoke the account locally.
	if isTransientAdmissionDenial(lease.Reason) {
		if ok {
			e.refreshing = false
			e.nextRetry = now.Add(30 * time.Second)
		}
		return
	}
	if isAccountLevelAdmissionDenial(lease.Reason) {
		// Explicit account-level control-plane denial revokes locally with a bounded TTL.
		if accountID != "" {
			c.revoked[accountID] = now.Add(admissionRevokedTTL)
		} else if lease.AccountID != "" {
			c.revoked[lease.AccountID] = now.Add(admissionRevokedTTL)
		}
	} else {
		// Per-entry / per-route / per-binding denials (e.g. deployment-unverified,
		// credential-revoked, route-not-entitled) must not poison other healthy
		// entries belonging to the same account.
		c.deniedBindings[bKey] = deniedBinding{
			until:  now.Add(admissionRevokedTTL),
			reason: lease.Reason,
		}
	}
	delete(c.entries, key)
}

func (c *CachedAdmission) closeRefreshProbeAsync(probe entrypolicy.AdmissionRequest) {
	finalProbe := probe
	finalProbe.Final = true
	finalProbe.AdmittedBytes = 0
	go func() {
		relCtx, relCancel := context.WithTimeout(c.ctx, 5*time.Second)
		defer relCancel()
		_, _ = c.upstream.Acquire(relCtx, finalProbe)
	}()
}

func isTransientAdmissionDenial(reason string) bool {
	switch strings.TrimSpace(strings.ToLower(reason)) {
	case "ip-limit", "connection-limit", "presence-capacity", "quota-budget-pending", "accounting-pending":
		return true
	default:
		return false
	}
}

func isAccountLevelAdmissionDenial(reason string) bool {
	switch strings.TrimSpace(strings.ToLower(reason)) {
	case "disabled", "paused", "expired", "exhausted", "ambiguous", "service-missing", "unassigned", "not-started", "account revoked":
		return true
	default:
		return false
	}
}

func (c *CachedAdmission) syntheticLease(base entrypolicy.Lease, presenceID string, now time.Time) entrypolicy.Lease {
	out := cloneLease(base)
	out.Allowed = true
	if presenceID != "" {
		out.LeaseID = cachedLeasePrefix + presenceID
	} else {
		out.LeaseID = fmt.Sprintf("%s%d", cachedLeasePrefix, c.seq.Add(1))
	}
	out.ExpiresAt = now.Add(entrypolicy.MaxLease)
	return out
}

func cloneLease(in entrypolicy.Lease) entrypolicy.Lease {
	out := in
	if in.ByteBudget != nil {
		v := *in.ByteBudget
		out.ByteBudget = &v
	}
	return out
}
