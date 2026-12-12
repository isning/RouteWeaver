package main

import (
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"routeweaver/internal/backup"
)

func TestBackupScheduleRetriesOldIntervalBeforeRunningNext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := time.Date(2026, 11, 19, 8, 0, 0, 0, time.UTC)
	clock := first.Add(time.Minute)
	ticks := make(chan time.Time, 4)
	var attempts []time.Time
	var results []string
	err := runBackupScheduleLoop(ctx, time.Hour, func() time.Time { return clock }, ticks, io.Discard,
		backupScheduleState{}, func(state backupScheduleState) error {
			if state.LastAttempt != nil {
				results = append(results, state.LastAttempt.Outcome)
				if state.LastAttempt.Outcome == "failed" {
					clock = clock.Add(backupRetryBackoff(1))
				}
			}
			return nil
		}, defaultScheduleSettings, func(slot time.Time) error {
			attempts = append(attempts, slot)
			switch len(attempts) {
			case 1:
				clock = clock.Add(time.Hour)
				ticks <- clock
				return errors.New("storage unavailable")
			case 2:
				ticks <- clock
			default:
				cancel()
			}
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	want := []time.Time{first, first, first.Add(time.Hour)}
	if !reflect.DeepEqual(attempts, want) {
		t.Fatalf("attempted intervals %v, want %v", attempts, want)
	}
	if !reflect.DeepEqual(results, []string{"failed", "delivered", "delivered", "delivered"}) {
		t.Fatalf("unexpected persisted outcomes: %v", results)
	}
}

func TestScheduledBackupPathsAreStableAcrossRestarts(t *testing.T) {
	prefix, err := url.Parse("https://backup.example.test/archives/current/")
	if err != nil {
		t.Fatal(err)
	}
	slot := time.Date(2026, 11, 19, 8, 0, 0, 0, time.UTC)
	local, remote := scheduledBackupPaths("backups", prefix, slot)
	if local != filepath.Join("backups", "routeweaver-20261119T080000Z.age") ||
		remote != "https://backup.example.test/archives/current/routeweaver-20261119T080000Z.age" {
		t.Fatalf("unexpected scheduled paths %s %s", local, remote)
	}
}

func TestBackupScheduleRestartsWithPendingInterval(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, backup.ScheduleStateFile)
	first := time.Date(2026, 11, 19, 8, 0, 0, 0, time.UTC)
	save := func(state backupScheduleState) error { return backup.WriteScheduleState(dir, state) }
	ctx, stop := context.WithCancel(context.Background())
	err := runBackupScheduleLoop(ctx, time.Hour, func() time.Time { return first }, nil, io.Discard,
		backupScheduleState{Key: "fixture"}, save, defaultScheduleSettings, func(slot time.Time) error {
			stop()
			return context.Canceled
		})
	if err != nil {
		t.Fatal(err)
	}
	state, err := loadBackupScheduleState(dir, "fixture")
	if err != nil || !state.Pending.Equal(first) {
		t.Fatalf("interrupted interval was not saved: %+v, %v", state, err)
	}
	ctx, stop = context.WithCancel(context.Background())
	err = runBackupScheduleLoop(ctx, time.Hour, func() time.Time { return first.Add(2 * time.Hour) }, nil, io.Discard,
		state, save, defaultScheduleSettings, func(slot time.Time) error {
			if !slot.Equal(first) {
				t.Errorf("restart selected %v, want %v", slot, first)
			}
			stop()
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	state, err = loadBackupScheduleState(dir, "fixture")
	if err != nil || !state.Pending.IsZero() || !state.Complete.Equal(first) {
		t.Fatalf("completion was not saved: %+v, %v", state, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("state is not private: %v", err)
	}
	if _, err := loadBackupScheduleState(dir, "another-schedule"); err == nil {
		t.Fatal("state was accepted for a different destination")
	}
}

func defaultScheduleSettings() (backup.ScheduleSettings, error) {
	return backup.ScheduleSettings{}, nil
}

func TestBackupScheduleReadsPauseAndIntervalBeforeEachCycle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	now := time.Date(2026, 11, 19, 8, 44, 0, 0, time.UTC)
	ticks := make(chan time.Time, 1)
	reads := 0
	runs := 0
	err := runBackupScheduleLoop(ctx, time.Hour, func() time.Time { return now }, ticks, io.Discard,
		backupScheduleState{}, func(backupScheduleState) error { return nil }, func() (backup.ScheduleSettings, error) {
			reads++
			if reads == 1 {
				ticks <- now
				return backup.ScheduleSettings{Paused: true}, nil
			}
			return backup.ScheduleSettings{IntervalMinutes: 15}, nil
		}, func(slot time.Time) error {
			runs++
			if !slot.Equal(now.Truncate(15*time.Minute)) || reads != 2 {
				t.Errorf("unexpected scheduling after resume: slot %v, reads %d", slot, reads)
			}
			cancel()
			return nil
		})
	if err != nil || runs != 1 {
		t.Fatalf("scheduler ran %d times: %v", runs, err)
	}
}

func TestBackupSchedulePrunesOldLocalArchives(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 11, 19, 1, 0, 0, 0, time.UTC)
	for i := 0; i < 7; i++ {
		name := "routeweaver-" + base.Add(time.Duration(i)*time.Hour).Format("20060102T150405Z") + ".age"
		if err := os.WriteFile(filepath.Join(dir, name), []byte("archive"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	keepOther := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(keepOther, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := pruneLocalBackupArchives(dir, 5); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var remaining []string
	for _, e := range entries {
		remaining = append(remaining, e.Name())
	}
	want := []string{
		"notes.txt",
		"routeweaver-20261119T030000Z.age",
		"routeweaver-20261119T040000Z.age",
		"routeweaver-20261119T050000Z.age",
		"routeweaver-20261119T060000Z.age",
		"routeweaver-20261119T070000Z.age",
	}
	if !reflect.DeepEqual(remaining, want) {
		t.Fatalf("remaining files %v, want %v", remaining, want)
	}
}

func TestBackupScheduleExponentialBackoffOnFailure(t *testing.T) {
	ctx, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	clock := time.Date(2026, 11, 19, 8, 0, 0, 0, time.UTC)
	var attemptTimes []time.Time
	ticks := make(chan time.Time, 10)
	for i := 0; i < 7; i++ {
		ticks <- clock.Add(time.Duration(i+1) * time.Minute)
	}
	step := 0
	err := runBackupScheduleLoop(ctx, time.Hour, func() time.Time { return clock }, ticks, io.Discard,
		backupScheduleState{}, func(backupScheduleState) error { return nil }, func() (backup.ScheduleSettings, error) {
			if step > 0 {
				clock = clock.Add(time.Minute)
			}
			step++
			if step > 7 {
				cancel2()
			}
			return backup.ScheduleSettings{}, nil
		}, func(slot time.Time) error {
			attemptTimes = append(attemptTimes, clock)
			return errors.New("temporary remote failure")
		})
	if err != nil {
		t.Fatal(err)
	}
	// Attempts at T+0m (fail #1 -> backoff 2m), T+2m (fail #2 -> backoff 4m), T+6m (fail #3 -> backoff 8m).
	base := time.Date(2026, 11, 19, 8, 0, 0, 0, time.UTC)
	want := []time.Time{base, base.Add(2 * time.Minute), base.Add(6 * time.Minute)}
	if !reflect.DeepEqual(attemptTimes, want) {
		t.Fatalf("retry attempt times %v, want %v", attemptTimes, want)
	}
}

func TestBackupScheduleRetryBackoffMeasuredFromCompletionTime(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	base := time.Date(2026, 11, 19, 8, 0, 0, 0, time.UTC)
	clock := base
	ticks := make(chan time.Time, 8)
	for i := 0; i < 4; i++ {
		ticks <- base
	}
	var attemptTimes []time.Time
	var lastFinished time.Time
	step := 0
	err := runBackupScheduleLoop(ctx, time.Hour, func() time.Time { return clock }, ticks, io.Discard,
		backupScheduleState{}, func(state backupScheduleState) error {
			if state.LastAttempt != nil {
				lastFinished = state.LastAttempt.FinishedAt
			}
			return nil
		}, func() (backup.ScheduleSettings, error) {
			if step > 0 {
				clock = clock.Add(time.Minute)
			}
			step++
			if step > 4 {
				cancel()
			}
			return backup.ScheduleSettings{}, nil
		}, func(slot time.Time) error {
			attemptTimes = append(attemptTimes, clock)
			if len(attemptTimes) == 1 {
				// Simulate a 5-minute run before failing.
				clock = clock.Add(5 * time.Minute)
				return errors.New("slow remote timeout")
			}
			cancel()
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	// Attempt 1 starts at T+0m and finishes at T+5m. Backoff (2m) must anchor to T+5m,
	// so T+6m is skipped and attempt 2 runs at T+7m.
	want := []time.Time{base, base.Add(7 * time.Minute)}
	if !reflect.DeepEqual(attemptTimes, want) {
		t.Fatalf("retry attempt times %v, want %v", attemptTimes, want)
	}
	if !lastFinished.Equal(base.Add(7 * time.Minute)) {
		t.Fatalf("last finishedAt = %v, want %v", lastFinished, base.Add(7*time.Minute))
	}
}
