package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"routeweaver/internal/agent"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/fleet"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
	"strings"
	"testing"
	"time"
)

type fleetFixture struct {
	databasePath string
	s            *store.Store
	srv          *httptest.Server
	in           fleet.Input
	transports   map[string]*agent.HTTPTransport
}

func newFleetFixture(t *testing.T) fleetFixture {
	t.Helper()
	databasePath := filepath.Join(t.TempDir(), "db")
	s, srv := makeServerAt(t, databasePath)
	f := fleetFixtureAt(t, s, srv)
	f.databasePath = databasePath
	return f
}
func fleetFixtureAt(t *testing.T, s *store.Store, srv *httptest.Server) fleetFixture {
	t.Helper()
	return fleetFixtureForTarget(t, s, srv, render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion})
}

func fleetFixtureForTarget(t *testing.T, s *store.Store, srv *httptest.Server, target render.Target) fleetFixture {
	return fleetFixtureForTargetProtocol(t, s, srv, target, "socks")
}
func newVLESSFleetFixture(t *testing.T) fleetFixture {
	return newVLESSFleetFixtureWithTLS(t, nil)
}
func newVLESSFleetFixtureWithTLS(t *testing.T, tls *domain.TLSOptions) fleetFixture {
	databasePath := filepath.Join(t.TempDir(), "db")
	s, srv := makeServerAt(t, databasePath)
	f := fleetFixtureForTargetProtocolWithTLS(t, s, srv, render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, "vless", tls)
	f.databasePath = databasePath
	return f
}
func fleetFixtureForTargetProtocol(t *testing.T, s *store.Store, srv *httptest.Server, target render.Target, protocol string) fleetFixture {
	return fleetFixtureForTargetProtocolWithTLS(t, s, srv, target, protocol, nil)
}
func fleetFixtureForTargetProtocolWithTLS(t *testing.T, s *store.Store, srv *httptest.Server, target render.Target, protocol string, tls *domain.TLSOptions) fleetFixture {
	t.Helper()
	f := fleetFixture{s: s, srv: srv, in: fleet.Input{Action: "configure", DeploymentID: "fleet-deployment", TargetIDs: []string{"fleet-a", "fleet-b"}, Stages: [][]string{{"fleet-a"}, {"fleet-b"}}}, transports: map[string]*agent.HTTPTransport{}}
	deployment := httpapi.ServerDeployment{ID: f.in.DeploymentID, Name: "Fleet", IR: domain.ServerDeploymentIR{ID: f.in.DeploymentID, SchemaVersion: "1.0", TopologyRevision: "topology1"}}
	var serverTLS *domain.ServerTLSOptions
	if tls != nil {
		serverTLS, _ = publishedSyntheticTLS(t)
	}
	for i, id := range f.in.TargetIDs {
		host := domain.Host{ID: "host-" + id, Name: id, Address: "127.0.0.1"}
		instance := domain.CoreInstance{ID: id, Name: id, HostID: host.ID, AdapterID: target.AdapterID, Version: target.Version}
		var connectionTLS *domain.TLSOptions
		if tls != nil {
			copy := *tls
			connectionTLS = &copy
		}
		endpoint := domain.ManagedEndpoint{ID: "entry-" + id, InstanceID: id, Name: id, Authentication: "principals", Connection: domain.Connection{Protocol: protocol, Host: "127.0.0.1", Port: 22000 + i, TLS: connectionTLS}}
		for _, v := range []struct {
			path  string
			value any
		}{{"hosts", host}, {"core-instances", instance}, {"managed-endpoints", endpoint}} {
			f.post(t, v.path, v.value, 200)
		}
		enrollment := f.post(t, "agent/enrollments", map[string]any{"nodeId": host.ID, "instanceId": id, "expiresAt": time.Now().Add(time.Hour)}, 201)
		var scope agent.Scope
		raw, _ := json.Marshal(enrollment["scope"])
		json.Unmarshal(raw, &scope)
		tr, e := agent.NewHTTPTransport(agent.HTTPTransportOptions{BaseURL: srv.URL, Scope: scope, Token: enrollment["token"].(string), RequestTimeout: time.Second, MaxAttempts: 1, Backoff: time.Millisecond, AllowLoopbackHTTP: true})
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(tr.Close)
		f.transports[id] = tr
		accountID, routeID := "account-"+id, "route-"+id
		if err := s.PutUser(domain.User{ID: accountID, Name: "Fleet fixture " + id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		plan := service.Plan{ID: "plan-" + id, Name: "Fleet fixture " + id, RouteIDs: []string{routeID}, Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}}
		if err := s.Put("services", plan.ID, plan); err != nil {
			t.Fatal(err)
		}
		if err := putTestEntitlement(s, service.Entitlement{UserID: accountID, ServiceID: plan.ID, StartsAt: time.Now().Add(-time.Hour), Cycle: plan.Cycle}); err != nil {
			t.Fatal(err)
		}
		// Principals are provisioned through the published-route authorization API
		// below. Seeding an extra synthetic principal here bypasses the account
		// lifecycle and leaks an unrelated credential into deployment assertions.
		deployment.IR.Programs = append(deployment.IR.Programs, domain.ServerProgram{Instance: instance, Listener: endpoint, TLS: serverTLS})
	}
	programs := append([]domain.ServerProgram(nil), deployment.IR.Programs...)
	deployment.IR.Programs = nil
	for i, id := range f.in.TargetIDs {
		if i > 0 {
			var latest struct {
				IR domain.ServerDeploymentIR `json:"ir"`
			}
			if err := f.s.Get("server-deployments", deployment.ID, &latest); err != nil {
				t.Fatal(err)
			}
			deployment.IR.Programs = latest.IR.Programs
		}
		deployment.IR.Programs = append(deployment.IR.Programs, programs[i])
		f.saveDeployment(t, deployment)
		endpointID, routeID := "entry-"+id, "route-"+id
		f.post(t, "published-routes", map[string]any{
			"id": routeID, "name": "Route " + id, "deploymentId": deployment.ID,
			"endpointIds": []string{endpointID}, "publicHost": "127.0.0.1", "publicPort": 22000,
		}, 200)
		f.post(t, "published-routes/"+routeID+"/principals", map[string]any{
			"accountId": "account-" + id, "entryId": "entry-" + id, "credentialVersion": "version-2",
		}, 201)
	}
	return f
}
func (f fleetFixture) post(t *testing.T, path string, body any, want int) map[string]any {
	t.Helper()
	code, out, raw := req(t, operatorClient(), "POST", f.srv.URL+"/api/"+path, "", body)
	if code != want {
		t.Fatalf("POST %s = %d want %d: %s", path, code, want, raw)
	}
	return out
}
func (f fleetFixture) create(t *testing.T) string {
	t.Helper()
	plan := f.post(t, "admin/fleet-batches/preview", f.in, 200)
	raw, _ := json.Marshal(f.in)
	var in map[string]any
	json.Unmarshal(raw, &in)
	in["expectedFingerprint"] = plan["fingerprint"]
	in["leaseSeconds"] = 300
	return f.post(t, "admin/fleet-batches", in, 201)["id"].(string)
}
func (f fleetFixture) job(t *testing.T, id string) fleet.Batch {
	t.Helper()
	code, _, raw := req(t, operatorClient(), "GET", f.srv.URL+"/api/admin/fleet-batches/"+id, "", nil)
	if code != 200 {
		t.Fatal(code, raw)
	}
	var job fleet.Batch
	if e := json.Unmarshal([]byte(raw), &job); e != nil {
		t.Fatal(e)
	}
	return job
}
func (f fleetFixture) observe(t *testing.T, id, phase string) controlprotocol.Desired {
	t.Helper()
	tr := f.transports[id]
	d, e := tr.ReceiveDesired(context.Background(), func() agent.Scope { var e httpapi.Enrollment; f.s.Get("instance-enrollments", id, &e); return e.Scope }(), 0)
	if e != nil || d == nil {
		t.Fatalf("desired: %v %v", d, e)
	}
	identity := d.Identity()
	state := controlprotocol.State{Desired: &identity, HighestAccepted: d.Generation, Phase: phase, NativeChecked: true}
	if phase == controlprotocol.ObservedConformant {
		state.Observed = &controlprotocol.Observation{Identity: identity, Known: true, Quiescent: true, ObservedAt: time.Now()}
	} else {
		state.Code = "synthetic_validation_failure"
	}
	if e = tr.ReportObservation(context.Background(), d.Scope, state); e != nil {
		t.Fatal(e)
	}
	return *d
}

func TestFleetPhasesKeepSuccessAndRetryOnlyFailedTargets(t *testing.T) {
	f := newFleetFixture(t)
	id := f.create(t)
	f.post(t, "admin/fleet-batches/"+id+"/execute", map[string]any{"stage": 1, "requestId": "too-early"}, 409)
	f.post(t, "admin/fleet-batches/"+id+"/execute", map[string]any{"stage": 0, "requestId": "stage-zero"}, 200)
	if job := f.job(t, id); job.Status == "succeeded" || job.Targets[0].Status != "queued" {
		t.Fatalf("unobserved queue claimed success: %+v", job)
	}
	first := f.observe(t, "fleet-a", controlprotocol.ObservedConformant)
	f.post(t, "admin/fleet-batches/"+id+"/execute", map[string]any{"stage": 1, "requestId": "stage-one"}, 200)
	failed := f.observe(t, "fleet-b", controlprotocol.ValidationFailed)
	job := f.job(t, id)
	if job.Status != "partial_failure" {
		t.Fatalf("partial failure hidden: %+v", job)
	}
	f.post(t, "admin/fleet-batches/"+id+"/retry", map[string]any{"targetIds": []string{"fleet-a"}, "requestId": "bad-retry"}, 409)
	retry := map[string]any{"targetIds": []string{"fleet-b"}, "requestId": "retry-one"}
	f.post(t, "admin/fleet-batches/"+id+"/retry", retry, 200)
	f.post(t, "admin/fleet-batches/"+id+"/retry", retry, 200)
	second := f.observe(t, "fleet-b", controlprotocol.ObservedConformant)
	if second.Generation != failed.Generation+1 {
		t.Fatal("idempotent retry duplicated generation")
	}
	job = f.job(t, id)
	if job.Status != "succeeded" || len(job.Targets[0].Attempts) != 1 || job.Targets[0].Attempts[0].Identity.Generation != first.Generation || len(job.Targets[1].Attempts) != 2 {
		t.Fatalf("retry damaged results: %+v", job)
	}
	var manifest domain.PublishedManifest
	if e := f.s.Get("published-manifests", second.RevisionID, &manifest); e != nil || manifest.Identity.Generation != second.Generation {
		t.Fatal("atomic publication manifest absent", e)
	}
}

func TestFleetStalePreviewConcurrentExecutionAndAuthorization(t *testing.T) {
	f := newFleetFixture(t)
	plan := f.post(t, "admin/fleet-batches/preview", f.in, 200)
	var deployment httpapi.ServerDeployment
	if e := f.s.Get("server-deployments", f.in.DeploymentID, &deployment); e != nil {
		t.Fatal(e)
	}
	deployment.IR.TopologyRevision = "topology2"
	f.saveDeployment(t, deployment)
	raw, _ := json.Marshal(f.in)
	var in map[string]any
	json.Unmarshal(raw, &in)
	in["expectedFingerprint"] = plan["fingerprint"]
	in["leaseSeconds"] = 300
	f.post(t, "admin/fleet-batches", in, 409)
	id := f.create(t)
	// Different operation identifiers cannot both publish the same reviewed target.
	results := make(chan int, 2)
	for _, key := range []string{"parallel-one", "parallel-two"} {
		go func(key string) {
			code, _, _ := req(t, operatorClient(), "POST", f.srv.URL+"/api/admin/fleet-batches/"+id+"/execute", "", map[string]any{"stage": 0, "requestId": key})
			results <- code
		}(key)
	}
	a, b := <-results, <-results
	if !(a == 200 && b == 409 || a == 409 && b == 200) {
		t.Fatalf("concurrent execute: %d %d", a, b)
	}
	var desired controlprotocol.Desired
	if e := f.s.Get("agent-desired", "fleet-a", &desired); e != nil || desired.Generation != 1 {
		t.Fatal("concurrent plans duplicated desired generation", e)
	}
	user := inviteClient(t, f.s, f.srv, "fleet-user")
	if code, _, _ := req(t, user.c, "GET", f.srv.URL+"/api/admin/fleet-batches", "", nil); code != 403 {
		t.Fatal("tenant read fleet history", code)
	}
	if code, _, _ := req(t, user.c, "POST", f.srv.URL+"/api/admin/fleet-batches/preview", user.csrf, f.in); code != 403 {
		t.Fatal("tenant planned fleet operations", code)
	}
	if code, _, _ := req(t, http.DefaultClient, "GET", f.srv.URL+"/api/admin/fleet-batches", "", nil); code != 401 {
		t.Fatal("anonymous fleet history", code)
	}
	f.in.Action = "upgrade"
	f.post(t, "admin/fleet-batches/preview", f.in, 422)
}
func TestFleetPartialEnrollmentFailureRetainsInputAndSuccessHistory(t *testing.T) {
	f := newFleetFixture(t)
	f.in.Stages = nil
	id := f.create(t)
	var enrollment httpapi.Enrollment
	if e := f.s.Get("instance-enrollments", "fleet-b", &enrollment); e != nil {
		t.Fatal(e)
	}
	enrollment.Revoked = true
	f.s.Put("instance-enrollments", "fleet-b", enrollment)
	f.post(t, "admin/fleet-batches/"+id+"/execute", map[string]any{"stage": 0, "requestId": "partial"}, 200)
	first := f.observe(t, "fleet-a", controlprotocol.ObservedConformant)
	job := f.job(t, id)
	if job.Status != "partial_failure" || job.Targets[1].Attempts[0].Code != "enrollment_changed" {
		t.Fatalf("enrollment failure hidden: %+v", job)
	}
	// Later runtime shutdown must update current state, but not erase an action's
	// durable exact-success evidence in rollout history.
	identity := first.Identity()
	if e := f.transports["fleet-a"].ReportObservation(context.Background(), first.Scope, controlprotocol.State{Desired: &identity, Phase: "stopped", Code: "local_session_stopped"}); e != nil {
		t.Fatal(e)
	}
	job = f.job(t, id)
	if job.Targets[0].Status != "succeeded" {
		t.Fatalf("historical success overwritten: %+v", job)
	}
}

func TestFleetHostsRetainValidatedGroupingAndTags(t *testing.T) {
	f := newFleetFixture(t)
	f.post(t, "hosts", map[string]any{"id": "host-fleet-a", "name": "Europe", "address": "127.0.0.1", "group": "production-eu", "tags": []string{"cn2", "monthly-800g"}}, 200)
	code, _, raw := req(t, operatorClient(), "GET", f.srv.URL+"/api/hosts", "", nil)
	if code != 200 || !strings.Contains(raw, "production-eu") || !strings.Contains(raw, "monthly-800g") {
		t.Fatal("group/tag metadata lost", raw)
	}
	f.post(t, "hosts", map[string]any{"id": "host-fleet-a", "name": "Europe", "address": "127.0.0.1", "tags": []string{"duplicate", "duplicate"}}, 400)
}

func TestFleetRollbackRefreshesCredentialsAndDoesNotResurrectRevokedGrants(t *testing.T) {
	t.Run("single listener", func(t *testing.T) {
		testFleetRollbackRefreshesCredentials(t, false, render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, false)
	})
	t.Run("multiple listeners", func(t *testing.T) {
		testFleetRollbackRefreshesCredentials(t, true, render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, false)
	})
	for _, target := range []render.Target{
		{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
	} {
		t.Run(target.AdapterID, func(t *testing.T) { testFleetRollbackRefreshesCredentials(t, true, target, false) })
	}
}

func testFleetRollbackRefreshesCredentials(t *testing.T, multi bool, target render.Target, native bool) {
	f := newFleetFixture(t)
	// The base fixture's account is attached to a SOCKS route. This scenario
	// replaces that listener with VLESS, so remove the unrelated fixture grant
	// before exercising rollback of the newly configured routes.
	if err := f.s.Remove(store.TenantKind("account-fleet-a", "platform-entries"), "entry-fleet-a"); err != nil {
		t.Fatal(err)
	}
	f.in.TargetIDs = []string{"fleet-a"}
	f.in.Stages = nil
	alice := inviteClient(t, f.s, f.srv, "fleet-alice")
	bob := inviteClient(t, f.s, f.srv, "fleet-bob")
	instance := domain.CoreInstance{ID: "fleet-a", Name: "Managed entry", HostID: "host-fleet-a", AdapterID: target.AdapterID, Version: target.Version}
	endpoint := domain.ManagedEndpoint{ID: "entry-fleet-a", InstanceID: instance.ID, Name: "Managed public", Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 23456}}
	if native {
		endpoint.Connection.Port = publishedFreePort(t)
	}
	f.post(t, "core-instances", instance, 200)
	f.updateEndpoint(t, endpoint)
	deployment := httpapi.ServerDeployment{ID: f.in.DeploymentID, Name: "Managed fleet", IR: domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: f.in.DeploymentID, TopologyRevision: "fleet-topology", Programs: []domain.ServerProgram{{Instance: instance, Listener: endpoint}}}}
	if native {
		deployment.IR.Programs[0].DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
	}
	bobRoute := "fleet-route"
	routeIDs := []string{"fleet-route"}
	if multi {
		second := endpoint
		second.ID = "entry-fleet-a-second"
		second.Connection.Port++
		if native {
			second.Connection.Port = publishedFreePort(t)
		}
		f.post(t, "managed-endpoints", second, 200)
		deployment.IR.Programs = append(deployment.IR.Programs, domain.ServerProgram{Instance: instance, Listener: second, DestinationPolicy: deployment.IR.Programs[0].DestinationPolicy})
		bobRoute = "fleet-route-second"
		routeIDs = append(routeIDs, bobRoute)
	}
	f.saveDeployment(t, deployment)
	f.post(t, "published-routes", map[string]any{"id": "fleet-route", "name": "Managed route", "deploymentId": deployment.ID, "endpointIds": []string{endpoint.ID}, "publicHost": "127.0.0.1", "publicPort": endpoint.Connection.Port}, 200)
	if multi {
		second := deployment.IR.Programs[1].Listener
		f.post(t, "published-routes", map[string]any{"id": bobRoute, "name": "Second managed route", "deploymentId": deployment.ID, "endpointIds": []string{second.ID}, "publicHost": "127.0.0.1", "publicPort": second.Connection.Port}, 200)
	}
	plan := service.Plan{ID: "fleet-plan", Name: "Managed plan", QuotaBytes: 1 << 20, RouteIDs: routeIDs, Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}}
	if target.AdapterID != render.ServerAdapterManagedXray {
		plan.QuotaBytes = 0
	}
	f.post(t, "services", plan, 200)
	for _, id := range []string{alice.id, bob.id} {
		if code, _, raw := req(t, operatorClient(), "PUT", f.srv.URL+"/api/users/"+id+"/entitlement", "", service.Entitlement{ServiceID: plan.ID, Cycle: plan.Cycle}); code != 200 {
			t.Fatal(code, raw)
		}
	}
	uuidA, uuidB, uuidNew := "00000000-0000-4000-8000-000000000011", "00000000-0000-4000-8000-000000000022", "00000000-0000-4000-8000-000000000033"
	f.post(t, "published-routes/fleet-route/principals", map[string]any{"accountId": alice.id, "entryId": "alice-entry", "credentialVersion": "v1", "credential": domain.PrincipalCredential{UUID: uuidA}}, 201)
	f.post(t, "published-routes/"+bobRoute+"/principals", map[string]any{"accountId": bob.id, "entryId": "bob-entry", "credentialVersion": "v1", "credential": domain.PrincipalCredential{UUID: uuidB}}, 201)
	const uuidRetained = "00000000-0000-4000-8000-000000000044"
	if multi {
		f.post(t, "published-routes/fleet-route/principals", map[string]any{"accountId": bob.id, "entryId": "bob-first-entry", "credentialVersion": "v1", "credential": domain.PrincipalCredential{UUID: uuidRetained}}, 201)
	}
	preview := f.post(t, "admin/fleet-batches/preview", f.in, 200)
	if preview["affectedUsers"] != float64(3) {
		t.Fatalf("impact count not precise: %+v", preview)
	}
	if multi {
		targets := preview["targets"].([]any)
		target := targets[0].(map[string]any)
		affected, _ := json.Marshal(target["affectedRouteIds"])
		if string(affected) != `["fleet-route","fleet-route-second","route-fleet-a"]` {
			t.Fatalf("multi-listener rollout omitted affected routes: %s", affected)
		}
	}
	original := f.create(t)
	f.post(t, "admin/fleet-batches/"+original+"/execute", map[string]any{"stage": 0, "requestId": "first"}, 200)
	transport := f.transports["fleet-a"]
	var enrollment httpapi.Enrollment
	if err := f.s.Get("instance-enrollments", "fleet-a", &enrollment); err != nil {
		t.Fatal(err)
	}
	var apply func(*testing.T, agent.Desired) agent.State
	observe := func() {
		t.Helper()
		if !native {
			f.observe(t, "fleet-a", controlprotocol.ObservedConformant)
			return
		}
		desired, err := transport.ReceiveDesired(context.Background(), enrollment.Scope, 0)
		if err != nil || desired == nil {
			t.Fatalf("missing native fleet target: %v", err)
		}
		if apply == nil {
			apply = startPublishedNativeReconciler(t, *desired, transport)
		}
		if err := transport.ReportObservation(context.Background(), enrollment.Scope, apply(t, *desired)); err != nil {
			t.Fatal(err)
		}
	}
	observe()
	if native {
		provePublishedPrincipalTraffic(t, endpoint.Connection.Port, uuidA, nil)
		provePublishedPrincipalTraffic(t, deployment.IR.Programs[1].Listener.Connection.Port, uuidB, nil)
	}
	if multi {
		peer := inviteClient(t, f.s, f.srv, "fleet-pause-peer")
		if code, _, raw := req(t, operatorClient(), "PUT", f.srv.URL+"/api/users/"+peer.id+"/entitlement", "", service.Entitlement{ServiceID: plan.ID, Cycle: plan.Cycle}); code != 200 {
			t.Fatal(code, raw)
		}
		f.in.Action = "rollback"
		f.in.SourceBatchID = original
		stale := f.create(t)
		f.post(t, "users/batch-service-pause", map[string]any{"userIds": []string{alice.id, peer.id}, "paused": true}, 200)
		f.post(t, "admin/fleet-batches/"+stale+"/execute", map[string]any{"stage": 0, "requestId": "stale-after-pause"}, 200)
		if job := f.job(t, stale); job.Targets[0].Status != "failed" {
			t.Fatal("a rollback reviewed before the pause was accepted")
		}
		for _, paused := range []bool{true, false} {
			if !paused {
				f.post(t, "users/batch-service-pause", map[string]any{"userIds": []string{alice.id, peer.id}, "paused": false}, 200)
			}
			batch := f.create(t)
			f.post(t, "admin/fleet-batches/"+batch+"/execute", map[string]any{"stage": 0, "requestId": "rollback-with-current-authorization"}, 200)
			var enrollment httpapi.Enrollment
			if err := f.s.Get("instance-enrollments", "fleet-a", &enrollment); err != nil {
				t.Fatal(err)
			}
			desired, err := f.transports["fleet-a"].ReceiveDesired(context.Background(), enrollment.Scope, 0)
			if err != nil || desired == nil {
				t.Fatalf("missing rollback with paused=%t: %v", paused, err)
			}
			config := desired.Artifacts[0].Content
			if strings.Contains(config, uuidA) == paused || !strings.Contains(config, uuidRetained) || !strings.Contains(config, uuidB) {
				t.Fatalf("rollback did not apply current pause state %t or removed an unrelated credential", paused)
			}
			observe()
		}
	}
	if code, _, raw := req(t, operatorClient(), "DELETE", f.srv.URL+"/api/users/"+alice.id+"/entries/alice-entry", "", nil); code != 200 {
		t.Fatal(code, raw)
	}
	f.post(t, "published-routes/"+bobRoute+"/principals", map[string]any{"accountId": bob.id, "entryId": "bob-entry", "credentialVersion": "v2", "credential": domain.PrincipalCredential{UUID: uuidNew}}, 201)
	f.in.Action = "rollback"
	f.in.SourceBatchID = original
	rolled := f.create(t)
	f.post(t, "admin/fleet-batches/"+rolled+"/execute", map[string]any{"stage": 0, "requestId": "rollback"}, 200)
	desired, e := transport.ReceiveDesired(context.Background(), enrollment.Scope, 0)
	if e != nil || desired == nil {
		t.Fatal(e)
	}
	contents := ""
	for _, artifact := range desired.Artifacts {
		contents += artifact.Content
	}
	if strings.Contains(contents, uuidA) || strings.Contains(contents, uuidB) || !strings.Contains(contents, uuidNew) {
		t.Fatal("rollback revived old/revoked credential or omitted current credential")
	}
	if multi {
		var manifest domain.PublishedManifest
		if err := f.s.Get("published-manifests", desired.RevisionID, &manifest); err != nil {
			t.Fatal(err)
		}
		listeners := manifest.ListenerManifests()
		if len(listeners) != 2 || len(listeners[0].Program.Principals) != 1 || len(listeners[1].Program.Principals) != 1 ||
			listeners[0].Program.Principals[0].Credential.UUID != uuidRetained || listeners[1].Program.Principals[0].Credential.UUID != uuidNew {
			for _, listener := range listeners {
				t.Logf("listener=%s principal count=%d", listener.Program.Listener.ID, len(listener.Program.Principals))
				for _, principal := range listener.Program.Principals {
					t.Logf("route=%s version=%s retained=%t rotated=%t", principal.RouteID, principal.CredentialVersion, principal.Credential.UUID == uuidRetained, principal.Credential.UUID == uuidNew)
				}
			}
			t.Fatal("rollback credentials were moved to another listener")
		}
	}
	if !desired.Lease.AccessAllowed || !desired.Lease.IssuedAt.After(f.job(t, original).CreatedAt) {
		t.Fatal("rollback reused historical lease")
	}
	if native {
		observe()
		firstPort := endpoint.Connection.Port
		secondPort := deployment.IR.Programs[1].Listener.Connection.Port
		checkPublishedPrincipalTraffic(t, firstPort, uuidA, nil, false)
		checkPublishedPrincipalTraffic(t, secondPort, uuidB, nil, false)
		checkPublishedPrincipalTraffic(t, firstPort, uuidNew, nil, false)
		checkPublishedPrincipalTraffic(t, secondPort, uuidRetained, nil, false)
		provePublishedPrincipalTraffic(t, firstPort, uuidRetained, nil)
		awaitPublishedBudgetsClosed(t, operatorClient(), f.srv.URL, instance.ID)
		provePublishedPrincipalTraffic(t, secondPort, uuidNew, nil)
	}
	// Revocation after review invalidates execution, rather than applying the
	// previously reviewed credentials under newly withdrawn authority.
	fresh := f.create(t)
	if code, _, _ := req(t, operatorClient(), "DELETE", f.srv.URL+"/api/users/"+bob.id+"/entries/bob-entry", "", nil); code != 200 {
		t.Fatal(code)
	}
	f.post(t, "admin/fleet-batches/"+fresh+"/execute", map[string]any{"stage": 0, "requestId": "withdrawn"}, 200)
	if job := f.job(t, fresh); job.Targets[0].Status != "failed" {
		t.Fatal("revoked authorization queued")
	}
}

