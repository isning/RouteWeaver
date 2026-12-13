package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func (s *Store) migrate() error {
	ctx := context.Background()
	conn, e := s.db.Conn(ctx)
	if e != nil {
		return e
	}
	defer conn.Close()
	// No application table needs to exist yet. Acquire the writer before schema
	// reads without touching an unknown database's rows or triggers.
	if _, e = conn.ExecContext(ctx, `BEGIN IMMEDIATE`); e != nil {
		return e
	}
	defer conn.ExecContext(ctx, `ROLLBACK`)
	if e = validateExistingSchema(ctx, conn); e != nil {
		return unsupportedSchema(e)
	}
	_, e = conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS records(kind TEXT NOT NULL,id TEXT NOT NULL,data BLOB NOT NULL,PRIMARY KEY(kind,id));
 CREATE TABLE IF NOT EXISTS schema_migrations(version INTEGER PRIMARY KEY,applied_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS counters(kind TEXT NOT NULL,id TEXT NOT NULL,value INTEGER NOT NULL,PRIMARY KEY(kind,id));
 CREATE TABLE IF NOT EXISTS identities(username TEXT PRIMARY KEY,account_id TEXT NOT NULL UNIQUE);
 CREATE TABLE IF NOT EXISTS token_index(kind TEXT NOT NULL,digest TEXT NOT NULL,record_id TEXT NOT NULL,PRIMARY KEY(kind,digest));
 INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(1,strftime('%Y-%m-%dT%H:%M:%SZ','now'));
 INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(2,strftime('%Y-%m-%dT%H:%M:%SZ','now'));`)
	if e != nil {
		return e
	}
	_, e = conn.ExecContext(ctx, `COMMIT`)
	return e
}
func (s *Store) verifyEncryption() error {
	var k, id string
	var b []byte
	e := s.db.QueryRow(`SELECT kind,id,data FROM records WHERE kind='metadata' AND id='key-check' LIMIT 1`).Scan(&k, &id, &b)
	if e == sql.ErrNoRows {
		e = s.db.QueryRow(`SELECT kind,id,data FROM records LIMIT 1`).Scan(&k, &id, &b)
	}
	if e != nil && e != sql.ErrNoRows {
		return e
	}
	if e == nil {
		var raw json.RawMessage
		if err := s.open(k, id, b, &raw); err != nil {
			return fmt.Errorf("database key mismatch or corrupted record")
		}
	}
	var present int
	if err := s.db.QueryRow(`SELECT count(*) FROM schema_migrations WHERE version=?`, providerSuspensionMigrationVersion).Scan(&present); err != nil {
		return err
	}
	if present != 1 {
		rows, err := s.db.Query(`SELECT id,data FROM records WHERE kind='node-observability'`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var obsID string
			var obsData []byte
			if err = rows.Scan(&obsID, &obsData); err != nil {
				rows.Close()
				return err
			}
			var raw json.RawMessage
			if err = s.open("node-observability", obsID, obsData, &raw); err != nil {
				rows.Close()
				return fmt.Errorf("database key mismatch or corrupted record")
			}
			needed, err := providerRecordNeedsFence("node-observability", raw)
			if err != nil {
				rows.Close()
				return err
			}
			if needed {
				rows.Close()
				return unsupportedSchema(fmt.Errorf("provider admission policy requires its migration fence"))
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}
	return s.put("metadata", "key-check", map[string]int{"version": 1})
}
func (s *Store) Ready(ctx context.Context) error {
	tx, err := s.readDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = validateBackupSchema(ctx, tx); err != nil {
		return unsupportedSchema(err)
	}
	if err = validateMigrationVersions(ctx, tx); err != nil {
		return unsupportedSchema(err)
	}
	return nil
}
func (s *Store) get(kind, id string, out any) error {
	var b []byte
	e := s.readDB().QueryRow(`SELECT data FROM records WHERE kind=? AND id=?`, kind, id).Scan(&b)
	if e == sql.ErrNoRows {
		return ErrNotFound
	}
	if e != nil {
		return e
	}
	return s.open(kind, id, b, out)
}
func (s *Store) Get(kind, id string, out any) error {
	return s.get(kind, id, out)
}
func (s *Store) Put(kind, id string, value any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.put(kind, id, value)
}
func (s *Store) Remove(kind, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	n, e := s.deleteTx(tx, kind, id)
	if e != nil {
		return e
	}
	if n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func (s *Store) List(kind string) ([]json.RawMessage, error) {
	return s.list(kind)
}
func (s *Store) list(kind string) ([]json.RawMessage, error) {
	out := []json.RawMessage{}
	rows, e := s.readDB().Query(`SELECT id,data FROM records WHERE kind=? ORDER BY id`, kind)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var b []byte
		if e = rows.Scan(&id, &b); e != nil {
			return nil, e
		}
		var v json.RawMessage
		if e = s.open(kind, id, b, &v); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Tenant-scoped kinds ensure a guessed ID cannot select another owner's record.
func TenantKind(owner, kind string) string { return "tenant/" + owner + "/" + kind }
func validateTenantOwner(owner string) error {
	if owner == "" || strings.Contains(owner, "/") {
		return fmt.Errorf("owner required")
	}
	return nil
}
func (s *Store) TenantGet(owner, kind, id string, out any) error {
	if err := validateTenantOwner(owner); err != nil {
		return err
	}
	return s.Get(TenantKind(owner, kind), id, out)
}
func (s *Store) TenantPut(owner, kind, id string, value any) error {
	if err := validateTenantOwner(owner); err != nil {
		return err
	}
	return s.Put(TenantKind(owner, kind), id, value)
}
func (s *Store) TenantList(owner, kind string) ([]json.RawMessage, error) {
	if err := validateTenantOwner(owner); err != nil {
		return nil, err
	}
	return s.List(TenantKind(owner, kind))
}
func (s *Store) TenantRemove(owner, kind, id string) error {
	if err := validateTenantOwner(owner); err != nil {
		return err
	}
	return s.Remove(TenantKind(owner, kind), id)
}

type AuditEvent struct {
	ID       string    `json:"id"`
	ActorID  string    `json:"actorId"`
	Action   string    `json:"action"`
	TargetID string    `json:"targetId"`
	At       time.Time `json:"at"`
}

func (s *Store) Audit(actor, action, target string) error {
	now := time.Now().UTC()
	id := fmt.Sprintf("%d-%s", now.UnixNano(), rand.Text())
	return s.Put("audit", id, AuditEvent{id, actor, action, target, now})
}

func (s *Store) putImmutableTx(tx *sql.Tx, kind, id string, value any) error {
	var old json.RawMessage
	if e := s.getTx(tx, kind, id, &old); e == nil {
		now, e := json.Marshal(value)
		if e != nil {
			return e
		}
		if string(old) != string(now) {
			return fmt.Errorf("event identity conflicts with accepted payload")
		}
		return nil
	} else if e != ErrNotFound {
		return e
	}
	return s.putTx(tx, kind, id, value)
}

// PutImmutable accepts an identical retry but rejects reuse of a durable event ID.
func (s *Store) PutImmutable(kind, id string, value any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = s.putImmutableTx(tx, kind, id, value); e != nil {
		return e
	}
	return tx.Commit()
}

// GenerateRecord atomically advances a per-record generation and writes the
// corresponding encrypted desired state. The caller never reserves a generation
// separately from the payload that owns it.
func (s *Store) GenerateRecord(kind, id string, build func(uint64) (any, error)) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.beginWriteTx()
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	var n int64
	e = tx.QueryRow(`SELECT value FROM counters WHERE kind=? AND id=?`, kind, id).Scan(&n)
	if e != nil && e != sql.ErrNoRows {
		return 0, e
	}
	if n == int64(^uint64(0)>>1) {
		return 0, fmt.Errorf("generation exhausted")
	}
	n++
	v, e := build(uint64(n))
	if e != nil {
		return 0, e
	}
	if _, e = tx.Exec(`INSERT INTO counters(kind,id,value) VALUES(?,?,?) ON CONFLICT(kind,id) DO UPDATE SET value=excluded.value`, kind, id, n); e != nil {
		return 0, e
	}
	if e = s.putTx(tx, kind, id, v); e != nil {
		return 0, e
	}
	return uint64(n), tx.Commit()
}

type RecordWrite struct {
	Kind  string
	ID    string
	Value any
}

// UpdateRecords changes a related set of records under one SQLite transaction.
// The callback is pure and must not call the store recursively.
func (s *Store) UpdateRecords(kind, id string, change func(json.RawMessage) ([]RecordWrite, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var b []byte
	var old json.RawMessage
	e = tx.QueryRow(`SELECT data FROM records WHERE kind=? AND id=?`, kind, id).Scan(&b)
	if e != nil && e != sql.ErrNoRows {
		return e
	}
	if e == nil {
		if e = s.open(kind, id, b, &old); e != nil {
			return e
		}
	}
	writes, e := change(old)
	if e != nil {
		return e
	}
	for _, v := range writes {
		if e = s.putTx(tx, v.Kind, v.ID, v.Value); e != nil {
			return e
		}
	}
	return tx.Commit()
}
