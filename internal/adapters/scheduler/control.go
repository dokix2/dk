package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dokix2/dk/internal/platform"
	"github.com/dokix2/dk/internal/schedule"
)

type nativeState struct {
	Loaded   bool
	Complete bool
	Reload   bool
	Timer    bool
	Running  bool
	Disabled bool
}

const launchctl = "/bin/launchctl"
const systemctl = "/usr/bin/systemctl"

func guiDomain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func (o Observer) Probe(ctx context.Context, id string, g *schedule.Grant) (schedule.Observation, error) {
	var out schedule.Observation
	files, e := o.disk(id, g)
	if e != nil {
		return out, e
	}
	var state nativeState
	if o.osName == "darwin" {
		state, e = o.macState(ctx, id, g)
	} else {
		state, e = o.linuxState(ctx, id, g)
	}
	if e != nil {
		// A later query timing out cannot erase an already observed mismatch.
		if errors.Is(e, schedule.ErrProbeTimeout) && g != nil &&
			(slices.Contains(files, false) || state.Disabled || state.Reload) {
			return out, schedule.ErrConflict
		}
		return out, e
	}
	if g == nil && (state.Loaded || state.Disabled || state.Running) {
		return out, schedule.ErrConflict
	}
	out.Ready = !slices.Contains(files, false) && state.Complete && !state.Reload && state.Timer && !state.Disabled
	out.Empty = !slices.Contains(files, true) && !state.Loaded && !state.Running
	out.Running = state.Running
	raw, _ := json.Marshal([]any{files, state})
	out.Fingerprint = digest(raw)
	return out, nil
}

func probeReadError(ctx context.Context, err error) error {
	if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		return schedule.ErrProbeTimeout
	}
	return schedule.ErrOS
}

func (o Observer) macState(ctx context.Context, id string, g *schedule.Grant) (nativeState, error) {
	var state nativeState
	label := schedule.Prefix + id
	domain := guiDomain()
	// Do not confuse lack of a GUI domain (e.g. before login) with an
	// unregistered job. Never change a user's background-item permission.
	disabled, e := o.query(ctx, launchctl, "print-disabled", domain)
	if e != nil || !strings.Contains(string(disabled), "disabled services") {
		return state, probeReadError(ctx, e)
	}
	for _, line := range strings.Split(string(disabled), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=>")
		if ok && strings.Trim(strings.TrimSpace(key), "\"") == label {
			switch strings.TrimSpace(value) {
			case "true", "disabled":
				state.Disabled = true
			case "false", "enabled":
			default:
				return state, schedule.ErrOS
			}
		}
	}
	data, e := o.query(ctx, launchctl, "print", domain+"/"+label)
	if errors.Is(e, platform.ExitStatus(113)) {
		return state, nil
	}
	if e != nil {
		return state, probeReadError(ctx, e)
	}
	if g == nil {
		return state, schedule.ErrConflict
	}
	var path, program, status string
	var args []string
	inArgs := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if inArgs {
			if line == "}" {
				inArgs = false
			} else {
				args = append(args, line)
			}
			continue
		}
		key, val, ok := strings.Cut(line, " = ")
		if !ok {
			continue
		}
		switch key {
		case "state":
			if status == "" {
				status = val
			}
		case "program":
			if program == "" {
				program = val
			}
		case "path":
			if path == "" {
				path = val
			}
		case "arguments":
			if val == "{" && len(args) == 0 {
				inArgs = true
			}
		}
	}
	if status == "" || inArgs {
		return state, schedule.ErrOS
	}
	if path != o.pathsFor(id)[0] || program != g.Host.Path || !slices.Equal(args, arguments(*g)) {
		return state, schedule.ErrConflict
	}
	state.Loaded = true
	state.Complete = true
	state.Timer = true
	state.Running = status != "not running" && status != "waiting" && status != "exited" && status != "inactive"
	return state, nil
}

