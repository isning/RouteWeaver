package backup

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

const ScheduleStateFile = ".routeweaver-backup-schedule.json"

type ScheduleState struct {
	Key         string           `json:"key"`
	Complete    time.Time        `json:"complete"`
	Pending     time.Time        `json:"pending"`
	LastAttempt *ScheduleAttempt `json:"lastAttempt,omitempty"`
}

type ScheduleAttempt struct {
	FinishedAt time.Time `json:"finishedAt"`
	Outcome    string    `json:"outcome"`
}

func openScheduleFile(dir, name string, invalidErr error) (*os.File, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || before.Size() > 4096 {
		return nil, invalidErr
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil || !after.Mode().IsRegular() || after.Size() > 4096 || !os.SameFile(before, after) {
		file.Close()
		return nil, invalidErr
	}
	return file, nil
}

// ReadScheduleState reads the worker's last atomically published progress.
func ReadScheduleState(dir string) (ScheduleState, error) {
	var state ScheduleState
	input, err := openScheduleFile(dir, ScheduleStateFile, errors.New("invalid backup schedule state"))
	if err != nil {
		return state, err
	}
	defer input.Close()
	decoder := json.NewDecoder(io.LimitReader(input, 4096))
	decoder.DisallowUnknownFields()
	var extra any
	if decoder.Decode(&state) != nil || decoder.Decode(&extra) != io.EOF || state.Key == "" ||
		(!state.Pending.IsZero() && !state.Pending.After(state.Complete)) ||
		(state.LastAttempt != nil && (state.LastAttempt.FinishedAt.IsZero() ||
			(state.LastAttempt.Outcome != "delivered" && state.LastAttempt.Outcome != "failed"))) {
		return state, errors.New("invalid backup schedule state")
	}
	return state, nil
}

func WriteScheduleState(dir string, state ScheduleState) error {
	return writeScheduleJSON(filepath.Join(dir, ScheduleStateFile), state)
}

const scheduleSettingsFile = ".routeweaver-backup-schedule-settings.json"

type ScheduleSettings struct {
	Paused          bool `json:"paused" required:"false"`
	IntervalMinutes int  `json:"intervalMinutes" required:"false" minimum:"0" maximum:"44640"`
}

func (s ScheduleSettings) Validate() error {
	if s.IntervalMinutes < 0 || s.IntervalMinutes > 31*24*60 {
		return errors.New("backup interval must be between 1 and 44640 minutes, or 0 to use the worker interval")
	}
	return nil
}

func ReadScheduleSettings(dir string) (ScheduleSettings, error) {
	var settings ScheduleSettings
	file, err := openScheduleFile(dir, scheduleSettingsFile, errors.New("invalid backup schedule settings"))
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	defer file.Close()
	decoder := json.NewDecoder(io.LimitReader(file, 4096))
	decoder.DisallowUnknownFields()
	var extra any
	if decoder.Decode(&settings) != nil || decoder.Decode(&extra) != io.EOF {
		return settings, errors.New("invalid backup schedule settings")
	}
	return settings, settings.Validate()
}

func WriteScheduleSettings(dir string, settings ScheduleSettings) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	return writeScheduleJSON(filepath.Join(dir, scheduleSettingsFile), settings)
}

func writeScheduleJSON(file string, state any) error {
	parent := filepath.Dir(file)
	temp, err := os.CreateTemp(parent, ".backup-schedule-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if err := json.NewEncoder(temp).Encode(state); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(temp.Name(), file); err != nil {
		return err
	}
	dir, err := os.Open(parent)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
