//go:build linux

package agent

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type processRecord struct {
	Identity   Identity `json:"identity"`
	PID        int      `json:"pid"`
	StartTicks string   `json:"startTicks"`
	BootID     string   `json:"bootId"`
	Executable string   `json:"executable"`
	Pending    bool     `json:"pending"`
	Absent     bool     `json:"absent"`
	CacheStage string   `json:"cacheStage,omitempty"`
	CacheKey   string   `json:"cacheKey,omitempty"`
}

func processFile(root string) string { return filepath.Join(root, "owned-process.json") }
func bootID() (string, error) {
	b, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b)), e
}

// A task can disappear after /proc lookup/open but before read, which reports
// ESRCH rather than ENOENT. Neither result proves that its process group is
// empty: matches must still perform the independent group-disappearance check.
func processLookupAbsent(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

func processIdentity(pid int) (start, executable string, alive bool, err error) {
	if pid <= 1 {
		return "", "", false, errors.New("invalid owned PID")
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if processLookupAbsent(err) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	// comm is parenthesized and may contain spaces or parentheses.
	end := strings.LastIndexByte(string(b), ')')
	if end < 0 {
		return "", "", false, errors.New("invalid process stat")
	}
	fields := strings.Fields(string(b[end+1:]))
	if len(fields) < 20 {
		return "", "", false, errors.New("short process stat")
	}
	if fields[0] == "Z" || fields[0] == "X" {
		return "", "", false, nil
	}
	executable, err = os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	if processLookupAbsent(err) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return fields[19], executable, true, nil
}
func processLeaderZombie(pid int) bool {
	if pid <= 1 {
		return false
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	end := strings.LastIndexByte(string(b), ')')
	if end < 0 {
		return false
	}
	fields := strings.Fields(string(b[end+1:]))
	return len(fields) > 0 && (fields[0] == "Z" || fields[0] == "X")
}

func (s *ProcessSupervisor) waitLeaderGroupAbsent(pid int) (bool, error) {
	// A zombie leader still makes kill(-pgid, 0) succeed until cmd.Wait
	// reaps it. Wait only for proven group disappearance, never interpret
	// an existing group as safe or send a group signal. A real descendant
	// still blocks after the bounded reaping grace period.
	zombieDeadline := time.Now().Add(time.Second)
	postReapDeadline := time.Time{}
	for {
		groupErr := syscall.Kill(-pid, 0)
		if errors.Is(groupErr, syscall.ESRCH) {
			return false, nil
		}
		if groupErr != nil && !errors.Is(groupErr, syscall.EPERM) {
			return false, groupErr
		}
		now := time.Now()
		if processLeaderZombie(pid) && now.Before(zombieDeadline) {
			time.Sleep(time.Millisecond)
			continue
		}
		if postReapDeadline.IsZero() {
			postReapDeadline = now.Add(100 * time.Millisecond)
		}
		if !now.Before(postReapDeadline) {
			return false, errors.New("owned group has unobserved descendants")
		}
		time.Sleep(time.Millisecond)
	}
}

func (s *ProcessSupervisor) matches(p processRecord) (bool, error) {
	if p.Pending {
		return false, ErrUnknownRuntime
	}
	if p.Absent {
		return false, nil
	}
	currentBoot, err := bootID()
	if err != nil {
		return false, err
	}
	if currentBoot != p.BootID {
		return false, nil
	}
	start, exe, alive, err := processIdentity(p.PID)
	if err != nil {
		return false, err
	}
	if !alive {
		return s.waitLeaderGroupAbsent(p.PID)
	}
	resolved, err := filepath.EvalSymlinks(s.checker.binary)
	if err != nil {
		return false, err
	}
	normalizedExe := strings.TrimSuffix(exe, " (deleted)")
	if p.StartTicks != start || normalizedExe != p.Executable || normalizedExe != resolved {
		return false, errors.New("owned process identity changed; no signal sent")
	}
	group, err := syscall.Getpgid(p.PID)
	if processLookupAbsent(err) {
		return s.waitLeaderGroupAbsent(p.PID)
	}
	if err != nil {
		return false, err
	}
	if group != p.PID {
		return false, errors.New("owned process group changed; no signal sent")
	}
	return true, nil
}
func (s *ProcessSupervisor) Observe(ctx context.Context, root string) (Observation, error) {
	if err := ctx.Err(); err != nil {
		return Observation{}, err
	}
	var p processRecord
	err := readJSON(processFile(root), &p)
	if errors.Is(err, os.ErrNotExist) {
		return Observation{Known: true, Quiescent: true, Evidence: "owned_process_liveness", ObservedAt: time.Now().UTC()}, nil
	}
	if err != nil {
		return Observation{}, err
	}
	alive, err := s.matches(p)
	if err != nil {
		return Observation{}, err
	}
	if !alive {
		return Observation{Known: true, Quiescent: true, Evidence: "owned_process_liveness", ObservedAt: time.Now().UTC()}, nil
	}
	return Observation{Identity: p.Identity, Known: true, Quiescent: true, Evidence: "owned_process_liveness", ObservedAt: time.Now().UTC()}, nil
}

// Stop checks boot ID, /proc start ticks, resolved executable and group leader
// before each signal. A pidfd pins the leader across PID reuse; no process-group
// signal is sent. Unobserved descendants block progress rather than being killed.
// The caller must hold the instance's Reconciler lock through its driver.
func (s *ProcessSupervisor) Stop(ctx context.Context, root string) error {
	var p processRecord
	err := readJSON(processFile(root), &p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	alive, err := s.matches(p)
	if err != nil {
		return err
	}
	if !alive {
		if !p.Absent {
			p.Absent = true
			return writeJSON(processFile(root), p)
		}
		return nil
	}
	// Open a stable kernel process handle BEFORE final identity verification.
	// Signals can never retarget a recycled PID or process group.
	pidfd, err := unix.PidfdOpen(p.PID, 0)
	if err != nil {
		if processLookupAbsent(err) {
			alive, matchErr := s.matches(p)
			if matchErr != nil {
				return matchErr
			}
			if !alive {
				if !p.Absent {
					p.Absent = true
					return writeJSON(processFile(root), p)
				}
				return nil
			}
		}
		return errors.New("stable process handle unavailable; no signal sent")
	}
	defer unix.Close(pidfd)
	alive, err = s.matches(p)
	if err != nil {
		return err
	}
	if !alive {
		if !p.Absent {
			p.Absent = true
			return writeJSON(processFile(root), p)
		}
		return nil
	}
	if err = unix.PidfdSendSignal(pidfd, syscall.SIGTERM, nil, 0); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	deadline := time.NewTimer(s.options.StopTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		alive, err = s.matches(p)
		if err != nil {
			return err
		}
		if !alive {
			p.Absent = true
			return writeJSON(processFile(root), p)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			// Re-check ownership immediately before escalating only this child group.
			alive, err = s.matches(p)
			if err != nil {
				return err
			}
			if alive {
				if err = unix.PidfdSendSignal(pidfd, syscall.SIGKILL, nil, 0); err != nil && !errors.Is(err, syscall.ESRCH) {
					return err
				}
			}
			end := time.NewTimer(time.Second)
			defer end.Stop()
			for {
				alive, err = s.matches(p)
				if err != nil {
					return err
				}
				if !alive {
					p.Absent = true
					return writeJSON(processFile(root), p)
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-end.C:
					return ErrUnknownRuntime
				case <-tick.C:
				}
			}
		case <-tick.C:
		}
	}
}

// CleanupStale clears stale or Pending process records and makes a best-effort
// attempt to stop an old owned process so a newer generation can self-heal.
func (s *ProcessSupervisor) waitGroupGone(ctx context.Context, pid int) error {
	zombieDeadline := time.Now().Add(time.Second)
	postReapDeadline := time.Time{}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		groupErr := syscall.Kill(-pid, 0)
		if errors.Is(groupErr, syscall.ESRCH) {
			return nil
		}
		if groupErr != nil && !errors.Is(groupErr, syscall.EPERM) {
			return groupErr
		}
		now := time.Now()
		if processLeaderZombie(pid) && now.Before(zombieDeadline) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Millisecond):
			}
			continue
		}
		if postReapDeadline.IsZero() {
			postReapDeadline = now.Add(100 * time.Millisecond)
		}
		if !now.Before(postReapDeadline) {
			return errors.New("owned group has unobserved descendants")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
}

func (s *ProcessSupervisor) CleanupStale(ctx context.Context, root string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var p processRecord
	err := readJSON(processFile(root), &p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		_ = os.Remove(processFile(root))
		return nil
	}
	if !p.Pending {
		if stopErr := s.Stop(ctx, root); stopErr == nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if p.PID > 1 {
		currentBoot, bootErr := bootID()
		if bootErr != nil {
			return bootErr
		}
		sameBoot := p.BootID == "" || p.BootID == currentBoot
		if sameBoot {
			start, exe, alive, idErr := processIdentity(p.PID)
			if idErr != nil {
				return idErr
			}
			if alive {
				resolved, resErr := filepath.EvalSymlinks(s.checker.binary)
				if resErr != nil {
					return resErr
				}
				normalizedExe := strings.TrimSuffix(exe, " (deleted)")
				if (p.StartTicks == "" || p.StartTicks == start) &&
					(normalizedExe == resolved || (p.Executable != "" && normalizedExe == p.Executable)) {
					pidfd, fdErr := unix.PidfdOpen(p.PID, 0)
					if fdErr != nil && !processLookupAbsent(fdErr) {
						return fdErr
					}
					if fdErr == nil {
						_ = unix.PidfdSendSignal(pidfd, syscall.SIGTERM, nil, 0)
						stopGrace := s.options.StopTimeout
						if stopGrace <= 0 || stopGrace > 2*time.Second {
							stopGrace = 2 * time.Second
						}
						deadline := time.Now().Add(stopGrace)
						for time.Now().Before(deadline) {
							if err := ctx.Err(); err != nil {
								unix.Close(pidfd)
								return err
							}
							_, _, stillAlive, checkErr := processIdentity(p.PID)
							if checkErr != nil {
								unix.Close(pidfd)
								return checkErr
							}
							if !stillAlive {
								break
							}
							select {
							case <-ctx.Done():
								unix.Close(pidfd)
								return ctx.Err()
							case <-time.After(10 * time.Millisecond):
							}
						}
						_, _, stillAlive, checkErr := processIdentity(p.PID)
						if checkErr != nil {
							unix.Close(pidfd)
							return checkErr
						}
						if stillAlive {
							_ = unix.PidfdSendSignal(pidfd, syscall.SIGKILL, nil, 0)
							killDeadline := time.Now().Add(time.Second)
							for time.Now().Before(killDeadline) {
								if err := ctx.Err(); err != nil {
									unix.Close(pidfd)
									return err
								}
								_, _, stillAlive, checkErr = processIdentity(p.PID)
								if checkErr != nil {
									unix.Close(pidfd)
									return checkErr
								}
								if !stillAlive {
									break
								}
								select {
								case <-ctx.Done():
									unix.Close(pidfd)
									return ctx.Err()
								case <-time.After(10 * time.Millisecond):
								}
							}
						}
						unix.Close(pidfd)
						if err := ctx.Err(); err != nil {
							return err
						}
						_, _, stillAlive, checkErr = processIdentity(p.PID)
						if checkErr != nil {
							return checkErr
						}
						if stillAlive {
							return ErrUnknownRuntime
						}
					}
				}
			}
			if err := s.waitGroupGone(ctx, p.PID); err != nil {
				return err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.Pending = false
	p.Absent = true
	return writeJSON(processFile(root), p)
}

func (s *ProcessSupervisor) Activate(ctx context.Context, st Staged) error {
	if err := ctx.Err(); err != nil {
		return &NotAppliedError{Code: "cancelled_before_process_activation"}
	}
	// Validate before stopping a previously owned process. No shell or API reload.
	if st.nativeReceipt != nil {
		if err := s.checker.verifyReceipt(st); err != nil {
			return &NotAppliedError{Code: "validated_activation_inputs_changed"}
		}
	} else if err := s.checker.Validate(ctx, st); err != nil {
		return &NotAppliedError{Code: "validation_changed_before_activation"}
	}
	var previous processRecord
	cacheKey := singBoxCacheKey(st.Desired)
	cacheStage, _ := filepath.Rel(st.Root, st.Directory)
	if !validStage(cacheStage) || cacheKey == "" {
		cacheStage, cacheKey = "", ""
	}
	if cacheKey != "" {
		_ = readJSON(processFile(st.Root), &previous)
	}
	if err := s.Stop(ctx, st.Root); err != nil {
		if cleanErr := s.CleanupStale(ctx, st.Root); cleanErr != nil {
			return err
		}
	}
	// Previous process is confirmed stopped; clear any stale running.json marker
	// left by an unclean exit (e.g. SIGKILL/Pdeathsig) so BeginJournal does not fail closed.
	_ = os.Remove(filepath.Join(ManagedJournalDirectory(st.Root), "running.json"))
	if cacheKey != "" && previous.CacheKey == cacheKey && previous.CacheStage != cacheStage && validStage(previous.CacheStage) {
		copySingBoxCache(filepath.Join(st.Root, previous.CacheStage), st.Directory)
	}
	p := processRecord{Identity: st.Desired.Identity(), Pending: true, CacheStage: cacheStage, CacheKey: cacheKey}
	if err := writeJSON(processFile(st.Root), p); err != nil {
		return err
	}
	xdgDataDir := filepath.Join(st.Root, "xdg-data")
	_ = os.MkdirAll(xdgDataDir, 0o700)
	if previous.CacheStage != "" && validStage(previous.CacheStage) {
		migrateCertmagicDir(filepath.Join(st.Root, previous.CacheStage, ".local", "share", "certmagic"), filepath.Join(xdgDataDir, "certmagic"))
	}
	args := s.checker.commands.RunArgs(st)
	cmd := exec.Command(s.checker.binary, args...)
	cmd.Dir = st.Directory
	stagedEnv := append([]string(nil), s.checker.stagedEnvironment(st)...)
	stagedEnv = append(stagedEnv, "XDG_DATA_HOME="+xdgDataDir)
	cmd.Env = nativeProcessEnvironment(st.Directory, stagedEnv)
	cmd.Stdout = io.Discard
	startupStderr := &tailBuffer{max: 2048}
	cmd.Stderr = startupStderr
	stdoutDiagnostic := s.options.CoreDiagnostics.NewWriter(st.Desired.AdapterID, st.Desired.CoreVersion)
	stderrDiagnostic := s.options.CoreDiagnostics.NewWriter(st.Desired.AdapterID, st.Desired.CoreVersion)
	if s.options.CoreDiagnostics != nil {
		cmd.Stdout = stdoutDiagnostic
		cmd.Stderr = io.MultiWriter(startupStderr, stderrDiagnostic)
	}
	stdoutRaw := s.options.RawCoreLogs.NewWriter(st.Desired.AdapterID, st.Desired.CoreVersion, "stdout")
	stderrRaw := s.options.RawCoreLogs.NewWriter(st.Desired.AdapterID, st.Desired.CoreVersion, "stderr")
	if s.options.RawCoreLogs != nil {
		cmd.Stdout = io.MultiWriter(cmd.Stdout, stdoutRaw)
		cmd.Stderr = io.MultiWriter(cmd.Stderr, stderrRaw)
	}
	closeLogWriters := func() {
		_ = stdoutDiagnostic.Close()
		_ = stdoutRaw.Close()
		_ = stderrRaw.Close()
		_ = stderrDiagnostic.Close()
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	var processIO *ProcessIO
	if s.checker.commands.PrepareProcess != nil {
		var setupErr error
		processIO, setupErr = s.checker.commands.PrepareProcess(st)
		if setupErr != nil {
			closeLogWriters()
			p.Pending = false
			p.Absent = true
			_ = writeJSON(processFile(st.Root), p)
			return setupErr
		}
		cmd.ExtraFiles = processIO.ExtraFiles
	}
	var afterStart func()
	if processIO != nil && processIO.AfterStart != nil {
		afterStart = processIO.AfterStart
	}
	done, startErr := startLockedProcess(cmd, func() {
		closeLogWriters()
		if processIO != nil && processIO.OnExit != nil {
			processIO.OnExit()
		}
	}, afterStart)
	if startErr != nil {
		closeLogWriters()
		if processIO != nil && processIO.OnExit != nil {
			processIO.OnExit()
		}

		p.Pending = false
		p.Absent = true
		_ = writeJSON(processFile(st.Root), p)
		return fmt.Errorf("owned process launch failed: %w", startErr)
	}
	// Until the durable identity is complete, terminate only the direct child
	// handle we just created if setup fails. Never leave an untracked success.
	cleanup := func() {
		_ = cmd.Process.Kill()
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	}
	p.PID = cmd.Process.Pid
	var alive bool
	var err error
	p.StartTicks, p.Executable, alive, err = processIdentity(p.PID)
	if err != nil || !alive {
		cleanup()
		// A child may have spawned descendants before its identity was read.
		// Keep the pending ownership fence; never infer group absence from
		// the direct child exit alone.
		_ = writeJSON(processFile(st.Root), p)
		return ErrUnknownRuntime
	}
	p.BootID, err = bootID()
	if err != nil {
		cleanup()
		return err
	}
	p.Pending = false
	if err = writeJSON(processFile(st.Root), p); err != nil {
		cleanup()
		return err
	}
	gracefulCleanup := func() {
		stopTimeout := s.options.StopTimeout
		if stopTimeout <= 0 {
			stopTimeout = 2 * time.Second
		}
		stopCtx, stopCancel := context.WithTimeout(context.Background(), stopTimeout)
		defer stopCancel()
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
			return
		case <-stopCtx.Done():
		}
		_ = cmd.Process.Kill()
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	}
	timer := time.NewTimer(s.options.StartupGrace)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		gracefulCleanup()
		if err := s.recordStartupAbsence(st.Root, p); err != nil {
			return err
		}
		return ctx.Err()
	case <-done:
		if err := s.recordStartupAbsence(st.Root, p); err != nil {
			return err
		}
		if detail := startupStderr.String(); detail != "" {
			return fmt.Errorf("owned process exited during startup: %s", detail)
		}
		return errors.New("owned process exited during startup")
	case <-timer.C:
	}
	ports := singBoxListenerReadiness(st.Desired)
	if !ports.empty() {
		timeout := time.NewTimer(15 * time.Second)
		defer timeout.Stop()
		poll := time.NewTicker(25 * time.Millisecond)
		defer poll.Stop()
	readiness:
		for !processOwnsListeners(p.PID, ports) {
			select {
			case <-ctx.Done():
				gracefulCleanup()
				if err := s.recordStartupAbsence(st.Root, p); err != nil {
					return err
				}
				return ctx.Err()
			case <-done:
				if err := s.recordStartupAbsence(st.Root, p); err != nil {
					return err
				}
				return errors.New("owned process exited before configured listeners were ready")
			case <-timeout.C:
				// Allow slow SSH outbound handshakes to finish without killing the running process.
				break readiness
			case <-poll.C:
			}
		}
	}

	alive, err = s.matches(p)
	if err != nil || !alive {
		return ErrUnknownRuntime
	}
	return nil
}

// A reaped leader does not prove an empty process group. Retain the complete
// ownership record when descendants/identity are unknown; Observe can retry
// later, without permission to signal an unverified process or replay launch.
func (s *ProcessSupervisor) recordStartupAbsence(root string, p processRecord) error {
	alive, err := s.matches(p)
	if err != nil || alive {
		return ErrUnknownRuntime
	}
	p.Absent = true
	return writeJSON(processFile(root), p)
}

// startLockedProcess starts and waits for cmd on a dedicated OS-thread-locked
// goroutine so Linux PR_SET_PDEATHSIG is bound to a thread that lives for the
// entire lifetime of the child and cannot be spuriously triggered by Go M
// thread recycling.
func startLockedProcess(cmd *exec.Cmd, onExit func(), afterStart ...func()) (<-chan error, error) {
	started := make(chan error, 1)
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := cmd.Start(); err != nil {
			started <- err
			return
		}
		for _, fn := range afterStart {
			if fn != nil {
				fn()
			}
		}
		started <- nil
		err := cmd.Wait()
		if onExit != nil {
			onExit()
		}
		done <- err
	}()
	if err := <-started; err != nil {
		return nil, err
	}
	return done, nil
}

type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if b.max > 0 && len(b.buf) > b.max {
		b.buf = append([]byte(nil), b.buf[len(b.buf)-b.max:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.buf))
}

// migrateCertmagicDir copies an existing per-revision certmagic directory into
// the persistent instance-scoped XDG_DATA_HOME directory on first upgrade so
// ACME accounts and issued certificates survive revision rollouts.
func migrateCertmagicDir(src, dst string) {
	if _, err := os.Stat(dst); err == nil {
		return
	}
	info, err := os.Lstat(src)
	if err != nil || !info.IsDir() {
		return
	}
	_ = filepath.Walk(src, func(path string, fi os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return nil
		}
		target := filepath.Join(dst, rel)
		if fi.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !fi.Mode().IsRegular() || fi.Size() > 4<<20 {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		return os.WriteFile(target, data, 0o600)
	})
}
