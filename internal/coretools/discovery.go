package coretools

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

type Finding struct {
	Path   string `json:"path"`
	Source string `json:"source"`
}

type Inventory struct {
	Expected string
	Owner    string
	Active   string
	Included []Finding
	System   []string
	Reason   string
}

func (l Layout) origin(home, name, p string) string {
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "unresolved"
	}
	if strings.Contains(p, "/mise/installs/") || strings.Contains(real, "/mise/installs/npm-") {
		return "mise"
	}
	for _, prefix := range []string{l.Brew, l.AlternateBrew} {
		if strings.HasPrefix(real, filepath.Join(prefix, "Cellar")+"/") ||
			name == "brew" && (real == filepath.Join(prefix, "bin/brew") || real == filepath.Join(prefix, "Homebrew/bin/brew")) {
			return "homebrew"
		}
	}
	switch {
	case strings.Contains(real, "/.bun/install/global/"):
		return "bun"
	case strings.Contains(real, "/node_modules/"):
		return "npm"
	case strings.Contains(real, "/Caskroom/"):
		return "homebrew"
	case strings.Contains(real, "/dk/core/installs/"):
		return "dk-legacy"
	case strings.Contains(real, "/mise/installs/"):
		return "mise"
	case strings.Contains(real, "/.nvm/") || strings.Contains(real, "/versions/node/"):
		return "nvm"
	case strings.Contains(real, "/.asdf/"):
		return "asdf"
	case strings.Contains(real, "/.volta/"):
		return "volta"
	case (name == "rustc" || name == "cargo" || name == "rustup") && under(real, filepath.Join(home, ".cargo/bin")):
		return "rustup"
	case (name == "go" || name == "gofmt") && under(real, "/usr/local/go"):
		return "go"
	case pythonCommand(name) && (under(real, filepath.Join(home, ".pyenv")) || under(real, os.Getenv("PYENV_ROOT"))):
		return "pyenv"
	case pythonCommand(name) && (under(real, filepath.Join(home, ".local/share/uv/python")) || under(real, os.Getenv("UV_PYTHON_INSTALL_DIR"))):
		return "uv"
	case under(real, filepath.Join(home, ".bun/bin")):
		return "standalone"
	case under(real, l.System) || under(real, l.AlternateSystem):
		return "system"
	case strings.HasPrefix(real, filepath.Join(home, ".local/bin")+"/"):
		return "standalone"
	default:
		return "other"
	}
}

