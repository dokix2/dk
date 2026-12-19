package cli

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/dependencies"
	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/marketplace"
	"github.com/dokix2/dk/internal/pluginspec"
)

func sibling(id string) pluginspec.Requirement {
	return pluginspec.Requirement{ID: id, From: "self", Min: "1.0.0", Before: "2.0.0"}
}

func TestPluginSafeIntermediateUpgrade(t *testing.T) {
	s := newSandbox(t)
	s.mockGitHub()
	repo := filepath.Join(s.home, "environment")
	s.run("env", "init", "--dir", repo, "--machine", "local")
	stage := func(version string, req pluginspec.Requirement, first bool) {
		t.Helper()
		provider := "2.0.0"
		if first {
			provider = "1.0.0"
		}
		release := func(id, v string) marketplace.Plugin {
			tag := id + "-v" + v
			s.write(filepath.Join(s.home, tag), program(id, v))
			return sample(id, v, "github-release:example/demo/"+tag+"/dk-greet")
		}
		wiki := release("wiki", provider)
		report := release("report", version)
		report.Schema = 2
		report.RequiresPlugins = []pluginspec.Requirement{req}
		s.write(filepath.Join(s.home, "remote", "marketplace.json"), s.json(marketplace.Index{Schema: 2, Name: "Sample", Plugins: []marketplace.Plugin{wiki, report}}))
		if first {
			s.run("marketplace", "add", "team", "github:example/demo", "--yes")
		} else {
			s.run("marketplace", "update", "team", "--yes")
		}
		for _, id := range []string{"report", "wiki"} {
			s.run("plugin", "pin", id, "--dir", repo, "--yes")
		}
		s.git(repo, "add", ".")
		s.git(repo, "commit", "-qm", "Review releases")
	}
	v1 := sibling("wiki")
	stage("1.0.0", v1, true)
	s.run("env", "bind", "--dir", repo, "--machine", "local")
	s.run("setup", "--select", "plugin:report", "--yes")
	v2 := v1
	v2.Min, v2.Before = "2.0.0", "3.0.0"
	stage("2.0.0", v2, false)
	log := filepath.Join(s.home, "requests")
	before := s.read(log)
	s.reject(dependencies.Transition, "setup", "--select", "plugin:report,plugin:wiki", "--yes")
	if before != s.read(log) || !strings.Contains(s.run("report"), "1.0.0") || !strings.Contains(s.run("wiki"), "1.0.0") {
		t.Fatal("unsafe intermediate change")
	}
	v2.Min = "1.0.0"
	stage("2.1.0", v2, false)
	params := params{"items": []string{"plugin:wiki", "plugin:report"}, "machines": []string{"local"}}
	id := s.parity("env.plan", params, "plan", "--machines", "local", "--select", "plugin:report,plugin:wiki")
	var r environment.Report
	if err := json.Unmarshal(s.rpc("env.plan", params), &r); err != nil || len(r.Items) != 2 || r.Items[0].ID != "feature:report" || r.Items[1].ID != "feature:wiki" {
		t.Fatal(r, err)
	}
	// Fail the first transfer. The pending provider must still respect the
	// original report's upper bound, even though the final graph was valid.
	s.write(filepath.Join(s.home, "report-v2.1.0"), "bad")
	s.reject("checksum_failed", "setup", "--select", "plugin:wiki,plugin:report", "--plan-id", id, "--yes")
	if !strings.Contains(s.run("wiki"), "1.0.0") {
		t.Fatal("provider broke the old consumer")
	}
	s.write(filepath.Join(s.home, "report-v2.1.0"), program("report", "2.1.0"))
	next := s.preview("plan", "--select", "plugin:report,plugin:wiki")
	if raw := s.approve("env.apply", params, next); !strings.Contains(string(raw), `"state":"ok"`) {
		t.Fatal(string(raw))
	}
	if !strings.Contains(s.run("wiki"), "2.0.0") || !strings.Contains(s.run("report"), "2.1.0") {
		t.Fatal("bridge release did not converge")
	}
}

