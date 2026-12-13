package httpapi

import (
	"encoding/json"
	"fmt"
)

type outputAttribution struct {
	Revision string            `json:"revision"`
	Grants   map[string]string `json:"grants"` // stable profile entry ID -> isolated grant ID
}

type attributedOutputReader struct {
	reader              tenantRecordReader
	inputs              *templateInputs
	owner               string
	outputID            string
	attribution         *outputAttribution
	overlay             map[string]PublicEntryGrant
	bestEffortUnapplied bool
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
		return src.TenantGet(owner, kind, id, out)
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
	if grant.Revoked || grant.ID != grantID || grant.UserID != owner || grant.OutputID != r.outputID || grant.OutputRevision != r.attribution.Revision || grant.PublishedRouteID == "" || (grant.ParentGrantID != "" && grant.ParentGrantID != id) {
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
