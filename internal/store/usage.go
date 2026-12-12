package store

import (
	"fmt"
	"routeweaver/internal/domain"
)

// RecordUsage atomically applies an idempotent usage batch. A repeated batch with
// different bytes is rejected. This is control-plane accounting, not traffic enforcement.
func (s *Store) RecordUsage(userID, batchID string, bytes int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !domain.ValidID(batchID) || bytes < 0 {
		return fmt.Errorf("valid batch id and non-negative bytes required")
	}
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var user domain.User
	if e = s.getTx(tx, "users", userID, &user); e != nil {
		return e
	}
	key := userID + ":" + batchID
	var recorded int64
	if e = s.getTx(tx, "usage", key, &recorded); e == nil {
		if recorded != bytes {
			return fmt.Errorf("batch id already has different amount")
		}
		return nil
	} else if e != ErrNotFound {
		return e
	}
	if !user.Enabled {
		return fmt.Errorf("user disabled")
	}
	if bytes > int64(^uint64(0)>>1)-user.UsedBytes {
		return fmt.Errorf("usage overflow")
	}
	if user.QuotaBytes > 0 && bytes > user.QuotaBytes-user.UsedBytes {
		return fmt.Errorf("quota exceeded")
	}
	user.UsedBytes += bytes
	if e = s.putTx(tx, "usage", key, bytes); e != nil {
		return e
	}
	if e = s.putTx(tx, "users", userID, user); e != nil {
		return e
	}
	if e = s.invalidateQuotaAccountTx(tx, userID); e != nil {
		return e
	}
	return tx.Commit()
}
