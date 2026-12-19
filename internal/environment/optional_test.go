package environment

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/adapters/bootstrap"
	"github.com/dokix2/dk/internal/coretools"
)

func TestOptionalValidation(t *testing.T) {
	f := newFixture(t)
	s := &Snapshot{Root: f.dir, Binding: Binding{Machine: "alpha"}}
	for _, bad := range []string{
		`all={package="brew:demo"}`, `123={package="brew:demo"}`, `cmd={package="brew:git"}`,
		`cmd={package="brew:demo",check_commands=["../path"]}`, `cmd={package="other:git"}`,
		`app={package="brew-cask:bad",app="../Test.app"}`, `app={package="brew-cask:bad",app="Test.app",check_commands=["bad/command"]}`,
		`app={package="brew-cask:foo/tap/demo",app="Test.app"}`, `app={package="brew-cask:bad",app="Test.app",exec="not allowed"}`,
		`app={package="brew-cask:bad",app="Test.app",bundle_id="@bad"}`,
		`app={package="brew-cask:bad",app="Test.app",installer="pkg"}`,
		`app={package="brew-cask:bad",app="Test.app",bundle_id="org.example",installer="script"}`,
		`app={package="brew:bad",installer="pkg"}`,
		`app={package="brew-cask:codex",app="Test.app"}`,
		`app={package="brew:desk",cli_packages={helper="brew-cask:desk-cli"}}`,
		`app={package="brew-cask:desk",app="Desk.app",cli_packages={}}`,
		`app={package="brew-cask:desk",app="Desk.app",cli_packages={helper="brew:desk-cli"}}`,
		`app={package="brew-cask:desk",app="Desk.app",cli_packages={helper="brew-cask:other/tap/desk-cli"}}`,
		`app={package="brew-cask:desk",app="Desk.app",cli_packages={"../helper"="brew-cask:desk-cli"}}`,
		`app={package="brew-cask:desk",app="Desk.app",cli_packages={helper="brew-cask:desk"}}`,
		`app={package="brew-cask:desk",app="Desk.app",cli_packages={helper="brew-cask:desk-cli",second="brew-cask:desk-cli"}}`,
		`app={package="brew-cask:desk",app="Desk.app",cli_packages={git="brew-cask:desk-cli"}}`,
		`app={package="brew-cask:desk",app="Desk.app",cli_packages={codex="brew-cask:desk-cli"}}`,
		`app={package="brew-cask:desk",app="Desk.app",check_commands=["helper"],cli_packages={helper="brew-cask:desk-cli"}}`,
		`app={package="brew-cask:desk",app="Desk.app",cli_packages={helper="brew-cask:desk-cli"}}
other={package="brew-cask:other",app="Other.app",cli_packages={helper="brew-cask:other-cli"}}`,
		`app={package="brew-cask:desk",app="Desk.app",cli_packages={helper="brew-cask:desk-cli"}}
other={package="brew-cask:other",app="Other.app",check_commands=["helper"]}`,
		"one={package='brew:demo'}\ntwo={package='brew:demo'}",
		"one={package='brew-cask:some',app='Demo.app'}\ntwo={package='brew-cask:other',app='demo.app'}",
	} {
		f.file("dk.toml", "schema=1\n[native]\ncodex='latest'\n[optional]\n"+bad+"\n")
		if _, err := Load(s); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	f.file("dk.toml", "schema=1\n[optional]\neditor={package='brew:editor'}\n")
	f.file("mise.toml", "[bootstrap.packages]\n'brew:editor'='latest'\n")
	if _, err := Load(s); err == nil {
		t.Fatal("optional package also required")
	}
	f.file("mise.toml", "[tools]\neditor='2'\n")
	if _, err := Load(s); err == nil {
		t.Fatal("tool shadowed")
	}
}

func TestOptionalDoesNotBootstrapBeforeSelection(t *testing.T) {
	f, c, p := coreFixture(t, "darwin")
	src := filepath.Join(p.Home, "file.toml")
	write(t, src, "schema=1\n", 0600)
	q := Request{Action: "setup", With: "all", Yes: true}
	if _, err := c.setup(t.Context(), p, q, SetupOptions{Source: Source{From: src}}); err == nil || len(f.calls) > 0 {
		t.Fatal(err, f.calls)
	}
}

type mockApps struct {
	id, installed, issue, digest string
	pkg                          string
	queries, installs            int
	fail                         bool
}

func (a *mockApps) Existing(_ context.Context, name, bundle string) (string, string) {
	if name != "Example.app" || bundle != a.id {
		return "", "invalid_app_bundle"
	}
	return a.installed, a.issue
}
func (a *mockApps) Resolve(context.Context, string, string) (bootstrap.AppRelease, error) {
	a.queries++
	return bootstrap.AppRelease{Version: "1.1", SHA256: a.digest, PackageFile: a.pkg}, nil
}
func (a *mockApps) ResolveCommand(context.Context, string, string) (bootstrap.AppRelease, error) {
	return bootstrap.AppRelease{}, errors.New("unexpected command cask")
}
func (a *mockApps) InstallApp(context.Context, string, string) error {
	a.installs++
	if a.fail {
		return errors.New("failed")
	}
	a.installed = "/Applications/Example.app"
	return nil
}

func TestOptionalAppVerificationAndRetry(t *testing.T) {
	f := newFixture(t)
	coretools.Native.OS = "darwin"
	f.file("dk.toml", `schema = 1
[optional]
example = {package="brew-cask:example",app="Example.app",bundle_id="org.example.test",check_commands=["test-helper"]}
[features.demo]
mode="manage"
version="1.2.3"
`)
	f.file("mise.toml", "[tools]\nnode='20'\n")
	f.save()
	f.bind()
	b, err := ReadBinding(f.p)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := OpenSnapshot(t.Context(), f.p, b, "")
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	cfg, err := Load(snap)
	if err != nil {
		t.Fatal(err)
	}
	cfg, opts, err := cfg.packagesFor("example", true)
	if err != nil {
		t.Fatal(err)
	}
	provider := &mockApps{id: "org.example.test", digest: "alpha"}
	l := local{paths: f.p, snap: snap, apps: provider, options: opts, onlyPackages: true, cfg: cfg, work: t.TempDir()}
	plan := func() Report {
		t.Helper()
		r, e := l.plan(t.Context())
		if e != nil || len(r.Items) != 1 || !r.Only || r.Items[0].ID != "package:brew-cask:example" {
			t.Fatal(e, r)
		}
		return r
	}
	apply := func(r Report) Item {
		t.Helper()
		result, e := l.apply(t.Context(), r)
		if e != nil {
			t.Fatal(e)
		}
		return result.Items[0]
	}
	if r := plan(); r.State != "changes" || provider.queries != 0 {
		t.Fatal("offline status queried Homebrew")
	}
	l.resolveCasks = true
	provider.pkg = "Unexpected.pkg"
	if it := apply(plan()); it.Reason != "app_installer_changed" || provider.installs != 0 {
		t.Fatal("switched to an unapproved installer", it)
	}
	provider.pkg = ""
	r := plan()
	provider.digest = "beta"
	if it := apply(r); it.Reason != "stale_plan" || provider.installs != 0 {
		t.Fatal(it)
	}
	provider.issue = "multiple_app_copies"
	if it := apply(plan()); it.State != "blocked" || provider.installs != 0 {
		t.Fatal(it)
	}
	provider.issue = ""
	provider.fail = true
	if it := apply(plan()); it.State != "failed" || provider.installs != 1 {
		t.Fatal(it)
	}
	provider.fail = false
	if it := apply(plan()); it.Reason != "app_setup_pending" || provider.installs != 2 {
		t.Fatal(it)
	}
	if it := apply(plan()); it.Reason != "app_setup_pending" || provider.installs != 2 {
		t.Fatal("reinstalled instead of waiting for companion", it)
	}
	cmd := filepath.Join(f.p.Home, ".local/bin/test-helper")
	write(t, cmd, "#!/bin/sh\ntouch \"$HOME/ran-helper\"\n", 0700)
	provider.digest = "newer"
	queries := provider.queries
	if it := apply(plan()); it.State != "ready" || it.Action != "noop" || len(it.AppCommands) != 1 || it.AppCommands[0].Path != cmd || provider.queries != queries || provider.installs != 2 {
		t.Fatal(it)
	}
	for _, path := range []string{selectionPath(f.p), filepath.Join(f.p.Home, "ran-helper")} {
		if _, err = os.Stat(path); !os.IsNotExist(err) {
			t.Fatal(path)
		}
	}
}

func TestOptionalInstallerCannotMaskBaseProblems(t *testing.T) {
	r := newReport("setup")
	r.State = "partial"
	r.Optional = []PackageOption{{Package: "brew-cask:sample", Selected: true, App: "Sample.app", Installer: "pkg"}}
	r.Items = []Item{{ID: "environment:source", State: "pending"}, {ID: "package:brew-cask:sample", State: "blocked"}}
	if r.HasApplicableChanges() {
		t.Fatal("a binding alone cannot apply a blocked selection")
	}
	r.Items = append(r.Items, Item{ID: "tool:demo", State: "pending"})
	if !r.HasApplicableChanges() {
		t.Fatal("unavailable optional app blocked unrelated changes")
	}
	r.Items = append(r.Items, Item{ID: "tool:other", State: "blocked"})
	if r.HasApplicableChanges() {
		t.Fatal("allowed a partial base plan")
	}
	r.Items[3] = Item{ID: "tool:other", State: "pending", Conflict: &Conflict{}}
	if r.HasApplicableChanges() {
		t.Fatal("overrode a conflict")
	}
}

func TestOptionalPackageOnlyPreservesToolRecord(t *testing.T) {
	f := runtimeEnvironment(t, "bun", "1.3.1")
	if r := f.do(Request{Action: "setup", Yes: true}); r.State != "ok" {
		t.Fatal(r)
	}
	before, err := os.ReadFile(selectionPath(f.p))
	if err != nil {
		t.Fatal(err)
	}
	f.file("dk.toml", "schema=1\n[optional]\nsample={package='brew:fixture-tool'}\n")
	f.save()
	write(t, filepath.Join(f.bin, "mise"), `#!/bin/sh
case "$1" in
--version) echo 2026.12.9 ;;
bootstrap) echo '{"resources":[{"id":{"kind":"package","name":"brew:fixture-tool"},"action":"noop"}]}' ;;
*) exit 19 ;;
esac`, 0700)
	q := Request{Action: "setup", Only: true, With: "all", Yes: true}
	if r := f.do(q); r.State != "ok" || len(r.Items) != 2 {
		t.Fatal(r)
	}
	after, err := os.ReadFile(selectionPath(f.p))
	if err != nil || string(after) != string(before) || !strings.Contains(string(after), "bun") {
		t.Fatal(err, string(after))
	}
}

func TestRemoteOptionScope(t *testing.T) {
	q := Request{Action: "plan", With: "editor", Only: true}
	r := Report{Only: true, Optional: []PackageOption{{Name: "editor", Package: "brew:editor", Selected: true}}, Items: []Item{{ID: "package:brew:editor"}}}
	if !q.matchesOptions(r) {
		t.Fatal("rejected matching report")
	}
	r.Items = append(r.Items, Item{ID: "file:~/.unrelated"})
	if q.matchesOptions(r) {
		t.Fatal("accepted unsolicited file")
	}
	r.Items = r.Items[:1]
	r.Only = false
	if q.matchesOptions(r) {
		t.Fatal("accepted full setup")
	}
	r.Only = true
	r.Optional[0].Selected = false
	if q.matchesOptions(r) {
		t.Fatal("selection was dropped")
	}
}

func TestCompanionOwnershipAndPlanScope(t *testing.T) {
	f := newFixture(t)
	s := &Snapshot{Root: f.dir, Binding: Binding{Machine: "alpha"}}
	const catalog = `schema=1
[optional]
suite={package="brew-cask:desk",app="Desk.app",cli_packages={npm="brew-cask:desk-cli"}}
`
	f.file("dk.toml", catalog)
	for _, mise := range []string{"[tools]\nnode='22'\n", "[bootstrap.packages]\n'brew:npm'='latest'\n", "[bootstrap.packages]\n'brew-cask:desk-cli'='latest'\n"} {
		f.file("mise.toml", mise)
		if _, err := Load(s); err == nil {
			t.Fatal("duplicate command or package", mise)
		}
	}
	f.file("mise.toml", "")
	c, err := Load(s)
	if err != nil {
		t.Fatal(err)
	}
	base, _, err := c.packagesFor("", false)
	if err != nil || len(base.apps) != 0 || len(base.Mise.Bootstrap.Packages) != 0 {
		t.Fatal("unselected packages included", err)
	}
	full, opts, err := c.packagesFor("suite", true)
	if err != nil || len(full.apps) != 2 || len(opts) != 1 || full.apps["brew-cask:desk-cli"].Command != "npm" {
		t.Fatal(full.apps, opts, err)
	}
	app, cli := Item{ID: "package:brew-cask:desk", State: "pending"}, Item{ID: "package:brew-cask:desk-cli", State: "blocked"}
	for _, q := range []Request{{Only: true, With: "suite"}, {Select: []string{"app:suite"}}} {
		r := Report{Scope: "local", State: "partial", Only: q.Only, Selected: q.Select, Optional: opts, Items: []Item{cli, app}}
		if !q.matchesOptions(r) || !r.HasApplicableChanges() {
			t.Fatal("valid companion omitted", r)
		}
		for _, bad := range [][]Item{{app}, {cli}, {app, cli, cli}, {app, cli, {ID: "package:brew-cask:extra"}}} {
			r.Items = bad
			if q.matchesOptions(r) {
				t.Fatal("accepted incomplete or broader approval", bad)
			}
		}
		r.Items = []Item{cli, app}
		r.Items[0].Conflict = &Conflict{Owner: "external"}
		if r.HasApplicableChanges() {
			t.Fatal("accepted conflicting installation")
		}
	}
}
