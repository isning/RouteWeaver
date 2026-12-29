package store

import (
	"context"
	"database/sql"
	"routeweaver/internal/domain"
	"time"
)

type insightWindowScanMeta struct {
	ownerStamp         []byte
	expected           int64
	scannedRows        int64
	scannedBytes       int
	maxRecordBytes     int
	noRecordsAfterAsOf bool
}

func (s *Store) verifyInsightLedgerIndexTx(ctx context.Context, tx *sql.Tx, user string) (token string, ownerStamp []byte, expected int64, err error) {
	var account domain.User
	if e := s.getTx(tx, "users", user, &account); e != nil {
		return "", nil, 0, e
	}
	generation, clean, e := s.usageGenerationTx(tx)
	if e != nil {
		return "", nil, 0, e
	}
	if !clean {
		return "", nil, 0, ErrInsightsUnavailable
	}
	valid, e := s.usageHistoryValidTx(ctx, tx, generation)
	if e != nil {
		return "", nil, 0, e
	}
	if !valid {
		return "", nil, 0, ErrInsightsUnavailable
	}
	var indexSQL string
	if e := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_schema WHERE type='index' AND name='usage_history_window'`).Scan(&indexSQL); e != nil || indexSQL != "CREATE INDEX usage_history_window ON usage_history(account,observed_second,id)" {
		return "", nil, 0, ErrInsightsUnavailable
	}
	token = s.usageHistoryToken(user)
	ownerStamp, expected, found, valid, e := s.readUsageHistoryOwnerStampTx(ctx, tx, token)
	if e != nil {
		return "", nil, 0, e
	}
	if (!valid && found) || expected < 0 {
		return "", nil, 0, ErrInsightsUnavailable
	}
	if !found {
		ownerStamp = []byte{}
	}
	return token, ownerStamp, expected, nil
}

// visitInsightLedgerWindowTx only reads authenticated canonical ledger records
// through the verified, bounded owner/time index. It never silently truncates or
// falls back to a whole-ledger scan. Callers choose their existing bucket logic.
func (s *Store) visitInsightLedgerWindowTx(ctx context.Context, tx *sql.Tx, user string, start, now time.Time, visit func(MeterRecord) error) error {
	_, err := s.visitInsightLedgerWindowWithMetaTx(ctx, tx, user, start, now, visit)
	return err
}

func (s *Store) visitInsightLedgerWindowWithMetaTx(ctx context.Context, tx *sql.Tx, user string, start, now time.Time, visit func(MeterRecord) error) (insightWindowScanMeta, error) {
	token, ownerStamp, expected, e := s.verifyInsightLedgerIndexTx(ctx, tx, user)
	if e != nil {
		return insightWindowScanMeta{}, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT h.id,h.observed_second,CASE WHEN length(r.data)<=? THEN r.data ELSE NULL END FROM usage_history h INDEXED BY usage_history_window LEFT JOIN records r ON r.kind='ledger' AND r.id=h.id WHERE h.account=? AND h.observed_second>=? AND h.observed_second<=? ORDER BY h.observed_second,h.id LIMIT ?`, insightsRecordBytes, token, start.Unix(), now.Unix(), insightsRowLimit+1)
	if e != nil {
		return insightWindowScanMeta{}, e
	}
	count := int64(0)
	readBytes := 0
	maxRecBytes := 0
	sawAfterNow := false
	for rows.Next() {
		if e = ctx.Err(); e != nil {
			rows.Close()
			return insightWindowScanMeta{}, e
		}
		count++
		if count > int64(insightsRowLimit) {
			rows.Close()
			return insightWindowScanMeta{}, ErrInsightsUnavailable
		}
		var id string
		var raw []byte
		var record MeterRecord
		var observedSecond int64
		if e = rows.Scan(&id, &observedSecond, &raw); e != nil {
			rows.Close()
			return insightWindowScanMeta{}, e
		}
		if len(raw) > maxRecBytes {
			maxRecBytes = len(raw)
		}
		readBytes += len(raw)
		if readBytes > insightsReadBytesLimit {
			rows.Close()
			return insightWindowScanMeta{}, ErrInsightsUnavailable
		}
		if e = s.open("ledger", id, raw, &record); e != nil {
			rows.Close()
			return insightWindowScanMeta{}, ErrInsightsUnavailable
		}
		if record.UserID != user || record.ObservedAt.Unix() != observedSecond || !validUsageContribution(&record) || record.ObservedAt.IsZero() {
			rows.Close()
			return insightWindowScanMeta{}, ErrInsightsUnavailable
		}
		if record.ObservedAt.After(now) {
			sawAfterNow = true
			continue
		}
		if e = visit(record); e != nil {
			rows.Close()
			return insightWindowScanMeta{}, e
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return insightWindowScanMeta{}, e
	}
	if count > expected {
		return insightWindowScanMeta{}, ErrInsightsUnavailable
	}
	var hasLaterSecond bool
	if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_history INDEXED BY usage_history_window WHERE account=? AND observed_second>?)`, token, now.Unix()).Scan(&hasLaterSecond); e != nil {
		return insightWindowScanMeta{}, e
	}

	return insightWindowScanMeta{
		ownerStamp:         ownerStamp,
		expected:           expected,
		scannedRows:        count,
		scannedBytes:       readBytes,
		maxRecordBytes:     maxRecBytes,
		noRecordsAfterAsOf: !sawAfterNow && !hasLaterSecond,
	}, nil
}
