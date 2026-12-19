package environment

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/dokix2/dk/internal/dependencies"
	"github.com/dokix2/dk/internal/features"
)

func (l *local) observePlugin(id string) Item {
	it := Item{ID: "feature:" + id, Via: "registry"}
	s, err := Registry(l.paths).Inspect(id)
	switch {
	case err != nil:
		it.State = "unknown"
		it.Reason = featureError(err)
	case s.Installed:
		it.State = "found"
		it.Version = s.Version
		it.Path = s.Path
	default:
		it.State = "not_found"
	}
	return it
}

// featurePlan uses the same registry validation for explicit commands,
// portable pins, and newly selected transitive providers.
func (l *local) featurePlan(id string, f Feature) (Item, error) {
	it := Item{ID: "feature:" + id, Via: "registry", Desired: f.Version, SourceSHA256: f.owner()}
	manifestPath := filepath.Join(l.snap.Root, f.Manifest)
	registry := Registry(l.paths)
	if f.pin != nil {
		it.Via = f.pin.Marketplace + "/" + id
		manifestPath = filepath.Join(l.work, "plugin-"+id+".json")
		registry.Published = true
		data, err := json.Marshal(features.Document{Schema: f.pin.Schema, Manifest: f.pin.Plugin.Manifest})
		if err != nil {
			return it, err
		}
		if err = os.WriteFile(manifestPath, data, 0600); err != nil {
			return it, err
		}
	}
	plan, err := registry.Plan(manifestPath, id, f.Version)
	if err != nil {
		return blocked(it, featureError(err)), nil
	}
	l.fingerprints[it.ID] = plan.ManifestSHA256 + f.owner()
	l.manifests[id] = plan
	it.Version = plan.Current.Version
	it.State, it.Action = "ready", "noop"
	if plan.Changed {
		it.State, it.Action = "pending", "install"
	}
	return it, nil
}

func (l *local) reusePlugin(ctx context.Context, id string, state dependencyState) Item {
	rec := state.records[id]
	it := Item{ID: "feature:" + id, Via: rec.Marketplace + "/" + id, SourceSHA256: rec.Owner, Desired: rec.Version, Version: rec.Version, State: "ready", Action: "noop"}
	status, err := Registry(l.paths).Inspect(id)
	if err != nil || status != state.statuses[id] {
		return blocked(it, dependencies.Unknown)
	}
	if _, err = runtimeEnv(ctx, l.paths, rec); err != nil {
		return blocked(it, "dependency_runtime_unavailable")
	}
	return it
}

