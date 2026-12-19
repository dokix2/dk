package environment

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/marketplace"
	"github.com/dokix2/dk/internal/platform"
	"golang.org/x/sys/unix"
)

// A portable lock contains one release, never the whole catalog or its
// local path. Replaying it needs no marketplace registration or index lookup.
type pluginPin struct {
	Schema       int                `json:"schema"`
	Marketplace  string             `json:"marketplace"`
	SourceSHA256 string             `json:"source_sha256"`
	Plugin       marketplace.Plugin `json:"plugin"`
}

func (s Selection) pin() pluginPin {
	return pluginPin{Schema: s.Plugin.Schema, Marketplace: s.Marketplace, SourceSHA256: s.owner(), Plugin: s.Plugin}
}

func (pin pluginPin) managed() Feature {
	return Feature{Mode: "manage", Version: pin.Plugin.Version, pin: &pin}
}

func readPin(path string) (pluginPin, []byte, error) {
	var pin pluginPin
	b, err := marketplace.ReadFile(path)
	if err != nil {
		return pin, nil, err
	}
	if marketplace.Decode(b, &pin) != nil || pin.Schema != pin.Plugin.Schema || !features.ValidID(pin.Marketplace) || !validSHA256(pin.SourceSHA256) ||
		pin.Plugin.Validate(false) != nil || filepath.Base(path) != pin.Plugin.ID+".json" {
		return pluginPin{}, nil, errors.New("invalid plugin pin")
	}
	return pin, b, nil
}

func loadPins(s *Snapshot, items map[string]Feature) error {
	dir := filepath.Join(s.Root, "plugins")
	files, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		pin, _, err := readPin(filepath.Join(dir, file.Name()))
		if err != nil {
			return fmt.Errorf("cannot load plugins/%q: %w", file.Name(), err)
		}
		id := pin.Plugin.ID
		if _, ok := items[id]; ok {
			return fmt.Errorf("duplicate configuration for %s in dk.toml and plugins", id)
		}
		items[id] = pin.managed()
	}
	return nil
}

// Keep the explicit market request separate from the environment's policy.
// In particular, a selected marketplace release is never itself a pin.
type pluginInstall struct {
	catalog Catalog
	root    Feature
}

// InstallPlugin targets only the selected command and its declared prerequisites.
// A machine with no environment can install an independent release.
func (catalog Catalog) InstallPlugin(ctx context.Context, name string, update bool, q Request) (Report, error) {
	p := catalog.Paths
	if err := q.Plugin.Validate(); err != nil {
		return Report{}, err
	}
	q.Action = "setup"
	if err := q.Validate(); err != nil {
		return Report{}, err
	}
	if q.Yes {
		unlock, err := Lock(p)
		if err != nil {
			return Report{}, err
		}
		defer unlock()
	}
	sel, err := catalog.Select(name)
	if err != nil {
		return Report{}, err
	}
	pin := sel.pin()
	id := sel.Plugin.ID
	q.Feature = id
	if update {
		current, err := Registry(p).Selected(id)
		if err != nil {
			return Report{}, err
		}
		if !current.Installed {
			return Report{}, errors.New("plugin is not installed, use dk plugin install")
		}
	}
	b, err := optionalBinding(p)
	if err != nil {
		return Report{}, err
	}
	var snap *Snapshot
	var cfg Settings
	if b.Schema == 0 {
		snap = &Snapshot{Binding: Binding{Schema: Schema, Machine: "local", Dir: p.Data}, Revision: digestJSON(pin)}
	} else {
		snap, err = OpenSnapshot(ctx, p, b, "")
		if err != nil {
			return Report{}, err
		}
		defer snap.Close()
		cfg, err = Load(snap)
		if err != nil {
			return Report{}, err
		}
	}
	q.install = &pluginInstall{catalog: catalog, root: sel.managed()}
	return runLocal(ctx, p, snap, cfg, q, nil)
}

