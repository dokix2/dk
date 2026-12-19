package coretools

import (
	"os"
	"path/filepath"
	"testing"
)

func tool(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 9\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func link(t *testing.T, from, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(to), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(from, to); err != nil {
		t.Fatal(err)
	}
}

func testLayout(t *testing.T) (Layout, string, string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l := Layout{OS: "darwin", Brew: home + "/brew", AlternateBrew: home + "/other", System: home + "/system"}
	t.Setenv("PATH", l.Brew+"/bin:"+l.System)
	t.Setenv("MISE_DATA_DIR", "")
	t.Setenv("NVM_DIR", "")
	return l, home, home + "/.local/share/dk"
}

func TestAlternateSystemDirectory(t *testing.T) {
	l, home, _ := testLayout(t)
	l.OS = "linux"
	l.AlternateSystem = home + "/compat"
	p := tool(t, l.AlternateSystem+"/git")
	if got := l.Paths(home, "git"); len(got) != 1 || got[0] != p || l.origin(home, "git", p) != "system" {
		t.Fatal(got)
	}
	// A merged system directory must count the same file only once.
	link(t, p, l.System+"/git")
	if got := l.Paths(home, "git"); len(got) != 1 || !SameFile(got[0], p) {
		t.Fatal(got)
	}
}

func TestGlobalPaths(t *testing.T) {
	mac := For("darwin", "arm64")
	for _, name := range []string{"git", "gh", "brew", "mise"} {
		if mac.Expected("/h", name) != "/opt/homebrew/bin/"+name || For("darwin", "amd64").Expected("/h", name) != "/usr/local/bin/"+name {
			t.Fatal(name)
		}
	}
	linux := For("linux", "amd64")
	if linux.AlternateSystem != "/bin" || linux.Expected("/h", "git") != "/usr/bin/git" || linux.Expected("/h", "mise") != "/h/.local/bin/mise" {
		t.Fatal(linux)
	}
	for _, v := range []string{"0.1", "v1.2.3", "../3.1.0", "1.2.3-alpha", "1.2.3\n", "01.2.3"} {
		if Version(v) {
			t.Fatal(v)
		}
	}
	if !Version("2026.12.9") || Compare("2.10.0", "2.9.0") <= 0 {
		t.Fatal("version")
	}
}

func TestAppleAndHomebrewIdentity(t *testing.T) {
	l, h, d := testLayout(t)
	apple := tool(t, l.System+"/git")
	check := func(reason string, n int) {
		t.Helper()
		inv := l.Discover(h, d, "git")
		if inv.Reason != reason || len(inv.Included) != n || len(inv.System) != 1 || inv.System[0] != apple {
			t.Fatal(inv)
		}
	}
	check("", 0)
	keg := tool(t, l.Brew+"/Cellar/git/2.54.0/bin/git")
	check("unexpected_location", 1)
	bin := l.Expected(h, "git")
	link(t, keg, bin)
	check("", 1)
	link(t, bin, h+"/.local/bin/git")
	check("", 1)
	if err := os.MkdirAll(h+"/bin", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(keg, h+"/bin/git"); err != nil {
		t.Fatal(err)
	}
	check("", 1)
	t.Setenv("PATH", l.System+":"+l.Brew+"/bin")
	check("path_shadowed", 1)
	t.Setenv("PATH", "")
	check("not_on_path", 1)
	tool(t, h+"/.local/share/mise/installs/git/2.54.0/bin/git")
	check("multiple_installations", 2)
}

func TestOffPathAndForeignBinaries(t *testing.T) {
	for _, test := range []struct{ name, path string }{
		{"node", ".nvm/versions/node/v22.23.1/bin/node"},
		{"node", ".asdf/installs/node/24.1.0/bin/node"},
		{"gh", ".local/share/dk/core/installs/gh/2.3.4/gh"},
		{"git", ".local/share/dk/core/installs/git/2.54.0/.mise-bins/git"},
		{"mise", ".local/bin/mise"},
		{"git", "other/Cellar/git/2.52.0/bin/git"},
	} {
		t.Run(test.path, func(t *testing.T) {
			l, h, d := testLayout(t)
			p := tool(t, h+"/"+test.path)
			inv := l.Discover(h, d, test.name)
			if inv.Reason == "" || len(inv.Included) != 1 || inv.Included[0].Path != p {
				t.Fatal(inv)
			}
		})
	}
}

func TestHomebrewCannotAdoptArbitraryBinary(t *testing.T) {
	for _, variant := range []string{"bad-link", "foreign", "wrong-formula", "shadow", "old-keg"} {
		t.Run(variant, func(t *testing.T) {
			l, h, d := testLayout(t)
			public := l.Expected(h, "gh")
			switch variant {
			case "bad-link":
				link(t, h+"/missing", public)
			case "foreign":
				tool(t, public)
			case "wrong-formula":
				link(t, tool(t, l.Brew+"/Cellar/other/1.0.0/bin/gh"), public)
			default:
				link(t, tool(t, l.Brew+"/Cellar/gh/2.105.0/bin/gh"), public)
				if variant == "shadow" {
					tool(t, h+"/bin/gh")
					t.Setenv("PATH", h+"/bin:"+os.Getenv("PATH"))
				} else {
					tool(t, l.Brew+"/Cellar/gh/2.88.1/bin/gh")
				}
			}
			if inv := l.Discover(h, d, "gh"); inv.Reason == "" {
				t.Fatal(inv)
			}
		})
	}
}
