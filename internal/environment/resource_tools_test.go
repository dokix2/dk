package environment

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A registered launch must follow compatible switches via the selected
// runtime, and hold an incompatible one until the last consumer detaches.
func TestResourceManagedRuntime(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "charts")
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", bin, "../cli/testdata/manager")
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	code, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"22.23.1", "22"} {
		t.Run(want, func(t *testing.T) {
			f := newFixture(t)
			write(t, filepath.Join(f.bin, "mise"), switchingMise, 0700)
			f.file("dk.toml", "schema=1\n[features.charts]\nmode='manage'\nversion='1.0.0'\n")
			f.manifest("charts", "1.0.0", string(code), "[]")
			const manifest = "features/charts/manifest.json"
			data, err := os.ReadFile(filepath.Join(f.dir, manifest))
			if err != nil {
				t.Fatal(err)
			}
			f.file(manifest, strings.Replace(string(data), `{"id"`, `{"schema":3,"capabilities":{"resources":1},"requires_plugins":[],"id"`, 1))
			f.file("mise.toml", "[tools]\nnode='22'\nbun='1'\n")
			lockRuntimes(f, "1.4.4", "22.23.1")
			f.bind()
			if r := f.do(Request{Action: "setup", Yes: true, Select: []string{"plugin:charts"}}); r.State != "ok" {
				t.Fatal(r)
			}

			source := filepath.Join(f.p.Home, "documents")
			write(t, filepath.Join(source, "chart.json"), `{"version":"1.0.0","note":"test","plugins":[],"tools":[{"tool":"node","phase":"run","version":"`+want+`"}],"launch":{"tool":"node","args":["--version"]}}`, 0600)
			svc := ResourceService{Paths: f.p, Version: "dev"}
			q := ResourceRequest{Manager: "charts", Action: "install", Item: "chart/summary", From: source, Targets: []string{"dark"}}
			run := func(id string) ResourceReport {
				t.Helper()
				r, err := svc.Execute(t.Context(), q, id != "", id)
				if err != nil {
					t.Fatal(err, r)
				}
				return r
			}
			plan := run("")
			if !plan.CanApply || find(t, Report{Items: plan.Dependencies}, "tool:node").Action != "install" {
				t.Fatalf("unexpected selection: %+v", plan)
			}
			for _, item := range plan.Dependencies {
				if item.Action == "install" && item.ID != "tool:node" {
					t.Fatal("unrelated install", item.ID)
				}
			}
			if _, err := os.Stat(filepath.Join(f.p.Home, "log")); !os.IsNotExist(err) {
				t.Fatal("install during preview", err)
			}
			if r := run(plan.PlanID); r.State != "ok" || runtimeLog(f) != "install node@22.23.1\n" {
				t.Fatal(r)
			}
			s, err := loadResources(f.p)
			if err != nil || len(s.Active) != 1 {
				t.Fatal(err, s)
			}
			var ref string
			for _, r := range s.Active {
				ref = r.Link.Reference
			}
			check := func(version string) {
				t.Helper()
				var out bytes.Buffer
				if status, err := InvokeResource(t.Context(), f.p, ref, nil, &out, io.Discard); err != nil || status != 0 || strings.TrimSpace(out.String()) != version {
					t.Fatal(status, err, out.String())
				}
			}
			check("22.23.1")
			q.Action = "sync"
			q.From = ""
			if r := run(""); r.State != "ok" || len(r.Items) != 1 || r.Items[0].Action != "noop" {
				t.Fatal(r)
			}
			lockRuntimes(f, "1.4.4", "22.24.0")
			switchNode := Request{Action: "plan", Select: []string{"tool:node"}}
			change := f.do(switchNode)
			if want == "22.23.1" {
				if change.State != "partial" || !strings.HasPrefix(find(t, change, "tool:node").Reason, "runtime_in_use:") {
					t.Fatal("incompatible switch", change)
				}
				if r := run(""); r.State != "partial" || r.CanApply {
					t.Fatal("sync allowed incompatible switch", r)
				}
				check("22.23.1")
				q.Action = "remove"
				removal := run("")
				if !removal.CanApply || run(removal.PlanID).State != "ok" {
					t.Fatal(removal)
				}
				if _, err := InvokeResource(t.Context(), f.p, ref, nil, io.Discard, io.Discard); err == nil {
					t.Fatal("still active")
				}
				change = f.do(switchNode)
			}
			if change.State != "changes" || find(t, change, "tool:node").Action != "upgrade" {
				t.Fatal(change)
			}
			switchNode.Action, switchNode.Yes, switchNode.PlanID = "setup", true, change.PlanID
			if r := f.do(switchNode); r.State != "ok" {
				t.Fatal(r)
			}
			if want == "22" {
				check("22.24.0")
				if r := run(""); r.State != "ok" {
					t.Fatal(r)
				}
			}
			if log := runtimeLog(f); log != "install node@22.23.1\ninstall node@22.24.0\nremove node@22.23.1\n" {
				t.Fatal(log)
			}
		})
	}
}
