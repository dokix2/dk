package environment

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/dokix2/dk/internal/adapters/native"
	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/platform"
	"golang.org/x/sys/unix"
)

// A provider never receives a manifest command, credentials or the real
// home for an installation. Publication follows the same plan gate as mise.
type nativeProvider interface {
	Stage(ctx context.Context, name, stage string) error
	Verify(ctx context.Context, name, path string) error
}

func (l *local) nativeProvider() nativeProvider {
	if l.natives != nil {
		return l.natives
	}
	return native.Installer{}
}

func nativeBin(home, name string) string { return filepath.Join(home, ".local/bin", name) }

func safeParent(home, path string) bool {
	d, err := fileParent(home, path, false)
	if err == nil {
		d.Close()
		return true
	}
	return os.IsNotExist(err)
}

func (l *local) nativeVersion(ctx context.Context, home string, layout native.Layout) (string, string) {
	for _, cmd := range layout.Commands {
		path := filepath.Join(home, cmd.Binary)
		if !safeParent(home, path) {
			return "", "unsafe_global_directory"
		}
		if err := l.nativeProvider().Verify(ctx, cmd.Name, path); err != nil {
			return "", "native_verification_failed"
		}
	}
	cmd := layout.Commands[0]
	item := probeVersion(ctx, home, cmd.Name, Item{Via: "native", Path: filepath.Join(home, cmd.Binary)})
	if item.State != "found" {
		return "", "native_" + item.Reason
	}
	if !coretools.Version(item.Version) || layout.Version != "" && layout.Version != item.Version {
		return "", "native_version_mismatch"
	}
	return item.Version, ""
}

func (l *local) nativeTool(ctx context.Context, name string) Item {
	home := l.paths.Home
	path := nativeBin(home, name)
	it := Item{ID: "tool:" + name, Desired: "latest", Via: "native", State: "ready", Action: "noop", Path: path, Global: path}
	if !native.Known(name) || !native.Supported() {
		return blocked(it, "unsupported_native_tool")
	}
	if l.fingerprints != nil {
		l.fingerprints[it.ID] = native.Digest(name)
	}
	var main coretools.Inventory
	for _, cmd := range []string{name, native.Companion(name)} {
		if cmd == "" {
			continue
		}
		inv := coretools.Native.DiscoverCLI(home, l.paths.Data, cmd)
		inv.Owner, inv.Expected = "native", nativeBin(home, cmd)
		hold := func(reason string) Item { return conflictItem(it, l.paths, cmd, reason, inv) }
		if inv.Reason == "inspection_failed" {
			return hold(inv.Reason)
		}
		if len(inv.Included) > 1 {
			return hold("multiple_installations")
		}
		if len(inv.Included) > 0 && !coretools.SameFile(inv.Expected, inv.Included[0].Path) {
			return hold("different_manager")
		}
		if inv.Active != "" && inv.Active != inv.Expected {
			return hold("path_shadowed")
		}
		if !coretools.VisibleAfterInstall(inv.Expected, inv.Active) {
			return hold("not_on_path")
		}
		if !safeParent(home, inv.Expected) {
			return hold("unsafe_global_directory")
		}
		if cmd == name {
			main = inv
		}
	}
	hold := func(reason string) Item { return conflictItem(it, l.paths, name, reason, main) }
	// Do not merge an alternate package root into the default installation.
	switch name {
	case "codex":
		if custom := os.Getenv("CODEX_INSTALL_DIR"); custom != "" && filepath.Clean(custom) != filepath.Dir(path) {
			return hold("custom_native_path")
		}
		if custom := os.Getenv("CODEX_HOME"); custom != "" && filepath.Clean(custom) != filepath.Join(home, ".codex") {
			return hold("custom_native_path")
		}
		if !safeParent(home, filepath.Join(home, ".codex/packages/standalone/current")) {
			return hold("unsafe_global_directory")
		}
	case "claude":
		if custom := os.Getenv("XDG_DATA_HOME"); custom != "" && filepath.Clean(custom) != filepath.Join(home, ".local/share") {
			return hold("custom_native_path")
		}
		if !safeParent(home, filepath.Join(home, ".local/share/claude/versions/entry")) {
			return hold("unsafe_global_directory")
		}
	}
	layout, err := native.Locate(home, name)
	if errors.Is(err, native.ErrAbsent) {
		it.State, it.Action = "pending", "install"
		if helper := native.Companion(name); helper != "" {
			it.Bundled = []BundledLink{{Name: helper, Global: nativeBin(home, helper)}}
		}
		return it
	}
	if err != nil {
		return hold("unrecognized_native_install")
	}
	var reason string
	it.Version, reason = l.nativeVersion(ctx, home, layout)
	if reason != "" {
		return hold(reason)
	}
	for _, cmd := range layout.Commands {
		if !cmd.Missing {
			continue
		}
		it.State, it.Action = "pending", "link"
		if cmd.Name != name {
			it.Bundled = append(it.Bundled, BundledLink{Name: cmd.Name, Path: filepath.Join(home, cmd.Target), Global: nativeBin(home, cmd.Name)})
		}
	}
	return it
}

