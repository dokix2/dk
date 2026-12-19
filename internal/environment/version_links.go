package environment

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/platform"
	"golang.org/x/sys/unix"
)

type versionLink struct {
	Name, Global, Current, Before, After string
}

func bundledPath(tool mise.Tool, name string) string {
	path := commandIn(tool, name)
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return ""
	}
	return path
}

// Inspect all launchers, including names removed by a new distribution.
// During recovery only the recorded previous and staged trees are expected.
func (l *local) switchLinks(key string, v versionSwitch) ([]versionLink, string) {
	old, next := l.distribution(key, v.From), l.distribution(key, v.To)
	var links []versionLink
	for _, cmd := range commandsFor(key) {
		path := filepath.Join(l.paths.Home, ".local/bin", cmd)
		inv := coretools.Native.Discover(l.paths.Home, l.paths.Data, cmd)
		if inv.Reason == "inspection_failed" {
			return nil, inv.Reason
		}
		if inv.Active != "" && inv.Active != path && !coretools.Native.SystemFallback(cmd, inv.Active) {
			return nil, "path_shadowed"
		}
		if !coretools.VisibleAfterInstall(path, inv.Active) {
			return nil, "not_on_path"
		}
		before := bundledPath(old, cmd)
		after := ""
		if v.NewID != "" {
			after = bundledPath(next, cmd)
		}
		for _, f := range inv.Included {
			if !coretools.SameFile(f.Path, before) && !coretools.SameFile(f.Path, after) {
				return nil, "multiple_installations"
			}
		}
		current, err := os.Readlink(path)
		if err != nil && !os.IsNotExist(err) {
			return nil, "global_path_occupied"
		}
		if v.Linked != nil && !slices.Contains(v.Linked, cmd) {
			before = ""
		}
		if v.Linked == nil && current == "" {
			before = ""
		}
		if current != before && (v.NewID == "" || current != after) || v.committed && current != after {
			return nil, "global_link_changed"
		}
		links = append(links, versionLink{Name: cmd, Global: path, Current: current, Before: before, After: after})
	}
	return links, ""
}

func linkAt(fd int, name string) (string, error) {
	var buf [4096]byte
	n, err := unix.Readlinkat(fd, name, buf[:])
	if errors.Is(err, unix.ENOENT) {
		return "", nil
	}
	if err != nil || n == len(buf) {
		return "", errors.New("invalid global link")
	}
	return string(buf[:n]), nil
}

// Swap only a direct symlink to the expected version. A concurrent write is
// preserved, even if it happened between the last read and the exchange.
func publishLink(dir *os.File, name, from, to string) error {
	fd := int(dir.Fd())
	changed := errors.New("global link changed")
	now, err := linkAt(fd, name)
	if err != nil || now != from {
		return changed
	}
	if from == to {
		return nil
	}
	if from == "" {
		return unix.Symlinkat(to, fd, name)
	}
	scratch := ".dk-link-" + rand.Text()
	if to == "" {
		if err = platform.RenameExclusiveAt(fd, name, fd, scratch); err != nil {
			return err
		}
	} else {
		if err = unix.Symlinkat(to, fd, scratch); err != nil {
			return err
		}
		if err = platform.ExchangeAt(fd, scratch, fd, name); err != nil {
			_ = unix.Unlinkat(fd, scratch, 0)
			return err
		}
	}
	if prev, e := linkAt(fd, scratch); e != nil || prev != from {
		if to == "" {
			_ = platform.RenameExclusiveAt(fd, scratch, fd, name)
		} else if active, e := linkAt(fd, name); e == nil && active == to && platform.ExchangeAt(fd, scratch, fd, name) == nil {
			_ = unix.Unlinkat(fd, scratch, 0)
		}
		return changed
	}
	return unix.Unlinkat(fd, scratch, 0)
}
