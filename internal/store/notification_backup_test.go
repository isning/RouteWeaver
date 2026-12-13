package store_test

import (
	"bytes"
	"context"
	"path/filepath"
	"routeweaver/internal/notifications"
	"routeweaver/internal/store"
	"strings"
	"testing"
	"time"
)

func TestNotificationBackupRejectsIncompleteIndexesWithoutReplacingTarget(t *testing.T) {
	source, err := store.Open(filepath.Join(t.TempDir(), "source"), bytes.Repeat([]byte{61}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if _, err = notifications.New(source, nil).TestWithSettingsRevision("in-app", notifications.Recipient{ID: "admin", Role: "admin", Enabled: true}, time.Now().UTC(), nil); err != nil {
		t.Fatal(err)
	}
	snapshot, err := source.ExportSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	target, err := store.Open(filepath.Join(t.TempDir(), "target"), bytes.Repeat([]byte{62}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if err = target.Put("test-marker", "keep", map[string]string{"value": "unchanged"}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"notification-pending", "notification-inbox/", "notification-history"} {
		broken := snapshot
		broken.Records = append([]store.BackupRecord{}, snapshot.Records...)
		found := false
		for i, r := range broken.Records {
			if strings.HasPrefix(r.Kind, kind) {
				broken.Records = append(broken.Records[:i], broken.Records[i+1:]...)
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("fixture lacks %s", kind)
		}
		if err = target.ImportSnapshot(context.Background(), broken); err == nil {
			t.Fatalf("incomplete %s backup accepted", kind)
		}
		var marker map[string]string
		if err = target.Get("test-marker", "keep", &marker); err != nil || marker["value"] != "unchanged" {
			t.Fatalf("failed restore changed target: %v", err)
		}
	}


}
