package backup_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"routeweaver/internal/backup"
	"routeweaver/internal/store"
	"testing"
)

func TestAuthenticatedBackupRejectsWrongPasswordTruncationAndTampering(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(filepath.Join(t.TempDir(), "source.db"), bytes.Repeat([]byte{31}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Put("secrets", "fixture", map[string]string{"password": "recover-this-secret"}); err != nil {
		t.Fatal(err)
	}
	var encryptedBuf bytes.Buffer
	if err = backup.CreateStream(ctx, s, "long-synthetic-backup-passphrase", &encryptedBuf, backup.DefaultLimits()); err != nil {
		t.Fatal(err)
	}
	encrypted := encryptedBuf.Bytes()
	if !bytes.HasPrefix(encrypted, []byte("age-encryption.org/v1\n")) || bytes.Contains(encrypted, []byte("recover-this-secret")) {
		t.Fatal("backup is not an opaque age container")
	}
	prepared, err := backup.PreviewStream(ctx, bytes.NewReader(encrypted), "long-synthetic-backup-passphrase", backup.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()
	if prepared.Summary().Manifest.Records != 2 || !prepared.Summary().Manifest.ContainsSecrets {
		t.Fatal("incomplete manifest")
	}
	for _, tc := range []struct {
		name     string
		data     []byte
		password string
	}{
		{"wrong password", encrypted, "wrong-synthetic-backup-passphrase"},
		{"truncated", encrypted[:len(encrypted)-1], "long-synthetic-backup-passphrase"},
		{"tampered", append(append([]byte{}, encrypted[:len(encrypted)-1]...), encrypted[len(encrypted)-1]^1), "long-synthetic-backup-passphrase"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if p, err := backup.PreviewStream(ctx, bytes.NewReader(tc.data), tc.password, backup.DefaultLimits()); err == nil {
				p.Close()
				t.Fatal("invalid archive accepted")
			}
		})
	}
	target := filepath.Join(t.TempDir(), "restored.db")
	if err = prepared.Restore(ctx, target, bytes.Repeat([]byte{32}, 32)); err != nil {
		t.Fatal(err)
	}
	restored, err := store.Open(target, bytes.Repeat([]byte{32}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var secret map[string]string
	if err = restored.Get("secrets", "fixture", &secret); err != nil || secret["password"] != "recover-this-secret" {
		t.Fatal("secret not recoverable")
	}
}

func TestPreviewStreamPreservesEmitErrors(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(filepath.Join(t.TempDir(), "source.db"), bytes.Repeat([]byte{33}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Put("secrets", "oversized", map[string]string{"payload": string(bytes.Repeat([]byte("a"), 256))}); err != nil {
		t.Fatal(err)
	}
	var encrypted bytes.Buffer
	if err = backup.CreateStream(ctx, s, "long-synthetic-backup-passphrase", &encrypted, backup.DefaultLimits()); err != nil {
		t.Fatal(err)
	}
	// Record size limit enforced inside store.ImportBackup's emit must not collapse to ErrInvalid.
	p, err := backup.PreviewStream(ctx, bytes.NewReader(encrypted.Bytes()), "long-synthetic-backup-passphrase", backup.Limits{RecordBytes: 64})
	if p != nil {
		p.Close()
	}
	if !errors.Is(err, store.ErrBackupRecordLimit) {
		t.Fatalf("expected store.ErrBackupRecordLimit, got %v", err)
	}
	// Context cancellation must be preserved as context.Canceled.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	p, err = backup.PreviewStream(canceled, bytes.NewReader(encrypted.Bytes()), "long-synthetic-backup-passphrase", backup.DefaultLimits())
	if p != nil {
		p.Close()
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestScheduleStateAndSettingsRejectSymlinks(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "target.json")
	if err := os.WriteFile(outside, []byte(`{"key":"k","complete":"2026-01-01T00:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, backup.ScheduleStateFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.ReadScheduleState(dir); err == nil {
		t.Fatal("symlink schedule state accepted")
	}
	if err := os.Symlink(outside, filepath.Join(dir, ".routeweaver-backup-schedule-settings.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.ReadScheduleSettings(dir); err == nil {
		t.Fatal("symlink schedule settings accepted")
	}
}