func TestFleetNextStageRejectsSupersededHistoricalSuccess(t *testing.T) {
	f := newFleetFixture(t)
	original := f.create(t)
	f.post(t, "admin/fleet-batches/"+original+"/execute", map[string]any{"stage": 0, "requestId": "first"}, 200)
	f.observe(t, "fleet-a", controlprotocol.ObservedConformant)
	stop := f
	stop.in.Action = "stop"
	stop.in.TargetIDs = []string{"fleet-a"}
	stop.in.Stages = nil
	id := stop.create(t)
	stop.post(t, "admin/fleet-batches/"+id+"/execute", map[string]any{"stage": 0, "requestId": "stop"}, 200)
	f.post(t, "admin/fleet-batches/"+original+"/execute", map[string]any{"stage": 1, "requestId": "stale-next"}, 409)
	if job := f.job(t, original); job.Targets[0].Status != "succeeded" || job.Targets[1].Status != "planned" {
		t.Fatal("stage gate rewrote history or queued stale continuation")
	}
}

func TestFleetDiffNeverReturnsNativeCredentials(t *testing.T) {
	f := newFleetFixture(t)
	code, _, raw := req(t, operatorClient(), "POST", f.srv.URL+"/api/admin/fleet-batches/preview", "", f.in)
	if code != 200 || strings.Contains(raw, "fixture-user") || strings.Contains(raw, "fixture-password") {
		t.Fatal("native diff leaked credential", code, raw)
	}
	if !strings.Contains(raw, "configDiff") || !strings.Contains(raw, "REDACTED") {
		t.Fatal("usable redacted diff absent", raw)
	}
}

