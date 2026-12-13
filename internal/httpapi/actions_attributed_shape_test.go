package httpapi

import (
	"context"
	"routeweaver/internal/domain"
	"testing"
	"time"
)

func TestAttributionShapeMappingAndIndependentRevision(t *testing.T) {
	for _, mode := range []string{"normal", "publication-revision", "swapped", "duplicate", "extra", "missing", "repeated-profile-id", "source", "collection", "imported-endpoint", "grant-parent-swap", "grant-revoked"} {
		t.Run(mode, func(t *testing.T) {
			h, out := platformCaptureFixture(t)
			p := Profile{ID: "profile", PlatformEntryIDs: []string{"original-a", "original-b"}}
			p.IR.Endpoints = []domain.ClientEndpoint{{ID: "original-a", Origin: "platform-entry"}, {ID: "original-b", Origin: "platform-entry"}}
			out.Status = "published"
			out.Attribution = &outputAttribution{Revision: "attribution-v1", Grants: map[string]string{"original-a": "isolated-a", "original-b": "isolated-b"}}
			stored := out
			stored.Attribution = &outputAttribution{Revision: "attribution-v1", Grants: map[string]string{"original-a": "isolated-a", "original-b": "isolated-b"}}

			grantA := PublicEntryGrant{ID: "isolated-a", ParentGrantID: "original-a", UserID: "owner", RouteID: "route-a", PublishedRouteID: "route-a", OutputID: out.ID, OutputRevision: "attribution-v1", DeploymentID: "path_route-a", SubjectID: "sub-a", CredentialVersion: "out_v1"}
			grantB := PublicEntryGrant{ID: "isolated-b", ParentGrantID: "original-b", UserID: "owner", RouteID: "route-b", PublishedRouteID: "route-b", OutputID: out.ID, OutputRevision: "attribution-v1", DeploymentID: "path_route-b", SubjectID: "sub-b", CredentialVersion: "out_v1"}

			switch mode {
			case "publication-revision":
				out.Revision = "publication-v99"
				stored.Revision = "publication-v99"
			case "swapped":
				out.Attribution.Grants["original-a"] = "isolated-b"
				out.Attribution.Grants["original-b"] = "isolated-a"
			case "duplicate":
				out.Attribution.Grants["original-b"] = "isolated-a"
				stored.Attribution.Grants["original-b"] = "isolated-a"
			case "extra":
				out.Attribution.Grants["extra"] = "isolated-c"
				stored.Attribution.Grants["extra"] = "isolated-c"
			case "missing":
				delete(out.Attribution.Grants, "original-b")
				delete(stored.Attribution.Grants, "original-b")
			case "repeated-profile-id":
				p.PlatformEntryIDs[1] = "original-a"
			case "source":
				p.SourceIDs = []string{"source"}
			case "collection":
				p.CollectionID = "collection"
			case "imported-endpoint":
				p.IR.Endpoints[1].Origin = "imported"
			case "grant-parent-swap":
				grantA.ParentGrantID = "original-b"
				grantB.ParentGrantID = "original-a"
			case "grant-revoked":
				grantB.Revoked = true
			}
			if e := h.s.TenantPut("owner", "outputs", stored.ID, stored); e != nil {
				t.Fatal(e)
			}
			if e := h.s.TenantPut("owner", "platform-entries", grantA.ID, grantA); e != nil {
				t.Fatal(e)
			}
			if e := h.s.TenantPut("owner", "platform-entries", grantB.ID, grantB); e != nil {
				t.Fatal(e)
			}
			b := 2 << 20
			snapshot, e := h.s.AttributedPlatformComparisonSnapshot(context.Background(), "owner", time.Now(), &b)
			if e != nil {
				t.Fatal(e)
			}
			want := mode == "normal" || mode == "publication-revision"
			if got := validComparisonAttribution("owner", out, p, snapshot); got != want {
				t.Fatalf("mapping validity=%v want=%v", got, want)
			}
			if want && !smallAttributionShape(out, p) {
				t.Fatal("valid projected platform endpoints rejected")
			}
		})
	}
}
