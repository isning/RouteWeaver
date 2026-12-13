package httpapi_test

import (
	"testing"
	"time"

	"routeweaver/internal/auth"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/reuse"
	"routeweaver/internal/service"
)

// P1 #2: provisionForwardingPathPrincipals must derive issuedCredentialID from
// principalCredentialIdentityKey so username-keyed protocols cannot reuse/revive
// a previously issued username even with a different password.
func TestProvisionForwardingPathPrincipalsUsernameIssuedKey(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	user := inviteClient(t, s, srv, "socks-user")

	host := domain.Host{ID: "h-socks", Name: "Host Socks", Address: "127.0.0.1"}
	inst := domain.CoreInstance{
		ID:        "inst-socks",
		HostID:    host.ID,
		Name:      "SingBox Socks",
		AdapterID: render.ServerAdapterManagedSingBox,
		Version:   render.ManagedSingBoxVersion,
	}
	ep := domain.ManagedEndpoint{
		ID:             "ep-socks",
		Name:           "Socks Entry",
		InstanceID:     inst.ID,
		Authentication: "principals",
		Connection:     domain.Connection{Protocol: "socks", Host: host.Address, Port: 1080},
	}
	fp := domain.ForwardingPath{
		ID:       "fp-socks",
		Name:     "Socks Path",
		Enabled:  true,
		Exposure: domain.ForwardingPathExposurePublic,
		Hops:     []domain.ForwardingPathHop{{Kind: domain.PublishedHopManaged, EndpointID: ep.ID}},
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
	if err := s.Put("entitlements", user.id, service.Entitlement{
		UserID:           user.id,
		RouteIDsOverride: &[]string{fp.ID},
		StartsAt:         time.Now().UTC().Add(-time.Hour),
		Cycle:            service.CyclePolicy{Mode: "none"},
	}); err != nil {
		t.Fatal(err)
	}

	// Issue first principal with username "alice" and password "pass-one".
	code, _, raw := req(t, admin, "POST", srv.URL+"/api/forwarding-paths/"+fp.ID+"/principals", "", map[string]any{
		"accountId":         user.id,
		"entryId":           "grant-1",
		"credentialVersion": "v1",
		"credential": map[string]any{
			"username": "alice",
			"password": "pass-one",
		},
	})
	if code != 201 {
		t.Fatalf("initial socks principal provision failed: %d %s", code, raw)
	}

	// Verify issued-principal-credentials key uses principalCredentialIdentityKey("socks", {Username: "alice"}).
	wantIssuedID := inst.ID + ":" + auth.Digest("user:alice")
	var issuedSub string
	if err := s.Get("issued-principal-credentials", wantIssuedID, &issuedSub); err != nil || issuedSub == "" {
		t.Fatalf("expected issued-principal-credentials record at %s, got err=%v sub=%q", wantIssuedID, err, issuedSub)
	}

	// Attempt to revive username "alice" with a different password on a new entry: must 409.
	code, _, raw = req(t, admin, "POST", srv.URL+"/api/forwarding-paths/"+fp.ID+"/principals", "", map[string]any{
		"accountId":         user.id,
		"entryId":           "grant-2",
		"credentialVersion": "v1",
		"credential": map[string]any{
			"username": "alice",
			"password": "pass-two-different",
		},
	})
	if code != 409 {
		t.Fatalf("expected 409 when reusing issued username with different password, got %d %s", code, raw)
	}
}

// P1 #4: DELETE /nodes/{id} checks balancer, connector Via, other node Outbound.Via,
// and server-deployments; GET /state NodeBoundRoutes includes balancer and connector Via bindings.
func TestDeleteNodeExtendedReferenceChecksAndStateBindings(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()

	putNode := func(id, via string) {
		n := domain.Node{
			ID:       id,
			Name:     "Node " + id,
			Protocol: "socks",
			Host:     "198.51.100.40",
			Port:     1080,
		}
		if via != "" {
			n.Outbound = &domain.ServerConnector{
				ID:         id,
				Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.40", Port: 1080},
				Via:        via,
			}
		}
		if err := s.Put("nodes", id, n); err != nil {
			t.Fatal(err)
		}
	}

	putNode("n-bal", "")
	putNode("n-fallback", "")
	putNode("n-hop-via", "")
	putNode("n-node-via", "")
	putNode("n-child", "n-node-via")
	putNode("n-dep", "")

	fp := domain.ForwardingPath{
		ID:      "fp-refs",
		Name:    "Ref Path",
		Enabled: true,
		Hops: []domain.ForwardingPathHop{{
			Kind:       domain.PublishedHopManaged,
			EndpointID: "ep-1",
			Balancers: []domain.ServerBalancer{{
				ID:           "bal-1",
				ConnectorIDs: []string{"n-bal"},
				FallbackID:   "n-fallback",
			}},
			Connectors: []domain.ServerConnector{{
				ID:         "c-1",
				Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.41", Port: 1080},
				Via:        "n-hop-via",
			}},
		}},
	}
	if err := s.Put("forwarding-paths", fp.ID, fp); err != nil {
		t.Fatal(err)
	}
	dep := httpapi.ServerDeployment{
		ID:   "dep-ref",
		Name: "Ref Deployment",
		IR: domain.ServerDeploymentIR{
			Programs: []domain.ServerProgram{{
				Connectors: []domain.ServerConnector{{
					ID:         "n-dep",
					Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.42", Port: 1080},
				}},
			}},
		},
	}
	if err := s.Put("server-deployments", dep.ID, dep); err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"n-bal", "n-fallback", "n-hop-via", "n-node-via", "n-dep"} {
		code, _, raw := req(t, admin, "DELETE", srv.URL+"/api/nodes/"+id, "", nil)
		if code != 409 {
			t.Fatalf("DELETE /api/nodes/%s: expected 409, got %d %s", id, code, raw)
		}
	}

	// Verify GET /api/state includes balancer and connector Via bindings in nodeBoundRoutes.
	code, stateBody, raw := req(t, admin, "GET", srv.URL+"/api/state", "", nil)
	if code != 200 {
		t.Fatalf("GET /api/state failed: %d %s", code, raw)
	}
	bound, _ := stateBody["nodeBoundRoutes"].(map[string]any)
	for _, id := range []string{"n-bal", "n-fallback", "n-hop-via"} {
		routes, ok := bound[id].([]any)
		if !ok || len(routes) != 1 || routes[0] != fp.Name {
			t.Fatalf("expected nodeBoundRoutes[%s] = [%q], got %#v", id, fp.Name, bound[id])
		}
	}
}

