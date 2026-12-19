package environment

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/adapters/native"
)

const nativeSettings = "schema=1\n[native]\nclaude='latest'\ncodex='latest'\nagy='latest'\n"

type fakeNative struct {
	t        *testing.T
	installs map[string]int
	fail     string
	after    func(string)
	reject   string
}

func (f *fakeNative) Stage(_ context.Context, name, home string) error {
	f.installs[name]++
	// A vendor may write to many areas of HOME. None may escape staging.
	write(f.t, filepath.Join(home, ".zshrc"), "installer wrote this", 0600)
	write(f.t, filepath.Join(home, ".codex/auth.json"), "temporary", 0600)
	write(f.t, filepath.Join(home, ".claude/settings.json"), "temporary", 0600)
	if f.fail == name {
		return native.ErrChecksum
	}
	stageFake(f.t, home, name, "1.2.3")
	if f.after != nil {
		f.after(name)
	}
	return nil
}
func (f *fakeNative) Verify(_ context.Context, name, path string) error {
	if f.reject != "" && strings.HasPrefix(path, f.reject) {
		return errors.New("test signature failure")
	}
	return nil
}

func stageFake(t *testing.T, home, name, v string) {
	t.Helper()
	link := func(dst, target string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.Symlink(target, dst); err != nil {
			t.Fatal(err)
		}
	}
	binary := func(path string) {
		t.Helper()
		write(t, path, "#!/bin/sh\n[ \"$1\" = --version ] && [ \"$AGY_CLI_DISABLE_AUTO_UPDATE\" = true ] || exit 3\necho "+v+"\n", 0700)
	}
	switch name {
	case "agy":
		binary(nativeBin(home, name))
	case "claude":
		path := filepath.Join(home, ".local/share/claude/versions", v)
		binary(path)
		link(nativeBin(home, name), path)
	case "codex":
		store := filepath.Join(home, ".codex/packages/standalone")
		release := filepath.Join(store, "releases", v+"-aarch64-apple-darwin")
		current := filepath.Join(store, "current")
		link(current, release)
		write(t, filepath.Join(store, "selection-history"), "temporary inode", 0600)
		write(t, filepath.Join(store, "auto-update-version"), v, 0600)
		for _, cmd := range []string{name, native.Companion(name)} {
			if cmd != "" {
				binary(filepath.Join(release, "bin", cmd))
				link(nativeBin(home, cmd), filepath.Join(current, "bin", cmd))
			}
		}
	}
}

