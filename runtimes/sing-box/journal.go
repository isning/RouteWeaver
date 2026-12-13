package managedsingbox

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"routeweaver/internal/entrypolicy"
)

type Journal struct {
	root   *os.Root
	epoch  string
	closed bool
}

// BeginJournal records a zero-byte epoch baseline and active running marker
// before accepting traffic so hard crashes leave reconciliation evidence.
func BeginJournal(dir string, baseline entrypolicy.Snapshot) (*Journal, error) {
	if dir == "" {
		return nil, errors.New("journal directory required")
	}
	if !identifier.MatchString(baseline.CounterEpoch) {
		return nil, errors.New("invalid counter epoch")
	}
	if baseline.ActiveFlows != 0 {
		return nil, errors.New("baseline journal requires zero active flows")
	}
	for _, c := range baseline.Counters {
		if c.CumulativeBytes != 0 || c.UploadBytes != 0 || c.DownloadBytes != 0 {
			return nil, errors.New("baseline journal requires zero counter values")
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(abs, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(abs)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("private journal directory required")
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	j := &Journal{root: root, epoch: baseline.CounterEpoch}
	marker := struct {
		CounterEpoch string    `json:"counterEpoch"`
		StartedAt    time.Time `json:"startedAt"`
	}{CounterEpoch: j.epoch, StartedAt: time.Now().UTC()}
	if err = j.createExclusive("running.json", marker); err != nil {
		_ = root.Close()
		if errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("unclean or concurrent runtime epoch requires reconciliation: %w", err)
		}
		return nil, err
	}
	if err = j.writePrivate(j.epoch+".baseline.json", baseline); err != nil {
		_ = root.Close()
		return nil, err
	}
	return j, nil
}

// Finish writes the quiescent closed-epoch snapshot before removing the running
// marker, proving zero active flows remain in this process epoch.
func (j *Journal) Finish(final entrypolicy.Snapshot) error {
	if j == nil || j.closed || j.root == nil {
		return errors.New("journal closed")
	}
	defer func() {
		j.closed = true
		_ = j.root.Close()
	}()
	if final.CounterEpoch != j.epoch || final.ActiveFlows != 0 || len(final.Counters) == 0 {
		return errors.New("invalid quiescent final journal snapshot")
	}
	if err := j.writePrivate(j.epoch+".final.json", final); err != nil {
		return err
	}
	if err := j.root.Remove("running.json"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return j.syncDir()
}

func (j *Journal) createTemp(name string) (string, *os.File, error) {
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", nil, err
	}
	tmp := "." + name + "." + hex.EncodeToString(suffix[:]) + ".tmp"
	f, err := j.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", nil, err
	}
	return tmp, f, nil
}

func (j *Journal) createExclusive(name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, f, err := j.createTemp(name)
	if err != nil {
		return err
	}
	defer func() { _ = j.root.Remove(tmp) }()
	if _, err = f.Write(raw); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = j.root.Link(tmp, name); err != nil {
		return err
	}
	if err = j.root.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return j.syncDir()
}

func (j *Journal) writePrivate(name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, f, err := j.createTemp(name)
	if err != nil {
		return err
	}
	renamed := false
	defer func() {
		if !renamed {
			_ = j.root.Remove(tmp)
		}
	}()
	if _, err = f.Write(raw); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = j.root.Rename(tmp, name); err != nil {
		return err
	}
	renamed = true
	return j.syncDir()
}

func (j *Journal) syncDir() error {
	d, err := j.root.Open(".")
	if err != nil {
		return err
	}
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}
