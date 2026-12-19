package environment

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/dokix2/dk/internal/config"
)

// Trust the XDG base selected by the user. Starting with the dk directory,
// state may be missing, but must never resolve through a link or a device.
// In particular, config.WriteJSON and config.Lock chmod their parent.
func checkMetadata(root, path string) error { return checkMetadataSize(root, path, 8<<20) }
func checkMetadataSize(root, path string, limit int64) error {
	return checkMetadataPath(root, path, limit, false)
}
func checkMetadataDir(root, path string) error {
	return checkMetadataPath(root, path, 0, true)
}
func checkMetadataPath(root, path string, limit int64, directory bool) error {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsAbs(root) || !filepath.IsLocal(rel) || rel == "." || filepath.Clean(root) == "/" {
		return errors.New("invalid environment metadata path")
	}
	current := root
	components := strings.Split(rel, string(os.PathSeparator))
	for i := 0; ; i++ {
		st, e := os.Lstat(current)
		if os.IsNotExist(e) {
			return nil
		}
		if e != nil {
			return e
		}
		stat, ok := st.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uint32(os.Geteuid()) || st.Mode().Perm()&0022 != 0 {
			return errors.New("unsafe environment metadata owner or permissions")
		}
		if i == len(components) {
			if directory && st.IsDir() {
				return nil
			}
			if directory {
				return errors.New("unsafe environment metadata directory")
			}
			if !st.Mode().IsRegular() || stat.Nlink != 1 || st.Size() > limit {
				return errors.New("unsafe environment metadata file")
			}
			return nil
		}
		if !st.IsDir() {
			return errors.New("unsafe environment metadata directory")
		}
		current = filepath.Join(current, components[i])
	}
}

func checkWritable(root, path string) error {
	if err := checkMetadata(root, path); err != nil {
		return err
	}
	// config.WriteJSON makes its parent private. Only allow that operation
	// inside an already private directory, or one created by this operation.
	if st, err := os.Lstat(filepath.Dir(path)); err == nil && st.Mode().Perm()&0077 != 0 {
		return errors.New("refusing to change permissions on a shared dk directory")
	}
	return nil
}

func writeMetadata(root, path string, value any) error {
	if err := checkWritable(root, path); err != nil {
		return err
	}
	return config.WriteJSON(path, value)
}

func Lock(p config.Paths) (func(), error) {
	path := filepath.Join(p.State, "environment", "apply.lock")
	if err := checkWritable(p.State, path); err != nil {
		return nil, err
	}
	return config.Lock(path)
}

// Names can alias existing or future files on case-insensitive filesystems.
// Resolve an existing prefix as an XDG base itself can be an alias.
func canonicalPath(path string) string {
	var tail []string
	for {
		if real, e := filepath.EvalSymlinks(path); e == nil {
			path = real
			break
		}
		parent := filepath.Dir(path)
		if parent == path {
			break
		}
		tail = append(tail, filepath.Base(path))
		path = parent
	}
	for i := len(tail) - 1; i >= 0; i-- {
		path = filepath.Join(path, tail[i])
	}
	return strings.ToLower(path)
}
func pathsOverlap(a, b string) bool {
	a, b = canonicalPath(a), canonicalPath(b)
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func validSHA256(s string) bool { return len(s) == 64 && revisionPattern.MatchString(s) }
