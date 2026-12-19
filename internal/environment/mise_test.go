package environment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/config"
)

func TestFileRecoveryAndIsolation(t *testing.T) {
	f := newFixture(t)
	f.file("mise.toml", `[bootstrap.files."~/file"]
content="owned"
mode="0600"
[bootstrap.files."~/.config/dk/shared.json"]
content="forbidden"
mode="0600"
[bootstrap.files."~/sym/file"]
content="forbidden"
mode="0600"
`)
	write(t, filepath.Join(f.bin, "mise"), `#!/bin/sh
case "$1 $2" in
"--version ") echo "2026.12.9 test";;
"bootstrap plan")
  if [ -e "$HOME/file" ]; then action=noop; else action=create; fi
  printf '{"resources":[{"id":{"kind":"file","name":"%s/file"},"action":"%s"}]}\n' "$HOME" "$action";;
"bootstrap --only")
  printf owned > "$HOME/file"
  exit 1;;
*) exit 12;;
esac
`, 0700)
	if err := os.Symlink(t.TempDir(), filepath.Join(f.p.Home, "sym")); err != nil {
		t.Fatal(err)
	}
	rev := f.save()
	f.bind()
	r := f.do(Request{Action: "setup", Yes: true})
	if find(t, r, "file:~/file").Reason != "mise_apply_failed" || find(t, r, "file:~/.config/dk/shared.json").Reason != "reserved_path" || find(t, r, "file:~/sym/file").Reason != "unsafe_file" {
		t.Fatal(r)
	}
	if _, err := os.Stat(filepath.Join(f.p.Config, "shared.json")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	// A renderer reporting failure must only have touched its scratch home.
	if _, err := os.Stat(filepath.Join(f.p.Home, "file")); !os.IsNotExist(err) {
		t.Fatal("a failed render affected the destination")
	}
	// Simulate interruption between an atomic publish and writing the receipt.
	write(t, filepath.Join(f.p.Home, "file"), "owned", 0600)
	stamp, err := targetStamp(f.p.Home, filepath.Join(f.p.Home, "file"))
	if err != nil {
		t.Fatal(err)
	}
	pending := map[string]journal{"file:~/file": {Item: "file:~/file", State: "running", Revision: rev, Machine: "alpha", After: stamp.fingerprint()}}
	pending["file:~/other"] = journal{Item: "file:~/other", Revision: rev, Machine: "alpha"}
	if err := config.WriteJSON(pendingPath(f.p), pending); err != nil {
		t.Fatal(err)
	}
	plan := f.do(Request{Action: "plan"})
	if find(t, plan, "file:~/file").Action != "record" {
		t.Fatal(plan)
	}
	r = f.do(Request{Action: "setup", Yes: true, PlanID: plan.PlanID})
	if find(t, r, "file:~/file").Action != "record" {
		t.Fatal(r)
	}
	pending = nil
	if err := config.ReadJSON(pendingPath(f.p), &pending); err != nil || len(pending) != 1 || pending["file:~/other"].Revision != rev {
		t.Fatal("other journal dropped")
	}
	if find(t, f.do(Request{Action: "plan"}), "file:~/file").Action != "noop" {
		t.Fatal("recovery failed")
	}
}
func TestManagedToolProof(t *testing.T) {
	f := newFixture(t)
	f.file("mise.toml", "[tools]\nnode='24'\n")
	f.file("mise.lock", "lockfile_version=2\n[[tools.node]]\nversion='24.7.1'\nspecifiers=['24']\n")
	f.save()
	f.bind()
	exe := filepath.Join(f.p.Home, "installs", "node", "bin", "node")
	write(t, exe, "#!/bin/sh\necho v24.7.1\n", 0700)
	for _, tc := range []struct {
		name, version string
		active        bool
		reason        string
	}{
		{"node", "24.7.1", true, ""}, {"node", "24.6.2", true, "tool_version_mismatch"},
		{"other", "24.7.1", true, "ambiguous_tool"}, {"node", "24.7.1", false, "tool_version_mismatch"},
	} {
		body := fmt.Sprintf(`#!/bin/sh
case "$1" in
--version) echo '2026.12.9 test';;
ls) printf '{"%s":[{"requested_version":"24.7.1","version":"%s","installed":true,"active":%t,"install_path":"%s"}]}';;
which) printf '%%s\n' "$HOME/installs/node/bin/node";;
*) exit 11;;
esac`, tc.name, tc.version, tc.active, filepath.Dir(filepath.Dir(exe)))
		write(t, filepath.Join(f.bin, "mise"), body, 0700)
		it := find(t, f.do(Request{Action: "plan"}), "tool:node")
		if it.Desired != "24.7.1" || it.Reason != tc.reason || it.Reason == "" && it.Path != exe {
			t.Fatalf("%+v: %+v", tc, it)
		}
	}
}
func TestMiseIntegration(t *testing.T) {
	binary := os.Getenv("DK_TEST_MISE")
	if binary == "" {
		t.Skip("requires DK_TEST_MISE")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("use absolute DK_TEST_MISE")
	}
	f := newFixture(t)
	exe := filepath.Join(f.bin, "mise")
	if err := os.Remove(exe); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(binary, exe); err != nil {
		t.Fatal(err)
	}
	f.file("mise.toml", `[bootstrap.files."~/dk-test/file"]
content="hello"
mode="0600"
[dotfiles."~/.demo"]
mode="copy"
source="dotfiles/demo"
`)
	f.file("dotfiles/demo", "a\n")
	// A parent or global mise project must not be allowed to supply settings,
	// tools or hooks when dk applies its own environment.
	write(t, filepath.Join(f.p.Home, "mise.toml"), `[tasks.bootstrap]
run = "touch $HOME/bad"
`, 0600)
	write(t, filepath.Join(f.p.Home, ".config/mise/config.toml"), `[bootstrap.files."~/bad"]
content="bad"
`, 0600)
	f.save()
	f.bind()
	q := Request{Action: "setup", Yes: true}
	preview := f.do(Request{Action: "plan"})
	if preview.State != "changes" {
		t.Fatal(preview)
	}
	if _, err := os.Stat(filepath.Join(f.p.Home, ".demo")); !os.IsNotExist(err) {
		t.Fatal("preview wrote files")
	}
	q.PlanID = preview.PlanID
	if r := f.do(q); r.State != "ok" {
		t.Fatal(r)
	}
	q.PlanID = ""
	if r := f.do(q); r.State != "ok" || find(t, r, "file:~/.demo").Action != "noop" {
		t.Fatal(r)
	}
	f.file("dotfiles/demo", "b\n")
	f.save()
	if r := f.do(q); r.State != "ok" || find(t, r, "file:~/.demo").Action != "update" {
		t.Fatal(r)
	}
	dst := filepath.Join(f.p.Home, ".demo")
	if b, err := os.ReadFile(dst); err != nil || string(b) != "b\n" {
		t.Fatal("copy not updated")
	}
	write(t, dst, "personal\n", 0600)
	r := f.do(q)
	if r.State != "partial" || find(t, r, "file:~/.demo").Reason != "local_edit_or_unmanaged" {
		t.Fatal(r)
	}
	if b, err := os.ReadFile(dst); err != nil || string(b) != "personal\n" {
		t.Fatal("lost local changes")
	}
	if _, err := os.Stat(filepath.Join(f.p.Home, "bad")); !os.IsNotExist(err) {
		t.Fatal("foreign configuration applied")
	}

	if entries, err := os.ReadDir(filepath.Join(f.p.Home, ".local/state/mise/tracked-configs")); err == nil && len(entries) > 0 {
		t.Fatal("temporary mise projects leaked into user state")
	}
	// Real mise, offline and local-only. No release download or user credentials.
	fake := filepath.Join(f.p.Home, "node")
	node := filepath.Join(fake, "bin", "node")
	write(t, node, "#!/bin/sh\necho v24.6.2\n", 0700)
	cmd := exec.CommandContext(t.Context(), binary, "link", "node@24.6.2", fake)
	cmd.Dir = "/"
	cmd.Env = []string{"HOME=" + f.p.Home, "PATH=/usr/bin:/bin", "MISE_OFFLINE=true", "MISE_NO_HOOKS=1", "MISE_NO_CONFIG=1", "MISE_AUTO_INSTALL=false"}
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("link %v %s", err, b)
	}
	f.file("mise.toml", "[tools]\nnode='24'\n")
	for _, v := range []string{"24.7.1", "24.6.2"} {
		f.file("mise.lock", "lockfile_version=2\n[[tools.node]]\nversion='"+v+"'\nbackend='core:node'\nspecifiers=['24']\n")
		f.save()
		it := find(t, f.do(Request{Action: "plan"}), "tool:node")
		if it.Desired != v || v == "24.7.1" && (it.Conflict == nil || it.Action != "hold") || v == "24.6.2" && it.Action != "link" {
			t.Fatalf("%s: %+v", v, it)
		}
	}
	write(t, node, "#!/bin/sh\necho v25.0.0\n", 0700)
	if it := find(t, f.do(Request{Action: "plan"}), "tool:node"); it.Reason != "tool_runtime_mismatch" {
		t.Fatal(it)
	}
}
func TestValidationAndLocking(t *testing.T) {
	for _, q := range []Request{{}, {Action: "setup", PlanID: "bad", Yes: true}, {Action: "setup", All: true, Local: true}, {Action: "status", Feature: "setup"}, {Action: "status", Machine: "-o"}, {Action: "plan", Yes: true}, {Action: "plan", Revision: "HEAD"}, {Action: "setup", Expect: "a"}, {Action: "setup", PlanID: "id"}} {
		if q.Validate() == nil {
			t.Error(q)
		}
	}
	f := newFixture(t)
	rev := f.save()
	f.bind()
	unlock, err := config.Lock(filepath.Join(f.p.State, "environment", "apply.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err = Execute(t.Context(), f.p, Request{Action: "setup", Yes: true}); !errors.Is(err, config.ErrLocked) {
		t.Fatal(err)
	}
	if r := f.do(Request{Action: "status", Revision: rev, Expect: "other", Local: true}); r.State != "partial" || r.Reason != "wrong_machine" {
		t.Fatal(r)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = Execute(ctx, f.p, Request{Action: "plan"}); err == nil {
		t.Fatal("canceled plan")
	}
	if err = config.WriteJSON(receiptsPath(f.p), nil); err != nil {
		t.Fatal(err)
	}
	if _, err = Execute(t.Context(), f.p, Request{Action: "plan"}); err == nil {
		t.Fatal("corrupt record")
	}
}
func TestRemotePartial(t *testing.T) {
	f := newFixture(t)
	f.file("mise.toml", "[bootstrap.remote.hosts.alpha]\nhost='alpha.invalid'\n[bootstrap.remote.hosts.b]\nhost='b.invalid'\n[bootstrap.remote.hosts.c]\nhost='c.invalid'\n")
	rev := f.save()
	f.bind()
	row := newReport("status")
	row.Revision = rev
	row.Machine = "b"
	row.PlanID = strings.Repeat("a", 64)
	data, _ := json.Marshal(row)
	write(t, filepath.Join(f.bin, "mise"), fmt.Sprintf(`#!/bin/sh
case "$*" in
--version) echo 2026.12.9;;
*b.invalid*) echo '%s';;
*) exit 255;;
esac`, data), 0700)
	r := f.do(Request{Action: "status", All: true})
	if r.State != "partial" || len(r.Results) != 3 || r.Results[0].Machine != "alpha" || r.Results[1].State != "ok" || r.Results[2].State != "partial" {
		t.Fatalf("%+v", r)
	}
}