func TestFleetStopUsesAcceptedPackageWhenDraftIsInvalid(t *testing.T) {
	f := newFleetFixture(t)
	f.in.TargetIDs = []string{"fleet-a"}
	f.in.Stages = nil
	id := f.create(t)
	f.post(t, "admin/fleet-batches/"+id+"/execute", map[string]any{"stage": 0, "requestId": "configure"}, 200)
	first := f.observe(t, "fleet-a", controlprotocol.ObservedConformant)
	var deployment httpapi.ServerDeployment
	f.s.Get("server-deployments", f.in.DeploymentID, &deployment)
	deployment.IR.Programs[0].DefaultAction = domain.ActionRef{Kind: "invalid-draft"}
	f.saveDeployment(t, deployment)
	f.in.Action = "stop"
	stop := f.create(t)
	f.post(t, "admin/fleet-batches/"+stop+"/execute", map[string]any{"stage": 0, "requestId": "stop"}, 200)
	var enrollment httpapi.Enrollment
	f.s.Get("instance-enrollments", "fleet-a", &enrollment)
	next, e := f.transports["fleet-a"].ReceiveDesired(context.Background(), enrollment.Scope, 0)
	if e != nil || next == nil || next.Lease.AccessAllowed || next.Digest != first.Digest || next.Generation <= first.Generation {
		t.Fatal("invalid draft prevented safe fenced stop", next, e)
	}
}

