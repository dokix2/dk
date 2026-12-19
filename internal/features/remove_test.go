package features

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestRemoveRequiresExactOwnedIdleReleases(t *testing.T) {
	r := testRegistry(t)
	previous := install(t, r, local(t, r, "sample", "1.0.0", "first"))
	current := install(t, r, local(t, r, "sample", "1.0.1", "replacement"))
	if !errors.Is(r.Remove(previous), ErrStalePlan) {
		t.Fatal("stale removal allowed")
	}
	extra := filepath.Join(filepath.Dir(current.Path), "extra")
	checked(t, os.WriteFile(extra, []byte("user"), 0600))
	if !errors.Is(r.Remove(current), ErrConflict) {
		t.Fatal("unrelated file ignored")
	}
	checked(t, os.Remove(extra))
	f, err := os.Open(previous.Path)
	checked(t, err)
	checked(t, syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB))
	if r.Remove(current) == nil {
		t.Fatal("removed while in use")
	}
	checked(t, f.Close())
	checked(t, r.Remove(current))
	if s, err := r.Inspect("sample"); err != nil || s.Installed {
		t.Fatal(s, err)
	}
	for _, name := range []string{current.Path, previous.Path} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			t.Fatal("binary retained", err)
		}
	}
}
