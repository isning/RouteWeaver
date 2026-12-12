package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"time"
)

// These commands fence policy edits against already issued native byte ceilings.
// Revocation remains immediate at the next bounded lease check. A lower quota or
// new calendar cannot retroactively revoke bytes already reserved by a flow.
func (s *Store) PutServicePlan(v service.Plan) error {
	if e := validateServicePlan(v); e != nil {
		return e
	}
	return s.putBudgetPolicy("services", v.ID, v)
}
func (s *Store) PutEntitlement(v service.Entitlement) error {
	if e := validateEntitlement(v); e != nil {
		return e
	}
	return s.putBudgetPolicy("entitlements", v.UserID, v)
}

// SetUserExpiryBatch updates only existing authorizations, preserving their cycle and grants.
func (s *Store) SetUserExpiryBatch(actor string, ids []string, expiry *time.Time) error {
	return s.updateEntitlementsBatch(actor, ids, "entitlement.expiry.changed", func(entitlement *service.Entitlement) bool {
		if (expiry == nil && entitlement.ExpiresAt == nil) ||
			(expiry != nil && entitlement.ExpiresAt != nil && expiry.Equal(*entitlement.ExpiresAt)) {
			return false
		}
		entitlement.ExpiresAt = expiry
		return true
	})
}

func (s *Store) SetUserServicePausedBatch(actor string, ids []string, paused bool) error {
	action := "entitlement.resumed"
	if paused {
		action = "entitlement.paused"
	}
	return s.updateEntitlementsBatch(actor, ids, action, func(entitlement *service.Entitlement) bool {
		changed := entitlement.Paused != paused
		entitlement.Paused = paused
		return changed
	})
}

// SetUserLimitOverrideBatch sets or clears one individual authorization limit
// for every selected user in a single transaction. A non-nil zero explicitly
// removes that limit; nil inherits the selected user's service/group policy.
func (s *Store) SetUserLimitOverrideBatch(actor string, ids []string, field string, value *int64) error {
	if field != "onlineIpLimit" && field != "connectionLimit" && field != "entryRateBps" {
		return fmt.Errorf("unsupported user limit field")
	}
	if value != nil && *value < 0 {
		return fmt.Errorf("user limit cannot be negative")
	}
	maxInt := int64(int(^uint(0) >> 1))
	if value != nil && field != "entryRateBps" && *value > maxInt {
		return fmt.Errorf("user limit is too large")
	}
	return s.updateEntitlementsBatch(actor, ids, "entitlement.limit.changed", func(entitlement *service.Entitlement) bool {
		switch field {
		case "entryRateBps":
			current := entitlement.EntryRateBPSOverride
			if (current == nil && value == nil) || (current != nil && value != nil && *current == *value) {
				return false
			}
			if value == nil {
				entitlement.EntryRateBPSOverride = nil
			} else {
				copy := *value
				entitlement.EntryRateBPSOverride = &copy
			}
		default:
			var current **int
			if field == "onlineIpLimit" {
				current = &entitlement.OnlineIPLimitOverride
			} else {
				current = &entitlement.ConnectionLimitOverride
			}
			if (*current == nil && value == nil) || (*current != nil && value != nil && int64(**current) == *value) {
				return false
			}
			if value == nil {
				*current = nil
			} else {
				copy := int(*value)
				*current = &copy
			}
		}
		return true
	})
}

