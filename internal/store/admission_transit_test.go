package store

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/service"
	"strings"
	"testing"
	"time"
)

func transitAdmissionFixture(t *testing.T) (*Store, AdmissionScope, AdmissionScope, time.Time) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "db"), bytes.Repeat([]byte{19}, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	now := time.Now().UTC()
	entryScope := AdmissionScope{NodeID: "node-entry", InstanceID: "core-entry", EnrollmentEpoch: "epoch-1"}
	exitScope := AdmissionScope{NodeID: "node-exit", InstanceID: "core-exit", EnrollmentEpoch: "epoch-2"}
	entryInstance := domain.CoreInstance{ID: entryScope.InstanceID, HostID: entryScope.NodeID, AdapterID: "routeweaver/managed-xray", Version: "26.10.31-rw1"}
	exitInstance := domain.CoreInstance{ID: exitScope.InstanceID, HostID: exitScope.NodeID, AdapterID: "routeweaver/managed-xray", Version: "26.10.31-rw1"}
	entryEp := domain.ManagedEndpoint{ID: "entry1", InstanceID: entryInstance.ID, Authentication: "principals", Connection: domain.Connection{Host: "127.0.0.1", Port: 14001, Protocol: "vless", TLS: &domain.TLSOptions{Enabled: true, ServerName: "entry.example.invalid"}}}
	exitEp := domain.ManagedEndpoint{ID: "exit1", InstanceID: exitInstance.ID, Authentication: "principals", Connection: domain.Connection{Host: "127.0.0.1", Port: 14002, Protocol: "socks"}}
	entryPrincipal := domain.ServerPrincipal{SubjectID: "sub-transit", AccountID: "account", RouteID: "route", CredentialVersion: "v1", PolicyRevision: "policy", CycleID: "cycle", Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000011"}}
	exitPrincipal := domain.ServerPrincipal{SubjectID: "sub-transit", AccountID: "account", RouteID: "route", CredentialVersion: "v1", PolicyRevision: "policy", CycleID: "cycle", TransitRelay: true, Credential: domain.PrincipalCredential{Username: "sub-transit", Password: "pw-1"}}
	route := domain.PublishedRoute{ID: "route", DeploymentID: "deployment", PublicHost: "entry.example.invalid", PublicPort: 14001, Path: domain.RoutePath{ID: "path", Entry: "entry1", Exit: "exit1"}, EndpointIDs: []string{"entry1", "exit1"}}
	conn, err := domain.PublicPrincipalConnection(route, entryEp, entryPrincipal)
	if err != nil {
		t.Fatal(err)
	}
	entryIdentity := domain.DeploymentIdentity{NodeID: entryScope.NodeID, InstanceID: entryScope.InstanceID, EnrollmentEpoch: entryScope.EnrollmentEpoch, AdapterID: entryInstance.AdapterID, CoreVersion: entryInstance.Version, Generation: 1, RevisionID: "rev-entry", OperationID: "op-entry", Digest: strings.Repeat("a", 64)}
	exitIdentity := domain.DeploymentIdentity{NodeID: exitScope.NodeID, InstanceID: exitScope.InstanceID, EnrollmentEpoch: exitScope.EnrollmentEpoch, AdapterID: exitInstance.AdapterID, CoreVersion: exitInstance.Version, Generation: 1, RevisionID: "rev-exit", OperationID: "op-exit", Digest: strings.Repeat("b", 64)}
	entryManifest := domain.PublishedManifest{PolicyExpiresAt: now.Add(time.Hour), DeploymentID: "deployment", Fingerprint: strings.Repeat("c", 64), Identity: entryIdentity, Program: domain.ServerProgram{Instance: entryInstance, Listener: entryEp, Principals: []domain.ServerPrincipal{entryPrincipal}}, Routes: []domain.PublishedRoute{route}}
	exitManifest := domain.PublishedManifest{PolicyExpiresAt: now.Add(time.Hour), DeploymentID: "deployment", Fingerprint: strings.Repeat("c", 64), Identity: exitIdentity, Program: domain.ServerProgram{Instance: exitInstance, Listener: exitEp, Principals: []domain.ServerPrincipal{exitPrincipal}}, Routes: []domain.PublishedRoute{route}}

	put := func(kind, id string, v any) {
		t.Helper()
		if err := s.Put(kind, id, v); err != nil {
			t.Fatal(err)
		}
	}
	obsFor := func(id domain.DeploymentIdentity) map[string]any {
		observed := map[string]any{}
		raw, _ := json.Marshal(id)
		_ = json.Unmarshal(raw, &observed)
		observed["known"] = true
		observed["quiescent"] = true
		return map[string]any{"phase": "observed_conformant", "nativeChecked": true, "observed": observed}
	}
	put("core-instances", entryInstance.ID, entryInstance)
	put("core-instances", exitInstance.ID, exitInstance)
	put("managed-endpoints", entryEp.ID, entryEp)
	put("managed-endpoints", exitEp.ID, exitEp)
	put("agent-desired", entryInstance.ID, entryIdentity)
	put("agent-desired", exitInstance.ID, exitIdentity)
	put("published-manifests", entryIdentity.RevisionID, entryManifest)
	put("published-manifests", exitIdentity.RevisionID, exitManifest)
	put("agent-observations", entryInstance.ID, obsFor(entryIdentity))
	put("agent-observations", exitInstance.ID, obsFor(exitIdentity))
	put("instance-enrollments", entryInstance.ID, map[string]any{"scope": entryScope, "expiresAt": now.Add(time.Hour), "revoked": false})
	put("instance-enrollments", exitInstance.ID, map[string]any{"scope": exitScope, "expiresAt": now.Add(time.Hour), "revoked": false})
	if err := s.PutUser(domain.User{ID: "account", Name: "Account", Enabled: true, QuotaBytes: 1000}); err != nil {
		t.Fatal(err)
	}
	put("services", "plan", service.Plan{ID: "plan", Name: "Plan", QuotaBytes: 1000, RouteIDs: []string{"route"}, OnlineIPLimit: 1, ConnectionLimit: 1, EntryRateBPS: 4096})
	put("entitlements", "account", service.Entitlement{UserID: "account", ServiceID: "plan", StartsAt: now.Add(-time.Hour), Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}})
	put(TenantKind("account", "platform-entries"), "grant-1", admissionGrant{ID: "grant-1", UserID: "account", RouteID: "route", CredentialVersion: "v1", PublishedRouteID: "route", SubjectID: "sub-transit", DeploymentID: "deployment", Connection: conn})
	put("entry-admission-bindings", admissionBindingKey(entryScope.InstanceID, "entry1", "sub-transit", "v1"), EntryAdmissionBinding{ID: "sub-transit", InstanceID: entryScope.InstanceID, EntryID: "entry1", SubjectID: "sub-transit", UserID: "account", RouteID: "route", GrantID: "grant-1", CredentialVersion: "v1"})
	put("entry-admission-bindings", admissionBindingKey(exitScope.InstanceID, "exit1", "sub-transit", "v1"), EntryAdmissionBinding{ID: "sub-transit", InstanceID: exitScope.InstanceID, EntryID: "exit1", SubjectID: "sub-transit", UserID: "account", RouteID: "route", GrantID: "grant-1", CredentialVersion: "v1", TransitRelay: true})
	meter := MeterBinding{ID: "sub-transit", InstanceID: entryScope.InstanceID, SubjectID: "sub-transit", UserID: "account", RouteID: "route", PolicyRevision: "policy", CycleID: "cycle", MeasurementLayer: entrypolicy.MeasurementLayer, LedgerMode: "admission-budget"}
	put("meter-bindings", bindingKey(meter), meter)
	return s, entryScope, exitScope, now
}

