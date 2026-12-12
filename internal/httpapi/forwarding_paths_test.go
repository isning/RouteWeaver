package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

type pathFixture struct {
	s      *store.Store
	srv    *httptest.Server
	client *http.Client
	hosts  []domain.Host
	cores  []domain.CoreInstance
}

func newPathFixture(t *testing.T) pathFixture {
	t.Helper()
	s, srv := makeServerAt(t, filepath.Join(t.TempDir(), "state.db"))
	f := pathFixture{s: s, srv: srv, client: operatorClient()}
	for _, ho := range []domain.Host{
		{ID: "host-us", Name: "US 1", Address: "127.0.0.1"},
		{ID: "host-de", Name: "DE FRA 1", Address: "127.0.0.2"},
	} {
		if err := s.Put("hosts", ho.ID, ho); err != nil {
			t.Fatal(err)
		}
		f.hosts = append(f.hosts, ho)
	}
	for _, ci := range []domain.CoreInstance{
		{ID: "core-us", Name: "US 1 Sing-Box", HostID: "host-us", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
		{ID: "core-de", Name: "DE FRA 1 Sing-Box", HostID: "host-de", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
	} {
		if err := s.Put("core-instances", ci.ID, ci); err != nil {
			t.Fatal(err)
		}
		f.cores = append(f.cores, ci)
		f.call(t, "POST", "agent/enrollments", map[string]any{
			"nodeId":     ci.HostID,
			"instanceId": ci.ID,
			"expiresAt":  time.Now().UTC().Add(24 * time.Hour),
		}, 201)
	}
	if err := s.PutUser(domain.User{ID: "alice", Name: "Alice", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("accounts", "alice", store.Account{ID: "alice", Username: "alice", Role: "user"}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f pathFixture) allowAliceRoutes(t *testing.T, routeIDs ...string) {
	t.Helper()
	ids := append([]string(nil), routeIDs...)
	if err := f.s.PutEntitlement(service.Entitlement{
		UserID:           "alice",
		StartsAt:         time.Now().Add(-time.Hour),
		RouteIDsOverride: &ids,
		Cycle:            service.CyclePolicy{Mode: "none"},
	}); err != nil {
		t.Fatal(err)
	}
}

func (f pathFixture) addEndpoint(t *testing.T, ep domain.ManagedEndpoint) {
	t.Helper()
	if err := f.s.Put("managed-endpoints", ep.ID, ep); err != nil {
		t.Fatal(err)
	}
}

func (f pathFixture) observeCurrentDesired(t *testing.T, instanceID string) {
	t.Helper()
	var desired controlprotocol.Desired
	if err := f.s.Get("agent-desired", instanceID, &desired); err != nil {
		t.Fatalf("read desired %s: %v", instanceID, err)
	}
	state := controlprotocol.State{
		HighestAccepted: desired.Generation,
		Phase:           controlprotocol.ObservedConformant,
		NativeChecked:   true,
		Observed: &controlprotocol.Observation{
			Identity:   desired.Identity(),
			Known:      true,
			Quiescent:  true,
			ObservedAt: time.Now().UTC(),
		},
	}
	if err := f.s.Put("agent-observations", instanceID, state); err != nil {
		t.Fatal(err)
	}
}

func (f pathFixture) call(t *testing.T, method, path string, body any, wantCode int) map[string]any {
	t.Helper()
	return f.callWithHeader(t, method, path, "", body, wantCode)
}

func (f pathFixture) callWithHeader(t *testing.T, method, path, ifMatch string, body any, wantCode int) map[string]any {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	httpReq, err := http.NewRequest(method, f.srv.URL+"/api/"+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	httpReq.Header.Set("Authorization", "Bearer admin-token")
	if body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	if ifMatch != "" {
		httpReq.Header.Set("If-Match", ifMatch)
	}
	resp, err := f.client.Do(httpReq)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantCode {
		t.Fatalf("%s %s: got HTTP %d want %d: %s", method, path, resp.StatusCode, wantCode, string(raw))
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func TestForwardingPathsSharedInstanceCompileAndDeploy(t *testing.T) {
	f := newPathFixture(t)
	serverTLS, _ := publishedSyntheticTLS(t)
	// Two listeners on the SAME core instance (core-us).
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-us-vless", Name: "US 1 VLESS", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 11443},
	})
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-us-trojan", Name: "US 1 Trojan", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "trojan", Host: "127.0.0.1", Port: 14443, TLS: &domain.TLSOptions{Enabled: true, ServerName: "tls-entry.example"}},
	})

	// Create two independent forwarding paths sharing core-us.
	p1 := f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-us-vless", "name": "US 1 VLESS", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 11443,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-us-vless"}},
	}, 200)
	if p1["status"] != "pending" {
		t.Fatalf("expected pending path status, got %v", p1["status"])
	}
	p2 := f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-us-trojan", "name": "US 1 Trojan", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 14443,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-us-trojan", "tls": serverTLS}},
	}, 200)
	if p2["status"] != "pending" {
		t.Fatalf("expected pending path status, got %v", p2["status"])
	}

	// Provision Alice on both independent paths.
	f.allowAliceRoutes(t, "path-us-vless", "path-us-trojan")
	e1 := f.call(t, "POST", "forwarding-paths/path-us-vless/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1",
	}, 201)
	e2 := f.call(t, "POST", "forwarding-paths/path-us-trojan/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1",
	}, 201)

	// Preview compiled instance deployment for core-us: must compile BOTH paths into ONE config!
	preview := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	if preview["status"] != "pending" {
		t.Fatalf("expected core-us pending, got %+v", preview)
	}
	if int(preview["listenerCount"].(float64)) != 2 {
		t.Fatalf("expected 2 compiled listeners on shared core-us, got %v", preview["listenerCount"])
	}
	fp, _ := preview["fingerprint"].(string)
	if fp == "" {
		t.Fatalf("missing compiled fingerprint: %+v", preview)
	}

	// Deploy compiled instance unit for core-us.
	deploy := f.call(t, "POST", "instance-deployments/deploy", map[string]any{
		"operationId":          "op-shared-1",
		"leaseSeconds":         600,
		"accessAllowed":        true,
		"quotaCertain":         true,
		"expectedFingerprints": map[string]string{"core-us": fp},
	}, 200)
	if deploy["status"] != "publication-accepted" {
		t.Fatalf("deploy rejected: %+v", deploy)
	}

	// Before observation, entries must fail closed.
	f.call(t, "GET", fmt.Sprintf("users/alice/entries/%s/reveal", e1["entryId"]), nil, 409)

	// Observe conformant on core-us -> BOTH paths become effective and revealable!
	f.observeCurrentDesired(t, "core-us")
	f.call(t, "GET", fmt.Sprintf("users/alice/entries/%s/reveal", e1["entryId"]), nil, 200)
	f.call(t, "GET", fmt.Sprintf("users/alice/entries/%s/reveal", e2["entryId"]), nil, 200)

	got1 := f.call(t, "GET", "forwarding-paths/path-us-vless", nil, 200)
	if got1["status"] != "effective" || got1["pendingChanges"] != false {
		t.Fatalf("path-us-vless should be effective with no pending changes, got %+v", got1)
	}

	// Modify ONLY path-us-trojan (change name & publicPort), preserving secrets/TLS/principals!
	cur2 := f.call(t, "GET", "forwarding-paths/path-us-trojan", nil, 200)
	f.callWithHeader(t, "PUT", "forwarding-paths/path-us-trojan", cur2["revisionToken"].(string), map[string]any{
		"id": "path-us-trojan", "name": "US 1 Trojan Updated", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 24443,
		"hops":                    []map[string]any{{"kind": "managed", "endpointId": "ep-us-trojan"}},
		"preserveExistingSecrets": true,
	}, 200)

	// Preview core-us: path-us-trojan is "modified", path-us-vless is in cohostedUnchangedPaths!
	preview2 := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	if preview2["status"] != "pending" {
		t.Fatalf("expected pending after path-us-trojan edit, got %+v", preview2)
	}
	cohosted, _ := preview2["cohostedUnchangedPaths"].([]any)
	if len(cohosted) != 1 {
		t.Fatalf("expected 1 cohosted unchanged path (path-us-vless), got %+v", cohosted)
	}

	// Re-deploy core-us and observe -> untouched path-us-vless stays continuously revealable!
	deploy2 := f.call(t, "POST", "instance-deployments/deploy", map[string]any{
		"operationId":          "op-shared-2",
		"leaseSeconds":         600,
		"accessAllowed":        true,
		"quotaCertain":         true,
		"expectedFingerprints": map[string]string{"core-us": preview2["fingerprint"].(string)},
	}, 200)
	if deploy2["status"] != "publication-accepted" {
		t.Fatalf("deploy2 rejected: %+v", deploy2)
	}
	f.observeCurrentDesired(t, "core-us")
	f.call(t, "GET", fmt.Sprintf("users/alice/entries/%s/reveal", e1["entryId"]), nil, 200)
}

func TestForwardingPathCrossInstanceTransitIndependentDeployments(t *testing.T) {
	f := newPathFixture(t)
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-us-direct", Name: "US 1 Direct", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 11443},
	})
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-us-relay", Name: "US 1 Relay", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 21443},
	})
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-de-entry", Name: "DE->US Entry", InstanceID: "core-de", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.2", Port: 28443},
	})

	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-us-direct", "name": "US 1 Direct", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 11443,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-us-direct"}},
	}, 200)
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-de-us", "name": "DE->US Transit", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.2", "publicPort": 28443,
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": "ep-de-entry"},
			{"kind": "managed", "endpointId": "ep-us-relay"},
		},
	}, 200)

	f.allowAliceRoutes(t, "path-us-direct", "path-de-us")
	eDirect := f.call(t, "POST", "forwarding-paths/path-us-direct/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1",
	}, 201)
	eTransit := f.call(t, "POST", "forwarding-paths/path-de-us/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1",
	}, 201)

	// Preview both independent per-instance deployments!
	prevUS := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	prevDE := f.call(t, "GET", "instance-deployments/core-de/preview", nil, 200)
	if prevUS["status"] != "pending" || prevDE["status"] != "pending" {
		t.Fatalf("unexpected compile statuses: US=%+v DE=%+v", prevUS, prevDE)
	}
	if int(prevUS["listenerCount"].(float64)) != 2 || int(prevDE["listenerCount"].(float64)) != 1 {
		t.Fatalf("unexpected listener counts: US=%v DE=%v", prevUS["listenerCount"], prevDE["listenerCount"])
	}

	// Deploy both instances independently in one atomic batch.
	res := f.call(t, "POST", "instance-deployments/deploy", map[string]any{
		"operationId":   "op-transit-1",
		"leaseSeconds":  600,
		"accessAllowed": true,
		"quotaCertain":  true,
		"expectedFingerprints": map[string]string{
			"core-us": prevUS["fingerprint"].(string),
			"core-de": prevDE["fingerprint"].(string),
		},
	}, 200)
	if res["status"] != "publication-accepted" {
		t.Fatalf("transit deploy rejected: %+v", res)
	}

	// Observe ONLY core-us: direct path works immediately, cross-server transit path MUST fail closed!
	f.observeCurrentDesired(t, "core-us")
	f.call(t, "GET", fmt.Sprintf("users/alice/entries/%s/reveal", eDirect["entryId"]), nil, 200)
	f.call(t, "GET", fmt.Sprintf("users/alice/entries/%s/reveal", eTransit["entryId"]), nil, 409)

	// Now observe core-de as well -> cross-server transit path is proved across both independent instance manifests!
	f.observeCurrentDesired(t, "core-de")
	f.call(t, "GET", fmt.Sprintf("users/alice/entries/%s/reveal", eTransit["entryId"]), nil, 200)

	transitView := f.call(t, "GET", "forwarding-paths/path-de-us", nil, 200)
	if transitView["status"] != "effective" || transitView["pendingChanges"] != false {
		t.Fatalf("expected path-de-us effective, got %+v", transitView)
	}
}

