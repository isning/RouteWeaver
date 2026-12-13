package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"

	"routeweaver/internal/domain"
)

func TestProvisionTransitBindingIssuesPerSubjectCredentialsAndRevokesBinding(t *testing.T) {
	dial := domain.Connection{Protocol: "vless", Host: "exit.example", Port: 443, TLS: &domain.TLSOptions{Enabled: true, ServerName: "exit.example"}}
	entryEndpoint := domain.ManagedEndpoint{ID: "entry", InstanceID: "entry-core", Connection: domain.Connection{Protocol: "vless", Host: "entry.example", Port: 443}}
	exitEndpoint := domain.ManagedEndpoint{ID: "exit", InstanceID: "exit-core", Authentication: "principals", Connection: dial}
	route := domain.PublishedRoute{ID: "route", EndpointIDs: []string{"entry", "exit"}, Path: domain.RoutePath{ID: "route", Entry: "entry", Exit: "exit"}}
	newIR := func() domain.ServerDeploymentIR {
		return domain.ServerDeploymentIR{Programs: []domain.ServerProgram{
			{Listener: entryEndpoint, DefaultAction: domain.ActionRef{Kind: "forward", Ref: "to-exit"}, Connectors: []domain.ServerConnector{{ID: "to-exit", Connection: dial}}},
			{Listener: exitEndpoint},
		}}
	}

	firstIR := newIR()
	first := domain.ServerPrincipal{SubjectID: "subject-a", AccountID: "account-a", RouteID: route.ID, CredentialVersion: "v1"}
	firstAction, firstBinding, _, err := provisionTransitBinding(&firstIR, route, []domain.ManagedEndpoint{entryEndpoint, exitEndpoint}, first, domain.ActionRef{Kind: "forward", Ref: "to-exit"})
	if err != nil {
		t.Fatal(err)
	}
	if firstBinding == nil || firstAction.Ref != transitConnectorID(first.SubjectID, exitEndpoint.ID) {
		t.Fatalf("missing per-user connector binding: action=%+v binding=%+v", firstAction, firstBinding)
	}
	var firstConnector *domain.ServerConnector
	for i := range firstIR.Programs[0].Connectors {
		if firstIR.Programs[0].Connectors[i].ID == firstAction.Ref {
			firstConnector = &firstIR.Programs[0].Connectors[i]
		}
	}
	if firstConnector == nil || firstConnector.Connection.UUID == "" || firstConnector.Connection.UUID != firstBinding.Credential.UUID {
		t.Fatal("connector and issued transit credential do not match")
	}
	if len(firstIR.Programs[0].Connectors) != 2 || firstIR.Programs[0].Connectors[0].ID != "to-exit" || firstIR.Programs[0].DefaultAction.Kind != "reject" {
		t.Fatal("transit template or user-specific connector was not safely retained")
	}
	if len(firstIR.Programs[1].Principals) != 1 || firstIR.Programs[1].Principals[0].Credential != firstBinding.Credential {
		t.Fatal("target listener does not contain the issued per-user principal")
	}
	second := domain.ServerPrincipal{SubjectID: "subject-b", AccountID: "account-b", RouteID: route.ID, CredentialVersion: "v1"}
	_, secondBinding, _, err := provisionTransitBinding(&firstIR, route, []domain.ManagedEndpoint{entryEndpoint, exitEndpoint}, second, firstAction)
	if err != nil {
		t.Fatal(err)
	}
	if secondBinding == nil || secondBinding.Credential.UUID == firstBinding.Credential.UUID {
		t.Fatal("two subjects received the same transit credential")
	}
	secondAction := domain.ActionRef{Kind: "forward", Ref: transitConnectorID(second.SubjectID, exitEndpoint.ID)}
	second.Action = secondAction
	second.Credential = domain.PrincipalCredential{UUID: "entry-user-credential-b"}
	if !PublishedPathPrincipalActionMatches(firstIR, route, firstAction, second) {
		t.Fatal("second entry principal action is not bound to its isolated transit connector")
	}
	secondConnectorIndex := 0
	for i := range firstIR.Programs[0].Connectors {
		if firstIR.Programs[0].Connectors[i].ID == secondAction.Ref {
			secondConnectorIndex = i
		}
	}
	originalUUID := firstIR.Programs[0].Connectors[secondConnectorIndex].Connection.UUID
	firstIR.Programs[0].Connectors[secondConnectorIndex].Connection.UUID = "tampered"
	if PublishedPathPrincipalActionMatches(firstIR, route, firstAction, second) {
		t.Fatal("entry principal accepted a connector with a mismatched transit credential")
	}
	firstIR.Programs[0].Connectors[secondConnectorIndex].Connection.UUID = originalUUID

	removeTransitBindings(&firstIR, first.SubjectID, []TransitCredentialBinding{*firstBinding})
	if len(firstIR.Programs[0].Connectors) != 2 || firstIR.Programs[0].Connectors[1].ID != secondAction.Ref || len(firstIR.Programs[1].Principals) != 1 || firstIR.Programs[1].Principals[0].SubjectID != second.SubjectID {
		ids := make([]string, len(firstIR.Programs[0].Connectors))
		for i := range firstIR.Programs[0].Connectors {
			ids[i] = firstIR.Programs[0].Connectors[i].ID
		}
		subjects := make([]string, len(firstIR.Programs[1].Principals))
		for i := range firstIR.Programs[1].Principals {
			subjects[i] = firstIR.Programs[1].Principals[i].SubjectID
		}
		t.Fatalf("revocation did not preserve only the unrelated binding: connectors=%v first=%s second=%s principals=%v", ids, firstAction.Ref, secondAction.Ref, subjects)
	}
}

