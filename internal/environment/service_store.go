package environment

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/service"
	"github.com/dokix2/dk/internal/strictjson"
)

// Use the same host lock as setup, and a single revision for all names and
// labels. This excludes concurrent claims even when two names differ.
type ServiceStore struct{ Paths config.Paths }

type serviceFile struct {
	Schema int `json:"schema"`
	service.Registry
	Checksum string `json:"checksum"`
}

func (s ServiceStore) Lock() (func(), error) { return Lock(s.Paths) }

func (s ServiceStore) path() string {
	return filepath.Join(s.Paths.Data, "services", "registry.json")
}

func (s ServiceStore) Read() (service.Registry, error) {
	var zero service.Registry
	if checkMetadata(s.Paths.Data, s.path()) != nil {
		return zero, service.ErrState
	}
	data, err := readOwnership(s.path())
	if errors.Is(err, os.ErrNotExist) {
		return service.Registry{Records: []service.Record{}}, nil
	}
	var f serviceFile
	if err != nil || strictjson.Decode(data, &f) != nil || f.Schema != 1 || !f.Valid() || f.Checksum != digestJSON(f.Registry) {
		return zero, service.ErrState
	}
	return f.Registry, nil
}

func (s ServiceStore) Write(reg service.Registry) error {
	if !reg.Valid() || checkWritable(s.Paths.Data, s.path()) != nil {
		return service.ErrState
	}
	f := serviceFile{1, reg, digestJSON(reg)}
	raw, err := json.Marshal(f)
	var check serviceFile
	if err != nil || len(raw) > 8<<20 || strictjson.Decode(raw, &check) != nil || digestJSON(check.Registry) != f.Checksum {
		return service.ErrState
	}
	return config.Write(s.path(), raw)
}
