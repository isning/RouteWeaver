package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"math/big"
	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/service"
	"sort"
	"time"
)

// Insights is an observation, not an admission decision. It never attributes
// shared account/route accounting to a subscription or interpolates intervals.
var insightsRowLimit = 200000
var insightsReadBytesLimit = 128 * 1024 * 1024
const insightsRecordBytes = 65536

var ErrInsightsUnavailable = errors.New("usage insights temporarily unavailable")

type InsightUsage struct {
	RawBytes      int64 `json:"rawBytes"`
	WeightedBytes int64 `json:"weightedBytes"`
}
type InsightDay struct {
	HasData bool   `json:"hasData"`
	Date    string `json:"date"`
	InsightUsage
}
type InsightRoute struct {
	RouteID string `json:"routeId"`
	InsightUsage
}
type InsightConnection struct {
	IP              string     `json:"ip"`
	OutputID        string     `json:"outputId,omitempty"`
	ActiveStreams   int        `json:"activeStreams"`
	LastConfirmedAt *time.Time `json:"lastConfirmedAt,omitempty"`
}

type InsightAdmission struct {
	Connections     []InsightConnection `json:"connections"`
	Available       bool                `json:"available"`
	AsOf            time.Time           `json:"asOf"`
	MaxLeaseSeconds int                 `json:"maxLeaseSeconds"`
	OnlineIPs       []string            `json:"onlineIps"`
	ActiveStreams   int                 `json:"activeStreams"`
}
type UsageInsights struct {
	AsOf      time.Time        `json:"asOf"`
	Timezone  string           `json:"timezone"`
	Daily     []InsightDay     `json:"daily"`
	Routes    []InsightRoute   `json:"routes"`
	Admission InsightAdmission `json:"admission"`
}
type insightSum struct{ raw, weighted big.Int }

func cloneInsightSum(src insightSum) insightSum {
	var dst insightSum
	dst.raw.Set(&src.raw)
	dst.weighted.Set(&src.weighted)
	return dst
}

func cloneInsightDays(src []insightSum) []insightSum {
	out := make([]insightSum, len(src))
	for i := range src {
		out[i] = cloneInsightSum(src[i])
	}
	return out
}

func cloneInsightRoutePtrMap(src map[string]insightSum) map[string]*insightSum {
	out := make(map[string]*insightSum, len(src))
	for k, v := range src {
		cp := cloneInsightSum(v)
		out[k] = &cp
	}
	return out
}

func cloneInsightRouteValMap(src map[string]*insightSum) map[string]insightSum {
	out := make(map[string]insightSum, len(src))
	for k, v := range src {
		if v != nil {
			out[k] = cloneInsightSum(*v)
		}
	}
	return out
}

type userInsightsCacheKey struct {
	user        string
	timezone    string
	count       int
	startUnix   int64
	startNano   int32
	cycleUnix   int64
	cycleNano   int32
	cycleIsZero bool
}

type userInsightsCacheEntry struct {
	meta     insightWindowScanMeta
	asOf     time.Time
	days     []insightSum
	observed []bool
	routes   map[string]insightSum
}

func makeUserInsightsCacheKey(user, timezone string, count int, start, cycleStart time.Time) userInsightsCacheKey {
	su := start.UTC()
	k := userInsightsCacheKey{
		user:      user,
		timezone:  timezone,
		count:     count,
		startUnix: su.Unix(),
		startNano: int32(su.Nanosecond()),
	}
	if cycleStart.IsZero() {
		k.cycleIsZero = true
	} else {
		cu := cycleStart.UTC()
		k.cycleUnix = cu.Unix()
		k.cycleNano = int32(cu.Nanosecond())
	}
	return k
}

