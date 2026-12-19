package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const jobID = "notes.export"

type fixture struct {
	t                            *testing.T
	svc                          Service
	mu                           sync.Mutex
	record                       Record
	job                          Job
	host                         Identity
	now                          time.Time
	failure, revision, state     string
	commands, previews           int
	prepareErr, runErr, probeErr error
	running                      bool
	native                       *Grant
	others                       []Registration
	failAdd, failDel, failSave   bool
	activated, removed           int
	duringCommand                func()
}

func testFixture(t *testing.T) *fixture {
	f := &fixture{t: t, job: Job{ID: jobID, Plugin: "notes", Title: "Notes export", Version: "1.2.3", Action: "save", Every: "6h"}, state: "ok",
		host: Identity{Path: "/home/u/.local/bin/dk", Machine: "device", Digest: hash("host")}, now: time.Unix(1_700_000_000, 0)}
	f.svc = Service{Catalog: f, Native: f, Store: f, Backend: f, Executor: f, Now: func() time.Time { return f.now }}
	return f
}
func (f *fixture) Jobs(context.Context) ([]Job, error) {
	if f.job.ID == "" {
		return nil, nil
	}
	return []Job{f.job}, nil
}
func (f *fixture) Inspect(context.Context, bool) (Snapshot, error) {
	s := Snapshot{Backend: "fake", Registrations: slices.Clone(f.others)}
	if f.native != nil {
		s.Registrations = append(s.Registrations, Registration{Ref: jobID, Label: Prefix + jobID, State: "file_present"})
	}
	return s, nil
}
func (f *fixture) Read(id string) (Record, error) { return f.record, nil }
func (f *fixture) All() ([]Record, error) {
	if f.record.ID == "" {
		return nil, nil
	}
	return []Record{f.record}, nil
}
func (f *fixture) Write(r Record) error {
	if f.failSave {
		return ErrState
	}
	if !r.Valid() {
		f.t.Fatal(r)
	}
	f.record = r
	return nil
}
func (f *fixture) Lock(string, bool) (func(), error) {
	if !f.mu.TryLock() {
		return nil, ErrRunning
	}
	return f.mu.Unlock, nil
}
func (f *fixture) Identity() (Identity, error) { return f.host, nil }
func (f *fixture) Prepare(ctx context.Context, id string) (Prepared, error) {
	f.previews++
	return Prepared{Job: f.job, Scope: hash(f.revision), Mode: "review", Input: json.RawMessage(`{"send":true}`), Review: json.RawMessage(`{"channel":42}`), Failure: f.failure,
		Run: func(context.Context) (string, string, error) {
			if f.record.Last == nil || f.record.Last.State != "running" {
				f.t.Fatal("execution without write-ahead evidence")
			}
			f.commands++
			if f.duringCommand != nil {
				f.duringCommand()
			}
			return f.state, "", f.runErr
		}}, f.prepareErr
}
func (f *fixture) Artifacts(g Grant) ([]Artifact, error) {
	return []Artifact{{Path: "/jobs/notes", SHA256: hash(g.Generation)}}, nil
}
func (f *fixture) Probe(ctx context.Context, id string, g *Grant) (Observation, error) {
	return Observation{Empty: f.native == nil, Ready: f.native != nil, Running: f.running, Fingerprint: hash(f.native)}, f.probeErr
}
func (f *fixture) Activate(_ context.Context, g Grant) error {
	f.activated++
	if f.native != nil || f.record.Phase != Activating {
		f.t.Fatal("duplicate activation or no pending receipt")
	}
	f.native = &g
	if f.failAdd {
		return ErrOS
	}
	return nil
}
func (f *fixture) Deactivate(_ context.Context, g Grant) error {
	if f.record.Phase != Disabling {
		f.t.Fatal("release before revocation")
	}
	if f.failDel {
		return ErrOS
	}
	f.removed++
	f.native = nil
	return nil
}
func (f *fixture) preview(op string, c Cadence) Change {
	f.t.Helper()
	r, e := f.svc.Change(f.t.Context(), op, Request{ID: jobID, Cadence: c}, false, "")
	if e != nil {
		f.t.Fatal(op, r, e)
	}
	return r
}
func (f *fixture) change(op string, c Cadence) Change {
	f.t.Helper()
	plan := f.preview(op, c)
	if plan.State == "blocked" || !IsDigest(plan.PlanID) {
		f.t.Fatal(plan)
	}
	r, e := f.svc.Change(f.t.Context(), op, Request{ID: jobID, Cadence: c}, true, plan.PlanID)
	if e != nil || r.State != "ok" {
		f.t.Fatal(op, r, e)
	}
	return r
}
func (f *fixture) tick(key string) error { return f.svc.Dispatch(f.t.Context(), jobID, key) }

