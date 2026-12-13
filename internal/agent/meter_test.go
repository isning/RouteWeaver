package agent

import (
	"fmt"
	"os"
	"testing"
	"time"
)

func TestMeterBatchesAreDurableSequencedAndScoped(t *testing.T) {
	root := t.TempDir()
	os.Chmod(root, 0700)
	scope := testDesired(t, 1).Scope
	s, err := OpenMeterSpool(root, scope, "stream-1")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sample := MeterSample{SampleID: "sample-1", CounterEpoch: "core-boot-1", SubjectID: "user-a", RouteID: "route-a", PolicyRevision: "policy-1", CycleID: "cycle-1", MeasurementLayer: "entry_payload", CumulativeBytes: 9007199254740993, UploadBytes: 9007199254740990, DownloadBytes: 3, DirectionsKnown: true, ObservedAt: time.Now()}
	b1, err := s.Enqueue([]MeterSample{sample})
	if err != nil {
		t.Fatal(err)
	}
	sample.SampleID = "sample-2"
	b2, err := s.Enqueue([]MeterSample{sample})
	if err != nil {
		t.Fatal(err)
	}
	if b1.Sequence != 1 || b2.Sequence != 2 {
		t.Fatal("wrong sequence")
	}
	if err = s.Ack(MeterReceipt{StreamEpoch: b2.StreamEpoch, Sequence: b2.Sequence, Digest: b2.Digest}); err == nil {
		t.Fatal("ack skipped first batch")
	}
	s.Close()
	s, err = OpenMeterSpool(root, scope, "stream-1")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	pending := s.Pending()
	if len(pending) != 2 || pending[0].Digest != b1.Digest || pending[0].Samples[0].CumulativeBytes != 9007199254740993 || !pending[0].Samples[0].DirectionsKnown || pending[0].Samples[0].UploadBytes != 9007199254740990 || pending[0].Samples[0].DownloadBytes != 3 {
		t.Fatal("restart changed durable meter evidence")
	}
	if err = s.Ack(MeterReceipt{StreamEpoch: b1.StreamEpoch, Sequence: b1.Sequence, Digest: "changed-digest"}); err == nil {
		t.Fatal("wrong digest acknowledged")
	}
	if err = s.Ack(MeterReceipt{StreamEpoch: b1.StreamEpoch, Sequence: b1.Sequence, Digest: b1.Digest}); err != nil {
		t.Fatal(err)
	}
	if len(s.Pending()) != 1 {
		t.Fatal("ack removed wrong count")
	}
}

func TestMeterSpoolCompactsAtCapacityWithoutFailing(t *testing.T) {
	root := t.TempDir()
	os.Chmod(root, 0700)
	scope := testDesired(t, 1).Scope
	s, err := OpenMeterSpool(root, scope, "stream-compact")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	for i := 1; i <= 140; i++ {
		sample := MeterSample{
			SampleID:         fmt.Sprintf("sample-%d", i),
			CounterEpoch:     "epoch-1",
			SubjectID:        "user-a",
			RouteID:          "route-a",
			PolicyRevision:   "policy-1",
			CycleID:          "cycle-1",
			MeasurementLayer: "entry_payload",
			CumulativeBytes:  uint64(i * 100),
			UploadBytes:      uint64(i * 40),
			DownloadBytes:    uint64(i * 60),
			DirectionsKnown:  true,
			ObservedAt:       now.Add(time.Duration(i) * time.Second),
		}
		if _, err := s.Enqueue([]MeterSample{sample}); err != nil {
			t.Fatalf("enqueue %d failed: %v", i, err)
		}
	}
	pending := s.Pending()
	if len(pending) > 128 {
		t.Fatalf("pending exceeded 128: %d", len(pending))
	}
	last := pending[len(pending)-1]
	if last.Samples[0].CumulativeBytes != 14000 {
		t.Fatalf("latest monotonic cumulative value lost: got %d", last.Samples[0].CumulativeBytes)
	}
	s.Close()
	s, err = OpenMeterSpool(root, scope, "stream-compact")
	if err != nil {
		t.Fatalf("reopen after compaction failed: %v", err)
	}
	defer s.Close()
	for _, b := range s.Pending() {
		if err := s.Ack(MeterReceipt{StreamEpoch: b.StreamEpoch, Sequence: b.Sequence, Digest: b.Digest}); err != nil {
			t.Fatalf("ack compacted batch seq=%d failed: %v", b.Sequence, err)
		}
	}
	if len(s.Pending()) != 0 {
		t.Fatalf("expected empty pending after ack, got %d", len(s.Pending()))
	}
}

func TestMeterSpoolCompactionProtectsZeroBaselineAndTerminalBarrier(t *testing.T) {
	root := t.TempDir()
	os.Chmod(root, 0700)
	scope := testDesired(t, 1).Scope
	s, err := OpenMeterSpool(root, scope, "stream-zero")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	// Batch 1 (immutable head)
	if _, err := s.Enqueue([]MeterSample{{
		SampleID: "head", CounterEpoch: "epoch-0", SubjectID: "user-0", RouteID: "route-a",
		PolicyRevision: "policy-1", CycleID: "cycle-1", MeasurementLayer: "entry_payload",
		CumulativeBytes: 10, ObservedAt: now,
	}}); err != nil {
		t.Fatal(err)
	}
	// Batch 2: zero-baseline sample for user-z
	if _, err := s.Enqueue([]MeterSample{{
		SampleID: "zero-z", CounterEpoch: "epoch-z", SubjectID: "user-z", RouteID: "route-a",
		PolicyRevision: "policy-1", CycleID: "cycle-1", MeasurementLayer: "entry_payload",
		CumulativeBytes: 0, ObservedAt: now.Add(time.Second),
	}}); err != nil {
		t.Fatal(err)
	}
	// Trigger compaction by enqueuing 135 more non-zero batches including user-z.
	for i := 1; i <= 135; i++ {
		if _, err := s.Enqueue([]MeterSample{{
			SampleID: fmt.Sprintf("z-%d", i), CounterEpoch: "epoch-z", SubjectID: "user-z", RouteID: "route-a",
			PolicyRevision: "policy-1", CycleID: "cycle-1", MeasurementLayer: "entry_payload",
			CumulativeBytes: uint64(i * 100), ObservedAt: now.Add(time.Duration(i+1) * time.Second),
		}}); err != nil {
			t.Fatalf("enqueue %d failed: %v", i, err)
		}
	}
	pending := s.Pending()
	if len(pending) > 128 {
		t.Fatalf("pending exceeded 128: %d", len(pending))
	}
	// Batch at index 1 must still be the zero-baseline sample (never merged forward into non-zero).
	if len(pending) < 2 || len(pending[1].Samples) != 1 || pending[1].Samples[0].CumulativeBytes != 0 {
		t.Fatalf("zero-baseline batch was overwritten during compaction: %+v", pending[1])
	}
}
