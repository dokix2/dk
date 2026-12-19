package environment

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/config"
)

type fakeCore struct {
	system           string
	tools            map[string]Item
	calls, checked   []string
	fail, unverified string
	withAppleGit     bool
}

func (f *fakeCore) Method(tool string) string {
	switch tool {
	case "mise":
		if f.system == "darwin" {
			return "brew"
		}
		return "dk"
	case "brew":
		return "homebrew-install"
	}
	if f.system == "darwin" {
		return "brew"
	}
	return "apt-get"
}
func (f *fakeCore) inspect(_ context.Context, name string) Item {
	f.checked = append(f.checked, name)
	if i, ok := f.tools[name]; ok {
		return i
	}
	return Item{State: "not_found"}
}
func (f *fakeCore) Install(_ context.Context, name, method string) error {
	f.calls = append(f.calls, method+"/"+name)
	if name == f.fail {
		return errors.New("unsafe-detail")
	}
	if name != f.unverified {
		f.ready(name)
	}
	if name == "brew" && f.withAppleGit {
		f.tools["git"] = Item{State: "not_found", System: []string{"/usr/bin/git"}}
	}
	return nil
}
func (f *fakeCore) ready(name string) {
	version := "2.42.1"
	if name == "mise" {
		version = mise.Version
	}
	f.tools[name] = Item{State: "found", Version: version, Path: "/fixture/" + name}
}

func coreFixture(t *testing.T, system string) (*fakeCore, coreSetup, config.Paths) {
	t.Helper()
	f := &fakeCore{system: system, tools: map[string]Item{}}
	root := t.TempDir()
	p := config.Paths{Home: root, State: filepath.Join(root, ".state/dk"), Config: filepath.Join(root, ".config/dk"), Data: filepath.Join(root, ".data/dk")}
	return f, coreSetup{system: system, inspect: f.inspect, installer: f}, p
}

type preflightInstaller struct{ *fakeCore }

var errPrompt = errors.New("terminal input required")

func (f preflightInstaller) CheckInstall(method string) error {
	if method == "brew" {
		return errPrompt
	}
	return nil
}

func TestCompleteCorePlanCheckedBeforeFirstChange(t *testing.T) {
	f, c, p := coreFixture(t, "darwin")
	c.installer = preflightInstaller{f}
	q := Request{Action: "setup"}
	plan, err := c.setup(t.Context(), p, q, SetupOptions{Core: true})
	if err != nil || plan.State != "changes" {
		t.Fatal(err, plan)
	}
	q.Yes, q.PlanID = true, plan.PlanID
	if _, err = c.setup(t.Context(), p, q, SetupOptions{Core: true}); !errors.Is(err, errPrompt) || len(f.calls) != 0 {
		t.Fatal("an earlier install ran before preflight", err, f.calls)
	}
}

func TestCorePreviewApplyAndRepeat(t *testing.T) {
	for _, system := range []string{"darwin", "linux"} {
		t.Run(system, func(t *testing.T) {
			f, c, p := coreFixture(t, system)
			q := Request{Action: "setup", DKVersion: "dev"}
			opts := SetupOptions{}
			preview, err := c.setup(t.Context(), p, q, opts)
			if err != nil || preview.State != "changes" || preview.Scope != "core" || len(preview.PlanID) != 64 || len(f.calls) != 0 || slices.Contains(f.checked, "gh") {
				t.Fatal(preview, err, f.calls, f.checked)
			}
			if _, err := os.Stat(p.State); !os.IsNotExist(err) {
				t.Fatal("preview wrote metadata")
			}
			q.Yes, q.PlanID = true, preview.PlanID
			applied, err := c.setup(t.Context(), p, q, opts)
			want := []string{"apt-get/git", "dk/mise"}
			if system == "darwin" {
				want = []string{"homebrew-install/brew", "brew/git", "brew/mise"}
			}
			if err != nil || applied.State != "ok" || applied.PlanID != preview.PlanID || !slices.Equal(f.calls, want) {
				t.Fatal(applied, err, f.calls)
			}
			if _, err := c.setup(t.Context(), p, q, opts); err == nil || !strings.Contains(err.Error(), "plan changed") {
				t.Fatal("stale plan", err)
			}
			q.PlanID = ""
			again, err := c.setup(t.Context(), p, q, opts)
			if err != nil || again.State != "ok" || !slices.Equal(f.calls, want) {
				t.Fatal(again, err, f.calls)
			}
			for _, it := range again.Items {
				if it.Action != "noop" {
					t.Fatal(it)
				}
			}
			if _, err := os.Stat(bindingPath(p)); !os.IsNotExist(err) {
				t.Fatal("core wrote a binding")
			}
			opts.GitHub = true
			gh, err := c.setup(t.Context(), p, q, opts)
			if err != nil || find(t, gh, "core:gh").Action != "install" || len(f.calls) != len(want)+1 {
				t.Fatal(gh, err, f.calls)
			}
		})
	}
}

