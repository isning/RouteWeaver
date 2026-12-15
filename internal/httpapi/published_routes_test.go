package httpapi_test

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"routeweaver/internal/agent"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
)

// Public seams: administrator provisioning, tenant output, scoped agent
// observations. The observation fixture exercises control-plane evidence gates;
// real native multi-user traffic has its own integration proof.
func TestPublishedRoutePrincipalsRequireExactAppliedManifest(t *testing.T) {
	testPublishedRoutePrincipals(t, false, render.Target{}, "", false)
}

func TestPublishedSingBoxPrincipalsRequireExactAppliedManifest(t *testing.T) {
	testPublishedRoutePrincipals(t, false, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "vless", false)
}
func TestPublishedSingBoxTrojanUsesIndependentPasswords(t *testing.T) {
	testPublishedRoutePrincipals(t, false, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "trojan", true)
}
func TestPublishedSingBoxMixedUsesIndependentCredentials(t *testing.T) {
	testPublishedRoutePrincipals(t, false, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "mixed", false)
}

func TestPublishedSingBoxShadowsocksUsesIndependentKeys(t *testing.T) {
	testPublishedRoutePrincipals(t, false, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "shadowsocks", false)
}
func TestPublishedXrayShadowsocksUsesIndependentKeys(t *testing.T) {
	testPublishedRoutePrincipals(t, false, render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, "shadowsocks", false)
}
func TestPublishedSingBoxSnellUsesIndependentKeys(t *testing.T) {
	for _, wireVersion := range []int{4, 6} {
		t.Run(fmt.Sprintf("v%d", wireVersion), func(t *testing.T) {
			options := domain.SnellOptions{Version: wireVersion}
			if wireVersion == 4 {
				options.ObfsMode = "http"
			}
			testPublishedRoutePrincipals(t, false, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "snell", false, options)
		})
	}
}
func TestPublishedSingBoxECHSubscriptionDownloads(t *testing.T) {
	for _, protocol := range []string{"vless", "vmess"} {
		t.Run(protocol, func(t *testing.T) {
			testPublishedRoutePrincipals(t, false, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, protocol, true)
		})
	}
}

func testPublishedRoutePrincipals(t *testing.T, native bool, target render.Target, protocol string, enableECH bool, snell ...domain.SnellOptions) {
	testPublishedRoutePrincipalsWithShadow(t, native, target, protocol, enableECH, nil, snell...)
}

func TestPublishedSingBoxShadowTLSUsesIndependentKeys(t *testing.T) {
	for wire := 1; wire <= 3; wire++ {
		t.Run(fmt.Sprintf("v%d", wire), func(t *testing.T) {
			shadow := &domain.ShadowTLSListener{Version: wire, HandshakeHost: "cover.example", HandshakePort: 443, Strict: wire == 3}
			if wire > 1 {
				shadow.Password = "fixture-outer"
			}
			testPublishedRoutePrincipalsWithShadow(t, false, render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "shadowsocks", false, shadow)
		})
	}
}

func testPublishedRoutePrincipalsWithShadow(t *testing.T, native bool, target render.Target, protocol string, enableECH bool, shadow *domain.ShadowTLSListener, snell ...domain.SnellOptions) {
	testPublishedRoutePrincipalsWithModeAndRetarget(t, native, target, protocol, enableECH, shadow, false, snell...)
}

func testPublishedRoutePrincipalsWithRetarget(t *testing.T) {
	testPublishedRoutePrincipalsWithModeAndRetarget(t, true, render.Target{}, "", false, nil, true)
}

