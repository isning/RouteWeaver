package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/observability"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

func observeRotationForwardingInstances(t *testing.T, f *rotationRecoveryFixture) {
	t.Helper()
	for _, id := range []string{"rotation-core", "rotation-transit"} {
		var d controlprotocol.Desired
		if e := f.s.Get("agent-desired", id, &d); e != nil {
			t.Fatal(e)
		}
		identity := d.Identity()
		if e := f.s.Put("agent-observations", id, controlprotocol.State{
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
		}); e != nil {
			t.Fatal(e)
		}
	}
}

func newActionsAttributedFixture(t *testing.T, extra ...string) *rotationRecoveryFixture {
	t.Helper()
	return newActionsAttributedFixtureAtHosts(t, false, extra...)
}

func newActionsAttributedFixtureAtHosts(t *testing.T, splitHosts bool, extra ...string) *rotationRecoveryFixture {
	t.Helper()
	s, srv := makeServer(t)
	f := &rotationRecoveryFixture{
		t:     t,
		s:     s,
		srv:   srv,
		admin: operatorClient(),
		owner: inviteClient(t, s, srv, "rotation-owner"),
		other: inviteClient(t, s, srv, "rotation-other"),
	}
	host := domain.Host{ID: "rotation-host", Name: "Synthetic rotation host", Address: "127.0.0.1"}
	entryCore := domain.CoreInstance{ID: "rotation-core", HostID: host.ID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	transitCore := domain.CoreInstance{ID: "rotation-transit", HostID: host.ID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	f.postAdmin("hosts", host)
	if splitHosts {
		transitCore.HostID = "rotation-transit-host"
		f.postAdmin("hosts", domain.Host{ID: transitCore.HostID, Name: "Synthetic transit host", Address: "127.0.0.1"})
	}
	for _, core := range []domain.CoreInstance{entryCore, transitCore} {
		f.postAdmin("core-instances", core)
		f.postAdmin("agent/enrollments", map[string]any{
			"nodeId":     core.HostID,
			"instanceId": core.ID,
			"expiresAt":  time.Now().UTC().Add(time.Hour),
		})
	}
	entry := domain.ManagedEndpoint{
		ID: "rotation-entry", InstanceID: entryCore.ID, Name: "Synthetic public entry", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 12345},
	}
	transit := domain.ManagedEndpoint{
		ID: "rotation-exit", InstanceID: transitCore.ID, Name: "Synthetic transit", Authentication: "principals",
		Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 12346},
	}
	for _, endpoint := range []domain.ManagedEndpoint{entry, transit} {
		f.postAdmin("managed-endpoints", endpoint)
	}
	f.postAdmin("forwarding-paths", map[string]any{
		"id":         "rotation-line",
		"name":       "Synthetic rotation line",
		"enabled":    true,
		"exposure":   "public",
		"publicHost": "127.0.0.1",
		"publicPort": 12345,
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": entry.ID},
			{"kind": "managed", "endpointId": transit.ID},
		},
	})
	plan := service.Plan{
		ID: "rotation-service", Name: "Synthetic service", QuotaBytes: 1 << 20,
		RouteIDs: []string{"rotation-line"}, Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"},
	}
	f.postAdmin("services", plan)
	code, _, rawEnt := req(t, f.admin, "PUT", srv.URL+"/api/users/"+f.owner.id+"/entitlement", "", service.Entitlement{ServiceID: plan.ID, Cycle: plan.Cycle})
	if code != 200 {
		t.Fatalf("synthetic entitlement status=%d: %s", code, rawEnt)
	}
	entryIDs := append([]string{"rotation-grant"}, extra...)
	for _, id := range entryIDs {
		f.postAdmin("forwarding-paths/rotation-line/principals", map[string]any{
			"accountId":         f.owner.id,
			"entryId":           id,
			"credentialVersion": "credential-v1",
		})
	}
	fps := map[string]string{}
	for _, coreID := range []string{"rotation-core", "rotation-transit"} {
		c, prev, r := req(t, f.admin, "GET", srv.URL+"/api/instance-deployments/"+coreID+"/preview", "", nil)
		if c != 200 {
			t.Fatalf("preview %s status=%d: %s", coreID, c, r)
		}
		fps[coreID] = prev["fingerprint"].(string)
	}
	f.postAdmin("instance-deployments/deploy", map[string]any{
		"operationId":          "actions-attributed-baseline",
		"leaseSeconds":         300,
		"accessAllowed":        true,
		"quotaCertain":         true,
		"expectedFingerprints": fps,
	})
	observeRotationForwardingInstances(t, f)

	profile := httpapi.Profile{
		ID:               "rotation-profile",
		Name:             "Shared synthetic profile",
		Target:           render.Target{AdapterID: "mihomo", Version: render.MihomoVersion},
		Mode:             render.FullConfig,
		PlatformEntryIDs: entryIDs,
		IR:               domain.ClientProfileIR{SchemaVersion: "1.0", DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "rotation-grant"}},
	}
	f.ownerRequest("POST", "/me/profiles", profile, 200)

	code, created, raw := req(t, f.owner.c, "POST", f.srv.URL+"/api/me/outputs", f.owner.csrf, map[string]string{
		"id": "isolated", "name": "Independent", "profileId": "rotation-profile",
	})
	if code != 201 {
		t.Fatal(code, raw)
	}
	if created["trafficAttribution"] != "independent-managed" {
		t.Fatalf("expected unified independent-managed attribution, got %v", created["trafficAttribution"])
	}
	observeRotationForwardingInstances(t, f)
	return f
}

