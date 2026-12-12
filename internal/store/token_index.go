package store

import (
	"database/sql"
	"errors"
	"strings"
)

func (s *Store) SwapToken(kind, oldDigest, newDigest, recordID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if oldDigest != "" {
		if _, e = tx.Exec(`DELETE FROM token_index WHERE kind=? AND digest=? AND record_id=?`, kind, oldDigest, recordID); e != nil {
			return e
		}
	}
	if newDigest != "" {
		if _, e = tx.Exec(`INSERT INTO token_index(kind,digest,record_id) VALUES(?,?,?)`, kind, newDigest, recordID); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (s *Store) LookupToken(kind, digest string) (string, error) {
	var id string
	e := s.db.QueryRow(`SELECT record_id FROM token_index WHERE kind=? AND digest=?`, kind, digest).Scan(&id)
	if e == sql.ErrNoRows {
		e = ErrNotFound
	}
	return id, e
}

// PutWithToken commits an encrypted record and bearer-token index transition
// together. A crash cannot strand a newly issued feed or leave its old token live.
func (s *Store) PutWithToken(kind, id string, value any, indexKind, oldDigest, newDigest, recordID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = s.putTx(tx, kind, id, value); e != nil {
		return e
	}
	effectiveRecordID := recordID
	if effectiveRecordID == "" {
		effectiveRecordID = tokenRecordID(kind, id)
	}
	if oldDigest != "" {
		if _, e = tx.Exec(`DELETE FROM token_index WHERE kind=? AND digest=? AND record_id=?`, indexKind, oldDigest, effectiveRecordID); e != nil {
			return e
		}
	}
	if newDigest != "" {
		if _, e = tx.Exec(`INSERT INTO token_index(kind,digest,record_id) VALUES(?,?,?)`, indexKind, newDigest, effectiveRecordID); e != nil {
			return e
		}
	}
	return tx.Commit()
}

var ErrConflict = errors.New("resource changed; reload and retry")

func (s *Store) CompareAndPutWithToken(kind, id string, expected, value any, indexKind, oldDigest, newDigest, recordID string) error {
	return s.CompareInputsAndPutWithToken(kind, id, expected, value, indexKind, oldDigest, newDigest, recordID, nil, nil)
}

// CompareInputsAndPutWithToken commits a record and token transition only when
// the record and every captured render input still match in the same transaction.
func (s *Store) CompareInputsAndPutWithToken(kind, id string, expected, value any, indexKind, oldDigest, newDigest, recordID string, inputs []RecordCompare, sets []RecordSetCompare) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	compares := append([]RecordCompare{{Kind: kind, ID: id, Expected: expected}}, inputs...)
	if e = s.compareRecordsTx(tx, compares, sets); e != nil {
		return e
	}
	if e = s.putTx(tx, kind, id, value); e != nil {
		return e
	}
	effectiveRecordID := recordID
	if effectiveRecordID == "" {
		effectiveRecordID = tokenRecordID(kind, id)
	}
	if oldDigest != "" {
		if _, e = tx.Exec(`DELETE FROM token_index WHERE kind=? AND digest=? AND record_id=?`, indexKind, oldDigest, effectiveRecordID); e != nil {
			return e
		}
	}
	if newDigest != "" {
		if _, e = tx.Exec(`INSERT INTO token_index(kind,digest,record_id) VALUES(?,?,?)`, indexKind, newDigest, effectiveRecordID); e != nil {
			return e
		}
	}
	return tx.Commit()
}

// CompareAndRemoveWithToken atomically removes a record, optional companion
// records, and its bearer token index entry while fencing the expected value.
func (s *Store) CompareAndRemoveWithToken(kind, id string, expected any, indexKind, oldDigest string, optionalDeletes []RecordDelete) error {
	return s.CompareInputsAndRemoveWithToken(kind, id, expected, indexKind, oldDigest, optionalDeletes, nil, nil)
}

// CompareInputsAndRemoveWithToken atomically verifies the record, extra
// compares, and set memberships, then removes the record, optional companion
// records, and its bearer token index entry in a single write transaction.
func (s *Store) CompareInputsAndRemoveWithToken(kind, id string, expected any, indexKind, oldDigest string, optionalDeletes []RecordDelete, inputs []RecordCompare, sets []RecordSetCompare) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	compares := append([]RecordCompare{{Kind: kind, ID: id, Expected: expected}}, inputs...)
	if e = s.compareRecordsTx(tx, compares, sets); e != nil {
		return e
	}
	n, e := s.deleteTx(tx, kind, id)
	if e != nil {
		return e
	}
	if n == 0 {
		return ErrNotFound
	}
	for _, opt := range optionalDeletes {
		if _, e = s.deleteTx(tx, opt.Kind, opt.ID); e != nil {
			return e
		}
	}
	if oldDigest != "" {
		if _, e = tx.Exec(`DELETE FROM token_index WHERE kind=? AND digest=? AND record_id=?`, indexKind, oldDigest, tokenRecordID(kind, id)); e != nil {
			return e
		}
	}
	return tx.Commit()
}

func tokenRecordID(kind, id string) string {
	if rest, ok := strings.CutPrefix(kind, "tenant/"); ok {
		if owner, _, found := strings.Cut(rest, "/"); found && owner != "" {
			return owner + "/" + id
		}
	}
	return id
}
