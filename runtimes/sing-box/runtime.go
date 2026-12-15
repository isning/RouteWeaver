package managedsingbox

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	sjson "github.com/sagernet/sing/common/json"

	"routeweaver/internal/diagnosticexec"
	"routeweaver/internal/entrypolicy"
)

type counter struct {
	epoch    string
	binding  entrypolicy.Binding
	upload   uint64
	download uint64
}

type Options struct {
	DiagnosticLoopbackTargets map[string]string
}

type Runtime struct {
	ctx    context.Context
	cancel context.CancelFunc

	admission entrypolicy.Admission
	box       *box.Box

	bindings             map[string]entrypolicy.Binding
	detours              map[string]string
	httpHeaderTransports map[string]bool
	routeOutbounds       map[string]string
	routeConflicts       map[string]bool

	defaultPolicy compiledDestinationPolicy
	entryPolicies map[string]compiledDestinationPolicy
	resolver      *net.Resolver
	resolveNet    string

	epoch string

	mu       sync.Mutex
	started  bool
	closed   bool
	revoked  map[string]bool
	flows    map[*flow]struct{}
	buckets  map[string]*rateBucket
	counters map[string]*counter

	activeFlows   atomic.Int64
	rejectedFlows atomic.Uint64

	diagExec      *diagnosticexec.Executor
	diagMu        sync.Mutex
	diagCancels   map[string]context.CancelFunc
	diagCompleted map[string]diagnosticOutcome

	pending     sync.WaitGroup
	settlements sync.WaitGroup
}

func New(native []byte, d entrypolicy.Descriptor, a entrypolicy.Admission, opts ...Options) (*Runtime, error) {
	if a == nil {
		return nil, errors.New("admission broker required")
	}
	parsed, err := parseAndValidate(native, d)
	if err != nil {
		return nil, err
	}
	defPolicy, err := compileDestinationPolicy(parsed.defaultPolicy)
	if err != nil {
		return nil, err
	}
	entryPolicies := make(map[string]compiledDestinationPolicy, len(parsed.entryPolicies))
	for entryID, ep := range parsed.entryPolicies {
		compiled, err := compileDestinationPolicy(ep)
		if err != nil {
			return nil, err
		}
		entryPolicies[entryID] = compiled
	}
	resolver, resolveNet := buildDestinationResolver(parsed.dns)

	epochBytes := make([]byte, entrypolicy.ManagedRuntimeEpochBytes)
	if _, err := rand.Read(epochBytes); err != nil {
		return nil, err
	}

	rctx, rcancel := context.WithCancel(context.Background())
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	r := &Runtime{
		ctx:                  rctx,
		cancel:               rcancel,
		admission:            a,
		bindings:             parsed.bindings,
		detours:              parsed.detours,
		httpHeaderTransports: parsed.httpHeaderTransports,
		routeOutbounds:       parsed.routeOutbounds,
		routeConflicts:       parsed.routeConflicts,
		defaultPolicy:        defPolicy,
		entryPolicies:        entryPolicies,
		resolver:             resolver,
		resolveNet:           resolveNet,
		epoch:                hex.EncodeToString(epochBytes),
		revoked:              make(map[string]bool),
		flows:                make(map[*flow]struct{}),
		buckets:              make(map[string]*rateBucket),
		counters:             make(map[string]*counter, len(parsed.bindings)),
		diagCancels:          make(map[string]context.CancelFunc),
		diagCompleted:        make(map[string]diagnosticOutcome),
	}
	r.diagExec = r.newDiagnosticExecutor(opt.DiagnosticLoopbackTargets)
	for _, b := range parsed.bindings {
		key := b.InboundTag + "\x00" + b.SubjectID
		sum := sha256.Sum256([]byte(key))
		r.counters[key] = &counter{
			epoch:   r.epoch + "-" + hex.EncodeToString(sum[:entrypolicy.ManagedCounterSuffixBytes]),
			binding: b,
		}
	}

	// Build sing-box Context using wrapped InboundRegistry and EndpointRegistry
	// so every inbound/endpoint invokes managedRouter before forwarding traffic.
	baseInbound := include.InboundRegistry()
	baseEndpoint := include.EndpointRegistry()
	boxCtx := box.Context(
		rctx,
		managedInboundRegistry{
			InboundRegistry: baseInbound,
			wrap:            func(inner adapter.Router) adapter.Router { return &managedRouter{Router: inner, runtime: r} },
		},
		include.OutboundRegistry(),
		managedEndpointRegistry{
			EndpointRegistry: baseEndpoint,
			wrap:             func(inner adapter.Router) adapter.Router { return &managedRouter{Router: inner, runtime: r} },
		},
		include.DNSTransportRegistry(),
		include.ServiceRegistry(),
		include.CertificateProviderRegistry(),
	)

	sbOptions, err := sjson.UnmarshalExtendedContext[option.Options](boxCtx, native)
	if err != nil {
		rcancel()
		return nil, fmt.Errorf("decode sing-box config: %w", err)
	}
	if err := validateCompiledOptions(sbOptions); err != nil {
		rcancel()
		return nil, err
	}
	sbOptions.Log = safeLogOptions(sbOptions.Log)

	instance, err := box.New(box.Options{
		Options: sbOptions,
		Context: boxCtx,
	})
	if err != nil {
		rcancel()
		return nil, fmt.Errorf("construct sing-box instance: %w", err)
	}
	r.box = instance
	return r, nil
}

