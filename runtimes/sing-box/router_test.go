package managedsingbox

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/common/buf"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"

	"routeweaver/internal/entrypolicy"
)

type stubAdmission struct {
	mu       sync.Mutex
	requests []entrypolicy.AdmissionRequest
	acquire  func(context.Context, entrypolicy.AdmissionRequest) (entrypolicy.Lease, error)
	release  func(context.Context, string) error
}

func (s *stubAdmission) Acquire(ctx context.Context, req entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	s.mu.Lock()
	s.requests = append(s.requests, req)
	fn := s.acquire
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return entrypolicy.Lease{
		Allowed:   true,
		LeaseID:   "lease-1",
		AccountID: "acct-1",
		RouteID:   "route-1",
		ExpiresAt: time.Now().Add(time.Minute),
	}, nil
}

func (s *stubAdmission) Release(ctx context.Context, leaseID string) error {
	s.mu.Lock()
	fn := s.release
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, leaseID)
	}
	return nil
}

func TestOpenFlowSetsDirectionsKnownAndCloseWaitsForPendingAndSettlements(t *testing.T) {
	inAcquire := make(chan struct{})
	releaseAcquire := make(chan struct{})
	var finalCalls atomic.Int32
	adm := &stubAdmission{}
	var calls atomic.Int32
	adm.acquire = func(ctx context.Context, req entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
		if req.Final {
			time.Sleep(30 * time.Millisecond)
			finalCalls.Add(1)
			return entrypolicy.Lease{Allowed: true}, nil
		}
		if calls.Add(1) == 2 {
			close(inAcquire)
			<-releaseAcquire
		}
		return entrypolicy.Lease{
			Allowed:   true,
			LeaseID:   "lease-1",
			AccountID: "acct-1",
			RouteID:   "route-1",
			ExpiresAt: time.Now().Add(time.Minute),
		}, nil
	}

	rctx, rcancel := context.WithCancel(context.Background())
	rt := &Runtime{
		ctx:       rctx,
		cancel:    rcancel,
		admission: adm,
		revoked:   make(map[string]bool),
		flows:     make(map[*flow]struct{}),
		buckets:   make(map[string]*rateBucket),
		counters:  make(map[string]*counter),
	}
	binding := entrypolicy.Binding{
		EntryID:    "entry-1",
		AccountID:  "acct-1",
		RouteID:    "route-1",
		SubjectID:  "subj-1",
		InboundTag: "in-1",
	}

	// Flow 1: registered normally; verify DirectionsKnown on initial Acquire.
	f1, err := rt.openFlow(context.Background(), binding, "127.0.0.1", nil, nil)
	if err != nil {
		t.Fatalf("openFlow failed: %v", err)
	}
	adm.mu.Lock()
	if len(adm.requests) == 0 || !adm.requests[0].DirectionsKnown {
		adm.mu.Unlock()
		t.Fatalf("initial AdmissionRequest must set DirectionsKnown=true, got %+v", adm.requests)
	}
	adm.mu.Unlock()

	// Flow 2: blocked inside Acquire while Close() runs.
	openDone := make(chan error, 1)
	go func() {
		_, err := rt.openFlow(context.Background(), binding, "127.0.0.1", nil, nil)
		openDone <- err
	}()
	<-inAcquire

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- rt.Close()
	}()

	// Close must not return while pending openFlow is still blocked.
	select {
	case <-closeDone:
		t.Fatal("Close returned before in-flight openFlow completed")
	case <-time.After(40 * time.Millisecond):
	}

	close(releaseAcquire)
	if err := <-openDone; err == nil {
		t.Fatal("expected in-flight openFlow to fail after Close")
	}
	if err := <-closeDone; err != nil {
		t.Fatalf("Close returned error: %v", err)
	}

	// Both f1's settlement and f2's discardGrant (2 Final calls) must have completed before Close returned.
	if got := finalCalls.Load(); got != 2 {
		t.Fatalf("expected 2 Final settlements before Close returned, got %d", got)
	}
	_ = f1
}