func TestActionsAttributedPlatformRealPublication(t *testing.T) {
	f := newActionsAttributedFixture(t)
	var output httpapi.Output
	if err := f.s.TenantGet(f.owner.id, "outputs", "isolated", &output); err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, changed, unchecked bool) {
		t.Helper()
		code, v, raw := req(t, f.owner.c, "GET", f.srv.URL+"/api/me/actions", "", nil)
		if code != 200 {
			t.Fatal(raw)
		}
		deferred := false
		for _, x := range v["uncheckedOutputs"].([]any) {
			if x.(map[string]any)["id"] == "isolated" {
				deferred = true
			}
		}
		if deferred != unchecked {
			t.Fatalf("unchecked=%v want=%v: %s", deferred, unchecked, raw)
		}
		if !unchecked {
			got := httpapi.CompareAttributedCaptureForTest(t, f.s, f.owner.id, "isolated", func() {})
			wantState := "unchanged"
			if changed {
				wantState = "changed"
			}
			if got["state"] != wantState {
				t.Fatalf("state=%q want=%q (%v)", got["state"], wantState, got)
			}
		}
		var saved httpapi.Output
		if err := f.s.TenantGet(f.owner.id, "outputs", "isolated", &saved); err != nil || !reflect.DeepEqual(saved, output) {
			t.Fatal("automatic comparison changed output", err)
		}
	}
	check(t, false, false)
	var profile httpapi.Profile
	if err := f.s.TenantGet(f.owner.id, "profiles", "rotation-profile", &profile); err != nil {
		t.Fatal(err)
	}
	profile.IR.Rules = []domain.PolicyRule{{ID: "direct-example", Match: domain.MatchExpression{Op: "domain", Value: "example.com"}, Action: domain.ActionRef{Kind: "direct"}}}
	if err := f.s.TenantPut(f.owner.id, "profiles", profile.ID, profile); err != nil {
		t.Fatal(err)
	}
	check(t, true, false)

	rows, err := f.s.List("entry-admission-bindings")
	if err != nil {
		t.Fatal(err)
	}
	var binding store.EntryAdmissionBinding
	for _, raw := range rows {
		var b store.EntryAdmissionBinding
		if json.Unmarshal(raw, &b) != nil {
			t.Fatal("binding decode")
		}
		if b.OutputID == "isolated" && !b.TransitRelay {
			binding = b
			break
		}
	}
	if binding.GrantID == "" {
		t.Fatal("real isolated binding missing")
	}
	record, err := store.EntryAdmissionBindingRecord(binding)
	if err != nil {
		t.Fatal(err)
	}
	mutate := func(name, kind, id string, change func(map[string]any)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			var original json.RawMessage
			if e := f.s.Get(kind, id, &original); e != nil {
				t.Fatal(e)
			}
			var v map[string]any
			if e := json.Unmarshal(original, &v); e != nil {
				t.Fatal(e)
			}
			change(v)
			if e := f.s.Put(kind, id, v); e != nil {
				t.Fatal(e)
			}
			check(t, false, true)
			if e := f.s.Put(kind, id, original); e != nil {
				t.Fatal(e)
			}
			check(t, true, false)
			got := httpapi.CompareAttributedCaptureForTest(t, f.s, f.owner.id, "isolated", func() {
				if e := f.s.Put(kind, id, v); e != nil {
					t.Fatal(e)
				}
			})
			if got["state"] != "unavailable" {
				t.Fatal("second capture admitted changed proof", got)
			}
			if e := f.s.Put(kind, id, original); e != nil {
				t.Fatal(e)
			}
			check(t, true, false)
		})
	}
	grantKind := store.TenantKind(f.owner.id, "platform-entries")
	mutate("isolated-revoked", grantKind, binding.GrantID, func(v map[string]any) { v["revoked"] = true })
	mutate("isolated-foreign-owner", grantKind, binding.GrantID, func(v map[string]any) { v["userId"] = f.other.id })
	mutate("isolated-version", grantKind, binding.GrantID, func(v map[string]any) { v["outputRevision"] = "different" })
	mutate("isolated-parent-mismatch", grantKind, binding.GrantID, func(v map[string]any) { v["parentGrantId"] = "different" })
	mutate("binding-version", "entry-admission-bindings", record.ID, func(v map[string]any) { v["outputRevision"] = "different" })
	mutate("claim-owner", "output-attribution-claims", record.ID, func(v map[string]any) { v["binding"].(map[string]any)["userId"] = f.other.id })

	for _, kind := range []string{"entry-admission-bindings", "output-attribution-claims"} {
		t.Run("missing-"+kind, func(t *testing.T) {
			var raw json.RawMessage
			if err := f.s.Get(kind, record.ID, &raw); err != nil {
				t.Fatal(err)
			}
			if err := f.s.CompareSetsAndRemoveRecord(kind, record.ID, []store.RecordCompare{{Kind: kind, ID: record.ID, Expected: raw}}, nil); err != nil {
				t.Fatal(err)
			}
			check(t, false, true)
			if err := f.s.Put(kind, record.ID, raw); err != nil {
				t.Fatal(err)
			}
			check(t, true, false)
		})
	}

	mutate("entry-instance-host", "core-instances", "rotation-core", func(v map[string]any) { v["hostId"] = "different-host" })
	mutate("transit-instance-version", "core-instances", "rotation-transit", func(v map[string]any) { v["version"] = "different-version" })
	mutate("transit-proof-incomplete", "agent-observations", "rotation-transit", func(v map[string]any) { v["phase"] = "unknown" })
	mutate("enrollment-expiry", "instance-enrollments", "rotation-core", func(v map[string]any) { v["expiresAt"] = time.Now().Add(-time.Second).Format(time.RFC3339Nano) })
	for _, kind := range []string{"entry-admission-bindings", "output-attribution-claims"} {
		var raw json.RawMessage
		if e := f.s.Get(kind, record.ID, &raw); e != nil {
			t.Fatal(e)
		}
		got := httpapi.CompareAttributedCaptureForTest(t, f.s, f.owner.id, "isolated", func() {
			if e := f.s.CompareSetsAndRemoveRecord(kind, record.ID, []store.RecordCompare{{Kind: kind, ID: record.ID, Expected: raw}}, nil); e != nil {
				t.Fatal(e)
			}
		})
		if got["state"] != "unavailable" {
			t.Fatal("second capture deleted proof admitted", kind, got)
		}
		if e := f.s.Put(kind, record.ID, raw); e != nil {
			t.Fatal(e)
		}
		check(t, true, false)
	}
	got := httpapi.CompareAttributedCaptureForTest(t, f.s, f.owner.id, "isolated", func() {
		if e := f.s.Put("node-observability", "rotation-host", observability.State{Config: observability.Config{Provider: &observability.ProviderConfig{ExhaustionAction: "suspend-managed"}}}); e != nil {
			t.Fatal(e)
		}
	})
	if got["state"] != "unavailable" {
		t.Fatal("second capture provider insertion admitted", got)
	}
	if e := f.s.Put("node-observability", "rotation-host", observability.State{}); e != nil {
		t.Fatal(e)
	}
	check(t, true, false)

	var original httpapi.PublicEntryGrant
	if err := f.s.TenantGet(f.owner.id, "platform-entries", "rotation-grant", &original); err != nil {
		t.Fatal(err)
	}
	original.Revoked = true
	if err := f.s.TenantPut(f.owner.id, "platform-entries", "rotation-grant", original); err != nil {
		t.Fatal(err)
	}
	check(t, true, false)

	nowExhaust := time.Now().UTC()
	exhausted := observability.State{
		Config: observability.Config{Provider: &observability.ProviderConfig{
			Name: "Provider", Mode: "limited", Allowance: 1, Unit: "GB",
			CycleID: "cycle", CycleStart: nowExhaust.Add(-time.Hour), CycleEnd: nowExhaust.Add(time.Hour),
			NotificationSource: "provider_statement", ExhaustionAction: "suspend-managed",
		}},
		Statement: &observability.Statement{StatementInput: observability.StatementInput{CycleID: "cycle", UsedBytes: 2 << 30, ObservedAt: nowExhaust}},
	}
	if err := f.s.Put("node-observability", "rotation-host", exhausted); err != nil {
		t.Fatal(err)
	}
	check(t, false, true)

	now := time.Now().UTC()
	fresh := observability.State{Config: observability.Config{Provider: &observability.ProviderConfig{Name: "Provider", Mode: "limited", Allowance: 1, Unit: "GB", CycleID: "cycle", CycleStart: now.Add(-time.Hour), CycleEnd: now.Add(time.Hour), NotificationSource: "provider_statement", ExhaustionAction: "suspend-managed"}}, Statement: &observability.Statement{StatementInput: observability.StatementInput{CycleID: "cycle", UsedBytes: 10, ObservedAt: now}}}
	if err := observability.ValidateConfig(fresh.Config); err != nil {
		t.Fatal(err)
	}
	if reason, _ := observability.ManagedAdmission(fresh, now); reason != "" {
		t.Fatal("fixture should permit real managed admission", reason)
	}
	if err := f.s.Put("node-observability", "rotation-host", fresh); err != nil {
		t.Fatal(err)
	}
	check(t, true, false)
	code, v, raw := req(t, f.other.c, "GET", f.srv.URL+"/api/me/actions", "", nil)
	if code != 200 {
		t.Fatal(raw)
	}
	for _, x := range v["items"].([]any) {
		if x.(map[string]any)["id"] == "output:isolated" {
			t.Fatal("foreign output exposed")
		}
	}
}

