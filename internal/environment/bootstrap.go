package environment

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/dokix2/dk/internal/adapters/githubcli"
	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/coretools"
)

// CoreInstaller can provision a fixed tool via the method shown in the plan.
// It never receives a source URL, environment manifest or shell command.
type CoreInstaller interface {
	Method(tool string) string
	Install(ctx context.Context, tool, method string) error
}

type corePreflight interface{ CheckInstall(method string) error }

type SetupOptions struct {
	Source       Source
	Core, GitHub bool
	Installer    CoreInstaller
}

type coreSetup struct {
	system    string
	inspect   func(context.Context, string) Item
	installer CoreInstaller
	shell     bool
}

// Setup handles first use locally. Fleet requests and feature-specific applies
// must never turn a missing binding into permission to install system packages.
func Setup(ctx context.Context, p config.Paths, q Request, opts SetupOptions) (Report, error) {
	shell := false
	if runtime.GOOS == "darwin" {
		git := coretools.Native.Expected(p.Home, "git")
		shell = !coretools.VisibleAfterInstall(git, coretools.OnPath("git")) || !coretools.VisibleAfterInstall(filepath.Join(p.Home, ".local/bin/dk"), coretools.OnPath("dk"))
	}
	c := coreSetup{system: runtime.GOOS, installer: opts.Installer, shell: shell}
	c.inspect = func(ctx context.Context, name string) Item {
		it := probeCoreWithPath(ctx, p, name, shell)
		if !shell && it.State == "not_found" && !coretools.VisibleAfterInstall(it.Global, coretools.OnPath(name)) {
			inv := coretools.Native.Discover(p.Home, p.Data, name)
			return conflictItem(it, p, name, "activate_path_before_install", inv)
		}
		return it
	}
	return c.setup(ctx, p, q, opts)
}

func (c coreSetup) setup(ctx context.Context, p config.Paths, q Request, opts SetupOptions) (Report, error) {
	if err := q.Validate(); err != nil {
		return Report{}, err
	}
	if q.Action != "setup" {
		return Report{}, errors.New("expected setup")
	}
	src := opts.Source
	from := src.From != ""
	if !from && (src.As != "" || src.Environment != "" || src.Replace) {
		return Report{}, errors.New("--as, --environment and --replace require --from")
	}
	if from && opts.Core {
		return Report{}, errors.New("--core cannot be combined with --from")
	}
	choosing := q.With != "" || (q.Picker != nil && !q.AutoPick)
	if choosing && !from && (opts.Core || opts.GitHub) {
		return Report{}, errors.New("optional packages require an environment. Prepare core tools separately")
	}
	if q.Feature != "" || q.All || q.Machine != "" || q.Expect != "" || len(q.Select) > 0 || len(q.Targets) > 0 {
		if from {
			if len(q.Select) > 0 || len(q.Targets) > 0 {
				return Report{}, errors.New("bind the environment before choosing machines or individual items")
			}
			return Report{}, errors.New("--from only sets up this computer, use --as for its inventory name")
		}
		if opts.Core || opts.GitHub {
			return Report{}, errors.New("--core and --github only prepare this computer")
		}
		return Execute(ctx, p, q)
	}
	// An explicit core-only request does not even need readable profile
	// metadata. Implicit setup must distinguish corrupt data from a new host.
	explicit := !from && (opts.Core || opts.GitHub)
	var old, target Binding
	var err error
	if !explicit {
		old, err = optionalBinding(p)
		if err != nil {
			return Report{}, err
		}
		if !from && old.Schema != 0 {
			return Execute(ctx, p, q)
		}
		if !from && choosing {
			return Report{}, errors.New("optional packages require a bound environment or --from")
		}
	}
	if from {
		target, err = prepareSource(src, old)
		if err != nil {
			return Report{}, err
		}
	} else if q.Revision != "" {
		return Report{}, errors.New("--revision requires an environment")
	}
	_, github := githubcli.Repository(target.Origin)
	prep := q
	if choosing {
		// The catalog isn't available until core is ready. An unknown name
		// or a canceled picker must never authorize a partial bootstrap.
		prep.Yes = false
	}
	r, changed, err := c.prepare(ctx, p, prep, old, target, github || opts.GitHub, explicit)
	if err != nil || !from {
		return r, err
	}
	if choosing && r.State != "ok" {
		r.Reason = "optional_requires_core"
		if q.Yes {
			return r, errors.New("prepare core tools before selecting optional packages. Run dk setup --core first")
		}
		return r, nil
	}
	// A plan ID never authorizes changes that were hidden behind a missing
	// dependency. A plain --yes requests the complete first-time setup.
	if r.State != "ok" || changed && q.PlanID != "" {
		r.Reason = "environment_pending"
		return r, nil
	}
	env, err := setupFrom(ctx, p, old, target, q)
	if changed {
		if err != nil {
			return Report{}, fmt.Errorf("core tools ready, environment setup failed: %w", err)
		}
		installed := slices.DeleteFunc(r.Items, func(it Item) bool {
			return it.Action != "install" && it.Action != "configure" || slices.ContainsFunc(env.Items, func(row Item) bool { return row.ID == it.ID })
		})
		env.Items = append(installed, env.Items...)
	}
	return env, err
}

