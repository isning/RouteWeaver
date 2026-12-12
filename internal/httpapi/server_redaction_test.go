package httpapi_test

import (
	"encoding/base64"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"strings"
	"testing"
)

func TestServerInventoryAndDeploymentSecretsRequireExplicitAdminReveal(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	tenant := inviteClient(t, s, srv, "summary-reader")
	endpoint := domain.ManagedEndpoint{ID: "entry-redaction", InstanceID: "instance-redaction", Name: "Masked listener", Authentication: "principals", Connection: domain.Connection{Host: "127.0.0.1", Port: 1080, Protocol: "socks"}}
	ir := domain.ServerDeploymentIR{ID: "deployment-redaction", SchemaVersion: "1.0", Programs: []domain.ServerProgram{{Listener: endpoint, TLS: &domain.ServerTLSOptions{PrivateKeyPEM: "secret-server-pem", CertificatePEM: "secret-certificate-fixture", Reality: &domain.ServerRealityOptions{PrivateKey: "secret-reality-key", ShortIDs: []string{"secret-reality-id"}}}}}}
	endpoint.Connection.Transport = &domain.TransportOptions{Type: "ws", Headers: map[string]string{"X-Token": "secret-transport-header"}}
	ir.Programs[0].Listener = endpoint
	ir.Programs[0].Connectors = []domain.ServerConnector{{ID: "ssh", Connection: domain.Connection{
		Protocol: "ssh", SSHPrivateKey: "secret-ssh-key", SSHPrivateKeyPassphrase: "secret-ssh-passphrase",
	}}, {ID: "openconnect", Connection: domain.Connection{Protocol: "openconnect", Host: "vpn.example", Port: 443}, OpenConnect: &domain.OpenConnectOptions{
		Server: "https://vpn.example/", Username: "secret-openconnect-user", Password: "secret-openconnect-password", Cookie: "secret-openconnect-cookie",
		Token:       &domain.OpenConnectTokenOptions{Mode: "totp", Secret: "secret-openconnect-token", PIN: "secret-openconnect-pin"},
		FormEntries: []domain.OpenConnectFormEntry{{SubmissionKey: "otp", Value: "secret-openconnect-form-value"}},
	}}}
	if e := s.Put("managed-endpoints", endpoint.ID, endpoint); e != nil {
		t.Fatal(e)
	}
	if e := s.Put("server-deployments", ir.ID, httpapi.ServerDeployment{ID: ir.ID, Name: "Secret fixture", IR: ir}); e != nil {
		t.Fatal(e)
	}
	for _, item := range []struct{ kind, id string }{{"managed-endpoints", endpoint.ID}, {"server-deployments", ir.ID}} {
		for _, suffix := range []string{"", "/" + item.id} {
			code, _, raw := req(t, admin, "GET", srv.URL+"/api/"+item.kind+suffix, "", nil)
			if code != 200 || strings.Contains(raw, "secret-") {
				t.Fatalf("summary leaked or failed %d %s", code, raw)
			}
		}
		code, _, raw := req(t, admin, "GET", srv.URL+"/api/"+item.kind+"/"+item.id+"/reveal", "", nil)
		revealMissing := !strings.Contains(raw, "secret-transport-header")
		if item.kind == "server-deployments" {
			revealMissing = revealMissing || !strings.Contains(raw, "secret-openconnect-password") || !strings.Contains(raw, "secret-openconnect-cookie") || !strings.Contains(raw, "secret-openconnect-token") || !strings.Contains(raw, "secret-openconnect-form-value")
		}
		if code != 200 || revealMissing {
			t.Fatalf("explicit reveal failed %d %s", code, raw)
		}
		code, _, _ = req(t, tenant.c, "GET", srv.URL+"/api/"+item.kind+"/"+item.id+"/reveal", "", nil)
		if code != 403 {
			t.Fatalf("tenant can reveal admin secret: %d", code)
		}
	}
	var unchanged httpapi.ServerDeployment
	if e := s.Get("server-deployments", ir.ID, &unchanged); e != nil || unchanged.IR.Programs[0].TLS.PrivateKeyPEM != "secret-server-pem" {
		t.Fatal("summary mutated stored TLS key")
	}
}

