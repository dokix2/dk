package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/environment"
)

const optionalCatalog = `schema = 1
[optional]
editor = { package = "brew:dk-test-editor" }
browser = { package = "brew:dk-test-browser" }
1password = { package = "brew:dk-test-password" }
`

// Log both reads and writes. A skipped entry must not even reach mise plan.
// The test binary refuses to apply if the projected unit contains two packages.
func packageSandbox(t *testing.T) (sandbox, string) {
	t.Helper()
	s := newSandbox(t)
	s.write(filepath.Join(s.home, "bin/mise"), `#!/bin/sh
set -eu
if [ "$1" = "--version" ]; then echo 2026.12.9; exit 0; fi
[ "$1" = bootstrap ]
key=$(grep -Eo 'brew:dk-test-[a-z]+' mise.toml)
[ "$(printf '%s\n' "$key" | wc -l)" -eq 1 ]
echo "$2 $key" >> "$HOME/queries"
case "$2" in
plan)
    action=create
    if [ -e "$HOME/$key" ]; then action=noop; fi
    printf '{"resources":[{"id":{"kind":"package","name":"%s"},"action":"%s"}]}\n' "$key" "$action" ;;
--only)
    [ "$3" = packages ]
    echo "$key" >> "$HOME/applies"
    if [ -f "$HOME/fail-$key" ]; then exit 3; fi
    touch "$HOME/$key" ;;
*) exit 19 ;;
esac`)
	src := filepath.Join(s.home, "personal.toml")
	s.write(src, optionalCatalog+`[mise.bootstrap.packages]
"brew:dk-test-base" = "latest"
`)
	return s, src
}

func TestOptionalBaseWithOnlyAndRetry(t *testing.T) {
	s, source := packageSandbox(t)
	queries := filepath.Join(s.home, "queries")
	applies := filepath.Join(s.home, "applies")
	s.reject("bound environment", "setup", "--only", "editor", "--yes")
	s.reject("unknown optional", "setup", "--from", source, "--with", "typo", "--yes")
	s.absent(filepath.Join(s.home, ".config/dk/environment.json"))
	s.absent(queries)
	base := s.preview("setup", "--from", source)
	s.reject("plan changed", "setup", "--from", source, "--with", "editor", "--plan-id", base, "--yes")
	s.absent(applies)
	s.write(queries, "")
	got := s.run("setup", "--from", source, "--plan-id", base, "--yes")
	if !strings.Contains(got, "Optional packages skipped") || s.read(applies) != "brew:dk-test-base\n" {
		t.Fatal(got, s.read(applies))
	}
	for _, line := range strings.Split(strings.TrimSpace(s.read(queries)), "\n") {
		if !strings.HasSuffix(line, "brew:dk-test-base") {
			t.Fatal("queried skipped package", line)
		}
	}
	var r environment.Report
	if err := json.Unmarshal([]byte(s.run("plan", "--with", "browser,editor", "--json")), &r); err != nil ||
		len(r.Optional) != 3 || r.Only || r.Optional[0].Selected || !r.Optional[1].Selected || !r.Optional[2].Selected {
		t.Fatal(r, err)
	}
	s.reject("plan changed", "setup", "--with", "all", "--yes", "--plan-id", r.PlanID)
	s.reject("plan changed", "setup", "--only", "editor,browser", "--yes", "--plan-id", r.PlanID)
	s.run("setup", "--with", "editor,browser", "--yes", "--plan-id", r.PlanID)
	if s.read(applies) != "brew:dk-test-base\nbrew:dk-test-browser\nbrew:dk-test-editor\n" {
		t.Fatal(s.read(applies))
	}
	s.write(queries, "")
	s.write(applies, "")
	fail := filepath.Join(s.home, "fail-brew:dk-test-password")
	s.write(fail, "")
	s.reject("mise_apply_failed", "setup", "--only", "all", "--yes")
	if err := os.Remove(fail); err != nil {
		t.Fatal(err)
	}
	s.run("setup", "--only", "all", "--yes")
	s.run("setup", "--only", "all", "--yes")
	if strings.Contains(s.read(queries), "base") || s.read(applies) != "brew:dk-test-password\nbrew:dk-test-password\n" {
		t.Fatal("retry or only violated", s.read(queries), s.read(applies))
	}
	s.write(queries, "")
	s.run("setup", "--yes")
	if strings.Contains(s.read(queries), "password") {
		t.Fatal("selection persisted implicitly")
	}
}

