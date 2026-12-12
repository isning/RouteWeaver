// Package backup wraps complete logical store snapshots in the standard age
// authenticated-encryption container. Plaintext and passphrases never touch disk.
package backup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"routeweaver/internal/store"
	"time"
	"unicode/utf8"
)

const Format = "routeweaver-backup"
const MaxArchiveBytes = 16 << 20
const workFactor = 18 // age's recommended default, capped on untrusted decrypts.

var ErrInvalid = errors.New("backup cannot be authenticated or is incomplete; check the passphrase and file")
var ErrUnsupported = errors.New("unsupported backup format or database schema; use a compatible RouteWeaver version")

// Manifest is inside the authenticated ciphertext, never a trusted sidecar.
type Manifest struct {
	Format          string    `json:"format"`
	Version         int       `json:"version"`
	SchemaVersion   int       `json:"schemaVersion"`
	CreatedAt       time.Time `json:"createdAt"`
	Records         int       `json:"records"`
	Identities      int       `json:"identities"`
	Tokens          int       `json:"tokens"`
	Counters        int       `json:"counters"`
	ContainsSecrets bool      `json:"containsSecrets"`
}
type Impact struct {
	Mode              string `json:"mode"`
	ReplacesLiveStore bool   `json:"replacesLiveStore"`
	IncludesSecrets   bool   `json:"includesSecrets"`
	RequiresRestart   bool   `json:"requiresRestart"`
}
type Summary struct {
	Manifest Manifest       `json:"manifest"`
	Digest   string         `json:"digest"`
	Counts   map[string]int `json:"counts"`
	Impact   Impact         `json:"impact"`
}

// Prepared can only be constructed by successful full authentication and schema
// validation. Its staged store is intentionally not exported or JSON serializable.
type Prepared struct {
	summary  Summary
	stream   *store.Store
	stageDir string
	stageKey []byte
	limits   Limits
}

func (p *Prepared) Summary() Summary {
	v := p.summary
	v.Counts = map[string]int{}
	for k, n := range p.summary.Counts {
		v.Counts[k] = n
	}
	return v
}
func (p *Prepared) Restore(ctx context.Context, target string, key []byte) error {
	if p.stream == nil {
		return ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, p.limits.Duration)
	defer cancel()
	return store.RestoreBackupFresh(ctx, target, key, p.stream, p.limits.storeLimits())
}

// Close removes encrypted preview staging. It is safe to call more than once.
func (p *Prepared) Close() error {
	if p.stream != nil {
		p.stream.Close()
		p.stream = nil
	}
	clear(p.stageKey)
	p.stageKey = nil
	if p.stageDir != "" {
		err := os.RemoveAll(p.stageDir)
		p.stageDir = ""
		return err
	}
	return nil
}

func ValidatePassword(password string) error {
	if !utf8.ValidString(password) || utf8.RuneCountInString(password) < 12 || len(password) > 1024 {
		return errors.New("backup passphrase must contain at least 12 characters and at most 1024 bytes")
	}
	return nil
}

// Create produces an in-memory v2 streaming backup archive.
func Create(ctx context.Context, s *store.Store, password string) ([]byte, error) {
	var dst bytes.Buffer
	if err := CreateStream(ctx, s, password, &dst, DefaultLimits()); err != nil {
		return nil, err
	}
	return dst.Bytes(), nil
}
