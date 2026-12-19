package environment

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/coretools"
)

// Keep discovery read-only. An installer may update only the reviewed
// global executable, through its owner.
type CoreVersionSource interface {
	Resolve(context.Context, string, string) (coretools.Release, error)
}
type CoreVersionInstaller interface {
	Upgrade(context.Context, string, string, coretools.Release) error
}
type CoreManager struct {
	Paths     config.Paths
	Source    CoreVersionSource
	Installer CoreVersionInstaller
}
type CoreRequest struct {
	Action, Tool, Version, PlanID, DKVersion string
	Yes                                      bool
}
type CoreVersion struct {
	Conflict *Conflict `json:"conflict,omitempty"`
	System   []string  `json:"system_paths,omitempty"`
	Tool     string    `json:"tool"`
	Current  string    `json:"current,omitempty"`
	Path     string    `json:"path,omitempty"`
	Source   string    `json:"source,omitempty"`
	Policy   string    `json:"policy,omitempty"`
	Latest   string    `json:"latest,omitempty"`
	Target   string    `json:"target,omitempty"`
	Action   string    `json:"action"`
	Reason   string    `json:"reason,omitempty"`
}
type CoreReport struct {
	Schema   int           `json:"schema"`
	Action   string        `json:"action"`
	Platform string        `json:"platform"`
	Revision string        `json:"revision,omitempty"`
	State    string        `json:"state"`
	PlanID   string        `json:"plan_id,omitempty"`
	Items    []CoreVersion `json:"items"`
}

type coreStep struct {
	Row     CoreVersion
	Release coretools.Release
}

func (q CoreRequest) validate() error {
	switch q.Action {
	case "status", "outdated":
		if q.Yes || q.PlanID != "" {
			return errors.New("status and outdated are read-only")
		}
	case "update":
	default:
		return errors.New("expected core status, outdated or update")
	}
	if q.Tool != "" && !coretools.IsCore(q.Tool) {
		return errors.New("expected git, gh, mise or brew")
	}
	if q.Tool == "brew" && runtime.GOOS != "darwin" {
		return errors.New("dk manages Homebrew only on macOS")
	}
	if q.Version != "" && (q.Action != "update" || !coretools.IsCore(q.Tool) || q.Tool == "brew" || !coretools.Version(q.Version) || q.Tool == "mise" && coretools.Compare(q.Version, mise.Version) < 0) {
		return errors.New("--version needs a supported exact git, gh or mise release")
	}
	if q.PlanID != "" && (!q.Yes || !validSHA256(q.PlanID)) {
		return errors.New("--plan-id requires a valid ID and --yes")
	}
	return nil
}

func (m CoreManager) Run(ctx context.Context, q CoreRequest) (CoreReport, error) {
	if err := q.validate(); err != nil {
		return CoreReport{}, err
	}
	if q.Yes {
		unlock, err := Lock(m.Paths)
		if err != nil {
			return CoreReport{}, err
		}
		defer unlock()
	}
	r := CoreReport{Schema: Schema, Platform: Platform, Action: q.Action, State: "ok"}
	var policy CorePolicy
	var err error
	policy, r.Revision, err = corePolicy(ctx, m.Paths)
	if err != nil {
		return r, err
	}
	if q.Version != "" && coreDrift(q.Version, policy.rule(q.Tool)) != "" {
		return r, errors.New("the requested version conflicts with core.versions")
	}
	tools := []string{"mise", "git", "gh"}
	if runtime.GOOS == "darwin" {
		tools = append(tools, "brew")
	}
	if q.Tool != "" {
		tools = []string{q.Tool}
	}
	steps := make([]coreStep, 0, len(tools))
	for _, name := range tools {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		step := m.plan(ctx, q, policy, name)
		steps = append(steps, step)
	}
	if err := ctx.Err(); err != nil {
		return r, err
	}
	if q.Action == "update" {
		data, _ := json.Marshal([]any{Schema, Platform, q.DKVersion, q.Action, q.Tool, q.Version, r.Revision, steps})
		r.PlanID = fmt.Sprintf("%x", sha256.Sum256(data))
		if q.PlanID != "" && q.PlanID != r.PlanID {
			return CoreReport{}, fmt.Errorf("core update %w, preview it again", ErrPlanChanged)
		}
	}
	hold := false
	for _, s := range steps {
		if s.Row.Action == "blocked" {
			hold = true
		}
	}
	for _, step := range steps {
		row := step.Row
		if err := ctx.Err(); err != nil {
			return r, err
		}
		if q.Yes && row.Action == "update" {
			if hold {
				row.Action, row.Reason = "blocked", "resolve_conflicts_first"
			} else {
				row = m.apply(ctx, step)
			}
		}
		r.Items = append(r.Items, row)
		switch row.Action {
		case "failed", "blocked":
			r.State = "partial"
			hold = true
		case "update", "review":
			if r.State == "ok" {
				r.State = "changes"
			}
		}
	}
	return r, ctx.Err()
}

