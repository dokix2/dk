package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	wire "github.com/dokix2/dk/protocol/commandv1"
)

type Request struct {
	Spec
	Label string
}

type Change struct {
	Schema    int          `json:"schema"`
	Target    Target       `json:"target"`
	Operation string       `json:"operation"`
	Action    string       `json:"action"`
	State     string       `json:"state"`
	Reason    string       `json:"reason,omitempty"`
	Name      string       `json:"name"`
	Label     string       `json:"label"`
	Spec      *Spec        `json:"spec,omitempty"`
	Imported  bool         `json:"imported"`
	Original  string       `json:"original_sha256,omitempty"`
	Before    *Observation `json:"before,omitempty"`
	After     *Observation `json:"after,omitempty"`
	PlanID    string       `json:"plan_id,omitempty"`
	Applied   bool         `json:"applied"`
}

func (q Request) valid(op string) bool {
	if !wire.ValidID(q.Name) {
		return false
	}
	if op == "add" {
		return q.Label == "" && q.Spec.Valid()
	}
	if q.Argv != nil || q.Cwd != "" || q.Restart != "" {
		return false
	}
	if op == "import" {
		return ImportLabel(q.Label)
	}
	return q.Label == "" && slices.Contains([]string{"enable", "disable", "start", "stop", "restart", "remove"}, op)
}

func (c *Change) block(reason string) {
	c.Action, c.State, c.Reason = "hold", "blocked", reason
}

func (c *Change) noop() { c.Action, c.State = "noop", "ok" }

func (c *Change) decide(o Observation) {
	switch c.Operation {
	case "import":
		if !o.Enabled || o.Loaded && o.LoadedFile != o.LoginFile {
			c.block("registration_conflict")
		}
	case "enable":
		if o.Disabled {
			c.block("os_disabled")
		} else if o.Enabled && !o.Reload {
			c.noop()
		}
	case "disable":
		if !o.Enabled && !o.Reload {
			c.noop()
		}
	case "start", "restart":
		if o.Disabled {
			c.block("os_disabled")
		} else if c.Operation == "start" && (o.Running || o.State == "starting") {
			c.noop()
		}
	case "stop":
		if !o.supervised(c.Target.Backend) {
			c.noop()
		}
	case "remove":
		if o.supervised(c.Target.Backend) {
			c.block("stop_first")
		} else if c.Imported {
			c.Action = "preserve_original"
		}
	}
}

func (o Observation) supervised(backend string) bool {
	// An inactive systemd unit may remain loaded indefinitely.
	return o.Running || o.State == "starting" || o.State == "stopping" || (backend == "launchd" && o.Loaded)
}

// SameCommand also matches filesystem aliases for the program and working directory.
func SameCommand(a, b Spec) bool {
	if len(a.Argv) == 0 || len(b.Argv) == 0 {
		return false
	}
	same := func(left, right string) bool {
		if left == right {
			return true
		}
		x, e := os.Stat(left)
		y, f := os.Stat(right)
		return e == nil && f == nil && os.SameFile(x, y)
	}
	return slices.Equal(a.Argv[1:], b.Argv[1:]) && same(a.Argv[0], b.Argv[0]) && same(a.Cwd, b.Cwd)
}

