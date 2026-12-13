package httpapi

import (
	"reflect"
	"routeweaver/internal/domain"
	"routeweaver/internal/observability"
	"routeweaver/internal/store"
	"time"
)

// Attribution comparison is intentionally narrower than selected review. It
// observes saved configuration, not permission to publish or acquire a lease.
func smallAttributionShape(output Output, p Profile) bool {
	if output.Attribution == nil {
		return true
	}
	a := output.Attribution
	if !domain.ValidID(output.ID) || !domain.ValidID(a.Revision) || len(a.Grants) == 0 || len(a.Grants) > 8 || len(a.Grants) != len(p.PlatformEntryIDs) || len(p.SourceIDs) != 0 || p.CollectionID != "" {
		return false
	}
	for _, endpoint := range p.IR.Endpoints {
		if endpoint.Origin != "platform-entry" {
			return false
		}
	}
	originals, isolated := map[string]bool{}, map[string]bool{}
	for _, id := range p.PlatformEntryIDs {
		grant := a.Grants[id]
		if !domain.ValidID(id) || !domain.ValidID(grant) || originals[id] || isolated[grant] {
			return false
		}
		originals[id], isolated[grant] = true, true
	}
	return true
}

func validComparisonAttribution(owner string, output Output, p Profile, snapshot *store.PlatformComparisonSnapshot) bool {
	if output.Attribution == nil {
		return true
	}
	if !smallAttributionShape(output, p) {
		return false
	}
	var stored Output
	if snapshot.TenantGet(owner, "outputs", output.ID, &stored) != nil || stored.ID != output.ID || stored.Status != "published" || !reflect.DeepEqual(stored.Attribution, output.Attribution) {
		return false
	}
	for origID, isolatedID := range output.Attribution.Grants {
		var g PublicEntryGrant
		if snapshot.TenantGet(owner, "platform-entries", isolatedID, &g) != nil {
			return false
		}
		if g.ID != isolatedID || g.UserID != owner || g.Revoked || g.OutputID != output.ID || g.OutputRevision != output.Attribution.Revision || g.PublishedRouteID == "" || (g.ParentGrantID != "" && g.ParentGrantID != origID) {
			return false
		}
	}
	return true
}

func (h *server) resolveAttributedComparisonEntry(owner, id string, output Output, reader *platformComparisonReader) (domain.ClientEndpoint, error) {
	unavailable := store.ErrPlatformComparisonUnavailable
	if output.Attribution == nil {
		return domain.ClientEndpoint{}, unavailable
	}
	actual := output.Attribution.Grants[id]
	var grant PublicEntryGrant
	if !domain.ValidID(id) || !domain.ValidID(actual) || reader.snapshot.TenantGet(owner, "platform-entries", actual, &grant) != nil || grant.ID != actual || grant.UserID != owner || grant.Revoked || grant.OutputID != output.ID || grant.OutputRevision != output.Attribution.Revision || grant.PublishedRouteID == "" || grant.PublishedRouteID != grant.RouteID || (grant.ParentGrantID != "" && grant.ParentGrantID != id) {
		return domain.ClientEndpoint{}, unavailable
	}
	var stored Output
	if reader.snapshot.TenantGet(owner, "outputs", output.ID, &stored) != nil || stored.ID != output.ID || stored.Status != "published" || stored.Attribution == nil || stored.Attribution.Revision != output.Attribution.Revision || stored.Attribution.Grants[id] != actual {
		return domain.ClientEndpoint{}, unavailable
	}
	if reader.snapshot.Eligible(grant.RouteID) != nil {
		return domain.ClientEndpoint{}, unavailable
	}
	bundle, err := boundedPublishedPathBundle(reader.snapshot, time.Now, grant.RouteID)
	if err != nil {
		return domain.ClientEndpoint{}, unavailable
	}
	connection, err := connectionForPublishedGrant(grant, bundle.Entry)
	if err != nil {
		return domain.ClientEndpoint{}, unavailable
	}
	expected := store.EntryAdmissionBinding{ID: grant.SubjectID, InstanceID: bundle.Entry.Program.Instance.ID, EntryID: bundle.Entry.Program.Listener.ID, SubjectID: grant.SubjectID, UserID: owner, RouteID: grant.RouteID, GrantID: actual, CredentialVersion: grant.CredentialVersion, OutputID: output.ID, OutputRevision: output.Attribution.Revision}
	record, err := store.EntryAdmissionBindingRecord(expected)
	if err != nil {
		return domain.ClientEndpoint{}, unavailable
	}
	var binding store.EntryAdmissionBinding
	var claim store.OutputAttributionClaim
	if reader.snapshot.Get(record.Kind, record.ID, &binding) != nil || binding != expected || reader.snapshot.Get("output-attribution-claims", record.ID, &claim) != nil || claim.Binding != binding {
		return domain.ClientEndpoint{}, unavailable
	}
	if len(bundle.Identities) != len(bundle.Programs) {
		return domain.ClientEndpoint{}, unavailable
	}
	entrySeen := false
	for i, identity := range bundle.Identities {
		program := bundle.Programs[i]
		if identity.Generation == 0 || program.Instance.ID != identity.InstanceID || program.Instance.HostID != identity.NodeID || program.Instance.AdapterID != identity.AdapterID || program.Instance.Version != identity.CoreVersion {
			return domain.ClientEndpoint{}, unavailable
		}
		var instance domain.CoreInstance
		if reader.snapshot.Get("core-instances", identity.InstanceID, &instance) != nil || instance.ID != identity.InstanceID || instance.HostID != identity.NodeID {
			return domain.ClientEndpoint{}, unavailable
		}
		if identity.InstanceID == bundle.Entry.Program.Instance.ID {
			if !domain.IsManagedServerAdapter(instance.AdapterID) || program.Listener.ID != bundle.Entry.Program.Listener.ID {
				return domain.ClientEndpoint{}, unavailable
			}
			entrySeen = true
		}
		if instance.AdapterID != identity.AdapterID || instance.Version != identity.CoreVersion {
			return domain.ClientEndpoint{}, unavailable
		}
		var state observability.State
		err := reader.snapshot.Get("node-observability", identity.NodeID, &state)
		if err != nil && err != store.ErrNotFound {
			return domain.ClientEndpoint{}, unavailable
		}
		if err == nil {
			if state.Config.Provider != nil && state.Config.Provider.ExhaustionAction != "advisory" {
				if state.ObservedNICBytes < 0 || (state.Statement != nil && state.Statement.UsedBytes < 0) || (state.Baseline != nil && (state.Baseline.UsedBytes < 0 || state.Baseline.NICBytesAtBaseline < 0 || state.Baseline.NICBytesAtBaseline > state.ObservedNICBytes)) {
					return domain.ClientEndpoint{}, unavailable
				}
			}
			reason, until := observability.ManagedAdmission(state, time.Now().UTC())
			if reason != "" {
				return domain.ClientEndpoint{}, unavailable
			}
			if until != nil && (reader.validUntil.IsZero() || until.Before(reader.validUntil)) {
				reader.validUntil = *until
			}
		}
	}
	if !entrySeen {
		return domain.ClientEndpoint{}, unavailable
	}
	if reader.validUntil.IsZero() || bundle.ValidUntil.Before(reader.validUntil) {
		reader.validUntil = bundle.ValidUntil
	}
	return domain.ClientEndpoint{ID: id, Name: grant.Name, OwnerID: owner, Origin: "platform-entry", Connection: connection, Provenance: []domain.SourceRef{{SourceID: grant.RouteID, SnapshotID: grant.CredentialVersion, EndpointID: id}}}, nil
}