func TestScheduleEditEnableDispatchAndDisable(t *testing.T) {
	f := testFixture(t)
	tick := Cadence{Every: "120m"}
	preview := f.preview("edit", tick)
	if preview.Action != "save" || preview.Enabled || f.record.ID != "" || f.previews != 0 || preview.When.Every != "2h" {
		t.Fatal(preview)
	}
	f.change("edit", tick)
	if f.change("edit", Cadence{Every: "2h"}).Action != "noop" || f.native != nil || f.record.Phase != Saved {
		t.Fatal(f.record)
	}
	p := f.preview("enable", Cadence{})
	if p.When.Every != "2h" || p.Mode != "review" || len(p.Review) == 0 || !p.Enabled || f.commands > 0 || f.native != nil {
		t.Fatal(p)
	}
	f.change("enable", Cadence{})
	key := f.native.Generation
	if f.change("enable", Cadence{}).Action != "noop" || f.activated != 1 || f.commands != 0 {
		t.Fatal(f.activated)
	}
	if err := f.tick(key); err != nil || f.commands != 0 {
		t.Fatal("early", err)
	}
	f.now = f.now.Add(2 * time.Hour)
	if e := f.tick(hash("bad")); !errors.Is(e, ErrDenied) {
		t.Fatal(e)
	}
	for range 2 {
		if e := f.tick(key); e != nil {
			t.Fatal(e)
		}
	}
	if f.commands != 1 || f.record.Last.State != "ok" {
		t.Fatal(f.commands, f.record.Last)
	}
	r, e := f.svc.Show(t.Context(), jobID, false)
	raw, _ := json.Marshal(r)
	if e != nil || r.Jobs[0].Setting.Phase != Enabled || strings.Contains(string(raw), key) || strings.Contains(string(raw), "channel") {
		t.Fatal(string(raw), e)
	}
	f.change("edit", Cadence{At: []string{"18:00", "09:00"}, Timezone: "UTC"})
	if f.native.Generation == key || f.removed != 1 || f.activated != 2 || !slices.Equal(f.record.When.At, []string{"09:00", "18:00"}) {
		t.Fatal(f.record)
	}
	if e := f.tick(key); !errors.Is(e, ErrDenied) {
		t.Fatal("late delivery", e)
	}
	key = f.native.Generation
	f.running = true
	if p = f.preview("disable", Cadence{}); p.Reason != "job_running" {
		t.Fatal(p)
	}
	f.running = false
	f.job = Job{} // uninstall or loss of the plugin must not prevent cleanup.
	f.change("disable", Cadence{})
	if f.native != nil || f.record.Phase != Saved || f.record.Grant != nil || f.change("disable", Cadence{}).Action != "noop" {
		t.Fatal(f.record)
	}
	if err := f.tick(key); !errors.Is(err, ErrDenied) || f.commands != 1 {
		t.Fatal(err, f.commands)
	}
}