func TestForwardingPathDisjointListenerOwnershipConflict(t *testing.T) {
	f := newPathFixture(t)
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-us-exclusive", Name: "US 1 Exclusive SOCKS", InstanceID: "core-us",
		Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 11080},
	})
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-a", "name": "Path A", "enabled": true, "exposure": "internal",
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-us-exclusive"}},
	}, 200)
	// Second enabled path claiming a non-principals listener must be rejected with 409.
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-b", "name": "Path B", "enabled": true, "exposure": "internal",
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-us-exclusive"}},
	}, 409)

	// Disabling path-a allows path-b to claim ep-us-exclusive.
	curA := f.call(t, "GET", "forwarding-paths/path-a", nil, 200)
	f.callWithHeader(t, "PUT", "forwarding-paths/path-a", curA["revisionToken"].(string), map[string]any{
		"id": "path-a", "name": "Path A", "enabled": false, "exposure": "internal",
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-us-exclusive"}},
	}, 200)
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-b", "name": "Path B", "enabled": true, "exposure": "internal",
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-us-exclusive"}},
	}, 200)
}

func TestForwardingPathRevocationUpdatesPathAndMarksInstancePending(t *testing.T) {
	f := newPathFixture(t)
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-us-vless", Name: "US 1 VLESS", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 11443},
	})
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-us-vless-2", Name: "US 1 VLESS B", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 12443},
	})
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-us-vless", "name": "US 1 VLESS", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 11443,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-us-vless"}},
	}, 200)
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-us-vless-2", "name": "US 1 VLESS B", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 12443,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-us-vless-2"}},
	}, 200)
	f.allowAliceRoutes(t, "path-us-vless", "path-us-vless-2")
	entry := f.call(t, "POST", "forwarding-paths/path-us-vless/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1",
	}, 201)
	f.call(t, "POST", "forwarding-paths/path-us-vless-2/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1",
	}, 201)
	prev := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	f.call(t, "POST", "instance-deployments/deploy", map[string]any{
		"operationId":          "op-revoke-1",
		"leaseSeconds":         600,
		"accessAllowed":        true,
		"quotaCertain":         true,
		"expectedFingerprints": map[string]string{"core-us": prev["fingerprint"].(string)},
	}, 200)
	f.observeCurrentDesired(t, "core-us")

	// Revoke Alice's entry on path-us-vless -> removes principal from path & marks shared core-us pending while sibling path stays valid.
	f.call(t, "DELETE", fmt.Sprintf("users/alice/entries/%s", entry["entryId"]), nil, 200)
	got := f.call(t, "GET", "forwarding-paths/path-us-vless", nil, 200)
	if int(got["principalCount"].(float64)) != 0 {
		t.Fatalf("expected 0 principals after revocation, got %v", got["principalCount"])
	}
	prevAfter := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	if prevAfter["status"] != "pending" {
		t.Fatalf("expected core-us pending after revocation, got %+v", prevAfter)
	}
}

func TestGlobalNodeOutboundsAndChainedRouteAutoTransit(t *testing.T) {
	f := newPathFixture(t)
	// Add a global external outbound target in 连接端点 (/api/nodes) with a secret password.
	node := domain.Node{
		ID:       "us-socks-exit",
		Name:     "US Residential SOCKS5",
		Host:     "198.51.100.77",
		Port:     1080,
		Protocol: "socks",
		Outbound: &domain.ServerConnector{
			ID:   "us-socks-exit",
			Name: "US Residential SOCKS5",
			Connection: domain.Connection{
				Protocol: "socks",
				Host:     "198.51.100.77",
				Port:     1080,
				Username: "res-user",
				Password: "super-secret-exit-password",
			},
		},
	}
	savedNode := f.call(t, "POST", "nodes", node, 200)
	savedRaw, _ := json.Marshal(savedNode)
	if bytes.Contains(savedRaw, []byte("super-secret-exit-password")) {
		t.Fatalf("POST nodes leaked outbound secret: %s", string(savedRaw))
	}

	// Reveal endpoint returns the unredacted outbound secret.
	revealed := f.call(t, "GET", "nodes/us-socks-exit/reveal", nil, 200)
	revRaw, _ := json.Marshal(revealed)
	if !bytes.Contains(revRaw, []byte("super-secret-exit-password")) {
		t.Fatalf("reveal endpoint missing outbound secret: %s", string(revRaw))
	}

	// Re-saving node with redacted outbound (empty password) must preserve stored password.
	nodeRedacted := node
	nodeRedacted.Name = "US Residential SOCKS5 Renamed"
	nodeRedacted.Outbound = &domain.ServerConnector{
		ID:   "us-socks-exit",
		Name: "US Residential SOCKS5 Renamed",
		Connection: domain.Connection{
			Protocol: "socks",
			Host:     "198.51.100.77",
			Port:     1080,
		},
	}
	f.call(t, "PUT", "nodes/us-socks-exit", nodeRedacted, 200)
	revealedAfter := f.call(t, "GET", "nodes/us-socks-exit/reveal", nil, 200)
	revAfterRaw, _ := json.Marshal(revealedAfter)
	if !bytes.Contains(revAfterRaw, []byte("super-secret-exit-password")) {
		t.Fatalf("secret was lost on redacted PUT: %s", string(revAfterRaw))
	}

	// Create chained route DE -> US -> global node outbound (us-socks-exit).
	// DE hop has NO manual outbound -> compiler auto-materializes transit outbound to US relay!
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-de-in", Name: "DE Entry", InstanceID: "core-de", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.2", Port: 28443},
	})
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-us-relay", Name: "US Relay", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 21443},
	})
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-de-us-socks", "name": "DE->US Residential", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.2", "publicPort": 28443,
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": "ep-de-in"},
			{"kind": "managed", "endpointId": "ep-us-relay", "defaultAction": map[string]any{"kind": "forward", "ref": "us-socks-exit"}},
		},
	}, 200)
	f.allowAliceRoutes(t, "path-de-us-socks")
	entry := f.call(t, "POST", "forwarding-paths/path-de-us-socks/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1",
	}, 201)

	// Deleting a node referenced by an active forwarding path must be rejected with 409.
	f.call(t, "DELETE", "nodes/us-socks-exit", nil, 409)

	// Compile both cores: core-us materializes the external SOCKS outbound (198.51.100.77:1080)
	// and core-de materializes the auto transit outbound to US Relay.
	prevUS := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	prevDE := f.call(t, "GET", "instance-deployments/core-de/preview", nil, 200)
	if prevUS["status"] != "pending" || prevDE["status"] != "pending" {
		t.Fatalf("unexpected compile status: US=%+v DE=%+v", prevUS, prevDE)
	}
	usArtifactsRaw, _ := json.Marshal(prevUS["artifacts"])
	if !bytes.Contains(usArtifactsRaw, []byte("198.51.100.77")) {
		t.Fatalf("expected external SOCKS outbound in compiled core-us config, got: %s", string(usArtifactsRaw))
	}
	usOutboundsRaw, _ := json.Marshal(prevUS["outbounds"])
	if !bytes.Contains(usOutboundsRaw, []byte("US Residential SOCKS5 Renamed")) {
		t.Fatalf("expected materialized external outbound in core-us preview, got: %s", string(usOutboundsRaw))
	}
	deOutboundsRaw, _ := json.Marshal(prevDE["outbounds"])
	if !bytes.Contains(deOutboundsRaw, []byte("US Relay")) {
		t.Fatalf("expected auto-materialized transit outbound in core-de preview, got: %s", string(deOutboundsRaw))
	}

	res := f.call(t, "POST", "instance-deployments/deploy", map[string]any{
		"operationId":   "op-global-node-out-1",
		"leaseSeconds":  600,
		"accessAllowed": true,
		"quotaCertain":  true,
		"expectedFingerprints": map[string]string{
			"core-us": prevUS["fingerprint"].(string),
			"core-de": prevDE["fingerprint"].(string),
		},
	}, 200)
	if res["status"] != "publication-accepted" {
		t.Fatalf("deploy failed: %+v", res)
	}
	f.observeCurrentDesired(t, "core-us")
	f.observeCurrentDesired(t, "core-de")
	f.call(t, "GET", fmt.Sprintf("users/alice/entries/%s/reveal", entry["entryId"]), nil, 200)

	// /api/state must redact Node.Outbound secrets while exposing nodeBoundRoutes.
	stateResp := f.call(t, "GET", "state", nil, 200)
	stateRaw, _ := json.Marshal(stateResp)
	if bytes.Contains(stateRaw, []byte("super-secret-exit-password")) {
		t.Fatalf("/api/state leaked node outbound secret: %s", string(stateRaw))
	}
	if !bytes.Contains(stateRaw, []byte("DE-\\u003eUS Residential")) && !bytes.Contains(stateRaw, []byte("DE->US Residential")) {
		t.Fatalf("expected nodeBoundRoutes in /api/state: %s", string(stateRaw))
	}

	// /api/agent/instances/{id}/state exposes read-only materialized listeners & outbounds.
	usState := f.call(t, "GET", "agent/instances/core-us/state", nil, 200)
	usStateRaw, _ := json.Marshal(usState)
	if !bytes.Contains(usStateRaw, []byte("US Residential SOCKS5 Renamed")) {
		t.Fatalf("expected materializedOutbounds in instance state: %s", string(usStateRaw))
	}
}

