package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"routeweaver/internal/backup"
	"routeweaver/internal/store"
)

func runBackupRestore(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("backup-restore", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	archive := fs.String("archive", "", "encrypted single-file backup")
	db := fs.String("db", "", "fresh target database")
	timeout := fs.Duration("timeout", 10*time.Minute, "verification and restore deadline")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *archive == "" || *db == "" || *timeout <= 0 || *timeout > 10*time.Minute {
		return errors.New("invalid backup-restore options; supply --archive and --db")
	}
	target, err := store.CanonicalDatabasePath(*db)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		return errors.New("restore target must be a new database path")
	}
	key, err := hex.DecodeString(getenv("ROUTEWEAVER_MASTER_KEY"))
	defer clear(key)
	if err != nil || len(key) != 32 {
		return errors.New("ROUTEWEAVER_MASTER_KEY must contain the target database's 32-byte hexadecimal key")
	}
	info, err := os.Lstat(*archive)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("source must be a regular backup file")
	}
	if f, ok := stdin.(*os.File); ok {
		info, err := f.Stat()
		if err != nil || info.Mode()&os.ModeCharDevice != 0 {
			return errors.New("backup password requires a private pipe or file on standard input")
		}
	}
	password, err := readBackupSetPassword(stdin)
	if err != nil {
		return err
	}
	file, err := os.Open(*archive)
	if err != nil {
		return err
	}
	defer file.Close()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	limits := backup.DefaultLimits()
	limits.Duration = *timeout
	prepared, err := backup.PreviewStream(ctx, file, password, limits)
	if err != nil {
		return fmt.Errorf("backup verification failed: %w", err)
	}
	if err := prepared.Restore(ctx, target, key); err != nil {
		defer prepared.Close()
		if errors.Is(err, store.ErrRestorePublicationUncertain) {
			return errors.New("restore publication is uncertain; preserve and inspect the target before retrying")
		}
		return fmt.Errorf("backup restore failed: %w", err)
	}
	if err := prepared.Close(); err != nil {
		return fmt.Errorf("database restored; temporary verification cleanup failed: %w", err)
	}
	_, err = fmt.Fprintln(stdout, "Backup restored to a fresh database for verification.")
	return err
}
