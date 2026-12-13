package httpapi

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/auth"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

func TestInstanceDeploymentHeartbeatWriterFenceConflictNeverReturnsPolicyRefresh(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.db"), bytes.Repeat([]byte{21}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	adminToken := strings.Repeat("ab", 16)
	h := &server{s: s, opts: Options{AdminToken: adminToken}}

	now := time.Now().UTC().Truncate(time.Second)
	userID := "user-fence"
	routeID := "fp-fence"
	instanceID := "inst-fence"
	deploymentID := "instdeploy_inst-fence"
	revisionID := "rev_fence_1"
	subjectID := "subj_fence_1"
	tokenDigest := auth.Digest("agent-token-fence")

	if err := s.Put("users", userID, domain.User{ID: userID, Name: "Fence User", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("forwarding-paths", routeID, domain.ForwardingPath{
		ID:       routeID,
		Name:     "Fence Path",
		Exposure: domain.ForwardingPathExposurePublic,
		Enabled:  true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("published-routes", routeID, domain.PublishedRoute{
		ID:           routeID,
		Name:         "Fence Path",
		DeploymentID: domain.PathDeploymentID(routeID),
		EndpointIDs:  []string{"ep-1"},
	}); err != nil {
		t.Fatal(err)
	}
	routeIDs := []string{routeID}
	if err := s.Put("entitlements", userID, service.Entitlement{
		UserID:           userID,
		StartsAt:         now.Add(-time.Hour),
		RouteIDsOverride: &routeIDs,
		Cycle:            service.CyclePolicy{Mode: "none"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(store.TenantKind(userID, "platform-entries"), "entry-1", PublicEntryGrant{
		ID:               "entry-1",
		UserID:           userID,
		RouteID:          routeID,
		PublishedRouteID: routeID,
		SubjectID:        subjectID,
	}); err != nil {
		t.Fatal(err)
	}

	enrollment := Enrollment{
		Scope:       controlprotocol.Scope{NodeID: "node-1", InstanceID: instanceID, EnrollmentEpoch: "epoch-1"},
		TokenDigest: tokenDigest,
		ExpiresAt:   now.Add(time.Hour),
	}
	if err := s.Put("instance-enrollments", instanceID, enrollment); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("agent-enrollments", tokenDigest, enrollment); err != nil {
		t.Fatal(err)
	}

	desired := controlprotocol.Desired{
		Scope:       enrollment.Scope,
		AdapterID:   "routeweaver/managed-xray",
		CoreVersion: "25.0.0",
		Generation:  1,
		RevisionID:  revisionID,
		OperationID: "op_1",
		Digest:      "digest_1",
		Action:      "start",
		Lease: controlprotocol.PolicyLease{
			Revision:      "1",
			IssuedAt:      now.Add(-100 * time.Second),
			ExpiresAt:     now.Add(20 * time.Second),
			AccessAllowed: true,
			QuotaCertain:  true,
		},
	}
	if err := s.Put("agent-desired", instanceID, desired); err != nil {
		t.Fatal(err)
	}

	manifest := domain.PublishedManifest{
		DeploymentID:    deploymentID,
		PolicyExpiresAt: desired.Lease.ExpiresAt,
		Identity: domain.DeploymentIdentity{
			NodeID:          desired.NodeID,
			InstanceID:      desired.InstanceID,
			EnrollmentEpoch: desired.EnrollmentEpoch,
			AdapterID:       desired.AdapterID,
			CoreVersion:     desired.CoreVersion,
			Generation:      desired.Generation,
			RevisionID:      desired.RevisionID,
			OperationID:     desired.OperationID,
			Digest:          desired.Digest,
		},
		Program: domain.ServerProgram{
			Instance: domain.CoreInstance{ID: instanceID, HostID: "node-1"},
			Listener: domain.ManagedEndpoint{ID: "ep-1", InstanceID: instanceID},
			Principals: []domain.ServerPrincipal{{
				AccountID: userID,
				RouteID:   routeID,
				SubjectID: subjectID,
			}},
		},
		PathRevisions: map[string]string{routeID: "rev-1"},
	}
	if err := s.Put("published-manifests", revisionID, manifest); err != nil {
		t.Fatal(err)
	}

	fact := controlprotocol.ServiceHeartbeat{
		Desired:        desired.Identity(),
		Observed:       controlprotocol.Observation{Identity: desired.Identity(), Known: true, Quiescent: true, ObservedAt: now},
		PolicyIssuedAt: desired.Lease.IssuedAt,
		ServiceActive:  true,
	}
	receipt := serviceReceipt{Heartbeat: fact, ReceivedAt: now}
	if err := s.Put("agent-service-receipts", instanceID, receipt); err != nil {
		t.Fatal(err)
	}

	// Case 1: New lease renewal path hits writer-fence CAS conflict (stale intent in caller
	// vs concurrently updated intent in store). Must return store.ErrConflict, nil PolicyRefresh,
	// and must NOT transition agent-service-intents to review_required.
	baseIntent := serviceIntent{
		ID:              "svc-1",
		BatchID:         deploymentID,
		ActorID:         "operator",
		AuthorityDigest: auth.Digest(adminToken),
		Current:         desired.Identity(),
		Running:         true,
		Status:          "running",
		LeaseSeconds:    300,
		Sequence:        1,
		Lease:           desired.Lease,
	}
	concurrentIntent := baseIntent
	concurrentIntent.ValidationNotBefore = now.Add(5 * time.Second)
	if err := s.Put("agent-service-intents", instanceID, concurrentIntent); err != nil {
		t.Fatal(err)
	}

	res, err := h.processInstanceDeploymentServiceHeartbeat(enrollment, desired, baseIntent, receipt, fact, true, now)
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expected store.ErrConflict on new-refresh writer-fence conflict, got %v", err)
	}
	if res.PolicyRefresh != nil {
		t.Fatalf("PolicyRefresh must be nil on conflict, got %+v", res.PolicyRefresh)
	}
	var storedIntent serviceIntent
	if err := s.Get("agent-service-intents", instanceID, &storedIntent); err != nil {
		t.Fatal(err)
	}
	if storedIntent.Status != "running" {
		t.Fatalf("benign CAS conflict must not transition intent to review_required, got status=%q", storedIntent.Status)
	}

	// Case 2: PendingRefresh retry path hits writer-fence CAS conflict. Must return
	// store.ErrConflict, nil PolicyRefresh, and must NOT transition intent to review_required.
	pendingIntent := baseIntent
	pendingIntent.Sequence = 2
	pendingIntent.PendingRefresh = &controlprotocol.PolicyRefresh{
		Identity: desired.Identity(),
		IntentID: pendingIntent.ID,
		Sequence: 2,
		Lease: controlprotocol.PolicyLease{
			Revision:      desired.Lease.Revision,
			IssuedAt:      now,
			ExpiresAt:     now.Add(300 * time.Second),
			AccessAllowed: true,
			QuotaCertain:  true,
		},
	}
	concurrentPending := pendingIntent
	concurrentPending.ValidationNotBefore = now.Add(5 * time.Second)
	if err := s.Put("agent-service-intents", instanceID, concurrentPending); err != nil {
		t.Fatal(err)
	}

	res, err = h.processInstanceDeploymentServiceHeartbeat(enrollment, desired, pendingIntent, receipt, fact, true, now)
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expected store.ErrConflict on pending-refresh writer-fence conflict, got %v", err)
	}
	if res.PolicyRefresh != nil {
		t.Fatalf("PolicyRefresh must be nil on pending-refresh conflict, got %+v", res.PolicyRefresh)
	}
	if err := s.Get("agent-service-intents", instanceID, &storedIntent); err != nil {
		t.Fatal(err)
	}
	if storedIntent.Status != "running" {
		t.Fatalf("pending-refresh conflict must not transition intent to review_required, got status=%q", storedIntent.Status)
	}
}

func TestPreparePublishedManifestExcludesDisabledForwardingPaths(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.db"), bytes.Repeat([]byte{22}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	h := &server{s: s}
	ep := domain.ManagedEndpoint{
		ID:         "ep-1",
		InstanceID: "inst-1",
		Connection: domain.Connection{Protocol: "trojan", Host: "198.51.100.1", Port: 443},
	}
	if err := s.Put("managed-endpoints", ep.ID, ep); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("core-instances", "inst-1", domain.CoreInstance{ID: "inst-1", HostID: "host-1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("hosts", "host-1", domain.Host{ID: "host-1", Address: "198.51.100.1"}); err != nil {
		t.Fatal(err)
	}

	enabledPath := domain.ForwardingPath{
		ID:       "fp-enabled",
		Name:     "Enabled Path",
		Exposure: domain.ForwardingPathExposurePublic,
		Enabled:  true,
		Hops:     []domain.ForwardingPathHop{{Kind: domain.PublishedHopManaged, EndpointID: ep.ID}},
	}
	disabledPath := domain.ForwardingPath{
		ID:       "fp-disabled",
		Name:     "Disabled Path",
		Exposure: domain.ForwardingPathExposurePublic,
		Enabled:  false,
		Hops:     []domain.ForwardingPathHop{{Kind: domain.PublishedHopManaged, EndpointID: ep.ID}},
	}
	for _, fp := range []domain.ForwardingPath{enabledPath, disabledPath} {
		if err := s.Put("forwarding-paths", fp.ID, fp); err != nil {
			t.Fatal(err)
		}
		pr := fp.ToPublishedRoute()
		if err := s.Put("published-routes", pr.ID, pr); err != nil {
			t.Fatal(err)
		}
	}

	deployment := ServerDeployment{
		ID: "instdeploy_inst-1",
		IR: domain.ServerDeploymentIR{
			Programs: []domain.ServerProgram{{
				Instance: domain.CoreInstance{ID: "inst-1", HostID: "host-1"},
				Listener: ep,
			}},
		},
	}
	desired := controlprotocol.Desired{
		Scope: controlprotocol.Scope{NodeID: "host-1", InstanceID: "inst-1", EnrollmentEpoch: "ep-1"},
		Lease: controlprotocol.PolicyLease{ExpiresAt: time.Now().UTC().Add(time.Hour)},
	}
	proof := &preparedFleet{}
	manifest, err := h.preparePublishedManifest(proof, deployment, desired)
	if err != nil {
		t.Fatalf("preparePublishedManifest failed: %v", err)
	}
	if len(manifest.PathRevisions) != 1 || manifest.PathRevisions["fp-enabled"] == "" {
		t.Fatalf("expected only fp-enabled in PathRevisions, got %+v", manifest.PathRevisions)
	}
	if len(manifest.Routes) != 1 || manifest.Routes[0].ID != "fp-enabled" {
		t.Fatalf("disabled ForwardingPath leaked into manifest.Routes: %+v", manifest.Routes)
	}
}
