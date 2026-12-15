package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
)

func TestRound5RedactionPreservationResourceFenceAndLeaseBounds(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	user := inviteClient(t, s, srv, "round5-user")

	// 1. Hysteria v1 obfs + URL query tokens redacted on GET /api/nodes, preserved alongside FinalMask secrets across PUT /api/nodes/{id}.
	node := domain.Node{
		ID:       "node-hy1-sec",
		Name:     "HY1 Outbound",
		Host:     "hy1.example.com",
		Port:     443,
		Protocol: "socks",
		Outbound: &domain.ServerConnector{
			ID:   "node-hy1-sec",
			Name: "HY1 Outbound",
			Connection: domain.Connection{
				Protocol: "hysteria",
				Host:     "hy1.example.com",
				Port:     443,
				Password: "hy1-auth-secret",
				TLS:      &domain.TLSOptions{Enabled: true, ServerName: "hy1.example.com", ALPN: []string{"h3"}},
				Hysteria: &domain.HysteriaOptions{
					UpMbps:   50,
					DownMbps: 200,
					Obfs:     "hy1-obfs-top-secret",
				},
			},
		},
	}
	code, _, raw := req(t, admin, "POST", srv.URL+"/api/nodes", "", node)
	if code != 200 {
		t.Fatalf("POST /api/nodes HY1 failed: %d %s", code, raw)
	}
	if strings.Contains(raw, "hy1-obfs-top-secret") || strings.Contains(raw, "hy1-auth-secret") {
		t.Fatalf("POST /api/nodes response leaked HY1 secrets: %s", raw)
	}
	code, _, listRaw := req(t, admin, "GET", srv.URL+"/api/nodes", "", nil)
	if code != 200 || strings.Contains(listRaw, "hy1-obfs-top-secret") {
		t.Fatalf("GET /api/nodes leaked HY1 obfs secret: %d %s", code, listRaw)
	}
	// Update from redacted view (omitting Obfs & Password) and verify reveal still holds them.
	var redactedNodes []domain.Node
	if err := json.Unmarshal([]byte(listRaw), &redactedNodes); err != nil || len(redactedNodes) != 1 {
		t.Fatalf("decode /api/nodes: %v", err)
	}
	redactedHY1 := redactedNodes[0]
	redactedHY1.Name = "HY1 Outbound Renamed"
	if code, _, raw = req(t, admin, "PUT", srv.URL+"/api/nodes/"+redactedHY1.ID, "", redactedHY1); code != 200 {
		t.Fatalf("PUT /api/nodes HY1 failed: %d %s", code, raw)
	}
	code, _, revealRaw := req(t, admin, "GET", srv.URL+"/api/nodes/"+redactedHY1.ID+"/reveal", "", nil)
	if code != 200 || !strings.Contains(revealRaw, "hy1-obfs-top-secret") || !strings.Contains(revealRaw, "hy1-auth-secret") {
		t.Fatalf("PUT /api/nodes clobbered HY1 obfs or password: %d %s", code, revealRaw)
	}

	// FinalMask secret + WS path query secret redaction & preservation on external outbound Node.
	fmNode := domain.Node{
		ID:       "node-fm-sec",
		Name:     "VLESS FinalMask",
		Host:     "fm.example.com",
		Port:     443,
		Protocol: "socks",
		Outbound: &domain.ServerConnector{
			ID:   "node-fm-sec",
			Name: "VLESS FinalMask",
			Connection: domain.Connection{
				Protocol: "vless",
				Host:     "fm.example.com",
				Port:     443,
				UUID:     "11111111-1111-4111-8111-111111111111",
				TLS:      &domain.TLSOptions{Enabled: true, ServerName: "fm.example.com"},
				Transport: &domain.TransportOptions{
					Type: "ws",
					Path: "/ws?wsToken=ws-query-secret-123",
					FinalMask: &domain.FinalMaskOptions{
						UDP: []domain.FinalMaskMask{{
							Type:     "salamander",
							Settings: map[string]any{"password": "fm-salamander-secret"},
						}},
					},
				},
			},
		},
	}
	code, _, raw = req(t, admin, "POST", srv.URL+"/api/nodes", "", fmNode)
	if code != 200 {
		t.Fatalf("POST /api/nodes FinalMask failed: %d %s", code, raw)
	}
	if strings.Contains(raw, "fm-salamander-secret") || strings.Contains(raw, "ws-query-secret-123") {
		t.Fatalf("POST /api/nodes leaked FinalMask secret or WS query token: %s", raw)
	}
	var redactedFM domain.Node
	if err := json.Unmarshal([]byte(raw), &redactedFM); err != nil {
		t.Fatal(err)
	}
	redactedFM.Name = "VLESS FinalMask Renamed"
	if code, _, raw = req(t, admin, "PUT", srv.URL+"/api/nodes/"+redactedFM.ID, "", redactedFM); code != 200 {
		t.Fatalf("PUT /api/nodes FinalMask failed: %d %s", code, raw)
	}
	code, _, revealFMRaw := req(t, admin, "GET", srv.URL+"/api/nodes/"+redactedFM.ID+"/reveal", "", nil)
	if code != 200 || !strings.Contains(revealFMRaw, "fm-salamander-secret") || !strings.Contains(revealFMRaw, "ws-query-secret-123") {
		t.Fatalf("PUT /api/nodes clobbered FinalMask secret or WS query token: %d %s", code, revealFMRaw)
	}

	// Hysteria v1 rendered preview redacts string "obfs" secret in sing-box output.
	hy1PreviewReq := map[string]any{
		"id":     "prof-hy1",
		"name":   "HY1 Preview",
		"target": map[string]any{"adapterId": "sing-box", "version": render.ClientSingBoxVersion},
		"mode":   "full",
		"ir": map[string]any{
			"id":            "prof-hy1",
			"name":          "HY1 Preview",
			"schemaVersion": "1.0",
			"defaultAction": map[string]any{"kind": "endpoint", "ref": "ep-hy1"},
			"endpoints": []map[string]any{{
				"id":      "ep-hy1",
				"name":    "HY1",
				"ownerId": user.id,
				"origin":  "imported",
				"connection": map[string]any{
					"protocol": "hysteria",
					"host":     "hy1.example.com",
					"port":     443,
					"password": "hy1-preview-auth",
					"tls":      map[string]any{"enabled": true, "serverName": "hy1.example.com", "alpn": []string{"h3"}},
					"hysteria": map[string]any{"obfs": "hy1-preview-obfs-secret", "upMbps": 20, "downMbps": 100},
				},
			}},
		},
	}
	code, _, previewRaw := req(t, user.c, "POST", srv.URL+"/api/me/profiles/preview", user.csrf, hy1PreviewReq)
	if code != 200 {
		t.Fatalf("POST /api/me/profiles/preview HY1 failed: %d %s", code, previewRaw)
	}
	if strings.Contains(previewRaw, "hy1-preview-obfs-secret") || strings.Contains(previewRaw, "hy1-preview-auth") {
		t.Fatalf("sing-box HY1 preview leaked obfs or auth secret: %s", previewRaw)
	}

	// 2. Standalone ServerDeployment route ownership protection in deployInstanceDeployments.
	host := domain.Host{ID: "h-r5", Name: "Host R5", Address: "127.0.0.1"}
	inst := domain.CoreInstance{
		ID:        "inst-r5",
		HostID:    host.ID,
		Name:      "SB R5",
		AdapterID: render.ServerAdapterManagedSingBox,
		Version:   render.ManagedSingBoxVersion,
	}
	ep := domain.ManagedEndpoint{
		ID:             "ep-r5",
		Name:           "Entry R5",
		InstanceID:     inst.ID,
		Authentication: "principals",
		Connection:     domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 14801},
	}
	for _, item := range []struct {
		p string
		b any
	}{
		{"hosts", host},
		{"core-instances", inst},
		{"managed-endpoints", ep},
	} {
		if c, _, r := req(t, admin, "POST", srv.URL+"/api/"+item.p, "", item.b); c != 200 && c != 201 {
			t.Fatalf("POST %s failed: %d %s", item.p, c, r)
		}
	}
	if c, _, r := req(t, admin, "POST", srv.URL+"/api/agent/enrollments", "", map[string]any{
		"nodeId":     host.ID,
		"instanceId": inst.ID,
		"expiresAt":  time.Now().UTC().Add(24 * time.Hour),
	}); c != 200 && c != 201 {
		t.Fatalf("enroll failed: %d %s", c, r)
	}
	if c, _, r := req(t, admin, "POST", srv.URL+"/api/forwarding-paths", "", map[string]any{
		"id":         "fp-r5",
		"name":       "Path R5",
		"enabled":    true,
		"exposure":   "public",
		"publicHost": "127.0.0.1",
		"publicPort": 14801,
		"hops":       []map[string]any{{"kind": "managed", "endpointId": ep.ID}},
	}); c != 200 && c != 201 {
		t.Fatalf("create forwarding path failed: %d %s", c, r)
	}

	plan := service.Plan{
		ID:         "svc-r5",
		Name:       "Service R5",
		QuotaBytes: 4 << 20,
		RouteIDs:   []string{"fp-r5"},
		Cycle:      service.CyclePolicy{Mode: "none", Timezone: "UTC+8"},
	}
	if c, _, r := req(t, admin, "POST", srv.URL+"/api/services", "", plan); c != 200 && c != 201 {
		t.Fatalf("create service plan failed: %d %s", c, r)
	}
	if c, _, r := req(t, admin, "PUT", srv.URL+"/api/users/"+user.id+"/entitlement", "", service.Entitlement{ServiceID: plan.ID, Cycle: plan.Cycle}); c != 200 {
		t.Fatalf("set user entitlement failed: %d %s", c, r)
	}
	if c, _, r := req(t, admin, "POST", srv.URL+"/api/forwarding-paths/fp-r5/principals", "", map[string]any{
		"accountId":         user.id,
		"credentialVersion": "cred-r5-1",
	}); c != 200 && c != 201 {
		t.Fatalf("issue principal failed: %d %s", c, r)
	}

	// Simulate a colliding standalone published-route occupying "fp-r5".
	if err := s.Put("published-routes", "fp-r5", domain.PublishedRoute{
		ID:           "fp-r5",
		Name:         "Standalone Route",
		DeploymentID: "standalone-deployment",
		EndpointIDs:  []string{ep.ID},
		PublicHost:   "127.0.0.1",
		PublicPort:   14801,
	}); err != nil {
		t.Fatal(err)
	}
	c, prev, r := req(t, admin, "GET", srv.URL+"/api/instance-deployments/"+inst.ID+"/preview", "", nil)
	if c != 200 || prev["fingerprint"] == nil {
		t.Fatalf("preview failed: %d %s", c, r)
	}
	c, _, r = req(t, admin, "POST", srv.URL+"/api/instance-deployments/deploy", "", map[string]any{
		"operationId":          "op-r5-collision",
		"leaseSeconds":         300,
		"accessAllowed":        true,
		"quotaCertain":         true,
		"expectedFingerprints": map[string]string{inst.ID: prev["fingerprint"].(string)},
	})
	if c != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when standalone deployment owns published-routes/fp-r5, got %d %s", c, r)
	}

	// Restore forwarding-path route ownership and deploy normally.
	if err := s.Put("published-routes", "fp-r5", domain.PublishedRoute{
		ID:           "fp-r5",
		Name:         "Path R5",
		DeploymentID: domain.PathDeploymentID("fp-r5"),
		EndpointIDs:  []string{ep.ID},
		PublicHost:   "127.0.0.1",
		PublicPort:   14801,
	}); err != nil {
		t.Fatal(err)
	}
	c, prev, r = req(t, admin, "GET", srv.URL+"/api/instance-deployments/"+inst.ID+"/preview", "", nil)
	if c != 200 {
		t.Fatalf("preview 2 failed: %d %s", c, r)
	}
	c, _, r = req(t, admin, "POST", srv.URL+"/api/instance-deployments/deploy", "", map[string]any{
		"operationId":          "op-r5-deploy",
		"leaseSeconds":         300,
		"accessAllowed":        true,
		"quotaCertain":         true,
		"expectedFingerprints": map[string]string{inst.ID: prev["fingerprint"].(string)},
	})
	if c != 200 {
		t.Fatalf("deploy failed: %d %s", c, r)
	}

	// 3. Mark conformant and save profile while lease is active, then expire PolicyLease and trigger output creation:
	// pushForwardingPathInstancesBestEffort must NOT resurrect or extend an already-expired PolicyLease!
	var desiredBefore controlprotocol.Desired
	if err := s.Get("agent-desired", inst.ID, &desiredBefore); err != nil {
		t.Fatal(err)
	}
	desID := desiredBefore.Identity()
	if err := s.Put("agent-observations", inst.ID, controlprotocol.State{
		HighestAccepted: desiredBefore.Generation,
		Desired:         &desID,
		Phase:           controlprotocol.ObservedConformant,
		NativeChecked:   true,
		Observed: &controlprotocol.Observation{
			Identity:   desID,
			Known:      true,
			Quiescent:  true,
			ObservedAt: time.Now().UTC(),
		},
	}); err != nil {
		t.Fatal(err)
	}

	c, _, r = req(t, user.c, "GET", srv.URL+"/api/me/platform-entries", user.csrf, nil)
	if c != 200 {
		t.Fatalf("list platform entries failed: %d %s", c, r)
	}
	var entryList []map[string]any
	if err := json.Unmarshal([]byte(r), &entryList); err != nil || len(entryList) != 1 {
		t.Fatalf("expected 1 platform entry, got %s (%v)", r, err)
	}
	entryID := entryList[0]["id"].(string)
	profReq := map[string]any{
		"id":               "prof-r5",
		"name":             "Prof R5",
		"target":           map[string]any{"adapterId": "sing-box", "version": render.ClientSingBoxVersion},
		"mode":             "full",
		"platformEntryIds": []string{entryID},
		"ir": map[string]any{
			"schemaVersion": "1.0",
			"defaultAction": map[string]any{"kind": "endpoint", "ref": entryID},
		},
	}
	if c, _, r := req(t, user.c, "POST", srv.URL+"/api/me/profiles", user.csrf, profReq); c != 200 {
		t.Fatalf("save user profile failed: %d %s", c, r)
	}
	if c, _, r := req(t, user.c, "POST", srv.URL+"/api/me/outputs", user.csrf, map[string]any{
		"id":        "out-r5",
		"name":      "Out R5",
		"profileId": "prof-r5",
		"target":    map[string]any{"adapterId": "sing-box", "version": render.ClientSingBoxVersion},
		"mode":      "full",
	}); c != 200 && c != 201 {
		t.Fatalf("create output failed: %d %s", c, r)
	}
	if err := s.Get("agent-desired", inst.ID, &desiredBefore); err != nil {
		t.Fatal(err)
	}
	expiredAt := time.Now().UTC().Add(-5 * time.Minute)
	desiredBefore.Lease.IssuedAt = expiredAt.Add(-5 * time.Minute)
	desiredBefore.Lease.ExpiresAt = expiredAt
	if err := s.Put("agent-desired", inst.ID, desiredBefore); err != nil {
		t.Fatal(err)
	}
	var rawIntent map[string]any
	if err := s.Get("agent-service-intents", inst.ID, &rawIntent); err != nil {
		t.Fatal(err)
	}
	if leaseMap, ok := rawIntent["lease"].(map[string]any); ok {
		leaseMap["issuedAt"] = desiredBefore.Lease.IssuedAt
		leaseMap["expiresAt"] = expiredAt
	}
	if err := s.Put("agent-service-intents", inst.ID, rawIntent); err != nil {
		t.Fatal(err)
	}
	genBefore := desiredBefore.Generation
	if c, _, r := req(t, user.c, "POST", srv.URL+"/api/me/outputs/out-r5/revoke", user.csrf, map[string]any{}); c != 200 {
		t.Fatalf("revoke output failed: %d %s", c, r)
	}
	var desiredAfter controlprotocol.Desired
	if err := s.Get("agent-desired", inst.ID, &desiredAfter); err != nil {
		t.Fatal(err)
	}
	if desiredAfter.Generation != genBefore || !desiredAfter.Lease.ExpiresAt.Equal(expiredAt) {
		t.Fatalf("tenant output creation renewed expired PolicyLease! gen %d->%d, lease %v->%v",
			genBefore, desiredAfter.Generation, expiredAt, desiredAfter.Lease.ExpiresAt)
	}
}
