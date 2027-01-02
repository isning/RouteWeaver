// Package store owns encrypted SQLite persistence. The master key is supplied by
// the operator, never written to the database. Losing it loses access to records.
package store

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"runtime"
	"runtime/debug"
	"sync"
	"time"
)

var ErrNotFound = errors.New("not found")

var (
	ErrNodeExists       = errors.New("node already exists")
	ErrInvalidNodeInput = errors.New("valid node connection settings required")
	ErrUserExists       = errors.New("user already exists")
	ErrInvalidUserInput = errors.New("valid id, name and non-negative quota required")
	// ErrInvalidInput marks deterministic pre-write validation or business
	// precondition rejections where no state mutation committed.
	ErrInvalidInput = errors.New("invalid input")
)

type invalidInputError struct{ err error }

func (e invalidInputError) Error() string        { return e.err.Error() }
func (e invalidInputError) Unwrap() error        { return e.err }
func (e invalidInputError) Is(target error) bool { return target == ErrInvalidInput }

func invalidInputf(format string, args ...any) error {
	return invalidInputError{err: fmt.Errorf(format, args...)}
}

type State struct {
	Nodes     []domain.Node     `json:"nodes"`
	Users     []domain.User     `json:"users"`
	Routes    []domain.Route    `json:"routes"`
	Revisions []domain.Revision `json:"revisions"`
}
type Store struct {
	offlineBackupPrivate bool
	db                   *sql.DB
	readerDB             *sql.DB
	aead                 cipher.AEAD
	usageAEAD            cipher.AEAD
	usageLookupKey       []byte
	reviewKey            []byte
	liveAEAD             map[admissionLiveDomain]cipher.AEAD
	liveLookupKey        map[admissionLiveDomain][]byte
	mu                   sync.Mutex
	lastAutoAdmissionNow time.Time
	supersededMu         sync.Mutex
	supersededCache      map[string]supersededSweepEntry
	usageScanSem         chan struct{}
	usageCacheMu         sync.RWMutex
	usageCache           map[usageCacheKey]usageCacheEntry
	usageDeltas          map[string][]usageOwnerDelta
	userInsightsCache    map[userInsightsCacheKey]userInsightsCacheEntry
	outputInsightsCache  map[outputInsightsCacheKey]outputInsightsCacheEntry
}

type usageOwnerDelta struct {
	prevStamp []byte
	nextStamp []byte
	cipherLen int
	old       *MeterRecord
	next      *MeterRecord
}

type usageCacheKey struct {
	user        string
	startUnix   int64
	startNano   int32
	startIsZero bool
}

type usageCacheEntry struct {
	ownerStamp      []byte
	totals          service.UsageTotals
	weightedMicros  string
	upload          int64
	download        int64
	directionsKnown bool
	hasIncluded     bool
	maxIncludedAt   time.Time
	hasExcluded     bool
	minExcludedAt   time.Time
}

type supersededSweepEntry struct {
	activatedAt time.Time
	budgetGen   int64
	leaseGen    int64
	nextExpiry  time.Time
}