func TestCoreDirectOutboundPolicyRendersOnSingBoxAndXray(t *testing.T) {
	f := newPathFixture(t)

	// Reject XrayFreedom on a sing-box core.
	f.call(t, "PUT", "core-instances/core-us", domain.CoreInstance{
		ID:        "core-us",
		Name:      "US Sing-Box",
		HostID:    "host-us",
		AdapterID: render.ServerAdapterManagedSingBox,
		Version:   render.ManagedSingBoxVersion,
		XrayFreedom: &domain.XrayFreedomOptions{
			DomainStrategy: "UseIPv4",
		},
	}, 422)

	// Save host-bound DirectOutbound + DestinationPolicy on sing-box core.
	f.call(t, "PUT", "core-instances/core-us", domain.CoreInstance{
		ID:        "core-us",
		Name:      "US Sing-Box",
		HostID:    "host-us",
		AdapterID: render.ServerAdapterManagedSingBox,
		Version:   render.ManagedSingBoxVersion,
		DestinationPolicy: &domain.DestinationPolicy{
			AllowCIDRs: []string{"10.0.0.0/8"},
		},
		DirectOutbound: &domain.CoreDirectOutboundOptions{
			BindInterface: "eth0",
			RoutingMark:   255,
			SourceAddress: "198.51.100.10",
		},
	}, 200)

	// Add an Xray core on host-de with DirectOutbound + XrayFreedom.
	f.call(t, "POST", "core-instances", domain.CoreInstance{
		ID:        "core-xray",
		Name:      "DE Xray",
		HostID:    "host-de",
		AdapterID: render.ServerAdapterManagedXray,
		Version:   render.ManagedXrayVersion,
		DirectOutbound: &domain.CoreDirectOutboundOptions{
			BindInterface: "ens3",
			RoutingMark:   512,
			SourceAddress: "203.0.113.10",
		},
		XrayFreedom: &domain.XrayFreedomOptions{
			DomainStrategy: "UseIPv4",
			ProxyProtocol:  2,
		},
	}, 200)

	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-sb-direct", Name: "SB Direct", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 22443},
	})
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-xr-direct", Name: "XR Direct", InstanceID: "core-xray", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.2", Port: 23443},
	})
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-sb-direct", "name": "SB Direct Route", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 22443,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-sb-direct"}},
	}, 200)
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-xr-direct", "name": "XR Direct Route", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.2", "publicPort": 23443,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-xr-direct"}},
	}, 200)
	f.allowAliceRoutes(t, "path-sb-direct", "path-xr-direct")
	f.call(t, "POST", "forwarding-paths/path-sb-direct/principals", map[string]any{"accountId": "alice", "credentialVersion": "v1"}, 201)
	f.call(t, "POST", "forwarding-paths/path-xr-direct/principals", map[string]any{"accountId": "alice", "credentialVersion": "v1"}, 201)

	concatArtifacts := func(prev map[string]any) string {
		var buf bytes.Buffer
		items, _ := prev["artifacts"].([]any)
		for _, item := range items {
			m, _ := item.(map[string]any)
			s, _ := m["content"].(string)
			buf.WriteString(s)
			buf.WriteByte('\n')
		}
		return buf.String()
	}

	prevSB := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	sbContent := concatArtifacts(prevSB)
	for _, needle := range []string{`"bind_interface": "eth0"`, `"routing_mark": 255`, `"inet4_bind_address": "198.51.100.10"`, `"10.0.0.0/8"`} {
		if !bytes.Contains([]byte(sbContent), []byte(needle)) {
			t.Fatalf("expected %s in sing-box compiled config, got: %s", needle, sbContent)
		}
	}

	prevXR := f.call(t, "GET", "instance-deployments/core-xray/preview", nil, 200)
	xrContent := concatArtifacts(prevXR)
	for _, needle := range []string{`"interface": "ens3"`, `"mark": 512`, `"sendThrough": "203.0.113.10"`, `"domainStrategy": "UseIPv4"`, `"proxyProtocol": 2`} {
		if !bytes.Contains([]byte(xrContent), []byte(needle)) {
			t.Fatalf("expected %s in Xray compiled config, got: %s", needle, xrContent)
		}
	}
}


func TestMigrateLegacyForwardingPathsAndEndpointBindings(t *testing.T) {
	f := newPathFixture(t)

	epUSDirect := domain.ManagedEndpoint{
		ID: "ep-us-direct", Name: "US 1 Direct VLESS", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "0.0.0.0", Port: 11443},
	}
	epDEEntry := domain.ManagedEndpoint{
		ID: "ep-de-entry", Name: "DE->US Entry VLESS", InstanceID: "core-de", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "0.0.0.0", Port: 28443},
	}
	epUSRelay := domain.ManagedEndpoint{
		ID: "ep-us-relay", Name: "US 1 Relay (DE)", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{
			Protocol: "shadowsocks", Host: "0.0.0.0", Port: 31443,
			Method: "2022-blake3-aes-128-gcm", Password: "AAAAAAAAAAAAAAAAAAAAAA==",
		},
	}
	f.addEndpoint(t, epUSDirect)
	f.addEndpoint(t, epDEEntry)
	f.addEndpoint(t, epUSRelay)

	var instUS, instDE domain.CoreInstance
	_ = f.s.Get("core-instances", "core-us", &instUS)
	_ = f.s.Get("core-instances", "core-de", &instDE)

	legacyDep := httpapi.ServerDeployment{
		ID:     "dep-prod-fleet",
		Name:   "Production Managed sing-box Fleet",
		Status: "draft",
		IR: domain.ServerDeploymentIR{
			SchemaVersion: "1.0",
			ID:            "dep-prod-fleet",
			Programs: []domain.ServerProgram{
				{
					Instance:      instUS,
					Listener:      epUSDirect,
					DefaultAction: domain.ActionRef{Kind: "direct"},
					Principals: []domain.ServerPrincipal{{
						SubjectID: "sub-alice-direct", AccountID: "alice", RouteID: "pub-us-direct", CredentialVersion: "v1",
						Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000111"},
						Action:     domain.ActionRef{Kind: "direct"},
					}},
				},
				{
					Instance:      instDE,
					Listener:      epDEEntry,
					DefaultAction: domain.ActionRef{Kind: "reject"},
					Connectors: []domain.ServerConnector{
						{
							ID:   "to-us-relay",
							Name: "Transit template to ep-us-relay",
							Connection: domain.Connection{
								Protocol: "shadowsocks", Host: "127.0.0.1", Port: 31443,
								Method: "2022-blake3-aes-128-gcm", Password: "AAAAAAAAAAAAAAAAAAAAAA==:AQEBAQEBAQEBAQEBAQEBAQ==",
							},
						},
						{
							ID:   "transit_11112222333344445555666677778888",
							Name: "Transit template to ep-us-relay",
							Connection: domain.Connection{
								Protocol: "shadowsocks", Host: "127.0.0.1", Port: 31443,
								Method: "2022-blake3-aes-128-gcm", Password: "AAAAAAAAAAAAAAAAAAAAAA==:AgICAgICAgICAgICAgICAg==",
							},
						},
					},
					Principals: []domain.ServerPrincipal{{
						SubjectID: "sub-alice-transit", AccountID: "alice", RouteID: "pub-de-us", CredentialVersion: "v1",
						Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000222"},
						Action:     domain.ActionRef{Kind: "forward", Ref: "transit_11112222333344445555666677778888"},
					}},
				},
				{
					Instance:      instUS,
					Listener:      epUSRelay,
					DefaultAction: domain.ActionRef{Kind: "direct"},
					Principals: []domain.ServerPrincipal{{
						SubjectID: "sub-alice-transit", AccountID: "alice", RouteID: "pub-de-us", CredentialVersion: "v1",
						Credential: domain.PrincipalCredential{Password: "AgICAgICAgICAgICAgICAg=="},
						Action:     domain.ActionRef{Kind: "direct"},
					}},
				},
			},
		},
	}
	if err := f.s.Put("server-deployments", legacyDep.ID, legacyDep); err != nil {
		t.Fatal(err)
	}
	for _, pr := range []domain.PublishedRoute{
		{
			ID: "pub-us-direct", Name: "US 1 Direct", DeploymentID: "dep-prod-fleet",
			EndpointIDs: []string{"ep-us-direct"},
			Path:        domain.RoutePath{ID: "pub-us-direct", Entry: "ep-us-direct", Exit: "ep-us-direct"},
			PublicHost:  "198.51.100.1", PublicPort: 11443,
		},
		{
			ID: "pub-de-us", Name: "DE->US 1 Transit", DeploymentID: "dep-prod-fleet",
			EndpointIDs: []string{"ep-de-entry", "ep-us-relay"},
			Path:        domain.RoutePath{ID: "pub-de-us", Entry: "ep-de-entry", Exit: "ep-us-relay", Links: []string{"link-1"}},
			PublicHost:  "127.0.0.2", PublicPort: 28443,
		},
	} {
		if err := f.s.Put("published-routes", pr.ID, pr); err != nil {
			t.Fatal(err)
		}
	}

	count, err := httpapi.MigrateLegacyForwardingPaths(f.s)
	if err != nil || count != 2 {
		t.Fatalf("expected 2 migrated paths, got count=%d err=%v", count, err)
	}
	// Second run must be a no-op.
	if count2, err2 := httpapi.MigrateLegacyForwardingPaths(f.s); err2 != nil || count2 != 0 {
		t.Fatalf("expected idempotent 0 on second run, got count=%d err=%v", count2, err2)
	}

	// GET /api/managed-endpoints must expose boundRoute derived strictly from forwarding-paths.
	epReq, _ := http.NewRequest("GET", f.srv.URL+"/api/managed-endpoints", nil)
	epReq.Header.Set("Authorization", "Bearer admin-token")
	epResp, err := f.client.Do(epReq)
	if err != nil {
		t.Fatal(err)
	}
	defer epResp.Body.Close()
	if epResp.StatusCode != 200 {
		t.Fatalf("expected 200 listing managed-endpoints, got %d", epResp.StatusCode)
	}
	var epList []any
	if err := json.NewDecoder(epResp.Body).Decode(&epList); err != nil {
		t.Fatal(err)
	}
	boundByID := map[string]map[string]any{}
	for _, raw := range epList {
		m, _ := raw.(map[string]any)
		if br, ok := m["boundRoute"].(map[string]any); ok {
			boundByID[m["id"].(string)] = br
		}
	}
	if boundByID["ep-us-direct"]["name"] != "US 1 Direct" || boundByID["ep-us-direct"]["exitLabel"] != "直连" {
		t.Fatalf("unexpected ep-us-direct boundRoute: %#v", boundByID["ep-us-direct"])
	}
	if boundByID["ep-de-entry"]["name"] != "DE->US 1 Transit" || boundByID["ep-de-entry"]["exitLabel"] != "中转 → US 1 Relay (DE)" {
		t.Fatalf("unexpected ep-de-entry boundRoute: %#v", boundByID["ep-de-entry"])
	}
	if boundByID["ep-us-relay"]["name"] != "DE->US 1 Transit" || boundByID["ep-us-relay"]["exitLabel"] != "直连" {
		t.Fatalf("unexpected ep-us-relay boundRoute: %#v", boundByID["ep-us-relay"])
	}

	// Instance state on core-de must display clean Chinese transit materialization.
	deState := f.call(t, "GET", "agent/instances/core-de/state", nil, 200)
	matListeners, _ := deState["materializedListeners"].([]any)
	if len(matListeners) != 1 {
		t.Fatalf("expected 1 materialized listener on core-de, got %#v", matListeners)
	}
	ml0, _ := matListeners[0].(map[string]any)
	if ml0["defaultActionLabel"] != "自动中转 → US 1 Relay (DE)" {
		t.Fatalf("expected transit action label, got %#v", ml0)
	}
	matOutbounds, _ := deState["materializedOutbounds"].([]any)
	if len(matOutbounds) != 1 {
		t.Fatalf("expected 1 logical materialized outbound on core-de, got %#v", matOutbounds)
	}
	mo0, _ := matOutbounds[0].(map[string]any)
	if mo0["kind"] != "transit" || mo0["name"] != "中转 → US 1 Relay (DE)" {
		t.Fatalf("expected transit outbound view, got %#v", mo0)
	}

	// Saving an edit to the migrated 2-hop path with preserveExistingSecrets must
	// preserve both principals and the SS2022 transit connectors.
	dePathView := f.call(t, "GET", "forwarding-paths/pub-de-us", nil, 200)
	revToken, _ := dePathView["revisionToken"].(string)
	f.callWithHeader(t, "PUT", "forwarding-paths/pub-de-us", revToken, map[string]any{
		"id": "pub-de-us", "name": "DE->US 1 Transit Renamed", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.2", "publicPort": 28443,
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": "ep-de-entry"},
			{"kind": "managed", "endpointId": "ep-us-relay", "defaultAction": map[string]any{"kind": "direct"}},
		},
		"preserveExistingSecrets": true,
	}, 200)
	prevDE := f.call(t, "GET", "instance-deployments/core-de/preview", nil, 200)
	if prevDE["status"] == "error" {
		t.Fatalf("expected clean compile after editing migrated 2-hop path, got diagnostics: %v", prevDE["diagnostics"])
	}
}