func TestActionsAttributedMappingCannotSwapIsolatedGrants(t *testing.T) {
	f := newActionsAttributedFixture(t, "rotation-grant-two")
	check := func(unchecked bool) {
		t.Helper()
		code, v, raw := req(t, f.owner.c, "GET", f.srv.URL+"/api/me/actions", "", nil)
		if code != 200 {
			t.Fatal(raw)
		}
		if (len(v["uncheckedOutputs"].([]any)) == 1) != unchecked {
			t.Fatal(raw)
		}
	}
	check(false)
	var original json.RawMessage
	if err := f.s.TenantGet(f.owner.id, "outputs", "isolated", &original); err != nil {
		t.Fatal(err)
	}
	var output map[string]any
	if err := json.Unmarshal(original, &output); err != nil {
		t.Fatal(err)
	}
	grants := output["attribution"].(map[string]any)["grants"].(map[string]any)
	grants["rotation-grant"], grants["rotation-grant-two"] = grants["rotation-grant-two"], grants["rotation-grant"]
	if err := f.s.TenantPut(f.owner.id, "outputs", "isolated", output); err != nil {
		t.Fatal(err)
	}
	check(true)
	var after map[string]any
	if err := f.s.TenantGet(f.owner.id, "outputs", "isolated", &after); err != nil || !reflect.DeepEqual(after, output) {
		t.Fatal("comparison mutated swapped publication", err)
	}
	if err := f.s.TenantPut(f.owner.id, "outputs", "isolated", original); err != nil {
		t.Fatal(err)
	}
	check(false)
}