func pinRepo(ctx context.Context, p config.Paths, dir string) (string, error) {
	if dir == "" {
		b, err := ReadBinding(p)
		if err != nil || b.File != "" || b.Origin != "" {
			return "", errors.New("supply --dir with an editable environment Git working tree")
		}
		dir = b.Dir
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	top, err := git(ctx, p, root, 4096, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(string(top)) != root {
		return "", errors.New("expected the root of an environment Git working tree")
	}
	for _, name := range []string{"dk.toml", "mise.toml"} {
		if st, e := os.Lstat(filepath.Join(root, name)); e != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
			return "", errors.New("expected regular dk.toml and mise.toml in an environment repository")
		}
	}
	return root, nil
}

func pinBytes(pin pluginPin) []byte {
	b, _ := json.MarshalIndent(pin, "", "  ")
	return append(b, '\n')
}

// PinPlugin edits one reviewed file in a working tree. The user owns Git
// staging, commits, synchronization and the decision to install.
func (catalog Catalog) PinPlugin(ctx context.Context, name, dir string, remove bool, q Request) (Change, error) {
	p := catalog.Paths
	var change Change
	if q.Yes {
		unlock, e := Lock(p)
		if e != nil {
			return change, e
		}
		defer unlock()
	}
	var pin pluginPin
	id := name
	op := "unpin"
	if !remove {
		sel, err := catalog.Select(name)
		if err != nil {
			return change, err
		}
		if err = sel.Plugin.Validate(false); err != nil {
			return change, err
		}
		op, pin, id = "pin", sel.pin(), sel.Plugin.ID
	} else if !features.ValidCommand(id) {
		return change, errors.New("expected an unqualified plugin ID")
	}
	repo, err := pinRepo(ctx, p, dir)
	if err != nil {
		return change, err
	}
	var cfg Settings
	if err = decode(filepath.Join(repo, "dk.toml"), &cfg); err != nil || cfg.Schema != Schema {
		return change, errors.New("invalid dk.toml")
	}
	if _, ok := cfg.Features[id]; ok && !remove {
		return change, errors.New("dk.toml already defines this command")
	}
	parent := filepath.Join(repo, "plugins")
	filename := id + ".json"
	path := filepath.Join(parent, filename)
	if st, e := os.Lstat(parent); e == nil && !st.IsDir() || e != nil && !os.IsNotExist(e) {
		return change, errors.New("expected a plugins directory without symlinks")
	}
	old, previous, e := readPin(path)
	if e != nil && !os.IsNotExist(e) {
		return change, e
	}
	if previous != nil && !bytes.Equal(previous, pinBytes(old)) {
		return change, errors.New("refusing to overwrite a manually edited plugin file")
	}
	if remove {
		if previous == nil {
			return change, errors.New("plugin is not pinned")
		}
		pin = old
	} else if previous != nil && old.SourceSHA256 != pin.SourceSHA256 {
		return change, errors.New("plugin pinned from a different source")
	} else if previous != nil {
		if err := checkRelease(old.Plugin, pin.Plugin); err != nil {
			return change, err
		}
	}
	next := pinBytes(pin)
	if len(next) > marketplace.MaxBytes {
		return change, errors.New("plugin lock is too large")
	}
	if !remove && bytes.Equal(previous, next) {
		op = "noop"
	}
	detail := pin.Marketplace + "/" + id + "@" + pin.Plugin.Version
	if !remove && previous != nil && old.Plugin.Version != pin.Plugin.Version {
		detail = old.Plugin.Version + " → " + detail
	}
	change = Change{Schema: Schema, Action: op, Target: path, Detail: detail, PlanID: digestJSON([]string{op, path, marketplace.Digest(previous), marketplace.Digest(next)})}
	err = change.apply(q, func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := os.Mkdir(parent, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		base, err := fileParent(repo, path, false)
		if err != nil {
			return err
		}
		defer base.Close()
		return writePin(base, filename, previous, next, remove)
	})
	return change, err
}

func writePin(dir *os.File, name string, previous, next []byte, remove bool) error {
	fd := int(dir.Fd())
	match := func(entry string) bool {
		st, err := stampAt(dir, entry)
		if err != nil || st.Hash == "" {
			return false
		}
		var stat unix.Stat_t
		if unix.Fstatat(fd, entry, &stat, unix.AT_SYMLINK_NOFOLLOW) != nil {
			return false
		}
		mode := os.FileMode(stat.Mode & 0777).String()
		return st.Hash == marketplace.Digest(append([]byte(mode), previous...))
	}
	if previous != nil && !match(name) {
		return errors.New("plugin file changed, preview again")
	}
	tmp := ".dk-pin-" + rand.Text()
	if remove {
		if err := platform.RenameExclusiveAt(fd, name, fd, tmp); err != nil {
			return err
		}
		if !match(tmp) {
			_ = platform.RenameExclusiveAt(fd, tmp, fd, name)
			return errors.New("plugin file changed while removing")
		}
		return unix.Unlinkat(fd, tmp, 0)
	}
	file, err := unix.Openat(fd, tmp, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = unix.Unlinkat(fd, tmp, 0)
		}
	}()
	f := os.NewFile(uintptr(file), tmp)
	_, err = f.Write(next)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if previous == nil {
		if err = platform.RenameExclusiveAt(fd, tmp, fd, name); err != nil {
			return err
		}
		cleanup = false
		return nil
	}
	if err = platform.ExchangeAt(fd, tmp, fd, name); err != nil {
		return err
	}
	if !match(tmp) {
		if platform.ExchangeAt(fd, tmp, fd, name) != nil {
			cleanup = false
			return fmt.Errorf("recover displaced file %s", tmp)
		}
		return errors.New("plugin file changed while updating")
	}
	return nil
}
