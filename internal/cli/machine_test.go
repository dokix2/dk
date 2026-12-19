package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/features"
)

// Provide an SSH executable even on minimal Linux systems. Reaching it
// means a local validation or a missing identity unexpectedly triggered I/O.
func forbidSSH(t *testing.T, s sandbox) {
	t.Helper()
	bin := filepath.Join(s.home, ".local/bin/ssh")
	s.write(bin, "#!/bin/sh\n: >\"$HOME/unexpected\"\nexit 17\n")
	if err := os.Chmod(bin, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.absent(filepath.Join(s.home, "unexpected")) })
}

func TestMachineDirectoryUnboundAndCLIParity(t *testing.T) {
	s := newSandbox(t)
	forbidSSH(t, s)
	store := filepath.Join(s.home, ".config/dk/machines.json")
	s.parity("machine.list", nil, "machine", "list")
	if features.ValidCommand("machine") {
		t.Fatal("built-in may be shadowed")
	}
	s.reject("not configured", "env", "machines")
	input := params{"name": "Dev-Box", "host": "build.invalid", "user": "dev", "port": 2222}
	args := []string{"machine", "add", "Dev-Box", "--host", "build.invalid", "--user", "dev", "--port", "2222"}
	plan := s.parity("machine.add", input, args...)
	s.absent(store)
	s.approve("machine.add", input, plan)
	if !strings.Contains(s.run("machine", "list"), "dev@build.invalid:2222") {
		t.Fatal("missing endpoint")
	}
	info, e := os.Stat(store)
	if e != nil || info.Mode().Perm() != 0600 {
		t.Fatal("directory must be private", info, e)
	}
	s.parity("machine.list", nil, "machine", "list")
	s.rejectApproval("machine.add", input, plan)
	if !strings.Contains(s.run(append(args, "--yes")...), "noop") {
		t.Fatal("repeat changed registration")
	}
	again, _ := os.Stat(store)
	if !os.SameFile(info, again) {
		t.Fatal("noop rewrote the registry")
	}
	s.reject("in use", "machine", "add", "Dev-Box", "--host", "changed.invalid", "--yes")
	s.reject("in use", "machine", "add", "dev-box", "--yes")
	s.reject("in use", "machine", "add", "other", "--host", "BUILD.invalid.", "--user", "dev", "--port", "2222", "--yes")
	del := params{"name": "Dev-Box"}
	stale := s.parity("machine.remove", del, "machine", "remove", "Dev-Box")
	r := params{"name": "Dev-Box", "host": "2001:db8::1", "port": 2222, "replace": true}
	edit := []string{"machine", "add", "--host", "2001:db8::1", "Dev-Box", "--port", "2222", "--replace"}
	id := s.parity("machine.add", r, edit...)
	s.run(append(edit, "--yes", "--plan-id", id)...)
	s.rejectApproval("machine.remove", del, stale)
	if !strings.Contains(s.run("machine", "list"), "[2001:db8::1]:2222") {
		t.Fatal("missing IPv6 destination")
	}
	plan = s.parity("machine.remove", del, "machine", "remove", "Dev-Box")
	s.approve("machine.remove", del, plan)
	if !strings.Contains(s.run("machine", "remove", "Dev-Box", "--yes"), "noop") {
		t.Fatal("repeat remove")
	}
	s.absent(filepath.Join(s.home, ".config/dk/environment.json"))
}

