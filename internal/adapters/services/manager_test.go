package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/platform"
	"github.com/dokix2/dk/internal/service"
)

// One private manager per test. Neither OS path can fall back to a real
// launchctl, systemctl, journal or application, even on the matching OS.
type fixture struct {
	t                                                    *testing.T
	adapter                                              Adapter
	m                                                    service.Manager
	spec                                                 service.Spec
	label                                                string
	loaded, running, pending, disabled, foreign, offline bool
	badReload, lostReply                                 bool
	pid, exit                                            int
	source, policy                                       string
	changes                                              []string
}

func writeFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func exists(path string) bool { _, e := os.Lstat(path); return e == nil }

func sandbox(t *testing.T, system string) *fixture {
	t.Helper()
	home := filepath.Join(t.TempDir(), "user space & % $")
	exe := filepath.Join(home, "bin", "sample")
	cwd := filepath.Join(home, "project %i")
	writeFile(t, exe, "#!/bin/sh\nexit 97\n", 0700)
	if err := os.MkdirAll(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	p := config.Paths{Home: home, Config: filepath.Join(home, ".config/dk"), Data: filepath.Join(home, ".local/share/dk"), State: filepath.Join(home, ".local/state/dk")}
	f := &fixture{t: t, label: service.Prefix + "board", pid: 100, spec: service.Spec{Name: "board", Cwd: cwd, Argv: []string{exe, "-B", "server.py", "--port", "18787", "--proxy", "18443", "two words", "$USER", "%n", "<>&", `"quote"\a`, ""}, Restart: "on-failure"}}
	f.adapter = Adapter{paths: p, system: system, run: f.run}
	f.m = service.Manager{Store: environment.ServiceStore{Paths: p}, Backend: f.adapter}
	return f
}

func (f *fixture) files() (file, file) { return f.adapter.files(service.Record{Label: f.label}) }

func (f *fixture) start() {
	f.loaded, f.running, f.pending = true, true, false
	f.pid++
}

func (f *fixture) crash(code int) {
	f.exit = code
	f.running = false
	f.pending = f.loaded && (code != 0 || f.policy == "always")
}

func (f *fixture) tick() {
	if f.pending {
		f.start()
	}
}

func (f *fixture) login() {
	f.loaded, f.running, f.pending = false, false, false
	private, login := f.files()
	if !exists(login.path) {
		return
	}
	f.source = login.path
	if f.adapter.system == "linux" {
		f.source = private.path
	}
	f.start()
}

func (f *fixture) run(ctx context.Context, cmd string, args ...string) ([]byte, error) {
	t := f.t
	t.Helper()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if f.offline {
		return nil, errors.New("sensitive OS diagnostic")
	}
	private, login := f.files()
	if f.adapter.system == "darwin" && cmd == launchctl {
		target := guiDomain() + "/" + f.label
		switch args[0] {
		case "print-disabled":
			if !slices.Equal(args, []string{"print-disabled", guiDomain()}) {
				t.Fatal(args)
			}
			return fmt.Appendf(nil, "disabled services = {\n\t%q => %t\n}", f.label, f.disabled), nil
		case "print":
			if !slices.Equal(args, []string{"print", target}) {
				t.Fatal(args)
			}
			if !f.loaded {
				return nil, platform.ExitStatus(113)
			}
			state, pid := "not running", ""
			if f.pending {
				state = "spawn scheduled"
			}
			if f.running {
				state = "running"
				pid = fmt.Sprintf("\tpid = %d\n", f.pid)
			}
			path := f.source
			if f.foreign {
				path += "-other"
			}
			return fmt.Appendf(nil, "%s = {\n\tpath = %s\n\tstate = %s\n\tprogram = %s\n\targuments = {\n\t\t%s\n\t}\n%s\tlast exit code = %d\n}", target, path, state, f.spec.Argv[0], strings.Join(f.spec.Argv, "\n\t\t"), pid, f.exit), nil
		case "bootstrap":
			if f.loaded || len(args) != 3 || args[1] != guiDomain() || args[2] != private.path && args[2] != login.path {
				t.Fatal(args)
			}
			f.source = args[2]
			entry, e := f.adapter.parse([]byte(readFile(t, f.source)), f.label)
			if e != nil || !slices.Equal(entry.spec.Argv, f.spec.Argv) || entry.spec.Cwd != f.spec.Cwd {
				t.Fatal(entry, e)
			}
			f.policy = entry.spec.Restart
			f.start()
		case "kickstart":
			if !f.loaded || !slices.Equal(args, []string{"kickstart", "-k", target}) && !slices.Equal(args, []string{"kickstart", target}) {
				t.Fatal(args)
			}
			f.start()
		case "bootout":
			if !f.loaded || !slices.Equal(args, []string{"bootout", target}) {
				t.Fatal(args)
			}
			f.loaded, f.running, f.pending = false, false, false
		default:
			t.Fatalf("unexpected launchctl %q", args)
		}
		f.changes = append(f.changes, args[0])
	} else if f.adapter.system == "linux" && cmd == systemctl && args[0] == "--user" {
		name := f.label + ".service"
		if args[1] != "daemon-reload" && args[2] != name {
			t.Fatal(args)
		}
		switch args[1] {
		case "show":
			if !f.loaded {
				return []byte("LoadState=not-found\nActiveState=inactive\n"), nil
			}
			state, enabled, pid, drop, result := "inactive", "disabled", 0, "", "success"
			if f.running {
				state, pid = "active", f.pid
			} else if f.pending {
				state = "activating"
			} else if f.exit != 0 {
				state = "failed"
			}
			if f.exit != 0 {
				result = "exit-code"
			}
			if exists(login.path) {
				enabled = "enabled"
			}
			if f.foreign {
				drop = "/unrelated/override.conf"
			}
			return fmt.Appendf(nil, "LoadState=loaded\nFragmentPath=%s\nDropInPaths=%s\nActiveState=%s\nMainPID=%d\nResult=%s\nExecMainStatus=%d\nUnitFileState=%s\nNeedDaemonReload=no\n", private.path, drop, state, pid, result, f.exit, enabled), nil
		case "daemon-reload":
			if len(args) != 2 {
				t.Fatal(args)
			}
			if f.badReload {
				return nil, errors.New("reload failed")
			}
			f.loaded = exists(private.path)
			if f.loaded {
				body := readFile(t, private.path)
				for line := range strings.SplitSeq(body, "\n") {
					if v, ok := strings.CutPrefix(line, "Restart="); ok {
						f.policy = v
					}
				}
			}
		case "start", "restart":
			if !f.loaded || f.foreign || len(args) != 3 {
				t.Fatal(args)
			}
			f.start()
		case "stop":
			if len(args) != 3 {
				t.Fatal(args)
			}
			f.running, f.pending = false, false
			f.exit = 0
		case "reset-failed":
			if len(args) != 3 || f.running || f.pending || f.exit == 0 {
				t.Fatal(args)
			}
			f.exit = 0
		default:
			t.Fatal(args)
		}
		f.changes = append(f.changes, args[1])
	} else if f.adapter.system == "linux" && cmd == "/usr/bin/journalctl" {
		if !slices.Equal(args, []string{"--user", "--unit=" + f.label + ".service", "--no-pager", "--quiet", "--output=cat", "--lines=2"}) {
			t.Fatal(args)
		}
		return []byte("earlier\nfailed\nrecovered\n"), nil
	} else {
		t.Fatalf("unexpected external command %s %q", cmd, args)
	}
	if f.lostReply {
		return nil, errors.New("reply lost")
	}
	return nil, nil
}

func (f *fixture) request(op string) service.Request {
	q := service.Request{Spec: service.Spec{Name: f.spec.Name}}
	switch op {
	case "add":
		q.Spec = f.spec
	case "import":
		q.Label = f.label
	}
	return q
}

func (f *fixture) preview(op string) service.Change {
	f.t.Helper()
	before := len(f.changes)
	c, err := f.m.Change(f.t.Context(), op, f.request(op), false, "")
	if err != nil || c.Applied || before != len(f.changes) {
		f.t.Fatalf("%s preview: %+v %v", op, c, err)
	}
	return c
}

func (f *fixture) apply(op string) service.Change {
	f.t.Helper()
	c := f.preview(op)
	if c.State != "changes" || len(c.PlanID) != 64 {
		f.t.Fatalf("cannot %s: %+v", op, c)
	}
	out, e := f.m.Change(f.t.Context(), op, f.request(op), true, c.PlanID)
	if e != nil || !out.Applied || out.State != "ok" {
		f.t.Fatalf("%s: %+v %v", op, out, e)
	}
	return out
}

func (f *fixture) check(enabled, running bool) service.Row {
	f.t.Helper()
	report, e := f.m.List(f.t.Context(), f.spec.Name)
	if e != nil || len(report.Services) != 1 {
		f.t.Fatal(report, e)
	}
	row := report.Services[0]
	if row.Enabled != enabled || row.Running != running || row.State == "unknown" {
		f.t.Fatalf("expected login=%t and running=%t: %+v", enabled, running, row)
	}
	return row
}

func TestSupervisedLifecycle(t *testing.T) {
	for _, system := range []string{"darwin", "linux"} {
		t.Run(system, func(t *testing.T) {
			f := sandbox(t, system)
			private, login := f.files()
			f.apply("add")
			f.check(false, false)
			if exists(private.path) || exists(login.path) || len(f.changes) != 0 {
				t.Fatal("add changed native state")
			}
			f.apply("enable")
			row := f.check(true, false)
			if !exists(login.path) || f.preview("enable").Action != "noop" {
				t.Fatal(row)
			}
			if system == "linux" {
				link, e := os.Readlink(login.path)
				if e != nil || link != "../"+filepath.Base(private.path) {
					t.Fatal(link, e)
				}
				body := readFile(t, private.path)
				for _, value := range []string{"Type=exec\n", "Restart=on-failure\n", "WantedBy=default.target\n", "WorkingDirectory=" + strings.ReplaceAll(f.spec.Cwd, "%", "%%") + "\n"} {
					if !strings.Contains(body, value) {
						t.Fatal(value, body)
					}
				}
				var want []string
				for i, arg := range f.spec.Argv {
					if i == 0 {
						arg = ":" + arg
					}
					want = append(want, strconv.Quote(strings.ReplaceAll(arg, "%", "%%")))
				}
				if !strings.Contains(body, "ExecStart="+strings.Join(want, " ")+"\n") {
					t.Fatal(body)
				}
			} else {
				body := readFile(t, login.path)
				if !strings.Contains(body, "<key>SuccessfulExit</key><false/>") || strings.Contains(body, "StartInterval") {
					t.Fatal(body)
				}
			}
			f.apply("start")
			first := f.check(true, true).PID
			if f.policy != "on-failure" || f.preview("start").Action != "noop" {
				t.Fatal(f.policy)
			}
			f.crash(42)
			row = f.check(true, false)
			if row.State != "starting" || row.LastExit == nil || *row.LastExit != 42 || row.Reason == "" {
				t.Fatal(row)
			}
			f.tick()
			if f.check(true, true).PID <= first {
				t.Fatal("not restarted")
			}
			f.crash(0)
			f.tick()
			f.check(true, false)
			f.apply("start")
			before := f.pid
			f.apply("disable")
			if f.check(false, true).PID != before || exists(login.path) {
				t.Fatal("disable stopped or restarted process")
			}
			f.apply("enable")
			if f.check(true, true).PID != before {
				t.Fatal("enable restarted process")
			}
			f.apply("restart")
			if f.check(true, true).PID <= before {
				t.Fatal("restart did not replace process")
			}
			if c := f.preview("remove"); c.Reason != "stop_first" || c.PlanID != "" {
				t.Fatal(c)
			}
			f.crash(1)
			f.apply("stop")
			f.tick()
			f.check(true, false)
			if f.preview("stop").Action != "noop" {
				t.Fatal("duplicate stop")
			}
			f.login()
			f.check(true, true)
			f.apply("stop")
			f.apply("disable")
			f.login()
			f.check(false, false)
			f.apply("start")
			row = f.check(false, true)
			if system == "darwin" {
				writeFile(t, row.LogPaths[0], "earlier\nfailed\nrecovered\n", 0600)
			}
			logs, e := f.m.Logs(t.Context(), f.spec.Name, 2)
			if e != nil || len(logs.Logs) != 1 || logs.Logs[0].Text != "failed\nrecovered\n" {
				t.Fatal(logs, e)
			}
			f.apply("stop")
			f.apply("remove")
			if exists(private.path) || exists(login.path) {
				t.Fatal("registration still present")
			}
			if _, e := f.m.List(t.Context(), f.spec.Name); !errors.Is(e, service.ErrMissing) {
				t.Fatal(e)
			}
		})
	}
}
