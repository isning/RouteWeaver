package httpapi_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
)

func TestPlatformCertificatesAreReusableWithoutReturningPrivateKeys(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	user := inviteClient(t, s, srv, "certificate-reader")
	path := srv.URL + "/api/server-tls-certificates"
	if code, _, _ := req(t, user.c, "GET", path, "", nil); code != 403 {
		t.Fatalf("ordinary user accessed platform certificates: %d", code)
	}

	material, _ := publishedSyntheticTLS(t)
	program := domain.ServerProgram{
		Instance: domain.CoreInstance{ID: "core", HostID: "host", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
		Listener: domain.ManagedEndpoint{ID: "entry", InstanceID: "core", Name: "Entry", Authentication: "principals", Connection: domain.Connection{
			Protocol: "trojan", Host: "127.0.0.1", Port: 443,
			TLS: &domain.TLSOptions{Enabled: true, ServerName: "tls-entry.example"},
		}},
		TLS:        material,
		Principals: []domain.ServerPrincipal{{SubjectID: "certificate-subject", AccountID: user.id, RouteID: "certificate-route", CredentialVersion: "v1", Credential: domain.PrincipalCredential{Password: "synthetic-password"}, Action: domain.ActionRef{Kind: "direct"}}},
	}
	source := httpapi.ServerDeployment{ID: "certificate-source", Name: "Existing path", IR: domain.ServerDeploymentIR{TopologyRevision: "v1", Programs: []domain.ServerProgram{program}}}
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/server-deployments", "", source); code != 200 {
		t.Fatalf("save source deployment: %d %s", code, raw)
	}
	code, _, raw := req(t, admin, "GET", path, "", nil)
	var certs []struct {
		ID        string    `json:"id"`
		Name      string    `json:"name"`
		DNSNames  []string  `json:"dnsNames"`
		ValidFrom time.Time `json:"validFrom"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	if code != 200 || strings.Contains(raw, "PEM") || strings.Contains(raw, "BEGIN") ||
		json.Unmarshal([]byte(raw), &certs) != nil || len(certs) != 1 || certs[0].Name != "tls-entry.example" || len(certs[0].DNSNames) != 1 || certs[0].DNSNames[0] != "tls-entry.example" {
		t.Fatal("unexpected certificate catalog or exposed material")
	}

	now := time.Now()
	if !certs[0].ValidFrom.Before(now) || !certs[0].ExpiresAt.After(now) {
		t.Fatal("certificate catalog did not preserve the leaf validity window")
	}

	target := source
	target.ID = "certificate-target"
	target.IR.Programs = []domain.ServerProgram{program}
	target.IR.Programs[0].TLS = nil
	draft := struct {
		httpapi.ServerDeployment
		CertificateIDs map[string]string `json:"certificateIds"`
	}{target, map[string]string{"entry": "missing"}}
	if code, _, _ := req(t, admin, "POST", srv.URL+"/api/server-deployments", "", draft); code != 409 {
		t.Fatalf("missing certificate did not block save: %d", code)
	}
	draft.CertificateIDs["entry"] = certs[0].ID
	code, _, raw = req(t, admin, "POST", srv.URL+"/api/server-deployments", "", draft)
	if code != 200 || strings.Contains(raw, "BEGIN") {
		t.Fatal("certificate reuse failed or leaked material")
	}
	var saved httpapi.ServerDeployment
	if err := s.Get("server-deployments", target.ID, &saved); err != nil {
		t.Fatal(err)
	}
	selected := saved.IR.Programs[0].TLS
	if selected == nil || selected.CertificatePEM != material.CertificatePEM || selected.PrivateKeyPEM != material.PrivateKeyPEM {
		t.Fatal("selected pair was not incorporated into the saved path")
	}
	var retained json.RawMessage
	if err := s.Get("server-tls-certificates", certs[0].ID, &retained); err != nil {
		t.Fatal("certificate was not retained for subsequent use")
	}

	other, _ := publishedSyntheticTLS(t)
	chainEnd := now.Add(5 * time.Minute).UTC().Truncate(time.Second)
	chainMember, _, _ := publishedSyntheticTLSWithValidity(t, now.Add(-time.Hour), chainEnd)
	other.CertificatePEM += chainMember.CertificatePEM
	code, uploaded, raw := req(t, admin, "POST", path, "", map[string]string{
		"certificatePem": other.CertificatePEM, "privateKeyPem": other.PrivateKeyPEM,
	})
	if code != 201 || strings.Contains(raw, "BEGIN") {
		t.Fatal("certificate upload failed or leaked material")
	}
	if uploaded["expiresAt"] != chainEnd.Format(time.RFC3339) {
		t.Fatalf("catalog expiration did not include the chain: %v", uploaded["expiresAt"])
	}
	target.ID = "endpoint-certificate"
	target.IR.Programs[0].Listener.CertificateID = uploaded["id"].(string)
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/hosts", "", domain.Host{ID: "host", Name: "Host", Address: "127.0.0.1"}); code != 200 {
		t.Fatalf("host fixture: %d %s", code, raw)
	}
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/core-instances", "", program.Instance); code != 200 {
		t.Fatalf("instance fixture: %d %s", code, raw)
	}
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/managed-endpoints", "", target.IR.Programs[0].Listener); code != 200 {
		t.Fatalf("endpoint with platform certificate: %d %s", code, raw)
	}
	target.IR.Programs[0].TLS = material
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/server-deployments", "", target); code != 200 {
		t.Fatalf("draft with endpoint certificate: %d %s", code, raw)
	}
	if err := s.Get("server-deployments", target.ID, &saved); err != nil {
		t.Fatal(err)
	}
	if tls := saved.IR.Programs[0].TLS; tls == nil || tls.CertificatePEM != other.CertificatePEM || tls.PrivateKeyPEM != other.PrivateKeyPEM {
		t.Fatal("deployment did not use the endpoint certificate")
	}

}

func TestDeploymentChecksRejectCertificateOutsideValidityWindow(t *testing.T) {
	f := newVLESSFleetFixtureWithTLS(t, &domain.TLSOptions{Enabled: true, ServerName: "tls-entry.example"})
	var draft httpapi.ServerDeployment
	if err := f.s.Get("server-deployments", f.in.DeploymentID, &draft); err != nil {
		t.Fatal(err)
	}
	entry := &draft.IR.Programs[0]
	now := time.Now()
	url := f.srv.URL + "/api/server-deployments/" + draft.ID
	admin := operatorClient()
	for _, scenario := range []struct {
		label      string
		from, to   time.Time
		diagnostic string
	}{
		{"expired", now.Add(-2 * time.Hour), now.Add(-time.Hour), "已过期"},
		{"future", now.Add(time.Minute), now.Add(time.Hour), "尚未生效"},
		{"valid", now.Add(-time.Minute), now.Add(time.Hour), ""},
	} {
		t.Run(scenario.label, func(t *testing.T) {
			entry.TLS, _, _ = publishedSyntheticTLSWithValidity(t, scenario.from, scenario.to)
			saved := f.saveDeployment(t, draft)
			review := requireServerValidation(t, admin, url, saved["revisionToken"].(string))
			if scenario.diagnostic == "" {
				if review["valid"] != true {
					t.Fatalf("valid certificate did not pass review: %v", review["diagnostics"])
				}
				return
			}
			diagnostics, _ := review["diagnostics"].([]any)
			if review["valid"] == true || len(diagnostics) != 1 || !strings.Contains(diagnostics[0].(string), scenario.diagnostic) {
				t.Fatalf("invalid certificate was not reported: %v", diagnostics)
			}
			status, _, raw := req(t, admin, "POST", f.srv.URL+"/api/admin/fleet-batches/preview", "", f.in)
			if status != 422 || !strings.Contains(raw, scenario.diagnostic) || strings.Contains(raw, "BEGIN") {
				t.Fatalf("batch preview returned %d without the certificate status: %s", status, raw)
			}
		})
	}
	entry.TLS, _, _ = publishedSyntheticTLSWithValidity(t, now.Add(-time.Minute), now.Add(time.Hour))
	chainMember, _, _ := publishedSyntheticTLSWithValidity(t, now.Add(-2*time.Hour), now.Add(-time.Hour))
	entry.TLS.CertificatePEM += chainMember.CertificatePEM
	saved := f.saveDeployment(t, draft)
	review := requireServerValidation(t, admin, url, saved["revisionToken"].(string))
	diagnostics, _ := review["diagnostics"].([]any)
	if review["valid"] != false || len(diagnostics) != 1 || !strings.Contains(diagnostics[0].(string), "TLS 证书链没有共同有效期") {
		t.Fatalf("non-overlapping certificate chain was not reported: %v", diagnostics)
	}
	status, _, raw := req(t, admin, "POST", f.srv.URL+"/api/admin/fleet-batches/preview", "", f.in)
	if status != 422 || !strings.Contains(raw, "TLS 证书链没有共同有效期") || strings.Contains(raw, "BEGIN") {
		t.Fatalf("batch preview did not report the chain validity conflict: %d %s", status, raw)
	}
	status, result, raw := req(t, admin, "POST", url+"/publish", "", map[string]any{
		"operationId": "publish-nonoverlapping-chain", "leaseSeconds": 300, "accessAllowed": true, "quotaCertain": true,
		"expectedFingerprint": savedDeploymentFingerprint(t, f, draft.ID),
	})
	if status != 200 || result["status"] != "definitively-rejected" ||
		!strings.Contains(fmt.Sprint(result["detail"]), "no overlapping validity period") {
		t.Fatalf("publication did not reject the chain with a specific reason: %d %s", status, raw)
	}
	assertPublicationTLSRefusalDidNotQueue(t, f, raw)
}

func TestServerCertificatesAuditUploadAndPreserveCallerIDsMap(t *testing.T) {
	s, srv := makeServer(t)
	admin := operatorClient()
	material, _ := publishedSyntheticTLS(t)
	code, uploaded, raw := req(t, admin, "POST", srv.URL+"/api/server-tls-certificates", "", map[string]string{
		"certificatePem": material.CertificatePEM, "privateKeyPem": material.PrivateKeyPEM,
	})
	if code != 201 {
		t.Fatalf("upload certificate: %d %s", code, raw)
	}
	certID := uploaded["id"].(string)
	logs, err := s.List("audit")
	if err != nil {
		t.Fatal(err)
	}
	audited := false
	for _, entry := range logs {
		if strings.Contains(string(entry), `"action":"server-tls-certificate.uploaded"`) && strings.Contains(string(entry), certID) {
			audited = true
			break
		}
	}
	if !audited {
		t.Fatal("POST /server-tls-certificates did not write an audit record")
	}
	ir := domain.ServerDeploymentIR{
		Programs: []domain.ServerProgram{{
			Listener: domain.ManagedEndpoint{
				ID: "entry-1",
				Connection: domain.Connection{
					Protocol: "trojan", Host: "127.0.0.1", Port: 443,
					TLS: &domain.TLSOptions{Enabled: true, ServerName: "tls-entry.example"},
				},
			},
		}},
	}
	callerIDs := map[string]string{"entry-1": certID}
	ok, err := httpapi.ResolveServerCertificates(s, &ir, callerIDs)
	if err != nil || !ok {
		t.Fatalf("ResolveServerCertificates failed: ok=%v err=%v", ok, err)
	}
	if callerIDs["entry-1"] != certID || len(callerIDs) != 1 {
		t.Fatalf("ResolveServerCertificates mutated caller ids map: %+v", callerIDs)
	}
}