// P1 #5: deployInstanceDeployments must enforce prepareInstanceOwnership when
// instance-owners is absent instead of unconditionally taking over the instance.
func TestDeployInstanceDeploymentsOwnershipWhenOwnerAbsent(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()

	host := domain.Host{ID: "h-own", Name: "Host Own", Address: "198.51.100.50"}
	inst := domain.CoreInstance{
		ID:        "inst-own",
		HostID:    host.ID,
		Name:      "Core Own",
		AdapterID: render.ServerAdapterManagedXray,
		Version:   render.ManagedXrayVersion,
	}
	ep := domain.ManagedEndpoint{
		ID:             "ep-own",
		Name:           "Entry Own",
		InstanceID:     inst.ID,
		Authentication: "principals",
		Connection:     domain.Connection{Protocol: "vless", Host: host.Address, Port: 443},
	}
	fp := domain.ForwardingPath{
		ID:       "fp-own",
		Name:     "Path Own",
		Enabled:  true,
		Exposure: domain.ForwardingPathExposurePublic,
		Hops: []domain.ForwardingPathHop{{
			Kind:       domain.PublishedHopManaged,
			EndpointID: ep.ID,
			Principals: []domain.ServerPrincipal{{
				SubjectID:         "sub-own-1",
				AccountID:         "acc-own-1",
				RouteID:           "fp-own",
				CredentialVersion: "v1",
				Credential:        domain.PrincipalCredential{UUID: "11111111-1111-4111-8111-111111111111"},
			}},
		}},
	}
	acc := inviteClient(t, s, srv, "own-user")
	fp.Hops[0].Principals[0].AccountID = acc.id
	for _, rec := range []struct {
		kind, id string
		val      any
	}{
		{"hosts", host.ID, host},
		{"core-instances", inst.ID, inst},
		{"managed-endpoints", ep.ID, ep},
		{"forwarding-paths", fp.ID, fp},
		{"published-routes", fp.ID, fp.ToPublishedRoute()},
		{"services", "svc-own", map[string]any{"id": "svc-own", "name": "Svc Own", "routeIds": []string{fp.ID}, "cycle": map[string]any{"mode": "none", "timezone": "UTC+8"}}},
		{"entitlements", acc.id, map[string]any{"userId": acc.id, "serviceId": "svc-own", "startsAt": time.Now().UTC().Add(-time.Hour), "cycle": map[string]any{"mode": "none", "timezone": "UTC+8"}}},
	} {
		if err := s.Put(rec.kind, rec.id, rec.val); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.TenantPut(acc.id, "platform-entries", "grant-own-1", httpapi.PublicEntryGrant{
		ID:                "grant-own-1",
		UserID:            acc.id,
		RouteID:           fp.ID,
		PublishedRouteID:  fp.ID,
		SubjectID:         "sub-own-1",
		CredentialVersion: "v1",
	}); err != nil {
		t.Fatal(err)
	}
	code, _, raw := req(t, admin, "POST", srv.URL+"/api/agent/enrollments", "", map[string]any{
		"nodeId":     host.ID,
		"instanceId": inst.ID,
		"expiresAt":  time.Now().UTC().Add(24 * time.Hour),
	})
	if code != 201 {
		t.Fatalf("enroll failed: %d %s", code, raw)
	}

	// Preview to obtain expected fingerprint.
	code, preview, raw := req(t, admin, "GET", srv.URL+"/api/instance-deployments/"+inst.ID+"/preview", "", nil)
	if code != 200 {
		t.Fatalf("preview failed: %d %s", code, raw)
	}
	fingerprint, _ := preview["fingerprint"].(string)
	if fingerprint == "" {
		t.Fatalf("missing fingerprint in preview: %s", raw)
	}

	// Seed agent-desired with a prior generation but NO instance-owners and NO manifest ->
	// prepareInstanceOwnership must reject with INSTANCE_OWNERSHIP_CONFLICT.
	if err := s.Put("agent-desired", inst.ID, controlprotocol.Desired{
		Action:     "configure",
		Scope:      controlprotocol.Scope{NodeID: host.ID, InstanceID: inst.ID, EnrollmentEpoch: "ep1"},
		Generation: 1,
		RevisionID: "rev_missing_manifest",
	}); err != nil {
		t.Fatal(err)
	}

	code, deployResp, raw := req(t, admin, "POST", srv.URL+"/api/instance-deployments/deploy", "", map[string]any{
		"operationId":          "op_own_conflict_1",
		"expectedFingerprints": map[string]string{inst.ID: fingerprint},
		"leaseSeconds":         300,
		"accessAllowed":        true,
		"quotaCertain":         true,
	})
	if code != 200 || deployResp["code"] != "INSTANCE_OWNERSHIP_CONFLICT" {
		t.Fatalf("expected INSTANCE_OWNERSHIP_CONFLICT when instance-owners absent with prior desired, got %d %s", code, raw)
	}
}

// P1 #9: applyTemplateUpdate must map errTemplateUpdateConflict to 409 and errTemplateUpdateInvalid to 400.
func TestApplyTemplateUpdateErrorMapping(t *testing.T) {
	s, srv := makeServer(t)
	user := inviteClient(t, s, srv, "tpl-user")

	copyBinding := map[string]any{
		"id":             "bind-copy",
		"templateId":     "tpl-1",
		"targetKind":     "collections",
		"targetId":       "col-1",
		"mode":           reuse.Copy,
		"appliedVersion": 1,
	}
	if err := s.TenantPut(user.id, "template-bindings", "bind-copy", copyBinding); err != nil {
		t.Fatal(err)
	}
	code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/template-bindings/bind-copy/apply", user.csrf, map[string]any{
		"previewDigest": "deadbeef",
	})
	if code != 409 {
		t.Fatalf("expected 409 for copy binding apply, got %d %s", code, raw)
	}

	linkedBinding := map[string]any{
		"id":             "bind-linked",
		"templateId":     "tpl-1",
		"targetKind":     "collections",
		"targetId":       "col-1",
		"mode":           reuse.Pinned,
		"appliedVersion": 1,
	}
	if err := s.TenantPut(user.id, "template-bindings", "bind-linked", linkedBinding); err != nil {
		t.Fatal(err)
	}
	code, _, raw = req(t, user.c, "POST", srv.URL+"/api/me/template-bindings/bind-linked/apply", user.csrf, map[string]any{
		"previewDigest": "deadbeef",
		"version":       -1,
	})
	if code != 400 {
		t.Fatalf("expected 400 for negative version apply, got %d %s", code, raw)
	}
}