func TestPublishedDependencyExamples(t *testing.T) {
	binary := os.Getenv("DK_TEST_DK")
	s := newSandbox(t)
	dir, err := filepath.Abs("../../examples/dependencies")
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"marketplace", "build", "--name", "Dependency examples", "--local"}
	for _, name := range []string{"message", "greet", "mark"} {
		args = append(args, filepath.Join(dir, name, "plugin.json"))
	}
	if got := s.run(args...); got != s.read(filepath.Join(dir, "marketplace.json")) {
		t.Fatal("regenerate the dependency example index from plugin.json")
	}
	s.run("marketplace", "add", "demo", dir, "--yes")
	s.parity("plugin.validate", params{"path": filepath.Join(dir, "message"), "local": true}, "plugin", "validate", filepath.Join(dir, "message"), "--local")
	if out := s.run("marketplace", "validate", dir, "--local"); !strings.Contains(out, "v2") {
		t.Fatal(out)
	}
	for _, tt := range []struct {
		args []string
		text string
	}{
		{nil, "Hello, Ada!\n"},
		{[]string{"--optional", "mark"}, "[Hello, Ada!]\n"},
		{[]string{"--no-optional"}, "Hello, Ada!\n"},
	} {
		s.run(append([]string{"plugin", "install", "demo/message", "--yes"}, tt.args...)...)
		// An in-process CLI points DK_EXECUTABLE at the test runner. Only a
		// separately supplied build should exercise recursive dk invocation.
		if filepath.IsAbs(binary) {
			cmd := exec.CommandContext(t.Context(), binary, "message", "Ada")
			cmd.Dir = s.home
			cmd.Env = []string{"HOME=" + s.home, "TMPDIR=" + s.home, "PATH=/usr/bin:/bin", "DK_EXECUTABLE=/invalid", "DK_ENABLED_OPTIONAL=mark"}
			if out, e := cmd.CombinedOutput(); e != nil || string(out) != tt.text {
				t.Fatal(tt.args, e, string(out))
			}
		}
	}
	if s.run("mark", "present") != "[present]\n" {
		t.Error("optional release was removed")
	}
}

func TestPluginDependenciesEnvironmentAndAdditionalInstall(t *testing.T) {
	s := newSandbox(t)
	s.mockGitHub()
	repo := filepath.Join(s.home, "environment")
	s.run("env", "init", "--dir", repo, "--machine", "local")
	makePlugin := func(id, version string, deps ...pluginspec.Requirement) marketplace.Plugin {
		p := pluginWith(id, version, deps...)
		source := p.Platforms[environment.Platform]
		tag := id + "-v" + version
		source.Source = "github-release:example/demo/" + tag + "/dk-greet"
		p.Platforms[environment.Platform] = source
		s.write(filepath.Join(s.home, tag), program(id, version))
		return p
	}
	index := makePlugin("index", "1.0.0")
	wiki := makePlugin("wiki", "1.5.2", sibling("index"))
	export := makePlugin("export", "1.0.0", sibling("wiki"))
	extras := makePlugin("extras", "1.0.0")
	report := makePlugin("report", "1.0.0", sibling("wiki"))
	market := filepath.Join(s.home, "remote", "marketplace.json")
	s.write(market, s.json(marketplace.Index{Schema: 2, Name: "Sample", Plugins: []marketplace.Plugin{export, wiki, index, extras, report}}))
	s.run("marketplace", "add", "team", "github:example/demo", "--yes")
	for _, name := range []string{"index", "wiki", "export", "extras"} {
		s.run("plugin", "pin", name, "--dir", repo, "--yes")
	}
	pin := s.read(filepath.Join(repo, "plugins/wiki.json"))
	if !strings.Contains(pin, `"schema": 2`) || !strings.Contains(pin, "requires_plugins") {
		t.Fatal(pin)
	}
	s.git(repo, "add", ".")
	s.git(repo, "commit", "-qm", "Pin a dependency graph")
	s.run("env", "bind", "--dir", repo, "--machine", "local")
	s.run("marketplace", "remove", "team", "--yes")
	input := params{"items": []string{"plugin:export"}, "machines": []string{"local"}}
	plan := s.parity("env.plan", input, "plan", "--machines", "local", "--select", "plugin:export")
	if calls := s.read(filepath.Join(s.home, "requests")); calls != "api\n" {
		t.Fatal(calls)
	}
	raw := s.approve("env.apply", input, plan)
	var r environment.Report
	if err := json.Unmarshal(raw, &r); err != nil || r.State != "ok" || len(r.Items) != 3 {
		t.Fatal(err, string(raw))
	}
	if calls := s.read(filepath.Join(s.home, "requests")); calls != "api\nrelease\nrelease\nrelease\n" {
		t.Fatal(calls)
	}
	s.reject("unknown command", "extras")
	s.run("export")
	s.run("setup", "--select", "plugin:export", "--yes")
	if calls := s.read(filepath.Join(s.home, "requests")); calls != "api\nrelease\nrelease\nrelease\n" {
		t.Fatal(calls)
	}
	// A later catalog version is outside the interval. A compatible pin wins
	// even if the provider is not explicitly selected for installation.
	latest := makePlugin("wiki", "2.0.0")
	s.write(market, s.json(marketplace.Index{Schema: 2, Name: "Sample", Plugins: []marketplace.Plugin{report, latest}}))
	s.run("marketplace", "add", "other", "github:example/demo", "--yes")
	s.run("plugin", "install", "other/report", "--yes")
	s.run("setup", "--yes")
	if got := s.run("wiki"); !strings.Contains(got, "1.5.2") {
		t.Fatal(got)
	}
	s.run("report")
	s.run("extras")
	if changed := s.git(repo, "status", "--porcelain"); changed != "" {
		t.Fatal(changed)
	}
	if s.read(filepath.Join(repo, "plugins/wiki.json")) != pin {
		t.Fatal("modified template")
	}
	s.reject(dependencies.InUse, "plugin", "remove", "wiki", "--yes")
}