func safeLogOptions(in *option.LogOptions) *option.LogOptions {
	if in == nil {
		return &option.LogOptions{Disabled: false, Output: "", Level: "warn"}
	}
	cp := *in
	cp.Output = ""
	if cp.Level == "" {
		cp.Level = "warn"
	}
	return &cp
}

func (r *Runtime) Start() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return errors.New("runtime closed")
	}
	if r.started {
		r.mu.Unlock()
		return errors.New("runtime already started")
	}
	r.started = true
	r.mu.Unlock()

	return r.box.Start()
}

func (r *Runtime) Close() error {
	r.cancel()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		r.pending.Wait()
		r.settlements.Wait()
		return nil
	}
	r.closed = true
	active := make([]*flow, 0, len(r.flows))
	for f := range r.flows {
		active = append(active, f)
	}
	r.mu.Unlock()

	r.diagMu.Lock()
	diagCancels := make([]context.CancelFunc, 0, len(r.diagCancels))
	for _, cancel := range r.diagCancels {
		diagCancels = append(diagCancels, cancel)
	}
	r.diagMu.Unlock()
	for _, cancel := range diagCancels {
		cancel()
	}
	for _, f := range active {
		f.close()
	}
	var boxErr error
	if r.box != nil {
		boxErr = r.box.Close()
	}
	// Wait for any in-flight openFlow calls (including discardGrant) and every
	// registered flow's final settlement RPC before returning, proving quiescent
	// Snapshot/Final journal state.
	r.pending.Wait()
	r.settlements.Wait()
	return boxErr
}

func (r *Runtime) RevokeAccount(accountID string) {
	if accountID == "" {
		return
	}
	r.mu.Lock()
	r.revoked[accountID] = true
	active := make([]*flow, 0, len(r.flows))
	for f := range r.flows {
		if f.binding.AccountID == accountID {
			active = append(active, f)
		}
	}
	r.mu.Unlock()
	for _, f := range active {
		f.close()
	}
}

