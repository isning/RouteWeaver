package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
)

func TestBackupExportPublishesVerifiedArchiveOnce(t *testing.T) {
	root := t.TempDir()
	s, err := store.Open(filepath.Join(root, "source.db"), bytes.Repeat([]byte{32}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const token = "synthetic-admin-token-for-backup-export"
	const passphrase = "synthetic-backup-passphrase"
	if err := s.Put("export-test", "fixture", map[string]string{"value": "synthetic-export-content"}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(httpapi.New(s, render.Default(), token, ""))
	defer server.Close()
	out := filepath.Join(root, "snapshot.age")
	args := []string{"--url", server.URL, "--out", out}
	export := func() error {
		return runBackupExport(context.Background(), args, strings.NewReader(passphrase+"\n"), func(string) string { return token })
	}
	if err := export(); err != nil {
		t.Fatal(err)
	}
	archive, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(out)
	if err != nil || info.Mode().Perm() != 0600 || bytes.Contains(archive, []byte("synthetic-export-content")) {
		t.Fatalf("invalid private archive output: %v", err)
	}
	if err := export(); err == nil {
		t.Fatal("export overwrote an existing archive")
	}
	after, err := os.ReadFile(out)
	if err != nil || !bytes.Equal(after, archive) {
		t.Fatal("repeat export changed the archive")
	}
}

func TestBackupExportRejectsBadArchiveAndRedirect(t *testing.T) {
	for _, redirect := range []bool{false, true} {
		root := t.TempDir()
		redirectReached := make(chan struct{}, 1)
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			redirectReached <- struct{}{}
		}))
		source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if redirect {
				http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte("truncated"))
		}))
		err := runBackupExport(context.Background(), []string{"--url", source.URL, "--out", filepath.Join(root, "archive.age")},
			strings.NewReader("synthetic-backup-passphrase"), func(string) string { return "synthetic-admin-token-for-backup-export" })
		source.Close()
		target.Close()
		if err == nil {
			t.Fatal("invalid response published as backup")
		}
		if len(redirectReached) != 0 {
			t.Fatal("backup exporter followed a redirect")
		}
		if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
			t.Fatalf("failed export left output: %v", err)
		}
	}
}

func TestBackupExportRejectsBareTrailingQuery(t *testing.T) {
	err := runBackupExport(
		context.Background(),
		[]string{"--url", "http://127.0.0.1:8080?", "--out", filepath.Join(t.TempDir(), "archive.age")},
		strings.NewReader("synthetic-backup-passphrase\n"),
		func(string) string { return "synthetic-admin-token-for-backup-export" },
	)
	if err == nil || !strings.Contains(err.Error(), "invalid control plane origin") {
		t.Fatalf("expected invalid control plane origin error, got %v", err)
	}
}
