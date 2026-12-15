package managedsingbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/diagnostics"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
)

func hex64(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:])
}

func TestManagedDiagnosticsExecutesViaConnectorAndHonorsCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	cfg := map[string]any{
		"inbounds": []any{
			map[string]any{
				"type":        "socks",
				"tag":         "entry-1",
				"listen":      "127.0.0.1",
				"listen_port": 0,
				"users":       []any{map[string]any{"username": "sub_alice", "password": "pw"}},
			},
		},
		"outbounds": []any{
			map[string]any{"type": "direct", "tag": "conn-direct"},
		},
		"route": map[string]any{
			"final": "conn-direct",
			"rules": []any{
				map[string]any{"inbound": []string{"entry-1"}, "auth_user": []string{"sub_alice"}, "action": "route", "outbound": "conn-direct"},
			},
		},
	}
	raw, _ := json.Marshal(cfg)
	desc := baseDescriptor()
	desc.DestinationPolicy = entrypolicy.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}

	r, err := New(raw, desc, &testAdmission{}, Options{
		DiagnosticLoopbackTargets: map[string]string{"target-1": srv.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	scope := domain.InstanceScope{NodeID: "node-1", InstanceID: "core-1", EnrollmentEpoch: "epoch-1"}
	req := diagnostics.Request{
		PathMode:         "managed_route",
		PublishedRouteID: "route_a",
		ID:               "job-1",
		TargetID:         "target-1",
		InstanceID:       "core-1",
		Kind:             "connectivity",
		MaxBytes:         0,
		TimeoutSeconds:   5,
	}
	target := diagnostics.Target{ID: "target-1", Name: "loopback", NodeID: "node-1", URL: srv.URL, Methods: []string{"connectivity"}}
	job, err := diagnostics.NewJob(req, target, scope, "admin", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	job.Status = "running"
	job.AttemptID = "att-1"
	job.ManagedPath = &diagnostics.ManagedPath{
		RouteID:         "route_a",
		DeploymentID:    "dep-1",
		Fingerprint:     hex64("fp"),
		EntryEndpointID: "entry-1",
		ExitEndpointID:  "entry-1",
		ConnectorID:     "conn-direct",
		Hops: []diagnostics.PathHop{{
			EndpointID: "entry-1",
			Identity: domain.DeploymentIdentity{
				NodeID:          "node-1",
				InstanceID:      "core-1",
				EnrollmentEpoch: "epoch-1",
				RevisionID:      "rev-1",
				Generation:      1,
				Digest:          hex64("dep"),
			},
		}},
	}

	res, err := r.RunDiagnostic(context.Background(), job)
	if err != nil {
		t.Fatalf("RunDiagnostic failed: %v", err)
	}
	if res.Status != "succeeded" {
		t.Fatalf("expected diagnostic succeeded, got %#v", res)
	}

	// Unknown route must fail before dialing with ErrNotStarted
	badJob := job
	badPath := *job.ManagedPath
	badPath.RouteID = "missing_route"
	badJob.ManagedPath = &badPath
	badJob.PublishedRouteID = "missing_route"
	if _, err := r.RunDiagnostic(context.Background(), badJob); !errors.Is(err, diagnostics.ErrNotStarted) {
		t.Fatalf("expected ErrNotStarted for unknown route, got %v", err)
	}

	// Cancellation of an active request works cleanly
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer slowSrv.Close()
	r2, err := New(raw, desc, &testAdmission{}, Options{
		DiagnosticLoopbackTargets: map[string]string{"slow": slowSrv.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r2.Start(); err != nil {
		t.Fatal(err)
	}
	defer r2.Close()

	slowReq := req
	slowReq.ID = "job-slow"
	slowReq.TargetID = "slow"
	slowTarget := diagnostics.Target{ID: "slow", Name: "slow", NodeID: "node-1", URL: slowSrv.URL, Methods: []string{"connectivity"}}
	slowJob, err := diagnostics.NewJob(slowReq, slowTarget, scope, "admin", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	slowJob.Status = "running"
	slowJob.AttemptID = "att-cancel"
	slowJob.ManagedPath = job.ManagedPath

	done := make(chan diagnostics.Result, 1)
	go func() {
		out, _ := r2.RunDiagnostic(context.Background(), slowJob)
		done <- out
	}()
	time.Sleep(80 * time.Millisecond)
	_ = r2.CancelDiagnostic(slowJob.ID, slowJob.AttemptID)
	out := <-done
	if out.Status == "succeeded" || !strings.Contains("cancelled,failed,unknown", out.Status) {
		t.Fatalf("unexpected post-cancel status: %#v", out)
	}
}

func TestManagedDiagnosticsRejectsDuplicateAndCancelsOnClose(t *testing.T) {
	started := make(chan struct{}, 1)
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer slowSrv.Close()

	cfg := map[string]any{
		"inbounds": []any{
			map[string]any{
				"type": "socks", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 0,
				"users": []any{map[string]any{"username": "sub_alice", "password": "pw"}},
			},
		},
		"outbounds": []any{map[string]any{"type": "direct", "tag": "conn-direct"}},
		"route": map[string]any{
			"final": "conn-direct",
			"rules": []any{map[string]any{"inbound": []string{"entry-1"}, "auth_user": []string{"sub_alice"}, "action": "route", "outbound": "conn-direct"}},
		},
	}
	raw, _ := json.Marshal(cfg)
	desc := baseDescriptor()
	desc.DestinationPolicy = entrypolicy.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}

	r, err := New(raw, desc, &testAdmission{}, Options{
		DiagnosticLoopbackTargets: map[string]string{"slow": slowSrv.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}

	scope := domain.InstanceScope{NodeID: "node-1", InstanceID: "core-1", EnrollmentEpoch: "epoch-1"}
	req := diagnostics.Request{
		PathMode: "managed_route", PublishedRouteID: "route_a", ID: "job-dup",
		TargetID: "slow", InstanceID: "core-1", Kind: "connectivity", TimeoutSeconds: 5,
	}
	target := diagnostics.Target{ID: "slow", Name: "slow", NodeID: "node-1", URL: slowSrv.URL, Methods: []string{"connectivity"}}
	job, err := diagnostics.NewJob(req, target, scope, "admin", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	job.Status = "running"
	job.AttemptID = "att-dup"
	job.ManagedPath = &diagnostics.ManagedPath{
		RouteID: "route_a", DeploymentID: "dep-1", Fingerprint: hex64("fp"),
		EntryEndpointID: "entry-1", ExitEndpointID: "entry-1", ConnectorID: "conn-direct",
		Hops: []diagnostics.PathHop{{
			EndpointID: "entry-1",
			Identity: domain.DeploymentIdentity{
				NodeID: "node-1", InstanceID: "core-1", EnrollmentEpoch: "epoch-1",
				RevisionID: "rev-1", Generation: 1, Digest: hex64("dep"),
			},
		}},
	}

	done := make(chan diagnostics.Result, 1)
	go func() {
		out, _ := r.RunDiagnostic(context.Background(), job)
		done <- out
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("diagnostic request did not reach target")
	}

	// Duplicate key must be rejected.
	if _, err := r.RunDiagnostic(context.Background(), job); err == nil {
		t.Fatal("expected duplicate diagnostic attempt to be rejected")
	}

	// Close must cancel active diagnostic and wait for it.
	if err := r.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	out := <-done
	if out.Status == "succeeded" {
		t.Fatalf("expected canceled diagnostic on Close, got %#v", out)
	}
	if _, err := r.RunDiagnostic(context.Background(), job); !errors.Is(err, diagnostics.ErrNotStarted) {
		t.Fatalf("expected ErrNotStarted after Close, got %v", err)
	}
}

func TestManagedDiagnosticsFailsClosedOnInvalidJobOrMismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	cfg := map[string]any{
		"inbounds": []any{
			map[string]any{
				"type": "socks", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 0,
				"users": []any{map[string]any{"username": "sub_alice", "password": "pw"}},
			},
		},
		"outbounds": []any{map[string]any{"type": "direct", "tag": "conn-direct"}},
		"route": map[string]any{
			"final": "conn-direct",
			"rules": []any{map[string]any{"inbound": []string{"entry-1"}, "auth_user": []string{"sub_alice"}, "action": "route", "outbound": "conn-direct"}},
		},
	}
	raw, _ := json.Marshal(cfg)
	desc := baseDescriptor()
	desc.DestinationPolicy = entrypolicy.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}

	r, err := New(raw, desc, &testAdmission{}, Options{
		DiagnosticLoopbackTargets: map[string]string{"target-1": srv.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	scope := domain.InstanceScope{NodeID: "node-1", InstanceID: "core-1", EnrollmentEpoch: "epoch-1"}
	req := diagnostics.Request{
		PathMode: "managed_route", PublishedRouteID: "route_a", ID: "job-check",
		TargetID: "target-1", InstanceID: "core-1", Kind: "connectivity", TimeoutSeconds: 5,
	}
	target := diagnostics.Target{ID: "target-1", Name: "loopback", NodeID: "node-1", URL: srv.URL, Methods: []string{"connectivity"}}
	baseJob, err := diagnostics.NewJob(req, target, scope, "admin", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	baseJob.Status = "running"
	baseJob.AttemptID = "att-check"
	basePath := diagnostics.ManagedPath{
		RouteID: "route_a", DeploymentID: "dep-1", Fingerprint: hex64("fp"),
		EntryEndpointID: "entry-1", ExitEndpointID: "entry-1", ConnectorID: "conn-direct",
		Hops: []diagnostics.PathHop{{
			EndpointID: "entry-1",
			Identity: domain.DeploymentIdentity{
				NodeID: "node-1", InstanceID: "core-1", EnrollmentEpoch: "epoch-1",
				RevisionID: "rev-1", Generation: 1, Digest: hex64("dep"),
			},
		}},
	}
	baseJob.ManagedPath = &basePath

	// Mismatched connector ID in RunDiagnostic must fail closed with ErrNotStarted.
	wrongConn := baseJob
	wrongConnPath := basePath
	wrongConnPath.ConnectorID = "other-outbound"
	wrongConn.ManagedPath = &wrongConnPath
	if _, err := r.RunDiagnostic(context.Background(), wrongConn); !errors.Is(err, diagnostics.ErrNotStarted) {
		t.Fatalf("expected ErrNotStarted for mismatched connector, got %v", err)
	}

	// Non-running status must fail closed with ErrNotStarted.
	notRunning := baseJob
	notRunning.Status = "queued"
	if _, err := r.RunDiagnostic(context.Background(), notRunning); !errors.Is(err, diagnostics.ErrNotStarted) {
		t.Fatalf("expected ErrNotStarted for non-running job, got %v", err)
	}

	// Non-managed_route path mode must fail closed with ErrNotStarted.
	wrongMode := baseJob
	wrongMode.PathMode = "direct"
	if _, err := r.RunDiagnostic(context.Background(), wrongMode); !errors.Is(err, diagnostics.ErrNotStarted) {
		t.Fatalf("expected ErrNotStarted for non-managed_route job, got %v", err)
	}

	// Invalid job failing j.Validate(j.Scope) must fail closed with ErrNotStarted.
	invalidJob := baseJob
	invalidJob.ID = ""
	if _, err := r.RunDiagnostic(context.Background(), invalidJob); !errors.Is(err, diagnostics.ErrNotStarted) {
		t.Fatalf("expected ErrNotStarted for invalid job, got %v", err)
	}

	// dialManagedRoute must reject non-tcp network and mismatched connector ID.
	if _, err := r.dialManagedRoute(context.Background(), basePath, "udp", "127.0.0.1:80"); !errors.Is(err, diagnostics.ErrNotStarted) {
		t.Fatalf("expected ErrNotStarted for udp dialManagedRoute, got %v", err)
	}
	if _, err := r.dialManagedRoute(context.Background(), wrongConnPath, "tcp", "127.0.0.1:80"); !errors.Is(err, diagnostics.ErrNotStarted) {
		t.Fatalf("expected ErrNotStarted for connector mismatch in dialManagedRoute, got %v", err)
	}
}

func TestManagedDiagnosticsDestinationPolicyPinningAndCompletedAttemptReplay(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	cfg := map[string]any{
		"inbounds": []any{map[string]any{
			"type": "socks", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 0,
			"users": []any{map[string]any{"username": "sub_alice", "password": "pw"}},
		}},
		"outbounds": []any{map[string]any{"type": "direct", "tag": "conn-direct"}},
		"route": map[string]any{
			"final": "conn-direct",
			"rules": []any{map[string]any{"inbound": []string{"entry-1"}, "auth_user": []string{"sub_alice"}, "action": "route", "outbound": "conn-direct"}},
		},
	}
	raw, _ := json.Marshal(cfg)
	desc := baseDescriptor()
	desc.DestinationPolicy = entrypolicy.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}

	r, err := New(raw, desc, &testAdmission{}, Options{
		DiagnosticLoopbackTargets: map[string]string{"target-1": srv.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	path := diagnostics.ManagedPath{
		RouteID: "route_a", DeploymentID: "dep-1", Fingerprint: hex64("fp"),
		EntryEndpointID: "entry-1", ExitEndpointID: "entry-1", ConnectorID: "conn-direct",
		Hops: []diagnostics.PathHop{{
			EndpointID: "entry-1",
			Identity: domain.DeploymentIdentity{
				NodeID: "node-1", InstanceID: "core-1", EnrollmentEpoch: "epoch-1",
				RevisionID: "rev-1", Generation: 1, Digest: hex64("dep"),
			},
		}},
	}

	// 1. Target outside DestinationPolicy (127.0.0.2 vs allowed 127.0.0.1/32) must be blocked by dialManagedRoute.
	if conn, err := r.dialManagedRoute(context.Background(), path, "tcp", "127.0.0.2:80"); err == nil {
		_ = conn.Close()
		t.Fatal("expected dialManagedRoute to block destination outside entry DestinationPolicy")
	}

	// 2. Completed (job.ID, job.AttemptID) replays cached result without re-executing target HTTP request,
	//    while mutating job digest with the same AttemptID fails closed.
	scope := domain.InstanceScope{NodeID: "node-1", InstanceID: "core-1", EnrollmentEpoch: "epoch-1"}
	req := diagnostics.Request{
		PathMode: "managed_route", PublishedRouteID: "route_a", ID: "job-replay",
		TargetID: "target-1", InstanceID: "core-1", Kind: "connectivity", TimeoutSeconds: 5,
	}
	target := diagnostics.Target{ID: "target-1", Name: "loopback", NodeID: "node-1", URL: srv.URL, Methods: []string{"connectivity"}}
	job, err := diagnostics.NewJob(req, target, scope, "admin", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	job.Status = "running"
	job.AttemptID = "att-replay-1"
	job.ManagedPath = &path

	res1, err := r.RunDiagnostic(context.Background(), job)
	if err != nil || res1.Status != "succeeded" {
		t.Fatalf("first RunDiagnostic failed: res=%+v err=%v", res1, err)
	}
	res2, err := r.RunDiagnostic(context.Background(), job)
	if err != nil || res2.Status != "succeeded" || hits != 1 {
		t.Fatalf("expected idempotent replay with 1 target hit, got hits=%d res=%+v err=%v", hits, res2, err)
	}

	tampered := job
	tampered.TimeoutSeconds = 10
	if _, err := r.RunDiagnostic(context.Background(), tampered); err == nil {
		t.Fatal("expected digest mismatch on completed attempt replay to be rejected")
	}
}
