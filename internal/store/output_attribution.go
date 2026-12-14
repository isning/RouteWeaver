package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"strings"
	"time"
)

type attributedOutputSummary struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	Attribution *struct {
		Revision string            `json:"revision"`
		Grants   map[string]string `json:"grants"`
	} `json:"attribution,omitempty"`
}

// OutputAttributionClaim is an immutable provenance snapshot without raw secrets.
type OutputAttributionClaim struct {
	Binding EntryAdmissionBinding `json:"binding"`
}

func (s *Store) outputAttributionEligibleTx(tx *sql.Tx, b EntryAdmissionBinding, g admissionGrant) error {
	if b.OutputID == "" && b.OutputRevision == "" {
		if g.OutputID != "" || g.OutputRevision != "" {
			return ErrConflict
		}
		return nil
	}
	if !domain.ValidID(b.OutputID) || !domain.ValidID(b.OutputRevision) || g.OutputID != b.OutputID || g.OutputRevision != b.OutputRevision {
		return ErrConflict
	}
	var claim OutputAttributionClaim
	if err := s.getTx(tx, "output-attribution-claims", admissionBindingKey(b.InstanceID, b.EntryID, b.SubjectID, b.CredentialVersion), &claim); err != nil {
		return err
	}
	if claim.Binding != b {
		return ErrConflict
	}
	var out attributedOutputSummary
	if err := s.getTx(tx, TenantKind(b.UserID, "outputs"), b.OutputID, &out); err != nil {
		return err
	}
	if out.ID != b.OutputID || out.Status != "published" || out.Attribution == nil || out.Attribution.Revision != b.OutputRevision {
		return ErrConflict
	}
	return nil
}

