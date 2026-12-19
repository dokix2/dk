package environment

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/dependencies"
	"github.com/dokix2/dk/internal/features"
)

type PluginUsage struct {
	DependencyPath []string `json:"dependency_path,omitempty"`
	Schema         int      `json:"schema"`
	ID             string   `json:"id"`
	State          string   `json:"state"`
	Reason         string   `json:"reason,omitempty"`
	Installed      bool     `json:"installed"`
	Version        string   `json:"version,omitempty"`
	SourceSHA256   string   `json:"source_sha256,omitempty"`
	dependencies.Usage
}

// WhyPlugin is a local, read-only query. It works without an environment,
// a registered marketplace or a network connection.
func WhyPlugin(p config.Paths, name string) (PluginUsage, error) {
	if !ValidFeatureName(name) {
		return PluginUsage{}, errors.New("expected an unqualified plugin ID")
	}
	out := PluginUsage{Schema: Schema, ID: name, State: "ok"}
	state, issue := readDependencyState(p)
	if issue.Reason != "" {
		out.State, out.Reason, out.DependencyPath = "blocked", issue.Reason, issue.Path
		return out, nil
	}
	v := state.active[name]
	out.Version, out.SourceSHA256, out.Installed = v.Version, v.Source, v.Version != ""
	verified := v
	if out.Installed {
		if s, e := Registry(p).Inspect(name); e != nil || s != state.statuses[name] {
			out.State, out.Reason = "blocked", dependencies.Unknown
			verified = dependencies.Release{}
		}
	}
	out.Usage = dependencies.NewIndex(state.active).Why(name, v, verified, false)
	if !out.Installed && out.Total > 0 {
		out.State, out.Reason = "blocked", dependencies.Missing
	}
	return out, nil
}

type FeatureChange struct {
	EnabledOptional  []string `json:"enabled_optional,omitempty"`
	PreviousOptional []string `json:"previous_optional,omitempty"`
	Change
	Before         features.Status  `json:"before"`
	Active         *features.Status `json:"active,omitempty"`
	State          string           `json:"state"`
	Reason         string           `json:"reason,omitempty"`
	DependencyPath []string         `json:"dependency_path,omitempty"`
	dependencies.Usage
}

func (r *FeatureChange) hold(issue dependencies.Issue) {
	r.Action = "hold"
	r.State = "blocked"
	r.Reason = issue.Reason
	r.DependencyPath = issue.Path
}

// The approval covers the active and previous hashes, the full incoming
// dependency graph and the previous release's own outgoing requirements.
func reviewFeatureChange(ctx context.Context, p config.Paths, status features.Status, op string) FeatureChange {
	id := status.ID
	r := FeatureChange{Change: Change{Schema: Schema, Action: op, Target: id, Detail: status.Version}, Before: status, State: "changes"}
	r.Before.Path = "" // File paths are not part of lifecycle responses.
	state, issue := readDependencyState(p)
	var previous execEntry
	if status.Previous != "" {
		var e error
		previous, e = readExec(p, id, status.Previous, status.PreviousSHA256)
		if e != nil || previous.info == nil {
			issue = dependencies.Issue{Reason: dependencies.Unknown, Path: []string{"plugin:" + id}}
		}
	}
	if issue.Reason != "" {
		r.hold(issue)
	} else if state.statuses[id] != status {
		r.hold(dependencies.Issue{Reason: dependencies.Unknown})
	} else {
		current := state.active[id]
		next := dependencies.Release{}
		var candidate *dependencies.Release
		if op == "rollback" {
			next = previous.release()
			candidate = &next
		}
		r.Usage = dependencies.NewIndex(state.active).Why(id, current, next, op == "remove")
		if issue := dependencies.CheckChange(state.active, id, candidate); issue.Reason != "" {
			r.hold(issue)
		} else if op == "rollback" {
			switch {
			case current.Source != next.Source:
				r.hold(dependencies.Issue{Reason: dependencies.SourceConflict})
			case !slices.Equal(current.Enabled, next.Enabled):
				r.EnabledOptional, r.PreviousOptional = current.Enabled, next.Enabled
				r.hold(dependencies.Issue{Reason: dependencies.OptionalSelection})
			default:
				target, e := Registry(p).Previous(status)
				if e != nil {
					r.hold(dependencies.Issue{Reason: dependencies.Unknown})
				} else if _, e = executionEnv(ctx, p, target); e != nil {
					r.hold(dependencies.Issue{Reason: dependencies.Missing})
				}
			}
		}
	}
	r.PlanID = digestJSON([]any{"plugin." + op, Schema, status, state.digest(), previous.execution, r.Reason, r.DependencyPath})
	return r
}

func ChangeFeature(ctx context.Context, p config.Paths, name, op string, q Request) (FeatureChange, error) {
	var r FeatureChange
	if !ValidFeatureName(name) || op != "remove" && op != "rollback" {
		return r, errors.New("expected an installed command and remove or rollback")
	}
	if q.Yes {
		unlock, err := Lock(p)
		if err != nil {
			return r, err
		}
		defer unlock()
	}
	status, err := Registry(p).Inspect(name)
	if err != nil {
		// An unreadable or modified active release is not an empty registry.
		r.Change = Change{Schema: Schema, Target: name, PlanID: digestJSON([]any{Schema, op, name, dependencies.Unknown})}
		r.hold(dependencies.Issue{Reason: dependencies.Unknown, Path: []string{"plugin:" + name}})
		if q.PlanID != "" && (!q.Yes || r.PlanID != q.PlanID) {
			return r, ErrPlanChanged
		}
		return r, nil
	}
	if !status.Installed {
		return r, fmt.Errorf("feature %q is not installed", name)
	}
	if op == "rollback" && status.Previous == "" {
		return r, errors.New("no previous release available")
	}
	r = reviewFeatureChange(ctx, p, status, op)
	if err = ctx.Err(); err != nil {
		return r, err
	}
	if q.PlanID != "" && (!q.Yes || q.PlanID != r.PlanID) {
		return r, fmt.Errorf("%w, preview again before applying", ErrPlanChanged)
	}
	if r.State == "blocked" {
		return r, nil
	}
	err = r.apply(q, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if op == "remove" {
			return removeLocked(p, status)
		}
		next, err := Registry(p).RollbackChecked(name, func(s features.Status) error {
			if s.Version != status.Previous || s.SHA256 != status.PreviousSHA256 || s.Previous != status.Version || s.PreviousSHA256 != status.SHA256 {
				return features.ErrStalePlan
			}
			_, err := executionEnv(ctx, p, s)
			return err
		})
		if err == nil {
			next.Path = ""
			r.Active = &next
		}
		return err
	})
	if r.Applied {
		r.State = "ok"
	}
	return r, err
}
