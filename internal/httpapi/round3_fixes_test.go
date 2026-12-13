package httpapi

import (
	"context"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

// P0 #1: mergeSharedListenerPrograms must require identical normalized AllowCIDRs
// instead of unioning them across paths sharing a listener.
func TestMergeSharedListenerProgramsDestinationPolicy(t *testing.T) {
	baseListener := domain.ManagedEndpoint{
		ID:             "ep-shared",
		Name:           "Shared Entry",
		InstanceID:     "inst-1",
		Authentication: "principals",
		Connection:     domain.Connection{Protocol: "vless", Host: "198.51.100.10", Port: 443},
	}
	mkProgram := func(pathID, subjectID, uuid string, policy *domain.DestinationPolicy) compiledLogicalProgram {
		return compiledLogicalProgram{
			PathID:   pathID,
			PathName: pathID,
			Program: domain.ServerProgram{
				Instance:          domain.CoreInstance{ID: "inst-1"},
				Listener:          baseListener,
				DestinationPolicy: policy,
				Principals: []domain.ServerPrincipal{{
					SubjectID:  subjectID,
					RouteID:    pathID,
					Credential: domain.PrincipalCredential{UUID: uuid},
				}},
			},
		}
	}

	t.Run("nil and empty AllowCIDRs are equal", func(t *testing.T) {
		merged, diags := mergeSharedListenerPrograms([]compiledLogicalProgram{
			mkProgram("p1", "sub-1", "11111111-1111-4111-8111-111111111111", nil),
			mkProgram("p2", "sub-2", "22222222-2222-4222-8222-222222222222", &domain.DestinationPolicy{AllowCIDRs: []string{}}),
		})
		if len(diags) != 0 {
			t.Fatalf("unexpected diagnostics: %v", diags)
		}
		if len(merged) != 1 || merged[0].DestinationPolicy == nil || len(merged[0].DestinationPolicy.AllowCIDRs) != 0 {
			t.Fatalf("unexpected merged policy: %+v", merged)
		}
	})

	t.Run("equivalent unordered and duplicate AllowCIDRs match", func(t *testing.T) {
		merged, diags := mergeSharedListenerPrograms([]compiledLogicalProgram{
			mkProgram("p1", "sub-1", "11111111-1111-4111-8111-111111111111", &domain.DestinationPolicy{AllowCIDRs: []string{"192.168.0.0/16", "10.0.0.0/8"}}),
			mkProgram("p2", "sub-2", "22222222-2222-4222-8222-222222222222", &domain.DestinationPolicy{AllowCIDRs: []string{"10.0.0.0/8", "192.168.0.0/16", "10.0.0.0/8"}}),
		})
		if len(diags) != 0 {
			t.Fatalf("unexpected diagnostics: %v", diags)
		}
		want := []string{"10.0.0.0/8", "192.168.0.0/16"}
		if len(merged) != 1 || merged[0].DestinationPolicy == nil || !reflect.DeepEqual(merged[0].DestinationPolicy.AllowCIDRs, want) {
			t.Fatalf("got %+v, want %v", merged[0].DestinationPolicy, want)
		}
	})

	t.Run("differing AllowCIDRs emit conflict and do not union", func(t *testing.T) {
		merged, diags := mergeSharedListenerPrograms([]compiledLogicalProgram{
			mkProgram("p1", "sub-1", "11111111-1111-4111-8111-111111111111", &domain.DestinationPolicy{AllowCIDRs: []string{"10.0.0.0/8"}}),
			mkProgram("p2", "sub-2", "22222222-2222-4222-8222-222222222222", &domain.DestinationPolicy{AllowCIDRs: []string{"172.16.0.0/12"}}),
		})
		if len(diags) == 0 {
			t.Fatal("expected conflict diagnostic for differing AllowCIDRs")
		}
		if len(merged) != 1 || merged[0].DestinationPolicy == nil || len(merged[0].DestinationPolicy.AllowCIDRs) != 1 || merged[0].DestinationPolicy.AllowCIDRs[0] != "10.0.0.0/8" {
			t.Fatalf("must not union CIDRs across conflicting paths: %+v", merged[0].DestinationPolicy)
		}
	})

	t.Run("nil vs non-empty AllowCIDRs emits conflict", func(t *testing.T) {
		_, diags := mergeSharedListenerPrograms([]compiledLogicalProgram{
			mkProgram("p1", "sub-1", "11111111-1111-4111-8111-111111111111", nil),
			mkProgram("p2", "sub-2", "22222222-2222-4222-8222-222222222222", &domain.DestinationPolicy{AllowCIDRs: []string{"10.0.0.0/8"}}),
		})
		if len(diags) == 0 {
			t.Fatal("expected conflict diagnostic when one path has nil and another has non-empty AllowCIDRs")
		}
	})
}

// P1 #3: resolveNodeOutboundsForProgram must detect cycles returning to an
// initial prog.Connectors entry.
func TestResolveNodeOutboundsForProgramInitialConnectorCycle(t *testing.T) {
	nodes := map[string]domain.Node{
		"node-b": {
			ID:       "node-b",
			Name:     "Node B",
			Protocol: "socks",
			Host:     "198.51.100.30",
			Port:     1080,
			Outbound: &domain.ServerConnector{
				ID:         "node-b",
				Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.30", Port: 1080},
				Via:        "conn-a",
			},
		},
	}

	t.Run("cycle returning to initial connector via external node", func(t *testing.T) {
		prog := &domain.ServerProgram{
			Connectors: []domain.ServerConnector{{
				ID:         "conn-a",
				Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.31", Port: 1080},
				Via:        "node-b",
			}},
		}
		err := resolveNodeOutboundsForProgram(prog, nodes)
		if err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("expected cycle error, got %v", err)
		}
	})

	t.Run("direct self-cycle on initial connector", func(t *testing.T) {
		prog := &domain.ServerProgram{
			Connectors: []domain.ServerConnector{{
				ID:         "conn-self",
				Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.32", Port: 1080},
				Via:        "conn-self",
			}},
		}
		err := resolveNodeOutboundsForProgram(prog, nil)
		if err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("expected cycle error, got %v", err)
		}
	})
}