func addUserInsightRecord(days []insightSum, observed []bool, routes map[string]*insightSum, location *time.Location, start, cycleStart time.Time, count int, record MeterRecord) {
	if !record.ObservedAt.Before(start) {
		date := record.ObservedAt.In(location)
		// Calendar dates, rather than elapsed 24h periods, survive DST changes.
		bucket := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
		first := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
		i := int(bucket.Sub(first) / (24 * time.Hour))
		if i >= 0 && i < count {
			days[i].add(record)
			observed[i] = true
		}
	}
	if !record.ObservedAt.Before(cycleStart) {
		if routes[record.RouteID] == nil {
			routes[record.RouteID] = &insightSum{}
		}
		routes[record.RouteID].add(record)
	}
}

func insightMetaWithinLimits(meta insightWindowScanMeta, expected int64) bool {
	return meta.scannedRows <= int64(insightsRowLimit) &&
		meta.scannedRows <= expected &&
		meta.scannedBytes <= insightsReadBytesLimit &&
		meta.maxRecordBytes <= insightsRecordBytes
}

func (s *Store) lookupOrAdvanceUserInsightsCache(key userInsightsCacheKey, user string, location *time.Location, start, cycleStart, windowStart, now time.Time, ownerStamp []byte, expected int64) ([]insightSum, []bool, map[string]*insightSum, bool) {
	if ownerStamp == nil {
		return nil, nil, nil, false
	}
	s.usageCacheMu.Lock()
	defer s.usageCacheMu.Unlock()
	entry, ok := s.userInsightsCache[key]
	if !ok || entry.meta.ownerStamp == nil || !entry.meta.noRecordsAfterAsOf || now.Before(entry.asOf) {
		return nil, nil, nil, false
	}
	deltas, chainOK := s.collectAppendOnlyUsageDeltasLocked(user, entry.meta.ownerStamp, ownerStamp)
	if !chainOK {
		return nil, nil, nil, false
	}
	meta := entry.meta
	meta.expected = expected
	days := cloneInsightDays(entry.days)
	observed := append([]bool(nil), entry.observed...)
	routes := cloneInsightRoutePtrMap(entry.routes)
	for _, d := range deltas {
		r := d.next
		if r.UserID != user || r.ObservedAt.IsZero() || !validUsageContribution(r) || r.ObservedAt.After(now) {
			return nil, nil, nil, false
		}
		obsSec := r.ObservedAt.Unix()
		if obsSec >= windowStart.Unix() && obsSec <= now.Unix() {
			meta.scannedRows++
			meta.scannedBytes += d.cipherLen
			if d.cipherLen > meta.maxRecordBytes {
				meta.maxRecordBytes = d.cipherLen
			}
			addUserInsightRecord(days, observed, routes, location, start, cycleStart, key.count, *r)
		}
	}
	if !insightMetaWithinLimits(meta, expected) {
		return nil, nil, nil, false
	}
	meta.ownerStamp = bytes.Clone(ownerStamp)
	if len(deltas) > 0 || now.After(entry.asOf) {
		s.userInsightsCache[key] = userInsightsCacheEntry{
			meta:     meta,
			asOf:     now,
			days:     cloneInsightDays(days),
			observed: append([]bool(nil), observed...),
			routes:   cloneInsightRouteValMap(routes),
		}
	}
	return days, observed, routes, true
}

func (s *Store) storeUserInsightsCache(key userInsightsCacheKey, meta insightWindowScanMeta, now time.Time, days []insightSum, observed []bool, routes map[string]*insightSum) {
	if meta.ownerStamp == nil || !meta.noRecordsAfterAsOf {
		return
	}
	meta.ownerStamp = bytes.Clone(meta.ownerStamp)
	s.usageCacheMu.Lock()
	defer s.usageCacheMu.Unlock()
	if s.userInsightsCache == nil || len(s.userInsightsCache) >= 64 {
		s.userInsightsCache = make(map[userInsightsCacheKey]userInsightsCacheEntry)
	}
	s.userInsightsCache[key] = userInsightsCacheEntry{
		meta:     meta,
		asOf:     now,
		days:     cloneInsightDays(days),
		observed: append([]bool(nil), observed...),
		routes:   cloneInsightRouteValMap(routes),
	}
}

