package agent

import (
	"context"
	"errors"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/entrypolicy"
	"time"
)

type DriverOptions struct {
	CoreDiagnostics *CoreDiagnostics
	RawCoreLogs     *RawCoreLogs
	Diagnostics     *DiagnosticWorker
	// Opt-in physical-node collector; the control plane enforces one observer.
	NodeObserver  *NodeObserver
	PollInterval  time.Duration
	LeaseInterval time.Duration
	// HeartbeatNow controls only heartbeat cadence, not policy time or tickers.
	// Defaults to time.Now; injected clocks must be safe for concurrent use.
	HeartbeatNow func() time.Time
	// Continuous explicitly opts into a foreground service until parent cancellation.
	// Otherwise MaxRuntime must bound the session. These modes are exclusive.
	Continuous        bool
	MaxRuntime        time.Duration
	AdmissionCacheTTL time.Duration
	OnTransportError  func(error)
}

const steadyObservationReportInterval = 5 * time.Second

type observationDelivery struct {
	state   State
	err     error
	skipped bool
}
type observationRequest struct {
	reply chan observationDelivery
	force bool
}
type observationAck struct {
	state      State
	reportedAt time.Time
}
type heartbeatDelivery struct {
	heartbeat controlprotocol.ServiceHeartbeat
	err       error
}
type policyDelivery struct {
	update controlprotocol.PolicyRefresh
	done   chan error
}
type desiredDelivery struct {
	desired Desired
	done    chan State
}
type telemetryTrigger struct {
	forceObservation bool
	done             chan struct{}
}