func TestMachineDirectoryKeepsSetupAndSSHTargetsSeparate(t *testing.T) {
	s := newSandbox(t)
	forbidSSH(t, s)
	s.run("machine", "add", "independent", "--host", "read-only.invalid", "--yes")
	s.run("machine", "add", "conflict", "--host", "before.invalid", "--yes")
	s.run("machine", "add", "lab", "--host", "lab.invalid", "--yes")
	repo := filepath.Join(s.home, "repo")
	s.run("env", "init", "--dir", repo, "--machine", "workstation")
	s.write(filepath.Join(repo, "mise.toml"), "[bootstrap.remote.hosts.workstation]\nhost='workstation'\n[bootstrap.remote.hosts.conflict]\nhost='after.invalid'\n[bootstrap.remote.hosts.lab]\nhost='lab.invalid'\n[bootstrap.remote.hosts.test]\nhost='test.invalid'\nidentity_file='~/private-identity'\n")
	s.git(repo, "add", ".")
	s.git(repo, "commit", "-qm", "hosts")
	s.run("env", "bind", "--dir", repo, "--machine", "workstation")
	s.parity("env.machines", nil, "env", "machines")
	var managed environment.Machines
	if err := json.Unmarshal(s.rpc("env.machines", nil), &managed); err != nil || !slices.Equal(managed.Names, []string{"conflict", "lab", "test", "workstation"}) {
		t.Fatal(managed, err)
	}
	var d environment.MachineDirectory
	if err := json.Unmarshal(s.rpc("machine.list", nil), &d); err != nil || d.State != "partial" || d.Environment != "bound" || len(d.Entries) != 5 {
		t.Fatal(d, err)
	}
	if d.Entries[0].Conflict != "name_conflict" || d.Entries[2].Source != "both" || d.Entries[1].Source != "registered" {
		t.Fatal(d)
	}
	if _, err := callEnv(t, "machine", "list"); !errors.Is(err, ExitCode(2)) {
		t.Fatal(err)
	}
	// The conflicting name cannot be probed. Both CLI and RPC use the same rule.
	var report environment.MachineReport
	if e := json.Unmarshal(s.rpc("machine.status", params{"name": "conflict"}), &report); e != nil || report.State != "partial" || len(report.Results) != 1 || report.Results[0].Reason != "name_conflict" {
		t.Fatal(report, e)
	}
	if data := s.rpc("machine.list", nil); strings.Contains(string(data), "private-identity") {
		t.Fatal("private key path in public machine list")
	}
	if err := json.Unmarshal(s.rpc("machine.status", params{"name": "test"}), &report); err != nil || len(report.Results) != 1 || report.Results[0].Reason != "identity_unavailable" {
		t.Fatal("missing configured identity must not fall back to a different key", report, err)
	}
	if msg := s.run("machine", "remove", "test", "--yes"); !strings.Contains(msg, "noop") || !strings.Contains(msg, "Still listed by environment") {
		t.Fatal(msg)
	}
	s.reject("in use", "machine", "add", "workstation", "--yes")
	s.reject("in use", "machine", "add", "duplicate", "--host", "lab.invalid", "--yes")
	s.reject("unknown machine", "plan", "--machine", "independent")
	s.run("machine", "remove", "conflict", "--yes")
	for _, want := range []string{"remove", "noop"} {
		var removed environment.MachineChange
		q := params{"name": "lab"}
		id := s.parity("machine.remove", q, "machine", "remove", "lab")
		if err := json.Unmarshal(s.approve("machine.remove", q, id), &removed); err != nil || removed.RetainedBy != "environment" || removed.Action != want {
			t.Fatal(removed, err)
		}
	}
	s.parity("machine.list", nil, "machine", "list")
	if !strings.Contains(s.run("machine", "list"), "after.invalid") {
		t.Fatal("environment entry not restored")
	}
	if s.git(repo, "status", "--porcelain") != "" {
		t.Fatal("modified the environment")
	}
}

func TestMachineRejectInvalidInput(t *testing.T) {
	s := newSandbox(t)
	for _, args := range [][]string{
		{"add", "local"}, {"add", "x", "--host", "-v"}, {"add", "x", "--host", "a@host"},
		{"add", "x", "--user", "one two"}, {"add", "x", "--port", "0"}, {"add", "x", "--port", "65536"},
		{"remove", "x", "--host", "bogus"}, {"add", "x", "--plan-id", "stale"},
		{"list", "x"}, {"status", "unknown"}, {"status", "x", "--all"}, {"status", "--host", "y"},
	} {
		if _, err := callEnv(t, append([]string{"machine"}, args...)...); err == nil {
			t.Error(args)
		}
	}
	for _, p := range []params{{"name": "a/b"}, {"name": "x", "user": "root@host"}, {"name": "x", "port": 0}, {"name": "x", "port": -1}, {"name": "x", "identity_file": "/unwanted"}, {"name": "x", "approved": true}, {"name": "x", "password": "never"}} {
		if r := s.request("machine.add", p); r.Error == nil || r.Error.Code != -32602 {
			t.Errorf("invalid input accepted or wrong error: %v", r.Error)
		}
	}
	s.absent(filepath.Join(s.home, ".config/dk/machines.json"))
}

