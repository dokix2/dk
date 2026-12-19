package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const rev = "0123456789abcdef0123456789abcdef01234567"

func script(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+body+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func fake(t *testing.T, body string) Client {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("TMPDIR", root)
	t.Setenv("PATH", filepath.Join(root, "bin")+":/usr/bin:/bin")
	return Client{
		Mise:      script(t, filepath.Join(root, "bin", "mise"), body),
		Inventory: map[string]Host{"test": {Host: "node.invalid"}},
	}
}

func TestRunRequest(t *testing.T) {
	t.Setenv("MISE_CONFIG_FILE", "dont-send-me")
	t.Setenv("GITHUB_TOKEN", "dont-send-me")
	t.Setenv("SSH_AUTH_SOCK", "/test/agent")
	c := fake(t, `
[ "${GITHUB_TOKEN:-}" = "" ] && [ "${MISE_CONFIG_FILE:-}" = "" ] || exit 1
[ "$MISE_NO_CONFIG" = 1 ] && [ "$MISE_NO_HOOKS" = 1 ] && [ "$SSH_AUTH_SOCK" = /test/agent ] || exit 1
printf '%s\n' "$@" >"$HOME/args"
echo '{"schema":1,"machine":"test","revision":"`+rev+`","action":"setup"}'
exit 2`)
	key := filepath.Join(os.Getenv("HOME"), "test key")
	if err := os.WriteFile(key, []byte("not a real key"), 0600); err != nil {
		t.Fatal(err)
	}
	c.Inventory["test"] = Host{Host: "node.invalid", User: "u", Port: 2200, IdentityFile: "~/test key"}
	result, err := c.Run(t.Context(), "test", Request{Action: "setup", Feature: "sample", Revision: rev, PlanID: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", Yes: true})
	if err != nil || result.ExitCode != 2 || !json.Valid(result.JSON) {
		t.Fatalf("unexpected response %q %v", result.JSON, err)
	}
	data, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), "args"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"bootstrap\nremote\nexec\n--host\nu@node.invalid\n",
		"--port\n2200\n--identity-file\n" + key + "\n",
		"StrictHostKeyChecking=yes\n", "BatchMode=yes\n", "ForwardAgent=no\n",
		"dk-remote\nsetup\nsample\n--json\n--local\n--expect-machine\ntest\n--revision\n" + rev + "\n--plan-id\n0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n--yes\n",
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing arguments %q in %s", want, data)
		}
	}
	if strings.Contains(string(data), "--all") {
		t.Error("recursion into fleet")
	}
}

func TestRunRejectBeforeExecution(t *testing.T) {
	c := fake(t, `touch "$HOME/contacted"`)
	for _, h := range []Host{
		{}, {Host: "-oProxyCommand=id"}, {Host: "bad;host"},
		{Host: "test", User: "someone@else"}, {Host: "test", Port: 65536},
		{Host: "test", IdentityFile: "relative"}, {Host: "test", IdentityFile: "~/missing"},
	} {
		c.Inventory["test"] = h
		_, err := c.Run(t.Context(), "test", Request{Action: "status", Revision: rev})
		if Code(err) != "invalid_inventory" && Code(err) != "identity_unavailable" {
			t.Errorf("host %#v: %v", h, err)
		}
	}
	c.Inventory["test"] = Host{Host: "node.invalid"}
	for _, r := range []Request{
		{Action: "plan", Revision: "main"},
		{Action: "status", Revision: rev, Yes: true},
		{Action: "status", Revision: rev, PlanID: "deadbeef"},
		{Action: "status", Revision: rev, Feature: "--all"},
		{Action: "setup", Revision: rev, Only: true},
		{Action: "setup", Revision: rev, With: "a,b;echo"},
		{Action: "setup", Revision: rev, With: "--all"},
		{Action: "setup", Revision: rev, Select: []string{"tool:node;echo"}},
		{Action: "setup", Revision: rev, Select: []string{"app:one,app:two"}},
		{Action: "setup", Revision: rev, Select: []string{"plugin:demo"}, With: "all"},
		{Action: "setup", Revision: rev, Select: []string{}},
		{Action: "setup", Revision: rev, With: "editor", Feature: "sample"},
		{Action: "setup", Revision: rev, PlanID: "$(id)"},
		{Action: "setup", Revision: rev, Feature: "f;echo"},
		{Action: "shell", Revision: rev},
	} {
		_, err := c.Run(t.Context(), "test", r)
		if Code(err) != "invalid_request" {
			t.Errorf("request %#v: %v", r, err)
		}
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), "contacted")); !os.IsNotExist(err) {
		t.Fatal("invalid inputs invoked mise")
	}
}

func TestRunFailureBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"corrupt", "echo not-json", "protocol"},
		{"wrong-machine", `echo '{"schema":1,"action":"status","machine":"rogue","revision":"` + rev + `"}'`, "protocol"},
		{"wrong-revision", `echo '{"schema":1,"action":"status","machine":"test","revision":"stale"}'`, "protocol"},
		{"unsupported-schema", `echo '{"schema":2,"action":"status","machine":"test","revision":"` + rev + `"}'`, "protocol"},
		{"wrong-action", `echo '{"schema":1,"action":"setup","machine":"test","revision":"` + rev + `"}'`, "protocol"},
		{"extra-json", `echo '{"schema":1,"action":"status","machine":"test","revision":"` + rev + `"}{}'`, "protocol"},
		{"untrusted-plan", `echo '{"schema":1,"action":"status","machine":"test","revision":"` + rev + `","plan_id":"unknown"}'`, "protocol"},
		{"too-large", "head -c 1048577 /dev/zero; sleep 10", "output_limit"},
		{"no-dk", "exit 127", "dk_missing"},
		{"unavailable", "exit 126", "dk_unavailable"},
		{"failed", "exit 1", "remote_failed"},
		{"dns", "echo 'Could not resolve hostname' >&2; exit 255", "dns_failed"},
		{"offline", "echo 'No route to host' >&2; exit 255", "offline"},
		{"refused", "echo 'Connection refused' >&2; exit 255", "connection_refused"},
		{"agent", "echo 'agent refused operation, Permission denied' >&2; exit 255", "identity_unavailable"},
		{"auth", "echo 'Permission denied' >&2; exit 255", "unauthorized"},
		{"host-key", "echo 'Host key verification failed' >&2; exit 255", "host_key"},
		{"lost", "echo 'Connection closed' >&2; exit 255", "ssh_failed"},
		{"stderr-too-large", "head -c 1048577 /dev/zero >&2; echo 'Permission denied' >&2; exit 255", "ssh_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := fake(t, "echo fake-secret >&2\n"+tc.body)
			r, err := c.Run(t.Context(), "test", Request{Action: "status", Revision: rev})
			if Code(err) != tc.want || len(r.JSON) != 0 || strings.Contains(fmt.Sprint(err), "fake-secret") {
				t.Errorf("got %s,%v, want %s", r.JSON, err, tc.want)
			}
		})
	}
}

func TestCancelStopsLocalChild(t *testing.T) {
	c := fake(t, `sleep 60 &
echo $! >"$HOME/pid"
wait`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := c.Run(ctx, "test", Request{Action: "plan", Revision: rev}); done <- err }()
	pidFile := filepath.Join(os.Getenv("HOME"), "pid")
	var pid int
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		data, err := os.ReadFile(pidFile)
		if err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
			if pid > 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid <= 0 {
		t.Fatal("test child did not start")
	}
	cancel()
	if err := <-done; Code(err) != "canceled" {
		t.Errorf("cancellation: %v", err)
	}
	requireStopped(t, pid)
}

func TestExitedMiseCleansUpLocalChildren(t *testing.T) {
	for _, tc := range []struct {
		name, script, want string
	}{
		{"failed-with-pipes", `sleep 10 & echo $! >"$HOME/pid"; exit 1`, "remote_failed"},
		{"success-with-closed-pipes", `sleep 10 >/dev/null 2>&1 & echo $! >"$HOME/pid"
echo '{"schema":1,"machine":"test","revision":"` + rev + `","action":"status"}'`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := fake(t, tc.script)
			c.Timeout = 5 * time.Second
			_, err := c.Run(t.Context(), "test", Request{Action: "status", Revision: rev})
			if Code(err) != tc.want {
				t.Fatalf("unexpected result: %v", err)
			}
			b, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), "pid"))
			if err != nil {
				t.Fatal(err)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil || pid <= 0 {
				t.Fatal("missing local child")
			}
			requireStopped(t, pid)
		})
	}
}

func requireStopped(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		if status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status"); err == nil && strings.Contains(string(status), "State:\tZ") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("local child survived its wrapper")
}

func TestTimeoutAndMissingMise(t *testing.T) {
	c := fake(t, `exec sleep 60`)
	c.Timeout = 100 * time.Millisecond
	req := Request{Action: "status", Revision: rev}
	if _, err := c.Run(t.Context(), "test", req); Code(err) != "timeout" {
		t.Errorf("timeout: %v", err)
	}
	c.Mise = filepath.Join(os.Getenv("HOME"), "absent")
	if _, err := c.Run(t.Context(), "test", req); Code(err) != "mise_missing" {
		t.Errorf("mise_missing: %v", err)
	}
}