func TestPluginDependenciesPortablePinsWinBeforeMarket(t *testing.T) {
	s := newSandbox(t)
	s.mockGitHub()
	repo := filepath.Join(s.home, "environment")
	s.run("env", "init", "--dir", repo, "--machine", "local")
	publish := func(v string) {
		p := sample("wiki", v, "github-release:example/demo/wiki-v"+v+"/dk-greet")
		s.write(filepath.Join(s.home, "wiki-v"+v), program("wiki", v))
		r := pluginWith("report", "1.0.0", sibling("wiki"))
		s.write(filepath.Join(s.home, "remote", "marketplace.json"), s.json(marketplace.Index{Schema: 2, Name: "Sample", Plugins: []marketplace.Plugin{p, r}}))
	}
	// Use a local index. The report can be local, its pin must be portable.
	publish("1.3.0")
	s.write(filepath.Join(s.home, "remote", "report-1.0.0"), program("report", "1.0.0"))
	s.run("marketplace", "add", "team", filepath.Join(s.home, "remote"), "--yes")
	s.run("plugin", "install", "wiki", "--yes")
	publish("1.5.2")
	s.run("marketplace", "update", "team", "--yes")
	s.run("plugin", "pin", "wiki", "--dir", repo, "--yes")
	s.git(repo, "add", ".")
	s.git(repo, "commit", "-qm", "Use pinned wiki")
	s.run("env", "bind", "--dir", repo, "--machine", "local")
	publish("1.8.0")
	s.run("marketplace", "update", "team", "--yes")
	id := s.parity("plugin.install", params{"name": "report"}, "plugin", "install", "report")
	s.run("plugin", "install", "report", "--yes", "--plan-id", id)
	if got := s.run("wiki"); !strings.Contains(got, "1.5.2") {
		t.Fatal(got)
	}
	hold := s.expectHold("plugin.update", params{"name": "wiki"}, dependencies.VersionConflict, "plugin", "update", "wiki")
	if !strings.Contains(s.json(hold), `"pinned":"1.5.2"`) {
		t.Fatal("missing pin", hold)
	}
}

