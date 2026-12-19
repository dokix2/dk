package environment

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/schedule"
)

type removalNative struct{ report schedule.Snapshot }

func (n removalNative) Inspect(ctx context.Context, live bool) (schedule.Snapshot, error) {
	if !live {
		return schedule.Snapshot{}, errors.New("expected live check")
	}
	return n.report, ctx.Err()
}

func stagedSelf(t *testing.T) (config.Paths, string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := config.Paths{Home: home, Config: filepath.Join(home, ".config/dk"), Data: filepath.Join(home, ".local/share/dk"), State: filepath.Join(home, ".local/state/dk"), Cache: filepath.Join(home, ".cache/dk")}
	source, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(source)
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(home, ".local/bin/dk")
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, b, 0755); e != nil {
		t.Fatal(e)
	}
	return p, path
}

func TestScheduleUninstallSelf(t *testing.T) {
	p, exe := stagedSelf(t)
	ctx := t.Context()
	osView := removalNative{}
	user := filepath.Join(p.Config, "keep")
	if err := config.Write(user, []byte("preserve")); err != nil {
		t.Fatal(err)
	}
	run := func(q CoreRequest) (SelfRemoval, error) { return uninstallSelf(ctx, p, osView, q, exe) }
	if _, e := UninstallSelf(ctx, p, osView, CoreRequest{}); !errors.Is(e, schedule.ErrHost) {
		t.Fatal("refused non-installed host", e)
	}
	if _, e := run(CoreRequest{Yes: true}); !errors.Is(e, schedule.ErrInvalid) {
		t.Fatal(e)
	}
	plan, e := run(CoreRequest{})
	if e != nil || plan.State != "changes" || len(plan.PlanID) != 64 {
		t.Fatal(plan, e)
	}
	approve := CoreRequest{Yes: true, PlanID: plan.PlanID}
	for _, native := range []schedule.Snapshot{
		{Issues: []string{"os_query_failed"}},
		{Registrations: []schedule.Registration{{Label: "org.example.dk.notes", State: "running"}}},
		{Registrations: []schedule.Registration{{Label: "dk.schedule.notes.export", Ref: "notes.export", Issues: []string{"file_not_observed"}}}},
	} {
		osView.report = native
		if got, e := run(CoreRequest{}); e != nil || got.State != "blocked" || got.PlanID != "" {
			t.Fatal(got, e)
		}
		if _, e := run(approve); !errors.Is(e, ErrPlanChanged) {
			t.Fatal(e)
		}
	}
	osView.report = schedule.Snapshot{}
	f, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(exe+".new", f, 0755); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(exe+".new", exe); err != nil {
		t.Fatal(err)
	}
	if _, e = run(approve); !errors.Is(e, ErrPlanChanged) {
		t.Fatal(e)
	}
	plan, e = run(CoreRequest{})
	if e != nil {
		t.Fatal(e)
	}
	approve.PlanID = plan.PlanID
	saved := schedule.Record{ID: "notes.export", Revision: strings.Repeat("c", 64), Phase: schedule.Saved, When: schedule.Cadence{Every: "1h"}}
	receipt := ScheduleStore{p}
	r := saved
	r.Phase = schedule.Activating
	r.Grant = &schedule.Grant{
		Job:  schedule.Job{ID: r.ID, Plugin: "notes", Version: "1.0.0", Action: "save"},
		Host: schedule.Identity{Path: exe, Digest: strings.Repeat("d", 64)}, Generation: strings.Repeat("a", 64), Scope: strings.Repeat("b", 64), Since: 1, When: r.When,
		Artifacts: []schedule.Artifact{{Path: "/example", SHA256: strings.Repeat("f", 64)}},
	}
	if e = receipt.Write(r); e != nil {
		t.Fatal(e)
	}
	if got, e := run(CoreRequest{}); e != nil || len(got.Schedules) != 1 || got.Schedules[0] != r.ID {
		t.Fatal(got, e)
	}
	if _, e = run(approve); !errors.Is(e, ErrPlanChanged) {
		t.Fatal(e)
	}
	if e = receipt.Write(saved); e != nil {
		t.Fatal(e)
	}
	plan, e = run(CoreRequest{})
	if e != nil {
		t.Fatal(e)
	}
	approve.PlanID = plan.PlanID
	got, e := run(approve)
	if e != nil || !got.Applied || got.State != "ok" {
		t.Fatal(got, e)
	}
	if _, e = os.Lstat(exe); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(user); e != nil || string(b) != "preserve" {
		t.Fatal("user file changed", e)
	}
	if _, e = receipt.Read(r.ID); e != nil {
		t.Fatal("settings removed", e)
	}
}

func TestScheduleCorruptionAndLocking(t *testing.T) {
	p, _ := stagedSelf(t)
	store := ScheduleStore{p}
	const id = "notes.export"
	if e := store.Write(schedule.Record{ID: id, Revision: strings.Repeat("a", 64), Phase: schedule.Saved, When: schedule.Cadence{Every: "1h"}}); e != nil {
		t.Fatal(e)
	}
	release, e := store.Lock(id, false)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.Lock(id, true); !errors.Is(e, schedule.ErrRunning) {
		t.Fatal(e)
	}
	// Another operation must not block unrelated jobs while the command runs.
	unlock, e := store.Lock("notes.check", true)
	if e != nil {
		t.Fatal(e)
	}
	unlock()
	release()
	raw, e := os.ReadFile(store.path(id))
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(store.path(id), []byte(strings.Replace(string(raw), "1h", "2h", 1)), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = store.Read(id); !errors.Is(e, schedule.ErrState) {
		t.Fatal(e)
	}
	if _, e = store.All(); !errors.Is(e, schedule.ErrState) {
		t.Fatal(e)
	}
	if e = os.Rename(store.path(id), store.path(id)+".bak"); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(store.path(id)+".bak", store.path(id)); e != nil {
		t.Fatal(e)
	}
	if _, e = store.Read(id); !errors.Is(e, schedule.ErrState) {
		t.Fatal(e)
	}
	if _, e = store.Read("../bad"); !errors.Is(e, schedule.ErrInvalid) {
		t.Fatal(e)
	}
}
