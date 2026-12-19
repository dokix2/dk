package environment

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/dokix2/dk/internal/sshhost"
	"github.com/dokix2/dk/internal/strictjson"
)

// Only local registrations are persisted. A view over registrations and a
// bound environment must never be written back as the user's configuration.
const maxRegistrations = 128

type machineFile struct {
	Schema int                 `json:"schema"`
	Hosts  []registeredMachine `json:"hosts"`
}
type registeredMachine struct {
	Name string `json:"name"`
	sshhost.Host
}
type registrations map[string]sshhost.Host

func (s MachineService) write(r registrations) error {
	f := machineFile{Schema: Schema, Hosts: make([]registeredMachine, 0, len(r))}
	for _, name := range sortedKeys(r) {
		f.Hosts = append(f.Hosts, registeredMachine{name, r[name]})
	}
	return writeMetadata(s.Paths.Config, s.path(), f)
}

func (s MachineService) path() string { return filepath.Join(s.Paths.Config, "machines.json") }
func validRegistration(name string, h sshhost.Host) bool {
	return idPattern.MatchString(name) && !strings.EqualFold(name, "local") && h.Validate() == nil && h.IdentityFile == ""
}

func (s MachineService) read() (registrations, error) {
	if checkMetadataSize(s.Paths.Config, s.path(), 256<<10) != nil {
		return nil, ErrMachineStore
	}
	data, err := os.ReadFile(s.path())
	if errors.Is(err, os.ErrNotExist) {
		return registrations{}, nil
	}
	var f machineFile
	if err != nil || strictjson.Decode(data, &f) != nil || f.Schema != Schema || f.Hosts == nil || len(f.Hosts) > maxRegistrations {
		return nil, ErrMachineStore
	}
	names := map[string]bool{}
	endpoints := map[sshhost.Host]bool{}
	out := registrations{}
	for _, row := range f.Hosts {
		name, h := row.Name, row.Host
		key := strings.ToLower(name)
		if !validRegistration(name, h) || names[key] || endpoints[h.Endpoint()] {
			return nil, ErrMachineStore
		}
		names[key], endpoints[h.Endpoint()] = true, true
		out[name] = h
	}
	return out, nil
}
