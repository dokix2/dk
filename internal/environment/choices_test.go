package environment

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestChoicesScopedToolSwitchPreservesOthers(t *testing.T) {
	f, _ := switchFixture(t)
	f.file("dk.toml", "schema=1\n[native]\nclaude='latest'\n[features.incomplete]\nmode='manage'\nversion='1.0.0'\n")
	f.file("mise.toml", "[tools]\nnode='22'\nbun='1'\n[bootstrap.files]\n'~/unrelated'={content='keep',mode='0600'}\n")
	f.save()
	before := runtimeLog(f)
	q := Request{Action: "plan", Select: []string{"tool:node"}}
	r := f.do(q)
	if r.State != "changes" || find(t, r, "tool:node").Action != "upgrade" || len(r.Items) != 3 {
		t.Fatal(r)
	}
	if before != runtimeLog(f) {
		t.Fatal("preview changed an installation")
	}
	if _, err := Execute(t.Context(), f.p, Request{Action: "setup", Yes: true, PlanID: r.PlanID, Select: []string{"tool:bun"}}); !errors.Is(err, ErrPlanChanged) {
		t.Fatal("approval scope", err)
	}
	if before != runtimeLog(f) {
		t.Fatal("cross-selection replay")
	}
	q.Action, q.Yes, q.PlanID = "setup", true, r.PlanID
	if r = f.do(q); r.State != "ok" {
		t.Fatal(r)
	}
	checkRuntimes(f, "1.4.4", "22.24.0")
	after := runtimeLog(f)
	q.PlanID = ""
	if r = f.do(q); r.State != "ok" || runtimeLog(f) != after {
		t.Fatal("not idempotent", r)
	}
	if _, err := os.Stat(filepath.Join(f.p.Home, "unrelated")); !os.IsNotExist(err) {
		t.Fatal("touched base file")
	}
	q.Select = []string{"tool:bun"}
	if r = f.do(q); r.State != "ok" {
		t.Fatal(r)
	}
	checkRuntimes(f, "1.4.5", "22.24.0")
}

func TestChoicesExposeProfilesAndPlanPluginRequirements(t *testing.T) {
	f := newFixture(t)
	write(t, filepath.Join(f.bin, "mise"), switchingMise, 0700)
	f.file("dk.toml", `schema = 1
[optional]
desk={package="brew-cask:example",app="DK Example.app"}
[features.demo]
mode="manage"
version="1.0.0"
[features.readonly]
mode="observe"
`)
	f.file("mise.toml", `[tools]
node="22"
bun="1"
[bootstrap.remote.hosts.alpha]
host="alpha.invalid"
[bootstrap.remote.hosts.beta]
host="beta.invalid"
`)
	f.file("profiles/beta.toml", "[features.demo]\nmode='ignore'\n")
	f.manifest("demo", "1.0.0", "#!/bin/sh\nexit 0\n", `[{"tool":"node","phase":"run","version":"22"}]`)
	lockRuntimes(f, "1.4.4", "22.23.1")
	f.bind()
	c, e := SetupChoices(t.Context(), f.p)
	if e != nil || len(c.Machines) != 2 || len(c.Machines[0].Items) != 4 || len(c.Machines[1].Items) != 3 || c.Machines[0].Items[3].ID != "plugin:demo" {
		t.Fatal(c, e)
	}
	q := Request{Action: "plan", Select: []string{"plugin:demo"}}
	p := f.do(q)
	if p.State != "changes" || len(p.Items) != 4 || find(t, p, "tool:node").State != "pending" || !slices.Equal(find(t, p, "feature:demo").Requires, []string{"tool:node"}) || !q.matchesChoices(p) {
		t.Fatal(p)
	}
	q.Action, q.Yes, q.PlanID = "setup", true, p.PlanID
	if r := f.do(q); r.State != "ok" {
		t.Fatal(r)
	}
	if log := runtimeLog(f); strings.Contains(log, "bun") {
		t.Fatal("extra tool", log)
	}
	s, err := readSelection(f.p)
	if err != nil || len(s.Tools) != 1 || s.Tools["node"].Version != "22.23.1" {
		t.Fatal(s, err)
	}
	q.PlanID = ""
	if r := f.do(q); r.State != "ok" || find(t, r, "feature:demo").Action != "noop" {
		t.Fatal(r)
	}
	p.Items = append(p.Items, Item{ID: "tool:bun"})
	if q.matchesChoices(p) {
		t.Fatal("remote included unrelated tool")
	}
	for _, bad := range []string{"plugin:readonly", "app:unknown", "package:desk", "tool:wrong"} {
		if _, err = Execute(t.Context(), f.p, Request{Action: "setup", Select: []string{bad}, Yes: true}); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestChoicesValidation(t *testing.T) {
	for _, q := range []Request{
		{Select: []string{}}, {Targets: []string{}}, {Targets: []string{"a", "a"}},
		{Targets: []string{"aa"}, Machine: "bb"}, {Targets: []string{"aa"}, All: true},
		{Select: []string{"tool:a", "tool:a"}}, {Select: []string{"app:all"}}, {Select: []string{"plugin:connect"}},
		{Select: []string{"tool:node"}, With: "all"}, {Select: []string{"tool:node"}, Feature: "wiki"},
		{Select: []string{"tool:node,tool:bun"}}, {Select: []string{"app:../../test"}}, {Select: []string{"--all"}},
	} {
		q.Action = "setup"
		if q.Validate() == nil {
			t.Errorf("accepted %+v", q)
		}
	}
}