func TestManagedFlowConcurrentIOAndTerminateNeverPanics(t *testing.T) {
	rctx, rcancel := context.WithCancel(context.Background())
	defer rcancel()
	rt := &Runtime{
		ctx:       rctx,
		cancel:    rcancel,
		admission: &stubAdmission{},
		revoked:   make(map[string]bool),
		flows:     make(map[*flow]struct{}),
		buckets:   make(map[string]*rateBucket),
		counters:  make(map[string]*counter),
	}
	for range 32 {
		c1, c2 := net.Pipe()
		fctx, fcancel := context.WithCancel(rctx)
		f := &flow{
			ctx:           fctx,
			cancel:        fcancel,
			runtime:       rt,
			bucket:        newRateBucket(0),
			budgetChanged: make(chan struct{}),
			renewNow:      make(chan struct{}, 1),
			finishFn:      func() { _ = c1.Close() },
			killFn:        func() { _ = c1.Close() },
		}
		mc := &meteredConn{raw: c1, flow: f}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			buf := make([]byte, 16)
			_, _ = mc.Read(buf)
		}()
		go func() {
			defer wg.Done()
			_, _ = mc.Write([]byte("hello"))
		}()
		f.close()
		_ = c2.Close()
		wg.Wait()

		// Subsequent IO after close must be rejected cleanly without panic.
		if _, err := mc.Read(make([]byte, 8)); err != net.ErrClosed {
			t.Fatalf("expected net.ErrClosed on post-close Read, got %v", err)
		}
		if _, err := mc.Write([]byte("x")); err != net.ErrClosed {
			t.Fatalf("expected net.ErrClosed on post-close Write, got %v", err)
		}
	}
}

func TestRateBucketSetRateDoesNotRefillWhenDepleted(t *testing.T) {
	b := newRateBucket(1024)
	b.mu.Lock()
	b.tokens = 0
	b.last = time.Now()
	b.mu.Unlock()

	// Re-applying identical rate must not jump tokens back to burst.
	b.SetRate(1024)
	b.mu.Lock()
	tokensSame := b.tokens
	b.mu.Unlock()
	if tokensSame >= b.burst/2 {
		t.Fatalf("SetRate with same rate refilled depleted bucket: tokens=%v burst=%v", tokensSame, b.burst)
	}

	// Changing rate on an already-initialized depleted bucket must not refill burst.
	b.SetRate(2048)
	b.mu.Lock()
	tokensChanged := b.tokens
	b.mu.Unlock()
	if tokensChanged >= b.burst/2 {
		t.Fatalf("SetRate with new rate refilled depleted bucket: tokens=%v burst=%v", tokensChanged, b.burst)
	}
}

type noopInnerRouter struct {
	adapter.Router
	onRoute func(onClose N.CloseHandlerFunc)
}

func (r *noopInnerRouter) RouteConnectionEx(ctx context.Context, conn net.Conn, metadata adapter.InboundContext, onClose N.CloseHandlerFunc) {
	if r.onRoute != nil {
		r.onRoute(onClose)
	}
}