func TestPluginDependenciesOptionalAndSource(t *testing.T) {
	s := newSandbox(t)
	opt := sibling("calendar-sync")
	opt.From = "marketplace"
	opt.Optional = true
	report := pluginWith("report", "1.0.0", opt)
	calendar := pluginWith("calendar-sync", "1.0.0")
	s.publishPlugins("team", report, calendar)
	s.publishPlugins("extra", calendar)
	s.run("plugin", "install", "team/report", "--yes")
	s.reject("unknown command", "calendar-sync")
	on := params{"name": "team/report", "enabled_optional": []string{"calendar-sync"}}
	opts := []string{"plugin", "install", "team/report", "--optional", "calendar-sync"}
	v := s.expectHold("plugin.install", on, dependencies.SourceRequired, opts...)
	preview, err := callEnv(t, opts...)
	if !errors.Is(err, ExitCode(2)) || !strings.Contains(preview, "--source ID=ALIAS") || strings.Contains(preview, "--yes") {
		t.Fatal(preview, err)
	}
	if !strings.Contains(s.json(v), "extra/calendar-sync") || !strings.Contains(s.json(v), "team/calendar-sync") {
		t.Fatal(v)
	}
	on["sources"] = []params{{"id": "calendar-sync", "marketplace": "extra"}}
	opts = append(opts, "--source", "calendar-sync=extra")
	id := s.parity("plugin.install", on, opts...)
	s.reject("plan changed", "plugin", "install", "team/report", "--yes", "--plan-id", id)
	s.approve("plugin.install", on, id)
	s.run("calendar-sync")
	if out := s.run("plugin", "list"); !strings.Contains(out, "extra/calendar-sync") {
		t.Fatal(out)
	}
	s.reject(dependencies.SourceConflict, "plugin", "install", "team/report", "--source", "calendar-sync=team", "--yes")
	s.reject("one marketplace", "plugin", "install", "team/report", "--source", "calendar-sync=team", "--source", "calendar-sync=extra")
	s.reject("choose --optional", "plugin", "update", "team/report", "--no-optional", "--optional", "calendar-sync")
	s.expectHold("plugin.remove", params{"name": "calendar-sync"}, dependencies.InUse, "plugin", "remove", "calendar-sync")
	s.publishPlugins("team", pluginWith("report", "1.1.0", opt), calendar)
	s.run("marketplace", "remove", "extra", "--yes")
	s.run("plugin", "update", "report", "--yes")
	if out := s.run("plugin", "why", "calendar-sync"); !strings.Contains(out, "plugin:report") {
		t.Fatal(out)
	}
	s.publishPlugins("team", pluginWith("report", "1.2.0"), calendar)
	s.expectHold("plugin.update", params{"name": "report"}, dependencies.OptionalSelection, "plugin", "update", "report")
	off := params{"name": "report", "enabled_optional": []string{}}
	id = s.parity("plugin.update", off, "plugin", "update", "report", "--no-optional")
	s.approve("plugin.update", off, id)
	s.run("calendar-sync")
	s.run("plugin", "remove", "calendar-sync", "--yes")
	s.run("report")
}

func TestPluginDependenciesCycleAndTransferRetry(t *testing.T) {
	s := newSandbox(t)
	wiki := pluginWith("wiki", "1.0.0", sibling("index"))
	index := pluginWith("index", "1.0.0", sibling("wiki"))
	dir := s.publishPlugins("team", index, wiki)
	input := params{"name": "wiki"}
	v := s.expectHold("plugin.install", input, dependencies.Cycle, "plugin", "install", "wiki")
	if !strings.Contains(s.json(v), `"dependency_path":["plugin:wiki","plugin:index","plugin:wiki"]`) {
		t.Fatal(v)
	}
	p, err := config.PathsForHome(s.home)
	if err != nil {
		t.Fatal(err)
	}
	s.absent(environment.Registry(p).Root)
	index = pluginWith("index", "1.1.0")
	report := pluginWith("report", "1.0.0", sibling("wiki"))
	s.publishPlugins("team", index, wiki, report)
	file := filepath.Join(dir, "wiki-1.0.0")
	s.write(file, "bad checksum")
	s.reject("checksum_failed", "plugin", "install", "report", "--yes")
	s.reject("unknown command", "report")
	s.reject("unknown command", "wiki")
	s.run("index")
	s.write(file, program("wiki", "1.0.0"))
	if err := os.Remove(filepath.Join(dir, "index-1.1.0")); err != nil {
		t.Fatal(err)
	}
	s.run("plugin", "install", "report", "--yes")
	s.run("report")
}