func TestUnifiedSubscriptionMeteringZeroChurnRepublishAndRevokeCleanup(t *testing.T) {
	f := newActionsAttributedFixture(t)
	var first httpapi.Output
	if err := f.s.TenantGet(f.owner.id, "outputs", "isolated", &first); err != nil {
		t.Fatal(err)
	}
	if first.Attribution == nil || len(first.Attribution.Grants) != 1 {
		t.Fatalf("expected isolated sub-grant on creation, got %+v", first.Attribution)
	}
	subGrantID := first.Attribution.Grants["rotation-grant"]
	attrRev := first.Attribution.Revision

	// 1. Rule-only profile edit + POST /api/me/outputs/isolated/publish must reuse
	// the exact same sub-grant and Attribution.Revision (zero credential churn).
	var p httpapi.Profile
	if err := f.s.TenantGet(f.owner.id, "profiles", "rotation-profile", &p); err != nil {
		t.Fatal(err)
	}
	p.IR.Rules = []domain.PolicyRule{{ID: "r1", Match: domain.MatchExpression{Op: "domain", Value: "test.invalid"}, Action: domain.ActionRef{Kind: "direct"}}}
	if err := f.s.TenantPut(f.owner.id, "profiles", p.ID, p); err != nil {
		t.Fatal(err)
	}
	code, _, raw := req(t, f.owner.c, "POST", f.srv.URL+"/api/me/outputs/isolated/publish", f.owner.csrf, map[string]any{})
	if code != 200 {
		t.Fatal(code, raw)
	}
	var second httpapi.Output
	if err := f.s.TenantGet(f.owner.id, "outputs", "isolated", &second); err != nil {
		t.Fatal(err)
	}
	if second.Attribution == nil || second.Attribution.Revision != attrRev || second.Attribution.Grants["rotation-grant"] != subGrantID {
		t.Fatalf("expected zero-churn attribution reuse (%s -> %s), got %+v", attrRev, subGrantID, second.Attribution)
	}
	if second.Token != first.Token {
		t.Fatalf("expected feed token preserved on republish")
	}

	// 2. Revoking the subscription marks the owned sub-grant Revoked and strips its principal.
	code, accessView, raw := req(t, f.owner.c, "GET", f.srv.URL+"/api/me/outputs", "", nil)
	if code != 200 {
		t.Fatal(code, raw)
	}
	var list []map[string]any
	if err := json.Unmarshal([]byte(raw), &list); err != nil || len(list) == 0 {
		t.Fatal(err, accessView, raw)
	}
	accessRev := list[0]["accessRevision"].(string)
	revokeReq, err := http.NewRequest("POST", f.srv.URL+"/api/me/outputs/isolated/revoke", nil)
	if err != nil {
		t.Fatal(err)
	}
	revokeReq.Header.Set("X-CSRF-Token", f.owner.csrf)
	revokeReq.Header.Set("If-Match", accessRev)
	revokeResp, err := f.owner.c.Do(revokeReq)
	if err != nil {
		t.Fatal(err)
	}
	rawBytes, _ := io.ReadAll(revokeResp.Body)
	revokeResp.Body.Close()
	code, raw = revokeResp.StatusCode, string(rawBytes)
	if code != 200 {
		t.Fatal(code, raw)
	}
	var subGrant httpapi.PublicEntryGrant
	if err := f.s.TenantGet(f.owner.id, "platform-entries", subGrantID, &subGrant); err != nil {
		t.Fatal(err)
	}
	if !subGrant.Revoked {
		t.Fatalf("expected sub-grant %s marked revoked on output revoke", subGrantID)
	}
	var fp domain.ForwardingPath
	if err := f.s.Get("forwarding-paths", "rotation-line", &fp); err != nil {
		t.Fatal(err)
	}
	for _, hop := range fp.Hops {
		for _, pr := range hop.Principals {
			if pr.SubjectID == subGrant.SubjectID {
				t.Fatalf("expected revoked sub-grant principal %s stripped from ForwardingPath", subGrant.SubjectID)
			}
		}
	}
}