// Bind execution approvals to the actual executable and directory. Do not
// require either to still exist when a user is trying to stop or clean up.
func executable(s Spec) (string, error) {
	dir, err := os.Stat(s.Cwd)
	if err != nil || !dir.IsDir() {
		return "", ErrInvalid
	}
	st, err := os.Stat(s.Argv[0])
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 {
		return "", ErrInvalid
	}
	f, err := os.OpenFile(s.Argv[0], os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", ErrInvalid
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(st, current) {
		return "", ErrInvalid
	}
	h := sha256.New()
	if n, err := io.Copy(h, f); err != nil || n != st.Size() {
		return "", ErrInvalid
	}
	d := dir.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%x/%d/%d", h.Sum(nil), d.Dev, d.Ino), nil
}

type proposal struct {
	Change
	record Record
	index  int
}

func (m Manager) Change(ctx context.Context, op string, q Request, approved bool, id string) (Change, error) {
	var zero Change
	if op == "add" && q.Restart == "" {
		q.Restart = "on-failure"
	}
	if !q.valid(op) || approved != (id != "") || approved && !validDigest(id) {
		return zero, ErrInvalid
	}
	if approved {
		unlock, err := m.Store.Lock()
		if err != nil {
			return zero, err
		}
		defer unlock()
	}
	reg, err := m.Store.Read()
	if err != nil {
		return zero, err
	}
	p, err := m.plan(ctx, op, q, reg)
	if err != nil {
		if approved && (errors.Is(err, ErrMissing) || errors.Is(err, ErrConflict) || errors.Is(err, ErrUnsupported)) {
			return zero, ErrChanged
		}
		return zero, err
	}
	c := p.Change
	if !approved {
		return c, nil
	}
	if c.PlanID != id {
		return zero, ErrChanged
	}
	if c.Action == "noop" {
		return c, nil
	}

	if err = m.apply(ctx, reg, &p); err != nil {
		return zero, err
	}
	p.Applied, p.State = true, "ok"
	return p.Change, nil
}

func (m Manager) plan(ctx context.Context, op string, q Request, reg Registry) (proposal, error) {
	var err error
	c := Change{Schema: 1, Target: m.Backend.Target(), Operation: op, Action: op, State: "changes", Name: q.Name}
	index := slices.IndexFunc(reg.Records, func(r Record) bool { return r.Name == q.Name })
	create := op == "add" || op == "import"
	var r Record
	switch {
	case op == "import":
		r, err = m.Backend.Import(q.Name, q.Label)
	case op == "add":
		r = Record{Spec: q.Spec, Label: Prefix + q.Name}
	case index < 0:
		err = ErrMissing
	default:
		r = reg.Records[index]
	}
	if err != nil {
		return proposal{}, err
	}
	c.Label, c.Spec, c.Imported, c.Original = r.Label, &r.Spec, r.Imported(), r.Original
	if create {
		for _, existing := range reg.Records {
			switch {
			case existing.Name == r.Name:
				if existing.Removing {
					c.block("finish_remove_first")
				} else if digest(existing.Spec) == digest(r.Spec) && existing.Label == r.Label && existing.Original == r.Original {
					c.noop()
				} else {
					c.block("name_in_use")
				}
			case strings.EqualFold(existing.Label, r.Label), SameCommand(existing.Spec, r.Spec):
				c.block("duplicate_registration")
			}
		}
	}
	if r.Removing && op != "remove" && op != "stop" {
		c.block("finish_remove_first")
	}
	if c.State == "changes" && op != "add" {
		o, e := m.Backend.Inspect(ctx, r)
		if errors.Is(e, ErrConflict) {
			c.block("registration_conflict")
		} else if e != nil {
			return proposal{}, e
		} else {
			c.Before = &o
			c.decide(o)
		}
	}
	var binary string
	if c.State == "changes" && (create || op == "enable" || op == "start" || op == "restart") {
		if e := m.Backend.CheckDuplicate(ctx, r); errors.Is(e, ErrConflict) {
			c.block("duplicate_registration")
		} else if e != nil {
			return proposal{}, e
		}
		if c.State == "changes" {
			if binary, err = executable(r.Spec); err != nil {
				c.block("check_executable_and_cwd")
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return proposal{}, err
	}
	if c.State != "blocked" {
		c.PlanID = digest([]any{"service-v1", c, reg.Revision, r, binary})
	}

	return proposal{Change: c, record: r, index: index}, nil
}

func (m Manager) apply(ctx context.Context, reg Registry, p *proposal) error {
	r, op := p.record, p.Operation
	// Consume the approval before a native call that could succeed without
	// returning a reply. Keep the same ownership evidence until cleanup is
	// verified. A fresh preview can finish a partial change from disk.
	if p.index < 0 {
		if op == "add" {
			r.Generation = digest(rand.Text())
		}
		reg.Records = append(reg.Records, r)
		slices.SortFunc(reg.Records, func(a, b Record) int { return strings.Compare(a.Name, b.Name) })
	} else if op == "remove" {
		r.Removing = true
		reg.Records[p.index] = r
	}
	if err := m.save(&reg); err != nil {
		return err
	}

	if p.index < 0 {
		return nil
	}
	if err := m.Backend.Apply(ctx, op, r, *p.Before); err != nil {
		return err
	}
	if op == "remove" {
		reg.Records = slices.Delete(reg.Records, p.index, p.index+1)
		return m.save(&reg)
	}
	return m.verify(ctx, p)
}

// Native commands may return just before the process state changes. Retry
// observations only. A timed-out restart must never kill a second process.
func (m Manager) verify(ctx context.Context, p *proposal) error {
	probe, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for {
		after, err := m.Backend.Inspect(probe, p.record)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if probe.Err() != nil {
			return ErrOS
		}
		if err != nil {
			return err
		}
		p.After = &after
		switch p.Operation {
		case "enable", "disable":
			if after.Enabled == (p.Operation == "enable") && !after.Reload {
				return nil
			}
			return ErrOS
		case "start", "restart":
			replaced := p.Before.PID == 0 || after.PID != p.Before.PID
			if after.State == "starting" || after.Running && replaced {
				return nil
			}
			if after.State == "failed" {
				return ErrOS
			}
		case "stop":
			if !after.supervised(p.Target.Backend) {
				return nil
			}
		}
		select {
		case <-probe.Done():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return ErrOS
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (m Manager) save(reg *Registry) error {
	current, err := m.Store.Read()
	if err != nil {
		return err
	}
	if current.Revision != reg.Revision {
		return ErrChanged
	}
	reg.Revision = digest(rand.Text())
	return m.Store.Write(*reg)
}