func Open(path string, key []byte) (*Store, error) {
	canonicalPath, pathErr := CanonicalDatabasePath(path)
	if pathErr != nil {
		return nil, pathErr
	}
	path = canonicalPath
	if len(key) != 32 {
		return nil, fmt.Errorf("master key must contain 32 bytes")
	}
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return nil, e
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	f.Close()
	if e = os.Chmod(path, 0600); e != nil {
		return nil, e
	}
	// Refuse unknown versions before changing journal mode or creating tables,
	// and run bounded WAL transition on a preflight connection before opening the
	// long-lived writer pool with all PRAGMAs baked into the DSN.
	preflightDSN := (&url.URL{
		Scheme:   "file",
		Path:     path,
		RawQuery: "_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)",
	}).String()
	preflightDB, e := sql.Open("sqlite", preflightDSN)
	if e != nil {
		return nil, e
	}
	preflightDB.SetMaxOpenConns(1)
	if e = validateExistingSchema(context.Background(), preflightDB); e != nil {
		preflightDB.Close()
		return nil, unsupportedSchema(e)
	}
	if e = enableWAL(context.Background(), preflightDB); e != nil {
		preflightDB.Close()
		return nil, fmt.Errorf("enable SQLite WAL: %w", e)
	}
	preflightDB.Close()

	writerDSN := (&url.URL{
		Scheme:   "file",
		Path:     path,
		RawQuery: "_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=journal_mode(WAL)&_pragma=cache_size(-4096)&_pragma=temp_store(MEMORY)",
	}).String()
	db, e := sql.Open("sqlite", writerDSN)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	s, e := newStore(db, key)
	if e != nil {
		db.Close()
		return nil, e
	}
	if e = s.migrate(); e != nil {
		db.Close()
		return nil, e
	}
	readerDSN := (&url.URL{
		Scheme:   "file",
		Path:     path,
		RawQuery: "mode=ro&_pragma=query_only(ON)&_pragma=busy_timeout(5000)&_pragma=cache_size(-4096)&_pragma=temp_store(MEMORY)",
	}).String()
	readerDB, e := sql.Open("sqlite", readerDSN)
	if e != nil {
		db.Close()
		return nil, e
	}
	readerDB.SetMaxOpenConns(max(4, runtime.NumCPU()))
	readerDB.SetMaxIdleConns(2)
	s.readerDB = readerDB
	if _, e = s.State(); e != nil {
		s.Close()
		return nil, fmt.Errorf("cannot decrypt existing database: %w", e)
	}
	if e = s.verifyEncryption(); e != nil {
		s.Close()
		return nil, e
	}
	if e = s.initializeUsageProjection(); e != nil {
		s.Close()
		return nil, e
	}
	if e = s.initializeAdmissionLiveState(); e != nil {
		s.Close()
		return nil, e
	}
	if e = s.initializeQuotaCoverage(); e != nil {
		s.Close()
		return nil, e
	}
	s.reclaimIdleHeap()
	return s, nil
}
func (s *Store) reclaimIdleHeap() {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	if ms.HeapIdle > ms.HeapReleased && ms.HeapIdle-ms.HeapReleased >= 32<<20 {
		debug.FreeOSMemory()
	}
}
func (s *Store) acquireUsageScan(ctx context.Context) error {
	if s.usageScanSem == nil {
		return ctx.Err()
	}
	select {
	case s.usageScanSem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (s *Store) releaseUsageScan() {
	if s.usageScanSem == nil {
		return
	}
	select {
	case <-s.usageScanSem:
	default:
	}
}
func (s *Store) readDB() *sql.DB {
	if s.readerDB != nil {
		return s.readerDB
	}
	return s.db
}
func (s *Store) Close() error {
	var readErr error
	if s.readerDB != nil {
		readErr = s.readerDB.Close()
	}
	writeErr := s.db.Close()
	if writeErr != nil {
		return writeErr
	}
	return readErr
}
func (s *Store) seal(kind, id string, v any) ([]byte, error) {
	b, e := json.Marshal(v)
	if e != nil {
		return nil, e
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, e = rand.Read(nonce); e != nil {
		return nil, e
	}
	return s.aead.Seal(nonce, nonce, b, []byte(kind+"/"+id)), nil
}
func (s *Store) openPlainInto(dst []byte, kind, id string, b []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	if len(b) < n {
		return nil, fmt.Errorf("corrupt encrypted record")
	}
	var aadBuf [128]byte
	aad := append(aadBuf[:0], kind...)
	aad = append(aad, '/')
	aad = append(aad, id...)
	return s.aead.Open(dst[:0], b[:n], b[n:], aad)
}
func (s *Store) openPlain(kind, id string, b []byte) ([]byte, error) {
	return s.openPlainInto(nil, kind, id, b)
}
func (s *Store) open(kind, id string, b []byte, v any) error {
	p, e := s.openPlain(kind, id, b)
	if e != nil {
		return e
	}
	return json.Unmarshal(p, v)
}

// scanPlainTx streams decrypted raw JSON bytes for a single kind inside tx
// without buffering all rows in memory or running json.Unmarshal on skipped rows.
// Callers must not issue nested queries on tx inside fn; collect small matches first.
func (s *Store) scanPlainTx(tx *sql.Tx, kind string, fn func(id string, plain []byte) (stop bool, err error)) error {
	rows, err := tx.Query(`SELECT id, data FROM records WHERE kind=? ORDER BY id`, kind)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var b []byte
		if err := rows.Scan(&id, &b); err != nil {
			return err
		}
		plain, err := s.openPlain(kind, id, b)
		if err != nil {
			return err
		}
		stop, err := fn(id, plain)
		if err != nil {
			return err
		}
		if stop {
			return nil
		}
	}
	return rows.Err()
}
func (s *Store) State() (State, error) { return s.state() }
func (s *Store) state() (State, error) {
	st := State{Nodes: []domain.Node{}, Users: []domain.User{}, Routes: []domain.Route{}, Revisions: []domain.Revision{}}
	rows, e := s.readDB().Query(`SELECT kind,id,data FROM records WHERE kind IN ('nodes','users','routes','revisions') ORDER BY kind,id`)
	if e != nil {
		return st, e
	}
	defer rows.Close()
	for rows.Next() {
		var kind, id string
		var b []byte
		if e = rows.Scan(&kind, &id, &b); e != nil {
			return st, e
		}
		switch kind {
		case "nodes":
			var v domain.Node
			e = s.open(kind, id, b, &v)
			st.Nodes = append(st.Nodes, v)
		case "users":
			var v domain.User
			e = s.open(kind, id, b, &v)
			st.Users = append(st.Users, v)
		case "routes":
			var v domain.Route
			e = s.open(kind, id, b, &v)
			st.Routes = append(st.Routes, v)
		case "revisions":
			var v domain.Revision
			e = s.open(kind, id, b, &v)
			st.Revisions = append(st.Revisions, v)
		}
		if e != nil {
			return st, e
		}
	}
	return st, rows.Err()
}

// CreateNode requires absence by kind and ID under a database writer reservation.
// The committed receipt does not depend on a subsequent State read. This creates
// only the connection record; it does not register or provision a server.
func (s *Store) CreateNode(v domain.Node) (domain.Node, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := domain.ValidateNode(v); err != nil {
		// Validation errors may quote input. Do not expose connection secrets.
		return domain.Node{}, ErrInvalidNodeInput
	}
	v.Status = "unregistered"
	tx, err := s.beginWriteTx()
	if err != nil {
		return domain.Node{}, err
	}
	defer tx.Rollback()
	var exists int
	err = tx.QueryRow(`SELECT 1 FROM records WHERE kind='nodes' AND id=?`, v.ID).Scan(&exists)
	if err == nil {
		return domain.Node{}, ErrNodeExists
	}
	if err != sql.ErrNoRows {
		return domain.Node{}, err
	}
	if err = s.putTx(tx, "nodes", v.ID, v); err != nil {
		return domain.Node{}, err
	}
	if err = tx.Commit(); err != nil {
		return domain.Node{}, err
	}
	return v, nil
}

func (s *Store) PutUser(v domain.User) error {
	_, e := s.putUser(v, false)
	return e
}

// CreateUser requires absence under the same database writer reservation used by
// legacy user edits and policy guards. It returns the committed value without a
// separate state read that could fail after creation has already succeeded.
func (s *Store) CreateUser(v domain.User) (domain.User, error) {
	return s.putUser(v, true)
}

func (s *Store) putUser(v domain.User, createOnly bool) (domain.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !domain.ValidID(v.ID) || v.Name == "" || v.QuotaBytes < 0 {
		return domain.User{}, ErrInvalidUserInput
	}
	tx, e := s.db.Begin()
	if e != nil {
		return domain.User{}, e
	}
	defer tx.Rollback()
	if _, e = tx.Exec(`UPDATE counters SET value=value WHERE kind='admission-lock'`); e != nil {
		return domain.User{}, e
	}
	var old domain.User
	if e = s.getTx(tx, "users", v.ID, &old); e != nil && e != ErrNotFound {
		return domain.User{}, e
	}
	if createOnly && e == nil {
		return domain.User{}, ErrUserExists
	}
	v.UsedBytes = old.UsedBytes
	if e = s.guardBudgetPolicyUpdate(tx, "users", v.ID, v, time.Now().UTC()); e != nil {
		return domain.User{}, e
	}
	if e = tx.Commit(); e != nil {
		return domain.User{}, e
	}
	return v, nil
}

// SetUserQuotaBatch changes base quotas without rewriting account metadata or usage.
func (s *Store) SetUserQuotaBatch(actor string, ids []string, quotaBytes int64) error {
	if quotaBytes < 0 {
		return invalidInputf("base quota cannot be negative")
	}
	return s.updateUsersBatch(actor, ids, "user.base-quota.changed", func(user *domain.User) bool {
		changed := user.QuotaBytes != quotaBytes
		user.QuotaBytes = quotaBytes
		return changed
	})
}

func (s *Store) SetUserEnabledBatch(actor string, ids []string, enabled bool) error {
	action := "user.disabled"
	if enabled {
		action = "user.enabled"
	}
	return s.updateUsersBatch(actor, ids, action, func(user *domain.User) bool {
		changed := user.Enabled != enabled
		user.Enabled = enabled
		return changed
	})
}

func validateUserBatch(ids []string) error {
	if len(ids) < 2 || len(ids) > 100 {
		return invalidInputf("select 2 to 100 users")
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !domain.ValidID(id) || seen[id] {
			return invalidInputf("user IDs must be valid and unique")
		}
		seen[id] = true
	}

	return nil
}

func (s *Store) updateUsersBatch(actor string, ids []string, action string, update func(*domain.User) bool) error {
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
		var user domain.User
		if err := s.getTx(tx, "users", id, &user); err != nil {
			return err
		}
		if !update(&user) {
			continue
		}
		if err := s.guardBudgetPolicyUpdate(tx, "users", id, user, now); err != nil {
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

func (s *Store) PutRoute(v domain.Route) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	rawNodes, e := s.listTx(tx, "nodes")
	if e != nil {
		return e
	}
	nodes := make([]domain.Node, 0, len(rawNodes))
	for _, b := range rawNodes {
		var n domain.Node
		if e = json.Unmarshal(b, &n); e != nil {
			return e
		}
		nodes = append(nodes, n)
	}
	if e = domain.ValidateRoute(v, nodes); e != nil {
		return invalidInputf("%w", e)
	}
	if _, e = domain.SubscriptionName(v, nodes); e != nil {
		return invalidInputf("%w", e)
	}
	rawUsers, e := s.listTx(tx, "users")
	if e != nil {
		return e
	}
	users := make(map[string]bool, len(rawUsers))
	for _, b := range rawUsers {
		var u domain.User
		if e = json.Unmarshal(b, &u); e != nil {
			return e
		}
		users[u.ID] = true
	}
	seen := map[string]bool{}
	for _, id := range v.UserIDs {
		if !users[id] || seen[id] {
			return invalidInputf("unknown or duplicate user %s", id)
		}
		seen[id] = true
	}
	if e = s.putTx(tx, "routes", v.ID, v); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) Delete(kind, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if kind != "nodes" && kind != "users" && kind != "routes" {
		return invalidInputf("unsupported resource")
	}
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	switch kind {
	case "nodes", "users":
		rawRoutes, e := s.listTx(tx, "routes")
		if e != nil {
			return e
		}
		for _, b := range rawRoutes {
			var r domain.Route
			if e = json.Unmarshal(b, &r); e != nil {
				return e
			}
			refs := r.Hops
			if kind == "users" {
				refs = r.UserIDs
			}
			for _, ref := range refs {
				if ref == id {
					return fmt.Errorf("resource is referenced by route %s: %w", r.ID, ErrConflict)
				}
			}
		}
		if kind == "users" {
			if e = s.guardUserDeleteTx(tx, id); e != nil {
				return e
			}
		}
	case "routes":
		if e = s.guardRouteDeleteTx(tx, id); e != nil {
			return e
		}
	}
	n, e := s.deleteTx(tx, kind, id)
	if e != nil {
		return e
	}
	if n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func (s *Store) guardUserDeleteTx(tx *sql.Tx, id string) error {
	var exists int
	for _, depKind := range []string{"accounts", "entitlements"} {
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM records WHERE kind=? AND id=?)`, depKind, id).Scan(&exists); err != nil {
			return err
		}
		if exists != 0 {
			return fmt.Errorf("user has dependent %s record: %w", depKind, ErrConflict)
		}
	}
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM identities WHERE account_id=?)`, id).Scan(&exists); err != nil {
		return err
	}
	if exists != 0 {
		return fmt.Errorf("user has dependent identity record: %w", ErrConflict)
	}
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM records WHERE instr(kind, ?) = 1)`, "tenant/"+id+"/").Scan(&exists); err != nil {
		return err
	}
	if exists != 0 {
		return fmt.Errorf("user has dependent tenant records: %w", ErrConflict)
	}
	sessions, err := s.listTx(tx, "sessions")
	if err != nil {
		return err
	}
	for _, raw := range sessions {
		var sess Session
		if err := json.Unmarshal(raw, &sess); err != nil {
			return err
		}
		if sess.AccountID == id {
			return fmt.Errorf("user has dependent session: %w", ErrConflict)
		}
	}
	groups, err := s.listTx(tx, "user-groups")
	if err != nil {
		return err
	}
	for _, raw := range groups {
		var g service.Group
		if err := json.Unmarshal(raw, &g); err != nil {
			return err
		}
		for _, member := range g.MemberIDs {
			if member == id {
				return fmt.Errorf("user is referenced by group %s: %w", g.ID, ErrConflict)
			}
		}
	}
	idBytes := []byte(id)
	if err := s.scanPlainTx(tx, "admission-budgets", func(_ string, raw []byte) (bool, error) {
		if !bytes.Contains(raw, idBytes) {
			return false, nil
		}
		var b admissionBudget
		if err := json.Unmarshal(raw, &b); err != nil {
			return false, err
		}
		if b.AccountID == id {
			return true, fmt.Errorf("user has dependent admission budget: %w", ErrConflict)
		}
		return false, nil
	}); err != nil {
		return err
	}
	if err := s.scanPlainTx(tx, "entry-admission-leases", func(_ string, raw []byte) (bool, error) {
		if !bytes.Contains(raw, idBytes) {
			return false, nil
		}
		var l admissionLease
		if err := json.Unmarshal(raw, &l); err != nil {
			return false, err
		}
		if l.Binding.UserID == id {
			return true, fmt.Errorf("user has dependent admission lease: %w", ErrConflict)
		}
		return false, nil
	}); err != nil {
		return err
	}
	if err := s.scanPlainTx(tx, "entry-admission-bindings", func(_ string, raw []byte) (bool, error) {
		if !bytes.Contains(raw, idBytes) {
			return false, nil
		}
		var b EntryAdmissionBinding
		if err := json.Unmarshal(raw, &b); err != nil {
			return false, err
		}
		if b.UserID == id {
			return true, fmt.Errorf("user has dependent admission binding: %w", ErrConflict)
		}
		return false, nil
	}); err != nil {
		return err
	}
	for _, depKind := range []string{"meter-bindings", "accounting-holds", "resets", "ledger"} {
		if depKind == "ledger" {
			if ids, ok, err := s.usageHistoryLedgerIDsTx(tx, id); err != nil {
				return err
			} else if ok {
				if len(ids) > 0 {
					return fmt.Errorf("user has dependent ledger record: %w", ErrConflict)
				}
				continue
			}
		}
		if err := s.scanPlainTx(tx, depKind, func(_ string, raw []byte) (bool, error) {
			if !bytes.Contains(raw, idBytes) {
				return false, nil
			}
			var ref struct {
				UserID string `json:"userId"`
			}
			if err := json.Unmarshal(raw, &ref); err != nil {
				return false, err
			}
			if ref.UserID == id {
				return true, fmt.Errorf("user has dependent %s record: %w", depKind, ErrConflict)
			}
			return false, nil
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) guardRouteDeleteTx(tx *sql.Tx, id string) error {
	var exists int
	for _, depKind := range []string{"published-routes", "forwarding-paths"} {
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM records WHERE kind=? AND id=?)`, depKind, id).Scan(&exists); err != nil {
			return err
		}
		if exists != 0 {
			return fmt.Errorf("route is referenced by %s record %s: %w", depKind, id, ErrConflict)
		}
	}
	services, err := s.listTx(tx, "services")
	if err != nil {
		return err
	}
	for _, raw := range services {
		var plan service.Plan
		if err := json.Unmarshal(raw, &plan); err != nil {
			return err
		}
		for _, ref := range plan.RouteIDs {
			if ref == id {
				return fmt.Errorf("route is referenced by service %s: %w", plan.ID, ErrConflict)
			}
		}
	}
	entitlements, err := s.listTx(tx, "entitlements")
	if err != nil {
		return err
	}
	for _, raw := range entitlements {
		var ent service.Entitlement
		if err := json.Unmarshal(raw, &ent); err != nil {
			return err
		}
		if ent.RouteIDsOverride != nil {
			for _, ref := range *ent.RouteIDsOverride {
				if ref == id {
					return fmt.Errorf("route is referenced by entitlement %s: %w", ent.UserID, ErrConflict)
				}
			}
		}
	}
	rates, err := s.listTx(tx, "rates")
	if err != nil {
		return err
	}
	for _, raw := range rates {
		var r service.Rate
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		if r.RouteID == id {
			return fmt.Errorf("route is referenced by rate %s: %w", r.ID, ErrConflict)
		}
	}
	routeBytes := []byte(id)
	if err := s.scanPlainTx(tx, "admission-budgets", func(_ string, raw []byte) (bool, error) {
		if !bytes.Contains(raw, routeBytes) {
			return false, nil
		}
		var b admissionBudget
		if err := json.Unmarshal(raw, &b); err != nil {
			return false, err
		}
		if b.RouteID == id {
			return true, fmt.Errorf("route has dependent admission budget: %w", ErrConflict)
		}
		return false, nil
	}); err != nil {
		return err
	}
	if err := s.scanPlainTx(tx, "entry-admission-leases", func(_ string, raw []byte) (bool, error) {
		if !bytes.Contains(raw, routeBytes) {
			return false, nil
		}
		var l admissionLease
		if err := json.Unmarshal(raw, &l); err != nil {
			return false, err
		}
		if l.Binding.RouteID == id {
			return true, fmt.Errorf("route has dependent admission lease: %w", ErrConflict)
		}
		return false, nil
	}); err != nil {
		return err
	}
	bindings, err := s.listTx(tx, "entry-admission-bindings")
	if err != nil {
		return err
	}
	for _, raw := range bindings {
		var b EntryAdmissionBinding
		if err := json.Unmarshal(raw, &b); err != nil {
			return err
		}
		if b.RouteID == id {
			return fmt.Errorf("route has dependent admission binding: %w", ErrConflict)
		}
	}
	meterBindings, err := s.listTx(tx, "meter-bindings")
	if err != nil {
		return err
	}
	for _, raw := range meterBindings {
		var b MeterBinding
		if err := json.Unmarshal(raw, &b); err != nil {
			return err
		}
		if b.RouteID == id {
			return fmt.Errorf("route has dependent meter binding: %w", ErrConflict)
		}
	}
	return nil
}
func (s *Store) RecordRevision(v domain.Revision) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v.Status != "rendered" || v.NativeChecked || !domain.ValidID(v.ID) {
		return invalidInputf("only unverified rendered revisions supported")
	}
	b, e := s.seal("revisions", v.ID, v)
	if e != nil {
		return e
	}
	_, e = s.db.Exec(`INSERT INTO records(kind,id,data) VALUES('revisions',?,?)`, v.ID, b)
	return e
}
