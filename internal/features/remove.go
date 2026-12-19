package features

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// Remove detaches only a fully verified active/previous pair. No user data,
// scripts, unknown versions or other files are recursively removed.
func (r Registry) Remove(expected Status) error {
	id := expected.ID
	if !expected.Installed {
		return ErrNotInstalled
	}
	unlock, err := r.lock(id)
	if err != nil {
		return err
	}
	defer unlock()
	a, err := r.readActivation(id)
	if err != nil {
		return err
	}
	if r.status(a) != expected {
		return ErrStalePlan
	}
	dir := filepath.Join(r.Root, id)
	releases := []release{a.Active}
	if a.Previous != nil {
		releases = append(releases, *a.Previous)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != len(releases)+1 {
		return ErrConflict
	}
	var held []*os.File
	defer func() {
		for _, f := range held {
			f.Close()
		}
	}()
	for _, v := range releases {
		f, err := r.verified(id, v)
		if err != nil {
			return err
		}
		held = append(held, f)
		if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return errors.New("feature is busy")
		}
		if entries, err := os.ReadDir(filepath.Dir(f.Name())); err != nil || len(entries) != 2 {
			return ErrConflict
		}
	}
	// A concurrent reader sees either the old installation or no installation.
	staging, err := os.MkdirTemp(r.Root, ".remove-")
	if err != nil {
		return err
	}
	defer os.Remove(staging)
	detached := filepath.Join(staging, id)
	if err = r.requireActivation(expected); err != nil {
		return err
	}
	if err = os.Rename(dir, detached); err != nil {
		return err
	}
	retired := Registry{Root: staging}
	for i, v := range releases {
		path := retired.binary(id, v)
		st, err := held[i].Stat()
		if err != nil {
			return err
		}
		if now, err := os.Lstat(path); err != nil || !os.SameFile(now, st) {
			return ErrConflict
		}
		if err = os.Remove(path); err != nil {
			return err
		}
		if err = os.Remove(filepath.Join(filepath.Dir(path), "receipt.json")); err != nil {
			return err
		}
		if err = os.Remove(filepath.Dir(path)); err != nil {
			return err
		}
	}
	if err = os.Remove(filepath.Join(detached, "active.json")); err != nil {
		return err
	}
	return os.Remove(detached)
}