func (l *local) features(ctx context.Context) (map[string]Item, map[string]bool, error) {
	items := map[string]Item{}
	needed := map[string]bool{}
	for _, t := range l.directTools {
		needed[t.Tool] = true
	}
	l.graphBlocked = false
	l.resolution = dependencies.Result{}
	if l.feature != "" {
		if f, ok := l.cfg.Features[l.feature]; !ok || f.Mode == "ignore" {
			return nil, nil, errors.New("feature not enabled in this environment")
		}
	}
	l.cfg.Features = maps.Clone(l.cfg.Features)
	roots := dependencies.Snapshot{}
	for _, id := range sortedKeys(l.cfg.Features) {
		f := l.cfg.Features[id]
		if f.Mode == "ignore" || l.feature != "" && l.feature != id {
			continue
		}
		if f.Mode == "observe" {
			items[id] = l.observePlugin(id)
			continue
		}
		it, err := l.featurePlan(id, f)
		if err != nil {
			return nil, nil, err
		}
		items[id] = it
		if plan, ok := l.manifests[id]; ok {
			roots[id] = dependencies.Release{ManagerProtocol: plan.Capabilities.ManagerVersion(), Version: f.Version, Source: f.owner(), Manifest: plan.DeclarationSHA256, Requirements: plan.RequiresPlugins}
		}
	}
	if len(roots) == 0 && len(l.consumers) == 0 {
		return items, needed, ctx.Err()
	}
	state, issue := readDependencyState(l.paths)
	if issue.Reason != "" {
		for id := range roots {
			it := blocked(items[id], issue.Reason)
			it.DependencyPath = issue.Path
			items[id] = it
		}
		if len(l.consumers) > 0 {
			return nil, nil, errors.New(issue.Reason)
		}
		l.graphBlocked = true
		return items, needed, ctx.Err()
	}
	l.livePlugins = state.active
	l.fingerprints["plugin:active"] = state.digest()
	pool, err := l.resolvePlugins(state.active, roots)
	if err != nil {
		return nil, nil, err
	}
	res := l.resolution
	after := maps.Clone(state.active)
	maps.Copy(after, res.Releases)
	impact := dependencies.NewIndex(after)
	// Remote replies are capped at 1 MiB. Reserve most of it for the
	// selected items, tool diagnostics and their actual declarations.
	budget := (384 << 10) / max(1, len(res.Releases)+len(res.Issues))
	for _, id := range sortedKeys(res.Releases) {
		v := res.Releases[id]
		it, root := items[id]
		if !root || it.State == "found" || it.State == "not_found" {
			switch {
			case state.active[id].Same(v):
				it = l.reusePlugin(ctx, id, state)
			case res.Issues[id].Reason != "":
				it = Item{ID: "feature:" + id, Version: state.active[id].Version, Desired: v.Version}
			default:
				f := l.policy[id]
				if f.pin == nil {
					f = pool.features[id][v.Source]
				}
				if f.pin == nil || f.pin.release().Manifest != v.Manifest {
					return nil, nil, errors.New("unverified plugin candidate")
				}
				l.cfg.Features[id] = f
				it, err = l.featurePlan(id, f)
				if err != nil {
					return nil, nil, err
				}
			}
		}
		if pin := l.policy[id].pin; pin != nil {
			it.Pinned = pin.Plugin.Version
			it.PinnedSourceSHA256 = pin.SourceSHA256
		}
		if prior := state.active[id].Source; prior != v.Source {
			it.ActiveSourceSHA256 = prior
		}
		it.SourceSHA256 = v.Source
		it.RequiresPlugins = v.Requirements
		it.EnabledOptional = v.Enabled
		for _, dep := range v.Selected() {
			it.Requires = append(it.Requires, "plugin:"+dep.ID)
		}
		if plan, ok := l.manifests[id]; ok {
			for _, r := range plan.Requires {
				if r.Phase != "setup" && r.Phase != "run" {
					continue
				}
				needed[r.Tool] = true
				if !slices.Contains(it.Requires, "tool:"+r.Tool) {
					it.Requires = append(it.Requires, "tool:"+r.Tool)
				}
			}
		}
		slices.Sort(it.Requires)
		it.Usage = impact.WhyWithin(id, state.active[id], v, false, budget)
		if it.State == "blocked" {
			l.graphBlocked = true
		}
		items[id] = it
	}
	for _, id := range sortedKeys(res.Issues) {
		issue := res.Issues[id]
		it := items[id]
		if it.ID == "" {
			it.ID = "feature:" + id
			it.Version = state.active[id].Version
			it.Usage = impact.WhyWithin(id, state.active[id], dependencies.Release{}, false, budget)
		}
		it.DependencyPath = issue.Path
		if issue.Reason == dependencies.SourceRequired {
			it.Candidates = pool.names(id)
		}
		items[id] = blocked(it, issue.Reason)
		l.graphBlocked = true
	}
	// The preview must not advertise a consumer as installable if another
	// member of its required graph could not be resolved.
	if l.graphBlocked {
		for id := range roots {
			if items[id].State != "blocked" {
				items[id] = blocked(items[id], dependencies.Missing)
			}
		}
	}
	return items, needed, ctx.Err()
}
