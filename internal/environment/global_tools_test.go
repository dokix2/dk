package environment

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/adapters/remote"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/coretools"
)

func nodeEnvironment(t *testing.T) *fixture {
	return runtimeEnvironment(t, "node", "24.7.1")
}

func runtimeEnvironment(t *testing.T, name, version string) *fixture {
	t.Helper()
	f := newFixture(t)
	f.file("mise.toml", "[tools]\n"+name+"='"+version+"'\n")
	f.save()
	f.bind()
	script := `#!/bin/sh
set -eu
path=$HOME/.local/share/mise/installs/@tool@/@version@
case "$1" in
 --version) echo "2026.12.9" ;;
 ls)
  if [ -x "$path/bin/@tool@" ];then
   printf '{"@tool@":[{"requested_version":"@version@","version":"@version@","installed":true,"active":true,"install_path":"%s"}]}' "$path"
  else
   echo '{"@tool@":[{"requested_version":"@version@","installed":false,"active":false}]}'
  fi ;;
 which) echo "$path/bin/@tool@" ;;
 bootstrap)
  [ "$*" = "bootstrap --only tools" ] || exit 12
  echo install >> "$HOME/log"
  mkdir -p "$path/bin"
  printf '#!/bin/sh\necho v@version@\n' > "$path/bin/@tool@"
  chmod 700 "$path/bin/@tool@"
  if [ "@tool@" = bun ]; then ln -s ./bun "$path/bin/bunx"; fi ;;
 *) exit 11 ;;
esac`
	write(t, filepath.Join(f.bin, "mise"), strings.NewReplacer("@tool@", name, "@version@", version).Replace(script), 0700)
	return f
}

func TestBunGlobalInstallAndRepair(t *testing.T) {
	f := runtimeEnvironment(t, "bun", "1.3.1")
	bin := filepath.Join(f.p.Home, ".local/bin")
	bun, bunx := filepath.Join(bin, "bun"), filepath.Join(bin, "bunx")
	plan := f.do(Request{Action: "plan"})
	want := find(t, plan, "tool:bun")
	if want.Action != "install" || want.Global != bun || len(want.Bundled) != 1 || want.Bundled[0].Global != bunx {
		t.Fatal(want)
	}
	setup := Request{Action: "setup", Yes: true}
	for _, action := range []string{"install", "noop", "link", "noop"} {
		if action == "link" {
			if err := os.Remove(bunx); err != nil {
				t.Fatal(err)
			}
		}
		r := f.do(setup)
		item := find(t, r, "tool:bun")
		if r.State != "ok" || item.Action != action || !coretools.SameFile(item.Path, bun) || !coretools.SameFile(bun, bunx) {
			t.Fatal(action, r)
		}
	}
	if log, err := os.ReadFile(filepath.Join(f.p.Home, "log")); err != nil || string(log) != "install\n" {
		t.Fatal(err, string(log))
	}
	for _, name := range []string{"node", "pnpm", "yarn"} {
		if _, err := os.Lstat(filepath.Join(bin, name)); !os.IsNotExist(err) {
			t.Fatal("unexpected command", name)
		}
	}
	write(t, filepath.Join(f.p.Home, ".local/share/mise/installs/bun/1.3.1/bin/bun"), "#!/bin/sh\necho 1.4.0\n", 0700)
	if it := find(t, f.do(Request{Action: "plan"}), "tool:bun"); it.Reason != "tool_runtime_mismatch" {
		t.Fatal(it)
	}
}