func (c coreSetup) item(ctx context.Context, name string) Item {
	it := c.inspect(ctx, name)
	it.ID = "core:" + name
	it.Desired = "present"
	if name == "mise" {
		it.Desired = ">=" + mise.Version
		if it.State == "found" {
			if _, err := mise.CheckVersion(it.Version); err != nil {
				return blocked(it, "mise_unsupported")
			}
		}
	}
	switch {
	case it.State == "found":
		it.State, it.Action = "ready", "noop"
	case it.State == "not_found" || name == "git" && it.Reason == "apple_tool_stub":
		it.Via = ""
		if c.installer != nil {
			it.Via = c.installer.Method(name)
		}
		if it.Via == "" {
			return blocked(it, "no_supported_installer")
		}
		it.State, it.Action, it.Reason, it.Path = "pending", "install", "", ""
		if it.Via == "brew" {
			it.Requires = []string{"core:brew"}
		}
	default:
		// Unknown versions, shims and failing executables are not absence.
		return blocked(it, it.Reason)
	}
	return it
}

func (c coreSetup) prepare(ctx context.Context, p config.Paths, q Request, old, target Binding, github, explicit bool) (Report, bool, error) {
	if q.Yes {
		unlock, err := Lock(p)
		if err != nil {
			return Report{}, false, err
		}
		defer unlock()
		if !explicit {
			current, err := optionalBinding(p)
			if err != nil || current != old {
				return Report{}, false, errors.New("environment binding changed, plan again")
			}
		}
	}
	tools := []string{"git", "mise"}
	if c.system == "darwin" {
		tools = append([]string{"brew"}, tools...)
	}
	if github {
		tools = append(tools, "gh")
	}
	r := newReport("setup")
	r.Scope, r.DKVersion = "core", q.DKVersion
	for _, name := range tools {
		r.Items = append(r.Items, c.item(ctx, name))
	}
	if err := ctx.Err(); err != nil {
		return Report{}, false, err
	}
	var edits []shellEdit
	var stamps []string
	shellBlocked := false
	if c.shell {
		edits = profileEdits(p)
		for _, e := range edits {
			if e.item.State == "blocked" {
				shellBlocked = true
			}
			r.Items = append(r.Items, e.item)
			stamps = append(stamps, e.digest())
		}
	}
	data, _ := json.Marshal([]any{Schema, r.Scope, r.Platform, q.DKVersion, old, target, q.Revision, r.Items, stamps})
	r.PlanID = fmt.Sprintf("%x", sha256.Sum256(data))
	summarize(&r)
	if r.State == "ok" && target.Schema != 0 {
		// --plan-id belongs to the environment in this case.
		return r, false, nil
	}
	if q.PlanID != "" && r.PlanID != q.PlanID {
		return Report{}, false, fmt.Errorf("core %w, preview dk setup again", ErrPlanChanged)
	}
	if !q.Yes || r.State == "ok" || hasConflict(r.Items) || shellBlocked {
		return r, false, nil
	}
	if check, ok := c.installer.(corePreflight); ok {
		for _, item := range r.Items {
			if item.State == "pending" && item.Action == "install" {
				if err := check.CheckInstall(item.Via); err != nil {
					return r, false, err
				}
			}
		}
	}
	changed := false
	ready := map[string]bool{}
	for n, it := range r.Items {
		if err := ctx.Err(); err != nil {
			return r, changed, err
		}
		if it.State == "pending" {
			if hasConflict(r.Items) {
				break
			}
			if slices.ContainsFunc(it.Requires, func(id string) bool { return !ready[id] }) {
				it = blocked(it, "dependency_unavailable")
			} else if it.Action == "configure" {
				it = edits[n-len(tools)].apply(ctx, p.Home)
				changed = changed || it.State == "ready"
			} else {
				it = c.apply(ctx, it)
				changed = changed || it.Action == "install"
			}
		}
		ready[it.ID] = it.State == "ready"
		r.Items[n] = it
	}
	summarize(&r)
	return r, changed, ctx.Err()
}

func (c coreSetup) apply(ctx context.Context, it Item) Item {
	name := strings.TrimPrefix(it.ID, "core:")
	// The preceding installer may have created a tool or changed its ownership.
	now := c.item(ctx, name)
	if now.Conflict != nil || now.State == "ready" {
		return now
	}
	if now.State != "pending" || now.Via != it.Via {
		return blocked(now, "tool_changed")
	}
	if err := c.installer.Install(ctx, name, it.Via); err != nil {
		return failed(it, "install_failed")
	}
	now = c.item(ctx, name)
	// A newly installed tool may fail on first launch. Retry the read only,
	// never the installation, and keep the final cause if validation fails.
	transient := func(i Item) bool { return i.Reason == "timeout" || i.Reason == "probe_failed" }
	if transient(now) && ctx.Err() == nil {
		now = c.item(ctx, name)
	}
	if transient(now) {
		return failed(it, now.Reason)
	}
	if now.Conflict != nil {
		return now
	}
	if now.State != "ready" {
		return failed(it, "verification_failed")
	}
	now.Action, now.Via = "install", it.Via
	return now
}
