package remote

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The remote shell prepends Homebrew to PATH on macOS. Discovery also
// scans the standard prefixes off PATH. Isolate both in a test-only build
// so a developer's mise cannot shadow or conflict with the fixture.
func fleetTestCLI(t *testing.T, dir string) string {
	t.Helper()
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	fixture := write("fixture.go", []byte(`package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dokix2/dk/internal/coretools"
)

func init() {
	home := os.Getenv("HOME")
	layout := &coretools.Native
	dirs := slices.DeleteFunc(filepath.SplitList(os.Getenv("PATH")), func(dir string) bool {
		return dir == layout.Brew+"/bin" || dir == layout.AlternateBrew+"/bin"
	})
	if err := os.Setenv("PATH", strings.Join(dirs, ":")); err != nil {
		panic(err)
	}
	layout.Brew = filepath.Join(home, "brew")
	layout.AlternateBrew = filepath.Join(home, "other-brew")
}
`))
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{filepath.Join(root, "cmd/dk/fixture.go"): fixture}})
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "dk")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-mod=readonly", "-buildvcs=false",
		"-overlay", write("overlay.json", overlay), "-o", binary, "./cmd/dk")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOWORK=off")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(output))
	}
	return binary
}

// TestFleetIntegration exercises the entire CLI (including a real mise
// executable) with three temporary homes. Only the fake SSH transport is on
// PATH. Missing fixtures fail closed instead of invoking the workstation SSH.
func TestFleetIntegration(t *testing.T) {
	dk, mise := os.Getenv("DK_TEST_DK"), os.Getenv("DK_TEST_MISE")
	if dk == "" || mise == "" {
		t.Skip("requires absolute DK_TEST_DK and DK_TEST_MISE paths")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "darwin" {
		dk = fleetTestCLI(t, root)
	}
	bin := filepath.Join(root, "bin")
	repo := filepath.Join(root, "configuration")
	names := []string{"desktop", "laptop", "workstation"}
	for _, d := range []string{bin, filepath.Join(root, "tmp")} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	link := func(exe, dst string) {
		t.Helper()
		if !filepath.IsAbs(exe) {
			t.Fatal("test executable must be absolute")
		}
		if err := os.Symlink(exe, dst); err != nil {
			t.Fatal(err)
		}
	}
	link(mise, filepath.Join(bin, "mise"))
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	link(git, filepath.Join(bin, "git"))
	for _, name := range names {
		dir := filepath.Join(root, name, ".local", "bin")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		link(dk, filepath.Join(dir, "dk"))
		link(mise, filepath.Join(dir, "mise"))
	}

	script(t, filepath.Join(bin, "ssh"), `
while [ "$#" -gt 2 ]; do
    case "$1" in
        -o|-i|-p) shift 2 ;;
        -T) shift ;;
        *) exit 55 ;;
    esac
done
case "$1" in laptop.invalid) machine=laptop ;; desktop.invalid) machine=desktop ;; *) exit 55 ;; esac
root=${0%/bin/ssh}
[ "$HOME" = "$root/workstation" ] && [ -d "$root/$machine/.local/bin" ] || exit 55
printf '%s\n' "$machine" >>"$root/connections"
if [ -e "$root/$machine-offline" ]; then
    echo 'No route to host' >&2
    exit 255
fi
if [ -e "$root/$machine-misrouted" ]; then machine=desktop; fi
if [ -e "$root/$machine-drop-reply" ]; then
    /usr/bin/env -i HOME="$root/$machine" PATH="$root/bin" TMPDIR="$root/tmp" USER=fixture /bin/sh -c "$2" >/dev/null
    exit 255
fi
exec /usr/bin/env -i HOME="$root/$machine" PATH="$root/bin" TMPDIR="$root/tmp" USER=fixture /bin/sh -c "$2"`)

	run := func(machine, exe string, code int, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir = root
		cmd.Env = []string{"HOME=" + filepath.Join(root, machine), "PATH=" + bin, "TMPDIR=" + filepath.Join(root, "tmp"),
			"USER=fixture", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}
		out, err := cmd.Output()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || ctx.Err() != nil {
			t.Fatalf("%s %v: expected exit %d, got %v: %s", machine, args, code, err, out)
		}
		return string(out)
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	run("workstation", dk, 0, "env", "init", "--machine", "workstation", "--dir", repo)
	write(filepath.Join(repo, "dk.toml"), `schema = 1
[optional]
sample = { package = "brew-cask:dk-local-test", app = "DK Local Test.app", bundle_id = "org.example.fixture" }
`)
	for _, name := range names {
		app := filepath.Join(root, name, "Applications", "DK Local Test.app", "Contents")
		if err := os.MkdirAll(filepath.Join(app, "MacOS"), 0700); err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(app, "Info.plist"), `<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>org.example.fixture</string><key>CFBundleExecutable</key><string>test</string></dict></plist>`)
		script(t, filepath.Join(app, "MacOS", "test"), "exit 19")
	}
	config := filepath.Join(repo, "mise.toml")
	base := read(config) + `
[bootstrap.remote.hosts.laptop]
host = "laptop.invalid"
[bootstrap.remote.hosts.desktop]
host = "desktop.invalid"
[bootstrap.files."~/dk-fixture.txt"]
mode = "0600"
`
	commit := func(content string) {
		t.Helper()
		write(config, base+"content = \""+content+"\"\n")
		run("workstation", git, 0, "-C", repo, "add", ".")
		run("workstation", git, 0, "-C", repo, "-c", "user.email=dk@example.invalid", "-c", "user.name=Fixture", "-c", "core.hooksPath=/dev/null", "commit", "-m", "fixture")
	}
	commit("first")
	for _, name := range names {
		run(name, dk, 0, "env", "bind", "--dir", repo, "--machine", name)
	}

	type report struct {
		Scope, Action, Machine, State, Reason, Revision string
		Selected                                        []string
		Plan                                            string `json:"plan_id"`
		Results                                         []report
		Only                                            bool
		Optional                                        []struct {
			Name     string
			Selected bool
		}
	}
	all := func(code int, action string, flags ...string) report {
		t.Helper()
		s := run("workstation", dk, code, append([]string{action, "--all", "--json"}, flags...)...)
		var r report
		if err := json.Unmarshal([]byte(s), &r); err != nil || r.Scope != "fleet" || len(r.Results) != 3 || r.Plan == "" {
			t.Fatalf("invalid fleet response %s", s)
		}
		for i, v := range r.Results {
			if v.Machine != names[i] || v.Revision != r.Revision || v.Action != action || v.Scope != "local" || len(v.Results) != 0 {
				t.Fatalf("unexpected machine row %+v", v)
			}
		}
		return r
	}
	plan := all(0, "plan")
	if plan.State != "changes" || plan.Plan != all(0, "plan").Plan {
		t.Fatal("plan identity unstable")
	}
	if n := strings.Count(read(filepath.Join(root, "connections")), "\n"); n != 4 {
		t.Fatalf("two plans opened %d remote connections", n)
	}
	// Reading the menu is local. Only the selected hosts may be contacted,
	// including when the user approves a reviewed plan or a target is offline.
	connections := filepath.Join(root, "connections")
	before := read(connections)
	run("workstation", dk, 0, "env", "choices", "--json")
	run("workstation", dk, 0, "connect", "--request", `{"jsonrpc":"2.0","method":"machine.list","id":1}`)
	run("workstation", dk, 0, "connect", "--request", `{"jsonrpc":"2.0","method":"setup.choices","id":2}`)
	run("workstation", dk, 1, "plan", "--machines", "unknown,desktop", "--select", "app:sample")
	if read(connections) != before {
		t.Fatal("unrequested SSH during validation")
	}
	subset := func(code int, action string, extra ...string) report {
		t.Helper()
		args := append([]string{action, "--json", "--machines", "workstation,desktop", "--select", "app:sample"}, extra...)
		s := run("workstation", dk, code, args...)
		var r report
		if err := json.Unmarshal([]byte(s), &r); err != nil || len(r.Results) != 2 || r.Results[0].Machine != "desktop" || r.Results[1].Machine != "workstation" {
			t.Fatal(s, err)
		}
		return r
	}
	picked := subset(0, "plan")
	for _, row := range picked.Results {
		if len(row.Selected) != 1 || row.Selected[0] != "app:sample" {
			t.Fatal(row)
		}
	}
	subset(0, "setup", "--yes", "--plan-id", picked.Plan)
	write(filepath.Join(root, "desktop-offline"), "")
	if r := subset(2, "plan"); r.State != "partial" || r.Results[0].Reason != "offline" || r.Results[1].State != "ok" {
		t.Fatal(r)
	}
	if err := os.Remove(filepath.Join(root, "desktop-offline")); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimPrefix(read(connections), before); got != "desktop\ndesktop\ndesktop\ndesktop\n" {
		t.Fatal("selected targets", got)
	}
	before = read(connections)
	rpcSubset := func(method string, approval string) report {
		t.Helper()
		params := map[string]any{"machines": []string{"desktop", "workstation"}, "items": []string{"app:sample"}}
		if approval != "" {
			params["approved"], params["plan_id"] = true, approval
		}
		req, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params, "id": 3})
		raw := run("workstation", dk, 0, "connect", "--request", string(req))
		var reply struct{ Result report }
		if err := json.Unmarshal([]byte(raw), &reply); err != nil || len(reply.Result.Results) != 2 || reply.Result.Plan != picked.Plan {
			t.Fatal(raw, err)
		}
		return reply.Result
	}
	if rpcSubset("env.plan", "").State != "ok" || rpcSubset("env.apply", picked.Plan).State != "ok" {
		t.Fatal("RPC did not preserve the CLI plan")
	}
	if got := strings.TrimPrefix(read(connections), before); got != "desktop\ndesktop\ndesktop\n" {
		t.Fatal("unexpected RPC SSH calls", got)
	}
	review := all(0, "plan", "--only", "sample")
	if review.State != "ok" || review.Plan == plan.Plan {
		t.Fatal("package-only request included base files", review)
	}
	for _, row := range review.Results {
		if !row.Only || len(row.Optional) != 1 || !row.Optional[0].Selected || row.Optional[0].Name != "sample" {
			t.Fatal("selection lost across SSH", row)
		}
	}
	if r := all(0, "setup", "--only", "all", "--yes", "--plan-id", review.Plan); r.State != "ok" {
		t.Fatal(r)
	}
	run("workstation", dk, 1, "setup", "--all", "--with", "sample", "--yes", "--plan-id", review.Plan)
	failSetup := func(scenario, reason string) {
		t.Helper()
		marker := filepath.Join(root, "laptop-"+scenario)
		write(marker, "")
		s := run("workstation", dk, 2, "setup", "--machine", "laptop", "--yes", "--json")
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
		var row report
		if err := json.Unmarshal([]byte(s), &row); err != nil || row.Reason != reason || row.State != "partial" {
			t.Fatalf("%s: expected %s, got %s", scenario, reason, s)
		}
	}
	failSetup("misrouted", "wrong_machine")
	if all(0, "setup").State != "changes" {
		t.Fatal("unexpected preview")
	}
	file := func(name string) string { return filepath.Join(root, name, "dk-fixture.txt") }
	for _, name := range names {
		if _, err := os.Stat(file(name)); !os.IsNotExist(err) {
			t.Fatal("preview modified target")
		}
	}
	applied := all(0, "setup", "--yes", "--plan-id", plan.Plan)
	if applied.Plan != plan.Plan || applied.State != "ok" || all(0, "plan").State != "ok" {
		t.Fatal("first setup not converged")
	}
	for _, name := range names {
		if read(file(name)) != "first" {
			t.Fatal("first revision absent")
		}
	}

	commit("second")
	if all(0, "plan", "--revision", plan.Revision).State != "ok" {
		t.Fatal("remote ignored pinned revision")
	}
	plan = all(0, "plan")
	write(file("laptop"), "edited")
	run("workstation", dk, 1, "setup", "--all", "--yes", "--plan-id", plan.Plan)
	if read(file("workstation")) != "first" || read(file("desktop")) != "first" {
		t.Fatal("stale fleet plan applied")
	}
	r := all(2, "setup", "--yes")
	if r.Results[1].State != "partial" || read(file("laptop")) != "edited" || read(file("workstation")) != "second" || read(file("desktop")) != "second" {
		t.Fatal("local conflict blocked other machines or changed an edit")
	}
	write(file("laptop"), "first")
	failSetup("drop-reply", "ssh_failed")
	if read(file("laptop")) != "second" {
		t.Fatal("reply-loss fixture never applied")
	}
	if all(0, "setup", "--yes").State != "ok" || read(file("laptop")) != "second" || all(0, "plan").State != "ok" {
		t.Fatal("retry failed to converge")
	}
	write(filepath.Join(root, "laptop-offline"), "")
	r = all(2, "status")
	if r.Results[1].Reason != "offline" || r.Results[0].State != "ok" || r.Results[2].State != "ok" {
		t.Fatal("unexpected offline handling")
	}

	// Mutate two isolated homes through RPC with the third still offline.
	// Losing a reviewed target must stop this approval before either write.
	commit("third")
	before = read(connections)
	preview := func() report {
		t.Helper()
		raw := run("workstation", dk, 0, "plan", "--machines", "workstation,desktop", "--json")
		var plan report
		if err := json.Unmarshal([]byte(raw), &plan); err != nil || plan.State != "changes" || len(plan.Results) != 2 || len(plan.Plan) != 64 {
			t.Fatal(raw, err)
		}
		return plan
	}
	applyRPC := func(id string, wantRejection bool) {
		t.Helper()
		req := `{"jsonrpc":"2.0","id":7,"method":"env.apply","params":{"machines":["desktop","workstation"],"base":true,"approved":true,"plan_id":"` + id + `"}}`
		raw := run("workstation", dk, 0, "connect", "--request", req)
		var reply struct {
			Result report
			Error  *struct{ Data string }
		}
		if err := json.Unmarshal([]byte(raw), &reply); err != nil {
			t.Fatal(err)
		}
		if wantRejection {
			if reply.Error == nil || reply.Error.Data != "plan_changed" {
				t.Fatal("accepted stale fleet approval", raw)
			}
		} else if reply.Error != nil || reply.Result.State != "ok" || reply.Result.Plan != id {
			t.Fatal("failed RPC application", raw)
		}
	}
	plan = preview()
	marker := filepath.Join(root, "desktop-offline")
	write(marker, "")
	applyRPC(plan.Plan, true)
	if read(file("workstation")) != "second" || read(file("desktop")) != "second" {
		t.Fatal("changed a host on failed review")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	applyRPC(preview().Plan, false)
	if read(file("workstation")) != "third" || read(file("desktop")) != "third" || read(file("laptop")) != "second" {
		t.Fatal("expected only the two selected targets to advance")
	}
	if got := strings.TrimPrefix(read(connections), before); strings.Contains(got, "laptop") || strings.Count(got, "desktop\n") != 5 {
		t.Fatal("unexpected connections during retry", got)
	}

	t.Run("plugin dependencies", func(t *testing.T) {
		// The environment owns dashboard, while each machine owns its
		// registered marketplace and the selected provider releases.
		market, err := filepath.Abs("../../../examples/dependencies")
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			run(name, dk, 0, "marketplace", "add", "demo", market, "--yes")
		}
		run("desktop", dk, 0, "plugin", "install", "demo/greet", "--yes")
		dir := filepath.Join(repo, "features", "dashboard")
		if err = os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		body := "#!/bin/sh\nset -eu\nexec \"$DK_EXECUTABLE\" message \"$@\"\n"
		write(filepath.Join(dir, "run"), body)
		write(filepath.Join(dir, "manifest.json"), fmt.Sprintf(`{
          "schema":2,"id":"dashboard","version":"1.0.0","protocol":1,
          "platforms":{%q:{"source":"run","sha256":"%x"}},
          "requires_plugins":[{"id":"message","from":"marketplace","exact":"1.0.0"}]
        }`, runtime.GOOS+"-"+runtime.GOARCH, sha256.Sum256([]byte(body))))
		dkConfig := filepath.Join(repo, "dk.toml")
		write(dkConfig, read(dkConfig)+"\n[features.dashboard]\nmode='manage'\nversion='1.0.0'\n")
		commit("fourth")
		const selection = "plugin:dashboard"
		blocked := all(2, "plan", "--select", selection)
		if blocked.Results[1].Reason != "offline" {
			t.Fatal(blocked)
		}
		run("workstation", dk, 1, "setup", "--all", "--select", selection, "--yes", "--plan-id", blocked.Plan)
		for _, name := range names {
			run(name, dk, 1, "dashboard")
		}
		if err = os.Remove(filepath.Join(root, "laptop-offline")); err != nil {
			t.Fatal(err)
		}
		// The interrupted host has installed the entire graph, but the
		// controller cannot infer success until it reads active records.
		lost := filepath.Join(root, "laptop-drop-reply")
		write(lost, "")
		partial := all(2, "setup", "--select", selection, "--yes")
		if partial.Results[1].Reason != "ssh_failed" || partial.Results[0].State != "ok" || partial.Results[2].State != "ok" {
			t.Fatal(partial)
		}
		if err = os.Remove(lost); err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			run(name, dk, 0, "marketplace", "remove", "demo", "--yes")
			if out := run(name, dk, 0, "dashboard", "Ada"); out != "Hello, Ada!\n" {
				t.Fatalf("%s: %q", name, out)
			}
			if why := run(name, dk, 0, "plugin", "why", "greet", "--json"); !strings.Contains(why, `["plugin:dashboard","plugin:message","plugin:greet"]`) || strings.Contains(why, root) {
				t.Fatal(why)
			}
			run(name, dk, 2, "plugin", "remove", "greet", "--yes")
			run(name, dk, 1, "mark")
		}
		if retry := all(0, "setup", "--select", selection, "--yes"); retry.State != "ok" {
			t.Fatal(retry)
		}
		if read(file("laptop")) != "second" || read(file("desktop")) != "third" || read(file("workstation")) != "third" {
			t.Fatal("narrow apply modified an unrelated file")
		}
	})
}
