package environment

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pythonVersions(f *fixture, python, uv string) string {
	f.file("mise.lock", fmt.Sprintf(`lockfile_version=5
[[tools.python]]
version='%s'
backend='core:python'
specifiers=['3.13']
[[tools.uv]]
version='%s'
backend='aqua:astral-sh/uv'
specifiers=['0.13']
`, python, uv))
	return f.save()
}

func pythonFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	write(t, filepath.Join(f.bin, "mise"), switchingMise, 0700)
	f.file("mise.toml", "[tools]\npython='3.13'\nuv='0.13'\n")
	pythonVersions(f, "3.13.17", "0.13.14")
	f.bind()
	return f
}

func checkPythonCommands(f *fixture, python, uv string) {
	f.t.Helper()
	for name, version := range map[string]string{"python": python, "uv": uv} {
		dir := "bin"
		cmds := []string{"python3", "python", "pip", "pip3"}
		if name == "uv" {
			dir = "uv-aarch64-apple-darwin"
			cmds = []string{"uv", "uvx"}
		}
		root := filepath.Join(f.p.Home, ".local/share/mise/installs", name)
		for _, cmd := range cmds {
			got, err := os.Readlink(filepath.Join(f.p.Home, ".local/bin", cmd))
			if err != nil || got != filepath.Join(root, version, dir, cmd) {
				f.t.Fatal(cmd, got, err)
			}
		}
		var output bytes.Buffer
		code, err := RunTool(f.t.Context(), f.p, name, []string{"--version"}, nil, &output, &output)
		if err != nil || code != 0 || strings.TrimSpace(output.String()) != version {
			f.t.Fatal(name, output.String(), code, err)
		}
	}
}

func TestPythonAndUVGlobalSetup(t *testing.T) {
	f := pythonFixture(t)
	venv := filepath.Join(f.p.Home, "project", ".venv")
	private := filepath.Join(f.p.Home, ".local/share/uv/python/cpython-3.14-macos-aarch64-none/bin/python3")
	write(t, private, "private-runtime", 0700)
	for _, cmd := range []string{"python", "python3", "pip", "pip3", "uv", "uvx"} {
		write(t, filepath.Join(venv, "bin", cmd), "#!/bin/sh\nexit 21\n", 0700)
	}
	t.Setenv("VIRTUAL_ENV", venv)
	t.Setenv("PATH", filepath.Join(venv, "bin")+":"+os.Getenv("PATH"))
	plan := f.do(Request{Action: "plan"})
	if plan.State != "changes" || len(find(t, plan, "tool:python").Bundled) != 3 || len(find(t, plan, "tool:uv").Bundled) != 1 {
		t.Fatal(plan)
	}
	setup := Request{Action: "setup", Yes: true}
	if r := f.do(Request{Action: "setup", Yes: true, PlanID: plan.PlanID}); r.State != "ok" {
		t.Fatal(r)
	}
	checkPythonCommands(f, "3.13.17", "0.13.14")
	log := runtimeLog(f)
	for _, cmd := range []string{"python", "pip3", "uvx"} {
		if err := os.Remove(filepath.Join(f.p.Home, ".local/bin", cmd)); err != nil {
			t.Fatal(err)
		}
	}
	for _, action := range []string{"link", "noop"} {
		r := f.do(setup)
		if r.State != "ok" || find(t, r, "tool:python").Action != action || find(t, r, "tool:uv").Action != action || runtimeLog(f) != log {
			t.Fatal(action, r)
		}
		checkPythonCommands(f, "3.13.17", "0.13.14")
	}
	pythonVersions(f, "3.13.18", "0.13.15")
	// A failure while preparing uv must preserve both previously selected versions.
	write(t, filepath.Join(f.p.Home, "offline-uv"), "offline", 0600)
	if r := f.do(setup); r.State == "ok" {
		t.Fatal(r)
	}
	checkPythonCommands(f, "3.13.17", "0.13.14")
	if err := os.Remove(filepath.Join(f.p.Home, "offline-uv")); err != nil {
		t.Fatal(err)
	}
	if r := f.do(setup); r.State != "ok" {
		t.Fatal(r)
	}
	checkPythonCommands(f, "3.13.18", "0.13.15")
	if r := f.do(Request{Action: "plan"}); r.State != "ok" {
		t.Fatal(r)
	}
	for _, rel := range []string{"python/3.13.17", "uv/0.13.14"} {
		if _, err := os.Lstat(filepath.Join(f.p.Home, ".local/share/mise/installs", rel)); !os.IsNotExist(err) {
			t.Fatal(rel, err)
		}
	}
	if b, err := os.ReadFile(private); err != nil || string(b) != "private-runtime" {
		t.Fatal(string(b), err)
	}
	if b, err := os.ReadFile(filepath.Join(venv, "bin/python")); err != nil || string(b) != "#!/bin/sh\nexit 21\n" {
		t.Fatal(string(b), err)
	}
}

