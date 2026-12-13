package agent

import (
	"errors"
	"math"
)

func stateMaterialEqual(a, b State) bool {
	if a.HighestAccepted != b.HighestAccepted ||
		a.Phase != b.Phase ||
		a.Code != b.Code ||
		a.NativeChecked != b.NativeChecked ||
		a.RecoveryRequired != b.RecoveryRequired ||
		a.AccessDecision != b.AccessDecision {
		return false
	}
	if (a.Desired == nil) != (b.Desired == nil) || (a.Desired != nil && *a.Desired != *b.Desired) {
		return false
	}
	if (a.LastKnownValid == nil) != (b.LastKnownValid == nil) || (a.LastKnownValid != nil && *a.LastKnownValid != *b.LastKnownValid) {
		return false
	}
	if (a.Observed == nil) != (b.Observed == nil) {
		return false
	}
	if a.Observed != nil {
		if a.Observed.Identity != b.Observed.Identity ||
			a.Observed.Known != b.Observed.Known ||
			a.Observed.Quiescent != b.Observed.Quiescent ||
			a.Observed.Evidence != b.Observed.Evidence {
			return false
		}
	}
	return true
}

// ObservationReport snapshots current facts with a durable enrollment-scoped
// sequence before transport. Gaps are safe; reuse after restart is not. Callers
// must retry the returned snapshot unchanged, never stamp an older saved state.
func (r *Reconciler) ObservationReport() (State, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return State{}, errors.New("agent is closed")
	}
	if r.disk.State.Desired == nil {
		return copyState(r.disk.State), nil
	}
	if r.disk.ReportSequence == math.MaxUint64 {
		return State{}, errors.New("observation sequence exhausted; reenrollment required")
	}
	r.disk.ReportSequence++
	if err := r.persist(); err != nil {
		return State{}, err
	}
	report := copyState(r.disk.State)
	report.ReportSequence = r.disk.ReportSequence
	return report, nil
}
