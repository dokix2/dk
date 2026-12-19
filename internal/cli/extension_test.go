package cli

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/environment"
)

// Command names, artifacts and versions all come from this test's environment,
// without a registration call or a special case in the executable.
func TestExtensionLifecycle(t *testing.T) {
	home := localHome(t)
	repo := filepath.Join(home, "environment")
	run := func(args ...string) string {
		t.Helper()
		out, err := callEnv(t, args...)
		if err != nil {
			t.Fatal(args, err, out)
		}
		return out
	}
	git := func(args ...string) {
		t.Helper()
		args = append([]string{"-c", "user.name=Example", "-c", "user.email=fixture@example.invalid", "-c", "core.hooksPath=/dev/null", "-c", "commit.gpgSign=false"}, args...)
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = repo
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, b)
		}
	}
	write := func(p, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run("env", "init", "--dir", repo, "--machine", "local")
	// Two unrelated commands, one of which remains fixed across revisions.
	const primary = "example-text"
	const other = "example-files"
	publish := func(next string) {
		t.Helper()
		conf := "schema=1\n"
		for _, name := range []string{primary, other} {
			v := "1.0.0"
			if name == primary {
				v = next
			}
			dir := filepath.Join(repo, "features", name)
			body := "#!/bin/sh\nprintf '%s|%s|%s\\n' '" + name + "' '" + v + "' \"$1\"\n"
			write(filepath.Join(dir, "program"), body)
			write(filepath.Join(dir, "manifest.json"), fmt.Sprintf(`{"id":%q,"version":%q,"protocol":1,"platforms":{%q:{"source":"program","sha256":"%x"}}}`, name, v, environment.Platform, sha256.Sum256([]byte(body))))
			conf += fmt.Sprintf("[features.%s]\nmode='manage'\nversion='%s'\n", name, v)
		}
		write(filepath.Join(repo, "dk.toml"), conf)
		git("add", ".")
		git("commit", "-qm", "Test "+next)
	}
	publish("1.0.0")
	run("env", "bind", "--dir", repo, "--machine", "local")
	data := filepath.Join(home, ".local/share", primary, "data")
	write(data, "keep me")
	missing := func(name string) {
		t.Helper()
		if out, err := callEnv(t, name, "arg"); err == nil || out != "" {
			t.Fatalf("ran uninstalled command %s: %q %v", name, out, err)
		}
	}
	assertVersion := func(name, v string) {
		t.Helper()
		if got := run(name, "spaces and $symbols"); got != name+"|"+v+"|spaces and $symbols\n" {
			t.Fatal(got)
		}
	}
	// A matching executable on PATH must never act as a registered command.
	if err := os.WriteFile(filepath.Join(home, "bin", "dk-"+primary), []byte("#!/bin/sh\necho unexpected\n"), 0700); err != nil {
		t.Fatal(err)
	}
	missing(primary)
	run("setup", primary)
	missing(primary)
	var plan environment.Report
	if err := json.Unmarshal([]byte(run("plan", primary, "--json")), &plan); err != nil {
		t.Fatal(err)
	}
	run("setup", primary, "--revision", plan.Revision, "--plan-id", plan.PlanID, "--yes")
	assertVersion(primary, "1.0.0")
	missing(other)
	run("setup", other, "--yes")
	publish("2.0.0")
	run("setup", primary, "--yes")
	assertVersion(primary, "2.0.0")
	if out := run("feature", "rollback", primary); !strings.Contains(out, "Preview only") {
		t.Fatal(out)
	}
	assertVersion(primary, "2.0.0")
	run("feature", "rollback", primary, "--yes")
	assertVersion(primary, "1.0.0")
	run("feature", "remove", primary)
	assertVersion(primary, "1.0.0")
	for _, bad := range []string{"env", "provision", "../" + other, "-o", ""} {
		if _, err := callEnv(t, "feature", "remove", bad, "--yes"); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	run("feature", "remove", primary, "--yes")
	missing(primary)
	assertVersion(other, "1.0.0")
	if b, err := os.ReadFile(data); err != nil || string(b) != "keep me" {
		t.Fatal("modified extension data")
	}
	run("setup", primary, "--yes")
	assertVersion(primary, "2.0.0")
}