func (s *insightSum) add(r MeterRecord) {
	s.raw.Add(&s.raw, big.NewInt(r.RawBytes))
	s.weighted.Add(&s.weighted, new(big.Int).Mul(big.NewInt(r.RawBytes), big.NewInt(r.RateMicros)))
}
func (s *insightSum) value() (InsightUsage, error) {
	// Round once per bucket, matching the canonical usage reducer. Bucket sums
	// can differ by rounding bytes from an all-period aggregate.
	n := new(big.Int).Add(&s.weighted, big.NewInt(service.RateScale-1))
	n.Div(n, big.NewInt(service.RateScale))
	if !s.raw.IsInt64() || !n.IsInt64() {
		return InsightUsage{}, ErrInsightsUnavailable
	}
	return InsightUsage{s.raw.Int64(), n.Int64()}, nil
}

func (s *Store) UserInsightsContext(ctx context.Context, user string, now time.Time, window ...int) (UsageInsights, service.EffectivePolicy, service.CycleWindow, error) {
	count := 14
	if len(window) > 0 {
		count = window[0]
	}
	if count < 1 || count > 30 {
		return UsageInsights{}, service.EffectivePolicy{}, service.CycleWindow{}, ErrInsightsUnavailable
	}
	var policy service.EffectivePolicy
	var cycle service.CycleWindow
	usage, err := s.usageInsightsContext(ctx, user, time.Time{}, now, func(tx *sql.Tx) (time.Time, error) {
		var e error
		policy, cycle, e = s.insightsPolicyTx(ctx, tx, user, now)
		return cycle.Start, e
	}, count)
	return usage, policy, cycle, err
}
func (s *Store) usageInsightsContext(ctx context.Context, user string, cycleStart, now time.Time, prepare func(*sql.Tx) (time.Time, error), count int) (UsageInsights, error) {
	out := UsageInsights{AsOf: now, Timezone: "UTC+8", Daily: []InsightDay{}, Routes: []InsightRoute{}, Admission: InsightAdmission{AsOf: now, MaxLeaseSeconds: int(entrypolicy.MaxLease / time.Second), OnlineIPs: []string{}}}
	local := now.In(service.DefaultLocation)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, service.DefaultLocation).AddDate(0, 0, 1-count)
	days := make([]insightSum, count)
	observed := make([]bool, count)
	routes := map[string]*insightSum{}
	err := s.readSnapshot(ctx, func(tx *sql.Tx) error {
		var settings struct {
			Timezone string `json:"timezone"`
		}
		if err := s.getTx(tx, "settings", "platform", &settings); err != nil && err != ErrNotFound {
			return err
		}
		location, err := service.DisplayLocation(settings.Timezone)
		if err != nil {
			return ErrInsightsUnavailable
		}
		if settings.Timezone != "" {
			out.Timezone = settings.Timezone
		}
		local = now.In(location)
		start = time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location).AddDate(0, 0, 1-count)
		if prepare != nil {
			var e error
			cycleStart, e = prepare(tx)
			if e != nil {
				return e
			}
		}
		windowStart := start
		if cycleStart.Before(windowStart) {
			windowStart = cycleStart
		}
		_, ownerStamp, expected, idxErr := s.verifyInsightLedgerIndexTx(ctx, tx, user)
		if idxErr != nil {
			return idxErr
		}
		cacheKey := makeUserInsightsCacheKey(user, out.Timezone, count, start, cycleStart)
		if cDays, cObserved, cRoutes, hit := s.lookupOrAdvanceUserInsightsCache(cacheKey, user, location, start, cycleStart, windowStart, now, ownerStamp, expected); hit {
			days, observed, routes = cDays, cObserved, cRoutes
		} else {
			meta, e := s.visitInsightLedgerWindowWithMetaTx(ctx, tx, user, windowStart, now, func(record MeterRecord) error {
				addUserInsightRecord(days, observed, routes, location, start, cycleStart, count, record)
				return nil
			})
			if e != nil {
				return e
			}
			s.storeUserInsightsCache(cacheKey, meta, now, days, observed, routes)
		}
		admission, e := s.insightAdmissionTx(ctx, tx, user, now)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e == nil {
			out.Admission = admission
		}
		// Lease observation failure is explicitly unavailable, never a false
		// zero. Complete ledger buckets remain independently useful.

		return nil
	})
	if err != nil {
		return UsageInsights{}, err
	}
	for i := range days {
		v, e := days[i].value()
		if e != nil {
			return UsageInsights{}, e
		}
		out.Daily = append(out.Daily, InsightDay{Date: start.AddDate(0, 0, i).Format("2006-01-02"), InsightUsage: v, HasData: observed[i]})
	}
	ids := []string{}
	for id := range routes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		v, e := routes[id].value()
		if e != nil {
			return UsageInsights{}, e
		}
		out.Routes = append(out.Routes, InsightRoute{id, v})
	}
	return out, nil
}