func TestPythonAndUVForeignCommands(t *testing.T) {
	for _, tc := range []struct{ path, tool, owner string }{
		{".pyenv/shims/python3", "python", "pyenv"},
		{"private-sentinel/shims/python", "python", "pyenv"},
		{".local/bin/pip3", "python", "standalone"},
		{".local/bin/uv", "uv", "standalone"},
		{".local/bin/uvx", "uv", "standalone"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			f := pythonFixture(t)
			t.Setenv("PYENV_ROOT", filepath.Join(f.p.Home, "private-sentinel"))
			p := filepath.Join(f.p.Home, tc.path)
			write(t, p, "#!/bin/sh\ntouch \"$HOME/ran\"\n", 0700)
			r := f.do(Request{Action: "setup", Yes: true})
			i := find(t, r, "tool:"+tc.tool)
			c := i.Conflict
			if i.State != "blocked" || c == nil || len(c.Found) != 1 || c.Found[0].Source != tc.owner || strings.Contains(c.Prompt, "private-sentinel") {
				t.Fatal(i, c)
			}
			for _, path := range []string{"ran", "log"} {
				if _, err := os.Lstat(filepath.Join(f.p.Home, path)); !os.IsNotExist(err) {
					t.Fatal(path, err)
				}
			}
		})
	}
}

func TestPythonPackagesBlockRetirement(t *testing.T) {
	f := pythonFixture(t)
	q := Request{Action: "setup", Yes: true}
	if r := f.do(q); r.State != "ok" {
		t.Fatal(r)
	}
	pythonVersions(f, "3.13.18", "0.13.15")
	for _, rel := range []string{"lib/python3.13/site-packages/pip_extra.py", "lib/python3.13/site-packages/example.pth", "bin/extra"} {
		path := filepath.Join(f.p.Home, ".local/share/mise/installs/python/3.13.17", rel)
		write(t, path, "mine", 0600)
		before := runtimeLog(f)
		r := f.do(q)
		if it := find(t, r, "tool:python"); it.Reason != "global_packages_present" || runtimeLog(f) != before {
			t.Fatal(it)
		}
		checkPythonCommands(f, "3.13.17", "0.13.14")
		if b, err := os.ReadFile(path); err != nil || string(b) != "mine" {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPythonBundleCommandsAreReserved(t *testing.T) {
	for _, pair := range [][2]string{{"python", "python3"}, {"python", "pip"}, {"python", "pip3"}, {"uv", "uvx"}, {"aqua:astral-sh/uv", "uvx"}} {
		c := MiseConfig{Tools: map[string]string{pair[0]: "latest", pair[1]: "latest"}}
		if err := validateMise(&Snapshot{}, &c); err == nil || !strings.Contains(err.Error(), "multiple managers") {
			t.Fatal(pair, err)
		}
	}
}

func TestPythonCleanupChecksInterpreterBehindSymlink(t *testing.T) {
	f := pythonFixture(t)
	q := Request{Action: "setup", Yes: true}
	if r := f.do(q); r.State != "ok" {
		t.Fatal(r)
	}
	pythonVersions(f, "3.13.18", "0.13.15")
	hold := filepath.Join(f.p.Home, "hold-python@3.13.17")
	write(t, hold, "hold", 0600)
	if r := f.do(q); find(t, r, "tool:python").Reason != "version_cleanup_pending" {
		t.Fatal(r)
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(f.p.Home, ".local/share/mise/installs/python/3.13.17/bin")
	if target, err := os.Readlink(filepath.Join(bin, "python3")); err != nil || target != "python3.13" {
		t.Fatal(target, err)
	}
	replacement := filepath.Join(bin, "python3.13")
	write(t, replacement, "user replacement", 0700)
	before := runtimeLog(f)
	if r := f.do(q); find(t, r, "tool:python").Reason != "selected_installation_changed" || before != runtimeLog(f) {
		t.Fatal(r)
	}
	if b, err := os.ReadFile(replacement); err != nil || string(b) != "user replacement" {
		t.Fatal(err)
	}
}
