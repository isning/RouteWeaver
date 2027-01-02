package store

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"routeweaver/internal/service"
	"time"
)

// This is only a membership index, not another accounting authority. Every query
// decrypts the selected canonical facts and uses the unchanged exact reducer.
// Counts plus distinct canonical IDs and checked ownership prove completeness;
// the authenticated generation fence also detects mutation/replay of derived
// rows. Exact trigger definitions reject presently replaced/no-op fences. As
// with canonical projections, hostile SQL that disables then restores identical
// triggers before observation can conceal prior writes; this is not external
// anti-rollback state. Reopen NEVER trusts any previously derived state.
type usageHistoryStamp struct {
	Canonical int64 `json:"canonical"`
	Derived   int64 `json:"derived"`
}

func (s *Store) usageHistoryToken(owner string) string {
	mac := hmac.New(sha256.New, s.usageLookupKey)
	mac.Write([]byte("routeweaver/usage-history/owner/v1\x00"))
	mac.Write([]byte(owner))
	return hex.EncodeToString(mac.Sum(nil))
}
func (s *Store) sealUsageHistory(purpose string, value any) ([]byte, error) {
	plain, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, s.usageAEAD.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.usageAEAD.Seal(nonce, nonce, plain, []byte("routeweaver/usage-history/v1/"+purpose)), nil
}
func (s *Store) openUsageHistory(purpose string, data []byte, value any) bool {
	n := s.usageAEAD.NonceSize()
	if len(data) < n {
		return false
	}
	plain, err := s.usageAEAD.Open(nil, data[:n], data[n:], []byte("routeweaver/usage-history/v1/"+purpose))
	return err == nil && json.Unmarshal(plain, value) == nil
}

// Exact definitions are shared with installers. A same-name no-op trigger must
// not turn unsigned metadata back into apparently complete history.
var usageHistoryTriggerDefinitions = func() map[string]string {
	definitions := map[string]string{
		"usage_ledger_insert": usageLedgerInsertTrigger,
		"usage_ledger_update": usageLedgerUpdateTrigger,
		"usage_ledger_delete": usageLedgerDeleteTrigger,
	}
	for _, table := range []string{"usage_history", "usage_history_owners"} {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			name := table + "_" + op
			definitions[name] = `CREATE TRIGGER ` + name + ` AFTER ` + op + ` ON ` + table + ` BEGIN
    SELECT CASE WHEN (SELECT generation FROM usage_history_state WHERE id=1)>=9223372036854775807 THEN RAISE(ABORT,'history generation exhausted') END;
    UPDATE usage_history_state SET generation=generation+1 WHERE id=1;
   END`
		}
	}
	return definitions
}()