func TestServerEndpointDeploymentSaveReadAndSecretProjection(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	instance := domain.CoreInstance{ID: "openconnect-core", HostID: "openconnect-host", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	listener := domain.ManagedEndpoint{ID: "openconnect-listener", InstanceID: instance.ID, Name: "Local entry", Authentication: "principals", Connection: domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: 1098}}
	if err := s.Put("core-instances", instance.ID, instance); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("managed-endpoints", listener.ID, listener); err != nil {
		t.Fatal(err)
	}
	ir := domain.ServerDeploymentIR{ID: "openconnect-deployment", SchemaVersion: "1.0", TopologyRevision: "openconnect-fixture-1", Programs: []domain.ServerProgram{{
		Instance: instance, Listener: listener, DefaultAction: domain.ActionRef{Kind: "forward", Ref: "corp-vpn"},
		Principals: []domain.ServerPrincipal{{SubjectID: "sub-openconnect", AccountID: "acct-1", RouteID: "route-1", CredentialVersion: "v1", PolicyRevision: "openconnect-fixture-1", CycleID: "uncycled", Credential: domain.PrincipalCredential{Username: "sub-openconnect", Password: "fixture-socks-password"}, Action: domain.ActionRef{Kind: "forward", Ref: "corp-vpn"}}},
		Connectors: []domain.ServerConnector{{ID: "corp-vpn", Connection: domain.Connection{Protocol: "openconnect", Host: "vpn.example", Port: 443}, TCP: &domain.ListenerTCPOptions{KeepAliveIdleSeconds: 10}, ConnectTimeoutSeconds: 20, OpenConnect: &domain.OpenConnectOptions{
			Server: "https://vpn.example/remote", Flavor: "gp", Username: "fixture-user", Password: "fixture-openconnect-password", Cookie: "fixture-openconnect-cookie",
			NetworkStrategy: "hybrid", NetworkType: []string{"wifi"}, FallbackNetworkType: []string{"ethernet"}, FallbackDelay: "300ms",
			DomainResolver: &domain.OpenVPNDomainResolver{Server: "rw-system-dns", Timeout: "1s", Strategy: "prefer_ipv4"},
		}}, {ID: "tailnet", Connection: domain.Connection{Protocol: "tailscale"}, Tailscale: &domain.TailscaleEndpointOptions{AuthKey: "fixture-tailscale-auth"}}},
	}}}
	code, _, raw := req(t, admin, "POST", srv.URL+"/api/server-deployments", "", map[string]any{"id": ir.ID, "name": "OpenConnect fixture", "ir": ir})
	if code != 200 {
		t.Fatalf("save OpenConnect deployment: %d %s", code, raw)
	}
	code, _, raw = req(t, admin, "GET", srv.URL+"/api/server-deployments/"+ir.ID, "", nil)
	if code != 200 || strings.Contains(raw, "fixture-openconnect-password") || strings.Contains(raw, "fixture-openconnect-cookie") || strings.Contains(raw, "fixture-tailscale-auth") || !strings.Contains(raw, `"connectTimeoutSeconds":20`) || !strings.Contains(raw, `"keepAliveIdleSeconds":10`) || !strings.Contains(raw, `"networkStrategy":"hybrid"`) || !strings.Contains(raw, `"fallbackNetworkType":["ethernet"]`) || !strings.Contains(raw, `"domainResolver":{"server":"rw-system-dns"`) {
		t.Fatalf("deployment summary leaked endpoint credentials: %d %s", code, raw)
	}
	code, _, raw = req(t, admin, "GET", srv.URL+"/api/server-deployments/"+ir.ID+"/reveal", "", nil)
	if code != 200 || !strings.Contains(raw, "fixture-openconnect-password") || !strings.Contains(raw, "fixture-openconnect-cookie") || !strings.Contains(raw, "fixture-tailscale-auth") {
		t.Fatalf("saved endpoint settings were not available in admin reveal: %d %s", code, raw)
	}
	opened := openServerDraft(t, admin, srv.URL+"/api/server-deployments/"+ir.ID)
	code, validation, raw := validateOpenedServer(t, admin, srv.URL+"/api/server-deployments/"+ir.ID, opened["revisionToken"].(string))
	if code != 200 || validation["valid"] != true {
		t.Fatalf("saved endpoint deployment failed API validation: %d %s", code, raw)
	}
}

