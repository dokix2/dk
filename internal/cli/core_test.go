package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/features"
)

func fakeFormulae(t *testing.T, s sandbox) {
	t.Helper()
	s.write(filepath.Join(s.home, "bin/brew"), `#!/bin/sh
case "$*" in
 --version) echo "Homebrew 7.0.21";;
 "info --json=v2 --formula gh") echo '{"formulae":[{"name":"gh","tap":"homebrew/core","versions":{"stable":"2.106.0"}}]}';;
 "info --json=v2 --formula git") echo '{"formulae":[{"name":"git","tap":"homebrew/core","versions":{"stable":"2.60.0"}}]}';;
 *) exit 18;;
esac
`)
}
func fixtureGHUpdate() (version, message string) {
	if runtime.GOOS == "linux" {
		// Linux delegates Git and gh upgrades to the distribution.
		return "2.105.0", "No changes planned."
	}
	return "2.106.0", "Preview only"
}

func TestCorePreviewDoesNotPromptOrWrite(t *testing.T) {
	s := newSandbox(t)
	fakeFormulae(t, s)
	s.write(filepath.Join(s.home, "bin/gh"), "#!/bin/sh\necho 'gh version 2.105.0'\n")
	if got := s.run("core", "status", "gh"); !strings.Contains(got, "2.105.0") || strings.Contains(got, "Latest") {
		t.Fatal(got)
	}
	target, message := fixtureGHUpdate()
	if runtime.GOOS == "linux" {
		s.reject("system_package_required", "core", "update", "gh", "--version", "2.106.0", "--json")
	}
	if got := s.run("core", "update", "gh", "--version", target); !strings.Contains(got, message) || !strings.Contains(got, target) {
		t.Fatal(got)
	}
	a := s.preview("core", "update", "gh", "--version", target)
	b := s.preview("core", "update", "--version", target, "gh")
	if a != b {
		t.Fatal("unstable plan", a, b)
	}
	s.absent(filepath.Join(s.home, ".local/share/dk/core"))
	s.absent(filepath.Join(s.home, ".local/state/dk"))
	s.reject("changed", "core", "update", "gh", "--version", "2.107.0", "--yes", "--plan-id", a)
	s.absent(filepath.Join(s.home, ".local/share/dk/core"))
	if features.ValidCommand("core") {
		t.Fatal("plugin can shadow the core command")
	}
}

func TestCoreFlagsAndPolicyValidation(t *testing.T) {
	s := newSandbox(t)
	fakeFormulae(t, s)
	for _, args := range [][]string{
		{"core", "status", "--yes"}, {"core", "outdated", "--yes"}, {"core", "update", "--version", "2.5.0"}, {"core", "reset", "brew"},
		{"core", "reset"}, {"core", "update", "brew", "--version", "7.0.0"}, {"core", "update", "git", "--version", "../../x"},
		{"core", "update", "git", "--plan-id", "bad"}, {"core", "update", "--all"}, {"core", "update", "node"},
		{"core", "status", "git", "gh"}, {"core", "update", "mise", "--version", "2020.1.1"},
	} {
		s.reject("", args...)
	}
	file := filepath.Join(s.home, "example.toml")
	for _, decl := range []string{`brew="7.0.0"`, `gh="2.1"`, `git="v1.2.3"`, `mise="2020.1.1"`, `dk="1.0.0"`} {
		s.write(file, "schema=1\n[core.versions]\n"+decl+"\n")
		s.reject("core", "setup", "--from", file)
	}
	s.absent(filepath.Join(s.home, ".config/dk/environment.json"))
}

func TestCoreVersionQueryUsesGlobalManager(t *testing.T) {
	s := newSandbox(t)
	fakeFormulae(t, s)
	s.write(filepath.Join(s.home, "bin/gh"), "#!/bin/sh\necho 'gh version 2.105.0'\n")
	s.write(filepath.Join(s.home, "bin/mise"), "#!/bin/sh\nexit 17\n")
	for _, tool := range []string{"git", "gh"} {
		data := s.run("core", "outdated", tool, "--json")
		var r environment.CoreReport
		if err := json.Unmarshal([]byte(data), &r); err != nil || len(r.Items) != 1 {
			t.Fatal(data, err)
		}
		item := r.Items[0]
		if runtime.GOOS == "linux" {
			if item.Source != "system" || item.Reason != "system_package_manager" || item.Action != "skip" || item.Latest != "" {
				t.Fatal(item)
			}
		} else if item.Latest == "" || item.Latest != item.Target {
			t.Fatal(item)
		}
	}
	if _, err := os.Stat(filepath.Join(s.home, ".local/share/dk/core")); !os.IsNotExist(err) {
		t.Fatal("touched core storage")
	}
}
