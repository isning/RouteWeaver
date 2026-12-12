package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"time"

	"routeweaver/internal/backup"
)

func runBackupUpload(ctx context.Context, args []string, stdin io.Reader, getenv func(string) string) error {
	fs := flag.NewFlagSet("backup-upload", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	source := fs.String("archive", "", "verified encrypted backup file")
	destination := fs.String("url", "", "HTTPS object URL supporting conditional PUT and GET")
	timeout := fs.Duration("timeout", 10*time.Minute, "upload and verification deadline")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *source == "" || *timeout <= 0 || *timeout > 10*time.Minute {
		return errors.New("invalid backup-upload options; supply --archive and --url")
	}
	target, err := parseBackupObjectURL(*destination)
	if err != nil {
		return err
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
	sourceInfo, err := os.Lstat(*source)
	if err != nil || !sourceInfo.Mode().IsRegular() {
		return errors.New("source must be a regular backup file")
	}
	file, err := os.Open(*source)
	if err != nil {
		return err
	}
	defer file.Close()
	limits := backup.DefaultLimits()
	limits.Duration = *timeout
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(sourceInfo, info) || info.Size() > limits.ArchiveBytes {
		return errors.New("source must be a regular backup file within the archive limit")
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	// Copy once into a private spool so concurrent modifications to the source file
	// cannot alter bytes between local verification and the write-once remote PUT.
	spool, err := os.CreateTemp("", "routeweaver-backup-upload-*")
	if err != nil {
		return fmt.Errorf("create upload spool: %w", err)
	}
	spoolPath := spool.Name()
	defer func() {
		_ = spool.Close()
		_ = os.Remove(spoolPath)
	}()
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(spool, digest), io.LimitReader(file, limits.ArchiveBytes+1))
	if err != nil || n > limits.ArchiveBytes {
		return errors.New("backup archive exceeds the upload limit or could not be read")
	}
	if postInfo, statErr := file.Stat(); statErr != nil || !os.SameFile(info, postInfo) || postInfo.Size() != n || !postInfo.ModTime().Equal(info.ModTime()) {
		return errors.New("backup archive changed while preparing upload")
	}
	if _, err := spool.Seek(0, io.SeekStart); err != nil {
		return err
	}
	prepared, err := backup.PreviewStream(ctx, io.LimitReader(spool, n), password, limits)
	if err != nil {
		return fmt.Errorf("backup verification failed: %w", err)
	}
	if err := prepared.Close(); err != nil {
		return err
	}
	if _, err := spool.Seek(0, io.SeekStart); err != nil {
		return err
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	token := getenv("ROUTEWEAVER_BACKUP_DESTINATION_TOKEN")
	makeRequest := func(method string, body io.Reader) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
		if err != nil {
			return nil, errors.New("cannot prepare backup upload request")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		return req, nil
	}
	req, err := makeRequest(http.MethodPut, io.LimitReader(spool, n))
	if err != nil {
		return err
	}
	req.ContentLength = n
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("If-None-Match", "*")
	response, err := client.Do(req)
	if err != nil {
		return errors.New("backup upload result unknown; retry with the same archive and destination")
	}
	response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK, http.StatusCreated, http.StatusNoContent, http.StatusPreconditionFailed:
	default:
		return fmt.Errorf("backup destination rejected upload (HTTP %d)", response.StatusCode)
	}
	check, err := makeRequest(http.MethodGet, nil)
	if err != nil {
		return err
	}
	existing, err := client.Do(check)
	if err != nil {
		return errors.New("remote archive could not be verified; retry with the same archive and destination")
	}
	defer existing.Body.Close()
	if existing.StatusCode != http.StatusOK {
		return fmt.Errorf("remote archive verification failed (HTTP %d)", existing.StatusCode)
	}
	remoteDigest := sha256.New()
	received, err := io.Copy(remoteDigest, io.LimitReader(existing.Body, n+1))
	if err != nil || received != n || !bytes.Equal(remoteDigest.Sum(nil), digest.Sum(nil)) {
		return errors.New("remote object differs from the local archive")
	}
	return nil
}

func parseBackupObjectURL(destination string) (*url.URL, error) {
	target, err := url.Parse(destination)
	if err != nil || target.User != nil || target.Hostname() == "" || target.Path == "" || target.Path == "/" ||
		target.RawQuery != "" || target.ForceQuery || target.Fragment != "" {
		return nil, errors.New("supply a backup object URL without credentials or query parameters")
	}
	if target.Scheme != "https" {
		addr, err := netip.ParseAddr(target.Hostname())
		if target.Scheme != "http" || err != nil || !addr.IsLoopback() {
			return nil, errors.New("backup upload requires HTTPS or a loopback HTTP destination")
		}
	}
	return target, nil
}
