package environment

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/dependencies"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/marketplace"
	"github.com/dokix2/dk/internal/pluginspec"
)

func TestDependencySelectionScope(t *testing.T) {
	req := func(id string) pluginspec.Requirement {
		return pluginspec.Requirement{ID: id, From: "self", Exact: "1.0.0"}
	}
	plugin := func(id, provider string) Item {
		it := Item{ID: "feature:" + id, State: "ready", Action: "noop", SourceSHA256: strings.Repeat("1", 64), Version: "1.0.0"}
		if provider != "" {
			it.RequiresPlugins = []pluginspec.Requirement{req(provider)}
			it.Requires = []string{"plugin:" + provider}
		}
		return it
	}
	index := plugin("index", "")
	index.Requires = []string{"tool:node"}
	wiki := plugin("wiki", "index")
	report := plugin("report", "wiki")
	q := Request{Select: []string{"plugin:report"}}
	r := Report{State: "ok", PlanID: strings.Repeat("a", 64), Selected: q.Select, Items: []Item{{ID: "tool:node", State: "ready"}, index, wiki, report}}
	if !validRemoteReport(r, 0, q) {
		t.Fatal("rejected transitive providers")
	}
	slices.Reverse(r.Items)
	if !q.matchesChoices(r) {
		t.Fatal("response depends on item order")
	}
	for _, extra := range []Item{plugin("extra", ""), {ID: "tool:extra", State: "ready"}, report} {
		more := r
		more.Items = append(slices.Clone(r.Items), extra)
		if validRemoteReport(more, 0, q) {
			t.Fatal("accepted an unrelated or repeated resource", extra)
		}
	}
	scoped := r
	scoped.Selected = nil
	if !validRemoteReport(scoped, 0, Request{Feature: "report"}) || validRemoteReport(scoped, 0, Request{Feature: "wiki"}) {
		t.Fatal("feature scope")
	}
	r.Items[0].RequiresPlugins = nil
	if validRemoteReport(r, 0, q) {
		t.Fatal("accepted an undeclared plugin dependency")
	}
	r.Items[0] = report
	r.Items[0].Requires = nil
	if validRemoteReport(r, 0, q) {
		t.Fatal("accepted a hidden provider")
	}
	r.Items[0] = report
	r.Items = r.Items[:3]
	if validRemoteReport(r, 0, q) {
		t.Fatal("accepted an incomplete graph")
	}
}

