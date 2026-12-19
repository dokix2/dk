package cli

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/marketplace"
)

type sandbox struct {
	t    *testing.T
	home string
}

func newSandbox(t *testing.T) sandbox { return sandbox{t, localHome(t)} }
func (s sandbox) run(args ...string) string {
	s.t.Helper()
	out, err := callEnv(s.t, args...)
	if err != nil {
		s.t.Fatal(args, out, err)
	}
	return out
}
func (s sandbox) reject(reason string, args ...string) {
	s.t.Helper()
	out, err := callEnv(s.t, args...)
	if err == nil || !strings.Contains(err.Error()+out, reason) {
		s.t.Fatal(args, out, err, "want", reason)
	}
}
func (s sandbox) write(path, data string) {
	s.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		s.t.Fatal(err)
	}
}
func (s sandbox) read(path string) string {
	s.t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		s.t.Fatal(err)
	}
	return string(b)
}
func (s sandbox) absent(path string) {
	s.t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		s.t.Fatal("unexpected file", path, err)
	}
}
func (s sandbox) git(dir string, args ...string) string {
	s.t.Helper()
	cmd := exec.CommandContext(s.t.Context(), "git", append([]string{"-c", "user.name=Tests", "-c", "user.email=tests@example.invalid", "-c", "commit.gpgSign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + s.home, "PATH=/usr/bin:/bin", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		s.t.Fatal("git", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}
func (s sandbox) preview(args ...string) string {
	s.t.Helper()
	out := s.run(append(args, "--json")...)
	var r struct {
		Plan string `json:"plan_id"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || len(r.Plan) != 64 {
		s.t.Fatal(out, err)
	}
	return r.Plan
}
func (s sandbox) json(value any) string {
	s.t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		s.t.Fatal(err)
	}
	return string(data)
}
func program(id, version string) string {
	return "#!/bin/sh\nprintf '%s|%s\\n' '" + id + "@" + version + "' \"$1\"\n"
}
func sample(id, v, src string) marketplace.Plugin {
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(program(id, v))))
	return marketplace.Plugin{Schema: 1, Description: "Document search tool", Keywords: []string{"Notes", "reference"},
		Manifest: features.Manifest{ID: id, Version: v, Protocol: 1, Platforms: map[string]features.Artifact{
			environment.Platform: {SHA256: sum, Source: src},
		}}}
}
func (s sandbox) index(dir string, plugins ...marketplace.Plugin) string {
	s.t.Helper()
	file := filepath.Join(dir, "marketplace.json")
	s.write(file, s.json(marketplace.Index{Schema: 1, Name: "Demo Tools", Plugins: plugins}))
	return file
}

func TestMarketSearchSelectionAndOrigin(t *testing.T) {
	s := newSandbox(t)
	a, b := filepath.Join(s.home, "a"), filepath.Join(s.home, "b")
	p := sample("greet", "1.0.0", "bin/run")
	other := sample("side", "2.0.0", "unused")
	other.Description, other.Keywords = "Example", nil
	s.index(b, p)
	index := s.index(a, other, p)
	id := s.preview("marketplace", "add", "team", a)
	s.absent(filepath.Join(s.home, ".config", "dk"))
	s.run("catalog", "add", "team", a, "--yes", "--plan-id", id)
	s.run("marketplace", "add", "personal", b, "--yes")
	s.reject("another source", "marketplace", "add", "team", b, "--yes")
	s.reject("not installed", "plugin", "update", "team/greet", "--yes")
	s.reject("personal/greet or team/greet", "plugin", "install", "greet", "--yes")
	s.reject("invalid marketplace alias", "marketplace", "add", "../escape", a, "--yes")
	s.reject("expected [MARKETPLACE/]PLUGIN", "plugin", "install", "team/../greet", "--yes")
	s.reject("requires --yes", "marketplace", "remove", "personal", "--plan-id", id)
	s.reject("plan changed", "marketplace", "remove", "personal", "--plan-id", id, "--yes")
	s.write(index, "invalid")
	// A broken upstream must not invalidate the last good index or make
	// registering the same address fetch again.
	if !strings.Contains(s.run("marketplace", "add", "team", a, "--yes"), "noop") {
		t.Fatal("not idempotent")
	}
	s.reject("invalid", "marketplace", "update", "team", "--yes")
	var hits struct {
		Plugins []environment.Match `json:"plugins"`
	}
	out := s.run("plugin", "search", "NOtES", "document", "--json")
	if json.Unmarshal([]byte(out), &hits) != nil || len(hits.Plugins) != 2 || hits.Plugins[0].Name != "personal/greet" || hits.Plugins[1].Name != "team/greet" {
		t.Fatal(out)
	}
	if got := s.run("search", "--marketplace", "team", "reference"); !strings.Contains(got, "team/greet") || strings.Contains(got, "personal") {
		t.Fatal(got)
	}
	if got := s.run("marketplace", "search", "--json", "none"); !strings.Contains(got, `"plugins":[]`) {
		t.Fatal(got)
	}
	if got := s.run("plugin", "info", "team/greet", "--json"); !strings.Contains(got, "sha256") {
		t.Fatal(got)
	}
	plan := s.preview("plugin", "install", "team/greet")
	s.reject("unknown command", "greet")
	s.write(filepath.Join(a, p.Platforms[environment.Platform].Source), program(p.ID, p.Version))
	s.run("plugin", "install", "team/greet", "--plan-id", plan, "--yes")
	s.reject("unknown command", "side")
	s.reject("plan changed", "plugin", "install", "team/greet", "--plan-id", plan, "--yes")
	s.reject("plugin_source_conflict", "plugin", "install", "personal/greet", "--yes")
	s.reject("portable", "plugin", "pin", "team/greet", "--yes")
	if got := s.run("greet", "a b $hello"); got != "greet@1.0.0|a b $hello\n" {
		t.Fatal(got)
	}
	if got := s.run("plugin", "install", "team/greet", "--yes"); !strings.Contains(got, "noop") {
		t.Fatal(got)
	}
	if got := s.run("plugin", "list"); !strings.Contains(got, "team/greet") || strings.Contains(got, "side") {
		t.Fatal(got)
	}
	s.run("marketplace", "remove", "team", "--yes")
	s.run("marketplace", "add", "team", b, "--yes")
	s.reject("plugin_source_conflict", "plugin", "install", "team/greet", "--yes")
	if got := s.run("greet"); !strings.Contains(got, "1.0.0") {
		t.Fatal(got)
	}
	s.run("plugin", "remove", "greet", "--yes")
	s.reject("unknown command", "greet")
}

func TestMarketVersionRefreshFailureAndRollback(t *testing.T) {
	s := newSandbox(t)
	dir := filepath.Join(s.home, "index")
	publish := func(v string) marketplace.Plugin {
		plugin := sample("greet", v, "greet-"+v)
		s.index(dir, plugin)
		s.write(filepath.Join(dir, "greet-"+v), program("greet", v))
		return plugin
	}
	old := publish("1.9.0")
	s.run("marketplace", "add", "sandbox", dir, "--yes")
	s.run("plugin", "install", "greet", "--yes")
	old.Description = "Edited metadata"
	s.index(dir, old)
	s.run("marketplace", "update", "sandbox", "--yes")
	s.index(dir, sample("greet", "1.9.0", "different"))
	s.reject("without a version increase", "marketplace", "update", "sandbox", "--yes")
	publish("1.8.0")
	s.reject("downgrade", "marketplace", "update", "sandbox", "--yes")
	publish("1.10.0-rc.1")
	id := s.preview("marketplace", "update", "sandbox")
	publish("1.10.0")
	s.reject("plan changed", "marketplace", "update", "sandbox", "--yes", "--plan-id", id)
	s.run("marketplace", "update", "sandbox", "--yes")
	if out := s.run("plugin", "outdated"); !strings.Contains(out, "1.9.0 → 1.10.0") {
		t.Fatal(out)
	}
	plan := s.preview("plugin", "update", "sandbox/greet")
	s.write(filepath.Join(dir, "greet-1.10.0"), "tampered")
	s.reject("checksum_failed", "plugin", "update", "greet", "--yes", "--plan-id", plan)
	if out := s.run("greet"); !strings.Contains(out, "1.9.0") {
		t.Fatal(out)
	}
	publish("1.10.0")
	s.run("plugin", "update", "greet", "--yes")
	if out := s.run("greet"); !strings.Contains(out, "1.10.0") {
		t.Fatal(out)
	}
	s.run("plugin", "rollback", "greet", "--yes")
	if out := s.run("greet"); !strings.Contains(out, "1.9.0") {
		t.Fatal(out)
	}
	s.run("plugin", "update", "greet", "--yes")
	if out := s.run("plugin", "outdated", "--json"); !strings.Contains(out, `"plugins":[]`) {
		t.Fatal(out)
	}
	s.run("marketplace", "remove", "sandbox", "--yes")
	if out := s.run("plugin", "outdated"); !strings.Contains(out, "not_in_index") {
		t.Fatal(out)
	}
}

func (s sandbox) mockGitHub() {
	s.t.Helper()
	s.write(filepath.Join(s.home, "bin/gh"), `#!/bin/sh
set -eu
[ "$GH_HOST" = "github.com" ] && [ "$GH_PROMPT_DISABLED" = 1 ] || exit 90
[ -z "${GH_DEBUG-}" ] && [ -z "${GH_FORCE_TTY-}" ] || exit 91
printf '%s\n' "$1" >> "$HOME/requests"
case "$1" in
  api)
    [ "$*" = "api --hostname github.com --method GET -H Accept: application/vnd.github.raw+json repos/example/demo/contents/marketplace.json" ] || exit 92
    if [ -f "$HOME/fail" ]; then echo private-sentinel >&2; exit 4; fi
    cat "$HOME/remote/marketplace.json" ;;
  release)
    [ "$2" = download ] && [ "$4" = --repo ] && [ "$5" = "github.com/example/demo" ] || exit 93
    [ "$6" = --pattern ] && [ "$7" = dk-greet ] && [ "$8" = --output ] && [ "$9" = - ] || exit 94
    cat "$HOME/$3" ;;
  *) exit 95 ;;
esac
`)
}

func (s sandbox) publishRelease(v string) {
	s.write(filepath.Join(s.home, "greet-v"+v), program("greet", v))
	s.index(filepath.Join(s.home, "remote"), sample("greet", v, "github-release:example/demo/greet-v"+v+"/dk-greet"))
}

func TestPrivateCatalogAndPortablePin(t *testing.T) {
	author := newSandbox(t)
	t.Setenv("GH_DEBUG", "sentinel")
	t.Setenv("GH_HOST", "elsewhere.invalid")
	t.Setenv("GH_FORCE_TTY", "1")
	author.mockGitHub()
	author.publishRelease("1.0.0")
	author.run("marketplace", "add", "company", "github:Example/Demo", "--yes")
	author.run("plugin", "search", "document")
	author.run("plugin", "info", "greet")
	author.preview("plugin", "install", "greet")
	if got := author.read(filepath.Join(author.home, "requests")); got != "api\n" {
		t.Fatal(got)
	}
	author.write(filepath.Join(author.home, "fail"), "")
	out, err := callEnv(t, "marketplace", "update", "company", "--yes")
	if err == nil || strings.Contains(out+err.Error(), "private-sentinel") {
		t.Fatal("failure not sanitized", out, err)
	}
	if err = os.Remove(filepath.Join(author.home, "fail")); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(author.home, "environment")
	author.run("env", "init", "--dir", repo, "--machine", "local")
	path := filepath.Join(repo, "plugins", "greet.json")
	plan := author.preview("plugin", "pin", "company/greet", "--dir", repo)
	author.absent(path)
	author.run("plugin", "pin", "greet", "--dir", repo, "--yes", "--plan-id", plan)
	if out = author.run("plugin", "pin", "greet", "--dir", repo, "--yes"); !strings.Contains(out, "noop") {
		t.Fatal(out)
	}
	if data := author.read(path); strings.Contains(data, author.home) || !strings.Contains(data, "github-release:") {
		t.Fatal(data)
	}
	if out = author.git(repo, "diff", "--cached", "--name-only"); out != "" {
		t.Fatal("pin staged changes")
	}
	author.reject("unknown command", "greet")
	author.git(repo, "add", ".")
	author.git(repo, "commit", "-qm", "Pin a release")
	target := newSandbox(t)
	target.mockGitHub()
	target.publishRelease("1.0.0")
	target.publishRelease("1.1.0")
	target.preview("setup", "--from", repo)
	target.absent(filepath.Join(target.home, "requests"))
	target.run("setup", "--from", repo, "--yes")
	if got := target.read(filepath.Join(target.home, "requests")); got != "release\n" {
		t.Fatal("setup fetched the current catalog", got)
	}
	target.run("setup", "--yes")
	if got := target.read(filepath.Join(target.home, "requests")); got != "release\n" {
		t.Fatal("no-op downloaded", got)
	}
	target.run("marketplace", "add", "company", "github:example/demo", "--yes")
	if got := target.run("plugin", "outdated"); !strings.Contains(got, "pinned") {
		t.Fatal(got)
	}
	target.reject("managed by the environment", "plugin", "update", "company/greet", "--yes")
	if got := target.run("greet", "ok"); got != "greet@1.0.0|ok\n" {
		t.Fatal(got)
	}
	target.run("plugin", "pin", "greet", "--yes")
	target.reject("dirty", "setup", "--yes")
	target.git(repo, "add", "plugins/greet.json")
	target.git(repo, "commit", "-qm", "Update a pin")
	if got := target.run("plugin", "outdated"); !strings.Contains(got, "setup") {
		t.Fatal(got)
	}
	target.run("setup", "--yes")
	if got := target.run("greet"); !strings.Contains(got, "1.1.0") {
		t.Fatal(got)
	}
	target.run("marketplace", "remove", "company", "--yes")
	target.run("plugin", "unpin", "greet", "--yes")
	target.absent(path)
	if got := target.run("greet"); !strings.Contains(got, "1.1.0") {
		t.Fatal(got)
	}
}

func TestMarketPinRefusesUnownedTargets(t *testing.T) {
	s := newSandbox(t)
	s.mockGitHub()
	s.publishRelease("1.0.0")
	s.run("marketplace", "add", "example", "github:example/demo", "--yes")
	repo := filepath.Join(s.home, "env")
	s.run("env", "init", "--dir", repo, "--machine", "local")
	dir := filepath.Join(repo, "plugins")
	link := func(to, path string) {
		if e := os.Symlink(to, path); e != nil {
			t.Fatal(e)
		}
	}
	outside := filepath.Join(s.home, "other")
	s.write(filepath.Join(outside, "greet.json"), "private-original")
	link(outside, dir)
	s.reject("symlink", "plugin", "pin", "greet", "--dir", repo, "--yes")
	if e := os.Remove(dir); e != nil {
		t.Fatal(e)
	}
	s.write(filepath.Join(dir, "greet.json"), "unrelated")
	s.reject("invalid plugin pin", "plugin", "pin", "greet", "--dir", repo, "--yes")
	s.reject("invalid plugin pin", "plugin", "unpin", "greet", "--dir", repo, "--yes")
	if s.read(filepath.Join(outside, "greet.json")) != "private-original" || s.read(filepath.Join(dir, "greet.json")) != "unrelated" {
		t.Fatal("modified other files")
	}
}

func TestMarketBuildAndGitSource(t *testing.T) {
	s := newSandbox(t)
	repo := filepath.Join(s.home, "catalog")
	s.git(s.home, "init", "--template=", "-q", repo)
	p1, p2 := filepath.Join(repo, "first.json"), filepath.Join(repo, "second.json")
	for path, id := range map[string]string{p1: "zebra", p2: "apple"} {
		s.write(path, s.json(sample(id, "1.0.0", "https://example.invalid/"+id)))
		s.run("plugin", "validate", path)
	}
	index := s.run("marketplace", "build", "--name", "My market", p1, p2)
	if index != s.run("marketplace", "build", p2, p1, "--name", "My market") {
		t.Fatal("unstable build")
	}
	s.reject("duplicate plugin", "marketplace", "build", p1, p1, "--name", "My market")
	file := filepath.Join(repo, "marketplace.json")
	s.write(file, index)
	s.run("marketplace", "validate", repo)
	s.git(repo, "add", ".")
	s.git(repo, "commit", "-qm", "Build")
	s.write(file, "untracked changes")
	s.run("marketplace", "add", "gitdemo", "git:"+repo, "--yes")
	if out := s.run("plugin", "search"); !strings.Contains(out, "gitdemo/apple") || !strings.Contains(out, "gitdemo/zebra") {
		t.Fatal(out)
	}
	s.index(repo, sample("greet", "1.0.0", "local"))
	s.git(repo, "add", ".")
	s.git(repo, "commit", "-qm", "Invalid local source")
	s.reject("portable", "marketplace", "update", "gitdemo", "--yes")
	if out := s.run("plugin", "search"); !strings.Contains(out, "gitdemo/apple") {
		t.Fatal(out)
	}
	for _, bad := range []string{"github:org/repo/extra", "ssh://host/path?query", "http://example.invalid/", "https://credential@example.invalid/repo", "git:../tmp"} {
		s.reject("", "marketplace", "add", "invalid", bad, "--yes")
	}
}

func TestMarketRefreshAllIndependent(t *testing.T) {
	s := newSandbox(t)
	a, b := filepath.Join(s.home, "a"), filepath.Join(s.home, "b")
	s.index(a, sample("apple", "1.0.0", "a"))
	old := s.index(b, sample("banana", "1.0.0", "b"))
	s.run("marketplace", "add", "a", a, "--yes")
	s.run("marketplace", "add", "b", b, "--yes")
	s.index(a, sample("apple", "2.0.0", "a"))
	s.write(old, "broken")
	read := func(args ...string) environment.RefreshReport {
		t.Helper()
		var report environment.RefreshReport
		out, err := callEnv(t, append([]string{"marketplace", "update", "--all", "--json"}, args...)...)
		if !errors.Is(err, ExitCode(2)) || json.Unmarshal([]byte(out), &report) != nil || !report.Partial || len(report.Results) != 2 || report.Results[0].Action != "update" || report.Results[1].Action != "failed" {
			t.Fatal(out, err)
		}
		return report
	}
	report := read()
	if got := s.run("search", "apple"); strings.Contains(got, "2.0.0") {
		t.Fatal("preview changed market", got)
	}
	report = read("--yes", "--plan-id", report.PlanID)
	if !report.Results[0].Applied || report.Results[1].Applied {
		t.Fatal(report)
	}
	if got := s.run("search", "apple"); !strings.Contains(got, "2.0.0") {
		t.Fatal(got)
	}
	if got := s.run("search", "banana"); !strings.Contains(got, "1.0.0") {
		t.Fatal(got)
	}
	s.index(b, sample("banana", "1.1.0", "b"))
	s.reject("plans changed", "marketplace", "update", "--all", "--plan-id", report.PlanID, "--yes")
	s.run("marketplace", "update", "--all", "--yes")
	s.reject("choose one", "marketplace", "update", "a", "--all", "--yes")
	s.reject("choose one", "marketplace", "update")
	if got := s.run("plugin", "list"); !strings.Contains(got, "No installed") {
		t.Fatal(got)
	}
}

func TestPublishedLocalExamples(t *testing.T) {
	s := newSandbox(t)
	dir, err := filepath.Abs("../../examples/marketplace")
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"marketplace", "build", "--name", "Local examples", "--local"}
	for _, name := range []string{"hello", "count"} {
		args = append(args, filepath.Join(dir, name, "plugin.json"))
	}
	if got := s.run(args...); got != s.read(filepath.Join(dir, "marketplace.json")) {
		t.Fatal("regenerate the example index from plugin.json")
	}
	s.run("marketplace", "add", "local", dir, "--yes")
	for _, name := range []string{"hello", "count"} {
		s.run("plugin", "install", "local/"+name, "--yes")
	}
	if s.run("hello", "Example") != "Hello, Example!\n" || s.run("count", "example text", "two") != "2\n" {
		t.Fatal("example command output changed")
	}
}
