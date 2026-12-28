package services

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/dokix2/dk/internal/platform"
	"github.com/dokix2/dk/internal/service"
)

const launchctl = "/bin/launchctl"

func guiDomain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func (a Adapter) launchState(ctx context.Context, r service.Record, o *service.Observation) error {
	domain := guiDomain()
	disabled, err := a.run(ctx, launchctl, "print-disabled", domain)
	// A missing GUI session is not evidence that the label is free.
	if err != nil || !strings.Contains(string(disabled), "disabled services") {
		return service.ErrOS
	}
	for line := range strings.SplitSeq(string(disabled), "\n") {
		key, v, ok := strings.Cut(line, "=>")
		if !ok || strings.Trim(strings.TrimSpace(key), `"`) != r.Label {
			continue
		}
		switch strings.TrimSpace(v) {
		case "true", "disabled":
			o.Disabled = true
		case "false", "enabled":
		default:
			return service.ErrOS
		}
	}
	b, err := a.run(ctx, launchctl, "print", domain+"/"+r.Label)
	if errors.Is(err, platform.ExitStatus(113)) {
		return nil
	}
	if err != nil {
		return service.ErrOS
	}
	if o.File == "" {
		return service.ErrConflict
	}
	return parseLaunch(string(b), r, o)
}

// The manager may keep the old source path after enable/disable moves the
// file. Both locations are fixed for this label and checked together on disk.
func parseLaunch(raw string, r service.Record, o *service.Observation) error {
	var path, program, state string
	arguments := false
	lines := strings.Split(raw, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		key, value, ok := strings.Cut(line, " = ")
		if !ok {
			continue
		}
		switch key {
		case "path":
			if path == "" {
				path = value
			}
		case "working directory":
			if value != r.Cwd {
				return service.ErrConflict
			}
		case "program":
			if program == "" {
				program = value
			}
		case "state":
			if state == "" {
				state = value
			}
		case "pid":
			pid, err := strconv.Atoi(value)
			if err != nil || pid < 1 {
				return service.ErrOS
			}
			o.PID = pid
		case "arguments":
			if arguments || value != "{" || i+len(r.Argv)+1 >= len(lines) {
				return service.ErrConflict
			}
			for _, want := range r.Argv {
				i++
				// launchctl indents with tabs. Spaces are part of the argument.
				if strings.TrimLeft(lines[i], "\t") != want {
					return service.ErrConflict
				}
			}
			i++
			if strings.TrimSpace(lines[i]) != "}" {
				return service.ErrConflict
			}
			arguments = true
		case "last exit code":
			if code, err := strconv.Atoi(value); err == nil {
				o.LastExit = &code
				if code != 0 {
					o.Reason = "nonzero_exit"
				}
			}
		case "last terminating signal":
			if value != "" && value != "(never exited)" {
				o.Reason = "signal"
			}
		}
	}
	if path != o.LoginFile && path != o.PrivateFile || program != r.Argv[0] || !arguments {
		return service.ErrConflict
	}
	o.Loaded, o.LoadedFile = true, path
	switch state {
	case "running":
		o.Running, o.State = true, "running"
	case "not running", "inactive", "waiting", "exited":
		if o.Reason != "" {
			o.State = "failed"
		} else {
			o.State = "waiting"
		}
	case "spawn scheduled", "starting", "spawned", "launching", "waiting for spawn":
		o.State = "starting"
	case "stopping", "terminating", "exiting":
		o.State = "stopping"
	default:
		return service.ErrOS
	}
	return nil
}
