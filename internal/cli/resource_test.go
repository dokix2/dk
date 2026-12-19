package cli

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/marketplace"
	"github.com/dokix2/dk/internal/pluginspec"
	cmd "github.com/dokix2/dk/protocol/commandv1"
	wire "github.com/dokix2/dk/protocol/resourcev1"
)

type charts struct {
	sandbox
	code, market, source string
}

func (c charts) publish(version string, managed bool) {
	if managed {
		c.release(version, 3, &features.Capabilities{Resources: 1})
	} else {
		c.release(version, 1, nil)
	}
}
func (c charts) release(version string, schema int, caps *features.Capabilities) {
	p := sample("charts", version, "charts-"+version)
	art := p.Platforms[environment.Platform]
	art.SHA256 = marketplace.Digest([]byte(c.code))
	p.Platforms[environment.Platform] = art
	p.Schema, p.Capabilities = schema, caps
	if schema >= 2 {
		p.RequiresPlugins = []pluginspec.Requirement{}
	}
	c.write(filepath.Join(c.market, art.Source), c.code)
	c.write(filepath.Join(c.market, "marketplace.json"), c.json(marketplace.Index{Schema: max(3, schema), Name: "Fixture", Plugins: []marketplace.Plugin{p}}))
	if version == "1.0.0" {
		c.run("marketplace", "add", "demo", c.market, "--yes")
		c.run("plugin", "install", "demo/charts", "--yes")
	} else {
		c.run("marketplace", "update", "demo", "--yes")
	}
}
func (c charts) chart(version, note string, plugins ...pluginspec.Requirement) {
	if plugins == nil {
		plugins = []pluginspec.Requirement{}
	}
	c.write(filepath.Join(c.source, "chart.json"), c.json(params{"version": version, "note": note, "plugins": plugins}))
}
func (c charts) fault(name string) { c.write(filepath.Join(c.home, "fault"), name) }
func (c charts) install(target string) []string {
	return []string{"charts", "install", "chart/summary", "--target", target, "--from", c.source}
}
func (c charts) apply(args ...string) string {
	c.t.Helper()
	id := c.preview(args...)
	return c.run(append(args, "--yes", "--plan-id", id, "--json")...)
}
func (c charts) report(args ...string) environment.ResourceReport {
	c.t.Helper()
	raw, err := callEnv(c.t, append(args, "--json")...)
	var r environment.ResourceReport
	if err != nil && !errors.Is(err, ExitCode(2)) || json.Unmarshal([]byte(raw), &r) != nil || r.Manager != "charts" {
		c.t.Fatal(args, err, raw)
	}
	return r
}

