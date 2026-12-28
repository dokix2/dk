// Package services maps supervised commands to user launchd and systemd
// registrations. Only the OS manager may start the program.
package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"time"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/platform"
	"github.com/dokix2/dk/internal/service"
)

type Adapter struct {
	paths  config.Paths
	system string
	run    func(context.Context, string, ...string) ([]byte, error)
}

func New(p config.Paths) Adapter {
	return Adapter{paths: p, system: runtime.GOOS, run: func(ctx context.Context, cmd string, args ...string) ([]byte, error) {
		return platform.Run(ctx, 15*time.Second, 2<<20, p.Home, nil, cmd, args...)
	}}
}

func (a Adapter) Target() service.Target {
	host, _ := os.Hostname()
	return service.Target{Backend: map[string]string{"darwin": "launchd", "linux": "systemd"}[a.system],
		Host: host, UID: os.Getuid(), Home: a.paths.Home, Config: a.paths.Config, Data: a.paths.Data}
}

func (a Adapter) call(ctx context.Context, cmd string, args ...string) error {
	_, e := a.run(ctx, cmd, args...)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if e != nil {
		return service.ErrOS
	}
	return nil
}

type registration struct {
	private, login file
	body           []byte
	obs            service.Observation
}

func (a Adapter) disk(r service.Record) (registration, error) {
	var d registration
	if !r.Valid() || !service.Absolute(a.paths.Home) || a.paths.Home == "/" || !service.Absolute(a.paths.Config) {
		return d, service.ErrState
	}
	if a.system != "darwin" && a.system != "linux" || a.system == "linux" && r.Imported() {
		return d, service.ErrUnsupported
	}
	d.private, d.login = a.files(r)
	o := &d.obs
	o.State = "stopped"
	o.LoginFile, o.PrivateFile = d.login.path, d.private.path
	private, e := d.private.read()
	if e != nil {
		return d, e
	}
	login, e := d.login.read()
	if e != nil {
		return d, e
	}
	o.Enabled = login != nil
	if private != nil {
		o.File = d.private.path
	}
	if a.system == "linux" {
		d.body = unit(r)
		if private != nil && !bytes.Equal(private, d.body) || o.Enabled && (private == nil || string(login) != d.linkTarget()) {
			return d, service.ErrConflict
		}
		return d, nil
	}
	if o.Enabled {
		if private != nil {
			return d, service.ErrConflict
		}
		o.File = d.login.path
		private = login
	}
	if !r.Imported() {
		d.body = a.plist(r)
		if private != nil && !bytes.Equal(private, d.body) {
			return d, service.ErrConflict
		}
		o.LogPaths = []string{a.logPath(r)}
		return d, nil
	}
	if private == nil || fmt.Sprintf("%x", sha256.Sum256(private)) != r.Original {
		return d, service.ErrConflict
	}
	entry, e := a.parse(private, r.Label)
	entry.spec.Name = r.Name
	if e != nil || !reflect.DeepEqual(entry.spec, r.Spec) {
		return d, service.ErrConflict
	}
	o.LogPaths = entry.logs
	d.body = private
	return d, nil
}

func (d registration) linkTarget() string { return "../" + filepath.Base(d.private.path) }

func (a Adapter) inspect(ctx context.Context, r service.Record) (registration, error) {
	d, e := a.disk(r)
	if e != nil {
		return d, e
	}
	if a.system == "darwin" {
		e = a.launchState(ctx, r, &d.obs)
	} else {
		e = a.unitState(ctx, r, &d.obs)
	}
	if ctx.Err() != nil {
		return d, ctx.Err()
	}
	return d, e
}

func (a Adapter) Inspect(ctx context.Context, r service.Record) (service.Observation, error) {
	d, e := a.inspect(ctx, r)
	return d.obs, e
}