func TestRouteConnectionExInvokesOnCloseAtMostOnce(t *testing.T) {
	rctx, rcancel := context.WithCancel(context.Background())
	defer rcancel()
	adm := &stubAdmission{}
	rt := &Runtime{
		ctx:       rctx,
		cancel:    rcancel,
		admission: adm,
		bindings: map[string]entrypolicy.Binding{
			"in-1\x00user-1": {
				EntryID:    "entry-1",
				AccountID:  "acct-1",
				RouteID:    "route-1",
				SubjectID:  "user-1",
				InboundTag: "in-1",
			},
		},
		revoked:  make(map[string]bool),
		flows:    make(map[*flow]struct{}),
		buckets:  make(map[string]*rateBucket),
		counters: make(map[string]*counter),
	}
	var closeCalls atomic.Int32
	c1, c2 := net.Pipe()
	defer c2.Close()

	var capturedWrapped N.CloseHandlerFunc
	mr := &managedRouter{
		Router: &noopInnerRouter{
			onRoute: func(onClose N.CloseHandlerFunc) {
				capturedWrapped = onClose
			},
		},
		runtime: rt,
	}
	meta := adapter.InboundContext{
		Inbound: "in-1",
		User:    "user-1",
	}
	meta.Source = M.ParseSocksaddr("127.0.0.1:12345")
	meta.Destination = M.ParseSocksaddr("93.184.216.34:443")

	mr.RouteConnectionEx(context.Background(), c1, meta, func(error) {
		closeCalls.Add(1)
	})
	if capturedWrapped == nil {
		t.Fatal("inner RouteConnectionEx was not called")
	}
	// Force-close via runtime (triggers killFn -> onClose) AND call wrappedClose.
	_ = rt.Close()
	capturedWrapped(nil)

	if got := closeCalls.Load(); got != 1 {
		t.Fatalf("expected onClose to be invoked once, got %d", got)
	}
}

type stubPacketConn struct {
	payload []byte
	dest    M.Socksaddr
}

func (s *stubPacketConn) ReadPacket(buffer *buf.Buffer) (M.Socksaddr, error) {
	_, err := buffer.Write(s.payload)
	return s.dest, err
}
func (s *stubPacketConn) WritePacket(buffer *buf.Buffer, destination M.Socksaddr) error {
	buffer.Release()
	return nil
}
func (s *stubPacketConn) Close() error                       { return nil }
func (s *stubPacketConn) LocalAddr() net.Addr                { return nil }
func (s *stubPacketConn) SetDeadline(t time.Time) error      { return nil }
func (s *stubPacketConn) SetReadDeadline(t time.Time) error  { return nil }
func (s *stubPacketConn) SetWriteDeadline(t time.Time) error { return nil }

func TestMeteredPacketConnReadPacketReconcilesAndResetsOnWaitRateError(t *testing.T) {
	fctx, fcancel := context.WithCancel(context.Background())
	rt := &Runtime{
		ctx:       fctx,
		cancel:    fcancel,
		admission: &stubAdmission{},
		revoked:   make(map[string]bool),
		flows:     make(map[*flow]struct{}),
		buckets:   make(map[string]*rateBucket),
		counters:  make(map[string]*counter),
	}
	budget := uint64(100)
	f := &flow{
		ctx:           fctx,
		cancel:        fcancel,
		runtime:       rt,
		lease:         entrypolicy.Lease{LeaseID: "lease-pkt", ByteBudget: &budget},
		bucket:        func() *rateBucket { b := newRateBucket(1); b.tokens = 0; b.last = time.Now(); return b }(),
		budgetChanged: make(chan struct{}),
		renewNow:      make(chan struct{}, 1),
	}
	policy, err := compileDestinationPolicy(entrypolicy.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}})
	if err != nil {
		t.Fatal(err)
	}
	mpc := &meteredPacketConn{
		raw:      &stubPacketConn{payload: make([]byte, 50), dest: M.ParseSocksaddr("127.0.0.1:9999")},
		flow:     f,
		policy:   policy,
		resolver: net.DefaultResolver,
		network:  "ip",
	}
	b := buf.NewSize(128)
	defer b.Release()

	go func() {
		time.Sleep(25 * time.Millisecond)
		fcancel()
	}()

	_, err = mpc.ReadPacket(b)
	if err == nil {
		t.Fatal("expected ReadPacket to fail when waitRate is cancelled")
	}
	if b.Len() != 0 {
		t.Fatalf("expected buffer to be reset on waitRate error, got len=%d", b.Len())
	}
	f.mu.Lock()
	committed, admitted := f.committedUpload, f.admitted
	f.mu.Unlock()
	if committed != 0 || admitted != 0 {
		t.Fatalf("expected committedUpload=0 and admitted=0 after waitRate error, got committed=%d admitted=%d", committed, admitted)
	}
}

