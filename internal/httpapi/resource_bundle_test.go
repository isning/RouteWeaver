package httpapi_test

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
)

func primaryRuleFormat(v map[string]any) map[string]any {
	return v["formats"].([]any)[0].(map[string]any)
}

func TestOwnedRuleFilesPublishAsExactFrozenBundle(t *testing.T) {
	s, srv := makeServer(t)
	a := inviteClient(t, s, srv, "rule-owner")
	b := inviteClient(t, s, srv, "rule-other")
	body := "payload:\n  - '+.private-rule.example'\n"
	request := map[string]any{"resource": map[string]any{"id": "private-rules", "name": "Private rules", "updatePolicy": "pinned", "formats": []any{map[string]any{"format": "mihomo-yaml", "behavior": "domain"}}}, "contentBase64": base64.StdEncoding.EncodeToString([]byte(body))}
	code, accepted, raw := req(t, a.c, "POST", srv.URL+"/api/me/resources/import", a.csrf, request)
	if code != 201 {
		t.Fatalf("accept owned file: %d %s", code, raw)
	}
	if primaryRuleFormat(accepted)["acceptedVersion"] == "" || primaryRuleFormat(accepted)["digest"] == "" || strings.Contains(raw, "private-rule.example") {
		t.Fatalf("accept metadata only: %s", raw)
	}
	code, _, raw = req(t, b.c, "GET", srv.URL+"/api/me/resources/private-rules", "", nil)
	if code != 404 {
		t.Fatalf("cross-owner metadata: %d %s", code, raw)
	}
	p := nativeProfile(render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, `{}`)
	p.IR.Resources = []domain.RuleResource{{ID: "private-rules"}}
	p.IR.Rules = []domain.PolicyRule{{ID: "file-rule", Match: domain.MatchExpression{Op: "resource", Value: "private-rules"}, Action: domain.ActionRef{Kind: "reject"}}}
	code, _, raw = req(t, a.c, "POST", srv.URL+"/api/me/profiles", a.csrf, p)
	if code != 200 {
		t.Fatalf("save profile: %d %s", code, raw)
	}
	code, preview, raw := req(t, a.c, "POST", srv.URL+"/api/me/profiles/"+p.ID+"/preview", a.csrf, map[string]any{})
	if code != 200 || strings.Contains(raw, "private-rule.example") || preview["valid"] != true {
		t.Fatalf("safe preview: %d %s", code, raw)
	}
	code, out, raw := req(t, a.c, "POST", srv.URL+"/api/me/outputs", a.csrf, map[string]any{"id": "private-output", "name": "Private output", "profileId": p.ID})
	if code != 201 || out["delivery"] != "bundle" {
		t.Fatalf("publish bundle: %d %s", code, raw)
	}
	path := out["downloadPath"].(string)
	code, _, raw = req(t, b.c, "GET", srv.URL+path, "", nil)
	if code != 404 {
		t.Fatalf("cross-owner bundle: %d", code)
	}
	files := downloadBundle(t, a.c, srv.URL+path)
	if len(files) != 3 || string(files[primaryRuleFormat(accepted)["path"].(string)]) != body {
		t.Fatalf("bundle bytes: %v", files)
	}
	config := string(files["mihomo.json"])
	if !strings.Contains(config, primaryRuleFormat(accepted)["path"].(string)) || strings.Contains(config, "private-rule.example") {
		t.Fatalf("not a separate file: %s", config)
	}
	// A later accepted version must not mutate an already published output.
	request["contentBase64"] = base64.StdEncoding.EncodeToString([]byte("payload:\n  - '+.next.example'\n"))
	code, _, raw = req(t, a.c, "POST", srv.URL+"/api/me/resources/import", a.csrf, request)
	if code != 201 {
		t.Fatal(raw)
	}
	files = downloadBundle(t, a.c, srv.URL+path)
	if string(files[primaryRuleFormat(accepted)["path"].(string)]) != body {
		t.Fatal("published file changed under pin")
	}
}

func downloadBundle(t *testing.T, c *http.Client, url string) map[string][]byte {
	t.Helper()
	r, e := c.Get(url)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Body.Close()
	data, e := io.ReadAll(r.Body)
	if e != nil {
		t.Fatal(e)
	}
	if r.StatusCode != 200 || r.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("bundle: %d %s", r.StatusCode, data)
	}
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil {
		t.Fatal(e)
	}
	out := map[string][]byte{}
	for _, f := range z.File {
		rc, e := f.Open()
		if e != nil {
			t.Fatal(e)
		}
		out[f.Name], e = io.ReadAll(rc)
		rc.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	return out
}