// SetUserServiceBatch assigns one existing plan to selected users. Existing
// authorizations retain their dates, cycle and individual overrides. A user
// without an individual authorization receives one starting at the assignment
// time, with a fresh plan cycle unless account history requires no-reset usage.
func (s *Store) SetUserServiceBatch(actor string, ids []string, serviceID string) error {
	if !domain.ValidID(serviceID) {
		return fmt.Errorf("service ID is required")
	}
	if err := validateUserBatch(ids); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWriteTx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var plan service.Plan
	if err := s.getTx(tx, "services", serviceID, &plan); err != nil {
		return err
	}
	if err := validateServicePlan(plan); err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, id := range ids {
		var entitlement service.Entitlement
		err := s.getTx(tx, "entitlements", id, &entitlement)
		created := errors.Is(err, ErrNotFound)
		if err != nil && !created {
			return err
		}
		if created {
			cycle := plan.Cycle
			if cycle.Mode == "" {
				cycle.Mode = "none"
			}
			cycle.Anchor = now
			cycle.Timezone = "UTC+8"
			historical, err := s.hasAccountPolicyHistoryTx(tx, id)
			if err != nil {
				return err
			}
			if historical {
				cycle = service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}
			}
			entitlement = service.Entitlement{UserID: id, StartsAt: now, Cycle: cycle, ServiceID: serviceID}
		} else if entitlement.ServiceID != serviceID {
			entitlement.ServiceID = serviceID
		} else {
			continue
		}
		kind, target, record, err := s.policyChangeRecord(tx, service.PolicyChange{Entitlement: &entitlement})
		if err != nil {
			return fmt.Errorf("user %s: %w", id, err)
		}
		if err := s.guardBudgetPolicyUpdate(tx, kind, target, record, now); err != nil {
			return err
		}
		auditID := rand.Text()
		if err := s.putTx(tx, "audit", auditID, AuditEvent{
			ID: auditID, ActorID: actor, Action: "entitlement.service.changed", TargetID: id, At: now,
		}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) updateEntitlementsBatch(actor string, ids []string, action string, update func(*service.Entitlement) bool) error {
	return s.updateEntitlementsBatchValidated(actor, ids, action, nil, update)
}

func (s *Store) updateEntitlementsBatchValidated(actor string, ids []string, action string, validate func(*sql.Tx) error, update func(*service.Entitlement) bool) error {
	if err := validateUserBatch(ids); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWriteTx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if validate != nil {
		if err := validate(tx); err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	for _, id := range ids {
		var entitlement service.Entitlement
		if err := s.getTx(tx, "entitlements", id, &entitlement); err != nil {
			return fmt.Errorf("user %s requires an existing individual authorization: %w", id, err)
		}
		if !update(&entitlement) {
			continue
		}
		kind, target, record, err := s.policyChangeRecord(tx, service.PolicyChange{Entitlement: &entitlement})
		if err != nil {
			return fmt.Errorf("user %s: %w", id, err)
		}
		if err := s.guardBudgetPolicyUpdate(tx, kind, target, record, now); err != nil {
			return err
		}
		auditID := rand.Text()
		if err := s.putTx(tx, "audit", auditID, AuditEvent{
			ID: auditID, ActorID: actor, Action: action, TargetID: id, At: now,
		}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) putBudgetPolicy(kind, id string, value any) error {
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
	if kind == "services" {
		v := value.(service.Plan)
		if _, _, value, e = s.policyChangeRecord(tx, service.PolicyChange{Service: &v}); e != nil {
			return e
		}
	}
	if kind == "entitlements" {
		v := value.(service.Entitlement)
		if _, _, value, e = s.policyChangeRecord(tx, service.PolicyChange{Entitlement: &v}); e != nil {
			return e
		}
	}
	if e = s.guardBudgetPolicyUpdate(tx, kind, id, value, time.Now().UTC()); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) guardBudgetPolicyUpdate(tx *sql.Tx, kind, id string, value any, now time.Time) error {
	return s.guardBudgetPolicyUpdateAt(tx, kind, id, value, now, now)
}
func (s *Store) guardBudgetPolicyUpdateAt(tx *sql.Tx, kind, id string, value any, now, anchor time.Time) error {
	if kind == "entitlements" {
		candidate, ok := value.(service.Entitlement)
		if !ok {
			return fmt.Errorf("invalid entitlement policy update")
		}
		var current service.Entitlement
		err := s.getTx(tx, "entitlements", id, &current)
		if err == nil && !cyclePolicyEqual(current.Cycle, candidate.Cycle) {
			hasHistory, err := s.hasAccountPolicyHistoryTx(tx, id)
			if err != nil {
				return err
			}
			if hasHistory {
				return fmt.Errorf("该账号已有用量或重置记录，不能更改周期起点或重置规则，避免历史用量被重新归类")
			}
		} else if err != nil && err != ErrNotFound {
			return err
		}
	}
	active, e := s.activePolicyLimitsTx(tx, now)
	if e != nil {
		return e
	}
	budgets, e := s.listTx(tx, "admission-budgets")
	if e != nil {
		return e
	}
	type priorPolicy struct {
		policy  budgetPolicy
		cycle   service.CyclePolicy
		route   string
		rateBPS int64
	}
	prior := map[string]priorPolicy{}
	for _, raw := range budgets {
		var b admissionBudget
		if e = json.Unmarshal(raw, &b); e != nil {
			return e
		}
		if b.Closed || b.Finite && b.GrantedRaw == b.SettledRaw {
			continue
		}
		// Limits and calendar are account-wide; evaluate once per affected
		// account even when it has many outstanding logical-stream budgets.
		if _, seen := prior[b.AccountID]; seen {
			continue
		}
		effective, e := s.effectivePolicyTx(tx, b.AccountID, now)
		if e != nil {
			return e
		}
		p, e := s.admissionBudgetPolicy(tx, EntryAdmissionBinding{UserID: b.AccountID, RouteID: b.RouteID}, now)
		if e != nil {
			return e
		}
		prior[b.AccountID] = priorPolicy{p, effective.Entitlement.Cycle, b.RouteID, effective.EntryRateBPS}
	}
	if e = s.putTx(tx, kind, id, value); e != nil {
		return e
	}
	if kind == "user-groups" {
		if e = s.initializeGroupCycles(tx, value.(service.Group), anchor); e != nil {
			return e
		}
	}
	if e = s.guardActivePolicyLimits(tx, active, now); e != nil {
		return e
	}
	for user, before := range prior {
		after, e := s.admissionBudgetPolicy(tx, EntryAdmissionBinding{UserID: user, RouteID: before.route}, now)
		if e != nil {
			return e
		}
		effective, e := s.effectivePolicyTx(tx, user, now)
		if e != nil {
			return e
		}
		if !cyclePolicyEqual(before.cycle, effective.Entitlement.Cycle) || !before.policy.CycleStart.Equal(after.CycleStart) {
			return fmt.Errorf("cycle change overlaps issued byte budgets; stop and settle active presences first")
		}
		if effective.EntryRateBPS > 0 && (before.rateBPS == 0 || effective.EntryRateBPS < before.rateBPS) {
			return fmt.Errorf("rate reduction overlaps issued byte budgets; stop and settle active presences first")
		}
		if after.Quota > 0 && (before.policy.Quota == 0 || after.Quota < before.policy.Quota) {
			return fmt.Errorf("quota reduction overlaps issued byte budgets; stop and settle active presences first")
		}
	}
	return nil
}

func cyclePolicyEqual(a, b service.CyclePolicy) bool {
	return a.Mode == b.Mode &&
		a.Day == b.Day &&
		a.Days == b.Days &&
		a.Timezone == b.Timezone &&
		a.Anchor.Equal(b.Anchor)
}
