package features

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/strictjson"
)

const maxMetadata = 1 << 20
const maxArtifact = 512 << 20

// Root is the private absolute registry directory (normally Paths.Data/features).
type Registry struct {
	Root           string
	Published      bool // Allows self references from a verified marketplace or pin.
	Transports     Transports
	LocalSourceDir string // Local catalog only, otherwise use the manifest directory.
}

type Status struct {
	ID             string `json:"id"`
	Installed      bool   `json:"installed"`
	Version        string `json:"version,omitempty"`
	Previous       string `json:"previous,omitempty"`
	PreviousSHA256 string `json:"previous_sha256,omitempty"`
	Path           string `json:"path,omitempty"`
	SHA256         string `json:"sha256,omitempty"`
}

// The activation file contains no paths. Derive every execution target from
// validated identifiers so it cannot point the dispatcher at another program.
type activation struct {
	ID       string   `json:"id"`
	Protocol int      `json:"protocol"`
	Platform string   `json:"platform"`
	Active   release  `json:"active"`
	Previous *release `json:"previous,omitempty"`
}

type release struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

func (v release) valid() bool {
	return ValidVersion(v.Version) && validDigest(v.SHA256)
}

func (r Registry) binary(id string, v release) string {
	return filepath.Join(r.Root, id, v.Version, "dk-"+id)
}

// Reject symlinks in the registry, including an ID or version directory.
// Parent directories above Root belong to the caller's trusted data path.
func checkPath(path string, dir bool) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	// config.Lock and config.WriteJSON both chmod their parent. Refuse a
	// shared or edited directory before either helper can change its mode.
	// A hard-linked file can belong to another tree, even with the same UID.
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) ||
		dir && st.Mode() != os.ModeDir|0700 ||
		!dir && (!st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 || stat.Nlink != 1) {
		return fmt.Errorf("%w: unsafe registry entry %s", ErrConflict, path)
	}
	return nil
}

func (r Registry) checkRoot() error {
	if !filepath.IsAbs(r.Root) || filepath.Clean(r.Root) == "/" || filepath.Clean(r.Root) != r.Root {
		return errors.New("a dedicated absolute feature registry path is required")
	}
	return checkPath(r.Root, true)
}

// Open files without following the last component or blocking on a FIFO.
func openRegular(path string) (*os.File, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: expected a regular file", ErrConflict)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) {
		f.Close()
		return nil, fmt.Errorf("%w: file changed while opening", ErrConflict)
	}
	return f, nil
}

func readMetadata(path string, dest any) (string, error) {
	f, err := openRegular(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxMetadata+1))
	if err != nil || len(b) > maxMetadata {
		return "", fmt.Errorf("%w: invalid metadata size", ErrIntegrity)
	}
	if strictjson.Decode(b, dest) != nil {
		return "", fmt.Errorf("%w: invalid feature metadata", ErrIntegrity)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

// readActivation distinguishes absence of a pointer from a broken installation.
func (r Registry) readActivation(id string) (activation, error) {
	if !ValidID(id) {
		return activation{}, errors.New("invalid feature ID")
	}
	if err := r.checkRoot(); err != nil {
		return activation{}, err
	}
	dir := filepath.Join(r.Root, id)
	if err := checkPath(dir, true); err != nil {
		return activation{}, err
	}
	path := filepath.Join(dir, "active.json")
	if err := checkPath(path, false); err != nil {
		return activation{}, err
	}
	var a activation
	if _, err := readMetadata(path, &a); err != nil {
		return activation{}, err
	}
	if a.Protocol != Protocol || a.Platform != platform {
		return activation{}, ErrUnsupported
	}
	if a.ID != id || !a.Active.valid() ||
		(a.Previous != nil && (!a.Previous.valid() || a.Previous.Version == a.Active.Version)) {
		return activation{}, fmt.Errorf("%w: invalid activation record", ErrIntegrity)
	}
	return a, nil
}

// A release directory may exist without an activation record after an
// interrupted first install. Only reuse explicitly owned, verified releases.
func (r Registry) checkDestination(p Plan) error {
	dir := filepath.Join(r.Root, p.ID)
	if !p.Current.Installed {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.Name() != p.Version {
				return fmt.Errorf("%w: unrecognized feature directory", ErrConflict)
			}
		}
	}
	dest := filepath.Join(dir, p.Version)
	if err := checkPath(dest, true); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	f, err := r.verified(p.ID, release{Version: p.Version, SHA256: p.SHA256})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrConflict, err)
	}
	return f.Close()
}

// verified opens the exact executable that was hashed. Holding the descriptor
// across a run allows pruning to skip releases that are still in use.
func (r Registry) verified(id string, v release) (*os.File, error) {
	path := r.binary(id, v)
	if err := checkPath(filepath.Dir(path), true); err != nil {
		return nil, err
	}
	receipt := filepath.Join(filepath.Dir(path), "receipt.json")
	var owner release
	if err := checkPath(receipt, false); err != nil {
		return nil, fmt.Errorf("%w: missing or unsafe release receipt", ErrConflict)
	}
	if _, err := readMetadata(receipt, &owner); err != nil || owner != v {
		return nil, fmt.Errorf("%w: release receipt mismatch", ErrIntegrity)
	}
	if err := checkPath(path, false); err != nil {
		return nil, err
	}
	f, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || st.Mode()&0100 == 0 || st.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 ||
		st.Size() == 0 || st.Size() > maxArtifact {
		f.Close()
		return nil, fmt.Errorf("%w: invalid executable for %s", ErrIntegrity, id)
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxArtifact+1))
	if err != nil || n != st.Size() || fmt.Sprintf("%x", h.Sum(nil)) != v.SHA256 {
		f.Close()
		return nil, fmt.Errorf("%w: corrupt binary for %s", ErrIntegrity, id)
	}
	return f, nil
}