func TestOpenFlowDiscardsGrantOnInvalidLease(t *testing.T) {
	var finalReq atomic.Pointer[entrypolicy.AdmissionRequest]
	var releasedID atomic.Pointer[string]
	adm := &stubAdmission{
		acquire: func(ctx context.Context, req entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
			if req.Final {
				cp := req
				finalReq.Store(&cp)
				return entrypolicy.Lease{Allowed: true}, nil
			}
			// Return an Allowed lease that fails validLease (mismatched RouteID).
			return entrypolicy.Lease{
				Allowed:   true,
				LeaseID:   "lease-bad-route",
				AccountID: "acct-1",
				RouteID:   "wrong-route",
				ExpiresAt: time.Now().Add(time.Minute),
			}, nil
		},
		release: func(ctx context.Context, leaseID string) error {
			id := leaseID
			releasedID.Store(&id)
			return nil
		},
	}

	rctx, rcancel := context.WithCancel(context.Background())
	defer rcancel()
	rt := &Runtime{
		ctx:       rctx,
		cancel:    rcancel,
		admission: adm,
		revoked:   make(map[string]bool),
		flows:     make(map[*flow]struct{}),
		buckets:   make(map[string]*rateBucket),
		counters:  make(map[string]*counter),
	}
	binding := entrypolicy.Binding{
		EntryID:    "entry-1",
		AccountID:  "acct-1",
		RouteID:    "route-1",
		SubjectID:  "subj-1",
		InboundTag: "in-1",
	}

	if _, err := rt.openFlow(context.Background(), binding, "127.0.0.1", nil, nil); err == nil {
		t.Fatal("expected openFlow to fail on invalid lease")
	}
	gotFinal := finalReq.Load()
	if gotFinal == nil || !gotFinal.Final || gotFinal.AdmittedBytes != 0 || !gotFinal.DirectionsKnown {
		t.Fatalf("expected discardGrant Final settlement on invalid lease, got %+v", gotFinal)
	}
	gotReleased := releasedID.Load()
	if gotReleased == nil || *gotReleased != "lease-bad-route" {
		t.Fatalf("expected lease release for lease-bad-route, got %v", gotReleased)
	}
}

type gatedWriteConn struct {
	net.Conn
	delivered chan struct{}
	release   chan struct{}
}

func (g *gatedWriteConn) Write(p []byte) (int, error) {
	close(g.delivered)
	<-g.release
	return len(p), nil
}

func TestMeteredWriteCommitsBeforePeerReceivesPayload(t *testing.T) {
	rctx, rcancel := context.WithCancel(context.Background())
	defer rcancel()
	binding := entrypolicy.Binding{
		EntryID:    "entry-1",
		AccountID:  "acct-1",
		RouteID:    "route-1",
		SubjectID:  "subj-1",
		InboundTag: "in-1",
	}
	rt := &Runtime{
		ctx:       rctx,
		cancel:    rcancel,
		admission: &stubAdmission{},
		revoked:   make(map[string]bool),
		flows:     make(map[*flow]struct{}),
		buckets:   make(map[string]*rateBucket),
		counters: map[string]*counter{
			"in-1\x00subj-1": {epoch: "ep-1", binding: binding},
		},
	}
	f := &flow{
		ctx:           rctx,
		cancel:        rcancel,
		runtime:       rt,
		binding:       binding,
		bucket:        newRateBucket(0),
		budgetChanged: make(chan struct{}),
		renewNow:      make(chan struct{}, 1),
	}
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	gated := &gatedWriteConn{
		Conn:      c1,
		delivered: make(chan struct{}),
		release:   make(chan struct{}),
	}
	mc := &meteredConn{raw: gated, flow: f}
	done := make(chan error, 1)
	go func() {
		_, err := mc.Write([]byte("pipe-ipc-ok"))
		done <- err
	}()

	<-gated.delivered
	snap := rt.Snapshot()
	close(gated.release)
	if err := <-done; err != nil {
		t.Fatalf("meteredConn.Write failed: %v", err)
	}
	if len(snap.Counters) != 1 || snap.Counters[0].DownloadBytes != 11 {
		t.Fatalf("expected Snapshot DownloadBytes=11 before raw.Write returns, got %#v", snap.Counters)
	}
}

