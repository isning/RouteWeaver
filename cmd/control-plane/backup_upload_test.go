package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"routeweaver/internal/backup"
	"routeweaver/internal/store"
)

func TestBackupUploadVerifiesRemoteObjectAndSupportsRetry(t *testing.T) {
	root := t.TempDir()
	s, err := store.Open(filepath.Join(root, "backup.db"), bytes.Repeat([]byte{32}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Put("rehearsal-fixture", "record", map[string]string{"value": "restored"}); err != nil {
		t.Fatal(err)
	}
	const password = "synthetic-backup-upload-password"
	const destinationToken = "synthetic-storage-only-token"
	var archive bytes.Buffer
	if err := backup.CreateStream(context.Background(), s, password, &archive, backup.DefaultLimits()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "backup.age")
	if err := os.WriteFile(path, archive.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var remote []byte
	puts := 0
	verified := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path != "/backup.age" || r.Header.Get("Authorization") != "Bearer "+destinationToken {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.Method {
		case http.MethodPut:
			if r.Header.Get("If-None-Match") != "*" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if remote != nil {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			remote, _ = io.ReadAll(r.Body)
			puts++
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			verified = true
			_, _ = w.Write(remote)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()
	getenv := func(key string) string {
		if key == "ROUTEWEAVER_BACKUP_DESTINATION_TOKEN" {
			return destinationToken
		}
		return ""
	}
	upload := func(passphrase string) error {
		return runBackupUpload(context.Background(), []string{"--archive", path, "--url", server.URL + "/backup.age"},
			strings.NewReader(passphrase), getenv)
	}
	download := func(out string) error {
		return runBackupDownload(context.Background(), []string{"--url", server.URL + "/backup.age", "--out", out},
			strings.NewReader(password), getenv)
	}
	if err := upload("synthetic-invalid-password"); err == nil {
		t.Fatal("upload accepted an unreadable archive")
	}
	mu.Lock()
	validatedLocally := puts == 0 && !verified
	mu.Unlock()
	if !validatedLocally {
		t.Fatal("unverified archive reached remote storage")
	}
	for range 2 {
		if err := upload(password); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	correct := puts == 1 && verified && bytes.Equal(remote, archive.Bytes())
	mu.Unlock()
	if !correct {
		t.Fatal("archive was not stored and verified exactly once")
	}
	retrieved := filepath.Join(root, "retrieved.age")
	if err := download(retrieved); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(retrieved)
	if err != nil || !bytes.Equal(data, archive.Bytes()) {
		t.Fatalf("retrieved archive differs: %v", err)
	}
	info, err := os.Stat(retrieved)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("retrieved archive is not private: %v", err)
	}
	if err := download(retrieved); err == nil {
		t.Fatal("download overwrote an existing archive")
	}
	targetKey := bytes.Repeat([]byte{42}, 32)
	targetDB := filepath.Join(root, "rehearsal.db")
	restore := func(passphrase string) error {
		return runBackupRestore(context.Background(), []string{"--archive", retrieved, "--db", targetDB},
			strings.NewReader(passphrase), io.Discard, func(string) string { return hex.EncodeToString(targetKey) })
	}
	if err := restore("synthetic-invalid-password"); err == nil {
		t.Fatal("restore accepted wrong password")
	}
	if _, err := os.Stat(targetDB); !os.IsNotExist(err) {
		t.Fatalf("failed restore left a database: %v", err)
	}
	if err := restore(password); err != nil {
		t.Fatal(err)
	}
	if err := restore(password); err == nil {
		t.Fatal("restore accepted an existing database")
	}
	restored, err := store.Open(targetDB, targetKey)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var record map[string]string
	if err := restored.Get("rehearsal-fixture", "record", &record); err != nil || record["value"] != "restored" {
		t.Fatalf("missing record in restored database: %v", err)
	}
	mu.Lock()
	remote = []byte("different remote object")
	mu.Unlock()
	corrupt := filepath.Join(root, "corrupt.age")
	if err := download(corrupt); err == nil {
		t.Fatal("download accepted corrupt remote archive")
	}
	if _, err := os.Stat(corrupt); !os.IsNotExist(err) {
		t.Fatalf("corrupt download left an archive: %v", err)
	}
	if err := upload(password); err == nil || !strings.Contains(err.Error(), "remote object differs") {
		t.Fatalf("mismatched remote object was not rejected: %v", err)
	}
}