func testPublishedRoutePrincipalsWithModeAndRetarget(t *testing.T, native bool, target render.Target, protocol string, enableECH bool, shadow *domain.ShadowTLSListener, retargetNative bool, snell ...domain.SnellOptions) {
	explicit := target.AdapterID != ""
	clientProxyProtocol := protocol
	if protocol == "mixed" {
		clientProxyProtocol = "http"
	}
	userProxy := clientProxyProtocol == "http" || clientProxyProtocol == "socks"
	proxyNative := native && userProxy
	trojanNative := explicit && native && protocol == "trojan"
	managedTrojan := native && !explicit && protocol == "trojan"
	passwordTLS := protocol == "anytls" || protocol == "hysteria2"
	tuic := protocol == "tuic"
	clientNative := explicit && native && (protocol == "vmess" || passwordTLS || tuic)
	native = native && (!explicit || protocol == "vless")
	credentialField := "uuid"
	if protocol == "trojan" || passwordTLS || protocol == "shadowsocks" || protocol == "snell" || userProxy {
		credentialField = "password"
	}
	issuedCredential := func(out map[string]any) string {
		t.Helper()
		connection, ok := out["connection"].(map[string]any)
		if !ok {
			t.Fatal("entry reveal did not contain a connection")
		}
		if protocol == "snell" {
			options, ok := connection["snell"].(map[string]any)
			if !ok {
				t.Fatal("entry reveal did not contain Snell options")
			}
			key, _ := options["userKey"].(string)
			if key == "" {
				t.Fatal("entry reveal did not contain a Snell user key")
			}
			return key
		}
		key, _ := connection[credentialField].(string)
		if key == "" {
			t.Fatal("entry reveal did not contain a credential")
		}
		return key
	}
	s, srv := makeServer(t)
	admin := operatorClient()
	alice := inviteClient(t, s, srv, "managed-alice")
	bob := inviteClient(t, s, srv, "managed-bob")
	post := func(path string, body any) map[string]any {
		t.Helper()
		code, out, raw := req(t, admin, "POST", srv.URL+"/api/"+path, "", body)
		if code != 200 && code != 201 {
			t.Fatalf("POST %s: %d %s", path, code, raw)
		}
		return out
	}
	entryPort, transitPort := 12345, 12346
	if native || proxyNative || trojanNative || clientNative {
		entryPort, transitPort = publishedFreePort(t), publishedFreePort(t)
	}
	host := domain.Host{ID: "managed-host", Name: "Synthetic host", Address: "127.0.0.1"}
	instance := domain.CoreInstance{ID: "managed-core", HostID: host.ID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	var echPublicConfig string
	var trojanTLS *tls.Config
	var clientCA string
	endpoint := domain.ManagedEndpoint{ID: "managed-entry", InstanceID: instance.ID, Name: "Synthetic entry", Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: entryPort}}
	if managedTrojan {
		endpoint.Authentication = "principals"
		endpoint.Connection.Protocol = "trojan"
		endpoint.Connection.UUID = ""
		endpoint.Connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "tls-entry.example"}
	}
	if explicit {
		instance.AdapterID, instance.Version = target.AdapterID, target.Version
		endpoint.Authentication = "principals"
		endpoint.Connection.UUID = ""
		endpoint.Connection.Protocol = protocol
		if protocol == "shadowsocks" {
			endpoint.ShadowTLS = shadow
			endpoint.Connection.Method = "2022-blake3-aes-128-gcm"
			endpoint.Connection.Password = "AAAAAAAAAAAAAAAAAAAAAA=="
		}
		if protocol == "snell" {
			endpoint.Connection.Password = "fixture-endpoint-key"
			if len(snell) != 1 {
				t.Fatal("provide Snell listener options for this fixture")
			}
			endpoint.Connection.Snell = &snell[0]
		}
		if passwordTLS || tuic || trojanNative {
			endpoint.Connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "tls-entry.example"}
		}
		if protocol == "hysteria2" || tuic {
			endpoint.Connection.TLS.ALPN = []string{"h3"}
		}
		if enableECH {
			endpoint.Connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "tls-entry.example"}
			var err error
			endpoint.TLSECHKeyPEM, echPublicConfig, err = render.GenerateListenerECHPair("public.example")
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	post("hosts", host)
	post("core-instances", instance)
	post("managed-endpoints", endpoint)
	transitInstance := domain.CoreInstance{ID: "transit-core", HostID: host.ID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	transitEndpoint := domain.ManagedEndpoint{ID: "transit-entry", InstanceID: transitInstance.ID, Name: "Private transit", Authentication: "principals", Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: transitPort}}
	transitDial := transitEndpoint.Connection
	if !native && !proxyNative && !trojanNative && !clientNative {
		transitEndpoint.Connection.Host = "0.0.0.0"
	}
	post("core-instances", transitInstance)
	post("managed-endpoints", transitEndpoint)
	var replacementInstance domain.CoreInstance
	var replacementEndpoint domain.ManagedEndpoint
	if retargetNative {
		replacementInstance = domain.CoreInstance{ID: "replacement-core", HostID: host.ID, AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
		replacementEndpoint = domain.ManagedEndpoint{ID: "replacement-vless", InstanceID: replacementInstance.ID, Name: "Replacement VLESS exit", Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: publishedFreePort(t)}}
		post("core-instances", replacementInstance)
		post("managed-endpoints", replacementEndpoint)
	}
	loopbackPolicy := &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
	deployment := httpapi.ServerDeployment{ID: "managed-deployment", Name: "Managed deployment", IR: domain.ServerDeploymentIR{SchemaVersion: "1.0", TopologyRevision: "topology1", Programs: []domain.ServerProgram{{Instance: instance, Listener: endpoint, DestinationPolicy: loopbackPolicy, Connectors: []domain.ServerConnector{{ID: "transit", Connection: transitDial}}, DefaultAction: domain.ActionRef{Kind: "reject"}}, {Instance: transitInstance, Listener: transitEndpoint, DestinationPolicy: loopbackPolicy}}}}
	if endpoint.Connection.TLS != nil {
		deployment.IR.Programs[0].TLS, trojanTLS, clientCA = publishedSyntheticTLSWithCA(t)
	}
	var sharedEntry domain.ManagedEndpoint
	if native && !managedTrojan {
		sharedEntry = endpoint
		sharedEntry.ID = "shared-core-entry"
		sharedEntry.Name = "Second listener on the same core"
		sharedEntry.Connection.Port = publishedFreePort(t)
		post("managed-endpoints", sharedEntry)
		program := deployment.IR.Programs[0]
		program.Listener = sharedEntry
		deployment.IR.Programs = append(deployment.IR.Programs, program)
	}
	post("server-deployments", deployment)
	route := map[string]any{"id": "published-route", "name": "Public transit route", "deploymentId": deployment.ID, "endpointIds": []string{endpoint.ID, transitEndpoint.ID}, "publicHost": "127.0.0.1", "publicPort": entryPort}
	if !native && !proxyNative && !trojanNative && !clientNative {
		wrongHost := host
		wrongHost.Address = "192.0.2.5"
		post("hosts", wrongHost)
		if code, _, raw := req(t, admin, "POST", srv.URL+"/api/published-routes/preview", "", route); code != 422 {
			t.Fatalf("wildcard next hop accepted an unregistered dial address %d %s", code, raw)
		}
		post("hosts", host)
	}
	publicInsecure := map[string]any{}
	for k, v := range route {
		publicInsecure[k] = v
	}
	publicInsecure["publicHost"] = "public.example"
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/published-routes/preview", "", publicInsecure); code != 422 && endpoint.Connection.Protocol == "vless" && endpoint.Connection.TLS == nil {
		t.Fatalf("public raw UUID entry accepted without TLS %d %s", code, raw)
	}
	preview := post("published-routes/preview", route)
	if preview["status"] != "draft" {
		t.Fatalf("preview claims application: %v", preview)
	}
	post("published-routes", route)
	if !explicit {
		post("published-routes/preview", map[string]any{"id": "direct-preview", "name": "Direct path", "deploymentId": deployment.ID, "endpointIds": []string{endpoint.ID}, "publicHost": "127.0.0.1", "publicPort": entryPort})
	}
	plan := service.Plan{ID: "managed-plan", Name: "Managed service", QuotaBytes: 1 << 20, RouteIDs: []string{"published-route"}, Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}}
	if native && !managedTrojan {
		sharedPath := []string{sharedEntry.ID}
		post("published-routes", map[string]any{"id": "shared-core-route", "name": sharedEntry.Name,
			"deploymentId": deployment.ID, "endpointIds": sharedPath, "publicHost": "127.0.0.1", "publicPort": sharedEntry.Connection.Port})
		plan.RouteIDs = append(plan.RouteIDs, "shared-core-route")
	}
	post("services", plan)
	for _, owner := range []string{alice.id, bob.id} {
		serviceID := plan.ID
		if owner == alice.id {
			serviceID = ""
		} // Alice inherits, Bob has an explicit individual service.
		code, _, raw := req(t, admin, "PUT", srv.URL+"/api/users/"+owner+"/entitlement", "", service.Entitlement{ServiceID: serviceID, Cycle: plan.Cycle})
		if code != 200 {
			t.Fatalf("entitle %d %s", code, raw)
		}
	}
	groupChange := service.PolicyChange{Group: &service.Group{ID: "managed-members", Name: "Managed members", ServiceID: plan.ID, Priority: 10, MemberIDs: []string{alice.id}}}
	groupPreview := post("access-policy/preview", groupChange)
	post("access-policy/apply", map[string]any{"change": groupChange, "revision": groupPreview["revision"]})
	legacyConnection := endpoint.Connection
	legacyConnection.UUID = "00000000-0000-4000-8000-000000000099"
	if credentialField == "password" {
		legacyConnection.UUID = ""
		if protocol == "trojan" || passwordTLS {
			legacyConnection.Password = "fixture-legacy-password"
		}
	}
	if tuic {
		legacyConnection.Password = "fixture-legacy-password"
	}
	if userProxy {
		legacyConnection.Protocol = clientProxyProtocol
		legacyConnection.Username = "fixture-legacy-user"
		legacyConnection.Password = "fixture-legacy-password"
	}
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/users/"+alice.id+"/entries", "", httpapi.PublicEntryGrant{ID: "legacy-bypass", RouteID: "published-route", Name: "Not managed", CredentialVersion: "v1", Connection: legacyConnection}); code != 409 {
		t.Fatalf("legacy configured credential masqueraded as published route %d %s", code, raw)
	}
	aliceEntryID, bobEntryID := "alice-entry", "bob-entry"
	initialCredentialVersion := "v1"
	var sharedEntryID string
	var grantA, grantB map[string]any
	if native && !managedTrojan {
		initialCredentialVersion = "native-batch-v1"
		path := "published-routes/published-route/principals/batch"
		entryList := srv.URL + "/api/users/" + alice.id + "/entries"
		_, _, before := req(t, admin, "GET", entryList, "", nil)
		payload := map[string]any{"requestId": initialCredentialVersion, "accountIds": []string{alice.id, bob.id}, "routeIds": []string{"missing-line"}}
		if code, _, raw := req(t, admin, "POST", srv.URL+"/api/"+path, "", payload); code != 404 {
			t.Fatalf("batch including missing line returned %d: %s", code, raw)
		}
		if _, _, after := req(t, admin, "GET", entryList, "", nil); after != before {
			t.Fatal("failed multi-listener batch changed the first line")
		}
		payload["routeIds"] = []string{"shared-core-route"}
		batch := post(path, payload)
		entries, ok := batch["entries"].([]any)
		if !ok || len(entries) != 4 {
			t.Fatal("native fixture expected two users across two listeners")
		}
		grantA, grantB = entries[0].(map[string]any), entries[1].(map[string]any)
		aliceEntryID, bobEntryID = grantA["entryId"].(string), grantB["entryId"].(string)
		for _, id := range []string{"bob-extra-one", "bob-extra-two"} {
			post("published-routes/published-route/principals", map[string]any{"accountId": bob.id, "entryId": id, "credentialVersion": "v1"})
		}
		shared := entries[2].(map[string]any)
		if shared["accountId"] != alice.id || shared["routeId"] != "shared-core-route" {
			t.Fatal("batch result did not identify the expected second listener entry")
		}
		sharedEntryID = shared["entryId"].(string)
	} else {
		grantA = post("published-routes/published-route/principals", map[string]any{"accountId": alice.id, "entryId": aliceEntryID, "credentialVersion": initialCredentialVersion})
		grantB = post("published-routes/published-route/principals", map[string]any{"accountId": bob.id, "entryId": bobEntryID, "credentialVersion": initialCredentialVersion})
	}
	if grantA["subjectId"] == grantB["subjectId"] || grantA["status"] != "pending-deployment" {
		t.Fatal("principals not opaque or draft")
	}
	if code, _, raw := req(t, alice.c, "POST", srv.URL+"/api/published-routes/published-route/principals", alice.csrf, map[string]string{"accountId": alice.id, "credentialVersion": "evil"}); code != 403 {
		t.Fatalf("tenant altered managed principal %d %s", code, raw)
	}
	reveal := srv.URL + "/api/users/" + alice.id + "/entries/" + aliceEntryID + "/reveal"
	if code, _, raw := req(t, admin, "GET", reveal, "", nil); code != 409 {
		t.Fatalf("unapplied credential revealed %d %s", code, raw)
	}
	enrollment := post("agent/enrollments", map[string]any{"nodeId": host.ID, "instanceId": instance.ID, "expiresAt": time.Now().Add(time.Hour)})
	var scope agent.Scope
	raw, _ := json.Marshal(enrollment["scope"])
	json.Unmarshal(raw, &scope)
	transport, e := agent.NewHTTPTransport(agent.HTTPTransportOptions{BaseURL: srv.URL, Token: enrollment["token"].(string), Scope: scope, RequestTimeout: time.Second, MaxAttempts: 1, Backoff: time.Millisecond, AllowLoopbackHTTP: true})
	if e != nil {
		t.Fatal(e)
	}
	defer transport.Close()
	transitEnrollment := post("agent/enrollments", map[string]any{"nodeId": host.ID, "instanceId": transitInstance.ID, "expiresAt": time.Now().Add(time.Hour)})
	var transitScope agent.Scope
	transitRaw, _ := json.Marshal(transitEnrollment["scope"])
	json.Unmarshal(transitRaw, &transitScope)
	transitTransport, e := agent.NewHTTPTransport(agent.HTTPTransportOptions{BaseURL: srv.URL, Token: transitEnrollment["token"].(string), Scope: transitScope, RequestTimeout: time.Second, MaxAttempts: 1, Backoff: time.Millisecond, AllowLoopbackHTTP: true})
	if e != nil {
		t.Fatal(e)
	}
	defer transitTransport.Close()
	opened := openServerDraft(t, admin, srv.URL+"/api/server-deployments/managed-deployment")
	validation := requireServerValidation(t, admin, srv.URL+"/api/server-deployments/managed-deployment", opened["revisionToken"].(string))
	if validation["valid"] != true {
		t.Fatalf("invalid managed draft: %v", validation)
	}
	publication := post("server-deployments/managed-deployment/publish", map[string]any{"operationId": "publish-managed", "leaseSeconds": 300, "accessAllowed": true, "quotaCertain": true, "expectedFingerprint": validation["fingerprint"]})
	if publication["status"] != "publication-accepted" || publication["nativeChecked"] != false {
		t.Fatalf("publication not accepted: %v", publication)
	}
	desired, e := transport.ReceiveDesired(context.Background(), scope, 0)
	if e != nil || desired == nil {
		t.Fatalf("desired %v %v", desired, e)
	}
	if code, _, raw := req(t, admin, "GET", reveal, "", nil); code != 409 {
		t.Fatalf("queued credential revealed %d %s", code, raw)
	}
	transitDesired, e := transitTransport.ReceiveDesired(context.Background(), transitScope, 0)
	if e != nil || transitDesired == nil {
		t.Fatalf("transit desired %v %v", transitDesired, e)
	}
	var nativeTransitState agent.State
	var applyEntry, applyTransit func(*testing.T, agent.Desired) agent.State
	if native || proxyNative || trojanNative || clientNative {
		if retargetNative {
			applyTransit = startPublishedNativeReconciler(t, *transitDesired, transitTransport)
			nativeTransitState = applyTransit(t, *transitDesired)
		} else {
			nativeTransitState = runPublishedNativeTarget(t, *transitDesired, transitTransport)
		}
	}
	identity := desired.Identity()
	state := agent.State{Desired: &identity, NativeChecked: true, Phase: agent.ObservedConformant, Observed: &agent.Observation{Identity: identity, Known: true, Quiescent: true, ObservedAt: time.Now()}}
	if native || proxyNative || trojanNative || clientNative {
		if retargetNative {
			applyEntry = startPublishedNativeReconciler(t, *desired, transport)
			state = applyEntry(t, *desired)
		} else {
			state = runPublishedNativeTarget(t, *desired, transport)
		}
	}
	if e = transport.ReportObservation(context.Background(), scope, state); e != nil {
		t.Fatal(e)
	}
	if code, _, raw := req(t, admin, "GET", reveal, "", nil); code != 409 {
		t.Fatalf("partially applied path exposed public credential %d %s", code, raw)
	}

	transitIdentity := transitDesired.Identity()
	transitState := agent.State{Desired: &transitIdentity, NativeChecked: true, Phase: agent.ObservedConformant, Observed: &agent.Observation{Identity: transitIdentity, Known: true, Quiescent: true, ObservedAt: time.Now()}}
	if native || proxyNative || trojanNative || clientNative {
		transitState = nativeTransitState
	}
	if e = transitTransport.ReportObservation(context.Background(), transitScope, transitState); e != nil {
		t.Fatal(e)
	}
	if !explicit {
		additionalRoutes := []string{}
		if native && !managedTrojan {
			additionalRoutes = append(additionalRoutes, "shared-core-route")
		}
		assertPublishedDiagnosticSelection(t, srv.URL, admin, alice.c, transport, scope, transitEndpoint.Connection.Password, additionalRoutes...)
	}
	var firstUUID, firstUsername, firstPassword string
	if code, out, raw := req(t, admin, "GET", reveal, "", nil); code != 200 || out["subjectId"] != grantA["subjectId"] || strings.Contains(raw, "00000000-0000-4000-8000-000000000099") || transitEndpoint.Connection.Password != "" && strings.Contains(raw, transitEndpoint.Connection.Password) {
		t.Fatalf("applied own entry %d %s", code, raw)
	} else {
		firstUUID = issuedCredential(out)
		firstPassword, _ = out["connection"].(map[string]any)["password"].(string)
		firstUsername, _ = out["connection"].(map[string]any)["username"].(string)
	}
	if echPublicConfig != "" {
		proof, _ := pem.Decode([]byte(echPublicConfig))
		key, _ := pem.Decode([]byte(endpoint.TLSECHKeyPEM))
		assertDownloadedECH(t, srv.URL, alice, echPublicConfig, base64.StdEncoding.EncodeToString(proof.Bytes),
			base64.StdEncoding.EncodeToString(key.Bytes[2:34]))
	}

	if explicit {
		if code, out, raw := req(t, admin, "GET", srv.URL+"/api/users/"+bob.id+"/entries/"+bobEntryID+"/reveal", "", nil); code != 200 || issuedCredential(out) == firstUUID {
			t.Fatalf("credentials were not distinct: %d %s", code, raw)
		}
		if target.AdapterID == render.ServerAdapterManagedXray && protocol == "shadowsocks" {
			code, out, _ := req(t, admin, "GET", srv.URL+"/api/users/"+bob.id+"/entries/"+bobEntryID+"/reveal", "", nil)
			if code != 200 {
				t.Fatalf("Bob's entry reveal returned HTTP %d", code)
			}
			bobKey := issuedCredential(out)
			assertDownloadedSS2022(t, srv.URL, alice, aliceEntryID, firstUUID, bobKey)
			assertDownloadedSS2022(t, srv.URL, bob, bobEntryID, bobKey, firstUUID)
		}
		if shadow != nil {
			code, out, _ := req(t, admin, "GET", srv.URL+"/api/users/"+bob.id+"/entries/"+bobEntryID+"/reveal", "", nil)
			if code != 200 {
				t.Fatalf("Bob's ShadowTLS entry returned HTTP %d", code)
			}
			bobKey := issuedCredential(out)
			client := render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}
			for _, config := range []string{
				assertDownloadedPrincipalKey(t, srv.URL, alice, aliceEntryID, client, shadow.Password, firstUUID, bobKey),
				assertDownloadedPrincipalKey(t, srv.URL, bob, bobEntryID, client, shadow.Password, bobKey, firstUUID),
			} {
				snapshot, err := importer.Parse(importer.Request{SourceID: "shadow", OwnerID: "fixture", SnapshotID: "download", Format: "sing-box", Data: []byte(config)})
				if err != nil {
					t.Fatal(err)
				}
				found := false
				for _, node := range snapshot.Snapshot.Endpoints {
					if options := node.Connection.ShadowTLS; options != nil {
						found = options.Version == shadow.Version && options.ServerName == shadow.HandshakeHost && node.Connection.UDPOverTCPVersion == 2
					}
				}
				if !found {
					t.Fatal("subscription omitted the ShadowTLS wrapper")
				}
			}
		}
		if protocol == "snell" {
			code, out, _ := req(t, admin, "GET", srv.URL+"/api/users/"+bob.id+"/entries/"+bobEntryID+"/reveal", "", nil)
			if code != 200 {
				t.Fatalf("Bob's Snell entry reveal returned HTTP %d", code)
			}
			bobKey := issuedCredential(out)
			singBoxClient := render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}
			aliceConfig := assertDownloadedPrincipalKey(t, srv.URL, alice, aliceEntryID, singBoxClient, endpoint.Connection.Password, firstUUID, bobKey)
			bobConfig := assertDownloadedPrincipalKey(t, srv.URL, bob, bobEntryID, singBoxClient, endpoint.Connection.Password, bobKey, firstUUID)
			for _, config := range []string{aliceConfig, bobConfig} {
				snapshot, err := importer.Parse(importer.Request{
					SourceID: "snell-feed", OwnerID: "fixture", SnapshotID: "download", Format: "sing-box", Data: []byte(config),
				})
				if err != nil {
					t.Fatal("downloaded Snell subscription cannot be imported")
				}
				found := false
				for _, node := range snapshot.Snapshot.Endpoints {
					if options := node.Connection.Snell; options != nil {
						found = options.Version == snell[0].Version && options.ObfsMode == snell[0].ObfsMode
					}
				}
				if !found {
					t.Fatal("downloaded Snell subscription did not preserve version and obfuscation")
				}
			}
		}
		if protocol == "trojan" || clientNative {
			code, out, _ := req(t, admin, "GET", srv.URL+"/api/users/"+bob.id+"/entries/"+bobEntryID+"/reveal", "", nil)
			if code != http.StatusOK {
				t.Fatalf("credential unavailable: HTTP %d", code)
			}
			body := assertDownloadedPrincipalKey(t, srv.URL, alice, aliceEntryID, render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, "", firstUUID, issuedCredential(out))
			if trojanNative {
				provePublishedTrojanTraffic(t, body, trojanTLS)
			}
			if clientNative {
				if tuic {
					peerPassword, _ := out["connection"].(map[string]any)["password"].(string)
					if firstPassword == "" || peerPassword == "" || !strings.Contains(body, firstPassword) || strings.Contains(body, peerPassword) {
						t.Fatal("TUIC subscription did not isolate both account credentials")
					}
				}
				if !passwordTLS && !tuic {
					clientCA = ""
				}
				provePublishedSingBoxClientTraffic(t, body, protocol, clientCA)
			}
		}
		if userProxy {
			code, out, _ := req(t, admin, "GET", srv.URL+"/api/users/"+bob.id+"/entries/"+bobEntryID+"/reveal", "", nil)
			if code != 200 || firstUsername == "" {
				t.Fatalf("Mixed credentials unavailable: HTTP %d", code)
			}
			singBoxClient := render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}
			body := assertDownloadedPrincipalKey(t, srv.URL, alice, aliceEntryID, singBoxClient, firstUsername, firstUUID, issuedCredential(out))
			var config struct {
				Outbounds []struct {
					Type     string `json:"type"`
					Username string `json:"username"`
					Password string `json:"password"`
					Server   string `json:"server"`
					Port     int    `json:"server_port"`
				} `json:"outbounds"`
			}
			if err := json.Unmarshal([]byte(body), &config); err != nil {
				t.Fatal("invalid Mixed subscription configuration")
			}
			matched := false
			for _, outbound := range config.Outbounds {
				if outbound.Type != clientProxyProtocol || outbound.Username != firstUsername || outbound.Password != firstUUID {
					continue
				}
				matched = true
				if proxyNative {
					address := net.JoinHostPort(outbound.Server, fmt.Sprint(outbound.Port))
					aliceCredential := url.UserPassword(outbound.Username, outbound.Password)
					bobUsername, _ := out["connection"].(map[string]any)["username"].(string)
					bobPassword := issuedCredential(out)
					if bobUsername == "" {
						t.Fatal("Mixed entry did not issue the other account's username")
					}
					schemes := []string{"http"}
					switch protocol {
					case "mixed":
						schemes = append(schemes, "socks5")
					case "socks":
						schemes = []string{"socks5"}
					}
					if len(schemes) > 1 {
						parallelPlan := plan
						parallelPlan.QuotaBytes = 16 << 20
						post("services", parallelPlan)
					}
					provePublishedProxyTraffic(t, schemes, address, aliceCredential, url.UserPassword(outbound.Username, bobPassword))
					awaitPublishedBudgetsClosed(t, admin, srv.URL, instance.ID)

					verifyClosed := openPublishedProxyStreams(t, schemes, address, aliceCredential)

					entryURL := srv.URL + "/api/users/" + alice.id + "/entries/" + aliceEntryID
					if code, revoked, _ := req(t, admin, http.MethodDelete, entryURL, "", nil); code != http.StatusOK || revoked["deploymentRequired"] == true {
						t.Fatalf("managed proxy revocation required unexpected deployment apply or failed: HTTP %d %v", code, revoked)
					}
					if code, _, _ := req(t, admin, "GET", reveal, "", nil); code != http.StatusNotFound {
						t.Fatalf("revoked Mixed entry reveal returned HTTP %d", code)
					}
					verifyClosed()
					awaitPublishedBudgetsClosed(t, admin, srv.URL, instance.ID)
					provePublishedProxyTraffic(t, schemes, address, url.UserPassword(bobUsername, bobPassword), aliceCredential)
					awaitPublishedBudgetsClosed(t, admin, srv.URL, instance.ID)
					if len(schemes) > 1 {
						post("services", plan)
					}
				}
			}
			if !matched {
				t.Fatal("proxy subscription did not deliver the issued credential through the expected outbound")
			}
		}
		hasPolicyArtifact := false
		for _, artifact := range desired.Artifacts {
			if artifact.Path == "entry-policy.json" {
				hasPolicyArtifact = true
			}
		}
		if !hasPolicyArtifact {
			t.Fatal("managed core missed entry-policy.json enforcement artifact")
		}
		nativeCredential := firstUUID
		if protocol == "shadowsocks" {
			prefix := endpoint.Connection.Password + ":"
			if !strings.HasPrefix(firstUUID, prefix) {
				t.Fatal("delivered credential is missing the endpoint key")
			}
			nativeCredential = strings.TrimPrefix(firstUUID, prefix)
		}
		if !strings.Contains(desired.Artifacts[0].Content, nativeCredential) {
			t.Fatal("managed native configuration did not include Alice's issued credential")
		}
	}
	if managedTrojan {
		bobReveal := srv.URL + "/api/users/" + bob.id + "/entries/" + bobEntryID + "/reveal"
		code, bobEntry, raw := req(t, admin, "GET", bobReveal, "", nil)
		if code != http.StatusOK {
			t.Fatalf("published Trojan Bob credential unavailable: %d %s", code, raw)
		}
		bobPassword := issuedCredential(bobEntry)
		if bobPassword == firstUUID {
			t.Fatal("managed Trojan accounts received the same password")
		}
		clientTarget := render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}
		aliceConfig := assertDownloadedPrincipalKey(t, srv.URL, alice, aliceEntryID, clientTarget, "", firstUUID, bobPassword)
		bobConfig := assertDownloadedPrincipalKey(t, srv.URL, bob, bobEntryID, clientTarget, "", bobPassword, firstUUID)
		for _, config := range []string{aliceConfig, bobConfig} {
			if !strings.Contains(config, `"trojan"`) {
				t.Fatal("published sing-box profile omitted the Trojan endpoint")
			}
		}
		proveManagedPublishedTrojanEntry(t, entryPort, firstUUID, trojanTLS, true)
		aliceBytes := int64(len("published-managed-trojan") * 2)
		awaitPublishedBudgetsClosed(t, admin, srv.URL, instance.ID)
		awaitPublishedUsage(t, alice, srv.URL, aliceBytes, aliceBytes)
		proveManagedPublishedTrojanEntry(t, entryPort, bobPassword, trojanTLS, true)
		bobBytes := int64(len("published-managed-trojan") * 2)
		awaitPublishedBudgetsClosed(t, admin, srv.URL, instance.ID)
		awaitPublishedUsage(t, bob, srv.URL, bobBytes, bobBytes)
		proveManagedPublishedTrojanEntry(t, entryPort, "incorrect-account-password", trojanTLS, false)
		awaitPublishedUsage(t, alice, srv.URL, aliceBytes, aliceBytes)
		awaitPublishedUsage(t, bob, srv.URL, bobBytes, bobBytes)
		return
	}
	if proxyNative || trojanNative || clientNative {
		return
	}
	if !native {
		// A reopened journal can retain its last conformant observation while
		// requiring recovery. The standard driver recovers before reporting, but
		// this representable state is accepted by the scoped observation API.
		for _, hop := range []struct {
			name   string
			report func(bool) error
		}{
			{"entry", func(recovery bool) error {
				report := state
				report.RecoveryRequired = recovery
				return transport.ReportObservation(context.Background(), scope, report)
			}},
			{"transit", func(recovery bool) error {
				report := transitState
				report.RecoveryRequired = recovery
				return transitTransport.ReportObservation(context.Background(), transitScope, report)
			}},
		} {
			t.Run("recovery-required-"+hop.name+"-withholds-published-delivery", func(t *testing.T) {
				if err := hop.report(true); err != nil {
					t.Fatalf("scoped recovery observation rejected: %v", err)
				}
				if code, out, raw := req(t, admin, "GET", srv.URL+"/api/published-routes/published-route/resolve", "", nil); code != 200 || out["status"] == "effective" || out["effective"] != nil {
					t.Errorf("recovery-required hop retained effective public path: %d %s", code, raw)
				}
				if code, _, raw := req(t, admin, "GET", reveal, "", nil); code != 409 {
					t.Errorf("recovery-required hop allowed platform entry delivery: %d %s", code, raw)
				}
				if err := hop.report(false); err != nil {
					t.Fatalf("confirmed recovery observation rejected: %v", err)
				}
				if code, out, raw := req(t, admin, "GET", srv.URL+"/api/published-routes/published-route/resolve", "", nil); code != 200 || out["status"] != "effective" || out["effective"] == nil {
					t.Errorf("confirmed recovery did not restore public path: %d %s", code, raw)
				}
				if code, _, raw := req(t, admin, "GET", reveal, "", nil); code != 200 {
					t.Errorf("confirmed recovery did not restore platform entry delivery: %d %s", code, raw)
				}
			})
		}
	}
	if native {
		provePublishedPrincipalTraffic(t, entryPort, firstUUID, nil)
		expected := float64(len("published-admitted-payload") * 2)
		code, bobEntry, _ := req(t, admin, "GET", srv.URL+"/api/users/"+bob.id+"/entries/"+bobEntryID+"/reveal", "", nil)
		if code != 200 {
			t.Fatalf("batch-issued Bob credential unavailable after apply: HTTP %d", code)
		}
		bobUUID := issuedCredential(bobEntry)
		if bobUUID == "" || bobUUID == firstUUID {
			t.Fatal("batch users do not have distinct UUIDs")
		}
		clientTarget := render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}
		assertDownloadedPrincipalKey(t, srv.URL, alice, aliceEntryID, clientTarget, "", firstUUID, bobUUID)
		assertDownloadedPrincipalKey(t, srv.URL, bob, bobEntryID, clientTarget, "", bobUUID, firstUUID)
		provePublishedPrincipalTraffic(t, entryPort, bobUUID, nil)
		bobUsage := int64(expected)
		awaitPublishedUsage(t, bob, srv.URL, bobUsage, bobUsage)
		if retargetNative {
			var previousGrant httpapi.PublicEntryGrant
			if err := s.TenantGet(alice.id, "platform-entries", aliceEntryID, &previousGrant); err != nil || len(previousGrant.TransitCredentials) != 1 {
				t.Fatalf("read prior transit authorization: %#v %v", previousGrant.TransitCredentials, err)
			}
			_, routeState, _ := req(t, admin, "GET", srv.URL+"/api/published-routes/published-route/resolve", "", nil)
			_, deploymentState, _ := req(t, admin, "GET", srv.URL+"/api/server-deployments/managed-deployment", "", nil)
			retargetInput := map[string]any{
				"replacementEndpointId":      replacementEndpoint.ID,
				"expectedRouteRevision":      routeState["revisionToken"],
				"expectedDeploymentRevision": deploymentState["revisionToken"],
			}
			preview := post("published-routes/published-route/retarget/preview", retargetInput)
			retargetInput["reviewToken"] = preview["reviewToken"]
			retargetInput["operationId"] = "native-transit-retarget"
			retargeted := post("published-routes/published-route/retarget", retargetInput)
			if retargeted["status"] != "draft-saved" {
				t.Fatalf("retarget did not save a draft: %v", retargeted)
			}
			newEnrollment := post("agent/enrollments", map[string]any{"nodeId": host.ID, "instanceId": replacementInstance.ID, "expiresAt": time.Now().Add(time.Hour)})
			var newScope agent.Scope
			newScopeJSON, _ := json.Marshal(newEnrollment["scope"])
			if err := json.Unmarshal(newScopeJSON, &newScope); err != nil {
				t.Fatal(err)
			}
			newTransport, err := agent.NewHTTPTransport(agent.HTTPTransportOptions{BaseURL: srv.URL, Token: newEnrollment["token"].(string), Scope: newScope, RequestTimeout: time.Second, MaxAttempts: 1, Backoff: time.Millisecond, AllowLoopbackHTTP: true})
			if err != nil {
				t.Fatal(err)
			}
			defer newTransport.Close()
			deploymentPath := srv.URL + "/api/server-deployments/managed-deployment"
			opened := openServerDraft(t, admin, deploymentPath)
			// The replacement stock core rejects loopback destinations by
			// default. Allow only the address of this test's local echo server.
			code, draft, _ := req(t, admin, "GET", deploymentPath+"/reveal", "", nil)
			if code != 200 {
				t.Fatalf("read retargeted draft: HTTP %d", code)
			}
			for _, value := range draft["ir"].(map[string]any)["programs"].([]any) {
				program := value.(map[string]any)
				if program["listener"].(map[string]any)["id"] == replacementEndpoint.ID {
					program["destinationPolicy"] = map[string]any{"allowCIDRs": []string{"127.0.0.1/32"}}
				}
			}
			delete(draft, "revisionToken")
			code, _, _ = putAdminRecord(t, admin, deploymentPath, opened["revisionToken"].(string), draft)
			if code != 200 {
				t.Fatalf("set replacement fixture destination policy: HTTP %d", code)
			}
			opened = openServerDraft(t, admin, deploymentPath)
			validated := requireServerValidation(t, admin, deploymentPath, opened["revisionToken"].(string))
			if validated["valid"] != true {
				t.Fatalf("retargeted deployment invalid: %v", validated)
			}
			post("server-deployments/managed-deployment/publish", map[string]any{"operationId": "publish-retargeted-native", "leaseSeconds": 300, "accessAllowed": true, "quotaCertain": true, "expectedFingerprint": validated["fingerprint"]})
			newEntryDesired, err := transport.ReceiveDesired(context.Background(), scope, 0)
			if err != nil || newEntryDesired == nil {
				t.Fatalf("receive retargeted entry config: %v", err)
			}
			newExitDesired, err := newTransport.ReceiveDesired(context.Background(), newScope, 0)
			if err != nil || newExitDesired == nil {
				t.Fatalf("receive replacement exit config: %v", err)
			}
			entryState := applyEntry(t, *newEntryDesired)
			if err := transport.ReportObservation(context.Background(), scope, entryState); err != nil {
				t.Fatal(err)
			}
			newExitState := runPublishedNativeTarget(t, *newExitDesired, newTransport)
			if err := newTransport.ReportObservation(context.Background(), newScope, newExitState); err != nil {
				t.Fatal(err)
			}
			var afterGrant httpapi.PublicEntryGrant
			if err := s.TenantGet(alice.id, "platform-entries", aliceEntryID, &afterGrant); err != nil || len(afterGrant.TransitCredentials) != 1 {
				t.Fatalf("read replacement transit authorization: %#v %v", afterGrant.TransitCredentials, err)
			}
			if afterGrant.TransitCredentials[0].EndpointID != replacementEndpoint.ID || afterGrant.TransitCredentials[0].Credential.UUID == previousGrant.TransitCredentials[0].Credential.UUID {
				t.Fatal("retarget reused the old exit credential or failed to update the user grant")
			}
			if code, entryAfter, raw := req(t, admin, "GET", reveal, "", nil); code != 200 || issuedCredential(entryAfter) != firstUUID {
				t.Fatalf("retarget changed the public entry credential: %d %s", code, raw)
			}
			if code, routeAfter, raw := req(t, admin, "GET", srv.URL+"/api/published-routes/published-route/resolve", "", nil); code != 200 || routeAfter["effective"] == nil || routeAfter["effective"].(map[string]any)["endpointIds"].([]any)[1] != replacementEndpoint.ID {
				t.Fatalf("retargeted exit was not observed as effective: %d %s", code, raw)
			}
			provePublishedPrincipalTraffic(t, entryPort, firstUUID, nil)
			return
		}
		t.Run("batch_revocation_preserves_other_entries", func(t *testing.T) {
			ids := []string{"bob-extra-one", "bob-extra-two"}
			var targets []map[string]string
			var credentials []string
			for _, id := range ids {
				awaitPublishedBudgetsClosed(t, admin, srv.URL, instance.ID)
				code, out, _ := req(t, admin, "GET", srv.URL+"/api/users/"+bob.id+"/entries/"+id+"/reveal", "", nil)
				if code != 200 {
					t.Fatalf("entry %s was not applied: %d", id, code)
				}
				uuid := issuedCredential(out)
				provePublishedPrincipalTraffic(t, entryPort, uuid, nil)
				credentials = append(credentials, uuid)
				targets = append(targets, map[string]string{"accountId": bob.id, "entryId": id, "credentialVersion": "v1"})
			}
			result := post("published-routes/published-route/principals/revoke-batch", map[string]any{"entries": targets})
			if result["count"] != float64(2) || len(result["deploymentIds"].([]any)) != 0 {
				t.Fatal("managed revocation requested a configuration apply")
			}
			for i, id := range ids {
				if code, _, _ := req(t, admin, "GET", srv.URL+"/api/users/"+bob.id+"/entries/"+id+"/reveal", "", nil); code != 404 {
					t.Fatalf("revoked credential is still disclosed: HTTP %d", code)
				}
				checkPublishedPrincipalTraffic(t, entryPort, credentials[i], nil, false)
			}
			awaitPublishedBudgetsClosed(t, admin, srv.URL, instance.ID)
			provePublishedPrincipalTraffic(t, entryPort, bobUUID, nil)
			bobUsage += int64(len(ids)+1) * int64(expected)
		})
		deadline := time.Now().Add(3 * time.Second)
		for {
			code, out, raw := req(t, alice.c, "GET", srv.URL+"/api/me/overview", "", nil)
			if code != 200 {
				t.Fatalf("settled overview %d %s", code, raw)
			}
			usage := out["usage"].(map[string]any)
			if usage["rawBytes"] == expected && usage["weightedBytes"] == expected && out["accountingPending"] == false {
				break
			}
			if !time.Now().Before(deadline) {
				t.Fatalf("native payload did not settle exactly once into canonical quota ledger: %s", raw)
			}
			time.Sleep(20 * time.Millisecond)
		}
		code, entry, raw := req(t, admin, "GET", srv.URL+"/api/users/"+alice.id+"/entries/"+sharedEntryID+"/reveal", "", nil)
		if code != 200 {
			t.Fatalf("second listener on the same core: %d %s", code, raw)
		}
		awaitPublishedBudgetsClosed(t, admin, srv.URL, instance.ID)
		sharedUUID := entry["connection"].(map[string]any)["uuid"].(string)
		provePublishedPrincipalTraffic(t, sharedEntry.Connection.Port, sharedUUID, nil)
		combined := int64(expected) * 2
		awaitPublishedUsage(t, alice, srv.URL, combined, combined)
		awaitPublishedBudgetsClosed(t, admin, srv.URL, instance.ID)
		t.Run("batch_pause_closes_existing_streams_on_both_listeners", func(t *testing.T) {
			parallelPlan := plan
			parallelPlan.QuotaBytes = 16 << 20
			post("services", parallelPlan)
			combined += provePublishedAdmissionToggle(t, func(paused bool) {
				post("users/batch-service-pause", map[string]any{"userIds": []string{alice.id, bob.id}, "paused": paused})
			}, nil,
				publishedBudgetEntry{port: entryPort, uuid: firstUUID},
				publishedBudgetEntry{port: sharedEntry.Connection.Port, uuid: sharedUUID})
			awaitPublishedUsage(t, alice, srv.URL, combined, combined)
			awaitPublishedBudgetsClosed(t, admin, srv.URL, instance.ID)
			post("services", plan)
		})
		if t.Failed() {
			return
		}
		t.Run("batch disable isolates accounts on one core", func(t *testing.T) {
			parallelPlan := plan
			parallelPlan.QuotaBytes = 16 << 20
			post("services", parallelPlan)
			other := domain.User{ID: "other-disabled-account", Name: "Other account", Enabled: true}
			if err := s.PutUser(other); err != nil {
				t.Fatal(err)
			}
			port, stop := startPublishedPauseEcho(t)
			var stopOnce sync.Once
			defer stopOnce.Do(stop)
			const payload = "published-admitted-payload"
			stream, err := openPublishedStream(entryPort, port, bobUUID, payload)
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			combined += provePublishedAdmissionToggle(t, func(restricted bool) {
				post("users/batch-enabled", map[string]any{"userIds": []string{alice.id, other.ID}, "enabled": !restricted})
			}, func() {
				stream.SetDeadline(time.Now().Add(2 * time.Second))
				reply := make([]byte, len(payload))
				if _, err := stream.Write([]byte(payload)); err != nil {
					t.Fatalf("disabling Alice interrupted Bob's existing stream: %v", err)
				}
				if _, err := io.ReadFull(stream, reply); err != nil || string(reply) != payload {
					t.Fatalf("Bob's existing stream did not return the payload: %q %v", reply, err)
				}
				stopOnce.Do(stop)
				stream.Close()
				awaitPublishedBudgetsClosed(t, admin, srv.URL, instance.ID)
				provePublishedPrincipalTraffic(t, entryPort, bobUUID, nil)
			}, publishedBudgetEntry{port: entryPort, uuid: firstUUID},
				publishedBudgetEntry{port: sharedEntry.Connection.Port, uuid: sharedUUID})
			bobUsage += 3 * int64(expected)
			awaitPublishedUsage(t, bob, srv.URL, bobUsage, bobUsage)
			awaitPublishedUsage(t, alice, srv.URL, combined, combined)
			awaitPublishedBudgetsClosed(t, admin, srv.URL, instance.ID)
			post("services", plan)
		})
		if t.Failed() {
			return
		}
		t.Run("finite budget across listeners on one core", func(t *testing.T) {
			exercisePublishedFiniteBudget(t, post, srv.URL, alice, plan, combined,
				publishedBudgetEntry{port: entryPort, uuid: firstUUID},
				publishedBudgetEntry{port: sharedEntry.Connection.Port, uuid: sharedUUID}, func() {
					awaitPublishedUsage(t, bob, srv.URL, bobUsage, bobUsage)
					provePublishedPrincipalTraffic(t, entryPort, bobUUID, nil)
					bobUsage += int64(expected)
					awaitPublishedUsage(t, bob, srv.URL, bobUsage, bobUsage)
				})
		})
		if t.Failed() {
			return
		}
		provePublishedSharedBudget(t, post, srv.URL, admin, alice, plan, host.ID, entryPort, firstUUID, combined+publishedBudgetAllowance)
		provePublishedConnectionLimits(t, post, srv.URL, admin, alice, plan, entryPort, firstUUID)

	}
	if code, _, raw := req(t, bob.c, "GET", reveal, "", nil); code != 403 {
		t.Fatalf("cross account reveal %d %s", code, raw)
	}
	// A mutable public-route draft never changes the last immutable credential.
	route["name"] = "Renamed draft"
	route["publicPort"] = 23456
	_, routeBaseline, _ := req(t, admin, "GET", srv.URL+"/api/published-routes/published-route/resolve", "", nil)
	if code, _, raw := putAdminRecord(t, admin, srv.URL+"/api/published-routes/published-route", routeBaseline["revisionToken"].(string), route); code != 200 {
		t.Fatalf("edit %d %s", code, raw)
	}
	if code, out, raw := req(t, admin, "GET", reveal, "", nil); code != 200 || out["connection"].(map[string]any)["port"] != float64(entryPort) {
		t.Fatalf("draft replaced effective credential %d %s", code, raw)
	}
	if code, out, raw := req(t, admin, "GET", srv.URL+"/api/published-routes/published-route/resolve", "", nil); code != 200 || out["pendingChanges"] != true || out["effective"].(map[string]any)["publicPort"] != float64(entryPort) || out["publicPort"] != float64(23456) {
		t.Fatalf("draft readiness hid the frozen effective address %d %s", code, raw)
	}
	var currentDeployment httpapi.ServerDeployment
	if err := s.Get("server-deployments", deployment.ID, &currentDeployment); err != nil {
		t.Fatal(err)
	}
	draftWithoutEntry := currentDeployment
	draftWithoutEntry.IR.Programs = nil
	for _, program := range currentDeployment.IR.Programs {
		if program.Listener.ID != endpoint.ID {
			draftWithoutEntry.IR.Programs = append(draftWithoutEntry.IR.Programs, program)
		}
	}
	if err := s.Put("server-deployments", deployment.ID, draftWithoutEntry); err != nil {
		t.Fatal(err)
	}
	if code, out, raw := req(t, admin, "GET", srv.URL+"/api/published-routes/published-route/resolve", "", nil); code != 200 || out["status"] != "effective" || out["pendingChanges"] != true || out["effective"].(map[string]any)["publicPort"] != float64(entryPort) {
		t.Fatalf("removing an entry from the saved draft hid the still-applied path: %d %s", code, raw)
	}
	if err := s.Put("server-deployments", deployment.ID, currentDeployment); err != nil {
		t.Fatal(err)
	}
	// Native evidence must include the exact pinned operation, not just revision.
	state.Observed.Identity.OperationID = "unrelated-operation"
	if e = transport.ReportObservation(context.Background(), scope, state); e == nil {
		t.Fatal("mismatched applied identity accepted")
	}
	// A retired version cannot be revived through either provisioning endpoint.
	post("published-routes/published-route/principals", map[string]any{"accountId": alice.id, "entryId": aliceEntryID, "credentialVersion": "v2"})
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/published-routes/published-route/principals", "", map[string]any{"accountId": alice.id, "entryId": aliceEntryID, "credentialVersion": initialCredentialVersion}); code != 409 {
		t.Fatalf("retired managed version revived %d %s", code, raw)
	}
	if code, _, raw := req(t, admin, "GET", reveal, "", nil); code != 409 {
		t.Fatalf("new draft version inherited old apply %d %s", code, raw)
	}
	duplicate := domain.PrincipalCredential{UUID: firstUUID}
	if credentialField == "password" {
		duplicate = domain.PrincipalCredential{Username: firstUsername, Password: strings.TrimPrefix(firstUUID, endpoint.Connection.Password+":")}
	}
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/published-routes/published-route/principals", "", map[string]any{"accountId": alice.id, "entryId": "replacement-entry", "credentialVersion": "v3", "credential": duplicate}); code != 409 {
		t.Fatalf("old native credential revived under a fresh grant/version %d %s", code, raw)
	}
	post("agent/enrollments", map[string]any{"nodeId": host.ID, "instanceId": transitInstance.ID, "expiresAt": time.Now().Add(time.Hour)})
	if code, _, raw := req(t, admin, "GET", srv.URL+"/api/users/"+bob.id+"/entries/"+bobEntryID+"/reveal", "", nil); code != 409 {
		t.Fatalf("replaced transit enrollment inherited stale apply evidence %d %s", code, raw)
	}

	if !native {
		batchPath := srv.URL + "/api/published-routes/published-route/principals/batch"
		entryList := srv.URL + "/api/users/" + alice.id + "/entries"
		_, _, before := req(t, admin, "GET", entryList, "", nil)
		payload := map[string]any{"requestId": "fixture-batch", "accountIds": []string{alice.id, "missing-account"}}
		if code, _, _ := req(t, admin, "POST", batchPath, "", payload); code < 400 || code >= 500 {
			t.Fatalf("invalid batch returned %d", code)
		}
		if _, _, after := req(t, admin, "GET", entryList, "", nil); after != before {
			t.Fatal("invalid batch changed the first user's entries")
		}
		payload["accountIds"] = []string{alice.id, bob.id}
		if code, _, _ := req(t, alice.c, "POST", batchPath, alice.csrf, payload); code != 403 {
			t.Fatalf("tenant batch returned %d", code)
		}
		code, result, _ := req(t, admin, "POST", batchPath, "", payload)
		entries, ok := result["entries"].([]any)
		if code != 201 || !ok || len(entries) != 2 {
			t.Fatalf("batch returned %d with %d results", code, len(entries))
		}
		for i, id := range []string{alice.id, bob.id} {
			entry := entries[i].(map[string]any)
			if entry["accountId"] != id || entry["status"] != "pending-deployment" || entry["entryId"] == "" {
				t.Fatal("batch did not prepare a separate pending entry for each account")
			}
		}
		if entries[0].(map[string]any)["subjectId"] == entries[1].(map[string]any)["subjectId"] {
			t.Fatal("batch accounts share a principal identity")
		}
		if code, _, _ := req(t, admin, "POST", batchPath, "", payload); code != 409 {
			t.Fatalf("repeated batch returned %d", code)
		}
		revokePath := srv.URL + "/api/published-routes/published-route/principals/revoke-batch"
		targets := make([]map[string]any, 0, len(entries))
		for _, item := range entries {
			entry := item.(map[string]any)
			targets = append(targets, map[string]any{"entryId": entry["entryId"], "accountId": entry["accountId"], "credentialVersion": entry["credentialVersion"]})
		}
		revoke := map[string]any{"entries": targets}
		if code, _, _ := req(t, alice.c, "POST", revokePath, alice.csrf, revoke); code != 403 {
			t.Fatalf("tenant revocation returned %d", code)
		}
		_, _, beforeRevoke := req(t, admin, "GET", entryList, "", nil)
		version := targets[1]["credentialVersion"]
		targets[1]["credentialVersion"] = "stale-version"
		if code, _, _ := req(t, admin, "POST", revokePath, "", revoke); code != 409 {
			t.Fatalf("stale batch revocation returned %d", code)
		}
		if _, _, after := req(t, admin, "GET", entryList, "", nil); after != beforeRevoke {
			t.Fatal("stale batch revocation changed the first user's entries")
		}
		targets[1]["credentialVersion"] = version
		for range 2 {
			code, result, _ := req(t, admin, "POST", revokePath, "", revoke)
			if code != 200 || result["count"] != float64(2) {
				t.Fatalf("batch revocation returned %d, count %v", code, result["count"])
			}
			if ids := result["deploymentIds"].([]any); len(ids) != 0 {
				t.Fatal("managed batch revocation requested unexpected deployment rebuild")
			}
		}
		for _, target := range targets {
			code, _, raw := req(t, admin, "GET", srv.URL+"/api/users/"+target["accountId"].(string)+"/entries", "", nil)
			var grants []httpapi.PublicEntryGrant
			if code != 200 || json.Unmarshal([]byte(raw), &grants) != nil {
				t.Fatalf("cannot list revoked entries: HTTP %d", code)
			}
			found := false
			for _, grant := range grants {
				if grant.ID == target["entryId"] && grant.Revoked {
					found = true
				}
			}
			if !found {
				t.Fatal("batch target was not marked revoked")
			}
		}
	}

}

