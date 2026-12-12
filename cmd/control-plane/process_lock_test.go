//go:build linux || darwin

package main

import (
	"os"
	"path/filepath"
	"routeweaver/internal/store"
	"testing"
)

func TestProcessLockPreventsRecoveryAlongsideServer(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "db")
	release, e := store.AcquireDatabaseProcessLock(path)
	if e != nil {
		t.Fatal(e)
	}
	if other, e := store.AcquireDatabaseProcessLock(path); e == nil {
		other()
		t.Fatal("second process lock accepted")
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if e = os.Symlink(dir, alias); e != nil {
		t.Fatal(e)
	}
	if other, e := store.AcquireDatabaseProcessLock(filepath.Join(alias, "db")); e == nil {
		other()
		t.Fatal("symlink bypass accepted")
	}
	hardlink := filepath.Join(t.TempDir(), "db-hardlink")
	if e = os.Link(path, hardlink); e != nil {
		t.Fatal(e)
	}
	if other, e := store.AcquireDatabaseProcessLock(hardlink); e == nil {
		other()
		t.Fatal("hardlink bypass accepted")
	}
	release()
	other, e := store.AcquireDatabaseProcessLock(path)
	if e != nil {
		t.Fatal(e)
	}
	other()
}