func (r *Runtime) Snapshot() entrypolicy.Snapshot {
	r.mu.Lock()
	counters := make([]entrypolicy.Counter, 0, len(r.counters))
	for _, c := range r.counters {
		counters = append(counters, entrypolicy.Counter{
			CounterEpoch:     c.epoch,
			Binding:          c.binding,
			MeasurementLayer: entrypolicy.MeasurementLayer,
			UploadBytes:      c.upload,
			DownloadBytes:    c.download,
			CumulativeBytes:  c.upload + c.download,
		})
	}
	r.mu.Unlock()

	return entrypolicy.Snapshot{
		LedgerMode:     "admission-budget",
		ObservedAt:     time.Now().UTC(),
		AdapterID:      AdapterID,
		RuntimeVersion: Version,
		CounterEpoch:   r.epoch,
		ActiveFlows:    int(r.activeFlows.Load()),
		RejectedFlows:  r.rejectedFlows.Load(),
		Counters:       counters,
	}
}

func (r *Runtime) routeOutbound(entryID, routeID string) (string, bool) {
	key := entryID + "\x00" + routeID
	if r.routeConflicts[key] {
		return "", false
	}
	tag, ok := r.routeOutbounds[key]
	return tag, ok && tag != ""
}

func (r *Runtime) policyForEntry(entryID string) compiledDestinationPolicy {
	if p, ok := r.entryPolicies[entryID]; ok {
		return p
	}
	return r.defaultPolicy
}

func (r *Runtime) incRejected() {
	r.rejectedFlows.Add(1)
}

func (r *Runtime) bucketFor(entryID, accountID string, bps int64) *rateBucket {
	key := entryID + "\x00" + accountID
	b := r.buckets[key]
	if b == nil {
		b = newRateBucket(bps)
		r.buckets[key] = b
		return b
	}
	b.SetRate(bps)
	return b
}

func (r *Runtime) commitCounter(binding entrypolicy.Binding, n int, upload bool) {
	if n <= 0 {
		return
	}
	key := binding.InboundTag + "\x00" + binding.SubjectID
	r.mu.Lock()
	if c := r.counters[key]; c != nil {
		if upload {
			c.upload += uint64(n)
		} else {
			c.download += uint64(n)
		}
	}
	r.mu.Unlock()
}

func (r *Runtime) openFlow(ctx context.Context, binding entrypolicy.Binding, clientIP string, finishFn, killFn func()) (*flow, error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, errors.New("runtime closed")
	}
	r.pending.Add(1)
	r.mu.Unlock()
	defer r.pending.Done()

	presenceID, err := newPresenceID()
	if err != nil {
		return nil, err
	}
	req := entrypolicy.AdmissionRequest{
		EntryID:           binding.EntryID,
		SubjectID:         binding.SubjectID,
		CredentialVersion: binding.CredentialVersion,
		ClientIP:          clientIP,
		PresenceID:        presenceID,
		DirectionsKnown:   true,
	}
	askCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	lease, err := r.admission.Acquire(askCtx, req)
	cancel()
	if err != nil {
		return nil, err
	}
	if !lease.Allowed {
		if lease.LeaseID != "" {
			r.release(lease.LeaseID)
		}
		return nil, errors.New("admission denied")
	}
	ttl, err := validLease(lease, binding)
	if err != nil {
		r.discardGrant(req, lease.LeaseID)
		return nil, err
	}

	r.mu.Lock()
	if r.closed || r.revoked[binding.AccountID] || (lease.AccountID != "" && r.revoked[lease.AccountID]) {
		r.mu.Unlock()
		r.discardGrant(req, lease.LeaseID)
		return nil, errors.New("account revoked or runtime closed")
	}
	accountKey := lease.AccountID
	if accountKey == "" {
		accountKey = binding.AccountID
	}
	fctx, fcancel := context.WithCancel(r.ctx)
	f := &flow{
		ctx:           fctx,
		cancel:        fcancel,
		runtime:       r,
		binding:       binding,
		request:       req,
		lease:         lease,
		bucket:        r.bucketFor(binding.EntryID, accountKey, lease.EntryRateBPS),
		budgetChanged: make(chan struct{}),
		renewNow:      make(chan struct{}, 1),
		finishFn:      finishFn,
		killFn:        killFn,
	}
	if !f.setExpiry(ttl) {
		r.mu.Unlock()
		fcancel()
		r.discardGrant(req, lease.LeaseID)
		return nil, errors.New("lease expired immediately")
	}
	r.flows[f] = struct{}{}
	r.activeFlows.Add(1)
	r.settlements.Add(1)
	r.mu.Unlock()

	go f.renew()
	return f, nil
}

