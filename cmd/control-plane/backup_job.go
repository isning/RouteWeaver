package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"
)

func runBackupJob(ctx context.Context, args []string, stdin io.Reader, getenv func(string) string) error {
	fs := flag.NewFlagSet("backup-job", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	control := fs.String("control-plane", "http://127.0.0.1:8080", "control plane origin")
	archive := fs.String("archive", "", "local archive path for this job run")
	destination := fs.String("destination", "", "remote backup object URL")
	timeout := fs.Duration("timeout", 10*time.Minute, "combined export and delivery deadline")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *archive == "" || *destination == "" || *timeout <= 0 || *timeout > 10*time.Minute {
		return errors.New("invalid backup-job options; supply --archive and --destination")
	}
	if _, err := parseBackupObjectURL(*destination); err != nil {
		return err
	}
	if file, ok := stdin.(*os.File); ok {
		info, err := file.Stat()
		if err != nil || info.Mode()&os.ModeCharDevice != 0 {
			return errors.New("backup password requires private standard input")
		}
	}
	password, err := io.ReadAll(io.LimitReader(stdin, 1027))
	if err != nil {
		return errors.New("cannot read backup password")
	}
	defer clear(password)
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	info, err := os.Lstat(*archive)
	switch {
	case errors.Is(err, os.ErrNotExist):
		err := runBackupExport(ctx, []string{"--url", *control, "--out", *archive, "--timeout", timeout.String()}, bytes.NewReader(password), getenv)
		if err != nil {
			return fmt.Errorf("backup job export: %w", err)
		}
	case err != nil:
		return fmt.Errorf("inspect backup job archive: %w", err)
	case !info.Mode().IsRegular():
		return errors.New("backup job archive path is not a regular file")
	}
	if err := runBackupUpload(ctx, []string{"--archive", *archive, "--url", *destination, "--timeout", timeout.String()}, bytes.NewReader(password), getenv); err != nil {
		return fmt.Errorf("backup job delivery: %w", err)
	}
	return nil
}
