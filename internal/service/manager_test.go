package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type memoryStore struct {
	reg          Registry
	locked, fail bool
}

func (s *memoryStore) Lock() (func(), error) {
	if s.locked {
		return nil, errors.New("busy")
	}
	s.locked = true
	return func() { s.locked = false }, nil
}

func (s *memoryStore) Read() (Registry, error) {
	return Registry{Revision: s.reg.Revision, Records: slices.Clone(s.reg.Records)}, nil
}

func (s *memoryStore) Write(reg Registry) error {
	if !s.locked || s.fail || !reg.Valid() {
		return ErrState
	}
	s.reg = reg
	return nil
}

type delayedManager struct {
	Backend
	store                   *memoryStore
	mutations, observations int
}

func (d *delayedManager) Target() Target                               { return Target{Backend: "launchd"} }
func (d *delayedManager) CheckDuplicate(context.Context, Record) error { return nil }
func (d *delayedManager) Inspect(ctx context.Context, r Record) (Observation, error) {
	o := Observation{State: "running", Running: true, Loaded: true, PID: 501}
	if d.mutations != 0 {
		d.observations++
		if d.observations > 1 {
			o.PID = 502
		}
	}
	return o, ctx.Err()
}
func (d *delayedManager) Apply(_ context.Context, op string, _ Record, _ Observation) error {
	if !d.store.locked || op != "restart" {
		return ErrInvalid
	}
	d.mutations++
	return nil
}

func TestApprovalConsumedBeforeRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample")
	if e := os.WriteFile(path, []byte("stand-in"), 0700); e != nil {
		t.Fatal(e)
	}
	s := new(memoryStore)
	backend := &delayedManager{store: s}
	m := Manager{Store: s, Backend: backend}
	q := Request{Spec: Spec{Name: "reader", Cwd: dir, Argv: []string{path}}}
	preview := func(op string) Change {
		t.Helper()
		p, e := m.Change(t.Context(), op, q, false, "")
		if e != nil || p.PlanID == "" || p.Applied {
			t.Fatal(p, e)
		}
		return p
	}
	p := preview("add")
	if _, e := m.Change(t.Context(), "add", q, true, p.PlanID); e != nil {
		t.Fatal(e)
	}
	q = Request{Spec: Spec{Name: "reader"}}
	p = preview("restart")
	s.fail = true
	if _, e := m.Change(t.Context(), "restart", q, true, p.PlanID); !errors.Is(e, ErrState) || backend.mutations != 0 || s.locked {
		t.Fatal("control before durable approval", e)
	}
	s.fail = false
	out, e := m.Change(t.Context(), "restart", q, true, p.PlanID)
	if e != nil || !out.Applied || out.Before.PID != 501 || out.After.PID != 502 || backend.mutations != 1 || backend.observations != 2 {
		t.Fatal(out, e, backend)
	}
	if _, e := m.Change(t.Context(), "restart", q, true, p.PlanID); !errors.Is(e, ErrChanged) || backend.mutations != 1 {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := m.Change(ctx, "restart", q, true, p.PlanID); !errors.Is(e, context.Canceled) || backend.mutations != 1 || s.locked {
		t.Fatal(e)
	}
}

func TestServiceContract(t *testing.T) {
	base := Spec{Name: "server", Argv: []string{"/opt/example/program", "--debug", ""}, Cwd: "/work", Restart: "always"}
	if !base.Valid() {
		t.Fatal(base)
	}
	for _, alter := range []func(*Spec){
		func(s *Spec) { s.Name = "../x" },
		func(s *Spec) { s.Name = strings.Repeat("x", 64) },
		func(s *Spec) { s.Cwd = "/work/../tmp" },
		func(s *Spec) { s.Cwd = "." },
		func(s *Spec) { s.Argv = nil },
		func(s *Spec) { s.Argv = []string{"program"} },
		func(s *Spec) { s.Argv = []string{"/program", "\x00"} },
		func(s *Spec) { s.Argv = []string{"/program", "\nExecStart=/other"} },
		func(s *Spec) { s.Argv = []string{"/program", strings.Repeat("x", 32<<10)} },
		func(s *Spec) { s.Argv = append([]string{"/program"}, make([]string, 256)...) },
		func(s *Spec) { s.Restart = "unknown" },
	} {
		q := base
		alter(&q)
		if q.Valid() {
			t.Fatal(q)
		}
	}
	if ImportLabel("dk.service.worker") || ImportLabel("DK.Schedule.notes.export") || ImportLabel("../x") || !ImportLabel("org.example.agent") {
		t.Fatal("import label scope")
	}
	r := Record{Spec: base, Label: Prefix + base.Name, Generation: digest("example")}
	if !r.Valid() {
		t.Fatal(r)
	}
	reg := Registry{Revision: digest("local"), Records: []Record{r, r}}
	if reg.Valid() {
		t.Fatal("duplicate registration")
	}
	r.Original = digest("original")
	if r.Valid() {
		t.Fatal("ambiguous ownership")
	}
}
