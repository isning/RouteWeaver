package store_test

import (
	"bytes"
	"path/filepath"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
	"strings"
	"testing"
	"time"
)

func TestNativeCounterIngestionWithActiveEntitlementAndManualReset(t *testing.T) {
	cases := []struct {
		name       string
		stream     string
		ledgerMode string
	}{
		{name: "sing-box", stream: store.SingBoxNativeCounterStream, ledgerMode: store.SingBoxNativeLedgerMode},
		{name: "xray", stream: store.XrayNativeCounterStream, ledgerMode: store.XrayNativeLedgerMode},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := store.Open(filepath.Join(t.TempDir(), "db"), bytes.Repeat([]byte{41}, 32))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()

			now := time.Now().UTC().Truncate(time.Second)
			anchor := now.Add(-48 * time.Hour)

			if err = s.PutUser(domain.User{ID: "u1", Name: "User 1", Enabled: true, QuotaBytes: 1 << 30}); err != nil {
				t.Fatal(err)
			}
			ent := service.Entitlement{
				UserID:   "u1",
				StartsAt: anchor,
				Cycle:    service.CyclePolicy{Mode: "fixed-days", Days: 30, Anchor: anchor, Timezone: "UTC+8"},
			}
			if err = putEntitlementTest(s, ent); err != nil {
				t.Fatal(err)
			}

			binding := store.MeterBinding{
				LedgerMode:       tc.ledgerMode,
				ID:               "mb-native",
				InstanceID:       "inst1",
				SubjectID:        "sub1",
				UserID:           "u1",
				RouteID:          "r1",
				PolicyRevision:   "rev1",
				CycleID:          "default",
				MeasurementLayer: "entry_payload",
				EffectiveAt:      anchor,
			}
			if err = s.SetMeterBinding(binding); err != nil {
				t.Fatal(err)
			}

			t1 := now.Add(-10 * time.Minute)
			b1 := store.CounterBatch{
				InstanceID:      "inst1",
				EnrollmentEpoch: "enr1",
				StreamEpoch:     tc.stream,
				Digest:          "d1",
				Sequence:        1,
				Samples: []store.CounterSample{{
					LedgerMode:       tc.ledgerMode,
					SampleID:         "s1",
					CounterEpoch:     "ep1",
					SubjectID:        "sub1",
					RouteID:          "r1",
					PolicyRevision:   "rev1",
					CycleID:          "default",
					MeasurementLayer: "entry_payload",
					CumulativeBytes:  1000,
					ObservedAt:       t1,
				}},
			}
			if err = s.AcceptCounterBatch(b1, b1); err != nil {
				t.Fatalf("first native counter batch with active entitlement failed: %v", err)
			}

			t2 := now.Add(-5 * time.Minute)
			b2 := store.CounterBatch{
				InstanceID:      "inst1",
				EnrollmentEpoch: "enr1",
				StreamEpoch:     tc.stream,
				Digest:          "d2",
				Sequence:        2,
				Samples: []store.CounterSample{{
					LedgerMode:       tc.ledgerMode,
					SampleID:         "s2",
					CounterEpoch:     "ep1",
					SubjectID:        "sub1",
					RouteID:          "r1",
					PolicyRevision:   "rev1",
					CycleID:          "default",
					MeasurementLayer: "entry_payload",
					CumulativeBytes:  1600,
					ObservedAt:       t2,
				}},
			}
			if err = s.AcceptCounterBatch(b2, b2); err != nil {
				t.Fatalf("second native counter batch failed: %v", err)
			}

			usage, err := s.Usage("u1", anchor, time.Time{})
			if err != nil || usage.RawBytes != 600 {
				t.Fatalf("expected 600 raw bytes before reset, got %+v %v", usage, err)
			}

			// Trigger a manual reset and verify subsequent native counter batches succeed with a valid cycle ID.
			resetAt := now.Add(-3 * time.Minute)
			if err = s.ManualReset("u1", "operator reset", resetAt); err != nil {
				t.Fatal(err)
			}

			t3 := now.Add(-2 * time.Minute)
			b3 := store.CounterBatch{
				InstanceID:      "inst1",
				EnrollmentEpoch: "enr1",
				StreamEpoch:     tc.stream,
				Digest:          "d3",
				Sequence:        3,
				Samples: []store.CounterSample{{
					LedgerMode:       tc.ledgerMode,
					SampleID:         "s3",
					CounterEpoch:     "ep1",
					SubjectID:        "sub1",
					RouteID:          "r1",
					PolicyRevision:   "rev1",
					CycleID:          "default",
					MeasurementLayer: "entry_payload",
					CumulativeBytes:  2000,
					ObservedAt:       t3,
				}},
			}
			if err = s.AcceptCounterBatch(b3, b3); err != nil {
				t.Fatalf("post-reset baseline batch failed: %v", err)
			}

			t4 := now.Add(-1 * time.Minute)
			b4 := store.CounterBatch{
				InstanceID:      "inst1",
				EnrollmentEpoch: "enr1",
				StreamEpoch:     tc.stream,
				Digest:          "d4",
				Sequence:        4,
				Samples: []store.CounterSample{{
					LedgerMode:       tc.ledgerMode,
					SampleID:         "s4",
					CounterEpoch:     "ep1",
					SubjectID:        "sub1",
					RouteID:          "r1",
					PolicyRevision:   "rev1",
					CycleID:          "default",
					MeasurementLayer: "entry_payload",
					CumulativeBytes:  2450,
					ObservedAt:       t4,
				}},
			}
			if err = s.AcceptCounterBatch(b4, b4); err != nil {
				t.Fatalf("post-reset delta batch failed: %v", err)
			}

			postResetUsage, err := s.Usage("u1", resetAt, time.Time{})
			if err != nil || postResetUsage.RawBytes != 450 {
				t.Fatalf("expected 450 raw bytes after reset, got %+v %v", postResetUsage, err)
			}

			bindings, err := s.List("meter-bindings")
			if err != nil || len(bindings) < 3 {
				t.Fatalf("expected default + entitlement cycle + reset cycle bindings, got %d %v", len(bindings), err)
			}
			for _, raw := range bindings {
				if strings.Contains(string(raw), "T") && strings.Contains(string(raw), `"cycleId":"20`) {
					t.Fatalf("RFC3339 timestamp leaked into cycleId: %s", string(raw))
				}
			}
		})
	}
}
