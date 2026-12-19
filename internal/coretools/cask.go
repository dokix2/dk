package coretools

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// DiscoverCask checks the public link and the exact cask that owns its
// binary. Formulae use Cellar paths and cannot satisfy this contract.
// Neither the candidate nor Homebrew is started during discovery.
func (l Layout) DiscoverCask(home, data, name, token string) (Inventory, string) {
	if l.OS != "darwin" || !filepath.IsAbs(l.Brew) || !filepath.IsLocal(name) || filepath.Base(name) != name ||
		!filepath.IsLocal(token) || filepath.Base(token) != token || strings.HasPrefix(name, ".") || strings.HasPrefix(token, ".") {
		return Inventory{Reason: "inspection_failed"}, ""
	}
	inv := l.DiscoverCLI(home, data, name)
	hold := func(reason string) (Inventory, string) { inv.Reason = reason; return inv, "" }
	if inv.Reason == "inspection_failed" || len(inv.Included) > 1 {
		return inv, ""
	}
	if len(inv.System) > 0 {
		return hold("path_shadowed")
	}

	// Some custom installations can be off PATH in a non-interactive shell.
	// A second cask receipt, even with a missing link, needs review.
	if l.AlternateBrew != "" && l.AlternateBrew != l.Brew {
		for _, p := range []string{filepath.Join(l.AlternateBrew, "bin", name), filepath.Join(l.AlternateBrew, "Caskroom", token)} {
			if _, err := os.Lstat(p); err == nil {
				if p == filepath.Join(l.AlternateBrew, "bin", name) && SameFile(p, inv.Expected) {
					continue
				}
				if len(inv.Included) == 1 && SameFile(inv.Included[0].Path, p) {
					return hold("different_manager")
				}
				return hold("alternate_installation")
			} else if !os.IsNotExist(err) {
				return hold("inspection_failed")
			}
		}
	}
	room := filepath.Join(l.Brew, "Caskroom", token)
	if len(inv.Included) == 0 {
		if _, err := os.Lstat(room); err == nil {
			return hold("cask_link_missing")
		} else if !os.IsNotExist(err) {
			return hold("inspection_failed")
		}
		if !VisibleAfterInstall(inv.Expected, inv.Active) {
			return hold("not_on_path")
		}
		return inv, ""
	}
	if !SameFile(inv.Included[0].Path, inv.Expected) {
		return hold("different_manager")
	}
	st, err := os.Lstat(inv.Expected)
	if err != nil || st.Mode()&os.ModeSymlink == 0 {
		return hold("different_manager")
	}
	path, err := filepath.EvalSymlinks(inv.Expected)
	if err != nil {
		return hold("invalid_executable")
	}
	version := filepath.Base(filepath.Dir(path))
	if path != filepath.Join(room, version, name) || strings.HasPrefix(version, ".") || strings.ContainsFunc(version, unicode.IsControl) {
		return hold("unexpected_location")
	}
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 {
		return hold("invalid_executable")
	}
	if inv.Active == "" {
		return hold("not_on_path")
	}
	if !SameFile(inv.Active, inv.Expected) {
		return hold("path_shadowed")
	}
	inv.Reason = ""
	return inv, version
}
