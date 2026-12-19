package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/features"
)

func TestSetupFromSingleFile(t *testing.T) {
	s := newSandbox(t)
	s.write(filepath.Join(s.home, "mise.toml"), "unrelated = true")
	s.write(filepath.Join(s.home, "plugins/ignore.json"), "unrelated")
	source := filepath.Join(s.home, "personal.toml")
	s.write(source, "schema=1\n[mise.tools]\n")
	binding := filepath.Join(s.home, ".config/dk/environment.json")
	first := s.preview("setup", "--from", source, "--as", "laptop")
	s.absent(binding)
	s.reject("only sets up", "setup", "--from", source, "--machine", "laptop")
	s.reject("only sets up", "setup", "--from", source, "--all")
	s.reject("only sets up", "setup", "hello", "--from", source)
	s.reject("require --from", "setup", "--as", "laptop")
	s.write(source, "schema=1\n# changed\n[mise.tools]\n")
	s.reject("plan changed", "setup", "--from", source, "--as", "laptop", "--plan-id", first, "--yes")
	s.absent(binding)
	plan := s.preview("setup", "--from", source, "--as", "laptop")
	s.run("setup", "--from", source, "--as", "laptop", "--yes", "--plan-id", plan)
	if got := s.run("env", "show"); !strings.Contains(got, source) || !strings.Contains(got, "laptop") {
		t.Fatal(got)
	}
	if got := s.run("setup", "--from", source, "--yes"); strings.Contains(got, "bind") {
		t.Fatal("should be a no-op", got)
	}
	s.run("status", "--json")
	s.reject("file changed", "setup", "--revision", strings.Repeat("0", 64), "--yes")
	old := s.read(binding)
	other := filepath.Join(s.home, "other.toml")
	s.write(other, "schema=1\n[mise.bootstrap.remote.hosts.laptop]\nhost='example.invalid'\n")
	s.reject("differs", "setup", "--from", other, "--yes")
	s.reject("inventory", "setup", "--from", other, "--replace", "--yes")
	s.write(other, "schema=1\n[mise.tools]\nnode='20.1.0'\n")
	s.reject("mise_query_failed", "setup", "--from", other, "--replace", "--yes")
	if s.read(binding) != old {
		t.Fatal("failed preview switched binding")
	}
	s.write(other, "schema=1\n")
	s.run("setup", "--from", other, "--replace", "--yes")
	if got := s.run("env", "show"); !strings.Contains(got, other) {
		t.Fatal(got)
	}
}

func TestSetupFromGitCacheAndStalePlan(t *testing.T) {
	s := newSandbox(t)
	repo := filepath.Join(s.home, "env")
	s.run("env", "init", "--dir", repo, "--machine", "laptop")
	s.git(repo, "add", ".")
	s.git(repo, "commit", "-qm", "Initial")
	rev := s.git(repo, "rev-parse", "HEAD")
	s.preview("setup", "--from", filepath.Join(repo, "dk.toml"), "--as", "laptop")
	s.write(filepath.Join(repo, "dk.toml"), "not a valid file")
	s.reject("dirty", "setup", "--from", repo, "--as", "laptop", "--yes")
	s.git(repo, "restore", "dk.toml")
	bare := filepath.Join(s.home, "mirror.git")
	s.git(s.home, "clone", "--bare", repo, bare)
	plan := s.preview("setup", "--from", bare, "--as", "laptop")
	s.absent(filepath.Join(s.home, ".local/share/dk/environment/sources"))
	s.absent(filepath.Join(s.home, ".config/dk/environment.json"))
	s.write(filepath.Join(repo, "dk.toml"), "schema=1\n# change default branch\n")
	s.git(repo, "add", ".")
	s.git(repo, "commit", "-qm", "New commit")
	latest := s.git(repo, "rev-parse", "HEAD")
	s.git(bare, "fetch", repo, "HEAD:refs/heads/new")
	s.git(bare, "symbolic-ref", "HEAD", "refs/heads/new")
	s.reject("plan changed", "setup", "--from", bare, "--as", "laptop", "--plan-id", plan, "--yes")
	s.run("setup", "--from", bare, "--as", "laptop", "--revision", rev, "--plan-id", plan, "--yes")
	if got := s.run("status"); !strings.Contains(got, rev) {
		t.Fatal(got)
	}
	s.run("setup", "--from", bare, "--yes")
	if err := os.Rename(bare, bare+".offline"); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"status", "plan", "setup"} {
		if got := s.run(cmd); !strings.Contains(got, latest) || strings.Contains(got, "bind") {
			t.Fatal(cmd, got)
		}
	}
	s.reject("expected a Git directory", "setup", "--from", bare, "--yes")
	if got := s.run("env", "show"); !strings.Contains(got, latest) {
		t.Fatal(got)
	}
}

