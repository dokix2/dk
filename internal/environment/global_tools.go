package environment

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/coretools"
	"golang.org/x/sys/unix"
)

// Check all destinations before publishing any link. The preview includes
// optional names even before mise has downloaded the selected distribution.
func (l *local) globalTool(it Item, name string, tool mise.Tool) Item {
	it = l.globalCommand(it, toolCommand(name))
	if it.Conflict != nil {
		return it
	}
	for _, cmd := range bundledCommands(name) {
		var src string
		if it.Path != "" {
			src = filepath.Join(filepath.Dir(it.Path), cmd)
			if _, err := os.Lstat(src); os.IsNotExist(err) && !requiredCompanions(name) {
				continue
			}
			if _, err := tool.Executable(src, cmd); err != nil {
				return blocked(it, "invalid_bundled_command")
			}
		}
		child := l.globalCommand(Item{Path: src, State: "ready"}, cmd)
		if child.Conflict != nil {
			it.Conflict = child.Conflict
			it.Bundled = nil
			return blocked(it, child.Reason)
		}
		if src != "" && child.State == "ready" {
			continue
		}
		it.Bundled = append(it.Bundled, BundledLink{Name: cmd, Path: src, Global: child.Global})
		if it.State == "ready" {
			it.State, it.Action = "pending", "link"
		}
	}
	return it
}

func (l *local) globalCommand(it Item, exe string) Item {
	discover := coretools.Native.Discover
	if strings.HasPrefix(it.ID, "tool:npm:") {
		discover = coretools.Native.DiscoverCLI
	}
	inv := discover(l.paths.Home, l.paths.Data, exe)
	inv.Owner = "mise"
	inv.Expected = filepath.Join(l.paths.Home, ".local/bin", exe)
	hold := func(reason string) Item { return conflictItem(it, l.paths, exe, reason, inv) }
	if inv.Reason == "inspection_failed" {
		return hold(inv.Reason)
	}
	if len(inv.Included) > 1 {
		return hold("multiple_installations")
	}
	if len(inv.Included) > 0 && !coretools.SameFile(it.Path, inv.Included[0].Path) {
		if inv.Included[0].Source == "mise" {
			return hold("another_version_installed")
		}
		return hold("different_manager")
	}
	if coretools.SameFile(inv.Active, it.Path) {
		it.Global = inv.Active
		return it
	}
	if inv.Active != "" && !coretools.Native.SystemFallback(exe, inv.Active) {
		return hold("path_shadowed")
	}
	// Never edit shell startup files. A missing or shadowed PATH needs a
	// user decision before even the installation stage can run.
	if !coretools.VisibleAfterInstall(inv.Expected, inv.Active) {
		return hold("not_on_path")
	}
	parent, err := fileParent(l.paths.Home, inv.Expected, false)
	if err == nil {
		parent.Close()
	} else if !errors.Is(err, os.ErrNotExist) {
		return hold("unsafe_global_directory")
	}
	if _, err = os.Lstat(inv.Expected); !os.IsNotExist(err) {
		return hold("global_path_occupied")
	}
	it.Global = inv.Expected
	if it.Path != "" {
		it.State, it.Action = "pending", "link"
	}
	return it
}

func (l *local) linkGlobal(ctx context.Context, u unit, it Item) Item {
	if it.State != "pending" || it.Action != "link" || it.Path == "" || ctx.Err() != nil {
		return blocked(it, "stale_plan")
	}
	bin := filepath.Join(l.paths.Home, ".local/bin")
	links := it.Bundled
	if !coretools.SameFile(it.Global, it.Path) {
		links = append([]BundledLink{{Name: toolCommand(u.key), Path: it.Path, Global: it.Global}}, links...)
	}
	for _, link := range links {
		if link.Global != filepath.Join(bin, link.Name) || filepath.Base(link.Name) != link.Name || link.Path != filepath.Join(filepath.Dir(it.Path), link.Name) {
			return blocked(it, "stale_plan")
		}
	}
	parent, err := fileParent(l.paths.Home, filepath.Join(bin, toolCommand(u.key)), true)
	if err != nil {
		return blocked(it, "unsafe_global_directory")
	}
	defer parent.Close()
	for _, link := range links {
		if ctx.Err() != nil {
			return blocked(it, "canceled")
		}
		if err = unix.Symlinkat(link.Path, int(parent.Fd()), link.Name); err != nil && !errors.Is(err, unix.EEXIST) {
			return failed(it, "global_link_failed")
		}
		if !coretools.SameFile(link.Path, link.Global) {
			return blocked(it, "global_path_occupied")
		}
	}
	after := l.inspectUnit(ctx, u)
	if after.Conflict != nil {
		return after
	}
	if after.State != "ready" || after.Path != it.Path || after.Version != it.Version || !coretools.SameFile(after.Path, it.Global) {
		return failed(it, "global_verification_failed")
	}
	after.Action = "link"
	return after
}

// A package is checked by the executable name when known. Casks have no
// stable binary naming contract, so their own installer resolves conflicts.
func (l *local) globalPackage(it Item, manager, key string) Item {
	if manager == "brew-cask" {
		return it
	}
	cmd := executableName(key)
	inv := coretools.Native.Discover(l.paths.Home, l.paths.Data, cmd)
	owner := "system"
	if manager == "brew" {
		owner = "homebrew"
	}
	inv.Owner = owner
	if owner == "system" {
		inv.Expected = filepath.Join(coretools.Native.System, cmd)
	} else {
		inv.Expected = filepath.Join(coretools.Native.Brew, "bin", cmd)
	}
	hold := func(reason string) Item { return conflictItem(it, l.paths, cmd, reason, inv) }
	if inv.Reason == "inspection_failed" {
		return hold(inv.Reason)
	}
	if len(inv.Included) > 1 {
		return hold("multiple_installations")
	}
	if len(inv.Included) > 0 {
		f := inv.Included[0]
		if f.Source != owner {
			return hold("different_manager")
		}
		if it.Action == "install" {
			return hold("existing_package")
		}
		if !coretools.SameFile(inv.Active, f.Path) {
			return hold("path_shadowed")
		}
	}
	return it
}

func (l *local) checkMisePaths(it Item) Item {
	inv := coretools.Native.Discover(l.paths.Home, l.paths.Data, "mise")
	if len(inv.Included) > 1 || inv.Reason == "inspection_failed" || len(inv.Included) == 1 && !coretools.SameFile(inv.Active, it.Path) {
		return conflictItem(it, l.paths, "mise", inv.Reason, inv)
	}
	// Core version declarations must use the same manager as dk setup.
	if l.cfg.Core.Versions["mise"] != "" && inv.Reason != "" {
		return conflictItem(it, l.paths, "mise", inv.Reason, inv)
	}
	return it
}

func (l *local) detectDependencyConflict(it Item, name string) Item {
	if strings.ContainsAny(name, ":/") {
		return it
	}
	inv := coretools.Native.Discover(l.paths.Home, l.paths.Data, name)
	if len(inv.Included) > 1 || inv.Reason == "inspection_failed" || inv.Reason == "path_shadowed" {
		if !coretools.IsCore(name) {
			inv.Owner = "one global provider"
			inv.Expected = ""
		}
		return conflictItem(it, l.paths, name, inv.Reason, inv)
	}
	return it
}
