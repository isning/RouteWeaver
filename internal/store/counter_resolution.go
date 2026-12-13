package store

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// PendingCounterBatch retains the full encrypted original after automatic
// baseline recovery so unresolved historical evidence is never deleted or
// retroactively charged in the current cycle.
type PendingCounterBatch struct {
	ReceiptID string          `json:"receiptId"`
	Batch     CounterBatch    `json:"batch"`
	Original  json.RawMessage `json:"original"`
	Reason    string          `json:"reason"`
	CreatedAt time.Time       `json:"createdAt"`
}
type BaselineSample struct {
	IntervalStart     time.Time `json:"intervalStart,omitempty"`
	MeasurementLayer  string    `json:"measurementLayer,omitempty"`
	SampleID          string    `json:"sampleId"`
	UserID            string    `json:"userId"`
	CounterEpoch      string    `json:"counterEpoch"`
	UnattributedBytes uint64    `json:"unattributedBytes,string"`
	ObservedAt        time.Time `json:"observedAt"`
}
type BaselineResolution struct {
	InstanceID string           `json:"instanceId"`
	ReceiptID  string           `json:"receiptId"`
	Digest     string           `json:"digest"`
	ActorID    string           `json:"actorId"`
	Reason     string           `json:"reason"`
	At         time.Time        `json:"at"`
	Samples    []BaselineSample `json:"samples"`
}

func counterKey(instance string, sample CounterSample) string {
	return strings.Join([]string{instance, sample.SubjectID, sample.RouteID, sample.MeasurementLayer, sample.CounterEpoch}, ":")
}
func sampleBindingKey(instance string, sample CounterSample) string {
	return bindingKey(MeterBinding{InstanceID: instance, SubjectID: sample.SubjectID, RouteID: sample.RouteID, PolicyRevision: sample.PolicyRevision, CycleID: sample.CycleID, MeasurementLayer: sample.MeasurementLayer})
}
func (s *Store) getTx(tx *sql.Tx, kind, id string, out any) error {
	var raw []byte
	e := tx.QueryRow(`SELECT data FROM records WHERE kind=? AND id=?`, kind, id).Scan(&raw)
	if e == sql.ErrNoRows {
		return ErrNotFound
	}
	if e != nil {
		return e
	}
	return s.open(kind, id, raw, out)
}