func TestPickSetup(t *testing.T) {
	s, source := packageSandbox(t)
	run := func(input string, args ...string) string {
		t.Helper()
		var out, diag bytes.Buffer
		err := environmentCommand(t.Context(), append([]string{"setup", "--pick", "--from", source}, args...), strings.NewReader(input), &out, &diag, "test")
		if err != nil {
			t.Fatal(err, diag.String(), out.String())
		}
		return out.String()
	}
	for _, in := range []string{"", "\n", "0\n", "4\n", "browser,2\n", "editor,all\n", "editor,\n"} {
		if out := run(in, "--yes"); !strings.Contains(out, "Canceled") {
			t.Fatal(in, out)
		}
	}
	s.absent(filepath.Join(s.home, ".config/dk/environment.json"))
	s.absent(filepath.Join(s.home, "queries"))
	if out := run("0\n3, 1password\n"); !strings.Contains(out, "--with 1password,editor --yes") || !strings.Contains(out, "listed package") {
		t.Fatal(out)
	}
	s.absent(filepath.Join(s.home, "applies"))
	run("2\n", "--yes")
	if got := s.read(filepath.Join(s.home, "applies")); got != "brew:dk-test-base\nbrew:dk-test-browser\n" {
		t.Fatal(got)
	}
	run("all\n", "--yes")
	if got := s.read(filepath.Join(s.home, "applies")); strings.Count(got, "\n") != 4 {
		t.Fatal(got)
	}
}

func TestOptionalSetupRejectsAmbiguousFlags(t *testing.T) {
	s, source := packageSandbox(t)
	for _, args := range [][]string{
		{"--with", "all", "--only", "editor"}, {"--with", "editor", "--with", "all"},
		{"--with", ""}, {"--only", ""}, {"--only", "base,"}, {"--with", "editor,editor"},
		{"--with", "all,editor"}, {"--with", "editor", "--core"}, {"--only", "browser", "--github"},
		{"--pick", "--json"}, {"--pick", "--only", "all"}, {"--pick", "--all"}, {"--pick", "--machine", "local"},
		{"notes", "--with", "editor"}, {"--from", source, "--with", "brew:arbitrary"},
	} {
		if out, err := callEnv(t, append(append([]string{"setup"}, args...), "--yes")...); err == nil {
			t.Fatal("accepted", args, out)
		}
	}
	s.absent(filepath.Join(s.home, "applies"))
	s.absent(filepath.Join(s.home, ".config/dk/environment.json"))
}

func TestSetupMenuKeysAndLayout(t *testing.T) {
	options := []environment.PackageOption{
		{Name: "editor", App: "Editor.app", Package: "brew-cask:sample-editor"},
		{Name: "music", App: "Music.app", Package: "brew-cask:sample-music"},
		{Name: "shell", Package: "brew:sample-shell"},
	}
	s := newMenu(environment.PackageMenu{Machine: "laptop", Options: options, Tools: 3, AppStates: map[string]string{"editor": "ready", "music": "pending"}})
	if got := s.frame(90, 24, false, false); !strings.Contains(got, "> [ ]  Editor") || !strings.Contains(got, "Installed") || !strings.Contains(got, "Not installed") || !strings.Contains(got, "Enter Review") {
		t.Fatal(got)
	}
	s.handle('b')
	if s.handle('\r') {
		t.Fatal("empty selection confirmed")
	}
	s.handle('j')
	s.handle(' ')
	if c := s.selection(); !c.Only || c.With != "music" || !s.handle('\r') {
		t.Fatal(c)
	}
	s.handle('a')
	if c := s.selection(); c.With != "editor,music,shell" || !c.Only {
		t.Fatal(c)
	}
	s.handle('a')
	s.handle('b')
	s.handle('k')
	if c := s.selection(); c.Only || c.With != "" || !s.handle('\n') {
		t.Fatal(c)
	}
	s.handle('k')
	s.handle('k')
	if got := s.frame(38, 9, false, true); !strings.Contains(got, "> [ ]  shell") || !strings.Contains(got, "Enter Apply") {
		t.Fatal(got)
	}
	options[1].CLIPackages = map[string]string{"deskctl": "brew-cask:desk-cli"}
	s = newMenu(environment.PackageMenu{Options: options, AppStates: map[string]string{"music": "partial"}})
	if got := s.frame(90, 24, false, false); !strings.Contains(got, "Music + deskctl") || !strings.Contains(got, "Partial install") {
		t.Fatal(got)
	}
	options[1].Installer = "pkg"
	s.menu.AppStates["music"] = "pending"
	if got := s.frame(80, 24, false, false); !strings.Contains(got, ".pkg · admin") {
		t.Fatal(got)
	}
}

