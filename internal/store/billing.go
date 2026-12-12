package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"slices"
	"strings"
	"time"
)

type MeterBatch struct {
	UserID          string    `json:"userId"`
	RouteID         string    `json:"routeId"`
	MeterID         string    `json:"meterId"`
	Epoch           string    `json:"epoch"`
	Sequence        uint64    `json:"sequence"`
	RawBytes        int64     `json:"rawBytes"`
	UploadBytes     int64     `json:"uploadBytes,omitempty"`
	DownloadBytes   int64     `json:"downloadBytes,omitempty"`
	DirectionsKnown bool      `json:"directionsKnown,omitempty"`
	ProviderBytes   int64     `json:"providerBytes"`
	ObservedAt      time.Time `json:"observedAt"`
}
type MeterRecord struct {
	OutputID       string `json:"outputId,omitempty"`
	OutputRevision string `json:"outputRevision,omitempty"`
	BudgetID       string `json:"budgetId,omitempty"`
	MeterBatch
	IntervalStart time.Time `json:"intervalStart,omitzero"`
	IntervalEnd   time.Time `json:"intervalEnd,omitzero"`
	WeightedBytes int64     `json:"weightedBytes"`
	RateID        string    `json:"rateId"`
	RateMicros    int64     `json:"rateMicros"`
	RecordedAt    time.Time `json:"recordedAt"`
}
type Reset struct {
	ID     string    `json:"id"`
	UserID string    `json:"userId"`
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
}

