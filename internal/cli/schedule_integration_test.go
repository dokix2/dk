package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dokix2/dk/internal/app"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/marketplace"
	"github.com/dokix2/dk/internal/pluginspec"
	"github.com/dokix2/dk/internal/rpcapi"
	"github.com/dokix2/dk/internal/schedule"
	wire "github.com/dokix2/dk/protocol/commandv1"
	"github.com/dokix2/dk/testdata/scheduletest"
)

type countedCommands struct {
	environment.CommandRunner
	calls int
}

func (c *countedCommands) Run(ctx context.Context, exe string, env []string, input []byte) ([]byte, int, error) {
	c.calls++
	return c.CommandRunner.Run(ctx, exe, env, input)
}

func TestScheduleThroughInstalledCommand(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "notes")
	if b, e := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", bin, "./testdata/command").CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	code, e := os.ReadFile(bin)
	if e != nil {
		t.Fatal(e)
	}
	s := newSandbox(t)
	dir := filepath.Join(s.home, "catalog")
	publish := func(v string) {
		p := sample("notes", v, "notes")
		a := p.Platforms[environment.Platform]
		a.SHA256 = marketplace.Digest(code)
		p.Platforms[environment.Platform] = a
		p.Schema = 4
		p.RequiresPlugins = []pluginspec.Requirement{}
		p.Capabilities = &features.Capabilities{Commands: &wire.Declaration{
			Version: 1, Actions: map[string]string{"save": "review", "status": "read"},
			ScheduledJobs: map[string]wire.ScheduledJob{
				"export": {Title: "Export notes", Action: "save", Input: json.RawMessage(`{"value":"scheduled"}`), Every: "1h"},
				"check":  {Title: "Read notes", Action: "status", Every: "2h"},
			},
		}}
		s.write(filepath.Join(dir, "notes"), string(code))
		s.write(filepath.Join(dir, "marketplace.json"), s.json(marketplace.Index{Schema: 4, Name: "Test", Plugins: []marketplace.Plugin{p}}))
	}
	publish("1.0.0")
	s.run("marketplace", "add", "local", dir, "--yes")
	s.run("plugin", "install", "local/notes", "--yes")
	q := params{"name": "notes.export", "every": "2h"}
	id := s.parity("schedule.edit", q, "schedule", "edit", "notes.export", "--every", "120m")
	if len(id) != 64 {
		t.Fatal(id)
	}
	// Editing an inactive job never asks for a scheduler or an installed host.
	s.absent(filepath.Join(s.home, ".local/share/dk/schedules"))
	s.run("schedule", "edit", "notes.export", "--every", "2h", "--yes", "--plan-id", id)
	s.parity("schedule.show", params{"name": "notes.export"}, "schedule", "show", "notes.export")
	if got := s.run("schedule", "show", "notes.export"); !strings.Contains(got, "saved · every 2h") {
		t.Fatal(got)
	}
	s.reject("plan changed", "schedule", "edit", "notes.export", "--every", "2h", "--yes", "--plan-id", id)
	paths, err := config.PathsForUser()
	if err != nil {
		t.Fatal(err)
	}
	rt := app.Headless(paths, "test")
	counter := &countedCommands{CommandRunner: rt.Commands.Runner}
	rt.Commands.Runner = counter
	backend := scheduletest.Attach(&rt, nil)
	now := time.Unix(1_700_000_000, 0)
	rt.Schedules.Now = func() time.Time { return now }
	api := rpcapi.New(rt)
	name := "notes.export"
	plan := func(op string) schedule.Change {
		t.Helper()
		var out bytes.Buffer
		if e := scheduleCommand(t.Context(), rt.Schedules, []string{op, name, "--json"}, &out); e != nil {
			t.Fatal(e, out.String())
		}
		var cli schedule.Change
		if e := json.Unmarshal(out.Bytes(), &cli); e != nil {
			t.Fatal(e)
		}
		rpc, err := api.Call(t.Context(), "schedule."+op, json.RawMessage(s.json(params{"name": name})))
		if err != nil || !reflect.DeepEqual(cli, rpc) {
			t.Fatal(cli, rpc, err)
		}
		return cli
	}
	apply := func(op string) {
		t.Helper()
		preview := plan(op)
		raw := s.json(params{"name": name, "approved": true, "plan_id": preview.PlanID})
		got, err := api.Call(t.Context(), "schedule."+op, []byte(raw))
		if err != nil || !got.(schedule.Change).Applied {
			t.Fatal(got, err)
		}
	}
	path := filepath.Join(s.home, "value")
	before := plan("enable")
	if !strings.Contains(string(before.Review), "before") || !strings.Contains(string(before.Input), "scheduled") || before.When.Every != "2h" {
		t.Fatal(before)
	}
	s.absent(path)
	s.write(path, "changed")
	if _, err := api.Call(t.Context(), "schedule.enable", []byte(s.json(params{"name": name, "approved": true, "plan_id": before.PlanID}))); err == nil || err.Kind != "plan_changed" {
		t.Fatal(err)
	}
	apply("enable")
	if plan("enable").Action != "noop" {
		t.Fatal("duplicate registration")
	}
	generation := backend.Grant.Generation
	receipt := filepath.Join(paths.Data, "schedules", "notes.export.json")
	if f, err := os.Stat(receipt); err != nil || f.Mode().Perm() != 0600 {
		t.Fatal(f, err)
	}
	if text := s.read(receipt); strings.Contains(text, "scheduled") || strings.Contains(text, "changed") {
		t.Fatalf("stored raw plan or input: %s", text)
	}
	s.parity("plugin.why", params{"name": "notes"}, "plugin", "why", "notes")
	if usage := s.run("plugin", "why", "notes"); !strings.Contains(usage, "schedule:notes.export") {
		t.Fatal(usage)
	}
	s.reject("dependency_in_use", "plugin", "remove", "notes", "--json")
	publish("2.0.0")
	s.run("marketplace", "update", "local", "--yes")
	s.reject("dependency_version_conflict", "plugin", "update", "local/notes", "--json")
	tick := func() error {
		return scheduleCommand(t.Context(), rt.Schedules, []string{"dispatch", name, "--registration", generation}, &bytes.Buffer{})
	}
	now = now.Add(2 * time.Hour)
	if e := tick(); e != nil || s.read(path) != "scheduled" {
		t.Fatal(e)
	}
	if e := tick(); e != nil {
		t.Fatal("duplicate", e)
	}
	now = now.Add(2 * time.Hour)
	if e := tick(); !errors.Is(e, schedule.ErrDenied) {
		t.Fatal("a changed review scope was reused", e)
	}
	record, e := rt.Schedules.Store.Read(name)
	if e != nil || record.Last == nil || record.Last.Code != "scope_changed" {
		t.Fatal(record, e)
	}
	apply("enable")
	generation = backend.Grant.Generation
	// Simulate the shared pin used by a manual foreground invocation.
	status, e := environment.Registry(paths).Inspect("notes")
	if e != nil {
		t.Fatal(e)
	}
	fd, e := os.Open(status.Path)
	if e != nil {
		t.Fatal(e)
	}
	defer fd.Close()
	if e = syscall.Flock(int(fd.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); e != nil {
		t.Fatal(e)
	}
	now = now.Add(2 * time.Hour)
	if e = tick(); e != nil {
		t.Fatal(e)
	}
	if e = syscall.Flock(int(fd.Fd()), syscall.LOCK_UN); e != nil {
		t.Fatal(e)
	}
	record, e = rt.Schedules.Store.Read(name)
	if e != nil || record.Last.Code != "busy_skipped" {
		t.Fatal(record, e)
	}
	// A command that wrote successfully but failed to acknowledge must be held.
	s.write(filepath.Join(s.home, "fault"), "lost")
	now = now.Add(2 * time.Hour)
	if e = tick(); !errors.Is(e, schedule.ErrDenied) {
		t.Fatal(e)
	}
	record, e = rt.Schedules.Store.Read(name)
	if e != nil || record.Last.State != "unknown" || record.Last.Code != "command_outcome_unknown" {
		t.Fatal(record, e)
	}
	now = now.Add(2 * time.Hour)
	if e = tick(); !errors.Is(e, schedule.ErrDenied) {
		t.Fatal(e)
	}
	apply("disable")
	if e = tick(); !errors.Is(e, schedule.ErrDenied) {
		t.Fatal(e)
	}
	// A read action is still repeatable work. In particular, neither an
	// approval preview nor registration may perform that read.
	name = "notes.check"
	start := counter.calls
	if p := plan("enable"); p.Mode != wire.Read || len(p.Review) != 0 {
		t.Fatal(p)
	}
	apply("enable")
	if counter.calls != start {
		t.Fatal("read started during registration")
	}
	generation = backend.Grant.Generation
	now = now.Add(2 * time.Hour)
	if err := tick(); err != nil {
		t.Fatal(err)
	}
	if err := tick(); err != nil {
		t.Fatal(err)
	}
	if counter.calls != start+1 {
		t.Fatal("expected one call per slot", counter.calls-start)
	}
	apply("disable")
	if got := s.run("plugin", "remove", "notes", "--json"); !strings.Contains(got, `"action":"remove"`) {
		t.Fatal(got)
	}
	if got := s.run("plugin", "update", "local/notes", "--json"); !strings.Contains(got, "2.0.0") {
		t.Fatal(got)
	}
}
