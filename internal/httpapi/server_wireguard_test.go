package httpapi_test

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
)

func TestServerWireGuardDraftPreservesPeerKeysAndRedactsPreview(t *testing.T) {
	f := newFleetFixture(t)
	var draft httpapi.ServerDeployment
	if err := f.s.Get("server-deployments", f.in.DeploymentID, &draft); err != nil {
		t.Fatal(err)
	}
	program := draft.IR.Programs[0]
	program.Instance.AdapterID, program.Instance.Version = render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion
	key := func(value string) string {
		return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(value, 32)))
	}
	privateKey, publicKey, sharedKey := key("a"), key("b"), key("c")
	native, err := json.Marshal(map[string]any{
		"protocol": "wireguard", "tag": "original-outbound",
		"settings": map[string]any{
			"secretKey": privateKey, "address": []string{"10.64.0.2"}, "reserved": []int{7, 19, 240},
			"peers": []any{map[string]any{
				"publicKey": publicKey, "preSharedKey": sharedKey, "endpoint": "192.0.2.2:51820",
				"allowedIPs": []string{"10.65.0.0/24"},
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	admin := operatorClient()
	importURL := f.srv.URL + "/api/server-deployments/wireguard/import"
	input := map[string]string{"content": string(native)}
	other := inviteClient(t, f.s, f.srv, "wg-import-user")
	if code, _, _ := req(t, other.c, "POST", importURL, other.csrf, input); code != 403 {
		t.Fatalf("WireGuard admin import returned %d for a tenant", code)
	}
	code, _, imported := req(t, admin, "POST", importURL, "", input)
	var options domain.WireGuardOptions
	if code != 200 || json.Unmarshal([]byte(imported), &options) != nil || options.PrivateKey != privateKey ||
		len(options.Peers) != 1 || options.Peers[0].PreSharedKey != sharedKey {
		t.Fatalf("WireGuard import result is invalid: HTTP %d", code)
	}
	program.Connectors = []domain.ServerConnector{{ID: "office", WireGuard: &options}}
	program.Egress = nil
	program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "office"}
	draft.IR.Programs[0] = program
	f.post(t, "core-instances", program.Instance, 200)
	f.saveDeployment(t, draft)

	url := f.srv.URL + "/api/server-deployments/" + draft.ID
	code, _, summary := req(t, admin, "GET", url, "", nil)
	if code != 200 || !strings.Contains(summary, publicKey) || strings.Contains(summary, privateKey) || strings.Contains(summary, sharedKey) {
		t.Fatalf("unexpected WireGuard summary status or key visibility: %d", code)
	}

	opened := openServerDraft(t, admin, url)
	code, _, editable := req(t, admin, "GET", url+"/reveal", "", nil)
	if code != 200 || !strings.Contains(editable, privateKey) || !strings.Contains(editable, sharedKey) {
		t.Fatal("editable draft lost WireGuard keys")
	}
	review := requireServerValidation(t, admin, url, opened["revisionToken"].(string))
	artifacts := fmt.Sprint(review["artifacts"])
	if review["valid"] != true || !strings.Contains(artifacts, `"reserved": [`) || !strings.Contains(artifacts, publicKey) || strings.Contains(artifacts, privateKey) || strings.Contains(artifacts, sharedKey) {
		t.Fatal("WireGuard preview was invalid or key visibility was incorrect")
	}

	const invalidKey = "invalid-test-key"
	draft.IR.Programs[0].Connectors[0].WireGuard.Peers[0].PreSharedKey = invalidKey
	f.saveDeployment(t, draft)
	revision := openServerDraft(t, admin, url)["revisionToken"].(string)
	rejected := requireServerValidation(t, admin, url, revision)
	diagnostics := fmt.Sprint(rejected["diagnostics"])
	if rejected["valid"] != false || !strings.Contains(diagnostics, "invalid WireGuard pre-shared key") || strings.Contains(diagnostics, invalidKey) {
		t.Fatal("expected WireGuard validation to reject the supplied key without revealing it")
	}
}

func TestCopyWireGuardRebindsAllPeers(t *testing.T) {
	s, server := makeServer(t)
	admin := operatorClient()
	host := domain.Host{ID: "target-host", Name: "Target", Address: "127.0.0.1"}
	if err := s.Put("hosts", host.ID, host); err != nil {
		t.Fatal(err)
	}
	options := domain.WireGuardOptions{
		PrivateKey: base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32))),
		Addresses:  []string{"10.64.0.2/32"},
		Peers: []domain.WireGuardPeer{
			{PublicKey: base64.StdEncoding.EncodeToString([]byte(strings.Repeat("b", 32))), Endpoint: "192.0.2.2:51820", AllowedIPs: []string{"10.65.0.0/24"}},
			{PublicKey: base64.StdEncoding.EncodeToString([]byte(strings.Repeat("c", 32))), Endpoint: "192.0.2.3:51820", AllowedIPs: []string{"10.66.0.0/24"}, PersistentKeepaliveSeconds: 25},
		},
	}
	core := domain.CoreInstance{ID: "source-core", HostID: "source-host", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	first := domain.ServerProgram{
		Instance: core,
		Listener: domain.ManagedEndpoint{ID: "first-entry", Name: "First", InstanceID: core.ID, Authentication: "principals",
			Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 17000}},
		Connectors:    []domain.ServerConnector{{ID: "office", WireGuard: &options}},
		DefaultAction: domain.ActionRef{Kind: "forward", Ref: "office"},
	}
	second := first
	second.Listener.ID, second.Listener.Name, second.Listener.Connection.Port = "second-entry", "Second", 17001
	draft := httpapi.ServerDeployment{ID: "source", Name: "Source", IR: domain.ServerDeploymentIR{
		ID: "source", SchemaVersion: "1.0", TopologyRevision: "source-r1", Programs: []domain.ServerProgram{first, second},
	}}
	const kind = "server-deployments"
	if err := s.Put(kind, draft.ID, draft); err != nil {
		t.Fatal(err)
	}
	url := server.URL + "/api/" + kind + "/" + draft.ID
	revision := openServerDraft(t, admin, url)["revisionToken"].(string)
	addresses := []string{"192.0.2.20:51820", "[2001:db8::1]:51821"}
	firstUpstream, secondUpstream := map[string]any{}, map[string]any{"wireGuardEndpoints": addresses}
	payload := map[string]any{"id": "copy", "revisionToken": revision, "target": map[string]any{
		"hostId": host.ID, "listenerPorts": map[string]int{"first-entry": 18000, "second-entry": 18001},
		"upstreams": map[string]any{
			"first-entry":  map[string]any{"connectors": map[string]any{"office": firstUpstream}},
			"second-entry": map[string]any{"connectors": map[string]any{"office": secondUpstream}},
		},
	}}
	if code, _, _ := req(t, admin, "POST", url+"/copy", "", payload); code != 422 {
		t.Fatalf("copy accepted missing peer endpoints: %d", code)
	}
	firstUpstream["wireGuardEndpoints"] = addresses
	if code, _, _ := req(t, admin, "POST", url+"/copy", "", payload); code != 201 {
		t.Fatalf("copy returned %d", code)
	}
	var copied httpapi.ServerDeployment
	if err := s.Get(kind, "copy", &copied); err != nil {
		t.Fatal(err)
	}
	for _, p := range copied.IR.Programs {
		result := p.Connectors[0].WireGuard
		if result.PrivateKey != options.PrivateKey || len(result.Peers) != len(options.Peers) {
			t.Fatal("copy lost tunnel settings")
		}
		for i, peer := range result.Peers {
			if peer.Endpoint != addresses[i] || peer.PublicKey != options.Peers[i].PublicKey {
				t.Fatal("copy did not preserve peer identity while rebinding its endpoint")
			}
		}
	}
	var source httpapi.ServerDeployment
	if err := s.Get(kind, draft.ID, &source); err != nil || source.IR.Programs[0].Connectors[0].WireGuard.Peers[0].Endpoint != options.Peers[0].Endpoint {
		t.Fatal("copy modified the source")
	}
}

