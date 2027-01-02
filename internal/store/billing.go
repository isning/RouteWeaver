package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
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
		return invalidInputf("invalid rate revision")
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
		return invalidInputf("rate revisions are immutable")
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
			return invalidInputf("duplicate effective boundary")
		}
	}
	closedMarker := []byte(`"closed":true`)
	if e = s.scanPlainTx(tx, "admission-budgets", func(_ string, raw []byte) (bool, error) {
		if bytes.Contains(raw, closedMarker) {
			return false, nil
		}
		var budget admissionBudget
		if err := json.Unmarshal(raw, &budget); err != nil {
			return false, err
		}
		if !budget.Closed && budget.RouteID == v.RouteID && v.EffectiveAt.Before(budget.ExpiresAt) {
			return true, invalidInputf("rate boundary overlaps an issued byte budget; schedule after its expiry or settle active presences first")
		}
		return false, nil
	}); e != nil {
		return e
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
		return invalidInputf("invalid measured usage")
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
			return invalidInputf("conflicting meter replay")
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
		return invalidInputf("%w", e)
	}
	if e = s.putTx(tx, "ledger", key, MeterRecord{MeterBatch: m, WeightedBytes: weighted, RateID: rate.ID, RateMicros: rate.Micros, RecordedAt: time.Now().UTC()}); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) Usage(user string, start, end time.Time) (service.UsageTotals, error) {
	return s.UsageContext(context.Background(), user, start, end)
}

const maxUsageOwnerDeltas = 4096

func (s *Store) resetUsageCaches() {
	s.usageCacheMu.Lock()
	s.usageCache = nil
	s.usageDeltas = nil
	s.userInsightsCache = nil
	s.outputInsightsCache = nil
	s.usageCacheMu.Unlock()
}

func (s *Store) recordUsageOwnerDeltas(deltas map[string]usageOwnerDelta) {
	if len(deltas) == 0 {
		return
	}
	s.usageCacheMu.Lock()
	defer s.usageCacheMu.Unlock()
	if s.usageDeltas == nil {
		s.usageDeltas = make(map[string][]usageOwnerDelta, len(deltas))
	}
	for user, d := range deltas {
		list := append(s.usageDeltas[user], d)
		if len(list) > maxUsageOwnerDeltas {
			keep := maxUsageOwnerDeltas / 2
			trimmed := make([]usageOwnerDelta, keep)
			copy(trimmed, list[len(list)-keep:])
			list = trimmed
		}
		s.usageDeltas[user] = list
	}
}

func (s *Store) collectAppendOnlyUsageDeltasLocked(user string, fromStamp, toStamp []byte) ([]usageOwnerDelta, bool) {
	if fromStamp == nil || toStamp == nil {
		return nil, false
	}
	if bytes.Equal(fromStamp, toStamp) {
		return nil, true
	}
	list := s.usageDeltas[user]
	if len(list) == 0 {
		return nil, false
	}
	target := toStamp
	var rev []usageOwnerDelta
	for i := len(list) - 1; i >= 0; i-- {
		d := list[i]
		if !bytes.Equal(d.nextStamp, target) {
			continue
		}
		if d.old != nil || d.next == nil {
			return nil, false
		}
		rev = append(rev, d)
		target = d.prevStamp
		if bytes.Equal(target, fromStamp) {
			slices.Reverse(rev)
			return rev, true
		}
	}
	return nil, false
}

func makeUsageCacheKey(user string, start time.Time) usageCacheKey {
	if start.IsZero() {
		return usageCacheKey{user: user, startIsZero: true}
	}
	u := start.UTC()
	return usageCacheKey{user: user, startUnix: u.Unix(), startNano: int32(u.Nanosecond())}
}

func usageCacheMatchesEnd(entry usageCacheEntry, end time.Time) bool {
	if end.IsZero() {
		return !entry.hasExcluded
	}
	if entry.hasIncluded && !entry.maxIncludedAt.Before(end) {
		return false
	}
	if entry.hasExcluded && entry.minExcludedAt.Before(end) {
		return false
	}
	return true
}