func under(path, dir string) bool {
	if dir == "" || !filepath.IsAbs(dir) {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

var uvArchive = regexp.MustCompile(`^uv-[a-z0-9_]+-[a-z0-9_-]+$`)

var pythonFormula = regexp.MustCompile(`^python@3\.[0-9]+$`)

// Only the Cellar scan may omit a private Python installed for a formula.
// Paths and explicit global links are collected independently, so exposing
// the interpreter again still produces a conflict.
func privateBrewPython(keg, path string) bool {
	real, err := filepath.EvalSymlinks(path)
	if err != nil || !under(real, keg) {
		return false
	}
	st, err := os.Stat(real)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 {
		return false
	}
	f, err := os.OpenFile(filepath.Join(keg, "INSTALL_RECEIPT.json"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	const limit = 1 << 20
	st, err = f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(f, limit+1))
	var receipt struct {
		Requested *bool `json:"installed_on_request"`
	}
	return err == nil && len(body) <= limit && json.Unmarshal(body, &receipt) == nil &&
		receipt.Requested != nil && !*receipt.Requested
}

// MiseBin resolves the layouts dk can safely switch. The Aqua archive
// for uv keeps a target-specific directory (e.g. uv-aarch64-apple-darwin).
// Do not search arbitrary descendants or choose between two launchers.
func MiseBin(root string) (string, error) {
	bin := filepath.Join(root, "bin")
	if filepath.Base(filepath.Dir(root)) != "uv" {
		return bin, nil
	}
	d, err := os.OpenFile(root, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return bin, nil
	}
	if err != nil {
		return "", err
	}
	defer d.Close()
	entries, err := d.ReadDir(33)
	invalid := errors.New("unrecognized uv installation")
	if err != nil && err != io.EOF || len(entries) > 32 {
		return "", invalid
	}
	var found string
	for _, entry := range entries {
		var candidate string
		switch {
		case entry.Name() == "uv" || entry.Name() == "uvx":
			candidate = root
		case entry.Name() == "bin" || uvArchive.MatchString(entry.Name()):
			if !entry.IsDir() {
				return "", invalid
			}
			candidate = filepath.Join(root, entry.Name())
		default:
			continue
		}
		if found != "" && found != candidate {
			return "", invalid
		}
		found = candidate
	}
	if found != "" {
		return found, nil
	}
	return bin, nil
}

// Walk only known manager locations and one level of version directories.
// A broken link, inaccessible path or incomplete installation is not absence.
func (l Layout) Discover(home, data, name string) Inventory {
	return l.discover(home, data, name, false)
}

// DiscoverCLI includes global JS package bins even for an SSH process
// without an interactive shell's PATH. Never inspect project dependencies.
func (l Layout) DiscoverCLI(home, data, name string) Inventory {
	return l.discover(home, data, name, true)
}

func (l Layout) discover(home, data, name string, jsBins bool) Inventory {
	inv := Inventory{Owner: l.Owner(name), Expected: l.Expected(home, name), Active: OnPath(name)}
	paths := l.Paths(home, name)
	visit := func(path string) {
		if !filepath.IsAbs(path) {
			return
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			if err != nil {
				inv.Reason = "inspection_failed"
			}
			paths = add(paths, path)
		}
	}
	visit(inv.Expected)
	visit(filepath.Join(home, ".local/bin", name))
	visit(filepath.Join(home, "bin", name))
	visit(filepath.Join(home, ".cargo/bin", name))
	visit(filepath.Join(home, ".volta/bin", name))
	visit(filepath.Join(home, ".asdf/shims", name))
	// The official Go archive uses /usr/local/go even if a non-login
	// shell omits it. Never enumerate project toolchains in the module cache.
	if name == "go" || name == "gofmt" {
		for _, prefix := range []string{l.Brew, l.AlternateBrew} {
			if prefix == "/usr/local" {
				visit(filepath.Join(prefix, "go/bin", name))
			}
		}
		if root := os.Getenv("GOROOT"); filepath.IsAbs(root) {
			visit(filepath.Join(root, "bin", name))
		}
	}
	// An interactive shell may enable pyenv even when SSH does not. Look
	// for its public shims, never enumerate project interpreters or venvs.
	if pythonCommand(name) {
		for _, root := range []string{filepath.Join(home, ".pyenv"), os.Getenv("PYENV_ROOT")} {
			if filepath.IsAbs(root) {
				visit(filepath.Join(root, "shims", name))
			}
		}
	}
	// Bun's installer normally changes interactive shells only. An SSH
	// session must still see a native install, even a broken bunx link.
	if jsBins || name == "bun" || name == "bunx" {
		visit(filepath.Join(home, ".bun/bin", name))
		if root := os.Getenv("BUN_INSTALL"); filepath.IsAbs(root) {
			visit(filepath.Join(root, "bin", name))
		}
	}
	if jsBins {
		for _, dir := range []string{filepath.Join(home, ".npm-global/bin"), filepath.Join(home, ".local/share/pnpm"), os.Getenv("PNPM_HOME")} {
			if filepath.IsAbs(dir) {
				visit(filepath.Join(dir, name))
			}
		}
		for _, k := range []string{"NPM_CONFIG_PREFIX", "npm_config_prefix"} {
			if prefix := os.Getenv(k); filepath.IsAbs(prefix) {
				visit(filepath.Join(prefix, "bin", name))
			}
		}
	}
	// Always include the default data location. A shell and an SSH process
	// can have different XDG or manager settings.
	miseRoots := []string{filepath.Join(home, ".local/share/mise")}
	if xdg := filepath.Join(filepath.Dir(data), "mise"); filepath.IsAbs(xdg) && xdg != miseRoots[0] {
		miseRoots = append(miseRoots, xdg)
	}
	if alt := os.Getenv("MISE_DATA_DIR"); filepath.IsAbs(alt) && !slices.Contains(miseRoots, alt) {
		miseRoots = append(miseRoots, alt)
	}
	versions := func(root string, bins ...string) {
		brewPython := name == "python3" && pythonFormula.MatchString(filepath.Base(root)) &&
			(filepath.Dir(root) == filepath.Join(l.Brew, "Cellar") || filepath.Dir(root) == filepath.Join(l.AlternateBrew, "Cellar"))
		d, e := os.OpenFile(root, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
		if os.IsNotExist(e) {
			return
		}
		if e != nil {
			inv.Reason = "inspection_failed"
			return
		}
		defer d.Close()
		entries, err := d.ReadDir(257)
		if err != nil && err != io.EOF || len(entries) > 256 {
			inv.Reason = "inspection_failed"
			return
		}
		slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		for _, entry := range entries {
			if !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
				continue
			}
			if (name == "uv" || name == "uvx") && filepath.Base(root) == "uv" && filepath.Base(filepath.Dir(root)) == "installs" {
				dir, err := MiseBin(filepath.Join(root, entry.Name()))
				if err != nil {
					inv.Reason = "inspection_failed"
					return
				}
				visit(filepath.Join(dir, name))
				continue
			}
			for _, bin := range bins {
				path := filepath.Join(root, entry.Name(), bin, name)
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					if brewPython && entry.IsDir() && privateBrewPython(filepath.Join(root, entry.Name()), path) {
						break
					}
					visit(path)
					break
				}
			}
		}
	}
	for _, prefix := range []string{l.Brew, l.AlternateBrew} {
		if name == "brew" {
			continue
		}
		cellar := filepath.Join(prefix, "Cellar")
		versions(filepath.Join(cellar, name), "bin")
		switch name {
		case "rustc", "cargo":
			versions(filepath.Join(cellar, "rust"), "bin")
			versions(filepath.Join(cellar, "rustup"), "bin")
		case "gofmt":
			versions(filepath.Join(cellar, "go"), "bin", "libexec/bin")
		}
		// Keg-only versioned formulae such as node@22 may not be linked into bin.
		if name == "node" || name == "python3" || name == "go" || name == "gofmt" {
			key := name
			if key == "python3" {
				key = "python"
			} else if key == "gofmt" {
				key = "go"
			}
			entries, e := os.ReadDir(cellar)
			if e != nil && !os.IsNotExist(e) {
				inv.Reason = "inspection_failed"
			}
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), key+"@") {
					versions(filepath.Join(cellar, entry.Name()), "bin", "libexec/bin")
				}
			}
		}
	}
	for _, root := range miseRoots {
		versions(filepath.Join(root, "installs", name), ".mise-bins", "bin", "")
		if jsBins {
			versions(filepath.Join(root, "installs", "node"), "bin")
			versions(filepath.Join(root, "installs", "npm-"+name), "node_modules/.bin", "bin")
		}
		if name == "python3" || name == "pip" || name == "pip3" {
			versions(filepath.Join(root, "installs", "python"), ".mise-bins", "bin", "")
		}
		if name == "uvx" {
			versions(filepath.Join(root, "installs", "uv"), ".mise-bins", "bin", "")
		}
		if name == "gofmt" {
			versions(filepath.Join(root, "installs", "go"), "bin")
		}
	}
	legacy := filepath.Join(home, ".local/share/dk")
	versions(filepath.Join(legacy, "core/installs", name), ".mise-bins", "bin", "")
	if filepath.IsAbs(data) && data != legacy {
		versions(filepath.Join(data, "core/installs", name), ".mise-bins", "bin", "")
	}
	versions(filepath.Join(home, ".asdf/installs", name), "bin", "")
	if name == "node" || jsBins {
		for _, root := range []string{filepath.Join(home, ".nvm"), os.Getenv("NVM_DIR")} {
			if filepath.IsAbs(root) {
				versions(filepath.Join(root, "versions/node"), "bin")
			}
		}
		versions(filepath.Join(home, ".local/share/fnm/node-versions"), "installation/bin")
		versions(filepath.Join(home, ".volta/tools/image/node"), "bin")
	}
	for _, p := range paths {
		if l.SystemFallback(name, p) {
			inv.System = append(inv.System, p)
			continue
		}
		// A mise shim dispatches to an installation; it is not another copy.
		shim := false
		for _, root := range miseRoots {
			if under(p, filepath.Join(root, "shims")) {
				shim = true
				break
			}
		}
		if shim && !IsCore(name) {
			continue
		}
		source := l.origin(home, name, p)
		inv.Included = append(inv.Included, Finding{p, source})
	}
	if inv.Reason != "" {
		return inv
	}
	if len(inv.Included) > 1 {
		inv.Reason = "multiple_installations"
		if inv.Owner == "homebrew" && l.Owned(home, name) {
			prefix := filepath.Join(l.Brew, "Cellar", name)
			sameFormula := true
			for _, candidate := range inv.Included {
				real, err := filepath.EvalSymlinks(candidate.Path)
				if err != nil || !under(real, prefix) {
					sameFormula = false
					break
				}
			}
			if sameFormula {
				inv.Reason = "multiple_homebrew_versions"
			}
		}
		return inv
	}
	if len(inv.Included) == 0 {
		return inv
	}
	p := inv.Included[0].Path
	if !SameFile(p, inv.Expected) || !l.Owned(home, name) {
		inv.Reason = "different_manager"
		if inv.Included[0].Source == inv.Owner {
			inv.Reason = "unexpected_location"
		}
	} else if st, err := os.Stat(inv.Expected); err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 {
		inv.Reason = "invalid_executable"
	} else if inv.Active == "" {
		inv.Reason = "not_on_path"
	} else if !SameFile(inv.Active, inv.Expected) {
		inv.Reason = "path_shadowed"
	}
	return inv
}