func TestResourceContract(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "charts")
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", bin, "./testdata/manager")
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	code, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	setup := func(t *testing.T) charts {
		s := newSandbox(t)
		t.Setenv("SAMPLE_PRIVATE_TOKEN", "do-not-pass")
		c := charts{s, string(code), filepath.Join(s.home, "programs"), filepath.Join(s.home, "documents")}
		c.publish("1.0.0", true)
		c.chart("1.0.0", "original")
		return c
	}
	t.Run("separate markets and reviewed CLI RPC parity", func(t *testing.T) {
		c := setup(t)
		c.reject("separate resource marketplace", "charts", "market", "add", "wrong", c.market)
		c.reject("both --yes", "charts", "market", "add", "demo", c.source, "--yes")
		c.reject("plugin_call_denied", "charts", "resource", "v1", "activate")
		if r := c.request("plugin.run", params{"name": "charts", "args": []string{"sync", "--yes"}}); r.Error == nil {
			t.Fatal("bypassed manager dispatch")
		}
		q := params{"manager": "charts", "action": "market_add", "alias": "demo", "from": c.source}
		id := c.parity("resource.plan", q, "charts", "market", "add", "demo", c.source)
		c.absent(filepath.Join(c.home, ".local/share/dk/resources"))
		c.approve("resource.apply", q, id)
		c.parity("resource.markets", params{"manager": "charts"}, "charts", "market", "list")
		c.parity("resource.list", params{"manager": "charts", "query": "summary"}, "charts", "list", "--query", "summary")
		if !strings.Contains(c.run("marketplace", "list"), "Fixture") {
			t.Fatal("overwrote program marketplace")
		}
		q = params{"manager": "charts", "action": "install", "from": "demo", "item": "chart/summary", "targets": []string{"light", "dark"}}
		args := []string{"charts", "install", "chart/summary", "--target", "dark,light", "--from", "demo"}
		id = c.parity("resource.plan", q, args...)
		if listing := c.run("charts", "list"); !strings.Contains(listing, "TARGETS") || !strings.Contains(listing, "demo") || !strings.Contains(listing, "chart/summary") || strings.Contains(listing, "source ") {
			t.Fatal(listing)
		}
		if preview := c.run(args...); !strings.Contains(preview, "source ") || !strings.Contains(preview, "revision ") || !strings.Contains(preview, id) {
			t.Fatal(preview)
		}
		c.absent(filepath.Join(c.home, "view-dark"))
		c.chart("1.1.0", "new")
		c.rejectApproval("resource.apply", q, id)
		c.reject("plan changed", append(args, "--yes", "--plan-id", id)...)
		id = c.parity("resource.plan", q, args...)
		c.approve("resource.apply", q, id)
		c.parity("resource.status", params{"manager": "charts"}, "charts", "status")
		if listing := c.run("charts", "status"); strings.Count(listing, "demo") != 2 || strings.Count(listing, "1.1.0") != 2 || strings.Count(listing, "ready") != 2 {
			t.Fatal(listing)
		}
		if r := c.report("charts", "sync"); r.State != "ok" || len(r.Items) != 2 || r.Items[1].Action != "noop" {
			t.Fatal(r)
		}
		c.apply("charts", "market", "remove", "demo")
		c.apply("charts", "remove", "chart/summary", "--target", "light")
		c.absent(filepath.Join(c.home, "view-light"))
		c.chart("1.2.0", "changed")
		c.apply("charts", "sync")
		c.absent(filepath.Join(c.home, "view-light"))
		if r := c.report("charts", "status"); len(r.Items) != 1 || r.Items[0].Version != "1.2.0" {
			t.Fatal(r)
		}
		c.reject("dependency_in_use", "plugin", "remove", "charts")
		c.apply("charts", "remove", "chart/summary", "--target", "dark")
		c.run("plugin", "remove", "charts", "--yes")
	})
	t.Run("actual edits and release identity", func(t *testing.T) {
		c := setup(t)
		c.apply(c.install("dark")...)
		view := filepath.Join(c.home, "view-dark")
		original := c.read(view)
		c.chart("1.0.0", "rewritten")
		c.reject("release_changed", "charts", "sync")
		c.reject("release_changed", c.install("light")...)
		c.chart("0.9.0", "older")
		c.reject("version_regression", "charts", "sync")
		if original != c.read(view) {
			t.Fatal("overwrote content on conflict")
		}
		c.chart("1.1.0", "changed")
		plan := c.preview("charts", "sync")
		c.write(view, "manual")
		c.reject("plan changed", "charts", "sync", "--yes", "--plan-id", plan)
		c.reject("local_edits", "charts", "sync")
		c.reject("local_edits", "charts", "remove", "chart/summary", "--target", "dark")
		if c.read(view) != "manual" {
			t.Fatal("overwrote a user change")
		}
		c.write(view, original)
		if err := os.Remove(filepath.Join(c.source, "chart.json")); err != nil {
			t.Fatal(err)
		}
		c.reject("chart_missing", "charts", "sync")
		c.apply("charts", "remove", "chart/summary", "--target", "dark")
	})
	t.Run("independent manager lifecycle", func(t *testing.T) {
		c := setup(t)
		c.apply(c.install("light")...)
		before := c.read(filepath.Join(c.home, "view-light"))
		c.publish("1.2.0", true)
		c.run("plugin", "update", "demo/charts", "--yes")
		if r := c.report("charts", "sync"); r.State != "ok" || r.Items[0].Version != "1.0.0" {
			t.Fatal(r)
		}
		c.publish("2.0.0", false)
		c.reject("dependency_policy_conflict", "plugin", "update", "demo/charts")
		if c.read(filepath.Join(c.home, "view-light")) != before {
			t.Fatal("manager changed connection")
		}
		c.run("plugin", "rollback", "charts", "--yes")
		c.run("charts", "status")
	})
	t.Run("mixed capabilities follow the active release and keep ownership", func(t *testing.T) {
		c := setup(t)
		c.apply(c.install("light")...)
		path := filepath.Join(c.home, "view-light")
		before := c.read(path)
		query := params{"name": "charts", "action": "explain"}
		rejectQuery := func() {
			t.Helper()
			if r := c.request("plugin.call", query); r.Error == nil || r.Error.Kind != "command_unsupported" {
				t.Fatal(r)
			}
		}
		commands := &cmd.Declaration{Version: 1, Actions: map[string]string{"explain": "read"}}
		mixed := &features.Capabilities{Commands: commands, Management: &wire.Declaration{Version: 1}}
		c.release("1.1.0", 4, mixed)
		rejectQuery()
		c.run("plugin", "update", "demo/charts", "--yes")
		c.parity("plugin.call", query, "plugin", "call", "charts", "explain")
		c.parity("resource.status", params{"manager": "charts"}, "charts", "status")
		c.reject("plugin_call_denied", "charts", cmd.Argument)
		c.reject("plugin_call_denied", "charts", "resource", "v1", "prepare")
		for _, args := range [][]string{{"status"}, {cmd.Argument}, {"resource", "v1", "activate"}} {
			if r := c.request("plugin.run", params{"name": "charts", "args": args}); r.Error == nil {
				t.Fatal("private entry point exposed", args)
			}
		}
		if r := c.request("plugin.call", params{"name": "charts", "action": "sync"}); r.Error == nil || r.Error.Kind != "command_unsupported" {
			t.Fatal(r)
		}
		c.release("1.2.0", 4, &features.Capabilities{Commands: commands})
		c.reject("dependency_policy_conflict", "plugin", "update", "demo/charts")
		c.run("plugin", "rollback", "charts", "--yes")
		rejectQuery()
		c.parity("resource.status", params{"manager": "charts"}, "charts", "status")
		if c.read(path) != before {
			t.Fatal("release transition changed the connection")
		}
		c.reject("dependency_in_use", "plugin", "remove", "charts")
		c.apply("charts", "remove", "chart/summary", "--target", "light")
		c.run("plugin", "update", "demo/charts", "--yes")
		c.parity("plugin.call", query, "plugin", "call", "charts", "explain")
		c.absent(path)
	})
	t.Run("refuse unknown results", func(t *testing.T) {
		c := setup(t)
		for _, mode := range []string{"wrong_target", "bad_manager", "bad_options", "empty", "duplicate", "extra", "state", "reply_id", "duplicate_field"} {
			c.fault(mode)
			c.reject("manager_contract", c.install("light")...)
		}
		c.fault("alias")
		c.reject("ownership_conflict", c.install("light,dark")...)
		c.absent(filepath.Join(c.home, "view-light"))
		c.fault("")
		c.apply(c.install("light")...)
		c.fault("bad_key")
		c.reject("key_changed", "charts", "sync")
		c.fault("alias")
		c.reject("location_changed", "charts", "sync")
	})
	for _, name := range []string{"before", "after", "lost", "wrong_write"} {
		t.Run("recovery "+name, func(t *testing.T) {
			c := setup(t)
			c.fault(name)
			args := c.install("dark")
			plan := c.preview(args...)
			r := c.report(append(args, "--yes", "--plan-id", plan)...)
			if name == "after" {
				if r.State != "ok" {
					t.Fatal(r)
				}
			} else {
				if r.State != "partial" {
					t.Fatal(r)
				}
				c.reject("dependency_in_use", "plugin", "remove", "charts")
				c.fault("")
				if name == "wrong_write" {
					c.reject("recovery_required", "charts", "sync")
					c.reject("recovery_required", "charts", "remove", "chart/summary", "--target", "dark")
					if c.read(filepath.Join(c.home, "view-dark")) != "manual" {
						t.Fatal("lost external write")
					}
					return
				}
				if got := c.apply("charts", "sync"); name == "lost" && !strings.Contains(got, `"action":"confirm"`) {
					t.Fatal(got)
				}
			}
			if result := c.report("charts", "sync"); result.State != "ok" || result.Items[0].Action != "noop" {
				t.Fatal(result)
			}
		})
	}
	t.Run("confirm does not swallow a new action", func(t *testing.T) {
		c := setup(t)
		install := c.install("light")
		remove := []string{"charts", "remove", "chart/summary", "--target", "light"}
		view := filepath.Join(c.home, "view-light")
		interrupt := func(mode string, args []string) {
			t.Helper()
			c.fault(mode)
			id := c.preview(args...)
			r := c.report(append(args, "--yes", "--plan-id", id)...)
			if r.State != "partial" {
				t.Fatal(r)
			}
			c.fault("")
		}
		interrupt("lost", install)
		if r := c.report(remove...); r.Items[0].Action != "detach" || r.Items[0].Recovery != "confirm" {
			t.Fatal(r)
		}
		c.apply(remove...)
		c.absent(view)
		interrupt("lost", install)
		old := c.read(view)
		c.chart("1.1.0", "visible after crash")
		c.apply("charts", "sync")
		if old == c.read(view) {
			t.Fatal("newer version not applied")
		}
		interrupt("lost", remove)
		c.absent(view)
		c.apply(install...)
		c.read(view)
		interrupt("before", remove)
		c.apply("charts", "sync")
		c.absent(view)
		c.run("plugin", "remove", "charts", "--yes")
	})
	t.Run("forget an already absent owned slot only after review", func(t *testing.T) {
		c := setup(t)
		c.apply(c.install("light")...)
		view := filepath.Join(c.home, "view-light")
		if err := os.Remove(view); err != nil {
			t.Fatal(err)
		}
		c.reject("connection_missing", "charts", "sync")
		c.reject("dependency_in_use", "plugin", "remove", "charts")
		remove := []string{"charts", "remove", "chart/summary", "--target", "light"}
		r := c.report(remove...)
		if r.Items[0].Action != "forget" || !r.CanApply {
			t.Fatal(r)
		}
		c.write(view, "manual")
		c.reject("plan changed", append(remove, "--yes", "--plan-id", r.PlanID)...)
		if c.read(view) != "manual" {
			t.Fatal("removed unexpected content")
		}
		if err := os.Remove(view); err != nil {
			t.Fatal(err)
		}
		c.fault("before")
		c.apply(remove...)
		c.run("plugin", "remove", "charts", "--yes")
	})
	t.Run("direct provider optional and removal", func(t *testing.T) {
		c := setup(t)
		a := pluginspec.Requirement{ID: "exporter", From: "marketplace", Min: "1.0.0", Before: "2.0.0"}
		b := a
		b.ID = "decorator"
		b.Optional = true
		c.chart("1.0.0", "with plugins", a, b)
		c.reject("dependency_unavailable", c.install("light")...)
		c.publishPlugins("tools", pluginWith(a.ID, "1.3.0"), pluginWith(b.ID, "1.5.0"))
		result := c.report(c.install("dark,light")...)
		if len(result.Dependencies) != 1 || result.Dependencies[0].ID != "feature:exporter" {
			t.Fatal(result)
		}
		c.apply(c.install("dark,light")...)
		c.apply("charts", "sync", "chart/summary", "--target", "dark", "--optional", "decorator")
		c.reject("dependency_in_use", "plugin", "remove", "decorator")
		if r := c.report("charts", "sync"); len(r.Items[0].Enabled) != 1 || len(r.Items[1].Enabled) != 0 {
			t.Fatal(r)
		}
		c.apply("charts", "sync", "chart/summary", "--target", "dark", "--no-optional")
		c.run("plugin", "remove", "decorator", "--yes")
		c.publishPlugins("tools", pluginWith(a.ID, "2.0.0"))
		c.reject("dependency_version_conflict", "plugin", "update", "tools/exporter")
		c.apply("charts", "remove", "chart/summary", "--target", "dark")
		c.reject("dependency_in_use", "plugin", "remove", "exporter")
		c.apply("charts", "remove", "chart/summary", "--target", "light")
		c.run("plugin", "remove", "exporter", "--yes")
	})
	t.Run("resource uses the exact external provider and version", func(t *testing.T) {
		c := setup(t)
		declare := func(version, want string) {
			c.write(filepath.Join(c.source, "chart.json"), c.json(params{
				"version": version, "plugins": []string{},
				"tools":  []params{{"tool": "node", "phase": "run", "version": want}},
				"launch": params{"tool": "node", "args": []string{"--version"}},
			}))
		}
		declare("1.0.0", "21")
		c.reject("dependency_version_conflict", c.install("light")...)
		declare("1.0.0", "2026")
		r := c.report(c.install("light")...)
		if len(r.Dependencies) != 1 || r.Dependencies[0].ID != "tool:node" || r.Dependencies[0].Via != "external" || r.Dependencies[0].Path != "" {
			t.Fatal(r)
		}
		c.apply(c.install("light")...)
		c.run("charts", "status")
		c.write(filepath.Join(c.home, "bin", "node"), "#!/bin/sh\necho v18.2.0\n")
		c.reject("dependency_unavailable", "charts", "status")
		c.reject("dependency_version_conflict", "charts", "sync")
		c.apply("charts", "remove", "chart/summary", "--target", "light")
	})
	t.Run("do not replace a manager inside its own transaction", func(t *testing.T) {
		c := setup(t)
		c.publish("2.0.0", true)
		need := func(id, v string) pluginspec.Requirement {
			return pluginspec.Requirement{ID: id, From: "marketplace", Exact: v}
		}
		c.publishPlugins("tools", pluginWith("exporter", "1.0.0", need("charts", "2.0.0")))
		c.chart("1.0.0", "transitive manager", need("exporter", "1.0.0"))
		c.reject("manager_change_required", c.install("dark")...)
		c.absent(filepath.Join(c.home, "view-dark"))
		if r := c.run("plugin", "list"); strings.Contains(r, "2.0.0") || strings.Contains(r, "exporter") {
			t.Fatal(r)
		}
		// Explicitly upgrade the manager, then review the same request afresh.
		c.run("plugin", "update", "demo/charts", "--yes")
		c.apply(c.install("dark")...)
		c.run("charts", "status")
	})
	t.Run("manager reentry is denied", func(t *testing.T) {
		c := setup(t)
		t.Setenv("DK_CALL_PATH", "@manager")
		for _, method := range []string{"hello", "plugin.why", "resource.list", "resource.apply"} {
			r := c.request(method, params{})
			if r.Error == nil || r.Error.Kind != "plugin_call_denied" {
				t.Fatal(method, r)
			}
		}
		c.reject("plugin_call_denied", "charts", "sync")
		c.reject("plugin_call_denied", "plugin", "remove", "charts", "--yes")
	})
}