func (o Observer) linuxState(ctx context.Context, id string, g *schedule.Grant) (nativeState, error) {
	var state nativeState
	for index, path := range o.pathsFor(id)[:2] {
		unit := filepath.Base(path)
		data, e := o.query(ctx, systemctl, "--user", "show", unit, "--no-pager", "--property=LoadState,ActiveState,FragmentPath,DropInPaths,NeedDaemonReload,UnitFileState")
		if e != nil {
			if index == 1 && !state.Loaded && g != nil && errors.Is(e, context.DeadlineExceeded) {
				// The service was already observed missing before the timer query.
				return state, schedule.ErrConflict
			}
			return state, probeReadError(ctx, e)
		}
		props := map[string]string{}
		for _, line := range strings.Split(string(data), "\n") {
			if k, v, ok := strings.Cut(line, "="); ok {
				props[k] = v
			}
		}
		active := props["ActiveState"]
		if props["LoadState"] == "not-found" && active == "inactive" && props["FragmentPath"] == "" && props["DropInPaths"] == "" {
			continue
		}
		if active == "" || props["LoadState"] == "" {
			return state, schedule.ErrOS
		}
		if g == nil || props["LoadState"] != "loaded" || props["FragmentPath"] != path || props["DropInPaths"] != "" {
			return state, schedule.ErrConflict
		}
		// A crash after unlinking files can leave the prior inactive unit
		// cached until daemon-reload. Never start it or stop a changed timer.
		switch props["NeedDaemonReload"] {
		case "yes":
			if active != "inactive" && active != "failed" {
				return state, schedule.ErrConflict
			}
			state.Reload = true
		case "no":
		default:
			return state, schedule.ErrOS
		}
		state.Complete = state.Loaded && index == 1
		state.Loaded = true
		if index == 0 {
			state.Running = active != "inactive" && active != "failed"
		} else {
			state.Timer = active == "active"
			state.Disabled = props["UnitFileState"] != "enabled"
		}
	}
	return state, nil
}

func (o Observer) call(ctx context.Context, cmd string, args ...string) error {
	if _, e := o.query(ctx, cmd, args...); e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return schedule.ErrOS
	}
	return nil
}

func (o Observer) Activate(ctx context.Context, g schedule.Grant) error {
	docs, err := o.verifiedDocs(g)
	if err != nil {
		return err
	}
	id := g.Job.ID
	obs, err := o.Probe(ctx, id, nil)
	if err != nil {
		return err
	}
	if !obs.Empty {
		return schedule.ErrConflict
	}
	for _, doc := range docs {
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = o.publish(doc); err != nil {
			return err
		}
	}
	if files, e := o.disk(id, &g); e != nil || slices.Contains(files, false) {
		return schedule.ErrConflict
	}
	if o.osName == "darwin" {
		return o.call(ctx, launchctl, "bootstrap", guiDomain(), docs[0].path)
	}
	if err = o.call(ctx, systemctl, "--user", "daemon-reload"); err != nil {
		return err
	}
	// An unexpected search path or drop-in must not become an execution.
	state, err := o.linuxState(ctx, id, &g)
	if err != nil {
		return err
	}
	if !state.Complete || state.Reload || state.Running || state.Disabled || state.Timer {
		return schedule.ErrConflict
	}
	return o.call(ctx, systemctl, "--user", "start", filepath.Base(docs[1].path))
}

func (o Observer) Deactivate(ctx context.Context, g schedule.Grant) error {
	docs, e := o.verifiedDocs(g)
	if e != nil {
		return e
	}
	obs, e := o.Probe(ctx, g.Job.ID, &g)
	if e != nil {
		return e
	}
	if obs.Running {
		return schedule.ErrRunning
	}
	if o.osName == "darwin" {
		state, e := o.macState(ctx, g.Job.ID, &g)
		if e != nil {
			return e
		}
		if state.Running {
			return schedule.ErrRunning
		}
		if state.Loaded {
			if e = o.call(ctx, launchctl, "bootout", guiDomain()+"/"+schedule.Prefix+g.Job.ID); e != nil {
				return e
			}
			state, e = o.macState(ctx, g.Job.ID, &g)
			if e != nil || state.Loaded {
				return schedule.ErrOS
			}
		}
		return o.removeDoc(docs[0])
	}
	state, e := o.linuxState(ctx, g.Job.ID, &g)
	if e != nil {
		return e
	}
	if state.Running {
		return schedule.ErrRunning
	}
	if state.Timer {
		if e = o.call(ctx, systemctl, "--user", "stop", filepath.Base(docs[1].path)); e != nil {
			return e
		}
		state, e = o.linuxState(ctx, g.Job.ID, &g)
		if e != nil || state.Running || state.Timer {
			return schedule.ErrOS
		}
	}
	for i := len(docs) - 1; i >= 0; i-- {
		if e = o.removeDoc(docs[i]); e != nil {
			return e
		}
	}
	return o.call(ctx, systemctl, "--user", "daemon-reload")
}
