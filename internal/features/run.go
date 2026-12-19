package features

import (
	"context"
	"errors"
	"io"
	"os"
	"syscall"

	host "github.com/dokix2/dk/internal/platform"
)

// Run executes the active release by absolute path. Normal exits, including
// non-zero exits, return the child's exit code and a nil error. A nil env
// inherits the caller's environment. The CLI supplies any prepared tool paths.
func (r Registry) Run(ctx context.Context, id string, args, env []string, in io.Reader, out, errOut io.Writer) (int, error) {
	return r.RunPrepared(ctx, id, args, func(Status) ([]string, error) { return env, nil }, in, out, errOut)
}

// RunPrepared derives the environment from the exact release being launched.
// Concurrent upgrades can select a newer version for the next call without
// changing the process or tool selection for this call.
func (r Registry) RunPrepared(ctx context.Context, id string, args []string, prepare func(Status) ([]string, error), in io.Reader, out, errOut io.Writer) (int, error) {
	return r.WithVerified(ctx, id, prepare, func(exe string, actual []string) (int, error) {
		return host.Foreground(ctx, exe, args, actual, in, out, errOut)
	})
}

// WithVerified pins the release until the supplied foreground or one-shot
// runner returns. Both paths use the same verification and lock boundary.
func (r Registry) WithVerified(ctx context.Context, id string, prepare func(Status) ([]string, error), run func(string, []string) (int, error)) (int, error) {
	return r.withLock(ctx, id, syscall.LOCK_SH, prepare, run)
}

// Scheduled effects take an exclusive pin. A manual invocation already
// holding a shared pin wins, and a second caller never queues a retry.
var ErrRunning = errors.New("plugin already in use")

func (r Registry) WithExclusive(ctx context.Context, id string, prepare func(Status) ([]string, error), run func(string, []string) (int, error)) (int, error) {
	return r.withLock(ctx, id, syscall.LOCK_EX, prepare, run)
}

func (r Registry) withLock(ctx context.Context, id string, lock int, prepare func(Status) ([]string, error), run func(string, []string) (int, error)) (int, error) {
	if err := ctx.Err(); err != nil {
		return 1, err
	}
	a, err := r.readActivation(id)
	if errors.Is(err, os.ErrNotExist) {
		return 1, ErrNotInstalled
	}
	if err != nil {
		return 1, err
	}
	f, err := r.verified(id, a.Active)
	if err != nil {
		return 1, err
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), lock|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return 1, ErrRunning
		}
		return 1, err
	}
	env, err := prepare(r.status(a))
	if err != nil {
		return 1, err
	}
	st, err := f.Stat()
	if err != nil {
		return 1, err
	}
	// An external replacement between verification and launch invalidates the pin.
	if now, e := os.Lstat(f.Name()); e != nil || !os.SameFile(now, st) {
		return 1, ErrConflict
	}
	return run(f.Name(), env)
}
