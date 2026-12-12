package diagnosticexec_test

import (
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"routeweaver/internal/diagnosticexec"
	"routeweaver/internal/diagnostics"
	"routeweaver/internal/domain"
	"strings"
	"testing"
	"time"
)

func routeJob(t *testing.T, url string) diagnostics.Job {
	t.Helper()
	scope := domain.InstanceScope{NodeID: "node", InstanceID: "core", EnrollmentEpoch: "epoch"}
	now := time.Now().UTC()
	job, e := diagnostics.NewJob(diagnostics.Request{ID: "job", InstanceID: "core", TargetID: "target", Kind: "connectivity", TimeoutSeconds: 1, PathMode: "managed_route", PublishedRouteID: "route"}, diagnostics.Target{ID: "target", Name: "Synthetic target policy", NodeID: "node", URL: url, Methods: []string{"connectivity"}}, scope, "admin", now)
	if e != nil {
		t.Fatal(e)
	}
	identity := domain.DeploymentIdentity{NodeID: "node", InstanceID: "core", EnrollmentEpoch: "epoch", AdapterID: "routeweaver/managed-xray", CoreVersion: "26.10.31-rw1", RevisionID: "revision", Generation: 1, Digest: strings.Repeat("a", 64)}
	job.ManagedPath = &diagnostics.ManagedPath{RouteID: "route", DeploymentID: "deployment", Fingerprint: strings.Repeat("a", 64), EntryEndpointID: "entry", ExitEndpointID: "entry", ConnectorID: "rw-direct", Hops: []diagnostics.PathHop{{EndpointID: "entry", Identity: identity}}}
	job.Status = "running"
	job.AttemptID = "attempt"
	job.ClaimedAt = &now
	return job
}
func TestManagedRouteAdapterPinsPublicLiteralAndNeverDialsDirectOnConnectorError(t *testing.T) {
	// Literal resolution performs no DNS or external connection. The route dialer
	// is a denying local fixture; this proves which destination would be carried.
	calls := 0
	executor := diagnosticexec.New(diagnosticexec.Options{RouteDialer: func(ctx context.Context, p diagnostics.ManagedPath, network, address string) (net.Conn, error) {
		calls++
		if network != "tcp" || address != "8.8.8.8:443" || p.RouteID != "route" {
			t.Errorf("unpinned destination: %s %s %+v", network, address, p)
		}
		return nil, errors.New("synthetic connector unavailable")
	}})
	result := executor.Execute(context.Background(), routeJob(t, "https://8.8.8.8/"))
	if result.Status != "failed" || calls != 1 || result.BytesPerSecond != nil || result.BytesReceived != 0 {
		t.Fatalf("result=%+v calls=%d", result, calls)
	}
}
func TestManagedRouteAdapterRejectsPrivateAndCredentialTargetsBeforeConnector(t *testing.T) {
	for _, url := range []string{"https://127.0.0.1/", "https://169.254.169.254/latest/meta-data/", "https://10.0.0.1/", "https://user:secret@8.8.8.8/", "https://8.8.8.8/?token=private"} {
		t.Run(url, func(t *testing.T) {
			calls := 0
			executor := diagnosticexec.New(diagnosticexec.Options{RouteDialer: func(context.Context, diagnostics.ManagedPath, string, string) (net.Conn, error) {
				calls++
				return nil, errors.New("must not dial")
			}})
			result := executor.Execute(context.Background(), routeJob(t, url))
			if result.Status != "not_run" || result.Code != "target_denied" || calls != 0 {
				t.Fatalf("unsafe target reached native connector %+v calls=%d", result, calls)
			}
		})
	}
}

func TestUploadPreConnectFailurePreservesClassificationAndKnownCost(t *testing.T) {
	scope := domain.InstanceScope{NodeID: "node", InstanceID: "core", EnrollmentEpoch: "epoch"}
	now := time.Now().UTC()
	job, err := diagnostics.NewJob(diagnostics.Request{
		ID: "job-up-fail", InstanceID: "core", TargetID: "target", Kind: "upload",
		MaxBytes: 1024, TimeoutSeconds: 5, PathMode: "managed_route", PublishedRouteID: "route",
	}, diagnostics.Target{
		ID: "target", Name: "Synthetic target", NodeID: "node", URL: "https://8.8.8.8/", Methods: []string{"upload"},
	}, scope, "admin", now)
	if err != nil {
		t.Fatal(err)
	}
	identity := domain.DeploymentIdentity{NodeID: "node", InstanceID: "core", EnrollmentEpoch: "epoch", AdapterID: "routeweaver/managed-xray", CoreVersion: "26.10.31-rw1", RevisionID: "revision", Generation: 1, Digest: strings.Repeat("a", 64)}
	job.ManagedPath = &diagnostics.ManagedPath{RouteID: "route", DeploymentID: "deployment", Fingerprint: strings.Repeat("a", 64), EntryEndpointID: "entry", ExitEndpointID: "entry", ConnectorID: "rw-direct", Hops: []diagnostics.PathHop{{EndpointID: "entry", Identity: identity}}}
	job.Status = "running"
	job.AttemptID = "attempt"
	job.ClaimedAt = &now

	executor := diagnosticexec.New(diagnosticexec.Options{
		RouteDialer: func(context.Context, diagnostics.ManagedPath, string, string) (net.Conn, error) {
			return nil, errors.New("synthetic dial refused")
		},
	})
	start := time.Now()
	result := executor.Execute(context.Background(), job)
	if time.Since(start) >= 800*time.Millisecond {
		t.Fatalf("pre-connect upload failure should not wait 1s for WroteRequest; took %v", time.Since(start))
	}
	if result.Status != "failed" || result.Code != "connection_failed" || !result.CostKnown || result.BytesSent != 0 {
		t.Fatalf("expected classified failed upload with CostKnown=true and BytesSent=0, got %+v", result)
	}
}

func TestThroughputUsesMonotonicPositiveDuration(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	scope := domain.InstanceScope{NodeID: "node", InstanceID: "core", EnrollmentEpoch: "epoch"}
	now := time.Now().UTC()
	job, err := diagnostics.NewJob(diagnostics.Request{
		ID: "job-up-ok", InstanceID: "core", TargetID: "loop", Kind: "upload",
		MaxBytes: 1024, TimeoutSeconds: 5,
	}, diagnostics.Target{
		ID: "loop", Name: "Loopback", NodeID: "node", URL: srv.URL, Methods: []string{"upload"},
	}, scope, "admin", now)
	if err != nil {
		t.Fatal(err)
	}
	job.Status = "running"
	job.AttemptID = "attempt"
	job.ClaimedAt = &now

	executor := diagnosticexec.New(diagnosticexec.Options{
		LoopbackTargets: map[string]string{"loop": srv.URL},
	})
	result := executor.Execute(context.Background(), job)
	if result.Status != "succeeded" {
		t.Fatalf("expected succeeded upload, got %+v", result)
	}
	if !result.FinishedAt.After(result.StartedAt) {
		t.Fatalf("expected FinishedAt (%v) strictly after StartedAt (%v)", result.FinishedAt, result.StartedAt)
	}
	if result.BytesPerSecond == nil || math.IsNaN(*result.BytesPerSecond) || math.IsInf(*result.BytesPerSecond, 0) || *result.BytesPerSecond <= 0 {
		t.Fatalf("expected finite positive BytesPerSecond, got %v", result.BytesPerSecond)
	}
}
