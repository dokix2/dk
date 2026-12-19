package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dokix2/dk/internal/app"
	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/marketplace"
	"github.com/dokix2/dk/internal/pluginspec"
	wire "github.com/dokix2/dk/protocol/commandv1"
)

func TestCommandStdinCancellation(t *testing.T) {
	in, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	defer writer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- pluginCall(ctx, app.Runtime{}, []string{"greet", "status", "--stdin"}, in, io.Discard, io.Discard)
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("process kept reading stdin after cancellation")
	}
}

// A portable pin must work on a fresh machine without the source catalog.
// Direct feature documents must preserve exactly the same action declaration.
func TestCommandEnvironment(t *testing.T) {
	const script = `#!/bin/sh
set -eu
test "$1" = --dk-command-v1
cat >/dev/null
printf '%s\n' '{"schema":1,"name":"greet","action":"status","stage":"read","state":"ok","data":{"installed":true},"error":null}'
`
	plugin := sample("greet", "1.0.0", "github-release:example/demo/greet-v1.0.0/dk-greet")
	plugin.Schema = 4
	plugin.Capabilities = &features.Capabilities{Commands: &wire.Declaration{Version: 1, Actions: map[string]string{"status": wire.Read}}}
	plugin.Capabilities.Commands.ScheduledJobs = map[string]wire.ScheduledJob{
		"check": {Title: "Check greeting", Action: "status", Every: "2h", Input: json.RawMessage(`{"format":"concise"}`)},
	}
	plugin.RequiresPlugins = []pluginspec.Requirement{}
	art := plugin.Platforms[environment.Platform]
	art.SHA256 = marketplace.Digest([]byte(script))
	plugin.Platforms[environment.Platform] = art
	check := func(s sandbox) {
		t.Helper()
		got := s.rpc("plugin.list", params{})
		if !strings.Contains(string(got), `"actions":{"status":"read"}`) {
			t.Fatal("installed declaration missing", string(got))
		}
		s.parity("schedule.list", params{}, "schedule", "list")
		s.parity("schedule.show", params{"name": "greet.check", "live": false}, "schedule", "show", "greet.check")
		detail := s.run("schedule", "show", "dk.schedule.greet.check")
		if !strings.Contains(detail, "DK · Greet · Check greeting") || !strings.Contains(detail, "available") || !strings.Contains(detail, "every 2h") || strings.Contains(detail, "concise") {
			s.t.Fatal(detail)
		}
		if got := string(s.rpc("schedule.list", params{})); strings.Contains(got, "concise") || strings.Contains(got, "registrations") {
			s.t.Fatal(got)
		}
		s.parity("plugin.call", params{"name": "greet", "action": "status"}, "plugin", "call", "greet", "status")
	}
	t.Run("portable pin", func(t *testing.T) {
		author := newSandbox(t)
		author.mockGitHub()
		author.write(filepath.Join(author.home, "remote", "marketplace.json"), author.json(marketplace.Index{
			Schema: 4, Name: "Programs", Plugins: []marketplace.Plugin{plugin},
		}))
		author.run("marketplace", "add", "company", "github:Example/Demo", "--yes")
		repo := filepath.Join(author.home, "environment")
		author.run("env", "init", "--dir", repo, "--machine", "local")
		plan := author.preview("plugin", "pin", "company/greet", "--dir", repo)
		author.run("plugin", "pin", "company/greet", "--dir", repo, "--yes", "--plan-id", plan)
		var pin struct {
			Schema int
			Plugin marketplace.Plugin
		}
		data := author.read(filepath.Join(repo, "plugins", "greet.json"))
		if json.Unmarshal([]byte(data), &pin) != nil || pin.Schema != 4 || author.json(pin.Plugin) != author.json(plugin) {
			t.Fatal(data)
		}
		author.git(repo, "add", ".")
		author.git(repo, "commit", "-qm", "Pin the command")
		target := newSandbox(t)
		target.mockGitHub()
		target.write(filepath.Join(target.home, "greet-v1.0.0"), script)
		target.run("setup", "--from", repo, "--yes")
		target.run("setup", "--yes")
		check(target)
		if got := target.read(filepath.Join(target.home, "requests")); got != "release\n" {
			t.Fatal("unexpected download", got)
		}
	})
	t.Run("direct manifest", func(t *testing.T) {
		s := newSandbox(t)
		repo := filepath.Join(s.home, "environment")
		s.run("env", "init", "--dir", repo, "--machine", "local")
		cfg := filepath.Join(repo, "dk.toml")
		s.write(cfg, s.read(cfg)+"\n[features.greet]\nmode = \"manage\"\nversion = \"1.0.0\"\n")
		dir := filepath.Join(repo, "features", "greet")
		s.write(filepath.Join(dir, "program"), script)
		doc := features.Document{Schema: 4, Manifest: plugin.Manifest}
		doc.Platforms = map[string]features.Artifact{environment.Platform: {Source: "program", SHA256: art.SHA256}}
		s.write(filepath.Join(dir, "manifest.json"), s.json(doc))
		s.git(repo, "add", ".")
		s.git(repo, "commit", "-qm", "Direct command")
		s.run("env", "bind", "--dir", repo, "--machine", "local")
		s.run("setup", "greet", "--yes")
		s.run("setup", "greet", "--yes")
		check(s)
	})
}

