package environment

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/platform"
)

// Every write uses a separate configuration containing only the approved
// entry. A failed install cannot cause unrelated resources to be applied.
type unit struct {
	kind, key   string
	pin         string
	npmDigest   string
	invalidLock bool
	client      mise.Client
}

func (l *local) unit(kind, key string) (unit, error) {
	dir, err := os.MkdirTemp(l.work, "unit-")
	if err != nil {
		return unit{}, err
	}
	c := mise.Client{Bin: l.bin, Dir: dir, Home: l.paths.Home}
	u := unit{kind: kind, key: key, client: c}
	cfg := map[string]any{}
	var f File
	switch kind {
	case "tools":
		cfg["tools"] = map[string]string{key: l.cfg.Mise.Tools[key]}
		backend := l.cfg.Mise.ToolAlias[key]
		if backend != "" {
			cfg["tool_alias"] = map[string]string{key: backend}
		}
		base := l.snap.Root
		if l.cfg.Toolset != "" {
			base = filepath.Join(base, "toolsets", l.cfg.Toolset)
		}
		lock, err := os.ReadFile(filepath.Join(base, "mise.lock"))
		if err != nil && !os.IsNotExist(err) {
			return u, err
		}
		if err == nil {
			pin, err := mise.NarrowLock(lock, key, l.cfg.Mise.Tools[key], backend)
			if err != nil || !matchVersion(pin.Version, l.cfg.Mise.Tools[key]) {
				u.invalidLock = true
				return u, nil
			}
			u.pin, u.npmDigest = pin.Version, pin.NPMDigest
			if u.npmDigest != "" && pin.StageNPM(base, dir, key) != nil {
				u.invalidLock = true
				return u, nil
			}
			cfg["tools"] = map[string]string{key: pin.Version}
			if err = os.WriteFile(filepath.Join(dir, "mise.lock"), pin.Data, 0600); err != nil {
				return u, err
			}
			u.client.Locked = true
		}
	case "packages":
		cfg["bootstrap"] = map[string]any{"packages": map[string]string{key: l.cfg.Mise.Bootstrap.Packages[key]}}
	case "files":
		f = l.cfg.Mise.Bootstrap.Files[key]
		cfg["bootstrap"] = map[string]any{"files": map[string]File{key: f}}
	case "dotfiles":
		f = l.cfg.Mise.Dotfiles[key]
		cfg["dotfiles"] = map[string]File{key: f}
	default:
		return u, errors.New("invalid mise section")
	}
	if f.Source != "" {
		b, err := os.ReadFile(filepath.Join(l.snap.Root, f.Source))
		if err != nil {
			return u, err
		}
		dst := filepath.Join(dir, f.Source)
		if err = os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return u, err
		}
		if err = os.WriteFile(dst, b, 0600); err != nil {
			return u, err
		}
	}
	data, err := toml.Marshal(cfg)
	if err != nil {
		return u, err
	}
	return u, os.WriteFile(filepath.Join(dir, "mise.toml"), data, 0600)
}

func (l *local) tool(ctx context.Context, name string, u unit) Item {
	want := l.cfg.Mise.Tools[name]
	if u.pin != "" {
		want = u.pin
	}
	it := Item{ID: "tool:" + name, Desired: want, State: "ready", Action: "noop", Via: "mise"}
	if strings.HasPrefix(name, "npm:") {
		it.Requires = []string{"tool:node"}
		if l.tools != nil && l.tools["node"].State != "ready" && l.tools["node"].State != "pending" {
			return blocked(it, "dependency_unavailable")
		}
	}
	if u.invalidLock {
		return blocked(it, "lock_mismatch")
	}
	// A [tools] declaration selects mise even without a lockfile. Only a
	// feature prerequisite outside that table can come from the host PATH.
	if want == "" {
		if checked := l.detectDependencyConflict(it, name); checked.Conflict != nil {
			return checked
		}
		var ext Item
		if slices.Contains(toolProbes, name) {
			ext = probe(ctx, l.paths, name)
		} else {
			ext.Path = platform.Lookup(l.paths.Home, name)
			if ext.Path != "" {
				ext.State = "found"
			}
		}
		if ext.State == "found" {
			it.Path = ext.Path
			it.Version = ext.Version
			it.Via = "external"
			return it
		}
		return blocked(it, "missing_or_unverified_dependency")
	}
	if l.miseProblem != "" {
		return blocked(it, l.miseProblem)
	}
	if u.npmDigest != "" && u.client.CheckNPMGraph(ctx) != nil {
		return blocked(it, "lock_mismatch")
	}
	if name == "rust" {
		return l.rustTool(ctx, u, it)
	}
	v, it := resolveRuntime(ctx, u, it)
	if it.State == "blocked" {
		return it
	}
	return l.globalTool(it, name, v)
}