func TestProvisionSnellTransitBindingKeepsEndpointKeyAndIssuesUserKey(t *testing.T) {
	dial := domain.Connection{Protocol: "snell", Host: "exit.example", Port: 443, Password: "shared-endpoint-key", Snell: &domain.SnellOptions{Version: 4, ObfsMode: "http"}}
	entry := domain.ManagedEndpoint{ID: "entry", InstanceID: "entry-core"}
	exit := domain.ManagedEndpoint{ID: "exit", InstanceID: "exit-core", Authentication: "principals", Connection: dial}
	route := domain.PublishedRoute{ID: "route", EndpointIDs: []string{"entry", "exit"}, Path: domain.RoutePath{ID: "route", Entry: "entry", Exit: "exit"}}
	shared := domain.ServerConnector{ID: "to-exit", Connection: dial}
	ir := domain.ServerDeploymentIR{Programs: []domain.ServerProgram{
		{Listener: entry, DefaultAction: domain.ActionRef{Kind: "forward", Ref: shared.ID}, Connectors: []domain.ServerConnector{shared}},
		{Listener: exit},
	}}
	principal := domain.ServerPrincipal{SubjectID: "snell-user", AccountID: "account", RouteID: route.ID, CredentialVersion: "v1"}
	action, binding, _, err := provisionTransitBinding(&ir, route, []domain.ManagedEndpoint{entry, exit}, principal, domain.ActionRef{Kind: "forward", Ref: shared.ID})
	if err != nil {
		t.Fatal(err)
	}
	var perUser *domain.ServerConnector
	for i := range ir.Programs[0].Connectors {
		if ir.Programs[0].Connectors[i].ID == action.Ref {
			perUser = &ir.Programs[0].Connectors[i]
		}
	}
	if perUser == nil || binding == nil || perUser.Connection.Password != dial.Password || perUser.Connection.Snell == nil || perUser.Connection.Snell.UserKey == "" || perUser.Connection.Snell.UserKey != binding.Credential.Password {
		t.Fatal("Snell transit must retain the shared endpoint key and use the issued per-user key")
	}
}

