package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// NativeCommandSpec is trusted local adapter code, never a control-plane shell
// command. Version, validation and foreground launch behavior vary by adapter.
type ProcessIO struct {
	ExtraFiles []*os.File
	AfterStart func()
	OnExit     func()
}
type NativeCommandSpec struct {
	PrepareProcess func(Staged) (*ProcessIO, error)

	VersionArgs  []string
	MatchVersion func(string, string) bool
	ValidateArgs func(Staged) []string
	RunArgs      func(Staged) []string
	// Environment is trusted adapter code for staged resource roots, never
	// remote-supplied environment or inherited control-plane credentials.
	Environment func(Staged) []string
}
type nativeRegistration struct {
	source   string
	commands NativeCommandSpec
}

func configPath(s Staged) string {
	return filepath.Join(s.Directory, filepath.FromSlash(s.Desired.EntryFile))
}

var nativeRegistrations = map[string]nativeRegistration{}

// NativeChecker validates only. A ProcessSupervisor separately opts in to
// foreground child-process ownership; neither result proves a live route.
type NativeChecker struct {
	coreDiagnostics  *CoreDiagnostics
	descriptor       Descriptor
	binary           string
	executableSHA256 string
	timeout          time.Duration
	commands         NativeCommandSpec
}

func NewNativeChecker(id, version, binary string, timeout time.Duration) (*NativeChecker, error) {
	registration, ok := nativeRegistrations[id+"@"+version]
	if !ok {
		return nil, errors.New("native checker version has not been source verified")
	}
	return NewCommandChecker(Descriptor{ID: id, Version: version, NativeValidation: true, Evidence: "native_check_only", Source: registration.source}, binary, timeout, registration.commands)
}

// NewCommandChecker is an extension seam for a locally installed, independently
// reviewed adapter. It accepts no remote command strings and never invokes a shell.
func NewCommandChecker(d Descriptor, binary string, timeout time.Duration, c NativeCommandSpec) (*NativeChecker, error) {
	if !adapterPattern.MatchString(d.ID) || d.Version == "" || !d.NativeValidation || d.CanActivate || d.Source == "" || !filepath.IsAbs(binary) || timeout <= 0 || timeout > time.Minute {
		return nil, errors.New("valid checker descriptor, absolute binary and timeout (0,1m] required")
	}
	if len(c.VersionArgs) == 0 || c.MatchVersion == nil || c.ValidateArgs == nil || c.RunArgs == nil {
		return nil, errors.New("complete native command descriptor required")
	}
	c.VersionArgs = append([]string(nil), c.VersionArgs...)
	return &NativeChecker{descriptor: d, binary: binary, timeout: timeout, commands: c}, nil
}
func (n *NativeChecker) Descriptor() Descriptor { return n.descriptor }

// WithEnvironment returns a shallow copy of the checker that appends extra
// key=value pairs to its staged subprocess environment while preserving
// nativeProcessEnvironment filtering.
func (n *NativeChecker) WithEnvironment(extra ...string) *NativeChecker {
	if n == nil || len(extra) == 0 {
		return n
	}
	clone := *n
	base := n.commands.Environment
	added := append([]string(nil), extra...)
	clone.commands.Environment = func(s Staged) []string {
		var env []string
		if base != nil {
			env = append(env, base(s)...)
		}
		return append(env, added...)
	}
	return &clone
}
func (n *NativeChecker) Validate(ctx context.Context, s Staged) error {
	if err := rejectManagedTerminalCapacity(s.Desired); err != nil {
		return err
	}
	if err := rejectNativeMPTCP(s.Desired); err != nil {
		return err
	}
	var receiptPath, receiptDigest string
	if s.nativeReceipt != nil {
		var err error
		receiptPath, err = filepath.EvalSymlinks(n.binary)
		if err != nil {
			return err
		}
		receiptDigest, err = executableDigest(receiptPath)
		if err != nil {
			return err
		}
	}
	if n.executableSHA256 != "" {
		if err := verifyExecutableDigest(n.binary, n.executableSHA256); err != nil {
			return err
		}
	}
	if s.Desired.AdapterID != n.descriptor.ID || s.Desired.CoreVersion != n.descriptor.Version {
		return errors.New("native checker target mismatch")
	}
	out, err := runBounded(ctx, n.binary, n.commands.VersionArgs, s.Directory, n.timeout, 4096, n.stagedEnvironment(s)...)
	if err != nil {
		return phaseError("core_version_check_failed")
	}
	if !n.commands.MatchVersion(out, n.descriptor.Version) {
		return phaseError("core_version_mismatch")
	}
	diagnostic := n.coreDiagnostics.NewWriter(n.descriptor.ID, n.descriptor.Version)
	defer diagnostic.Close()
	if _, err = runBoundedCapture(ctx, n.binary, n.commands.ValidateArgs(s), s.Directory, n.timeout, 64<<10, diagnostic, n.stagedEnvironment(s)...); err != nil {
		return phaseError("native_config_check_failed")
	}
	if s.nativeReceipt != nil {
		if err = verifyExecutableDigest(receiptPath, receiptDigest); err != nil {
			return err
		}
		*s.nativeReceipt = nativeValidationReceipt{checker: n, identity: s.Desired.Identity(), directory: s.Directory, binaryPath: receiptPath, binarySHA256: receiptDigest}
	}
	return nil
}
func (n *NativeChecker) Activate(context.Context, Staged) error { return ErrUnsupportedActivation }
func (n *NativeChecker) Observe(context.Context, string) (Observation, error) {
	return Observation{Evidence: "native_observation_unverified"}, ErrUnknownRuntime
}