func TestCoreDependenciesAndRetry(t *testing.T) {
	f, c, p := coreFixture(t, "darwin")
	f.tools["git"] = Item{State: "unknown", Reason: "apple_tool_stub", Path: "/usr/bin/git"}
	f.fail = "brew"
	f.withAppleGit = true
	q := Request{Action: "setup", Yes: true}
	opts := SetupOptions{GitHub: true}
	r, err := c.setup(t.Context(), p, q, opts)
	if err != nil || r.State != "partial" || find(t, r, "core:brew").Reason != "install_failed" || find(t, r, "core:git").Reason != "dependency_unavailable" || find(t, r, "core:gh").State != "blocked" || !slices.Equal(f.calls, []string{"homebrew-install/brew"}) {
		t.Fatal(r, err, f.calls)
	}
	f.fail = ""
	f.calls = nil
	r, err = c.setup(t.Context(), p, q, opts)
	if err != nil || r.State != "ok" || find(t, r, "core:git").Action != "install" || !slices.Equal(f.calls, []string{"homebrew-install/brew", "brew/git", "brew/mise", "brew/gh"}) {
		t.Fatal(r, err, f.calls)
	}
}

func TestCorePreservesUnknownAndOldTools(t *testing.T) {
	f, c, p := coreFixture(t, "linux")
	f.tools["git"] = Item{State: "unknown", Reason: "shim", Path: "/shims/git"}
	f.tools["mise"] = Item{State: "found", Version: "2026.1.1", Path: "/bin/mise"}
	f.unverified = "gh"
	r, err := c.setup(t.Context(), p, Request{Action: "setup", Yes: true}, SetupOptions{GitHub: true})
	if err != nil || r.State != "partial" || find(t, r, "core:mise").Reason != "mise_unsupported" || find(t, r, "core:git").Reason != "shim" || find(t, r, "core:gh").Reason != "verification_failed" || !slices.Equal(f.calls, []string{"apt-get/gh"}) {
		t.Fatal(r, err, f.calls)
	}
}

func TestCoreNoFallbackForRemoteOrInvalidRequests(t *testing.T) {
	f, c, p := coreFixture(t, "darwin")
	for _, q := range []Request{
		{Action: "setup", Yes: true, Machine: "other"}, {Action: "setup", Yes: true, All: true},
		{Action: "setup", Yes: true, Feature: "test"}, {Action: "setup", Yes: true, Revision: strings.Repeat("a", 40)},
	} {
		for _, opts := range []SetupOptions{{}, {GitHub: true}, {Core: true}} {
			if _, err := c.setup(t.Context(), p, q, opts); err == nil {
				t.Fatal(q, opts)
			}
		}
	}
	r, err := c.setup(t.Context(), p, Request{Action: "setup", Local: true, Expect: "alpha", Yes: true}, SetupOptions{})
	if err != nil || r.Reason != "not_bound" {
		t.Fatal(r, err)
	}
	if len(f.checked) > 0 || len(f.calls) > 0 {
		t.Fatal("reached local provisioning", f.checked, f.calls)
	}
}