func TestEnvOutdatedScopedAndReadOnly(t *testing.T) {
	s := newSandbox(t)
	repo := filepath.Join(s.home, "env")
	s.run("env", "init", "--dir", repo, "--machine", "local")
	s.write(filepath.Join(repo, "mise.toml"), `[tools]
node = "20"
python = "3.11"
[bootstrap.remote.hosts.local]
host="example.invalid"
`)
	s.write(filepath.Join(repo, "mise.lock"), `lockfile_version = 5
[[tools.node]]
specifiers = ["20"]
version = "20.2.0"
[[tools.python]]
specifiers = ["3.11"]
version = "3.11.1"
`)
	s.git(repo, "add", ".")
	s.git(repo, "commit", "-qm", "Test tools")
	s.run("env", "bind", "--machine", "local", "--dir", repo)
	s.write(filepath.Join(s.home, "bin/mise"), `#!/bin/sh
set -eu
case "$1" in
 --version) echo 2026.12.9 ;;
 outdated)
    [ "$*" = "outdated --no-global --bump --json" ]
    [ "$MISE_AUTO_INSTALL" = false ] && [ "$MISE_OFFLINE" = false ]
    grep -q '20.2.0' mise.toml
    if grep -qE 'python|example.invalid|hosts' mise.toml; then exit 1; fi
    echo '{"node":{"name":"node","current":"20.2.0","latest":"22.0.0","source":{"path":"private-sentinel"}},"unexpected":{"name":"other","latest":"2.0.0"}}' ;;
 *) exit 9 ;;
esac
`)
	out := s.run("env", "outdated", "node", "--json")
	for _, want := range []string{`"locked":"20.2.0"`, `"latest":"22.0.0"`, `"requested":"20"`} {
		if !strings.Contains(out, want) {
			t.Fatal(out)
		}
	}
	if strings.Contains(out, "private-sentinel") || strings.Contains(out, "other") {
		t.Fatal(out)
	}
	s.reject("not declared", "env", "outdated", "ruby")
	s.reject("", "env", "outdated", "node", "--yes")
	if diff := s.git(repo, "status", "--porcelain"); diff != "" {
		t.Fatal("changed setup files", diff)
	}
	s.absent(filepath.Join(s.home, ".local/share/dk/features"))
}

func TestMarketplaceToolConflictDoesNotUpgradeTool(t *testing.T) {
	s := newSandbox(t)
	s.write(filepath.Join(s.home, "bin/node"), "#!/bin/sh\necho v22.0.0\n")
	p := sample("greet", "1.0.0", "run")
	p.Requires = []features.Requirement{{Tool: "node", Phase: "run", Version: "24"}}
	repo := filepath.Join(s.home, "catalog")
	s.index(repo, p)
	s.run("marketplace", "add", "demo", repo, "--yes")
	s.reject("dependency_version_conflict", "plugin", "install", "greet", "--yes")
	s.reject("unknown command", "greet")
	s.absent(filepath.Join(s.home, ".local/share/dk/features"))
}

