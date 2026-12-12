package domain_test

import (
	"encoding/json"
	"reflect"
	"routeweaver/internal/domain"
	"testing"
)

func TestRetargetManagedExitPreservesLegacyFallbackAndOtherPrincipals(t *testing.T) {
	old := domain.Connection{Protocol: "vless", Host: "192.0.2.2", Port: 443, UUID: "11111111-1111-4111-8111-111111111111"}
	next := domain.Connection{Protocol: "vless", Host: "192.0.2.3", Port: 443, UUID: "22222222-2222-4222-8222-222222222222"}
	ir := domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "deployment", TopologyRevision: "old", Programs: []domain.ServerProgram{
		{Instance: domain.CoreInstance{ID: "fra-core", AdapterID: "routeweaver/managed-xray"}, Listener: domain.ManagedEndpoint{ID: "fra", InstanceID: "fra-core"}, Egress: []domain.Connection{old}, Principals: []domain.ServerPrincipal{
			{SubjectID: "alice", RouteID: "route", PolicyRevision: "meter-old", CredentialVersion: "v1", Action: domain.ActionRef{Kind: "forward", Ref: "egress-1"}},
			{SubjectID: "bob", RouteID: "route", PolicyRevision: "meter-old", CredentialVersion: "v2", Action: domain.ActionRef{Kind: "forward", Ref: "egress-1"}},
			{SubjectID: "other", RouteID: "other-route", Action: domain.ActionRef{Kind: "forward", Ref: "egress-1"}},
		}},
		{Instance: domain.CoreInstance{ID: "uk-core"}, Listener: domain.ManagedEndpoint{ID: "uk", InstanceID: "uk-core", Connection: old}},
	}}
	route := domain.PublishedRoute{ID: "route", DeploymentID: "deployment", EndpointIDs: []string{"fra", "uk"}, Path: domain.RoutePath{Entry: "fra", Exit: "uk"}}
	target := domain.ServerProgram{Instance: domain.CoreInstance{ID: "new-core"}, Listener: domain.ManagedEndpoint{ID: "new-uk", InstanceID: "new-core", Connection: next}, DefaultAction: domain.ActionRef{Kind: "direct"}}
	before, _ := json.Marshal(ir)
	got, err := domain.RetargetManagedExit(ir, route, target, next, "new-out", "new-revision")
	if err != nil {
		t.Fatal(err)
	}
	p := got.IR.Programs[0]
	if len(p.Egress) != 0 || len(p.Connectors) != 2 || p.DefaultAction != (domain.ActionRef{Kind: "forward", Ref: "egress-1"}) {
		t.Fatalf("fallback lost: %#v", p)
	}
	if !reflect.DeepEqual(p.Connectors[0], domain.ServerConnector{ID: "egress-1", Connection: old}) || !reflect.DeepEqual(p.Connectors[1], domain.ServerConnector{ID: "new-out", Connection: next}) {
		t.Fatal("actual forwarding wrong")
	}
	for i := 0; i < 2; i++ {
		expected := ir.Programs[0].Principals[i]
		expected.Action = domain.ActionRef{Kind: "forward", Ref: "new-out"}
		if !reflect.DeepEqual(p.Principals[i], expected) {
			t.Fatal("identity or accounting changed")
		}
	}
	if !reflect.DeepEqual(p.Principals[2], ir.Programs[0].Principals[2]) || !reflect.DeepEqual(got.IR.Programs[1], ir.Programs[1]) {
		t.Fatal("unrelated intent changed")
	}
	if len(got.IR.Programs) != 3 || got.Route.EndpointIDs[1] != "new-uk" || got.Route.Path.Exit != "new-uk" {
		t.Fatal("target not added coherently")
	}
	after, _ := json.Marshal(ir)
	if string(before) != string(after) {
		t.Fatal("input mutated")
	}
	// The explicit managed-only representation remains compatible and is kept
	// coherent; adding an external hop must not be silently flattened.
	route.Hops = []domain.PublishedRouteHop{{Kind: "managed", EndpointID: "fra"}, {Kind: "managed", EndpointID: "uk"}}
	explicit, err := domain.RetargetManagedExit(ir, route, target, next, "new-out", "new-revision")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = domain.ResolvePublishedRouteHops(explicit.Route); err != nil || explicit.Route.Hops[1].EndpointID != "new-uk" || route.Hops[1].EndpointID != "uk" {
		t.Fatalf("explicit managed path lost coherence: %#v %v", explicit.Route.Hops, err)
	}
	route.Hops = []domain.PublishedRouteHop{{Kind: "managed", EndpointID: "fra"}, {Kind: "connector", ConnectorID: "external"}, {Kind: "managed", EndpointID: "uk"}}
	if _, err = domain.RetargetManagedExit(ir, route, target, next, "new-out", "new-revision"); err == nil {
		t.Fatal("mixed path was flattened by the managed-only exit operation")
	}
}