func usageHistoryTriggersValidTx(ctx context.Context, tx *sql.Tx) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name,CASE WHEN length(sql)<=4096 THEN sql ELSE NULL END FROM sqlite_schema WHERE type='trigger' AND name IN ('usage_ledger_insert','usage_ledger_update','usage_ledger_delete','usage_history_INSERT','usage_history_UPDATE','usage_history_DELETE','usage_history_owners_INSERT','usage_history_owners_UPDATE','usage_history_owners_DELETE')`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var name string
		var definition []byte
		if err = rows.Scan(&name, &definition); err != nil {
			return false, err
		}
		if string(definition) != usageHistoryTriggerDefinitions[name] {
			return false, nil
		}
		count++
	}
	return count == len(usageHistoryTriggerDefinitions), rows.Err()
}

// Runs inside initializeUsageProjection's startup writer reservation. Building
// before publication adds startup work but never puts a complete-history writer
// lock on a live overview/admission request. Memory is O(one canonical record).
func (s *Store) initializeUsageHistoryTx(tx *sql.Tx) error {
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS usage_history(account TEXT NOT NULL,id TEXT NOT NULL,observed_second INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(account,id));
 CREATE TABLE IF NOT EXISTS usage_history_owners(account TEXT PRIMARY KEY,data BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS usage_history_state(id INTEGER PRIMARY KEY CHECK(id=1),generation INTEGER NOT NULL,data BLOB NOT NULL);`); err != nil {
		return err
	}
	for _, table := range []string{"usage_history", "usage_history_owners"} {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			name := table + "_" + op
			if _, err := tx.Exec(`DROP TRIGGER IF EXISTS ` + name); err != nil {
				return err
			}
		}
	}
	// Rebuild the disposable membership index on every open. Drop the secondary
	// window index during bulk loading so B-tree construction happens in one pass.
	if _, err := tx.Exec(`DROP INDEX IF EXISTS usage_history_window; DELETE FROM usage_history; DELETE FROM usage_history_owners; DELETE FROM usage_history_state; INSERT INTO usage_history_state VALUES(1,0,X'');`); err != nil {
		return err
	}
	// Populate before installing derived mutation triggers: the final fence is
	// issued only after the whole canonical scan and all owner counts succeed.
	insertStmt, err := tx.Prepare(`INSERT INTO usage_history(account,id,observed_second) VALUES(?,?,?)`)
	if err != nil {
		return err
	}
	defer insertStmt.Close()
	rows, err := tx.Query(`SELECT id,data FROM records WHERE kind='ledger' ORDER BY id`)
	if err != nil {
		return err
	}
	valid := true
	var plain []byte
	tokens := map[string]string{}
	for rows.Next() {
		var id string
		var raw []byte
		var record MeterRecord
		if err = rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return err
		}
		plain, err = s.openPlainInto(plain[:0], "ledger", id, raw)
		if err != nil || json.Unmarshal(plain, &record) != nil {
			valid = false
			break
		}
		tok, ok := tokens[record.UserID]
		if !ok {
			tok = s.usageHistoryToken(record.UserID)
			tokens[record.UserID] = tok
		}
		if _, err = insertStmt.Exec(tok, id, record.ObservedAt.Unix()); err != nil {
			rows.Close()
			return err
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`CREATE INDEX IF NOT EXISTS usage_history_window ON usage_history(account,observed_second,id)`); err != nil {
		return err
	}
	if valid {
		counts, err := tx.Query(`SELECT account,count(*) FROM usage_history GROUP BY account`)
		if err != nil {
			return err
		}
		for counts.Next() {
			var token string
			var count int64
			if err = counts.Scan(&token, &count); err != nil {
				counts.Close()
				return err
			}
			if err = s.writeUsageHistoryCountTx(tx, token, count); err != nil {
				counts.Close()
				return err
			}
		}
		err = counts.Err()
		counts.Close()
		if err != nil {
			return err
		}
	}
	for _, table := range []string{"usage_history", "usage_history_owners"} {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			name := table + "_" + op
			if _, err := tx.Exec(usageHistoryTriggerDefinitions[name]); err != nil {
				return err
			}
		}
	}
	if !valid {
		return nil
	} // Canonical typed decoding remains authoritative at read.
	return s.writeUsageHistoryStampTx(tx, 0)
}

