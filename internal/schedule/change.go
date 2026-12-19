package schedule

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

type Request struct {
	ID string `json:"name"`
	Cadence
}

type Change struct {
	Schema    int             `json:"schema"`
	Operation string          `json:"operation"`
	ID        string          `json:"id"`
	Title     string          `json:"title,omitempty"`
	Action    string          `json:"action"`
	State     string          `json:"state"`
	Reason    string          `json:"reason,omitempty"`
	Before    string          `json:"before,omitempty"`
	When      Cadence         `json:"when"`
	Enabled   bool            `json:"enabled"`
	Host      *Identity       `json:"host,omitempty"`
	Files     []string        `json:"files,omitempty"`
	Job       *Job            `json:"job,omitempty"`
	Mode      string          `json:"mode,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	Review    json.RawMessage `json:"review,omitempty"`
	Previous  *Attempt        `json:"last_attempt,omitempty"`
	PlanID    string          `json:"plan_id,omitempty"`
	Applied   bool            `json:"applied"`
}

type proposal struct {
	Change
	old      Record
	next     *Grant
	observed Observation
}

func (s Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s Service) Change(ctx context.Context, op string, req Request, approved bool, plan string) (Change, error) {
	var zero Change
	if !ValidID(req.ID) || !slices.Contains([]string{"enable", "disable", "edit"}, op) || approved != (plan != "") || approved && !IsDigest(plan) || (op != "edit" && !req.empty()) {
		return zero, ErrInvalid
	}
	if op == "edit" {
		c, err := req.normalized()
		if err != nil {
			return zero, err
		}
		req.Cadence = c
	}
	if approved {
		unlock, e := s.Store.Lock(req.ID, true)
		if e != nil {
			return zero, e
		}
		defer unlock()
	}
	r, e := s.Store.Read(req.ID)
	if e != nil {
		return zero, e
	}
	p := proposal{Change: Change{Schema: 1, Operation: op, ID: req.ID, Action: op, State: "changes", Before: r.Phase, Previous: r.Last}, old: r}
	if e = s.plan(ctx, req, &p); e != nil {
		return zero, e
	}
	if ctx.Err() != nil {
		return zero, ctx.Err()
	}
	if p.State != "blocked" {
		p.PlanID = hash([]any{"schedule-v1", p.Change, r, p.next, p.observed})
	}
	if !approved {
		return p.Change, nil
	}
	if p.PlanID != plan {
		return zero, ErrChanged
	}
	if p.Action == "noop" {
		return p.Change, nil
	}
	if e = s.transition(ctx, p); e != nil {
		return zero, e
	}
	p.Applied = true
	p.State = "ok"
	return p.Change, nil
}

func (p *proposal) block(reason string) error {
	p.State = "blocked"
	p.Action = "hold"
	p.Reason = reason
	return nil
}
func (p *proposal) noop() error { p.State = "ok"; p.Action = "noop"; return nil }

func (s Service) plan(ctx context.Context, req Request, p *proposal) error {
	old := p.old
	if old.Grant != nil {
		g := old.Grant
		p.Title = g.Job.Title
		p.Host = &g.Host
		p.Job = &g.Job
		for _, f := range g.Artifacts {
			p.Files = append(p.Files, f.Path)
		}
	}
	p.When = old.When
	if p.Operation == "disable" {
		if old.Grant == nil {
			row, e := s.lookup(ctx, req.ID)
			if e != nil {
				return e
			}
			p.Title = row.Title
			p.Job = &row.Job
			if len(row.Registrations) > 0 {
				return p.block("ownership_missing")
			}
			return p.noop()
		}
		return s.probe(ctx, p)
	}
	row, e := s.lookup(ctx, req.ID)
	if e != nil {
		return e
	}
	if !row.Declared {
		return p.block("job_not_declared")
	}
	p.Title = row.Title
	p.Job = &row.Job
	if p.When.empty() {
		p.When, e = (Cadence{Every: row.Every, At: row.At, Timezone: row.Timezone}).normalized()
		if e != nil {
			return ErrState
		}
	}
	if p.Operation == "edit" {
		p.When = req.Cadence
	}
	if _, e = p.When.Location(); e != nil {
		return e
	}
	p.Enabled = p.Operation == "enable" || old.Phase == Enabled
	if old.Phase == Activating || old.Phase == Disabling {
		return p.block("finish_disable_first")
	}
	if !p.Enabled {
		if hash(old.When) == hash(p.When) {
			return p.noop()
		}
		p.Action = "save"
		return nil
	}
	// A legacy direct call to this plugin is not a grant. Running both can
	// duplicate external effects even if their labels or inputs differ.
	if row.State == "multiple" {
		return p.block("duplicate_registration")
	}
	if !row.Declared || old.Grant == nil && len(row.Registrations) > 0 {
		return p.block("ownership_missing")
	}
	if old.Held() && p.Operation != "enable" {
		return p.block("review_last_attempt")
	}
	host, e := s.Executor.Identity()
	if e != nil {
		return e
	}
	p.Host = &host
	preview := Grant{Job: row.Job, Host: host, When: p.When, Generation: hash("template")}
	preview.Artifacts, e = s.Backend.Artifacts(preview)
	if e != nil {
		return e
	}
	p.Files = nil
	for _, f := range preview.Artifacts {
		p.Files = append(p.Files, f.Path)
	}
	if e = s.probe(ctx, p); e != nil || p.State == "blocked" {
		return e
	}
	prepared, e := s.Executor.Prepare(ctx, req.ID)
	if e != nil {
		return e
	}
	if prepared.Failure != "" {
		return p.block(prepared.Failure)
	}
	if hash(prepared.Job) != hash(row.Job) || !IsDigest(prepared.Scope) {
		return ErrChanged
	}
	p.Mode = prepared.Mode
	p.Input = prepared.Input
	p.Review = prepared.Review
	preview.Scope = prepared.Scope
	p.next = &preview
	if g := old.Grant; g != nil {
		if p.observed.Ready && !old.Held() && g.Scope == preview.Scope && g.Host == host && hash(g.When) == hash(p.When) && hash(g.Job) == hash(row.Job) {
			return p.noop()
		}
		p.Action = "replace"
	}
	return nil
}

func (s Service) lookup(ctx context.Context, id string) (Row, error) {
	r, e := s.List(ctx, false)
	if e != nil {
		return Row{}, e
	}
	if len(r.Issues) > 0 {
		return Row{}, ErrState
	}
	var row Row
	for _, j := range r.Jobs {
		if j.ID == id {
			row = j
		}
	}
	if row.ID == "" {
		return Row{}, ErrMissing
	}
	for _, j := range r.Jobs {
		if j.ID != id && !j.Declared && j.Plugin != "" && j.Plugin == row.Plugin && len(j.Registrations) > 0 {
			row.State = "multiple"
		}
	}
	return row, nil
}

func (s Service) probe(ctx context.Context, p *proposal) error {
	obs, e := s.Backend.Probe(ctx, p.ID, p.old.Grant)
	if errors.Is(e, ErrConflict) {
		return p.block("registration_conflict")
	}
	if e != nil {
		return e
	}
	if obs.Running {
		return p.block("job_running")
	}
	if p.old.Grant == nil && !obs.Empty {
		return p.block("ownership_missing")
	}
	p.observed = obs
	return nil
}

func (s Service) transition(ctx context.Context, p proposal) error {
	r := p.old
	// Persist the revocation before touching OS files. A failed step leaves
	// enough evidence for an explicit, idempotent disable to finish cleanup.
	if r.Grant != nil {
		r.Phase = Disabling
		if err := s.save(&r); err != nil {
			return err
		}
		if err := s.Backend.Deactivate(ctx, *r.Grant); err != nil {
			return err
		}
		state, err := s.Backend.Probe(ctx, p.ID, r.Grant)
		if err != nil {
			return err
		}
		if !state.Empty {
			return ErrConflict
		}
	}
	r = Record{ID: p.ID, Revision: r.Revision, When: p.When, Phase: Saved, Last: r.Last}
	if p.next == nil {
		return s.save(&r)
	}
	g := *p.next
	g.Generation = hash(rand.Text())
	g.Since = s.now().Unix()
	var err error
	g.Artifacts, err = s.Backend.Artifacts(g)
	if err != nil {
		return err
	}
	r.Phase = Activating
	r.Grant = &g
	r.Last = nil
	if err = s.save(&r); err != nil {
		return err
	}
	if err = s.Backend.Activate(ctx, g); err != nil {
		return err
	}
	obs, err := s.Backend.Probe(ctx, r.ID, &g)
	if err != nil {
		return err
	}
	if !obs.Ready || ctx.Err() != nil {
		return ErrOS
	}
	r.Phase = Enabled
	return s.save(&r)
}

func (s Service) save(r *Record) error {
	// The job lock excludes other dk writers. A file can still be restored
	// or removed externally during an OS call or a long plugin invocation.
	// Never bring back a revoked grant by saving a stale completion.
	current, err := s.Store.Read(r.ID)
	if err != nil {
		return err
	}
	if current.Revision != r.Revision {
		return ErrChanged
	}
	r.Revision = hash(rand.Text())
	if !r.Valid() {
		return ErrState
	}
	return s.Store.Write(*r)
}
