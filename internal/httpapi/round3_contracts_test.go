package httpapi_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
)

func TestRound3StoppedServiceIntentPreservedAndCheckpointFrozenAndLiveHeadFeed(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	user := inviteClient(t, s, srv, "round3-user")

	mustPostAdmin := func(path string, body any) {
		t.Helper()
		c, _, r := req(t, admin, "POST", srv.URL+"/api/"+path, "", body)
		if c != 200 && c != 201 {
			t.Fatalf("POST /api/%s failed: %d %s", path, c, r)
		}
	}

	host := domain.Host{ID: "h-r3", Name: "Host R3", Address: "127.0.0.1"}
	inst := domain.CoreInstance{
		ID:        "inst-r3",
		HostID:    host.ID,
		Name:      "SingBox R3",
		AdapterID: render.ServerAdapterManagedSingBox,
		Version:   render.ManagedSingBoxVersion,
	}
	mustPostAdmin("hosts", host)
	mustPostAdmin("core-instances", inst)
	mustPostAdmin("agent/enrollments", map[string]any{
		"nodeId":     host.ID,
		"instanceId": inst.ID,
		"expiresAt":  time.Now().UTC().Add(24 * time.Hour),
	})

	ep := domain.ManagedEndpoint{
		ID:             "ep-r3",
		Name:           "Entry R3",
		InstanceID:     inst.ID,
		Authentication: "principals",
		Connection:     domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 11801},
	}
	mustPostAdmin("managed-endpoints", ep)
	mustPostAdmin("forwarding-paths", map[string]any{
		"id":         "fp-r3",
		"name":       "Path R3",
		"enabled":    true,
		"exposure":   "public",
		"publicHost": "127.0.0.1",
		"publicPort": 11801,
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": ep.ID},
		},
	})
	plan := service.Plan{
		ID:         "svc-r3",
		Name:       "Service R3",
		QuotaBytes: 4 << 20,
		RouteIDs:   []string{"fp-r3"},
		Cycle:      service.CyclePolicy{Mode: "none", Timezone: "UTC+8"},
	}
	mustPostAdmin("services", plan)
	if code, _, raw := req(t, admin, "PUT", srv.URL+"/api/users/"+user.id+"/entitlement", "", service.Entitlement{ServiceID: plan.ID, Cycle: plan.Cycle}); code != 200 {
		t.Fatalf("PUT entitlement failed: %d %s", code, raw)
	}
	mustPostAdmin("forwarding-paths/fp-r3/principals", map[string]any{
		"accountId":         user.id,
		"entryId":           "grant-r3",
		"credentialVersion": "v1",
	})

	// 1. Deploy and mark conformant so profile & output can be published cleanly.
	c, prev, r := req(t, admin, "GET", srv.URL+"/api/instance-deployments/"+inst.ID+"/preview", "", nil)
	if c != 200 || prev["fingerprint"] == nil {
		t.Fatalf("preview failed: %d %s", c, r)
	}
	c, _, r = req(t, admin, "POST", srv.URL+"/api/instance-deployments/deploy", "", map[string]any{
		"operationId":          "op-r3-start",
		"leaseSeconds":         300,
		"accessAllowed":        true,
		"quotaCertain":         true,
		"expectedFingerprints": map[string]string{inst.ID: prev["fingerprint"].(string)},
	})
	if c != 200 {
		t.Fatalf("initial deploy failed: %d %s", c, r)
	}
	var initialDesired controlprotocol.Desired
	if err := s.Get("agent-desired", inst.ID, &initialDesired); err != nil {
		t.Fatal(err)
	}
	initialID := initialDesired.Identity()
	if err := s.Put("agent-observations", inst.ID, controlprotocol.State{
		HighestAccepted: initialDesired.Generation,
		Desired:         &initialID,
		Phase:           controlprotocol.ObservedConformant,
		NativeChecked:   true,
		Observed: &controlprotocol.Observation{
			Identity:   initialID,
			Known:      true,
			Quiescent:  true,
			ObservedAt: time.Now().UTC(),
		},
	}); err != nil {
		t.Fatal(err)
	}

	prof := httpapi.Profile{
		ID:               "prof-r3",
		Name:             "Profile R3",
		Target:           render.Target{AdapterID: "mihomo", Version: render.MihomoVersion},
		Mode:             render.FullConfig,
		PlatformEntryIDs: []string{"grant-r3"},
		IR:               domain.ClientProfileIR{SchemaVersion: "1.0", DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "grant-r3"}},
	}
	if code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles", user.csrf, prof); code != 200 {
		t.Fatalf("create profile failed: %d %s", code, raw)
	}
	code, published, raw := req(t, user.c, "POST", srv.URL+"/api/me/outputs", user.csrf, map[string]string{
		"id": "out-r3", "name": "Out R3", "profileId": "prof-r3",
	})
	if code != 201 {
		t.Fatalf("publish output failed: %d %s", code, raw)
	}

	origRevision := published["revision"]
	origAccessRev := published["accessRevision"]
	origPublishedAt := published["publishedAt"]
	feedPath := published["feedPath"].(string)
	bundlePath := published["bundlePath"].(string)

	// HEAD /feed/{token} and HEAD /feed/{token}/bundle succeed when live render succeeds.
	for _, p := range []string{feedPath, bundlePath} {
		headReq, _ := http.NewRequest(http.MethodHead, srv.URL+p, nil)
		resp, err := http.DefaultClient.Do(headReq)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("HEAD %s = %d, want 200", p, resp.StatusCode)
		}
	}

	// Import a private local rule file via POST /api/me/resources/import and reference it in the profile draft:
	// 1) Frozen Output checkpoint fields remain unchanged before explicit re-publish.
	// 2) HEAD /feed/{token} executes live target rendering and rejects bare /feed/{token} (409) matching GET.
	ruleContent := "payload:\n  - '+.internal.example'\n"
	code, _, acceptedRaw := req(t, user.c, "POST", srv.URL+"/api/me/resources/import", user.csrf, map[string]any{
		"resource":      map[string]any{"id": "local-rule", "name": "Local Rule", "updatePolicy": "pinned", "formats": []any{map[string]any{"format": "mihomo-yaml", "behavior": "domain"}}},
		"contentBase64": base64.StdEncoding.EncodeToString([]byte(ruleContent)),
	})
	if code != http.StatusCreated {
		t.Fatalf("import private local rule resource failed: %d %s", code, acceptedRaw)
	}
	var acceptedRes domain.RuleResource
	if err := json.Unmarshal([]byte(acceptedRaw), &acceptedRes); err != nil {
		t.Fatal(err)
	}
	prof.IR.Resources = []domain.RuleResource{acceptedRes}
	prof.IR.Rules = []domain.PolicyRule{{
		ID:     "r-local",
		Match:  domain.MatchExpression{Op: "resource", Value: "local-rule"},
		Action: domain.ActionRef{Kind: "direct"},
	}}
	if code, _, raw := req(t, user.c, "PUT", srv.URL+"/api/me/profiles/prof-r3", user.csrf, prof); code != 200 {
		t.Fatalf("update profile with local rule failed: %d %s", code, raw)
	}
	var outList []map[string]any
	code, _, raw = req(t, user.c, "GET", srv.URL+"/api/me/outputs", user.csrf, nil)
	if code != 200 || json.Unmarshal([]byte(raw), &outList) != nil || len(outList) != 1 {
		t.Fatalf("GET outputs failed: %d %s", code, raw)
	}
	outAfterDraft := outList[0]
	if outAfterDraft["revision"] != origRevision || outAfterDraft["accessRevision"] != origAccessRev || outAfterDraft["publishedAt"] != origPublishedAt {
		t.Fatalf("frozen Output checkpoint drifted without explicit publish: before=(%v,%v,%v) after=(%v,%v,%v)",
			origRevision, origAccessRev, origPublishedAt,
			outAfterDraft["revision"], outAfterDraft["accessRevision"], outAfterDraft["publishedAt"])
	}

	headFeedReq, _ := http.NewRequest(http.MethodHead, srv.URL+feedPath, nil)
	headFeedResp, err := http.DefaultClient.Do(headFeedReq)
	if err != nil {
		t.Fatal(err)
	}
	headFeedResp.Body.Close()
	if headFeedResp.StatusCode != http.StatusConflict {
		t.Fatalf("HEAD %s with private local rule resource = %d, want 409 matching GET", feedPath, headFeedResp.StatusCode)
	}

	// 2. Operator stops the instance via HTTP API (accessAllowed: false); subsequent output revoke
	//    triggering pushForwardingPathInstancesBestEffort must NOT re-enable the stopped instance!
	c, prevStop, r := req(t, admin, "GET", srv.URL+"/api/instance-deployments/"+inst.ID+"/preview", "", nil)
	if c != 200 {
		t.Fatalf("stop preview failed: %d %s", c, r)
	}
	c, _, r = req(t, admin, "POST", srv.URL+"/api/instance-deployments/deploy", "", map[string]any{
		"operationId":          "op-r3-stop",
		"leaseSeconds":         300,
		"accessAllowed":        false,
		"quotaCertain":         true,
		"expectedFingerprints": map[string]string{inst.ID: prevStop["fingerprint"].(string)},
	})
	if c != 200 {
		t.Fatalf("stop deploy failed: %d %s", c, r)
	}
	var stoppedDesired controlprotocol.Desired
	if err := s.Get("agent-desired", inst.ID, &stoppedDesired); err != nil {
		t.Fatal(err)
	}
	if stoppedDesired.Action != "stop" {
		t.Fatalf("expected stopped desired action=stop, got %q", stoppedDesired.Action)
	}
	if code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/outputs/out-r3/revoke", user.csrf, nil); code != 200 {
		t.Fatalf("revoke output failed: %d %s", code, raw)
	}
	var desiredAfterRevoke controlprotocol.Desired
	if err := s.Get("agent-desired", inst.ID, &desiredAfterRevoke); err != nil {
		t.Fatal(err)
	}
	if desiredAfterRevoke.Action != "stop" || desiredAfterRevoke.Generation != stoppedDesired.Generation {
		t.Fatalf("stopped instance was overwritten by best-effort output attribution push: before=%+v after=%+v", stoppedDesired.Identity(), desiredAfterRevoke.Identity())
	}
	var intentAfter map[string]any
	if err := s.Get("agent-service-intents", inst.ID, &intentAfter); err != nil {
		t.Fatal(err)
	}
	if intentAfter["running"] != false {
		t.Fatalf("stopped serviceIntent was re-enabled by best-effort push: %+v", intentAfter)
	}
}