func (s *Store) usageHistoryValidTx(ctx context.Context, tx *sql.Tx, canonical int64) (bool, error) {
	var generation int64
	var data []byte
	err := tx.QueryRowContext(ctx, `SELECT generation,CASE WHEN length(data)<=4096 THEN data ELSE NULL END FROM usage_history_state WHERE id=1`).Scan(&generation, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var stamp usageHistoryStamp
	if generation < 0 || !s.openUsageHistory("stamp", data, &stamp) || stamp.Canonical != canonical || stamp.Derived != generation {
		return false, nil
	}
	return usageHistoryTriggersValidTx(ctx, tx)
}
func (s *Store) writeUsageHistoryStampTx(tx *sql.Tx, canonical int64) error {
	var generation int64
	if err := tx.QueryRow(`SELECT generation FROM usage_history_state WHERE id=1`).Scan(&generation); err != nil {
		return err
	}
	data, err := s.sealUsageHistory("stamp", usageHistoryStamp{Canonical: canonical, Derived: generation})
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE usage_history_state SET data=? WHERE id=1`, data)
	return err
}
func (s *Store) readUsageHistoryOwnerStampTx(ctx context.Context, tx *sql.Tx, token string) (stamp []byte, count int64, found, valid bool, err error) {
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT CASE WHEN length(data)<=4096 THEN data ELSE NULL END FROM usage_history_owners WHERE account=?`, token).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, false, false, nil
	}
	if err != nil {
		return nil, 0, false, false, err
	}
	found = true
	valid = s.openUsageHistory("count/"+token, raw, &count) && count >= 0
	if valid {
		stamp = bytes.Clone(raw)
	}
	return stamp, count, found, valid, nil
}
func (s *Store) readUsageHistoryCountTx(ctx context.Context, tx *sql.Tx, token string) (count int64, found, valid bool, err error) {
	_, count, found, valid, err = s.readUsageHistoryOwnerStampTx(ctx, tx, token)
	return count, found, valid, err
}
func (s *Store) writeUsageHistoryOwnerStampTx(tx *sql.Tx, token string, count int64) ([]byte, error) {
	data, err := s.sealUsageHistory("count/"+token, count)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(`INSERT INTO usage_history_owners(account,data) VALUES(?,?) ON CONFLICT(account) DO UPDATE SET data=excluded.data`, token, data)
	if err != nil {
		return nil, err
	}
	return data, nil
}
func (s *Store) writeUsageHistoryCountTx(tx *sql.Tx, token string, count int64) error {
	_, err := s.writeUsageHistoryOwnerStampTx(tx, token, count)
	return err
}