// P1 #7: synthesizePathPrograms must return an error when nextInst or nextHost is missing.
func TestSynthesizePathProgramsMissingNextInstanceOrHost(t *testing.T) {
	inst1 := domain.CoreInstance{ID: "inst-1", HostID: "h-1", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	ep1 := domain.ManagedEndpoint{ID: "ep-1", Name: "EP1", InstanceID: inst1.ID, Connection: domain.Connection{Protocol: "vless", Host: "198.51.100.60", Port: 443}}
	ep2 := domain.ManagedEndpoint{ID: "ep-2", Name: "EP2", InstanceID: "inst-2", Connection: domain.Connection{Protocol: "vless", Host: "198.51.100.61", Port: 443}}
	fp := domain.ForwardingPath{
		ID:   "fp-chain",
		Name: "Chain",
		Hops: []domain.ForwardingPathHop{
			{Kind: domain.PublishedHopManaged, EndpointID: ep1.ID},
			{Kind: domain.PublishedHopManaged, EndpointID: ep2.ID},
		},
	}

	endpoints := map[string]domain.ManagedEndpoint{ep1.ID: ep1, ep2.ID: ep2}
	hosts := map[string]domain.Host{"h-1": {ID: "h-1", Address: "198.51.100.60"}}

	// Missing nextInst
	if _, err := synthesizePathPrograms(fp, map[string]domain.CoreInstance{inst1.ID: inst1}, endpoints, hosts, nil); err == nil || !strings.Contains(err.Error(), "missing core instance") {
		t.Fatalf("expected missing core instance error, got %v", err)
	}

	// Present nextInst, missing nextHost
	inst2 := domain.CoreInstance{ID: "inst-2", HostID: "h-missing", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	if _, err := synthesizePathPrograms(fp, map[string]domain.CoreInstance{inst1.ID: inst1, inst2.ID: inst2}, endpoints, hosts, nil); err == nil || !strings.Contains(err.Error(), "missing host") {
		t.Fatalf("expected missing host error, got %v", err)
	}
}

// P1 #10: runNetworkMonitorBatch must not overwrite LastRequestedAt on routine scheduled runs.
func TestRunNetworkMonitorBatchPreservesLastRequestedAt(t *testing.T) {
	s, h, path := monitorFixture(t)
	code, _ := subscriptionRequest(t, h, "PUT", path, monitorSettings(0, true), true)
	if code != 200 {
		t.Fatalf("save monitor settings failed: %d", code)
	}
	now := time.Now().UTC().Add(time.Second)
	manualAt := now.Add(-2 * time.Hour)
	m := readMonitorForTest(t, s)
	m.LastRequestedAt = &manualAt
	if err := s.Put(networkMonitorKind, m.HostID, m); err != nil {
		t.Fatal(err)
	}

	up := true
	var calls atomic.Int32
	g := fakeGlobalping(t, &now, &up, &calls)
	if err := runNetworkMonitorBatch(context.Background(), s, g, now); err != nil {
		t.Fatal(err)
	}
	updated := readMonitorForTest(t, s)
	if updated.LastRequestedAt == nil || !updated.LastRequestedAt.Equal(manualAt) {
		t.Fatalf("routine scheduled run overwrote LastRequestedAt: got %v, want %v", updated.LastRequestedAt, manualAt)
	}
}

// P2 #11: Guard length mismatch before indexing in sourceDiff.
func TestSourceDiffOrderLengthGuard(t *testing.T) {
	srcBefore := &domain.SourceSnapshot{
		Endpoints: []domain.ClientEndpoint{
			{ID: "e1", Name: "E1", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.1", Port: 1080}},
			{ID: "e1", Name: "E1", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.1", Port: 1080}},
		},
	}
	srcAfter := &domain.SourceSnapshot{
		Endpoints: []domain.ClientEndpoint{
			{ID: "e1", Name: "E1", Connection: domain.Connection{Protocol: "socks", Host: "198.51.100.1", Port: 1080}},
		},
	}
	diff := sourceDiff(srcBefore, srcAfter)
	if !diff.Reordered {
		t.Fatalf("expected Reordered=true on mismatched endpoint slice lengths, got %+v", diff)
	}
}
