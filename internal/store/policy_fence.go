package store

import (
	"reflect"
	"routeweaver/internal/service"
	"time"
)

// ComparePolicyAndPutRecords fences provisioning against a concurrent membership,
// service, individual-override or direct-route change. The canonical policy is
// re-evaluated under the same SQLite writer reservation as all resulting writes.
func (s *Store) ComparePolicyAndPutRecords(expected service.EffectivePolicy, compares []RecordCompare, writes []RecordWrite) error {
	return s.ComparePoliciesAndPutRecords([]service.EffectivePolicy{expected}, compares, writes)
}

// ComparePoliciesAndPutRecords commits a provisioning batch only while every
// account still has the active policy used to prepare its records.
func (s *Store) ComparePoliciesAndPutRecords(policies []service.EffectivePolicy, compares []RecordCompare, writes []RecordWrite) error {
	if len(policies) == 0 {
		return ErrConflict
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
	now := time.Now().UTC()
	for _, expected := range policies {
		actual, err := s.effectivePolicyTx(tx, expected.UserID, now)
		if err != nil {
			return err
		}
		if actual.Status != "active" || !reflect.DeepEqual(actual, expected) {
			return ErrConflict
		}
	}
	if e = s.compareRecordsTx(tx, compares, nil); e != nil {
		return e
	}
	for _, write := range writes {
		if e = s.putTx(tx, write.Kind, write.ID, write.Value); e != nil {
			return e
		}
	}
	return tx.Commit()
}
