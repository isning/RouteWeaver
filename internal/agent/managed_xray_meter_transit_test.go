package agent

import (
	"path/filepath"
	"routeweaver/internal/entrypolicy"
	"testing"
	"time"
)

func TestManagedMeterSkipsTransitRelayCountersWithoutDroppingEntryCounters(t *testing.T) {
	spool, err := OpenMeterSpool(filepath.Join(t.TempDir(), "spool"), Scope{NodeID: "node", InstanceID: "core", EnrollmentEpoch: "enroll"}, "meter-transit")
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	now := time.Now().UTC()

	// Transit-only snapshot skips cleanly and creates no pending batch.
	transitOnly := entrypolicy.Snapshot{
		AdapterID:      ManagedXrayID,
		RuntimeVersion: ManagedXrayVersion,
		CounterEpoch:   "epoch-1",
		ObservedAt:     now,
		LedgerMode:     "admission-budget",
		Counters: []entrypolicy.Counter{{
			CounterEpoch: "epoch-1-transit",
			Binding: entrypolicy.Binding{
				SubjectID:         "sub-1",
				AccountID:         "acct-1",
				RouteID:           "route-1",
				EntryID:           "exit-1",
				InboundTag:        "exit-1",
				CredentialVersion: "v1",
				PolicyRevision:    "rev-1",
				CycleID:           "cycle-1",
				TransitRelay:      true,
			},
			MeasurementLayer: entrypolicy.MeasurementLayer,
			UploadBytes:      1024,
			CumulativeBytes:  1024,
		}},
	}
	if err := spool.EnqueueManagedSnapshot(transitOnly); err != nil {
		t.Fatalf("transit-only snapshot returned error: %v", err)
	}
	if len(spool.Pending()) != 0 {
		t.Fatalf("expected 0 pending batches for transit-only snapshot, got %d", len(spool.Pending()))
	}

	// Malformed transit counter still fails structural validation.
	malformed := transitOnly
	malformed.Counters = append([]entrypolicy.Counter(nil), transitOnly.Counters...)
	malformed.Counters[0].CumulativeBytes = 999
	if err := spool.EnqueueManagedSnapshot(malformed); err == nil {
		t.Fatal("malformed transit counter accepted")
	}

	// Mixed snapshot enqueues only the entry counter and skips the transit counter.
	mixed := transitOnly
	mixed.Counters = append(append([]entrypolicy.Counter(nil), transitOnly.Counters...), entrypolicy.Counter{
		CounterEpoch: "epoch-1-entry",
		Binding: entrypolicy.Binding{
			SubjectID:         "sub-1",
			AccountID:         "acct-1",
			RouteID:           "route-1",
			EntryID:           "entry-1",
			InboundTag:        "entry-1",
			CredentialVersion: "v1",
			PolicyRevision:    "rev-1",
			CycleID:           "cycle-1",
			TransitRelay:      false,
		},
		MeasurementLayer: entrypolicy.MeasurementLayer,
	})
	if err := spool.EnqueueManagedSnapshot(mixed); err != nil {
		t.Fatalf("mixed baseline snapshot failed: %v", err)
	}
	mixed.ObservedAt = now.Add(time.Second)
	mixed.Counters[1].UploadBytes = 500
	mixed.Counters[1].CumulativeBytes = 500
	if err := spool.EnqueueManagedSnapshot(mixed); err != nil {
		t.Fatalf("mixed delta snapshot failed: %v", err)
	}
	pending := spool.Pending()
	if len(pending) != 2 || len(pending[0].Samples) != 1 || len(pending[1].Samples) != 1 {
		t.Fatalf("unexpected pending batches: %+v", pending)
	}
	if pending[1].Samples[0].SubjectID != "sub-1" || pending[1].Samples[0].CumulativeBytes != 500 {
		t.Fatalf("unexpected sample in mixed batch: %+v", pending[1].Samples[0])
	}
}

func TestManagedMeterAllowsEqualTimestampIncreaseAndRejectsBackwardClock(t *testing.T) {
	spool, err := OpenMeterSpool(filepath.Join(t.TempDir(), "spool"), Scope{NodeID: "node", InstanceID: "core", EnrollmentEpoch: "enroll"}, "meter-clock")
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()

	ts := time.Now().UTC().Truncate(time.Second)
	mkSnap := func(at time.Time, up uint64) entrypolicy.Snapshot {
		return entrypolicy.Snapshot{
			AdapterID:      ManagedXrayID,
			RuntimeVersion: ManagedXrayVersion,
			CounterEpoch:   "epoch-1",
			ObservedAt:     at,
			LedgerMode:     "admission-budget",
			Counters: []entrypolicy.Counter{{
				CounterEpoch: "epoch-1",
				Binding: entrypolicy.Binding{
					SubjectID:         "sub-1",
					AccountID:         "acct-1",
					RouteID:           "route-1",
					EntryID:           "entry-1",
					InboundTag:        "entry-1",
					CredentialVersion: "v1",
					PolicyRevision:    "rev-1",
					CycleID:           "cycle-1",
				},
				MeasurementLayer: entrypolicy.MeasurementLayer,
				UploadBytes:      up,
				CumulativeBytes:  up,
			}},
		}
	}

	if err := spool.EnqueueManagedSnapshot(mkSnap(ts, 0)); err != nil {
		t.Fatalf("baseline failed: %v", err)
	}
	// Equal timestamp with strictly higher cumulative bytes must be accepted.
	if err := spool.EnqueueManagedSnapshot(mkSnap(ts, 256)); err != nil {
		t.Fatalf("equal-timestamp counter increase rejected: %v", err)
	}
	// Backward timestamp with higher cumulative bytes must still be rejected.
	if err := spool.EnqueueManagedSnapshot(mkSnap(ts.Add(-time.Second), 512)); err == nil {
		t.Fatal("backward-timestamp counter increase accepted")
	}
	pending := spool.Pending()
	if len(pending) != 2 || pending[1].Samples[0].CumulativeBytes != 256 {
		t.Fatalf("unexpected pending samples: %+v", pending)
	}
}
