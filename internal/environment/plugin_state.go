package environment

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/dependencies"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/pluginspec"
)

// dependencyState is a per-request snapshot. The active pointers and their
// verified execution records are the only authority on current consumers.
type dependencyState struct {
	active        dependencies.Snapshot
	records       map[string]execution
	statuses      map[string]features.Status
	resourcesHash string
}

func readDependencyState(p config.Paths) (dependencyState, dependencies.Issue) {
	state := dependencyState{active: dependencies.Snapshot{}, records: map[string]execution{}, statuses: map[string]features.Status{}}
	statuses, err := Registry(p).Selections()
	if err != nil {
		return state, dependencies.Issue{Reason: dependencies.Unknown}
	}
	for _, s := range statuses {
		entry, err := readExec(p, s.ID, s.Version, s.SHA256)
		if err != nil || entry.info == nil {
			return state, dependencies.Issue{Reason: dependencies.Unknown, Path: []string{"plugin:" + s.ID}}
		}
		state.active[s.ID] = entry.release()
		state.records[s.ID] = entry.execution
		state.statuses[s.ID] = s
	}
	records, err := loadResources(p)
	if err != nil {
		return state, dependencies.Issue{Reason: dependencies.Unknown}
	}
	if len(records.Active)+len(records.Pending) > 0 {
		state.resourcesHash = digestJSON([]any{records.Active, records.Pending})
		for id, r := range records.Protected() {
			state.active[id] = r.Consumer(true)
		}
	}
	jobs, err := (ScheduleStore{Paths: p}).All()
	if err != nil {
		return state, dependencies.Issue{Reason: dependencies.Unknown}
	}
	for _, r := range jobs {
		if r.Grant == nil {
			continue
		}
		j := r.Grant.Job
		state.active["schedule:"+r.ID] = dependencies.Release{
			Version: j.Version, Manifest: r.Grant.Scope,
			Providers:    map[string]string{j.Plugin: j.Source},
			Requirements: []pluginspec.Requirement{{ID: j.Plugin, From: "schedule", Exact: j.Version}},
		}
	}
	return state, dependencies.Issue{}
}

func (s dependencyState) digest() string {
	// Includes all edges, even when the report truncates a long list of users.
	return digestJSON([]any{s.statuses, s.records, s.resourcesHash, s.active})
}

func dependencyError(issue dependencies.Issue) error {
	if issue.Reason == "" {
		return nil
	}
	if len(issue.Path) == 0 {
		return fmt.Errorf("%w: %s", features.ErrConflict, issue.Reason)
	}
	return fmt.Errorf("%w: %s (%s)", features.ErrConflict, issue.Reason, strings.Join(issue.Path, " -> "))
}

// Inspect only the dependencies reachable from the requested command. Do not
// scan other installations, read a marketplace or invoke a plugin on dispatch.
// The caller has verified (or is about to activate) the root executable.
func checkProviders(ctx context.Context, p config.Paths, id string, root execution) error {
	_, err := verifiedProviders(ctx, p, id, root)
	return err
}

// Return precisely the graph checked for this execution. Unrelated plugin
// updates must not invalidate an approved call.
func verifiedProviders(ctx context.Context, p config.Paths, id string, root execution) (dependencies.Snapshot, error) {
	if len(root.RequiresPlugins) == 0 {
		return nil, nil
	}
	active := dependencies.Snapshot{id: root.release()}
	queue := []string{id}
	registry := Registry(p)
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		user := queue[0]
		queue = queue[1:]
		for _, req := range active[user].Selected() {
			if _, seen := active[req.ID]; seen {
				continue
			}
			status, err := registry.Inspect(req.ID)
			if err != nil || !status.Installed {
				return nil, dependencyError(dependencies.Issue{Reason: dependencies.Missing, Path: []string{"plugin:" + user, "plugin:" + req.ID}})
			}
			rec, err := readExec(p, req.ID, status.Version, status.SHA256)
			if err != nil || rec.info == nil {
				return nil, dependencyError(dependencies.Issue{Reason: dependencies.Unknown, Path: []string{"plugin:" + req.ID}})
			}
			if _, err = runtimeEnv(ctx, p, rec.execution); err != nil {
				return nil, fmt.Errorf("plugin:%s: %w", req.ID, err)
			}
			active[req.ID] = rec.release()
			queue = append(queue, req.ID)
		}
	}
	return active, dependencyError(dependencies.Check(active, id))
}

func (l *local) verifyActivation(ctx context.Context, id string, rec execution) error {
	state, issue := readDependencyState(l.paths)
	if issue.Reason != "" {
		return dependencyError(issue)
	}
	next := rec.release()
	if !l.resolution.Releases[id].Same(next) || !maps.EqualFunc(l.livePlugins, state.active, dependencies.Release.Same) {
		return features.ErrStalePlan
	}
	return checkProviders(ctx, l.paths, id, rec)
}

type PluginSource struct {
	ID          string `json:"id"`
	Marketplace string `json:"marketplace"`
}

// PluginOptions applies to one explicitly selected command. A nil selection
// preserves enabled edges. An explicit empty selection turns them all off.
type PluginOptions struct {
	EnabledOptional []string       `json:"enabled_optional,omitempty"`
	Sources         []PluginSource `json:"sources,omitempty"`
}

func (o PluginOptions) Validate() error {
	if len(o.EnabledOptional) > 32 || !distinct(o.EnabledOptional, features.ValidCommand) || len(o.Sources) > 512 {
		return errors.New("invalid plugin options")
	}
	seen := map[string]bool{}
	for _, source := range o.Sources {
		if seen[source.ID] {
			return errors.New("choose only one marketplace per plugin")
		}
		seen[source.ID] = true
		if !features.ValidCommand(source.ID) || !features.ValidID(source.Marketplace) {
			return errors.New("expected a plugin ID and a registered marketplace alias")
		}
	}
	return nil
}

func (l *local) featureOrder(items map[string]Item) []string {
	order := slices.Clone(l.resolution.Order)
	seen := make(map[string]bool, len(order))
	for _, id := range order {
		seen[id] = true
	}
	for _, id := range sortedKeys(items) {
		if !seen[id] {
			order = append(order, id)
		}
	}
	return order
}
