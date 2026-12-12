package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
)

func TestBackupJobResumesAfterStorageFailure(t *testing.T) {
	root := t.TempDir()
	s, err := store.Open(filepath.Join(root, "source.db"), bytes.Repeat([]byte{32}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const token = "synthetic-admin-token-for-backup-job"
	const storageToken = "synthetic-storage-token-for-backup-job"
	const password = "synthetic-backup-job-password"
	var exports atomic.Int32
	api := httpapi.New(s, render.Default(), token, "")
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exports.Add(1)
		api.ServeHTTP(w, r)
	}))
	defer control.Close()
	var mu sync.Mutex
	var remote []byte
	var reject atomic.Bool
	reject.Store(true)
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+storageToken {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			if reject.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			if r.Header.Get("If-None-Match") != "*" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if remote != nil {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			remote, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			_, _ = w.Write(remote)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer storage.Close()
	path := filepath.Join(root, "job.age")
	run := func() error {
		return runBackupJob(context.Background(), []string{"--control-plane", control.URL, "--archive", path, "--destination", storage.URL + "/job.age"},
			strings.NewReader(password), func(key string) string {
				switch key {
				case "ROUTEWEAVER_ADMIN_TOKEN":
					return token
				case "ROUTEWEAVER_BACKUP_DESTINATION_TOKEN":
					return storageToken
				default:
					return ""
				}
			})
	}
	if err := run(); err == nil || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("expected initial delivery failure, got %v", err)
	}
	local, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("failed delivery did not preserve the export")
	}
	reject.Store(false)
	for range 2 {
		if err := run(); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	sameBytes := bytes.Equal(remote, local)
	mu.Unlock()
	if exports.Load() != 1 || !sameBytes {
		t.Fatal("resumed job did not publish the original export")
	}
}
