package httpapi_test

import (
	"encoding/json"
	"testing"
)

func TestFleetCreateOtherFailureDoesNotClaimReviewChanged(t *testing.T) {
	f := newFleetFixture(t)
	raw, _ := json.Marshal(f.in)
	var in map[string]any
	json.Unmarshal(raw, &in)
	in["leaseSeconds"] = 1
	response := f.post(t, "admin/fleet-batches", in, 400)
	if response["code"] == "FLEET_REVIEW_CHANGED" {
		t.Fatalf("unrelated rejection classified as review drift: %#v", response)
	}
}

func TestFleetOwnershipConflictDoesNotClaimFingerprintChanged(t *testing.T) {
	f := newFleetFixture(t)
	publishOwned(t, f, f.in.DeploymentID, 200)
	copyOwned(t, f, "other-deployment")
	f.in.DeploymentID = "other-deployment"
	raw, _ := json.Marshal(f.in)
	var in map[string]any
	json.Unmarshal(raw, &in)
	in["leaseSeconds"] = 300
	in["expectedFingerprint"] = "previous-review"
	response := f.post(t, "admin/fleet-batches", in, 409)
	if response["code"] == "FLEET_REVIEW_CHANGED" {
		t.Fatalf("ownership conflict classified as fingerprint drift: %#v", response)
	}
}
