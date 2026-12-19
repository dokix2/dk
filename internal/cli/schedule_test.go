package cli

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestScheduleQueriesAndMissingExecutable(t *testing.T) {
	s := newSandbox(t)
	s.parity("schedule.list", params{}, "schedule", "list")
	if out := s.run("schedule", "list"); !strings.Contains(out, "No DK schedules") {
		t.Fatal(out)
	}
	s.reject("no matching scheduled job", "schedule", "show", "notes.missing")
	s.reject("provide a job ID", "schedule", "show", "../test")
	for _, cmd := range [][]string{{"enable", "notes.export", "--yes"}, {"disable", "notes.export", "--live"}, {"edit"}, {"dispatch", "notes.export"}, {"show"}, {"list", "--yes"}, {"list", "extra"}} {
		s.reject("schedule list", append([]string{"schedule"}, cmd...)...)
	}
	for _, q := range []struct {
		name  string
		input params
		code  int
	}{
		{"schedule.show", params{"name": "notes.missing"}, -32013},
		{"schedule.show", params{}, -32602},
		{"schedule.show", params{"name": "../test"}, -32602},
		{"schedule.list", params{"live": "yes"}, -32602},
		{"schedule.list", params{"approved": true}, -32602},
		{"schedule.dispatch", params{"name": "notes.export"}, -32601},
		{"schedule.enable", params{"name": "notes.export"}, -32013},
		{"schedule.disable", params{"name": "notes.export", "every": "2h"}, -32602},
		{"schedule.edit", params{"name": "notes.export", "every": "5s"}, -32602},
	} {
		if r := s.request(q.name, q.input); r.Error == nil || r.Error.Code != q.code {
			t.Fatal(q, r)
		}
	}
	const label = "dk.schedule.notes.export"
	exe := filepath.Join(s.home, "missing", "dk")
	var f string
	if runtime.GOOS == "darwin" {
		f = filepath.Join(s.home, "Library", "LaunchAgents", label+".plist")
		s.write(f, `<plist><dict><key>Label</key><string>`+label+`</string><key>ProgramArguments</key><array><string>`+exe+`</string><string>schedule</string><string>dispatch</string><string>notes.export</string></array><key>EnvironmentVariables</key><dict><key>TOKEN</key><string>private-value</string></dict></dict></plist>`)
	} else {
		stem := filepath.Join(s.home, ".config", "systemd", "user", label)
		f = stem + ".timer"
		s.write(f, "[Timer]\nOnUnitActiveSec=3600\n")
		s.write(stem+".service", "[Service]\nEnvironment=TOKEN=private-value\nExecStart=\""+exe+"\" schedule dispatch notes.export\n")
	}
	before := s.read(f)
	for _, id := range []string{label, filepath.Base(f), f, "notes.export"} {
		s.parity("schedule.show", params{"name": id}, "schedule", "show", id)
		got := s.run("schedule", "show", id)
		if !strings.Contains(got, "executable_missing") || !strings.Contains(got, "Executable") || !strings.Contains(got, exe) || !strings.Contains(got, f) || strings.Contains(got, "private-value") {
			t.Fatal(got)
		}
	}
	if raw := string(s.rpc("schedule.list", params{})); strings.Contains(raw, "private-value") || !strings.Contains(raw, "executable_missing") {
		t.Fatal(raw)
	}
	if s.read(f) != before {
		t.Fatal("lookup changed registration")
	}
}
