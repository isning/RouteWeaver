package httpapi

import (
	"context"
	"sync"
	"time"

	"routeweaver/internal/controlprotocol"
)

// agentWakeupHub coordinates instant long-poll wakeup for agents waiting on
// desired state and short synchronous waits for admin apply requests waiting
// on agent observation reports.
//
// Monotonic sequence numbers paired with subscribe-before-read eliminate
// TOCTOU lost wakeups, and per-waiter channels are cleaned up on exit to
// prevent map leaks.
type agentWakeupHub struct {
	mu             sync.Mutex
	desiredSeq     map[string]uint64
	desiredWaiters map[string]map[chan struct{}]struct{}
	obsSeq         uint64
	obsWaiters     map[chan struct{}]struct{}
}

func newAgentWakeupHub() *agentWakeupHub {
	return &agentWakeupHub{
		desiredSeq:     make(map[string]uint64),
		desiredWaiters: make(map[string]map[chan struct{}]struct{}),
		obsWaiters:     make(map[chan struct{}]struct{}),
	}
}

func (hub *agentWakeupHub) desiredVersion(instanceID string) uint64 {
	if hub == nil {
		return 0
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return hub.desiredSeq[instanceID]
}

func (hub *agentWakeupHub) notifyDesired(instanceIDs ...string) {
	if hub == nil {
		return
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for _, id := range instanceIDs {
		hub.desiredSeq[id]++
		if waiters, ok := hub.desiredWaiters[id]; ok {
			for ch := range waiters {
				close(ch)
			}
			delete(hub.desiredWaiters, id)
		}
	}
}

// waitDesiredSince waits until notifyDesired advances instanceID's sequence
// beyond sinceSeq, or until maxWait elapses or ctx is cancelled.
// Returns true if woken by a notification, false on timeout/cancellation.
func (hub *agentWakeupHub) waitDesiredSince(ctx context.Context, instanceID string, sinceSeq uint64, maxWait time.Duration) bool {
	if hub == nil || maxWait <= 0 {
		return false
	}
	hub.mu.Lock()
	if hub.desiredSeq[instanceID] != sinceSeq {
		hub.mu.Unlock()
		return true
	}
	ch := make(chan struct{})
	waiters := hub.desiredWaiters[instanceID]
	if waiters == nil {
		waiters = make(map[chan struct{}]struct{})
		hub.desiredWaiters[instanceID] = waiters
	}
	waiters[ch] = struct{}{}
	hub.mu.Unlock()

	defer func() {
		hub.mu.Lock()
		if w, ok := hub.desiredWaiters[instanceID]; ok {
			delete(w, ch)
			if len(w) == 0 {
				delete(hub.desiredWaiters, instanceID)
			}
		}
		hub.mu.Unlock()
	}()

	timer := time.NewTimer(maxWait)
	defer timer.Stop()
	select {
	case <-ch:
		return true
	case <-timer.C:
		return false
	case <-ctx.Done():
		return false
	}
}

func (hub *agentWakeupHub) observationVersion() uint64 {
	if hub == nil {
		return 0
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return hub.obsSeq
}

func (hub *agentWakeupHub) notifyObservation(_ string) {
	if hub == nil {
		return
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	hub.obsSeq++
	for ch := range hub.obsWaiters {
		close(ch)
	}
	clear(hub.obsWaiters)
}

func (hub *agentWakeupHub) waitObservationSince(ctx context.Context, sinceSeq uint64, deadline <-chan time.Time) bool {
	if hub == nil {
		return false
	}
	hub.mu.Lock()
	if hub.obsSeq != sinceSeq {
		hub.mu.Unlock()
		return true
	}
	ch := make(chan struct{})
	hub.obsWaiters[ch] = struct{}{}
	hub.mu.Unlock()

	defer func() {
		hub.mu.Lock()
		delete(hub.obsWaiters, ch)
		hub.mu.Unlock()
	}()

	select {
	case <-ch:
		return true
	case <-deadline:
		return false
	case <-ctx.Done():
		return false
	}
}

// waitForInstancesApplied blocks briefly (up to maxWait) after writing new
// desired states so admin apply calls return with live confirmation instead of
// leaving the UI stuck in an intermediate "queued" state.
func (h *server) waitForInstancesApplied(ctx context.Context, expectedRevisions map[string]string, maxWait time.Duration) (confirmed int, failed map[string]string) {
	if len(expectedRevisions) == 0 || maxWait <= 0 {
		return 0, nil
	}
	deadline := time.NewTimer(maxWait)
	defer deadline.Stop()

	for {
		// Capture observation sequence before reading store to prevent TOCTOU lost wakeups.
		obsSeq := h.wakeup.observationVersion()
		confirmed = 0
		failed = nil
		pending := 0
		for id, wantRev := range expectedRevisions {
			var obs controlprotocol.State
			if err := h.s.Get("agent-observations", id, &obs); err == nil && obs.Desired != nil && obs.Desired.RevisionID == wantRev {
				if obs.Observed != nil && obs.Observed.RevisionID == wantRev && obs.Phase == controlprotocol.ObservedConformant && !obs.RecoveryRequired {
					confirmed++
					continue
				}
				if obs.RecoveryRequired || obs.Code != "" ||
					obs.Phase == controlprotocol.ValidationFailed ||
					obs.Phase == controlprotocol.ApplyFailed ||
					obs.Phase == controlprotocol.Blocked ||
					obs.Phase == controlprotocol.Unknown {
					if failed == nil {
						failed = make(map[string]string)
					}
					msg := obs.Code
					if obs.ErrorDetail != "" {
						if msg != "" {
							msg = msg + ": " + obs.ErrorDetail
						} else {
							msg = obs.ErrorDetail
						}
					}
					if msg == "" {
						if obs.RecoveryRequired {
							msg = "agent recovery required"
						} else if obs.Phase != "" {
							msg = obs.Phase
						} else {
							msg = "agent recovery required"
						}
					}
					failed[id] = msg
					continue
				}
			}
			pending++
		}
		if pending == 0 {
			return confirmed, failed
		}
		if !h.wakeup.waitObservationSince(ctx, obsSeq, deadline.C) {
			return confirmed, failed
		}
	}
}