func validLease(lease entrypolicy.Lease, binding entrypolicy.Binding) (time.Duration, error) {
	if lease.LeaseID == "" {
		return 0, errors.New("lease id missing")
	}
	if lease.AccountID != "" && lease.AccountID != binding.AccountID {
		return 0, errors.New("lease account attribution mismatch")
	}
	if lease.RouteID != "" && lease.RouteID != binding.RouteID {
		return 0, errors.New("lease route attribution mismatch")
	}
	ttl := time.Until(lease.ExpiresAt)
	if ttl <= 0 {
		return 0, errors.New("lease already expired")
	}
	if ttl > entrypolicy.MaxLease {
		ttl = entrypolicy.MaxLease
	}
	return ttl, nil
}

func (r *Runtime) release(leaseID string) {
	if leaseID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	_ = r.admission.Release(ctx, leaseID)
	cancel()
}

func (r *Runtime) discardGrant(req entrypolicy.AdmissionRequest, leaseID string) {
	req.Final = true
	req.AdmittedBytes = 0
	req.DirectionsKnown = true
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	_, _ = r.admission.Acquire(ctx, req)
	cancel()
	r.release(leaseID)
}

type flow struct {
	ctx     context.Context
	cancel  context.CancelFunc
	runtime *Runtime
	binding entrypolicy.Binding
	request entrypolicy.AdmissionRequest

	mu                sync.Mutex
	lease             entrypolicy.Lease
	bucket            *rateBucket
	admitted          uint64
	committedUpload   uint64
	committedDownload uint64
	deadline          time.Time
	generation        uint64
	timer             *time.Timer
	budgetChanged     chan struct{}
	renewEpoch        uint64
	renewCompleted    uint64
	closed            bool
	finishFn          func()
	killFn            func()

	inFlight int
	ioDone   chan struct{}

	renewNow chan struct{}
	once     sync.Once
}

func (f *flow) beginIO() bool {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return false
	}
	f.inFlight++
	f.mu.Unlock()
	return true
}

func (f *flow) endIO() {
	f.mu.Lock()
	f.inFlight--
	if f.closed && f.inFlight == 0 && f.ioDone != nil {
		close(f.ioDone)
		f.ioDone = nil
	}
	f.mu.Unlock()
}

func (f *flow) setExpiry(ttl time.Duration) bool {
	if ttl <= 0 || f.closed {
		return false
	}
	f.deadline = time.Now().Add(ttl)
	f.generation++
	gen := f.generation
	if f.timer != nil {
		f.timer.Stop()
	}
	f.timer = time.AfterFunc(ttl, func() {
		f.mu.Lock()
		expired := !f.closed && f.generation == gen
		f.mu.Unlock()
		if expired {
			f.close()
		}
	})
	return true
}

func (f *flow) finish() {
	f.terminate(false)
}

func (f *flow) close() {
	f.terminate(true)
}

func (f *flow) terminate(force bool) {
	f.once.Do(func() {
		f.cancel()
		f.mu.Lock()
		f.closed = true
		if f.timer != nil {
			f.timer.Stop()
		}
		id := f.lease.LeaseID
		action := f.finishFn
		if force {
			action = f.killFn
		}
		close(f.budgetChanged)
		f.budgetChanged = make(chan struct{})
		var waitCh chan struct{}
		if f.inFlight > 0 {
			waitCh = make(chan struct{})
			f.ioDone = waitCh
		}
		f.mu.Unlock()

		if action != nil {
			action()
		}
		if waitCh != nil {
			<-waitCh
		}

		f.runtime.mu.Lock()
		_, present := f.runtime.flows[f]
		if present {
			delete(f.runtime.flows, f)
			f.runtime.activeFlows.Add(-1)
		}
		f.runtime.mu.Unlock()

		go func() {
			if present {
				defer f.runtime.settlements.Done()
			}
			f.settleAndRelease(id)
		}()
	})
}

