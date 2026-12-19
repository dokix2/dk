package platform

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestRunOutputBoundedAndPrivate(t *testing.T) {
	dir := t.TempDir()
	env := []string{"PATH=/usr/bin:/bin", "DK_TEST=expected"}
	for _, tc := range []struct {
		name   string
		script string
		limit  int
		want   string
		fail   bool
	}{
		{"exact", `printf "$DK_TEST"; printf 'private stderr' >&2`, 8, "expected", false},
		{"none", `printf 'private stderr' >&2`, 0, "", false},
		{"one-over", `printf "$DK_TEST"; printf '!'`, 8, "", true},
		{"large-pipe", `head -c 1048576 /dev/zero`, 4096, "", true},
		{"private", `echo private-stdout; echo private-stderr >&2; exit 17`, 100, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := Run(t.Context(), 5*time.Second, tc.limit, dir, env, "/bin/sh", "-c", tc.script)
			if (err != nil) != tc.fail || string(data) != tc.want {
				t.Fatalf("output bytes=%d error=%v", len(data), err)
			}
			if err != nil && strings.Contains(err.Error(), "private") {
				t.Fatalf("leaked output %q", err)
			}
		})
	}
}

func TestRunUsesSelectedWorkingDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "input"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := Run(t.Context(), 5*time.Second, 16, dir, []string{"PATH=/usr/bin:/bin"}, "/bin/cat", "input")
	if err != nil || !bytes.Equal(out, []byte("fixture")) {
		t.Fatalf("output=%q err=%v", out, err)
	}
}

func TestRunInputBoundedRoundTrip(t *testing.T) {
	data := bytes.Repeat([]byte("one\ntwo\x00three\n"), 16384)
	dir := t.TempDir()
	for _, limit := range []int{len(data), len(data) - 1, -1} {
		out, err := RunInput(t.Context(), 5*time.Second, limit, dir, []string{}, bytes.NewReader(data), "/bin/cat")
		if limit == len(data) {
			if err != nil || !bytes.Equal(out, data) {
				t.Fatalf("round trip returned %d bytes: %v", len(out), err)
			}
		} else if err == nil || len(out) != 0 {
			t.Fatalf("unexpected data at limit %d", limit)
		}
	}
}

func TestRunGroupRejectsCallerGroup(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", "exit 0")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: syscall.Getpgrp()}
	if err := RunGroup(cmd); err == nil || cmd.Process != nil {
		t.Fatal("one-shot command started with a caller-specified process group")
	}
}

func TestRunGroupReapsAfterLeaderExit(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		code         int
	}{
		{"inherited-streams", "sleep 10 & echo $! > pid; printf result; exit 0", 0},
		{"closed-streams", "sleep 10 >/dev/null 2>&1 & echo $! > pid; printf result; exit 0", 0},
		{"failed-wrapper", "sleep 10 & echo $! > pid; printf result; exit 17", 17},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", tc.script)
			cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin"}
			var output bytes.Buffer
			cmd.Stdout = &output
			err := RunGroup(cmd)
			var exit *exec.ExitError
			if tc.code == 0 && err != nil || tc.code != 0 && (!errors.As(err, &exit) || exit.ExitCode() != tc.code) {
				t.Fatalf("exit: %v", err)
			}
			if output.String() != "result" {
				t.Fatalf("lost output: %q", output.String())
			}
			b, err := os.ReadFile(filepath.Join(dir, "pid"))
			if err != nil {
				t.Fatal(err)
			}
			pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
			assertChildStopped(t, pid)
		})
	}
}

