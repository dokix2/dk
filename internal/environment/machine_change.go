package environment

import (
	"context"
	"strings"

	"github.com/dokix2/dk/internal/sshhost"
)

type MachineEdit struct {
	Name    string `json:"name"`
	Host    string `json:"host,omitempty"`
	User    string `json:"user,omitempty"`
	Port    int    `json:"port,omitempty"`
	Replace bool   `json:"replace,omitempty"`
}

type MachineChange struct {
	Change
	Before      *sshhost.Host `json:"before,omitempty"`
	After       *sshhost.Host `json:"after,omitempty"`
	RetainedBy  string        `json:"retained_by,omitempty"`
	Environment string        `json:"environment"`
}

// Change only writes the controller's local directory. Resolve the proposal
// again under the usual mutation lock before accepting a reviewed plan.
func (s MachineService) Change(ctx context.Context, op string, edit MachineEdit, q Request) (MachineChange, error) {
	var r MachineChange
	if !idPattern.MatchString(edit.Name) || strings.EqualFold(edit.Name, "local") || (op != "add" && op != "remove") ||
		(op == "remove" && edit != (MachineEdit{Name: edit.Name})) {
		return r, ErrMachineInput
	}
	if q.Yes {
		unlock, err := Lock(s.Paths)
		if err != nil {
			return r, err
		}
		defer unlock()
	}
	f, err := s.read()
	if err != nil {
		return r, err
	}
	initial := digestJSON(f)
	name := edit.Name
	prior, exists := f[name]
	if exists {
		r.Before = &prior
	}
	action := "noop"
	if op == "remove" {
		if exists {
			delete(f, name)
			action = "remove"
		}
	} else {
		if edit.Host == "" {
			edit.Host = name
		}
		h := sshhost.Host{Host: edit.Host, User: edit.User, Port: edit.Port}
		if !validRegistration(name, h) || !exists && len(f) >= maxRegistrations {
			return r, ErrMachineInput
		}
		if exists && prior != h && !edit.Replace {
			return r, ErrMachineConflict
		}
		for key, v := range f {
			if key != name && (strings.EqualFold(name, key) || v.Endpoint() == h.Endpoint()) {
				return r, ErrMachineConflict
			}
		}
		f[name] = h
		r.After = &h
		if !exists {
			action = "add"
		} else if prior != h {
			action = "replace"
		}
	}
	// Rebuild the resulting view even on removal. A name can remain visible
	// from the template after its local registration has been removed.
	d, err := s.directory(ctx, f)
	if err != nil {
		return r, err
	}
	r.Environment = d.Environment
	for _, row := range d.Entries {
		if row.Name != name {
			continue
		}
		if op == "remove" {
			r.RetainedBy = row.Source
		} else if row.Conflict != "" || row.Source == "local" {
			return r, ErrMachineConflict
		}
	}
	r.Change = Change{Schema: Schema, Target: name, Action: action, Detail: "local machine directory"}
	r.PlanID = digestJSON([]any{"machines-v1", s.path(), op, edit, initial, action, f, d.Local, d.Revision, d.Environment, r.RetainedBy})
	if ctx.Err() != nil {
		return MachineChange{}, ctx.Err()
	}
	err = r.apply(q, func() error { return s.write(f) })
	return r, err
}
