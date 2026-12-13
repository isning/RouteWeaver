package store

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"testing"
	"time"
)

func attributionFixture(t *testing.T) (*Store, service.EffectivePolicy, time.Time) {
	t.Helper()
	s, e := Open(filepath.Join(t.TempDir(), "db"), bytes.Repeat([]byte{45}, 32))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	now := time.Now().UTC()
	for _, r := range []RecordWrite{
		{"users", "owner", domain.User{ID: "owner", Name: "Owner", Enabled: true}},
		{"services", "plan", service.Plan{ID: "plan", Name: "Plan", RouteIDs: []string{"route"}, Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}}},
		{"entitlements", "owner", service.Entitlement{UserID: "owner", ServiceID: "plan", StartsAt: now.Add(-time.Hour), Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}}},
		{"core-instances", "instance", domain.CoreInstance{ID: "instance", HostID: "host", AdapterID: "routeweaver/managed-xray"}},
		{"managed-endpoints", "entry", domain.ManagedEndpoint{ID: "entry", InstanceID: "instance"}},
	} {
		if e = s.Put(r.Kind, r.ID, r.Value); e != nil {
			t.Fatal(e)
		}
	}
	policy, e := s.EffectivePolicy("owner", now)
	if e != nil {
		t.Fatal(e)
	}
	return s, policy, now
}

func attributionBinding(id string) EntryAdmissionBinding {
	return EntryAdmissionBinding{ID: id, InstanceID: "instance", EntryID: "entry", SubjectID: id, UserID: "owner", RouteID: "route", GrantID: id, CredentialVersion: "v1", OutputID: id, OutputRevision: "revision1"}
}

func attributionGrant(b EntryAdmissionBinding) admissionGrant {
	return admissionGrant{ID: b.GrantID, UserID: b.UserID, RouteID: b.RouteID, CredentialVersion: b.CredentialVersion, PublishedRouteID: b.RouteID, SubjectID: b.SubjectID, DeploymentID: "deployment", OutputID: b.OutputID, OutputRevision: b.OutputRevision}
}

func attributedOutputRecord(outputID, revision, status string, grants map[string]string) map[string]any {
	tok := ""
	if status == "published" {
		tok = "tok-" + outputID
	}
	return map[string]any{
		"id":          outputID,
		"status":      status,
		"tokenDigest": tok,
		"attribution": map[string]any{
			"revision": revision,
			"grants":   grants,
		},
	}
}

func provisionAttribution(t *testing.T, s *Store, p service.EffectivePolicy, b EntryAdmissionBinding) {
	t.Helper()
	outRec := attributedOutputRecord(b.OutputID, b.OutputRevision, "published", map[string]string{"base-entry": b.GrantID})
	writes := []RecordWrite{{TenantKind(b.UserID, "platform-entries"), b.GrantID, attributionGrant(b)}}
	if e := s.CompareOutputWithAttributionAndToken(
		b.UserID, b.OutputID, nil, outRec,
		"feeds", "", "tok-"+b.OutputID, b.UserID+"/"+b.OutputID,
		&p, b.OutputRevision, []EntryAdmissionBinding{b}, nil, nil, writes,
	); e != nil {
		t.Fatal(e)
	}
}

