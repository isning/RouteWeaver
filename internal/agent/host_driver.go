package agent

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"strings"
	"time"

	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
)

type HostControlPlaneTransport interface {
	ReceiveHostAssignments(context.Context) (controlprotocol.HostAssignments, error)
}

func (t *HTTPTransport) ReceiveHostAssignments(ctx context.Context) (controlprotocol.HostAssignments, error) {
	var manifest controlprotocol.HostAssignments
	raw, status, err := t.request(ctx, "GET", "/api/agent/hosts/"+url.PathEscape(t.scope.NodeID)+"/assignments?platform="+runtime.GOOS+"-"+runtime.GOARCH, nil)
	if err != nil {
		return manifest, err
	}
	if status != 200 {
		return manifest, &TransportError{Status: status, Code: "host_assignments_unavailable"}
	}
	if err = decodeWire(raw, &manifest); err != nil {
		return manifest, errors.New("invalid host assignment response")
	}
	return manifest, nil
}

type HostDriverOptions struct {
	ObserveHost           func(context.Context) error
	NodeID                string
	EnrollmentEpoch       string
	PollInterval          time.Duration
	ShutdownTimeout       time.Duration
	FailOpenOnLeaseExpiry bool
	StartInstance         func(context.Context, controlprotocol.HostAssignment) error
	OnInstanceError       func(string, error)
	OnTransportError      func(error)
}
type hostWorker struct {
	assignment controlprotocol.HostAssignment
	cancel     context.CancelFunc
	done       chan struct{}
	finished   bool
	removed    bool
	pending    *controlprotocol.HostAssignment
	failures   int
	nextRetry  time.Time
	startedAt  time.Time
}
type hostWorkerResult struct {
	id     string
	worker *hostWorker
	err    error
}

func validateHostAssignments(m controlprotocol.HostAssignments, o HostDriverOptions) error {
	if m.NodeID != o.NodeID || m.EnrollmentEpoch != o.EnrollmentEpoch || (!o.FailOpenOnLeaseExpiry && !time.Now().Before(m.ExpiresAt)) || m.Instances == nil || len(m.Instances) > controlprotocol.MaxHostInstances {
		return errors.New("host assignment scope invalid or expired")
	}
	seen := map[string]bool{}
	for _, a := range m.Instances {
		if !domain.ValidID(a.Instance.ID) || a.Instance.HostID != m.NodeID || a.Scope.NodeID != m.NodeID || a.Scope.InstanceID != a.Instance.ID || !domain.ValidID(a.Scope.EnrollmentEpoch) || a.Token == "" || len(a.Token) > 8192 || strings.ContainsAny(a.Token, "\r\n\x00") || seen[a.Instance.ID] {
			return errors.New("invalid or duplicate host core assignment")
		}
		seen[a.Instance.ID] = true
	}
	return nil
}
func sameHostWorker(a, b controlprotocol.HostAssignment) bool {
	return a.Scope == b.Scope && a.Token == b.Token
}

