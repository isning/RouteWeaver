package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"routeweaver/internal/backup"
	"routeweaver/internal/store"
)

func runBackupSchedule(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("backup-schedule", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	control := fs.String("control-plane", "http://127.0.0.1:8080", "control plane origin")
	dir := fs.String("archive-dir", "", "existing directory for encrypted archives")
	destination := fs.String("destination", "", "remote backup directory URL")
	interval := fs.Duration("interval", 24*time.Hour, "backup interval")
	timeout := fs.Duration("timeout", 10*time.Minute, "deadline for each export and delivery")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *dir == "" || *interval < time.Minute ||
		*interval > 31*24*time.Hour || *interval%time.Minute != 0 || *timeout <= 0 || *timeout > 10*time.Minute {
		return errors.New("invalid backup-schedule options; supply --archive-dir and --destination with an interval of 1m to 744h")
	}
	info, err := os.Stat(*dir)
	if err != nil || !info.IsDir() {
		return errors.New("archive directory must exist")
	}
	prefix, err := parseBackupObjectURL(*destination)
	if err != nil {
		return err
	}
	if f, ok := stdin.(*os.File); ok {
		info, err := f.Stat()
		if err != nil || info.Mode()&os.ModeCharDevice != 0 {
			return errors.New("backup password requires private standard input")
		}
	}
	password, err := io.ReadAll(io.LimitReader(stdin, 1027))
	if err != nil {
		return errors.New("cannot read backup password")
	}
	defer clear(password)
	if _, err := readBackupSetPassword(bytes.NewReader(password)); err != nil {
		return err
	}
	unlock, err := store.AcquireDatabaseProcessLock(filepath.Join(*dir, ".routeweaver-backup-schedule.lock"))
	if err != nil {
		return errors.New("cannot lock the backup schedule directory; check for another running schedule")
	}
	defer unlock()
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(*control+"\x00"+prefix.String())))
	state, err := loadBackupScheduleState(*dir, key)
	if err != nil {
		return err
	}
	ticks := time.NewTicker(time.Minute)
	defer ticks.Stop()
	return runBackupScheduleLoop(ctx, *interval, time.Now, ticks.C, stdout, state, func(next backupScheduleState) error {
		return backup.WriteScheduleState(*dir, next)
	}, func() (backup.ScheduleSettings, error) {
		return backup.ReadScheduleSettings(*dir)
	}, func(slot time.Time) error {
		archive, object := scheduledBackupPaths(*dir, prefix, slot)
		if err := runBackupJob(ctx, []string{"--control-plane", *control, "--archive", archive, "--destination", object, "--timeout", timeout.String()},
			bytes.NewReader(password), getenv); err != nil {
			return err
		}
		if err := pruneLocalBackupArchives(*dir, defaultLocalBackupRetention); err != nil {
			fmt.Fprintf(stdout, "Warning: could not prune old local backup archives: %v\n", err)
		}
		return nil
	})
}

type backupScheduleState = backup.ScheduleState

func loadBackupScheduleState(dir, key string) (backupScheduleState, error) {
	state, err := backup.ReadScheduleState(dir)
	if errors.Is(err, os.ErrNotExist) {
		return backupScheduleState{Key: key}, nil
	}
	if err != nil {
		return state, err
	}
	if state.Key != key {
		return state, errors.New("archive directory already belongs to another schedule")
	}
	return state, nil
}

const (
	defaultLocalBackupRetention = 5
	baseBackupRetryBackoff      = 2 * time.Minute
	maxBackupRetryBackoff       = time.Hour
)

func backupRetryBackoff(failures int) time.Duration {
	if failures <= 0 {
		return 0
	}
	backoff := baseBackupRetryBackoff
	for i := 1; i < failures; i++ {
		if backoff >= maxBackupRetryBackoff/2 {
			return maxBackupRetryBackoff
		}
		backoff *= 2
	}
	if backoff > maxBackupRetryBackoff {
		return maxBackupRetryBackoff
	}
	return backoff
}

func pruneLocalBackupArchives(dir string, keep int) error {
	if keep <= 0 {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var archives []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, "routeweaver-") || !strings.HasSuffix(name, ".age") {
			continue
		}
		stamp := strings.TrimSuffix(strings.TrimPrefix(name, "routeweaver-"), ".age")
		if _, err := time.Parse("20060102T150405Z", stamp); err != nil {
			continue
		}
		archives = append(archives, name)
	}
	if len(archives) <= keep {
		return nil
	}
	sort.Slice(archives, func(i, j int) bool { return archives[i] > archives[j] })
	var errs []error
	for _, name := range archives[keep:] {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func runBackupScheduleLoop(ctx context.Context, interval time.Duration, now func() time.Time, ticks <-chan time.Time, stdout io.Writer,
	state backupScheduleState, save func(backupScheduleState) error, settings func() (backup.ScheduleSettings, error), run func(time.Time) error) error {
	var consecutiveFailures int
	var retryAfter time.Time
	for ctx.Err() == nil {
		config, err := settings()
		if err != nil {
			return fmt.Errorf("read backup schedule settings: %w", err)
		}
		effectiveInterval := interval
		if config.IntervalMinutes != 0 {
			effectiveInterval = time.Duration(config.IntervalMinutes) * time.Minute
		}
		if !config.Paused && state.Pending.IsZero() {
			slot := now().UTC().Truncate(effectiveInterval)
			if slot.After(state.Complete) {
				state.Pending = slot
				if err := save(state); err != nil {
					return fmt.Errorf("save pending backup interval: %w", err)
				}
			}
		}
		if !config.Paused && !state.Pending.IsZero() && (retryAfter.IsZero() || !now().UTC().Before(retryAfter)) {
			attemptStarted := now().UTC()
			err := run(state.Pending)
			if err == nil || ctx.Err() == nil {
				outcome := "failed"
				slot := state.Pending
				if err == nil {
					outcome = "delivered"
					state.Complete, state.Pending = slot, time.Time{}
					consecutiveFailures = 0
					retryAfter = time.Time{}
				} else {
					consecutiveFailures++
					retryAfter = attemptStarted.Add(backupRetryBackoff(consecutiveFailures))
				}
				state.LastAttempt = &backup.ScheduleAttempt{FinishedAt: now().UTC(), Outcome: outcome}
				if saveErr := save(state); saveErr != nil {
					return fmt.Errorf("save backup attempt: %w", saveErr)
				}
				if err != nil {
					fmt.Fprintf(stdout, "Backup interval %s incomplete: %v\n", slot.Format(time.RFC3339), err)
				} else {
					fmt.Fprintf(stdout, "Backup interval %s delivered and verified.\n", slot.Format(time.RFC3339))
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-ticks:
		}
	}
	return nil
}

func scheduledBackupPaths(dir string, prefix *url.URL, slot time.Time) (string, string) {
	name := "routeweaver-" + slot.UTC().Format("20060102T150405Z") + ".age"
	object := *prefix
	object.Path = path.Join(prefix.Path, name)
	object.RawPath = ""
	return filepath.Join(dir, name), object.String()
}