func TestRetargetManagedExitAcceptsDistinctPerUserTransitActions(t *testing.T) {
	old := domain.Connection{Protocol: "vless", Host: "192.0.2.2", Port: 443}
	next := domain.Connection{Protocol: "vless", Host: "192.0.2.3", Port: 443}
	entry := domain.ManagedEndpoint{ID: "entry", InstanceID: "entry-core", Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 443}}
	oldEndpoint := domain.ManagedEndpoint{ID: "old", InstanceID: "old-core", Authentication: "principals", Connection: old}
	target := domain.ServerProgram{Instance: domain.CoreInstance{ID: "next-core", AdapterID: "routeweaver/managed-xray", Version: "26.10.31-rw1"}, Listener: domain.ManagedEndpoint{ID: "next", InstanceID: "next-core", Authentication: "principals", Connection: next}, DefaultAction: domain.ActionRef{Kind: "direct"}}
	ir := domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "deployment", TopologyRevision: "old", Programs: []domain.ServerProgram{
		{Instance: domain.CoreInstance{ID: "entry-core", AdapterID: "routeweaver/managed-xray"}, Listener: entry, DefaultAction: domain.ActionRef{Kind: "direct"}, Connectors: []domain.ServerConnector{
			{ID: "transit-alice", Connection: domain.Connection{Protocol: "vless", Host: old.Host, Port: old.Port, UUID: "11111111-1111-4111-8111-111111111111"}},
			{ID: "transit-bob", Connection: domain.Connection{Protocol: "vless", Host: old.Host, Port: old.Port, UUID: "22222222-2222-4222-8222-222222222222"}},
		}, Principals: []domain.ServerPrincipal{
			{SubjectID: "alice", AccountID: "alice", RouteID: "route", CredentialVersion: "v1", Action: domain.ActionRef{Kind: "forward", Ref: "transit-alice"}},
			{SubjectID: "bob", AccountID: "bob", RouteID: "route", CredentialVersion: "v1", Action: domain.ActionRef{Kind: "forward", Ref: "transit-bob"}},
		}},
		{Instance: domain.CoreInstance{ID: "old-core", AdapterID: "routeweaver/managed-xray", Version: "26.10.31-rw1"}, Listener: oldEndpoint, Principals: []domain.ServerPrincipal{{SubjectID: "alice", AccountID: "alice", RouteID: "route", CredentialVersion: "v1", Credential: domain.PrincipalCredential{UUID: "11111111-1111-4111-8111-111111111111"}, Action: domain.ActionRef{Kind: "direct"}}, {SubjectID: "bob", AccountID: "bob", RouteID: "route", CredentialVersion: "v1", Credential: domain.PrincipalCredential{UUID: "22222222-2222-4222-8222-222222222222"}, Action: domain.ActionRef{Kind: "direct"}}}},
	}}
	route := domain.PublishedRoute{ID: "route", DeploymentID: "deployment", EndpointIDs: []string{"entry", "old"}, Path: domain.RoutePath{Entry: "entry", Exit: "old"}}
	got, err := domain.RetargetManagedExit(ir, route, target, next, "next-base", "next-revision")
	if err != nil {
		t.Fatal(err)
	}
	for _, principal := range got.IR.Programs[0].Principals {
		if principal.RouteID == route.ID && principal.Action != (domain.ActionRef{Kind: "forward", Ref: "next-base"}) {
			t.Fatalf("principal action not moved to new base connector: %#v", principal)
		}
	}
}
