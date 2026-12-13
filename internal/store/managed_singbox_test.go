package store_test

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/observability"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

func TestManagedSingBoxStoreAdmissionAndNodeObservations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	key := bytes.Repeat([]byte{23}, 32)
	s, err := store.Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Now().UTC()
	scope := store.AdmissionScope{NodeID: "node", InstanceID: "instance", EnrollmentEpoch: "enrollment"}
	if err := s.Put("hosts", "node", domain.Host{ID: "node", Name: "Node"}); err != nil {
		t.Fatal(err)
	}
	instance := domain.CoreInstance{
		ID:        scope.InstanceID,
		HostID:    scope.NodeID,
		AdapterID: domain.ServerAdapterManagedSingBox,
		Version:   entrypolicy.TerminalManagedSingBoxRuntime,
	}
	if err := s.Put("core-instances", scope.InstanceID, instance); err != nil {
		t.Fatal(err)
	}
	obsState, err := s.ConfigureNodeObservations("node", suspensionConfig(now))
	if err != nil {
		t.Fatalf("expected managed-sing-box to qualify host for suspend-managed policy, got %v", err)
	}

	if err := s.Put("instance-enrollments", scope.InstanceID, map[string]any{"scope": scope, "expiresAt": now.Add(time.Hour), "revoked": false}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutUser(domain.User{ID: "account", Name: "Account", Enabled: true, QuotaBytes: 1000}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("services", "plan", service.Plan{ID: "plan", Name: "Plan", QuotaBytes: 1000, RouteIDs: []string{"route"}, OnlineIPLimit: 1, EntryRateBPS: 2048}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("entitlements", "account", service.Entitlement{UserID: "account", ServiceID: "plan", StartsAt: now.Add(-time.Hour), Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("managed-endpoints", "entry1", domain.ManagedEndpoint{ID: "entry1", InstanceID: scope.InstanceID}); err != nil {
		t.Fatal(err)
	}

	// Legacy non-published grant must be rejected on managed sing-box.
	if err := s.TenantPut("account", "platform-entries", "legacy-grant", map[string]any{
		"id": "legacy-grant", "userId": "account", "routeId": "route", "credentialVersion": "v1", "revoked": false,
	}); err != nil {
		t.Fatal(err)
	}
	err = s.SetEntryAdmissionBinding(store.EntryAdmissionBinding{
		ID: "entry1", InstanceID: scope.InstanceID, EntryID: "entry1", SubjectID: "subject", UserID: "account", RouteID: "route", GrantID: "legacy-grant", CredentialVersion: "v1",
	})
	if err == nil {
		t.Fatal("legacy non-published grant bypassed managed sing-box binding guard")
	}

	// Valid published grant + verified manifest enables admission on managed sing-box.
	listener := domain.ManagedEndpoint{
		ID: "entry1", InstanceID: scope.InstanceID, Name: "Hysteria2",
		Authentication: "principals",
		Connection: domain.Connection{
			Host: "127.0.0.1", Port: 8443, Protocol: "hysteria2",
			TLS: &domain.TLSOptions{Enabled: true, ServerName: "hy2.example"},
		},
	}
	program := domain.ServerProgram{
		Instance:      instance,
		Listener:      listener,
		DefaultAction: domain.ActionRef{Kind: "direct"},
		Principals: []domain.ServerPrincipal{{
			SubjectID:         "subject",
			AccountID:         "account",
			RouteID:           "route",
			CredentialVersion: "v1",
			Credential:        domain.PrincipalCredential{Password: "test-hysteria2-pass"},
		}},
	}
	manifest := domain.PublishedManifest{
		Identity: domain.DeploymentIdentity{
			NodeID: scope.NodeID, InstanceID: scope.InstanceID, EnrollmentEpoch: scope.EnrollmentEpoch,
			AdapterID: render.ServerAdapterManagedSingBox, CoreVersion: entrypolicy.TerminalManagedSingBoxRuntime,
			RevisionID: "rev-sb", OperationID: "op-sb", Digest: "digest-sb", Generation: 1,
		},
		DeploymentID:    "dep-sb",
		Fingerprint:     "fp-sb",
		PolicyExpiresAt: now.Add(time.Hour),
		Program:         program,
		Routes: []domain.PublishedRoute{{
			ID:           "route",
			Name:         "Route",
			DeploymentID: "dep-sb",
			EndpointIDs:  []string{"entry1"},
			Path: domain.RoutePath{
				ID:    "path1",
				Entry: "entry1",
				Exit:  "entry1",
			},
			PublicHost: "127.0.0.1",
			PublicPort: 8443,
		}},
	}
	expectedConn, _, err := domain.ResolvePublishedPrincipal(manifest, "subject", "account", "route", "v1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.TenantPut("account", "platform-entries", "pub-grant", map[string]any{
		"id": "pub-grant", "userId": "account", "routeId": "route", "publishedRouteId": "route",
		"subjectId": "subject", "deploymentId": "dep-sb", "credentialVersion": "v1", "revoked": false,
		"connection": expectedConn,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEntryAdmissionBinding(store.EntryAdmissionBinding{
		ID: "entry1", InstanceID: scope.InstanceID, EntryID: "entry1", SubjectID: "subject", UserID: "account", RouteID: "route", GrantID: "pub-grant", CredentialVersion: "v1",
	}); err != nil {
		t.Fatalf("valid published managed-sing-box binding rejected: %v", err)
	}
	if err := s.Put("published-manifests", "rev-sb", manifest); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("agent-observations", scope.InstanceID, map[string]any{
		"phase": "observed_conformant", "nativeChecked": true, "recoveryRequired": false,
		"observed": map[string]any{
			"nodeId": scope.NodeID, "instanceId": scope.InstanceID, "enrollmentEpoch": scope.EnrollmentEpoch,
			"adapterId": render.ServerAdapterManagedSingBox, "coreVersion": entrypolicy.TerminalManagedSingBoxRuntime,
			"revisionId": "rev-sb", "operationId": "op-sb", "digest": "digest-sb", "generation": "1",
			"known": true, "quiescent": true, "observedAt": now,
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Unknown provider usage is fail-open, while confirmed exhaustion still blocks admission.
	if _, err := s.RecordNodeProviderStatement("node", observability.StatementInput{
		CycleID: "cycle", UsedBytes: 1000000000, ObservedAt: now, Reference: "exhausted-statement",
	}, "operator", now); err != nil {
		t.Fatal(err)
	}
	blocked, err := s.AcquireAdmission(scope, store.AdmissionRequest{
		EntryID: "entry1", SubjectID: "subject", CredentialVersion: "v1", ClientIP: "192.0.2.50", PresenceID: "p1",
	}, now)
	if err != nil || blocked.Allowed || blocked.Reason != "provider-exhausted" {
		t.Fatalf("expected provider-exhausted denial on managed-sing-box host, got %+v err=%v", blocked, err)
	}

	// Switch provider exhaustion action to advisory so active allowance permits admission.
	adv := suspensionConfig(now)
	adv.Revision = obsState.Config.Revision
	adv.Provider.ExhaustionAction = "advisory"
	if _, err := s.ConfigureNodeObservations("node", adv); err != nil {
		t.Fatal(err)
	}

	decision, err := s.AcquireAdmission(scope, store.AdmissionRequest{
		EntryID: "entry1", SubjectID: "subject", CredentialVersion: "v1", ClientIP: "192.0.2.50", PresenceID: "p1",
	}, now)
	if err != nil || !decision.Allowed || decision.AccountID != "account" || decision.EntryRateBPS != 2048 {
		t.Fatalf("managed sing-box admission failed: %+v err=%v", decision, err)
	}
	denied, err := s.AcquireAdmission(scope, store.AdmissionRequest{
		EntryID: "entry1", SubjectID: "subject", CredentialVersion: "v1", ClientIP: "192.0.2.51", PresenceID: "p2",
	}, now)
	if err != nil || denied.Allowed || denied.Reason != "ip-limit" {
		t.Fatalf("managed sing-box IP limit did not deny second IP: %+v err=%v", denied, err)
	}
}
