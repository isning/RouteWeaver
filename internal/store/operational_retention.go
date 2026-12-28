package store

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// OperationalPruneStats summarizes records removed by PruneOperationalHistory.
type OperationalPruneStats struct {
	LeasesDeleted  int
	BudgetsDeleted int
	InboxDeleted   int
}

func (p OperationalPruneStats) Total() int {
	return p.LeasesDeleted + p.BudgetsDeleted + p.InboxDeleted
}

// PruneOperationalHistory bounds high-frequency operational tables
// (entry-admission-leases, admission-budgets, meter-inbox) in small,
// lock-yielding batches so records stay compact without stalling live writes.
func (s *Store) PruneOperationalHistory(ctx context.Context, now time.Time, retention time.Duration, batchSize int) (OperationalPruneStats, error) {
	var stats OperationalPruneStats
	if retention <= 0 {
		retention = 24 * time.Hour
	}
	if batchSize <= 0 {
		batchSize = 500
	}
	cutoff := now.UTC().Add(-retention)

	inboxIDs, err := s.collectExpiredMeterInboxIDs(ctx, cutoff)
	if err != nil {
		return stats, err
	}
	n, err := s.deleteRecordBatchYielding(ctx, "meter-inbox", inboxIDs, batchSize)
	stats.InboxDeleted = n
	if err != nil {
		return stats, err
	}

	leaseIDs, err := s.collectExpiredLeaseIDs(ctx, cutoff)
	if err != nil {
		return stats, err
	}
	n, err = s.deleteRecordBatchYielding(ctx, "entry-admission-leases", leaseIDs, batchSize)
	stats.LeasesDeleted = n
	if err != nil {
		return stats, err
	}

	var quotaCoverageActive bool
	if err := s.readDB().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM records WHERE kind=?)`, quotaCoverageKind).Scan(&quotaCoverageActive); err != nil {
		return stats, err
	}
	if !quotaCoverageActive {
		budgetIDs, err := s.collectClosedBudgetIDs(ctx, cutoff)
		if err != nil {
			return stats, err
		}
		n, err = s.deleteRecordBatchYielding(ctx, "admission-budgets", budgetIDs, batchSize)
		stats.BudgetsDeleted = n
		if err != nil {
			return stats, err
		}
	}

	if stats.Total() >= 500 {
		s.mu.Lock()
		_, _ = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(PASSIVE)`)
		_, _ = s.db.ExecContext(ctx, `PRAGMA incremental_vacuum(200)`)
		s.mu.Unlock()
	}
	return stats, nil
}

