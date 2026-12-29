package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

type AdmissionBudgetReview struct {
	LeaseID    string         `json:"leaseId"`
	AccountID  string         `json:"accountId"`
	RouteID    string         `json:"routeId"`
	EntryID    string         `json:"entryId"`
	SubjectID  string         `json:"subjectId"`
	Scope      AdmissionScope `json:"scope"`
	Digest     string         `json:"digest"`
	GrantedRaw uint64         `json:"grantedRaw,string"`
	SettledRaw uint64         `json:"settledRaw,string"`
	Finite     bool           `json:"finite"`
	Closed     bool           `json:"closed"`
	Unresolved bool           `json:"unresolved"`
	ExpiresAt  time.Time      `json:"expiresAt"`
}
type AdmissionBudgetResolution struct {
	LeaseID        string    `json:"leaseId"`
	ExpectedDigest string    `json:"expectedDigest"`
	AdmittedBytes  uint64    `json:"admittedBytes,string"`
	RuntimeStopped bool      `json:"runtimeStopped"`
	Reason         string    `json:"reason"`
	Evidence       string    `json:"evidence"`
	ActorID        string    `json:"actorId"`
	At             time.Time `json:"at"`
}

func budgetDigest(b admissionBudget) string {
	raw, _ := json.Marshal(b)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func (s *Store) AdmissionBudgetReviews(instance string, now time.Time) ([]AdmissionBudgetReview, error) {
	tx, e := s.readDB().BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	raw, e := s.listTx(tx, "entry-admission-leases")
	if e != nil {
		return nil, e
	}
	budgetRaws, e := s.listTx(tx, "admission-budgets")
	if e != nil {
		return nil, e
	}
	budgetsByID := make(map[string]admissionBudget, len(budgetRaws))
	for _, br := range budgetRaws {
		var b admissionBudget
		if e = json.Unmarshal(br, &b); e != nil {
			return nil, e
		}
		budgetsByID[b.LeaseID] = b
	}
	out := []AdmissionBudgetReview{}
	seenLeases := make(map[string]bool, len(raw))
	for _, r := range raw {
		var lease admissionLease
		if e = json.Unmarshal(r, &lease); e != nil {
			return nil, e
		}
		seenLeases[lease.ID] = true
		if lease.Scope.InstanceID != instance {
			continue
		}
		b, ok := budgetsByID[lease.ID]
		if !ok {
			continue
		}
		out = append(out, AdmissionBudgetReview{LeaseID: b.LeaseID, AccountID: b.AccountID, RouteID: b.RouteID, EntryID: lease.Binding.EntryID, SubjectID: lease.Binding.SubjectID, Scope: lease.Scope, Digest: budgetDigest(b), GrantedRaw: b.GrantedRaw, SettledRaw: b.SettledRaw, Finite: b.Finite, Closed: b.Closed, Unresolved: !b.Closed && !now.Before(b.ExpiresAt) && (!b.Finite || b.GrantedRaw > b.SettledRaw), ExpiresAt: b.ExpiresAt})
	}
	for _, b := range budgetsByID {
		if seenLeases[b.LeaseID] || b.Closed {
			continue
		}
		out = append(out, AdmissionBudgetReview{LeaseID: b.LeaseID, AccountID: b.AccountID, RouteID: b.RouteID, Scope: AdmissionScope{InstanceID: instance}, Digest: budgetDigest(b), GrantedRaw: b.GrantedRaw, SettledRaw: b.SettledRaw, Finite: b.Finite, Closed: b.Closed, Unresolved: !now.Before(b.ExpiresAt) && (!b.Finite || b.GrantedRaw > b.SettledRaw), ExpiresAt: b.ExpiresAt})
	}
	return out, nil
}

func (s *Store) ResolveAdmissionAnomaly(instance, anomalyID, actorID, reason string, now time.Time) error {
	if instance == "" || anomalyID == "" || actorID == "" || strings.TrimSpace(reason) == "" || len(reason) > 2048 {
		return invalidInputf("instance, anomaly id, actor and reason required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var anomaly AdmissionAnomaly
	if e = s.getTx(tx, "admission-anomalies", anomalyID, &anomaly); e != nil {
		return e
	}
	if anomaly.Scope.InstanceID != instance {
		return ErrNotFound
	}
	if _, e = s.deleteTx(tx, "accounting-holds", anomaly.Binding.UserID+":"+anomalyID); e != nil {
		return e
	}
	if _, e = s.deleteTx(tx, "admission-anomalies", anomalyID); e != nil {
		return e
	}
	auditID := "admission-anomaly-resolved:" + anomalyID
	if e = s.putTx(tx, "audit", auditID, AuditEvent{ID: auditID, ActorID: actorID, Action: "admission-anomaly.resolved", TargetID: anomalyID, At: now}); e != nil {
		return e
	}
	return tx.Commit()
}

// ResolveAdmissionBudget is an explicit operator attestation, not automated
// inference. It accepts a reviewed final total only after the runtime is stopped;
// the original reservation and durable resolution evidence remain available.
func (s *Store) ResolveAdmissionBudget(instance string, in AdmissionBudgetResolution, now time.Time) error {
	if !in.RuntimeStopped || strings.TrimSpace(in.Reason) == "" || strings.TrimSpace(in.Evidence) == "" || in.ActorID == "" || len(in.Reason) > 2048 || len(in.Evidence) > 2048 {
		return invalidInputf("stopped runtime, final measurement evidence, actor and reason required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec(`UPDATE counters SET value=value WHERE kind='admission-lock'`); e != nil {
		return e
	}
	var lease admissionLease
	if e = s.getTx(tx, "entry-admission-leases", in.LeaseID, &lease); e != nil {
		return e
	}
	if lease.Scope.InstanceID != instance {
		return ErrNotFound
	}
	var b admissionBudget
	if e = s.getTx(tx, "admission-budgets", in.LeaseID, &b); e != nil {
		return e
	}
	if b.Closed || budgetDigest(b) != in.ExpectedDigest {
		return ErrConflict
	}
	if e = s.settleAdmissionBudgetWithSource(tx, &b, AdmissionRequest{AdmittedBytes: in.AdmittedBytes, Final: true}, now, "reviewed"); e != nil {
		return e
	}
	if lease.ExpiresAt.After(now) {
		lease.ExpiresAt = now
		if e = s.putTx(tx, "entry-admission-leases", lease.ID, lease); e != nil {
			return e
		}
	}
	in.At = now
	if e = s.putTx(tx, "admission-budget-resolutions", lease.ID, in); e != nil {
		return e
	}
	id := "budget-final:" + lease.ID
	if e = s.putTx(tx, "audit", id, AuditEvent{ID: id, ActorID: in.ActorID, Action: "admission-budget.reviewed-final", TargetID: lease.ID, At: now}); e != nil {
		return e
	}
	return tx.Commit()
}

// CloseSupersededInstanceBudgets finalizes expired, unclosed connection
// admission budgets on instance that were issued strictly before activatedAt
// (the confirmed activation timestamp of the current ObservedConformant
// runtime operation, proving the prior runtime process has terminated).
func (s *Store) readAdmissionGenerationsRO() (budgetGen, leaseGen int64, ok bool) {
	tx, err := s.readDB().BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, 0, false
	}
	defer tx.Rollback()
	bg, bClean, bErr := s.admissionLiveGenerationTx(tx, budgetLive)
	lg, lClean, lErr := s.admissionLiveGenerationTx(tx, leaseLive)
	if bErr != nil || lErr != nil || !bClean || !lClean {
		return 0, 0, false
	}
	return bg, lg, true
}

func (s *Store) computeOrphanSupersededCutoffTx(tx *sql.Tx, activatedAt time.Time) time.Time {
	orphanCutoff := activatedAt
	desiredRaws, dErr := s.listTx(tx, "agent-desired")
	if dErr != nil || len(desiredRaws) == 0 {
		return orphanCutoff
	}
	for _, dRaw := range desiredRaws {
		var desired struct {
			InstanceID  string `json:"instanceId"`
			OperationID string `json:"operationId"`
		}
		if json.Unmarshal(dRaw, &desired) != nil || desired.OperationID == "" {
			return time.Time{}
		}
		var opAt time.Time
		if s.getTx(tx, "agent-operation-received", desired.OperationID, &opAt) != nil || opAt.IsZero() {
			return time.Time{}
		}
		if opAt.Before(orphanCutoff) {
			orphanCutoff = opAt
		}
	}
	return orphanCutoff
}

func (s *Store) collectOpenSupersededCandidatesTx(tx *sql.Tx, maxCutoff time.Time) ([]admissionBudget, error) {
	closedMarker := []byte(`"closed":true`)
	var open []admissionBudget
	err := s.scanPlainTx(tx, "admission-budgets", func(_ string, raw []byte) (bool, error) {
		if bytes.Contains(raw, closedMarker) {
			return false, nil
		}
		var b admissionBudget
		if json.Unmarshal(raw, &b) != nil || b.Closed || !b.IssuedAt.Before(maxCutoff) {
			return false, nil
		}
		open = append(open, b)
		return false, nil
	})
	return open, err
}

func (s *Store) CloseSupersededInstanceBudgets(instance string, activatedAt, now time.Time) error {
	if instance == "" || activatedAt.IsZero() || now.Before(activatedAt) {
		return nil
	}
	if bg, lg, ok := s.readAdmissionGenerationsRO(); ok {
		s.supersededMu.Lock()
		cached, exists := s.supersededCache[instance]
		s.supersededMu.Unlock()
		if exists && cached.activatedAt.Equal(activatedAt) && cached.budgetGen == bg && cached.leaseGen == lg && (cached.nextExpiry.IsZero() || now.Before(cached.nextExpiry)) {
			return nil
		}
	}
	// Pre-scan open superseded budgets on a read-only connection so steady-state
	// conformant heartbeats never acquire Store.mu or SQLite's admission writer lock.
	if rtx, rErr := s.readDB().BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true}); rErr == nil {
		bg, bClean, bErr := s.admissionLiveGenerationTx(rtx, budgetLive)
		lg, lClean, lErr := s.admissionLiveGenerationTx(rtx, leaseLive)
		orphanCutoff := s.computeOrphanSupersededCutoffTx(rtx, activatedAt)
		maxCutoff := activatedAt
		if orphanCutoff.After(maxCutoff) {
			maxCutoff = orphanCutoff
		}
		candidates, scanErr := s.collectOpenSupersededCandidatesTx(rtx, maxCutoff)
		needWrite := scanErr != nil
		var roNextExpiry time.Time
		if !needWrite {
			for _, b := range candidates {
				var lease admissionLease
				hasLease := false
				switch lGetErr := s.getTx(rtx, "entry-admission-leases", b.LeaseID, &lease); lGetErr {
				case nil:
					hasLease = lease.ID != ""
				case ErrNotFound:
				default:
					needWrite = true
				}
				if needWrite {
					break
				}
				cutoff := activatedAt
				if hasLease {
					if lease.Scope.InstanceID != instance {
						continue
					}
				} else {
					if orphanCutoff.IsZero() {
						continue
					}
					cutoff = orphanCutoff
				}
				if !b.IssuedAt.Before(cutoff) {
					continue
				}
				if now.Before(b.ExpiresAt) {
					if roNextExpiry.IsZero() || b.ExpiresAt.Before(roNextExpiry) {
						roNextExpiry = b.ExpiresAt
					}
					continue
				}
				needWrite = true
				break
			}
		}
		_ = rtx.Rollback()
		if !needWrite {
			if bErr == nil && lErr == nil && bClean && lClean {
				s.supersededMu.Lock()
				if s.supersededCache == nil {
					s.supersededCache = map[string]supersededSweepEntry{}
				}
				s.supersededCache[instance] = supersededSweepEntry{
					activatedAt: activatedAt,
					budgetGen:   bg,
					leaseGen:    lg,
					nextExpiry:  roNextExpiry,
				}
				s.supersededMu.Unlock()
			}
			return nil
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec(`UPDATE counters SET value=value WHERE kind='admission-lock'`); e != nil {
		return e
	}
	orphanCutoff := s.computeOrphanSupersededCutoffTx(tx, activatedAt)
	maxCutoff := activatedAt
	if orphanCutoff.After(maxCutoff) {
		maxCutoff = orphanCutoff
	}
	openBudgets, e := s.collectOpenSupersededCandidatesTx(tx, maxCutoff)
	if e != nil {
		return e
	}
	changed := false
	var nextExpiry time.Time
	for _, b := range openBudgets {
		var lease admissionLease
		hasLease := false
		if lErr := s.getTx(tx, "entry-admission-leases", b.LeaseID, &lease); lErr == nil && lease.ID != "" {
			hasLease = true
		} else if lErr != nil && lErr != ErrNotFound {
			return lErr
		}
		cutoff := activatedAt
		if hasLease {
			if lease.Scope.InstanceID != instance {
				continue
			}
		} else {
			if orphanCutoff.IsZero() {
				continue
			}
			cutoff = orphanCutoff
		}
		if !b.IssuedAt.Before(cutoff) {
			continue
		}
		if now.Before(b.ExpiresAt) {
			if nextExpiry.IsZero() || b.ExpiresAt.Before(nextExpiry) {
				nextExpiry = b.ExpiresAt
			}
			continue
		}
		req := AdmissionRequest{
			AdmittedBytes:   b.SettledRaw,
			DirectionsKnown: b.DirectionsKnown,
			Final:           true,
		}
		if b.DirectionsKnown {
			req.UploadBytes = b.SettledUpload
			req.DownloadBytes = b.SettledDownload
		}
		if err := s.settleAdmissionBudgetWithSource(tx, &b, req, now, "generation-superseded"); err != nil {
			if errors.Is(err, ErrAdmissionEvidence) || errors.Is(err, ErrConflict) {
				continue
			}
			return err
		}
		if hasLease && lease.ExpiresAt.After(now) {
			lease.ExpiresAt = now
			if err := s.putTx(tx, "entry-admission-leases", lease.ID, lease); err != nil {
				return err
			}
		}
		changed = true
	}
	bg, bClean, _ := s.admissionLiveGenerationTx(tx, budgetLive)
	lg, lClean, _ := s.admissionLiveGenerationTx(tx, leaseLive)
	if changed {
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	if bClean && lClean {
		s.supersededMu.Lock()
		if s.supersededCache == nil {
			s.supersededCache = map[string]supersededSweepEntry{}
		}
		s.supersededCache[instance] = supersededSweepEntry{
			activatedAt: activatedAt,
			budgetGen:   bg,
			leaseGen:    lg,
			nextExpiry:  nextExpiry,
		}
		s.supersededMu.Unlock()
	}
	return nil
}
