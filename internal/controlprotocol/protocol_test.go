package controlprotocol

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"routeweaver/internal/domain"
)

func TestWirePreservesLargeGenerationAsDecimalString(t *testing.T) {
	d := Desired{Generation: 9007199254740993}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"generation":"9007199254740993"`) {
		t.Fatalf("generation lost JSON precision: %s", b)
	}
	var restored Desired
	if err = json.Unmarshal(b, &restored); err != nil || restored.Generation != 9007199254740993 {
		t.Fatalf("roundtrip: %+v %v", restored, err)
	}
	if err = json.Unmarshal([]byte(`{"generation":9007199254740993}`), &restored); err == nil {
		t.Fatal("numeric generation accepted")
	}
}
func TestArtifactIntegrityIsCanonicalAndScopeBound(t *testing.T) {
	a := []domain.Artifact{{Path: "b.json", Content: "{}"}, {Path: "a.json", Content: "[]"}}
	digest, err := ArtifactDigest(a)
	if err != nil {
		t.Fatal(err)
	}
	reversed := []domain.Artifact{a[1], a[0]}
	same, err := ArtifactDigest(reversed)
	if err != nil || same != digest {
		t.Fatal("artifact order changed canonical digest")
	}
	scope := Scope{NodeID: "node-a", InstanceID: "core-a", EnrollmentEpoch: "epoch-a"}
	d := Desired{Scope: scope, Generation: 1, RevisionID: "revision-a", OperationID: "operation-a", EntryFile: "a.json", Artifacts: a, Digest: digest}
	if err = ValidateDesired(d, scope); err != nil {
		t.Fatal(err)
	}
	foreign := scope
	foreign.EnrollmentEpoch = "epoch-b"
	if ValidateDesired(d, foreign) == nil {
		t.Fatal("foreign epoch accepted")
	}
	d.Artifacts[0].Content = "changed"
	if ValidateDesired(d, scope) == nil {
		t.Fatal("artifact change missed")
	}
}

func TestMeterDigestExcludesOnlyReceiptDigestField(t *testing.T) {
	b := MeterBatch{StreamEpoch: "stream", Sequence: 1, Samples: []MeterSample{{SampleID: "sample-a", CumulativeBytes: 10}}}
	first, err := MeterBatchDigest(b)
	if err != nil {
		t.Fatal(err)
	}
	b.Digest = "prior-digest"
	same, _ := MeterBatchDigest(b)
	if first != same {
		t.Fatal("digest included itself")
	}
	b.Sequence = 2
	other, _ := MeterBatchDigest(b)
	if other == first {
		t.Fatal("sequence not bound to batch digest")
	}
}

func TestGeoDataArtifactEncodingIsBoundToFileAndAdapter(t *testing.T) {
	scope := Scope{NodeID: "node", InstanceID: "core", EnrollmentEpoch: "epoch"}
	d := Desired{
		Scope: scope, AdapterID: "routeweaver/managed-xray", Generation: 1,
		RevisionID: "revision", OperationID: "operation", EntryFile: "config.json",
		Artifacts: []domain.Artifact{
			{Path: "config.json", Content: "{}"},
			{Path: "geosite.dat", Encoding: "base64", Content: "/wA="},
		},
	}
	var err error
	d.Digest, err = ArtifactDigest(d.Artifacts)
	if err != nil || ValidateDesired(d, scope) != nil {
		t.Fatal("encoded managed Xray geodata was rejected")
	}
	d.AdapterID = "routeweaver/managed-sing-box"
	if ValidateDesired(d, scope) == nil {
		t.Fatal("geodata was accepted for an unrelated adapter")
	}
	for _, artifact := range []domain.Artifact{
		{Path: "config.json", Encoding: "base64", Content: "e30="},
		{Path: "geoip.dat", Encoding: "base64", Content: "/wA=\n"},
		{Path: "geosite.dat", Encoding: "raw", Content: "payload"},
	} {
		if _, err := ArtifactDigest([]domain.Artifact{artifact}); err == nil {
			t.Errorf("invalid encoding accepted for %s", artifact.Path)
		}
	}
}

func TestCompressedGeoDataRejectsTrailingAndOversizedPayloads(t *testing.T) {
	asset, err := EncodeGeoDataArtifact("geosite.dat", []byte{255, 0, 1})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := ArtifactBytes(asset)
	if err != nil || !bytes.Equal(decoded, []byte{255, 0, 1}) {
		t.Fatalf("compressed artifact did not round-trip: %v", err)
	}
	wire, err := base64.StdEncoding.DecodeString(asset.Content)
	if err != nil {
		t.Fatal(err)
	}
	trailing := asset
	trailing.Content = base64.StdEncoding.EncodeToString(append(bytes.Clone(wire), wire...))
	if _, err := ArtifactBytes(trailing); err == nil {
		t.Fatal("accepted an extra gzip stream")
	}
	var bomb bytes.Buffer
	writer := gzip.NewWriter(&bomb)
	if _, err := writer.Write(make([]byte, MaxGeoDataFileBytes+1)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	oversized := asset
	oversized.Content = base64.StdEncoding.EncodeToString(bomb.Bytes())
	if _, err := ArtifactBytes(oversized); err == nil {
		t.Fatal("accepted oversized decoded geodata")
	}
}