func TestCommandContract(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "notes")
	if b, e := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", bin, "./testdata/command").CombinedOutput(); e != nil {
		t.Fatal(string(b), e)
	}
	code, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	s := newSandbox(t)
	dir := filepath.Join(s.home, "catalog")
	publish := func(v, peer string, commands bool) {
		helper := sample("helper", peer, "helper")
		notes := sample("notes", v, "notes")
		art := notes.Platforms[environment.Platform]
		art.SHA256 = marketplace.Digest(code)
		notes.Platforms[environment.Platform] = art
		if commands {
			notes.Schema = 4
			notes.RequiresPlugins = []pluginspec.Requirement{{ID: "helper", From: "self", Min: "1.0.0", Before: "2.0.0"}}
			notes.Capabilities = &features.Capabilities{Commands: &wire.Declaration{Version: 1, Actions: map[string]string{"status": "read", "save": "review"}}}
		}
		s.write(filepath.Join(dir, "helper"), program("helper", peer))
		s.write(filepath.Join(dir, "notes"), string(code))
		s.write(filepath.Join(dir, "marketplace.json"), s.json(marketplace.Index{Schema: 4, Name: "Local", Plugins: []marketplace.Plugin{notes, helper}}))
	}
	publish("1.0.0", "1.0.0", true)
	s.run("marketplace", "add", "local", dir, "--yes")
	s.run("plugin", "install", "local/notes", "--yes")
	q := params{"name": "notes", "action": "save", "input": params{"value": "one", "nested": []any{"two"}}}
	input := `{"nested":["two"],"value":"one"}`
	cli := []string{"plugin", "call", "notes", "save", "--input", input}
	path := filepath.Join(s.home, "value")
	fault := filepath.Join(s.home, "fault")
	read := params{"name": "notes", "action": "status"}
	if s.parity("plugin.call", read, "plugin", "call", "notes", "status") != "" {
		t.Fatal("unexpected approval")
	}
	s.parity("plugin.list", params{}, "plugin", "list")
	plan := s.parity("plugin.call", q, cli...)
	s.absent(path)
	if !strings.Contains(s.run("notes", "status"), "ordinary command") {
		t.Fatal("native command was intercepted")
	}
	raw := s.rpc("plugin.run", params{"name": "notes", "args": []string{"status"}})
	if !strings.Contains(string(raw), `"mode":"terminal"`) {
		t.Fatal(string(raw))
	}
	if r := s.request("plugin.run", params{"name": "notes", "args": []string{wire.Argument}}); r.Error == nil {
		t.Fatal("internal wire exposed")
	}
	s.reject("plugin_call_denied", "notes", wire.Argument)
	s.reject("approval", append(cli, "--yes")...)
	for _, bad := range []params{
		{"name": "notes", "action": "save", "args": []string{"--yes"}},
		{"name": "notes", "action": "save", "stage": "apply"},
		{"name": "notes", "action": "save", "review": params{}},
		{"name": "notes", "action": "save", "plan_id": ""},
		{"name": "notes", "action": "status", "approved": true, "plan_id": plan},
	} {
		if r := s.request("plugin.call", bad); r.Error == nil || r.Error.Code != -32602 {
			t.Fatal(bad, r)
		}
	}
	for _, bad := range []params{{"name": "notes", "action": "missing"}, {"name": "helper", "action": "status"}} {
		if r := s.request("plugin.call", bad); r.Error == nil || r.Error.Kind != "command_unsupported" {
			t.Fatal(r)
		}
	}
	s.rejectApproval("plugin.call", params{"name": "notes", "action": "save", "input": params{"value": "changed"}}, plan)
	s.absent(path)
	s.approve("plugin.call", q, plan)
	if s.read(path) != "one" {
		t.Fatal("write missing")
	}
	s.rejectApproval("plugin.call", q, plan)
	// A new candidate has no effect until activated. Changing a selected
	// dependency (even within the accepted range) invalidates the plan.
	next := s.parity("plugin.call", q, cli...)
	publish("1.0.0", "1.1.0", true)
	s.run("marketplace", "update", "local", "--yes")
	if s.parity("plugin.call", q, cli...) != next {
		t.Fatal("candidate changed installed command")
	}
	s.run("plugin", "update", "local/helper", "--yes")
	s.rejectApproval("plugin.call", q, next)
	next = s.parity("plugin.call", q, cli...)
	publish("1.1.0", "1.1.0", true)
	s.run("marketplace", "update", "local", "--yes")
	s.run("plugin", "update", "local/notes", "--yes")
	s.rejectApproval("plugin.call", q, next)
	publish("1.2.0", "1.1.0", false)
	s.run("marketplace", "update", "local", "--yes")
	s.run("plugin", "update", "local/notes", "--yes")
	if r := s.request("plugin.call", read); r.Error == nil || r.Error.Kind != "command_unsupported" {
		t.Fatal(r)
	}
	s.run("plugin", "rollback", "notes", "--yes")
	s.parity("plugin.call", read, "plugin", "call", "notes", "status")

	s.write(fault, "malformed")
	if r := s.request("plugin.call", read); r.Error == nil || r.Error.Kind != "command_contract" || strings.Contains(s.json(r), "private-test") {
		t.Fatal(r)
	}
	s.write(fault, "lost")
	q["input"] = params{"value": "two"}
	id := s.parity("plugin.call", q, "plugin", "call", "notes", "save", "--input", `{"value":"two"}`)
	var lost struct {
		State string
		Exit  int `json:"exit_code"`
	}
	if json.Unmarshal(s.approve("plugin.call", q, id), &lost) != nil || lost.State != "unknown" || lost.Exit != 1 || s.read(path) != "two" {
		t.Fatal(lost)
	}
	for _, origin := range []string{"@manager", "notes"} {
		t.Setenv("DK_CALL_PATH", origin)
		t.Setenv("DK_CALL_RELEASE", strings.Repeat("0", 64))
		if r := s.request("plugin.call", read); r.Error == nil || r.Error.Kind != "plugin_call_denied" {
			t.Fatal(origin, r)
		}
		s.reject("plugin_call_denied", "plugin", "call", "notes", "status")
	}
}
