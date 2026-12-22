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
		{"inbounds", domain.ClientRuntime{Inbounds: []domain.ClientInbound{{ID: "in1", Type: "mixed", Port: 7890}}}},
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

func TestMergeProfilePreservesExplicitlyClearedInboundsAndDNS(t *testing.T) {
	base := domain.ClientProfileIR{
		DefaultAction: domain.ActionRef{Kind: "direct"},
		Runtime: domain.ClientRuntime{
			MixedPort: 7890,
			DNS: &domain.DNSIntent{
				Final:   "main",
				Servers: []domain.DNSResolver{{ID: "main", Type: "https", Address: "1.1.1.1"}},
			},
		},
	}
	// User explicitly turned off template's default port & DNS and added a custom SOCKS inbound
	local := base
	local.Runtime.MixedPort = 0
	local.Runtime.DNS = nil
	local.Runtime.Inbounds = []domain.ClientInbound{{ID: "s1", Type: "socks", Tag: "my-socks", Port: 1080}}

	// Upstream template bumps revision with new DNS server and still has MixedPort 7890
	next := base
	next.Runtime.DNS = &domain.DNSIntent{
		Final:   "cf",
		Servers: []domain.DNSResolver{{ID: "cf", Type: "https", Address: "1.0.0.1"}},
	}

	merged, kept := reuse.MergeProfile(base, local, next)
	if merged.Runtime.MixedPort != 0 {
		t.Fatalf("expected cleared MixedPort=0 to survive template merge, got %d", merged.Runtime.MixedPort)
	}
	if merged.Runtime.DNS != nil {
		t.Fatalf("expected cleared DNS=nil to survive template merge, got %+v", merged.Runtime.DNS)
	}
	if len(merged.Runtime.Inbounds) != 1 || merged.Runtime.Inbounds[0].Tag != "my-socks" {
		t.Fatalf("expected custom runtime.inbounds to survive template merge, got %+v (kept=%v)", merged.Runtime.Inbounds, kept)
	}
}
