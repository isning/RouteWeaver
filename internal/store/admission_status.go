package store

import (
	"database/sql"
	"context"
	"encoding/json"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"sort"
	"time"
)

// AdmissionStatus reports unexpired authoritative reservations, not a hardware
// device count or an independent assertion that an idle socket is still alive.
type AdmissionStatus struct {
	AsOf            time.Time              `json:"asOf"`
	MaxLeaseSeconds int                    `json:"maxLeaseSeconds"`
	OnlineIPs       []string               `json:"onlineIps"`
	ActiveStreams   int                    `json:"activeStreams"`
	Entries         []AdmissionEntryStatus `json:"entries"`
}
type AdmissionEntryStatus struct {
	InstanceID    string    `json:"instanceId"`
	EntryID       string    `json:"entryId"`
	ActiveStreams int       `json:"activeStreams"`
	LatestExpiry  time.Time `json:"latestExpiry"`
}

func buildAdmissionStatus(user string, now time.Time, leases []admissionLease) AdmissionStatus {
	out := AdmissionStatus{AsOf: now, MaxLeaseSeconds: int(entrypolicy.MaxLease / time.Second), OnlineIPs: []string{}, Entries: []AdmissionEntryStatus{}}
	ips := map[string]bool{}
	entries := map[string]AdmissionEntryStatus{}
	for _, lease := range leases {
		if lease.Binding.UserID != user || !now.Before(lease.ExpiresAt) {
			continue
		}
		ips[lease.ClientIP] = true
		out.ActiveStreams++
		key := lease.Scope.InstanceID + ":" + lease.Binding.EntryID
		entry := entries[key]
		entry.InstanceID = lease.Scope.InstanceID
		entry.EntryID = lease.Binding.EntryID
		entry.ActiveStreams++
		if lease.ExpiresAt.After(entry.LatestExpiry) {
			entry.LatestExpiry = lease.ExpiresAt
		}
		entries[key] = entry
	}
	for ip := range ips {
		out.OnlineIPs = append(out.OnlineIPs, ip)
	}
	sort.Strings(out.OnlineIPs)
	keys := []string{}
	for k := range entries {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out.Entries = append(out.Entries, entries[k])
	}
	return out
}

func (s *Store) AdmissionStatus(user string, now time.Time) (AdmissionStatus, error) {
	out := AdmissionStatus{AsOf: now, MaxLeaseSeconds: int(entrypolicy.MaxLease / time.Second), OnlineIPs: []string{}, Entries: []AdmissionEntryStatus{}}
	if rtx, e := s.readDB().BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true}); e == nil {
		var account domain.User
		if ue := s.getTx(rtx, "users", user, &account); ue != nil {
			_ = rtx.Rollback()
			return out, ue
		}
		w, ok, err := s.readAdmissionLiveWindowRO(rtx, leaseLive, user, now)
		_ = rtx.Rollback()
		if err == nil && ok {
			leases := make([]admissionLease, 0, len(w.Leases))
			for _, l := range w.Leases {
				leases = append(leases, l)
			}
			return buildAdmissionStatus(user, now, leases), nil
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.beginWriteTx()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	var account domain.User
	if e = s.getTx(tx, "users", user, &account); e != nil {
		return out, e
	}
	if w, err := s.admissionLiveWindowTx(tx, leaseLive, user, now); err == nil && w != nil {
		if ce := tx.Commit(); ce != nil {
			return out, ce
		}
		leases := make([]admissionLease, 0, len(w.Leases))
		for _, l := range w.Leases {
			leases = append(leases, l)
		}
		return buildAdmissionStatus(user, now, leases), nil
	} else if err != nil {
		return out, err
	}
	all, e := s.listTx(tx, "entry-admission-leases")
	if e != nil {
		return out, e
	}
	leases := make([]admissionLease, 0, len(all))
	for _, raw := range all {
		var lease admissionLease
		if e = json.Unmarshal(raw, &lease); e != nil {
			return out, e
		}
		leases = append(leases, lease)
	}
	return buildAdmissionStatus(user, now, leases), nil
}
