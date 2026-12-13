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
type agentWakeupHub struct {
	mu          sync.Mutex
	desiredCh   map[string]chan struct{}
	observedCh  map[string]chan struct{}
}

func newAgentWakeupHub() *agentWakeupHub {
	return &agentWakeupHub{
		desiredCh:  make(map[string]chan struct{}),
		observedCh: make(map[string]chan struct{}),
	}
}

func (hub *agentWakeupHub) desiredChannel(instanceID string) chan struct{} {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	ch, ok := hub.desiredCh[instanceID]
	if !ok {
		ch = make(chan struct{})
		hub.desiredCh[instanceID] = ch
	}
	return ch
}

func (hub *agentWakeupHub) notifyDesired(instanceIDs ...string) {
	if hub == nil {
		return
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for _, id := range instanceIDs {
		if ch, ok := hub.desiredCh[id]; ok {
			close(ch)
			delete(hub.desiredCh, id)
		}
	}
}

func (hub *agentWakeupHub) waitDesired(ctx context.Context, instanceID string, maxWait time.Duration) {
	if hub == nil || maxWait <= 0 {
		return
	}
	ch := hub.desiredChannel(instanceID)
	timer := time.NewTimer(maxWait)
	defer timer.Stop()
	select {
	case <-ch:
	case <-timer.C:
	case <-ctx.Done():
	}
}

func (hub *agentWakeupHub) observedChannel(instanceID string) chan struct{} {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	ch, ok := hub.observedCh[instanceID]
	if !ok {
		ch = make(chan struct{})
		hub.observedCh[instanceID] = ch
	}
	return ch
}

func (hub *agentWakeupHub) notifyObservation(instanceID string) {
	if hub == nil {
		return
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if ch, ok := hub.observedCh[instanceID]; ok {
		close(ch)
		delete(hub.observedCh, instanceID)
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
		confirmed = 0
		failed = nil
		pendingIDs := make([]string, 0, len(expectedRevisions))
		for id, wantRev := range expectedRevisions {
			var obs controlprotocol.State
			if err := h.s.Get("agent-observations", id, &obs); err == nil && obs.Observed != nil && obs.Observed.RevisionID == wantRev {
				if obs.Phase == controlprotocol.ObservedConformant && !obs.RecoveryRequired {
					confirmed++
					continue
				}
				if obs.RecoveryRequired || obs.Code != "" {
					if failed == nil {
						failed = make(map[string]string)
					}
					msg := obs.Code
					if msg == "" {
						msg = "agent recovery required"
					}
					failed[id] = msg
					continue
				}
			}
			pendingIDs = append(pendingIDs, id)
		}
		if len(pendingIDs) == 0 {
			return confirmed, failed
		}
		ch := h.wakeup.observedChannel(pendingIDs[0])
		select {
		case <-ch:
		case <-deadline.C:
			return confirmed, failed
		case <-ctx.Done():
			return confirmed, failed
		}
	}
}