func TestCachedFleetApplyRetiresOnlyOwnedArchives(t *testing.T) {
	s := newSandbox(t)
	repo := filepath.Join(s.home, "env")
	s.run("env", "init", "--dir", repo, "--machine", "local")
	s.git(repo, "add", ".")
	s.git(repo, "commit", "-qm", "Start")
	first := s.git(repo, "rev-parse", "HEAD")
	s.write(filepath.Join(repo, "dk.toml"), "schema=1\n# next\n")
	s.git(repo, "commit", "-qam", "Next")
	second := s.git(repo, "rev-parse", "HEAD")
	bare := filepath.Join(s.home, "remote.git")
	s.git(s.home, "clone", "--bare", repo, bare)
	s.run("setup", "--from", bare, "--revision", first, "--yes")
	dir := filepath.Join(s.home, ".local/share/dk/environment/sources")
	single := func() string {
		t.Helper()
		files, err := filepath.Glob(filepath.Join(dir, "*.zip"))
		if err != nil || len(files) != 1 {
			t.Fatal(files, err)
		}
		return files[0]
	}
	old := single()
	other := filepath.Join(dir, "notes")
	s.write(other, "local notes")
	if got := s.run("status", "--local", "--expect-machine", "local", "--revision", second); !strings.Contains(got, second) {
		t.Fatal(got)
	}
	if single() != old || !strings.Contains(s.run("status"), first) {
		t.Fatal("read-only remote check switched commits")
	}
	id := s.preview("plan", "--local", "--expect-machine", "local", "--revision", second)
	s.run("setup", "--local", "--expect-machine", "local", "--revision", second, "--yes", "--plan-id", id)
	current := single()
	if current == old || !strings.Contains(s.run("status"), second) {
		t.Fatal("old revision was not replaced")
	}
	if s.read(other) != "local notes" {
		t.Fatal("unrelated file changed")
	}
	s.write(current, "manually changed")
	s.reject("checksum", "status")
	s.run("setup", "--from", repo, "--replace", "--yes")
	if s.read(current) != "manually changed" {
		t.Fatal("discarded modified cache")
	}
	if got := s.git(repo, "status", "--porcelain"); got != "" {
		t.Fatal(got)
	}
}

func TestGitIndexCannotReadSymlink(t *testing.T) {
	s := newSandbox(t)
	repo := filepath.Join(s.home, "unsafe")
	s.git(s.home, "init", "--template=", "-q", repo)
	s.write(filepath.Join(repo, "real.json"), `{"schema":1,"name":"Catalog","plugins":[]}`)
	if e := os.Symlink("real.json", filepath.Join(repo, "marketplace.json")); e != nil {
		t.Fatal(e)
	}
	s.git(repo, "add", ".")
	s.git(repo, "commit", "-qm", "Link")
	s.reject("cannot read", "marketplace", "add", "links", "git:"+repo, "--yes")
	s.absent(filepath.Join(s.home, ".config/dk/marketplaces/links.json"))
}

func TestResourcesReleasedAfterFailure(t *testing.T) {
	s := newSandbox(t)
	s.run("env", "init", "--dir", filepath.Join(s.home, "worktree"), "--machine", "local")
	s.reject("commit", "setup", "--from", filepath.Join(s.home, "worktree"))
	s.write(filepath.Join(s.home, "bad.toml"), "invalid file")
	s.reject("invalid", "setup", "--from", filepath.Join(s.home, "bad.toml"), "--yes")
	s.absent(filepath.Join(s.home, ".config/dk/environment.json"))
	for _, prefix := range []string{"dk-file-", "dk-env-", "dk-mise-", "dk-origin-"} {
		if files, err := filepath.Glob(filepath.Join(s.home, prefix+"*")); err != nil || len(files) != 0 {
			t.Fatal(files, err)
		}
	}
}

func TestSetupRefusesUnsafeBindingBeforeSavingCache(t *testing.T) {
	s := newSandbox(t)
	repo := filepath.Join(s.home, "env")
	s.run("env", "init", "--dir", repo, "--machine", "local")
	s.git(repo, "add", ".")
	s.git(repo, "commit", "-qm", "Initial")
	bare := filepath.Join(s.home, "remote.git")
	s.git(s.home, "clone", "--bare", repo, bare)
	config := filepath.Join(s.home, ".config/dk")
	if err := os.MkdirAll(config, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(config, 0755); err != nil {
		t.Fatal(err)
	}
	s.reject("shared dk directory", "setup", "--from", bare, "--yes")
	s.absent(filepath.Join(config, "environment.json"))
	s.absent(filepath.Join(s.home, ".local/share/dk/environment/sources"))
	if info, err := os.Stat(config); err != nil || info.Mode().Perm() != 0755 {
		t.Fatal("changed directory mode", err)
	}
}
