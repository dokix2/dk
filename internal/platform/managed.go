package platform

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// Keep the actual destination directory open across checks and rename. Never
// follow links in a managed path, even when a parent changes during setup.
func ManagedParent(home, dst string, create bool) (*os.File, error) {
	rel, err := filepath.Rel(home, dst)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return nil, errors.New("invalid managed path")
	}
	flags := unix.O_DIRECTORY | unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW
	fd, err := unix.Open(home, flags, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(filepath.Dir(rel), "/") {
		if part == "." {
			continue
		}
		next, e := unix.Openat(fd, part, flags, 0)
		if create && errors.Is(e, unix.ENOENT) {
			if e = unix.Mkdirat(fd, part, 0700); e == nil || errors.Is(e, unix.EEXIST) {
				next, e = unix.Openat(fd, part, flags, 0)
			}
		}
		unix.Close(fd)
		if e != nil {
			return nil, e
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), filepath.Dir(dst)), nil
}
