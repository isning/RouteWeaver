package managedxray

import (
	"testing"

	"routeweaver/internal/entrypolicy"
)

func TestDiagnosticRouteMapSkipsSystemDNSHeadRules(t *testing.T) {
	desc := entrypolicy.Descriptor{
		Bindings: []entrypolicy.Binding{
			{
				InboundTag: "ep-entry",
				EntryID:    "ep-entry",
				SubjectID:  "sub_user1",
				RouteID:    "route-1",
			},
		},
	}
	native := []byte(`{
		"outbounds": [
			{"tag": "rw:dns-upstream", "protocol": "dns"},
			{"tag": "rw-dns-routes-out", "protocol": "dns"},
			{"tag": "transit_sub_user1", "protocol": "vless"},
			{"tag": "rw-direct", "protocol": "freedom"}
		],
		"routing": {
			"rules": [
				{"type": "field", "inboundTag": ["rw:dns-upstream"], "outboundTag": "rw:dns-upstream"},
				{"type": "field", "inboundTag": ["rw:dns-routes"], "outboundTag": "rw-dns-routes-out"},
				{"type": "field", "inboundTag": ["ep-entry"], "user": ["sub_user1"], "outboundTag": "transit_sub_user1"}
			]
		}
	}`)
	routes := diagnosticRouteMap(native, desc)
	got, ok := routes["route-1"]
	if !ok || got.entry != "ep-entry" || got.connector != "transit_sub_user1" {
		t.Fatalf("expected diagnosticRouteMap to resolve route-1 -> transit_sub_user1 past system DNS head rules, got %+v (ok=%v)", got, ok)
	}
}