func TestScheduleReviewAndDrift(t *testing.T) {
	for _, cause := range []string{"host", "scope", "declared", "registration", "error", "configuration"} {
		t.Run(cause, func(t *testing.T) {
			f := testFixture(t)
			f.change("enable", Cadence{})
			key := f.native.Generation
			f.now = f.now.Add(7 * time.Hour)
			switch cause {
			case "host":
				f.host.Digest = hash("replaced")
			case "scope":
				f.revision = "different"
			case "declared":
				f.job.Version = "2.0.0"
			case "registration":
				f.native = nil
			case "error":
				f.prepareErr = errors.New("private diagnostic")
			case "configuration":
				f.failure = "not_configured"
			}
			for range 2 {
				if e := f.tick(key); !errors.Is(e, ErrDenied) {
					t.Fatal(e)
				}
			}
			if f.commands != 0 || f.record.Last.State != "held" {
				t.Fatal(f.record)
			}
		})
	}
	f := testFixture(t)
	f.failure = "not_configured"
	if c := f.preview("enable", Cadence{}); c.Reason != "not_configured" || c.PlanID != "" {
		t.Fatal(c)
	}
	f.failure = ""
	p := f.preview("enable", Cadence{})
	f.revision = "changed"
	_, e := f.svc.Change(t.Context(), "enable", Request{ID: jobID}, true, p.PlanID)
	if !errors.Is(e, ErrChanged) || f.native != nil || f.record.ID != "" {
		t.Fatal(e)
	}
	f.others = []Registration{{Label: "org.example.dk.notes", Plugin: "notes", Action: "save"}}
	if c := f.preview("enable", Cadence{}); c.Reason != "duplicate_registration" {
		t.Fatal(c)
	}
	f.others = nil
	f.probeErr = ErrConflict
	if c := f.preview("enable", Cadence{}); c.Reason != "registration_conflict" {
		t.Fatal(c)
	}
}

func TestScheduleLostAcknowledgementRequiresReview(t *testing.T) {
	for _, state := range []string{"failed", "partial", "unknown", "lost"} {
		t.Run(state, func(t *testing.T) {
			f := testFixture(t)
			f.change("enable", Cadence{})
			key := f.native.Generation
			f.state = state
			if state == "lost" {
				f.runErr = context.Canceled
			}
			f.now = f.now.Add(7 * time.Hour)
			if e := f.tick(key); !errors.Is(e, ErrDenied) {
				t.Fatal(e)
			}
			f.now = f.now.Add(24 * time.Hour)
			if e := f.tick(key); !errors.Is(e, ErrDenied) || !f.record.Held() || f.commands != 1 {
				t.Fatal(e, f.record)
			}
			if p := f.preview("edit", Cadence{Every: "3h"}); p.Reason != "review_last_attempt" {
				t.Fatal(p)
			}
			p := f.change("enable", Cadence{})
			if p.Previous == nil || p.Action != "replace" || f.record.Held() || key == f.native.Generation {
				t.Fatal(p)
			}
		})
	}
}

func TestScheduleInterruptedNativeChange(t *testing.T) {
	f := testFixture(t)
	f.failAdd = true
	applyFail := func(op string, want error) {
		p := f.preview(op, Cadence{})
		if _, e := f.svc.Change(t.Context(), op, Request{ID: jobID}, true, p.PlanID); !errors.Is(e, want) {
			t.Fatal(e, want)
		}
	}
	f.failSave = true
	applyFail("enable", ErrState)
	if f.native != nil {
		t.Fatal("changed OS before saving receipt")
	}
	f.failSave = false
	applyFail("enable", ErrOS)
	if f.record.Phase != Activating || f.native == nil {
		t.Fatal(f.record)
	}
	if c := f.preview("enable", Cadence{}); c.Reason != "finish_disable_first" {
		t.Fatal(c)
	}
	key := f.native.Generation
	if e := f.tick(key); !errors.Is(e, ErrDenied) {
		t.Fatal(e)
	}
	f.failAdd = false
	f.change("disable", Cadence{})
	f.change("enable", Cadence{})
	key = f.native.Generation
	f.failDel = true
	applyFail("disable", ErrOS)
	if f.record.Phase != Disabling {
		t.Fatal(f.record)
	}
	if e := f.tick(key); !errors.Is(e, ErrDenied) {
		t.Fatal(e)
	}
	f.failDel = false
	f.change("disable", Cadence{})
	if f.native != nil || f.commands != 0 {
		t.Fatal("work started during cleanup")
	}
}