func TestCoreApprovalScopedToSource(t *testing.T) {
	f, c, p := coreFixture(t, "linux")
	q := Request{Action: "setup"}
	o := SetupOptions{Source: Source{From: "github:example/private"}}
	first, err := c.setup(t.Context(), p, q, o)
	if err != nil || first.Scope != "core" || first.Reason != "environment_pending" || find(t, first, "core:gh").Via != "apt-get" {
		t.Fatal(first, err)
	}
	other := o
	other.Source.From = "github:example/other"
	q.Yes, q.PlanID = true, first.PlanID
	if _, err := c.setup(t.Context(), p, q, other); err == nil || !strings.Contains(err.Error(), "plan changed") || len(f.calls) > 0 {
		t.Fatal(err, f.calls)
	}
	r, err := c.setup(t.Context(), p, q, o)
	if err != nil || r.State != "ok" || r.Reason != "environment_pending" || r.Revision != "" || len(f.calls) != 3 {
		t.Fatal(r, err, f.calls)
	}
	if _, err := os.Stat(bindingPath(p)); !os.IsNotExist(err) {
		t.Fatal("approval covered an unseen source")
	}
}

func TestCoreSetupContinuesToEnvironment(t *testing.T) {
	fixture := newFixture(t)
	f, c, _ := coreFixture(t, "linux")
	src := filepath.Join(fixture.p.Home, "laptop.toml")
	write(t, src, "schema=1\n", 0600)
	o := SetupOptions{Source: Source{From: src}}
	q := Request{Action: "setup", Yes: true}
	f.fail = "git"
	r, err := c.setup(t.Context(), fixture.p, q, o)
	if err != nil || r.State != "partial" || r.Reason != "environment_pending" {
		t.Fatal(r, err)
	}
	if _, err := os.Stat(bindingPath(fixture.p)); !os.IsNotExist(err) {
		t.Fatal("failed bootstrap bound the environment")
	}
	f.fail = ""
	r, err = c.setup(t.Context(), fixture.p, q, o)
	if err != nil || r.Scope != "local" || r.State != "ok" || find(t, r, "core:git").Action != "install" || find(t, r, "environment:source").State != "ready" || slices.Contains(f.checked, "gh") {
		t.Fatal(r, err, f.calls)
	}
	b, err := ReadBinding(fixture.p)
	if err != nil || b.Location() != src {
		t.Fatal(b, err)
	}
	f.checked = nil
	r, err = c.setup(t.Context(), fixture.p, q, SetupOptions{})
	if err != nil || r.State != "ok" || len(f.checked) != 0 {
		t.Fatal(r, err, f.checked)
	}
}

func TestCoreLockAndCancellation(t *testing.T) {
	f, c, p := coreFixture(t, "linux")
	unlock, err := Lock(p)
	if err != nil {
		t.Fatal(err)
	}
	q := Request{Action: "setup", Yes: true}
	_, err = c.setup(t.Context(), p, q, SetupOptions{})
	unlock()
	if !errors.Is(err, config.ErrLocked) || len(f.calls) != 0 {
		t.Fatal(err, f.calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = c.setup(ctx, p, q, SetupOptions{})
	if !errors.Is(err, context.Canceled) || len(f.calls) != 0 {
		t.Fatal(err, f.calls)
	}
}

func TestCoreRetriesVerificationWithoutReinstall(t *testing.T) {
	for _, failure := range []string{"timeout", "probe_failed", "persistent", "unrecognized_version"} {
		t.Run(failure, func(t *testing.T) {
			f, c, _ := coreFixture(t, "darwin")
			checks := 0
			c.inspect = func(ctx context.Context, name string) Item {
				if len(f.calls) > 0 {
					checks++
					if failure == "persistent" {
						return Item{State: "unknown", Reason: "timeout"}
					}
					if checks == 1 {
						return Item{State: "unknown", Reason: failure}
					}
				}
				return f.inspect(ctx, name)
			}
			got := c.apply(t.Context(), c.item(t.Context(), "mise"))
			if !slices.Equal(f.calls, []string{"brew/mise"}) {
				t.Fatal(f.calls)
			}
			switch failure {
			case "persistent":
				if checks != 2 || got.State != "failed" || got.Reason != "timeout" {
					t.Fatal(checks, got)
				}
			case "unrecognized_version":
				if checks != 1 || got.State != "failed" {
					t.Fatal(checks, got)
				}
			default:
				if checks != 2 || got.State != "ready" || got.Action != "install" {
					t.Fatal(checks, got)
				}
			}
		})
	}
}