func TestForwardingPathSharedPrincipalsListenerEndToEnd(t *testing.T) {
	f := newPathFixture(t)

	// Add an Xray core on host-de as well to prove principal-scoped rule isolation on both Sing-Box and Xray.
	xrayCore := domain.CoreInstance{
		ID: "core-de-xray", Name: "DE FRA 1 Xray", HostID: "host-de",
		AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion,
	}
	if err := f.s.Put("core-instances", xrayCore.ID, xrayCore); err != nil {
		t.Fatal(err)
	}
	f.call(t, "POST", "agent/enrollments", map[string]any{
		"nodeId": "host-de", "instanceId": xrayCore.ID, "expiresAt": time.Now().UTC().Add(24 * time.Hour),
	}, 201)

	// Global external outbound targets.
	for _, n := range []domain.Node{
		{ID: "node-de-media", Name: "DE Media SOCKS5", Protocol: "socks", Host: "198.51.100.81", Port: 1080},
		{ID: "node-us-res", Name: "US Residential SOCKS5", Protocol: "socks", Host: "198.51.100.82", Port: 1080},
	} {
		if err := f.s.Put("nodes", n.ID, n); err != nil {
			t.Fatal(err)
		}
	}

	// Shared entry listener on core-de (Sing-Box), shared relay listener on core-us (Sing-Box),
	// and shared entry listener on core-de-xray (Xray).
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-de-shared", Name: "DE Shared VLESS", InstanceID: "core-de", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.2", Port: 14443},
	})
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-us-shared", Name: "US Shared Relay", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 24443},
	})
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-xray-shared", Name: "DE Xray Shared VLESS", InstanceID: "core-de-xray", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.2", Port: 15443},
	})

	// Three enabled routes sharing ep-de-shared (two of them also sharing ep-us-shared with distinct exits and identical rule IDs!).
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-de-direct", "name": "DE Direct + Media Split", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.2", "publicPort": 14443,
		"hops": []map[string]any{{
			"kind": "managed", "endpointId": "ep-de-shared",
			"defaultAction": map[string]any{"kind": "direct"},
			"rules": []map[string]any{{
				"id":     "rule-1",
				"match":  map[string]any{"op": "domain-suffix", "value": "netflix.com"},
				"action": map[string]any{"kind": "forward", "ref": "node-de-media"},
			}},
		}},
	}, 200)
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-de-us-direct", "name": "DE->US Direct", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.2", "publicPort": 14443,
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": "ep-de-shared"},
			{"kind": "managed", "endpointId": "ep-us-shared", "defaultAction": map[string]any{"kind": "direct"}},
		},
	}, 200)
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-de-us-res", "name": "DE->US Residential", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.2", "publicPort": 14443,
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": "ep-de-shared"},
			{
				"kind": "managed", "endpointId": "ep-us-shared",
				"defaultAction": map[string]any{"kind": "forward", "ref": "node-us-res"},
				"rules": []map[string]any{{
					"id":     "rule-1",
					"match":  map[string]any{"op": "domain-suffix", "value": "bypass.example"},
					"action": map[string]any{"kind": "direct"},
				}},
			},
		},
	}, 200)

	// Two enabled routes sharing ep-xray-shared on Managed Xray.
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-xray-direct", "name": "Xray Direct", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.2", "publicPort": 15443,
		"hops": []map[string]any{{
			"kind": "managed", "endpointId": "ep-xray-shared",
			"defaultAction": map[string]any{"kind": "direct"},
			"rules": []map[string]any{{
				"id":     "rule-1",
				"match":  map[string]any{"op": "domain-suffix", "value": "streaming.example"},
				"action": map[string]any{"kind": "forward", "ref": "node-de-media"},
			}},
		}},
	}, 200)
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-xray-res", "name": "Xray Residential", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.2", "publicPort": 15443,
		"hops": []map[string]any{{
			"kind": "managed", "endpointId": "ep-xray-shared",
			"defaultAction": map[string]any{"kind": "forward", "ref": "node-us-res"},
		}},
	}, 200)

	f.allowAliceRoutes(t, "path-de-direct", "path-de-us-direct", "path-de-us-res", "path-xray-direct", "path-xray-res")

	const explicitUUID = "11111111-2222-4333-8444-555555555555"
	eDeDirect := f.call(t, "POST", "forwarding-paths/path-de-direct/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1",
		"credential": map[string]any{"uuid": explicitUUID},
	}, 201)
	// Reusing the exact same UUID on a different path sharing ep-de-shared must fail with 409.
	f.call(t, "POST", "forwarding-paths/path-de-us-direct/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1-dup",
		"credential": map[string]any{"uuid": explicitUUID},
	}, 409)

	eDeUsDirect := f.call(t, "POST", "forwarding-paths/path-de-us-direct/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1",
	}, 201)
	eDeUsRes := f.call(t, "POST", "forwarding-paths/path-de-us-res/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1",
	}, 201)
	eXrayDirect := f.call(t, "POST", "forwarding-paths/path-xray-direct/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1",
	}, 201)
	eXrayRes := f.call(t, "POST", "forwarding-paths/path-xray-res/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1",
	}, 201)

	prevDE := f.call(t, "GET", "instance-deployments/core-de/preview", nil, 200)
	prevUS := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	prevXray := f.call(t, "GET", "instance-deployments/core-de-xray/preview", nil, 200)
	for name, p := range map[string]map[string]any{"core-de": prevDE, "core-us": prevUS, "core-de-xray": prevXray} {
		if p["status"] == "error" {
			t.Fatalf("%s compile failed: %v", name, p["diagnostics"])
		}
		if int(p["listenerCount"].(float64)) != 1 {
			t.Fatalf("%s expected 1 merged physical listener, got %v", name, p["listenerCount"])
		}
	}

	// Deploy all three cores and mark observed conformant.
	deploy := f.call(t, "POST", "instance-deployments/deploy", map[string]any{
		"operationId":   "op-shared-listeners",
		"leaseSeconds":  600,
		"accessAllowed": true,
		"quotaCertain":  true,
		"expectedFingerprints": map[string]string{
			"core-de":      prevDE["fingerprint"].(string),
			"core-us":      prevUS["fingerprint"].(string),
			"core-de-xray": prevXray["fingerprint"].(string),
		},
	}, 200)
	if deploy["status"] != "publication-accepted" {
		t.Fatalf("deploy failed: %+v", deploy)
	}
	f.observeCurrentDesired(t, "core-de")
	f.observeCurrentDesired(t, "core-us")
	f.observeCurrentDesired(t, "core-de-xray")

	// Verify rendered Sing-Box config on core-de: 1 inbound with 3 users, auth_user-scoped netflix.com rule, reject fallback.
	var desDE controlprotocol.Desired
	if err := f.s.Get("agent-desired", "core-de", &desDE); err != nil {
		t.Fatal(err)
	}
	var cfgDE map[string]any
	for _, a := range desDE.Artifacts {
		if a.Path == "config.json" {
			if err := json.Unmarshal([]byte(a.Content), &cfgDE); err != nil {
				t.Fatal(err)
			}
		}
	}
	inboundsDE, _ := cfgDE["inbounds"].([]any)
	if len(inboundsDE) != 1 {
		t.Fatalf("expected 1 physical inbound on core-de, got %d", len(inboundsDE))
	}
	usersDE, _ := inboundsDE[0].(map[string]any)["users"].([]any)
	if len(usersDE) != 3 {
		t.Fatalf("expected 3 merged users on ep-de-shared, got %d", len(usersDE))
	}
	rawCfgDE, _ := json.Marshal(cfgDE["route"])
	if !bytes.Contains(rawCfgDE, []byte(eDeDirect["subjectId"].(string))) || !bytes.Contains(rawCfgDE, []byte("netflix.com")) {
		t.Fatalf("expected principal-scoped netflix.com rule on core-de, got %s", string(rawCfgDE))
	}

	// Verify rendered Sing-Box config on core-us: 1 inbound with 2 transit users, distinct actions (rw-direct vs node-us-res).
	var desUS controlprotocol.Desired
	if err := f.s.Get("agent-desired", "core-us", &desUS); err != nil {
		t.Fatal(err)
	}
	var cfgUS map[string]any
	for _, a := range desUS.Artifacts {
		if a.Path == "config.json" {
			if err := json.Unmarshal([]byte(a.Content), &cfgUS); err != nil {
				t.Fatal(err)
			}
		}
	}
	inboundsUS, _ := cfgUS["inbounds"].([]any)
	if len(inboundsUS) != 1 {
		t.Fatalf("expected 1 physical inbound on core-us, got %d", len(inboundsUS))
	}
	usersUS, _ := inboundsUS[0].(map[string]any)["users"].([]any)
	if len(usersUS) != 2 {
		t.Fatalf("expected 2 merged transit users on ep-us-shared, got %d", len(usersUS))
	}
	rawCfgUS, _ := json.Marshal(cfgUS["route"])
	if !bytes.Contains(rawCfgUS, []byte("node-us-res")) || !bytes.Contains(rawCfgUS, []byte("bypass.example")) {
		t.Fatalf("expected node-us-res and principal-scoped bypass.example rule on core-us, got %s", string(rawCfgUS))
	}

	// Verify rendered Xray config on core-de-xray: 1 inbound with 2 clients, user-scoped streaming.example rule, rw-reject fallback.
	var desXray controlprotocol.Desired
	if err := f.s.Get("agent-desired", "core-de-xray", &desXray); err != nil {
		t.Fatal(err)
	}
	var cfgXray map[string]any
	for _, a := range desXray.Artifacts {
		if a.Path == "config.json" {
			if err := json.Unmarshal([]byte(a.Content), &cfgXray); err != nil {
				t.Fatal(err)
			}
		}
	}
	inboundsXray, _ := cfgXray["inbounds"].([]any)
	if len(inboundsXray) != 1 {
		t.Fatalf("expected 1 physical inbound on core-de-xray, got %d", len(inboundsXray))
	}
	clientsXray, _ := inboundsXray[0].(map[string]any)["settings"].(map[string]any)["clients"].([]any)
	if len(clientsXray) != 2 {
		t.Fatalf("expected 2 merged clients on ep-xray-shared, got %d", len(clientsXray))
	}
	rawRoutingXray, _ := json.Marshal(cfgXray["routing"])
	if !bytes.Contains(rawRoutingXray, []byte("streaming.example")) || !bytes.Contains(rawRoutingXray, []byte(eXrayDirect["subjectId"].(string))) {
		t.Fatalf("expected user-scoped streaming.example rule in Xray routing, got %s", string(rawRoutingXray))
	}

	// Every single route sharing the listeners must deliver/reveal its own independent user entry credential cleanly!
	seenUUIDs := map[string]bool{}
	for _, ent := range []map[string]any{eDeDirect, eDeUsDirect, eDeUsRes, eXrayDirect, eXrayRes} {
		rev := f.call(t, "GET", fmt.Sprintf("users/alice/entries/%s/reveal", ent["entryId"]), nil, 200)
		conn, _ := rev["connection"].(map[string]any)
		uuid, _ := conn["uuid"].(string)
		if uuid == "" || seenUUIDs[uuid] {
			t.Fatalf("expected unique non-empty UUID per route grant, got %q (rev=%#v)", uuid, rev)
		}
		seenUUIDs[uuid] = true
	}

	// GET /api/managed-endpoints must expose boundRoutes listing all 3 routes on ep-de-shared and 2 routes on ep-us-shared.
	epReq, _ := http.NewRequest("GET", f.srv.URL+"/api/managed-endpoints", nil)
	epReq.Header.Set("Authorization", "Bearer admin-token")
	epResp, err := f.client.Do(epReq)
	if err != nil {
		t.Fatal(err)
	}
	defer epResp.Body.Close()
	var epList []any
	if err := json.NewDecoder(epResp.Body).Decode(&epList); err != nil {
		t.Fatal(err)
	}
	boundCountByID := map[string]int{}
	for _, raw := range epList {
		m, _ := raw.(map[string]any)
		if list, ok := m["boundRoutes"].([]any); ok {
			boundCountByID[m["id"].(string)] = len(list)
		}
	}
	if boundCountByID["ep-de-shared"] != 3 || boundCountByID["ep-us-shared"] != 2 || boundCountByID["ep-xray-shared"] != 2 {
		t.Fatalf("unexpected boundRoutes counts: %#v", boundCountByID)
	}

	// GET /api/agent/instances/core-de/state must expose 3 materializedListeners rows (one per sharing route).
	deState := f.call(t, "GET", "agent/instances/core-de/state", nil, 200)
	matListeners, _ := deState["materializedListeners"].([]any)
	if len(matListeners) != 3 {
		t.Fatalf("expected 3 per-route materialized listener views on core-de, got %d: %#v", len(matListeners), matListeners)
	}
}

