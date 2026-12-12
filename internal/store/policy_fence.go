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
		if actual.Status != "active" || !effectivePolicyEqual(actual, expected) {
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

func timePtrEqual(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func effectivePolicyEqual(a, b service.EffectivePolicy) bool {
	if !a.Entitlement.StartsAt.Equal(b.Entitlement.StartsAt) ||
		!timePtrEqual(a.Entitlement.ExpiresAt, b.Entitlement.ExpiresAt) ||
		!cyclePolicyEqual(a.Entitlement.Cycle, b.Entitlement.Cycle) {
		return false
	}
	if (a.Service == nil) != (b.Service == nil) {
		return false
	}
	if a.Service != nil && !cyclePolicyEqual(a.Service.Cycle, b.Service.Cycle) {
		return false
	}
	a.Entitlement.StartsAt = time.Time{}
	b.Entitlement.StartsAt = time.Time{}
	a.Entitlement.ExpiresAt = nil
	b.Entitlement.ExpiresAt = nil
	a.Entitlement.Cycle = service.CyclePolicy{}
	b.Entitlement.Cycle = service.CyclePolicy{}
	if a.Service != nil {
		sa := *a.Service
		sb := *b.Service
		sa.Cycle = service.CyclePolicy{}
		sb.Cycle = service.CyclePolicy{}
		a.Service = &sa
		b.Service = &sb
	}
	return reflect.DeepEqual(a, b)
}
