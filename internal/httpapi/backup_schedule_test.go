package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"routeweaver/internal/backup"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
)

func TestBackupScheduleStatusRedactsWorkerIdentity(t *testing.T) {
	s, _ := makeServer(t)
	dir := t.TempDir()
	server := httptest.NewServer(httpapi.NewWithOptions(s, render.Default(), httpapi.Options{
		AdminToken: "012345678901234567890123456789012345", BackupScheduleDir: dir,
	}))
	defer server.Close()
	endpoint := server.URL + "/api/admin/backups/schedule"
	if code, _, _ := req(t, http.DefaultClient, "GET", endpoint, "", nil); code != 401 {
		t.Fatalf("unauthenticated request returned %d", code)
	}
	if code, out, _ := req(t, operatorClient(), "GET", endpoint, "", nil); code != 200 || out["configured"] != true || out["pending"] != nil {
		t.Fatalf("empty schedule returned %d, %v", code, out)
	}
	settings := backup.ScheduleSettings{Paused: true, IntervalMinutes: 15}
	if code, _, _ := req(t, http.DefaultClient, "PUT", endpoint, "", settings); code != 401 {
		t.Fatalf("unauthenticated update returned %d", code)
	}
	if code, _, _ := req(t, operatorClient(), "PUT", endpoint, "", backup.ScheduleSettings{IntervalMinutes: -1}); code != 422 {
		t.Fatalf("invalid interval returned %d", code)
	}
	if code, _, _ := req(t, operatorClient(), "PUT", endpoint, "", settings); code != 200 {
		t.Fatalf("schedule update returned %d", code)
	}
	saved, err := backup.ReadScheduleSettings(dir)
	if err != nil || saved != settings {
		t.Fatalf("worker did not read saved settings: %+v, %v", saved, err)
	}
	file := filepath.Join(dir, backup.ScheduleStateFile)
	if err := os.WriteFile(file, []byte(`{"key":"fixture-worker-identity","complete":"2026-11-18T00:00:00Z","pending":"2026-11-19T00:00:00Z","lastAttempt":{"outcome":"failed","finishedAt":"2026-11-19T01:00:00Z"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, raw := req(t, operatorClient(), "GET", endpoint, "", nil)
	attempt, _ := out["lastAttempt"].(map[string]any)
	if code != 200 || attempt["outcome"] != "failed" || attempt["finishedAt"] != "2026-11-19T01:00:00Z" || out["pending"] != "2026-11-19T00:00:00Z" || out["complete"] != "2026-11-18T00:00:00Z" ||
		strings.Contains(raw, dir) || strings.Contains(raw, "fixture-worker-identity") {
		t.Fatalf("unexpected schedule response: HTTP %d", code)
	}
	if err := os.WriteFile(file, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := req(t, operatorClient(), "GET", endpoint, "", nil); code != 503 {
		t.Fatalf("invalid worker state returned %d", code)
	}
}

func TestBackupScheduleUpdateWritesAuditRecord(t *testing.T) {
	s, _ := makeServer(t)
	dir := t.TempDir()
	srv := httptest.NewServer(httpapi.NewWithOptions(s, render.Default(), httpapi.Options{
		AdminToken: "012345678901234567890123456789012345", BackupScheduleDir: dir,
	}))
	defer srv.Close()
	if code, _, raw := req(t, operatorClient(), "PUT", srv.URL+"/api/admin/backups/schedule", "", backup.ScheduleSettings{Paused: false, IntervalMinutes: 60}); code != 200 {
		t.Fatalf("schedule update failed: %d %s", code, raw)
	}
	logs, err := s.List("audit")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, raw := range logs {
		if strings.Contains(string(raw), `"action":"backup-schedule.saved"`) {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("PUT /admin/backups/schedule did not write an audit record")
	}
}