func (s coreStep) block(reason string) coreStep {
	s.Row.Action, s.Row.Reason = "blocked", reason
	return s
}
func (m CoreManager) conflict(s coreStep, reason string) coreStep {
	row := &s.Row
	inv := coretools.Native.Discover(m.Paths.Home, m.Paths.Data, row.Tool)
	row.Conflict = conflict(m.Paths.Home, row.Tool, reason, row.Target, inv)
	return s.block(reason)
}
func (m CoreManager) plan(ctx context.Context, q CoreRequest, policy CorePolicy, name string) coreStep {
	s := coreStep{Row: CoreVersion{Tool: name, Action: "noop", Policy: policy.rule(name)}}
	row := &s.Row
	it := coreProbe(ctx, m.Paths, name)
	row.Source, row.Path, row.Current, row.System = it.Via, it.Path, it.Version, it.System
	if it.Conflict != nil {
		row.Conflict = it.Conflict
		return s.block(it.Reason)
	}
	if it.State == "not_found" {
		if name == "gh" && q.Tool == "" && policy.Versions[name] == "" {
			row.Action, row.Reason = "skip", "optional"
			return s
		}
		row.Action, row.Reason = "review", "setup_required"
		if q.Action == "update" {
			return s.block(row.Reason)
		}
		return s
	}
	if it.State != "found" || !coretools.Version(row.Current) {
		if it.Reason != "" {
			return s.block(it.Reason)
		}
		return s.block("unrecognized_version")
	}
	pin := q.Version
	if pin == "" && coretools.Version(row.Policy) {
		pin = row.Policy
	}
	row.Target = pin
	if q.Action == "status" {
		if reason := coreDrift(row.Current, row.Policy); reason != "" {
			row.Action, row.Reason = "review", reason
			if reason == "pin_mismatch" && coretools.Compare(row.Current, row.Policy) > 0 {
				return m.conflict(s, "downgrade_requires_review")
			}
		}
		return s
	}
	if q.Action == "update" && pin == row.Current {
		row.Reason = "pinned"
		return s
	}
	if pin != "" && coretools.Compare(row.Current, pin) > 0 && q.Action == "update" {
		return m.conflict(s, "downgrade_requires_review")
	}
	if row.Source == "system" {
		if pin != "" && pin != row.Current || coreDrift(row.Current, row.Policy) != "" {
			return m.conflict(s, "system_package_required")
		}
		row.Action, row.Reason = "skip", "system_package_manager"
		return s
	}
	if m.Source == nil {
		return s.block("lookup_unavailable")
	}
	query := pin
	if q.Action == "outdated" {
		query = ""
	}
	release, err := m.Source.Resolve(ctx, name, query)
	if err != nil || !coretools.Version(release.Version) {
		return s.block("lookup_failed")
	}
	s.Release = release
	if query == "" || row.Source == "homebrew" {
		row.Latest = release.Version
	}
	if row.Target == "" {
		row.Target = release.Version
	}
	if row.Target == row.Current {
		if pin != "" {
			row.Reason = "pinned"
		}
		return s
	}
	if row.Target != release.Version {
		return m.conflict(s, "version_unavailable")
	}
	if coreDrift(row.Target, row.Policy) != "" {
		return m.conflict(s, "no_compatible_release")
	}
	if coretools.Compare(row.Current, row.Target) > 0 {
		row.Reason = "newer_than_candidate"
		return s
	}
	if release.Pinned {
		return m.conflict(s, "manager_pin")
	}
	row.Action = "update"
	if name == "brew" {
		row.Reason = "brew_update_includes_metadata"
	}
	return s
}

func (m CoreManager) apply(ctx context.Context, step coreStep) CoreVersion {
	row := step.Row
	fail := func(reason string) CoreVersion { row.Action, row.Reason = "failed", reason; return row }
	check := func() Item { return coreProbe(ctx, m.Paths, row.Tool) }
	now := check()
	if now.Conflict != nil {
		row.Conflict = now.Conflict
		return fail(now.Reason)
	}
	if now.State != "found" || now.Path != row.Path || now.Via != row.Source || now.Version != row.Current {
		return fail("tool_changed")
	}
	if m.Installer == nil || row.Target != step.Release.Version {
		return fail("invalid_release")
	}
	if err := m.Installer.Upgrade(ctx, row.Tool, row.Current, step.Release); err != nil {
		return fail("upgrade_failed")
	}
	after := check()
	if after.Conflict != nil {
		row.Current = after.Version
		row.Conflict = after.Conflict
		return fail(after.Reason)
	}
	if after.State != "found" || after.Path != row.Path || after.Via != row.Source || after.Version != row.Target || ctx.Err() != nil {
		if after.Version != "" {
			row.Current = after.Version
		}
		return fail("verification_failed")
	}
	row.Current, row.Action, row.Reason = after.Version, "updated", ""
	return row
}
