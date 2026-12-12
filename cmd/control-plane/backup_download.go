package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"routeweaver/internal/backup"
)

func runBackupDownload(ctx context.Context, args []string, stdin io.Reader, getenv func(string) string) error {
	fs := flag.NewFlagSet("backup-download", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	source := fs.String("url", "", "HTTPS backup object URL")
	out := fs.String("out", "", "new encrypted archive path")
	timeout := fs.Duration("timeout", 10*time.Minute, "download and verification deadline")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *out == "" || *timeout <= 0 || *timeout > 10*time.Minute {
		return errors.New("invalid backup-download options; supply --url and --out")
	}
	target, err := parseBackupObjectURL(*source)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(*out); !errors.Is(err, os.ErrNotExist) {
		return errors.New("backup output must be a new path")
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
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return errors.New("cannot prepare backup download request")
	}
	if token := getenv("ROUTEWEAVER_BACKUP_DESTINATION_TOKEN"); token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := client.Do(request)
	if err != nil {
		return errors.New("backup download request failed; check storage connectivity and the deadline")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("backup storage refused download (HTTP %d)", response.StatusCode)
	}
	limits := backup.DefaultLimits()
	limits.Duration = *timeout
	if response.ContentLength > limits.ArchiveBytes {
		return errors.New("backup exceeds local archive limit")
	}
	return saveVerifiedBackupArchive(ctx, response.Body, password, *out, limits)
}