func TestForwardingPathTwoTupleHopIngressesAndMigration(t *testing.T) {
	f := newPathFixture(t)

	// Give host-us and host-de realistic public server addresses so loopback listener
	// suppression and default server-following ingresses are exercised realistically.
	_ = f.s.Put("hosts", "host-us", domain.Host{ID: "host-us", Name: "US 1", Address: "198.51.100.10"})
	_ = f.s.Put("hosts", "host-de", domain.Host{ID: "host-de", Name: "DE FRA 1", Address: "203.0.113.20"})

	// 1) Shared entry listener on core-de using default server-following ingress (203.0.113.20:28443).
	serverTLS, _ := publishedSyntheticTLS(t)
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID:             "ep-de-entry",
		Name:           "DE Shared Entry",
		InstanceID:     "core-de",
		Authentication: "principals",
		Connection: domain.Connection{
			Protocol: "trojan",
			Host:     "0.0.0.0",
			Port:     28443,
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "tls-entry.example"},
		},
	})

	// 2) Origin WS listener on core-us bound to 127.0.0.1:18080 (plain WS behind reverse proxy / CDN)
	// exposing TWO distinct CDN ingresses with EdgeTLS + SNI + TransportHost overrides.
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID:             "ep-us-ws-origin",
		Name:           "US WS Origin",
		InstanceID:     "core-us",
		Authentication: "principals",
		Connection: domain.Connection{
			Protocol: "vless",
			Host:     "127.0.0.1",
			Port:     18080,
			Transport: &domain.TransportOptions{
				Type: "ws",
				Path: "/ws",
			},
		},
		Ingresses: []domain.EndpointIngress{
			{
				ID:            "cf-cdn-a",
				Name:          "Cloudflare Edge A",
				Host:          "cdn-a.example.com",
				Port:          443,
				TLSMode:       domain.IngressTLSModeEdge,
				ServerName:    "cdn-a.example.com",
				TransportHost: "origin-a.example.com",
			},
			{
				ID:            "cf-cdn-b",
				Name:          "Cloudflare Edge B",
				Host:          "cdn-b.example.com",
				Port:          2053,
				TLSMode:       domain.IngressTLSModeEdge,
				ServerName:    "cdn-b.example.com",
				TransportHost: "origin-b.example.com",
			},
		},
	})

	// Omitting ingressId when 2 custom ingresses exist (and loopback suppresses default) must fail with 422.
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id":       "path-ambiguous",
		"name":     "Ambiguous CDN Route",
		"enabled":  true,
		"exposure": "public",
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": "ep-us-ws-origin"},
		},
	}, 422)

	// Direct route selecting Hop 0 = ("ep-us-ws-origin", "cf-cdn-a") WITHOUT manual publicHost/publicPort!
	directSaved := f.call(t, "POST", "forwarding-paths", map[string]any{
		"id":       "path-us-cdn-a",
		"name":     "US CDN A Direct",
		"enabled":  true,
		"exposure": "public",
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": "ep-us-ws-origin", "ingressId": "cf-cdn-a"},
		},
	}, 200)
	if directSaved["publicHost"] != "cdn-a.example.com" || int(directSaved["publicPort"].(float64)) != 443 {
		t.Fatalf("expected derived publicHost/publicPort from Hop 0 ingress, got %+v", directSaved)
	}

	// Two transit routes sharing ep-de-entry (Hop 0 default ingress -> 203.0.113.20:28443)
	// and dialing two DIFFERENT ingresses of ep-us-ws-origin on Hop 1!
	transitA := f.call(t, "POST", "forwarding-paths", map[string]any{
		"id":       "path-de-to-cdn-a",
		"name":     "DE -> US via CDN A",
		"enabled":  true,
		"exposure": "public",
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": "ep-de-entry", "tls": serverTLS},
			{"kind": "managed", "endpointId": "ep-us-ws-origin", "ingressId": "cf-cdn-a"},
		},
	}, 200)
	if transitA["publicHost"] != "203.0.113.20" || int(transitA["publicPort"].(float64)) != 28443 {
		t.Fatalf("expected default server-following entry address 203.0.113.20:28443, got %+v", transitA)
	}
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id":       "path-de-to-cdn-b",
		"name":     "DE -> US via CDN B",
		"enabled":  true,
		"exposure": "public",
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": "ep-de-entry", "tls": serverTLS},
			{"kind": "managed", "endpointId": "ep-us-ws-origin", "ingressId": "cf-cdn-b"},
		},
	}, 200)

	f.allowAliceRoutes(t, "path-us-cdn-a", "path-de-to-cdn-a", "path-de-to-cdn-b")
	eDirect := f.call(t, "POST", "forwarding-paths/path-us-cdn-a/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1",
	}, 201)
	eTransitA := f.call(t, "POST", "forwarding-paths/path-de-to-cdn-a/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1",
	}, 201)
	eTransitB := f.call(t, "POST", "forwarding-paths/path-de-to-cdn-b/principals", map[string]any{
		"accountId": "alice", "credentialVersion": "v1",
	}, 201)

	prevUS := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	prevDE := f.call(t, "GET", "instance-deployments/core-de/preview", nil, 200)
	if prevUS["status"] != "pending" || prevDE["status"] != "pending" {
		t.Fatalf("expected clean pending previews, got US=%+v DE=%+v", prevUS, prevDE)
	}

	deArtifactsRaw, _ := json.Marshal(prevDE["artifacts"])
	for _, needle := range []string{"cdn-a.example.com", "hop_ep-us-ws-origin__cf-cdn-a", "cdn-b.example.com", "hop_ep-us-ws-origin__cf-cdn-b"} {
		if !bytes.Contains(deArtifactsRaw, []byte(needle)) {
			t.Fatalf("expected %q in compiled core-de transit outbounds, got: %s", needle, string(deArtifactsRaw))
		}
	}

	// Deploy and observe both cores -> verify revealed direct CDN client entry has EdgeTLS + SNI + WS Host,
	// and unredacted desired config on core-de carries both WS Host headers!
	deploy := f.call(t, "POST", "instance-deployments/deploy", map[string]any{
		"operationId":   "op-2tuple-1",
		"leaseSeconds":  300,
		"accessAllowed": true,
		"quotaCertain":  true,
		"expectedFingerprints": map[string]string{
			"core-us": prevUS["fingerprint"].(string),
			"core-de": prevDE["fingerprint"].(string),
		},
	}, 200)
	if deploy["status"] != "publication-accepted" {
		t.Fatalf("deploy rejected: %+v", deploy)
	}
	var desiredDE controlprotocol.Desired
	if err := f.s.Get("agent-desired", "core-de", &desiredDE); err != nil {
		t.Fatal(err)
	}
	desiredDERaw, _ := json.Marshal(desiredDE.Artifacts)
	for _, needle := range []string{"origin-a.example.com", "origin-b.example.com"} {
		if !bytes.Contains(desiredDERaw, []byte(needle)) {
			t.Fatalf("expected unredacted WS Host %q in desired core-de config, got: %s", needle, string(desiredDERaw))
		}
	}
	f.observeCurrentDesired(t, "core-us")
	f.observeCurrentDesired(t, "core-de")

	revDirect := f.call(t, "GET", fmt.Sprintf("users/alice/entries/%s/reveal", eDirect["entryId"]), nil, 200)
	directConn, _ := revDirect["connection"].(map[string]any)
	directTLS, _ := directConn["tls"].(map[string]any)
	directTr, _ := directConn["transport"].(map[string]any)
	if directConn["host"] != "cdn-a.example.com" || int(directConn["port"].(float64)) != 443 ||
		directTLS["enabled"] != true || directTLS["serverName"] != "cdn-a.example.com" ||
		directTr["host"] != "origin-a.example.com" {
		t.Fatalf("unexpected revealed EdgeTLS client entry connection: %#v", directConn)
	}
	f.call(t, "GET", fmt.Sprintf("users/alice/entries/%s/reveal", eTransitA["entryId"]), nil, 200)
	f.call(t, "GET", fmt.Sprintf("users/alice/entries/%s/reveal", eTransitB["entryId"]), nil, 200)

	// Switch Hop 1 of path-de-to-cdn-a from cf-cdn-a to cf-cdn-b WITHOUT rotating Alice's credentials!
	curTransitA := f.call(t, "GET", "forwarding-paths/path-de-to-cdn-a", nil, 200)
	f.callWithHeader(t, "PUT", "forwarding-paths/path-de-to-cdn-a", curTransitA["revisionToken"].(string), map[string]any{
		"id":       "path-de-to-cdn-a",
		"name":     "DE -> US via CDN B Switched",
		"enabled":  true,
		"exposure": "public",
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": "ep-de-entry"},
			{"kind": "managed", "endpointId": "ep-us-ws-origin", "ingressId": "cf-cdn-b"},
		},
		"preserveExistingSecrets": true,
	}, 200)
	prevDEAfterSwitch := f.call(t, "GET", "instance-deployments/core-de/preview", nil, 200)
	deAfterRaw, _ := json.Marshal(prevDEAfterSwitch["artifacts"])
	if bytes.Contains(deAfterRaw, []byte("cdn-a.example.com")) {
		t.Fatalf("expected transit connectors for path-de-to-cdn-a to re-project away from cdn-a.example.com, got: %s", string(deAfterRaw))
	}

	// Verify startup MigrateForwardingPathIngresses promotes legacy custom PublicHost into an EndpointIngress.
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID:             "ep-us-legacy-ws",
		Name:           "US Legacy WS",
		InstanceID:     "core-us",
		Authentication: "principals",
		Connection: domain.Connection{
			Protocol: "vless",
			Host:     "0.0.0.0",
			Port:     18443,
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "p-us-cf.isning.moe"},
		},
	})
	legacyPath := domain.ForwardingPath{
		ID:         "pub-us-legacy-ws",
		Name:       "US Legacy WS Route",
		Enabled:    true,
		Exposure:   domain.ForwardingPathExposurePublic,
		PublicHost: "p-us-cf.isning.moe",
		PublicPort: 18443,
		Hops:       []domain.ForwardingPathHop{{Kind: domain.PublishedHopManaged, EndpointID: "ep-us-legacy-ws"}},
	}
	if err := f.s.Put("forwarding-paths", legacyPath.ID, legacyPath); err != nil {
		t.Fatal(err)
	}
	migratedCount, err := httpapi.MigrateForwardingPathIngresses(f.s)
	if err != nil || migratedCount != 1 {
		t.Fatalf("expected 1 legacy path migrated to custom ingress, got count=%d err=%v", migratedCount, err)
	}
	if count2, err2 := httpapi.MigrateForwardingPathIngresses(f.s); err2 != nil || count2 != 0 {
		t.Fatalf("expected idempotent 0 on second MigrateForwardingPathIngresses run, got count=%d err=%v", count2, err2)
	}
	var migratedEP domain.ManagedEndpoint
	if err := f.s.Get("managed-endpoints", "ep-us-legacy-ws", &migratedEP); err != nil {
		t.Fatal(err)
	}
	if len(migratedEP.Ingresses) != 1 || migratedEP.Ingresses[0].Host != "p-us-cf.isning.moe" || migratedEP.Ingresses[0].Port != 0 {
		t.Fatalf("unexpected migrated endpoint ingresses: %+v", migratedEP.Ingresses)
	}
	var migratedFP domain.ForwardingPath
	if err := f.s.Get("forwarding-paths", "pub-us-legacy-ws", &migratedFP); err != nil {
		t.Fatal(err)
	}
	if migratedFP.Hops[0].IngressID != migratedEP.Ingresses[0].ID {
		t.Fatalf("expected migrated path Hop 0 bound to %q, got %q", migratedEP.Ingresses[0].ID, migratedFP.Hops[0].IngressID)
	}
	_ = f.s.Remove("forwarding-paths", "pub-us-legacy-ws")

	// Verify editing an endpoint ingress port/host + route display name and
	// redeploying the instance atomically synchronizes existing user PublicEntryGrants.
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID:             "ep-us-ws-origin",
		Name:           "US WS OriginBehindCDN",
		InstanceID:     "core-us",
		Authentication: "principals",
		Connection: domain.Connection{
			Protocol:  "vless",
			Host:      "127.0.0.1",
			Port:      18080,
			Transport: &domain.TransportOptions{Type: "ws", Path: "/ws"},
		},
		Ingresses: []domain.EndpointIngress{
			{ID: "cf-cdn-a", Name: "CF CDN A", Host: "cdn-a.example.com", Port: 8443, TLSMode: domain.IngressTLSModeEdge, ServerName: "cdn-a.example.com", TransportHost: "origin-a-v2.example.com"},
			{ID: "cf-cdn-b", Name: "EO CDN B", Host: "cdn-b.example.com", Port: 443, TLSMode: domain.IngressTLSModeEdge, ServerName: "cdn-b.example.com", TransportHost: "origin-b.example.com"},
		},
	})
	prevUS443 := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	if prevUS443["status"] == "error" {
		t.Fatalf("core-us preview failed: %+v", prevUS443)
	}
	dep443 := f.call(t, "POST", "instance-deployments/deploy", map[string]any{
		"operationId":   "op-deploy-us-443-sync",
		"leaseSeconds":  300,
		"accessAllowed": true,
		"quotaCertain":  true,
		"expectedFingerprints": map[string]string{
			"core-us": prevUS443["fingerprint"].(string),
		},
	}, 200)
	if dep443["status"] != "publication-accepted" {
		t.Fatalf("deploy rejected: %+v", dep443)
	}
	f.observeCurrentDesired(t, "core-us")
	revDirectAfter := f.call(t, "GET", fmt.Sprintf("users/alice/entries/%s/reveal", eDirect["entryId"]), nil, 200)
	syncedConn, _ := revDirectAfter["connection"].(map[string]any)
	syncedTLS, _ := syncedConn["tls"].(map[string]any)
	syncedTr, _ := syncedConn["transport"].(map[string]any)
	if int(syncedConn["port"].(float64)) != 8443 || syncedTr["host"] != "origin-a-v2.example.com" || syncedTLS["enabled"] != true || syncedTLS["serverName"] != "cdn-a.example.com" {
		t.Fatalf("expected deployed instance to synchronize grant connection onto :8443 + origin-a-v2 + edge TLS, got: %+v", syncedConn)
	}
}

