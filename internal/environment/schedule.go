package environment

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/dokix2/dk/internal/commands"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/schedule"
	wire "github.com/dokix2/dk/protocol/commandv1"
)

// ScheduleCatalog reads local receipts, hashing only releases that advertise
// jobs. No setup, remote calls, tool probes or plugin processes on discovery.
type ScheduleCatalog struct{ Paths config.Paths }

func (c ScheduleCatalog) Jobs(ctx context.Context) ([]schedule.Job, error) {
	reg := Registry(c.Paths)
	records, err := reg.Selections()
	var out []schedule.Job
	for _, st := range records {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rec, e := readExec(c.Paths, st.ID, st.Version, st.SHA256)
		if e != nil || rec.info == nil {
			err = features.ErrIntegrity
			continue
		}
		if rec.Capabilities == nil || rec.Capabilities.Commands == nil || len(rec.Capabilities.Commands.ScheduledJobs) == 0 {
			continue
		}
		verified, e := reg.Inspect(st.ID)
		if e != nil || verified != st || rec.unchanged(c.Paths, st.ID) != nil {
			err = features.ErrIntegrity
			continue
		}
		for id, job := range rec.Capabilities.Commands.ScheduledJobs {
			out = append(out, jobInfo(st.ID, id, rec.execution, job))
		}
	}
	return out, err
}

func jobInfo(plugin, id string, rec execution, job wire.ScheduledJob) schedule.Job {
	return schedule.Job{ID: plugin + "." + id, Plugin: plugin, Source: rec.Owner, Version: rec.Version, Title: job.Title, Action: job.Action, Every: job.Every, At: job.At, Timezone: job.Timezone}
}

// Bind the reviewed command to the managed binary, not a transient build,
// a lookup through PATH or an old launch target that happens to exist.
func (s CommandService) Identity() (schedule.Identity, error) {
	var empty schedule.Identity
	path := filepath.Join(s.Paths.Home, ".local/bin/dk")
	exe, e := os.Executable()
	info, ok := debug.ReadBuildInfo()
	if e != nil || !ok || filepath.Clean(exe) != path || info.Path != "github.com/dokix2/dk/cmd/dk" {
		return empty, schedule.ErrHost
	}
	parent, e := fileParent(s.Paths.Home, path, false)
	if e != nil {
		return empty, schedule.ErrHost
	}
	defer parent.Close()
	stamp, e := selfAt(parent, "dk", info)
	if e != nil || stamp.Hash == "" {
		return empty, schedule.ErrHost
	}
	hostname, e := os.Hostname()
	if e != nil || hostname == "" {
		return empty, schedule.ErrHost
	}
	return schedule.Identity{Path: path, Machine: hostname, Digest: digestJSON([]any{stamp, s.Paths, os.Geteuid()})}, nil
}

// Prepare verifies the exact declaration at each boundary. A recurring
// approval covers its fixed input and the plugin's stable review envelope,
// never a reusable one-shot plugin.call plan ID.
func (s CommandService) Prepare(ctx context.Context, id string) (schedule.Prepared, error) {
	var p schedule.Prepared
	if err := CheckOrigin("review"); err != nil {
		return p, err
	}
	if !schedule.ValidID(id) || s.Runner == nil {
		return p, schedule.ErrInvalid
	}
	name, key, _ := strings.Cut(id, ".")
	rec, e := installedExecution(s.Paths, name)
	if e != nil {
		return p, e
	}
	if rec.Capabilities == nil || rec.Capabilities.Commands == nil {
		return p, schedule.ErrMissing
	}
	j, ok := rec.Capabilities.Commands.ScheduledJobs[key]
	if !ok {
		return p, schedule.ErrMissing
	}
	in, e := (commands.Call{Name: name, Action: j.Action, Input: j.Input}).Normalize()
	if e != nil {
		return p, e
	}
	digest := digestJSON(rec)
	target, result, e := s.exchange(ctx, in, exchangeOptions{release: digest, preflight: true})
	if errors.Is(e, features.ErrRunning) {
		return p, schedule.ErrRunning
	}
	if e != nil {
		return p, e
	}
	p.Job = jobInfo(name, key, rec, j)
	p.Mode = target.mode
	p.Input = in.Input
	if target.mode == wire.Review {
		if result.State != "ok" {
			p.Failure = result.Error.Code
			return p, nil
		}
		p.Review = result.Data
	}
	p.Scope = digestJSON([]any{"schedule-scope-v1", id, target.scope, in, p.Review})
	p.Run = func(ctx context.Context) (string, string, error) {
		_, res, err := s.exchange(ctx, in, exchangeOptions{approved: target.mode == wire.Review, expected: target.scope, review: result.Data, exclusive: true, release: digest})
		if errors.Is(err, features.ErrRunning) {
			return "", "", schedule.ErrRunning
		}
		if err != nil {
			return "", "", err
		}
		code := ""
		if res.Error != nil {
			code = res.Error.Code
		}
		return res.State, code, nil
	}
	return p, nil
}
