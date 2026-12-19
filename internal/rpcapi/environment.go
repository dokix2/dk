package rpcapi

import (
	"context"
	"strings"

	"github.com/dokix2/dk/internal/environment"
)

type selection struct {
	Machines []string `json:"machines"`
	Items    []string `json:"items"`
	Base     bool     `json:"base"`
	Feature  string   `json:"feature"`
	With     []string `json:"with"`
	Only     bool     `json:"only"`
	Revision string   `json:"revision"`
}

type applySelection struct {
	selection
	review
}

func joinOptions(names []string) (string, error) {
	if names != nil && (len(names) == 0 || len(names) > 512) {
		return "", invalid
	}
	for _, name := range names {
		if name == "" || strings.Contains(name, ",") {
			return "", invalid
		}
	}
	return strings.Join(names, ","), nil
}

// A missing/empty list can never silently become "all machines" or "base".
func (a *API) selected(ctx context.Context, s selection, q environment.Request) (any, error) {
	if len(s.Machines) == 0 {
		return nil, invalid
	}
	scopes := 0
	if s.Base {
		scopes++
	}
	if s.Items != nil {
		scopes++
	}
	if s.Feature != "" {
		scopes++
	}
	if s.Only {
		scopes++
	}
	if scopes != 1 || len(s.With) > 0 && !s.Base && !s.Only {
		return nil, invalid
	}
	with, err := joinOptions(s.With)
	if err != nil {
		return nil, err
	}
	q.DKVersion, q.Targets, q.Select, q.Revision = a.runtime.Version, s.Machines, s.Items, s.Revision
	q.Feature, q.With, q.Only = s.Feature, with, s.Only
	if q.Validate() != nil {
		return nil, invalid
	}
	return environment.Execute(ctx, a.runtime.Paths, q)
}

type initialSetup struct {
	Core        bool     `json:"core"`
	GitHub      bool     `json:"github"`
	From        string   `json:"from"`
	As          string   `json:"as"`
	Environment string   `json:"environment"`
	Replace     bool     `json:"replace"`
	Revision    string   `json:"revision"`
	With        []string `json:"with"`
	Only        bool     `json:"only"`
}
type applySetup struct {
	initialSetup
	review
}

func (a *API) setup(ctx context.Context, s initialSetup, q environment.Request) (any, error) {
	if s.Core == (s.From != "") || s.Core && (s.As != "" || s.Environment != "" || s.Replace || s.Revision != "" || s.With != nil) {
		return nil, invalid
	}
	with, err := joinOptions(s.With)
	if err != nil {
		return nil, err
	}
	q.Action, q.DKVersion, q.Revision, q.With, q.Only = "setup", a.runtime.Version, s.Revision, with, s.Only
	if q.Validate() != nil {
		return nil, invalid
	}
	opts := environment.SetupOptions{Core: s.Core, GitHub: s.GitHub, Installer: a.runtime.Installer,
		Source: environment.Source{From: s.From, As: s.As, Environment: s.Environment, Replace: s.Replace}}
	return environment.Setup(ctx, a.runtime.Paths, q, opts)
}

type showInput struct {
	Expected string `json:"expect_machine"`
}

func (a *API) registerEnvironment() {
	p := a.runtime.Paths
	read(a, "env.show", func(ctx context.Context, in showInput) (any, error) {
		b, err := environment.ReadBinding(p)
		if err == nil && in.Expected != "" && in.Expected != b.Machine {
			return nil, invalid
		}
		return b, err
	})
	read(a, "env.outdated", func(ctx context.Context, in toolInput) (any, error) {
		items, err := environment.OutdatedTools(ctx, p, in.Tool)
		return map[string]any{"schema": environment.Schema, "tools": items}, err
	})
	read(a, "setup.choices", func(ctx context.Context, _ empty) (any, error) {
		return environment.SetupChoices(ctx, p)
	})
	for _, op := range []string{"status", "plan"} {
		read(a, "env."+op, func(ctx context.Context, in selection) (any, error) {
			return a.selected(ctx, in, environment.Request{Action: op})
		})
	}
	change(a, "env.apply", applyOnly, func(ctx context.Context, in applySelection, q environment.Request) (any, error) {
		return a.selected(ctx, in.selection, q)
	})
	read(a, "setup.plan", func(ctx context.Context, in initialSetup) (any, error) {
		return a.setup(ctx, in, environment.Request{})
	})
	change(a, "setup.apply", applyOnly, func(ctx context.Context, in applySetup, q environment.Request) (any, error) {
		return a.setup(ctx, in.initialSetup, q)
	})
	change(a, "env.init", previewOrApply, func(ctx context.Context, in initInput, q environment.Request) (any, error) {
		if in.Directory == "" || in.Machine == "" {
			return nil, invalid
		}
		return environment.InitChange(ctx, p, in.Directory, in.Machine, q)
	})
	change(a, "env.bind", previewOrApply, func(ctx context.Context, in bindInput, q environment.Request) (any, error) {
		if in.Directory == "" || in.Machine == "" {
			return nil, invalid
		}
		return environment.BindChange(ctx, p, environment.Binding{Machine: in.Machine, Dir: in.Directory, Environment: in.Environment}, in.Replace, q)
	})
}

type initInput struct {
	review
	Directory string `json:"directory"`
	Machine   string `json:"machine"`
}
type bindInput struct {
	initInput
	Environment string `json:"environment"`
	Replace     bool   `json:"replace"`
}