func nativeFixture(t *testing.T) (*fixture, *local, *fakeNative) {
	t.Helper()
	f := newFixture(t)
	for _, name := range []string{"CODEX_HOME", "CODEX_INSTALL_DIR", "NPM_CONFIG_PREFIX", "npm_config_prefix", "PNPM_HOME"} {
		t.Setenv(name, "")
	}
	f.file("dk.toml", nativeSettings)
	f.file("mise.toml", "[tools]\n")
	f.save()
	f.bind()
	b, err := ReadBinding(f.p)
	if err != nil {
		t.Fatal(err)
	}
	s, err := OpenSnapshot(t.Context(), f.p, b, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	cfg, err := Load(s)
	if err != nil {
		t.Fatal(err)
	}
	provider := &fakeNative{t: t, installs: map[string]int{}}
	l := &local{paths: f.p, snap: s, cfg: cfg, work: t.TempDir(), natives: provider}
	return f, l, provider
}

func nativeRun(t *testing.T, l *local, apply bool) Report {
	t.Helper()
	report, err := l.plan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if apply {
		report, err = l.apply(t.Context(), report)
		if err != nil {
			t.Fatal(err)
		}
	}
	return report
}

func TestNativeSelfUpdateAndRepair(t *testing.T) {
	f, l, provider := nativeFixture(t)
	paths := []string{".zshrc", ".claude/settings.json", ".codex/auth.json", ".codex/config.toml", ".codex/packages/app-server-daemon/keep", ".gemini/config/config.json"}
	for _, rel := range paths {
		write(t, filepath.Join(f.p.Home, rel), "preserve", 0600)
	}
	preview := f.do(Request{Action: "setup"})
	for name := range l.cfg.Native {
		it := find(t, preview, "tool:"+name)
		if it.Action != "install" || it.State != "pending" || it.Desired != "latest" || it.Via != "native" || it.Path != nativeBin(f.p.Home, name) {
			t.Fatal(it)
		}
		if _, err := os.Lstat(it.Path); !os.IsNotExist(err) {
			t.Fatal("preview wrote to disk")
		}
	}
	if r := nativeRun(t, l, true); r.State != "ok" {
		t.Fatal(r)
	}
	sel, err := readSelection(f.p)
	if err != nil {
		t.Fatal(err)
	}
	for name := range l.cfg.Native {
		got := sel.Tools[name]
		if got.Backend != "native" || got.Version != "latest" || got.Path != nativeBin(f.p.Home, name) {
			t.Fatal(got)
		}
		stageFake(t, f.p.Home, name, "1.4.3")
	}
	r := nativeRun(t, l, true)
	for name := range l.cfg.Native {
		it := find(t, r, "tool:"+name)
		if it.Version != "1.4.3" || it.Action != "noop" || provider.installs[name] != 1 {
			t.Fatal(it, provider.installs)
		}
	}
	if it := find(t, r, selectionID); it.Action != "noop" {
		t.Fatal(it)
	}
	for _, name := range []string{"claude", "codex", native.Companion("codex")} {
		if name != "" {
			if err := os.Remove(nativeBin(f.p.Home, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	r = nativeRun(t, l, true)
	for _, name := range []string{"claude", "codex"} {
		it := find(t, r, "tool:"+name)
		if it.Action != "link" || it.Version != "1.4.3" || it.State != "ready" || provider.installs[name] != 1 {
			t.Fatal(it)
		}
	}
	for _, rel := range paths {
		data, err := os.ReadFile(filepath.Join(f.p.Home, rel))
		if err != nil || string(data) != "preserve" {
			t.Fatalf("changed %s", rel)
		}
	}
	if it := find(t, nativeRun(t, l, false), "tool:codex"); it.Action != "noop" {
		t.Fatal(it)
	}
}

func TestNativePartialRetry(t *testing.T) {
	f, l, provider := nativeFixture(t)
	provider.fail = "claude"
	r := nativeRun(t, l, true)
	if r.State != "partial" || find(t, r, "tool:claude").Reason != "native_installer_changed" {
		t.Fatal(r)
	}
	if _, e := os.Stat(selectionPath(f.p)); !os.IsNotExist(e) {
		t.Fatal("failed version was selected")
	}
	provider.fail = ""
	if r = nativeRun(t, l, true); r.State != "ok" || provider.installs["claude"] != 2 || provider.installs["agy"] != 1 || provider.installs["codex"] != 1 {
		t.Fatal(r, provider.installs)
	}
	if st, _ := filepath.Glob(filepath.Join(f.p.Home, ".dk-native-*")); len(st) > 0 {
		t.Fatal(st)
	}
}

func TestNativeCompetingManagerAndChangedPlan(t *testing.T) {
	f, l, provider := nativeFixture(t)
	plan := f.do(Request{Action: "plan"})
	for _, bin := range []string{".bun/bin", ".nvm/versions/node/v22.1.0/bin", ".local/share/mise/installs/node/22.1.0/bin", ".npm-global/bin"} {
		target := filepath.Join(f.p.Home, bin, "codex")
		write(t, target, "#!/bin/sh\nexit 90\n", 0700)
		r := nativeRun(t, l, true)
		it := find(t, r, "tool:codex")
		if it.Conflict == nil || it.Reason != "different_manager" || len(provider.installs) > 0 {
			t.Fatal(it)
		}
		if _, err := Execute(t.Context(), f.p, Request{Action: "setup", Yes: true, PlanID: plan.PlanID}); err == nil {
			t.Fatal("accepted stale plan")
		}
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
	}
	provider.after = func(name string) {
		if name == "agy" {
			write(t, nativeBin(f.p.Home, "agy"), "preserve", 0600)
		}
	}
	r := nativeRun(t, l, true)
	data, _ := os.ReadFile(nativeBin(f.p.Home, "agy"))
	if find(t, r, "tool:agy").State != "blocked" || string(data) != "preserve" {
		t.Fatal(r)
	}
}

func TestNativeFailedPublicationRestoresAbsence(t *testing.T) {
	f, l, provider := nativeFixture(t)
	for _, name := range []string{"agy", "codex", "claude"} {
		l.cfg.Native = map[string]string{name: "latest"}
		provider.reject = filepath.Join(f.p.Home, ".local") + "/"
		if name == "codex" {
			provider.reject = filepath.Join(f.p.Home, ".codex") + "/"
		}
		r := nativeRun(t, l, true)
		if it := find(t, r, "tool:"+name); it.Reason != "native_verification_failed" {
			t.Fatal(it)
		}
		if _, err := native.Locate(f.p.Home, name); !errors.Is(err, native.ErrAbsent) {
			t.Fatal(name, err)
		}
	}
}

// This opt-in smoke test exercises the real downloads and native binaries
// only in a disposable test home. CI never downloads a CLI by default.
func TestNativeOfficialInstallers(t *testing.T) {
	if os.Getenv("DK_TEST_NATIVE") != "1" {
		t.Skip("enable explicit vendor integration test")
	}
	f, _, _ := nativeFixture(t)
	for i, req := range []Request{{Action: "setup", Yes: true}, {Action: "setup", Yes: true}, {Action: "status"}} {
		r := f.do(req)
		if r.State != "ok" {
			t.Fatal(r)
		}
		if req.Action == "status" {
			// Native commands never need a language runtime to execute.
			if err := os.Remove(filepath.Join(f.bin, "mise")); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range []string{"claude", "codex", "agy"} {
			it := find(t, r, "tool:"+name)
			if it.Version == "" || i == 0 && it.Action != "install" || i > 0 && it.Action != "noop" {
				t.Fatal(it)
			}
			t.Log(name, it.Action, it.Version)
			var out bytes.Buffer
			code, err := RunTool(t.Context(), f.p, name, []string{"--version"}, nil, &out, &out)
			if err != nil || code != 0 || !strings.Contains(out.String(), it.Version) {
				t.Fatal(name, code, err, out.String())
			}
		}
	}
}

func TestNativeSettingsAndOwners(t *testing.T) {
	root := t.TempDir()
	s := &Snapshot{Binding: Binding{Machine: "alpha"}, Root: root}
	load := func(dk, mise string) (Settings, error) {
		write(t, filepath.Join(root, "dk.toml"), dk, 0600)
		write(t, filepath.Join(root, "mise.toml"), mise, 0600)
		return Load(s)
	}
	for _, dc := range []string{"claude='1.2.3'", "codex='stable'", "arbitrary='latest'", "agy={url='https://example.com/'}"} {
		if _, err := load("schema=1\n[native]\n"+dc, ""); err == nil {
			t.Fatal("accepted", dc)
		}
	}
	for _, m := range []string{
		"[tools]\ncodex='latest'",
		"[tools]\n'github:anthropics/claude-code'='latest'",
		"[bootstrap.packages]\n'brew-cask:claude-code@latest'='latest'",
		"[bootstrap.packages]\n'brew-cask:antigravity-cli'='latest'",
		"[bootstrap.packages]\n'brew-cask:codex'='latest'",
		"[bootstrap.files.'~/.local/bin/agy']\ncontent='fake'",
		"[dotfiles.'~/.codex/packages/standalone/current']\ncontent='fake'",
		"[dotfiles.'~/.local/share/claude/versions/v1']\ncontent='fake'",
	} {
		if _, err := load(nativeSettings, m); err == nil {
			t.Fatal("accepted duplicate", m)
		}
	}
	write(t, filepath.Join(root, "profiles/alpha.toml"), "[native]\nagy='ignore'\n", 0600)
	s.Environment = "dev"
	got, err := load(nativeSettings+"[environments.dev.native]\ncodex='ignore'\n", "[bootstrap.packages]\n'brew-cask:claude'='latest'\n'brew-cask:chatgpt'='latest'\n'brew-cask:antigravity'='latest'\n")
	if err != nil || len(got.Native) != 1 || got.Native["claude"] != "latest" {
		t.Fatal(got, err)
	}
}

func TestNativeNoForeignPaths(t *testing.T) {
	for _, tc := range []struct{ name, target, reason string }{
		{"agy", ".local/bin/agy", "unrecognized_native_install"},
		{"codex", ".codex/packages", "unsafe_global_directory"},
		{"claude", ".local/share/claude/versions", "unsafe_global_directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, l, provider := nativeFixture(t)
			path := filepath.Join(f.p.Home, tc.target)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			other := t.TempDir()
			if err := os.Symlink(other, path); err != nil {
				t.Fatal(err)
			}
			r := nativeRun(t, l, true)
			if it := find(t, r, "tool:"+tc.name); it.Reason != tc.reason || len(provider.installs) > 0 {
				t.Fatal(it)
			}
			if files, err := os.ReadDir(other); err != nil || len(files) > 0 {
				t.Fatal("foreign path touched")
			}
		})
	}
}

func TestNativeProfileAndFeatureScope(t *testing.T) {
	f, l, provider := nativeFixture(t)
	f.manifest("notes", "1.0.0", "#!/bin/sh\nexit 0\n", "[{\"tool\":\"claude\",\"phase\":\"run\",\"version\":\"latest\"}]")
	f.file("dk.toml", nativeSettings+"[features.notes]\nmode='manage'\nversion='1.0.0'\n")
	f.save()
	b, err := ReadBinding(f.p)
	if err != nil {
		t.Fatal(err)
	}
	s, err := OpenSnapshot(t.Context(), f.p, b, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	l.snap = s
	l.cfg, err = Load(s)
	if err != nil {
		t.Fatal(err)
	}
	l.feature = "notes"
	if r := nativeRun(t, l, true); r.State != "ok" || len(provider.installs) != 1 || provider.installs["claude"] != 1 {
		t.Fatal(r, provider.installs)
	}
	stageFake(t, f.p.Home, "claude", "2.0.0")
	if r := nativeRun(t, l, true); r.State != "ok" || find(t, r, "feature:notes").Action != "noop" {
		t.Fatal(r)
	}
	if _, err := OutdatedTools(t.Context(), f.p, "claude"); err == nil || !strings.Contains(err.Error(), "native CLI") {
		t.Fatal(err)
	}
}

func TestNativeCoexistsWithLockedRuntimeSwitch(t *testing.T) {
	f, _ := switchFixture(t)
	for _, k := range []string{"CODEX_HOME", "CODEX_INSTALL_DIR", "NPM_CONFIG_PREFIX", "npm_config_prefix", "PNPM_HOME"} {
		t.Setenv(k, "")
	}
	f.file("dk.toml", nativeSettings)
	f.save()
	b, err := ReadBinding(f.p)
	if err != nil {
		t.Fatal(err)
	}
	s, err := OpenSnapshot(t.Context(), f.p, b, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg, err := Load(s)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeNative{t: t, installs: map[string]int{}, fail: "codex"}
	l := &local{paths: f.p, snap: s, cfg: cfg, work: t.TempDir(), natives: p}
	// Keep the working Node/Bun selection if an independent download fails.
	if r := nativeRun(t, l, true); r.State != "partial" || find(t, r, "tool:codex").Reason != "native_installer_changed" {
		t.Fatal(r)
	}
	checkRuntimes(f, "1.4.4", "22.23.1")
	p.fail = ""
	if r := nativeRun(t, l, true); r.State != "ok" {
		t.Fatal(r)
	}
	checkRuntimes(f, "1.4.5", "22.24.0")
	before := runtimeLog(f)
	stageFake(t, f.p.Home, "codex", "2.0.0")
	r := nativeRun(t, l, true)
	if r.State != "ok" || find(t, r, "tool:codex").Action != "noop" || find(t, r, selectionID).Action != "noop" || runtimeLog(f) != before || p.installs["codex"] != 2 {
		t.Fatal(r, p.installs)
	}
	checkRuntimes(f, "1.4.5", "22.24.0")
}
