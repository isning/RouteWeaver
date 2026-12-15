package domain

import "testing"

func TestValidateForwardingPathConnectorHopForbidsPolicyFields(t *testing.T) {
	base := func(mutate func(*ForwardingPathHop)) ForwardingPath {
		hop := ForwardingPathHop{Kind: PublishedHopConnector, ConnectorID: "conn-1"}
		mutate(&hop)
		return ForwardingPath{
			ID:       "path-1",
			Name:     "Path One",
			Enabled:    true,
			PublicHost: "127.0.0.1",
			PublicPort: 443,
			Hops: []ForwardingPathHop{
				{Kind: PublishedHopManaged, EndpointID: "ep-1"},
				hop,
			},
		}
	}
	cases := []struct {
		name   string
		mutate func(*ForwardingPathHop)
	}{
		{"resources", func(h *ForwardingPathHop) { h.Resources = []RuleResource{{ID: "res-1"}} }},
		{"connectors", func(h *ForwardingPathHop) { h.Connectors = []ServerConnector{{ID: "c-2"}} }},
		{"balancers", func(h *ForwardingPathHop) { h.Balancers = []ServerBalancer{{ID: "b-1"}} }},
		{"xrayFreedom", func(h *ForwardingPathHop) { h.XrayFreedom = &XrayFreedomOptions{DomainStrategy: "AsIs"} }},
		{"defaultAction", func(h *ForwardingPathHop) { h.DefaultAction = ActionRef{Kind: "direct"} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateForwardingPath(base(tc.mutate)); err == nil {
				t.Fatalf("expected connector hop with %s to fail validation", tc.name)
			}
		})
	}
	if err := ValidateForwardingPath(base(func(*ForwardingPathHop) {})); err != nil {
		t.Fatalf("expected clean connector hop to pass validation, got %v", err)
	}
}