func TestProvisionShadowsocks2022TransitSupportsMultipleSubjects(t *testing.T) {
	serverKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 16))
	dial := domain.Connection{Protocol: "shadowsocks", Host: "exit.example", Port: 31443, Method: "2022-blake3-aes-128-gcm", Password: serverKey}
	entry := domain.ManagedEndpoint{ID: "entry", InstanceID: "entry-core", Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "0.0.0.0", Port: 28443}}
	exit := domain.ManagedEndpoint{ID: "exit", InstanceID: "exit-core", Authentication: "principals", Connection: domain.Connection{Protocol: "shadowsocks", Host: "0.0.0.0", Port: 31443, Method: "2022-blake3-aes-128-gcm", Password: serverKey}}
	route := domain.PublishedRoute{ID: "route", EndpointIDs: []string{"entry", "exit"}, Path: domain.RoutePath{ID: "route", Entry: "entry", Exit: "exit"}}
	shared := domain.ServerConnector{ID: "to-exit", Connection: dial}
	ir := domain.ServerDeploymentIR{Programs: []domain.ServerProgram{
		{Instance: domain.CoreInstance{ID: "entry-core", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, Listener: entry, DefaultAction: domain.ActionRef{Kind: "reject"}, Connectors: []domain.ServerConnector{shared}},
		{Instance: domain.CoreInstance{ID: "exit-core", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, Listener: exit, DefaultAction: domain.ActionRef{Kind: "direct"}},
	}}
	first := domain.ServerPrincipal{SubjectID: "ss-user-1", AccountID: "acct-1", RouteID: route.ID, CredentialVersion: "v1"}
	firstAction, firstBinding, _, err := provisionTransitBinding(&ir, route, []domain.ManagedEndpoint{entry, exit}, first, domain.ActionRef{Kind: "forward", Ref: shared.ID})
	if err != nil {
		t.Fatal(err)
	}
	first.Action = firstAction
	first.Credential = domain.PrincipalCredential{UUID: "11111111-1111-4111-8111-111111111111"}
	ir.Programs[0].Principals = append(ir.Programs[0].Principals, first)

	// Re-verify path after first principal mutated the shared template with a dummy user key.
	resolvedAction, err := verifyPublishedPath(ir, route, []domain.ManagedEndpoint{entry, exit}, []domain.Connection{entry.Connection, dial})
	if err != nil {
		t.Fatalf("verifyPublishedPath failed after first SS2022 principal: %v", err)
	}
	second := domain.ServerPrincipal{SubjectID: "ss-user-2", AccountID: "acct-2", RouteID: route.ID, CredentialVersion: "v1"}
	secondAction, secondBinding, _, err := provisionTransitBinding(&ir, route, []domain.ManagedEndpoint{entry, exit}, second, resolvedAction)
	if err != nil {
		t.Fatalf("second SS2022 principal failed: %v", err)
	}
	if firstBinding == nil || secondBinding == nil || firstBinding.Credential.Password == secondBinding.Credential.Password {
		t.Fatal("two subjects must receive distinct SS2022 user keys")
	}
	second.Action = secondAction
	second.Credential = domain.PrincipalCredential{UUID: "22222222-2222-4222-8222-222222222222"}
	ir.Programs[0].Principals = append(ir.Programs[0].Principals, second)
	if !PublishedPathPrincipalActionMatches(ir, route, resolvedAction, second) {
		t.Fatal("second SS2022 principal action should match its isolated transit connector")
	}
}

func TestPublishedThreeHopPrincipalAPIReissuesEveryTransitCredential(t *testing.T) {
	storeDB, err := store.Open(filepath.Join(t.TempDir(), "state.db"), bytes.Repeat([]byte{37}, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = storeDB.Close() })
	const token = "three-hop-control-plane-test-token-0123456789"
	httpServer := httptest.NewServer(New(storeDB, render.Default(), token, ""))
	t.Cleanup(httpServer.Close)
	if err := storeDB.PutUser(domain.User{ID: "account", Name: "Account", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := storeDB.Put("routes", "three-hop", domain.Route{ID: "three-hop", Name: "Three hop"}); err != nil {
		t.Fatal(err)
	}
	cycle := service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}
	if err := storeDB.Put("entitlements", "account", service.Entitlement{UserID: "account", StartsAt: time.Now().Add(-time.Hour), RouteIDsOverride: &[]string{"three-hop"}, Cycle: cycle}); err != nil {
		t.Fatal(err)
	}
	host := domain.Host{ID: "host", Name: "Local test host", Address: "127.0.0.1"}
	entryInstance := domain.CoreInstance{ID: "entry-core", HostID: host.ID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	middleInstance := domain.CoreInstance{ID: "middle-core", HostID: host.ID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	exitInstance := domain.CoreInstance{ID: "exit-core", HostID: host.ID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	entry := domain.ManagedEndpoint{ID: "entry", InstanceID: entryInstance.ID, Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 13001}}
	middle := domain.ManagedEndpoint{ID: "middle", InstanceID: middleInstance.ID, Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 13002}}
	exit := domain.ManagedEndpoint{ID: "exit", InstanceID: exitInstance.ID, Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 13003}}
	entryProgram := domain.ServerProgram{Instance: entryInstance, Listener: entry, Egress: []domain.Connection{middle.Connection}}
	middleProgram := domain.ServerProgram{Instance: middleInstance, Listener: middle, DefaultAction: domain.ActionRef{Kind: "forward", Ref: "to-exit"}, Connectors: []domain.ServerConnector{{ID: "to-exit", Connection: exit.Connection}}}
	exitProgram := domain.ServerProgram{Instance: exitInstance, Listener: exit, DefaultAction: domain.ActionRef{Kind: "direct"}}
	deployment := ServerDeployment{ID: "deployment", Name: "Three hop", IR: domain.ServerDeploymentIR{ID: "deployment", SchemaVersion: "1.0", TopologyRevision: "topology1", Programs: []domain.ServerProgram{entryProgram, middleProgram, exitProgram}}}
	if err := storeDB.Put("hosts", host.ID, host); err != nil {
		t.Fatal(err)
	}
	if err := storeDB.Put("core-instances", entryInstance.ID, entryInstance); err != nil {
		t.Fatal(err)
	}
	if err := storeDB.Put("managed-endpoints", entry.ID, entry); err != nil {
		t.Fatal(err)
	}
	if err := storeDB.Put("core-instances", middleInstance.ID, middleInstance); err != nil {
		t.Fatal(err)
	}
	if err := storeDB.Put("core-instances", exitInstance.ID, exitInstance); err != nil {
		t.Fatal(err)
	}
	if err := storeDB.Put("managed-endpoints", middle.ID, middle); err != nil {
		t.Fatal(err)
	}
	if err := storeDB.Put("managed-endpoints", exit.ID, exit); err != nil {
		t.Fatal(err)
	}
	route := domain.PublishedRoute{ID: "three-hop", Name: "Three hop", DeploymentID: deployment.ID, EndpointIDs: []string{entry.ID, middle.ID, exit.ID}, Path: domain.RoutePath{ID: "three-hop", Entry: entry.ID, Exit: exit.ID}, PublicHost: "127.0.0.1", PublicPort: entry.Connection.Port}
	if err := storeDB.Put("server-deployments", deployment.ID, deployment); err != nil {
		t.Fatal(err)
	}
	if err := storeDB.Put("published-routes", route.ID, route); err != nil {
		t.Fatal(err)
	}
	issue := func(version string) (int, map[string]any, string) {
		t.Helper()
		body, err := json.Marshal(map[string]any{"accountId": "account", "entryId": "account-entry", "credentialVersion": version})
		if err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequest(http.MethodPost, httpServer.URL+"/api/published-routes/three-hop/principals", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "application/json")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var output map[string]any
		if err := json.NewDecoder(response.Body).Decode(&output); err != nil {
			t.Fatal(err)
		}
		encoded, _ := json.Marshal(output)
		return response.StatusCode, output, string(encoded)
	}
	status, _, raw := issue("v1")
	if status != http.StatusCreated {
		t.Fatalf("issue first account credential: HTTP %d %s", status, raw)
	}
	grantKind := store.TenantKind("account", "platform-entries")
	var oldGrant PublicEntryGrant
	if err := storeDB.Get(grantKind, "account-entry", &oldGrant); err != nil {
		t.Fatal(err)
	}
	if len(oldGrant.TransitCredentials) != 2 || oldGrant.TransitCredentials[0].EndpointID != middle.ID || oldGrant.TransitCredentials[1].EndpointID != exit.ID {
		t.Fatalf("expected two distinct transit bindings in the saved grant, got %#v", oldGrant.TransitCredentials)
	}
	status, _, raw = issue("v2")
	if status != http.StatusCreated {
		t.Fatalf("replace account credentials across all hops: HTTP %d %s", status, raw)
	}
	var newGrant PublicEntryGrant
	if err := storeDB.Get(grantKind, "account-entry", &newGrant); err != nil {
		t.Fatal(err)
	}
	if len(newGrant.TransitCredentials) != 2 || newGrant.TransitCredentials[0].Credential == oldGrant.TransitCredentials[0].Credential || newGrant.TransitCredentials[1].Credential == oldGrant.TransitCredentials[1].Credential {
		t.Fatal("replacement did not rotate each transit credential")
	}
	var updated ServerDeployment
	if err := storeDB.Get("server-deployments", deployment.ID, &updated); err != nil {
		t.Fatal(err)
	}
	for index, binding := range newGrant.TransitCredentials {
		var target, source *domain.ServerProgram
		for i := range updated.IR.Programs {
			program := &updated.IR.Programs[i]
			switch program.Listener.ID {
			case binding.EndpointID:
				target = program
			case []string{entry.ID, middle.ID}[index]:
				source = program
			}
		}
		if target == nil || source == nil || len(target.Principals) != 1 || target.Principals[0].SubjectID != newGrant.SubjectID || target.Principals[0].Credential != binding.Credential {
			t.Fatalf("listener %s did not retain only the replacement principal and matching credential", binding.EndpointID)
		}
		connectorID := transitConnectorID(newGrant.SubjectID, binding.EndpointID)
		matchedConnector := false
		for _, connector := range source.Connectors {
			if connector.ID == connectorID && transitDialHasCredential(connector.Connection, binding.Credential) {
				matchedConnector = true
			}
		}
		if !matchedConnector {
			t.Fatalf("preceding hop for %s does not dial with the saved replacement credential", binding.EndpointID)
		}
		if index == 0 && (binding.Action.Kind != "forward" || binding.Action.Ref != transitConnectorID(newGrant.SubjectID, exit.ID)) {
			t.Fatalf("intermediate listener action does not select the next per-user connector: %+v", binding.Action)
		}
		if index == 1 && binding.Action != (domain.ActionRef{Kind: "direct"}) {
			t.Fatalf("terminal listener should use direct egress: %+v", binding.Action)
		}
	}
	var entrySavedProgram *domain.ServerProgram
	for i := range updated.IR.Programs {
		if updated.IR.Programs[i].Listener.ID == entry.ID {
			entrySavedProgram = &updated.IR.Programs[i]
		}
	}
	if entrySavedProgram == nil || len(entrySavedProgram.Principals) != 1 || entrySavedProgram.Principals[0].SubjectID != newGrant.SubjectID || entrySavedProgram.Principals[0].Action != newGrant.RouteAction {
		t.Fatal("entry principal action was not saved with its replacement grant")
	}
}

func TestProvisionTransitBindingPreservesSharedShadowsocks2022EndpointKey(t *testing.T) {
	listener := domain.ManagedEndpoint{ID: "exit", InstanceID: "exit-core", Authentication: "principals", Connection: domain.Connection{
		Protocol: "shadowsocks", Host: "exit.example", Port: 443, Method: "2022-blake3-aes-128-gcm", Password: "AAAAAAAAAAAAAAAAAAAAAA==",
	}}
	entry := domain.ManagedEndpoint{ID: "entry", InstanceID: "entry-core", Connection: domain.Connection{Protocol: "vless", Host: "entry.example", Port: 443}}
	principal := domain.ServerPrincipal{SubjectID: "subject", AccountID: "account", RouteID: "route", CredentialVersion: "v1"}
	route := domain.PublishedRoute{ID: "route", EndpointIDs: []string{entry.ID, listener.ID}, Path: domain.RoutePath{ID: "route", Entry: entry.ID, Exit: listener.ID}}
	ir := domain.ServerDeploymentIR{Programs: []domain.ServerProgram{
		{Listener: entry, DefaultAction: domain.ActionRef{Kind: "forward", Ref: "to-exit"}, Connectors: []domain.ServerConnector{{ID: "to-exit", Connection: listener.Connection}}},
		{Listener: listener},
	}}
	action, binding, _, err := provisionTransitBinding(&ir, route, []domain.ManagedEndpoint{entry, listener}, principal, domain.ActionRef{Kind: "forward", Ref: "to-exit"})
	if err != nil {
		t.Fatal(err)
	}
	if binding == nil || action.Ref == "" {
		t.Fatal("transit credential was not issued")
	}
	var connector *domain.ServerConnector
	for i := range ir.Programs[0].Connectors {
		if ir.Programs[0].Connectors[i].ID == action.Ref {
			connector = &ir.Programs[0].Connectors[i]
		}
	}
	if connector == nil || connector.Connection.Method != listener.Connection.Method || len(connector.Connection.Password) <= len(listener.Connection.Password) || connector.Connection.Password[:len(listener.Connection.Password)+1] != listener.Connection.Password+":" {
		t.Fatal("per-user SS2022 dial did not preserve the shared endpoint key and cipher")
	}
}

func TestProvisionTransitBindingMatchesSocksPrincipalCredential(t *testing.T) {
	entry := domain.ManagedEndpoint{ID: "entry", InstanceID: "entry-core", Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "entry.example", Port: 443}}
	exit := domain.ManagedEndpoint{ID: "exit", InstanceID: "exit-core", Authentication: "principals", Connection: domain.Connection{Protocol: "socks", Host: "exit.example", Port: 1080}}
	route := domain.PublishedRoute{ID: "route", EndpointIDs: []string{entry.ID, exit.ID}, Path: domain.RoutePath{ID: "route", Entry: entry.ID, Exit: exit.ID}}
	entryProgram := domain.ServerProgram{Instance: domain.CoreInstance{ID: entry.InstanceID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, Listener: entry, Connectors: []domain.ServerConnector{{ID: "to-exit", Connection: exit.Connection}}}
	exitProgram := domain.ServerProgram{Instance: domain.CoreInstance{ID: exit.InstanceID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, Listener: exit}
	ir := domain.ServerDeploymentIR{Programs: []domain.ServerProgram{entryProgram, exitProgram}}
	principal := domain.ServerPrincipal{SubjectID: "subject", AccountID: "account", RouteID: route.ID, CredentialVersion: "v1", Credential: domain.PrincipalCredential{UUID: "entry-user"}}
	action, binding, _, err := provisionTransitBinding(&ir, route, []domain.ManagedEndpoint{entry, exit}, principal, domain.ActionRef{Kind: "forward", Ref: "to-exit"})
	if err != nil {
		t.Fatal(err)
	}
	principal.Action = action
	if binding == nil || !principalTransitConnectionMatches(&ir.Programs[0], &ir.Programs[1], route, principal, exit, domain.ActionRef{Kind: "forward", Ref: "to-exit"}) {
		t.Fatalf("provisioned SOCKS transit connector does not match its listener principal: binding=%t", binding != nil)
	}
}

func TestProvisionPublishedTransitBindsEveryAuthenticatedHop(t *testing.T) {
	entry := domain.ManagedEndpoint{ID: "entry", InstanceID: "entry-core", Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "entry.example", Port: 443}}
	middle := domain.ManagedEndpoint{ID: "middle", InstanceID: "middle-core", Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "middle.example", Port: 8443}}
	exit := domain.ManagedEndpoint{ID: "exit", InstanceID: "exit-core", Authentication: "principals", Connection: domain.Connection{Protocol: "trojan", Host: "exit.example", Port: 9443, TLS: &domain.TLSOptions{Enabled: true, ServerName: "exit.example"}}}
	route := domain.PublishedRoute{ID: "route", EndpointIDs: []string{entry.ID, middle.ID, exit.ID}, Path: domain.RoutePath{ID: "route", Entry: entry.ID, Exit: exit.ID}}
	ir := domain.ServerDeploymentIR{Programs: []domain.ServerProgram{
		{Instance: domain.CoreInstance{ID: entry.InstanceID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, Listener: entry, DefaultAction: domain.ActionRef{Kind: "forward", Ref: "entry-to-middle"}, Connectors: []domain.ServerConnector{{ID: "entry-to-middle", Connection: middle.Connection}}},
		{Instance: domain.CoreInstance{ID: middle.InstanceID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, Listener: middle, DefaultAction: domain.ActionRef{Kind: "forward", Ref: "middle-to-exit"}, Connectors: []domain.ServerConnector{{ID: "middle-to-exit", Connection: exit.Connection}}},
		{Instance: domain.CoreInstance{ID: exit.InstanceID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, Listener: exit, DefaultAction: domain.ActionRef{Kind: "direct"}},
	}}
	principal := domain.ServerPrincipal{SubjectID: "subject", AccountID: "account", RouteID: route.ID, CredentialVersion: "v1", Credential: domain.PrincipalCredential{UUID: "entry-user-v1"}}
	entryAction, bindings, _, err := (&server{}).provisionPublishedTransit(&ir, route, []domain.ManagedEndpoint{entry, middle, exit}, principal, domain.ActionRef{Kind: "forward", Ref: "entry-to-middle"})
	if err != nil {
		t.Fatal(err)
	}
	if len(bindings) != 2 || bindings[0].EndpointID != middle.ID || bindings[1].EndpointID != exit.ID {
		t.Fatalf("expected per-user credentials for both authenticated hops, got %#v", bindings)
	}
	for i, endpoint := range []domain.ManagedEndpoint{middle, exit} {
		credential := bindings[i].Credential
		if credential.UUID == "" && credential.Password == "" || credential.UUID != "" && credential.UUID == principal.Credential.UUID {
			t.Fatalf("hop %s did not receive an independent credential", endpoint.ID)
		}
	}
	principal.Action = entryAction
	if !PublishedPathPrincipalActionMatchesAtEndpoint(ir, route, entry.ID, entryAction, principal) {
		t.Fatal("entry principal is not bound to the first per-user transit connector")
	}
	var middlePrincipal domain.ServerPrincipal
	for _, candidate := range ir.Programs[1].Principals {
		if candidate.SubjectID == principal.SubjectID {
			middlePrincipal = candidate
		}
	}
	if middlePrincipal.Action.Ref != transitConnectorID(principal.SubjectID, exit.ID) || !PublishedPathPrincipalActionMatchesAtEndpoint(ir, route, middle.ID, middlePrincipal.Action, middlePrincipal) {
		var perUser *domain.ServerConnector
		for i := range ir.Programs[1].Connectors {
			if ir.Programs[1].Connectors[i].ID == middlePrincipal.Action.Ref {
				perUser = &ir.Programs[1].Connectors[i]
			}
		}
		targetPrincipals := len(ir.Programs[2].Principals)
		projected := false
		if perUser != nil && targetPrincipals > 0 {
			expected, err := domain.ConnectionWithPrincipalCredential(perUser.Connection, ir.Programs[2].Principals[0].Credential)
			projected = err == nil && reflect.DeepEqual(expected, perUser.Connection)
		}
		t.Fatalf("middle principal is not bound to the second per-user transit connector: action=%+v targetPrincipals=%d perUserFound=%t projected=%t", middlePrincipal.Action, targetPrincipals, perUser != nil, projected)
	}
	var exitPrincipal domain.ServerPrincipal
	for _, candidate := range ir.Programs[2].Principals {
		if candidate.SubjectID == principal.SubjectID {
			exitPrincipal = candidate
		}
	}
	if exitPrincipal.Action != (domain.ActionRef{Kind: "direct"}) {
		t.Fatal("terminal principal does not use direct egress")
	}

	previousBindings := append([]TransitCredentialBinding(nil), bindings...)
	principal.CredentialVersion = "v2"
	principal.Credential.UUID = "entry-user-v2"
	newAction, newBindings, _, err := (&server{}).provisionPublishedTransit(&ir, route, []domain.ManagedEndpoint{entry, middle, exit}, principal, entryAction)
	if err != nil {
		t.Fatalf("replace credentials across an applied multihop path: %v", err)
	}
	removeTransitBindings(&ir, principal.SubjectID, previousBindings)
	if !PublishedPathPrincipalActionMatchesAtEndpoint(ir, route, entry.ID, newAction, principal) {
		t.Fatal("credential replacement removed or invalidated the new entry connector")
	}
	for i, endpoint := range []domain.ManagedEndpoint{middle, exit} {
		var retained bool
		for _, candidate := range ir.Programs[i+1].Principals {
			if candidate.SubjectID == principal.SubjectID && candidate.Credential == newBindings[i].Credential {
				retained = true
			}
		}
		if !retained {
			t.Fatalf("credential replacement removed the new principal at %s", endpoint.ID)
		}
	}
}

func TestPublishedManagedTransitPrincipalEmitsTransitRelayAdmissionWithoutMeterBinding(t *testing.T) {
	storeDB, err := store.Open(filepath.Join(t.TempDir(), "state.db"), bytes.Repeat([]byte{41}, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = storeDB.Close() })
	const token = "managed-transit-test-token-01234567890123456"
	httpServer := httptest.NewServer(New(storeDB, render.Default(), token, ""))
	t.Cleanup(httpServer.Close)
	if err := storeDB.PutUser(domain.User{ID: "account", Name: "Account", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := storeDB.Put("routes", "two-hop-mx", domain.Route{ID: "two-hop-mx", Name: "Two hop managed"}); err != nil {
		t.Fatal(err)
	}
	cycle := service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}
	if err := storeDB.Put("entitlements", "account", service.Entitlement{UserID: "account", StartsAt: time.Now().Add(-time.Hour), RouteIDsOverride: &[]string{"two-hop-mx"}, Cycle: cycle}); err != nil {
		t.Fatal(err)
	}
	host := domain.Host{ID: "host", Name: "Local test host", Address: "127.0.0.1"}
	entryInstance := domain.CoreInstance{ID: "entry-core", HostID: host.ID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	exitInstance := domain.CoreInstance{ID: "exit-core", HostID: host.ID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	entry := domain.ManagedEndpoint{ID: "entry", InstanceID: entryInstance.ID, Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 13101}}
	exit := domain.ManagedEndpoint{ID: "exit", InstanceID: exitInstance.ID, Authentication: "principals", Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 13102}}
	entryProgram := domain.ServerProgram{Instance: entryInstance, Listener: entry, Egress: []domain.Connection{exit.Connection}}
	exitProgram := domain.ServerProgram{Instance: exitInstance, Listener: exit, DefaultAction: domain.ActionRef{Kind: "direct"}}
	deployment := ServerDeployment{ID: "deployment", Name: "Two hop managed", IR: domain.ServerDeploymentIR{ID: "deployment", SchemaVersion: "1.0", TopologyRevision: "topology1", Programs: []domain.ServerProgram{entryProgram, exitProgram}}}
	route := domain.PublishedRoute{ID: "two-hop-mx", Name: "Two hop managed", DeploymentID: deployment.ID, EndpointIDs: []string{entry.ID, exit.ID}, Path: domain.RoutePath{ID: "two-hop-mx", Entry: entry.ID, Exit: exit.ID}, PublicHost: "127.0.0.1", PublicPort: entry.Connection.Port}
	for _, rec := range []struct {
		kind, id string
		val      any
	}{
		{"hosts", host.ID, host},
		{"core-instances", entryInstance.ID, entryInstance},
		{"core-instances", exitInstance.ID, exitInstance},
		{"managed-endpoints", entry.ID, entry},
		{"managed-endpoints", exit.ID, exit},
		{"server-deployments", deployment.ID, deployment},
		{"published-routes", route.ID, route},
	} {
		if err := storeDB.Put(rec.kind, rec.id, rec.val); err != nil {
			t.Fatal(err)
		}
	}

	body, err := json.Marshal(map[string]any{"accountId": "account", "entryId": "account-entry", "credentialVersion": "v1"})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, httpServer.URL+"/api/published-routes/two-hop-mx/principals", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 201 {
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		t.Fatalf("expected 201, got %d: %#v", resp.StatusCode, out)
	}

	var savedDeployment ServerDeployment
	if err := storeDB.Get("server-deployments", deployment.ID, &savedDeployment); err != nil {
		t.Fatal(err)
	}
	exitPrincipals := savedDeployment.IR.Programs[1].Principals
	if len(exitPrincipals) != 1 || !exitPrincipals[0].TransitRelay || exitPrincipals[0].Credential.Username != exitPrincipals[0].SubjectID {
		t.Fatalf("unexpected managed SOCKS transit principal: %#v", exitPrincipals)
	}
	bindingRaws, err := storeDB.List("entry-admission-bindings")
	if err != nil {
		t.Fatal(err)
	}
	if len(bindingRaws) != 2 {
		t.Fatalf("expected 2 admission bindings (entry + transit), got %d", len(bindingRaws))
	}
	var entryCount, transitCount int
	for _, raw := range bindingRaws {
		var b store.EntryAdmissionBinding
		if err := json.Unmarshal(raw, &b); err != nil {
			t.Fatal(err)
		}
		if b.TransitRelay {
			transitCount++
			if b.EntryID != exit.ID || b.InstanceID != exitInstance.ID {
				t.Fatalf("unexpected transit binding target: %+v", b)
			}
		} else {
			entryCount++
		}
	}
	if entryCount != 1 || transitCount != 1 {
		t.Fatalf("expected 1 entry and 1 transit binding, got entry=%d transit=%d", entryCount, transitCount)
	}
	meterRaws, err := storeDB.List("meter-bindings")
	if err != nil {
		t.Fatal(err)
	}
	if len(meterRaws) != 1 {
		t.Fatalf("expected only 1 meter binding for entry hop, got %d", len(meterRaws))
	}
}
