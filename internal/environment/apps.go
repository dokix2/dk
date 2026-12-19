package environment

import (
	"context"
	"strings"

	"github.com/dokix2/dk/internal/adapters/bootstrap"
	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/platform"
)

// App commands are optional installation checks. A manifest can name a
// launcher but can never execute a program as a post-install hook.
type AppCommand struct {
	Name string `json:"name"`
	Path string `json:"path,omitempty"`
}

func (l *local) checkAppCommands(it Item, spec PackageSpec) Item {
	it.AppCommands = nil
	for _, name := range spec.CheckCommands {
		path := platform.Lookup(l.paths.Home, name)
		it.AppCommands = append(it.AppCommands, AppCommand{Name: name, Path: path})
		if path == "" && it.State == "ready" {
			it = blocked(it, "app_setup_pending")
		}
	}
	return it
}

// AppProvider probes and installs selected applications on this host.
type AppProvider interface {
	Existing(ctx context.Context, app, bundle string) (path, reason string)
	Resolve(ctx context.Context, token, app string) (bootstrap.AppRelease, error)
	ResolveCommand(ctx context.Context, token, command string) (bootstrap.AppRelease, error)
	InstallApp(ctx context.Context, token, installer string) error
}

func (l *local) applications() AppProvider {
	if l.apps != nil {
		return l.apps
	}
	return bootstrap.Apps{Installer: bootstrap.Installer{Home: l.paths.Home}}
}

func (l *local) app(ctx context.Context, key string) Item {
	it := Item{ID: "package:" + key, Via: "homebrew", Desired: "present", State: "ready", Action: "noop"}
	if coretools.Native.OS != "darwin" {
		it.State, it.Reason = "unsupported", "platform"
		return it
	}
	target := l.cfg.apps[key]
	if target.Command != "" {
		return l.caskCommand(ctx, it, target)
	}
	spec := target.PackageSpec
	apps := l.applications()
	path, issue := apps.Existing(ctx, spec.App, spec.BundleID)
	it.Path = path
	if issue != "" {
		return blocked(it, issue)
	}
	if path != "" {
		it.Via = "existing"
		return l.checkAppCommands(it, spec)
	}
	it.Installer = spec.Installer
	if l.resolveCasks {
		release, err := apps.Resolve(ctx, strings.TrimPrefix(key, "brew-cask:"), spec.App)
		if err != nil {
			return blocked(it, "app_cask_unavailable")
		}
		if (release.PackageFile != "") != (spec.Installer == bootstrap.PackageInstaller) {
			return blocked(it, "app_installer_changed")
		}
		it.Desired = release.Version
		l.fingerprints[it.ID] = release.Version + "/" + release.SHA256 + "/" + release.PackageFile
	}
	it.State, it.Action = "pending", "install"
	return l.checkAppCommands(it, spec)
}

// applyItem has just rechecked both the local paths and the release selected
// by brew. Never use --force, --adopt or an uninstall to resolve a collision.
func (l *local) installApp(ctx context.Context, key string, it Item) Item {
	apps := l.applications()
	if err := apps.InstallApp(ctx, strings.TrimPrefix(key, "brew-cask:"), it.Installer); err != nil {
		return failed(it, "app_install_failed")
	}
	target := l.cfg.apps[key]
	if target.Command != "" {
		after := l.inspectCommand(it, target)
		if after.Conflict != nil {
			return after
		}
		if after.State != "ready" || after.Version != it.Desired {
			return failed(it, "app_verification_failed")
		}
		after.Action = "install"
		return after
	}
	spec := target.PackageSpec
	path, issue := apps.Existing(ctx, spec.App, spec.BundleID)
	if issue != "" || path == "" {
		return failed(it, "app_verification_failed")
	}
	it.Path, it.State = path, "ready"
	return l.checkAppCommands(it, spec)
}

func (l *local) inspectCommand(it Item, target appTarget) Item {
	cmd := target.Command
	token := strings.TrimPrefix(target.Package, "brew-cask:")
	inv, version := coretools.Native.DiscoverCask(l.paths.Home, l.paths.Data, cmd, token)
	it.Global = inv.Expected
	if inv.Reason != "" {
		return conflictItem(it, l.paths, cmd, inv.Reason, inv)
	}
	if version == "" {
		it.State, it.Action = "pending", "install"
		return it
	}
	it.Path, it.Version = inv.Expected, version
	it.State, it.Action = "ready", "noop"
	return it
}

func (l *local) caskCommand(ctx context.Context, it Item, target appTarget) Item {
	it = l.inspectCommand(it, target)
	if !l.resolveCasks || it.State != "pending" {
		return it
	}
	token := strings.TrimPrefix(target.Package, "brew-cask:")
	release, err := l.applications().ResolveCommand(ctx, token, target.Command)
	if err != nil {
		return blocked(it, "cli_cask_unavailable")
	}
	it.Desired = release.Version
	l.fingerprints[it.ID] = release.Version + "/" + release.SHA256 + "/" + target.Command
	return it
}

// The picker shows one row. The plan and its approval always enumerate
// each package separately, including repairs of a partially installed pair.
func (l *local) optionState(ctx context.Context, opt PackageOption) string {
	installed, missing := false, false
	for _, key := range opt.Packages() {
		switch state := l.app(ctx, key).State; state {
		case "ready":
			installed = true
		case "pending":
			missing = true
		default:
			return state
		}
	}
	if installed && missing {
		return "partial"
	}
	if missing {
		return "pending"
	}
	return "ready"
}