// InsightsPolicyContext reuses the authoritative policy evaluator in a bounded
// read snapshot rather than calling the writer-locked, unbounded list helpers.
func (s *Store) insightsPolicyTx(ctx context.Context, tx *sql.Tx, user string, now time.Time) (service.EffectivePolicy, service.CycleWindow, error) {
	var policy service.EffectivePolicy
	var cycle service.CycleWindow
	err := func() error {
		// Preflight exactly the collections effectivePolicyTx reads, in the same
		// snapshot. Limit is shared, so neither record count nor ciphertext can grow
		// unbounded between the check and the evaluator.
		count, size := 0, 0
		for _, kind := range []string{"users", "accounts", "entitlements", "services", "user-groups", "routes", "resets"} {
			query := `SELECT length(data) FROM records WHERE kind=?`
			args := []any{kind}
			if kind == "users" || kind == "accounts" || kind == "entitlements" {
				query += ` AND id=?`
				args = append(args, user)
			}
			query += ` LIMIT ?`
			args = append(args, insightsRowLimit+1)
			rows, e := tx.QueryContext(ctx, query, args...)
			if e != nil {
				return e
			}
			for rows.Next() {
				var n int
				if e = rows.Scan(&n); e != nil {
					rows.Close()
					return e
				}
				count++
				size += n
				if count > insightsRowLimit || n > insightsRecordBytes || size > insightsReadBytesLimit {
					rows.Close()
					return ErrInsightsUnavailable
				}
			}
			e = rows.Err()
			rows.Close()
			if e != nil {
				return e
			}
		}
		var e error
		policy, e = s.effectivePolicyTx(tx, user, now)
		if e != nil {
			return e
		}
		cycle, e = policy.Entitlement.Cycle.Window(now)
		if e != nil {
			return e
		}
		rows, e := tx.QueryContext(ctx, `SELECT id,data FROM records WHERE kind='resets' LIMIT ?`, insightsRowLimit+1)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			if e = ctx.Err(); e != nil {
				return e
			}
			var id string
			var raw []byte
			var reset Reset
			if e = rows.Scan(&id, &raw); e != nil {
				return e
			}
			if e = s.open("resets", id, raw, &reset); e != nil {
				return e
			}
			if reset.UserID == user && reset.At.After(cycle.Start) && !reset.At.After(now) {
				cycle.Start = reset.At
			}
		}
		return rows.Err()
	}()
	return policy, cycle, err
}