func assertDownloadedSS2022(t *testing.T, url string, owner sessionClient, entry, ownKey, peerKey string) {
	t.Helper()
	for _, target := range []render.Target{
		{AdapterID: "mihomo", Version: render.MihomoVersion},
		{AdapterID: "sing-box", Version: render.SingBoxVersion},
	} {
		assertDownloadedPrincipalKey(t, url, owner, entry, target, "", ownKey, peerKey)
	}
}

// Hold one HTTPS response open over each authenticated proxy tunnel. Reading a
// flushed byte before revocation proves the streams have reached the backend.
func openPublishedProxyStreams(t *testing.T, schemes []string, address string, credential *url.Userinfo) func() {
	t.Helper()
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "a")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(origin.Close)
	ctx, cancel := context.WithTimeout(context.Background(), entrypolicy.RenewInterval+4*time.Second)
	t.Cleanup(cancel)
	streams := map[string]io.ReadCloser{}
	for _, scheme := range schemes {
		transport := origin.Client().Transport.(*http.Transport).Clone()
		t.Cleanup(transport.CloseIdleConnections)
		transport.Proxy = http.ProxyURL(&url.URL{Scheme: scheme, Host: address, User: credential})
		client := &http.Client{Transport: transport}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatalf("open %s stream before Mixed revocation: %v", scheme, err)
		}
		t.Cleanup(func() { response.Body.Close() })
		var data [1]byte
		if _, err = io.ReadFull(response.Body, data[:]); err != nil || data[0] != 'a' {
			t.Fatalf("%s stream did not carry data before Mixed revocation: %v", scheme, err)
		}
		streams[scheme] = response.Body
	}
	return func() {
		t.Helper()
		for scheme, stream := range streams {
			var data [1]byte
			if _, err := stream.Read(data[:]); err == nil || ctx.Err() != nil {
				t.Fatalf("%s stream stayed open after Mixed revocation: %v", scheme, err)
			}
		}
	}
}

