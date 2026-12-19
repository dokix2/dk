package environment

import (
	"context"
	"errors"
	"os"
	"slices"

	"github.com/dokix2/dk/internal/dependencies"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/resources"
)

// Reuse the same solver, candidate pool, preview, and installer as dk setup.
// A resource supplies constraints, never an artifact or install command.
type providerPlan struct {
	engine *local
	report Report
}

func (p *providerPlan) close() { p.engine.snap.Close(); os.RemoveAll(p.engine.work) }

func (t *resourceTransaction) resolveProviders(ctx context.Context) error {
	users := dependencies.Snapshot{}
	var tools []features.Requirement
	var needs []resourceStep
	for _, a := range t.actions {
		r := a.Next
		if r == nil || a.Recovery == "confirm" {
			continue
		}
		consumer := r.Consumer(false)
		if len(consumer.Selected()) == 0 && len(r.Tools()) == 0 {
			r.Providers = nil
			continue
		}
		users[a.ID] = consumer
		tools = append(tools, r.Tools()...)
		needs = append(needs, a)
	}
	if len(needs) == 0 {
		if len(t.request.Sources) != 0 {
			return resources.ErrInvalid
		}
		return nil
	}
	p, err := t.providerEngine(ctx, users, tools)
	if err != nil {
		return err
	}
	t.providers = p
	l := p.engine
	p.report, err = l.plan(ctx)
	if err != nil {
		return err
	}
	t.result.Dependencies = providerRows(p.report.Items)
	// A transitive provider may itself require another version of the
	// manager. It must not replace the executable that produced this plan.
	if proposed, ok := l.resolution.Releases[t.request.Manager]; ok && !proposed.Same(t.release.release()) {
		for _, a := range needs {
			t.result.Items[a.Index].hold("manager_change_required")
		}
		return nil
	}
	for _, a := range needs {
		row := &t.result.Items[a.Index]
		if l.graphBlocked || p.report.State == "partial" {
			row.hold("dependency_unavailable")
			continue
		}
		r := a.Next
		if reason := checkDependencies(Item{}, features.Plan{Requires: r.Tools()}, l.tools, false).Reason; reason != "" {
			row.hold(reason)
			continue
		}
		selected := r.Consumer(false).Selected()
		r.Providers = map[string]string{}
		for _, dep := range selected {
			provider := l.resolution.Releases[dep.ID]
			if !dep.Matches(provider.Version) || !validSHA256(provider.Source) {
				row.hold("dependency_unavailable")
				break
			}
			r.Providers[dep.ID] = provider.Source
		}
		r.Runtimes = map[string]string{}
		for _, dep := range r.Tools() {
			tool := l.tools[dep.Tool]
			if l.cfg.Native[dep.Tool] != "" || l.cfg.Mise.Tools[dep.Tool] != "" {
				r.Runtimes[dep.Tool] = "selected"
			} else {
				r.Runtimes[dep.Tool] = tool.Path
			}
		}
	}
	return nil
}

func (t *resourceTransaction) providerEngine(ctx context.Context, users dependencies.Snapshot, tools []features.Requirement) (*providerPlan, error) {
	b, err := optionalBinding(t.host.Paths)
	if err != nil {
		return nil, err
	}
	var cfg Settings
	var snap *Snapshot
	if b.Machine != "" {
		snap, err = OpenSnapshot(ctx, t.host.Paths, b, "")
		if err != nil {
			return nil, err
		}
		cfg, err = Load(snap)
		if err != nil {
			snap.Close()
			return nil, err
		}
	} else {
		snap = &Snapshot{Binding: Binding{Schema: Schema, Machine: "local", Dir: t.host.Paths.Data}, Revision: digestJSON(users)}
	}
	work, err := os.MkdirTemp("", "dk-providers-*")
	if err != nil {
		snap.Close()
		return nil, err
	}
	policy := cfg.Features
	cfg.Features = map[string]Feature{}
	cfg.Mise.Bootstrap = Bootstrap{}
	cfg.Mise.Dotfiles = nil
	cfg.Optional = nil
	cfg.apps = nil
	return &providerPlan{engine: &local{
		snap: snap, cfg: cfg, paths: t.host.Paths, dkVersion: t.host.Version, work: work, policy: policy,
		consumers: users, directTools: tools, choices: sortedKeys(users), pluginOptions: PluginOptions{Sources: t.request.Sources},
	}}, nil
}

func providerRows(items []Item) []Item {
	result := slices.Clone(items)
	for i := range result {
		it := &result[i]
		// Keep the reviewable declarations, never absolute runtime paths or
		// shell diagnostics in portable reports and nested fleet responses.
		it.Path = ""
		it.Global = ""
		it.System = nil
		it.Conflict = nil
		it.Installer = ""
		it.AppCommands = nil
		it.Bundled = nil
		if it.Reason != dependencies.SourceRequired {
			it.Candidates = nil
		}
	}
	return result
}

func (t *resourceTransaction) applyProviders(ctx context.Context) error {
	p := t.providers
	if p == nil {
		return nil
	}
	if p.engine.graphBlocked || p.report.State == "partial" {
		return errors.New("dependency plan blocked")
	}
	if p.report.State != "changes" {
		return nil
	}
	after, err := p.engine.apply(ctx, p.report)
	if err != nil {
		return err
	}
	t.result.Dependencies = providerRows(after.Items)
	if after.State != "ok" {
		return errors.New("dependency apply failed")
	}
	return nil
}