// TestForwardingPathLifecycleInvariants verifies the forward state-machine contracts
// of ForwardingPath-backed InstanceDeployments:
//  1. Continuous PolicyLease renewal against the applied PublishedManifest must
//     survive unapplied draft endpoint/path mutations and individual inactive
//     accounts on shared multi-tenant instances, and recover on !live (crash/reboot).
//  2. Standard platform-entry Output creation succeeds on ForwardingPath routes
//     without requiring PrincipalDelegation, stays on the live applied port while a
//     new deployment is pending observation, and seamlessly serves the new port/ingress
//     once ObservedConformant without 409/403 breakage (while still enforcing fresh
//     SubjectID rotation, anti-replay, and 409 republish gating on CredentialVersion changes).
//  3. Output deletion atomically revokes bearer feed tokens and allows clean Profile removal.
func TestForwardingPathLifecycleInvariants(t *testing.T) {
	f := newPathFixture(t)
	enroll := f.call(t, "POST", "agent/enrollments", map[string]any{
		"nodeId":     "host-us",
		"instanceId": "core-us",
		"expiresAt":  time.Now().UTC().Add(24 * time.Hour),
	}, 201)
	agentToken, _ := enroll["token"].(string)

	userA := inviteClient(t, f.s, f.srv, "cutover-a")
	userB := inviteClient(t, f.s, f.srv, "cutover-b")
	routeIDs := []string{"pub-us-main"}

	serverTLS, _ := publishedSyntheticTLS(t)
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID:             "ep-us-main",
		Name:           "US Main Trojan",
		InstanceID:     "core-us",
		Authentication: "principals",
		Connection: domain.Connection{
			Protocol: "trojan",
			Host:     "198.51.100.10",
			Port:     14443,
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "tls-entry.example"},
		},
	})
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id":       "pub-us-main",
		"name":     "US Main",
		"enabled":  true,
		"exposure": "public",
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": "ep-us-main", "ingressId": "default", "tls": serverTLS},
		},
	}, 200)
	for _, uid := range []string{userA.id, userB.id} {
		if err := f.s.PutEntitlement(service.Entitlement{
			UserID:           uid,
			StartsAt:         time.Now().Add(-time.Hour),
			RouteIDsOverride: &routeIDs,
			Cycle:            service.CyclePolicy{Mode: "none"},
		}); err != nil {
			t.Fatal(err)
		}
	}

	entryA := f.call(t, "POST", "forwarding-paths/pub-us-main/principals", map[string]any{
		"accountId":         userA.id,
		"credentialVersion": "v1",
	}, 201)
	entryAID := entryA["entryId"].(string)
	subjectV1 := entryA["subjectId"].(string)
	f.call(t, "POST", "forwarding-paths/pub-us-main/principals", map[string]any{
		"accountId":         userB.id,
		"credentialVersion": "v1",
	}, 201)

	prev1 := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	dep1 := f.call(t, "POST", "instance-deployments/deploy", map[string]any{
		"operationId":          "op-invariant-v1",
		"leaseSeconds":         120,
		"accessAllowed":        true,
		"quotaCertain":         true,
		"expectedFingerprints": map[string]string{"core-us": prev1["fingerprint"].(string)},
	}, 200)
	if dep1["status"] != "publication-accepted" {
		t.Fatalf("initial deploy rejected: %+v", dep1)
	}
	f.observeCurrentDesired(t, "core-us")

	// User A creates and publishes an ordinary Output backed by ForwardingPath entry.
	prof := httpapi.Profile{
		ID:               "prof-us",
		Name:             "US Subscription",
		PlatformEntryIDs: []string{entryAID},
		Target:           render.Target{AdapterID: "mihomo", Version: render.MihomoVersion},
		Mode:             render.NodesOnly,
		IR:               domain.ClientProfileIR{ID: "prof-us", Name: "US Subscription", DefaultAction: domain.ActionRef{Kind: "direct"}},
	}
	if code, _, raw := req(t, userA.c, "POST", f.srv.URL+"/api/me/profiles", userA.csrf, prof); code != 200 {
		t.Fatalf("save profile failed: %d %s", code, raw)
	}
	code, outCreated, raw := req(t, userA.c, "POST", f.srv.URL+"/api/me/outputs", userA.csrf, map[string]any{
		"id":        "out-us",
		"name":      "US Nodes",
		"profileId": prof.ID,
		"target":    prof.Target,
		"mode":      prof.Mode,
	})
	if code != 201 {
		t.Fatalf("expected standard ForwardingPath output creation 201, got %d: %s", code, raw)
	}
	feedPath, _ := outCreated["feedPath"].(string)
	if code, _, raw = req(t, http.DefaultClient, "GET", f.srv.URL+feedPath, "", nil); code != 200 || !strings.Contains(raw, "14443") {
		t.Fatalf("expected initial feed 200 on port 14443, got %d: %s", code, raw)
	}

	// Invariant 1a: Mutating an unapplied draft endpoint port to 443 must NOT break
	// continuous heartbeat renewal for applied v1 while all applied principals remain active.
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID:             "ep-us-main",
		Name:           "US Main Trojan 443",
		InstanceID:     "core-us",
		Authentication: "principals",
		Connection: domain.Connection{
			Protocol: "trojan",
			Host:     "198.51.100.10",
			Port:     443,
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "tls-entry.example"},
		},
	})

	var desiredBeforeHB controlprotocol.Desired
	if err := f.s.Get("agent-desired", "core-us", &desiredBeforeHB); err != nil {
		t.Fatal(err)
	}
	// Wind applied lease inside renewal window (< 60s remaining) to force renewal.
	desiredBeforeHB.Lease.IssuedAt = time.Now().UTC().Add(-110 * time.Second)
	nearExpiry := desiredBeforeHB.Lease.IssuedAt.Add(120 * time.Second)
	desiredBeforeHB.Lease.ExpiresAt = nearExpiry
	if err := f.s.Put("agent-desired", "core-us", desiredBeforeHB); err != nil {
		t.Fatal(err)
	}
	var intentMap map[string]any
	if err := f.s.Get("agent-service-intents", "core-us", &intentMap); err != nil {
		t.Fatal(err)
	}
	intentMap["lease"] = desiredBeforeHB.Lease
	if err := f.s.Put("agent-service-intents", "core-us", intentMap); err != nil {
		t.Fatal(err)
	}

	sendHB := func(live bool, issuedAt time.Time, obs controlprotocol.Observation) (int, controlprotocol.ServiceHeartbeatResult) {
		t.Helper()
		var curDesired controlprotocol.Desired
		if err := f.s.Get("agent-desired", "core-us", &curDesired); err != nil {
			t.Fatal(err)
		}
		var intentThrottle map[string]any
		if f.s.Get("agent-service-intents", "core-us", &intentThrottle) == nil {
			intentThrottle["validationNotBefore"] = time.Now().Add(-time.Second).UTC()
			_ = f.s.Put("agent-service-intents", "core-us", intentThrottle)
		}
		hb := controlprotocol.ServiceHeartbeat{
			Desired:        curDesired.Identity(),
			Observed:       obs,
			PolicyIssuedAt: issuedAt,
			ServiceActive:  live,
		}
		b, _ := json.Marshal(hb)
		r, _ := http.NewRequest("POST", f.srv.URL+"/api/agent/instances/core-us/service-heartbeat", bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+agentToken)
		r.Header.Set("X-RouteWeaver-Node", curDesired.NodeID)
		r.Header.Set("X-RouteWeaver-Enrollment", curDesired.EnrollmentEpoch)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		var res controlprotocol.ServiceHeartbeatResult
		if resp.StatusCode == 200 {
			if err := json.Unmarshal(body, &res); err != nil {
				t.Fatal(err)
			}
		} else if resp.StatusCode != 204 && resp.StatusCode != 409 {
			t.Fatalf("service-heartbeat HTTP %d: %s", resp.StatusCode, string(body))
		}
		return resp.StatusCode, res
	}

	hbCode, hbRes := sendHB(true, desiredBeforeHB.Lease.IssuedAt, controlprotocol.Observation{
		Identity:   desiredBeforeHB.Identity(),
		Known:      true,
		Quiescent:  true,
		ObservedAt: time.Now().UTC(),
	})
	if hbCode != 200 || hbRes.PolicyRefresh == nil || !hbRes.PolicyRefresh.Lease.ExpiresAt.After(nearExpiry.Add(30*time.Second)) {
		t.Fatalf("expected PolicyLease renewal despite unapplied draft edit, got HTTP %d: %+v", hbCode, hbRes)
	}
	// Agent acknowledges the new lease -> PublishedManifest.PolicyExpiresAt advances!
	ackCode, _ := sendHB(true, hbRes.PolicyRefresh.Lease.IssuedAt, controlprotocol.Observation{
		Identity:   desiredBeforeHB.Identity(),
		Known:      true,
		Quiescent:  true,
		ObservedAt: time.Now().UTC(),
	})
	if ackCode != 204 {
		t.Fatalf("expected 204 lease refresh ack, got %d", ackCode)
	}

	// Simulate runtime crash (!live): ServiceActive=true on agent driver, Observed.Identity={} (Generation 0).
	_, _ = sendHB(true, hbRes.PolicyRefresh.Lease.IssuedAt, controlprotocol.Observation{
		Identity:   controlprotocol.Identity{},
		Known:      true,
		Quiescent:  true,
		ObservedAt: time.Now().UTC(),
	})
	var afterCrashIntent map[string]any
	if err := f.s.Get("agent-service-intents", "core-us", &afterCrashIntent); err != nil || afterCrashIntent["status"] != "recovery_backoff" {
		t.Fatalf("expected recovery_backoff on initial !live heartbeat, got: %+v", afterCrashIntent)
	}

	// Invariant 1b (P0 security fence): Pausing userB must block heartbeat renewal
	// and transition agent-service-intents to review_required with PolicyRefresh == nil.
	if err := f.s.PutEntitlement(service.Entitlement{
		UserID:           userB.id,
		StartsAt:         time.Now().Add(-time.Hour),
		Paused:           true,
		RouteIDsOverride: &routeIDs,
		Cycle:            service.CyclePolicy{Mode: "none"},
	}); err != nil {
		t.Fatal(err)
	}
	var renewIntent map[string]any
	if err := f.s.Get("agent-service-intents", "core-us", &renewIntent); err != nil {
		t.Fatal(err)
	}
	issuedAt := time.Now().UTC().Add(-100 * time.Second).Truncate(time.Second)
	delete(renewIntent, "validationNotBefore")
	leaseMap := renewIntent["lease"].(map[string]any)
	leaseMap["issuedAt"] = issuedAt.Format(time.RFC3339Nano)
	leaseMap["expiresAt"] = time.Now().UTC().Add(20 * time.Second).Truncate(time.Second).Format(time.RFC3339Nano)
	if err := f.s.Put("agent-service-intents", "core-us", renewIntent); err != nil {
		t.Fatal(err)
	}
	pauseCode, pauseRes := sendHB(true, issuedAt, controlprotocol.Observation{
		Identity:   desiredBeforeHB.Identity(),
		Known:      true,
		Quiescent:  true,
		ObservedAt: time.Now().UTC(),
	})
	if pauseCode != 204 || pauseRes.PolicyRefresh != nil {
		t.Fatalf("expected 204 with nil PolicyRefresh when applied principal userB is paused, got HTTP %d: %+v", pauseCode, pauseRes)
	}
	var afterPauseIntent map[string]any
	if err := f.s.Get("agent-service-intents", "core-us", &afterPauseIntent); err != nil || afterPauseIntent["status"] != "review_required" {
		t.Fatalf("expected review_required when applied principal userB is paused, got: %+v", afterPauseIntent)
	}

	// Unpause userB and deploy the port-443 update.
	if err := f.s.PutEntitlement(service.Entitlement{
		UserID:           userB.id,
		StartsAt:         time.Now().Add(-time.Hour),
		Paused:           false,
		RouteIDsOverride: &routeIDs,
		Cycle:            service.CyclePolicy{Mode: "none"},
	}); err != nil {
		t.Fatal(err)
	}
	prev443 := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	dep443 := f.call(t, "POST", "instance-deployments/deploy", map[string]any{
		"operationId":          "op-invariant-443",
		"leaseSeconds":         300,
		"accessAllowed":        true,
		"quotaCertain":         true,
		"expectedFingerprints": map[string]string{"core-us": prev443["fingerprint"].(string)},
	}, 200)
	if dep443["status"] != "publication-accepted" {
		t.Fatalf("443 deploy rejected: %+v", dep443)
	}

	// Invariant 2a: BEFORE agent observes the new 443 generation, userA's feed stays live on 14443!
	if code, _, raw = req(t, http.DefaultClient, "GET", f.srv.URL+feedPath, "", nil); code != 200 || !strings.Contains(raw, "14443") {
		t.Fatalf("expected in-flight feed to keep serving confirmed port 14443 before agent observation, got %d: %s", code, raw)
	}

	// Invariant 2b: Agent observes new 443 generation -> Output access & feed seamlessly switch to port 443 with 200 OK!
	f.observeCurrentDesired(t, "core-us")
	if code, _, raw = req(t, userA.c, "GET", f.srv.URL+"/api/me/outputs/out-us/access", "", nil); code != 200 {
		t.Fatalf("expected output access 200 after port cutover (no 409 lockout), got %d: %s", code, raw)
	}
	if code, _, raw = req(t, http.DefaultClient, "GET", f.srv.URL+feedPath, "", nil); code != 200 || !strings.Contains(raw, "443") || strings.Contains(raw, "14443") {
		t.Fatalf("expected feed to seamlessly serve port 443 after cutover, got %d: %s", code, raw)
	}

	// Invariant 2c: Explicit credential rotation (v1 -> v2) issues a fresh SubjectID, rejects v1 replay, and requires user republish (409).
	entryAv2 := f.call(t, "POST", "forwarding-paths/pub-us-main/principals", map[string]any{
		"accountId":         userA.id,
		"entryId":           entryAID,
		"credentialVersion": "v2",
	}, 201)
	if entryAv2["subjectId"].(string) == subjectV1 {
		t.Fatalf("expected fresh SubjectID on credential rotation, still got %s", subjectV1)
	}
	f.call(t, "POST", "forwarding-paths/pub-us-main/principals", map[string]any{
		"accountId":         userA.id,
		"entryId":           entryAID,
		"credentialVersion": "v1",
	}, 409)
	prevRot := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	f.call(t, "POST", "instance-deployments/deploy", map[string]any{
		"operationId":          "op-invariant-rot-v2",
		"leaseSeconds":         300,
		"accessAllowed":        true,
		"quotaCertain":         true,
		"expectedFingerprints": map[string]string{"core-us": prevRot["fingerprint"].(string)},
	}, 200)
	f.observeCurrentDesired(t, "core-us")
	code, rotConflict, raw := req(t, userA.c, "GET", f.srv.URL+"/api/me/outputs/out-us/access", "", nil)
	if code != 409 || rotConflict["code"] != "OUTPUT_REPUBLISH_REQUIRED" {
		t.Fatalf("expected 409 OUTPUT_REPUBLISH_REQUIRED after credential rotation, got %d: %s", code, raw)
	}

	// Invariant 3: DELETE /api/me/outputs/{id} removes the subscription, invalidates the bearer feed (404), and unblocks DELETE /api/me/profiles/{id}.
	if code, _, raw = req(t, userA.c, "DELETE", f.srv.URL+"/api/me/outputs/out-us", userA.csrf, nil); code != 200 {
		t.Fatalf("DELETE /api/me/outputs/out-us failed: %d %s", code, raw)
	}
	if code, _, _ = req(t, http.DefaultClient, "GET", f.srv.URL+feedPath, "", nil); code != 404 {
		t.Fatalf("expected deleted feed token to return 404, got %d", code)
	}
	if code, _, raw = req(t, userA.c, "DELETE", f.srv.URL+"/api/me/profiles/"+prof.ID, userA.csrf, nil); code != 200 {
		t.Fatalf("DELETE /api/me/profiles/%s after output deletion failed: %d %s", prof.ID, code, raw)
	}
}

