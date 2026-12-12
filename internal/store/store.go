// Package store owns encrypted SQLite persistence. The master key is supplied by
// the operator, never written to the database. Losing it loses access to records.
package store

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"routeweaver/internal/domain"
	"sync"
	"time"
)

var ErrNotFound = errors.New("not found")

var (
	ErrNodeExists       = errors.New("node already exists")
	ErrInvalidNodeInput = errors.New("valid node connection settings required")
	ErrUserExists       = errors.New("user already exists")
	ErrInvalidUserInput = errors.New("valid id, name and non-negative quota required")
)

type State struct {
	Nodes     []domain.Node     `json:"nodes"`
	Users     []domain.User     `json:"users"`
	Routes    []domain.Route    `json:"routes"`
	Revisions []domain.Revision `json:"revisions"`
}
type Store struct {
	offlineBackupPrivate       bool
	notificationMigrationLimit int64
	db                         *sql.DB
	aead                       cipher.AEAD
	usageAEAD                  cipher.AEAD
	usageLookupKey             []byte
	reviewKey                  []byte
	liveAEAD                   map[admissionLiveDomain]cipher.AEAD
	liveLookupKey              map[admissionLiveDomain][]byte
	mu                         sync.Mutex
}

func Open(path string, key []byte) (*Store, error) {
	return openStoreWithNotificationLimit(path, key, MaxLegacyNotificationBytes)
}

// Only fresh-copy maintenance supplies a larger reviewed legacy-row budget.
// Normal Open always retains the fixed automatic-startup limit.
func openStoreWithNotificationLimit(path string, key []byte, limit int64) (*Store, error) {
	if limit < 1 || limit > MaxOfflineLegacyNotificationBytes {
		return nil, fmt.Errorf("notification migration record budget must be 1–256 MiB")
	}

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
	db, e := sql.Open("sqlite", path)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	s, e := newStore(db, key)
	if e != nil {
		db.Close()
		return nil, e
	}
	s.notificationMigrationLimit = limit
	if _, e = db.Exec(`PRAGMA busy_timeout=5000`); e != nil {
		db.Close()
		return nil, e
	}
	// Refuse unknown versions before changing journal mode or creating tables.
	// migrate repeats this check under an immediate writer reservation, so a
	// competing initializer cannot invalidate the preflight before schema writes.
	if e = validateExistingSchema(context.Background(), db); e != nil {
		db.Close()
		return nil, unsupportedSchema(e)
	}
	if e = s.checkLegacyNotificationSize(db); e != nil {
		db.Close()
		return nil, e
	}
	if e = enableWAL(context.Background(), db); e != nil {
		db.Close()
		return nil, fmt.Errorf("enable SQLite WAL: %w", e)
	}
	if e = s.migrate(); e != nil {
		db.Close()
		return nil, e
	}
	if _, e = s.State(); e != nil {
		db.Close()
		return nil, fmt.Errorf("cannot decrypt existing database: %w", e)
	}
	if e = s.verifyEncryption(); e != nil {
		db.Close()
		return nil, e
	}
	if e = s.initializeUsageProjection(); e != nil {
		db.Close()
		return nil, e
	}
	if e = s.initializeAdmissionLiveState(); e != nil {
		db.Close()
		return nil, e
	}
	if e = s.initializeQuotaCoverage(); e != nil {
		db.Close()
		return nil, e
	}
	if e = s.initializeNotifications(); e != nil {
		db.Close()
		return nil, e
	}
	return s, nil
}
func (s *Store) Close() error { return s.db.Close() }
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
func (s *Store) open(kind, id string, b []byte, v any) error {
	n := s.aead.NonceSize()
	if len(b) < n {
		return fmt.Errorf("corrupt encrypted record")
	}
	p, e := s.aead.Open(nil, b[:n], b[n:], []byte(kind+"/"+id))
	if e != nil {
		return e
	}
	return json.Unmarshal(p, v)
}
func (s *Store) State() (State, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.state() }
func (s *Store) state() (State, error) {
	st := State{Nodes: []domain.Node{}, Users: []domain.User{}, Routes: []domain.Route{}, Revisions: []domain.Revision{}}
	rows, e := s.db.Query(`SELECT kind,id,data FROM records WHERE kind IN ('nodes','users','routes','revisions') ORDER BY kind,id`)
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
func (s *Store) PutNode(v domain.Node) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := domain.ValidateNode(v); e != nil {
		return e
	}
	v.Status = "unregistered"
	return s.put("nodes", v.ID, v)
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
		return fmt.Errorf("base quota cannot be negative")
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
		return fmt.Errorf("select 2 to 100 users")
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !domain.ValidID(id) || seen[id] {
			return fmt.Errorf("user IDs must be valid and unique")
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
		return e
	}
	if _, e = domain.SubscriptionName(v, nodes); e != nil {
		return e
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
			return fmt.Errorf("unknown or duplicate user %s", id)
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
		return fmt.Errorf("unsupported resource")
	}
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if kind != "routes" {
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
					return fmt.Errorf("resource is referenced by route %s", r.ID)
				}
			}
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
func (s *Store) RecordRevision(v domain.Revision) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v.Status != "rendered" || v.NativeChecked || !domain.ValidID(v.ID) {
		return fmt.Errorf("only unverified rendered revisions supported")
	}
	b, e := s.seal("revisions", v.ID, v)
	if e != nil {
		return e
	}
	_, e = s.db.Exec(`INSERT INTO records(kind,id,data) VALUES('revisions',?,?)`, v.ID, b)
	return e
}
