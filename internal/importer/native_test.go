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