func (r Registry) status(a activation) Status {
	s := Status{ID: a.ID, Installed: true, Version: a.Active.Version, SHA256: a.Active.SHA256, Path: r.binary(a.ID, a.Active)}
	if a.Previous != nil {
		s.Previous = a.Previous.Version
		s.PreviousSHA256 = a.Previous.SHA256
	}
	return s
}

// Selected reports the recorded version for catalog display only. Install
// and dispatch must still check the executable with Inspect or verified.
func (r Registry) Selected(id string) (Status, error) {
	a, err := r.readActivation(id)
	if errors.Is(err, os.ErrNotExist) {
		return Status{ID: id}, nil
	}
	if err != nil {
		return Status{}, err
	}
	return r.status(a), nil
}

func (r Registry) Inspect(id string) (Status, error) {
	s, err := r.Selected(id)
	if err != nil || !s.Installed {
		return s, err
	}
	f, err := r.verified(id, release{Version: s.Version, SHA256: s.SHA256})
	if err != nil {
		return Status{}, fmt.Errorf("verify %s: %w", id, err)
	}
	f.Close()
	return s, nil
}

// List returns healthy installations in ID order and reports broken records
// separately. Unlike setup, inspecting never creates the registry.
func (r Registry) List() ([]Status, error) { return r.list(r.Inspect) }

// Selections returns active pointers for dependency discovery. Runtime
// verification of binaries is limited to the commands actually in use.
func (r Registry) Selections() ([]Status, error) { return r.list(r.Selected) }

func (r Registry) list(inspect func(string) (Status, error)) ([]Status, error) {
	items := []Status{}
	if err := r.checkRoot(); errors.Is(err, os.ErrNotExist) {
		return items, nil
	} else if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(r.Root)
	if err != nil {
		return nil, err
	}
	var failures []error
	for _, entry := range entries {
		if !ValidID(entry.Name()) {
			continue
		}
		s, err := inspect(entry.Name())
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", entry.Name(), err))
		} else if s.Installed {
			items = append(items, s)
		}
	}
	return items, errors.Join(failures...)
}

func (r Registry) lock(id string) (func(), error) {
	if !ValidID(id) {
		return nil, errors.New("invalid feature ID")
	}
	if err := r.checkRoot(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	path := filepath.Join(r.Root, "."+id+".lock")
	if err := checkPath(path, false); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return config.Lock(path)
}

// Hashing binaries and checking tool paths can take time. The feature lock
// serializes dk operations but an editor might have replaced the pointer.
func (r Registry) requireActivation(want Status) error {
	now, err := r.readActivation(want.ID)
	if !want.Installed && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if r.status(now) != want {
		return ErrStalePlan
	}
	return nil
}

// activate atomically switches both pointers in a single rename.
func (r Registry) activate(a activation, expected Status) (Status, error) {
	if err := r.checkRoot(); err != nil {
		return Status{}, err
	}
	dir := filepath.Join(r.Root, a.ID)
	if err := checkPath(dir, true); err != nil {
		return Status{}, err
	}
	if err := r.requireActivation(expected); err != nil {
		return Status{}, err
	}
	if err := config.WriteJSON(filepath.Join(dir, "active.json"), a); err != nil {
		return Status{}, err
	}
	return r.status(a), nil
}

// Rollback exchanges two validated binaries. Callers are responsible for
// checking that a feature's data format still supports the older executable.
// Previous verifies a rollback target for preview without activating it.
// RollbackChecked repeats verification under the command lock.
func (r Registry) Previous(expected Status) (Status, error) {
	a, err := r.readActivation(expected.ID)
	if err != nil {
		return Status{}, err
	}
	if r.status(a) != expected {
		return Status{}, ErrStalePlan
	}
	if a.Previous == nil {
		return Status{}, errors.New("no previous feature version")
	}
	f, err := r.verified(expected.ID, *a.Previous)
	if err != nil {
		return Status{}, err
	}
	f.Close()
	a.Active, *a.Previous = *a.Previous, a.Active
	return r.status(a), nil
}

func (r Registry) Rollback(id string) (Status, error) {
	return r.RollbackChecked(id, nil)
}

// RollbackChecked validates the previous runtime environment while the
// feature lock is held, before changing the active version.
func (r Registry) RollbackChecked(id string, check func(Status) error) (Status, error) {
	before, err := r.readActivation(id)
	if errors.Is(err, os.ErrNotExist) {
		return Status{}, ErrNotInstalled
	}
	if err != nil {
		return Status{}, err
	}
	unlock, err := r.lock(id)
	if err != nil {
		return Status{}, err
	}
	defer unlock()
	a, err := r.readActivation(id)
	if errors.Is(err, os.ErrNotExist) {
		return Status{}, ErrNotInstalled
	}
	if err != nil {
		return Status{}, err
	}
	if r.status(before) != r.status(a) {
		return Status{}, ErrStalePlan
	}
	if a.Previous == nil {
		return Status{}, errors.New("no previous feature version")
	}
	for _, v := range []release{a.Active, *a.Previous} {
		f, err := r.verified(id, v)
		if err != nil {
			return Status{}, err
		}
		f.Close()
	}
	a.Active, *a.Previous = *a.Previous, a.Active
	if check != nil {
		if err := check(r.status(a)); err != nil {
			return Status{}, err
		}
	}
	return r.activate(a, r.status(before))
}
