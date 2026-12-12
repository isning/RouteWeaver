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
