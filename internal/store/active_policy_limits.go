package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"routeweaver/internal/service"
	"time"
)

type activePolicyLimits struct {
	Policy  service.EffectivePolicy
	Streams int
	IPs     map[string]bool
}

func (s *Store) activePolicyLimitsTx(tx *sql.Tx, now time.Time) (map[string]activePolicyLimits, error) {
	type activeAgg struct {
		streams int
		ips     map[string]bool
	}
	agg := map[string]*activeAgg{}
	if err := s.scanPlainTx(tx, "entry-admission-leases", func(_ string, raw []byte) (bool, error) {
		var lease admissionLease
		if err := json.Unmarshal(raw, &lease); err != nil {
			return false, err
		}
		if !now.Before(lease.ExpiresAt) {
			return false, nil
		}
		id := lease.Binding.UserID
		entry, ok := agg[id]
		if !ok {
			entry = &activeAgg{ips: map[string]bool{}}
			agg[id] = entry
		}
		entry.streams++
		entry.ips[lease.ClientIP] = true
		return false, nil
	}); err != nil {
		return nil, err
	}
	out := make(map[string]activePolicyLimits, len(agg))
	for id, entry := range agg {
		policy, e := s.effectivePolicyTx(tx, id, now)
		if e != nil {
			return nil, e
		}
		out[id] = activePolicyLimits{Policy: policy, Streams: entry.streams, IPs: entry.ips}
	}
	return out, nil
}

// Reductions never strand existing admissions above a new configured cap.
// Administrators close sufficient streams/IPs first, then retry their preview.
func (s *Store) guardActivePolicyLimits(tx *sql.Tx, before map[string]activePolicyLimits, now time.Time) error {
	for id, active := range before {
		after, e := s.effectivePolicyTx(tx, id, now)
		if e != nil {
			return e
		}
		if after.ConnectionLimit > 0 && (active.Policy.ConnectionLimit == 0 || after.ConnectionLimit < active.Policy.ConnectionLimit) && active.Streams > after.ConnectionLimit {
			return fmt.Errorf("connection limit reduction for user %s is below %d active streams; close enough streams before applying", id, active.Streams)
		}
		if after.OnlineIPLimit > 0 && (active.Policy.OnlineIPLimit == 0 || after.OnlineIPLimit < active.Policy.OnlineIPLimit) && len(active.IPs) > after.OnlineIPLimit {
			return fmt.Errorf("online IP limit reduction for user %s is below %d active IPs; close enough presences before applying", id, len(active.IPs))
		}
	}
	return nil
}
