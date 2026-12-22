package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"routeweaver/internal/domain"
	"routeweaver/internal/notifications"
	"routeweaver/internal/service"
	"slices"
	"strings"
	"time"
)

type recordRef struct {
	kind string
	id   string
}

// PurgeAccount permanently deletes a login account (including previously
// retired or disabled accounts) and every dependent user, tenant, session,
// entitlement, group/route membership, notification, and metering record in a
// single writer transaction after verifying fresh administrator credentials.
func (s *Store) PurgeAccount(actor, digest, target string, in SecurityAction, extraCompares []RecordCompare, extraWrites []RecordWrite, now time.Time) error {
	a, expected, e := s.verifyAccount(actor, in.CurrentPassword, in.TOTP, now)
	if e != nil {
		return e
	}
	if a.Role != "admin" || a.PasswordChangeRequired || actor == target {
		return ErrAccountProtected
	}
	reason := strings.TrimSpace(in.Reason)
	if len(reason) > 500 {
		return fmt.Errorf("%w: reason must not exceed 500 bytes", ErrInvalidSecurityAction)
	}
	if reason == "" {
		reason = "管理员彻底删除账号"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = s.requireSessionTx(tx, actor, digest, now); e != nil {
		return e
	}
	compares := make([]RecordCompare, 0, 1+len(extraCompares))
	compares = append(compares, RecordCompare{Kind: "accounts", ID: actor, Expected: expected})
	compares = append(compares, extraCompares...)
	if e = s.compareRecordsTx(tx, compares, nil); e != nil {
		return e
	}
	if e = s.putTx(tx, "accounts", actor, a); e != nil {
		return e
	}
	if e = s.purgeUserAndAccountTx(tx, target, false, extraWrites); e != nil {
		return e
	}
	if e = s.securityAuditTx(tx, actor, "account.delete", target, reason, now); e != nil {
		return e
	}
	return tx.Commit()
}

// PurgeQuotaUser permanently deletes a standalone quota-only user (one that has
// no login Account or identity row) together with all dependent records. Login
// accounts must always be deleted through PurgeAccount with step-up auth.
func (s *Store) PurgeQuotaUser(actor, target string, extraCompares []RecordCompare, extraWrites []RecordWrite, now time.Time) error {
	if target == "" || actor == target {
		return ErrAccountProtected
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if len(extraCompares) > 0 {
		if e = s.compareRecordsTx(tx, extraCompares, nil); e != nil {
			return e
		}
	}
	if e = s.purgeUserAndAccountTx(tx, target, true, extraWrites); e != nil {
		return e
	}
	if actor == "" {
		actor = "operator"
	}
	if e = s.securityAuditTx(tx, actor, "user.delete", target, "", now); e != nil {
		return e
	}
	return tx.Commit()
}

func (s *Store) purgeUserAndAccountTx(tx *sql.Tx, target string, forbidLoginAccount bool, extraWrites []RecordWrite) error {
	if err := validateTenantOwner(target); err != nil {
		return ErrNotFound
	}
	var acct Account
	hasAccount := false
	if err := s.getTx(tx, "accounts", target, &acct); err == nil {
		hasAccount = true
	} else if err != ErrNotFound {
		return err
	}
	var hasIdentity int
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM identities WHERE account_id=?)`, target).Scan(&hasIdentity); err != nil {
		return err
	}
	if forbidLoginAccount && (hasAccount || hasIdentity != 0) {
		return ErrAccountProtected
	}
	var user domain.User
	hasUser := false
	if err := s.getTx(tx, "users", target, &user); err == nil {
		hasUser = true
	} else if err != ErrNotFound {
		return err
	}
	if !hasAccount && !hasUser && hasIdentity == 0 {
		return ErrNotFound
	}
	if hasAccount && acct.Role == "admin" {
		all, err := s.listTx(tx, "accounts")
		if err != nil {
			return err
		}
		activeAdmins := 0
		for _, raw := range all {
			var other Account
			if err = json.Unmarshal(raw, &other); err != nil {
				return err
			}
			if other.ID != target && other.Role == "admin" && !other.Disabled && !other.Retired {
				activeAdmins++
			}
		}
		if activeAdmins == 0 {
			return ErrAccountProtected
		}
	}

	deletedSubjects := map[string]bool{target: true}
	if peRaws, err := s.listTx(tx, "tenant/"+target+"/platform-entries"); err == nil {
		for _, raw := range peRaws {
			var pe struct {
				SubjectID string `json:"subjectId"`
			}
			if json.Unmarshal(raw, &pe) == nil && pe.SubjectID != "" {
				deletedSubjects[pe.SubjectID] = true
			}
		}
	} else {
		return err
	}

	if fpRaws, err := s.listTx(tx, "forwarding-paths"); err == nil {
		for _, raw := range fpRaws {
			var fp domain.ForwardingPath
			if json.Unmarshal(raw, &fp) == nil {
				for _, hop := range fp.Hops {
					for _, pr := range hop.Principals {
						if pr.AccountID == target && pr.SubjectID != "" {
							deletedSubjects[pr.SubjectID] = true
						}
					}
				}
			}
		}
	}
	if depRaws, err := s.listTx(tx, "server-deployments"); err == nil {
		for _, raw := range depRaws {
			var dep struct {
				IR domain.ServerDeploymentIR `json:"ir"`
			}
			if json.Unmarshal(raw, &dep) == nil {
				for _, prog := range dep.IR.Programs {
					for _, pr := range prog.Principals {
						if pr.AccountID == target && pr.SubjectID != "" {
							deletedSubjects[pr.SubjectID] = true
						}
					}
				}
			}
		}
	}

	// 1. Persist topology updates (stripped ForwardingPath / ServerDeployment principals).
	for _, w := range extraWrites {
		if w.Value == nil {
			if _, err := s.deleteTx(tx, w.Kind, w.ID); err != nil {
				return err
			}
		} else {
			if err := s.putTx(tx, w.Kind, w.ID, w.Value); err != nil {
				return err
			}
		}
	}

	// 2. Remove login identity and active feed/token index entries.
	if _, err := tx.Exec(`DELETE FROM identities WHERE account_id=?`, target); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM token_index WHERE record_id=? OR instr(record_id, ?)=1`, target, target+"/"); err != nil {
		return err
	}

	// 3. Remove all tenant-scoped records (profiles, outputs, sources, collections, resources, platform-entries, etc.).
	tenantRefs, err := collectRefsByKindPrefixTx(tx, "tenant/"+target+"/")
	if err != nil {
		return err
	}
	for _, ref := range tenantRefs {
		if _, err := s.deleteTx(tx, ref.kind, ref.id); err != nil {
			return err
		}
	}

	// 4. Revoke all sessions owned by target.
	if err := s.revokeSessionsTx(tx, target, ""); err != nil {
		return err
	}

	// 5. Strip target from user-groups and legacy routes.
	groupRaws, err := s.listTx(tx, "user-groups")
	if err != nil {
		return err
	}
	for _, raw := range groupRaws {
		var g service.Group
		if err := json.Unmarshal(raw, &g); err != nil {
			return err
		}
		if slices.Contains(g.MemberIDs, target) {
			g.MemberIDs = slices.DeleteFunc(slices.Clone(g.MemberIDs), func(id string) bool { return id == target })
			if err := s.putTx(tx, "user-groups", g.ID, g); err != nil {
				return err
			}
		}
	}
	routeRaws, err := s.listTx(tx, "routes")
	if err != nil {
		return err
	}
	for _, raw := range routeRaws {
		var rt domain.Route
		if err := json.Unmarshal(raw, &rt); err != nil {
			return err
		}
		if slices.Contains(rt.UserIDs, target) {
			rt.UserIDs = slices.DeleteFunc(slices.Clone(rt.UserIDs), func(id string) bool { return id == target })
			if err := s.putTx(tx, "routes", rt.ID, rt); err != nil {
				return err
			}
		}
	}

	// 6. Delete entitlement, admission leases/budgets/bindings, metering, and attribution records.
	if _, err := s.deleteTx(tx, "entitlements", target); err != nil {
		return err
	}
	targetBytes := []byte(target)
	leaseIDs, err := s.matchingRecordIDsTx(tx, "entry-admission-leases", func(_ string, raw json.RawMessage) (bool, error) {
		if !bytes.Contains(raw, targetBytes) {
			return false, nil
		}
		var l admissionLease
		if err := json.Unmarshal(raw, &l); err != nil {
			return false, err
		}
		if l.Binding.UserID == target {
			if l.Binding.SubjectID != "" {
				deletedSubjects[l.Binding.SubjectID] = true
			}
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	for _, id := range leaseIDs {
		if _, err := s.deleteTx(tx, "entry-admission-leases", id); err != nil {
			return err
		}
	}
	budgetIDs, err := s.matchingRecordIDsTx(tx, "admission-budgets", func(_ string, raw json.RawMessage) (bool, error) {
		if !bytes.Contains(raw, targetBytes) {
			return false, nil
		}
		var b admissionBudget
		if err := json.Unmarshal(raw, &b); err != nil {
			return false, err
		}
		return b.AccountID == target, nil
	})
	if err != nil {
		return err
	}
	for _, id := range budgetIDs {
		if _, err := s.deleteTx(tx, "admission-budgets", id); err != nil {
			return err
		}
	}
	bindingIDs, err := s.matchingRecordIDsTx(tx, "entry-admission-bindings", func(_ string, raw json.RawMessage) (bool, error) {
		var b EntryAdmissionBinding
		if err := json.Unmarshal(raw, &b); err != nil {
			return false, err
		}
		if b.UserID == target {
			if b.SubjectID != "" {
				deletedSubjects[b.SubjectID] = true
			}
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	for _, id := range bindingIDs {
		if _, err := s.deleteTx(tx, "entry-admission-bindings", id); err != nil {
			return err
		}
	}
	for _, depKind := range []string{
		"meter-bindings",
		"accounting-holds",
		"resets",
		"ledger",
		"usage",
		"output-attribution-claims",
		"output-attribution-queue",
		"principals",
		"api-credentials",
	} {
		if depKind == "ledger" {
			if indexedIDs, ok, err := s.usageHistoryLedgerIDsTx(tx, target); err != nil {
				return err
			} else if ok {
				for _, id := range indexedIDs {
					if _, err := s.deleteTx(tx, depKind, id); err != nil {
						return err
					}
				}
				continue
			}
		}
		ids, err := s.matchingRecordIDsTx(tx, depKind, func(id string, raw json.RawMessage) (bool, error) {
			if (depKind == "usage" || depKind == "output-attribution-queue") && (id == target || strings.HasPrefix(id, target+"/") || strings.HasPrefix(id, target+":")) {
				return true, nil
			}
			if !bytes.Contains(raw, targetBytes) {
				return false, nil
			}
			var ref struct {
				UserID    string `json:"userId"`
				AccountID string `json:"accountId"`
				Owner     string `json:"owner"`
				OwnerID   string `json:"ownerId"`
				SubjectID string `json:"subjectId"`
			}
			if json.Unmarshal(raw, &ref) != nil {
				return false, nil
			}
			matched := ref.UserID == target || ref.AccountID == target || ref.Owner == target || ref.OwnerID == target
			if matched && ref.SubjectID != "" {
				deletedSubjects[ref.SubjectID] = true
			}
			return matched, nil
		})
		if err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := s.deleteTx(tx, depKind, id); err != nil {
				return err
			}
		}
	}
	issuedIDs, err := s.matchingRecordIDsTx(tx, "issued-principal-credentials", func(_ string, raw json.RawMessage) (bool, error) {
		var sub string
		if json.Unmarshal(raw, &sub) == nil && sub != "" {
			return deletedSubjects[sub], nil
		}
		var ref struct {
			UserID    string `json:"userId"`
			AccountID string `json:"accountId"`
			SubjectID string `json:"subjectId"`
		}
		if json.Unmarshal(raw, &ref) == nil {
			return ref.UserID == target || ref.AccountID == target || deletedSubjects[ref.SubjectID], nil
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	for _, id := range issuedIDs {
		if _, err := s.deleteTx(tx, "issued-principal-credentials", id); err != nil {
			return err
		}
	}

	// 7. Clean notification announcements, events, deliveries, history, pending, inbox, and reads
	// while preserving bidirectional backup-validation invariants.
	if err := s.purgeUserNotificationsTx(tx, target); err != nil {
		return err
	}

	// 8. Delete canonical account and user records (s.deleteTx on "users" also cleans usage windows/rebuilds and quota coverage).
	if _, err := s.deleteTx(tx, "accounts", target); err != nil {
		return err
	}
	if _, err := s.deleteTx(tx, "users", target); err != nil {
		return err
	}
	return nil
}

func (s *Store) purgeUserNotificationsTx(tx *sql.Tx, target string) error {
	annIDs, annRaws, err := s.listWithIDsTx(tx, notificationAnnouncementKind)
	if err != nil {
		return err
	}
	for i, raw := range annRaws {
		var ann notifications.Announcement
		if err := json.Unmarshal(raw, &ann); err != nil {
			return err
		}
		if slices.Contains(ann.UserIDs, target) {
			ann.UserIDs = slices.DeleteFunc(slices.Clone(ann.UserIDs), func(id string) bool { return id == target })
			if ann.Audience == "users" && len(ann.UserIDs) == 0 {
				ann.Enabled = false
			}
			if err := s.putTx(tx, notificationAnnouncementKind, annIDs[i], ann); err != nil {
				return err
			}
		}
	}

	deletedEvents := map[string]bool{}
	evIDs, evRaws, err := s.listWithIDsTx(tx, notificationEventKind)
	if err != nil {
		return err
	}
	for i, raw := range evRaws {
		var ev notifications.Event
		if err := json.Unmarshal(raw, &ev); err != nil {
			return err
		}
		if ev.RecipientID == target {
			deletedEvents[evIDs[i]] = true
			if _, err := s.deleteTx(tx, notificationInboxKind(ev), notificationOrder(ev.CreatedAt, evIDs[i])); err != nil {
				return err
			}
			if _, err := s.deleteTx(tx, notificationEventKind, evIDs[i]); err != nil {
				return err
			}
		}
	}

	inboxRefs, err := collectRefsByKindTx(tx, notificationInboxPrefix+target)
	if err != nil {
		return err
	}
	for _, ref := range inboxRefs {
		if _, err := s.deleteTx(tx, ref.kind, ref.id); err != nil {
			return err
		}
	}

	if len(deletedEvents) > 0 {
		delIDs, delRaws, err := s.listWithIDsTx(tx, notificationDeliveryKind)
		if err != nil {
			return err
		}
		for i, raw := range delRaws {
			var d notifications.Delivery
			if err := json.Unmarshal(raw, &d); err != nil {
				return err
			}
			if deletedEvents[d.EventID] {
				if _, err := s.deleteTx(tx, notificationHistoryKind, notificationOrder(d.CreatedAt, delIDs[i])); err != nil {
					return err
				}
				if _, err := s.deleteTx(tx, notificationPendingKind, delIDs[i]); err != nil {
					return err
				}
				if _, err := s.deleteTx(tx, notificationDeliveryKind, delIDs[i]); err != nil {
					return err
				}
			}
		}
	}

	readIDs, _, err := s.listWithIDsTx(tx, notificationReadKind)
	if err != nil {
		return err
	}
	for _, id := range readIDs {
		owner, evID, ok := strings.Cut(id, "/")
		if owner == target || (ok && deletedEvents[evID]) {
			if _, err := s.deleteTx(tx, notificationReadKind, id); err != nil {
				return err
			}
		}
	}
	return nil
}

func collectRefsByKindPrefixTx(tx *sql.Tx, prefix string) ([]recordRef, error) {
	rows, err := tx.Query(`SELECT kind, id FROM records WHERE instr(kind, ?)=1 ORDER BY kind, id`, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []recordRef{}
	for rows.Next() {
		var r recordRef
		if err := rows.Scan(&r.kind, &r.id); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func collectRefsByKindTx(tx *sql.Tx, kind string) ([]recordRef, error) {
	rows, err := tx.Query(`SELECT kind, id FROM records WHERE kind=? ORDER BY id`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []recordRef{}
	for rows.Next() {
		var r recordRef
		if err := rows.Scan(&r.kind, &r.id); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) listWithIDsTx(tx *sql.Tx, kind string) ([]string, []json.RawMessage, error) {
	rows, err := tx.Query(`SELECT id, data FROM records WHERE kind=? ORDER BY id`, kind)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	ids := []string{}
	raws := []json.RawMessage{}
	for rows.Next() {
		var id string
		var b []byte
		if err := rows.Scan(&id, &b); err != nil {
			return nil, nil, err
		}
		var raw json.RawMessage
		if err := s.open(kind, id, b, &raw); err != nil {
			return nil, nil, err
		}
		ids = append(ids, id)
		raws = append(raws, raw)
	}
	return ids, raws, rows.Err()
}

func (s *Store) matchingRecordIDsTx(tx *sql.Tx, kind string, match func(id string, raw json.RawMessage) (bool, error)) ([]string, error) {
	matched := []string{}
	err := s.scanPlainTx(tx, kind, func(id string, plain []byte) (bool, error) {
		ok, err := match(id, json.RawMessage(plain))
		if err != nil {
			return false, err
		}
		if ok {
			matched = append(matched, id)
		}
		return false, nil
	})
	if err != nil {
		return nil, err
	}
	return matched, nil
}