func (s *Store) collectExpiredLeaseIDs(ctx context.Context, cutoff time.Time) ([]string, error) {
	openBudgets := map[string]bool{}
	budgetRows, err := s.readDB().QueryContext(ctx, `SELECT id, data FROM records WHERE kind='admission-budgets'`)
	if err != nil {
		return nil, err
	}
	for budgetRows.Next() {
		if ctx.Err() != nil {
			budgetRows.Close()
			return nil, ctx.Err()
		}
		var id string
		var raw []byte
		if err := budgetRows.Scan(&id, &raw); err != nil {
			budgetRows.Close()
			return nil, err
		}
		plain, openErr := s.openPlain("admission-budgets", id, raw)
		if openErr != nil {
			openBudgets[id] = true
			continue
		}
		if !bytes.Contains(plain, []byte(`"closed":true`)) {
			openBudgets[id] = true
			continue
		}
		var probe struct {
			Closed bool `json:"closed"`
		}
		if json.Unmarshal(plain, &probe) != nil || !probe.Closed {
			openBudgets[id] = true
		}
	}
	if err := budgetRows.Err(); err != nil {
		budgetRows.Close()
		return nil, err
	}
	budgetRows.Close()

	rows, err := s.readDB().QueryContext(ctx, `SELECT id, data FROM records WHERE kind='entry-admission-leases'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		if ctx.Err() != nil {
			return ids, ctx.Err()
		}
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		if openBudgets[id] {
			continue
		}
		var probe struct {
			ExpiresAt time.Time `json:"expiresAt"`
		}
		if err := s.open("entry-admission-leases", id, raw, &probe); err != nil {
			continue
		}
		if !probe.ExpiresAt.IsZero() && probe.ExpiresAt.Before(cutoff) {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

func (s *Store) collectClosedBudgetIDs(ctx context.Context, cutoff time.Time) ([]string, error) {
	rows, err := s.readDB().QueryContext(ctx, `SELECT id, data FROM records WHERE kind='admission-budgets'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		if ctx.Err() != nil {
			return ids, ctx.Err()
		}
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		plain, err := s.openPlain("admission-budgets", id, raw)
		if err != nil {
			continue
		}
		if !bytes.Contains(plain, []byte(`"closed":true`)) {
			continue
		}
		var probe struct {
			Closed    bool      `json:"closed"`
			ExpiresAt time.Time `json:"expiresAt"`
		}
		if json.Unmarshal(plain, &probe) != nil {
			continue
		}
		if probe.Closed && !probe.ExpiresAt.IsZero() && probe.ExpiresAt.Before(cutoff) {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

func (s *Store) collectExpiredMeterInboxIDs(ctx context.Context, cutoff time.Time) ([]string, error) {
	rows, err := s.readDB().QueryContext(ctx, `SELECT id, data FROM records WHERE kind='meter-inbox'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type emptySeq struct {
		id  string
		seq uint64
	}
	maxSeqByStream := map[string]uint64{}
	emptyByStream := map[string][]emptySeq{}
	var ids []string

	for rows.Next() {
		if ctx.Err() != nil {
			return ids, ctx.Err()
		}
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		prefix := ""
		var seq uint64
		if idx := strings.LastIndexByte(id, ':'); idx > 0 {
			prefix = id[:idx]
			if parsed, err := strconv.ParseUint(id[idx+1:], 10, 64); err == nil {
				seq = parsed
				if seq > maxSeqByStream[prefix] {
					maxSeqByStream[prefix] = seq
				}
			}
		}
		plain, err := s.openPlain("meter-inbox", id, raw)
		if err != nil {
			continue
		}
		if bytes.Contains(plain, []byte(`"terminalEvidence"`)) {
			var probe struct {
				TerminalEvidence json.RawMessage `json:"terminalEvidence"`
			}
			if json.Unmarshal(plain, &probe) == nil && len(probe.TerminalEvidence) > 0 && string(probe.TerminalEvidence) != "null" {
				continue
			}
		}
		var probe struct {
			Samples []struct {
				ObservedAt time.Time `json:"observedAt"`
			} `json:"samples"`
		}
		if json.Unmarshal(plain, &probe) != nil {
			continue
		}
		if len(probe.Samples) == 0 {
			if prefix != "" {
				emptyByStream[prefix] = append(emptyByStream[prefix], emptySeq{id: id, seq: seq})
			}
			continue
		}
		var newest time.Time
		for _, sample := range probe.Samples {
			if sample.ObservedAt.After(newest) {
				newest = sample.ObservedAt
			}
		}
		if !newest.IsZero() && newest.Before(cutoff) {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for prefix, list := range emptyByStream {
		maxSeq := maxSeqByStream[prefix]
		for _, item := range list {
			if item.seq+16 < maxSeq {
				ids = append(ids, item.id)
			}
		}
	}
	return ids, nil
}

func (s *Store) deleteRecordBatchYielding(ctx context.Context, kind string, ids []string, batchSize int) (int, error) {
	deleted := 0
	for start := 0; start < len(ids); start += batchSize {
		if ctx.Err() != nil {
			return deleted, ctx.Err()
		}
		end := start + batchSize
		if end > len(ids) {
			end = len(ids)
		}
		batch := ids[start:end]
		s.mu.Lock()
		tx, err := s.beginWriteTx()
		if err != nil {
			s.mu.Unlock()
			return deleted, err
		}
		for _, id := range batch {
			removed, delErr := s.deleteTx(tx, kind, id)
			if delErr != nil {
				tx.Rollback()
				s.mu.Unlock()
				return deleted, delErr
			}
			if removed > 0 {
				deleted++
			}
		}
		err = tx.Commit()
		s.mu.Unlock()
		if err != nil {
			return deleted, err
		}
	}
	return deleted, nil
}