func applyRecordToUsageEntry(entry *usageCacheEntry, weightedMicros *big.Int, record *MeterRecord, start, end time.Time) bool {
	if record.ObservedAt.Before(start) {
		return true
	}
	if !end.IsZero() && !record.ObservedAt.Before(end) {
		if !entry.hasExcluded || record.ObservedAt.Before(entry.minExcludedAt) {
			entry.hasExcluded = true
			entry.minExcludedAt = record.ObservedAt
		}
		return true
	}
	if !entry.hasIncluded || record.ObservedAt.After(entry.maxIncludedAt) {
		entry.hasIncluded = true
		entry.maxIncludedAt = record.ObservedAt
	}
	if record.RawBytes < 0 || record.ProviderBytes < 0 || record.RateMicros < 0 ||
		record.RawBytes > math.MaxInt64-entry.totals.RawBytes ||
		record.ProviderBytes > math.MaxInt64-entry.totals.ProviderBytes {
		return false
	}
	entry.totals.RawBytes += record.RawBytes
	weightedMicros.Add(weightedMicros, new(big.Int).Mul(big.NewInt(record.RawBytes), big.NewInt(record.RateMicros)))
	entry.totals.ProviderBytes += record.ProviderBytes
	if record.RawBytes != 0 && entry.directionsKnown {
		if !record.DirectionsKnown || record.UploadBytes < 0 || record.DownloadBytes < 0 ||
			record.UploadBytes > math.MaxInt64-entry.upload ||
			record.DownloadBytes > math.MaxInt64-entry.download ||
			record.UploadBytes > math.MaxInt64-record.DownloadBytes ||
			record.UploadBytes+record.DownloadBytes != record.RawBytes {
			entry.directionsKnown = false
		} else {
			entry.upload += record.UploadBytes
			entry.download += record.DownloadBytes
		}
	}
	return true
}

func (s *Store) lookupOrAdvanceUsageCache(user string, start, end time.Time, ownerStamp []byte) (usageCacheEntry, bool) {
	if ownerStamp == nil {
		return usageCacheEntry{}, false
	}
	key := makeUsageCacheKey(user, start)
	s.usageCacheMu.RLock()
	entry, ok := s.usageCache[key]
	if ok && entry.ownerStamp != nil && bytes.Equal(entry.ownerStamp, ownerStamp) && usageCacheMatchesEnd(entry, end) {
		s.usageCacheMu.RUnlock()
		return entry, true
	}
	s.usageCacheMu.RUnlock()

	s.usageCacheMu.Lock()
	defer s.usageCacheMu.Unlock()
	entry, ok = s.usageCache[key]
	if !ok || entry.ownerStamp == nil || !usageCacheMatchesEnd(entry, end) {
		return usageCacheEntry{}, false
	}
	deltas, chainOK := s.collectAppendOnlyUsageDeltasLocked(user, entry.ownerStamp, ownerStamp)
	if !chainOK {
		return usageCacheEntry{}, false
	}
	if len(deltas) == 0 {
		return entry, true
	}
	weightedMicros, ok := new(big.Int).SetString(entry.weightedMicros, 10)
	if !ok || weightedMicros.Sign() < 0 {
		return usageCacheEntry{}, false
	}
	next := entry
	for _, d := range deltas {
		if d.next.UserID != user || !applyRecordToUsageEntry(&next, weightedMicros, d.next, start, end) {
			return usageCacheEntry{}, false
		}
	}
	rounded := new(big.Int).Add(weightedMicros, big.NewInt(service.RateScale-1))
	rounded.Div(rounded, big.NewInt(service.RateScale))
	if !rounded.IsInt64() {
		return usageCacheEntry{}, false
	}
	next.totals.WeightedBytes = rounded.Int64()
	next.weightedMicros = weightedMicros.String()
	next.ownerStamp = bytes.Clone(ownerStamp)
	s.usageCache[key] = next
	return next, true
}

func (s *Store) storeUsageCache(user string, start time.Time, entry usageCacheEntry) {
	if entry.ownerStamp == nil {
		return
	}
	entry.ownerStamp = bytes.Clone(entry.ownerStamp)
	s.usageCacheMu.Lock()
	defer s.usageCacheMu.Unlock()
	if s.usageCache == nil || len(s.usageCache) >= 1024 {
		s.usageCache = make(map[usageCacheKey]usageCacheEntry)
	}
	s.usageCache[makeUsageCacheKey(user, start)] = entry
}

type usageScanResult struct {
	entry     usageCacheEntry
	totalsErr error
}

