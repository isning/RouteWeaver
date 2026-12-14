package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
)

func managedSingBoxDesired(t *testing.T, generation uint64, bindings []entrypolicy.Binding) Desired {
	t.Helper()
	d := testDesired(t, generation)
	d.AdapterID = ManagedSingBoxID
	d.CoreVersion = ManagedSingBoxVersion
	policy := entrypolicy.Descriptor{
		SchemaVersion:  entrypolicy.SchemaVersion,
		AdapterID:      ManagedSingBoxID,
		RuntimeVersion: ManagedSingBoxVersion,
		CoreVersion:    "1.14.4",
		Bindings:       bindings,
	}
	rawPolicy, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	d.Artifacts = append(d.Artifacts, domain.Artifact{Path: "entry-policy.json", Content: string(rawPolicy)})
	d.Digest, err = ArtifactDigest(d.Artifacts)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestManagedSingBoxCheckerVersionCheckAndReject(t *testing.T) {
	good := fakeCore(t, `if [ "$1" = "version" ]; then echo "RouteWeaver managed-sing-box 1.14.4-rw1 sing-box 1.14.4"; exit 0; fi
[ "$1" = "check" ] && [ "$2" = "--config" ] && [ -f "$3" ] && [ "$4" = "--policy" ] && [ -f "$5" ] || exit 5`)
	checker, err := NewManagedSingBoxChecker(good, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	r := openTest(t, t.TempDir(), checker)
	desired := managedSingBoxDesired(t, 1, []entrypolicy.Binding{{
		SubjectID: "subject-a", AccountID: "user-a", RouteID: "route-a",
		EntryID: "entry-a", InboundTag: "entry-a", CredentialVersion: "cred-a",
		PolicyRevision: "policy-a", CycleID: "cycle-a",
	}})
	st, err := r.Submit(context.Background(), desired)
	if !errors.Is(err, ErrUnsupportedActivation) || !st.NativeChecked || st.Phase != Blocked {
		t.Fatalf("expected validated non-activating checker state, got %+v err=%v", st, err)
	}

	stock := fakeCore(t, `if [ "$1" = "version" ]; then echo "sing-box version 1.14.4"; exit 0; fi
exit 0`)
	badChecker, err := NewManagedSingBoxChecker(stock, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := badChecker.Validate(context.Background(), Staged{Desired: desired, Directory: t.TempDir()}); err == nil {
		t.Fatal("stock sing-box version output was accepted for managed-sing-box checker")
	}
}

func TestManagedSingBoxCapacityAndSpool(t *testing.T) {
	checker, err := NewManagedSingBoxChecker(filepath.Join(t.TempDir(), "missing-managed-sing-box"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	bindings := make([]entrypolicy.Binding, 1000)
	for i := range bindings {
		bindings[i] = entrypolicy.Binding{
			SubjectID: fmt.Sprintf("sub_%043d", i),
			AccountID: "u_" + strings.Repeat("a", 43), RouteID: "public-route_" + strings.Repeat("b", 16), EntryID: "entry-a",
			InboundTag: "entry-a", CredentialVersion: "credential_" + strings.Repeat("c", 16), PolicyRevision: "topology_" + strings.Repeat("d", 16), CycleID: "cycle_" + strings.Repeat("e", 32),
		}
	}
	err = checker.Validate(context.Background(), Staged{
		Desired:   managedSingBoxDesired(t, 1, bindings),
		Directory: t.TempDir(),
	})
	if err == nil || !strings.Contains(err.Error(), "MANAGED_TERMINAL_CAPACITY_EXCEEDED") {
		t.Fatalf("expected MANAGED_TERMINAL_CAPACITY_EXCEEDED before probing binary, got %v", err)
	}

	root := filepath.Join(t.TempDir(), "meter")
	spool, err := OpenMeterSpool(root, Scope{NodeID: "node-sb", InstanceID: "inst-sb", EnrollmentEpoch: "epoch-sb"}, "runtime-sb")
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	snap := func(at time.Time, cumulative uint64) entrypolicy.Snapshot {
		return entrypolicy.Snapshot{
			AdapterID:      ManagedSingBoxID,
			RuntimeVersion: ManagedSingBoxVersion,
			CounterEpoch:   "runtime-sb",
			ObservedAt:     at,
			LedgerMode:     "admission-budget",
			Counters: []entrypolicy.Counter{{
				CounterEpoch: "runtime-sb-entry",
				Binding: entrypolicy.Binding{
					SubjectID: "subject-a", AccountID: "user-a", RouteID: "route-a",
					EntryID: "entry-a", InboundTag: "public", CredentialVersion: "cred-a",
					PolicyRevision: "policy-a", CycleID: "cycle-a",
				},
				MeasurementLayer: entrypolicy.MeasurementLayer,
				UploadBytes:      cumulative,
				CumulativeBytes:  cumulative,
			}},
		}
	}
	now := time.Now().UTC()
	if err := spool.EnqueueManagedSnapshot(snap(now, 10)); err == nil {
		t.Fatal("non-zero initial managed sing-box counter created baseline delta")
	}
	if err := spool.EnqueueManagedSnapshot(snap(now, 0)); err != nil {
		t.Fatal(err)
	}
	if err := spool.EnqueueManagedSnapshot(snap(now.Add(time.Second), 25)); err != nil {
		t.Fatal(err)
	}
	if err := spool.EnqueueManagedSnapshot(snap(now.Add(2*time.Second), 20)); err == nil {
		t.Fatal("regressing managed sing-box counter was accepted")
	}
}

func TestManagedSingBoxHostInstanceRequiresBinaryAndProcess(t *testing.T) {
	assignment := controlprotocol.HostAssignment{
		Instance: domain.CoreInstance{
			ID:        "sb-instance",
			HostID:    "host",
			AdapterID: ManagedSingBoxID,
			Version:   ManagedSingBoxVersion,
		},
		Scope: Scope{NodeID: "host", InstanceID: "sb-instance", EnrollmentEpoch: "epoch-sb"},
		Token: "test-agent-token",
	}
	err := runHostInstance(context.Background(), t.TempDir(), HostServiceOptions{
		AllowProcess: true,
		Transport:    HTTPTransportOptions{BaseURL: "https://127.0.0.1:1", Scope: Scope{NodeID: "host", InstanceID: "host-agent", EnrollmentEpoch: "epoch"}, RequestTimeout: time.Second, MaxAttempts: 1, Backoff: time.Millisecond},
	}, assignment)
	if err == nil || !strings.Contains(err.Error(), "managed sing-box") {
		t.Fatalf("expected managed sing-box binary error when missing, got %v", err)
	}
	err = runHostInstance(context.Background(), t.TempDir(), HostServiceOptions{
		AllowProcess:         false,
		ManagedSingBoxBinary: "/nonexistent/routeweaver-sing-box",
		Transport:            HTTPTransportOptions{BaseURL: "https://127.0.0.1:1", Scope: Scope{NodeID: "host", InstanceID: "host-agent", EnrollmentEpoch: "epoch"}, RequestTimeout: time.Second, MaxAttempts: 1, Backoff: time.Millisecond},
	}, assignment)
	if err == nil || !strings.Contains(err.Error(), "managed sing-box") {
		t.Fatalf("expected managed sing-box process requirement error, got %v", err)
	}
}