type addrOverrideConn struct {
	net.Conn
	remote   net.Addr
	upstream any
}

func (c *addrOverrideConn) RemoteAddr() net.Addr { return c.remote }
func (c *addrOverrideConn) Upstream() any        { return c.upstream }

func TestAdmitTCPEnforcesPhysicalPeerAddrAndRejectsForwardedSpoofOnHTTPTransports(t *testing.T) {
	rctx, rcancel := context.WithCancel(context.Background())
	defer rcancel()
	adm := &stubAdmission{}
	rt := &Runtime{
		ctx:       rctx,
		cancel:    rcancel,
		admission: adm,
		bindings: map[string]entrypolicy.Binding{
			"ws-in\x00user-1": {
				EntryID:    "entry-ws",
				AccountID:  "acct-1",
				RouteID:    "route-1",
				SubjectID:  "user-1",
				InboundTag: "ws-in",
			},
		},
		httpHeaderTransports: map[string]bool{"ws-in": true},
		revoked:              make(map[string]bool),
		flows:                make(map[*flow]struct{}),
		buckets:              make(map[string]*rateBucket),
		counters:             make(map[string]*counter),
	}

	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	// 1. WS transport without physical IP on conn must NOT fall back to X-Forwarded-For tainted metadata.Source.
	spoofMeta := adapter.InboundContext{
		Inbound:     "ws-in",
		User:        "user-1",
		Source:      M.ParseSocksaddrHostPort("198.51.100.99", 54321),
		Destination: M.ParseSocksaddrHostPort("1.1.1.1", 443),
	}
	if _, _, _, err := rt.admitTCP(context.Background(), &addrOverrideConn{Conn: c1, remote: nil}, spoofMeta, nil); err == nil {
		t.Fatal("expected HTTP-header transport without physical RemoteAddr to reject X-Forwarded-For fallback")
	}

	// 2. Non-unicast physical peer addresses (unspecified, multicast, broadcast) must be rejected.
	for _, badAddr := range []net.Addr{
		&net.TCPAddr{IP: net.IPv4zero, Port: 12345},
		&net.TCPAddr{IP: net.IPv4(224, 0, 0, 1), Port: 12345},
		&net.TCPAddr{IP: net.IPv4(255, 255, 255, 255), Port: 12345},
	} {
		if _, _, _, err := rt.admitTCP(context.Background(), &addrOverrideConn{Conn: c1, remote: badAddr}, spoofMeta, nil); err == nil {
			t.Fatalf("expected non-unicast peer %v to be rejected", badAddr)
		}
	}

	// 3. Nested wrapper implementing Upstream() unwraps to physical socket IP and overwrites spoofed metadata.Source.
	phys := &addrOverrideConn{Conn: c1, remote: &net.TCPAddr{IP: net.IPv4(203, 0, 113, 42), Port: 41000}}
	outer := &addrOverrideConn{Conn: c1, remote: nil, upstream: phys}
	f, _, updatedMeta, err := rt.admitTCP(context.Background(), outer, spoofMeta, nil)
	if err != nil {
		t.Fatalf("expected unwrapped physical peer to be admitted: %v", err)
	}
	defer f.finish()
	if updatedMeta.Source.Addr.String() != "203.0.113.42" || updatedMeta.Source.Port != 41000 {
		t.Fatalf("expected metadata.Source overwritten with physical peer 203.0.113.42:41000, got %v", updatedMeta.Source)
	}
	adm.mu.Lock()
	lastClientIP := adm.requests[len(adm.requests)-1].ClientIP
	adm.mu.Unlock()
	if lastClientIP != "203.0.113.42" {
		t.Fatalf("expected AdmissionRequest.ClientIP=203.0.113.42, got %q", lastClientIP)
	}
}
