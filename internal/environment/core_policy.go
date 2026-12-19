package environment

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/coretools"
)

// CorePolicy contains only version constraints. An environment never chooses
// the installer, executable path, download host or command arguments.
type CorePolicy struct {
	Versions map[string]string `toml:"versions,omitempty"`
}

func (l *local) observeCore(ctx context.Context, report *Report) {
	m := CoreManager{Paths: l.paths}
	for _, name := range sortedKeys(l.cfg.Core.Versions) {
		if name == "brew" && runtime.GOOS != "darwin" {
			continue
		}
		if name == "mise" {
			// The environment already checked its own mise runtime.
			if i := slices.IndexFunc(report.Items, func(it Item) bool { return it.ID == "tool:mise" }); i >= 0 {
				it := &report.Items[i]
				if it.State == "ready" {
					it.Desired = l.cfg.Core.rule(name)
					if reason := coreDrift(it.Version, it.Desired); reason != "" {
						it.State, it.Action, it.Reason = "found", "review", reason
						report.Reason = "review_core_versions"
					}
				}
				continue
			}
		}
		row := m.plan(ctx, CoreRequest{Action: "status", Tool: name}, l.cfg.Core, name).Row
		it := Item{ID: "core:" + name, State: "ready", Action: "noop", Version: row.Current, Desired: row.Policy, Via: row.Source, Path: row.Path, Conflict: row.Conflict, System: row.System}
		if row.Action != "noop" {
			it.State, it.Action, it.Reason = "found", "review", row.Reason
			if row.Current == "" {
				it.State = "unknown"
			}
			report.Reason = "review_core_versions"
			if row.Conflict != nil {
				it = blocked(it, row.Reason)
				report.Reason = "resolve_conflicts_first"
			}
		}
		report.Items = append(report.Items, it)
	}
}

func (p CorePolicy) validate() error {
	for tool, rule := range p.Versions {
		if !coretools.IsCore(tool) {
			return errors.New("unknown tool in core.versions")
		}
		if rule == "latest" {
			continue
		}
		version, minimum := strings.CutPrefix(rule, ">=")
		if !coretools.Version(version) || tool == "brew" && !minimum {
			return fmt.Errorf("invalid core version for %s, use X.Y.Z, >=X.Y.Z or latest (brew supports minimum or latest only)", tool)
		}
		if tool == "mise" && coretools.Compare(version, mise.Version) < 0 {
			return fmt.Errorf("core mise version must be at least %s", mise.Version)
		}
	}
	return nil
}
func (p CorePolicy) rule(tool string) string {
	if rule := p.Versions[tool]; rule != "" && rule != "latest" {
		return rule
	}
	if tool == "mise" {
		return ">=" + mise.Version
	}
	return "latest"
}

func corePolicy(ctx context.Context, p config.Paths) (CorePolicy, string, error) {
	b, err := optionalBinding(p)
	if err != nil || b.Schema == 0 {
		return CorePolicy{}, "", err
	}
	s, err := OpenSnapshot(ctx, p, b, "")
	if err != nil {
		return CorePolicy{}, "", err
	}
	defer s.Close()
	cfg, err := Load(s)
	return cfg.Core, s.Revision, err
}

func coreDrift(version, policy string) string {
	if policy == "latest" {
		return ""
	}
	if floor, ok := strings.CutPrefix(policy, ">="); ok {
		if coretools.Compare(version, floor) < 0 {
			return "below_minimum"
		}
	} else if policy != version {
		return "pin_mismatch"
	}
	return ""
}