func TestRuleFileImportRejectsUnownedPathsAndMismatchedPins(t *testing.T) {
	s, srv := makeServer(t)
	a := inviteClient(t, s, srv, "file-security")
	b := inviteClient(t, s, srv, "file-foreign")
	body := "payload:\n  - '+.owned.example'\n"
	for _, tc := range []struct {
		name   string
		extra  map[string]any
		csrf   string
		status int
	}{
		{"csrf", nil, "", 403},
		{"owner", map[string]any{"ownerId": b.id}, a.csrf, 403},
		{"path", map[string]any{"path": "../../etc/passwd"}, a.csrf, 400},
		{"absolute path", map[string]any{"path": "/etc/passwd"}, a.csrf, 400},
		{"forged version", map[string]any{"acceptedVersion": strings.Repeat("0", 64)}, a.csrf, 400},
		{"wrong digest", map[string]any{"digest": "sha256:" + strings.Repeat("0", 64)}, a.csrf, 422},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fmtEntry := map[string]any{"format": "mihomo-yaml", "behavior": "domain"}
			r := map[string]any{"id": "owned", "name": "Owned", "updatePolicy": "pinned", "formats": []any{fmtEntry}}
			for k, v := range tc.extra {
				if k == "ownerId" {
					r[k] = v
				} else {
					fmtEntry[k] = v
				}
			}
			code, _, raw := req(t, a.c, "POST", srv.URL+"/api/me/resources/import", tc.csrf, map[string]any{"resource": r, "contentBase64": base64.StdEncoding.EncodeToString([]byte(body))})
			if code != tc.status {
				t.Fatalf("%d %s", code, raw)
			}
		})
	}
	// Public visibility and an arbitrary relative Path do not grant delivery.
	resource := domain.RuleResource{ID: "forged", Visibility: "public", UpdatePolicy: "pinned", Formats: []domain.RuleResourceFormat{{Revision: "1", Digest: "sha256:" + strings.Repeat("0", 64), Format: "mihomo-yaml", Behavior: "domain", Location: "local", Path: "rules/arbitrary.yaml"}}}
	code, _, raw := req(t, a.c, "POST", srv.URL+"/api/me/resources", a.csrf, resource)
	if code != 422 {
		t.Fatalf("forged local resource accepted: %d %s", code, raw)
	}
}

func TestFrozenBundleTokenRotationRevocationAndStaleReview(t *testing.T) {
	s, srv := makeServer(t)
	u := inviteClient(t, s, srv, "bundle-review")
	request := map[string]any{"resource": map[string]any{"id": "rules", "updatePolicy": "follow", "formats": []any{map[string]any{"format": "sing-box-source"}}}, "contentBase64": base64.StdEncoding.EncodeToString([]byte(`{"version":5,"rules":[{"domain_suffix":["old.example"]}]}`))}
	code, accepted, raw := req(t, u.c, "POST", srv.URL+"/api/me/resources/import", u.csrf, request)
	if code != 201 {
		t.Fatal(raw)
	}
	p := nativeProfile(render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, `{}`)
	p.IR.Resources = []domain.RuleResource{{ID: "rules"}}
	p.IR.Rules = []domain.PolicyRule{{ID: "file", Match: domain.MatchExpression{Op: "resource", Value: "rules"}, Action: domain.ActionRef{Kind: "reject"}}}
	code, _, raw = req(t, u.c, "POST", srv.URL+"/api/me/profiles", u.csrf, p)
	if code != 200 {
		t.Fatal(raw)
	}
	code, out, raw := req(t, u.c, "POST", srv.URL+"/api/me/outputs", u.csrf, map[string]any{"id": "review", "name": "Review", "profileId": p.ID})
	if code != 201 {
		t.Fatal(raw)
	}
	oldPath := out["bundlePath"].(string)
	_ = accepted
	downloadBundle(t, http.DefaultClient, srv.URL+oldPath)
	code, _, raw = req(t, http.DefaultClient, "GET", srv.URL+out["feedPath"].(string), "", nil)
	if code != 409 {
		t.Fatalf("broken bare config delivered: %d", code)
	}
	request["contentBase64"] = base64.StdEncoding.EncodeToString([]byte(`{"version":5,"rules":[{"domain_suffix":["new.example"]}]}`))
	code, nextAccepted, raw := req(t, u.c, "POST", srv.URL+"/api/me/resources/import", u.csrf, request)
	if code != 201 {
		t.Fatal(raw)
	}
	after := downloadBundle(t, http.DefaultClient, srv.URL+oldPath)
	if !strings.Contains(string(after[primaryRuleFormat(nextAccepted)["path"].(string)]), "new.example") {
		t.Fatal("follow bundle did not deliver updated accepted file")
	}
	code, rotated, raw := req(t, u.c, "POST", srv.URL+"/api/me/outputs/review/rotate", u.csrf, map[string]any{})
	if code != 200 {
		t.Fatal(raw)
	}
	code, _, raw = req(t, http.DefaultClient, "GET", srv.URL+oldPath, "", nil)
	if code != 404 {
		t.Fatalf("old bundle token still works: %d", code)
	}
	downloadBundle(t, http.DefaultClient, srv.URL+rotated["bundlePath"].(string))
	code, _, raw = req(t, u.c, "POST", srv.URL+"/api/me/outputs/review/revoke", u.csrf, map[string]any{})
	if code != 200 {
		t.Fatal(raw)
	}
	for _, path := range []string{rotated["bundlePath"].(string), out["downloadPath"].(string)} {
		code, _, raw = req(t, u.c, "GET", srv.URL+path, "", nil)
		if code != 404 {
			t.Fatalf("revoked bundle: %d %s", code, raw)
		}
	}
}