func TestForwardingPathSaveNoLegacyRouteDuplicateAndExposureCleanup(t *testing.T) {
	f := newPathFixture(t)
	alice := inviteClient(t, f.s, f.srv, "fp-nolegacy-user")
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-us-vless", Name: "US VLESS", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 15443},
	})
	// Seed a historical managed-server legacy route record to ensure save/cleanup removes it.
	if err := f.s.Put("routes", "pub-clean", domain.Route{ID: "pub-clean", Name: "Old", Engine: "managed-server"}); err != nil {
		t.Fatal(err)
	}
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "pub-clean", "name": "Clean Path", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 15443,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-us-vless"}},
	}, 200)
	var legacy domain.Route
	if err := f.s.Get("routes", "pub-clean", &legacy); err != store.ErrNotFound {
		t.Fatalf("expected legacy routes/pub-clean to be absent, got err=%v route=%+v", err, legacy)
	}
	var pub domain.PublishedRoute
	if err := f.s.Get("published-routes", "pub-clean", &pub); err != nil {
		t.Fatalf("expected published-routes/pub-clean to exist, got err=%v", err)
	}
	ids := []string{"pub-clean"}
	if err := f.s.PutEntitlement(service.Entitlement{
		UserID: alice.id, StartsAt: time.Now().Add(-time.Hour),
		RouteIDsOverride: &ids, Cycle: service.CyclePolicy{Mode: "none"},
	}); err != nil {
		t.Fatal(err)
	}
	code, overview, raw := req(t, alice.c, "GET", f.srv.URL+"/api/me/overview", "", nil)
	if code != 200 {
		t.Fatalf("GET /api/me/overview failed: %d %s", code, raw)
	}
	routes, _ := overview["routes"].([]any)
	if len(routes) != 1 {
		t.Fatalf("expected exactly 1 route in /api/me/overview (no legacy duplicate), got %d: %s", len(routes), raw)
	}

	// Switching exposure to internal must remove stale published-routes/pub-clean.
	cur := f.call(t, "GET", "forwarding-paths/pub-clean", nil, 200)
	f.callWithHeader(t, "PUT", "forwarding-paths/pub-clean", cur["revisionToken"].(string), map[string]any{
		"id": "pub-clean", "name": "Clean Path Internal", "enabled": true, "exposure": "internal",
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-us-vless"}},
	}, 200)
	if err := f.s.Get("published-routes", "pub-clean", &pub); err != store.ErrNotFound {
		t.Fatalf("expected stale published-routes/pub-clean to be removed on internal exposure, got err=%v", err)
	}

	// Deleting a public path atomically removes forwarding-paths, published-routes, and legacy routes.
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "pub-del", "name": "Delete Me", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 15443,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-us-vless"}},
	}, 200)
	if err := f.s.Put("routes", "pub-del", domain.Route{ID: "pub-del", Name: "Delete Me", Engine: "managed-server"}); err != nil {
		t.Fatal(err)
	}
	f.call(t, "DELETE", "forwarding-paths/pub-del", nil, 200)
	var fp domain.ForwardingPath
	if err := f.s.Get("forwarding-paths", "pub-del", &fp); err != store.ErrNotFound {
		t.Fatalf("expected forwarding-paths/pub-del removed, got %v", err)
	}
	if err := f.s.Get("published-routes", "pub-del", &pub); err != store.ErrNotFound {
		t.Fatalf("expected published-routes/pub-del removed, got %v", err)
	}
	if err := f.s.Get("routes", "pub-del", &legacy); err != store.ErrNotFound {
		t.Fatalf("expected legacy routes/pub-del removed, got %v", err)
	}
}