func TestOutputAttributionClaimRequiresPublishedOutputAndRollsBack(t *testing.T) {
	s, p, _ := attributionFixture(t)
	b := attributionBinding("output-one")
	writes := []RecordWrite{{TenantKind(b.UserID, "platform-entries"), b.GrantID, attributionGrant(b)}}
	unpublished := attributedOutputRecord(b.OutputID, b.OutputRevision, "revoked", map[string]string{"base-entry": b.GrantID})
	if e := s.CompareOutputWithAttributionAndToken(
		b.UserID, b.OutputID, nil, unpublished,
		"feeds", "", "tok-1", b.UserID+"/"+b.OutputID,
		&p, b.OutputRevision, []EntryAdmissionBinding{b}, nil, nil, writes,
	); e == nil {
		t.Fatal("unpublished output attribution allowed")
	}
	var g admissionGrant
	if e := s.TenantGet(b.UserID, "platform-entries", b.GrantID, &g); e != ErrNotFound {
		t.Fatal("partial grant")
	}
	provisionAttribution(t, s, p, b)
	outRec := attributedOutputRecord(b.OutputID, b.OutputRevision, "published", map[string]string{"base-entry": b.GrantID})
	if e := s.CompareOutputWithAttributionAndToken(
		b.UserID, b.OutputID, outRec, outRec,
		"feeds", "tok-"+b.OutputID, "tok-"+b.OutputID, b.UserID+"/"+b.OutputID,
		&p, b.OutputRevision, []EntryAdmissionBinding{b}, nil, nil, writes,
	); e == nil {
		t.Fatal("binding reused")
	}
	if e := s.SetEntryAdmissionBinding(b); e == nil {
		t.Fatal("legacy binding setter accepted output scope")
	}
	other := attributionBinding("output-two")
	other.UserID = "foreign"
	if e := s.CompareOutputWithAttributionAndToken(
		b.UserID, "output-two", nil, attributedOutputRecord("output-two", "revision1", "published", nil),
		"feeds", "", "tok-2", b.UserID+"/output-two",
		&p, "revision1", []EntryAdmissionBinding{other}, nil, nil, nil,
	); e == nil {
		t.Fatal("foreign owner allowed")
	}
	// A conflict on the last binding cannot leave the first claim, grant, or token.
	fresh := attributionBinding("output-three")
	fresh.GrantID = "fresh-grant"
	outThree := attributedOutputRecord("output-three", "revision1", "published", map[string]string{"base-entry": fresh.GrantID})
	writes = []RecordWrite{{TenantKind(fresh.UserID, "platform-entries"), fresh.GrantID, attributionGrant(fresh)}}
	if e := s.CompareOutputWithAttributionAndToken(
		fresh.UserID, "output-three", nil, outThree,
		"feeds", "", "tok-3", fresh.UserID+"/output-three",
		&p, "revision1", []EntryAdmissionBinding{fresh, b}, nil, nil, writes,
	); e == nil {
		t.Fatal("reuse allowed")
	}
	var claim OutputAttributionClaim
	if e := s.Get("output-attribution-claims", admissionBindingKey(fresh.InstanceID, fresh.EntryID, fresh.SubjectID, fresh.CredentialVersion), &claim); e != ErrNotFound {
		t.Fatal("partial claim")
	}
	if e := s.TenantGet(fresh.UserID, "platform-entries", fresh.GrantID, &g); e != ErrNotFound {
		t.Fatal("partial grant")
	}
	if _, e := s.LookupToken("feeds", "tok-3"); e != ErrNotFound {
		t.Fatal("partial token committed")
	}
}

