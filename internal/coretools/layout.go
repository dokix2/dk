// Package coretools describes the one global installation of each core tool.
// Discovery never executes candidates, reads credentials, or writes selections.
package coretools

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"golang.org/x/mod/semver"
)

var stable = regexp.MustCompile("^[0-9]{1,5}\\.[0-9]{1,5}\\.[0-9]{1,5}$")

func Version(v string) bool   { return stable.MatchString(v) && semver.IsValid("v"+v) }
func Compare(a, b string) int { return semver.Compare("v"+a, "v"+b) }
func IsCore(name string) bool {
	return name == "git" || name == "gh" || name == "mise" || name == "brew"
}

type Release struct {
	Version, SHA256 string
	Pinned          bool
}

// Layout is supplied by the host, never by a manifest or PATH.
type Layout struct {
	OS, Brew, AlternateBrew, System, AlternateSystem string
}

func For(system, arch string) Layout {
	l := Layout{OS: system, System: "/usr/bin", AlternateSystem: "/bin", Brew: "/opt/homebrew", AlternateBrew: "/usr/local"}
	if system == "darwin" && arch == "amd64" {
		l.Brew, l.AlternateBrew = l.AlternateBrew, l.Brew
	}
	return l
}

var Native = For(runtime.GOOS, runtime.GOARCH)

func (l Layout) Owner(name string) string {
	if name == "dk" {
		return "standalone"
	}
	if l.OS == "darwin" {
		return "homebrew"
	}
	if name == "mise" {
		return "standalone"
	}
	return "system"
}

func (l Layout) Expected(home, name string) string {
	switch l.Owner(name) {
	case "homebrew":
		return filepath.Join(l.Brew, "bin", name)
	case "standalone":
		return filepath.Join(home, ".local/bin", name)
	default:
		return filepath.Join(l.System, name)
	}
}

// Homebrew's public links point into its Cellar. A same-name file placed
// in the prefix by another installer is not sufficient proof of ownership.
func (l Layout) Owned(home, name string) bool {
	expected := l.Expected(home, name)
	real, err := filepath.EvalSymlinks(expected)
	if err != nil {
		return false
	}
	switch l.Owner(name) {
	case "homebrew":
		if name == "brew" {
			return real == expected || real == filepath.Join(l.Brew, "Homebrew/bin/brew")
		}
		rel, err := filepath.Rel(filepath.Join(l.Brew, "Cellar", name), real)
		if err != nil || !filepath.IsLocal(rel) {
			return false
		}
		_, tail, ok := strings.Cut(rel, "/")
		return ok && tail == "bin/"+name
	case "system":
		return real == expected || filepath.Dir(real) == l.System
	default:
		return real == expected
	}
}

// Executable identity, not the spelling of a symlink, decides whether two
// names denote the same copy. Hard links count as the same file as well.
func SameFile(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// SystemFallback recognizes OS-supplied commands that must stay installed.
// A package-manager or user link elsewhere still needs an ownership check.
func (l Layout) SystemFallback(name, path string) bool {
	if l.OS == "darwin" && applePipLauncher(name, path) {
		return true
	}
	if l.OS == "linux" && pythonCommand(name) {
		base := filepath.Join(l.System, name)
		if path != base && (l.AlternateSystem == "" || path != filepath.Join(l.AlternateSystem, name)) {
			return false
		}
		real, err := filepath.EvalSymlinks(path)
		return err == nil && filepath.Dir(real) == l.System && SameFile(path, base)
	}
	if l.OS != "darwin" || (name != "git" && name != "python3" && name != "pip3") {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	return real == filepath.Join(l.System, name) ||
		real == filepath.Join("/Library/Developer/CommandLineTools/usr/bin", name) ||
		real == filepath.Join("/Applications/Xcode.app/Contents/Developer/usr/bin", name)
}

func pythonCommand(name string) bool {
	switch name {
	case "python", "python3", "pip", "pip3":
		return true
	}
	return false
}

// An explicitly activated Python environment temporarily shadows the
// global commands. Ignore only its bin directory, without looking for
// projects or reading configuration under the working directory.
func globalPath(name string) []string {
	dirs := filepath.SplitList(os.Getenv("PATH"))
	if root := os.Getenv("VIRTUAL_ENV"); filepath.IsAbs(root) && (pythonCommand(name) || name == "uv" || name == "uvx") {
		bin := filepath.Join(root, "bin")
		dirs = slices.DeleteFunc(dirs, func(p string) bool { return filepath.Clean(p) == bin })
	}
	return dirs
}

// Paths returns live executable candidates in global PATH order, followed
// by standard locations used by non-interactive shells.
func (l Layout) Paths(home, name string) []string {
	dirs := append(globalPath(name), filepath.Join(home, ".local/bin"), filepath.Join(l.Brew, "bin"), filepath.Join(l.AlternateBrew, "bin"), l.System, l.AlternateSystem)
	if name == "bun" || name == "bunx" {
		dirs = append(dirs, filepath.Join(home, ".bun/bin"))
	}
	if name == "rustc" || name == "cargo" || name == "rustup" {
		dirs = append(dirs, filepath.Join(home, ".cargo/bin"))
	}
	var out []string
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		p := filepath.Join(dir, name)
		if st, e := os.Stat(p); e == nil && st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0 {
			out = add(out, p)
		}
	}
	return out
}

func add(paths []string, path string) []string {
	for _, p := range paths {
		if SameFile(path, p) {
			return paths
		}
	}
	return append(paths, path)
}

// OnPath returns the first executable on the global search path, without
// substituting a preferred fallback for an incorrectly configured shell.
func OnPath(name string) string {
	for _, d := range globalPath(name) {
		if !filepath.IsAbs(d) {
			continue
		}
		p := filepath.Join(d, name)
		if st, e := os.Stat(p); e == nil && st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0 {
			return p
		}
	}
	return ""
}

// VisibleAfterInstall checks precedence without running, creating or linking
// anything. A missing Homebrew Git cannot yet shadow Apple's launcher.
func VisibleAfterInstall(expected, active string) bool {
	if expected == "" {
		return false
	}
	for _, dir := range globalPath(filepath.Base(expected)) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if filepath.Clean(dir) == filepath.Dir(expected) {
			return true
		}
		if filepath.Join(dir, filepath.Base(expected)) == active {
			return false
		}
	}
	return false
}
