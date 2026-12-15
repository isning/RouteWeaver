package httpapi_test

import (
	"encoding/json"
	"testing"
	"time"

	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

func TestUsernameTransitReprovisionAndRelayAttributionClaimRefresh(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	user := inviteClient(t, s, srv, "relay-user")

	mustPostAdmin := func(path string, body any) {
		t.Helper()
		c, _, r := req(t, admin, "POST", srv.URL+"/api/"+path, "", body)
		if c != 200 && c != 201 {
			t.Fatalf("POST /api/%s failed: %d %s", path, c, r)
		}
	}

	host := domain.Host{ID: "h-relay", Name: "Host Relay", Address: "127.0.0.1"}
	instEntry := domain.CoreInstance{
		ID:        "inst-entry",
		HostID:    host.ID,
		Name:      "SingBox Entry",
		AdapterID: render.ServerAdapterManagedSingBox,
		Version:   render.ManagedSingBoxVersion,
	}
	instRelay := domain.CoreInstance{
		ID:        "inst-relay",
		HostID:    host.ID,
		Name:      "SingBox Relay",
		AdapterID: render.ServerAdapterManagedSingBox,
		Version:   render.ManagedSingBoxVersion,
	}
	mustPostAdmin("hosts", host)
	for _, inst := range []domain.CoreInstance{instEntry, instRelay} {
		mustPostAdmin("core-instances", inst)
		mustPostAdmin("agent/enrollments", map[string]any{
			"nodeId":     host.ID,
			"instanceId": inst.ID,
			"expiresAt":  time.Now().UTC().Add(24 * time.Hour),
		})
	}

	epEntry := domain.ManagedEndpoint{
		ID:             "ep-socks-entry",
		Name:           "Socks Entry",
		InstanceID:     instEntry.ID,
		Authentication: "principals",
		Connection:     domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 10801},
	}
	epRelay1 := domain.ManagedEndpoint{
		ID:             "ep-socks-relay1",
		Name:           "Socks Relay 1",
		InstanceID:     instRelay.ID,
		Authentication: "principals",
		Connection:     domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 10802},
	}
	epRelay2 := domain.ManagedEndpoint{
		ID:             "ep-socks-relay2",
		Name:           "Socks Relay 2",
		InstanceID:     instRelay.ID,
		Authentication: "principals",
		Connection:     domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 10803},
	}
	for _, ep := range []domain.ManagedEndpoint{epEntry, epRelay1, epRelay2} {
		mustPostAdmin("managed-endpoints", ep)
	}
	mustPostAdmin("forwarding-paths", map[string]any{
		"id":         "fp-socks-multi",
		"name":       "Socks Multihop",
		"enabled":    true,
		"exposure":   "public",
		"publicHost": "127.0.0.1",
		"publicPort": 10801,
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": epEntry.ID},
			{"kind": "managed", "endpointId": epRelay1.ID},
		},
	})

	plan := service.Plan{
		ID:         "relay-service",
		Name:       "Relay Service",
		QuotaBytes: 1 << 20,
		RouteIDs:   []string{"fp-socks-multi"},
		Cycle:      service.CyclePolicy{Mode: "none", Timezone: "UTC+8"},
	}
	mustPostAdmin("services", plan)
	code, _, raw := req(t, admin, "PUT", srv.URL+"/api/users/"+user.id+"/entitlement", "", service.Entitlement{ServiceID: plan.ID, Cycle: plan.Cycle})
	if code != 200 {
		t.Fatalf("PUT entitlement failed: %d %s", code, raw)
	}

	deployAndObserve := func(opID string) {
		t.Helper()
		fps := map[string]string{}
		for _, id := range []string{instEntry.ID, instRelay.ID} {
			c, prev, r := req(t, admin, "GET", srv.URL+"/api/instance-deployments/"+id+"/preview", "", nil)
			if c != 200 {
				t.Fatalf("preview %s failed: %d %s", id, c, r)
			}
			fpStr, _ := prev["fingerprint"].(string)
			if fpStr == "" {
				t.Fatalf("preview %s had no fingerprint: %s", id, r)
			}
			fps[id] = fpStr
		}
		c, _, r := req(t, admin, "POST", srv.URL+"/api/instance-deployments/deploy", "", map[string]any{
			"operationId":          opID,
			"leaseSeconds":         300,
			"accessAllowed":        true,
			"quotaCertain":         true,
			"expectedFingerprints": fps,
		})
		if c != 200 {
			t.Fatalf("deploy %s failed: %d %s", opID, c, r)
		}
		for _, id := range []string{instEntry.ID, instRelay.ID} {
			var d controlprotocol.Desired
			if err := s.Get("agent-desired", id, &d); err != nil {
				t.Fatal(err)
			}
			identity := d.Identity()
			if err := s.Put("agent-observations", id, controlprotocol.State{
				HighestAccepted: d.Generation,
				Desired:         &identity,
				Phase:           controlprotocol.ObservedConformant,
				NativeChecked:   true,
				Observed: &controlprotocol.Observation{
					Identity:   identity,
					Known:      true,
					Quiescent:  true,
					ObservedAt: time.Now().UTC(),
				},
			}); err != nil {
				t.Fatal(err)
			}
		}
	}

	// 1. Provision base entry principal across socks entry + socks transit.
	mustPostAdmin("forwarding-paths/fp-socks-multi/principals", map[string]any{
		"accountId":         user.id,
		"entryId":           "grant-base",
		"credentialVersion": "v1",
	})
	deployAndObserve("deploy-initial")

	// 2. Create user profile referencing platform entry and publish an Output so an attributed sub-grant + claim exist.
	profile := httpapi.Profile{
		ID:               "prof-socks",
		Name:             "Socks Profile",
		Target:           render.Target{AdapterID: "mihomo", Version: render.MihomoVersion},
		Mode:             render.FullConfig,
		PlatformEntryIDs: []string{"grant-base"},
		IR:               domain.ClientProfileIR{SchemaVersion: "1.0", DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "grant-base"}},
	}
	code, _, raw = req(t, user.c, "POST", srv.URL+"/api/me/profiles", user.csrf, profile)
	if code != 200 {
		t.Fatalf("create profile failed: %d %s", code, raw)
	}
	code, _, raw = req(t, user.c, "POST", srv.URL+"/api/me/outputs", user.csrf, map[string]string{
		"id":        "out-socks",
		"name":      "Socks Sub",
		"profileId": "prof-socks",
	})
	if code != 201 {
		t.Fatalf("publish output failed: %d %s", code, raw)
	}

	// 3. Edit ForwardingPath exit from epRelay1 -> epRelay2 (both socks on instRelay!) via PUT /api/forwarding-paths/{id}.
	code, _, raw = req(t, admin, "PUT", srv.URL+"/api/forwarding-paths/fp-socks-multi", "", map[string]any{
		"id":         "fp-socks-multi",
		"name":       "Socks Multihop",
		"enabled":    true,
		"exposure":   "public",
		"publicHost": "127.0.0.1",
		"publicPort": 10801,
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": epEntry.ID},
			{"kind": "managed", "endpointId": epRelay2.ID},
		},
	})
	if code != 200 {
		t.Fatalf("PUT forwarding-path switching socks transit hop on same relay instance failed: %d %s", code, raw)
	}

	// 4. Verify an output-attribution-claims record exists for epRelay2 (TransitRelay: true).
	claims, err := s.List("output-attribution-claims")
	if err != nil {
		t.Fatal(err)
	}
	foundRelay2Claim := false
	for _, cRaw := range claims {
		var claim store.OutputAttributionClaim
		if json.Unmarshal(cRaw, &claim) == nil && claim.Binding.UserID == user.id && claim.Binding.OutputID == "out-socks" && claim.Binding.EntryID == epRelay2.ID && claim.Binding.TransitRelay {
			foundRelay2Claim = true
			break
		}
	}
	if !foundRelay2Claim {
		t.Fatalf("expected output-attribution-claims record for transit relay hop %s after PUT /api/forwarding-paths/fp-socks-multi", epRelay2.ID)
	}
}

