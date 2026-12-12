package managedxray

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"
	"routeweaver/internal/entrypolicy"
)

type stubXrayAdmission struct {
	mu      sync.Mutex
	acquire func(context.Context, entrypolicy.AdmissionRequest) (entrypolicy.Lease, error)
}

func (s *stubXrayAdmission) Acquire(ctx context.Context, req entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	s.mu.Lock()
	fn := s.acquire
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return entrypolicy.Lease{Allowed: true}, nil
}

func (s *stubXrayAdmission) Release(ctx context.Context, leaseID string) error {
	return nil
}

func TestReserveExactBytesRenewsAndPreservesCountersOnShortBudget(t *testing.T) {
	initialBudget := uint64(100)
	renewedBudget := uint64(250)

	var renewCalls atomic.Int32
	adm := &stubXrayAdmission{
		acquire: func(ctx context.Context, req entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
			if req.Final {
				return entrypolicy.Lease{Allowed: true}, nil
			}
			call := renewCalls.Add(1)
			b := renewedBudget
			if call >= 2 {
				// Second renewal keeps budget unchanged (cannot fit another 120-byte datagram).
				b = renewedBudget
			}
			return entrypolicy.Lease{
				Allowed:    true,
				LeaseID:    "lease-udp",
				AccountID:  "acct-1",
				RouteID:    "route-1",
				ExpiresAt:  time.Now().Add(entrypolicy.MaxLease / 2),
				ByteBudget: &b,
			}, nil
		},
	}

	rctx, rcancel := context.WithCancel(context.Background())
	defer rcancel()
	rt := &Runtime{
		admission: adm,
		flows:     make(map[*flow]struct{}),
	}
	fctx, fcancel := context.WithCancel(rctx)
	defer fcancel()
	f := &flow{
		ctx:     fctx,
		cancel:  fcancel,
		runtime: rt,
		binding: entrypolicy.Binding{AccountID: "acct-1", RouteID: "route-1"},
		lease: entrypolicy.Lease{
			Allowed:    true,
			LeaseID:    "lease-udp",
			AccountID:  "acct-1",
			RouteID:    "route-1",
			ExpiresAt:  time.Now().Add(entrypolicy.MaxLease / 2),
			ByteBudget: &initialBudget,
		},
		admitted:      80, // 20 bytes left (< 120 byte datagram)
		upload:        80,
		bucket:        rate.NewLimiter(rate.Inf, chunkSize),
		deadline:      time.Now().Add(entrypolicy.MaxLease / 2),
		budgetChanged: make(chan struct{}),
		renewNow:      make(chan struct{}, 1),
	}
	go f.renew()

	// 1. 0 < left (20) < pktLen (120): triggers renew, succeeds once budget grows to 250.
	if err := f.reserveExactBytes(120, true); err != nil {
		t.Fatalf("expected reserveExactBytes to succeed after renewal, got %v", err)
	}
	f.mu.Lock()
	if f.admitted != 200 || f.upload != 200 || f.download != 0 {
		f.mu.Unlock()
		t.Fatalf("unexpected counters after exact reservation: admitted=%d upload=%d download=%d", f.admitted, f.upload, f.download)
	}
	f.mu.Unlock()

	// 2. 0 < left (50) < pktLen (120), and renewal does not increase budget:
	// must fail WITHOUT deducting the remaining 50 bytes from admitted/upload/download.
	if err := f.reserveExactBytes(120, false); err == nil {
		t.Fatal("expected reserveExactBytes to fail when renewed budget is still insufficient")
	}
	f.mu.Lock()
	if f.admitted != 200 || f.upload != 200 || f.download != 0 {
		f.mu.Unlock()
		t.Fatalf("failed reserveExactBytes corrupted counters: admitted=%d upload=%d download=%d", f.admitted, f.upload, f.download)
	}
	f.mu.Unlock()
}