func TestMachineStatusUsesSavedSSHOnlyOnRequest(t *testing.T) {
	s := newSandbox(t)
	t.Setenv("GH_TOKEN", "not-for-the-remote")
	t.Setenv("DK_TEST_SECRET", "not-for-the-remote")
	ssh := filepath.Join(s.home, "bin/ssh")
	s.write(ssh, `#!/bin/sh
set -eu
test -z "${GH_TOKEN:-}${DK_TEST_SECRET:-}" || exit 12
case "$*" in
  *"-oBatchMode=yes"*"StrictHostKeyChecking=yes"*"UpdateHostKeys=no"*"ForwardAgent=no"*) ;;
  *) exit 13 ;;
esac
while [ "$1" != "--" ]; do
  if [ "$1" = "-l" ]; then test "$2" = dev; fi
  if [ "$1" = "-p" ]; then test "$2" = 2222; fi
  shift
done
echo "$2" >>"$HOME/contacts"
case "$2" in
  build-alias) ;;
  failed.invalid) echo 'error-private-sentinel' >&2; exit 255 ;;
  *) exit 14 ;;
esac
shift 2
test "$*" = '/bin/sh -s -- bootstrap offline' || exit 15
cat >/dev/null
printf 'dk-inspect-1\tbootstrap\tLinux\taarch64\n'
for tool in git gh brew dk mise; do printf 'T\t%s\tabsent\n' "$tool"; done
printf 'G\tunknown\tunknown\nend\n'
`)
	if err := os.Chmod(ssh, 0700); err != nil {
		t.Fatal(err)
	}
	s.run("machine", "add", "lab", "--host", "build-alias", "--port", "2222", "--user", "dev", "--yes")
	s.run("machine", "add", "offline", "--host", "failed.invalid", "--yes")
	s.parity("machine.list", nil, "machine", "list")
	s.parity("machine.status", nil, "machine", "status")
	contacts := filepath.Join(s.home, "contacts")
	s.absent(contacts)
	s.parity("machine.status", params{"name": "lab"}, "machine", "status", "lab")
	if b, e := os.ReadFile(contacts); e != nil || string(b) != "build-alias\nbuild-alias\n" {
		t.Fatal("unexpected SSH contacts", string(b), e)
	}
	stdout, err := callEnv(t, "machine", "status", "--all", "--json")
	if !errors.Is(err, ExitCode(2)) {
		t.Fatal("expected partial", stdout, err)
	}
	for _, b := range []string{stdout, string(s.rpc("machine.status", params{"all": true}))} {
		var m environment.MachineReport
		if err := json.Unmarshal([]byte(b), &m); err != nil || m.State != "partial" || m.Environment != "unbound" || len(m.Results) != 3 ||
			m.Results[0].Platform != "linux-arm64" || m.Results[0].Tools[3].State != "absent" || m.Results[1].Via != "local" ||
			m.Results[2].Reason != "ssh_or_probe_failed" || strings.Contains(b, "error-private-sentinel") {
			t.Fatal("unexpected survey", b, err)
		}
	}
	s.absent(filepath.Join(s.home, ".config/dk/environment.json"))
}

func TestMachineApprovalIncludesEnvironmentAndRejectsNestedChanges(t *testing.T) {
	s := newSandbox(t)
	home := filepath.Join(s.home, "xdg")
	t.Setenv("XDG_CONFIG_HOME", home)
	s.run("machine", "add", "box", "--yes")
	local := filepath.Join(home, "dk/machines.json")
	s.absent(filepath.Join(s.home, ".config/dk/machines.json"))
	if body, e := os.ReadFile(local); e != nil || !strings.Contains(string(body), "box") {
		t.Fatal("expected the XDG configuration file", e)
	}
	q := params{"name": "box"}
	id := s.parity("machine.remove", q, "machine", "remove", "box")
	repo := filepath.Join(s.home, "template")
	s.run("env", "init", "--dir", repo, "--machine", "desk")
	s.write(filepath.Join(repo, "mise.toml"), "[bootstrap.remote.hosts.desk]\nhost='desk'\n[bootstrap.remote.hosts.box]\nhost='box'\n")
	s.git(repo, "add", ".")
	s.git(repo, "commit", "-qm", "shared inventory")
	s.run("env", "bind", "--dir", repo, "--machine", "desk")
	s.rejectApproval("machine.remove", q, id)
	if msg := s.run("machine", "list"); !strings.Contains(msg, "both") {
		t.Fatal(msg)
	}
	id = s.parity("machine.remove", q, "machine", "remove", "box")
	t.Setenv("DK_CALL_PATH", "example")
	t.Setenv("DK_CALL_RELEASE", strings.Repeat("a", 64))
	s.rpc("machine.list", nil)
	r := s.request("machine.remove", params{"name": "box", "plan_id": id, "approved": true})
	if r.Error == nil || r.Error.Kind != "plugin_call_denied" {
		t.Fatal("nested mutation was not blocked", r.Error)
	}
	t.Setenv("DK_CALL_PATH", "@manager")
	if r = s.request("machine.list", nil); r.Error == nil || r.Error.Kind != "plugin_call_denied" {
		t.Fatal("manager reentry was not blocked", r.Error)
	}
	t.Setenv("DK_CALL_PATH", "")
	s.approve("machine.remove", q, id)
	if msg := s.run("machine", "list"); strings.Contains(msg, "both") || !strings.Contains(msg, "environment") {
		t.Fatal(msg)
	}
}
