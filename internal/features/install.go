package features

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"time"

	"github.com/dokix2/dk/internal/config"
	host "github.com/dokix2/dk/internal/platform"

	"golang.org/x/sys/unix"
)

// Install revalidates a plan under a per-feature lock. A failed install never
// replaces an active binary. A staged version can be reused after interruption.
func (r Registry) Install(ctx context.Context, p Plan) (Status, error) {
	return r.InstallPrepared(ctx, p, nil)
}

// InstallPrepared saves release-specific runtime bindings only after the
// download and integrity checks succeed, before the active pointer switches.
// An interrupted preparation can be retried with the same verified bytes.
func (r Registry) InstallPrepared(ctx context.Context, p Plan, prepare func() error) (Status, error) {
	if (len(p.RequiresPlugins) > 0 || p.Capabilities != nil) && prepare == nil {
		return Status{}, fmt.Errorf("%w: plugin dependencies need a verified activation plan", ErrConflict)
	}
	if err := ctx.Err(); err != nil {
		return Status{}, err
	}
	unlock, err := r.lock(p.ID)
	if err != nil {
		return Status{}, err
	}
	defer unlock()

	if err := r.revalidate(p); err != nil {
		return Status{}, err
	}
	if !p.Changed {
		if prepare != nil {
			if err := prepare(); err != nil {
				return Status{}, err
			}
		}
		return p.Current, nil
	}

	next := activation{ID: p.ID, Protocol: Protocol, Platform: platform, Active: release{Version: p.Version, SHA256: p.SHA256}}
	var discard *release
	if p.Current.Installed {
		old, err := r.readActivation(p.ID)
		if err != nil {
			return Status{}, err
		}
		next.Previous = &old.Active
		if old.Previous != nil {
			if old.Previous.Version != p.Version {
				discard = old.Previous
			} else if old.Previous.SHA256 != p.SHA256 {
				return Status{}, fmt.Errorf("%w: changed digest for previous release", ErrConflict)
			}
		}
	}
	if err := r.stage(ctx, p, next.Active); err != nil {
		return Status{}, err
	}
	f, err := r.verified(p.ID, next.Active)
	if err != nil {
		return Status{}, err
	}
	f.Close()
	if err = ctx.Err(); err != nil {
		return Status{}, err
	}
	if prepare != nil {
		if err := prepare(); err != nil {
			return Status{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return Status{}, err
	}
	s, err := r.activate(next, p.Current)
	if err == nil && discard != nil {
		r.retire(next, *discard)
	}
	return s, err
}

func (r Registry) revalidate(p Plan) error {
	plan, err := r.Plan(p.ManifestPath, p.ID, p.Version)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(plan, p) {
		return ErrStalePlan
	}
	return nil
}

func (r Registry) stage(ctx context.Context, p Plan, v release) error {
	dir := filepath.Join(r.Root, p.ID)
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := checkPath(dir, true); err != nil {
		return err
	}
	dest := filepath.Dir(r.binary(p.ID, v))
	if err := checkPath(dest, true); err == nil {
		// Never overwrite a version directory. Its bytes will be checked
		// against the pinned digest before it can become active.
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.MkdirTemp(r.Root, ".stage-"+p.ID+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err = r.writeArtifact(ctx, p, filepath.Join(tmp, "dk-"+p.ID)); err != nil {
		return err
	}
	if err = config.WriteJSON(filepath.Join(tmp, "receipt.json"), v); err != nil {
		return err
	}
	// Recheck after a potentially slow transfer, before publishing the new
	// version directory. A stale transfer must not block the next attempt.
	if err = r.revalidate(p); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return host.RenameExclusiveAt(unix.AT_FDCWD, tmp, unix.AT_FDCWD, dest)
}

func (r Registry) writeArtifact(ctx context.Context, p Plan, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer dst.Close()
	h := sha256.New()
	w := &sink{Writer: io.MultiWriter(dst, h)}
	err = r.download(ctx, p, filepath.Dir(path), w)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if w.n == 0 || fmt.Sprintf("%x", h.Sum(nil)) != p.SHA256 {
		return fmt.Errorf("%w: release size or SHA-256 mismatch", ErrIntegrity)
	}
	if err = dst.Chmod(0700); err != nil {
		return err
	}
	if err = dst.Sync(); err != nil {
		return err
	}
	return dst.Close()
}

type sink struct {
	io.Writer
	n int64
}

func (w *sink) Write(b []byte) (int, error) {
	if w.n+int64(len(b)) > maxArtifact {
		return 0, ErrIntegrity
	}
	n, err := w.Writer.Write(b)
	w.n += int64(n)
	return n, err
}

// Best-effort retention for the displaced rollback copy. Keep modified files,
// in-use versions and unrelated files intact. Never recurse into old directories.
func (r Registry) retire(a activation, v release) {
	f, err := r.verified(a.ID, v)
	if err != nil {
		return
	}
	defer f.Close()
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return
	}
	st, err := f.Stat()
	if err != nil {
		return
	}
	for _, keep := range []release{a.Active, *a.Previous} {
		info, err := os.Stat(r.binary(a.ID, keep))
		if err != nil || os.SameFile(st, info) {
			return
		}
	}
	path := f.Name()
	if target, err := os.Lstat(path); err == nil && os.SameFile(st, target) {
		if os.Remove(path) == nil {
			_ = os.Remove(filepath.Join(filepath.Dir(path), "receipt.json"))
			_ = os.Remove(filepath.Dir(path))
		}
	}
}
