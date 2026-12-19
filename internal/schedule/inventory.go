// Package schedule joins verified plugin declarations to observations of the
// current user's scheduler. Discovery never executes a plugin or claims a file.
package schedule

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	wire "github.com/dokix2/dk/protocol/commandv1"
)

const Prefix = "dk.schedule."

var (
	ErrQuery     = errors.New("provide a job ID, OS label or exact registration filename")
	ErrMissing   = errors.New("no matching scheduled job")
	ErrAmbiguous = errors.New("multiple jobs match that name; use the full ID")
)

func ValidID(id string) bool {
	plugin, job, ok := strings.Cut(id, ".")
	return ok && wire.ValidName(plugin) && wire.ValidID(job)
}

// Only expose public metadata. In particular the report does not copy command
// inputs, arguments, environment variables, scheduler dumps or credentials.
type Job struct {
	Source   string   `json:"source_sha256,omitempty"`
	ID       string   `json:"id"`
	Plugin   string   `json:"plugin"`
	Version  string   `json:"version,omitempty"`
	Action   string   `json:"action,omitempty"`
	Title    string   `json:"title,omitempty"`
	Every    string   `json:"default_every,omitempty"`
	At       []string `json:"default_at,omitempty"`
	Timezone string   `json:"default_timezone,omitempty"`
}

type Catalog interface {
	Jobs(ctx context.Context) ([]Job, error)
}

// A reference derived from a registration is not proof of ownership.
// The live state describes only the OS, not execution success or user consent.
type Registration struct {
	Plugin      string   `json:"-"`
	Action      string   `json:"-"`
	Ref         string   `json:"-"`
	Label       string   `json:"label"`
	File        string   `json:"file,omitempty"`
	ServiceFile string   `json:"service_file,omitempty"`
	Executable  string   `json:"executable,omitempty"`
	State       string   `json:"state"`
	Issues      []string `json:"issues,omitempty"`
}

type Snapshot struct {
	Backend       string
	Registrations []Registration
	Issues        []string
}

type Observer interface {
	Inspect(ctx context.Context, live bool) (Snapshot, error)
}

// FileVerifier checks managed files without asking the OS to load or
// enumerate anything. It is optional for purely observational adapters.
type FileVerifier interface {
	FilesMatch(Grant) bool
}

type Service struct {
	Catalog  Catalog
	Native   Observer
	Store    Store
	Backend  Backend
	Executor Executor
	Now      func() time.Time
}

type Setting struct {
	Phase string   `json:"phase"`
	When  Cadence  `json:"when"`
	Last  *Attempt `json:"last_attempt,omitempty"`
}

type Row struct {
	Setting *Setting `json:"setting,omitempty"`
	Job
	DisplayName   string         `json:"display_name"`
	Declared      bool           `json:"declared"`
	ExpectedLabel string         `json:"expected_label,omitempty"`
	State         string         `json:"state"`
	Registrations []Registration `json:"registrations,omitempty"`
}

type Report struct {
	Backend string   `json:"backend"`
	Live    bool     `json:"live"`
	Issues  []string `json:"issues,omitempty"`
	Jobs    []Row    `json:"jobs"`
}

func (s Service) List(ctx context.Context, live bool) (Report, error) {
	jobs, err := s.Catalog.Jobs(ctx)
	if ctx.Err() != nil {
		return Report{}, ctx.Err()
	}
	native, e := s.Native.Inspect(ctx, live)
	if e != nil {
		return Report{}, e
	}
	report := Report{Backend: native.Backend, Live: live, Issues: native.Issues, Jobs: []Row{}}
	if err != nil {
		report.Issues = append(report.Issues, "catalog_incomplete")
	}
	rows := map[string]*Row{}
	for _, j := range jobs {
		rows[j.ID] = &Row{Job: j, Declared: true, ExpectedLabel: Prefix + j.ID}
	}
	for _, reg := range native.Registrations {
		id := reg.Ref
		if !ValidID(id) {
			id = reg.Label
		}
		row := rows[id]
		if row == nil {
			row = &Row{Job: Job{ID: id, Plugin: reg.Plugin, Action: reg.Action}}
			if ValidID(reg.Ref) {
				row.Plugin, _, _ = strings.Cut(reg.Ref, ".")
			}
			rows[id] = row
		}
		row.Registrations = append(row.Registrations, reg)
	}
	if s.Store != nil {
		records, err := s.Store.All()
		if err != nil {
			report.Issues = append(report.Issues, "schedule_state_incomplete")
		}
		for _, r := range records {
			row := rows[r.ID]
			if row == nil {
				plugin, _, _ := strings.Cut(r.ID, ".")
				row = &Row{Job: Job{ID: r.ID, Plugin: plugin}}
				rows[r.ID] = row
			}
			if r.Grant != nil && !row.Declared {
				row.Job = r.Grant.Job
			}
			row.Setting = &Setting{Phase: r.Phase, When: r.When, Last: r.Last}
			if r.Phase == Enabled && len(row.Registrations) == 1 {
				reg := &row.Registrations[0]
				if verifier, ok := s.Native.(FileVerifier); ok && !verifier.FilesMatch(*r.Grant) {
					reg.Issues = append(reg.Issues, "registration_changed")
				}
				if row.Declared && hash(row.Job) != hash(r.Grant.Job) {
					reg.Issues = append(reg.Issues, "declaration_changed")
				}
			}
		}
	}
	for _, row := range rows {
		row.describe(len(report.Issues) > 0)
		row.localState()
		report.Jobs = append(report.Jobs, *row)
	}
	slices.SortFunc(report.Jobs, func(a, b Row) int { return cmp.Compare(a.ID, b.ID) })
	return report, ctx.Err()
}