func TestPluginDependenciesUpdateAndRollback(t *testing.T) {
	s := newSandbox(t)
	wiki1 := pluginWith("wiki", "1.0.0")
	wiki2 := pluginWith("wiki", "1.5.0")
	wiki3 := pluginWith("wiki", "2.0.0")
	req := sibling("wiki")
	req.Min = "1.4.0"
	report := pluginWith("report", "1.0.0", req)
	s.publishPlugins("team", wiki1)
	s.run("plugin", "install", "wiki", "--yes")
	s.publishPlugins("team", wiki2, report)
	s.run("plugin", "install", "report", "--yes")
	if v := s.run("wiki"); !strings.Contains(v, "1.5.0") {
		t.Fatal(v)
	}
	input := params{"name": "wiki"}
	s.expectHold("plugin.rollback", input, dependencies.VersionConflict, "plugin", "rollback", "wiki")
	s.publishPlugins("team", wiki3, report)
	s.expectHold("plugin.update", input, dependencies.VersionConflict, "plugin", "update", "wiki")
	if v := s.run("wiki"); !strings.Contains(v, "1.5.0") {
		t.Fatal(v)
	}
	s.publishPlugins("team", wiki3, pluginWith("report", "1.1.0"))
	s.run("plugin", "update", "report", "--yes")
	// A stored previous consumer is not an active reference.
	s.run("plugin", "update", "wiki", "--yes")
	s.expectHold("plugin.rollback", params{"name": "report"}, dependencies.VersionConflict, "plugin", "rollback", "report")
	s.run("plugin", "rollback", "wiki", "--yes")
	s.run("plugin", "rollback", "report", "--yes")
	s.reject(dependencies.InUse, "plugin", "remove", "wiki", "--yes")
}

func pluginWith(id, version string, deps ...pluginspec.Requirement) marketplace.Plugin {
	p := sample(id, version, id+"-"+version)
	if len(deps) > 0 {
		p.Schema = 2
		p.RequiresPlugins = deps
	}
	return p
}

func (s sandbox) publishPlugins(alias string, plugins ...marketplace.Plugin) string {
	s.t.Helper()
	dir := filepath.Join(s.home, "catalog-"+alias)
	path := filepath.Join(dir, "marketplace.json")
	_, err := os.Stat(path)
	for _, p := range plugins {
		s.write(filepath.Join(dir, p.ID+"-"+p.Version), program(p.ID, p.Version))
	}
	s.write(path, s.json(marketplace.Index{Schema: 2, Name: "Test fixtures", Plugins: plugins}))
	if os.IsNotExist(err) {
		s.run("marketplace", "add", alias, dir, "--yes")
	} else {
		s.run("marketplace", "update", alias, "--yes")
	}
	return dir
}

func (s sandbox) expectHold(method string, input params, reason string, args ...string) params {
	s.t.Helper()
	rpc := s.rpc(method, input)
	raw, err := callEnv(s.t, append(args, "--json")...)
	var a, b params
	if !errors.Is(err, ExitCode(2)) || json.Unmarshal(rpc, &a) != nil || json.Unmarshal([]byte(raw), &b) != nil || !strings.Contains(raw, reason) {
		s.t.Fatal(args, string(rpc), raw, err)
	}
	if strings.Contains(string(rpc), s.home) || strings.Contains(raw, s.home) {
		s.t.Fatal("leaked a fixture path", raw)
	}
	delete(a, "observed_at")
	delete(b, "observed_at")
	if !reflect.DeepEqual(a, b) {
		s.t.Fatalf("different responses: %v and %v", a, b)
	}
	if id, ok := b["plan_id"].(string); ok {
		approved := s.approve(method, input, id)
		if !strings.Contains(string(approved), reason) || strings.Contains(string(approved), `"applied":true`) {
			s.t.Fatal(string(approved))
		}
		s.reject(reason, append(args, "--yes", "--plan-id", id)...)
	}
	return b
}