func TestBunConflictsOutsidePATH(t *testing.T) {
	for _, variant := range []string{"bun", "bunx", "dangling", "custom"} {
		t.Run(variant, func(t *testing.T) {
			f := runtimeEnvironment(t, "bun", "1.3.1")
			base, name := ".bun", "bun"
			switch variant {
			case "bunx", "dangling":
				name = "bunx"
			case "custom":
				base = "private-sentinel"
				t.Setenv("BUN_INSTALL", filepath.Join(f.p.Home, base))
			}
			foreign := filepath.Join(f.p.Home, base, "bin", name)
			if variant == "dangling" {
				if err := os.MkdirAll(filepath.Dir(foreign), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("bun", foreign); err != nil {
					t.Fatal(err)
				}
			} else {
				write(t, foreign, "#!/bin/sh\ntouch '"+filepath.Join(f.p.Home, "unexpected")+"'\n", 0700)
			}
			r := f.do(Request{Action: "setup", Yes: true})
			item := find(t, r, "tool:bun")
			c := item.Conflict
			if item.State != "blocked" || c == nil || c.Owner != "mise" || len(c.Found) != 1 || c.Found[0].Path != foreign {
				t.Fatal(item)
			}
			if strings.Contains(c.Prompt, "private-sentinel") || variant != "custom" && !strings.Contains(c.Prompt, "~/.bun/bin/"+name) {
				t.Fatal(c.Prompt)
			}
			for _, p := range []string{"log", "unexpected", ".local/bin/bun", ".local/bin/bunx"} {
				if _, err := os.Lstat(filepath.Join(f.p.Home, p)); !os.IsNotExist(err) {
					t.Fatal("unexpected write", p)
				}
			}
		})
	}
}

func TestOneGlobalNodeInstallAndLinkRepair(t *testing.T) {
	f := nodeEnvironment(t)
	q := Request{Action: "setup"}
	preview := f.do(q)
	dst := filepath.Join(f.p.Home, ".local/bin/node")
	if it := find(t, preview, "tool:node"); it.Action != "install" || it.Global != dst {
		t.Fatal(it)
	}
	if _, e := os.Lstat(dst); !os.IsNotExist(e) {
		t.Fatal("preview wrote a link")
	}
	q.Yes, q.PlanID = true, preview.PlanID
	r := f.do(q)
	node := find(t, r, "tool:node")
	exe, e := exec.LookPath("node")
	if r.State != "ok" || e != nil || exe != dst || !coretools.SameFile(exe, node.Path) {
		t.Fatal(r, e, exe)
	}
	q.PlanID = ""
	if it := find(t, f.do(q), "tool:node"); it.Action != "noop" {
		t.Fatal(it)
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	if it := find(t, f.do(q), "tool:node"); it.Action != "link" || !coretools.SameFile(dst, node.Path) {
		t.Fatal(it)
	}
	data, err := os.ReadFile(filepath.Join(f.p.Home, "log"))
	if err != nil || string(data) != "install\n" {
		t.Fatal(err, string(data))
	}
}

func TestForeignProviderOrShadowStopsInstall(t *testing.T) {
	for _, path := range []string{".nvm/versions/node/v24.7.1/bin/node", "Cellar/node/24.7.1/bin/node", "Cellar/node@22/22.16.0/bin/node", ".local/share/mise/installs/node/22.0.0/bin/node", ".local/bin/node"} {
		t.Run(path, func(t *testing.T) {
			f := nodeEnvironment(t)
			preview := f.do(Request{Action: "plan"})
			foreign := filepath.Join(f.p.Home, path)
			write(t, foreign, "#!/bin/sh\ntouch '"+filepath.Join(f.p.Home, "unexpected")+"'\n", 0700)
			if _, err := Execute(t.Context(), f.p, Request{Action: "setup", Yes: true, PlanID: preview.PlanID}); err == nil || !strings.Contains(err.Error(), "changed") {
				t.Fatal(err)
			}
			r := f.do(Request{Action: "setup", Yes: true})
			it := find(t, r, "tool:node")
			if r.State != "partial" || it.Conflict == nil || it.Conflict.Owner != "mise" || strings.Contains(it.Conflict.Prompt, f.p.Home) || len(it.Conflict.Found) != 1 || it.Conflict.Found[0].Path != foreign {
				t.Fatal(r)
			}
			for _, name := range []string{"log", "unexpected", ".local/share/dk/environment/tools.json"} {
				if _, err := os.Lstat(filepath.Join(f.p.Home, name)); !os.IsNotExist(err) {
					t.Fatalf("unexpected write to %q", name)
				}
			}
		})
	}
}

func TestGlobalLinkRefusesUnsafeParentsAndShadowing(t *testing.T) {
	for _, tc := range []string{"path", "parent", "broken"} {
		t.Run(tc, func(t *testing.T) {
			f := nodeEnvironment(t)
			switch tc {
			case "path":
				t.Setenv("PATH", f.bin+":/usr/bin:/bin")
			case "parent":
				if err := os.MkdirAll(filepath.Join(f.p.Home, ".local"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(t.TempDir(), filepath.Join(f.p.Home, ".local/bin")); err != nil {
					t.Fatal(err)
				}
			case "broken":
				if err := os.MkdirAll(filepath.Join(f.p.Home, ".local/bin"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("missing", filepath.Join(f.p.Home, ".local/bin/node")); err != nil {
					t.Fatal(err)
				}
			}
			if it := find(t, f.do(Request{Action: "setup", Yes: true}), "tool:node"); it.Conflict == nil {
				t.Fatal(it)
			}
			if _, err := os.Stat(filepath.Join(f.p.Home, "log")); !os.IsNotExist(err) {
				t.Fatal("ran install")
			}
		})
	}
}

func TestConfigurationCannotAssignTwoOwners(t *testing.T) {
	for _, m := range []MiseConfig{
		{Tools: map[string]string{"git": "latest"}, ToolAlias: map[string]string{"git": "conda:git"}},
		{Tools: map[string]string{"aqua:cli/cli": "2.105.0"}},
		{Tools: map[string]string{"github:jdx/mise": "latest"}},
		{Tools: map[string]string{"github:git/git": "latest"}},
		{Tools: map[string]string{"node": "24", "nodejs": "24"}},
		{Tools: map[string]string{"node": "22", "npm": "10"}},
		{Tools: map[string]string{"bun": "1", "bunx": "1"}},
		{Tools: map[string]string{"bun": "1"}, Bootstrap: Bootstrap{Packages: map[string]string{"brew:bun": "latest"}}},
		{Tools: map[string]string{"bun": "1"}, Dotfiles: map[string]File{"~/.local/bin/bunx": {}}},
		{Tools: map[string]string{"node": "22"}, Bootstrap: Bootstrap{Packages: map[string]string{"brew:corepack": "latest"}}},
		{Tools: map[string]string{"node": "22"}, Dotfiles: map[string]File{"~/.local/bin/npx": {}}},
		{Bootstrap: Bootstrap{Packages: map[string]string{"brew:git": "latest"}}},
		{Bootstrap: Bootstrap{Packages: map[string]string{"brew:gh": "latest"}}},
		{Bootstrap: Bootstrap{Packages: map[string]string{"brew:node@22": "latest"}}, Tools: map[string]string{"node": "24"}},
		{Bootstrap: Bootstrap{Packages: map[string]string{"apt:git": "latest"}}},
		{Dotfiles: map[string]File{"~/.local/bin/git": {}}},
	} {
		if validateMise(&Snapshot{}, &m) == nil {
			t.Fatalf("accepted %+v", m)
		}
	}
	if err := Provision(t.Context(), config.Paths{}, "target", remote.Bundle{Platform: "darwin-arm64", Mise: remote.Artifact{Path: "not-read"}}); err == nil || !strings.Contains(err.Error(), "Homebrew") {
		t.Fatal(err)
	}
}

func TestNodeBundleLinksAndRepair(t *testing.T) {
	f := nodeEnvironment(t)
	root := filepath.Join(f.p.Home, ".local/share/mise/installs/node/24.7.1")
	public := filepath.Join(f.p.Home, ".local/bin")
	initial := find(t, f.do(Request{Action: "plan"}), "tool:node")
	if initial.Action != "install" || len(initial.Bundled) != 3 || initial.Bundled[0].Path != "" {
		t.Fatal(initial)
	}
	// A distribution can omit corepack. Other local programs alongside node
	// are never exported, even if executable.
	write(t, filepath.Join(root, "bin/npm"), "#!/bin/sh\nexit 19\n", 0700)
	write(t, filepath.Join(root, "lib/npx.js"), "#!/bin/sh\nexit 20\n", 0700)
	if err := os.Symlink("../lib/npx.js", filepath.Join(root, "bin/npx")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "bin/custom"), "#!/bin/sh\nexit 21\n", 0700)
	setup := Request{Action: "setup", Yes: true}
	r := f.do(setup)
	if r.State != "ok" {
		t.Fatal(r)
	}
	for _, name := range []string{"node", "npm", "npx"} {
		if !coretools.SameFile(filepath.Join(root, "bin", name), filepath.Join(public, name)) {
			t.Fatal(name)
		}
	}
	for _, name := range []string{"custom", "corepack"} {
		if _, err := os.Lstat(filepath.Join(public, name)); !os.IsNotExist(err) {
			t.Fatal(name, err)
		}
	}
	if got := find(t, f.do(setup), "tool:node"); got.Action != "noop" || len(got.Bundled) != 0 {
		t.Fatal(got)
	}
	if err := os.Remove(filepath.Join(public, "npx")); err != nil {
		t.Fatal(err)
	}
	plan := f.do(Request{Action: "plan"})
	it := find(t, plan, "tool:node")
	if it.Action != "link" || len(it.Bundled) != 1 || it.Bundled[0].Name != "npx" || it.Bundled[0].Global != filepath.Join(public, "npx") {
		t.Fatal(it)
	}
	setup.PlanID = plan.PlanID
	if got := find(t, f.do(setup), "tool:node"); got.State != "ready" || got.Action != "link" {
		t.Fatal(got)
	}
	if data, err := os.ReadFile(filepath.Join(f.p.Home, "log")); err != nil || string(data) != "install\n" {
		t.Fatal(string(data), err)
	}
}

func TestNodeBundleProtectsExistingCommands(t *testing.T) {
	for _, variant := range []string{"existing", "dangling", "escaping"} {
		t.Run(variant, func(t *testing.T) {
			f := nodeEnvironment(t)
			public := filepath.Join(f.p.Home, ".local/bin")
			if err := os.MkdirAll(public, 0700); err != nil {
				t.Fatal(err)
			}
			npm := filepath.Join(public, "npm")
			switch variant {
			case "existing":
				write(t, npm, "existing", 0700)
			case "dangling":
				if err := os.Symlink("retired/npm", npm); err != nil {
					t.Fatal(err)
				}
			case "escaping":
				dir := filepath.Join(f.p.Home, ".local/share/mise/installs/node/24.7.1/bin")
				write(t, filepath.Join(dir, "node"), "#!/bin/sh\necho v24.7.1\n", 0700)
				unrelated := filepath.Join(f.p.Home, "another-installer")
				write(t, unrelated, "unrelated", 0700)
				if err := os.Symlink(unrelated, filepath.Join(dir, "npm")); err != nil {
					t.Fatal(err)
				}
			}
			r := f.do(Request{Action: "setup", Yes: true})
			it := find(t, r, "tool:node")
			if r.State != "partial" || it.State != "blocked" {
				t.Fatal(r)
			}
			if variant == "escaping" && it.Reason != "invalid_bundled_command" {
				t.Fatal(it)
			}
			if variant != "escaping" && (it.Conflict == nil || it.Conflict.Expected != npm) {
				t.Fatal(it)
			}
			if variant == "existing" {
				if body, err := os.ReadFile(npm); err != nil || string(body) != "existing" {
					t.Fatal(body, err)
				}
			}
			if variant == "dangling" {
				if dest, err := os.Readlink(npm); err != nil || dest != "retired/npm" {
					t.Fatal(dest, err)
				}
			}
			for _, path := range []string{filepath.Join(f.p.Home, "log"), filepath.Join(public, "node"), filepath.Join(public, "npx")} {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatal(path, err)
				}
			}
		})
	}
}