func (n *NativeChecker) stagedEnvironment(s Staged) []string {
	if n.commands.Environment == nil {
		return nil
	}
	return n.commands.Environment(s)
}
func xrayStagedEnvironment(s Staged) []string {
	// Pinned upstream resolves relative certificates against LOCATION_CERT,
	// not cwd. Bind both resource roots to the verified revision artifact tree.
	return []string{"XRAY_LOCATION_CERT=" + s.Directory, "XRAY_LOCATION_ASSET=" + s.Directory}
}

// A receipt is private to a single staged reconciliation. It binds both checked
// inputs and exact executable bytes, and cannot be supplied over the wire.
type nativeValidationReceipt struct {
	checker                             *NativeChecker
	identity                            Identity
	directory, binaryPath, binarySHA256 string
}

func (n *NativeChecker) verifyReceipt(st Staged) error {
	p := st.nativeReceipt
	if p == nil || p.checker != n || p.identity != st.Desired.Identity() || p.directory != st.Directory {
		return errors.New("native validation receipt missing or mismatched")
	}
	binary, err := filepath.EvalSymlinks(n.binary)
	if err != nil || binary != p.binaryPath {
		return errors.New("validated executable path changed")
	}
	if err = verifyExecutableDigest(binary, p.binarySHA256); err != nil {
		return err
	}
	stage, err := filepath.Rel(st.Root, st.Directory)
	if err != nil {
		return err
	}
	return verifyStage(st.Root, stage, st.Desired)
}
func (s *ProcessSupervisor) verifyPreparedActivation(st Staged) error {
	return s.checker.verifyReceipt(st)
}

func verifyExecutableDigest(filename, expected string) error {
	actual, err := executableDigest(filename)
	if err != nil {
		return err
	}
	if actual != expected {
		return errors.New("immutable core executable checksum mismatch")
	}
	return nil
}

type executableDigestKey struct {
	path    string
	dev     uint64
	ino     uint64
	mtimeNS int64
	size    int64
}

var executableDigestCache = struct {
	mu      sync.RWMutex
	entries map[executableDigestKey]string
}{
	entries: make(map[executableDigestKey]string),
}

func executableDigest(filename string) (string, error) {
	info, err := os.Lstat(filename)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Size() > 128<<20 {
		return "", errors.New("immutable core executable is missing, unsafe or changed")
	}
	var key executableDigestKey
	hasKey := false
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		key = executableDigestKey{
			path:    filename,
			dev:     uint64(st.Dev),
			ino:     uint64(st.Ino),
			mtimeNS: info.ModTime().UnixNano(),
			size:    info.Size(),
		}
		hasKey = true
		executableDigestCache.mu.RLock()
		cached, hit := executableDigestCache.entries[key]
		executableDigestCache.mu.RUnlock()
		if hit {
			return cached, nil
		}
	}
	f, err := os.Open(filename)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, io.LimitReader(f, 128<<20+1)); err != nil {
		return "", err
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	if hasKey {
		executableDigestCache.mu.Lock()
		if len(executableDigestCache.entries) >= 256 {
			executableDigestCache.entries = make(map[executableDigestKey]string)
		}
		executableDigestCache.entries[key] = digest
		executableDigestCache.mu.Unlock()
	}
	return digest, nil
}
