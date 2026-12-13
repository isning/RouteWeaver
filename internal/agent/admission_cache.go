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

const cachedLeasePrefix = "cached-"

type admissionCacheKey struct {
	entryID           string
	subjectID         string
	credentialVersion string
	clientIP          string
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

// CachedAdmission wraps an authoritative entrypolicy.Admission with a local
// TTL cache so repeated connections and periodic renewals from an already
// admitted credential return in microseconds without synchronous control-plane
// RTTs. Explicit account revocations immediately evict matching entries, and
// expired or half-TTL entries refresh asynchronously in the background.
type CachedAdmission struct {
	upstream entrypolicy.Admission
	ttl      time.Duration
	now      func() time.Time

	mu        sync.Mutex
	entries   map[admissionCacheKey]*admissionCacheEntry
	inflight  map[admissionCacheKey]*admissionInflight
	synthetic map[string]struct{}
	seq       atomic.Uint64
}

func NewCachedAdmission(upstream entrypolicy.Admission, ttl time.Duration) *CachedAdmission {
	return &CachedAdmission{
		upstream:  upstream,
		ttl:       ttl,
		now:       time.Now,
		entries:   make(map[admissionCacheKey]*admissionCacheEntry),
		inflight:  make(map[admissionCacheKey]*admissionInflight),
		synthetic: make(map[string]struct{}),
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

	if req.Final {
		c.mu.Lock()
		_, isSynthetic := c.synthetic[req.PresenceID]
		if isSynthetic {
			delete(c.synthetic, req.PresenceID)
			var base entrypolicy.Lease
			if e, ok := c.entries[key]; ok {
				base = e.lease
			}
			c.mu.Unlock()
			return c.syntheticLease(base, req.PresenceID, c.now()), nil
		}
		c.mu.Unlock()
		return c.upstream.Acquire(ctx, req)
	}

	now := c.now()
	c.mu.Lock()
	if e, ok := c.entries[key]; ok && now.Before(e.expiresAt) {
		base := e.lease
		if req.PresenceID != "" {
			c.synthetic[req.PresenceID] = struct{}{}
		}
		needRefresh := now.Sub(e.cachedAt) >= c.ttl/2 && !e.refreshing && !now.Before(e.nextRetry)
		if needRefresh {
			e.refreshing = true
		}
		c.mu.Unlock()
		if needRefresh {
			go c.refreshAsync(key, req)
		}
		return c.syntheticLease(base, req.PresenceID, now), nil
	}

	// Coalesce concurrent cold-cache misses for the same key into one upstream RPC.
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
		c.mu.Lock()
		if req.PresenceID != "" {
			c.synthetic[req.PresenceID] = struct{}{}
		}
		c.mu.Unlock()
		return c.syntheticLease(call.lease, req.PresenceID, c.now()), nil
	}

	call := &admissionInflight{done: make(chan struct{})}
	c.inflight[key] = call
	c.mu.Unlock()

	lease, err := c.upstream.Acquire(ctx, req)
	fetchedAt := c.now()

	c.mu.Lock()
	delete(c.inflight, key)
	if err == nil {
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

// InvalidateAccount immediately evicts all cached leases belonging to accountID.
func (c *CachedAdmission) InvalidateAccount(accountID string) {
	if c == nil || accountID == "" {
		return
	}
	c.mu.Lock()
	for k, e := range c.entries {
		if e.lease.AccountID == accountID {
			delete(c.entries, k)
		}
	}
	c.mu.Unlock()
}

func (c *CachedAdmission) refreshAsync(key admissionCacheKey, origReq entrypolicy.AdmissionRequest) {
	refreshCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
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
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if err != nil {
		if ok {
			e.refreshing = false
			e.nextRetry = now.Add(15 * time.Second)
		}
		return
	}
	if lease.Allowed {
		c.entries[key] = &admissionCacheEntry{
			lease:     cloneLease(lease),
			cachedAt:  now,
			expiresAt: now.Add(c.ttl),
		}
		if lease.LeaseID != "" {
			go func(id string) {
				relCtx, relCancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer relCancel()
				_ = c.upstream.Release(relCtx, id)
			}(lease.LeaseID)
		}
		return
	}
	delete(c.entries, key)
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