// DisplayTitle is shared by the inventory, approval plan and native units.
func (r Job) DisplayTitle() string {
	title := r.Title
	if title == "" {
		title = r.Action
	}
	if r.Plugin != "" && title != "" {
		name := strings.ToUpper(r.Plugin[:1]) + r.Plugin[1:]
		return "DK · " + name + " · " + title
	}
	return "DK · " + r.ID
}

func (r *Row) describe(incomplete bool) {
	r.DisplayName = r.Job.DisplayTitle()
	switch len(r.Registrations) {
	case 0:
		r.State = "available"
		if incomplete {
			r.State = "unknown"
		}
	case 1:
		reg := r.Registrations[0]
		switch {
		case len(reg.Issues) > 0:
			r.State = "check"
		case !r.Declared:
			r.State = "unmatched"
		default:
			r.State = reg.State
		}
	default:
		r.State = "multiple"
	}
}

func (r *Row) localState() {
	if r.State == "multiple" {
		return
	}
	if r.Setting == nil {
		if r.Declared && len(r.Registrations) != 0 {
			r.State = "check"
			reg := &r.Registrations[0]
			reg.Issues = append(reg.Issues, "ownership_missing")
		}
		return
	}
	switch r.Setting.Phase {
	case Saved:
		if len(r.Registrations) > 0 {
			r.State = "check"
		} else {
			r.State = "saved"
		}
	case Enabled:
		if len(r.Registrations) == 0 || !r.Declared || r.State == "check" {
			r.State = "check"
		} else if last := r.Setting.Last; last != nil && last.State != "ok" {
			if last.State == "running" {
				if r.State != "running" {
					r.State = "running_or_interrupted"
				}
			} else {
				r.State = "held"
			}
		}
	default:
		r.State = "cleanup_required"
	}
}

// Look up an observed name only. A caller-provided path is never opened.
func (s Service) Show(ctx context.Context, query string, live bool) (Report, error) {
	if query == "" || len(query) > 4096 || !utf8.ValidString(query) || strings.TrimSpace(query) != query ||
		strings.ContainsFunc(query, unicode.IsControl) || strings.Contains(query, "/") && (!filepath.IsAbs(query) || filepath.Clean(query) != query) {
		return Report{}, ErrQuery
	}
	r, err := s.List(ctx, live)
	if err != nil {
		return Report{}, err
	}
	var match *Row
	for i := range r.Jobs {
		if r.Jobs[i].matches(query) {
			if match != nil {
				return Report{}, ErrAmbiguous
			}
			match = &r.Jobs[i]
		}
	}
	if match == nil {
		if len(r.Issues) > 0 {
			return Report{}, errors.New("schedule inventory incomplete")
		}
		return Report{}, ErrMissing
	}
	r.Jobs = []Row{*match}
	return r, nil
}

func (r Row) matches(query string) bool {
	if query == r.ID || query == r.ExpectedLabel {
		return true
	}
	for _, reg := range r.Registrations {
		if query == reg.Label {
			return true
		}
		for _, path := range []string{reg.File, reg.ServiceFile} {
			if path != "" && (query == path || query == filepath.Base(path)) {
				return true
			}
		}
	}
	return false
}
