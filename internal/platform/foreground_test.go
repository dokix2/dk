package platform

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/term"
)

// script gives the child a disposable PTY even when go test runs headless.
// No mode changes are performed on the developer's own terminal.
func TestForegroundRestoresTerminal(t *testing.T) {
	if os.Getenv("DK_TEST_PTY") == "1" {
		verifyTerminalRecovery(t)
		return
	}
	const script = "/usr/bin/script"
	if _, err := os.Stat(script); err != nil {
		t.Skip("PTY test needs script")
	}
	dir := t.TempDir()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"-q", os.DevNull, bin, "-test.run=^TestForegroundRestoresTerminal$"}
	if runtime.GOOS == "linux" {
		args = []string{"-qec", `exec "$DK_TEST_BIN" '-test.run=^TestForegroundRestoresTerminal$'`, os.DevNull}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, script, args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/bin:/usr/bin", "HOME=" + dir, "TMPDIR=" + dir, "DK_TEST_PTY=1", "DK_TEST_BIN=" + bin, "SHELL=/bin/sh"}
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS") || strings.Contains(string(out), "FAIL") {
		t.Fatalf("foreground PTY: %v %s", err, out)
	}
}

func verifyTerminalRecovery(t *testing.T) {
	fd := int(os.Stdin.Fd())
	before, err := term.GetState(fd)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	env := []string{"PATH=/bin:/usr/bin", "HOME=" + dir}
	// The program hides echo and fails to restore it even after catching
	// SIGTERM. Both graceful termination and host fallback must work.
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	const hide = `trap 'echo done >"$HOME/stopped"; exit 0' TERM
stty -echo || exit 5
touch "$HOME/ready"
while :; do sleep 0.05; done`
	_, err = Foreground(ctx, "/bin/sh", []string{"-c", hide}, env, os.Stdin, nil, os.Stderr)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected termination: %v", err)
	}
	if _, err = os.Stat(filepath.Join(dir, "stopped")); err != nil {
		t.Fatal("child had no opportunity to clean up")
	}
	after, err := term.GetState(fd)
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatal("terminal state changed after cancellation")
	}
}
