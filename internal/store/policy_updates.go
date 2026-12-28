package store

import (
	"crypto/rand"
	"bytes"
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
		return invalidInputf("unsupported user limit field")
	}
	if value != nil && *value < 0 {
		return invalidInputf("user limit cannot be negative")
	}
	maxInt := int64(int(^uint(0) >> 1))
	if value != nil && field != "entryRateBps" && *value > maxInt {
		return invalidInputf("user limit is too large")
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
		return invalidInputf("service ID is required")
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
			return invalidInputf("invalid entitlement policy update")
		}
		var current service.Entitlement
		err := s.getTx(tx, "entitlements", id, &current)
		if err == ErrNotFound {
			current.Cycle = service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}
		} else if err != nil {
			return err
		}
		if !cyclePolicyEqual(current.Cycle, candidate.Cycle) {
			hasHistory, err := s.hasAccountPolicyHistoryTx(tx, id)
			if err != nil {
				return err
			}
			if hasHistory {
				return invalidInputf("该账号已有用量或重置记录，不能更改周期起点或重置规则，避免历史用量被重新归类")
			}
		}
	}
	active, e := s.activePolicyLimitsTx(tx, now)
	if e != nil {
		return e
	}
	type openBudgetRef struct {
		accountID string
		routeID   string
	}
	seenOpen := map[string]bool{}
	openRefs := []openBudgetRef{}
	closedMarker := []byte(`"closed":true`)
	if e = s.scanPlainTx(tx, "admission-budgets", func(_ string, raw []byte) (bool, error) {
		if bytes.Contains(raw, closedMarker) {
			return false, nil
		}
		var b admissionBudget
		if err := json.Unmarshal(raw, &b); err != nil {
			return false, err
		}
		if b.Closed || b.Finite && b.GrantedRaw == b.SettledRaw {
			return false, nil
		}
		if !seenOpen[b.AccountID] {
			seenOpen[b.AccountID] = true
			openRefs = append(openRefs, openBudgetRef{accountID: b.AccountID, routeID: b.RouteID})
		}
		return false, nil
	}); e != nil {
		return e
	}
	type priorPolicy struct {
		policy  budgetPolicy
		cycle   service.CyclePolicy
		route   string
		rateBPS int64
	}
	prior := make(map[string]priorPolicy, len(openRefs))
	for _, ref := range openRefs {
		effective, e := s.effectivePolicyTx(tx, ref.accountID, now)
		if e != nil {
			return e
		}
		p, e := s.admissionBudgetPolicy(tx, EntryAdmissionBinding{UserID: ref.accountID, RouteID: ref.routeID}, now)
		if e != nil {
			return e
		}
		prior[ref.accountID] = priorPolicy{p, effective.Entitlement.Cycle, ref.routeID, effective.EntryRateBPS}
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
			return invalidInputf("cycle change overlaps issued byte budgets; stop and settle active presences first")
		}
		if effective.EntryRateBPS > 0 && (before.rateBPS == 0 || effective.EntryRateBPS < before.rateBPS) {
			return invalidInputf("rate reduction overlaps issued byte budgets; stop and settle active presences first")
		}
		if after.Quota > 0 && (before.policy.Quota == 0 || after.Quota < before.policy.Quota) {
			return invalidInputf("quota reduction overlaps issued byte budgets; stop and settle active presences first")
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