func (a Adapter) Apply(ctx context.Context, op string, r service.Record, before service.Observation) error {
	d, e := a.inspect(ctx, r)
	if e != nil {
		return e
	}
	if !reflect.DeepEqual(before, d.obs) {
		return service.ErrChanged
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	switch a.system {
	case "darwin":
		e = a.changeAgent(ctx, op, r, d)
	case "linux":
		e = a.changeUnit(ctx, op, r, d)
	default:
		return service.ErrUnsupported
	}
	if e != nil || op != "remove" {
		return e
	}
	// Do not give up the receipt until the actual registration is gone.
	// A parked imported file is the user's original and stays recoverable.
	now, e := a.Inspect(ctx, r)
	if e != nil {
		return e
	}
	if now.Enabled || now.Running || now.Loaded || !r.Imported() && now.File != "" {
		return service.ErrConflict
	}
	return nil
}

func (a Adapter) changeAgent(ctx context.Context, op string, r service.Record, d registration) error {
	o := d.obs
	domain := guiDomain()
	target := domain + "/" + r.Label
	switch op {
	case "enable":
		if e := a.prepareLogs(o); e != nil {
			return e
		}
		if o.File == "" {
			return d.login.publish(d.body)
		}
		return d.private.move(d.body, &d.login)
	case "disable":
		return d.login.move(d.body, &d.private)
	case "remove":
		if o.Loaded {
			return service.ErrConflict
		}
		if o.File == "" {
			return nil
		}
		if r.Imported() {
			if o.Enabled {
				return d.login.move(d.body, &d.private)
			}
			return nil
		}
		if o.Enabled {
			return d.login.move(d.body, nil)
		}
		return d.private.move(d.body, nil)
	case "stop":
		return a.call(ctx, launchctl, "bootout", target)
	case "start", "restart":
		if e := a.prepareLogs(o); e != nil {
			return e
		}
		if o.Loaded {
			if op == "restart" {
				return a.call(ctx, launchctl, "kickstart", "-k", target)
			}
			return a.call(ctx, launchctl, "kickstart", target)
		}
		if o.File == "" {
			if e := d.private.publish(d.body); e != nil {
				return e
			}
		}
		// Bootstrapping a RunAtLoad job starts it. A second kickstart here
		// would race the very process we just asked launchd to supervise.
		current, e := a.Inspect(ctx, r)
		if e != nil {
			return e
		}
		if current.File == "" || current.Disabled || current.Loaded || current.Enabled != o.Enabled {
			return service.ErrChanged
		}
		return a.call(ctx, launchctl, "bootstrap", domain, current.File)
	}
	return service.ErrInvalid
}

func (a Adapter) changeUnit(ctx context.Context, op string, r service.Record, d registration) error {
	unitName := filepath.Base(d.private.path)
	run := func(args ...string) error {
		return a.call(ctx, systemctl, append([]string{"--user"}, args...)...)
	}
	o := d.obs
	switch op {
	case "stop":
		return run("stop", unitName)
	case "disable", "remove":
		if op == "remove" && (o.Running || o.State == "starting" || o.State == "stopping") {
			return service.ErrConflict
		}
		if o.File == "" && !o.Loaded {
			return nil
		}
		if op == "remove" && o.State == "failed" {
			// A failed unit stays in the manager even after its file is
			// removed. Clear only this verified unit's failed state.
			if e := run("reset-failed", unitName); e != nil {
				return e
			}
			now, e := a.Inspect(ctx, r)
			if e != nil {
				return e
			}
			if now.State != "stopped" || now.File != o.File || now.Enabled != o.Enabled {
				return service.ErrChanged
			}
		}
		if o.Enabled {
			if e := d.login.move([]byte(d.linkTarget()), nil); e != nil {
				return e
			}
		}
		if op == "remove" && o.File != "" {
			if e := d.private.move(d.body, nil); e != nil {
				return e
			}
		}
		return run("daemon-reload")
	case "start", "restart", "enable":
		if o.File == "" {
			if e := d.private.publish(d.body); e != nil {
				return e
			}
		}
		if o.File == "" || o.Reload {
			if e := run("daemon-reload"); e != nil {
				return e
			}
		}
		// Check the manager's actual search result, including masks, overrides
		// and drop-ins, before allowing activation or enabling at login.
		now, e := a.Inspect(ctx, r)
		if e != nil {
			return e
		}
		if !now.Loaded || now.Reload || now.Disabled || now.File == "" || now.Enabled != o.Enabled {
			return service.ErrConflict
		}
		if now.Running != o.Running || now.PID != o.PID {
			return service.ErrChanged
		}
		if op == "enable" {
			if now.Enabled {
				return nil
			}
			if e := d.login.publish([]byte(d.linkTarget())); e != nil {
				return e
			}
			return run("daemon-reload")
		}
		return run(op, unitName)
	}
	return service.ErrInvalid
}
