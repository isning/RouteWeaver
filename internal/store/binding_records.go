package store

import (
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
)

// Binding record builders are pure. An application transaction creating a grant
// and its bindings together must separately fence authoritative inventory,
// account, grant/version and deployment inputs and require new binding absence.
// They do not authorize caller-supplied references or perform database writes.
func EntryAdmissionBindingRecord(v EntryAdmissionBinding) (RecordWrite, error) {
	if (v.OutputID != "" || v.OutputRevision != "") && (!domain.ValidID(v.OutputID) || !domain.ValidID(v.OutputRevision)) {
		return RecordWrite{}, invalidInputf("complete output attribution identity required")
	}
	for _, id := range []string{v.ID, v.InstanceID, v.EntryID, v.SubjectID, v.UserID, v.RouteID, v.GrantID, v.CredentialVersion} {
		if !domain.ValidID(id) {
			return RecordWrite{}, invalidInputf("valid explicit entry binding identities required")
		}
	}
	return RecordWrite{Kind: "entry-admission-bindings", ID: admissionBindingKey(v.InstanceID, v.EntryID, v.SubjectID, v.CredentialVersion), Value: v}, nil
}
func MeterBindingRecord(v MeterBinding) (RecordWrite, error) {
	for _, id := range []string{v.ID, v.InstanceID, v.SubjectID, v.UserID, v.RouteID, v.PolicyRevision, v.CycleID} {
		if !domain.ValidID(id) {
			return RecordWrite{}, invalidInputf("binding requires explicit valid identities")
		}
	}
	if v.MeasurementLayer != "entry_payload" && v.MeasurementLayer != entrypolicy.MeasurementLayer && v.MeasurementLayer != "provider_in_out" {
		return RecordWrite{}, invalidInputf("unsupported measurement layer")
	}
	if v.LedgerMode != "" && v.LedgerMode != "counter" && v.LedgerMode != "admission-budget" && v.LedgerMode != SingBoxNativeLedgerMode && v.LedgerMode != XrayNativeLedgerMode {
		return RecordWrite{}, invalidInputf("unsupported ledger mode")
	}
	if v.LedgerMode == "admission-budget" && v.MeasurementLayer != entrypolicy.MeasurementLayer {
		return RecordWrite{}, invalidInputf("budget ledger mode is only for verified managed entry payload")
	}
	if v.LedgerMode == SingBoxNativeLedgerMode && v.MeasurementLayer != "entry_payload" {
		return RecordWrite{}, invalidInputf("sing-box native ledger mode requires entry payload measurement")
	}
	if v.LedgerMode == XrayNativeLedgerMode && v.MeasurementLayer != "entry_payload" {
		return RecordWrite{}, invalidInputf("Xray native ledger mode requires entry payload measurement")
	}
	return RecordWrite{Kind: "meter-bindings", ID: bindingKey(v), Value: v}, nil
}