func (s *Store) SetRate(v service.Rate) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !domain.ValidID(v.ID) || !domain.ValidID(v.RouteID) || v.Micros < 0 || v.Micros > 1000*service.RateScale || v.EffectiveAt.IsZero() {
		return fmt.Errorf("invalid rate revision")
	}
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec(`UPDATE counters SET value=value WHERE kind='admission-lock'`); e != nil {
		return e
	}
	var old service.Rate
	if e = s.getTx(tx, "rates", v.ID, &old); e == nil {
		return fmt.Errorf("rate revisions are immutable")
	} else if e != ErrNotFound {
		return e
	}
	all, e := s.listTx(tx, "rates")
	if e != nil {
		return e
	}
	for _, raw := range all {
		var rate service.Rate
		if e = json.Unmarshal(raw, &rate); e != nil {
			return e
		}
		if rate.RouteID == v.RouteID && rate.EffectiveAt.Equal(v.EffectiveAt) {
			return fmt.Errorf("duplicate effective boundary")
		}
	}
	budgets, e := s.listTx(tx, "admission-budgets")
	if e != nil {
		return e
	}
	for _, raw := range budgets {
		var budget admissionBudget
		if e = json.Unmarshal(raw, &budget); e != nil {
			return e
		}
		if !budget.Closed && budget.RouteID == v.RouteID && v.EffectiveAt.Before(budget.ExpiresAt) {
			return fmt.Errorf("rate boundary overlaps an issued byte budget; schedule after its expiry or settle active presences first")
		}
	}
	if e = s.putTx(tx, "rates", v.ID, v); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) Rates() ([]service.Rate, error) {
	raw, e := s.List("rates")
	out := []service.Rate{}
	for _, b := range raw {
		var v service.Rate
		if e := json.Unmarshal(b, &v); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, e
}
func (s *Store) RecordMeter(m MeterBatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !domain.ValidID(m.UserID) || !domain.ValidID(m.RouteID) || !domain.ValidID(m.MeterID) || !domain.ValidID(m.Epoch) || m.Sequence == 0 || m.RawBytes < 0 || m.ProviderBytes < 0 || m.UploadBytes < 0 || m.DownloadBytes < 0 || (m.DirectionsKnown && (m.RawBytes < m.UploadBytes || m.RawBytes-m.UploadBytes != m.DownloadBytes)) || (!m.DirectionsKnown && (m.UploadBytes != 0 || m.DownloadBytes != 0)) || m.ObservedAt.IsZero() || m.ObservedAt.After(time.Now().Add(5*time.Minute)) {
		return fmt.Errorf("invalid measured usage")
	}
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var u domain.User
	if e := s.getTx(tx, "users", m.UserID, &u); e != nil {
		return e
	}
	key := fmt.Sprintf("%s:%s:%s:%d", m.UserID, m.MeterID, m.Epoch, m.Sequence)
	var old MeterRecord
	if e := s.getTx(tx, "ledger", key, &old); e == nil {
		a, _ := json.Marshal(m)
		b, _ := json.Marshal(old.MeterBatch)
		if string(a) != string(b) {
			return fmt.Errorf("conflicting meter replay")
		}
		return nil
	} else if e != ErrNotFound {
		return e
	}
	rate := service.Rate{ID: "default-1x", Micros: service.RateScale}
	all, e := s.listTx(tx, "rates")
	if e != nil {
		return e
	}
	for _, b := range all {
		var r service.Rate
		if e = json.Unmarshal(b, &r); e != nil {
			return e
		}
		if r.RouteID == m.RouteID && !r.EffectiveAt.After(m.ObservedAt) && r.EffectiveAt.After(rate.EffectiveAt) {
			rate = r
		}
	}
	weighted, e := service.WeightedBytes(m.RawBytes, rate.Micros)
	if e != nil {
		return e
	}
	if e = s.putTx(tx, "ledger", key, MeterRecord{MeterBatch: m, WeightedBytes: weighted, RateID: rate.ID, RateMicros: rate.Micros, RecordedAt: time.Now().UTC()}); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) Usage(user string, start, end time.Time) (service.UsageTotals, error) {
	return s.UsageContext(context.Background(), user, start, end)
}

// UsageDirections returns payload upload/download totals only when every
// nonzero payload ledger record in the requested window has an observed split.
// Legacy aggregate counters remain unknown rather than being represented as 0.
func (s *Store) UsageDirections(ctx context.Context, user string, start, end time.Time) (upload, download int64, known bool, err error) {
	known = true
	err = s.readSnapshot(ctx, func(tx *sql.Tx) error {
		consume := func(id string, data []byte, strictOwner bool) error {
			var record MeterRecord
			if err := s.open("ledger", id, data, &record); err != nil {
				return err
			}
			if record.UserID != user {
				if strictOwner {
					return fmt.Errorf("usage history owner mismatch")
				}
				return nil
			}
			if record.ObservedAt.Before(start) || !end.IsZero() && !record.ObservedAt.Before(end) || record.RawBytes == 0 {
				return nil
			}
			if !record.DirectionsKnown || record.UploadBytes < 0 || record.DownloadBytes < 0 || record.UploadBytes > math.MaxInt64-upload || record.DownloadBytes > math.MaxInt64-download || record.UploadBytes > math.MaxInt64-record.DownloadBytes || record.UploadBytes+record.DownloadBytes != record.RawBytes {
				known = false
				return nil
			}
			upload += record.UploadBytes
			download += record.DownloadBytes
			return nil
		}
		consumeRows := func(rows *sql.Rows, strictOwner bool) (int64, error) {
			defer rows.Close()
			var count int64
			for rows.Next() {
				if err := ctx.Err(); err != nil {
					return count, err
				}
				var id string
				var data []byte
				if err := rows.Scan(&id, &data); err != nil {
					return count, err
				}
				count++
				if err := consume(id, data, strictOwner); err != nil {
					return count, err
				}
			}
			return count, rows.Err()
		}
		if generation, clean, indexErr := s.usageGenerationTx(tx); indexErr == nil && clean {
			if valid, indexErr := s.usageHistoryValidTx(ctx, tx, generation); indexErr == nil && valid {
				token := s.usageHistoryToken(user)
				expected, found, complete, indexErr := s.readUsageHistoryCountTx(ctx, tx, token)
				if !found && indexErr == nil {
					complete = true
				}
				if indexErr == nil && complete {
					rows, qErr := tx.QueryContext(ctx, `SELECT h.id,r.data FROM usage_history AS h LEFT JOIN records AS r ON r.kind='ledger' AND r.id=h.id WHERE h.account=? ORDER BY h.id`, token)
					if qErr == nil {
						count, cErr := consumeRows(rows, true)
						if cErr == nil && count == expected {
							return nil
						}
					}
				}
				// The index was unusable or incomplete. Discard its partial result
				// before falling back to the canonical encrypted ledger below.
				upload, download, known = 0, 0, true
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id,data FROM records WHERE kind='ledger' ORDER BY id`)
		if err != nil {
			return err
		}
		_, err = consumeRows(rows, false)
		return err
	})
	return
}

// UsageContext reduces complete owner history in a single read snapshot, using
// authenticated derived membership when valid and otherwise scanning canonical
// history. Both paths use O(maximum record) memory and the same exact reducer.
// It never substitutes the future-inclusive current-cycle projection.
func (s *Store) UsageContext(ctx context.Context, user string, start, end time.Time) (totals service.UsageTotals, err error) {
	err = s.readSnapshot(ctx, func(tx *sql.Tx) error {
		if indexed, usable, indexErr := s.indexedUsageTx(ctx, tx, user, start, end); indexErr == nil && usable {
			totals = indexed
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, e := tx.QueryContext(ctx, `SELECT id,data FROM records WHERE kind='ledger' ORDER BY id`)
		if e != nil {
			return e
		}
		defer rows.Close()
		totals, e = reduceUsageRecords(func(r *MeterRecord) (bool, error) {
			if !rows.Next() {
				return false, rows.Err()
			}
			var id string
			var data []byte
			if e := rows.Scan(&id, &data); e != nil {
				return false, e
			}
			if e := s.open("ledger", id, data, r); e != nil {
				return false, e
			}
			return true, nil
		}, user, start, end)
		return e
	})
	if err != nil {
		return service.UsageTotals{}, err
	}
	return totals, nil
}
func aggregateUsageRecords(raw []json.RawMessage, user string, start, end time.Time) (service.UsageTotals, error) {
	i := 0
	return reduceUsageRecords(func(r *MeterRecord) (bool, error) {
		if i == len(raw) {
			return false, nil
		}
		b := raw[i]
		i++
		return true, json.Unmarshal(b, r)
	}, user, start, end)
}
func reduceUsageRecords(next func(*MeterRecord) (bool, error), user string, start, end time.Time) (service.UsageTotals, error) {
	v := service.UsageTotals{}
	weightedMicros := new(big.Int)
	for {
		var r MeterRecord
		more, e := next(&r)
		if e != nil {
			return v, e
		}
		if !more {
			break
		}
		if r.UserID != user || r.ObservedAt.Before(start) || !end.IsZero() && !r.ObservedAt.Before(end) {
			continue
		}
		if r.RawBytes > math.MaxInt64-v.RawBytes || r.ProviderBytes > math.MaxInt64-v.ProviderBytes {
			return v, fmt.Errorf("usage aggregate overflow")
		}
		v.RawBytes += r.RawBytes
		weightedMicros.Add(weightedMicros, new(big.Int).Mul(big.NewInt(r.RawBytes), big.NewInt(r.RateMicros)))
		v.ProviderBytes += r.ProviderBytes
	}
	weightedMicros.Add(weightedMicros, big.NewInt(service.RateScale-1))
	weightedMicros.Div(weightedMicros, big.NewInt(service.RateScale))
	if !weightedMicros.IsInt64() {
		return v, fmt.Errorf("weighted aggregate overflow")
	}
	v.WeightedBytes = weightedMicros.Int64()
	return v, nil
}
func (s *Store) ManualReset(user, reason string, at time.Time) error {
	if reason == "" || at.IsZero() {
		return fmt.Errorf("reset reason and time required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWriteTx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.resetUsageTx(tx, []string{user}, reason, at); err != nil {
		return err
	}
	return tx.Commit()
}

// ManualResetBatch commits the reset boundary, receipt and audits together.
func (s *Store) ManualResetBatch(actor, operation string, ids []string, reason string, at time.Time) error {
	if err := validateUserBatch(ids); err != nil {
		return err
	}
	reason = strings.TrimSpace(reason)
	if !domain.ValidID(operation) || reason == "" || len(reason) > 1024 || at.IsZero() {
		return fmt.Errorf("operation ID, reset reason and time required")
	}
	ordered := slices.Clone(ids)
	slices.Sort(ordered)
	type receipt struct {
		UserIDs []string `json:"userIds"`
		Reason  string   `json:"reason"`
	}
	key := actor + ":" + operation
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWriteTx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var existing receipt
	switch err := s.getTx(tx, "usage-reset-batches", key, &existing); err {
	case nil:
		if !slices.Equal(existing.UserIDs, ordered) || existing.Reason != reason {
			return ErrConflict
		}
		return nil
	case ErrNotFound:
	default:
		return err
	}
	if err := s.resetUsageTx(tx, ordered, reason, at); err != nil {
		return err
	}
	for _, id := range ordered {
		auditID := rand.Text()
		if err := s.putTx(tx, "audit", auditID, AuditEvent{
			ID: auditID, ActorID: actor, Action: "usage.reset", TargetID: id, At: at,
		}); err != nil {
			return err
		}
	}
	if err := s.putTx(tx, "usage-reset-batches", key, receipt{UserIDs: ordered, Reason: reason}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) resetUsageTx(tx *sql.Tx, ids []string, reason string, at time.Time) error {
	selected := make(map[string]bool, len(ids))
	for _, id := range ids {
		var user domain.User
		if err := s.getTx(tx, "users", id, &user); err != nil {
			return err
		}
		selected[id] = true
	}
	budgets, err := s.listTx(tx, "admission-budgets")
	if err != nil {
		return err
	}
	for _, raw := range budgets {
		var budget admissionBudget
		if err := json.Unmarshal(raw, &budget); err != nil {
			return err
		}
		if !budget.Closed && selected[budget.AccountID] && (!budget.Finite || budget.GrantedRaw > budget.SettledRaw) {
			return fmt.Errorf("settle active or unresolved byte budgets before a manual reset")
		}
	}
	resetID := fmt.Sprint(at.UnixNano())
	for _, id := range ids {
		if err := s.putTx(tx, "resets", id+":"+resetID, Reset{ID: resetID, UserID: id, Reason: reason, At: at}); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) LastReset(user string, after, before time.Time) (time.Time, error) {
	raw, e := s.List("resets")
	latest := after
	for _, b := range raw {
		var r Reset
		if e := json.Unmarshal(b, &r); e != nil {
			return latest, e
		}
		if r.UserID == user && r.At.After(latest) && !r.At.After(before) {
			latest = r.At
		}
	}
	return latest, e
}