func (s *Store) scanUsageSnapshotTx(ctx context.Context, tx *sql.Tx, user string, start, end time.Time) (res usageScanResult, generation int64, clean bool, err error) {
	generation, clean, genErr := s.usageGenerationTx(tx)

	reduceFromRows := func(rows *sql.Rows, strictOwner bool) (usageScanResult, int64, error) {
		defer rows.Close()
		out := usageScanResult{
			entry: usageCacheEntry{directionsKnown: true},
		}
		weightedMicros := new(big.Int)
		var count int64
		var plain []byte
		for rows.Next() {
			if err := ctx.Err(); err != nil {
				return out, count, err
			}
			var id string
			var data []byte
			if err := rows.Scan(&id, &data); err != nil {
				return out, count, err
			}
			var err error
			plain, err = s.openPlainInto(plain[:0], "ledger", id, data)
			if err != nil {
				return out, count, err
			}
			var record MeterRecord
			if err := json.Unmarshal(plain, &record); err != nil {
				return out, count, err
			}
			if record.UserID != user {
				if strictOwner {
					return out, count, fmt.Errorf("usage history owner mismatch")
				}
				continue
			}
			count++
			if record.ObservedAt.Before(start) {
				continue
			}
			if !end.IsZero() && !record.ObservedAt.Before(end) {
				if !out.entry.hasExcluded || record.ObservedAt.Before(out.entry.minExcludedAt) {
					out.entry.hasExcluded = true
					out.entry.minExcludedAt = record.ObservedAt
				}
				continue
			}
			if !out.entry.hasIncluded || record.ObservedAt.After(out.entry.maxIncludedAt) {
				out.entry.hasIncluded = true
				out.entry.maxIncludedAt = record.ObservedAt
			}
			if out.totalsErr == nil {
				if record.RawBytes > math.MaxInt64-out.entry.totals.RawBytes || record.ProviderBytes > math.MaxInt64-out.entry.totals.ProviderBytes {
					out.totalsErr = fmt.Errorf("usage aggregate overflow")
				} else {
					out.entry.totals.RawBytes += record.RawBytes
					weightedMicros.Add(weightedMicros, new(big.Int).Mul(big.NewInt(record.RawBytes), big.NewInt(record.RateMicros)))
					out.entry.totals.ProviderBytes += record.ProviderBytes
				}
			}
			if record.RawBytes != 0 && out.entry.directionsKnown {
				if !record.DirectionsKnown || record.UploadBytes < 0 || record.DownloadBytes < 0 ||
					record.UploadBytes > math.MaxInt64-out.entry.upload ||
					record.DownloadBytes > math.MaxInt64-out.entry.download ||
					record.UploadBytes > math.MaxInt64-record.DownloadBytes ||
					record.UploadBytes+record.DownloadBytes != record.RawBytes {
					out.entry.directionsKnown = false
				} else {
					out.entry.upload += record.UploadBytes
					out.entry.download += record.DownloadBytes
				}
			}
		}
		if err := rows.Err(); err != nil {
			return out, count, err
		}
		if out.totalsErr == nil {
			out.entry.weightedMicros = weightedMicros.String()
			rounded := new(big.Int).Add(weightedMicros, big.NewInt(service.RateScale-1))
			rounded.Div(rounded, big.NewInt(service.RateScale))
			if !rounded.IsInt64() {
				out.totalsErr = fmt.Errorf("weighted aggregate overflow")
			} else {
				out.entry.totals.WeightedBytes = rounded.Int64()
			}
		}
		return out, count, nil
	}

	if genErr == nil && clean {
		if valid, indexErr := s.usageHistoryValidTx(ctx, tx, generation); indexErr == nil && valid {
			token := s.usageHistoryToken(user)
			ownerStamp, expected, found, complete, indexErr := s.readUsageHistoryOwnerStampTx(ctx, tx, token)
			if !found && indexErr == nil {
				complete = true
				ownerStamp = []byte{}
			}
			if indexErr == nil && complete {
				if entry, ok := s.lookupOrAdvanceUsageCache(user, start, end, ownerStamp); ok {
					return usageScanResult{entry: entry}, generation, true, nil
				}
				if err := s.acquireUsageScan(ctx); err != nil {
					return usageScanResult{}, generation, false, err
				}
				if entry, ok := s.lookupOrAdvanceUsageCache(user, start, end, ownerStamp); ok {
					s.releaseUsageScan()
					return usageScanResult{entry: entry}, generation, true, nil
				}
				var rows *sql.Rows
				var qErr error
				strictOwner := true
				if expected > 16384 {
					strictOwner = false
					rows, qErr = tx.QueryContext(ctx, `SELECT id,data FROM records WHERE kind='ledger' ORDER BY id`)
				} else {
					rows, qErr = tx.QueryContext(ctx, `SELECT h.id,r.data FROM usage_history AS h LEFT JOIN records AS r ON r.kind='ledger' AND r.id=h.id WHERE h.account=? ORDER BY h.id`, token)
				}
				if qErr == nil {
					indexedRes, count, cErr := reduceFromRows(rows, strictOwner)
					if cErr == nil && count == expected {
						indexedRes.entry.ownerStamp = ownerStamp
						if indexedRes.totalsErr == nil {
							s.storeUsageCache(user, start, indexedRes.entry)
						}
						s.reclaimIdleHeap()
						s.releaseUsageScan()
						return indexedRes, generation, true, nil
					}
					s.reclaimIdleHeap()
					s.releaseUsageScan()
					if errors.Is(cErr, context.Canceled) || errors.Is(cErr, context.DeadlineExceeded) {
						return usageScanResult{}, generation, false, cErr
					}
				} else {
					s.releaseUsageScan()
				}
			}
		}
	}

	s.resetUsageCaches()
	if err := s.acquireUsageScan(ctx); err != nil {
		return usageScanResult{}, generation, false, err
	}
	defer s.releaseUsageScan()
	rows, err := tx.QueryContext(ctx, `SELECT id,data FROM records WHERE kind='ledger' ORDER BY id`)
	if err != nil {
		return usageScanResult{}, generation, false, err
	}
	canonicalRes, _, err := reduceFromRows(rows, false)
	s.reclaimIdleHeap()
	if err != nil {
		return usageScanResult{}, generation, false, err
	}
	return canonicalRes, generation, genErr == nil && clean, nil
}