// RunDriver polls outward, serializes reconciliation, reports facts, and drains
// the durable meter outbox only after exact receipts. Network I/O has its own
// goroutine, so a disconnected/slow control plane cannot stall the lease timer.
// Shutdown stops only the enabled adapter's owned runtime, even on cancellation.
// A native operation can still occupy the mutation lane for its bounded timeout;
// Submit rechecks the lease before activation and immediately after observation.
func RunDriver(parent context.Context, r *Reconciler, tr ControlPlaneTransport, meter *MeterSpool, o DriverOptions) (State, error) {
	if r == nil || tr == nil || o.PollInterval <= 0 || o.PollInterval > time.Minute || o.LeaseInterval <= 0 || o.LeaseInterval > time.Minute || (o.Continuous && o.MaxRuntime != 0) || (!o.Continuous && (o.MaxRuntime <= 0 || o.MaxRuntime > 24*time.Hour)) {
		return State{}, errors.New("explicit continuous or bounded driver configuration required")
	}
	ctx, cancel := context.WithCancel(parent)
	if !o.Continuous {
		cancel()
		ctx, cancel = context.WithTimeout(parent, o.MaxRuntime)
	}
	defer cancel()
	heartbeatNow := o.HeartbeatNow
	if heartbeatNow == nil {
		heartbeatNow = time.Now
	}
	scope := r.scope()
	managed := false
	for _, descriptor := range r.registry.Descriptors() {
		managed = managed || IsManagedAdapter(descriptor.ID)
	}
	if managed {
		authority, ok := tr.(entrypolicy.Admission)
		if !ok || meter == nil {
			return State{}, errors.New("managed runtime requires authoritative admission and durable meters")
		}
		if o.AdmissionCacheTTL > 0 {
			authority = NewCachedAdmission(authority, o.AdmissionCacheTTL)
		}
		broker, err := StartAdmissionBroker(r.Root(), authority)
		if err != nil {
			return State{}, err
		}
		defer broker.Close()
	}
	// Recovery is observational. Unknown native completion stays blocked; the
	// running loop can retry observation, never replay the uncertain mutation.
	deliveries := make(chan desiredDelivery)
	observations := make(chan observationRequest)
	observationAcks := make(chan observationAck)
	heartbeatRequests := make(chan chan heartbeatDelivery)
	policyRefreshes := make(chan policyDelivery)
	telemetryTriggers := make(chan telemetryTrigger)
	// Observation shares the mutation lane and never replays a Desired.
	observe := func() State {
		observeCtx, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		state, _ := r.Recover(observeCtx)
		return state
	}
	_ = observe()
	workerDone := make(chan struct{})
	reportError := func(err error) {
		if err != nil && ctx.Err() == nil && o.OnTransportError != nil {
			o.OnTransportError(err)
		}
	}
	var coreTransport CoreDiagnosticTransport
	if o.CoreDiagnostics != nil {
		var ok bool
		coreTransport, ok = tr.(CoreDiagnosticTransport)
		if !ok {
			return State{}, errors.New("transport does not support core diagnostics")
		}
	}
	var rawTransport RawCoreLogTransport
	if o.RawCoreLogs != nil {
		var ok bool
		rawTransport, ok = tr.(RawCoreLogTransport)
		if !ok {
			return State{}, errors.New("transport does not support raw core logs")
		}
	}
	diagnosticDone := make(chan struct{})
	if o.Diagnostics != nil {
		o.Diagnostics.bindManaged(r)
		diagnosticTransport, ok := tr.(DiagnosticTransport)
		if !ok {
			return State{}, errors.New("transport does not support diagnostics")
		}
		go func() {
			defer close(diagnosticDone)
			o.Diagnostics.Run(ctx, diagnosticTransport, o.PollInterval, reportError)
		}()
	} else {
		close(diagnosticDone)
	}
	rawDone := make(chan struct{})
	if o.RawCoreLogs != nil {
		go func() { defer close(rawDone); o.RawCoreLogs.Run(ctx, rawTransport, reportError) }()
	} else {
		close(rawDone)
	}
	coreDiagnosticDone := make(chan struct{})
	if o.CoreDiagnostics != nil {
		go func() { defer close(coreDiagnosticDone); o.CoreDiagnostics.Run(ctx, coreTransport, reportError) }()
	} else {
		close(coreDiagnosticDone)
	}
	desiredDone := make(chan struct{})
	go func() {
		defer close(desiredDone)
		for {
			started := time.Now()
			prevHighest := r.State().HighestAccepted
			desired, err := tr.ReceiveDesired(ctx, scope, prevHighest)
			reportError(err)
			if ctx.Err() != nil {
				return
			}
			acceptedNew := false
			rejectedDesired := false
			forceObs := false
			if err == nil && desired != nil {
				forceObs = true
				delivery := desiredDelivery{desired: *desired, done: make(chan State, 1)}
				select {
				case deliveries <- delivery:
				case <-ctx.Done():
					return
				}
				var st State
				select {
				case st = <-delivery.done:
				case <-ctx.Done():
					return
				}
				if st.HighestAccepted >= desired.Generation && desired.Generation > prevHighest {
					acceptedNew = true
				}
				if st.HighestAccepted < desired.Generation {
					rejectedDesired = true
				}
			}
			// Hand off observation reporting, service heartbeat, policy refresh, and
			// meter batch draining to the single telemetry worker before starting the
			// next desired poll. This guarantees monotonic observation sequence numbers
			// without concurrent ReportObservation races while preserving immediate
			// post-apply reporting.
			passDone := make(chan struct{})
			select {
			case telemetryTriggers <- telemetryTrigger{forceObservation: forceObs, done: passDone}:
			case <-ctx.Done():
				return
			}
			select {
			case <-passDone:
			case <-ctx.Done():
				return
			}
			if acceptedNew {
				continue
			}
			if err != nil || rejectedDesired || time.Since(started) < 100*time.Millisecond {
				select {
				case <-ctx.Done():
					return
				case <-time.After(o.PollInterval):
				}
			}
		}
	}()
	go func() {
		defer close(workerDone)
		var nextHeartbeat time.Time
		var nextLiveCollect time.Time
		lastObservationFailed := false

		// While ReceiveDesired is blocked inside a server-held HTTP long-poll, run
		// background telemetry passes on idleInterval so counters, observations,
		// and 5s service heartbeats never wait on long-poll hold windows.
		idleInterval := o.PollInterval
		if idleInterval < 200*time.Millisecond {
			idleInterval = 200 * time.Millisecond
		}
		idleTimer := time.NewTimer(idleInterval)
		defer idleTimer.Stop()
		resetIdleTimer := func() {
			if !idleTimer.Stop() {
				select {
				case <-idleTimer.C:
				default:
				}
			}
			idleTimer.Reset(idleInterval)
		}

		runTelemetryPass := func(forceObs bool) {
			if ctx.Err() != nil {
				return
			}
			if managed {
				state := r.State()
				now := time.Now()
				live := state.Observed != nil && IsManagedAdapter(state.Observed.AdapterID) && !now.Before(nextLiveCollect)
				if err := CollectManagedCounters(ctx, r.Root(), meter, live); err != nil {
					// Parent cancellation interrupts live collection normally. The
					// fresh shutdown collection below must still succeed on its own.
					if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
						return
					}
					if !isTransientManagedMeterError(err) {
						reportError(err)
					}
				}
				if live {
					nextLiveCollect = time.Now().Add(5 * time.Second)
				}
			}
			if o.NodeObserver != nil {
				if observerTransport, ok := tr.(NodeObservationTransport); ok {
					reportError(o.NodeObserver.Observe(ctx, observerTransport))
				} else {
					reportError(errors.New("transport does not support node observations"))
				}
			}
			reply := make(chan observationDelivery, 1)
			select {
			case observations <- observationRequest{reply: reply, force: forceObs || lastObservationFailed}:
			case <-ctx.Done():
				return
			}
			hasDesired := false
			select {
			case report := <-reply:
				hasDesired = report.state.Desired != nil
				if report.err != nil {
					lastObservationFailed = true
					reportError(report.err)
				} else if hasDesired && !report.skipped {
					obsErr := tr.ReportObservation(ctx, scope, report.state)
					lastObservationFailed = obsErr != nil
					if obsErr == nil {
						select {
						case observationAcks <- observationAck{state: report.state, reportedAt: time.Now()}:
						case <-ctx.Done():
							return
						}
					} else {
						reportError(obsErr)
					}
				}
			case <-ctx.Done():
				return
			}
			if service, ok := tr.(ServiceHeartbeatTransport); ok && o.Continuous && hasDesired && !heartbeatNow().Before(nextHeartbeat) {
				reply := make(chan heartbeatDelivery, 1)
				select {
				case heartbeatRequests <- reply:
				case <-ctx.Done():
					return
				}
				var fact heartbeatDelivery
				select {
				case fact = <-reply:
				case <-ctx.Done():
					return
				}
				if fact.err == nil {
					result, err := service.SendServiceHeartbeat(ctx, fact.heartbeat)
					reportError(err)
					if err == nil && result.PolicyRefresh != nil {
						delivery := policyDelivery{update: *result.PolicyRefresh, done: make(chan error, 1)}
						select {
						case policyRefreshes <- delivery:
						case <-ctx.Done():
							return
						}
						select {
						case err := <-delivery.done:
							reportError(err)
						case <-ctx.Done():
							return
						}
					}
				} else {
					reportError(fact.err)
				}
				// The control plane rate-limits from receipt, not request start.
				// Wait the full interval after every response/application, rather
				// than spending part of it in transport or validation work.
				nextHeartbeat = heartbeatNow().Add(5 * time.Second)
			}
			if meter != nil {
				for _, batch := range meter.Pending() {
					receipt, err := tr.SendMeterBatch(ctx, batch)
					if err != nil {
						reportError(err)
						break
					}
					if err = meter.Ack(receipt); err != nil {
						reportError(err)
						break
					}
				}
			}
		}

		for {
			select {
			case <-ctx.Done():
				return
			case trig := <-telemetryTriggers:
				runTelemetryPass(trig.forceObservation)
				close(trig.done)
				resetIdleTimer()
			case <-idleTimer.C:
				runTelemetryPass(false)
				idleTimer.Reset(idleInterval)
			}
		}
	}()
	leaseInterval := o.LeaseInterval
	if r.options.FailOpenOnLeaseExpiry && leaseInterval < 5*time.Second {
		leaseInterval = 5 * time.Second
	}
	leaseTick := time.NewTicker(leaseInterval)
	defer leaseTick.Stop()
	var collectionErr error
	var lastReportedState State
	var hasLastReported bool
	var nextSteadyReport time.Time
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case delivery := <-deliveries:
			st, _ := r.Submit(ctx, delivery.desired)
			delivery.done <- st
		case req := <-observations:
			state := observe()
			if state.Desired == nil {
				req.reply <- observationDelivery{state: state, skipped: true}
				continue
			}
			now := time.Now()
			changed := !hasLastReported || !stateMaterialEqual(lastReportedState, state)
			if !req.force && !changed && now.Before(nextSteadyReport) {
				req.reply <- observationDelivery{state: state, skipped: true}
				continue
			}
			report, err := r.ObservationReport()
			req.reply <- observationDelivery{state: report, err: err}
		case ack := <-observationAcks:
			lastReportedState = ack.state
			hasLastReported = true
			nextSteadyReport = ack.reportedAt.Add(steadyObservationReportInterval)
		case reply := <-heartbeatRequests:
			factCtx, stop := context.WithTimeout(ctx, time.Second)
			fact, err := r.ServiceHeartbeat(factCtx)
			stop()
			reply <- heartbeatDelivery{heartbeat: fact, err: err}
		case delivery := <-policyRefreshes:
			refreshCtx, stop := context.WithTimeout(ctx, time.Second)
			_, err := r.ApplyPolicyRefresh(refreshCtx, delivery.update)
			stop()
			delivery.done <- err
		case <-leaseTick.C:
			state := observe()
			if state.Desired != nil {
				_, _ = r.EnforcePolicy(ctx)
			}
		}
	}
	cancel()
	var workerErr error
	quiesceTimer := time.NewTimer(5 * time.Second)
	defer quiesceTimer.Stop()
	waiters := []struct {
		ch  <-chan struct{}
		msg string
	}{
		{desiredDone, "desired poller did not quiesce on cancellation"},
		{workerDone, "transport did not quiesce on cancellation"},
		{diagnosticDone, "diagnostics did not quiesce on cancellation"},
		{coreDiagnosticDone, "core diagnostics did not quiesce on cancellation"},
		{rawDone, "raw core logs did not quiesce"},
	}
	for _, w := range waiters {
		select {
		case <-w.ch:
		case <-quiesceTimer.C:
			workerErr = errors.New(w.msg)
			goto quiesceDone
		}
	}
