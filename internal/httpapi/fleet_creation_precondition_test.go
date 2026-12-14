package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"testing"

	"routeweaver/internal/fleet"
)

func reviewedFleetCreation(t *testing.T, f fleetFixture, id string) map[string]any {
	t.Helper()
	plan := f.post(t, "admin/fleet-batches/preview", f.in, 200)
	raw, err := json.Marshal(f.in)
	if err != nil {
		t.Fatal(err)
	}
	var input map[string]any
	if err = json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	input["id"] = id
	input["expectedFingerprint"] = plan["fingerprint"]
	input["leaseSeconds"] = 300
	return input
}

func requestFleetCreation(client *http.Client, base string, input any, headers http.Header) (int, map[string]any, string, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return 0, nil, "", err
	}
	request, err := http.NewRequest("POST", base+"/api/admin/fleet-batches", bytes.NewReader(raw))
	if err != nil {
		return 0, nil, "", err
	}
	request.Header = headers.Clone()
	if request.Header == nil {
		request.Header = http.Header{}
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return 0, nil, "", err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return response.StatusCode, nil, string(body), err
	}
	var value map[string]any
	err = json.Unmarshal(body, &value)
	return response.StatusCode, value, string(body), err
}

func createFleetWithCondition(t *testing.T, f fleetFixture, input any, conditions ...string) (int, map[string]any, string) {
	t.Helper()
	headers := http.Header{}
	for _, condition := range conditions {
		headers.Add("If-None-Match", condition)
	}
	code, value, raw, err := requestFleetCreation(operatorClient(), f.srv.URL, input, headers)
	if err != nil {
		t.Fatal(err)
	}
	return code, value, raw
}

type fleetLostCreateReplyTransport struct {
	dropped bool
}

func (tr *fleetLostCreateReplyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	response, err := (operatorTransport{}).RoundTrip(r)
	if err != nil {
		return response, err
	}
	if !tr.dropped && r.Method == "POST" && r.URL.Path == "/api/admin/fleet-batches" && response.StatusCode == 201 {
		tr.dropped = true
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
		return nil, io.ErrUnexpectedEOF
	}
	return response, nil
}

func requireOnlyPlannedFleetBatch(t *testing.T, base, id string) fleet.Batch {
	t.Helper()
	code, _, raw := req(t, operatorClient(), "GET", base+"/api/admin/fleet-batches", "", nil)
	var batches []fleet.Batch
	if err := json.Unmarshal([]byte(raw), &batches); err != nil || code != 200 || len(batches) != 1 || batches[0].ID != id {
		t.Fatalf("expected exactly one batch %s: %d %s (%v)", id, code, raw, err)
	}
	batch := batches[0]
	if batch.Status != "planned" {
		t.Fatalf("creation executed batch: %+v", batch)
	}
	for _, target := range batch.Targets {
		if len(target.Attempts) != 0 || target.Status != "planned" {
			t.Fatalf("creation executed target: %+v", target)
		}
		code, state, raw := req(t, operatorClient(), "GET", base+"/api/agent/instances/"+target.InstanceID+"/state", "", nil)
		if code != 200 || state["desired"] != nil {
			t.Fatalf("creation changed desired state: %d %s", code, raw)
		}
	}
	return batch
}

func TestFleetGuardedCreationDoesNotTreatStoreReadFailureAsConflict(t *testing.T) {
	f := newFleetFixture(t)
	input := reviewedFleetCreation(t, f, "batch_read_failure")
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}
	code, rejected, raw := createFleetWithCondition(t, f, input, "*")
	if code != 500 || rejected["code"] == "FLEET_CREATION_CONFLICT" {
		t.Fatalf("failed existence read must not invent an occupied slot: %d %s", code, raw)
	}
}

func TestFleetGuardedCreationDoesNotBypassRequestSecurity(t *testing.T) {
	f := newFleetFixture(t)
	input := reviewedFleetCreation(t, f, "batch_secure")
	user := inviteClient(t, f.s, f.srv, "fleet-create-user")
	for _, test := range []struct {
		client  *http.Client
		headers http.Header
		code    int
	}{
		{http.DefaultClient, http.Header{"If-None-Match": {"*"}}, 401},
		{user.c, http.Header{"If-None-Match": {"*"}}, 403},
		{user.c, http.Header{"If-None-Match": {"*"}, "X-Csrf-Token": {user.csrf}}, 403},
		{operatorClient(), http.Header{"If-None-Match": {"*"}, "Origin": {"https://foreign.example"}}, 403},
	} {
		code, _, raw, err := requestFleetCreation(test.client, f.srv.URL, input, test.headers)
		if err != nil || code != test.code {
			t.Fatalf("guarded request security: want %d, got %d %s (%v)", test.code, code, raw, err)
		}
	}
	input["actorId"] = "forged-actor"
	if code, _, raw := createFleetWithCondition(t, f, input, "*"); code != 400 {
		t.Fatalf("guard accepted caller-selected actor: %d %s", code, raw)
	}
	if code, _, raw := req(t, operatorClient(), "GET", f.srv.URL+"/api/admin/fleet-batches/batch_secure", "", nil); code != 404 {
		t.Fatalf("rejected request created a batch: %d %s", code, raw)
	}
}

func TestFleetCreationNeverOverwritesOccupiedBatchLedger(t *testing.T) {
	f := newFleetFixture(t)
	input := reviewedFleetCreation(t, f, "batch_immutable_ledger")
	if code, _, raw := createFleetWithCondition(t, f, input, "*"); code != 201 {
		t.Fatalf("initial create: %d %s", code, raw)
	}
	before := requireOnlyPlannedFleetBatch(t, f.srv.URL, "batch_immutable_ledger")

	mutated := reviewedFleetCreation(t, f, "batch_immutable_ledger")
	mutated["leaseSeconds"] = 900
	code, rejected, raw := createFleetWithCondition(t, f, mutated, "*")
	if code != 412 || rejected["code"] != "FLEET_CREATION_CONFLICT" {
		t.Fatalf("expected occupied batch ID conflict 412, got %d %s", code, raw)
	}
	after := requireOnlyPlannedFleetBatch(t, f.srv.URL, "batch_immutable_ledger")
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("occupied ID retry mutated persisted fleet batch: before=%+v after=%+v", before, after)
	}
}
