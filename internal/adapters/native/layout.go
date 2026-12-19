package native

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/dokix2/dk/internal/coretools"
)

// Payload and the public symlink targets are relative to the home directory.
// Only the release files are transferred. Profile, login, telemetry and
// other files created by an installer stay inside its disposable home.
type Layout struct {
	Payload  string
	Version  string
	Commands []Command
}

type Command struct {
	Name    string
	Binary  string // physical executable, with no intervening symlinks
	Target  string // expected public link. Empty for a flat binary.
	Missing bool
}

var (
	ErrAbsent = errors.New("no native installation")
	ErrLayout = errors.New("unrecognized native installation")
)

const standalone = ".codex/packages/standalone"
const versions = ".local/share/claude/versions"

func public(home, name string) string { return filepath.Join(home, ".local/bin", name) }

// Read exactly the direct target, not a chain through some other manager.
func link(path string) (string, error) {
	target, err := os.Readlink(path)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return filepath.Clean(target), nil
}

func absent(path string) bool { _, e := os.Lstat(path); return os.IsNotExist(e) }

// If a user removed the launcher, recover the newest complete release
// still available locally. Never follow another manager's launcher.
func claude(home string) (Layout, error) {
	dir := filepath.Join(home, versions)
	v, err := link(public(home, "claude"))
	if err == nil {
		if filepath.Dir(v) != dir || !coretools.Version(filepath.Base(v)) {
			return Layout{}, ErrLayout
		}
		v = filepath.Base(v)
	} else if os.IsNotExist(err) {
		d, err := os.Open(dir)
		if os.IsNotExist(err) {
			return Layout{}, ErrAbsent
		}
		if err != nil {
			return Layout{}, ErrLayout
		}
		defer d.Close()
		items, err := d.ReadDir(257)
		if err != nil && err != io.EOF || len(items) > 256 {
			return Layout{}, ErrLayout
		}
		for _, item := range items {
			if coretools.Version(item.Name()) && (v == "" || coretools.Compare(item.Name(), v) > 0) {
				v = item.Name()
			}
		}
		if v == "" {
			return Layout{}, ErrAbsent
		}
	} else {
		return Layout{}, ErrLayout
	}
	payload := filepath.Join(versions, v)
	return Layout{Payload: payload, Version: v, Commands: []Command{{Name: "claude", Binary: payload, Target: payload}}}, nil
}

func codex(home string) (Layout, error) {
	root := filepath.Join(home, standalone)
	target, err := link(filepath.Join(root, "current"))
	if err != nil {
		if absent(root) && absent(public(home, "codex")) && (Companion("codex") == "" || absent(public(home, Companion("codex")))) {
			return Layout{}, ErrAbsent
		}
		return Layout{}, ErrLayout
	}
	release := filepath.Base(target)
	v, platform, ok := strings.Cut(release, "-")
	if filepath.Dir(target) != filepath.Join(root, "releases") || !ok || platform == "" || !coretools.Version(v) {
		return Layout{}, ErrLayout
	}
	result := Layout{Payload: standalone, Version: v}
	for _, name := range []string{"codex", Companion("codex")} {
		if name == "" {
			continue
		}
		result.Commands = append(result.Commands, Command{Name: name,
			Binary: filepath.Join(standalone, "releases", release, "bin", name),
			Target: filepath.Join(standalone, "current", "bin", name)})
	}
	return result, nil
}

// Locate recognizes a vendor installation without starting it. Reject
// redirected storage, broken launchers and arbitrary shell wrappers.
func Locate(home, name string) (Layout, error) {
	var l Layout
	var err error
	switch name {
	case "claude":
		l, err = claude(home)
	case "codex":
		l, err = codex(home)
	case "agy":
		if absent(public(home, name)) {
			return l, ErrAbsent
		}
		l.Payload = filepath.Join(".local/bin", name)
		l.Commands = []Command{{Name: name, Binary: l.Payload}}
	default:
		return l, ErrLayout
	}
	if err != nil {
		return Layout{}, err
	}
	for i, cmd := range l.Commands {
		path := filepath.Join(home, cmd.Binary)
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 {
			return Layout{}, ErrLayout
		}
		if cmd.Target != "" {
			got, err := link(public(home, cmd.Name))
			if os.IsNotExist(err) {
				l.Commands[i].Missing = true
				continue
			}
			if err != nil || got != filepath.Join(home, cmd.Target) {
				return Layout{}, ErrLayout
			}
		}
	}
	return l, nil
}

// The Codex installer uses an absolute current link and tags its temporary
// selection-history with that link's inode. It has no previous version on
// first install. Let the updater write its own history on its next switch.
func (l Layout) Relocate(stage, home string) error {
	if l.Payload != standalone {
		return nil
	}
	current := filepath.Join(stage, standalone, "current")
	release, err := link(current)
	if err != nil || filepath.Dir(release) != filepath.Join(stage, standalone, "releases") {
		return ErrLayout
	}
	if err = os.Remove(current); err != nil {
		return err
	}
	if err = os.Symlink(filepath.Join(home, standalone, "releases", filepath.Base(release)), current); err != nil {
		return err
	}
	if err = os.Remove(filepath.Join(stage, standalone, "selection-history")); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
