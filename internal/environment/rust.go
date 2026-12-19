package environment

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/adapters/rustup"
	"github.com/dokix2/dk/internal/coretools"
)

// Unlike regular mise installations, every Rust release points to the same
// proxy directory. rustup owns the compilers, user targets and Cargo tools.
// Only update its default, never retire this directory as a mise release.
type rustDefaults interface {
	Inspect() (rustup.State, error)
	Verify(context.Context, string) error
	SetDefault(context.Context, rustup.State, string) error
}

type rustTransition struct {
	manager rustDefaults
	before  rustup.State
	target  string
}

func (l *local) rustTool(ctx context.Context, u unit, it Item) Item {
	if !coretools.Version(it.Desired) {
		return blocked(it, "rust_requires_exact_version_or_lock")
	}
	manager := rustup.Client{Home: l.paths.Home}
	state, err := manager.Inspect()
	if err != nil {
		reason := "unsupported_rustup_home"
		if errors.Is(err, rustup.ErrProxies) {
			reason = "invalid_rustup_proxies"
		}
		inv := coretools.Native.Discover(l.paths.Home, l.paths.Data, "rustc")
		inv.Owner, inv.Expected = "rustup", filepath.Join(manager.Bin(), "rustc")
		return conflictItem(it, l.paths, "rustc", reason, inv)
	}
	if l.fingerprints != nil {
		l.fingerprints[it.ID] = state.Fingerprint()
	}
	// Verify ownership and PATH before asking the proxies for a version.
	if state.Installed {
		it.Path = filepath.Join(manager.Bin(), "rustc")
	}
	it = l.globalTool(it, "rust", mise.Tool{Path: manager.Bin()})
	if it.State == "blocked" {
		return it
	}
	v, status := selectedRuntime(ctx, u, Item{ID: it.ID, Via: it.Via, Desired: it.Desired, State: "ready", Action: "noop"})
	if status.State == "blocked" {
		return blocked(it, status.Reason)
	}
	if !v.Installed {
		it.State, it.Action = "pending", "install"
	} else {
		if !state.Installed || v.Path != l.distribution("rust", it.Desired).Path {
			return blocked(it, "invalid_rustup_installation")
		}
		// Do not loosen Tool.Executable for a PATH fallback. Both the mise
		// version link and mise which must identify this user's proxy set.
		real, e := filepath.EvalSymlinks(v.Path)
		if e != nil || real != manager.Bin() {
			return blocked(it, "invalid_rustup_installation")
		}
		v.Path = real
		if path, e := u.client.Which(ctx, "rust", "rustc", v); e != nil || path != it.Path {
			return blocked(it, "tool_executable_unavailable")
		}
		if err := manager.Verify(ctx, it.Desired); errors.Is(err, rustup.ErrAbsent) {
			it.State, it.Action = "pending", "install"
		} else if err != nil {
			return blocked(it, "tool_runtime_mismatch")
		} else {
			it.Version = it.Desired
			if !state.Matches(it.Desired) && l.rustChange == nil && it.State == "ready" {
				it.State, it.Action = "pending", "default"
			}
		}
	}
	if it.State == "pending" && !state.Matches(it.Desired) {
		if l.feature != "" {
			return blocked(it, "rust_requires_environment_setup")
		}
		// The preview describes the current default. Once a switch is staged,
		// link verification must compare the verified target on both sides.
		if l.rustChange == nil {
			it.Version = manager.Current(ctx, "rustc")
		}
	}
	return it
}

func (l *local) prepareRust(ctx context.Context, u unit, it Item) Item {
	manager := rustup.Client{Home: l.paths.Home}
	before, err := manager.Inspect()
	if err != nil || before.Fingerprint() != l.fingerprints[it.ID] {
		return blocked(it, "stale_plan")
	}
	if it.Action == "install" {
		if err := u.client.Apply(ctx, "tools"); err != nil {
			return failed(it, "mise_apply_failed")
		}
	}
	// Installation may also update rustup itself. Keep the newly verified
	// manager identity for the final compare-and-set of its default.
	current, err := manager.Inspect()
	if err != nil || !current.Installed || (before.Default != "" && current.Default != before.Default) {
		return blocked(it, "rustup_changed")
	}
	if !current.Matches(it.Desired) {
		l.rustChange = &rustTransition{manager: manager, before: current, target: it.Desired}
	}
	after := l.inspectUnit(ctx, u)
	if after.Action == "link" && after.Global == it.Global {
		after = l.linkGlobal(ctx, u, after)
	}
	if after.State == "blocked" || after.State == "failed" {
		return after
	}
	if after.State != "ready" || after.Version != it.Desired {
		return failed(it, "verify_failed")
	}
	after.Action = it.Action
	return after
}

// Publish the default only when every tool is ready for the selection write.
func (r rustTransition) publish(ctx context.Context) string {
	if r.manager.Verify(ctx, r.target) != nil {
		return "tool_runtime_mismatch"
	}
	err := r.manager.SetDefault(ctx, r.before, r.target)
	now, check := r.manager.Inspect()
	if err == nil && check == nil && now.Identity == r.before.Identity && now.Matches(r.target) && r.manager.Verify(ctx, r.target) == nil {
		return ""
	}
	if !r.restore(ctx) {
		return "rustup_recovery_pending"
	}
	return "rustup_default_failed"
}

func (r rustTransition) restore(ctx context.Context) bool {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	now, err := r.manager.Inspect()
	if err != nil || now.Identity != r.before.Identity {
		return false
	}
	if now == r.before {
		return true
	}
	if !now.Matches(r.target) {
		return false
	}
	previous := r.before.Default
	if previous == "" {
		previous = "none"
	}
	if r.manager.SetDefault(cleanup, now, previous) != nil {
		return false
	}
	updated, err := r.manager.Inspect()
	return err == nil && updated == r.before
}