func TestUnifiedForwardingPathSubscriptionIndependentMeteringAndCascadeRevoke(t *testing.T) {
	f := newPathFixture(t)
	alice := inviteClient(t, f.s, f.srv, "fp-unified-sub-user")
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-fp-unified", Name: "FP VLESS", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 19443},
	})
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "fp-unified", "name": "Unified FP", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 19443,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-fp-unified"}},
	}, 200)

	routeIDs := []string{"fp-unified"}
	var entRaw json.RawMessage
	if err := f.s.Get("entitlements", alice.id, &entRaw); err == nil {
		var ent map[string]any
		_ = json.Unmarshal(entRaw, &ent)
		ent["routeIdsOverride"] = routeIDs
		_ = f.s.Put("entitlements", alice.id, ent)
	} else {
		_ = f.s.Put("entitlements", alice.id, map[string]any{
			"userId":           alice.id,
			"startsAt":         time.Now().Add(-time.Hour),
			"routeIdsOverride": routeIDs,
			"cycle":            map[string]any{"mode": "none", "timezone": "UTC+8"},
		})
	}

	baseRes := f.call(t, "POST", "forwarding-paths/fp-unified/principals", map[string]any{
		"accountId":         alice.id,
		"credentialVersion": "v1",
	}, 201)
	baseEntryID := baseRes["entryId"].(string)
	prev := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	f.call(t, "POST", "instance-deployments/deploy", map[string]any{
		"operationId":          "op-fp-unified-base",
		"leaseSeconds":         300,
		"accessAllowed":        true,
		"quotaCertain":         true,
		"expectedFingerprints": map[string]string{"core-us": prev["fingerprint"].(string)},
	}, 200)
	f.observeCurrentDesired(t, "core-us")

	// Removed split endpoints must not exist.
	code, _, _ := req(t, alice.c, "POST", f.srv.URL+"/api/me/outputs/independent", alice.csrf, map[string]any{})
	if code != 404 && code != 405 {
		t.Fatalf("expected /api/me/outputs/independent removed (404/405), got %d", code)
	}
	code, _, _ = req(t, operatorClient(), "GET", f.srv.URL+"/api/server-deployments/instdeploy_core-us/principal-delegation", "", nil)
	if code != 404 && code != 405 {
		t.Fatalf("expected /principal-delegation removed (404/405), got %d", code)
	}

	prof := map[string]any{
		"id":               "prof-fp-unified",
		"name":             "Unified Profile",
		"platformEntryIds": []string{baseEntryID},
		"target":           render.Target{AdapterID: "mihomo", Version: render.MihomoVersion},
		"mode":             "nodes-only",
		"ir":               map[string]any{"id": "prof-fp-unified", "name": "Unified Profile", "defaultAction": map[string]any{"kind": "direct"}},
	}
	if code, _, raw := req(t, alice.c, "POST", f.srv.URL+"/api/me/profiles", alice.csrf, prof); code != 200 {
		t.Fatalf("save profile failed: %d %s", code, raw)
	}

	// Create two subscriptions on the same profile; each gets its own isolated UUID & meter binding.
	code, sub1, raw1 := req(t, alice.c, "POST", f.srv.URL+"/api/me/outputs", alice.csrf, map[string]any{
		"id": "sub-phone", "name": "Phone", "profileId": "prof-fp-unified",
	})
	if code != 201 || sub1["trafficAttribution"] != "independent-managed" {
		t.Fatalf("sub-phone creation failed: %d %s", code, raw1)
	}
	code, sub2, raw2 := req(t, alice.c, "POST", f.srv.URL+"/api/me/outputs", alice.csrf, map[string]any{
		"id": "sub-laptop", "name": "Laptop", "profileId": "prof-fp-unified",
	})
	if code != 201 || sub2["trafficAttribution"] != "independent-managed" {
		t.Fatalf("sub-laptop creation failed: %d %s", code, raw2)
	}

	var out1, out2 httpapi.Output
	if err := f.s.TenantGet(alice.id, "outputs", "sub-phone", &out1); err != nil {
		t.Fatal(err)
	}
	if err := f.s.TenantGet(alice.id, "outputs", "sub-laptop", &out2); err != nil {
		t.Fatal(err)
	}
	var baseGrant, grant1, grant2 httpapi.PublicEntryGrant
	_ = f.s.TenantGet(alice.id, "platform-entries", baseEntryID, &baseGrant)
	_ = f.s.TenantGet(alice.id, "platform-entries", out1.Attribution.Grants[baseEntryID], &grant1)
	_ = f.s.TenantGet(alice.id, "platform-entries", out2.Attribution.Grants[baseEntryID], &grant2)

	if grant1.Connection.UUID == "" || grant2.Connection.UUID == "" ||
		grant1.Connection.UUID == baseGrant.Connection.UUID ||
		grant1.Connection.UUID == grant2.Connection.UUID {
		t.Fatalf("expected distinct per-subscription UUIDs: base=%q sub1=%q sub2=%q", baseGrant.Connection.UUID, grant1.Connection.UUID, grant2.Connection.UUID)
	}
	if grant1.ParentGrantID != baseEntryID || grant2.ParentGrantID != baseEntryID {
		t.Fatalf("expected ParentGrantID=%q on sub-grants, got %q and %q", baseEntryID, grant1.ParentGrantID, grant2.ParentGrantID)
	}

	// Base GET /api/me/platform-entries must hide per-subscription sub-grants.
	code, _, entriesRaw := req(t, alice.c, "GET", f.srv.URL+"/api/me/platform-entries", "", nil)
	if code != 200 {
		t.Fatal(code, entriesRaw)
	}
	var visibleEntries []map[string]any
	_ = json.Unmarshal([]byte(entriesRaw), &visibleEntries)
	if len(visibleEntries) != 1 || visibleEntries[0]["id"] != baseEntryID {
		t.Fatalf("expected only base entry visible in /api/me/platform-entries, got %s", entriesRaw)
	}

	// Deleting sub-laptop removes its principal from ForwardingPath while keeping sub-phone and base.
	accessRev2 := sub2["accessRevision"].(string)
	delReq, _ := http.NewRequest("DELETE", f.srv.URL+"/api/me/outputs/sub-laptop", nil)
	delReq.Header.Set("X-CSRF-Token", alice.csrf)
	delReq.Header.Set("If-Match", accessRev2)
	delResp, err := alice.c.Do(delReq)
	if err != nil || delResp.StatusCode != 200 {
		t.Fatalf("DELETE sub-laptop failed: %v status=%v", err, delResp)
	}
	delResp.Body.Close()

	var fpAfterDel domain.ForwardingPath
	_ = f.s.Get("forwarding-paths", "fp-unified", &fpAfterDel)
	if len(fpAfterDel.Hops[0].Principals) != 2 {
		t.Fatalf("expected 2 principals (base + sub-phone) after deleting sub-laptop, got %d", len(fpAfterDel.Hops[0].Principals))
	}

	// Admin revoking the base entry cascade-revokes sub-phone's sub-grant and clears ForwardingPath principals.
	f.call(t, "DELETE", "users/"+alice.id+"/entries/"+baseEntryID, nil, 200)
	_ = f.s.TenantGet(alice.id, "platform-entries", grant1.ID, &grant1)
	if !grant1.Revoked {
		t.Fatalf("expected child sub-grant %s cascade-revoked when base entry %s was revoked", grant1.ID, baseEntryID)
	}
	var fpAfterCascade domain.ForwardingPath
	_ = f.s.Get("forwarding-paths", "fp-unified", &fpAfterCascade)
	if len(fpAfterCascade.Hops[0].Principals) != 0 {
		t.Fatalf("expected 0 principals on ForwardingPath after base grant cascade revocation, got %+v", fpAfterCascade.Hops[0].Principals)
	}
}

