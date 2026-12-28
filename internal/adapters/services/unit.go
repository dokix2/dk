package services

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/dokix2/dk/internal/service"
)

const systemctl = "/usr/bin/systemctl"

func unit(r service.Record) []byte {
	// Quote each word independently, including empty arguments. The colon
	// prefix disables variable expansion. Escape unit specifiers separately.
	var args []string
	escape := func(s string) string { return strings.ReplaceAll(s, "%", "%%") }
	for i, arg := range r.Argv {
		if i == 0 {
			arg = ":" + arg
		}
		args = append(args, strconv.Quote(escape(arg)))
	}
	// WorkingDirectory is a path, not an ExecStart word. End the path with
	// a slash if it would otherwise be trimmed or continue the next line.
	cwd := escape(r.Cwd)
	if strings.HasSuffix(cwd, "\\") || strings.HasSuffix(cwd, " ") {
		cwd += "/"
	}
	return fmt.Appendf(nil, `# dk %s
[Unit]
Description=dk service %s

[Service]
Type=exec
WorkingDirectory=%s
ExecStart=%s
Restart=%s
RestartSec=10s
UMask=0077
StandardOutput=journal
StandardError=journal

[Install]
WantedBy=default.target
`, r.Generation, r.Name, cwd, strings.Join(args, " "), r.Restart)
}

func (a Adapter) unitState(ctx context.Context, r service.Record, o *service.Observation) error {
	const properties = "LoadState,ActiveState,MainPID,Result,ExecMainCode,ExecMainStatus,FragmentPath,DropInPaths,NeedDaemonReload,UnitFileState"
	raw, e := a.run(ctx, systemctl, "--user", "show", r.Label+".service", "--no-pager", "--property="+properties)
	if e != nil {
		return service.ErrOS
	}
	props := map[string]string{}
	for line := range strings.SplitSeq(string(raw), "\n") {
		if key, v, ok := strings.Cut(line, "="); ok {
			props[key] = v
		}
	}
	load, active := props["LoadState"], props["ActiveState"]
	if load == "" || active == "" {
		return service.ErrOS
	}
	if props["DropInPaths"] != "" {
		return service.ErrConflict
	}
	if load == "not-found" && active == "inactive" && props["FragmentPath"] == "" {
		o.Reload = o.File != ""
		return nil
	}
	if load != "loaded" || props["FragmentPath"] != o.PrivateFile {
		return service.ErrConflict
	}
	// A prior remove may have unlinked the unit before daemon-reload
	// failed. Only a recorded removal and an inactive, exact cached path
	// permit finishing the reload. Never start or stop from this evidence.
	o.LoadedFile = props["FragmentPath"]
	if o.File == "" {
		if !r.Removing || active != "inactive" {
			return service.ErrConflict
		}
		o.Loaded, o.Reload = true, true
		return nil
	}
	o.Loaded = true
	switch props["UnitFileState"] {
	case "enabled", "disabled":
		o.Reload = (props["UnitFileState"] == "enabled") != o.Enabled
	default:
		return service.ErrConflict
	}
	switch props["NeedDaemonReload"] {
	case "yes":
		o.Reload = true
	case "no":
	default:
		return service.ErrOS
	}
	if v := props["MainPID"]; v != "" {
		pid, e := strconv.Atoi(v)
		if e != nil || pid < 0 {
			return service.ErrOS
		}
		o.PID = pid
	}
	if code, e := strconv.Atoi(props["ExecMainStatus"]); e == nil && props["ExecMainCode"] != "0" {
		o.LastExit = &code
	}
	switch props["Result"] {
	case "", "success":
	case "exit-code", "signal", "core-dump", "timeout", "watchdog", "start-limit-hit", "resources", "oom-kill", "protocol":
		o.Reason = props["Result"]
	default:
		o.Reason = "service_failure"
	}
	switch active {
	case "active", "reloading":
		if o.PID == 0 {
			return service.ErrOS
		}
		o.Running, o.State = true, "running"
	case "activating":
		o.State = "starting"
	case "deactivating":
		o.State = "stopping"
	case "inactive":
		o.State = "stopped"
	case "failed":
		o.State = "failed"
	default:
		return service.ErrOS
	}
	return nil
}
