package services

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/dokix2/dk/internal/platform"
	"github.com/dokix2/dk/internal/service"
	"golang.org/x/sys/unix"
)

// Derive both paths from a validated label. No path from a receipt or a live
// diagnostic is ever used as a mutation target.
type file struct {
	root, path     string
	link, imported bool
}

func (a Adapter) files(r service.Record) (private, login file) {
	if a.system == "darwin" {
		name := r.Label + ".plist"
		home := a.paths.Home
		return file{root: home, path: filepath.Join(home, "Library", "Application Support", "dk", "services", name), imported: r.Imported()},
			file{root: home, path: filepath.Join(home, "Library", "LaunchAgents", name), imported: r.Imported()}
	}
	root := filepath.Dir(a.paths.Config)
	base := filepath.Join(root, "systemd", "user")
	if rel, e := filepath.Rel(a.paths.Home, base); e == nil && filepath.IsLocal(rel) {
		root = a.paths.Home
	}
	name := r.Label + ".service"
	return file{root: root, path: filepath.Join(base, name)}, file{root: root, path: filepath.Join(base, "default.target.wants", name), link: true}
}

func (f file) parent(create bool) (*os.File, error) {
	d, err := platform.ManagedParent(f.root, f.path, create)
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if unix.Fstat(int(d.Fd()), &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0022 != 0 {
		d.Close()
		return nil, service.ErrConflict
	}
	return d, nil
}

func (f file) read() ([]byte, error) {
	dir, e := f.parent(false)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, service.ErrConflict
	}
	defer dir.Close()
	return f.readAt(int(dir.Fd()), filepath.Base(f.path))
}

// nil means absent. Only the exact user unit link may be a symlink.
func (f file) readAt(fd int, name string) ([]byte, error) {
	var st unix.Stat_t
	e := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(e, unix.ENOENT) {
		return nil, nil
	}
	if e != nil || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 || st.Size > 256<<10 {
		return nil, service.ErrConflict
	}
	if f.link {
		if st.Mode&unix.S_IFMT != unix.S_IFLNK {
			return nil, service.ErrConflict
		}
		buf := make([]byte, 512)
		n, err := unix.Readlinkat(fd, name, buf)
		if err != nil || n <= 0 || n == len(buf) {
			return nil, service.ErrConflict
		}
		return buf[:n], nil
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&0022 != 0 || (!f.imported && st.Mode&0777 != 0600) {
		return nil, service.ErrConflict
	}
	n, e := unix.Openat(fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, service.ErrConflict
	}
	in := os.NewFile(uintptr(n), name)
	defer in.Close()
	var cur unix.Stat_t
	if unix.Fstat(n, &cur) != nil || cur.Dev != st.Dev || cur.Ino != st.Ino {
		return nil, service.ErrConflict
	}
	b, e := io.ReadAll(io.LimitReader(in, 256<<10+1))
	if e != nil || int64(len(b)) != st.Size {
		return nil, service.ErrConflict
	}
	return b, nil
}

func (f file) publish(body []byte) error {
	d, err := f.parent(true)
	if err != nil {
		return service.ErrConflict
	}
	defer d.Close()
	fd, name := int(d.Fd()), filepath.Base(f.path)
	if f.link {
		if unix.Symlinkat(string(body), fd, name) != nil {
			return service.ErrConflict
		}
		return nil
	}
	tmp := ".dk-stage-" + rand.Text()
	n, err := unix.Openat(fd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0600)
	if err != nil {
		return service.ErrOS
	}
	defer unix.Unlinkat(fd, tmp, 0)
	out := os.NewFile(uintptr(n), tmp)
	_, err = out.Write(body)
	if err == nil {
		err = out.Sync()
	}
	if errors.Join(err, out.Close()) != nil {
		return service.ErrOS
	}
	if platform.RenameExclusiveAt(fd, tmp, fd, name) != nil {
		return service.ErrConflict
	}
	return nil
}

// Move an unchanged registration between the private and login directories.
// For deletion, isolate and recheck the moved object before unlinking it.
// An imported plist can only be moved, never unlinked.
func (f file) move(body []byte, dest *file) error {
	if f.imported && dest == nil {
		return service.ErrConflict
	}
	d, err := f.parent(false)
	if err != nil {
		return service.ErrConflict
	}
	defer d.Close()
	fd, name := int(d.Fd()), filepath.Base(f.path)
	to, leaf := fd, ".dk-remove-"+rand.Text()
	if dest != nil {
		target, err := dest.parent(true)
		if err != nil {
			return service.ErrConflict
		}
		defer target.Close()
		to, leaf = int(target.Fd()), filepath.Base(dest.path)
	}
	raw, e := f.readAt(fd, name)
	if e != nil || raw == nil || !bytes.Equal(raw, body) || platform.RenameExclusiveAt(fd, name, to, leaf) != nil {
		return service.ErrConflict
	}
	raw, e = f.readAt(to, leaf)
	if e != nil || !bytes.Equal(raw, body) || dest == nil && unix.Unlinkat(to, leaf, 0) != nil {
		_ = platform.RenameExclusiveAt(to, leaf, fd, name)
		return service.ErrConflict
	}
	return nil
}