func TestForwardingPathPreserveHopRulesAndCustomConnectors(t *testing.T) {
	f := newPathFixture(t)
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-hop0", Name: "Hop0", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 16443},
	})
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-hop1", Name: "Hop1", InstanceID: "core-de", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.2", Port: 16444},
	})
	initial := f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "path-preserve", "name": "Original Name", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 16443,
		"hops": []map[string]any{
			{
				"kind": "managed", "endpointId": "ep-hop0",
				"rules": []map[string]any{
					{"id": "rule-custom", "match": map[string]any{"op": "domain", "value": "example.com"}, "action": map[string]any{"kind": "direct"}},
				},
				"connectors": []map[string]any{
					{"id": "custom-socks", "name": "Custom Socks", "connection": map[string]any{"protocol": "socks", "host": "127.0.0.9", "port": 1080}},
				},
			},
			{"kind": "managed", "endpointId": "ep-hop1"},
		},
	}, 200)
	// Rename the path using preserveExistingSecrets with empty hop rules & connectors.
	f.callWithHeader(t, "PUT", "forwarding-paths/path-preserve", initial["revisionToken"].(string), map[string]any{
		"id": "path-preserve", "name": "Renamed Path", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 16443,
		"preserveExistingSecrets": true,
		"hops": []map[string]any{
			{"kind": "managed", "endpointId": "ep-hop0"},
			{"kind": "managed", "endpointId": "ep-hop1"},
		},
	}, 200)

	var saved domain.ForwardingPath
	if err := f.s.Get("forwarding-paths", "path-preserve", &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Hops[0].Rules) != 1 || saved.Hops[0].Rules[0].ID != "rule-custom" {
		t.Fatalf("expected non-final-hop rules preserved, got %+v", saved.Hops[0].Rules)
	}
	foundCustom := false
	for _, c := range saved.Hops[0].Connectors {
		if c.ID == "custom-socks" {
			foundCustom = true
		}
	}
	if !foundCustom {
		t.Fatalf("expected custom connector custom-socks preserved, got %+v", saved.Hops[0].Connectors)
	}
}

func TestForwardingPathBatchValidationMixedRejectionAndDelegationGuards(t *testing.T) {
	f := newPathFixture(t)
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-us-batch", Name: "US Batch", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 17443},
	})
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "fp-a", "name": "Path A", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 17443,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-us-batch"}},
	}, 200)
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "fp-b", "name": "Path B", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 17443,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-us-batch"}},
	}, 200)
	f.allowAliceRoutes(t, "fp-a", "fp-b")

	// 1. Invalid pathID in batch returns 400.
	f.call(t, "POST", "forwarding-paths/fp-a/principals/batch", map[string]any{
		"requestId": "req-invalid-1", "routeIds": []string{"../bad"}, "accountIds": []string{"alice"},
	}, 400)

	// 2. Duplicate pathID in routeIds is deduplicated cleanly (fp-a + fp-a + fp-b with 1 account => 2 entries).
	batchRes := f.call(t, "POST", "forwarding-paths/fp-a/principals/batch", map[string]any{
		"requestId": "req-dedup-1", "routeIds": []string{"fp-a", "fp-b"}, "accountIds": []string{"alice"},
	}, 201)
	entries, _ := batchRes["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("expected 2 deduplicated entries, got %d: %+v", len(entries), batchRes)
	}

	// 3. Mixed forwarding-path + legacy published-route batch is rejected with 422.
	f.call(t, "POST", "published-routes/fp-a/principals/batch", map[string]any{
		"requestId": "req-mixed-1", "routeIds": []string{"legacy-nonexistent"}, "accountIds": []string{"alice"},
	}, 422)

	// 4. Retarget preview on a ForwardingPath route returns 422 with EXIT_USE_FORWARDING_PATH_API.
	retRes := f.call(t, "POST", "published-routes/fp-a/retarget/preview", map[string]any{
		"replacementEndpointId": "ep-us-batch",
	}, 422)
	if retRes["code"] != "EXIT_USE_FORWARDING_PATH_API" {
		t.Fatalf("expected EXIT_USE_FORWARDING_PATH_API, got %+v", retRes)
	}

	// 5. PrincipalDelegation on instdeploy_* deployment is rejected with 422.
	f.call(t, "PUT", "server-deployments/instdeploy_core-us/principal-delegation", map[string]any{
		"enabled": false,
	}, 422)

	// 6. Batch revocation across two ForwardingPaths on the same core succeeds and returns instdeploy_core-us.
	e0 := entries[0].(map[string]any)
	e1 := entries[1].(map[string]any)
	revRes := f.call(t, "POST", "published-routes/fp-a/principals/revoke-batch", map[string]any{
		"entries": []map[string]any{
			{"accountId": "alice", "routeId": e0["routeId"], "entryId": e0["entryId"], "credentialVersion": e0["credentialVersion"]},
			{"accountId": "alice", "routeId": e1["routeId"], "entryId": e1["entryId"], "credentialVersion": e1["credentialVersion"]},
		},
	}, 200)
	depIDs, _ := revRes["deploymentIds"].([]any)
	if len(depIDs) != 1 || depIDs[0] != "instdeploy_core-us" {
		t.Fatalf("expected affected deploymentIds [instdeploy_core-us], got %+v", revRes)
	}
}

func TestForwardingPathSharedListenerConflictDiagnostics(t *testing.T) {
	f := newPathFixture(t)
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-shared-xray", Name: "Shared Listener", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 18443},
	})
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "fp-conf-1", "name": "Conflict 1", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 18443,
		"hops": []map[string]any{{
			"kind": "managed", "endpointId": "ep-shared-xray",
			"xrayFreedom": map[string]any{"domainStrategy": "UseIPv4"},
		}},
	}, 200)
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "fp-conf-2", "name": "Conflict 2", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 18443,
		"hops": []map[string]any{{
			"kind": "managed", "endpointId": "ep-shared-xray",
			"xrayFreedom": map[string]any{"domainStrategy": "UseIPv6"},
		}},
	}, 200)
	prev := f.call(t, "GET", "instance-deployments/core-us/preview", nil, 200)
	if prev["status"] != "error" {
		t.Fatalf("expected error status on conflicting shared listener XrayFreedom, got %+v", prev)
	}
	diags, _ := prev["diagnostics"].([]any)
	if len(diags) == 0 {
		t.Fatalf("expected non-empty conflict diagnostic, got %+v", prev)
	}
}

func TestMePlatformEntriesSkipsConflictingUnmanagedEntry(t *testing.T) {
	f := newPathFixture(t)
	alice := inviteClient(t, f.s, f.srv, "me-conflict-user")
	f.addEndpoint(t, domain.ManagedEndpoint{
		ID: "ep-us-conf", Name: "US Conf", InstanceID: "core-us", Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 19443},
	})
	f.call(t, "POST", "forwarding-paths", map[string]any{
		"id": "pub-conf", "name": "Managed Route", "enabled": true, "exposure": "public",
		"publicHost": "127.0.0.1", "publicPort": 19443,
		"hops": []map[string]any{{"kind": "managed", "endpointId": "ep-us-conf"}},
	}, 200)
	ids := []string{"pub-conf"}
	if err := f.s.PutEntitlement(service.Entitlement{
		UserID: alice.id, StartsAt: time.Now().Add(-time.Hour),
		RouteIDsOverride: &ids, Cycle: service.CyclePolicy{Mode: "none"},
	}); err != nil {
		t.Fatal(err)
	}
	// Seed a conflicting unmanaged grant (PublishedRouteID == "") for the same RouteID.
	badGrant := httpapi.PublicEntryGrant{
		ID: "ent-unmanaged-conflict", UserID: alice.id, Name: "Conflicting Legacy",
		RouteID: "pub-conf", CredentialVersion: "v1",
		Connection: domain.Connection{Host: "127.0.0.1", Port: 1080, Protocol: "socks"},
	}
	if err := f.s.TenantPut(alice.id, "platform-entries", badGrant.ID, badGrant); err != nil {
		t.Fatal(err)
	}
	code, _, raw := req(t, alice.c, "GET", f.srv.URL+"/api/me/platform-entries", "", nil)
	if code != 200 {
		t.Fatalf("GET /api/me/platform-entries failed: %d %s", code, raw)
	}
	var list []map[string]any
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("expected conflicting unmanaged entry to be skipped, got %+v", list)
	}
}
