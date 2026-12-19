package platform

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/dokix2/dk/internal/coretools"

	"golang.org/x/term"
)

// Never include tool stdout or stderr in an error. Commands such as mise or git
// may report credentials and configuration values even on success.
type limitedOutput struct {
	data     bytes.Buffer
	limit    int
	overflow bool
}

func (w *limitedOutput) Write(p []byte) (int, error) {
	n := len(p)
	if n > w.limit-w.data.Len() {
		p = p[:w.limit-w.data.Len()]
		w.overflow = true
	}
	_, _ = w.data.Write(p)
	return n, nil
}

// ExitStatus exposes only the status, never command output.
type ExitStatus int

func (ExitStatus) Error() string { return "command failed" }

func Run(ctx context.Context, d time.Duration, maxBytes int, dir string, env []string, program string, args ...string) ([]byte, error) {
	return RunInput(ctx, d, maxBytes, dir, env, nil, program, args...)
}

// RunInput accepts a finite, nonblocking input, for example a list of Git
// object IDs. As with Run, errors never contain tool output.
func RunInput(ctx context.Context, d time.Duration, maxBytes int, dir string, env []string, stdin io.Reader, program string, args ...string) ([]byte, error) {
	if maxBytes < 0 {
		return nil, errors.New("invalid output limit")
	}
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, env, stdin
	out := &limitedOutput{limit: maxBytes}
	cmd.Stdout = out
	err := RunGroup(cmd)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		var exited *exec.ExitError
		if errors.As(err, &exited) && exited.ExitCode() > 0 {
			return nil, ExitStatus(exited.ExitCode())
		}
		return nil, errors.New("command failed")
	}
	if out.overflow {
		return nil, errors.New("output exceeds limit")
	}
	return out.data.Bytes(), nil
}

// RunGroup runs a one-shot command with its own process group. It terminates
// leftover members even when the leader exits normally or closes all pipes.
// Use an unstarted exec.CommandContext with its default cancellation behavior.
// User-launched interactive tools and long-lived services use Foreground.
func RunGroup(cmd *exec.Cmd) error {
	if cmd.SysProcAttr != nil {
		return errors.New("one-shot command requires a private process group")
	}
	// A new session also creates a group led by the child. Other processes
	// in the caller's session cannot join that group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = time.Second
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// WaitDelay alone can miss a failed leader or a child with redirected
	// streams. Observe exit without reaping: the kernel still reserves the
	// leader's PID until cmd.Wait, so its group ID cannot have been reused.
	cleanupErr := finishGroup(cmd.Process.Pid)
	waitErr := cmd.Wait()
	if cleanupErr != nil {
		return cleanupErr
	}
	return waitErr
}

func finishGroup(pid int) error {
	if pid <= 1 || pid == syscall.Getpgrp() {
		return errors.New("invalid one-shot process group")
	}
	if err := observeExit(pid); err != nil {
		// Without proof that the leader is our unreaped child, don't signal.
		return err
	}
	// Darwin reports EPERM when the only remaining member is the zombie
	// leader. A group with a live, same-user member is signalable.
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != syscall.ESRCH && !(runtime.GOOS == "darwin" && err == syscall.EPERM) {
		return err
	}
	return nil
}

func EnvExcept(prefixes ...string) []string {
	var env []string
	for _, v := range os.Environ() {
		skip := false
		for _, p := range prefixes {
			if strings.HasPrefix(v, p) {
				skip = true
				break
			}
		}
		if !skip {
			env = append(env, v)
		}
	}
	return env
}

// AbsolutePath prevents a change of working directory from also changing
// which commands a non-interactive adapter can find.
func AbsolutePath() string {
	var dirs []string
	for _, entry := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(entry) {
			dirs = append(dirs, entry)
		}
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}

