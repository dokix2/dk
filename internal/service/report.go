package service

import (
	"context"
	"errors"
	"strings"

	wire "github.com/dokix2/dk/protocol/commandv1"
)

type Row struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Imported bool   `json:"imported"`
	Removing bool   `json:"removing,omitempty"`
	Observation
	Spec *Spec `json:"spec,omitempty"`
}

type Report struct {
	Schema   int    `json:"schema"`
	Target   Target `json:"target"`
	Services []Row  `json:"services"`
}

// List keeps the saved registration visible if the live query fails. Only
// status for a specific name includes its arguments.
func (m Manager) List(ctx context.Context, name string) (Report, error) {
	out := Report{Schema: 1, Target: m.Backend.Target(), Services: []Row{}}
	if name != "" && !wire.ValidID(name) {
		return out, ErrInvalid
	}
	reg, err := m.Store.Read()
	if err != nil {
		return out, err
	}
	for _, r := range reg.Records {
		if name != "" && name != r.Name {
			continue
		}
		obs, err := m.Backend.Inspect(ctx, r)
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if err != nil {
			obs.State, obs.Reason = "unknown", "manager_unavailable"
			if errors.Is(err, ErrConflict) {
				obs.Reason = "registration_conflict"
			}
		}
		row := Row{Name: r.Name, Label: r.Label, Imported: r.Imported(), Removing: r.Removing, Observation: obs}
		if name != "" {
			row.Spec = &r.Spec
		}
		out.Services = append(out.Services, row)
	}
	if name != "" && len(out.Services) == 0 {
		return out, ErrMissing
	}
	return out, nil
}

type Discovery struct {
	Schema int         `json:"schema"`
	Agents []Candidate `json:"agents"`
}

func (m Manager) Discover(ctx context.Context) (Discovery, error) {
	var out Discovery
	reg, err := m.Store.Read()
	if err != nil {
		return out, err
	}
	items, err := m.Backend.Discover(ctx)
	if err != nil {
		return out, err
	}
	for i, item := range items {
		for _, r := range reg.Records {
			if strings.EqualFold(r.Label, item.Label) {
				items[i].State, items[i].Name = "managed", r.Name
			}
		}
	}
	return Discovery{1, items}, nil
}

type Logs struct {
	Schema int    `json:"schema"`
	Name   string `json:"name"`
	Logs   []Log  `json:"logs"`
}

func (m Manager) Logs(ctx context.Context, name string, lines int) (Logs, error) {
	var out Logs
	if !wire.ValidID(name) || lines < 1 || lines > 1000 {
		return out, ErrInvalid
	}
	reg, err := m.Store.Read()
	if err != nil {
		return out, err
	}
	for _, r := range reg.Records {
		if r.Name == name {
			logs, e := m.Backend.Logs(ctx, r, lines)
			return Logs{1, name, logs}, e
		}
	}
	return out, ErrMissing
}
