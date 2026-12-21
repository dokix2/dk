package environment

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/platform"
)

type versionFixture struct {
	t                             *testing.T
	bin                           string
	latest                        map[string]string
	lookups, installs             []string
	unavailable, badVersion, fail string
}

func (v *versionFixture) Resolve(_ context.Context, name, pin string) (coretools.Release, error) {
	v.lookups = append(v.lookups, name)
	if name == v.unavailable {
		return coretools.Release{}, errors.New("private-sentinel")
	}
	return coretools.Release{Version: v.latest[name]}, nil
}
func (v *versionFixture) Upgrade(_ context.Context, name, current string, r coretools.Release) error {
	v.installs = append(v.installs, name)
	if v.fail == name {
		return errors.New("private-sentinel")
	}
	version := r.Version
	if v.badVersion == name {
		version = "0.0.1"
	}
	write(v.t, filepath.Join(v.bin, name), "#!/bin/sh\necho "+version+"\n", 0700)
	return nil
}
func managerFixture(t *testing.T) (*fixture, *versionFixture, CoreManager) {
	t.Helper()
	f := newFixture(t)
	f.isolateSystemTools()
	v := &versionFixture{t: t, bin: f.bin, latest: map[string]string{"git": "2.50.0", "gh": "2.108.0", "mise": mise.Version, "brew": "7.0.0"}}
	coretools.Native.OS = "darwin"
	for name, version := range map[string]string{"gh": "2.100.0", "brew": "7.0.0"} {
		if name == "gh" {
			real := filepath.Join(f.p.Home, "Cellar", "gh", version, "bin", "gh")
			write(t, real, "", 0700)
			if err := os.Symlink(real, filepath.Join(f.bin, name)); err != nil {
				t.Fatal(err)
			}
		}
		write(t, filepath.Join(f.bin, name), "#!/bin/sh\necho "+version+"\n", 0700)
	}
	return f, v, CoreManager{Paths: f.p, Source: v, Installer: v}
}
func runCore(t *testing.T, m CoreManager, q CoreRequest) CoreReport {
	t.Helper()
	r, err := m.Run(t.Context(), q)
	if err != nil {
		t.Fatal(q, err)
	}
	return r
}
func TestCoreVersionPreviewStaleApplyAndRepeat(t *testing.T) {
	f, v, m := managerFixture(t)
	q := CoreRequest{Action: "status", Tool: "gh"}
	r := runCore(t, m, q)
	if len(v.lookups) != 0 || r.Items[0].Current != "2.100.0" || r.Items[0].Source != "homebrew" {
		t.Fatal(r)
	}
	q.Action = "outdated"
	if r = runCore(t, m, q); r.Items[0].Latest != "2.108.0" || r.State != "changes" {
		t.Fatal(r)
	}
	q.Action = "update"
	r = runCore(t, m, q)
	if len(r.PlanID) != 64 || len(v.installs) != 0 {
		t.Fatal(r)
	}
	q.Yes, q.PlanID = true, r.PlanID
	v.latest["gh"] = "2.109.0"
	if _, err := m.Run(t.Context(), q); err == nil || !strings.Contains(err.Error(), "changed") || len(v.installs) != 0 {
		t.Fatal(err)
	}
	v.latest["gh"] = "2.108.0"
	r = runCore(t, m, q)
	if r.Items[0].Action != "updated" || r.Items[0].Path != filepath.Join(f.bin, "gh") || r.Items[0].Current != "2.108.0" {
		t.Fatal(r)
	}
	q.PlanID = ""
	if again := runCore(t, m, q); again.Items[0].Action != "noop" || !slices.Equal(v.installs, []string{"gh"}) {
		t.Fatal(again)
	}
	if _, err := os.Stat(filepath.Join(f.p.Data, "core")); !os.IsNotExist(err) {
		t.Fatal("private store")
	}
}
func TestCoreFailureNeverFallsBackToAnotherProvider(t *testing.T) {
	for _, kind := range []string{"lookup", "upgrade", "verify"} {
		t.Run(kind, func(t *testing.T) {
			f, v, m := managerFixture(t)
			switch kind {
			case "lookup":
				v.unavailable = "gh"
			case "upgrade":
				v.fail = "gh"
			case "verify":
				v.badVersion = "gh"
			}
			r := runCore(t, m, CoreRequest{Action: "update", Tool: "gh", Yes: true})
			data, _ := json.Marshal(r)
			if r.State != "partial" || strings.Contains(string(data), "sentinel") || platform.Lookup(f.p.Home, "gh") != filepath.Join(f.bin, "gh") {
				t.Fatal(r)
			}
			if _, err := os.Stat(filepath.Join(f.p.Data, "core")); !os.IsNotExist(err) {
				t.Fatal("private tools written")
			}
		})
	}
}
func TestCorePolicyMergeAndReview(t *testing.T) {
	f, v, m := managerFixture(t)
	f.file("dk.toml", "schema=1\n[core.versions]\ngh='2.101.0'\nmise='>=2026.12.9'\n[environments.work.core.versions]\ngh='2.102.0'\n")
	f.file("profiles/alpha.toml", "[core.versions]\ngh='2.103.0'\n")
	f.save()
	if _, err := Bind(t.Context(), f.p, Binding{Machine: "alpha", Dir: f.dir, Environment: "work"}, false); err != nil {
		t.Fatal(err)
	}
	q := CoreRequest{Action: "status", Tool: "gh"}
	if r := runCore(t, m, q); r.Items[0].Policy != "2.103.0" || r.State != "changes" || len(v.lookups) > 0 {
		t.Fatal(r)
	}
	full := f.do(Request{Action: "setup", Yes: true})
	if find(t, full, "core:gh").Action != "review" || len(v.installs) > 0 || full.Reason != "review_core_versions" {
		t.Fatal(full)
	}
	q.Action = "update"
	q.Version = "2.106.0"
	if _, err := m.Run(t.Context(), q); err == nil {
		t.Fatal("policy override allowed")
	}
	v.latest["gh"] = "2.103.0"
	q.Version, q.Yes = "", true
	if r := runCore(t, m, q); r.Items[0].Current != "2.103.0" || len(v.installs) != 1 {
		t.Fatal(r)
	}
	v.latest["gh"] = "2.108.0"
	q.Action, q.Yes = "outdated", false
	if r := runCore(t, m, q); r.Items[0].Latest != "2.108.0" || r.Items[0].Target != "2.103.0" || r.Items[0].Action != "noop" {
		t.Fatal(r)
	}
	if got := f.do(Request{Action: "status"}); find(t, got, "core:gh").Version != "2.103.0" || got.Reason != "" {
		t.Fatal(got)
	}
}
func TestCorePolicyProtectsMinimaAndPins(t *testing.T) {
	for _, test := range []struct{ tool, rule string }{
		{"brew", "7.0.0"}, {"gh", "v1.2.3"}, {"git", "2.54.0;echo"}, {"node", "20.0.0"}, {"mise", "2025.1.0"}, {"git", "../x"}, {"git", "^2.0.0"}, {"git", ""},
	} {
		if (CorePolicy{Versions: map[string]string{test.tool: test.rule}}).validate() == nil {
			t.Fatal(test)
		}
	}
	f, v, m := managerFixture(t)
	f.file("dk.toml", "schema=1\n[core.versions]\ngh='>=2.109.0'\n")
	f.save()
	f.bind()
	r := runCore(t, m, CoreRequest{Action: "update", Tool: "gh", Yes: true})
	if r.State != "partial" || r.Items[0].Reason != "no_compatible_release" || len(v.installs) > 0 {
		t.Fatal(r)
	}
}
func TestMatchingPinNoopAndUnavailableReleaseHeld(t *testing.T) {
	f, v, m := managerFixture(t)
	q := CoreRequest{Action: "update", Tool: "gh", Version: "2.100.0", Yes: true}
	if r := runCore(t, m, q); r.State != "ok" || len(v.lookups) != 0 || len(v.installs) != 0 {
		t.Fatal(r)
	}
	for _, version := range []string{"2.99.0", "2.105.0"} {
		q.Version = version
		r := runCore(t, m, q)
		if r.State != "partial" || r.Items[0].Conflict == nil || len(v.installs) != 0 {
			t.Fatal(r)
		}
	}
	q.Version = "2.108.0"
	write(t, filepath.Join(f.p.Home, ".local/bin/gh"), "#!/bin/sh\nexit 1\n", 0700)
	r := runCore(t, m, q)
	if r.State != "partial" || r.Items[0].Reason != "multiple_installations" || len(v.installs) != 0 || len(r.Items[0].Conflict.Found) != 2 {
		t.Fatal(r)
	}
}
