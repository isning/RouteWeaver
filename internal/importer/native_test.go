package importer

import (
	"errors"
	"testing"
)

func TestParseNativeMihomoRejectsAliasesAndDuplicateKeys(t *testing.T) {
	aliasBomb := []byte(`
a: &a ["x", "x"]
proxies:
  - name: n1
    type: socks5
    server: 192.0.2.1
    port: 1080
extra: *a
`)
	if _, err := Parse(Request{
		SourceID: "src-1", SourceName: "Mihomo", OwnerID: "owner-1", SnapshotID: "snap-1",
		Format: "mihomo", Data: aliasBomb,
	}); !errors.Is(err, ErrInput) {
		t.Fatalf("expected ErrInput for YAML alias bomb, got %v", err)
	}

	dupKeys := []byte(`
proxies:
  - name: n1
    type: socks5
    server: 192.0.2.1
    port: 1080
proxies:
  - name: n2
    type: socks5
    server: 192.0.2.2
    port: 1080
`)
	if _, err := Parse(Request{
		SourceID: "src-1", SourceName: "Mihomo", OwnerID: "owner-1", SnapshotID: "snap-1",
		Format: "mihomo", Data: dupKeys,
	}); !errors.Is(err, ErrInput) {
		t.Fatalf("expected ErrInput for duplicate YAML mapping keys, got %v", err)
	}
}

func TestNativeAndXrayImportersSkipInvalidNodesWithWarnings(t *testing.T) {
	mihomoData := []byte(`
proxies:
  - name: good
    type: socks5
    server: 192.0.2.10
    port: 1080
  - name: bad
    type: unsupported-proto
    server: 192.0.2.11
    port: 1080
`)
	got, err := Parse(Request{SourceID: "s1", SourceName: "M", OwnerID: "o1", SnapshotID: "sn1", Format: "mihomo", Data: mihomoData})
	if err != nil || len(got.Snapshot.Endpoints) != 1 {
		t.Fatalf("mihomo partial import failed: len=%d err=%v", len(got.Snapshot.Endpoints), err)
	}
	foundSkip := false
	for _, w := range got.Warnings {
		if w.Code == "skipped-node" {
			foundSkip = true
		}
	}
	if !foundSkip {
		t.Fatalf("expected skipped-node warning for mihomo, got %+v", got.Warnings)
	}

	xrayNodesData := []byte(`[
  {"remarks":"good","outbounds":[{"protocol":"socks","settings":{"servers":[{"address":"192.0.2.10","port":1080}]}}]},
  {"remarks":"bad","outbounds":[{"protocol":"unknown","settings":{}}]}
]`)
	got, err = Parse(Request{SourceID: "s2", SourceName: "X", OwnerID: "o1", SnapshotID: "sn2", Format: "xray-nodes", Data: xrayNodesData})
	if err != nil || len(got.Snapshot.Endpoints) != 1 {
		t.Fatalf("xray-nodes partial import failed: len=%d err=%v", len(got.Snapshot.Endpoints), err)
	}

	xrayConfigData := []byte(`{
  "outbounds": [
    {"tag":"good","protocol":"socks","settings":{"servers":[{"address":"192.0.2.10","port":1080}]}},
    {"tag":"bad","protocol":"vless","settings":{"vnext":[]}}
  ]
}`)
	got, err = Parse(Request{SourceID: "s3", SourceName: "XC", OwnerID: "o1", SnapshotID: "sn3", Format: "xray-config", Data: xrayConfigData})
	if err != nil || len(got.Snapshot.Endpoints) != 1 {
		t.Fatalf("xray-config partial import failed: len=%d err=%v", len(got.Snapshot.Endpoints), err)
	}

	allInvalidMihomo := []byte(`
proxies:
  - name: bad
    type: unsupported-proto
    server: 192.0.2.11
    port: 1080
`)
	if _, err := Parse(Request{SourceID: "s4", SourceName: "M", OwnerID: "o1", SnapshotID: "sn4", Format: "mihomo", Data: allInvalidMihomo}); !errors.Is(err, ErrInput) {
		t.Fatalf("expected ErrInput when all mihomo nodes are invalid, got %v", err)
	}
}
