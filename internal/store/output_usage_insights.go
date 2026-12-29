package store

import (
	"bytes"
	"context"
	"database/sql"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"sort"
	"time"
)

type outputInsightsCacheKey struct {
	owner     string
	period    string
	startUnix int64
	startNano int32
}

type outputInsightsCacheEntry struct {
	meta   insightWindowScanMeta
	asOf   time.Time
	groups map[string]insightSum
}

func makeOutputInsightsCacheKey(owner, period string, start time.Time) outputInsightsCacheKey {
	su := start.UTC()
	return outputInsightsCacheKey{
		owner:     owner,
		period:    period,
		startUnix: su.Unix(),
		startNano: int32(su.Nanosecond()),
	}
}

func validOutputInsightAttribution(r MeterRecord) bool {
	if r.OutputID == "" && r.OutputRevision == "" {
		return true
	}
	return domain.ValidID(r.OutputID) && domain.ValidID(r.OutputRevision) && r.MeterID == "admission-budget" && r.BudgetID != ""
}

func (s *Store) lookupOrAdvanceOutputInsightsCache(key outputInsightsCacheKey, owner string, start, now time.Time, ownerStamp []byte, expected int64) (map[string]*insightSum, bool) {
	if ownerStamp == nil {
		return nil, false
	}
	s.usageCacheMu.Lock()
	defer s.usageCacheMu.Unlock()
	entry, ok := s.outputInsightsCache[key]
	if !ok || entry.meta.ownerStamp == nil || !entry.meta.noRecordsAfterAsOf || now.Before(entry.asOf) {
		return nil, false
	}
	deltas, chainOK := s.collectAppendOnlyUsageDeltasLocked(owner, entry.meta.ownerStamp, ownerStamp)
	if !chainOK {
		return nil, false
	}
	meta := entry.meta
	meta.expected = expected
	groups := cloneInsightRoutePtrMap(entry.groups)
	for _, d := range deltas {
		r := d.next
		if r.UserID != owner || r.ObservedAt.IsZero() || !validUsageContribution(r) || r.ObservedAt.After(now) {
			return nil, false
		}
		obsSec := r.ObservedAt.Unix()
		if obsSec >= start.Unix() && obsSec <= now.Unix() {
			meta.scannedRows++
			meta.scannedBytes += d.cipherLen
			if d.cipherLen > meta.maxRecordBytes {
				meta.maxRecordBytes = d.cipherLen
			}
			if key.period != "forecast-cycle" && !validOutputInsightAttribution(*r) {
				return nil, false
			}
			if !r.ObservedAt.Before(start) {
				bucket := r.OutputID
				if key.period == "forecast-cycle" {
					bucket = ""
				}
				if groups[bucket] == nil {
					groups[bucket] = &insightSum{}
				}
				groups[bucket].add(*r)
			}
		}
	}
	if !insightMetaWithinLimits(meta, expected) {
		return nil, false
	}
	meta.ownerStamp = bytes.Clone(ownerStamp)
	if len(deltas) > 0 || now.After(entry.asOf) {
		s.outputInsightsCache[key] = outputInsightsCacheEntry{
			meta:   meta,
			asOf:   now,
			groups: cloneInsightRouteValMap(groups),
		}
	}
	return groups, true
}

func (s *Store) storeOutputInsightsCache(key outputInsightsCacheKey, meta insightWindowScanMeta, now time.Time, groups map[string]*insightSum) {
	if meta.ownerStamp == nil || !meta.noRecordsAfterAsOf {
		return
	}
	meta.ownerStamp = bytes.Clone(meta.ownerStamp)
	s.usageCacheMu.Lock()
	defer s.usageCacheMu.Unlock()
	if s.outputInsightsCache == nil || len(s.outputInsightsCache) >= 64 {
		s.outputInsightsCache = make(map[outputInsightsCacheKey]outputInsightsCacheEntry)
	}
	s.outputInsightsCache[key] = outputInsightsCacheEntry{
		meta:   meta,
		asOf:   now,
		groups: cloneInsightRouteValMap(groups),
	}
}

