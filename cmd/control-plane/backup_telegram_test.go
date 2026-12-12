package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"routeweaver/internal/backup"
	"routeweaver/internal/store"
)

func TestTelegramBackupRequiresVerifiedArchiveAndMatchingReceipt(t *testing.T) {
	root := t.TempDir()
	s, err := store.Open(filepath.Join(root, "source.db"), bytes.Repeat([]byte{32}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const password = "synthetic-telegram-backup-password"
	var ciphertext bytes.Buffer
	if err := backup.CreateStream(context.Background(), s, password, &ciphertext, backup.DefaultLimits()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "archive.age")
	if err := os.WriteFile(path, ciphertext.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	var wrongChat atomic.Bool
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.FormValue("chat_id") != "-1234" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		file, _, err := r.FormFile("document")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		content, err := io.ReadAll(file)
		if err != nil || !bytes.Equal(content, ciphertext.Bytes()) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		chat := -1234
		if wrongChat.Load() {
			chat = -4321
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{
			"message_id": 15, "chat": map[string]int{"id": chat},
			"document": map[string]int{"file_size": len(content)},
		}})
	}))
	defer endpoint.Close()
	if _, err := sendTelegramBackup(context.Background(), endpoint.URL, path, "synthetic-wrong-password", -1234); err == nil || calls.Load() != 0 {
		t.Fatal("invalid archive was sent")
	}
	if id, err := sendTelegramBackup(context.Background(), endpoint.URL, path, password, -1234); err != nil || id != 15 {
		t.Fatalf("backup receipt mismatch: %d, %v", id, err)
	}
	wrongChat.Store(true)
	if _, err := sendTelegramBackup(context.Background(), endpoint.URL, path, password, -1234); err == nil {
		t.Fatal("accepted receipt for a different destination")
	}
}
