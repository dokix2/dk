package environment

import (
	"context"
	"errors"
	"strings"

	"github.com/dokix2/dk/internal/adapters/inventory"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/sshhost"
)

// Machines is deliberately limited to the environment's managed machines.
// A local bookmark must never enlarge the scope of setup, provision or sync.
type Machines struct {
	Schema   int      `json:"schema"`
	Local    string   `json:"local"`
	Revision string   `json:"revision"`
	Names    []string `json:"names"`
}

func ListMachines(ctx context.Context, p config.Paths) (Machines, error) {
	b, err := ReadBinding(p)
	if err != nil {
		return Machines{}, err
	}
	m, _, err := environmentMachines(ctx, p, b)
	return m, err
}

func environmentMachines(ctx context.Context, p config.Paths, b Binding) (Machines, map[string]sshhost.Host, error) {
	s, err := OpenSnapshot(ctx, p, b, "")
	if err != nil {
		return Machines{}, nil, err
	}
	defer s.Close()
	c, err := Load(s)
	if err != nil {
		return Machines{}, nil, err
	}
	return Machines{Schema: Schema, Local: b.Machine, Revision: s.Revision, Names: machineNames(c, b.Machine)}, c.Mise.Bootstrap.Remote.Hosts, nil
}

var (
	ErrMachineInput    = errors.New("invalid machine name, destination or selection")
	ErrMachineConflict = errors.New("machine name or destination in use. Check dk machine list")
	ErrMachineStore    = errors.New("cannot verify the local dk machine directory")
)

// MachineProbe is read-only. The concrete transport is chosen by the runtime.
type MachineProbe interface {
	ReadTarget(context.Context, *sshhost.Host) (inventory.Snapshot, error)
}

type MachineService struct {
	Paths config.Paths
	Probe MachineProbe
}

type MachineEntry struct {
	Name     string        `json:"name"`
	Source   string        `json:"source"`
	SSH      *sshhost.Host `json:"ssh,omitempty"`
	Conflict string        `json:"conflict,omitempty"`
}

type MachineDirectory struct {
	Schema      int            `json:"schema"`
	Local       string         `json:"local"`
	Revision    string         `json:"revision"`
	Names       []string       `json:"names"`
	State       string         `json:"state"`
	Environment string         `json:"environment"`
	Entries     []MachineEntry `json:"entries"`
}

func (s MachineService) List(ctx context.Context) (MachineDirectory, error) {
	d, err := s.readDirectory(ctx)
	// Explicit key paths belong to the SSH adapter and are never needed
	// by clients displaying the directory.
	for _, entry := range d.Entries {
		if entry.SSH != nil {
			entry.SSH.IdentityFile = ""
		}
	}
	return d, err
}

func (s MachineService) readDirectory(ctx context.Context) (MachineDirectory, error) {
	f, err := s.read()
	if err != nil {
		return MachineDirectory{}, err
	}
	return s.directory(ctx, f)
}

// A broken optional environment is reported separately. The user can still
// list and remove local entries. Never fall through a name collision to SSH.
func (s MachineService) directory(ctx context.Context, f registrations) (MachineDirectory, error) {
	d := MachineDirectory{Schema: Schema, Local: "local", State: "ok", Environment: "unbound"}
	b, err := optionalBinding(s.Paths)
	var hosts map[string]sshhost.Host
	if err == nil && b.Schema != 0 {
		d.Local = b.Machine
		var managed Machines
		managed, hosts, err = environmentMachines(ctx, s.Paths, b)
		if err == nil {
			d.Environment = "bound"
			d.Revision = managed.Revision
		}
	}
	if ctx.Err() != nil {
		return MachineDirectory{}, ctx.Err()
	}
	if err != nil {
		d.Environment = "unavailable"
		d.State = "partial"
	}
	rows := map[string]MachineEntry{d.Local: {Name: d.Local, Source: "local"}}
	names := map[string]string{strings.ToLower(d.Local): d.Local}
	endpoints := map[sshhost.Host]string{}
	for name, host := range hosts {
		if name != d.Local {
			rows[name] = MachineEntry{Name: name, Source: "environment", SSH: &host}
		}
		names[strings.ToLower(name)] = name
		endpoints[host.Endpoint()] = name
	}
	for name, host := range f {
		entry := MachineEntry{Name: name, Source: "registered", SSH: &host}
		if other, ok := names[strings.ToLower(name)]; ok {
			prior := rows[other]
			if name == other && prior.SSH != nil && *prior.SSH == host {
				entry.Source = "both"
			} else {
				prior.Conflict = "name_conflict"
				rows[other] = prior
				entry.Conflict = "name_conflict"
				if name == d.Local {
					entry.Source = "local"
					entry.SSH = nil
				}
			}
		} else if _, ok := endpoints[host.Endpoint()]; ok {
			entry.Conflict = "duplicate_destination"
		}
		if entry.Conflict != "" {
			d.State = "partial"
		}
		rows[name] = entry
	}
	d.Names = sortedKeys(rows)
	for _, name := range d.Names {
		d.Entries = append(d.Entries, rows[name])
	}
	return d, nil
}

type MachineReport struct {
	Survey
	Local       string `json:"local"`
	Environment string `json:"environment"`
}

// Status never needs an environment, mise, a remote dk installation, a
// daemon, or credentials from dk. Omitting the target checks this machine.
func (s MachineService) Status(ctx context.Context, name string, all bool) (MachineReport, error) {
	var result MachineReport
	if name != "" && (all || !idPattern.MatchString(name)) {
		return result, ErrMachineInput
	}
	d, err := s.readDirectory(ctx)
	if err != nil {
		return result, err
	}
	result.Local, result.Environment = d.Local, d.Environment
	if name == "" && !all {
		name = d.Local
	}
	var targets []MachineEntry
	for _, entry := range d.Entries {
		if all || entry.Name == name {
			targets = append(targets, entry)
		}
	}
	if len(targets) == 0 {
		return result, ErrMachineInput
	}
	result.Survey, err = collectSurvey(ctx, "bootstrap", targets, func(ctx context.Context, e MachineEntry) (inventory.Snapshot, error) {
		if e.SSH == nil && e.Source != "local" {
			return inventory.Snapshot{}, ErrMachineInput
		}
		return s.Probe.ReadTarget(ctx, e.SSH)
	})
	if all && d.State != "ok" {
		result.State = "partial"
	}
	return result, err
}
