package managedsingbox

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"routeweaver/internal/entrypolicy"
)

func TestJournalBaselineAndQuiescentFinalLifecycle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "journal")
	b := entrypolicy.Binding{
		SubjectID:         "sub_a",
		AccountID:         "acct_a",
		RouteID:           "route_a",
		EntryID:           "entry_a",
		InboundTag:        "entry_a",
		CredentialVersion: "v1",
		PolicyRevision:    "p1",
		CycleID:           "c1",
	}
	snap := entrypolicy.Snapshot{
		LedgerMode:     "admission-budget",
		ObservedAt:     time.Now().UTC(),
		AdapterID:      AdapterID,
		RuntimeVersion: Version,
		CounterEpoch:   "0123456789abcdef0123456789abcdef",
		ActiveFlows:    0,
		Counters:       []entrypolicy.Counter{{CounterEpoch: "0123456789abcdef0123456789abcdef", Binding: b, MeasurementLayer: entrypolicy.MeasurementLayer}},
	}
	j, err := BeginJournal(dir, snap)
	if err != nil {
		t.Fatalf("BeginJournal failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, snap.CounterEpoch+".baseline.json")); err != nil {
		t.Fatalf("missing baseline journal: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "running.json")); err != nil {
		t.Fatalf("missing running marker: %v", err)
	}

	snap.ActiveFlows = 1
	if err := j.Finish(snap); err == nil {
		t.Fatal("expected Finish to reject non-quiescent ActiveFlows")
	}

	// Re-open fresh journal to test clean quiescent finish
	snap.ActiveFlows = 0
	snap2, err := BeginJournal(filepath.Join(t.TempDir(), "journal2"), snap)
	if err != nil {
		t.Fatal(err)
	}
	final := snap
	final.Counters[0].UploadBytes = 42
	final.Counters[0].DownloadBytes = 84
	final.Counters[0].CumulativeBytes = 126
	if err := snap2.Finish(final); err != nil {
		t.Fatalf("Finish failed: %v", err)
	}
}

func TestBeginJournalFailsClosedWhenRunningMarkerExists(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "journal")
	b := entrypolicy.Binding{
		SubjectID:         "sub_a",
		AccountID:         "acct_a",
		RouteID:           "route_a",
		EntryID:           "entry_a",
		InboundTag:        "entry_a",
		CredentialVersion: "v1",
		PolicyRevision:    "p1",
		CycleID:           "c1",
	}
	snap1 := entrypolicy.Snapshot{
		LedgerMode:     "admission-budget",
		ObservedAt:     time.Now().UTC(),
		AdapterID:      AdapterID,
		RuntimeVersion: Version,
		CounterEpoch:   "epoch111111111111111111111111111",
		ActiveFlows:    0,
		Counters:       []entrypolicy.Counter{{CounterEpoch: "epoch111111111111111111111111111", Binding: b, MeasurementLayer: entrypolicy.MeasurementLayer}},
	}
	j1, err := BeginJournal(dir, snap1)
	if err != nil {
		t.Fatalf("first BeginJournal failed: %v", err)
	}
	defer func() { _ = j1.root.Close() }()

	snap2 := snap1
	snap2.CounterEpoch = "epoch222222222222222222222222222"
	snap2.Counters = []entrypolicy.Counter{{CounterEpoch: snap2.CounterEpoch, Binding: b, MeasurementLayer: entrypolicy.MeasurementLayer}}
	if _, err := BeginJournal(dir, snap2); err == nil {
		t.Fatal("expected BeginJournal to fail closed when running.json already exists")
	}
	if _, err := os.Stat(filepath.Join(dir, snap2.CounterEpoch+".baseline.json")); !os.IsNotExist(err) {
		t.Fatalf("failed BeginJournal must not write new baseline, stat err=%v", err)
	}
}

func TestJournalAtomicPublishLeavesNoTempFilesAndPreservesPerms(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "journal")
	b := entrypolicy.Binding{
		SubjectID:         "sub_a",
		AccountID:         "acct_a",
		RouteID:           "route_a",
		EntryID:           "entry_a",
		InboundTag:        "entry_a",
		CredentialVersion: "v1",
		PolicyRevision:    "p1",
		CycleID:           "c1",
	}
	snap := entrypolicy.Snapshot{
		LedgerMode:     "admission-budget",
		ObservedAt:     time.Now().UTC(),
		AdapterID:      AdapterID,
		RuntimeVersion: Version,
		CounterEpoch:   "epochatomic111111111111111111111",
		ActiveFlows:    0,
		Counters:       []entrypolicy.Counter{{CounterEpoch: "epochatomic111111111111111111111", Binding: b, MeasurementLayer: entrypolicy.MeasurementLayer}},
	}
	j, err := BeginJournal(dir, snap)
	if err != nil {
		t.Fatalf("BeginJournal failed: %v", err)
	}
	// Concurrent BeginJournal must fail closed via exclusive Link and clean up its temp file.
	if _, err := BeginJournal(dir, snap); err == nil {
		t.Fatal("expected BeginJournal to fail when running.json exists")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Fatalf("unexpected leftover temp file %q", e.Name())
		}
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm&0077 != 0 {
			t.Fatalf("journal file %q has non-private permissions %o", e.Name(), perm)
		}
	}
	if err := j.Finish(snap); err != nil {
		t.Fatalf("Finish failed: %v", err)
	}
	entries, err = os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Fatalf("unexpected leftover temp file after Finish: %q", e.Name())
		}
	}
}