func TestXHTTPAndFinalMaskListenerSettingsPersistThroughInventoryAPI(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	instance := domain.CoreInstance{ID: "xhttp-core", HostID: "xhttp-host", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	if err := s.Put("core-instances", instance.ID, instance); err != nil {
		t.Fatal(err)
	}
	endpoint := domain.ManagedEndpoint{ID: "xhttp-listener", InstanceID: instance.ID, Name: "XHTTP listener", Authentication: "principals", Connection: domain.Connection{
		Host: "0.0.0.0", Port: 18443, Protocol: "vless",
		TLS: &domain.TLSOptions{Enabled: true, ServerName: "cover.example"},
		Transport: &domain.TransportOptions{Type: "xhttp", Path: "/split", Mode: "packet-up",
			FinalMask:            &domain.FinalMaskOptions{TCP: []domain.FinalMaskMask{{Type: "xmc", Settings: map[string]any{"password": "fixture-finalmask-password", "hostname": "game.example"}}}},
			XHTTPPaddingObfsMode: true, XHTTPPaddingKey: "x_padding", XHTTPPaddingHeader: "X-Padding", XHTTPPaddingPlacement: "queryInHeader", XHTTPPaddingMethod: "repeat-x",
			XHTTPSessionIDPlacement: "query", XHTTPSessionIDKey: "sid", XHTTPSessionIDTable: "Base62", XHTTPSessionIDLength: &domain.XHTTPRange{From: 8, To: 16},
			XHTTPSeqPlacement: "header", XHTTPSeqKey: "x-seq", XHTTPUplinkDataPlacement: "cookie", XHTTPUplinkDataKey: "up",
		},
	}}
	code, _, raw := req(t, admin, "POST", srv.URL+"/api/managed-endpoints", "", endpoint)
	if code != 200 {
		t.Fatalf("save XHTTP listener: %d %s", code, raw)
	}
	code, _, raw = req(t, admin, "GET", srv.URL+"/api/managed-endpoints/"+endpoint.ID, "", nil)
	for _, value := range []string{`"type":"xhttp"`, `"xhttpSessionIDPlacement":"query"`, `"xhttpSessionIDLength":{"from":8,"to":16}`, `"xhttpSeqKey":"x-seq"`, `"xhttpUplinkDataPlacement":"cookie"`, `"finalMask":{"tcp":[{"settings":{"hostname":"game.example"},"type":"xmc"}]}`} {
		if code != 200 || !strings.Contains(raw, value) {
			t.Fatalf("listener API omitted persisted XHTTP or FinalMask setting %s: %d %s", value, code, raw)
		}
	}
	if strings.Contains(raw, "fixture-finalmask-password") {
		t.Fatal("listener summary leaked the FinalMask password")
	}
	code, _, raw = req(t, admin, "GET", srv.URL+"/api/managed-endpoints/"+endpoint.ID+"/reveal", "", nil)
	if code != 200 || !strings.Contains(raw, "fixture-finalmask-password") {
		t.Fatalf("explicit reveal omitted saved FinalMask: %d %s", code, raw)
	}
}

func TestShadowTLSListenerCreateAndReveal(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	instance := domain.CoreInstance{ID: "shadow-core", HostID: "shadow-host", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	if err := s.Put("core-instances", instance.ID, instance); err != nil {
		t.Fatal(err)
	}
	endpoint := domain.ManagedEndpoint{ID: "shadow-entry", InstanceID: instance.ID, Name: "Wrapped entry",
		Authentication: "principals",
		Connection:     domain.Connection{Host: "127.0.0.1", Port: 8443, Protocol: "shadowsocks", Method: "2022-blake3-aes-128-gcm", Password: base64.StdEncoding.EncodeToString(make([]byte, 16))},
		ShadowTLS:      &domain.ShadowTLSListener{Version: 3, HandshakeHost: "cover.example", HandshakePort: 443, Password: "fixture-outer", Strict: true}}
	url := srv.URL + "/api/managed-endpoints"
	endpoint.ShadowTLS.HandshakeTargets = []domain.ShadowTLSHandshakeTarget{
		{ServerName: "alt.example", Host: "cover-alt.example", Port: 443},
		{ServerName: "ALT.example", Host: "other.example", Port: 443},
	}
	if code, _, _ := req(t, admin, "POST", url, "", endpoint); code < 400 || code >= 500 {
		t.Fatalf("duplicate SNI names returned HTTP %d", code)
	}
	endpoint.ShadowTLS.HandshakeTargets = endpoint.ShadowTLS.HandshakeTargets[:1]
	endpoint.ShadowTLS.WildcardSNI = "all"
	endpoint.ShadowTLS.HandshakeHost, endpoint.ShadowTLS.HandshakePort = "", 0
	endpoint.ShadowTLS.Version = 2
	if code, _, _ := req(t, admin, "POST", url, "", endpoint); code < 400 || code >= 500 {
		t.Fatalf("wildcard SNI with v2 returned HTTP %d", code)
	}
	endpoint.ShadowTLS.Version = 3
	code, _, raw := req(t, admin, "POST", url, "", endpoint)
	if code < 200 || code >= 300 {
		t.Fatalf("create wrapped listener: %d %s", code, raw)
	}
	code, _, raw = req(t, admin, "GET", url+"/"+endpoint.ID, "", nil)
	if code != 200 || !strings.Contains(raw, `"wildcardSni":"all"`) || !strings.Contains(raw, "cover-alt.example") || strings.Contains(raw, "fixture-outer") {
		t.Fatalf("summary must retain public settings and redact both credentials: %d", code)
	}
	code, _, raw = req(t, admin, "GET", url+"/"+endpoint.ID+"/reveal", "", nil)
	if code != 200 || !strings.Contains(raw, "fixture-outer") {
		t.Fatalf("reveal omitted protected listener settings: %d", code)
	}
}

func TestSingBoxAdvancedSecretsRedactedAndRevealed(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	tenant := inviteClient(t, s, srv, "singbox-advanced-reader")
	instance := domain.CoreInstance{ID: "sb-secret-core", HostID: "sb-secret-host", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	if err := s.Put("core-instances", instance.ID, instance); err != nil {
		t.Fatal(err)
	}
	acmeEndpoint := domain.ManagedEndpoint{
		ID:         "hy2-realm-acme-entry",
		InstanceID: instance.ID,
		Name:       "Hysteria2 Realm ACME",
		Connection: domain.Connection{
			Protocol: "hysteria2",
			Host:     "0.0.0.0",
			Port:     18443,
			Password: "synthetic-hy2-password",
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "edge.example"},
		},
		Hysteria2: &domain.Hysteria2ListenerOptions{
			Realm: &domain.Hysteria2InboundRealm{
				ServerURL: "https://realm.example",
				Token:     "synthetic-realm-token",
			},
		},
		TLSCertificateProviderConfig: &domain.TLSCertificateProviderConfig{
			Type:       "acme",
			Domain:     []string{"edge.example"},
			Email:      "ops@example.com",
			Provider:   "letsencrypt",
			AccountKey: "synthetic-acme-account-key",
			ExternalAccount: &domain.ACMEExternalAccountOptions{
				KeyID:  "eab-key-fixture",
				MACKey: "synthetic-eab-mac-key",
			},
			DNS01Challenge: &domain.ACMEDNS01ChallengeOptions{
				Provider:        "alidns",
				AccessKeyID:     "ak-fixture",
				AccessKeySecret: "synthetic-access-secret",
				SecurityToken:   "synthetic-sts-token",
				APIToken:        "synthetic-api-token",
				ZoneToken:       "synthetic-zone-token",
				Password:        "synthetic-dns-password",
			},
		},
	}
	ssEndpoint := domain.ManagedEndpoint{
		ID:         "ss-dest-cf-entry",
		InstanceID: instance.ID,
		Name:       "SS CF",
		Connection: domain.Connection{
			Protocol: "shadowsocks",
			Host:     "0.0.0.0",
			Port:     18388,
			Method:   "2022-blake3-aes-128-gcm",
			Password: "synthetic-ss-server-psk",
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "cf.example"},
		},
		TLSCertificateProviderConfig: &domain.TLSCertificateProviderConfig{
			Type:        "cloudflare-origin-ca",
			Domain:      []string{"cf.example"},
			OriginCAKey: "synthetic-origin-ca-key",
		},
	}
	ir := domain.ServerDeploymentIR{
		ID:               "sb-advanced-secret-deployment",
		SchemaVersion:    "1.0",
		TopologyRevision: "sb-advanced-secret-r1",
		Programs: []domain.ServerProgram{
			{Instance: instance, Listener: acmeEndpoint, DefaultAction: domain.ActionRef{Kind: "direct"}},
			{Instance: instance, Listener: ssEndpoint, DefaultAction: domain.ActionRef{Kind: "direct"}},
		},
	}
	if err := s.Put("managed-endpoints", acmeEndpoint.ID, acmeEndpoint); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("managed-endpoints", ssEndpoint.ID, ssEndpoint); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("server-deployments", ir.ID, httpapi.ServerDeployment{ID: ir.ID, Name: "SingBox advanced secrets", IR: ir}); err != nil {
		t.Fatal(err)
	}

	secrets := []string{
		"synthetic-realm-token",
		"synthetic-acme-account-key",
		"synthetic-eab-mac-key",
		"synthetic-access-secret",
		"synthetic-sts-token",
		"synthetic-api-token",
		"synthetic-zone-token",
		"synthetic-dns-password",
		"synthetic-origin-ca-key",
	}

	for _, path := range []string{
		"/api/managed-endpoints",
		"/api/managed-endpoints/" + acmeEndpoint.ID,
		"/api/managed-endpoints/" + ssEndpoint.ID,
		"/api/server-deployments/" + ir.ID,
	} {
		code, _, raw := req(t, admin, "GET", srv.URL+path, "", nil)
		if code != 200 {
			t.Fatalf("summary %s failed: %d %s", path, code, raw)
		}
		for _, secret := range secrets {
			if strings.Contains(raw, secret) {
				t.Fatalf("summary %s leaked %q: %s", path, secret, raw)
			}
		}
	}

	for _, item := range []struct {
		path   string
		expect []string
	}{
		{
			path: "/api/managed-endpoints/" + acmeEndpoint.ID + "/reveal",
			expect: []string{
				"synthetic-realm-token",
				"synthetic-acme-account-key",
				"synthetic-eab-mac-key",
				"synthetic-access-secret",
				"synthetic-sts-token",
				"synthetic-api-token",
				"synthetic-zone-token",
				"synthetic-dns-password",
			},
		},
		{
			path:   "/api/managed-endpoints/" + ssEndpoint.ID + "/reveal",
			expect: []string{"synthetic-origin-ca-key"},
		},
		{
			path:   "/api/server-deployments/" + ir.ID + "/reveal",
			expect: secrets,
		},
	} {
		code, _, raw := req(t, admin, "GET", srv.URL+item.path, "", nil)
		if code != 200 {
			t.Fatalf("admin reveal %s failed: %d %s", item.path, code, raw)
		}
		for _, want := range item.expect {
			if !strings.Contains(raw, want) {
				t.Fatalf("admin reveal %s missing %q: %s", item.path, want, raw)
			}
		}
		tenantCode, _, _ := req(t, tenant.c, "GET", srv.URL+item.path, "", nil)
		if tenantCode != 403 {
			t.Fatalf("tenant could reveal %s: HTTP %d", item.path, tenantCode)
		}
	}
}

func TestSingBoxCertificateProviderEndpointAndDeploymentValidation(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	instance := domain.CoreInstance{ID: "sb-cert-core", HostID: "sb-cert-host", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	if err := s.Put("core-instances", instance.ID, instance); err != nil {
		t.Fatal(err)
	}

	validEndpoint := domain.ManagedEndpoint{
		ID:             "cf-provider-entry",
		InstanceID:     instance.ID,
		Name:           "CF Origin CA Listener",
		Authentication: "principals",
		Connection: domain.Connection{
			Protocol: "vless",
			Host:     "0.0.0.0",
			Port:     18443,
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "edge.example"},
		},
		TLSCertificateProviderConfig: &domain.TLSCertificateProviderConfig{
			Type:        "cloudflare-origin-ca",
			Domain:      []string{"edge.example"},
			OriginCAKey: "synthetic-origin-ca-key",
		},
	}
	code, _, raw := req(t, admin, "POST", srv.URL+"/api/managed-endpoints", "", validEndpoint)
	if code != 200 {
		t.Fatalf("create provider endpoint without certificateId: %d %s", code, raw)
	}

	conflictingEndpoint := validEndpoint
	conflictingEndpoint.ID = "cf-provider-conflict"
	conflictingEndpoint.CertificateID = "cert_conflict"
	conflictingEndpoint.TLSCertificateProvider = "shared-cf"
	conflictingEndpoint.TLSCertificateProviderConfig = nil
	if code, _, raw = req(t, admin, "POST", srv.URL+"/api/managed-endpoints", "", conflictingEndpoint); code < 400 || code >= 500 {
		t.Fatalf("endpoint setting both certificateId and tlsCertificateProvider succeeded: %d %s", code, raw)
	}

	ir := domain.ServerDeploymentIR{
		ID:               "cf-provider-deployment",
		SchemaVersion:    "1.0",
		TopologyRevision: "cf-provider-r1",
		Programs: []domain.ServerProgram{{
			Instance:      instance,
			Listener:      validEndpoint,
			Principals:    []domain.ServerPrincipal{{SubjectID: "sub-cert", AccountID: "acct-1", RouteID: "route-1", CredentialVersion: "v1", PolicyRevision: "cf-provider-r1", CycleID: "uncycled", Credential: domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"}, Action: domain.ActionRef{Kind: "direct"}}},
			DefaultAction: domain.ActionRef{Kind: "direct"},
		}},
	}
	code, _, raw = req(t, admin, "POST", srv.URL+"/api/server-deployments", "", map[string]any{"id": ir.ID, "name": "Provider deployment", "ir": ir})
	if code != 200 {
		t.Fatalf("save provider deployment without certificateIds: %d %s", code, raw)
	}
	opened := openServerDraft(t, admin, srv.URL+"/api/server-deployments/"+ir.ID)
	code, checked, raw := validateOpenedServer(t, admin, srv.URL+"/api/server-deployments/"+ir.ID, opened["revisionToken"].(string))
	artifacts, _ := checked["artifacts"].([]any)
	content := ""
	if len(artifacts) > 0 {
		artifact, _ := artifacts[0].(map[string]any)
		content, _ = artifact["content"].(string)
	}
	if code != 200 || checked["valid"] != true || !strings.Contains(content, `"certificate_provider"`) || strings.Contains(content, "synthetic-origin-ca-key") {
		t.Fatalf("provider deployment validation failed or leaked key: %d %s", code, raw)
	}
}