func (s *Store) insightAdmissionTx(ctx context.Context, tx *sql.Tx, user string, now time.Time) (InsightAdmission, error) {
	out := InsightAdmission{AsOf: now, MaxLeaseSeconds: int(entrypolicy.MaxLease / time.Second), OnlineIPs: []string{}}
	ips := map[string]bool{}
	type connectionKey struct{ ip, output string }
	connections := map[connectionKey]InsightConnection{}
	add := func(lease admissionLease) {
		if lease.Binding.UserID == user && now.Before(lease.ExpiresAt) {
			ips[lease.ClientIP] = true
			out.ActiveStreams++
			key := connectionKey{lease.ClientIP, lease.Binding.OutputID}
			row := connections[key]
			row.IP, row.OutputID = key.ip, key.output
			row.ActiveStreams++
			// No expiry arithmetic: legacy leases have no confirmation evidence.
			if !lease.ConfirmedAt.IsZero() && !lease.ConfirmedAt.After(now) && (row.LastConfirmedAt == nil || lease.ConfirmedAt.After(*row.LastConfirmedAt)) {
				confirmed := lease.ConfirmedAt
				row.LastConfirmedAt = &confirmed
			}
			connections[key] = row
		}
	}
	finish := func() (InsightAdmission, error) {
		for ip := range ips {
			out.OnlineIPs = append(out.OnlineIPs, ip)
		}
		sort.Strings(out.OnlineIPs)
		out.Connections = make([]InsightConnection, 0, len(connections))
		for _, row := range connections {
			out.Connections = append(out.Connections, row)
		}
		sort.Slice(out.Connections, func(i, j int) bool {
			a, b := out.Connections[i], out.Connections[j]
			if a.IP != b.IP {
				return a.IP < b.IP
			}
			return a.OutputID < b.OutputID
		})
		out.Available = true
		return out, nil
	}
	// Only consume a complete authenticated hot projection, without invoking the
	// mutation/rebuild path. Missing or invalid hot state falls back boundedly.
	_, clean, e := s.admissionLiveGenerationTx(tx, leaseLive)
	if e != nil {
		return out, e
	}
	if clean {
		bounded := true
		for _, marker := range []bool{true, false} {
			account := user
			if marker {
				account = ""
			}
			token, _, err := s.admissionLiveKey(leaseLive, account, marker)
			if err != nil {
				return out, err
			}
			var n int
			err = tx.QueryRowContext(ctx, `SELECT length(data) FROM admission_lease_windows WHERE account=?`, token).Scan(&n)
			if err != nil && err != sql.ErrNoRows {
				return out, err
			}
			if n > 8*1024*1024 {
				bounded = false
			}
		}
		if bounded {
			marker, err := s.readAdmissionLiveRowTx(tx, leaseLive, "", true)
			if err != nil {
				return out, err
			}
			w, err := s.readAdmissionLiveRowTx(tx, leaseLive, user, false)
			if err != nil {
				return out, err
			}
			if marker != nil && !marker.Exceptional && w != nil && !now.Before(w.Watermark) {
				if len(w.Leases) > insightsRowLimit {
					return out, ErrInsightsUnavailable
				}
				for _, lease := range w.Leases {
					if err = ctx.Err(); err != nil {
						return out, err
					}
					add(lease)
				}
				return finish()
			}
		}
	}
	rows, e := tx.QueryContext(ctx, `SELECT id,CASE WHEN length(data)<=? THEN data ELSE NULL END FROM records WHERE kind='entry-admission-leases' ORDER BY id LIMIT ?`, insightsRecordBytes, insightsRowLimit+1)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	count, size := 0, 0
	for rows.Next() {
		if e = ctx.Err(); e != nil {
			return out, e
		}
		count++
		if count > insightsRowLimit {
			return out, ErrInsightsUnavailable
		}
		var id string
		var raw []byte
		var lease admissionLease
		if e = rows.Scan(&id, &raw); e != nil {
			return out, e
		}
		size += len(raw)
		if size > 8*1024*1024 {
			return out, ErrInsightsUnavailable
		}
		if e = s.open("entry-admission-leases", id, raw, &lease); e != nil {
			return out, ErrInsightsUnavailable
		}
		add(lease)
	}
	if e = rows.Err(); e != nil {
		return out, e
	}
	return finish()
}