func TestDirectPluginAndMarketDependency(t *testing.T) {
	f := newFixture(t)
	f.file("dk.toml", "schema=1\n[features.report]\nmode='manage'\nversion='1.0.0'\n")
	f.file("mise.toml", "")
	f.manifest("report", "1.0.0", "#!/bin/sh\nexit 0\n", "[]")
	path := "features/report/manifest.json"
	raw, err := os.ReadFile(filepath.Join(f.dir, path))
	if err != nil {
		t.Fatal(err)
	}
	var manifest features.Document
	if err = json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest.Schema = 2
	manifest.RequiresPlugins = []pluginspec.Requirement{{ID: "wiki", From: "marketplace", Min: "1.0.0", Before: "2.0.0"}}
	encoded, _ := json.Marshal(manifest)
	f.file(path, string(encoded))
	f.save()
	f.bind()
	dir := filepath.Join(f.p.Home, "local-market")
	binary := "#!/bin/sh\nexit 0\n"
	plugin := marketplace.Plugin{Schema: 1, Description: "Wiki", Manifest: features.Manifest{ID: "wiki", Version: "1.3.0", Protocol: 1, Platforms: map[string]features.Artifact{Platform: {SHA256: marketplace.Digest([]byte(binary)), Source: "run"}}}}
	market := marketplace.Index{Schema: 1, Name: "Examples", Plugins: []marketplace.Plugin{plugin}}
	data, _ := json.Marshal(market)
	write(t, filepath.Join(dir, "marketplace.json"), string(data), 0600)
	write(t, filepath.Join(dir, "run"), binary, 0600)
	c := NewCatalog(f.p)
	if _, err = c.ChangeMarket(t.Context(), "add", "sample", dir, Request{Yes: true}); err != nil {
		t.Fatal(err)
	}
	q := Request{Action: "setup", Select: []string{"plugin:report"}}
	plan := f.do(q)
	if plan.State != "changes" || len(plan.Items) != 2 || !q.matchesChoices(plan) {
		t.Fatal(plan)
	}
	q.Yes = true
	q.PlanID = plan.PlanID
	if r := f.do(q); r.State != "ok" {
		t.Fatal(r)
	}
	if err = CheckCommand(t.Context(), f.p, "report"); err != nil {
		t.Fatal(err)
	}
	if u, e := WhyPlugin(f.p, "wiki"); e != nil || u.Total != 1 || u.Impact[0].Path[0] != "plugin:report" {
		t.Fatal(u, e)
	}
	status, err := Registry(f.p).Inspect("wiki")
	if err != nil {
		t.Fatal(err)
	}
	if err = RemoveFeature(f.p, status); !errors.Is(err, features.ErrConflict) {
		t.Fatal("direct removal bypass", err)
	}
	// Neither the absence of a saved catalog nor a changed template takes
	// ownership of a previous installation or erases its usage record.
	if _, err = c.ChangeMarket(t.Context(), "remove", "sample", "", Request{Yes: true}); err != nil {
		t.Fatal(err)
	}
	q.PlanID = ""
	if r := f.do(q); r.State != "ok" {
		t.Fatal(r)
	}
	manifest.RequiresPlugins[0].Min = "1.1.0"
	encoded, _ = json.Marshal(manifest)
	f.file(path, string(encoded))
	f.save()
	if r := f.do(q); r.State != "partial" || find(t, r, "feature:report").Reason != dependencies.ReleaseConflict {
		t.Fatal(r)
	}
	if err = CheckCommand(t.Context(), f.p, "report"); err != nil {
		t.Fatal(err)
	}
}

func TestPluginDeliverySeal(t *testing.T) {
	_, rec := execFixture(t)
	id := "sample"
	rec.Owner, rec.Marketplace, rec.Manifest = strings.Repeat("a", 64), "demo", strings.Repeat("b", 64)
	rec.RequiresPlugins = []pluginspec.Requirement{{ID: "wiki", From: "self", Exact: "1.0.0", Optional: true}}
	rec.EnabledOptional = []string{"wiki"}
	rec.PluginSources = map[string]string{"wiki": rec.Owner}
	if _, err := execBytes(id, rec); err != nil {
		t.Fatal(err)
	}
	for label, alter := range map[string]func(*execution){
		"missing-source":      func(e *execution) { e.PluginSources = nil },
		"wrong-publisher":     func(e *execution) { e.PluginSources = map[string]string{"wiki": e.Manifest} },
		"unknown-option":      func(e *execution) { e.EnabledOptional = []string{"nope"} },
		"missing-declaration": func(e *execution) { e.RequiresPlugins = nil },
		"duplicate":           func(e *execution) { e.EnabledOptional = []string{"wiki", "wiki"} },
		"extra-source":        func(e *execution) { e.EnabledOptional = nil },
	} {
		copy := rec
		alter(&copy)
		if _, err := execBytes(id, copy); !errors.Is(err, features.ErrConflict) {
			t.Fatal(label, err)
		}
	}
}

func TestPluginOperationLock(t *testing.T) {
	p, _ := execFixture(t)
	stageExecRelease(t, p, "1.0.0")
	unlock, err := Lock(p)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err = ChangeFeature(t.Context(), p, "sample", "remove", Request{Yes: true}); !errors.Is(err, config.ErrLocked) {
		t.Fatal("second writer acquired lock")
	}
	if _, err = NewCatalog(p).InstallPlugin(t.Context(), "sample", false, Request{Yes: true}); !errors.Is(err, config.ErrLocked) {
		t.Fatalf("expected lock conflict, got %v", err)
	}
}
