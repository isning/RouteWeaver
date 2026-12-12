package httpapi_test

import (
	"encoding/json"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
	"testing"
	"time"
)

func TestPlatformCreationRequiresVerifiedIndependentMetering(t *testing.T) {
	f := newRotationRecoveryFixture(t)
	input := map[string]string{"id": "new-device", "name": "device", "profileId": "rotation-profile"}
	preview := func(available bool, reason string) {
		t.Helper()
		code, out, raw := req(t, f.owner.c, "POST", f.srv.URL+"/api/me/outputs/preview", f.owner.csrf, input)
		if code != 200 {
			t.Fatalf("preview %d %s", code, raw)
		}
		eligibility, ok := out["independentMetering"].(map[string]any)
		if !ok || eligibility["required"] != true || eligibility["available"] != available {
			t.Fatalf("eligibility %v", eligibility)
		}
		if reason != "" && eligibility["reason"] != reason {
			t.Fatalf("reason %v", eligibility)
		}
		for _, kind := range []string{"outputs", "output-attribution-intents"} {
			var value json.RawMessage
			if err := f.s.TenantGet(f.owner.id, kind, input["id"], &value); err != store.ErrNotFound {
				t.Fatalf("preview persisted %s: %v", kind, err)
			}
		}
	}
	preview(false, "authorization_required")
	code, _, _ := req(t, f.owner.c, "POST", f.srv.URL+"/api/me/outputs", f.owner.csrf, input)
	if code != 422 {
		t.Fatalf("ordinary pure platform bypass %d", code)
	}
	code, _, raw := req(t, f.admin, "PUT", f.srv.URL+"/api/server-deployments/rotation-path/principal-delegation", "", map[string]any{"enabled": true, "allowedRouteIds": []string{"rotation-line"}, "maxPrincipalsPerUser": 4, "maxPendingIntents": 1, "allowRuntimeRestart": true, "expiresAt": time.Now().Add(time.Hour)})
	if code != 200 {
		t.Fatalf("enable %d %s", code, raw)
	}
	preview(true, "")
	code, _, _ = req(t, f.owner.c, "POST", f.srv.URL+"/api/me/outputs", f.owner.csrf, input)
	if code != 422 {
		t.Fatalf("enabled ordinary bypass %d", code)
	}
	code, _, raw = req(t, f.owner.c, "POST", f.srv.URL+"/api/me/outputs/independent", f.owner.csrf, input)
	if code != 202 {
		t.Fatalf("real reservation %d %s", code, raw)
	}
}

func TestForwardingPathOutputDoesNotRequireLegacyIndependentMetering(t *testing.T) {
	f := newPathFixture(t)
	alice := inviteClient(t, f.s, f.srv, "fp-owner")
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-fp-vless", Name: "FP VLESS", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 11443},
	})
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "pub-fp", "name": "FP Route", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 11443,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-fp-vless"}},
	}, 200)
	if err := f.s.Put("routes", "pub-fp", domain.Route{ID: "pub-fp", Name: "FP Route", UserIDs: []string{alice.id}}); err != nil {
		t.Fatal(err)
	}
	entry := f.call(t, "POST", "forwarding-paths/pub-fp/principals", map[string]any{
		"accountId": alice.id, "credentialVersion": "v1",
	}, 201)
	entryID := entry["entryId"].(string)

	preview := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	f.call(t, "POST", "instance-deployments/deploy", map[string]any{
		"operationId":          "op-fp-metering-1",
		"leaseSeconds":         600,
		"accessAllowed":        true,
		"quotaCertain":         true,
		"expectedFingerprints": map[string]string{"core-us": preview["fingerprint"].(string)},
	}, 200)
	f.observeCurrentDesired(t, "core-us")

	// Simulate migrated legacy residue: grant carries an old ServerDeployment ID and
	// a stale enabled principal-delegation record covering pub-fp still exists in store.
	var grant httpapi.PublicEntryGrant
	if err := f.s.TenantGet(alice.id, "platform-entries", entryID, &grant); err != nil {
		t.Fatal(err)
	}
	grant.DeploymentID = "dep-legacy-fleet"
	if err := f.s.TenantPut(alice.id, "platform-entries", entryID, grant); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Put("principal-delegations", "dep-legacy-fleet", map[string]any{
		"deploymentId":    "dep-legacy-fleet",
		"enabled":         true,
		"allowedRouteIds": []string{"pub-fp"},
		"expiresAt":       time.Now().UTC().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	profile := httpapi.Profile{
		ID:               "prof-fp",
		Name:             "FP Profile",
		Target:           render.Target{AdapterID: "mihomo", Version: render.MihomoVersion},
		Mode:             render.FullConfig,
		PlatformEntryIDs: []string{entryID},
		IR: domain.ClientProfileIR{
			SchemaVersion: "1.0",
			DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: entryID},
		},
	}
	if code, _, raw := req(t, alice.c, "POST", f.srv.URL+"/api/me/profiles", alice.csrf, profile); code != 200 {
		t.Fatalf("save profile %d %s", code, raw)
	}

	input := map[string]string{"id": "out-fp", "name": "FP Sub", "profileId": "prof-fp"}
	code, out, raw := req(t, alice.c, "POST", f.srv.URL+"/api/me/outputs/preview", alice.csrf, input)
	if code != 200 {
		t.Fatalf("preview %d %s", code, raw)
	}
	eligibility, ok := out["independentMetering"].(map[string]any)
	if !ok || eligibility["required"] != false || eligibility["reason"] != "not_required" {
		t.Fatalf("ForwardingPath profile must not require legacy independent metering, got %v", eligibility)
	}
	code, _, raw = req(t, alice.c, "POST", f.srv.URL+"/api/me/outputs", alice.csrf, input)
	if code != 201 {
		t.Fatalf("direct output creation on ForwardingPath profile failed: %d %s", code, raw)
	}
}