func TestOutputAttributionBudgetSnapshotSeparatesOutputsAndPreservesLegacy(t *testing.T) {
	s, p, now := attributionFixture(t)
	bindings := []EntryAdmissionBinding{attributionBinding("output-one"), attributionBinding("output-two")}
	for _, b := range bindings {
		provisionAttribution(t, s, p, b)
	}
	for i, b := range bindings {
		tx, e := s.db.Begin()
		if e != nil {
			t.Fatal(e)
		}
		if e = s.outputAttributionEligibleTx(tx, b, attributionGrant(b)); e != nil {
			t.Fatal(e)
		}
		var budget admissionBudget
		if _, reason, e := s.grantAdmissionBudget(tx, b, "lease-"+b.ID, &budget, now, now.Add(20*time.Second)); e != nil || reason != "" {
			t.Fatalf("%s %v", reason, e)
		}
		if e = tx.Commit(); e != nil {
			t.Fatal(e)
		}
		// Revocation after budget issuance blocks new eligibility while preserving
		// settlement of already measured traffic.
		if e = s.PutWithToken(TenantKind(b.UserID, "outputs"), b.OutputID, attributedOutputRecord(b.OutputID, b.OutputRevision, "revoked", map[string]string{"base-entry": b.GrantID}), "feeds", "tok-"+b.OutputID, "", b.UserID+"/"+b.OutputID); e != nil {
			t.Fatal(e)
		}
		txCheck, e := s.db.Begin()
		if e != nil {
			t.Fatal(e)
		}
		if e = s.outputAttributionEligibleTx(txCheck, b, attributionGrant(b)); e == nil {
			t.Fatal("revoked output admitted new budget")
		}
		txCheck.Rollback()

		tx, e = s.db.Begin()
		if e != nil {
			t.Fatal(e)
		}
		in := AdmissionRequest{AdmittedBytes: uint64((i + 1) * 20), Final: true}
		if e = s.settleAdmissionBudget(tx, &budget, in, now.Add(time.Second)); e != nil {
			t.Fatal(e)
		}
		if e = s.settleAdmissionBudget(tx, &budget, in, now.Add(2*time.Second)); e != nil {
			t.Fatal(e)
		}
		if e = tx.Commit(); e != nil {
			t.Fatal(e)
		}
	}
	if e := s.RecordMeter(MeterBatch{UserID: "owner", RouteID: "route", MeterID: "legacy", Epoch: "epoch", Sequence: 1, RawBytes: 7, ObservedAt: now}); e != nil {
		t.Fatal(e)
	}
	raw, e := s.List("ledger")
	if e != nil {
		t.Fatal(e)
	}
	totals := map[string]int64{}
	for _, v := range raw {
		var r MeterRecord
		if e = json.Unmarshal(v, &r); e != nil {
			t.Fatal(e)
		}
		totals[r.OutputID] += r.RawBytes
	}
	if len(raw) != 3 || totals["output-one"] != 20 || totals["output-two"] != 40 || totals[""] != 7 {
		t.Fatalf("wrong attribution %v", totals)
	}
	usage, e := s.Usage("owner", time.Time{}, time.Time{})
	if e != nil || usage.RawBytes != 67 {
		t.Fatalf("account ledger changed %+v %v", usage, e)
	}
	var batch MeterBatch
	if e = json.Unmarshal([]byte(`{"userId":"owner","routeId":"route","meterId":"forged","epoch":"e","sequence":1,"rawBytes":1,"outputId":"output-one","outputRevision":"revision1"}`), &batch); e != nil {
		t.Fatal(e)
	}
	batch.ObservedAt = now
	if e = s.RecordMeter(batch); e != nil {
		t.Fatal(e)
	}
	raw, e = s.List("ledger")
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range raw {
		var r MeterRecord
		json.Unmarshal(v, &r)
		if r.MeterID == "forged" && r.OutputID != "" {
			t.Fatal("generic counter forged attribution")
		}
	}
	snapshot, e := s.ExportSnapshot(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	restored, e := Open(filepath.Join(t.TempDir(), "restored"), bytes.Repeat([]byte{47}, 32))
	if e != nil {
		t.Fatal(e)
	}
	defer restored.Close()
	if e = restored.ImportSnapshot(context.Background(), snapshot); e != nil {
		t.Fatal(e)
	}
	restoredRaw, e := restored.List("ledger")
	if e != nil || len(restoredRaw) != 4 {
		t.Fatalf("restore %v", e)
	}
	var claim OutputAttributionClaim
	b := bindings[0]
	if e = restored.Get("output-attribution-claims", admissionBindingKey(b.InstanceID, b.EntryID, b.SubjectID, b.CredentialVersion), &claim); e != nil || claim.Binding != b {
		t.Fatalf("claim not restored %v", e)
	}
}

func TestOutputAttributionRejectsInvalidOwnershipAndStates(t *testing.T) {
	for _, scenario := range []string{"revision", "revoked-status", "grant-owner", "grant-output", "unsupported-runtime", "duplicate-write"} {
		t.Run(scenario, func(t *testing.T) {
			s, p, _ := attributionFixture(t)
			b := attributionBinding("output-one")
			outRec := attributedOutputRecord(b.OutputID, b.OutputRevision, "published", map[string]string{"base-entry": b.GrantID})
			g := attributionGrant(b)
			switch scenario {
			case "revision":
				outRec = attributedOutputRecord(b.OutputID, "other", "published", map[string]string{"base-entry": b.GrantID})
			case "revoked-status":
				outRec = attributedOutputRecord(b.OutputID, b.OutputRevision, "revoked", map[string]string{"base-entry": b.GrantID})
			case "grant-owner":
				g.UserID = "foreign"
			case "grant-output":
				g.OutputID = "foreign-output"
			case "unsupported-runtime":
				if e := s.Put("core-instances", "instance", domain.CoreInstance{ID: "instance", AdapterID: "xray"}); e != nil {
					t.Fatal(e)
				}
			}
			writes := []RecordWrite{{TenantKind(b.UserID, "platform-entries"), b.GrantID, g}}
			if scenario == "duplicate-write" {
				writes = append(writes, writes[0])
			}
			if e := s.CompareOutputWithAttributionAndToken(
				b.UserID, b.OutputID, nil, outRec,
				"feeds", "", "tok-1", b.UserID+"/"+b.OutputID,
				&p, b.OutputRevision, []EntryAdmissionBinding{b}, nil, nil, writes,
			); e == nil {
				t.Fatal("invalid attribution allowed")
			}
			var claim OutputAttributionClaim
			if e := s.Get("output-attribution-claims", admissionBindingKey(b.InstanceID, b.EntryID, b.SubjectID, b.CredentialVersion), &claim); e != ErrNotFound {
				t.Fatal("partial claim committed")
			}
		})
	}
}

func TestPurgeLegacyAttributionStateCleansRemovedKindsAndOrphanSubGrants(t *testing.T) {
	s, p, _ := attributionFixture(t)
	active := attributionBinding("output-live")
	provisionAttribution(t, s, p, active)

	// Seed legacy split-subsystem kinds and an orphan unrevoked sub-grant on a ForwardingPath.
	fp := domain.ForwardingPath{
		ID:      "route",
		Name:    "Route",
		Enabled: true,
		Hops: []domain.ForwardingPathHop{
			{
				Kind:       domain.PublishedHopManaged,
				EndpointID: "entry",
				Principals: []domain.ServerPrincipal{
					{SubjectID: active.SubjectID, AccountID: "owner", RouteID: "route"},
					{SubjectID: "sub-orphan", AccountID: "owner", RouteID: "route"},
				},
			},
		},
	}
	legacyDep := map[string]any{
		"id":   "dep-legacy",
		"name": "Legacy Deployment",
		"ir": domain.ServerDeploymentIR{
			SchemaVersion: "1.0",
			Programs: []domain.ServerProgram{
				{
					Listener: domain.ManagedEndpoint{ID: "entry"},
					Principals: []domain.ServerPrincipal{
						{SubjectID: "keep-base", AccountID: "owner", RouteID: "route"},
						{SubjectID: "sub-dep-orphan", AccountID: "owner", RouteID: "route"},
					},
				},
			},
		},
	}
	for _, r := range []RecordWrite{
		{"forwarding-paths", "route", fp},
		{"server-deployments", "dep-legacy", legacyDep},
		{TenantKind("owner", "output-attribution-intents"), "out-legacy", map[string]string{"state": "cancelling"}},
		{"output-attribution-queue", "q-1", map[string]string{"owner": "owner", "outputId": "out-legacy"}},
		{"principal-delegations", "dep-1", map[string]any{"enabled": true}},
		{"principal-provisioning-locks", "dep-1", map[string]string{"owner": "owner"}},
		{"principal-service-migrations", "mig-1", map[string]string{"state": "applied"}},
		{"agent-service-intents", "instance", map[string]any{"id": "svc-1", "migrationId": "mig-1", "running": true}},
		{TenantKind("owner", "platform-entries"), "orphan-grant", admissionGrant{
			ID: "orphan-grant", UserID: "owner", RouteID: "route", PublishedRouteID: "route",
			SubjectID: "sub-orphan", CredentialVersion: "v1", DeploymentID: "path_route",
			OutputID: "out-legacy", OutputRevision: "rev-legacy", Revoked: false,
		}},
		{TenantKind("owner", "platform-entries"), "orphan-dep-grant", admissionGrant{
			ID: "orphan-dep-grant", UserID: "owner", RouteID: "route", PublishedRouteID: "route",
			SubjectID: "sub-dep-orphan", CredentialVersion: "v1", DeploymentID: "dep-legacy",
			OutputID: "out-dep-legacy", OutputRevision: "rev-legacy", Revoked: false,
		}},
	} {
		if e := s.Put(r.Kind, r.ID, r.Value); e != nil {
			t.Fatal(e)
		}
	}

	cleaned, err := s.PurgeLegacyAttributionState()
	if err != nil {
		t.Fatal(err)
	}
	if cleaned < 7 {
		t.Fatalf("expected >=7 legacy/orphan records cleaned, got %d", cleaned)
	}

	var dummy json.RawMessage
	for _, k := range []struct{ kind, id string }{
		{TenantKind("owner", "output-attribution-intents"), "out-legacy"},
		{"output-attribution-queue", "q-1"},
		{"principal-delegations", "dep-1"},
		{"principal-provisioning-locks", "dep-1"},
		{"principal-service-migrations", "mig-1"},
	} {
		if err := s.Get(k.kind, k.id, &dummy); err != ErrNotFound {
			t.Fatalf("expected %s/%s purged, got err=%v", k.kind, k.id, err)
		}
	}

	var orphan admissionGrant
	if err := s.TenantGet("owner", "platform-entries", "orphan-grant", &orphan); err != nil || !orphan.Revoked {
		t.Fatalf("expected orphan sub-grant marked revoked, got %+v err=%v", orphan, err)
	}
	var live admissionGrant
	if err := s.TenantGet("owner", "platform-entries", active.GrantID, &live); err != nil || live.Revoked {
		t.Fatalf("active published sub-grant must remain unrevoked, got %+v err=%v", live, err)
	}
	var updatedFP domain.ForwardingPath
	if err := s.Get("forwarding-paths", "route", &updatedFP); err != nil {
		t.Fatal(err)
	}
	if len(updatedFP.Hops[0].Principals) != 1 || updatedFP.Hops[0].Principals[0].SubjectID != active.SubjectID {
		t.Fatalf("expected orphan principal stripped from ForwardingPath while preserving active principal, got %+v", updatedFP.Hops[0].Principals)
	}
	var updatedDep struct {
		IR domain.ServerDeploymentIR `json:"ir"`
	}
	if err := s.Get("server-deployments", "dep-legacy", &updatedDep); err != nil {
		t.Fatal(err)
	}
	if len(updatedDep.IR.Programs[0].Principals) != 1 || updatedDep.IR.Programs[0].Principals[0].SubjectID != "keep-base" {
		t.Fatalf("expected orphan principal stripped from ServerDeployment while preserving base principal, got %+v", updatedDep.IR.Programs[0].Principals)
	}
	var svcIntent map[string]any
	if err := s.Get("agent-service-intents", "instance", &svcIntent); err != nil {
		t.Fatal(err)
	}
	if _, has := svcIntent["migrationId"]; has {
		t.Fatalf("expected migrationId stripped from agent-service-intents: %+v", svcIntent)
	}
}
