package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/schedule"
)

func fixture(t *testing.T, platform string) (Observer, string, string) {
	t.Helper()
	home := t.TempDir()
	o := New(config.Paths{Home: home, Config: filepath.Join(home, ".config", "dk")})
	o.osName = platform
	o.query = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("unexpected OS call")
		return nil, nil
	}
	dir := filepath.Join(home, "Library", "LaunchAgents")
	if platform == "linux" {
		dir = filepath.Join(home, ".config", "systemd", "user")
	}
	exe := filepath.Join(home, "Test bin", "dk")
	write(t, exe, "#!/bin/sh\nexit 1\n")
	if err := os.Chmod(exe, 0700); err != nil {
		t.Fatal(err)
	}
	return o, dir, exe
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
}

func plist(label string, args ...string) string {
	return `<?xml version="1.0"?><plist version="1.0"><dict>
<key>Label</key><string>` + label + `</string><key>ProgramArguments</key>
<array><string>` + strings.Join(args, "</string><string>") + `</string></array>
<key>EnvironmentVariables</key><dict><key>Program</key><string>secret-env</string></dict>
<key>StartInterval</key><integer>3600</integer><key>RunAtLoad</key><false/>
</dict></plist>`
}

func inspect(t *testing.T, o Observer, live bool, count int) map[string]schedule.Registration {
	t.Helper()
	got, e := o.Inspect(t.Context(), live)
	if e != nil || len(got.Registrations) != count || len(got.Issues) > 0 {
		t.Fatal(got, e)
	}
	b, e := json.Marshal(got)
	if e != nil || strings.Contains(string(b), "secret-") {
		t.Fatal(string(b), e)
	}
	out := map[string]schedule.Registration{}
	for _, reg := range got.Registrations {
		out[reg.Label] = reg
	}
	return out
}