func TestOutputPublishSucceedsWhenTransitPathEntryDefaultActionIsReject(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	user := inviteClient(t, s, srv, "user-transit-reject")

	mustPostAdmin := func(path string, body any) {
		t.Helper()
		c, _, r := req(t, admin, "POST", srv.URL+"/api/"+path, "", body)
		if c != 200 && c != 201 {
			t.Fatalf("POST /api/%s failed: %d %s", path, c, r)
		}
	}

	host := domain.Host{ID: "host-rj-entry", Name: "Entry Host", Address: "127.0.0.1"}
	instEntry := domain.CoreInstance{ID: "core-rj-entry", Name: "Entry Core", HostID: host.ID, AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	instRelay := domain.CoreInstance{ID: "core-rj-relay", Name: "Relay Core", HostID: host.ID, AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	mustPostAdmin("hosts", host)
	for _, inst := range []domain.CoreInstance{instEntry, instRelay} {
		mustPostAdmin("core-instances", inst)
		mustPostAdmin("agent/enrollments", map[string]any{
			"nodeId":     host.ID,
			"instanceId": inst.ID,
			"expiresAt":  time.Now().UTC().Add(24 * time.Hour),
		})
	}

	ssKey := "AAAAAAAAAAAAAAAAAAAAAA=="
	epEntry := domain.ManagedEndpoint{
		ID:             "ep-rj-entry",
		Name:           "Entry VLESS",
		InstanceID:     instEntry.ID,
		Authentication: "principals",
		Connection:     domain.Connection{Protocol: "vless", Host: "0.0.0.0", Port: 29101},
	}
	epRelay := domain.ManagedEndpoint{
		ID:             "ep-rj-relay",
		Name:           "Relay SS2022",
		InstanceID:     instRelay.ID,
		Authentication: "principals",
		Connection:     domain.Connection{Protocol: "shadowsocks", Host: "0.0.0.0", Port: 29102, Method: "2022-blake3-aes-128-gcm", Password: ssKey},
	}
	for _, ep := range []domain.ManagedEndpoint{epEntry, epRelay} {
		mustPostAdmin("managed-endpoints", ep)
	}

	mustPostAdmin("forwarding-paths", map[string]any{
		"id":         "fp-rj-transit",
		"name":       "DE->US Transit",
		"enabled":    true,
		"exposure":   "public",
		"publicHost": "127.0.0.1",
		"publicPort": 29101,
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": epEntry.ID, "defaultAction": map[string]any{"kind": "reject"}},
			{"kind": "managed", "endpointId": epRelay.ID},
		},
	})

	plan := service.Plan{
		ID:         "rj-service",
		Name:       "Reject Transit Service",
		QuotaBytes: 1 << 20,
		RouteIDs:   []string{"fp-rj-transit"},
		Cycle:      service.CyclePolicy{Mode: "none", Timezone: "UTC+8"},
	}
	mustPostAdmin("services", plan)
	if code, _, raw := req(t, admin, "PUT", srv.URL+"/api/users/"+user.id+"/entitlement", "", service.Entitlement{ServiceID: plan.ID, Cycle: plan.Cycle}); code != 200 {
		t.Fatalf("PUT entitlement failed: %d %s", code, raw)
	}

	deployAndObserve := func(opID string) {
		t.Helper()
		fps := map[string]string{}
		for _, id := range []string{instEntry.ID, instRelay.ID} {
			c, prev, r := req(t, admin, "GET", srv.URL+"/api/instance-deployments/"+id+"/preview", "", nil)
			if c != 200 {
				t.Fatalf("preview %s failed: %d %s", id, c, r)
			}
			fps[id], _ = prev["fingerprint"].(string)
		}
		if c, _, r := req(t, admin, "POST", srv.URL+"/api/instance-deployments/deploy", "", map[string]any{
			"operationId":          opID,
			"leaseSeconds":         300,
			"accessAllowed":        true,
			"quotaCertain":         true,
			"expectedFingerprints": fps,
		}); c != 200 {
			t.Fatalf("deploy %s failed: %d %s", opID, c, r)
		}
		for _, id := range []string{instEntry.ID, instRelay.ID} {
			var d controlprotocol.Desired
			if err := s.Get("agent-desired", id, &d); err != nil {
				t.Fatal(err)
			}
			identity := d.Identity()
			if err := s.Put("agent-observations", id, controlprotocol.State{
				HighestAccepted: d.Generation,
				Desired:         &identity,
				Phase:           controlprotocol.ObservedConformant,
				NativeChecked:   true,
				Observed: &controlprotocol.Observation{
					Identity:   identity,
					Known:      true,
					Quiescent:  true,
					ObservedAt: time.Now().UTC(),
				},
			}); err != nil {
				t.Fatal(err)
			}
		}
	}

	mustPostAdmin("forwarding-paths/fp-rj-transit/principals", map[string]any{
		"accountId":         user.id,
		"entryId":           "grant-rj-base",
		"credentialVersion": "v1",
	})
	deployAndObserve("deploy-rj-1")

	prof := httpapi.Profile{
		ID:               "prof-rj",
		Name:             "Transit Reject Profile",
		Target:           render.Target{AdapterID: "mihomo", Version: render.MihomoVersion},
		Mode:             render.FullConfig,
		PlatformEntryIDs: []string{"grant-rj-base"},
		IR:               domain.ClientProfileIR{SchemaVersion: "1.0", DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "grant-rj-base"}},
	}
	if code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles", user.csrf, prof); code != 200 {
		t.Fatalf("create profile failed: %d %s", code, raw)
	}
	if code, _, raw := req(t, user.c, "POST", srv.URL+"/api/me/outputs", user.csrf, map[string]string{
		"id":        "out-rj",
		"name":      "Transit Sub",
		"profileId": "prof-rj",
	}); code != 201 {
		t.Fatalf("create output failed: %d %s", code, raw)
	}
	deployAndObserve("deploy-rj-2")

	prof.Name = "Transit Reject Profile Updated"
	if code, _, raw := req(t, user.c, "PUT", srv.URL+"/api/me/profiles/prof-rj", user.csrf, prof); code != 200 {
		t.Fatalf("update profile failed: %d %s", code, raw)
	}
	code, preview, raw := req(t, user.c, "POST", srv.URL+"/api/me/profiles/prof-rj/preview", user.csrf, map[string]any{"outputId": "out-rj"})
	if code != 200 {
		t.Fatalf("preview output failed: %d %s", code, raw)
	}
	if code, _, raw = req(t, user.c, "POST", srv.URL+"/api/me/outputs/out-rj/publish", user.csrf, map[string]any{"previewDigest": preview["previewDigest"]}); code != 200 {
		t.Fatalf("explicit /publish on reject-default transit path failed: %d %s", code, raw)
	}
}