// usageHistoryLedgerIDsTx returns all canonical ledger record IDs for user via
// the verified usage_history index. Returns ok=false if the index is not ready
// or fails authenticity checks, signaling callers to fall back to canonical scan.
func (s *Store) usageHistoryLedgerIDsTx(tx *sql.Tx, user string) ([]string, bool, error) {
	ctx := context.Background()
	generation, clean, err := s.usageGenerationTx(tx)
	if err != nil || !clean {
		return nil, false, err
	}
	valid, err := s.usageHistoryValidTx(ctx, tx, generation)
	if err != nil || !valid {
		return nil, false, err
	}
	token := s.usageHistoryToken(user)
	expected, found, countValid, err := s.readUsageHistoryCountTx(ctx, tx, token)
	if err != nil {
		return nil, false, err
	}
	if (!countValid && found) || expected < 0 {
		return nil, false, nil
	}
	if !found || expected == 0 {
		return nil, true, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM usage_history WHERE account=? ORDER BY id`, token)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	ids := make([]string, 0, expected)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, false, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if int64(len(ids)) != expected {
		return nil, false, nil
	}
	return ids, true, nil
}

// Called after one canonical mutation, before acknowledging its existing cycle
// projection generation. A dirty history fence is never repaired by ordinary
// writes or cycle projection invalidation; only startup reconstructs it.
func (s *Store) updateUsageHistoryTx(tx *sql.Tx, before int64, id string, old, next *MeterRecord, nextCipherLen int) (map[string]usageOwnerDelta, error) {
	valid, err := s.usageHistoryValidTx(context.Background(), tx, before)
	if err != nil {
		return nil, err
	}
	if !valid {
		return nil, nil
	}
	delta := map[string]int64{}
	tokenToUser := map[string]string{}
	if old != nil {
		tok := s.usageHistoryToken(old.UserID)
		delta[tok]--
		tokenToUser[tok] = old.UserID
	}
	if next != nil {
		tok := s.usageHistoryToken(next.UserID)
		delta[tok]++
		tokenToUser[tok] = next.UserID
	}
	recorded := make(map[string]usageOwnerDelta, len(delta))
	for token, d := range delta {
		prevStamp, count, found, valid, err := s.readUsageHistoryOwnerStampTx(context.Background(), tx, token)
		if err != nil {
			return nil, err
		}
		// Missing is known-empty only under a valid global index fence and when no
		// prior row belongs to this owner. Missing proof alone never proves empty.
		if !found {
			valid = old == nil || s.usageHistoryToken(old.UserID) != token
			prevStamp = []byte{}
		}
		if !valid || d < 0 && count < -d || d > 0 && count > math.MaxInt64-d {
			_, err = tx.Exec(`UPDATE usage_history_state SET data=X'' WHERE id=1`)
			return nil, err
		}
		nextStamp, err := s.writeUsageHistoryOwnerStampTx(tx, token, count+d)
		if err != nil {
			return nil, err
		}
		user := tokenToUser[token]
		var oldCopy, nextCopy *MeterRecord
		if old != nil && old.UserID == user {
			cp := *old
			oldCopy = &cp
		}
		cipherLen := 0
		if next != nil && next.UserID == user {
			cp := *next
			nextCopy = &cp
			cipherLen = nextCipherLen
		}
		recorded[user] = usageOwnerDelta{
			prevStamp: prevStamp,
			nextStamp: bytes.Clone(nextStamp),
			cipherLen: cipherLen,
			old:       oldCopy,
			next:      nextCopy,
		}
	}
	if old != nil {
		result, err := tx.Exec(`DELETE FROM usage_history WHERE account=? AND id=?`, s.usageHistoryToken(old.UserID), id)
		if err != nil {
			return nil, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n != 1 {
			_, err = tx.Exec(`UPDATE usage_history_state SET data=X'' WHERE id=1`)
			return nil, err
		}
	}
	if next != nil {
		if _, err = tx.Exec(`INSERT INTO usage_history(account,id,observed_second) VALUES(?,?,?)`, s.usageHistoryToken(next.UserID), id, next.ObservedAt.Unix()); err != nil {
			return nil, err
		}
	}
	if err := s.writeUsageHistoryStampTx(tx, before+1); err != nil {
		return nil, err
	}
	return recorded, nil
}

// A false usable result instructs the caller to run the canonical full scan IN
// THE SAME snapshot. No partial/index-only result ever escapes as complete.
func (s *Store) indexedUsageTx(ctx context.Context, tx *sql.Tx, owner string, start, end time.Time) (totals service.UsageTotals, usable bool, err error) {
	generation, clean, err := s.usageGenerationTx(tx)
	if err != nil || !clean {
		return totals, false, err
	}
	valid, err := s.usageHistoryValidTx(ctx, tx, generation)
	if err != nil || !valid {
		return totals, false, err
	}
	token := s.usageHistoryToken(owner)
	expected, found, valid, err := s.readUsageHistoryCountTx(ctx, tx, token)
	// A verified complete-global stamp proves absence too: startup emitted a
	// count for every indexed owner, and any subsequent removal increments the
	// derived fence. Still scan membership (expected zero), never skip the check.
	if !found && err == nil {
		valid = true
	}
	if err != nil || !valid {
		return totals, false, err
	}
	// LEFT JOIN counts a dangling membership as corruption rather than dropping it.
	rows, err := tx.QueryContext(ctx, `SELECT h.id,r.data FROM usage_history AS h LEFT JOIN records AS r ON r.kind='ledger' AND r.id=h.id WHERE h.account=? ORDER BY h.id`, token)
	if err != nil {
		return totals, false, err
	}
	defer rows.Close()
	var count int64
	totals, err = reduceUsageRecords(func(r *MeterRecord) (bool, error) {
		if !rows.Next() {
			return false, rows.Err()
		}
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return false, err
		}
		if err := s.open("ledger", id, raw, r); err != nil {
			return false, err
		}
		if r.UserID != owner {
			return false, fmt.Errorf("history owner membership mismatch")
		}
		count++
		return true, nil
	}, owner, start, end)
	if err != nil {
		return service.UsageTotals{}, false, err
	}
	if count != expected {
		return service.UsageTotals{}, false, nil
	}
	return totals, true, nil
}