// Resolve an exact installation record before inspecting any executables.
func selectedRuntime(ctx context.Context, u unit, it Item) (mise.Tool, Item) {
	name, want := u.key, it.Desired
	rows, err := u.client.Tools(ctx)
	if err != nil {
		return mise.Tool{}, blocked(it, "mise_query_failed")
	}
	versions := rows[name]

	if len(versions) != 1 {
		return mise.Tool{}, blocked(it, "ambiguous_tool")
	}
	v := versions[0]
	if v.Request != want {
		return mise.Tool{}, blocked(it, "tool_request_mismatch")
	}
	if !v.Installed {
		it.State = "pending"
		it.Action = "install"
		return v, it
	}
	if !v.Active || !matchVersion(v.Version, want) || !filepath.IsAbs(v.Path) || u.pin != "" && v.Version != u.pin {
		return mise.Tool{}, blocked(it, "tool_version_mismatch")
	}
	it.Version = v.Version
	return v, it
}

// Verify regular distributions independently of PATH. When replacing an
// active version, its old links must still be live during this check.
func resolveRuntime(ctx context.Context, u unit, it Item) (mise.Tool, Item) {
	v, it := selectedRuntime(ctx, u, it)
	if it.State != "ready" {
		return v, it
	}
	name := u.key
	exe := toolCommand(name)
	var err error
	it.Path, err = u.client.Which(ctx, name, exe, v)
	if err != nil {
		return mise.Tool{}, blocked(it, "tool_executable_unavailable")
	}
	if slices.Contains(toolProbes, exe) {
		observed := probeVersion(ctx, u.client.Home, exe, Item{Path: it.Path})
		if observed.State != "found" || observed.Version != strings.TrimPrefix(v.Version, "v") {
			return mise.Tool{}, blocked(it, "tool_runtime_mismatch")
		}
	}
	return v, it
}

func (l *local) pkg(ctx context.Context, u unit) Item {
	it := Item{ID: "package:" + u.key, Via: "mise", Desired: "present", Action: "noop", State: "ready"}
	manager, _, _ := strings.Cut(u.key, ":")
	if (manager == "brew-cask" && runtime.GOOS != "darwin") || ((manager == "apt" || manager == "dnf") && runtime.GOOS != "linux") {
		it.State = "unsupported"
		it.Reason = "platform"
		return it
	}
	if l.miseProblem != "" {
		return blocked(it, l.miseProblem)
	}
	if (manager == "apt" || manager == "dnf") && platform.Lookup(l.paths.Home, manager) == "" {
		return blocked(it, "package_manager_missing")
	}
	// Casks require metadata even for detection. Keep status offline, only
	// resolve a declared cask in the explicit plan/setup paths.
	plan, err := u.client.PackagePlan(ctx, manager == "brew-cask" && l.resolveCasks)
	if err != nil || len(plan) != 1 || plan[0].ID.Kind != "package" || plan[0].ID.Name != u.key {
		return blocked(it, "package_query_failed")
	}
	switch plan[0].Action {
	case "noop":
	case "create":
		it.State = "pending"
		it.Action = "install"
	default:
		return blocked(it, "package_requires_review")
	}
	return l.globalPackage(it, manager, u.key)
}

func (l *local) managedFile(ctx context.Context, u unit) Item {
	it := Item{ID: "file:" + u.key, Via: "mise", Action: "noop", State: "ready"}
	if l.miseProblem != "" {
		return blocked(it, l.miseProblem)
	}
	dst := filepath.Join(l.paths.Home, strings.TrimPrefix(u.key, "~/"))
	it.Path = dst
	source := l.snap.Dir
	if l.snap.File != "" {
		source = l.snap.Location()
	}
	for _, reserved := range []string{l.paths.Config, l.paths.Data, l.paths.State, l.paths.Cache, source, filepath.Join(l.paths.Home, ".local/bin/dk"), filepath.Join(l.paths.Home, ".local/bin/mise")} {
		if pathsOverlap(dst, reserved) {
			return blocked(it, "reserved_path")
		}
	}
	before, err := fileFingerprint(l.paths.Home, dst)
	if err != nil {
		return blocked(it, "unsafe_file")
	}
	l.fingerprints[it.ID] = before
	var state string
	if u.kind == "dotfiles" {
		plan, err := u.client.Dots(ctx)
		if err != nil {
			return blocked(it, "dotfile_query_failed")
		}
		state = plan[u.key]
	} else {
		plan, err := u.client.Plan(ctx)
		if err != nil || len(plan) != 1 || plan[0].ID.Kind != "file" || filepath.Clean(plan[0].ID.Name) != dst {
			return blocked(it, "file_query_failed")
		}
		state = plan[0].Action
	}
	switch state {
	case "noop", "applied":
		if before == "" {
			return blocked(it, "file_missing")
		}
	case "missing", "create":
		if before != "" {
			return blocked(it, "file_conflict")
		}
		it.State = "pending"
		it.Action = "create"
	case "differs", "update":
		if before == "" || before != l.receipts[it.ID] {
			return blocked(it, "local_edit_or_unmanaged")
		}
		it.State = "pending"
		it.Action = "update"
	default:
		return blocked(it, "file_requires_review")
	}
	return it
}