// Simulate brew using a temporary Homebrew prefix and fake bundles under
// HOME. Never launch a real installer, app, permission dialog or login.
func TestOptionalPackageInstallerContinuesAndRetries(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("uses macOS plutil")
	}
	s := newSandbox(t)
	source := filepath.Join(s.home, "apps.toml")
	s.write(source, `schema=1
[optional]
first = {package="brew-cask:a-pkg", app="DKTest-a-pkg.app", bundle_id="org.example.a-pkg", installer="pkg"}
second = {package="brew-cask:b-pkg", app="DKTest-b-pkg.app", bundle_id="org.example.b-pkg", installer="pkg"}
ordinary = {package="brew-cask:z-app", app="DKTest-z-app.app", bundle_id="org.example.z-app"}
other = {package="brew-cask:y-app", app="DKTest-y-app.app", bundle_id="org.example.y-app"}
`)
	s.write(filepath.Join(s.home, "bin/brew"), `#!/bin/sh
set -eu
case "$1" in
--version) echo 2026.12.9 ;;
info)
    test "$2 $3" = "--json=v2 --cask"
    token=$4
    test ! -f "$HOME/missing-$token"
    echo "$token" >> "$HOME/queries"
    artifact="{\"pkg\":[\"$token.pkg\"]}"
    case "$token" in
    *-app) artifact="{\"app\":[\"DKTest-$token.app\"]}" ;;
    esac
    if [ -f "$HOME/changed-$token" ]; then artifact='{"pkg":["Other.pkg"]}'; fi
    printf '{"casks":[{"token":"%s","tap":"homebrew/cask","installed":null,"version":"2.0","sha256":"%064d","artifacts":[%s]}]}\n' "$token" 1 "$artifact" ;;
install)
    test "$#" = 3 && test "$2" = "--cask"
    token=$3
    echo "$token" >> "$HOME/installs"
    test ! -f "$HOME/deny-$token"
    if [ -f "$HOME/skip-$token" ]; then exit 0; fi
    base="$HOME/Applications/DKTest-$token.app/Contents"
    mkdir -p "$base/MacOS"
    printf '<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>org.example.%s</string><key>CFBundleExecutable</key><string>sample</string></dict></plist>' "$token" > "$base/Info.plist"
    printf '#!/bin/sh\ntouch "$HOME/launched"\n' > "$base/MacOS/sample"
    chmod 700 "$base/MacOS/sample" ;;
*) exit 19 ;;
esac
`)
	installs := filepath.Join(s.home, "installs")
	missing := filepath.Join(s.home, "missing-a-pkg")
	s.write(missing, "")
	// Do not bind an unusable selection. When an independent app is
	// selected too, review and apply just the valid work on first setup.
	s.reject("app_cask_unavailable", "setup", "--from", source, "--only", "first", "--yes")
	s.absent(filepath.Join(s.home, ".config/dk/environment.json"))
	out, err := callEnv(t, "setup", "--from", source, "--only", "ordinary,first", "--json")
	var preview environment.Report
	if err != ExitCode(2) || json.Unmarshal([]byte(out), &preview) != nil || !preview.HasApplicableChanges() {
		t.Fatal("could not review working app", out, err)
	}
	s.absent(installs)
	s.reject("app_cask_unavailable", "setup", "--from", source, "--only", "ordinary,first", "--yes", "--plan-id", preview.PlanID)
	if got := s.read(installs); got != "z-app\n" {
		t.Fatal("an unavailable app blocked an independent install", got)
	}
	if err := os.Remove(missing); err != nil {
		t.Fatal(err)
	}
	s.write(filepath.Join(s.home, "queries"), "")
	deny := filepath.Join(s.home, "deny-a-pkg")
	s.write(deny, "")
	s.run("setup", "--yes")
	if got := s.read(filepath.Join(s.home, "queries")); got != "" {
		t.Fatal("base setup queried optional apps", got)
	}
	if out := s.run("plan", "--only", "all"); !strings.Contains(out, "administrator password") {
		t.Fatal(out)
	}
	plan := s.preview("plan", "--only", "all")
	changed := filepath.Join(s.home, "changed-a-pkg")
	s.write(changed, "")
	s.reject("plan changed", "setup", "--only", "all", "--yes", "--plan-id", plan)
	if err := os.Remove(changed); err != nil {
		t.Fatal(err)
	}
	if got := s.read(installs); got != "z-app\n" {
		t.Fatal("preview installed an app", got)
	}
	out, err = callEnv(t, "setup", "--only", "all", "--yes", "--plan-id", plan)
	if err != ExitCode(2) || !strings.Contains(out, "app_install_failed") || !strings.Contains(out, "dk setup --only first --yes") ||
		!strings.Contains(out, "Open the installed app") || s.read(installs) != "z-app\ny-app\na-pkg\nb-pkg\n" {
		t.Fatal("denial must not interrupt other apps", err, out, s.read(installs))
	}
	if err := os.Remove(deny); err != nil {
		t.Fatal(err)
	}
	skip := filepath.Join(s.home, "skip-a-pkg")
	s.write(skip, "")
	s.reject("app_verification_failed", "setup", "--only", "first", "--yes")
	if err := os.Remove(skip); err != nil {
		t.Fatal(err)
	}
	s.run("setup", "--only", "all", "--yes")
	s.write(filepath.Join(s.home, "queries"), "")
	var r environment.Report
	if err := json.Unmarshal([]byte(s.run("setup", "--only", "all", "--yes", "--json")), &r); err != nil || r.State != "ok" || len(r.Items) != 4 {
		t.Fatal(err, r)
	}
	for _, item := range r.Items {
		if item.Action != "noop" || item.Via != "existing" {
			t.Fatal(item)
		}
	}
	if got := s.read(installs); got != "z-app\ny-app\na-pkg\nb-pkg\na-pkg\na-pkg\n" || s.read(filepath.Join(s.home, "queries")) != "" {
		t.Fatal("reinstalled or queried an existing app", got)
	}
	s.absent(filepath.Join(s.home, "launched"))
}