func (f *flow) settleAndRelease(id string) {
	f.mu.Lock()
	req := f.request
	req.UploadBytes = f.committedUpload
	req.DownloadBytes = f.committedDownload
	req.AdmittedBytes = f.committedUpload + f.committedDownload
	req.DirectionsKnown = true
	req.Final = true
	f.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	_, _ = f.runtime.admission.Acquire(ctx, req)
	cancel()
	f.runtime.release(id)
}

func (f *flow) renew() {
	for {
		f.mu.Lock()
		if f.closed || f.ctx.Err() != nil {
			f.mu.Unlock()
			return
		}
		left := time.Until(f.deadline)
		f.mu.Unlock()

		delay := min(entrypolicy.RenewInterval, left/2)
		if delay <= 0 {
			f.close()
			return
		}
		timer := time.NewTimer(delay)
		select {
		case <-f.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-f.renewNow:
			timer.Stop()
		}

		f.mu.Lock()
		left = time.Until(f.deadline)
		if f.closed || f.ctx.Err() != nil || left <= 0 {
			f.mu.Unlock()
			f.close()
			return
		}
		f.renewEpoch++
		startedEpoch := f.renewEpoch
		req := f.request
		req.UploadBytes = f.committedUpload
		req.DownloadBytes = f.committedDownload
		req.AdmittedBytes = f.committedUpload + f.committedDownload
		req.DirectionsKnown = true
		f.mu.Unlock()

		ask, cancel := context.WithTimeout(f.ctx, min(2*time.Second, left))
		lease, err := f.runtime.admission.Acquire(ask, req)
		cancel()

		if f.ctx.Err() != nil {
			if err == nil && lease.Allowed {
				f.mu.Lock()
				same := lease.LeaseID == f.lease.LeaseID
				f.mu.Unlock()
				if !same {
					f.runtime.release(lease.LeaseID)
				}
			}
			return
		}
		if err != nil {
			select {
			case <-f.ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		if !lease.Allowed {
			f.close()
			return
		}
		ttl, err := validLease(lease, f.binding)
		if err != nil {
			f.close()
			return
		}

		f.mu.Lock()
		same := lease.LeaseID == f.lease.LeaseID
		if f.closed {
			f.mu.Unlock()
			if !same {
				f.runtime.release(lease.LeaseID)
			}
			return
		}
		budgetValid := lease.ByteBudget == nil || (*lease.ByteBudget > f.admitted && (f.lease.ByteBudget == nil || *lease.ByteBudget >= *f.lease.ByteBudget))
		if same && budgetValid {
			f.lease = lease
			f.renewCompleted = startedEpoch
			close(f.budgetChanged)
			f.budgetChanged = make(chan struct{})
			if !f.setExpiry(ttl) {
				f.mu.Unlock()
				f.close()
				return
			}
		}
		f.mu.Unlock()
		if !same || !budgetValid {
			if !same {
				f.runtime.release(lease.LeaseID)
			}
			f.close()
			return
		}

		f.runtime.mu.Lock()
		accountKey := lease.AccountID
		if accountKey == "" {
			accountKey = f.binding.AccountID
		}
		bucket := f.runtime.bucketFor(f.binding.EntryID, accountKey, lease.EntryRateBPS)
		f.runtime.mu.Unlock()

		f.mu.Lock()
		f.bucket = bucket
		f.mu.Unlock()
	}
}

func (f *flow) reserveUpTo(maximum int, upload bool) (int, error) {
	if maximum <= 0 {
		return 0, io.ErrUnexpectedEOF
	}
	if maximum > chunkSize {
		maximum = chunkSize
	}
	for {
		f.mu.Lock()
		if f.closed || f.ctx.Err() != nil {
			f.mu.Unlock()
			return 0, context.Canceled
		}
		n := uint64(maximum)
		if f.lease.ByteBudget != nil {
			left := *f.lease.ByteBudget - f.admitted
			if left == 0 {
				ch := f.budgetChanged
				f.mu.Unlock()
				select {
				case f.renewNow <- struct{}{}:
				default:
				}
				select {
				case <-f.ctx.Done():
					return 0, f.ctx.Err()
				case <-ch:
				}
				continue
			}
			if left < n {
				n = left
			}
		}
		f.admitted += n
		low := f.lease.ByteBudget != nil && *f.lease.ByteBudget > f.admitted && *f.lease.ByteBudget-f.admitted <= 4*chunkSize
		f.mu.Unlock()
		if low {
			select {
			case f.renewNow <- struct{}{}:
			default:
			}
		}
		return int(n), nil
	}
}

func (f *flow) waitAvailable() error {
	for {
		f.mu.Lock()
		if f.closed || f.ctx.Err() != nil {
			f.mu.Unlock()
			return context.Canceled
		}
		if f.lease.ByteBudget == nil || *f.lease.ByteBudget > f.admitted {
			f.mu.Unlock()
			return nil
		}
		ch := f.budgetChanged
		f.mu.Unlock()
		select {
		case f.renewNow <- struct{}{}:
		default:
		}
		select {
		case <-f.ctx.Done():
			return f.ctx.Err()
		case <-ch:
		}
	}
}

func (f *flow) reserveExact(exact int, upload bool) error {
	if exact <= 0 {
		return nil
	}
	need := uint64(exact)
	var waitEpoch uint64
	waitingForRenew := false
	for {
		f.mu.Lock()
		if f.closed || f.ctx.Err() != nil {
			f.mu.Unlock()
			return context.Canceled
		}
		if f.lease.ByteBudget != nil {
			left := *f.lease.ByteBudget - f.admitted
			if left < need {
				if waitingForRenew && f.renewCompleted > waitEpoch {
					f.mu.Unlock()
					go f.close()
					return errors.New("byte budget insufficient for datagram")
				}
				if !waitingForRenew {
					waitEpoch = f.renewEpoch
					waitingForRenew = true
				}
				ch := f.budgetChanged
				f.mu.Unlock()
				select {
				case f.renewNow <- struct{}{}:
				default:
				}
				select {
				case <-f.ctx.Done():
					return f.ctx.Err()
				case <-ch:
				}
				continue
			}
		}
		f.admitted += need
		low := f.lease.ByteBudget != nil && *f.lease.ByteBudget > f.admitted && *f.lease.ByteBudget-f.admitted <= 4*chunkSize
		f.mu.Unlock()
		if low {
			select {
			case f.renewNow <- struct{}{}:
			default:
			}
		}
		return nil
	}
}

func (f *flow) reconcileTransfer(reserved, actual int, upload bool) {
	f.mu.Lock()
	if actual > 0 {
		if upload {
			f.committedUpload += uint64(actual)
		} else {
			f.committedDownload += uint64(actual)
		}
	}
	if actual < reserved {
		refund := uint64(reserved - actual)
		if f.admitted >= refund {
			f.admitted -= refund
		} else {
			f.admitted = 0
		}
		close(f.budgetChanged)
		f.budgetChanged = make(chan struct{})
	}
	f.mu.Unlock()
	if actual > 0 {
		f.runtime.commitCounter(f.binding, actual, upload)
	}
}

func (f *flow) commitActual(actual int, upload bool) {
	if actual <= 0 {
		return
	}
	f.mu.Lock()
	if upload {
		f.committedUpload += uint64(actual)
	} else {
		f.committedDownload += uint64(actual)
	}
	f.mu.Unlock()
	f.runtime.commitCounter(f.binding, actual, upload)
}

func (f *flow) waitRate(n int) error {
	f.mu.Lock()
	b := f.bucket
	f.mu.Unlock()
	return b.Wait(f.ctx, n)
}