func TestRuleRefreshFailureRetainsAcceptedBytesWithoutPretendingFreshness(t *testing.T) {
	s, srv := makeServer(t)
	u := inviteClient(t, s, srv, "rule-refresh")
	original := `{"version":5,"rules":[{"domain":["accepted.example"]}]}`
	code, accepted, raw := req(t, u.c, "POST", srv.URL+"/api/me/resources/import", u.csrf, map[string]any{"resource": map[string]any{"id": "remote-file", "updatePolicy": "pinned", "formats": []any{map[string]any{"format": "sing-box-source"}}}, "contentBase64": base64.StdEncoding.EncodeToString([]byte(original))})
	if code != 201 {
		t.Fatal(raw)
	}
	// Stored provenance is a private remote source; its next explicit fetch is
	// rejected by the real SSRF policy before any network connection.
	var record map[string]any
	if err := s.TenantGet(u.id, "resources", "remote-file", &record); err != nil {
		t.Fatal(err)
	}
	record["sourceUrl"] = "https://127.0.0.1/private?token=not-for-preview"
	if err := s.TenantPut(u.id, "resources", "remote-file", record); err != nil {
		t.Fatal(err)
	}
	p := nativeProfile(render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, `{}`)
	p.IR.Resources = []domain.RuleResource{{ID: "remote-file"}}
	code, _, raw = req(t, u.c, "POST", srv.URL+"/api/me/profiles", u.csrf, p)
	if code != 200 {
		t.Fatal(raw)
	}
	code, out, raw := req(t, u.c, "POST", srv.URL+"/api/me/outputs", u.csrf, map[string]any{"id": "remote-output", "name": "Remote output", "profileId": p.ID})
	if code != 201 {
		t.Fatal(raw)
	}
	// Publication and export use accepted bytes and perform no implicit fetch.
	files := downloadBundle(t, u.c, srv.URL+out["downloadPath"].(string))
	if string(files[primaryRuleFormat(accepted)["path"].(string)]) != original {
		t.Fatal("accepted file differs")
	}
	code, _, raw = req(t, u.c, "POST", srv.URL+"/api/me/resources/remote-file/refresh", u.csrf, map[string]any{})
	if code != 422 || strings.Contains(raw, "not-for-preview") {
		t.Fatalf("refresh failure: %d %s", code, raw)
	}
	code, metadata, raw := req(t, u.c, "GET", srv.URL+"/api/me/resources/remote-file", "", nil)
	if code != 200 || primaryRuleFormat(metadata)["digest"] != primaryRuleFormat(accepted)["digest"] || metadata["refreshStatus"] != "failed" || metadata["canRefresh"] != true || strings.Contains(raw, "not-for-preview") || strings.Contains(raw, "127.0.0.1") || strings.Contains(raw, "accepted.example") {
		t.Fatalf("private stale metadata: %d %s", code, raw)
	}
	code, _, raw = req(t, u.c, "POST", srv.URL+"/api/me/outputs/remote-output/publish", u.csrf, map[string]any{})
	if code != 422 {
		t.Fatalf("failed refresh incorrectly publishable: %d %s", code, raw)
	}
	files = downloadBundle(t, u.c, srv.URL+out["downloadPath"].(string))
	if string(files[primaryRuleFormat(accepted)["path"].(string)]) != original {
		t.Fatal("failed refresh overwrote frozen file")
	}
}