// UsageDirections returns payload upload/download totals only when every
// nonzero payload ledger record in the requested window has an observed split.
// Legacy aggregate counters remain unknown rather than being represented as 0.
func (s *Store) UsageDirections(ctx context.Context, user string, start, end time.Time) (upload, download int64, known bool, err error) {
	if err = ctx.Err(); err != nil {
		return 0, 0, false, err
	}
	err = s.readSnapshot(ctx, func(tx *sql.Tx) error {
		res, _, _, scanErr := s.scanUsageSnapshotTx(ctx, tx, user, start, end)
		if scanErr != nil {
			return scanErr
		}
		upload = res.entry.upload
		download = res.entry.download
		known = res.entry.directionsKnown
		return nil
	})
	return
}

// UsageContext reduces complete owner history in a single read snapshot, using
// authenticated derived membership when valid and otherwise scanning canonical
// history. Both paths use O(maximum record) memory and the same exact reducer.
// It never substitutes the future-inclusive current-cycle projection.
func (s *Store) UsageContext(ctx context.Context, user string, start, end time.Time) (totals service.UsageTotals, err error) {
	if err = ctx.Err(); err != nil {
		return service.UsageTotals{}, err
	}
	err = s.readSnapshot(ctx, func(tx *sql.Tx) error {
		res, _, _, scanErr := s.scanUsageSnapshotTx(ctx, tx, user, start, end)
		if scanErr != nil {
			return scanErr
		}
		if res.totalsErr != nil {
			return res.totalsErr
		}
		totals = res.entry.totals
		return nil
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
		return invalidInputf("reset reason and time required")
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
		return invalidInputf("operation ID, reset reason and time required")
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
	closedMarker := []byte(`"closed":true`)
	if err := s.scanPlainTx(tx, "admission-budgets", func(_ string, raw []byte) (bool, error) {
		if bytes.Contains(raw, closedMarker) {
			return false, nil
		}
		var budget admissionBudget
		if err := json.Unmarshal(raw, &budget); err != nil {
			return false, err
		}
		if !budget.Closed && selected[budget.AccountID] && (!budget.Finite || budget.GrantedRaw > budget.SettledRaw) {
			return true, invalidInputf("settle active or unresolved byte budgets before a manual reset")
		}
		return false, nil
	}); err != nil {
		return err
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