// RunHostDriver is one host's long-lived agent. Every core retains its own
// reconciliation lane, durable journal, credentials, generations and leases.
// Network failure never replaces a verified assignment with a partial list.
func RunHostDriver(parent context.Context, tr HostControlPlaneTransport, o HostDriverOptions) error {
	if tr == nil || !domain.ValidID(o.NodeID) || !domain.ValidID(o.EnrollmentEpoch) || o.StartInstance == nil || o.PollInterval <= 0 || o.PollInterval > time.Minute || o.ShutdownTimeout <= 0 || o.ShutdownTimeout > time.Minute {
		return errors.New("bounded host agent configuration required")
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	workers := map[string]*hostWorker{}
	completed := make(chan hostWorkerResult, controlprotocol.MaxHostInstances)
	start := func(a controlprotocol.HostAssignment, failures int) {
		childCtx, stop := context.WithCancel(ctx)
		worker := &hostWorker{
			assignment: a,
			cancel:     stop,
			done:       make(chan struct{}),
			failures:   failures,
			startedAt:  time.Now(),
		}
		workers[a.Instance.ID] = worker
		go func() {
			err := o.StartInstance(childCtx, a)
			close(worker.done)
			select {
			case completed <- hostWorkerResult{id: a.Instance.ID, worker: worker, err: err}:
			case <-ctx.Done():
			}
		}()
	}
	stopAll := func() error {
		cancel()
		for _, worker := range workers {
			worker.cancel()
		}
		timer := time.NewTimer(o.ShutdownTimeout)
		defer timer.Stop()
		for _, worker := range workers {
			select {
			case <-worker.done:
			case <-timer.C:
				return errors.New("host core shutdown requires reconciliation")
			}
		}
		return nil
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	var expires time.Time
	consecutiveAuthFailures := 0
	for {
		select {
		case <-ctx.Done():
			return stopAll()
		case result := <-completed:
			if workers[result.id] != result.worker {
				continue
			}
			worker := result.worker
			worker.finished = true
			if result.err != nil && worker.pending == nil && ctx.Err() == nil && o.OnInstanceError != nil {
				o.OnInstanceError(result.id, result.err)
			}
			if worker.pending != nil && (o.FailOpenOnLeaseExpiry || time.Now().Before(expires)) && ctx.Err() == nil {
				next := *worker.pending
				delete(workers, result.id)
				start(next, 0)
				continue
			}
			if !worker.removed && ctx.Err() == nil {
				if time.Since(worker.startedAt) >= max(o.PollInterval, 30*time.Second) {
					worker.failures = 0
				}
				worker.failures++
				worker.nextRetry = time.Now().Add(hostWorkerBackoff(worker.failures, o.PollInterval))
			}
		case <-timer.C:
			if !o.FailOpenOnLeaseExpiry && !expires.IsZero() && !time.Now().Before(expires) {
				return stopAll()
			}
			pollCtx := ctx
			stopPoll := func() {}
			if !o.FailOpenOnLeaseExpiry && !expires.IsZero() {
				pollCtx, stopPoll = context.WithDeadline(ctx, expires)
			}
			manifest, err := tr.ReceiveHostAssignments(pollCtx)
			stopPoll()
			if err != nil {
				var failure *TransportError
				if errors.As(err, &failure) && (failure.Status == 401 || failure.Status == 403) {
					consecutiveAuthFailures++
					if o.OnTransportError != nil {
						o.OnTransportError(err)
					}
					if consecutiveAuthFailures >= 3 {
						stopErr := stopAll()
						if stopErr != nil {
							return stopErr
						}
						return errors.New("host agent authorization revoked or expired")
					}
					if ctx.Err() != nil {
						return stopAll()
					}
					if !o.FailOpenOnLeaseExpiry && !expires.IsZero() && !time.Now().Before(expires) {
						return stopAll()
					}
					if o.FailOpenOnLeaseExpiry {
						timer.Reset(o.PollInterval)
					} else {
						timer.Reset(hostPollDelay(o.PollInterval, expires))
					}
					continue
				}
				if ctx.Err() != nil {
					return stopAll()
				}
				if o.OnTransportError != nil {
					o.OnTransportError(err)
				}
				// An accepted authority deadline is independent of successful polling.
				if !o.FailOpenOnLeaseExpiry && !expires.IsZero() && !time.Now().Before(expires) {
					return stopAll()
				}
				if o.FailOpenOnLeaseExpiry {
					timer.Reset(o.PollInterval)
				} else {
					timer.Reset(hostPollDelay(o.PollInterval, expires))
				}
				continue
			}
			consecutiveAuthFailures = 0
			if err = validateHostAssignments(manifest, o); err != nil {
				if o.OnTransportError != nil {
					o.OnTransportError(err)
				}
				if !o.FailOpenOnLeaseExpiry && !expires.IsZero() && !time.Now().Before(expires) {
					return stopAll()
				}
				if o.FailOpenOnLeaseExpiry {
					timer.Reset(o.PollInterval)
				} else {
					timer.Reset(hostPollDelay(o.PollInterval, expires))
				}
				continue
			}
			expires = manifest.ExpiresAt
			if o.ObserveHost != nil {
				var observationCtx context.Context
				var stopObservation context.CancelFunc
				if o.FailOpenOnLeaseExpiry {
					observationCtx, stopObservation = context.WithTimeout(ctx, 5*time.Second)
				} else {
					observationCtx, stopObservation = context.WithDeadline(ctx, expires)
				}
				err := o.ObserveHost(observationCtx)
				stopObservation()
				if err != nil && o.OnTransportError != nil {
					o.OnTransportError(err)
				}
			}
			desired := map[string]controlprotocol.HostAssignment{}
			for _, a := range manifest.Instances {
				desired[a.Instance.ID] = a
			}
			for id, worker := range workers {
				next, exists := desired[id]
				if !exists {
					worker.removed = true
					worker.pending = nil
					worker.cancel()
					if worker.finished {
						delete(workers, id)
					}
					continue
				}
				if worker.removed || worker.pending != nil || !sameHostWorker(worker.assignment, next) {
					if worker.finished {
						delete(workers, id)
						start(next, 0)
					} else {
						copy := next
						worker.pending = &copy
						worker.cancel()
					}
				} else if worker.finished && !time.Now().Before(worker.nextRetry) {
					failures := worker.failures
					delete(workers, id)
					start(next, failures)
				}
			}
			for id, a := range desired {
				if _, exists := workers[id]; !exists {
					start(a, 0)
				}
			}
			if o.FailOpenOnLeaseExpiry {
				timer.Reset(o.PollInterval)
			} else {
				timer.Reset(hostPollDelay(o.PollInterval, expires))
			}
		}
	}
}

func hostWorkerError(id string, err error) error {
	return fmt.Errorf("core %s requires reconciliation: %w", id, err)
}

func hostPollDelay(interval time.Duration, expires time.Time) time.Duration {
	if !expires.IsZero() {
		remaining := time.Until(expires)
		if remaining < 0 {
			return 0
		}
		if remaining < interval {
			return remaining
		}
	}
	return interval
}

func hostWorkerBackoff(failures int, base time.Duration) time.Duration {
	if base <= 0 {
		base = time.Second
	}
	if failures < 1 {
		failures = 1
	}
	maxBackoff := max(base, 30*time.Second)
	delay := base
	for i := 1; i < failures && delay < maxBackoff; i++ {
		if delay > maxBackoff/2 {
			delay = maxBackoff
			break
		}
		delay *= 2
	}
	if delay > maxBackoff {
		return maxBackoff
	}
	return delay
}
