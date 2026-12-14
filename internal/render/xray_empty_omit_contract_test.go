package render_test

import (
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestXrayRenderOmitsEmptyDynamicGroupWithoutPanic(t *testing.T) {
	p := clientProfile()
	p.Groups = []domain.PolicyGroup{
		{
			ID:              "g-empty-omit",
			Name:            "Empty Omit Group",
			Kind:            "url-test",
			TestURL:         "https://cp.cloudflare.com/generate_204",
			IntervalSeconds: 300,
			EmptyFallback:   "omit",
			Dynamic:         &domain.EndpointFilter{NamePattern: "NO_SUCH_ENDPOINT"},
		},
	}
	p.Rules = nil
	p.DefaultAction = domain.ActionRef{Kind: "group", Ref: "g-empty-omit"}
	res, err := render.DefaultClients().Render(p, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, render.FullConfig)
	if err != nil {
		t.Fatalf("unexpected error rendering 0-member EmptyFallback=omit Xray group: %v", err)
	}
	if len(res.Artifacts) == 0 || strings.Contains(res.Artifacts[0].Content, "g-empty-omit") {
		t.Fatalf("expected omitted empty group in Xray output, got %+v", res.Artifacts)
	}
}
