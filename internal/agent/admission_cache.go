package agent

import (
	"context"
	"fmt"
	"net/netip"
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

type syntheticPresence struct {
	createdAt time.Time
	lastSeen  time.Time
	accountID string
	bKey      admissionBindingKey
	key       admissionCacheKey
	baseReq   entrypolicy.AdmissionRequest

	settling         bool
	openedUpstream   bool
	upstreamClosed   bool
	unlimited        bool
	lastUpstreamSync time.Time
	upstreamRotation uint64
	baseSettled      uint64
	baseUpload       uint64
	baseDownload     uint64
	upstreamGranted  uint64
	upstreamSettled  uint64
	settledUpload    uint64
	settledDownload  uint64

	hasPendingStep  bool
	pendingStep     uint64
	pendingStepUp   uint64
	pendingStepDown uint64

	targetBytes      uint64
	targetUpload     uint64
	targetDownload   uint64
	targetDirKnown   bool
	targetFinal      bool
	releasePending   bool
	idleClosePending bool
}

// CachedAdmission decouples the data plane from control-plane latency and
// outages. When local desired bindings are synced from entry-policy.json,
// every valid credential is admitted locally in microseconds with zero
// synchronous remote RPCs, while advisory quota/revocation checks and
// monotonic byte-budget settlements run asynchronously in the background
// (fail-open on control-plane outages).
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
	synthetic         map[string]*syntheticPresence
	settleWG          sync.WaitGroup
	seq               atomic.Uint64
}

func NewCachedAdmission(upstream entrypolicy.Admission, ttl time.Duration) *CachedAdmission {
	ctx, cancel := context.WithCancel(context.Background())
	c := &CachedAdmission{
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
		synthetic:      make(map[string]*syntheticPresence),
	}
	if ttl > 0 {
		go c.idleSweepLoop()
	}
	return c
}

func (c *CachedAdmission) idleSweepLoop() {
	interval := entrypolicy.RenewInterval / 2
	if interval <= 0 || interval > 5*time.Second {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
			c.sweepIdlePresences()
		}
	}
}

func (c *CachedAdmission) sweepIdlePresences() {
	now := c.now()
	type pendingSweep struct {
		id  string
		gen uint64
	}
	var toSettle []pendingSweep
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	gen := c.generation
	for id, pres := range c.synthetic {
		if !pres.openedUpstream || pres.upstreamClosed || pres.settling {
			continue
		}
		if !pres.lastUpstreamSync.IsZero() && now.Sub(pres.lastUpstreamSync) >= entrypolicy.RenewInterval {
			if now.Sub(pres.lastSeen) >= entrypolicy.RenewInterval {
				pres.idleClosePending = true
			}
			pres.settling = true
			c.settleWG.Add(1)
			toSettle = append(toSettle, pendingSweep{id: id, gen: gen})
		}
	}
	c.mu.Unlock()
	for _, item := range toSettle {
		go c.settlePresenceAsync(item.id, item.gen)
	}
}

