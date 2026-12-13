package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/auth"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

func r4AdminReq(t *testing.T, h http.Handler, method, path string, body any, headers ...[2]string) (int, map[string]any, string) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Authorization", "Bearer "+subscriptionTestAdmin)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, kv := range headers {
		req.Header.Set(kv[0], kv[1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	raw := rec.Body.String()
	var parsed map[string]any
	_ = json.Unmarshal([]byte(raw), &parsed)
	return rec.Code, parsed, raw
}

func r4SeedUser(t *testing.T, s *store.Store, id string, enabled, disabled bool, routeIDs []string, startsAt time.Time) {
	t.Helper()
	if err := s.Put("users", id, domain.User{ID: id, Name: id, Enabled: enabled}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("accounts", id, store.Account{ID: id, Name: id, Role: "user", Disabled: disabled}); err != nil {
		t.Fatal(err)
	}
	svcID := "svc-" + id
	if err := s.Put("services", svcID, service.Plan{
		ID:       svcID,
		Name:     svcID,
		RouteIDs: routeIDs,
		Cycle:    service.CyclePolicy{Mode: "none", Timezone: "UTC+8"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("entitlements", id, service.Entitlement{
		UserID:    id,
		ServiceID: svcID,
		StartsAt:  startsAt,
		Cycle:     service.CyclePolicy{Mode: "none", Timezone: "UTC+8"},
	}); err != nil {
		t.Fatal(err)
	}
}

// P0 #1: compileInstanceDeployment must exclude disabled/revoked/de-authorized principals
// and deployInstanceDeployments must commit with CompareServicePolicyAndGenerateRecords.
func TestR4CompileInstanceDeploymentFiltersInactivePrincipals(t *testing.T) {
	s := subscriptionTestStore(t)
	h := NewWithOptions(s, render.Default(), Options{AdminToken: subscriptionTestAdmin})

	host := domain.Host{ID: "r4-h1", Name: "R4 Host", Address: "198.51.100.11"}
	inst := domain.CoreInstance{
		ID: "r4-i1", HostID: host.ID, Name: "R4 Core",
		AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion,
	}
	ep := domain.ManagedEndpoint{
		ID: "r4-ep1", Name: "R4 Entry", InstanceID: inst.ID, Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: host.Address, Port: 443},
	}
	fp := domain.ForwardingPath{
		ID: "r4-fp1", Name: "R4 Path", Enabled: true, Exposure: domain.ForwardingPathExposurePublic,
		Hops: []domain.ForwardingPathHop{{
			Kind:       domain.PublishedHopManaged,
			EndpointID: ep.ID,
			Principals: []domain.ServerPrincipal{
				{
					SubjectID: "sub-active", AccountID: "u-active", RouteID: "r4-fp1", CredentialVersion: "v1",
					Credential: domain.PrincipalCredential{UUID: "11111111-1111-4111-8111-111111111111"},
				},
				{
					SubjectID: "sub-disabled", AccountID: "u-disabled", RouteID: "r4-fp1", CredentialVersion: "v1",
					Credential: domain.PrincipalCredential{UUID: "22222222-2222-4222-8222-222222222222"},
				},
				{
					SubjectID: "sub-revoked", AccountID: "u-revoked", RouteID: "r4-fp1", CredentialVersion: "v1",
					Credential: domain.PrincipalCredential{UUID: "33333333-3333-4333-8333-333333333333"},
				},
			},
		}},
	}
	for _, rec := range []struct {
		kind, id string
		val      any
	}{
		{"hosts", host.ID, host},
		{"core-instances", inst.ID, inst},
		{"managed-endpoints", ep.ID, ep},
		{"forwarding-paths", fp.ID, fp},
		{"published-routes", fp.ID, fp.ToPublishedRoute()},
	} {
		if err := s.Put(rec.kind, rec.id, rec.val); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().UTC().Add(-time.Hour)
	r4SeedUser(t, s, "u-active", true, false, []string{fp.ID}, past)
	r4SeedUser(t, s, "u-disabled", true, true, []string{fp.ID}, past)
	r4SeedUser(t, s, "u-revoked", true, false, []string{fp.ID}, past)

	for _, g := range []PublicEntryGrant{
		{ID: "g-active", UserID: "u-active", RouteID: fp.ID, PublishedRouteID: fp.ID, SubjectID: "sub-active", CredentialVersion: "v1"},
		{ID: "g-disabled", UserID: "u-disabled", RouteID: fp.ID, PublishedRouteID: fp.ID, SubjectID: "sub-disabled", CredentialVersion: "v1"},
		{ID: "g-revoked", UserID: "u-revoked", RouteID: fp.ID, PublishedRouteID: fp.ID, SubjectID: "sub-revoked", CredentialVersion: "v1", Revoked: true},
	} {
		if err := s.TenantPut(g.UserID, "platform-entries", g.ID, g); err != nil {
			t.Fatal(err)
		}
	}

	code, _, raw := r4AdminReq(t, h, "POST", "/api/agent/enrollments", map[string]any{
		"nodeId": host.ID, "instanceId": inst.ID, "expiresAt": time.Now().UTC().Add(24 * time.Hour),
	})
	if code != 201 {
		t.Fatalf("enroll failed: %d %s", code, raw)
	}

	code, preview, raw := r4AdminReq(t, h, "GET", "/api/instance-deployments/"+inst.ID+"/preview", nil)
	if code != 200 {
		t.Fatalf("preview failed: %d %s", code, raw)
	}
	paths := preview["paths"].([]any)
	p0 := paths[0].(map[string]any)
	if int(p0["principalCount"].(float64)) != 1 {
		t.Fatalf("expected exactly 1 active principal, got %v (%s)", p0["principalCount"], raw)
	}
	if strings.Contains(raw, "22222222-2222-4222-8222-222222222222") || strings.Contains(raw, "33333333-3333-4333-8333-333333333333") {
		t.Fatalf("disabled or revoked principal leaked into preview: %s", raw)
	}
	fpDigest := preview["fingerprint"].(string)

	// Deploy should succeed with ServicePolicyFence for u-active.
	code, deployResp, raw := r4AdminReq(t, h, "POST", "/api/instance-deployments/deploy", map[string]any{
		"operationId":          "op_r4_active_1",
		"expectedFingerprints": map[string]string{inst.ID: fpDigest},
		"leaseSeconds":         300,
		"accessAllowed":        true,
		"quotaCertain":         true,
	})
	if code != 200 || deployResp["status"] != "publication-accepted" {
		t.Fatalf("expected publication-accepted, got %d %s", code, raw)
	}
}

// P1 #2 & #3: provisionForwardingPathPrincipals must not persist global domain.Node
// or ephemeral hop_* template connectors back onto fp.Hops[i].Connectors, and must
// return 404 from siblingRawByID when target path is absent.
func TestR4ProvisionForwardingPathPrincipalsConnectorFilteringAndMissingPath(t *testing.T) {
	s := subscriptionTestStore(t)
	h := NewWithOptions(s, render.Default(), Options{AdminToken: subscriptionTestAdmin})

	h1 := domain.Host{ID: "r4-fp-h1", Name: "H1", Address: "198.51.100.21"}
	h2 := domain.Host{ID: "r4-fp-h2", Name: "H2", Address: "198.51.100.22"}
	i1 := domain.CoreInstance{ID: "r4-fp-i1", HostID: h1.ID, Name: "I1", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	i2 := domain.CoreInstance{ID: "r4-fp-i2", HostID: h2.ID, Name: "I2", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	ep1 := domain.ManagedEndpoint{ID: "r4-fp-ep1", Name: "EP1", InstanceID: i1.ID, Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: h1.Address, Port: 443, TLS: &domain.TLSOptions{Enabled: true, ServerName: "fp1.example.com"}}}
	ep2 := domain.ManagedEndpoint{ID: "r4-fp-ep2", Name: "EP2", InstanceID: i2.ID, Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: h2.Address, Port: 8443, TLS: &domain.TLSOptions{Enabled: true, ServerName: "fp2.example.com"}}}
	extNode := domain.Node{
		ID:       "global-ext-node",
		Name:     "Global Exit",
		Protocol: "trojan",
		Host:     "203.0.113.55",
		Port:     443,
		Password: "super-secret-node-password",
	}
	fp := domain.ForwardingPath{
		ID: "r4-fp-chain", Name: "Chain Path", Enabled: true, Exposure: domain.ForwardingPathExposurePublic,
		Hops: []domain.ForwardingPathHop{
			{
				Kind:       domain.PublishedHopManaged,
				EndpointID: ep1.ID,
				Connectors: []domain.ServerConnector{
					{ID: "hop-owned-conn", Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 1080}},
				},
			},
			{
				Kind:          domain.PublishedHopManaged,
				EndpointID:    ep2.ID,
				DefaultAction: domain.ActionRef{Kind: "forward", Ref: extNode.ID},
			},
		},
	}
	for _, rec := range []struct {
		kind, id string
		val      any
	}{
		{"hosts", h1.ID, h1},
		{"hosts", h2.ID, h2},
		{"core-instances", i1.ID, i1},
		{"core-instances", i2.ID, i2},
		{"managed-endpoints", ep1.ID, ep1},
		{"managed-endpoints", ep2.ID, ep2},
		{"nodes", extNode.ID, extNode},
		{"forwarding-paths", fp.ID, fp},
		{"published-routes", fp.ID, fp.ToPublishedRoute()},
	} {
		if err := s.Put(rec.kind, rec.id, rec.val); err != nil {
			t.Fatal(err)
		}
	}
	r4SeedUser(t, s, "u-chain", true, false, []string{fp.ID}, time.Now().UTC().Add(-time.Hour))

	// Missing path must return 404.
	code, _, raw := r4AdminReq(t, h, "POST", "/api/forwarding-paths/does-not-exist/principals", map[string]any{
		"accountId": "u-chain", "credentialVersion": "v1",
	})
	if code != 404 {
		t.Fatalf("expected 404 for missing path, got %d %s", code, raw)
	}

	// Provision principal on 2-hop chain.
	code, _, raw = r4AdminReq(t, h, "POST", "/api/forwarding-paths/"+fp.ID+"/principals", map[string]any{
		"accountId": "u-chain", "credentialVersion": "v1",
	})
	if code != 200 && code != 201 {
		t.Fatalf("provision principals failed: %d %s", code, raw)
	}

	var saved domain.ForwardingPath
	if err := s.Get("forwarding-paths", fp.ID, &saved); err != nil {
		t.Fatal(err)
	}
	hasOwned, hasTransit := false, false
	for _, c := range saved.Hops[0].Connectors {
		if c.ID == "hop-owned-conn" {
			hasOwned = true
		}
		if strings.HasPrefix(c.ID, "transit_") {
			hasTransit = true
		}
		if strings.HasPrefix(c.ID, "hop_") {
			t.Fatalf("ephemeral hop_* connector persisted onto hop 0: %+v", c)
		}
		if c.ID == extNode.ID {
			t.Fatalf("global node connector persisted onto hop 0: %+v", c)
		}
	}
	if !hasOwned || !hasTransit {
		t.Fatalf("expected hop-owned and transit_* connectors on hop 0, got %+v", saved.Hops[0].Connectors)
	}
	for _, c := range saved.Hops[1].Connectors {
		if c.ID == extNode.ID {
			t.Fatalf("global domain.Node %q must not be persisted onto hop 1 connectors: %+v", extNode.ID, c)
		}
		if strings.HasPrefix(c.ID, "hop_") {
			t.Fatalf("ephemeral hop_* connector persisted onto hop 1: %+v", c)
		}
	}
}

// P1 #4: On action == "stop" (accessAllowed == false), deployInstanceDeployments
// must allow len(compiled.IR.Programs) == 0, preserve baseline EntryFile/Artifacts,
// and skip writing published-manifests.
func TestR4DeployInstanceDeploymentsStopAllowsEmptyProgramsAndSkipsManifest(t *testing.T) {
	s := subscriptionTestStore(t)
	h := NewWithOptions(s, render.Default(), Options{AdminToken: subscriptionTestAdmin})

	host := domain.Host{ID: "r4-stop-h1", Name: "Stop Host", Address: "198.51.100.31"}
	inst := domain.CoreInstance{
		ID: "r4-stop-i1", HostID: host.ID, Name: "Stop Core",
		AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion,
	}
	if err := s.Put("hosts", host.ID, host); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("core-instances", inst.ID, inst); err != nil {
		t.Fatal(err)
	}
	code, enrollResp, raw := r4AdminReq(t, h, "POST", "/api/agent/enrollments", map[string]any{
		"nodeId": host.ID, "instanceId": inst.ID, "expiresAt": time.Now().UTC().Add(24 * time.Hour),
	})
	if code != 201 {
		t.Fatalf("enroll failed: %d %s", code, raw)
	}
	scopeMap := enrollResp["scope"].(map[string]any)
	baselineArtifacts := []domain.Artifact{{Path: "custom.json", Content: "{}"}}
	baselineDigest, _ := controlprotocol.ArtifactDigest(baselineArtifacts)
	if err := s.Put("agent-desired", inst.ID, controlprotocol.Desired{
		Action: "configure",
		Scope: controlprotocol.Scope{
			NodeID:          scopeMap["nodeId"].(string),
			InstanceID:      scopeMap["instanceId"].(string),
			EnrollmentEpoch: scopeMap["enrollmentEpoch"].(string),
		},
		Generation: 1,
		RevisionID: "rev_baseline_1",
		EntryFile:  "custom.json",
		Artifacts:  baselineArtifacts,
		Digest:     baselineDigest,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("instance-owners", inst.ID, instanceOwner{
		DeploymentID: domain.InstanceDeploymentID(inst.ID),
	}); err != nil {
		t.Fatal(err)
	}

	code, deployResp, raw := r4AdminReq(t, h, "POST", "/api/instance-deployments/deploy", map[string]any{
		"operationId":          "op_r4_stop_1",
		"expectedFingerprints": map[string]string{inst.ID: ""},
		"leaseSeconds":         300,
		"accessAllowed":        false,
		"quotaCertain":         true,
	})
	if code != 200 || deployResp["status"] != "publication-accepted" {
		t.Fatalf("expected stop publication-accepted, got %d %s", code, raw)
	}
	var desired controlprotocol.Desired
	if err := s.Get("agent-desired", inst.ID, &desired); err != nil {
		t.Fatal(err)
	}
	if desired.Action != "stop" || desired.EntryFile != "custom.json" || len(desired.Artifacts) != 1 {
		t.Fatalf("unexpected stop desired state: %+v", desired)
	}
	var manifest domain.PublishedManifest
	if err := s.Get("published-manifests", desired.RevisionID, &manifest); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("stop must not write published-manifests, got err=%v", err)
	}
}

// P1 #5: Editing a managed-endpoint referenced as a fallback target by another listener
// must be rejected if the edit moves it to another instance or switches it to non-TCP.
func TestR4EndpointEditValidatesIncomingFallbackReferences(t *testing.T) {
	s := subscriptionTestStore(t)
	h := NewWithOptions(s, render.Default(), Options{AdminToken: subscriptionTestAdmin})

	host := domain.Host{ID: "r4-fb-h1", Name: "FB Host", Address: "198.51.100.41"}
	i1 := domain.CoreInstance{ID: "r4-fb-i1", HostID: host.ID, Name: "Core 1", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	i2 := domain.CoreInstance{ID: "r4-fb-i2", HostID: host.ID, Name: "Core 2", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	targetEP := domain.ManagedEndpoint{
		ID: "r4-fb-target", Name: "Target", InstanceID: i1.ID,
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 8080},
	}
	sourceEP := domain.ManagedEndpoint{
		ID: "r4-fb-source", Name: "Source", InstanceID: i1.ID, FallbackListenerID: targetEP.ID,
		Connection: domain.Connection{Protocol: "vless", Host: host.Address, Port: 443},
	}
	for _, rec := range []struct {
		kind, id string
		val      any
	}{
		{"hosts", host.ID, host},
		{"core-instances", i1.ID, i1},
		{"core-instances", i2.ID, i2},
		{"managed-endpoints", targetEP.ID, targetEP},
		{"managed-endpoints", sourceEP.ID, sourceEP},
	} {
		if err := s.Put(rec.kind, rec.id, rec.val); err != nil {
			t.Fatal(err)
		}
	}

	// Fetch revisionToken of targetEP via /reveal.
	revCode, opened, revRaw := r4AdminReq(t, h, "GET", "/api/managed-endpoints/"+targetEP.ID+"/reveal", nil)
	if revCode != 200 {
		t.Fatalf("reveal targetEP failed: %d %s", revCode, revRaw)
	}
	rev, _ := opened["revisionToken"].(string)
	if rev == "" {
		t.Fatalf("missing revisionToken for targetEP: %s", revRaw)
	}

	// Moving targetEP to i2 must fail with 400 because sourceEP references it as fallback.
	moved := targetEP
	moved.InstanceID = i2.ID
	code, _, raw := r4AdminReq(t, h, "POST", "/api/managed-endpoints/"+targetEP.ID+"/impact", moved, [2]string{"If-Match", rev})
	if code != 400 {
		t.Fatalf("expected 400 when moving fallback target to another instance, got %d %s", code, raw)
	}
}

// P1 #6 & #7: Atomic enrollment fencing, storeError 500 on internal DB errors,
// AcceptCounterBatch conflict vs internal error, and GET /agent/instances/{id}/state error handling.
func TestR4AgentEnrollmentFencingAndErrorStatusCodes(t *testing.T) {
	s := subscriptionTestStore(t)
	h := NewWithOptions(s, render.Default(), Options{AdminToken: subscriptionTestAdmin})

	host := domain.Host{ID: "r4-ag-h1", Name: "Agent Host", Address: "198.51.100.51"}
	inst := domain.CoreInstance{ID: "r4-ag-i1", HostID: host.ID, Name: "Agent Core", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	if err := s.Put("hosts", host.ID, host); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("core-instances", inst.ID, inst); err != nil {
		t.Fatal(err)
	}

	// Enroll succeeds when host-enrollments/<nodeId> is absent.
	code, enrollResp, raw := r4AdminReq(t, h, "POST", "/api/agent/enrollments", map[string]any{
		"nodeId": host.ID, "instanceId": inst.ID, "expiresAt": time.Now().UTC().Add(24 * time.Hour),
	})
	if code != 201 {
		t.Fatalf("initial enrollment failed: %d %s", code, raw)
	}
	agentToken := enrollResp["token"].(string)
	scopeMap := enrollResp["scope"].(map[string]any)

	// Sequence gap on AcceptCounterBatch must return 409.
	batch := controlprotocol.MeterBatch{
		Scope: controlprotocol.Scope{
			NodeID:          scopeMap["nodeId"].(string),
			InstanceID:      scopeMap["instanceId"].(string),
			EnrollmentEpoch: scopeMap["enrollmentEpoch"].(string),
		},
		StreamEpoch: "stream1",
		Sequence:    5,
		Samples: []controlprotocol.MeterSample{{
			SampleID: "s1", CounterEpoch: "c1", SubjectID: "sub1", RouteID: "r1",
			PolicyRevision: "p1", CycleID: "cy1", MeasurementLayer: "entry_payload",
			CumulativeBytes: 100, ObservedAt: time.Now().UTC(),
		}},
	}
	rawBatch, _ := json.Marshal(batch)
	sum := sha256.Sum256(rawBatch)
	batch.Digest = hex.EncodeToString(sum[:])
	bodyBytes, _ := json.Marshal(batch)
	usageReq := httptest.NewRequest("POST", "/api/agent/instances/"+inst.ID+"/meter-batches", bytes.NewReader(bodyBytes))
	usageReq.Header.Set("Authorization", "Bearer "+agentToken)
	usageReq.Header.Set("X-RouteWeaver-Node", scopeMap["nodeId"].(string))
	usageReq.Header.Set("X-RouteWeaver-Enrollment", scopeMap["enrollmentEpoch"].(string))
	usageReq.Header.Set("Content-Type", "application/json")
	usageRec := httptest.NewRecorder()
	h.ServeHTTP(usageRec, usageReq)
	if usageRec.Code != 409 {
		t.Fatalf("expected 409 for meter sequence gap, got %d %s", usageRec.Code, usageRec.Body.String())
	}

	// Host enrollment present -> 409.
	if err := s.Put("host-enrollments", host.ID, hostEnrollment{NodeID: host.ID, TokenDigest: auth.Digest("tok")}); err != nil {
		t.Fatal(err)
	}
	code, _, raw = r4AdminReq(t, h, "POST", "/api/agent/enrollments", map[string]any{
		"nodeId": host.ID, "instanceId": inst.ID, "expiresAt": time.Now().UTC().Add(24 * time.Hour),
	})
	if code != 409 {
		t.Fatalf("expected 409 when host-enrollment exists, got %d %s", code, raw)
	}

	// Closed DB -> 500 with sanitized error on storeError and agent state.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	code, _, raw = r4AdminReq(t, h, "GET", "/api/agent/instances/"+inst.ID+"/state", nil)
	if code != 500 {
		t.Fatalf("expected 500 on closed DB for agent state, got %d %s", code, raw)
	}
	code, _, raw = r4AdminReq(t, h, "POST", "/api/agent/enrollments", map[string]any{
		"nodeId": host.ID, "instanceId": inst.ID, "expiresAt": time.Now().UTC().Add(24 * time.Hour),
	})
	if code != 500 || !strings.Contains(raw, "internal server error") {
		t.Fatalf("expected sanitized 500 on closed DB for enrollment, got %d %s", code, raw)
	}
}

// P1 #8: outputAccessReadiness must check EffectivePolicy when len(PlatformDependencies) == 0
// and reject when policy.Status == "not-started".
func TestR4OutputAccessReadinessBlocksNotStartedWithoutPlatformDeps(t *testing.T) {
	s := subscriptionTestStore(t)
	srv := &server{s: s}

	futureStart := time.Now().UTC().Add(24 * time.Hour)
	r4SeedUser(t, s, "u-future", true, false, nil, futureStart)

	state, err := srv.outputAccessReadiness("u-future", Output{ID: "out-1"})
	if !errors.Is(err, errOutputAccessUnavailable) || state != "" {
		t.Fatalf("expected errOutputAccessUnavailable for not-started policy, got state=%q err=%v", state, err)
	}

	// Active policy should be ready.
	r4SeedUser(t, s, "u-now", true, false, nil, time.Now().UTC().Add(-time.Hour))
	state, err = srv.outputAccessReadiness("u-now", Output{ID: "out-2"})
	if err != nil || state != outputAccessReady {
		t.Fatalf("expected outputAccessReady for active policy, got state=%q err=%v", state, err)
	}
}

// P1 #10: runNetworkMonitorBatch must still clear StartedAt, defer NextCheckAt, and
// persist the round even when blockNetworkBudget returns an error.
func TestR4NetworkMonitorBatchPersistsRoundWhenBlockBudgetFails(t *testing.T) {
	s := subscriptionTestStore(t)
	host := domain.Host{ID: "r4-nm-h1", Name: "NM Host", Address: "8.8.8.8"}
	if err := s.Put("hosts", host.ID, host); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	due := now.Add(-time.Minute)
	mon := networkMonitor{
		HostID:          host.ID,
		Enabled:         true,
		Protocol:        "tcp",
		Port:            443,
		IntervalMinutes: 5,
		Target:          "8.8.8.8",
		Revision:        1,
		NextCheckAt:     &due,
	}
	if err := s.Put(networkMonitorKind, host.ID, mon); err != nil {
		t.Fatal(err)
	}
	rlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Corrupt network-monitor-budget after reserveNetworkBudget succeeds so blockNetworkBudget fails.
		_ = s.Put("network-monitor-budget", "globalping", "corrupt-budget-record")
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer rlServer.Close()

	g := &globalpingClient{
		base:   rlServer.URL,
		client: rlServer.Client(),
		now:    func() time.Time { return now },
	}
	err := runNetworkMonitorBatch(context.Background(), s, g, now)
	if err == nil {
		t.Fatalf("expected budget persistence error to be returned")
	}
	var updated networkMonitor
	if err := s.Get(networkMonitorKind, host.ID, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.StartedAt != nil {
		t.Fatalf("expected StartedAt to be cleared despite budget error, got %v", updated.StartedAt)
	}
	if updated.NextCheckAt == nil || !updated.NextCheckAt.After(now) {
		t.Fatalf("expected NextCheckAt to be deferred, got %v", updated.NextCheckAt)
	}
	if len(updated.History) != 1 {
		t.Fatalf("expected round to be persisted in History, got %d", len(updated.History))
	}
}
