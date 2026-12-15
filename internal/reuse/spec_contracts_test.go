package reuse_test

import (
	"encoding/json"
	"strings"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/reuse"
)

func TestProcessingPresetRejectsAllClientRuntimeFieldsAndInstantiateInitializesSlices(t *testing.T) {
	baseStep := []reuse.Step{{ID: "keep-all", Enabled: true, Kind: "keep"}}

	runtimes := []struct {
		name string
		rt   domain.ClientRuntime
	}{
		{"bindAddress", domain.ClientRuntime{BindAddress: "127.0.0.1"}},
		{"allowLan", func() domain.ClientRuntime { b := true; return domain.ClientRuntime{AllowLan: &b} }()},
		{"mode", domain.ClientRuntime{Mode: "global"}},
		{"logLevel", domain.ClientRuntime{LogLevel: "warning"}},
		{"globalClientFingerprint", domain.ClientRuntime{GlobalClientFingerprint: "chrome"}},
		{"findProcessMode", domain.ClientRuntime{FindProcessMode: "strict"}},
		{"sniffOptions", domain.ClientRuntime{SniffOptions: &domain.SniffOptions{ForceDomain: []string{"example.com"}}}},
	}

	for _, tc := range runtimes {
		err := reuse.Validate(reuse.ProcessingPreset, reuse.Spec{
			Steps:   baseStep,
			Runtime: tc.rt,
		})
		if err == nil || !strings.Contains(err.Error(), "processing preset cannot contain profile fields") {
			t.Fatalf("expected processing preset with runtime.%s to fail validation, got %v", tc.name, err)
		}
	}

	spec := reuse.Spec{
		DefaultAction: domain.ActionRef{Kind: "direct"},
		Groups: []reuse.Group{{
			ID:      "dyn-group",
			Name:    "Dynamic Group",
			Kind:    "manual",
			Dynamic: &reuse.Filter{Region: "US"},
		}},
	}
	local := domain.ClientProfileIR{
		SchemaVersion: "1.0",
		ID:            "p1",
		Name:          "P1",
		OwnerID:       "u1",
		Endpoints:     []domain.ClientEndpoint{},
		Resources:     []domain.RuleResource{},
	}
	out, err := spec.Instantiate(local, reuse.Bindings{})
	if err != nil {
		t.Fatalf("Instantiate failed: %v", err)
	}
	if out.Rules == nil || len(out.Groups) != 1 || out.Groups[0].Members == nil {
		t.Fatalf("expected non-nil empty Rules and Group.Members slices, got rules=%#v members=%#v", out.Rules, out.Groups[0].Members)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"rules":null`) || strings.Contains(string(raw), `"members":null`) {
		t.Fatalf("expected JSON empty arrays instead of null slices: %s", string(raw))
	}
}