func TestTransitRelayAdmissionEligibilityAndNoDoubleCount(t *testing.T) {
	s, entryScope, exitScope, now := transitAdmissionFixture(t)

	// Transit hop admission succeeds with nil budget and 0 rate, without occupying IP/connection slots.
	transitLease, err := s.AcquireAdmission(exitScope, AdmissionRequest{
		EntryID: "exit1", SubjectID: "sub-transit", CredentialVersion: "v1", ClientIP: "198.51.100.1", PresenceID: "p-exit-1",
	}, now)
	if err != nil || !transitLease.Allowed || transitLease.AccountID != "account" || transitLease.RouteID != "route" || transitLease.EntryRateBPS != 0 || transitLease.ByteBudget != nil {
		t.Fatalf("unexpected transit admission decision: %+v err=%v", transitLease, err)
	}

	// Renewals and final close with nonzero admittedBytes must succeed cleanly.
	renewed, err := s.AcquireAdmission(exitScope, AdmissionRequest{
		EntryID: "exit1", SubjectID: "sub-transit", CredentialVersion: "v1", ClientIP: "198.51.100.1", PresenceID: "p-exit-1", AdmittedBytes: 512,
	}, now.Add(time.Second))
	if err != nil || !renewed.Allowed {
		t.Fatalf("transit renewal with nonzero admittedBytes failed: %+v err=%v", renewed, err)
	}
	closed, err := s.AcquireAdmission(exitScope, AdmissionRequest{
		EntryID: "exit1", SubjectID: "sub-transit", CredentialVersion: "v1", ClientIP: "198.51.100.1", PresenceID: "p-exit-1", AdmittedBytes: 512, Final: true,
	}, now.Add(2*time.Second))
	if err != nil || closed.Allowed || closed.Reason != "presence-closed" {
		t.Fatalf("transit final close failed: %+v err=%v", closed, err)
	}

	// Re-acquire transit lease and confirm entry hop still allows its own distinct IP/connection slot.
	transitActive, err := s.AcquireAdmission(exitScope, AdmissionRequest{
		EntryID: "exit1", SubjectID: "sub-transit", CredentialVersion: "v1", ClientIP: "198.51.100.1", PresenceID: "p-exit-2",
	}, now.Add(3*time.Second))
	if err != nil || !transitActive.Allowed {
		t.Fatalf("transit lease re-acquire failed: %+v err=%v", transitActive, err)
	}
	entryLease, err := s.AcquireAdmission(entryScope, AdmissionRequest{
		EntryID: "entry1", SubjectID: "sub-transit", CredentialVersion: "v1", ClientIP: "203.0.113.5", PresenceID: "p-entry-1",
	}, now.Add(3*time.Second))
	if err != nil || !entryLease.Allowed || entryLease.EntryRateBPS != 4096 || entryLease.ByteBudget == nil {
		t.Fatalf("entry lease blocked by transit lease (double-counted): %+v err=%v", entryLease, err)
	}
	status, err := s.AdmissionStatus("account", now.Add(3*time.Second))
	if err != nil || status.ActiveStreams != 1 || len(status.OnlineIPs) != 1 || status.OnlineIPs[0] != "203.0.113.5" {
		t.Fatalf("transit lease leaked into admission status: %+v err=%v", status, err)
	}

	// Quota source proof passes cleanly with both entry and transit bindings present.
	proof := quotaRead(t, s, now.Add(3*time.Second))
	if !proof.Available || len(proof.RouteIDs) != 1 || proof.RouteIDs[0] != "route" {
		t.Fatalf("quota source proof rejected valid transit binding: %+v", proof)
	}

	// Denies when grant is revoked.
	var grant admissionGrant
	if err := s.TenantGet("account", "platform-entries", "grant-1", &grant); err != nil {
		t.Fatal(err)
	}
	grant.Revoked = true
	if err := s.TenantPut("account", "platform-entries", "grant-1", grant); err != nil {
		t.Fatal(err)
	}
	revoked, err := s.AcquireAdmission(exitScope, AdmissionRequest{
		EntryID: "exit1", SubjectID: "sub-transit", CredentialVersion: "v1", ClientIP: "198.51.100.1", PresenceID: "p-exit-3",
	}, now.Add(4*time.Second))
	if err != nil || revoked.Allowed || revoked.Reason != "credential-revoked" {
		t.Fatalf("revoked transit grant was not denied: %+v err=%v", revoked, err)
	}
	grant.Revoked = false
	if err := s.TenantPut("account", "platform-entries", "grant-1", grant); err != nil {
		t.Fatal(err)
	}

	// Denies when entry hop observation disappears (deployment unverified).
	if err := s.Put("agent-observations", entryScope.InstanceID, map[string]any{"phase": "applying"}); err != nil {
		t.Fatal(err)
	}
	unapplied, err := s.AcquireAdmission(exitScope, AdmissionRequest{
		EntryID: "exit1", SubjectID: "sub-transit", CredentialVersion: "v1", ClientIP: "198.51.100.1", PresenceID: "p-exit-4",
	}, now.Add(5*time.Second))
	if err != nil || unapplied.Allowed || unapplied.Reason != "deployment-unverified" {
		t.Fatalf("unapplied entry hop allowed transit admission: %+v err=%v", unapplied, err)
	}
	_ = context.Background()
}