func TestLaunchdRegistrationSurvivesMissingBinary(t *testing.T) {
	o, dir, exe := fixture(t, "darwin")
	inspect(t, o, false, 0)
	const label = "dk.schedule.notes.export"
	const direct = "org.example.dk.notes"
	path := filepath.Join(dir, label+".plist")
	original := plist(label, exe, "schedule", "dispatch", "notes.export")
	write(t, path, original)
	write(t, filepath.Join(dir, direct+".plist"), plist(direct, exe, "notes", "save", "--scheduled", "--auth", "secret-flag"))
	write(t, filepath.Join(dir, "org.unrelated.plist"), "unrelated")
	write(t, filepath.Join(dir, "org.example.dk.other.plist"), plist("org.example.dk.other", "/bin/echo", "secret-flag"))
	regs := inspect(t, o, false, 2)
	r := regs[label]
	if r.State != "file_present" || r.Executable != exe || r.File != path || r.Ref != "notes.export" || len(r.Issues) > 0 {
		t.Fatal(r)
	}
	old := regs[direct]
	if old.Ref != "" || old.Plugin != "notes" || old.Action != "save" || len(old.Issues) > 0 {
		t.Fatal(old)
	}
	if e := os.Remove(exe); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		regs = inspect(t, o, false, 2)
		if !slices.Equal(regs[label].Issues, []string{"executable_missing"}) || !slices.Equal(regs[direct].Issues, []string{"executable_missing"}) {
			t.Fatal(regs)
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != original {
		t.Fatal("changed registration", err)
	}
	write(t, exe, "unexecutable")
	if r = inspect(t, o, false, 2)[label]; !slices.Contains(r.Issues, "not_executable") {
		t.Fatal(r)
	}
}

func TestLaunchdBadFilesAndMismatchedCommands(t *testing.T) {
	o, dir, exe := fixture(t, "darwin")
	const prefix = "dk.schedule.notes."
	put := func(name, content string) { write(t, filepath.Join(dir, prefix+name+".plist"), content) }
	put("malformed", "secret-error")
	put("oversized", strings.Repeat("a", 256<<10+1))
	put("other", plist(prefix+"other", "/bin/echo", "secret-argv"))
	put("wrong", plist(prefix+"wrong", exe, "schedule", "dispatch", "notes.export", "secret-arg"))
	put("mismatch", plist(prefix+"mismatch", exe, "schedule", "dispatch", "notes.export"))
	put("file", plist(prefix+"changed", exe, "schedule", "dispatch", "notes.changed"))
	put("duplicate", strings.Replace(plist(prefix+"duplicate", exe), "<key>Label", "<key>Label</key><string>ignore</string><key>Label", 1))
	if e := os.Symlink(filepath.Join(dir, prefix+"wrong.plist"), filepath.Join(dir, prefix+"link.plist")); e != nil {
		t.Fatal(e)
	}
	want := map[string]string{"malformed": "plist_invalid", "oversized": "plist_unreadable", "link": "plist_unreadable", "other": "unexpected_executable", "wrong": "command_mismatch", "mismatch": "label_mismatch", "changed": "filename_mismatch", "duplicate": "plist_invalid"}
	regs := inspect(t, o, false, len(want))
	for k, issue := range want {
		if r := regs[prefix+k]; !slices.Contains(r.Issues, issue) {
			t.Fatal(k, r)
		}
	}
}

func TestLaunchdSessionIsOptional(t *testing.T) {
	o, dir, exe := fixture(t, "darwin")
	const prefix = "dk.schedule.notes."
	for _, id := range []string{"run", "ready", "offline"} {
		write(t, filepath.Join(dir, prefix+id+".plist"), plist(prefix+id, exe, "schedule", "dispatch", "notes."+id))
	}
	calls := 0
	o.query = func(ctx context.Context, cmd string, args ...string) ([]byte, error) {
		calls++
		if cmd != "/bin/launchctl" || !slices.Equal(args, []string{"list"}) {
			t.Fatal(cmd, args)
		}
		return []byte("PID\tStatus\tLabel\n432\t0\t" + prefix + "run\n-\t0\t" + prefix + "ready\n-\t0\t" + prefix + "orphan\n45\t0\tme.unrelated\n"), nil
	}
	inspect(t, o, false, 3)
	regs := inspect(t, o, true, 4)
	if calls != 1 || regs[prefix+"run"].State != "running" || regs[prefix+"ready"].State != "loaded" || regs[prefix+"offline"].State != "not_observed" || !slices.Contains(regs[prefix+"orphan"].Issues, "file_not_observed") {
		t.Fatal(calls, regs)
	}
}

func TestSystemd(t *testing.T) {
	o, dir, exe := fixture(t, "linux")
	const prefix = "dk.schedule.notes."
	for _, id := range []string{"run", "ready", "fail", "idle", "noservice", "notimer", "other"} {
		name := prefix + id
		unit := name + ".service"
		if id == "other" {
			unit = "secret-service"
		}
		if id != "notimer" {
			write(t, filepath.Join(dir, name+".timer"), "[Timer]\nOnUnitActiveSec=1h\nUnit="+unit+"\n")
		}
		if id != "noservice" {
			write(t, filepath.Join(dir, name+".service"), "[Service]\nType=oneshot\nEnvironment=secret-variable\nExecStart=\""+exe+"\" schedule dispatch notes."+id+"\n")
		}
	}
	write(t, filepath.Join(dir, "dk-legacy.timer"), "[Timer]\nOnUnitActiveSec=1h")
	write(t, filepath.Join(dir, "dk-legacy.service"), "[Service]\nExecStart=\""+exe+"\" notes run --scheduled --auth secret-value")
	if r := inspect(t, o, false, 8)["dk-legacy"]; r.Ref != "" || r.Action != "run" || len(r.Issues) > 0 {
		t.Fatal(r)
	}
	o.query = func(ctx context.Context, cmd string, args ...string) ([]byte, error) {
		if cmd != "/usr/bin/systemctl" || !slices.Equal(args, []string{"--user", "list-units", "--all", "--type=timer,service", "--plain", "--no-pager", "--no-legend", "--full"}) {
			t.Fatal(cmd, args)
		}
		return []byte(`dk.schedule.notes.run.service loaded activating start secret-stuff
dk.schedule.notes.run.timer loaded active waiting More
dk.schedule.notes.ready.timer loaded active waiting Scheduler
dk.schedule.notes.ready.service loaded inactive dead
dk.schedule.notes.fail.service loaded failed failed
dk.schedule.notes.fail.timer loaded active waiting
dk.schedule.notes.idle.timer loaded inactive dead
dk.schedule.notes.lost.timer loaded active waiting
other.timer loaded active waiting
`), nil
	}
	regs := inspect(t, o, true, 9)
	for id, status := range map[string]string{"run": "running", "ready": "loaded", "fail": "failed", "idle": "inactive"} {
		if r := regs[prefix+id]; r.State != status || r.Executable != exe || r.ServiceFile == "" || len(r.Issues) != 0 {
			t.Fatal(id, r)
		}
	}
	for id, issue := range map[string]string{"noservice": "service_missing", "notimer": "timer_missing", "other": "service_mismatch", "lost": "file_not_observed"} {
		if r := regs[prefix+id]; !slices.Contains(r.Issues, issue) {
			t.Fatal(id, r)
		}
	}
	if a := systemdArguments(`"/bin/%%/$$/dk" schedule dispatch notes.run`); !slices.Equal(a, []string{"/bin/%/$/dk", "schedule", "dispatch", "notes.run"}) {
		t.Fatal(a)
	}
	for _, start := range []string{`"/bin/dk"extra`, `"$BIN/dk" run`, `%h/bin/dk run`, `"unterminated`} {
		if a := systemdArguments(start); len(a) != 0 {
			t.Fatal(a)
		}
	}
}

func TestFailedObservationRemainsUnknown(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		o, dir, exe := fixture(t, platform)
		const name = "dk.schedule.notes.check"
		if platform == "darwin" {
			write(t, filepath.Join(dir, name+".plist"), plist(name, exe, "schedule", "dispatch", "notes.check"))
		} else {
			write(t, filepath.Join(dir, name+".timer"), "[Timer]\nOnUnitActiveSec=1h\n")
			write(t, filepath.Join(dir, name+".service"), "[Service]\nExecStart=\""+exe+"\" schedule dispatch notes.check")
		}
		for _, e := range []error{nil, errors.New("secret-caller")} {
			o.query = func(context.Context, string, ...string) ([]byte, error) { return []byte("secret-output"), e }
			s, err := o.Inspect(t.Context(), true)
			if err != nil || len(s.Registrations) != 1 || s.Registrations[0].State != "unknown" || !slices.Equal(s.Issues, []string{"os_query_failed"}) {
				t.Fatal(s, err)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := o.Inspect(ctx, false); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
}
