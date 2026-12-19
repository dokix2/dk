package environment

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/dokix2/dk/internal/platform"
	"golang.org/x/sys/unix"
)

func fileParent(home, dst string, create bool) (*os.File, error) {
	return platform.ManagedParent(home, dst, create)
}

type fileStamp struct {
	Hash     string
	Identity string
}

func stampAt(dir *os.File, name string) (fileStamp, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if errors.Is(err, unix.ENOENT) {
		return fileStamp{}, nil
	}
	if err != nil {
		return fileStamp{}, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return fileStamp{}, err
	}
	stat := st.Sys().(*syscall.Stat_t)
	if !st.Mode().IsRegular() || stat.Nlink != 1 || stat.Uid != uint32(os.Geteuid()) || st.Size() > 2<<20 {
		return fileStamp{}, errors.New("unsafe managed file")
	}
	h := sha256.New()
	h.Write([]byte(st.Mode().String()))
	if n, e := io.Copy(h, io.LimitReader(f, 2<<20+1)); e != nil || n != st.Size() {
		return fileStamp{}, errors.New("managed file changed")
	}
	return fileStamp{hex.EncodeToString(h.Sum(nil)), fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)}, nil
}

func targetStamp(home, dst string) (fileStamp, error) {
	dir, err := fileParent(home, dst, false)
	if errors.Is(err, unix.ENOENT) {
		return fileStamp{}, nil
	}
	if err != nil {
		return fileStamp{}, err
	}
	defer dir.Close()
	return stampAt(dir, filepath.Base(dst))
}

func (st fileStamp) fingerprint() string {
	if st.Hash == "" {
		return ""
	}
	h := sha256.Sum256([]byte(st.Identity + "@" + st.Hash))
	return hex.EncodeToString(h[:])
}

func fileFingerprint(home, dst string) (string, error) {
	st, err := targetStamp(home, dst)
	return st.fingerprint(), err
}

// Run mise against a disposable HOME. A failed render, a write followed by an
// error, or an update of a file edited during rendering cannot touch the user.
func (l *local) applyFile(ctx context.Context, u unit, it Item, j journal) Item {
	temp, err := os.MkdirTemp(l.work, "render-")
	if err != nil {
		return failed(it, "temporary_directory")
	}
	defer os.RemoveAll(temp)
	stage := filepath.Join(temp, strings.TrimPrefix(u.key, "~/"))
	if os.MkdirAll(filepath.Dir(stage), 0700) != nil {
		return failed(it, "temporary_directory")
	}
	renderer := u.client
	renderer.Home = temp
	if err = renderer.Apply(ctx, u.kind); err != nil {
		return failed(it, "mise_apply_failed")
	}
	rendered, err := targetStamp(temp, stage)
	if err != nil || rendered.Hash == "" {
		return failed(it, "verify_failed")
	}
	dir, err := fileParent(l.paths.Home, it.Path, it.Action == "create")
	if err != nil {
		return blocked(it, "unsafe_file")
	}
	defer dir.Close()
	name := filepath.Base(it.Path)
	before, err := stampAt(dir, name)
	if err != nil || before.fingerprint() != l.fingerprints[it.ID] {
		return blocked(it, "stale_plan")
	}
	scratch, err := stageFile(dir, stage)
	if err != nil {
		return failed(it, "file_stage_failed")
	}
	cleanup := true
	fd := int(dir.Fd())
	defer func() {
		if cleanup {
			_ = unix.Unlinkat(fd, scratch, 0)
		}
	}()
	stamp, err := stampAt(dir, scratch)
	if err != nil || stamp.Hash != rendered.Hash {
		return failed(it, "verify_failed")
	}
	j.Before = before.fingerprint()
	j.After = stamp.fingerprint()
	l.pending[it.ID] = j
	if err = writeMetadata(l.paths.State, pendingPath(l.paths), l.pending); err != nil {
		return failed(it, "journal_write_failed")
	}
	// Only publish the temporary file if the public path hasn't changed.
	if now, e := targetStamp(l.paths.Home, it.Path); e != nil || now != before || ctx.Err() != nil {
		return blocked(it, "stale_plan")
	}
	if before.Hash == "" {
		if err = platform.RenameExclusiveAt(fd, scratch, fd, name); err != nil {
			return blocked(it, "file_conflict")
		}
		cleanup = false
	} else {
		if err = platform.ExchangeAt(fd, scratch, fd, name); err != nil {
			return blocked(it, "file_conflict")
		}
		if old, e := stampAt(dir, scratch); e != nil || old != before {
			// Preserve any outside change. If the public path has also changed,
			// leave the displaced entry for manual recovery instead of deleting it.
			cleanup = false
			if current, e := stampAt(dir, name); e == nil && current == stamp && platform.ExchangeAt(fd, scratch, fd, name) == nil {
				cleanup = true
				return blocked(it, "stale_plan")
			}
			return blocked(it, "recover_file:"+scratch)
		}
	}
	current, err := targetStamp(l.paths.Home, it.Path)
	if err != nil || current != stamp {
		return failed(it, "verify_failed")
	}
	after := l.inspectUnit(ctx, u)
	if after.State != "ready" || l.fingerprints[it.ID] != stamp.fingerprint() {
		return failed(it, "verify_failed")
	}
	l.receipts[it.ID] = stamp.fingerprint()
	if err = writeMetadata(l.paths.Data, receiptsPath(l.paths), l.receipts); err != nil {
		return failed(it, "receipt_write_failed")
	}
	after.Action = it.Action
	return after
}

func stageFile(dir *os.File, source string) (string, error) {
	in, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return "", err
	}
	name := ".dk-env-" + rand.Text()
	fd := int(dir.Fd())
	handle, err := unix.Openat(fd, name, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_CLOEXEC, 0600)
	if err != nil {
		return "", err
	}
	out := os.NewFile(uintptr(handle), name)
	_, err = io.Copy(out, io.LimitReader(in, 2<<20+1))
	if err == nil {
		err = out.Chmod(st.Mode().Perm())
	}
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		unix.Unlinkat(fd, name, 0)
		return "", err
	}
	return name, nil
}
