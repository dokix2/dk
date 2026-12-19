package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/environment"
)

func localHome(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	for _, key := range []string{"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME"} {
		t.Setenv(key, "")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("TMPDIR", dir)
	bin := filepath.Join(dir, "bin")
	if err = os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+filepath.Join(dir, ".local/bin")+":/usr/bin:/bin")
	saved := coretools.Native
	t.Cleanup(func() { coretools.Native = saved })
	coretools.Native.Brew = dir
	coretools.Native.AlternateBrew = dir + "/other"
	if coretools.Native.OS == "linux" {
		// The host may have Git, gh and Python in both /usr/bin and /bin.
		// Give the fixture its own system directory and only the shell
		// utilities needed by test scripts. Git still runs the system binary.
		coretools.Native.System = bin
		coretools.Native.AlternateSystem = ""
		for _, util := range strings.Fields("awk basename cat chmod cp cut date dirname env find grep head id ln mkdir mktemp mv pwd readlink rm sed sh sleep sort tail tee touch tr uname wc") {
			// Some Linux distributions keep utilities in a separate /bin.
			path, err := exec.LookPath(util)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(path, filepath.Join(bin, util)); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PATH", bin+":"+filepath.Join(dir, ".local/bin"))
	}
	t.Setenv("NVM_DIR", "")
	t.Setenv("MISE_DATA_DIR", "")
	for _, name := range []string{"git", "mise", "brew", "claude", "codex", "gh", "go", "node", "python3", "uv"} {
		body := "#!/bin/sh\n[ \"$1\" = --version ] || exit 17\necho 2026.12.9\n"
		path := filepath.Join(bin, name)
		if name == "git" {
			body = "#!/bin/sh\nexec /usr/bin/git \"$@\"\n"
		}
		if coretools.IsCore(name) && name != "brew" {
			if coretools.Native.OS != "darwin" {
				if name == "mise" {
					path = filepath.Join(dir, ".local/bin/mise")
				}
			} else {
				path = filepath.Join(dir, "Cellar", name, "1.0.0", "bin", name)
			}
			if path != filepath.Join(bin, name) {
				if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err = os.Symlink(path, filepath.Join(bin, name)); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err = os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func callEnv(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out, diagnostics bytes.Buffer
	err := Run(args, &out, &diagnostics, "test")
	if err != nil {
		t.Logf("call %q: %v", args, err)
	}
	return out.String(), err
}

func TestBuiltinRoutingWithBrokenEnvironment(t *testing.T) {
	home := localHome(t)
	for _, name := range []string{"environment.json", "extras/display.json", "extensions/example.json"} {
		path := filepath.Join(home, ".config/dk", name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("broken-SENTINEL"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := callEnv(t, "version"); err != nil || out != "test\n" {
		t.Fatal(out, err)
	}
	for _, args := range [][]string{{"inspect", "--json"}, {"feature", "list", "--json"}, {"env", "help"}, {"help"}} {
		out, err := callEnv(t, args...)
		if err != nil || strings.Contains(out, "SENTINEL") {
			t.Fatal("leaked settings or routed incorrectly", out)
		}
	}
	for _, args := range [][]string{{"env", "show"}, {"setup", "--yes"}, {"status", "--all"}, {"plan"}, {"sample", "status"}, {"feature", "rollback", "notes", "--yes"}, {"env", "install-mise"}, {"provision", "--machine", "b"}, {"env", "exec", "node"}, {"env", "bind"}, {"feature", "publish"}, {"status", "unexpected", "extra"}} {
		if _, err := callEnv(t, args...); err == nil {
			t.Fatalf("unexpected success %v", args)
		}
	}
	for _, name := range []string{"environment.json", "extras/display.json", "extensions/example.json"} {
		b, err := os.ReadFile(filepath.Join(home, ".config/dk", name))
		if err != nil || string(b) != "broken-SENTINEL" {
			t.Fatal("unrelated setting changed")
		}
	}
}
func TestEnvironmentCLI(t *testing.T) {
	home := localHome(t)
	if err := os.Remove(filepath.Join(home, "bin/node")); err != nil {
		t.Fatal(err)
	}
	const mise = `#!/bin/sh
case "$1" in
--version) echo '2026.12.9 test';;
ls) printf '{"node":[{"requested_version":"2026.12.9","version":"2026.12.9","installed":true,"active":true,"install_path":"%s/managed"}]}' "$HOME";;
which) echo "$HOME/managed/bin/node";;
*) exit 17;;
esac`
	if err := os.WriteFile(filepath.Join(home, "bin/mise"), []byte(mise), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "managed/bin"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "managed/bin/node"), []byte("#!/bin/sh\n[ \"$1\" = --version ] || exit 17\necho 2026.12.9\n"), 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "env")
	init := []string{"--dir", dir, "--machine", "local"}
	run := func(args ...string) string {
		t.Helper()
		s, err := callEnv(t, args...)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	run(append([]string{"env", "init"}, init...)...)
	if _, err := callEnv(t, append([]string{"env", "init"}, init...)...); err == nil {
		t.Fatal("overwrote existing directory")
	}
	if err := os.WriteFile(filepath.Join(dir, "mise.toml"), []byte("[tools]\nnode='2026.12.9'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"-c", "user.name=Test", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgSign=false", "-c", "core.hooksPath=/dev/null", "commit", "-qm", "fixture"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(b), err)
		}
	}
	run(append([]string{"env", "bind"}, init...)...)
	run("env", "show", "--expect-machine", "local")
	if out, err := callEnv(t, "env", "show", "--expect-machine", "other"); err == nil || out != "" {
		t.Fatal("reported another machine", out, err)
	}
	for _, args := range [][]string{{"env", "show", "--json"}, {"plan", "--json"}, {"status", "--json"}, {"setup", "--json"}, {"setup", "--yes", "--json"}, {"feature", "list", "--json"}} {
		s := run(args...)
		if !json.Valid([]byte(s)) {
			t.Fatalf("non JSON %q", s)
		}
	}
	if s := run("status", "--all", "--json"); !strings.Contains(s, `"dk_version":"test"`) {
		t.Error("running version not included", s)
	}
	var preview environment.Report
	if err := json.Unmarshal([]byte(run("plan", "--all", "--json")), &preview); err != nil || preview.PlanID == "" {
		t.Fatal(err)
	}
	run("setup", "--all", "--yes", "--plan-id", preview.PlanID)
	// RPC verifies the selected tool and returns a terminal handoff. Actual
	// command execution still belongs to the terminal, including exit codes.
	client := sandbox{t, home}
	handoff := client.rpc("env.exec", params{"name": "node", "args": []string{"--unrecognized"}})
	if !strings.Contains(string(handoff), `"argv":["dk","env","exec","node","--unrecognized"]`) {
		t.Fatal(string(handoff))
	}
	if r := client.request("env.exec", params{"name": "notdeclared"}); r.Error == nil {
		t.Fatal("unverified runtime")
	}
	if s := run("env", "exec", "node", "--version"); s != "2026.12.9\n" {
		t.Fatalf("exec %q", s)
	}
	if s := run("setup"); !strings.Contains(s, "Preview only") {
		t.Error("missing preview notice")
	}
	if out, err := callEnv(t, "env", "exec", "node", "--unrecognized"); out != "" || !errors.Is(err, ExitCode(17)) {
		t.Fatalf("child exit %q %v", out, err)
	}
	if _, err := callEnv(t, "env", "exec", "notdeclared"); err == nil {
		t.Fatal("ran undeclared tool")
	}
}

func TestFleetStatusComparison(t *testing.T) {
	r := environment.Report{Action: "status", Scope: "fleet", State: "partial", Revision: "abc", Results: []environment.Report{
		{Machine: "alpha", State: "ok", DKVersion: "dev", Platform: "darwin-arm64", Items: []environment.Item{{ID: "tool:node", State: "ready", Version: "24.1.0", Desired: "24"}, {ID: "feature:notes", State: "unknown", Via: "registry", Reason: "missing_receipt"}}},
		{Machine: "beta", State: "changes", DKVersion: "dev", Platform: "linux-amd64", Items: []environment.Item{{ID: "tool:node", State: "pending", Version: "22", Desired: "24"}, {ID: "feature:sample", State: "pending", Desired: "1.2.3", Action: "install"}}},
		{Machine: "gamma", State: "partial", Reason: "offline\n\x1b[0m"},
	}}
	var out bytes.Buffer
	if err := printReport(&out, r, false); !errors.Is(err, ExitCode(2)) {
		t.Fatal(err)
	}
	s := out.String()
	for _, fragment := range []string{"alpha", "beta", "gamma", "darwin-arm64", "linux-amd64", "unknown missing_receipt", "install 1.2.3", "24.1.0", "22 → 24", "offline", "—"} {
		if !strings.Contains(s, fragment) {
			t.Fatalf("missing %s in %s", fragment, s)
		}
	}
	if strings.Count(s, "tool:node") != 1 || strings.Contains(s, "\x1b") || strings.Contains(s, "24.1.0 → 24") {
		t.Errorf("unexpected status %q", s)
	}
}

func TestEmptyEnvironmentSelections(t *testing.T) {
	localHome(t)
	for _, args := range [][]string{
		{"setup", "", "--yes"}, {"setup", "--machine=", "--yes"}, {"setup", "--revision", "", "--yes"}, {"setup", "--yes", "--plan-id="},
		{"env", "bind", "--environment", "", "--dir", "unused", "--machine", "a"},
		{"setup", "--from="},
	} {
		if _, err := callEnv(t, args...); err == nil || !strings.Contains(err.Error(), "empty") {
			t.Fatalf("accepted or late rejection: %q %v", args, err)
		}
	}
}
func TestRuntimePlanShowsDowngradeAndRemoval(t *testing.T) {
	var out bytes.Buffer
	writeHuman(&out, environment.Report{Action: "plan", State: "changes", Items: []environment.Item{{
		ID: "tool:bun", Action: "downgrade", State: "pending", Version: "1.4.5", Desired: "1.4.4", RetireVersion: "1.4.5",
	}}})
	for _, want := range []string{"downgrade", "1.4.5 → 1.4.4", "Remove after verification bun@1.4.5"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
	}
}

func TestPythonPlanWarnsOnlyWhenRetiring(t *testing.T) {
	for _, version := range []string{"", "3.13.17"} {
		var out bytes.Buffer
		writeHuman(&out, environment.Report{Action: "plan", State: "changes", Items: []environment.Item{{
			ID: "tool:python", State: "pending", Desired: "3.13.18", RetireVersion: version,
		}}})
		if strings.Contains(out.String(), "Virtual environments") != (version != "") {
			t.Fatal(out.String())
		}
	}
}