func TestRound3MasqueAndForwardingPathInlineSecretsRedactedAndPreserved(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	user := inviteClient(t, s, srv, "masque-user")

	prof := httpapi.Profile{
		ID:     "prof-masque",
		Name:   "Masque Profile",
		Target: render.Target{AdapterID: "xray", Version: render.ClientXrayVersion},
		Mode:   render.FullConfig,
		IR: domain.ClientProfileIR{
			SchemaVersion: "1.0",
			DefaultAction: domain.ActionRef{Kind: "direct"},
			Endpoints: []domain.ClientEndpoint{{
				ID:      "ep-masque",
				Name:    "Masque Exit",
				OwnerID: user.id,
				Origin:  "imported",
				Connection: domain.Connection{
					Protocol: "masque",
					Host:     "masque.example",
					Port:     443,
					Username: "u1",
					Password: "secret-masque-password",
					TLS:      &domain.TLSOptions{Enabled: true, ServerName: "masque.example", ALPN: []string{"h3"}},
					Masque: &domain.MasqueOptions{
						Path:      "/.well-known/masque/ip?token=secret-masque-query",
						Authority: "https://u:secret-masque-auth@masque.example",
						Headers:   map[string]string{"Authorization": "Bearer secret-masque-header"},
					},
				},
			}},
		},
	}
	if code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles", user.csrf, prof); code != 200 {
		t.Fatalf("save profile failed: %d %s", code, raw)
	}
	code, _, profileRaw := req(t, user.c, "GET", srv.URL+"/api/me/profiles/prof-masque", user.csrf, nil)
	if code != 200 {
		t.Fatalf("GET profile failed: %d %s", code, profileRaw)
	}
	for _, leaked := range []string{"secret-masque-password", "secret-masque-header", "secret-masque-query", "secret-masque-auth"} {
		if strings.Contains(profileRaw, leaked) {
			t.Fatalf("GET /api/me/profiles leaked Masque secret %q: %s", leaked, profileRaw)
		}
	}

	remoteManifest := domain.RuleResource{
		ID:              "remote-srs",
		Name:            "Remote SRS",
		Visibility:      "public",
		UpdatePolicy:    "follow",
		IntervalSeconds: 3600,
		Formats: []domain.RuleResourceFormat{{
			Format:        "srs",
			FormatVersion: 3,
			Location:      "remote",
			URL:           "https://rules.example/set.srs?key=secret-rule-url-key",
			Revision:      "1",
			Digest:        "sha256:" + strings.Repeat("a", 64),
		}},
	}
	if code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/resources", user.csrf, remoteManifest); code != http.StatusOK {
		t.Fatalf("save remote resource manifest failed: %d %s", code, raw)
	}

	withDL := remoteManifest
	withDL.DownloadHTTP = &domain.RuleDownloadHTTP{
		Headers: map[string][]string{"Authorization": {"Bearer secret-rule-dl-header"}},
	}
	sbProf := httpapi.Profile{
		ID:     "prof-sb-dl",
		Name:   "SingBox DL",
		Target: render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion},
		Mode:   render.FullConfig,
		IR: domain.ClientProfileIR{
			SchemaVersion: "1.0",
			DefaultAction: domain.ActionRef{Kind: "direct"},
			Endpoints: []domain.ClientEndpoint{{
				ID:      "ep-socks",
				Name:    "Socks",
				OwnerID: user.id,
				Origin:  "imported",
				Connection: domain.Connection{
					Protocol: "socks",
					Host:     "192.0.2.10",
					Port:     1080,
				},
			}},
			Resources: []domain.RuleResource{withDL},
			Rules: []domain.PolicyRule{{
				ID:     "r-srs",
				Match:  domain.MatchExpression{Op: "resource", Value: "remote-srs"},
				Action: domain.ActionRef{Kind: "direct"},
			}},
		},
	}
	if code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles", user.csrf, sbProf); code != 200 {
		t.Fatalf("save sbProf failed: %d %s", code, raw)
	}
	code, _, sbRaw := req(t, user.c, "GET", srv.URL+"/api/me/profiles/prof-sb-dl", user.csrf, nil)
	if code != 200 || !strings.Contains(sbRaw, "secret-rule-dl-header") {
		t.Fatalf("editable GET /api/me/profiles/{id} must preserve RuleResource DownloadHTTP headers: %d %s", code, sbRaw)
	}
	code, _, previewRaw := req(t, user.c, "POST", srv.URL+"/api/me/profiles/preview", user.csrf, sbProf)
	if code != 200 {
		t.Fatalf("POST /api/me/profiles/preview failed: %d %s", code, previewRaw)
	}
	for _, leaked := range []string{"secret-rule-dl-header", "secret-rule-url-key"} {
		if strings.Contains(previewRaw, leaked) {
			t.Fatalf("profile preview leaked secret %q: %s", leaked, previewRaw)
		}
	}

	// ForwardingPath inline PublishedHopConnector Connection secret and RuleResource DownloadHTTP secret are redacted on GET and preserved across redacted PUT.
	host := domain.Host{ID: "h-fp-sec", Name: "Host FP Sec", Address: "127.0.0.1"}
	inst := domain.CoreInstance{
		ID: "inst-fp-sec", HostID: host.ID, Name: "SB FP Sec",
		AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion,
	}
	ep := domain.ManagedEndpoint{
		ID: "ep-fp-sec", Name: "Entry FP Sec", InstanceID: inst.ID, Authentication: "principals",
		Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 12801},
	}
	for _, call := range []struct {
		p string
		b any
	}{
		{"hosts", host},
		{"core-instances", inst},
		{"managed-endpoints", ep},
	} {
		if c, _, r := req(t, admin, "POST", srv.URL+"/api/"+call.p, "", call.b); c != 200 && c != 201 {
			t.Fatalf("POST %s failed: %d %s", call.p, c, r)
		}
	}

	fpPayload := map[string]any{
		"id":         "fp-inline-sec",
		"name":       "Inline Secret Path",
		"enabled":    true,
		"exposure":   "public",
		"publicHost": "127.0.0.1",
		"publicPort": 12801,
		"hops": []map[string]any{
			{
				"kind":       "managed",
				"endpointId": ep.ID,
				"resources": []map[string]any{{
					"id":              "hop-srs",
					"updatePolicy":    "follow",
					"intervalSeconds": 3600,
					"formats": []map[string]any{{
						"format":        "srs",
						"formatVersion": 3,
						"location":      "remote",
						"url":           "https://cdn.example/hop.srs?token=secret-hop-url-tok",
						"revision":      "1",
						"digest":        "sha256:" + strings.Repeat("b", 64),
					}},
					"downloadHTTP": map[string]any{
						"headers": map[string][]string{"X-Auth": {"secret-hop-dl-hdr"}},
					},
				}},
			},
			{
				"kind":        "connector",
				"connectorId": "inline-hop-1",
				"connection": map[string]any{
					"protocol": "socks",
					"host":     "198.51.100.77",
					"port":     1080,
					"username": "hop-user",
					"password": "secret-inline-hop-pw",
				},
			},
		},
	}
	if c, _, r := req(t, admin, "POST", srv.URL+"/api/forwarding-paths", "", fpPayload); c != 200 && c != 201 {
		t.Fatalf("POST forwarding-paths failed: %d %s", c, r)
	}
	c, fpGetObj, fpGetRaw := req(t, admin, "GET", srv.URL+"/api/forwarding-paths/fp-inline-sec", "", nil)
	if c != 200 {
		t.Fatalf("GET forwarding-path failed: %d %s", c, fpGetRaw)
	}
	for _, leaked := range []string{"secret-inline-hop-pw", "secret-hop-dl-hdr", "secret-hop-url-tok"} {
		if strings.Contains(fpGetRaw, leaked) {
			t.Fatalf("GET forwarding-path leaked %q: %s", leaked, fpGetRaw)
		}
	}

	fpUpdate := map[string]any{
		"preserveExistingSecrets": true,
		"id":                      "fp-inline-sec",
		"name":                    "Inline Secret Path Renamed",
		"enabled":                 true,
		"exposure":                "public",
		"publicHost":              "127.0.0.1",
		"publicPort":              12801,
		"hops": []map[string]any{
			{
				"kind":       "managed",
				"endpointId": ep.ID,
				"resources": []map[string]any{{
					"id":              "hop-srs",
					"updatePolicy":    "follow",
					"intervalSeconds": 3600,
					"formats": []map[string]any{{
						"format":        "srs",
						"formatVersion": 3,
						"location":      "remote",
						"url":           fpGetObj["hops"].([]any)[0].(map[string]any)["resources"].([]any)[0].(map[string]any)["formats"].([]any)[0].(map[string]any)["url"],
						"revision":      "1",
						"digest":        "sha256:" + strings.Repeat("b", 64),
					}},
					"downloadHTTP": map[string]any{},
				}},
			},
			{
				"kind":        "connector",
				"connectorId": "inline-hop-1",
				"connection": map[string]any{
					"protocol": "socks",
					"host":     "198.51.100.77",
					"port":     1080,
					"username": "hop-user",
				},
			},
		},
	}
	if c, _, r := req(t, admin, "PUT", srv.URL+"/api/forwarding-paths/fp-inline-sec", "", fpUpdate); c != 200 {
		t.Fatalf("PUT forwarding-path with redacted secrets failed: %d %s", c, r)
	}
	var storedRaw map[string]any
	if err := s.Get("forwarding-paths", "fp-inline-sec", &storedRaw); err != nil {
		t.Fatal(err)
	}
	storedBytes, err := json.Marshal(storedRaw)
	if err != nil {
		t.Fatal(err)
	}
	for _, preserved := range []string{"secret-inline-hop-pw", "secret-hop-dl-hdr", "secret-hop-url-tok"} {
		if !strings.Contains(string(storedBytes), preserved) {
			t.Fatalf("redacted PUT lost preserved secret %q in stored forwarding-path: %s", preserved, string(storedBytes))
		}
	}
}

