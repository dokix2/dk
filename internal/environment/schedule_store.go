package environment

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/schedule"
	"github.com/dokix2/dk/internal/strictjson"
)

// One small ownership receipt per job. Keep immutable release fingerprints
// and the last outcome, never the evaluated input, review data or stdout.
type ScheduleStore struct{ Paths config.Paths }
type scheduleFile struct {
	Schema   int             `json:"schema"`
	Record   schedule.Record `json:"record"`
	Checksum string          `json:"checksum"`
}

func (s ScheduleStore) path(id string) string {
	return filepath.Join(s.Paths.Data, "schedules", id+".json")
}
func (s ScheduleStore) Read(id string) (schedule.Record, error) {
	var zero schedule.Record
	if !schedule.ValidID(id) {
		return zero, schedule.ErrInvalid
	}
	path := s.path(id)
	if checkMetadataSize(s.Paths.Data, path, 128<<10) != nil {
		return zero, schedule.ErrState
	}
	data, err := readOwnership(path)
	if errors.Is(err, os.ErrNotExist) {
		return zero, nil
	}
	var f scheduleFile
	if err != nil || strictjson.Decode(data, &f) != nil || f.Schema != 1 || f.Record.ID != id || !f.Record.Valid() || f.Checksum != digestJSON(f.Record) {
		return zero, schedule.ErrState
	}
	return f.Record, nil
}
func (s ScheduleStore) All() ([]schedule.Record, error) {
	dir := filepath.Join(s.Paths.Data, "schedules")
	if checkMetadataDir(s.Paths.Data, dir) != nil {
		return nil, schedule.ErrState
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, schedule.ErrState
	}
	var rows []schedule.Record
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok {
			continue
		}
		record, e := s.Read(name)
		if e != nil || record.ID == "" {
			return rows, schedule.ErrState
		}
		rows = append(rows, record)
	}
	return rows, nil
}

func (s ScheduleStore) Write(r schedule.Record) error {
	if !r.Valid() {
		return schedule.ErrState
	}
	file := scheduleFile{1, r, digestJSON(r)}
	raw, err := json.Marshal(file)
	if err != nil || len(raw) > 128<<10 || checkWritable(s.Paths.Data, s.path(r.ID)) != nil {
		return schedule.ErrState
	}
	var check scheduleFile
	if strictjson.Decode(raw, &check) != nil || digestJSON(check.Record) != file.Checksum {
		return schedule.ErrState
	}
	return config.Write(s.path(r.ID), raw)
}

func (s ScheduleStore) Lock(id string, change bool) (func(), error) {
	if !schedule.ValidID(id) {
		return nil, schedule.ErrInvalid
	}
	unlock := func() {}
	if change {
		var err error
		unlock, err = Lock(s.Paths)
		if err != nil {
			return nil, err
		}
	}
	target := filepath.Join(s.Paths.State, "schedules", id+".lock")
	if checkWritable(s.Paths.State, target) != nil {
		unlock()
		return nil, schedule.ErrState
	}
	release, err := config.Lock(target)
	if err != nil {
		unlock()
		if errors.Is(err, config.ErrLocked) {
			return nil, schedule.ErrRunning
		}
		return nil, err
	}
	return func() { release(); unlock() }, nil
}