func TestPluginDependenciesLifecycle(t *testing.T) {
	s := newSandbox(t)
	index := pluginWith("index", "1.0.0")
	wiki := pluginWith("wiki", "1.0.0", sibling("index"))
	export := pluginWith("export", "1.0.0", sibling("wiki"))
	report := pluginWith("report", "1.0.0", sibling("wiki"))
	s.publishPlugins("team", report, index, export, wiki)
	paramsExport := params{"name": "team/export"}
	plan := s.parity("plugin.install", paramsExport, "plugin", "install", "team/export")
	text := s.run("plugin", "install", "team/export")
	for _, word := range []string{"Publisher", "team/export", "Requires wiki [1.0.0, 2.0.0) self", "plugin:export → plugin:wiki → plugin:index"} {
		if !strings.Contains(text, word) {
			t.Errorf("preview missing %q: %s", word, text)
		}
	}
	var preview environment.Report
	if err := json.Unmarshal(s.rpc("plugin.install", paramsExport), &preview); err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, it := range preview.Items {
		order = append(order, it.ID)
		if it.Action != "install" || it.State != "pending" || len(it.SourceSHA256) != 64 {
			t.Errorf("%+v", it)
		}
	}
	if !slices.Equal(order, []string{"feature:index", "feature:wiki", "feature:export"}) || preview.Items[0].Total != 2 {
		t.Fatalf("%+v", preview)
	}
	s.reject("unknown command", "wiki")
	s.approve("plugin.install", paramsExport, plan)
	if v := s.run("export", "hello"); v != "export@1.0.0|hello\n" {
		t.Error(v)
	}
	why := params{"name": "index"}
	s.parity("plugin.why", why, "plugin", "why", "index")
	if v := s.run("plugin", "why", "index"); !strings.Contains(v, "plugin:export → plugin:wiki → plugin:index") {
		t.Fatal(v)
	}
	again := s.parity("plugin.install", paramsExport, "plugin", "install", "team/export")
	if v := string(s.approve("plugin.install", paramsExport, again)); strings.Contains(v, `"action":"install"`) || !strings.Contains(v, `"state":"ok"`) {
		t.Fatal(v)
	}
	s.run("plugin", "install", "report", "--yes")
	s.run("marketplace", "remove", "team", "--yes")
	got := s.expectHold("plugin.remove", why, dependencies.InUse, "plugin", "remove", "index")
	if got["impact_count"] != float64(3) || got["action"] != "hold" {
		t.Errorf("%+v", got)
	}
	s.reject(dependencies.InUse, "feature", "remove", "wiki", "--yes")
	s.run("plugin", "remove", "report", "--yes")
	s.run("plugin", "remove", "export", "--yes")
	s.run("wiki")
	s.run("plugin", "remove", "wiki", "--yes")
	s.run("index")
	s.run("plugin", "remove", "index", "--yes")
	s.reject("unknown command", "index")
}

func TestPluginDependenciesStaleApprovalAndTamper(t *testing.T) {
	s := newSandbox(t)
	wiki := pluginWith("wiki", "1.0.0")
	report := pluginWith("report", "1.0.0", sibling("wiki"))
	other := pluginWith("other", "1.0.0")
	s.publishPlugins("team", wiki, report, other)
	s.run("plugin", "install", "other", "--yes")
	s.run("plugin", "install", "wiki", "--yes")
	input := params{"name": "wiki"}
	id := s.parity("plugin.remove", input, "plugin", "remove", "wiki")
	s.run("plugin", "install", "report", "--yes")
	s.reject("plan changed", "plugin", "remove", "wiki", "--yes", "--plan-id", id)
	s.rejectApproval("plugin.remove", input, id)
	p, err := config.PathsForHome(s.home)
	if err != nil {
		t.Fatal(err)
	}
	status, err := environment.Registry(p).Inspect("wiki")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(status.Path, 0700); err != nil {
		t.Fatal(err)
	}
	s.write(status.Path, "changed")
	s.expectHold("plugin.remove", input, dependencies.Unknown, "plugin", "remove", "wiki")
	s.expectHold("plugin.why", input, dependencies.Unknown, "plugin", "why", "wiki")
	s.reject(dependencies.Missing, "report")
	if s.request("plugin.run", params{"name": "report"}).Error == nil {
		t.Fatal("handed off broken command")
	}
	s.run("other")
	s.write(status.Path, program("wiki", "1.0.0"))
	if err = os.Chmod(status.Path, 0500); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(p.Data, "environment", "binpaths", "report", "1.0.0.json")
	s.write(record, "do not delete")
	s.expectHold("plugin.remove", input, dependencies.Unknown, "plugin", "remove", "wiki")
	u := s.expectHold("plugin.why", input, dependencies.Unknown, "plugin", "why", "wiki")
	if !strings.Contains(s.json(u), `"dependency_path":["plugin:report"]`) {
		t.Fatalf("missing damaged consumer: %+v", u)
	}
	if got := s.read(record); got != "do not delete" {
		t.Fatal(got)
	}
	s.run("other")
}
