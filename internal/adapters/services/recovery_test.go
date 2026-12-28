package services

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/service"
)

func TestInterruptedControlPreservesOwnership(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		t.Run(platform, func(t *testing.T) {
			f := sandbox(t, platform)
			f.spec.Restart = "always"
			f.apply("add")
			f.apply("enable")
			plan := f.preview("start")
			apply := func() error {
				_, e := f.m.Change(t.Context(), "start", f.request("start"), true, plan.PlanID)
				return e
			}
			f.lostReply = true
			if e := apply(); !errors.Is(e, service.ErrOS) {
				t.Fatal(e)
			}
			f.lostReply = false
			n := len(f.changes)
			f.check(true, true)
			if e := apply(); !errors.Is(e, service.ErrChanged) || len(f.changes) != n || f.preview("start").Action != "noop" {
				t.Fatal(e)
			}
			f.crash(0)
			f.tick()
			f.check(true, true)
			f.offline = true
			row, e := f.m.List(t.Context(), f.spec.Name)
			if e != nil || row.Services[0].State != "unknown" || row.Services[0].Reason != "manager_unavailable" {
				t.Fatal(row, e)
			}
			if _, e = f.m.Change(t.Context(), "stop", f.request("stop"), false, ""); !errors.Is(e, service.ErrOS) || strings.Contains(e.Error(), "sensitive") {
				t.Fatal(e)
			}
			f.offline = false
			stop := f.preview("stop")
			f.pid++
			if _, e = f.m.Change(t.Context(), "stop", f.request("stop"), true, stop.PlanID); !errors.Is(e, service.ErrChanged) || !f.running {
				t.Fatal(e)
			}
			f.foreign = true
			for _, op := range []string{"start", "restart", "stop", "disable", "remove"} {
				if c := f.preview(op); c.State != "blocked" || c.Reason != "registration_conflict" || c.PlanID != "" {
					t.Fatal(op, c)
				}
			}
			f.foreign = false
			if len(f.changes) != n {
				t.Fatal("extra manager command", f.changes)
			}
			if err := os.Remove(f.spec.Argv[0]); err != nil {
				t.Fatal(err)
			}
			if c := f.preview("restart"); c.Reason != "check_executable_and_cwd" {
				t.Fatal(c)
			}
			f.apply("stop")
			rowAfter := f.check(true, false)
			saved := readFile(t, rowAfter.File)
			c := f.preview("remove")
			writeFile(t, rowAfter.File, "user edit", 0600)
			if _, e = f.m.Change(t.Context(), "remove", f.request("remove"), true, c.PlanID); !errors.Is(e, service.ErrChanged) || readFile(t, rowAfter.File) != "user edit" {
				t.Fatal(e)
			}
			writeFile(t, rowAfter.File, saved, 0600)
			f.apply("remove")
		})
	}
}

func TestSystemdInterruptedRegistrationAndRemoval(t *testing.T) {
	f := sandbox(t, "linux")
	f.apply("add")
	fail := func(op string) {
		t.Helper()
		c := f.preview(op)
		f.badReload = true
		_, err := f.m.Change(t.Context(), op, f.request(op), true, c.PlanID)
		f.badReload = false
		if !errors.Is(err, service.ErrOS) {
			t.Fatal(err)
		}
		if reg, e := f.m.Store.Read(); e != nil || len(reg.Records) != 1 {
			t.Fatal(reg, e)
		}
	}
	fail("enable")
	if !f.check(false, false).Reload {
		t.Fatal("lost pending reload")
	}
	f.apply("enable")
	f.check(true, false)
	fail("remove")
	f.apply("remove")
	if f.running || f.loaded {
		t.Fatal("incomplete removal")
	}
}

func TestConflictingFilesAndPermissions(t *testing.T) {
	for _, system := range []string{"darwin", "linux"} {
		t.Run(system, func(t *testing.T) {
			f := sandbox(t, system)
			f.apply("add")
			private, login := f.files()
			writeFile(t, login.path, "foreign registration", 0600)
			for _, op := range []string{"enable", "start", "remove"} {
				if c := f.preview(op); c.Reason != "registration_conflict" || c.PlanID != "" {
					t.Fatal(c)
				}
			}
			if readFile(t, login.path) != "foreign registration" || len(f.changes) != 0 {
				t.Fatal("changed foreign file")
			}
			if e := os.Remove(login.path); e != nil {
				t.Fatal(e)
			}
			if e := os.Symlink(private.path, login.path); e != nil {
				t.Fatal(e)
			}
			if c := f.preview("remove"); c.Reason != "registration_conflict" {
				t.Fatal(c)
			}
			if e := os.Remove(login.path); e != nil {
				t.Fatal(e)
			}
			if system == "darwin" {
				f.disabled = true
				for _, op := range []string{"enable", "start", "restart"} {
					if c := f.preview(op); c.Reason != "os_disabled" {
						t.Fatal(c)
					}
				}
				f.disabled = false
			}
			f.apply("enable")
			f.apply("remove")
		})
	}
}

func TestSystemdRemoveOnlyMatchingUnit(t *testing.T) {
	f := sandbox(t, "linux")
	f.apply("add")
	f.apply("remove")
	if len(f.changes) != 0 {
		t.Fatal("manager changed for a saved-only command", f.changes)
	}
	f.apply("add")
	f.apply("start")
	f.crash(78)
	f.pending = false // manager exhausted restart attempts
	if row := f.check(false, false); row.State != "failed" || row.Reason != "exit-code" {
		t.Fatal(row)
	}
	f.changes = nil
	f.apply("remove")
	if got := strings.Join(f.changes, ","); got != "reset-failed,daemon-reload" {
		t.Fatal(got)
	}
}