func TestRuleBundleRejectsTamperedFileAndForeignAcceptedVersion(t *testing.T) {
	s, srv := makeServer(t)
	a := inviteClient(t, s, srv, "file-tamper")
	b := inviteClient(t, s, srv, "file-foreign-version")
	body := `{"version":5,"rules":[]}`
	code, accepted, raw := req(t, a.c, "POST", srv.URL+"/api/me/resources/import", a.csrf, map[string]any{"resource": map[string]any{"id": "protected", "updatePolicy": "pinned", "formats": []any{map[string]any{"format": "sing-box-source"}}}, "contentBase64": base64.StdEncoding.EncodeToString([]byte(body))})
	if code != 201 {
		t.Fatal(raw)
	}
	p := nativeProfile(render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, `{}`)
	p.IR.Resources = []domain.RuleResource{{ID: "protected", UpdatePolicy: "pinned", Formats: []domain.RuleResourceFormat{{AcceptedVersion: primaryRuleFormat(accepted)["acceptedVersion"].(string)}}}}
	code, _, raw = req(t, b.c, "POST", srv.URL+"/api/me/profiles", b.csrf, p)
	if code < 400 {
		t.Fatal("foreign accepted version authorized")
	}
	code, _, raw = req(t, a.c, "POST", srv.URL+"/api/me/profiles", a.csrf, p)
	if code != 200 {
		t.Fatal(raw)
	}
	code, out, raw := req(t, a.c, "POST", srv.URL+"/api/me/outputs", a.csrf, map[string]any{"id": "tamper-output", "name": "Tamper output", "profileId": p.ID})
	if code != 201 {
		t.Fatal(raw)
	}
	var output httpapi.Output
	if err := s.TenantGet(a.id, "outputs", "tamper-output", &output); err != nil {
		t.Fatal(err)
	}
	publicBundle := srv.URL + out["bundlePath"].(string)
	head, err := http.DefaultClient.Head(publicBundle)
	if err != nil {
		t.Fatal(err)
	}
	head.Body.Close()
	if head.StatusCode != http.StatusOK || head.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("valid bundle HEAD returned %d", head.StatusCode)
	}
	output.ResourceFiles[0].Body = []byte(`{"version":5,"rules":[{"domain":["tampered.example"]}]}`)
	if err := s.TenantPut(a.id, "outputs", "tamper-output", output); err != nil {
		t.Fatal(err)
	}
	head, err = http.DefaultClient.Head(publicBundle)
	if err != nil {
		t.Fatal(err)
	}
	head.Body.Close()
	if head.StatusCode != http.StatusUnprocessableEntity || head.Header.Get("Content-Disposition") != "" {
		t.Fatalf("tampered bundle HEAD returned %d", head.StatusCode)
	}
	code, _, raw = req(t, a.c, "GET", srv.URL+out["downloadPath"].(string), "", nil)
	if code != 422 || strings.Contains(raw, "tampered.example") {
		t.Fatalf("tampered bytes delivered: %d %s", code, raw)
	}
}

func TestXrayPublishesAcceptedClassicalDomainsInline(t *testing.T) {
	for _, policy := range []string{"pinned", "follow"} {
		t.Run(policy, func(t *testing.T) {
			checkXrayClassicalDomainPublication(t, policy)
		})
	}
}

