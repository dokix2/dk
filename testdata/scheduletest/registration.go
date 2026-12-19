// Package scheduletest replaces the OS boundary in isolated integration tests.
package scheduletest

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/dokix2/dk/internal/app"
	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/schedule"
)

func Attach(rt *app.Runtime, grant *schedule.Grant) *Registration {
	backend := &Registration{Grant: grant}
	rt.Schedules.Executor = installedCommand{rt.Commands}
	rt.Schedules.Native = backend
	rt.Schedules.Backend = backend
	return backend
}

// Only the OS boundary and current executable identity are simulated.
// The installed binary, approval path, command exchange, locks, receipts
// and dependency graph are the same ones used by the actual CLI.
type installedCommand struct {
	environment.CommandService
}

func (x installedCommand) Identity() (schedule.Identity, error) {
	return schedule.Identity{Path: filepath.Join(x.Paths.Home, ".local/bin/dk"), Machine: "test", Digest: strings.Repeat("a", 64)}, nil
}

type Registration struct {
	Grant *schedule.Grant
}

func (r *Registration) Inspect(context.Context, bool) (schedule.Snapshot, error) {
	s := schedule.Snapshot{Backend: "test"}
	if r.Grant != nil {
		s.Registrations = []schedule.Registration{{Ref: r.Grant.Job.ID, Label: schedule.Prefix + r.Grant.Job.ID, State: "file_present"}}
	}
	return s, nil
}
func (r *Registration) Probe(_ context.Context, _ string, _ *schedule.Grant) (schedule.Observation, error) {
	return schedule.Observation{Empty: r.Grant == nil, Ready: r.Grant != nil}, nil
}
func (r *Registration) Artifacts(g schedule.Grant) ([]schedule.Artifact, error) {
	return []schedule.Artifact{{Path: "/fake/schedule", SHA256: g.Generation}}, nil
}
func (r *Registration) Activate(_ context.Context, g schedule.Grant) error {
	r.Grant = &g
	return nil
}
func (r *Registration) Deactivate(context.Context, schedule.Grant) error { r.Grant = nil; return nil }