func TestScheduleCalendarAndInterrupt(t *testing.T) {
	g := Grant{When: Cadence{At: []string{"09:30"}, Timezone: "Asia/Seoul"}, Since: 1}
	now := time.Date(2026, 1, 1, 0, 30, 10, 0, time.UTC)
	if !due(g, nil, now) || due(g, nil, now.Add(time.Minute)) || due(g, &Attempt{At: now.Unix()}, now.Add(time.Second)) {
		t.Fatal("calendar slot")
	}
	f := testFixture(t)
	for _, c := range []Cadence{{}, {Every: "59s"}, {Every: "6h", At: []string{"00:00"}}, {At: []string{"09:01"}, Timezone: "Invalid/City"}, {At: []string{"12:00", "12:00"}}} {
		if _, e := f.svc.Change(t.Context(), "edit", Request{ID: jobID, Cadence: c}, false, ""); e == nil {
			t.Fatal(c)
		}
	}
	f.change("enable", Cadence{})
	k := f.native.Generation
	f.mu.Lock()
	if e := f.tick(k); !errors.Is(e, ErrRunning) {
		t.Fatal(e)
	}
	f.mu.Unlock()
	f.record.Last = &Attempt{At: 1, State: "running"}
	if e := f.tick(k); !errors.Is(e, ErrDenied) {
		t.Fatal(e)
	}
}

func TestDispatchDoesNotRestoreLostApproval(t *testing.T) {
	for _, deleted := range []bool{true, false} {
		f := testFixture(t)
		f.change("enable", Cadence{})
		key := f.native.Generation
		other := Record{}
		if !deleted {
			other = Record{ID: jobID, Revision: hash("restored"), Phase: Saved, When: f.record.When}
		}
		f.duringCommand = func() { f.record = other }
		f.now = f.now.Add(8 * time.Hour)
		if e := f.tick(key); !errors.Is(e, ErrChanged) || f.commands != 1 || hash(f.record) != hash(other) {
			t.Fatal(e, f.record)
		}
		if e := f.tick(key); !errors.Is(e, ErrDenied) || f.commands != 1 {
			t.Fatal(e)
		}
		if p := f.preview("disable", Cadence{}); p.Reason != "ownership_missing" {
			t.Fatal(p)
		}
	}
}

func TestDispatchRejectsNewDuplicate(t *testing.T) {
	for _, reg := range []Registration{
		{Label: "com.example.dk.notes", Plugin: "notes", Action: "save"},
		{Label: "dk-alias", Ref: jobID},
		{Label: Prefix + jobID, Ref: jobID},
	} {
		f := testFixture(t)
		f.change("enable", Cadence{})
		f.others = []Registration{reg}
		f.now = f.now.Add(8 * time.Hour)
		if err := f.tick(f.native.Generation); !errors.Is(err, ErrDenied) || f.commands != 0 || f.record.Last == nil || f.record.Last.Code != "registration_changed" {
			t.Fatal(err, f.record)
		}
		f.change("disable", Cadence{})
		if len(f.others) != 1 || f.others[0].Label != reg.Label {
			t.Fatal("changed foreign job")
		}
	}
}

func TestInventoryDistinguishesRunningAndInterrupted(t *testing.T) {
	f := testFixture(t)
	f.change("enable", Cadence{})
	f.record.Last = &Attempt{At: 1, State: "running"}
	show := func(state string) {
		r, e := f.svc.Show(t.Context(), jobID, false)
		if e != nil || r.Jobs[0].State != state {
			t.Fatal(r, e)
		}
	}
	show("running_or_interrupted")
	f.job.Title = "changed"
	show("check")
	f.job = f.record.Grant.Job
	f.record = Record{}
	show("check")
}

func TestDispatchAvoidsBusyPreflightAndSameSlot(t *testing.T) {
	g := Grant{Since: 1000, When: Cadence{Every: "1m"}}
	if due(g, &Attempt{At: 1061}, time.Unix(1119, 0)) || !due(g, &Attempt{At: 1061}, time.Unix(1120, 0)) {
		t.Fatal("jitter admitted a duplicate or lost a new slot")
	}
	f := testFixture(t)
	f.change("enable", Cadence{})
	f.prepareErr = ErrRunning
	f.now = f.now.Add(6 * time.Hour)
	if e := f.tick(f.native.Generation); e != nil || f.record.Held() || f.record.Last == nil || f.record.Last.Code != "busy_skipped" || f.commands != 0 {
		t.Fatal(e, f.record)
	}
	f.prepareErr = nil
	if e := f.tick(f.native.Generation); e != nil || f.commands != 0 {
		t.Fatal(e, f.commands)
	}
	f.now = f.now.Add(6 * time.Hour)
	if e := f.tick(f.native.Generation); e != nil || f.commands != 1 {
		t.Fatal(e, f.commands)
	}
}