func TestRound3SourceRefreshSynchronizesForwardingPathBalancersAndSkipsSyntheticInstanceDeployments(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()

	// Create an operator-owned text source with 1 initial node (198.51.100.10:1080).
	srcInput := map[string]any{
		"id":      "fp-pool",
		"name":    "FP Pool",
		"kind":    "text",
		"format":  "uri-list",
		"content": "socks5://u1:p1@198.51.100.10:1080#NodeA1\nsocks5://u1:p1@198.51.100.11:1080#NodeA2",
		"enabled": true,
	}
	code, createdSrc, raw := req(t, admin, http.MethodPost, srv.URL+"/api/me/sources", "", srcInput)
	if code != http.StatusOK {
		t.Fatalf("create admin source failed: %d %s", code, raw)
	}
	snap1 := createdSrc["snapshot"].(map[string]any)["snapshotId"].(string)

	host := domain.Host{ID: "h-sync", Name: "Host Sync", Address: "127.0.0.1"}
	inst := domain.CoreInstance{
		ID: "inst-sync", HostID: host.ID, Name: "SB Sync",
		AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion,
	}
	ep := domain.ManagedEndpoint{
		ID: "ep-sync", Name: "Entry Sync", InstanceID: inst.ID, Authentication: "principals",
		Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 13801},
	}
	for _, call := range []struct {
		p string
		b any
	}{
		{"hosts", host},
		{"core-instances", inst},
		{"managed-endpoints", ep},
		{"agent/enrollments", map[string]any{"nodeId": host.ID, "instanceId": inst.ID, "expiresAt": time.Now().UTC().Add(24 * time.Hour)}},
	} {
		if c, _, r := req(t, admin, "POST", srv.URL+"/api/"+call.p, "", call.b); c != 200 && c != 201 {
			t.Fatalf("POST %s failed: %d %s", call.p, c, r)
		}
	}

	// Create a ForwardingPath whose hop balancer follows fp-pool (followUpdates: true).
	fpPayload := map[string]any{
		"id":         "fp-followed",
		"name":       "Followed Path",
		"enabled":    true,
		"exposure":   "public",
		"publicHost": "127.0.0.1",
		"publicPort": 13801,
		"hops": []map[string]any{{
			"kind":          "managed",
			"endpointId":    ep.ID,
			"defaultAction": map[string]any{"kind": "balancer", "ref": "bal-pool"},
			"connectors": []map[string]any{
				{
					"id":         "c-node-a1",
					"name":       "NodeA1",
					"connection": map[string]any{"protocol": "socks", "host": "198.51.100.10", "port": 1080, "username": "u1", "password": "p1"},
				},
				{
					"id":         "c-node-a2",
					"name":       "NodeA2",
					"connection": map[string]any{"protocol": "socks", "host": "198.51.100.11", "port": 1080, "username": "u1", "password": "p1"},
				},
			},
			"balancers": []map[string]any{{
				"id":           "bal-pool",
				"name":         "Pool Balancer",
				"kind":         "url-test",
				"probeUrl":     "https://cp.cloudflare.com/generate_204",
				"connectorIds": []string{"c-node-a1", "c-node-a2"},
				"sources": []map[string]any{{
					"ownerId":       "operator",
					"sourceId":      "fp-pool",
					"snapshotId":    snap1,
					"connectorIds":  []string{"c-node-a1", "c-node-a2"},
					"followUpdates": true,
				}},
			}},
		}},
	}
	if c, _, r := req(t, admin, "POST", srv.URL+"/api/forwarding-paths", "", fpPayload); c != 200 && c != 201 {
		t.Fatalf("POST forwarding-paths failed: %d %s", c, r)
	}
	syncUser := inviteClient(t, s, srv, "sync-user")
	syncPlan := service.Plan{ID: "svc-sync", Name: "Service Sync", QuotaBytes: 1 << 20, RouteIDs: []string{"fp-followed"}, Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}}
	if c, _, r := req(t, admin, "POST", srv.URL+"/api/services", "", syncPlan); c != 200 && c != 201 {
		t.Fatalf("POST services failed: %d %s", c, r)
	}
	if c, _, r := req(t, admin, "PUT", srv.URL+"/api/users/"+syncUser.id+"/entitlement", "", service.Entitlement{ServiceID: syncPlan.ID, Cycle: syncPlan.Cycle}); c != 200 {
		t.Fatalf("PUT entitlement failed: %d %s", c, r)
	}
	if c, _, r := req(t, admin, "POST", srv.URL+"/api/forwarding-paths/fp-followed/principals", "", map[string]any{"accountId": syncUser.id, "entryId": "grant-sync", "credentialVersion": "v1"}); c != 200 && c != 201 {
		t.Fatalf("POST principal failed: %d %s", c, r)
	}

	// Deploy once so a synthetic instdeploy_inst-sync record exists in server-deployments.
	c, prev, r := req(t, admin, "GET", srv.URL+"/api/instance-deployments/"+inst.ID+"/preview", "", nil)
	if c != 200 || prev["fingerprint"] == nil {
		t.Fatalf("preview failed: %d %s", c, r)
	}
	c, _, r = req(t, admin, "POST", srv.URL+"/api/instance-deployments/deploy", "", map[string]any{
		"operationId":          "op-sync-1",
		"leaseSeconds":         300,
		"accessAllowed":        true,
		"quotaCertain":         true,
		"expectedFingerprints": map[string]string{inst.ID: prev["fingerprint"].(string)},
	})
	if c != 200 {
		t.Fatalf("deploy failed: %d %s", c, r)
	}
	var instDeployBefore json.RawMessage
	if err := s.Get("server-deployments", "instdeploy_"+inst.ID, &instDeployBefore); err != nil {
		t.Fatalf("expected instdeploy_%s in server-deployments: %v", inst.ID, err)
	}

	// Update fp-pool to 198.51.100.20:1080 + 198.51.100.21:1080:
	// - forwarding-paths/fp-followed must synchronize automatically to the 2 new nodes.
	// - synthetic instdeploy_inst-sync in server-deployments must remain untouched until explicit deploy.
	srcInput["content"] = "socks5://u2:p2@198.51.100.20:1080#NodeB\nsocks5://u3:p3@198.51.100.21:1080#NodeC"
	if code, _, raw := req(t, admin, http.MethodPut, srv.URL+"/api/me/sources/fp-pool", "", srcInput); code != http.StatusOK {
		t.Fatalf("update admin source failed: %d %s", code, raw)
	}

	var instDeployAfter json.RawMessage
	if err := s.Get("server-deployments", "instdeploy_"+inst.ID, &instDeployAfter); err != nil {
		t.Fatal(err)
	}
	if string(instDeployAfter) != string(instDeployBefore) {
		t.Fatalf("synthetic instdeploy_%s record was directly mutated by source refresh instead of skipping instdeploy_*", inst.ID)
	}

	c, _, fpAfterRaw := req(t, admin, "GET", srv.URL+"/api/forwarding-paths/fp-followed", "", nil)
	if c != 200 {
		t.Fatalf("GET forwarding-path after source update failed: %d %s", c, fpAfterRaw)
	}
	if !strings.Contains(fpAfterRaw, "198.51.100.20") || !strings.Contains(fpAfterRaw, "198.51.100.21") || strings.Contains(fpAfterRaw, "198.51.100.10") {
		t.Fatalf("expected forwarding-path balancer connectors synchronized to 198.51.100.20 & .21, got: %s", fpAfterRaw)
	}
}
