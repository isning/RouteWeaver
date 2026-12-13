package render_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
)

func TestSnellNodesRoundtrip(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options domain.SnellOptions
	}{
		{name: "v4", options: domain.SnellOptions{Version: 4, UserKey: "fixture-user-key", Network: "tcp", Reuse: true,
			ObfsMode: "http", ObfsHost: "obfs.example"}},
		{name: "v6", options: domain.SnellOptions{Version: 6, UserKey: "fixture-user-key", Network: "udp", Mode: "unshaped"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := clientProfile()
			connection := domain.Connection{Protocol: "snell", Host: "snell.example", Port: 1080,
				Password: "fixture-endpoint-key", Snell: &tc.options}
			profile.Endpoints[1].Connection = connection
			target := render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}
			result, err := render.DefaultClients().Render(profile, target, render.NodesOnly)
			if err != nil {
				t.Fatal(err)
			}
			nodes, err := render.InspectNodesOnly(target, render.NodesOnly, result.Artifacts, result.NameAllocations)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(nodes[1].ProtectedStrings(), []string{connection.Password, tc.options.UserKey}) {
				t.Fatal("both Snell keys must be protected during node inspection")
			}
			request := importer.Request{SourceID: "snell", OwnerID: "u", SnapshotID: "snapshot", Format: "sing-box",
				Data: []byte(result.Artifacts[0].Content)}
			snapshot, err := importer.Parse(request)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(snapshot.Snapshot.Endpoints[1].Connection, connection) {
				t.Fatal("Snell settings changed after export and re-import")
			}
			request.Data = []byte(strings.Replace(string(request.Data), `"psk":`, `"detour": "upstream", "psk":`, 1))
			if parsed, err := importer.Parse(request); err == nil && len(parsed.Snapshot.Endpoints) != 1 {
				t.Fatal("Snell import silently discarded a detour")
			}
		})
	}
}