func provePublishedProxyTraffic(t *testing.T, schemes []string, address string, allowed, denied *url.Userinfo) {
	t.Helper()
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "published mixed")
	}))
	defer origin.Close()
	for _, scheme := range schemes {
		request := func(credentials *url.Userinfo) (string, error) {
			transport := origin.Client().Transport.(*http.Transport).Clone()
			defer transport.CloseIdleConnections()
			transport.Proxy = http.ProxyURL(&url.URL{Scheme: scheme, Host: address, User: credentials})
			client := &http.Client{Transport: transport, Timeout: time.Second}
			response, err := client.Get(origin.URL)
			if err != nil {
				return "", err
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			return string(body), err
		}
		if _, err := request(denied); err == nil {
			t.Fatalf("%s accepted credentials that should be denied", scheme)
		}
		if body, err := request(allowed); err != nil || body != "published mixed" {
			t.Fatalf("%s failed to use the issued subscription credential: %v", scheme, err)
		}
	}
}

func assertDownloadedPrincipalKey(t *testing.T, url string, owner sessionClient, entry string, target render.Target, endpointKey, ownKey, peerKey string) string {
	t.Helper()
	id := "principal-" + strings.NewReplacer("/", "-", " ", "-").Replace(target.AdapterID)
	profile := httpapi.Profile{ID: id, Name: id, Target: target, Mode: render.FullConfig,
		PlatformEntryIDs: []string{entry}, IR: domain.ClientProfileIR{
			SchemaVersion: "1.0", DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: entry},
			Endpoints: []domain.ClientEndpoint{{ID: "external", Name: "External", Origin: "imported",
				Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.11", Port: 1080}}},
		}}
	if code, _, raw := req(t, owner.c, "POST", url+"/api/me/profiles", owner.csrf, profile); code != 200 {
		t.Fatalf("prepare %s principal profile: HTTP %d %s", target.AdapterID, code, raw)
	}
	code, out, _ := req(t, owner.c, "POST", url+"/api/me/outputs", owner.csrf,
		map[string]string{"id": id, "name": id, "profileId": id})
	if code != 201 {
		t.Fatalf("publish %s principal output: HTTP %d (%v)", target.AdapterID, code, out["detail"])
	}
	feedPath, ok := out["feedPath"].(string)
	if !ok || feedPath == "" {
		t.Fatal("missing principal subscription download path")
	}
	code, _, body := req(t, http.DefaultClient, "GET", url+feedPath, "", nil)
	if code != 200 || !strings.Contains(body, ownKey) || strings.Contains(body, peerKey) || (endpointKey != "" && !strings.Contains(body, endpointKey)) {
		t.Fatalf("%s subscription did not contain exactly the intended principal credential: HTTP %d", target.AdapterID, code)
	}
	return body
}

func assertDownloadedECH(t *testing.T, url string, owner sessionClient, pemConfig, base64Config, privateKey string) {
	t.Helper()
	for _, target := range []render.Target{
		{AdapterID: "mihomo", Version: render.MihomoVersion},
		{AdapterID: "sing-box", Version: render.SingBoxVersion},
	} {
		t.Run("download-ECH-"+target.AdapterID, func(t *testing.T) {
			id := "ech-" + target.AdapterID
			profile := httpapi.Profile{ID: id, Name: id, Target: target, Mode: render.FullConfig,
				PlatformEntryIDs: []string{"alice-entry"}, IR: domain.ClientProfileIR{
					SchemaVersion: "1.0", DefaultAction: domain.ActionRef{Kind: "endpoint", Ref: "alice-entry"},
					Endpoints: []domain.ClientEndpoint{{ID: "external", Name: "External", Origin: "imported",
						Connection: domain.Connection{Protocol: "socks", Host: "192.0.2.11", Port: 1080}}},
				}}
			if code, _, raw := req(t, owner.c, "POST", url+"/api/me/profiles", owner.csrf, profile); code != 200 {
				t.Fatalf("prepare ECH profile: %d %s", code, raw)
			}
			code, out, raw := req(t, owner.c, "POST", url+"/api/me/outputs", owner.csrf,
				map[string]string{"id": id, "name": id, "profileId": id})
			if code != 201 {
				t.Fatalf("publish ECH output: %d %s", code, raw)
			}
			feedPath, ok := out["feedPath"].(string)
			if !ok || feedPath == "" {
				t.Fatal("missing ECH subscription download path")
			}
			code, _, body := req(t, http.DefaultClient, "GET", url+feedPath, "", nil)
			if code != 200 || strings.Contains(body, "ECH KEYS") || strings.Contains(body, privateKey) {
				t.Fatalf("subscription download failed or exposed key material: %d", code)
			}
			expected := []string{base64Config}
			if target.AdapterID == "sing-box" {
				expected = strings.Split(strings.TrimSpace(pemConfig), "\n")
			}
			for _, fragment := range expected {
				if !strings.Contains(body, fragment) {
					t.Fatal("subscription did not preserve the public ECH configuration")
				}
			}
		})
	}
}