// Dispatch checks the live registration both before and after preparing input.
type timeoutOnProbe struct {
	Backend
	at, calls int
}

func (b *timeoutOnProbe) Probe(ctx context.Context, id string, g *Grant) (Observation, error) {
	b.calls++
	if b.calls == b.at {
		return Observation{}, ErrProbeTimeout
	}
	return b.Backend.Probe(ctx, id, g)
}

func TestDispatchProbeTimeoutConsumesOnlyCurrentSlot(t *testing.T) {
	for _, tc := range []struct {
		name string
		when Cadence
		wait time.Duration
	}{
		{"interval", Cadence{Every: "1m"}, time.Minute},
		{"calendar", Cadence{At: []string{"08:00"}, Timezone: "UTC"}, 24 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, n := range []int{1, 2} {
				f := testFixture(t)
				f.now = time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
				f.change("edit", tc.when)
				f.change("enable", Cadence{})
				backend := &timeoutOnProbe{Backend: f, at: n}
				f.svc.Backend = backend
				key, previews := f.native.Generation, f.previews
				f.now = f.now.Add(tc.wait)
				if err := f.tick(key); err != nil || f.record.Held() || f.record.Last == nil ||
					f.record.Last.Code != "registration_timeout_skipped" || f.commands != 0 || f.previews != previews+n-1 {
					t.Fatal(n, err, f.record.Last, f.commands, f.previews)
				}
				if err := f.tick(key); err != nil || f.commands != 0 || backend.calls != n {
					t.Fatal("replayed skipped slot", err, f.commands, backend.calls)
				}
				f.now = f.now.Add(tc.wait)
				if err := f.tick(key); err != nil || f.commands != 1 || backend.calls != n+2 ||
					f.record.Last.State != "ok" || f.record.Last.Code != "" || f.native.Generation != key {
					t.Fatal("new slot did not revalidate", err, f.commands, f.record.Last)
				}
			}
		})
	}
}

func TestDispatchProbeTimeoutNeverExcusesDriftOrUncertainResult(t *testing.T) {
	for _, failure := range []struct {
		code string
		set  func(*fixture)
	}{
		{"registration_changed", func(f *fixture) { f.probeErr = ErrConflict }},
		{"registration_unverified", func(f *fixture) { f.probeErr = ErrOS }},
		{"scope_changed", func(f *fixture) { f.revision = "other" }},
		{"preflight_failed", func(f *fixture) { f.prepareErr = context.DeadlineExceeded }},
		{"outcome_unknown", func(f *fixture) { f.runErr = context.DeadlineExceeded }},
	} {
		t.Run(failure.code, func(t *testing.T) {
			f := testFixture(t)
			f.change("edit", Cadence{Every: "1m"})
			f.change("enable", Cadence{})
			key := f.native.Generation
			f.probeErr = ErrProbeTimeout
			f.now = f.now.Add(time.Minute)
			if err := f.tick(key); err != nil || f.record.Held() || f.commands != 0 {
				t.Fatal(err, f.commands)
			}
			f.probeErr = nil
			failure.set(f)
			f.now = f.now.Add(time.Minute)
			if err := f.tick(key); !errors.Is(err, ErrDenied) || !f.record.Held() || f.record.Last.Code != failure.code {
				t.Fatal(err, f.record.Last)
			}
			f.now = f.now.Add(time.Minute)
			want := 0
			if failure.code == "outcome_unknown" {
				want = 1
			}
			if err := f.tick(key); !errors.Is(err, ErrDenied) || f.commands != want {
				t.Fatal("unexpected execution after hold", err, f.commands)
			}
		})
	}
}

func TestCalendarSkipsRepeatedLocalHour(t *testing.T) {
	g := Grant{Since: 1, When: Cadence{At: []string{"01:00", "01:30"}, Timezone: "America/New_York"}}
	first := time.Date(2026, time.November, 1, 5, 30, 0, 0, time.UTC)
	if due(g, &Attempt{At: first.Unix()}, first.Add(30*time.Minute)) || due(g, &Attempt{At: first.Unix()}, first.Add(time.Hour)) || !due(g, &Attempt{At: first.Unix()}, first.Add(25*time.Hour)) {
		t.Fatal("repeated daylight saving hour allowed a duplicate or blocked the next day")
	}
}