// WithTool adds an off-PATH tool to a single subprocess (for example the
// GitHub credential helper just installed by Homebrew). Never edit the shell.
func WithTool(home, name string) string {
	path := ToolPath(home, name, AbsolutePath())
	exe := Lookup(home, name)
	if exe == "" || strings.ContainsRune(exe, os.PathListSeparator) {
		return path
	}
	dir := filepath.Dir(exe)

	for _, existing := range filepath.SplitList(path) {
		if filepath.Clean(existing) == dir {
			return path
		}
	}
	if path == "" {
		return dir
	}
	return path + string(os.PathListSeparator) + dir
}

// Apple's launcher can open an installation dialog even for --version.
func AppleToolStub(name, path string) bool {
	if runtime.GOOS != "darwin" || (name != "git" && name != "python3") {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil || real != "/usr/bin/"+name {
		return false
	}
	for _, root := range []string{"/Library/Developer/CommandLineTools/usr/bin", "/Applications/Xcode.app/Contents/Developer/usr/bin"} {
		if st, err := os.Stat(filepath.Join(root, name)); err == nil && st.Mode().IsRegular() {
			return false
		}
	}
	return true
}

// Report actual PATH order. Inventory must never hide a shadowed executable.
func PathsFor(home, name string) []string {
	paths := coretools.Native.Paths(home, name)
	if len(paths) > 1 && AppleToolStub(name, paths[0]) {
		paths = append(paths[1:], paths[0])
	}
	return paths
}

func Lookup(home, name string) string {
	if coretools.Native.OS == "darwin" && coretools.IsCore(name) && coretools.Native.Owned(home, name) {
		path := coretools.Native.Expected(home, name)
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0 {
			return path
		}
		return ""
	}
	paths := PathsFor(home, name)
	if len(paths) == 0 || AppleToolStub(name, paths[0]) {
		return ""
	}
	return paths[0]
}

// Foreground connects a reviewed absolute executable to the user's streams
// and propagates its exit status. Arguments never pass through a shell.
func Foreground(ctx context.Context, exe string, args, env []string, in io.Reader, out, errOut io.Writer) (int, error) {
	return streamCommand(ctx, exe, args, env, in, out, errOut, func(cmd *exec.Cmd) error {
		f, ok := in.(*os.File)
		if !ok || f == nil || !term.IsTerminal(int(f.Fd())) {
			OwnGroup(cmd)
			return cmd.Run()
		}
		// A foreground program may be editing the tty (e.g. hidden input).
		// Give it time to unwind before WaitDelay forces termination. Keep
		// our own snapshot for a child that cannot restore the terminal.
		fd := int(f.Fd())
		state, err := term.GetState(fd)
		if err != nil {
			return cmd.Run()
		}
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		err = cmd.Run()
		if err != nil || ctx.Err() != nil {
			_ = term.Restore(fd, state)
		}
		return err
	})
}

// ScopedStreams connects an event handler or stdio server to its caller.
// The stream is unbounded, but children in the private group cannot outlive
// the provider. Do not use this mode for interactive or detached commands.
func ScopedStreams(ctx context.Context, exe string, args, env []string, in io.Reader, out, errOut io.Writer) (int, error) {
	return streamCommand(ctx, exe, args, env, in, out, errOut, RunGroup)
}

func streamCommand(ctx context.Context, exe string, args, env []string, in io.Reader, out, errOut io.Writer, run func(*exec.Cmd) error) (int, error) {
	if !filepath.IsAbs(exe) {
		return 1, errors.New("an absolute executable is required")
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Env = env
	cmd.Stdin = in
	cmd.Stdout = out
	cmd.Stderr = errOut
	cmd.WaitDelay = 2 * time.Second
	err := run(cmd)
	if ctx.Err() != nil {
		return 1, ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal()), nil
		}
		return exit.ExitCode(), nil
	}
	if err != nil {
		return 1, err
	}
	return 0, nil
}

// OwnGroup makes cancellation stop noninteractive child processes as well.
func OwnGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
