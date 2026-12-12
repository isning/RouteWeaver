package agent

import (
	"context"
	"errors"
)

func (r *Reconciler) validateTransitionLocked(d Desired) error {
	if d.Action == "stop" {
		return nil
	}
	if previousPolicy := r.disk.LatestPolicy; previousPolicy != nil {
		now := r.options.Now()
		if leaseDecision(*previousPolicy, now, r.disk.LastWallTime, r.options.MaxLease) != "allowed" && leaseDecision(d.Lease, now, r.disk.LastWallTime, r.options.MaxLease) == "allowed" && !d.Lease.IssuedAt.After(r.disk.PolicyIssuedHighWater) {
			return errors.New("restoring access requires a newly issued current policy lease after the accepted denial")
		}
	}
	return nil
}

// The old adapter retains ownership checks; the new adapter never receives
// permission to signal a process associated with another executable identity.
func (r *Reconciler) stopTransitionSourceLocked(ctx context.Context) error {
	if r.disk.LastValid == nil {
		return ErrUnknownRuntime
	}
	source := r.disk.LastValid.Identity()
	old, err := r.adapterForDesiredLocked(*r.disk.LastValid)
	if err != nil {
		return err
	}
	observed, err := old.Observe(ctx, r.root)
	if err != nil || !observed.Known || !observed.Quiescent || (observed.Generation != 0 && observed.Identity != source) {
		return ErrUnknownRuntime
	}
	if observed.Generation != 0 {
		restrictor, ok := old.(PolicyRestrictor)
		if !ok {
			return ErrUnsupportedActivation
		}
		if err = restrictor.Restrict(ctx, r.root); err != nil {
			return err
		}
	}
	observed, err = old.Observe(ctx, r.root)
	if err != nil || !observed.Known || !observed.Quiescent || observed.Generation != 0 {
		return ErrUnknownRuntime
	}
	r.disk.State.Observed = nil
	return r.persist()
}

// observeRuntimeLocked tries only the explicitly known target and previous
// identity. It never weakens either adapter's executable/process ownership test.
func (r *Reconciler) observeRuntimeLocked(ctx context.Context, d Desired) (Adapter, Observation, error) {
	if d.Action == "stop" && r.disk.LastValid != nil {
		d = *r.disk.LastValid
	}
	target, err := r.adapterForDesiredLocked(d)
	if err != nil {
		if r.disk.Stage == "" && r.disk.LastValid != nil {
			previous := r.disk.LastValid
			old, oldErr := r.adapterForDesiredLocked(*previous)
			if oldErr != nil {
				return nil, Observation{}, oldErr
			}
			observed, oldErr := old.Observe(ctx, r.root)
			if oldErr == nil && observed.Known && observed.Quiescent && (observed.Generation == 0 || observed.Identity == previous.Identity()) {
				return old, observed, nil
			}
			return nil, Observation{}, ErrUnknownRuntime
		}
		return nil, Observation{}, err
	}
	observed, targetErr := target.Observe(ctx, r.root)
	if targetErr == nil && observed.Known && observed.Quiescent && observed.Identity == d.Identity() {
		return target, observed, nil
	}
	previous := r.disk.LastValid
	if previous == nil || (previous.AdapterID == d.AdapterID && previous.CoreVersion == d.CoreVersion) {
		return target, observed, targetErr
	}
	old, err := r.adapterForDesiredLocked(*previous)
	if err != nil {
		return nil, Observation{}, err
	}
	oldObservation, oldErr := old.Observe(ctx, r.root)
	if oldErr == nil && oldObservation.Known && oldObservation.Quiescent && oldObservation.Identity == previous.Identity() {
		if targetErr == nil && observed.Known && observed.Generation != 0 && observed.Identity != oldObservation.Identity {
			return nil, Observation{}, ErrUnknownRuntime
		}
		return old, oldObservation, nil
	}
	if targetErr == nil && observed.Known && observed.Quiescent && observed.Generation == 0 && oldErr == nil && oldObservation.Known && oldObservation.Quiescent && oldObservation.Generation == 0 {
		return target, observed, nil
	}
	return nil, Observation{}, ErrUnknownRuntime
}