func TestWireGuardClientSaveDownloadAndOwnerIsolation(t *testing.T) {
	s, server := makeServer(t)
	owner := inviteClient(t, s, server, "wg-owner")
	other := inviteClient(t, s, server, "wg-other")
	key := func(value string) string {
		return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(value, 32)))
	}
	tunnel := domain.WireGuardClientOptions{
		DNS: []string{"10.64.0.53", "office.example"}, ListenPort: 51822,
		WireGuardOptions: domain.WireGuardOptions{
			PrivateKey: key("a"), Addresses: []string{"10.64.0.2/32"},
			Peers: []domain.WireGuardPeer{{PublicKey: key("b"), PreSharedKey: key("c"), Endpoint: "peer.example:51820", AllowedIPs: []string{"10.65.0.0/24"}}},
		},
	}
	root := server.URL + "/api/me/wireguard-clients"
	input := map[string]any{"id": "laptop", "name": "Laptop", "tunnel": tunnel}
	code, saved, raw := req(t, owner.c, "POST", root, owner.csrf, input)
	if code != 200 || !strings.Contains(raw, key("b")) || strings.Contains(raw, key("a")) || strings.Contains(raw, key("c")) {
		t.Fatalf("unexpected save status or summary visibility: %d", code)
	}
	idURL := root + "/laptop"
	for _, suffix := range []string{"", "/reveal", "/download"} {
		if code, _, _ := req(t, other.c, "GET", idURL+suffix, "", nil); code != 404 {
			t.Fatalf("cross-account access to %q returned %d", suffix, code)
		}
	}
	response, err := owner.c.Get(idURL + "/download")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != 200 || response.Header.Get("Cache-Control") != "no-store" ||
		!strings.Contains(response.Header.Get("Content-Disposition"), "wireguard.conf") ||
		!strings.Contains(string(body), "DNS = 10.64.0.53, office.example\nListenPort = 51822") ||
		!strings.Contains(string(body), "PrivateKey = "+key("a")) || !strings.Contains(string(body), "PresharedKey = "+key("c")) {
		t.Fatalf("unexpected config download: HTTP %d", response.StatusCode)
	}
	imported := map[string]any{"id": "imported", "name": "Imported", "content": string(body)}
	if code, _, summary := req(t, owner.c, "POST", root, owner.csrf, imported); code != 200 || strings.Contains(summary, key("a")) || strings.Contains(summary, key("c")) {
		t.Fatalf("import returned unexpected status or exposed credentials: %d", code)
	}
	code, _, reexported := req(t, owner.c, "GET", root+"/imported/download", "", nil)
	if code != 200 || reexported != string(body) {
		t.Fatalf("imported configuration did not round-trip: HTTP %d", code)
	}
	imported["id"] = "invalid-import"
	const hookCanary = "private-hook-value"
	imported["content"] = strings.Replace(string(body), "[Interface]\n", "[Interface]\nPostUp = "+hookCanary+"\n", 1)
	if code, _, rejected := req(t, owner.c, "POST", root, owner.csrf, imported); code != 422 || strings.Contains(rejected, hookCanary) {
		t.Fatalf("unsupported directive returned unexpected status or exposed its value: %d", code)
	}
	if code, _, _ := req(t, owner.c, "GET", root+"/invalid-import", "", nil); code != 404 {
		t.Fatalf("rejected import left a record: %d", code)
	}
	t.Run("native", func(t *testing.T) {
		if os.Getenv("ROUTEWEAVER_WIREGUARD_TOOLS") != "1" {
			t.Skip("explicit WireGuard tooling verification required")
		}
		var extractedKey string
		for _, line := range strings.Split(string(body), "\n") {
			if value, ok := strings.CutPrefix(line, "PrivateKey = "); ok {
				extractedKey = value
			}
		}
		privateKey, err := ecdh.X25519().NewPrivateKey([]byte(strings.Repeat("a", 32)))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		pubkey := exec.CommandContext(ctx, "wg", "pubkey")
		pubkey.Stdin = strings.NewReader(extractedKey + "\n")
		output, err := pubkey.Output()
		if err != nil || strings.TrimSpace(string(output)) != base64.StdEncoding.EncodeToString(privateKey.PublicKey().Bytes()) {
			t.Fatalf("wg did not derive the expected public key: %v", err)
		}
	})
	revision, _ := saved["revisionToken"].(string)
	if revision == "" {
		t.Fatal("missing revision token")
	}
	input["name"] = "Renamed"
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	mutate := func(method, token string) int {
		t.Helper()
		request, err := http.NewRequest(method, idURL, strings.NewReader(string(encoded)))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-CSRF-Token", owner.csrf)
		request.Header.Set("If-Match", token)
		response, err := owner.c.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response.StatusCode
	}
	if code := mutate(http.MethodPut, "stale"); code != 409 {
		t.Fatalf("stale update returned %d", code)
	}
	if code := mutate(http.MethodPut, revision); code != 200 {
		t.Fatalf("current update returned %d", code)
	}
	if code := mutate(http.MethodDelete, revision); code != 409 {
		t.Fatalf("stale deletion returned %d", code)
	}
	currentRevision := openServerDraft(t, owner.c, idURL)["revisionToken"].(string)
	if code := mutate(http.MethodDelete, currentRevision); code != 200 {
		t.Fatalf("current deletion returned %d", code)
	}
	if code, _, _ := req(t, owner.c, "GET", idURL+"/download", "", nil); code != 404 {
		t.Fatalf("deleted configuration download returned %d", code)
	}
}
