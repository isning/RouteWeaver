package httpapi_test

import (
	"encoding/base64"
	"reflect"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"strings"
	"testing"
)

func TestReviewedOutputCreationFreezesPrivateBundleAndRejectsForgedReceipt(t *testing.T) {
	s, srv := makeServer(t)
	u := inviteClient(t, s, srv, "create-bundle")
	body := "payload:\n  - '+.reviewed-private.example'\n"
	upload := map[string]any{
		"resource": map[string]any{
			"id": "private-rules", "name": "Private rules", "updatePolicy": "pinned",
			"formats": []any{map[string]any{"format": "mihomo-yaml", "behavior": "domain"}},
		},
		"contentBase64": base64.StdEncoding.EncodeToString([]byte(body)),
	}
	code, accepted, raw := req(t, u.c, "POST", srv.URL+"/api/me/resources/import", u.csrf, upload)
	if code != 201 {
		t.Fatal(raw)
	}
	acceptedPath := accepted["formats"].([]any)[0].(map[string]any)["path"]
	p := nativeProfile(render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, `{}`)
	p.IR.Endpoints[0].Connection.Username = ""
	p.IR.Endpoints[0].Connection.Password = ""
	duplicate := p.IR.Endpoints[0]
	duplicate.ID = "second-node"
	duplicate.Connection.Host = "192.0.2.11"
	p.IR.Endpoints = append(p.IR.Endpoints, duplicate)
	p.IR.Resources = []domain.RuleResource{{ID: "private-rules"}}
	p.IR.Rules = []domain.PolicyRule{{ID: "file-rule", Match: domain.MatchExpression{Op: "resource", Value: "private-rules"}, Action: domain.ActionRef{Kind: "reject"}}}
	code, _, raw = req(t, u.c, "POST", srv.URL+"/api/me/profiles", u.csrf, p)
	if code != 200 {
		t.Fatal(raw)
	}
	draft := map[string]any{"id": "bundle", "name": "Bundle", "profileId": p.ID}
	code, _, raw = req(t, u.c, "POST", srv.URL+"/api/me/outputs/preview", u.csrf, draft)
	if code != 200 || strings.Contains(raw, "reviewed-private.example") {
		t.Fatal(raw)
	}
	for _, field := range []string{"creationReviewDigest", "nameAllocations"} {
		draft[field] = "forged"
		code, _, raw = req(t, u.c, "POST", srv.URL+"/api/me/outputs", u.csrf, draft)
		if code != 400 {
			t.Fatalf("client-controlled %s: %d %s", field, code, raw)
		}
		delete(draft, field)
	}
	upload["contentBase64"] = base64.StdEncoding.EncodeToString([]byte("payload:\n  - '+.changed-private.example'\n"))
	code, _, raw = req(t, u.c, "POST", srv.URL+"/api/me/resources/import", u.csrf, upload)
	if code != 201 {
		t.Fatal(raw)
	}
	code, fresh, raw := req(t, u.c, "POST", srv.URL+"/api/me/outputs/preview", u.csrf, draft)
	if code != 200 {
		t.Fatal(raw)
	}
	code, out, raw := req(t, u.c, "POST", srv.URL+"/api/me/outputs", u.csrf, draft)
	if code != 201 || out["delivery"] != "bundle" {
		t.Fatalf("bundle creation: %d %s", code, raw)
	}
	code, outputReview, raw := req(t, u.c, "POST", srv.URL+"/api/me/profiles/"+p.ID+"/preview", u.csrf, map[string]any{"outputId": "bundle"})
	if code != 200 || !reflect.DeepEqual(outputReview["names"], fresh["names"]) {
		t.Fatal("creation did not retain reviewed stable names")
	}
	files := downloadBundle(t, u.c, srv.URL+out["downloadPath"].(string))
	artifact := fresh["artifacts"].([]any)[0].(map[string]any)
	if string(files[artifact["path"].(string)]) != artifact["content"].(string)+"\n" {
		t.Fatalf("bundle configuration differs from exact review: got %s want %s", files[artifact["path"].(string)], artifact["content"].(string))
	}
	found := false
	for name, data := range files {
		if strings.HasPrefix(name, "rules/") && string(data) == body {
			found = true
		}
	}
	if !found {
		t.Fatalf("reviewed rule file missing; original path was %v", acceptedPath)
	}
	// A third acceptance cannot mutate the published private bundle.
	upload["contentBase64"] = base64.StdEncoding.EncodeToString([]byte("payload:\n  - '+.third-private.example'\n"))
	code, _, raw = req(t, u.c, "POST", srv.URL+"/api/me/resources/import", u.csrf, upload)
	if code != 201 {
		t.Fatal(raw)
	}
	later := downloadBundle(t, u.c, srv.URL+out["downloadPath"].(string))
	if !reflect.DeepEqual(files, later) {
		t.Fatal("published reviewed bundle changed")
	}
}