// CompareOutputWithAttributionAndToken commits a subscription record, bearer
// token transition, optional new per-subscription attribution bindings/claims,
// and companion route/grant/revocation writes in a single atomic transaction.
func (s *Store) CompareOutputWithAttributionAndToken(
	owner, outputID string,
	expectedOutput, value any,
	indexKind, oldDigest, newDigest, recordID string,
	expectedPolicy *service.EffectivePolicy,
	attributionRevision string,
	newBindings []EntryAdmissionBinding,
	inputs []RecordCompare,
	sets []RecordSetCompare,
	extraWrites []RecordWrite,
) error {
	if !domain.ValidID(owner) || !domain.ValidID(outputID) {
		return fmt.Errorf("valid owner and output id required")
	}
	if len(newBindings) > 0 {
		if expectedPolicy == nil || expectedPolicy.UserID != owner || !domain.ValidID(attributionRevision) || len(newBindings) > 100 {
			return fmt.Errorf("bounded complete output attribution required")
		}
	}
	outputKind := TenantKind(owner, "outputs")
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWriteTx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if expectedPolicy != nil {
		if _, err = tx.Exec(`UPDATE counters SET value=value WHERE kind='admission-lock'`); err != nil {
			return err
		}
		actual, err := s.effectivePolicyTx(tx, expectedPolicy.UserID, time.Now().UTC())
		if err != nil {
			return err
		}
		if actual.Status != "active" || !effectivePolicyEqual(actual, *expectedPolicy) {
			return ErrConflict
		}
	}

	compares := append([]RecordCompare{{Kind: outputKind, ID: outputID, Expected: expectedOutput}}, inputs...)
	if err = s.compareRecordsTx(tx, compares, sets); err != nil {
		return err
	}

	writes := make([]RecordWrite, 0, 1+len(extraWrites)+len(newBindings)*2)
	writes = append(writes, RecordWrite{Kind: outputKind, ID: outputID, Value: value})
	writes = append(writes, extraWrites...)

	if len(newBindings) > 0 {
		writes, err = s.prepareOutputAttributionWritesTx(tx, *expectedPolicy, outputID, attributionRevision, newBindings, writes)
		if err != nil {
			return err
		}
	} else {
		seen := make(map[string]bool, len(writes))
		for _, w := range writes {
			key := w.Kind + "\x00" + w.ID
			if seen[key] || w.Kind == "output-attribution-claims" || w.Kind == "entry-admission-bindings" {
				return ErrConflict
			}
			seen[key] = true
		}
	}

	for _, w := range writes {
		if err = s.putTx(tx, w.Kind, w.ID, w.Value); err != nil {
			return err
		}
	}

	effectiveRecordID := recordID
	if effectiveRecordID == "" {
		effectiveRecordID = tokenRecordID(outputKind, outputID)
	}
	if oldDigest != "" {
		if _, err = tx.Exec(`DELETE FROM token_index WHERE kind=? AND digest=? AND record_id=?`, indexKind, oldDigest, effectiveRecordID); err != nil {
			return err
		}
	}
	if newDigest != "" {
		if _, err = tx.Exec(`INSERT INTO token_index(kind,digest,record_id) VALUES(?,?,?)`, indexKind, newDigest, effectiveRecordID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CompareMutateWithToken atomically fences the primary record and extra
// compares/sets, applies companion writes (e.g. revoking owned sub-grants and
// cleaning ForwardingPath hops), updates or deletes the primary record, deletes
// optional companion records, and updates token_index.
func (s *Store) CompareMutateWithToken(
	kind, id string,
	expected, value any,
	deletePrimary bool,
	indexKind, oldDigest, newDigest, recordID string,
	extraCompares []RecordCompare,
	sets []RecordSetCompare,
	extraWrites []RecordWrite,
	optionalDeletes []RecordDelete,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWriteTx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	compares := append([]RecordCompare{{Kind: kind, ID: id, Expected: expected}}, extraCompares...)
	if err = s.compareRecordsTx(tx, compares, sets); err != nil {
		return err
	}
	for _, w := range extraWrites {
		if w.Kind == kind && w.ID == id {
			return ErrConflict
		}
		if err = s.putTx(tx, w.Kind, w.ID, w.Value); err != nil {
			return err
		}
	}
	if deletePrimary {
		n, err := s.deleteTx(tx, kind, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
	} else {
		if err = s.putTx(tx, kind, id, value); err != nil {
			return err
		}
	}
	for _, opt := range optionalDeletes {
		if _, err = s.deleteTx(tx, opt.Kind, opt.ID); err != nil {
			return err
		}
	}
	effectiveRecordID := recordID
	if effectiveRecordID == "" {
		effectiveRecordID = tokenRecordID(kind, id)
	}
	if oldDigest != "" {
		if _, err = tx.Exec(`DELETE FROM token_index WHERE kind=? AND digest=? AND record_id=?`, indexKind, oldDigest, effectiveRecordID); err != nil {
			return err
		}
	}
	if newDigest != "" {
		if _, err = tx.Exec(`INSERT INTO token_index(kind,digest,record_id) VALUES(?,?,?)`, indexKind, newDigest, effectiveRecordID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) prepareOutputAttributionWritesTx(tx *sql.Tx, expected service.EffectivePolicy, outputID, revision string, bindings []EntryAdmissionBinding, writes []RecordWrite) ([]RecordWrite, error) {
	if !domain.ValidID(expected.UserID) || !domain.ValidID(outputID) || !domain.ValidID(revision) || len(bindings) == 0 || len(bindings) > 100 {
		return nil, fmt.Errorf("bounded complete output attribution required")
	}
	outputKind := TenantKind(expected.UserID, "outputs")
	hasPublishedOutput := false
	keys := make(map[string]bool, len(writes)+len(bindings)*2)
	for _, w := range writes {
		key := w.Kind + "\x00" + w.ID
		if keys[key] || w.Kind == "output-attribution-claims" || w.Kind == "entry-admission-bindings" {
			return nil, ErrConflict
		}
		keys[key] = true
		if w.Kind == outputKind && w.ID == outputID {
			raw, err := json.Marshal(w.Value)
			if err != nil {
				return nil, err
			}
			var out attributedOutputSummary
			if json.Unmarshal(raw, &out) != nil || out.ID != outputID || out.Status != "published" || out.Attribution == nil || out.Attribution.Revision != revision {
				return nil, ErrConflict
			}
			hasPublishedOutput = true
		}
	}
	if !hasPublishedOutput {
		var out attributedOutputSummary
		if err := s.getTx(tx, outputKind, outputID, &out); err != nil {
			return nil, err
		}
		if out.ID != outputID || out.Status != "published" || out.Attribution == nil || out.Attribution.Revision != revision {
			return nil, ErrConflict
		}
	}

	generated := make([]RecordWrite, 0, len(bindings)*2)
	for _, b := range bindings {
		if b.UserID != expected.UserID || b.OutputID != outputID || b.OutputRevision != revision || !expected.AllowsRoute(b.RouteID) {
			return nil, ErrConflict
		}
		record, err := EntryAdmissionBindingRecord(b)
		if err != nil {
			return nil, err
		}
		if keys[record.Kind+"\x00"+record.ID] {
			return nil, ErrConflict
		}
		keys[record.Kind+"\x00"+record.ID] = true
		var old json.RawMessage
		if err = s.getTx(tx, record.Kind, record.ID, &old); err != ErrNotFound {
			if err == nil {
				return nil, ErrConflict
			}
			return nil, err
		}
		if err = s.getTx(tx, "output-attribution-claims", record.ID, &old); err != ErrNotFound {
			if err == nil {
				return nil, ErrConflict
			}
			return nil, err
		}
		var instance domain.CoreInstance
		if err = s.getTx(tx, "core-instances", b.InstanceID, &instance); err != nil {
			return nil, err
		}
		if !domain.IsManagedServerAdapter(instance.AdapterID) {
			return nil, fmt.Errorf("attribution requires managed entry runtime")
		}
		var endpoint domain.ManagedEndpoint
		if err = s.getTx(tx, "managed-endpoints", b.EntryID, &endpoint); err != nil {
			return nil, err
		}
		if endpoint.InstanceID != b.InstanceID {
			return nil, ErrConflict
		}
		var g admissionGrant
		found := false
		for _, w := range writes {
			if w.Kind == TenantKind(b.UserID, "platform-entries") && w.ID == b.GrantID {
				raw, mErr := json.Marshal(w.Value)
				if mErr != nil {
					return nil, mErr
				}
				if uErr := json.Unmarshal(raw, &g); uErr != nil {
					return nil, uErr
				}
				found = true
			}
		}
		if !found {
			return nil, ErrConflict
		}
		if err = s.getTx(tx, TenantKind(b.UserID, "platform-entries"), b.GrantID, &old); err != ErrNotFound {
			if err == nil {
				return nil, ErrConflict
			}
			return nil, err
		}
		if g.Revoked || g.ID != b.GrantID || g.UserID != b.UserID || g.RouteID != b.RouteID || g.PublishedRouteID != b.RouteID || g.SubjectID != b.SubjectID || g.CredentialVersion != b.CredentialVersion || g.DeploymentID == "" || g.OutputID != outputID || g.OutputRevision != revision {
			return nil, ErrConflict
		}
		generated = append(generated, record, RecordWrite{Kind: "output-attribution-claims", ID: record.ID, Value: OutputAttributionClaim{Binding: b}})
	}
	return append(append([]RecordWrite{}, writes...), generated...), nil
}

// CompareServicePolicyAndGenerateRecords is the multi-instance equivalent of
// CompareServicePolicyAndGenerateRecord, including the final expiry recheck.
func (s *Store) CompareServicePolicyAndGenerateRecords(fence ServicePolicyFence, kind string, ids []string, compares []RecordCompare, sets []RecordSetCompare, build func(map[string]uint64) ([]RecordWrite, error)) (map[string]uint64, error) {
	return s.compareSetsAndGenerateRecords(kind, ids, compares, sets, build, &fence)
}

func legacyTransitConnectorID(subjectID, endpointID string) string {
	sum := sha256.Sum256([]byte(subjectID + ":" + endpointID))
	return "transit_" + base64.RawURLEncoding.EncodeToString(sum[:18])
}

func currentTransitConnectorID(subjectID, endpointID string) string {
	sum := sha256.Sum256([]byte(subjectID + "\x00" + endpointID))
	return "transit_" + hex.EncodeToString(sum[:])[:32]
}

// PurgeLegacyAttributionState deletes removed split-subsystem record kinds
// (output-attribution-intents, output-attribution-queue, principal-delegations,
// principal-provisioning-locks, principal-service-migrations), strips stale
// migrationId fields from agent-service-intents, and marks orphan unrevoked
// per-output sub-grants as revoked while removing their principals from
// forwarding-paths.
func (s *Store) PurgeLegacyAttributionState() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWriteTx()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	cleaned := 0
	rows, err := tx.Query(`SELECT kind, id FROM records WHERE kind IN ('output-attribution-queue','principal-delegations','principal-provisioning-locks','principal-service-migrations') OR (kind >= 'tenant/' AND kind < 'tenant0' AND kind LIKE 'tenant/%/output-attribution-intents')`)
	if err != nil {
		return 0, err
	}
	type recordRef struct{ kind, id string }
	var toDelete []recordRef
	for rows.Next() {
		var r recordRef
		if err = rows.Scan(&r.kind, &r.id); err != nil {
			rows.Close()
			return 0, err
		}
		toDelete = append(toDelete, r)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	for _, r := range toDelete {
		n, err := s.deleteTx(tx, r.kind, r.id)
		if err != nil {
			return 0, err
		}
		cleaned += int(n)
	}

	// Strip legacy migrationId from agent-service-intents if present.
	siRows, err := tx.Query(`SELECT id, data FROM records WHERE kind='agent-service-intents'`)
	if err != nil {
		return 0, err
	}
	type rawRow struct {
		kind, id string
		data     []byte
	}
	var serviceRows []rawRow
	for siRows.Next() {
		var r rawRow
		r.kind = "agent-service-intents"
		if err = siRows.Scan(&r.id, &r.data); err != nil {
			siRows.Close()
			return 0, err
		}
		serviceRows = append(serviceRows, r)
	}
	if err = siRows.Err(); err != nil {
		siRows.Close()
		return 0, err
	}
	siRows.Close()
	for _, r := range serviceRows {
		var obj map[string]any
		if s.open(r.kind, r.id, r.data, &obj) == nil {
			if _, has := obj["migrationId"]; has {
				delete(obj, "migrationId")
				if err = s.putTx(tx, r.kind, r.id, obj); err != nil {
					return 0, err
				}
				cleaned++
			}
		}
	}

	// Scan tenant/*/platform-entries for orphan unrevoked sub-grants (outputId != "")
	// whose owning output does not exist in published state with matching revision.
	peRows, err := tx.Query(`SELECT kind, id, data FROM records WHERE kind >= 'tenant/' AND kind < 'tenant0' AND kind LIKE 'tenant/%/platform-entries'`)
	if err != nil {
		return 0, err
	}
	var entryRows []rawRow
	for peRows.Next() {
		var r rawRow
		if err = peRows.Scan(&r.kind, &r.id, &r.data); err != nil {
			peRows.Close()
			return 0, err
		}
		entryRows = append(entryRows, r)
	}
	if err = peRows.Err(); err != nil {
		peRows.Close()
		return 0, err
	}
	peRows.Close()

	loadedPaths := map[string]*domain.ForwardingPath{}
	dirtyPaths := map[string]*domain.ForwardingPath{}
	type rawDeploymentDoc struct {
		doc map[string]any
		ir  domain.ServerDeploymentIR
	}
	loadedDeployments := map[string]*rawDeploymentDoc{}
	dirtyDeployments := map[string]*rawDeploymentDoc{}
	claimRows, err := tx.Query(`SELECT id, data FROM records WHERE kind = 'output-attribution-claims'`)
	if err != nil {
		return 0, err
	}
	var rawClaims []rawRow
	for claimRows.Next() {
		var cr rawRow
		if err = claimRows.Scan(&cr.id, &cr.data); err != nil {
			claimRows.Close()
			return 0, err
		}
		rawClaims = append(rawClaims, cr)
	}
	if err = claimRows.Err(); err != nil {
		claimRows.Close()
		return 0, err
	}
	claimRows.Close()
	now := time.Now().UTC()
	for _, r := range entryRows {
		owner, tail, ok := strings.Cut(strings.TrimPrefix(r.kind, "tenant/"), "/")
		if !ok || tail != "platform-entries" || !domain.ValidID(owner) {
			continue
		}
		var gMap map[string]any
		if s.open(r.kind, r.id, r.data, &gMap) != nil {
			continue
		}
		outputID, _ := gMap["outputId"].(string)
		if outputID == "" {
			continue
		}
		revoked, _ := gMap["revoked"].(bool)
		if revoked {
			continue
		}
		outputRev, _ := gMap["outputRevision"].(string)
		var out attributedOutputSummary
		validOwner := false
		if s.getTx(tx, TenantKind(owner, "outputs"), outputID, &out) == nil &&
			out.ID == outputID && out.Status == "published" &&
			out.Attribution != nil && out.Attribution.Revision == outputRev {
			for _, gid := range out.Attribution.Grants {
				if gid == r.id {
					validOwner = true
					break
				}
			}
		}
		if validOwner {
			continue
		}
		gMap["revoked"] = true
		if err = s.putTx(tx, r.kind, r.id, gMap); err != nil {
			return 0, err
		}
		cleaned++

		for _, cr := range rawClaims {
			var claim OutputAttributionClaim
			if s.open("output-attribution-claims", cr.id, cr.data, &claim) != nil {
				continue
			}
			if claim.Binding.UserID == owner && claim.Binding.GrantID == r.id {
				if _, err = s.deleteTx(tx, "output-attribution-claims", cr.id); err != nil {
					return 0, err
				}
			}
		}

		pubRouteID, _ := gMap["publishedRouteId"].(string)
		deploymentID, _ := gMap["deploymentId"].(string)
		subjectID, _ := gMap["subjectId"].(string)
		routeID, _ := gMap["routeId"].(string)
		if subjectID == "" {
			continue
		}
		if pubRouteID != "" {
			fp := loadedPaths[pubRouteID]
			if fp == nil {
				var loaded domain.ForwardingPath
				if s.getTx(tx, "forwarding-paths", pubRouteID, &loaded) == nil {
					fp = &loaded
					loadedPaths[pubRouteID] = fp
				}
			}
			if fp != nil {
				removedTransit := map[string]bool{}
				for _, hop := range fp.Hops {
					if hop.Kind == domain.PublishedHopManaged && hop.EndpointID != "" {
						removedTransit[legacyTransitConnectorID(subjectID, hop.EndpointID)] = true
						removedTransit[currentTransitConnectorID(subjectID, hop.EndpointID)] = true
					}
				}
				changed := false
				for i := range fp.Hops {
					hop := &fp.Hops[i]
					filtered := hop.Principals[:0]
					for _, pr := range hop.Principals {
						if pr.SubjectID == subjectID && (routeID == "" || pr.RouteID == routeID) {
							changed = true
							if pr.Action.Kind == "forward" && strings.HasPrefix(pr.Action.Ref, "transit_") {
								removedTransit[pr.Action.Ref] = true
							}
							continue
						}
						filtered = append(filtered, pr)
					}
					hop.Principals = filtered
					if len(hop.Connectors) > 0 {
						conns := hop.Connectors[:0]
						for _, c := range hop.Connectors {
							if removedTransit[c.ID] {
								changed = true
								continue
							}
							conns = append(conns, c)
						}
						hop.Connectors = conns
					}
				}
				if changed {
					fp.UpdatedAt = now
					dirtyPaths[pubRouteID] = fp
				}
			}
		}
		if deploymentID != "" && !strings.HasPrefix(deploymentID, "path_") {
			dep := loadedDeployments[deploymentID]
			if dep == nil {
				var doc map[string]any
				if s.getTx(tx, "server-deployments", deploymentID, &doc) == nil {
					if irRaw, err := json.Marshal(doc["ir"]); err == nil {
						var ir domain.ServerDeploymentIR
						if json.Unmarshal(irRaw, &ir) == nil {
							dep = &rawDeploymentDoc{doc: doc, ir: ir}
							loadedDeployments[deploymentID] = dep
						}
					}
				}
			}
			if dep != nil {
				changed := false
				for i := range dep.ir.Programs {
					prog := &dep.ir.Programs[i]
					filtered := prog.Principals[:0]
					removedRefs := map[string]bool{}
					for _, pr := range prog.Principals {
						if pr.SubjectID == subjectID && (routeID == "" || pr.RouteID == routeID) {
							changed = true
							if pr.Action.Kind == "forward" && strings.HasPrefix(pr.Action.Ref, "transit_") {
								removedRefs[pr.Action.Ref] = true
							}
							continue
						}
						filtered = append(filtered, pr)
					}
					prog.Principals = filtered
					if len(removedRefs) > 0 && len(prog.Connectors) > 0 {
						conns := prog.Connectors[:0]
						for _, c := range prog.Connectors {
							if removedRefs[c.ID] {
								continue
							}
							conns = append(conns, c)
						}
						prog.Connectors = conns
					}
				}
				if changed {
					dep.doc["ir"] = dep.ir
					dep.doc["updatedAt"] = now
					dirtyDeployments[deploymentID] = dep
				}
			}
		}
	}
	for id, fp := range dirtyPaths {
		if err = s.putTx(tx, "forwarding-paths", id, *fp); err != nil {
			return 0, err
		}
	}
	for id, dep := range dirtyDeployments {
		if err = s.putTx(tx, "server-deployments", id, dep.doc); err != nil {
			return 0, err
		}
	}

	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return cleaned, nil
}