func receiptsPath(p config.Paths) string { return filepath.Join(p.Data, "environment", "files.json") }

// RunTool uses the same resolution and pin checks as setup. Neither a shell
// startup change nor an implicit download is needed at execution time.
func RunTool(ctx context.Context, p config.Paths, name string, args []string, in io.Reader, out, errOut io.Writer) (int, error) {
	return withTool(ctx, p, name, func(exe string, env []string) (int, error) {
		return platform.Foreground(ctx, exe, args, env, in, out, errOut)
	})
}

// CheckTool prepares the selected runtime without launching arbitrary arguments.
func CheckTool(ctx context.Context, p config.Paths, name string) error {
	_, err := withTool(ctx, p, name, func(string, []string) (int, error) { return 0, nil })
	return err
}

func withTool(ctx context.Context, p config.Paths, name string, run func(string, []string) (int, error)) (int, error) {
	b, err := ReadBinding(p)
	if err != nil {
		return 1, err
	}
	tmp, err := os.MkdirTemp("", "dk-tool-")
	if err != nil {
		return 1, err
	}
	defer os.RemoveAll(tmp)
	l := local{paths: p, work: tmp}
	requireMise := func() error {
		l.bin = platform.Lookup(p.Home, "mise")
		if _, err := (mise.Client{Bin: l.bin, Dir: tmp, Home: p.Home}).Check(ctx); err != nil {
			return errors.New("compatible mise required")
		}
		return nil
	}
	selected, err := readSelection(p)
	if err != nil {
		return 1, err
	}
	var resolve func(string) (string, string, error)
	requested := name
	// Resolve the public command to its declared owner. Never search PATH
	// for an undeclared tool or expose arbitrary commands from its bin dir.
	owner := func(declared, npm bool) string {
		if !declared {
			if npm {
				return "npm:" + requested
			}
			switch requested {
			case "cargo", "rustc":
				return "rust"
			case "gofmt":
				return "go"
			}
		}
		return requested
	}
	// A cached remote source may already point at a newer revision after
	// a failed setup. The last committed selections still own the tools.
	if sameSource(selected.Binding, b) {
		name = owner(selected.Tools[requested].Version != "", selected.Tools["npm:"+requested].Version != "")
		t, ok := selected.Tools[name]
		if !ok {
			return 1, errors.New("tool is not selected; review dk plan")
		}
		if t.Backend != "native" {
			if err := requireMise(); err != nil {
				return 1, err
			}
		}
		resolve = func(key string) (string, string, error) {
			t := selected.Tools[key]
			path, err := l.selectedPath(ctx, key, t)
			return path, t.Version, err
		}
	} else {
		s, err := OpenSnapshot(ctx, p, b, "")
		if err != nil {
			return 1, err
		}
		defer s.Close()
		c, err := Load(s)
		if err != nil {
			return 1, err
		}
		name = owner(c.Mise.Tools[requested] != "" || c.Native[requested] != "", c.Mise.Tools["npm:"+requested] != "")
		l.snap = s
		l.cfg = c
		if c.Native[name] == "" {
			if _, ok := c.Mise.Tools[name]; !ok {
				return 1, errors.New("tool is not declared in [tools] or [native]")
			}
			if err := requireMise(); err != nil {
				return 1, err
			}
		}
		resolve = func(key string) (string, string, error) {
			var item Item
			if c.Native[key] != "" {
				item = l.nativeTool(ctx, key)
			} else {
				u, err := l.unit("tools", key)
				if err != nil {
					return "", "", err
				}
				item = l.tool(ctx, key, u)
			}
			if item.State != "ready" {
				return "", "", errors.New("tool is not ready; review dk plan")
			}
			return item.Path, item.Version, nil
		}
	}
	exe, version, err := resolve(name)
	if err != nil {
		return 1, err
	}
	path := filepath.Dir(exe)
	if strings.HasPrefix(name, "npm:") {
		node, _, err := resolve("node")
		if err != nil {
			return 1, err
		}
		path = filepath.Dir(node) + ":" + path
	} else if requested != name {
		exe = filepath.Join(path, requested)
	}
	if inherited := os.Getenv("PATH"); inherited != "" {
		path += ":" + inherited
	}
	omit := []string{"PATH="}
	extra := []string{"PATH=" + path}
	// Explicit dk execution uses the selection even under a project
	// override. Ordinary shell commands retain native project selection.
	switch name {
	case "go":
		omit = append(omit, "GOROOT=", "GOTOOLCHAIN=")
		extra = append(extra, "GOTOOLCHAIN=local")
	case "rust":
		omit = append(omit, "RUSTUP_TOOLCHAIN=", "RUSTUP_AUTO_INSTALL=")
		extra = append(extra, "RUSTUP_TOOLCHAIN="+version, "RUSTUP_AUTO_INSTALL=0")
	}
	env := append(platform.EnvExcept(omit...), extra...)
	return run(exe, env)
}