func TestGroupLeaderExitedBeforeObservation(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", "sleep 10 & echo $! > pid; exit 0")
	cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Force the race where a Darwin process exits before the kqueue watch
	// can be registered. Getpgid returns ESRCH for an unreaped zombie.
	if runtime.GOOS == "darwin" {
		for deadline := time.Now().Add(3 * time.Second); ; {
			if _, err := syscall.Getpgid(cmd.Process.Pid); err == syscall.ESRCH {
				break
			}
			if time.Now().After(deadline) {
				t.Error("leader did not exit")
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	err := finishGroup(cmd.Process.Pid)
	if wait := cmd.Wait(); err != nil || wait != nil {
		t.Fatalf("finish=%v wait=%v", err, wait)
	}
	data, err := os.ReadFile(filepath.Join(dir, "pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	assertChildStopped(t, pid)
}

func TestForegroundKeepsIntendedChild(t *testing.T) {
	dir := t.TempDir()
	env := []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}
	const script = `(sleep 0.2; echo done >"$HOME/done") </dev/null >/dev/null 2>&1 & exit 0`
	code, err := Foreground(t.Context(), "/bin/sh", []string{"-c", script}, env, nil, nil, nil)
	if code != 0 || err != nil {
		t.Fatalf("foreground: %d %v", code, err)
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if b, _ := os.ReadFile(filepath.Join(dir, "done")); string(b) == "done\n" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("foreground child did not complete")
}

func TestRunCancellationAndDeadline(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if out, err := Run(ctx, time.Second, 10, dir, nil, "/bin/sh", "-c", "touch invoked"); !errors.Is(err, context.Canceled) || len(out) != 0 {
		t.Fatalf("canceled before start: out=%q err=%v", out, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "invoked")); !os.IsNotExist(err) {
		t.Fatal("canceled command ran")
	}
	if out, err := Run(t.Context(), 100*time.Millisecond, 10, dir, []string{"PATH=/usr/bin:/bin"}, "/bin/sh", "-c", "echo before; exec sleep 60"); !errors.Is(err, context.DeadlineExceeded) || len(out) != 0 {
		t.Fatalf("deadline: out=%q err=%v", out, err)
	}
}

func TestRunCancellationReapsChildren(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := Run(ctx, 10*time.Second, 10, dir, []string{"PATH=/usr/bin:/bin"}, "/bin/sh", "-c", `sleep 60 & echo "$!" > pid; wait`)
		done <- err
	}()
	var pid int
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		data, _ := os.ReadFile(filepath.Join(dir, "pid"))
		pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		if pid > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid > 0 {
		group, gerr := syscall.Getpgid(pid)
		session, serr := unix.Getsid(pid)
		if gerr != nil || serr != nil || group == syscall.Getpgrp() || group != session {
			t.Error("one-shot command did not isolate its group from the caller's session")
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel failed %v", err)
	}
	assertChildStopped(t, pid)
}

func assertChildStopped(t *testing.T, pid int) {
	t.Helper()
	if pid <= 0 {
		t.Fatal("no test child pid")
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		// In Linux containers PID 1 may take longer to reap an exited child.
		if status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status"); err == nil && bytes.Contains(status, []byte("State:\tZ")) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("child running after one-shot command")
}

func TestPathsForAndLookup(t *testing.T) {
	home := t.TempDir()
	name := "dk-paths-for-test"
	first := filepath.Join(home, "first", name)
	second := filepath.Join(home, "other", name)
	root := filepath.Join(home, ".local", "bin", name)
	alias := filepath.Join(home, "alias", name)
	for _, file := range []string{first, second, alias, root} {
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{first, root} {
		if err := os.WriteFile(file, nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(second, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(first, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", strings.Join([]string{".", "relative", filepath.Dir(first), filepath.Dir(second), filepath.Dir(alias), filepath.Dir(first)}, string(os.PathListSeparator)))
	if got := PathsFor(home, name); !slices.Equal(got, []string{first, root}) {
		t.Fatalf("paths=%q", got)
	}
	if got := Lookup(home, name); got != first {
		t.Fatalf("preferred=%q", got)
	}
	t.Setenv("PATH", "")
	if got := Lookup(home, name); got != root {
		t.Fatalf("fallback=%q", got)
	}
	if got := Lookup(home, name+"-missing"); got != "" {
		t.Fatalf("absent=%q", got)
	}
}

func TestEnvExcept(t *testing.T) {
	t.Setenv("DK_TEST_SECRET_TOKEN", "hidden")
	t.Setenv("DK_TEST_KEEP", "safe")
	t.Setenv("DK_TEST_REMOVE", "hidden")
	env := EnvExcept("DK_TEST_SECRET_", "DK_TEST_REMOVE=")
	if !slices.Contains(env, "DK_TEST_KEEP=safe") || slices.Contains(env, "DK_TEST_REMOVE=hidden") || slices.Contains(env, "DK_TEST_SECRET_TOKEN=hidden") {
		t.Fatal("unexpected filtered environment")
	}
}

func TestWithToolAddsOnlyMissingDirectory(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local/bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "dk-test-helper"), []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, want string }{
		{"relative:.:/usr/bin:/bin", "/usr/bin:/bin:" + bin},
		{bin + ":/usr/bin", bin + ":/usr/bin"},
		{"", bin},
	} {
		t.Setenv("PATH", tc.path)
		if got := WithTool(home, "dk-test-helper"); got != tc.want || os.Getenv("PATH") != tc.path {
			t.Fatalf("path %q after %q", got, tc.path)
		}
	}
}
