package managedxray

import (
	"context"
	"sync"
	"testing"
	"time"

	"golang.org/x/time/rate"
	"routeweaver/internal/entrypolicy"
)

func TestXrayFlowRenewSameLeaseDoesNotReleaseBeforeFinalSettlement(t *testing.T) {
	var mu sync.Mutex
	var events []string
	var acquireCount int
	initialBudget := uint64(100)
	sameZeroBudget := uint64(100)

	adm := &orderRecordingAdmission{
		acquire: func(ctx context.Context, req entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
			mu.Lock()
			defer mu.Unlock()
			if req.Final {
				events = append(events, "final")
				return entrypolicy.Lease{Allowed: true}, nil
			}
			acquireCount++
			b := initialBudget
			if acquireCount >= 2 {
				b = sameZeroBudget
			}
			return entrypolicy.Lease{
				Allowed:    true,
				LeaseID:    "lease-same-1",
				AccountID:  "acct-1",
				RouteID:    "route-1",
				ExpiresAt:  time.Now().Add(10 * time.Second),
				ByteBudget: &b,
			}, nil
		},
		release: func(ctx context.Context, leaseID string) error {
			mu.Lock()
			events = append(events, "release:"+leaseID)
			mu.Unlock()
			return nil
		},
	}

	rctx, rcancel := context.WithCancel(context.Background())
	defer rcancel()
	r := &Runtime{
		context:   rctx,
		cancel:    rcancel,
		admission: adm,
		flows:     map[*flow]struct{}{},
		revoked:   map[string]bool{},
		buckets:   map[string]*rate.Limiter{},
		counters:  map[string]*counter{},
	}
	b := entrypolicy.Binding{AccountID: "acct-1", RouteID: "route-1", EntryID: "entry-1", InboundTag: "entry-1", SubjectID: "sub-1"}
	fctx, fcancel := context.WithCancel(rctx)
	f := &flow{
		runtime:       r,
		binding:       b,
		request:       entrypolicy.AdmissionRequest{EntryID: b.EntryID, SubjectID: b.SubjectID},
		ctx:           fctx,
		cancel:        fcancel,
		admitted:      100,
		lease:         entrypolicy.Lease{Allowed: true, LeaseID: "lease-same-1", AccountID: "acct-1", RouteID: "route-1", ExpiresAt: time.Now().Add(10 * time.Second), ByteBudget: &initialBudget},
		renewNow:      make(chan struct{}, 1),
		budgetChanged: make(chan struct{}),
	}
	r.flows[f] = struct{}{}
	f.setExpiry(10 * time.Second)
	acquireCount = 1

	renewDone := make(chan struct{})
	go func() {
		defer close(renewDone)
		f.renew()
	}()
	f.renewNow <- struct{}{}

	select {
	case <-renewDone:
	case <-time.After(2 * time.Second):
		t.Fatal("flow did not close on zero-headroom renewal")
	}
	r.settlements.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 2 || events[0] != "final" || events[1] != "release:lease-same-1" {
		t.Fatalf("expected [final release:lease-same-1], got %v", events)
	}
}

type orderRecordingAdmission struct {
	acquire func(context.Context, entrypolicy.AdmissionRequest) (entrypolicy.Lease, error)
	release func(context.Context, string) error
}

func (a *orderRecordingAdmission) Acquire(ctx context.Context, req entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	return a.acquire(ctx, req)
}
func (a *orderRecordingAdmission) Release(ctx context.Context, id string) error {
	return a.release(ctx, id)
}