type OutputUsageBucket struct {
	OutputID string `json:"outputId"`
	InsightUsage
}
type OutputUsageInsights struct {
	Period                    string              `json:"period"`
	AsOf                      time.Time           `json:"asOf"`
	WindowStart               time.Time           `json:"windowStart"`
	WindowEnd                 time.Time           `json:"windowEnd"`
	Outputs                   []OutputUsageBucket `json:"outputs"`
	UnattributedRawBytes      int64               `json:"unattributedRawBytes"`
	UnattributedWeightedBytes int64               `json:"unattributedWeightedBytes"`
	Complete                  bool                `json:"complete"`
}

// OutputUsageInsightsContext reports the authoritative current service cycle,
// including manual reset boundaries, from the same snapshot as the ledger.
// No caller-selected time range is accepted. Unlimited cycles may exceed the
// bounded scan and then return unavailable, never a fabricated recent subtotal.
func (s *Store) OutputUsageInsightsContext(ctx context.Context, owner string, now time.Time) (OutputUsageInsights, error) {
	return s.outputUsageInsightsContext(ctx, owner, now, "current-cycle")
}

// OutputUsage14DayInsightsContext is an explicitly separate fixed UTC+8 window,
// not a substitute for current-cycle usage.
func (s *Store) OutputUsage14DayInsightsContext(ctx context.Context, owner string, now time.Time) (OutputUsageInsights, error) {
	return s.outputUsageInsightsContext(ctx, owner, now, "14-days")
}

// Every output revision sums into its output bucket. Weighted bytes round once
// per bucket; summed buckets can differ by rounding bytes from one whole-period
// aggregate. Incomplete or invalid input returns no partial totals.
func (s *Store) outputUsageInsightsContext(ctx context.Context, owner string, now time.Time, period string) (OutputUsageInsights, error) {
	if !domain.ValidID(owner) || now.IsZero() {
		return OutputUsageInsights{}, ErrInsightsUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	local := now.In(service.DefaultLocation)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, service.DefaultLocation).AddDate(0, 0, -13)
	groups := map[string]*insightSum{}
	err := s.readSnapshot(ctx, func(tx *sql.Tx) error {
		if period == "current-cycle" {
			_, cycle, err := s.insightsPolicyTx(ctx, tx, owner, now)
			if err != nil {
				return err
			}
			start = cycle.Start
		}
		_, ownerStamp, expected, idxErr := s.verifyInsightLedgerIndexTx(ctx, tx, owner)
		if idxErr != nil {
			return idxErr
		}
		cacheKey := makeOutputInsightsCacheKey(owner, period, start)
		if cachedGroups, hit := s.lookupOrAdvanceOutputInsightsCache(cacheKey, owner, start, now, ownerStamp, expected); hit {
			groups = cachedGroups
			return nil
		}
		meta, err := s.visitInsightLedgerWindowWithMetaTx(ctx, tx, owner, start, now, func(r MeterRecord) error {
			if !validOutputInsightAttribution(r) {
				return ErrInsightsUnavailable
			}
			// The SQL index uses whole seconds; preserve exact boundary semantics.
			if r.ObservedAt.Before(start) {
				return nil
			}
			if groups[r.OutputID] == nil {
				groups[r.OutputID] = &insightSum{}
			}
			groups[r.OutputID].add(r)
			return nil
		})
		if err != nil {
			return err
		}
		s.storeOutputInsightsCache(cacheKey, meta, now, groups)
		return nil
	})
	if err != nil {
		return OutputUsageInsights{}, err
	}
	out := OutputUsageInsights{Period: period, AsOf: now, WindowStart: start, WindowEnd: now, Outputs: []OutputUsageBucket{}}
	ids := []string{}
	for id := range groups {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		sum, err := groups[id].value()
		if err != nil {
			return OutputUsageInsights{}, err
		}
		if id == "" {
			out.UnattributedRawBytes = sum.RawBytes
			out.UnattributedWeightedBytes = sum.WeightedBytes
		} else {
			out.Outputs = append(out.Outputs, OutputUsageBucket{OutputID: id, InsightUsage: sum})
		}
	}
	out.Complete = true
	return out, nil
}
