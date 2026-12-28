package store

import (
	"database/sql"
	"encoding/json"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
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
		return invalidInputf("valid owner and output id required")
	}
	if len(newBindings) > 0 {
		if expectedPolicy == nil || expectedPolicy.UserID != owner || !domain.ValidID(attributionRevision) || len(newBindings) > 100 {
			return invalidInputf("bounded complete output attribution required")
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
		return nil, invalidInputf("bounded complete output attribution required")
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
			return nil, invalidInputf("attribution requires managed entry runtime")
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