func TestUnifiedForwardingPathRotationReconcileAndAdminIsolationInvariants(t *testing.T) {
	f := newPathFixture(t)
	alice := inviteClient(t, f.s, f.srv, "fp-rot-reconcile-user")
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-fp-rot-1", Name: "FP Rot VLESS 1", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 19444},
	})
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-fp-rot-2", Name: "FP Rot VLESS 2", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 19445},
	})
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "fp-rot", "name": "Rotation FP", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 19444,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-fp-rot-1"}},
	}, 200)

	routeIDs := []string{"fp-rot"}
	_ = f.s.Put("entitlements", alice.id, map[string]any{
		"userId":           alice.id,
		"startsAt":         time.Now().Add(-time.Hour),
		"routeIdsOverride": routeIDs,
		"cycle":            map[string]any{"mode": "none", "timezone": "UTC+8"},
	})

	baseRes := f.call(t, "POST", "forwarding-paths/fp-rot/principals", map[string]any{
		"accountId":         alice.id,
		"credentialVersion": "v1",
	}, 201)
	baseEntryID := baseRes["entryId"].(string)
	prev := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	f.call(t, "POST", "instance-deployments/deploy", map[string]any{
		"operationId":          "op-fp-rot-base",
		"leaseSeconds":         300,
		"accessAllowed":        true,
		"quotaCertain":         true,
		"expectedFingerprints": map[string]string{"core-us": prev["fingerprint"].(string)},
	}, 200)
	f.observeCurrentDesired(t, "core-us")

	prof := map[string]any{
		"id":               "prof-fp-rot",
		"name":             "Rotation Profile",
		"platformEntryIds": []string{baseEntryID},
		"target":           render.Target{AdapterID: "mihomo", Version: render.MihomoVersion},
		"mode":             "nodes-only",
		"ir":               map[string]any{"id": "prof-fp-rot", "name": "Rotation Profile", "defaultAction": map[string]any{"kind": "direct"}},
	}
	if code, _, raw := req(t, alice.c, "POST", f.srv.URL+"/api/me/profiles", alice.csrf, prof); code != 200 {
		t.Fatalf("save profile failed: %d %s", code, raw)
	}
	code, sub, raw := req(t, alice.c, "POST", f.srv.URL+"/api/me/outputs", alice.csrf, map[string]any{
		"id": "sub-rot", "name": "Phone Rot", "profileId": "prof-fp-rot",
	})
	if code != 201 {
		t.Fatalf("create output failed: %d %s", code, raw)
	}
	feedPath := sub["feedPath"].(string)

	var outBefore httpapi.Output
	if err := f.s.TenantGet(alice.id, "outputs", "sub-rot", &outBefore); err != nil {
		t.Fatal(err)
	}
	subGrantV1ID := outBefore.Attribution.Grants[baseEntryID]
	var baseGrantV1, subGrantV1 httpapi.PublicEntryGrant
	_ = f.s.TenantGet(alice.id, "platform-entries", baseEntryID, &baseGrantV1)
	_ = f.s.TenantGet(alice.id, "platform-entries", subGrantV1ID, &subGrantV1)

	// 1. Admin views hide internal out_*/og_* sub-grants and reject direct reveal/delete on og_*.
	fpView := f.call(t, "GET", "forwarding-paths/fp-rot", nil, 200)
	hop0View := fpView["hops"].([]any)[0].(map[string]any)
	principalsView, _ := hop0View["principals"].([]any)
	if fpView["principalCount"] != float64(1) || len(principalsView) != 1 {
		t.Fatalf("expected GET /api/forwarding-paths/fp-rot to hide sub-grant principals and show 1 base principal, got count=%v principals=%#v", fpView["principalCount"], principalsView)
	}
	adminCode, _, adminEntriesRaw := req(t, operatorClient(), "GET", f.srv.URL+"/api/users/"+alice.id+"/entries", "", nil)
	if adminCode != 200 || strings.Contains(adminEntriesRaw, subGrantV1ID) {
		t.Fatalf("expected GET /api/users/{id}/entries to hide internal sub-grant %s: %d %s", subGrantV1ID, adminCode, adminEntriesRaw)
	}
	if c, _, r := req(t, operatorClient(), "GET", f.srv.URL+"/api/users/"+alice.id+"/entries/"+subGrantV1ID+"/reveal", "", nil); c != 409 {
		t.Fatalf("expected 409 revealing internal sub-grant, got %d %s", c, r)
	}
	if c, _, r := req(t, operatorClient(), "DELETE", f.srv.URL+"/api/users/"+alice.id+"/entries/"+subGrantV1ID, "", nil); c != 409 {
		t.Fatalf("expected 409 deleting internal sub-grant directly, got %d %s", c, r)
	}

	// 2. Admin PUT /api/forwarding-paths/fp-rot preserves Hop 0 principals without preserveExistingSecrets,
	// while rejecting Hop 0 endpoint replacement or public -> internal downgrade when active grants exist.
	f.call(t, "PUT", "forwarding-paths/fp-rot", map[string]any{
		"id": "fp-rot", "name": "Rotation FP Renamed", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 19444,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-fp-rot-1"}},
	}, 200)
	var fpStored domain.ForwardingPath
	_ = f.s.Get("forwarding-paths", "fp-rot", &fpStored)
	if len(fpStored.Hops[0].Principals) != 2 {
		t.Fatalf("expected PUT /api/forwarding-paths/fp-rot to preserve both active Hop 0 principals, got %d", len(fpStored.Hops[0].Principals))
	}
	f.call(t, "PUT", "forwarding-paths/fp-rot", map[string]any{
		"id": "fp-rot", "name": "Rotation FP Renamed", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 19445,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-fp-rot-2"}},
	}, 409)
	f.call(t, "PUT", "forwarding-paths/fp-rot", map[string]any{
		"id": "fp-rot", "name": "Rotation FP Renamed", "enabled": true, "exposure": "internal",
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-fp-rot-1"}},
	}, 409)

	// 3. Admin rotates base credential (v1 -> v2): read-only preview succeeds without mutating Output,
	// and live /feed/{token} auto-reconciles to a fresh v2 sub-grant without ever leaking the base UUID.
	f.call(t, "POST", "forwarding-paths/fp-rot/principals", map[string]any{
		"accountId":         alice.id,
		"entryId":           baseEntryID,
		"credentialVersion": "v2",
	}, 201)
	var baseGrantV2 httpapi.PublicEntryGrant
	_ = f.s.TenantGet(alice.id, "platform-entries", baseEntryID, &baseGrantV2)

	if c, _, r := req(t, alice.c, "POST", f.srv.URL+"/api/me/profiles/prof-fp-rot/preview", alice.csrf, map[string]any{
		"outputId": "sub-rot",
		"target":   render.Target{AdapterID: "mihomo", Version: render.MihomoVersion},
		"mode":     "nodes-only",
	}); c != 200 {
		t.Fatalf("read-only preview after base credential rotation failed: %d %s", c, r)
	}
	var outAfterPreview httpapi.Output
	_ = f.s.TenantGet(alice.id, "outputs", "sub-rot", &outAfterPreview)
	if outAfterPreview.Attribution.Grants[baseEntryID] != subGrantV1ID {
		t.Fatalf("read-only preview unexpectedly mutated output attribution: %+v", outAfterPreview.Attribution)
	}

	feedCode, _, feedRaw := req(t, http.DefaultClient, "GET", f.srv.URL+feedPath, "", nil)
	if feedCode != 200 {
		t.Fatalf("live feed after base rotation failed: %d %s", feedCode, feedRaw)
	}
	var outAfterFeed httpapi.Output
	_ = f.s.TenantGet(alice.id, "outputs", "sub-rot", &outAfterFeed)
	subGrantV2ID := outAfterFeed.Attribution.Grants[baseEntryID]
	if subGrantV2ID == "" || subGrantV2ID == subGrantV1ID {
		t.Fatalf("expected live feed reconciliation to mint fresh v2 sub-grant, got %q (was %q)", subGrantV2ID, subGrantV1ID)
	}
	var subGrantV2 httpapi.PublicEntryGrant
	_ = f.s.TenantGet(alice.id, "platform-entries", subGrantV2ID, &subGrantV2)
	_ = f.s.TenantGet(alice.id, "platform-entries", subGrantV1ID, &subGrantV1)
	if !subGrantV1.Revoked {
		t.Fatalf("expected superseded sub-grant %s marked revoked after reconciliation", subGrantV1ID)
	}
	if !strings.Contains(feedRaw, subGrantV2.Connection.UUID) || strings.Contains(feedRaw, baseGrantV2.Connection.UUID) || strings.Contains(feedRaw, subGrantV1.Connection.UUID) {
		t.Fatalf("expected feed to contain only fresh sub-grant UUID %s (never base %s or old %s): %s", subGrantV2.Connection.UUID, baseGrantV2.Connection.UUID, subGrantV1.Connection.UUID, feedRaw)
	}

	// 4. Revoking the base grant fails closed on both /access (409) and /feed/{token} (403).
	f.call(t, "DELETE", "users/"+alice.id+"/entries/"+baseEntryID, nil, 200)
	if c, _, r := req(t, alice.c, "GET", f.srv.URL+"/api/me/outputs/sub-rot/access", "", nil); c != 409 {
		t.Fatalf("expected 409 on /access after base grant revocation, got %d %s", c, r)
	}
	if c, _, r := req(t, http.DefaultClient, "GET", f.srv.URL+feedPath, "", nil); c != 403 {
		t.Fatalf("expected 403 on /feed/{token} after base grant revocation, got %d %s", c, r)
	}
}