// Close flushes open upstream presences, waits briefly for in-flight async
// byte settlements to drain, then cancels the background lifecycle context.
func (c *CachedAdmission) Close() error {
	if c == nil {
		return nil
	}
	type pendingClose struct {
		id  string
		gen uint64
	}
	var toClose []pendingClose
	c.mu.Lock()
	wasClosed := c.closed
	c.closed = true
	cancel := c.cancel
	if !wasClosed {
		gen := c.generation
		for id, pres := range c.synthetic {
			if pres.openedUpstream && !pres.upstreamClosed {
				pres.releasePending = true
				pres.targetFinal = true
				if !pres.settling {
					pres.settling = true
					c.settleWG.Add(1)
					toClose = append(toClose, pendingClose{id: id, gen: gen})
				}
			}
		}
	}
	c.mu.Unlock()
	for _, item := range toClose {
		go c.settlePresenceAsync(item.id, item.gen)
	}

	done := make(chan struct{})
	go func() {
		c.settleWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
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
		for k := range c.entries {
			if len(c.entries) < maxEntries {
				break
			}
			delete(c.entries, k)
		}
	}

	// 2. Evict idle non-settling synthetic presence records, then trim to capacity.
	syntheticTTL := entrypolicy.MaxLease
	if c.ttl > syntheticTTL {
		syntheticTTL = c.ttl
	}
	for id, pres := range c.synthetic {
		if !pres.settling && !pres.openedUpstream && now.Sub(pres.lastSeen) >= syntheticTTL {
			delete(c.synthetic, id)
		}
	}
	if len(c.synthetic) >= maxSynthetic {
		target := maxSynthetic - max(1, maxSynthetic/10)
		for id, pres := range c.synthetic {
			if len(c.synthetic) <= target {
				break
			}
			if !pres.settling && !pres.openedUpstream {
				delete(c.synthetic, id)
			}
		}
		for id, pres := range c.synthetic {
			if len(c.synthetic) < maxSynthetic {
				break
			}
			if !pres.settling && (!pres.openedUpstream || pres.upstreamClosed) {
				delete(c.synthetic, id)
			}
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

func (c *CachedAdmission) touchSyntheticLocked(req entrypolicy.AdmissionRequest, key admissionCacheKey, bKey admissionBindingKey, accountID string, now time.Time) bool {
	if req.PresenceID == "" {
		return false
	}
	pres, ok := c.synthetic[req.PresenceID]
	if !ok {
		pres = &syntheticPresence{
			createdAt: now,
			lastSeen:  now,
			accountID: accountID,
			bKey:      bKey,
			key:       key,
			baseReq: entrypolicy.AdmissionRequest{
				EntryID:           req.EntryID,
				SubjectID:         req.SubjectID,
				CredentialVersion: req.CredentialVersion,
				ClientIP:          req.ClientIP,
				PresenceID:        req.PresenceID,
				DirectionsKnown:   req.DirectionsKnown,
			},
			targetDirKnown: req.DirectionsKnown,
		}
		c.synthetic[req.PresenceID] = pres
	} else {
		pres.lastSeen = now
		if accountID != "" {
			pres.accountID = accountID
		}
	}

	if req.AdmittedBytes > pres.targetBytes {
		pres.targetBytes = req.AdmittedBytes
		if req.DirectionsKnown {
			pres.targetUpload = req.UploadBytes
			pres.targetDownload = req.DownloadBytes
			pres.targetDirKnown = true
		} else {
			pres.targetDirKnown = false
			pres.targetUpload = 0
			pres.targetDownload = 0
		}
	} else if !req.DirectionsKnown && req.AdmittedBytes > 0 {
		pres.targetDirKnown = false
	}
	if req.Final {
		pres.targetFinal = true
	}

	needKeepalive := !req.Final && pres.openedUpstream && !pres.upstreamClosed && (pres.lastUpstreamSync.IsZero() || now.Sub(pres.lastUpstreamSync) >= entrypolicy.RenewInterval)
	needSettle := !c.closed && !pres.settling && (pres.targetBytes > pres.upstreamSettled || needKeepalive || (pres.openedUpstream && !pres.upstreamClosed && (pres.targetFinal || pres.releasePending)))
	if needSettle {
		pres.settling = true
		c.settleWG.Add(1)
		return true
	}
	if req.Final && !pres.settling && !pres.openedUpstream && pres.targetBytes == 0 {
		delete(c.synthetic, req.PresenceID)
	}
	return false
}

func (c *CachedAdmission) Acquire(ctx context.Context, req entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	if c == nil || c.upstream == nil {
		return entrypolicy.Lease{}, fmt.Errorf("cached admission requires upstream authority")
	}
	if c.ttl <= 0 {
		return c.upstream.Acquire(ctx, req)
	}
	if req.ClientIP != "" && !validUnicastClientIP(req.ClientIP) {
		return entrypolicy.Lease{Allowed: false, Reason: "invalid-client-ip"}, nil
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
		now := c.now()
		c.mu.Lock()
		pres, isSynthetic := c.synthetic[req.PresenceID]
		if !isSynthetic && req.PresenceID != "" && req.AdmittedBytes > 0 {
			if _, hasBinding := c.bindings[bKey]; hasBinding {
				isSynthetic = true
			} else if !c.hasSyncedBindings {
				if _, hasEntry := c.entries[key]; hasEntry {
					isSynthetic = true
				}
			}
		}
		if isSynthetic {
			var base entrypolicy.Lease
			var accountID string
			if e, ok := c.entries[key]; ok {
				base = e.lease
				accountID = base.AccountID
			} else if b, ok := c.bindings[bKey]; ok {
				base = entrypolicy.Lease{AccountID: b.AccountID, RouteID: b.RouteID}
				accountID = b.AccountID
			} else if pres != nil {
				accountID = pres.accountID
			}
			spawnSettle := c.touchSyntheticLocked(req, key, bKey, accountID, now)
			gen := c.generation
			c.mu.Unlock()
			if spawnSettle {
				go c.settlePresenceAsync(req.PresenceID, gen)
			}
			return c.syntheticLease(base, req.PresenceID, now), nil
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
		spawnSettle := c.touchSyntheticLocked(req, key, bKey, b.AccountID, now)
		if spawnSettle && !hasEntry {
			// Let the real presence settlement populate/validate upstream rather than
			// firing an extra synthetic refresh probe on the same cold flow.
			if req.AdmittedBytes > 0 {
				c.entries[key].refreshing = false
				needRefresh = false
			}
		}
		gen := c.generation
		closed := c.closed
		c.mu.Unlock()
		if needRefresh && !closed {
			go c.refreshAsync(key, b.AccountID, req, gen)
		}
		if spawnSettle {
			go c.settlePresenceAsync(req.PresenceID, gen)
		}
		return c.syntheticLease(base, req.PresenceID, now), nil
	}

	// 2. Fallback cache hit when bindings were not explicitly synced.
	if !c.hasSyncedBindings {
		if e, ok := c.entries[key]; ok && now.Before(e.expiresAt) {
			base := e.lease
			spawnSettle := c.touchSyntheticLocked(req, key, bKey, base.AccountID, now)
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
			if spawnSettle {
				go c.settlePresenceAsync(req.PresenceID, gen)
			}
			return c.syntheticLease(base, req.PresenceID, now), nil
		}
	}

	// 3. Coalesce concurrent cold-cache misses into one upstream RPC when AdmittedBytes == 0.
	if req.AdmittedBytes == 0 {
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
			spawnSettle := c.touchSyntheticLocked(req, key, bKey, call.lease.AccountID, now)
			gen := c.generation
			c.mu.Unlock()
			if spawnSettle {
				go c.settlePresenceAsync(req.PresenceID, gen)
			}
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

	c.mu.Unlock()
	return c.upstream.Acquire(ctx, req)
}

func (c *CachedAdmission) Release(ctx context.Context, leaseID string) error {
	if strings.HasPrefix(leaseID, cachedLeasePrefix) {
		presenceID := strings.TrimPrefix(leaseID, cachedLeasePrefix)
		c.mu.Lock()
		pres, ok := c.synthetic[presenceID]
		if !ok {
			c.mu.Unlock()
			return nil
		}
		if pres.openedUpstream && !pres.upstreamClosed {
			pres.releasePending = true
			pres.targetFinal = true
			if !pres.settling && !c.closed {
				pres.settling = true
				c.settleWG.Add(1)
				gen := c.generation
				c.mu.Unlock()
				go c.settlePresenceAsync(presenceID, gen)
				return nil
			}
			c.mu.Unlock()
			return nil
		}
		if !pres.settling {
			delete(c.synthetic, presenceID)
		} else {
			pres.releasePending = true
		}
		c.mu.Unlock()
		return nil
	}
	return c.upstream.Release(ctx, leaseID)
}

func (p *syntheticPresence) upstreamPresenceID() string {
	if p.upstreamRotation == 0 {
		return p.baseReq.PresenceID
	}
	return fmt.Sprintf("%s-r%d", p.baseReq.PresenceID, p.upstreamRotation)
}

func isRotatableUpstreamPresenceDenial(reason string) (rotate bool, immediateRetry bool) {
	switch strings.TrimSpace(strings.ToLower(reason)) {
	case "policy-boundary-reconnect":
		return true, true
	case "quota-budget-pending":
		return true, false
	default:
		return false, false
	}
}

func (p *syntheticPresence) rotateUpstreamSubPresenceLocked() {
	p.baseSettled = p.upstreamSettled
	p.baseUpload = p.settledUpload
	p.baseDownload = p.settledDownload
	p.upstreamRotation++
	p.openedUpstream = false
	p.upstreamClosed = false
	p.unlimited = false
	p.upstreamGranted = p.baseSettled
	p.lastUpstreamSync = time.Time{}
	p.hasPendingStep = false
	p.pendingStep = 0
	p.pendingStepUp = 0
	p.pendingStepDown = 0
	p.idleClosePending = false
}

func (c *CachedAdmission) settlePresenceAsync(presenceID string, gen uint64) {
	defer c.settleWG.Done()

	for {
		nowCheck := c.now()
		c.mu.Lock()
		pres, ok := c.synthetic[presenceID]
		if !ok {
			c.mu.Unlock()
			return
		}
		targetFinal := pres.targetFinal || pres.releasePending
		if targetFinal || pres.targetBytes > pres.upstreamSettled {
			pres.idleClosePending = false
		}
		needIdleClose := pres.idleClosePending && pres.openedUpstream && !pres.upstreamClosed && !targetFinal && pres.targetBytes <= pres.upstreamSettled
		needOpen := !pres.openedUpstream && pres.targetBytes > pres.baseSettled
		needBytes := pres.openedUpstream && !pres.upstreamClosed && pres.targetBytes > pres.upstreamSettled
		needClose := pres.openedUpstream && !pres.upstreamClosed && targetFinal && pres.targetBytes <= pres.upstreamSettled
		needKeepalive := !needIdleClose && pres.openedUpstream && !pres.upstreamClosed && !targetFinal && pres.targetBytes <= pres.upstreamSettled && (pres.lastUpstreamSync.IsZero() || nowCheck.Sub(pres.lastUpstreamSync) >= entrypolicy.RenewInterval)
		if !needIdleClose && !needOpen && !needBytes && !needClose && !needKeepalive {
			pres.settling = false
			if pres.upstreamClosed || (!pres.openedUpstream && targetFinal) {
				delete(c.synthetic, presenceID)
			}
			c.mu.Unlock()
			return
		}
		baseReq := pres.baseReq
		baseReq.PresenceID = pres.upstreamPresenceID()
		accountID := pres.accountID
		bKey := pres.bKey
		key := pres.key
		unlimited := pres.unlimited
		baseSettled := pres.baseSettled
		baseUp := pres.baseUpload
		baseDown := pres.baseDownload
		granted := pres.upstreamGranted
		settled := pres.upstreamSettled
		settledUp := pres.settledUpload
		settledDown := pres.settledDownload
		hasPendingStep := pres.hasPendingStep
		pinnedStep := pres.pendingStep
		pinnedStepUp := pres.pendingStepUp
		pinnedStepDown := pres.pendingStepDown
		targetBytes := pres.targetBytes
		targetUp := pres.targetUpload
		targetDown := pres.targetDownload
		dirKnown := pres.targetDirKnown
		if needIdleClose {
			pres.idleClosePending = false
		}
		c.mu.Unlock()

		if needIdleClose {
			c.closeSettledUpstreamPresence(baseReq, settled-baseSettled, settledUp-baseUp, settledDown-baseDown, dirKnown)
			c.mu.Lock()
			if p, exists := c.synthetic[presenceID]; exists {
				p.rotateUpstreamSubPresenceLocked()
				if p.targetBytes > p.baseSettled {
					c.mu.Unlock()
					continue
				}
				p.settling = false
				if p.targetFinal || p.releasePending {
					delete(c.synthetic, presenceID)
				}
			}
			c.mu.Unlock()
			return
		}

		rpcCtx, rpcCancel := context.WithTimeout(c.ctx, 10*time.Second)
		if needOpen {
			openReq := baseReq
			openReq.AdmittedBytes = 0
			openReq.UploadBytes = 0
			openReq.DownloadBytes = 0
			openReq.DirectionsKnown = dirKnown
			openReq.Final = false
			lease, err := c.upstream.Acquire(rpcCtx, openReq)
			rpcCancel()
			now := c.now()

			c.mu.Lock()
			pres, ok = c.synthetic[presenceID]
			if !ok {
				c.mu.Unlock()
				return
			}
			if err != nil {
				pres.settling = false
				c.mu.Unlock()
				return
			}
			if !lease.Allowed {
				c.recordAsyncDenialLocked(key, bKey, accountID, lease, gen, now)
				pres.settling = false
				if (pres.targetFinal || pres.releasePending) && !isTransientAdmissionDenial(lease.Reason) {
					delete(c.synthetic, presenceID)
				}
				c.mu.Unlock()
				return
			}
			pres.openedUpstream = true
			pres.lastUpstreamSync = now
			if lease.ByteBudget == nil {
				pres.unlimited = true
			} else {
				pres.unlimited = false
				pres.upstreamGranted = pres.baseSettled + *lease.ByteBudget
			}
			c.mu.Unlock()
			continue
		}

		if needKeepalive || (!unlimited && granted <= settled && !needClose) {
			renewReq := baseReq
			renewReq.AdmittedBytes = settled - baseSettled
			if dirKnown {
				renewReq.DirectionsKnown = true
				renewReq.UploadBytes = settledUp - baseUp
				renewReq.DownloadBytes = settledDown - baseDown
			} else {
				renewReq.DirectionsKnown = false
			}
			renewReq.Final = false
			lease, err := c.upstream.Acquire(rpcCtx, renewReq)
			rpcCancel()
			now := c.now()

			c.mu.Lock()
			pres, ok = c.synthetic[presenceID]
			if !ok {
				c.mu.Unlock()
				return
			}
			if err != nil {
				pres.settling = false
				c.mu.Unlock()
				return
			}
			if !lease.Allowed {
				rotate, retryNow := isRotatableUpstreamPresenceDenial(lease.Reason)
				c.recordAsyncDenialLocked(key, bKey, accountID, lease, gen, now)
				c.mu.Unlock()
				c.closeSettledUpstreamPresence(baseReq, settled-baseSettled, settledUp-baseUp, settledDown-baseDown, dirKnown)
				c.mu.Lock()
				if p, exists := c.synthetic[presenceID]; exists {
					if rotate && !(p.targetFinal || p.releasePending) {
						p.rotateUpstreamSubPresenceLocked()
						if retryNow && p.targetBytes > p.baseSettled {
							c.mu.Unlock()
							continue
						}
						p.settling = false
					} else {
						p.upstreamClosed = true
						p.settling = false
						delete(c.synthetic, presenceID)
					}
				}
				c.mu.Unlock()
				return
			}
			pres.lastUpstreamSync = now
			if lease.ByteBudget == nil {
				pres.unlimited = true
			} else {
				pres.unlimited = false
				pres.upstreamGranted = pres.baseSettled + *lease.ByteBudget
			}
			c.mu.Unlock()
			continue
		}

		// Step monotonically within the control plane's granted raw ceiling so
		// finite-quota accounts never trigger ErrAdmissionEvidence (> GrantedRaw).
		step := targetBytes
		if !unlimited && step > granted {
			step = granted
		}

		isFinalStep := targetFinal && step == targetBytes
		stepReq := baseReq
		stepReq.AdmittedBytes = step - baseSettled
		var absStepUp, absStepDown uint64
		if dirKnown {
			if hasPendingStep && pinnedStep == step && pinnedStep >= baseSettled && pinnedStepUp >= settledUp && pinnedStepDown >= settledDown && pinnedStepUp+pinnedStepDown == step {
				absStepUp, absStepDown = pinnedStepUp, pinnedStepDown
			} else {
				absStepUp, absStepDown = splitDirectionalStep(settled, settledUp, settledDown, targetBytes, targetUp, targetDown, step)
				c.mu.Lock()
				if p, exists := c.synthetic[presenceID]; exists && p.upstreamSettled == settled {
					p.hasPendingStep = true
					p.pendingStep = step
					p.pendingStepUp = absStepUp
					p.pendingStepDown = absStepDown
				}
				c.mu.Unlock()
			}
			stepReq.DirectionsKnown = true
			stepReq.UploadBytes = absStepUp - baseUp
			stepReq.DownloadBytes = absStepDown - baseDown
		} else {
			stepReq.DirectionsKnown = false
			stepReq.UploadBytes = 0
			stepReq.DownloadBytes = 0
		}
		stepReq.Final = isFinalStep

		lease, err := c.upstream.Acquire(rpcCtx, stepReq)
		rpcCancel()
		now := c.now()

		c.mu.Lock()
		pres, ok = c.synthetic[presenceID]
		if !ok {
			c.mu.Unlock()
			return
		}
		if err != nil {
			pres.settling = false
			c.mu.Unlock()
			return
		}
		pres.upstreamSettled = step
		pres.hasPendingStep = false
		pres.lastUpstreamSync = now
		if stepReq.DirectionsKnown {
			pres.settledUpload = absStepUp
			pres.settledDownload = absStepDown
		}
		if isFinalStep {
			pres.upstreamClosed = true
			pres.settling = false
			delete(c.synthetic, presenceID)
			c.mu.Unlock()
			return
		}
		if !lease.Allowed {
			rotate, retryNow := isRotatableUpstreamPresenceDenial(lease.Reason)
			c.recordAsyncDenialLocked(key, bKey, accountID, lease, gen, now)
			c.mu.Unlock()
			c.closeSettledUpstreamPresence(baseReq, step-baseSettled, stepReq.UploadBytes, stepReq.DownloadBytes, stepReq.DirectionsKnown)
			c.mu.Lock()
			if p, exists := c.synthetic[presenceID]; exists {
				if rotate && !(p.targetFinal || p.releasePending) {
					p.rotateUpstreamSubPresenceLocked()
					if retryNow && p.targetBytes > p.baseSettled {
						c.mu.Unlock()
						continue
					}
					p.settling = false
				} else {
					p.upstreamClosed = true
					p.settling = false
					delete(c.synthetic, presenceID)
				}
			}
			c.mu.Unlock()
			return
		}
		if lease.ByteBudget == nil {
			pres.unlimited = true
		} else {
			pres.unlimited = false
			pres.upstreamGranted = pres.baseSettled + *lease.ByteBudget
		}
		c.mu.Unlock()
	}
}

func (c *CachedAdmission) closeSettledUpstreamPresence(baseReq entrypolicy.AdmissionRequest, settled, settledUp, settledDown uint64, dirKnown bool) {
	closeReq := baseReq
	closeReq.AdmittedBytes = settled
	if dirKnown {
		closeReq.DirectionsKnown = true
		closeReq.UploadBytes = settledUp
		closeReq.DownloadBytes = settledDown
	} else {
		closeReq.DirectionsKnown = false
	}
	closeReq.Final = true
	closeCtx, closeCancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer closeCancel()
	_, _ = c.upstream.Acquire(closeCtx, closeReq)
}

func splitDirectionalStep(settled, settledUp, settledDown, target, targetUp, targetDown, step uint64) (uint64, uint64) {
	if step >= target || target <= settled {
		if target >= targetUp && target-targetUp == targetDown {
			return targetUp, targetDown
		}
		return step, 0
	}
	delta := step - settled
	remUp := uint64(0)
	if targetUp > settledUp {
		remUp = targetUp - settledUp
	}
	remTotal := target - settled
	addUp := uint64(0)
	if remTotal > 0 && remUp > 0 {
		addUp = min(delta, (remUp*delta)/remTotal)
	}
	stepUp := settledUp + addUp
	stepDown := step - stepUp
	if stepDown < settledDown {
		stepDown = settledDown
		stepUp = step - stepDown
	}
	return stepUp, stepDown
}

func (c *CachedAdmission) recordAsyncDenialLocked(key admissionCacheKey, bKey admissionBindingKey, accountID string, lease entrypolicy.Lease, gen uint64, now time.Time) {
	if c.closed || c.generation != gen {
		return
	}
	if isTransientAdmissionDenial(lease.Reason) || strings.EqualFold(strings.TrimSpace(lease.Reason), "presence-closed") {
		return
	}
	if isAccountLevelAdmissionDenial(lease.Reason) {
		if accountID != "" {
			c.revoked[accountID] = now.Add(admissionRevokedTTL)
		} else if lease.AccountID != "" {
			c.revoked[lease.AccountID] = now.Add(admissionRevokedTTL)
		}
	} else {
		c.deniedBindings[bKey] = deniedBinding{
			until:  now.Add(admissionRevokedTTL),
			reason: lease.Reason,
		}
	}
	delete(c.entries, key)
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
		cached := cloneLease(lease)
		cached.ByteBudget = nil
		c.entries[key] = &admissionCacheEntry{
			lease:     cached,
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
	case "ip-limit", "connection-limit", "presence-capacity", "quota-budget-pending", "accounting-pending", "quota-reserved", "policy-boundary-reconnect":
		return true
	default:
		return false
	}
}

func validUnicastClientIP(raw string) bool {
	ip, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsValid() || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() || ip == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return false
	}
	return true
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
	// Never leak a 0-byte refresh probe's per-lease 1 MiB ByteBudget chunk onto
	// synthetic presences; actual quota exhaustion is enforced via async chunk
	// settlement and revocation.
	out.ByteBudget = nil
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