func TestGitCatalogSeparatedFromBase(t *testing.T) {
	s, _ := packageSandbox(t)
	dir := filepath.Join(s.home, "env")
	s.run("env", "init", "--dir", dir, "--machine", "laptop")
	s.write(filepath.Join(dir, "optional.toml"), strings.TrimPrefix(optionalCatalog, "schema = 1\n"))
	s.git(dir, "add", ".")
	s.git(dir, "commit", "-qm", "Catalog")
	s.run("env", "bind", "--dir", dir, "--machine", "laptop")
	if got := s.run("setup", "--yes"); !strings.Contains(got, "Optional packages skipped") {
		t.Fatal(got)
	}
	s.absent(filepath.Join(s.home, "queries"))
	s.run("setup", "--only", "editor", "--yes")
	if got := s.read(filepath.Join(s.home, "applies")); got != "brew:dk-test-editor\n" {
		t.Fatal(got)
	}
	s.write(filepath.Join(dir, "dk.toml"), optionalCatalog)
	s.git(dir, "add", ".")
	s.git(dir, "commit", "-qm", "Conflicting catalogs")
	s.reject("either optional.toml or dk.toml", "setup", "--with", "all", "--yes")
}

// One visible selection owns two independently approved and verified casks.
// The fake installer never contacts Homebrew, opens the GUI or runs its CLI.
func TestOptionalAppAndSeparateCLI(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("uses macOS plutil")
	}
	s := newSandbox(t)
	path := func(p string) string { return filepath.Join(s.home, p) }
	src := path("suite.toml")
	s.write(src, `schema=1
[optional]
suite = {package="brew-cask:desk", app="DKTest-Desk.app", bundle_id="org.example.desk", cli_packages={deskctl="brew-cask:desk-cli"}}
`)
	s.write(path("bin/brew"), `#!/bin/sh
set -eu
case "$1" in
--version) echo 2026.12.9 ;;
info)
    test "$2 $3" = "--json=v2 --cask"
    token=$4
    echo "$token" >> "$HOME/queries"
    digest=1
    case "$token" in
    desk) artifact='{"app":["DKTest-Desk.app"]}' ;;
    desk-cli)
        artifact="{\"binary\":[\"deskctl\"],\"target\":\"$HOME/bin/deskctl\"}"
        if [ -f "$HOME/changed" ]; then digest=2; fi ;;
    *) exit 16 ;;
    esac
    printf '{"casks":[{"token":"%s","tap":"homebrew/cask","installed":null,"version":"2.0","sha256":"%064d","artifacts":[%s]}]}\n' "$token" "$digest" "$artifact" ;;
install)
    test "$#" = 3 && test "$2" = "--cask"
    echo "$3" >> "$HOME/installs"
    case "$3" in
    desk)
        base="$HOME/Applications/DKTest-Desk.app/Contents"
        mkdir -p "$base/MacOS"
        printf '<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>org.example.desk</string><key>CFBundleExecutable</key><string>Desk</string></dict></plist>' > "$base/Info.plist"
        target="$base/MacOS/Desk" ;;
    desk-cli)
        test ! -f "$HOME/deny"
        dir="$HOME/Caskroom/desk-cli/2.0"
        mkdir -p "$dir"
        target="$dir/deskctl"
        ln -s ../Caskroom/desk-cli/2.0/deskctl "$HOME/bin/deskctl" ;;
    *) exit 17 ;;
    esac
    printf '#!/bin/sh\necho ran > "$HOME/launched"\n' > "$target"
    chmod 700 "$target" ;;
*) exit 18 ;;
esac
`)
	in := params{"from": src, "as": "demo", "with": []string{"suite"}, "only": true}
	id := s.parity("setup.plan", in, "setup", "--from", src, "--as", "demo", "--only", "suite")
	s.absent(path("installs"))
	s.write(path("changed"), "")
	s.rejectApproval("setup.apply", in, id)
	s.absent(path("installs"))
	s.write(path("deny"), "")
	out, err := callEnv(t, "setup", "--from", src, "--as", "demo", "--only", "suite", "--yes")
	if err != ExitCode(2) || !strings.Contains(out, "dk setup --only suite --yes") || s.read(path("installs")) != "desk\ndesk-cli\n" {
		t.Fatal(err, out, s.read(path("installs")))
	}
	if err := os.Remove(path("deny")); err != nil {
		t.Fatal(err)
	}
	s.write(path("queries"), "")
	s.parity("setup.choices", nil, "env", "choices")
	var menu environment.Choices
	if err := json.Unmarshal(s.rpc("setup.choices", nil), &menu); err != nil || len(menu.Machines) != 1 || len(menu.Machines[0].Items) != 1 || menu.Machines[0].Items[0].CLIPackages["deskctl"] != "brew-cask:desk-cli" {
		t.Fatal(menu, err)
	}
	rows := itemMenu(menu, []string{"demo"}).rows
	if len(rows) != 1 || rows[0].label != "DKTest-Desk + deskctl" {
		t.Fatal(rows)
	}
	retry := params{"machines": []string{"demo"}, "items": []string{"app:suite"}}
	id = s.parity("env.plan", retry, "plan", "--machines", "demo", "--select", "app:suite")
	s.approve("env.apply", retry, id)
	if got := s.read(path("installs")); got != "desk\ndesk-cli\ndesk-cli\n" || strings.Contains(s.read(path("queries")), "desk\n") {
		t.Fatal("installed or queried existing app", got)
	}
	s.write(path("queries"), "")
	s.parity("env.plan", params{"machines": []string{"demo"}, "only": true, "with": []string{"suite"}}, "plan", "--only", "suite")
	var report environment.Report
	if err := json.Unmarshal([]byte(s.run("setup", "--only", "suite", "--yes", "--json")), &report); err != nil || report.State != "ok" || len(report.Items) != 2 {
		t.Fatal(err, report)
	}
	for _, it := range report.Items {
		if it.Action != "noop" || it.State != "ready" {
			t.Fatal(it)
		}
		if it.ID == "package:brew-cask:desk-cli" && (it.Version != "2.0" || it.Path != path("bin/deskctl")) {
			t.Fatal(it)
		}
	}
	foreign := path(".local/bin/deskctl")
	s.write(foreign, "unrelated")
	s.reject("multiple_installations", "setup", "--only", "suite", "--yes")
	if s.read(foreign) != "unrelated" || s.read(path("queries")) != "" || s.read(path("installs")) != "desk\ndesk-cli\ndesk-cli\n" {
		t.Fatal("unnecessary lookup or write")
	}
	s.absent(path("launched"))
}
