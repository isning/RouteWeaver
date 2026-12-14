package httpapi

import (
	"encoding/json"
	"fmt"
	"routeweaver/internal/domain"
)

type outputAttribution struct {
	Revision string            `json:"revision"`
	Grants   map[string]string `json:"grants"` // stable profile entry ID -> isolated grant ID
}

type attributedOutputReader struct {
	server                     *server
	reader                     tenantRecordReader
	inputs                     *templateInputs
	owner                      string
	outputID                   string
	attribution                *outputAttribution
	overlay                    map[string]PublicEntryGrant
	bestEffortUnapplied        bool
	allowParentRotationPreview bool
}

type liveFeedReader struct {
	tenantRecordReader
}

func allowsUnappliedGrantFallback(reader tenantRecordReader) bool {
	if _, ok := reader.(liveFeedReader); ok {
		return true
	}
	if attr, ok := reader.(attributedOutputReader); ok && attr.bestEffortUnapplied {
		return true
	}
	return false
}

func (h *server) isDynamicForwardingPathBaseGrant(baseGrant PublicEntryGrant) bool {
	if h == nil || h.s == nil {
		return false
	}
	if baseGrant.Revoked || baseGrant.OutputID != "" || baseGrant.ParentGrantID != "" || baseGrant.StaticPrincipal || baseGrant.PublishedRouteID == "" {
		return false
	}
	var fp domain.ForwardingPath
	if err := h.s.Get("forwarding-paths", baseGrant.PublishedRouteID, &fp); err != nil {
		return false
	}
	if fp.Exposure != "" && fp.Exposure != domain.ForwardingPathExposurePublic {
		return false
	}
	route := fp.ToPublishedRoute()
	if len(route.EndpointIDs) == 0 {
		return false
	}
	for i, eid := range route.EndpointIDs {
		var ep domain.ManagedEndpoint
		if err := h.s.Get("managed-endpoints", eid, &ep); err != nil {
			return false
		}
		if i == 0 {
			var inst domain.CoreInstance
			if err := h.s.Get("core-instances", ep.InstanceID, &inst); err != nil {
				return false
			}
			if !supportsManagedMultiPrincipal(inst, ep) {
				return false
			}
		}
	}
	return true
}

func (r attributedOutputReader) TenantGet(owner, kind, id string, out any) error {
	if owner != r.owner {
		return fmt.Errorf("output owner mismatch")
	}
	src := r.reader
	if src == nil {
		src = r.inputs
	}
	if kind != "platform-entries" || r.attribution == nil {
		return src.TenantGet(owner, kind, id, out)
	}
	grantID, ok := r.attribution.Grants[id]
	if !ok {
		var baseGrant PublicEntryGrant
		if err := src.TenantGet(owner, kind, id, &baseGrant); err != nil {
			return err
		}
		if !r.allowParentRotationPreview && r.server != nil && r.server.isDynamicForwardingPathBaseGrant(baseGrant) {
			return fmt.Errorf("forwarding-path entry %s requires per-output attribution reconciliation", id)
		}
		raw, err := json.Marshal(baseGrant)
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, out)
	}
	var grant PublicEntryGrant
	if r.overlay != nil {
		if ov, exists := r.overlay[grantID]; exists {
			grant = ov
		}
	}
	if grant.ID == "" {
		if err := src.TenantGet(owner, kind, grantID, &grant); err != nil {
			return err
		}
	}
	validBinding := grant.ID == grantID &&
		grant.UserID == owner &&
		grant.OutputID == r.outputID &&
		grant.OutputRevision == r.attribution.Revision &&
		grant.PublishedRouteID != "" &&
		(grant.ParentGrantID == "" || grant.ParentGrantID == id)
	if !validBinding {
		return fmt.Errorf("isolated credential does not belong to this output")
	}
	if grant.Revoked {
		if r.allowParentRotationPreview {
			var parent PublicEntryGrant
			if err := src.TenantGet(owner, kind, id, &parent); err == nil &&
				!parent.Revoked &&
				parent.ID == id &&
				parent.UserID == owner &&
				parent.OutputID == "" &&
				parent.RouteID == grant.RouteID {
				raw, err := json.Marshal(parent)
				if err != nil {
					return err
				}
				return json.Unmarshal(raw, out)
			}
		}
		return fmt.Errorf("isolated credential does not belong to this output")
	}
	// Profile references remain stable; access dependencies below retain the real
	// immutable grant identity. Never persist this display-ID projection.
	grant.ID = id
	raw, err := json.Marshal(grant)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
