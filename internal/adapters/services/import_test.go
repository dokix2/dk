package services

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/service"
)

// Two unrelated foreground servers. The first has a companion HTTPS proxy,
// the second uses a different runtime and directory on the same machine.
func agentXML(label string, spec service.Spec, log string) string {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>`)
	str := func(v string) {
		b.WriteString("<string>")
		_ = xml.EscapeText(&b, []byte(v))
		b.WriteString("</string>")
	}
	fmt.Fprintf(&b, "<key>Label</key><string>%s</string><key>ProgramArguments</key><array>", label)
	for _, word := range spec.Argv {
		str(word)
	}
	b.WriteString("</array><key>WorkingDirectory</key>")
	str(spec.Cwd)
	b.WriteString("<key>StandardOutPath</key>")
	str(log)
	b.WriteString("<key>StandardErrorPath</key>")
	str(log)
	b.WriteString(`<key>EnvironmentVariables</key><dict><key>EXAMPLE</key><string>private-sentinel</string></dict>
<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>
</dict></plist>`)
	return b.String()
}

func (f *fixture) external() (string, string, string) {
	home := f.adapter.paths.Home
	f.label = "org.example.board"
	f.spec.Restart = "always"
	_, login := f.files()
	log := filepath.Join(home, "Library", "Logs", "board.log")
	body := agentXML(f.label, f.spec, log)
	writeFile(f.t, login.path, body, 0644)
	f.source = login.path
	f.policy = "always"
	f.start()
	return login.path, body, log
}

func TestReviewOneExistingAgent(t *testing.T) {
	f := sandbox(t, "darwin")
	home := f.adapter.paths.Home
	path, source, log := f.external()
	other := service.Spec{Name: "reader", Argv: []string{filepath.Join(home, "bin", "other"), "reader.js", "--port", "18788"}, Cwd: home, Restart: "always"}
	writeFile(t, other.Argv[0], "#!/bin/sh\nexit 98\n", 0700)
	otherPath := filepath.Join(filepath.Dir(path), "org.example.reader.plist")
	otherBody := agentXML("org.example.reader", other, filepath.Join(home, "Library", "Logs", "reader.log"))
	writeFile(t, otherPath, otherBody, 0600)
	writeFile(t, filepath.Join(filepath.Dir(path), "dk.schedule.example.export.plist"), "untouched", 0600)
	discovery, e := f.m.Discover(t.Context())
	if e != nil || len(discovery.Agents) != 2 || discovery.Agents[0].State != "available" || discovery.Agents[1].State != "available" {
		t.Fatal(discovery, e)
	}
	raw, _ := json.Marshal(discovery)
	if bytes.Contains(raw, []byte("private-sentinel")) || bytes.Contains(raw, []byte("server.py")) || len(f.changes) != 0 {
		t.Fatal(string(raw))
	}
	if c := f.preview("add"); c.State != "blocked" || c.Reason != "duplicate_registration" {
		t.Fatal(c)
	}
	p := f.preview("import")
	if p.Before == nil || !p.Before.Running || !p.Before.Enabled || !p.Imported || p.Spec.Restart != "always" || len(p.Original) != 64 {
		t.Fatal(p)
	}
	if exists(f.adapter.paths.Data) || readFile(t, path) != source || len(f.changes) != 0 {
		t.Fatal("preview modified state")
	}
	// Even a change outside the parsed subset must invalidate the review.
	writeFile(t, path, strings.Replace(source, "private-sentinel", "changed", 1), 0644)
	if _, err := f.m.Change(t.Context(), "import", f.request("import"), true, p.PlanID); !errors.Is(err, service.ErrChanged) {
		t.Fatal(err)
	}
	writeFile(t, path, source, 0644)
	f.pid++
	if _, err := f.m.Change(t.Context(), "import", f.request("import"), true, p.PlanID); !errors.Is(err, service.ErrChanged) {
		t.Fatal(err)
	}
	pid := f.pid
	f.apply("import")
	row := f.check(true, true)
	if f.pid != pid || !row.Imported || readFile(t, path) != source || len(f.changes) != 0 {
		t.Fatal("import replaced job or changed source")
	}
	if f.preview("import").Action != "noop" || f.preview("start").Action != "noop" {
		t.Fatal("duplicate import or start")
	}
	if reg := readFile(t, filepath.Join(f.adapter.paths.Data, "services", "registry.json")); strings.Contains(reg, "private-sentinel") || strings.Contains(reg, "org.example.reader") {
		t.Fatal("stored environment or unselected registration")
	}
	if _, err := f.m.Change(t.Context(), "remove", service.Request{Spec: service.Spec{Name: "reader"}}, false, ""); !errors.Is(err, service.ErrMissing) {
		t.Fatal(err)
	}
	agents, e := f.m.Discover(t.Context())
	if e != nil || agents.Agents[0].State != "managed" || agents.Agents[1].State != "available" {
		t.Fatal(agents, e)
	}
	writeFile(t, log, "running\n", 0600)
	logs, e := f.m.Logs(t.Context(), "board", 50)
	if e != nil || len(logs.Logs) != 1 || logs.Logs[0].Text != "running\n" {
		t.Fatal(logs, e)
	}
	f.apply("disable")
	parked := row.PrivateFile
	if f.check(false, true).PID != pid || exists(path) || readFile(t, parked) != source {
		t.Fatal("disable lost running service")
	}
	f.apply("enable")
	if f.check(true, true).PID != pid || readFile(t, path) != source || exists(parked) {
		t.Fatal("enable changed agent")
	}
	f.apply("stop")
	f.tick()
	f.check(true, false)
	f.apply("start")
	f.crash(0)
	f.tick()
	f.check(true, true)
	f.apply("stop")
	result := f.apply("remove")
	if result.Action != "preserve_original" || exists(path) || readFile(t, parked) != source || readFile(t, otherPath) != otherBody || readFile(t, log) != "running\n" {
		t.Fatal("lost imported file, other agent or log")
	}
}

func TestImportRejectsUnsafeOrAmbiguousSource(t *testing.T) {
	f := sandbox(t, "darwin")
	path, body, _ := f.external()
	insert := func(field string) string { return strings.Replace(body, "</dict></plist>", field+"</dict></plist>", 1) }
	for _, raw := range []string{
		"bplist00", body + "<extra/>", strings.Replace(body, f.label, "org.example.foreign", 1),
		insert("<key>Label</key><string>" + f.label + "</string>"),
		insert("<key>StartInterval</key><integer>600</integer>"),
		insert("<key>Disabled</key><true/>"),
		insert("<key>Program</key><string>/tmp/other</string>"),
		insert("<key>MachServices</key><dict/>"),
		strings.Replace(body, "<key>KeepAlive</key><true/>", "<key>KeepAlive</key><false/>", 1),
		agentXML(f.label, f.spec, filepath.Join(f.adapter.paths.Home, "private.txt")),
	} {
		writeFile(t, path, raw, 0600)
		if _, e := f.m.Change(t.Context(), "import", f.request("import"), false, ""); !errors.Is(e, service.ErrUnsupported) {
			t.Fatal(raw, e)
		}
	}
	writeFile(t, path, body, 0600)
	f.foreign = true
	if c := f.preview("import"); c.Reason != "registration_conflict" || c.PlanID != "" {
		t.Fatal(c)
	}
	f.foreign = false
	if err := os.Rename(path, path+".backup"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".backup", path); err != nil {
		t.Fatal(err)
	}
	if _, e := f.adapter.Import("board", f.label); !errors.Is(e, service.ErrConflict) {
		t.Fatal(e)
	}
	agents, e := f.m.Discover(t.Context())
	if e != nil || len(agents.Agents) != 1 || agents.Agents[0].State != "unsafe" || len(f.changes) != 0 {
		t.Fatal(agents, e)
	}
}

func TestImportedFileAndLogSubstitution(t *testing.T) {
	f := sandbox(t, "darwin")
	path, body, log := f.external()
	f.apply("import")
	plan := f.preview("stop")
	writeFile(t, path, body+"\n", 0600)
	if _, err := f.m.Change(t.Context(), "stop", f.request("stop"), true, plan.PlanID); !errors.Is(err, service.ErrChanged) {
		t.Fatal(err)
	}
	if c := f.preview("remove"); c.Reason != "registration_conflict" || !f.running || len(f.changes) > 0 {
		t.Fatal(c)
	}
	writeFile(t, path, body, 0600)
	secret := filepath.Join(f.adapter.paths.Home, "private")
	writeFile(t, secret, "sensitive", 0600)
	if err := os.MkdirAll(filepath.Dir(log), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, log); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.Logs(t.Context(), f.spec.Name, 5); !errors.Is(err, service.ErrLogs) {
		t.Fatal(err)
	}
	f.apply("stop")
	p := f.preview("start")
	if _, err := f.m.Change(t.Context(), "start", f.request("start"), true, p.PlanID); !errors.Is(err, service.ErrLogs) {
		t.Fatal(err)
	}
	if f.running || readFile(t, secret) != "sensitive" {
		t.Fatal("unsafe log changed")
	}
}

func TestDuplicateDetectionIncludesUnimportableAgents(t *testing.T) {
	f := sandbox(t, "darwin")
	_, login := f.files()
	f.apply("add")
	path := filepath.Join(filepath.Dir(login.path), "org.example.external.plist")
	log := filepath.Join(f.adapter.paths.Home, "Library", "Logs", "external.log")
	body := agentXML("org.example.external", f.spec, log)
	body = strings.Replace(body, "</dict></plist>", "<key>StartInterval</key><integer>300</integer></dict></plist>", 1)
	writeFile(t, path, body, 0600)
	if c := f.preview("start"); c.Reason != "duplicate_registration" || c.PlanID != "" {
		t.Fatal(c)
	}
	other := f.spec
	other.Argv = []string{f.spec.Argv[0], "other"}
	writeFile(t, path, agentXML(f.label, other, log), 0600)
	if c := f.preview("enable"); c.Reason != "duplicate_registration" || c.PlanID != "" {
		t.Fatal(c)
	}
	if len(f.changes) > 0 || exists(login.path) {
		t.Fatal("created a duplicate job")
	}
}