func TestFleetPreviewIncludesRoutesOfRemovedListener(t *testing.T) {
	f := newFleetFixture(t)
	var deployment httpapi.ServerDeployment
	if err := f.s.Get("server-deployments", f.in.DeploymentID, &deployment); err != nil {
		t.Fatal(err)
	}
	second := deployment.IR.Programs[0]
	second.Listener.ID = "removed-listener"
	second.Listener.Connection.Port += 10
	second.Principals = nil
	f.post(t, "managed-endpoints", second.Listener, 200)
	deployment.IR.Programs = append(deployment.IR.Programs, second)
	f.saveDeployment(t, deployment)
	f.post(t, "published-routes", map[string]any{
		"id": "removed-route", "name": "Removed route", "deploymentId": deployment.ID,
		"endpointIds": []string{second.Listener.ID}, "publicHost": "127.0.0.1", "publicPort": second.Listener.Connection.Port,
	}, 200)
	checkRouteStatus := func(want string) {
		t.Helper()
		code, route, raw := req(t, operatorClient(), "GET", f.srv.URL+"/api/published-routes/removed-route/resolve", "", nil)
		if code != http.StatusOK || route["status"] != want {
			t.Fatalf("route status = %v, want %s: HTTP %d %s", route["status"], want, code, raw)
		}
	}
	batch := f.create(t)
	f.post(t, "admin/fleet-batches/"+batch+"/execute", map[string]any{"stage": 0, "requestId": "configure-before-removal"}, 200)
	checkRouteStatus("queued")
	f.observe(t, second.Instance.ID, controlprotocol.ObservedConformant)
	deployment.IR.Programs = deployment.IR.Programs[:len(deployment.IR.Programs)-1]
	f.saveDeployment(t, deployment)
	check := func(pending bool) {
		t.Helper()
		preview := f.post(t, "admin/fleet-batches/preview", f.in, 200)
		for _, raw := range preview["targets"].([]any) {
			target := raw.(map[string]any)
			affected, _ := json.Marshal(target["affectedRouteIds"])
			want := `[]`
			if target["instanceId"] == "fleet-a" {
				want = `["route-fleet-a"]`
				if pending {
					want = `["removed-route","route-fleet-a"]`
				}
			} else if target["instanceId"] == "fleet-b" {
				want = `["route-fleet-b"]`
			}
			if pending && target["instanceId"] == second.Instance.ID {
				names, _ := target["affectedRouteNames"].(map[string]any)
				if names["removed-route"] != "Removed route" || names["route-fleet-a"] != "Route fleet-a" {
					t.Fatalf("removed route name missing: %v", names)
				}
			}
			if string(affected) != want {
				t.Fatalf("instance %v: got routes %s, want %s", target["instanceId"], affected, want)
			}
		}
	}
	check(true)
	removal := f.create(t)
	f.post(t, "admin/fleet-batches/"+removal+"/execute", map[string]any{"stage": 0, "requestId": "remove-listener"}, 200)
	check(true)
	f.observe(t, second.Instance.ID, controlprotocol.ObservedConformant)
	check(false)
	deployment.IR.Programs = append(deployment.IR.Programs, second)
	f.saveDeployment(t, deployment)
	checkRouteStatus("draft")
}
