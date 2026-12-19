package environment

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/platform"
	"github.com/dokix2/dk/internal/schedule"
	"golang.org/x/sys/unix"
)

type SelfRemoval struct {
	Schema    int      `json:"schema"`
	Path      string   `json:"path"`
	Current   string   `json:"current_sha256"`
	Action    string   `json:"action"`
	State     string   `json:"state"`
	Schedules []string `json:"schedules,omitempty"`
	Links     []string `json:"links,omitempty"`
	Issues    []string `json:"issues,omitempty"`
	PlanID    string   `json:"plan_id,omitempty"`
	Applied   bool     `json:"applied"`
}

// Never let a binary upgrade silently grant a new executable the right to
// dispatch previously authorized actions. Retain the known disable path.
var ErrSchedulesInUse = errors.New("disable registered jobs before replacing dk, see dk schedule list")

func activeScheduleIDs(p config.Paths) ([]string, error) {
	rows, e := (ScheduleStore{Paths: p}).All()
	if e != nil {
		return nil, e
	}
	var ids []string
	for _, r := range rows {
		if r.Grant != nil {
			ids = append(ids, r.ID)
		}
	}
	return ids, nil
}

// Removing the host is deliberately separate from disabling any individual
// job. No approval for removing the binary can stop a job or edit a user file.
func UninstallSelf(ctx context.Context, p config.Paths, native schedule.Observer, q CoreRequest) (SelfRemoval, error) {
	exe, e := os.Executable()
	if e != nil {
		return SelfRemoval{}, schedule.ErrHost
	}
	return uninstallSelf(ctx, p, native, q, exe)
}

func uninstallSelf(ctx context.Context, p config.Paths, native schedule.Observer, q CoreRequest, exe string) (SelfRemoval, error) {
	var zero SelfRemoval
	if q.Tool != "" || q.Version != "" || q.Yes != (q.PlanID != "") || q.Yes && !validSHA256(q.PlanID) {
		return zero, schedule.ErrInvalid
	}
	if q.Yes {
		unlock, e := Lock(p)
		if e != nil {
			return zero, e
		}
		defer unlock()
	}
	out := SelfRemoval{Schema: Schema, Path: filepath.Join(p.Home, ".local/bin/dk"), Action: "remove", State: "changes"}
	if !filepath.IsAbs(out.Path) || exe != out.Path {
		return zero, schedule.ErrHost
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return zero, schedule.ErrHost
	}
	dir, e := fileParent(p.Home, out.Path, false)
	if e != nil {
		return zero, schedule.ErrHost
	}
	defer dir.Close()
	expected, e := selfAt(dir, "dk", info)
	if e != nil || expected.Hash == "" {
		return zero, schedule.ErrHost
	}
	out.Current = expected.Hash
	out.Schedules, e = activeScheduleIDs(p)
	if e != nil {
		return zero, e
	}
	snapshot, e := native.Inspect(ctx, true)
	if e != nil {
		return zero, e
	}
	out.Issues = snapshot.Issues
	for _, r := range snapshot.Registrations {
		// Every uncertain candidate needs inspection. Never claim ownership.
		id := r.Ref
		if id == "" {
			id = r.Label
		}
		out.Schedules = append(out.Schedules, id)
	}
	slices.Sort(out.Schedules)
	out.Schedules = slices.Compact(out.Schedules)
	resources, e := loadResources(p)
	if e != nil {
		return zero, e
	}
	for id, r := range resources.Protected() {
		if r.Link.Executable == out.Path || r.Link.Reference != "" {
			out.Links = append(out.Links, id)
		}
	}
	slices.Sort(out.Links)
	if len(out.Schedules) > 0 || len(out.Links) > 0 || len(out.Issues) > 0 {
		if q.Yes {
			return zero, ErrPlanChanged
		}
		out.State = "blocked"
		out.Action = "hold"
		return out, nil
	}
	out.PlanID = digestJSON([]any{"uninstall-self-v1", out, expected.Identity, p})
	if !q.Yes {
		return out, ctx.Err()
	}
	if out.PlanID != q.PlanID {
		return zero, ErrPlanChanged
	}
	if e = ctx.Err(); e != nil {
		return zero, e
	}
	// Move the leaf atomically, validate that exact inode, and restore it if
	// anything changed. Never recursively delete bins, plugin data or settings.
	fd := int(dir.Fd())
	tmp := ".dk-uninstall-" + rand.Text()
	if platform.RenameExclusiveAt(fd, "dk", fd, tmp) != nil {
		return zero, ErrPlanChanged
	}
	staged, e := selfAt(dir, tmp, info)
	if e != nil || staged != expected || ctx.Err() != nil || unix.Unlinkat(fd, tmp, 0) != nil {
		if platform.RenameExclusiveAt(fd, tmp, fd, "dk") != nil {
			return zero, errors.New("could not restore the moved executable, inspect ~/.local/bin/" + tmp)
		}
		return zero, ErrPlanChanged
	}
	out.State = "ok"
	out.Applied = true
	return out, nil
}