quiesceDone:
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer stopCancel()
	final, stopErr := r.StopOwned(stopCtx)
	if managed {
		if err := CollectManagedCounters(stopCtx, r.Root(), meter, false); err != nil && collectionErr == nil {
			collectionErr = err
		}
	}
	if meter != nil {
		for _, batch := range meter.Pending() {
			receipt, err := tr.SendMeterBatch(stopCtx, batch)
			if err != nil {
				if o.OnTransportError != nil {
					o.OnTransportError(err)
				}
				break
			}
			if err = meter.Ack(receipt); err != nil {
				if collectionErr == nil {
					collectionErr = err
				}
				break
			}
		}
	}
	// Final delivery has a fresh, small context; a failed report does not turn a
	// known local stop into a fictional remote acknowledgement.
	var preparationErr, reportErr error
	if final.Desired != nil {
		reportCtx, reportCancel := context.WithTimeout(context.Background(), time.Second)
		report, err := r.ObservationReport()
		preparationErr = err
		reportErr = err
		if preparationErr == nil {
			final = report
			reportErr = tr.ReportObservation(reportCtx, scope, final)
		}
		reportCancel()
	}
	if reportErr != nil && o.OnTransportError != nil {
		o.OnTransportError(reportErr)
	}
	if preparationErr != nil {
		return final, preparationErr
	}
	if collectionErr != nil {
		return final, collectionErr
	}
	if workerErr != nil {
		return final, workerErr
	}
	if stopErr != nil {
		return final, stopErr
	}
	return final, nil
}
func (r *Reconciler) scope() Scope { r.mu.Lock(); defer r.mu.Unlock(); return r.disk.Scope }
