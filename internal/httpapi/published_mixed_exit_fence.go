package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/store"
)

func (h *server) mixedExitFence(ctx context.Context, route domain.PublishedRoute, candidate domain.ServerDeploymentIR) (*store.MixedRetargetFence, error) {
	instances := map[string]bool{}
	for _, p := range candidate.Programs {
		instances[p.Instance.ID] = true
		for _, principal := range p.Principals {
			if principal.RouteID == route.ID && strings.HasPrefix(principal.CredentialVersion, "out_") {
				return nil, exitBlocked("EXIT_INDEPENDENT_REFERENCE", "此线路包含订阅专属计量凭据，暂不能更换混合路径出口。")
			}
		}
	}
	valid := func(ids ...string) bool {
		for _, id := range ids {
			if !domain.ValidID(id) {
				return false
			}
		}
		return true
	}
	unavailable := func() error { return fmt.Errorf("attributed reference unavailable") }
	binding := func(id string, b store.EntryAdmissionBinding, claim bool) error {
		record, err := store.EntryAdmissionBindingRecord(b)
		if err != nil || record.ID != id || (claim && b.OutputID == "") {
			return unavailable()
		}
		if b.OutputID != "" && (b.RouteID == route.ID || instances[b.InstanceID]) {
			return unavailable()
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	fence, err := h.s.CaptureMixedRetargetFence(ctx, route.ID, route.DeploymentID, func(kind, id string, raw json.RawMessage) error {
		if strings.HasPrefix(kind, "tenant/") {
			parts := strings.Split(kind, "/")
			if len(parts) != 3 || !valid(parts[1], id) {
				return unavailable()
			}
			switch parts[2] {
			case "platform-entries":
				var g PublicEntryGrant
				if strictSupported(raw, &g) != nil || g.ID != id || g.UserID != parts[1] || !valid(g.RouteID, g.CredentialVersion) {
					return unavailable()
				}
				if g.OutputID != "" || g.OutputRevision != "" {
					if !valid(g.OutputID, g.OutputRevision, g.PublishedRouteID, g.SubjectID, g.DeploymentID) {
						return unavailable()
					}
					if g.ParentGrantID != "" && !valid(g.ParentGrantID) {
						return unavailable()
					}
					if g.RouteID == route.ID || g.PublishedRouteID == route.ID || g.DeploymentID == route.DeploymentID {
						return unavailable()
					}
				}
			default:
				return unavailable()
			}
			return nil
		}
		switch kind {
		case "entry-admission-bindings":
			var b store.EntryAdmissionBinding
			if strictSupported(raw, &b) != nil {
				return unavailable()
			}
			return binding(id, b, false)
		case "output-attribution-claims":
			var c store.OutputAttributionClaim
			if strictSupported(raw, &c) != nil {
				return unavailable()
			}
			return binding(id, c.Binding, true)
		default:
			return unavailable()
		}
		return nil
	})
	if err != nil {
		return nil, exitBlocked("EXIT_INDEPENDENT_REFERENCE", "无法确认此路径不涉及订阅专属计量凭据，暂不能更换混合路径出口。")
	}
	return fence, nil
}
