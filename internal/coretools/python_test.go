package coretools

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGlobalPythonAndUVScopes(t *testing.T) {
	l, home, data := testLayout(t)
	t.Setenv("PYENV_ROOT", "")
	t.Setenv("UV_PYTHON_INSTALL_DIR", "")
	global := home + "/.local/bin"
	venv := home + "/elsewhere/venv"
	t.Setenv("VIRTUAL_ENV", venv)
	t.Setenv("PATH", venv+"/bin/:"+global+":"+l.System)
	for _, name := range []string{"python", "python3", "pip", "pip3", "uv", "uvx"} {
		tool(t, venv+"/bin/"+name)
		tool(t, home+"/.local/share/uv/python/cpython-3.14-private/bin/"+name)
		if name == "python3" || name == "pip3" {
			tool(t, l.System+"/"+name)
		}
		p := tool(t, global+"/"+name)
		inv := l.Discover(home, data, name)
		if inv.Active != p || len(inv.Included) != 1 || inv.Included[0].Path != p {
			t.Fatal(name, inv)
		}
	}
	// A publicly linked uv interpreter still competes for the global name.
	if err := os.Remove(global + "/python3"); err != nil {
		t.Fatal(err)
	}
	link(t, home+"/.local/share/uv/python/cpython-3.14-private/bin/python3", global+"/python3")
	inv := l.Discover(home, data, "python3")
	if len(inv.Included) != 1 || inv.Included[0].Source != "uv" || len(inv.System) != 1 {
		t.Fatal(inv)
	}
	tool(t, home+"/.pyenv/shims/python3")
	if inv = l.Discover(home, data, "python3"); inv.Reason != "multiple_installations" || len(inv.Included) != 2 || inv.Included[1].Source != "pyenv" {
		t.Fatal(inv)
	}
	t.Setenv("VIRTUAL_ENV", "")
	if OnPath("python3") != venv+"/bin/python3" {
		t.Fatal("ignored a normal PATH entry")
	}
}

func TestBrewDependencyDoesNotCompeteWithGlobalPython(t *testing.T) {
	l, home, data := testLayout(t)
	t.Setenv("PYENV_ROOT", "")
	t.Setenv("UV_PYTHON_INSTALL_DIR", "")
	keg := filepath.Join(l.Brew, "Cellar/python@3.14/3.14.5")
	python := tool(t, filepath.Join(keg, "bin/python3"))
	receipt := filepath.Join(keg, "INSTALL_RECEIPT.json")
	global := tool(t, filepath.Join(home, ".local/bin/python3"))
	check := func(conflict bool) {
		t.Helper()
		inv := l.Discover(home, data, "python3")
		if conflict {
			if inv.Reason != "multiple_installations" || len(inv.Included) != 2 {
				t.Fatal(inv)
			}
		} else if len(inv.Included) != 1 || inv.Included[0].Path != global {
			t.Fatal(inv)
		}
	}
	check(true)
	for _, content := range []string{
		`{}`, `{"installed_on_request":true}`, `{"installed_on_request":null}`,
		`{"installed_on_request":false}bad`, `{"installed_on_request":"false"}`,
		`{"installed_on_request":false}`,
	} {
		if err := os.WriteFile(receipt, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		check(content != `{"installed_on_request":false}`)
	}
	if err := os.Rename(receipt, receipt+".copy"); err != nil {
		t.Fatal(err)
	}
	link(t, receipt+".copy", receipt)
	check(true)
	if err := os.Rename(receipt+".copy", receipt); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(python, python+".copy"); err != nil {
		t.Fatal(err)
	}
	link(t, "broken", python)
	check(true)
	if err := os.Rename(python+".copy", python); err != nil {
		t.Fatal(err)
	}
	check(false)
	// Public names must still be counted, whatever the receipt says.
	t.Setenv("PATH", filepath.Dir(python))
	check(true)
	t.Setenv("PATH", l.System)
	link(t, python, filepath.Join(l.Brew, "bin/python3"))
	check(true)
}

func TestUVInstallLayouts(t *testing.T) {
	for _, sub := range []string{"", "bin", "uv-aarch64-apple-darwin", "uv-x86_64-unknown-linux-gnu"} {
		t.Run("uv/"+sub, func(t *testing.T) {
			l, home, data := testLayout(t)
			root := home + "/.local/share/mise/installs/uv/0.13.1"
			bin := filepath.Join(root, sub)
			link(t, "0.13.1", filepath.Join(filepath.Dir(root), "latest"))
			for _, name := range []string{"uv", "uvx"} {
				p := tool(t, bin+"/"+name)
				inv := l.Discover(home, data, name)
				if len(inv.Included) != 1 || !SameFile(inv.Included[0].Path, p) || inv.Included[0].Source != "mise" {
					t.Fatal(inv)
				}
			}
			tool(t, root+"/uv-aarch64-unknown-linux-gnu/uv")
			if inv := l.Discover(home, data, "uv"); inv.Reason != "inspection_failed" {
				t.Fatal(inv)
			}
		})
	}
	l, home, data := testLayout(t)
	p := tool(t, home+"/foreign/uv")
	link(t, filepath.Dir(p), home+"/.local/share/mise/installs/uv/0.13.1/uv-aarch64-apple-darwin")
	if inv := l.Discover(home, data, "uv"); inv.Reason != "inspection_failed" {
		t.Fatal(inv)
	}
}

func TestLinuxPythonSystemFallback(t *testing.T) {
	l, home, data := testLayout(t)
	l.OS = "linux"
	t.Setenv("VIRTUAL_ENV", "")
	t.Setenv("PYENV_ROOT", "")
	tool(t, filepath.Join(l.System, "python3.13"))
	link(t, "python3.13", filepath.Join(l.System, "python3"))
	inv := l.Discover(home, data, "python3")
	if len(inv.Included) != 0 || len(inv.System) != 1 || inv.Active != inv.System[0] {
		t.Fatal(inv)
	}
	other := tool(t, filepath.Join(home, ".local/bin/python3"))
	if l.SystemFallback("python3", other) {
		t.Fatal("user runtime classified as OS-provided")
	}
	link(t, other, filepath.Join(l.System, "python"))
	if l.SystemFallback("python", filepath.Join(l.System, "python")) {
		t.Fatal("escaped system directory")
	}
}
