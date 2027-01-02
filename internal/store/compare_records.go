package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"time"
)

// RecordCompare fences an input of a related-record transaction. Expected nil
// means the record must not exist. JSON numbers retain their full precision.
type RecordCompare struct {
	Kind                             string
	ID                               string
	Expected                         any
	AllowObservationHeartbeatAdvance bool
}

// RecordSetCompare fences membership as well as existing values: a newly added
// dependent record must invalidate a reviewed update too.
type RecordSetCompare struct {
	Kind string
	IDs  []string
}

// CompareAndPutRecords commits a group of encrypted records only if every
// reviewed input still matches, preventing partial updates or stale references.
func (s *Store) CompareAndPutRecords(compares []RecordCompare, writes []RecordWrite) error {
	return s.CompareSetsAndPutRecords(compares, nil, writes)
}

func (s *Store) CompareSetsAndPutRecords(compares []RecordCompare, sets []RecordSetCompare, writes []RecordWrite) error {
	return s.compareSetsAndPutRecords(compares, sets, writes, nil)
}

// CompareSetsAndMutateRecords atomically verifies all compares and set
// memberships, writes records, and removes specified records in one write
// transaction. Every removal must exist; if a compare, set, or removal fails,
// no changes are committed.
func (s *Store) CompareSetsAndMutateRecords(compares []RecordCompare, sets []RecordSetCompare, writes []RecordWrite, removals []RecordDelete) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = s.compareRecordsTx(tx, compares, sets); e != nil {
		return e
	}
	for _, w := range writes {
		if e = s.putTx(tx, w.Kind, w.ID, w.Value); e != nil {
			return e
		}
	}
	for _, r := range removals {
		n, err := s.deleteTx(tx, r.Kind, r.ID)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
	}
	return tx.Commit()
}

func (s *Store) compareSetsAndPutRecords(compares []RecordCompare, sets []RecordSetCompare, writes []RecordWrite, fence *ServicePolicyFence) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fence != nil {
		if e := s.warmServicePolicyUsageWindowsLocked(*fence); e != nil {
			return e
		}
	}
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = s.compareRecordsTx(tx, compares, sets); e != nil {
		return e
	}
	if fence != nil {
		if e = s.checkServicePolicyFenceTx(tx, *fence); e != nil {
			return e
		}
	}
	for _, w := range writes {
		if e = s.putTx(tx, w.Kind, w.ID, w.Value); e != nil {
			return e
		}
	}
	return tx.Commit()
}

// compareRecordsTx runs under the store transaction and mutation lock.
func (s *Store) compareRecordsTx(tx *sql.Tx, compares []RecordCompare, sets []RecordSetCompare) error {
	var e error
	for _, set := range sets {
		rows, err := tx.Query(`SELECT id FROM records WHERE kind=? ORDER BY id`, set.Kind)
		if err != nil {
			return err
		}
		actual := []string{}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			actual = append(actual, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		expected := append([]string{}, set.IDs...)
		sort.Strings(expected)
		if !reflect.DeepEqual(actual, expected) {
			return ErrConflict
		}
	}
	for _, c := range compares {
		var encrypted []byte
		e = tx.QueryRow(`SELECT data FROM records WHERE kind=? AND id=?`, c.Kind, c.ID).Scan(&encrypted)
		if c.Expected == nil {
			if e == sql.ErrNoRows {
				continue
			}
			if e == nil {
				return ErrConflict
			}
			return e
		}
		if e == sql.ErrNoRows {
			return ErrConflict
		}
		if e != nil {
			return e
		}
		var raw json.RawMessage
		if e = s.open(c.Kind, c.ID, encrypted, &raw); e != nil {
			return e
		}
		expected, e := json.Marshal(c.Expected)
		if e != nil {
			return e
		}
		var actual, want any
		a := json.NewDecoder(bytes.NewReader(raw))
		a.UseNumber()
		if e = a.Decode(&actual); e != nil {
			return e
		}
		b := json.NewDecoder(bytes.NewReader(expected))
		b.UseNumber()
		if e = b.Decode(&want); e != nil {
			return e
		}
		if !reflect.DeepEqual(actual, want) {
			if c.Kind == "agent-observations" && c.AllowObservationHeartbeatAdvance && sameObservationHeartbeatAdvance(actual, want) {
				continue
			}
			return ErrConflict
		}
	}
	return nil
}

func sameObservationHeartbeatAdvance(actual, want any) bool {
	aMap, okA := actual.(map[string]any)
	wMap, okW := want.(map[string]any)
	if !okA || !okW {
		return false
	}
	aSeq, okAS := parseUintField(aMap["reportSequence"])
	wSeq, okWS := parseUintField(wMap["reportSequence"])
	if !okAS || !okWS || aSeq < wSeq {
		return false
	}
	aCopy := make(map[string]any, len(aMap))
	for k, v := range aMap {
		if k != "reportSequence" {
			aCopy[k] = v
		}
	}
	wCopy := make(map[string]any, len(wMap))
	for k, v := range wMap {
		if k != "reportSequence" {
			wCopy[k] = v
		}
	}
	if aObs, ok := aCopy["observed"].(map[string]any); ok {
		wObs, okW := wCopy["observed"].(map[string]any)
		if !okW {
			return false
		}
		aRaw, aHas := aObs["observedAt"]
		wRaw, wHas := wObs["observedAt"]
		if aHas != wHas {
			return false
		}
		if aHas {
			aTimeStr, okAT := aRaw.(string)
			wTimeStr, okWT := wRaw.(string)
			if !okAT || !okWT {
				return false
			}
			if aTimeStr != "" && wTimeStr != "" {
				aTime, errA := time.Parse(time.RFC3339Nano, aTimeStr)
				wTime, errW := time.Parse(time.RFC3339Nano, wTimeStr)
				if errA != nil || errW != nil || aTime.Before(wTime) {
					return false
				}
			} else if aTimeStr != wTimeStr {
				return false
			}
		}
		aObsCopy := make(map[string]any, len(aObs))
		for k, v := range aObs {
			if k != "observedAt" {
				aObsCopy[k] = v
			}
		}
		wObsCopy := make(map[string]any, len(wObs))
		for k, v := range wObs {
			if k != "observedAt" {
				wObsCopy[k] = v
			}
		}
		aCopy["observed"] = aObsCopy
		wCopy["observed"] = wObsCopy
	}
	return reflect.DeepEqual(aCopy, wCopy)
}

func parseUintField(v any) (uint64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, true
	case string:
		if x == "" {
			return 0, true
		}
		u, err := strconv.ParseUint(x, 10, 64)
		return u, err == nil
	case json.Number:
		u, err := strconv.ParseUint(x.String(), 10, 64)
		return u, err == nil
	default:
		return 0, false
	}
}