func checkXrayClassicalDomainPublication(t *testing.T, policy string) {
	t.Helper()
	s, srv := makeServer(t)
	owner := inviteClient(t, s, srv, "xray-rule-owner")
	base := srv.URL + "/api/me"
	request := map[string]any{
		"resource":      map[string]any{"id": "classical", "name": "Classical domains", "updatePolicy": policy, "formats": []any{map[string]any{"format": "mihomo-text", "behavior": "classical"}}},
		"contentBase64": base64.StdEncoding.EncodeToString([]byte("DOMAIN,exact.example\nDOMAIN-SUFFIX,suffix.example\nSRC-IP-CIDR,192.0.2.0/24\nSRC-PORT,12000-12010\nDST-PORT,8443/9000-9002\n")),
	}
	if code, _, raw := req(t, owner.c, "POST", base+"/resources/import", owner.csrf, request); code != 201 {
		t.Fatalf("import rule file: %d %s", code, raw)
	}
	p := templateTestProfile("xray-classical", render.Target{AdapterID: "xray", Version: render.ClientXrayVersion})
	p.IR.Resources = []domain.RuleResource{{ID: "classical"}}
	p.IR.Rules = []domain.PolicyRule{
		{ID: "classical-rule", Match: domain.MatchExpression{Op: "resource", Value: "classical"}, Action: domain.ActionRef{Kind: "reject"}},
	}
	if code, _, raw := req(t, owner.c, "POST", base+"/profiles", owner.csrf, p); code != 200 {
		t.Fatalf("save Xray draft: %d %s", code, raw)
	}
	if code, preview, raw := req(t, owner.c, "POST", base+"/profiles/"+p.ID+"/preview", owner.csrf, map[string]any{}); code != 200 || preview["valid"] != true {
		t.Fatalf("preview Xray draft: %d %s", code, raw)
	}
	code, output, raw := req(t, owner.c, "POST", base+"/outputs", owner.csrf, map[string]any{
		"id": "classical-xray-output", "name": "Classical Xray output", "profileId": p.ID,
	})
	if code != 201 || output["delivery"] == "bundle" {
		t.Fatalf("publish Xray draft: %d %s", code, raw)
	}
	code, _, config := req(t, owner.c, "GET", srv.URL+output["feedPath"].(string), "", nil)
	if code != 200 || !strings.Contains(config, "full:exact.example") || !strings.Contains(config, "domain:suffix.example") ||
		!strings.Contains(config, "192.0.2.0/24") || !strings.Contains(config, "12000-12010") || !strings.Contains(config, "8443,9000-9002") {
		t.Fatalf("Xray subscription did not preserve all file conditions: %d %s", code, config)
	}
	previewPath := base + "/profiles/" + p.ID + "/preview"
	publishPath := base + "/outputs/classical-xray-output/publish"
	reviewRequest := map[string]any{"outputId": "classical-xray-output"}
	code, before, raw := req(t, owner.c, "POST", previewPath, owner.csrf, reviewRequest)
	if code != http.StatusOK || before["previewDigest"] == nil || before["resources"] != nil {
		t.Fatalf("review original rule file: %d %s", code, raw)
	}
	request["contentBase64"] = base64.StdEncoding.EncodeToString([]byte("DOMAIN,replacement.example\n"))
	if code, _, raw := req(t, owner.c, "POST", base+"/resources/import", owner.csrf, request); code != 201 {
		t.Fatalf("accept replacement: %d %s", code, raw)
	}
	code, _, after := req(t, owner.c, "GET", srv.URL+output["feedPath"].(string), "", nil)
	if code != 200 {
		t.Fatalf("live feed after resource replacement failed: %d", code)
	}
	if policy == "pinned" && config != after {
		t.Fatal("replacing the resource changed the pinned Xray subscription")
	}
	if policy == "follow" && (!strings.Contains(after, "full:replacement.example") || strings.Contains(after, "full:exact.example")) {
		t.Fatalf("live feed did not follow replacement resource: %s", after)
	}
	code, fresh, raw := req(t, owner.c, "POST", previewPath, owner.csrf, reviewRequest)
	if code != http.StatusOK || fresh["previewDigest"] == nil {
		t.Fatalf("review replacement: %d %s", code, raw)
	}
	if code, _, raw := req(t, owner.c, "POST", publishPath, owner.csrf, map[string]any{"previewDigest": fresh["previewDigest"]}); code != http.StatusOK {
		t.Fatalf("republish reviewed configuration: %d %s", code, raw)
	}
	code, _, current := req(t, owner.c, "GET", srv.URL+output["feedPath"].(string), "", nil)
	if code != http.StatusOK {
		t.Fatalf("published URL changed: %d", code)
	}
	if policy == "pinned" && current != config {
		t.Fatal("pinned profile did not retain the original file")
	}
	if policy == "follow" && (!strings.Contains(current, "full:replacement.example") || strings.Contains(current, "full:exact.example")) {
		t.Fatal("followed profile did not publish the replacement file")
	}
}