func (l *local) installNative(ctx context.Context, name string, it Item) Item {
	home := l.paths.Home
	var layout native.Layout
	var stage, version string
	var err error
	if it.Action == "install" {
		// Stage on the same filesystem. An interrupted transfer can never
		// truncate a working launcher or run the installer in the user's home.
		stage, err = os.MkdirTemp(home, ".dk-native-")
		if err != nil {
			return failed(it, "temporary_directory")
		}
		defer os.RemoveAll(stage)
		err = l.nativeProvider().Stage(ctx, name, stage)
		switch {
		case errors.Is(err, native.ErrChecksum):
			return failed(it, "native_installer_changed")
		case errors.Is(err, native.ErrDownload):
			return failed(it, "native_download_failed")
		case err != nil:
			return failed(it, "native_install_failed")
		}
		layout, err = native.Locate(stage, name)
		if err != nil {
			return failed(it, "native_layout_invalid")
		}
		for _, cmd := range layout.Commands {
			if cmd.Missing {
				return failed(it, "native_layout_invalid")
			}
		}
		var reason string
		version, reason = l.nativeVersion(ctx, stage, layout)
		if reason != "" {
			return failed(it, reason)
		}
		if err = layout.Relocate(stage, home); err != nil {
			return failed(it, "native_layout_invalid")
		}
	} else if it.Action == "link" {
		layout, err = native.Locate(home, name)
		if err != nil {
			return blocked(it, "stale_plan")
		}
		version = it.Version
	} else {
		return failed(it, "unsupported_action")
	}
	// Downloads take time. Detect a competing manager or a newly occupied
	// destination before publishing even the first file.
	check := l.nativeTool(ctx, name)
	if check.Conflict != nil {
		return check
	}
	if ctx.Err() != nil || check.Action != it.Action || check.State != "pending" || check.Version != it.Version {
		return blocked(it, "stale_plan")
	}
	return l.publishNative(ctx, name, it, layout, stage, version)
}

// Keep the directory descriptors open throughout publication. A racing
// user-created file always wins. Undo only entries we actually created.
func (l *local) publishNative(ctx context.Context, name string, it Item, layout native.Layout, stage, version string) Item {
	home := l.paths.Home
	bin, err := fileParent(home, it.Path, true)
	if err != nil {
		return blocked(it, "unsafe_global_directory")
	}
	defer bin.Close()
	var undo []func()
	committed := false
	if stage != "" {
		from, err := fileParent(stage, filepath.Join(stage, layout.Payload), false)
		if err != nil {
			return failed(it, "native_layout_invalid")
		}
		defer from.Close()
		to, err := fileParent(home, filepath.Join(home, layout.Payload), true)
		if err != nil {
			return blocked(it, "unsafe_global_directory")
		}
		defer to.Close()
		base := filepath.Base(layout.Payload)
		src, dst := int(from.Fd()), int(to.Fd())
		var identity unix.Stat_t
		if unix.Fstatat(src, base, &identity, unix.AT_SYMLINK_NOFOLLOW) != nil {
			return failed(it, "native_layout_invalid")
		}
		if err = platform.RenameExclusiveAt(src, base, dst, base); err != nil {
			return failed(it, "native_publish_failed")
		}
		undo = append(undo, func() {
			var now unix.Stat_t
			if unix.Fstatat(dst, base, &now, unix.AT_SYMLINK_NOFOLLOW) == nil && now.Dev == identity.Dev && now.Ino == identity.Ino {
				_ = platform.RenameExclusiveAt(dst, base, src, base)
			}
		})
	}
	defer func() {
		if !committed {
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
		}
	}()
	for _, cmd := range layout.Commands {
		if cmd.Target == "" || stage == "" && !cmd.Missing {
			continue
		}
		target := filepath.Join(home, cmd.Target)
		fd := int(bin.Fd())
		if err = unix.Symlinkat(target, fd, cmd.Name); err != nil {
			return blocked(it, "global_path_occupied")
		}
		undo = append(undo, func() {
			if actual, err := linkAt(fd, cmd.Name); err == nil && actual == target {
				_ = unix.Unlinkat(fd, cmd.Name, 0)
			}
		})
	}
	after := l.nativeTool(ctx, name)
	if after.Reason != "" {
		return failed(it, after.Reason)
	}
	if ctx.Err() != nil || after.State != "ready" || after.Version != version {
		return failed(it, "native_publish_verification_failed")
	}
	committed = true
	after.Action = it.Action
	return after
}
