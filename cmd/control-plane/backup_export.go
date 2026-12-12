package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"routeweaver/internal/backup"
)

func runBackupExport(ctx context.Context, args []string, stdin io.Reader, getenv func(string) string) error {
	fs := flag.NewFlagSet("backup-export", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	base := fs.String("url", "http://127.0.0.1:8080", "control plane origin")
	out := fs.String("out", "", "new encrypted archive path")
	timeout := fs.Duration("timeout", 10*time.Minute, "export and verification deadline")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *out == "" || *timeout <= 0 || *timeout > 10*time.Minute {
		return errors.New("invalid backup-export options; supply --out and an optional timeout of at most 10m")
	}
	origin, err := url.Parse(*base)
	if err != nil || origin.User != nil || origin.Hostname() == "" || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" || (origin.Path != "" && origin.Path != "/") {
		return errors.New("invalid control plane origin")
	}
	if origin.Scheme != "https" {
		addr, err := netip.ParseAddr(origin.Hostname())
		if origin.Scheme != "http" || err != nil || !addr.IsLoopback() {
			return errors.New("backup export requires HTTPS or a loopback HTTP origin")
		}
	}
	token := getenv("ROUTEWEAVER_ADMIN_TOKEN")
	if len(token) < 32 {
		return errors.New("supply the existing ROUTEWEAVER_ADMIN_TOKEN in the environment")
	}
	if f, ok := stdin.(*os.File); ok {
		info, err := f.Stat()
		if err != nil || info.Mode()&os.ModeCharDevice != 0 {
			return errors.New("backup password requires a private pipe or file on standard input")
		}
	}
	password, err := readBackupSetPassword(stdin)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(*out); !errors.Is(err, os.ErrNotExist) {
		return errors.New("backup output must be a new path")
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	origin.Path = "/api/admin/backups"
	body, err := json.Marshal(struct {
		Password string `json:"password"`
	}{Password: password})
	if err != nil {
		return err
	}
	defer clear(body)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, origin.String(), bytes.NewReader(body))
	if err != nil {
		return errors.New("cannot prepare backup request")
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := client.Do(request)
	if err != nil {
		return errors.New("backup request failed; check control plane connectivity and the export deadline")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("control plane refused backup export (HTTP %d)", response.StatusCode)
	}
	media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(media, "application/octet-stream") {
		return errors.New("unexpected backup response content type")
	}
	limits := backup.DefaultLimits()
	limits.Duration = *timeout
	if response.ContentLength > limits.ArchiveBytes {
		return errors.New("backup exceeds local archive limit")
	}
	return saveVerifiedBackupArchive(ctx, response.Body, password, *out, limits)
}

func saveVerifiedBackupArchive(ctx context.Context, encrypted io.Reader, password, output string, limits backup.Limits) error {
	parent := filepath.Dir(output)
	spool, err := os.CreateTemp(parent, ".routeweaver-backup-")
	if err != nil {
		return fmt.Errorf("prepare private backup output: %w", err)
	}
	defer os.Remove(spool.Name())
	defer spool.Close()
	n, err := io.Copy(spool, io.LimitReader(encrypted, limits.ArchiveBytes+1))
	if err != nil || n > limits.ArchiveBytes {
		return errors.New("backup download was incomplete or exceeded the local limit")
	}
	if _, err := spool.Seek(0, io.SeekStart); err != nil {
		return err
	}
	prepared, err := backup.PreviewStream(ctx, spool, password, limits)
	if err != nil {
		return fmt.Errorf("backup verification failed: %w", err)
	}
	if err := prepared.Close(); err != nil {
		return err
	}
	if err := spool.Sync(); err != nil {
		return err
	}
	if err := spool.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Link(spool.Name(), output); err != nil {
		return fmt.Errorf("publish backup without replacing existing files: %w", err)
	}
	dir, err := os.Open(parent)
	if err != nil {
		return fmt.Errorf("archive exists but directory durability was not confirmed: %w", err)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("archive exists but directory durability was not confirmed: %w", err)
	}
	return nil
}
