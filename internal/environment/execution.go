package environment

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/dependencies"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/pluginspec"
)

const maxExecBytes = 1 << 20

// A filename alone never grants ownership. This checksum detects manual
// edits and accidental copies. A process with the same UID can forge it.
type execRecord struct {
	ID string `json:"dk_feature"`
	execution
	Checksum string `json:"record_sha256,omitempty"`
}

type execEntry struct {
	execution
	info os.FileInfo
}

func validExecKey(id, version, digest string) bool {
	if !ValidFeatureName(id) || !features.ValidVersion(version) || len(digest) != 2*sha256.Size {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}

func validExecPaths(paths []string) bool {
	for _, path := range paths {
		if !utf8.ValidString(path) || !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(path, ":\x00\r\n") {
			return false
		}
	}
	return true
}

func (a execution) release() dependencies.Release {
	return dependencies.Release{ManagerProtocol: a.Capabilities.ManagerVersion(), Version: a.Version, Source: a.Owner, Manifest: a.Manifest, Requirements: a.RequiresPlugins, Enabled: a.EnabledOptional, Providers: a.PluginSources}
}

func (a execution) validPlugins(id string) bool {
	if a.Capabilities != nil && (!a.Capabilities.Valid() || a.Manifest == "") {
		return false
	}
	if a.Manifest != "" && !validSHA256(a.Manifest) || (a.Owner != "" || a.Marketplace != "") && (!validSHA256(a.Owner) || !features.ValidID(a.Marketplace) || a.Manifest == "") {
		return false
	}
	if len(a.RequiresPlugins) > 0 && a.Manifest == "" || pluginspec.Validate(id, a.RequiresPlugins, a.Owner != "") != nil || !slices.IsSorted(a.EnabledOptional) {
		return false
	}
	v := a.release()
	deps := v.Selected()
	if !v.ValidSelection() || len(deps) != len(a.PluginSources) {
		return false
	}
	for _, d := range deps {
		source := a.PluginSources[d.ID]
		if !validSHA256(source) || d.From == "self" && source != a.Owner {
			return false
		}
	}
	return true
}

func (a execution) sameRelease(b execution) bool {
	return a.Owner == b.Owner && a.Manifest == b.Manifest && slices.Equal(a.RequiresPlugins, b.RequiresPlugins)
}

func (a execution) sameTools(b execution) bool {
	return a.release().Same(b.release()) && a.Marketplace == b.Marketplace && slices.Equal(a.Paths, b.Paths) && maps.Equal(a.Versions, b.Versions)
}

func execBytes(id string, rec execution) ([]byte, error) {
	if !rec.validPlugins(id) {
		return nil, features.ErrConflict
	}
	if !validExecKey(id, rec.Version, rec.SHA256) || !validExecPaths(rec.Paths) {
		return nil, features.ErrConflict
	}
	for path, version := range rec.Versions {
		if !slices.Contains(rec.Paths, path) || !versionID.MatchString(version) || !slices.Contains(toolProbes, filepath.Base(path)) {
			return nil, features.ErrConflict
		}
	}
	owner := execRecord{ID: id, execution: rec}
	b, err := json.Marshal(owner)
	if err != nil {
		return nil, err
	}
	owner.Checksum = fmt.Sprintf("%x", sha256.Sum256(b))
	b, err = json.Marshal(owner)
	if len(b) > maxExecBytes {
		return nil, features.ErrConflict
	}
	return b, err
}

// A missing file is repairable. Unrecognized or edited files are conflicts,
// including metadata that belongs to a different version of the same feature.
func readExec(p config.Paths, id, version, digest string) (execEntry, error) {
	if !validExecKey(id, version, digest) {
		return execEntry{}, features.ErrConflict
	}
	path := execPath(p, id, version)
	if err := checkMetadata(p.Data, path); err != nil {
		return execEntry{}, features.ErrConflict
	}
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return execEntry{}, nil
	}
	if err != nil || st.Mode() != 0600 || st.Size() > maxExecBytes {
		return execEntry{}, features.ErrConflict
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return execEntry{}, err
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(st, opened) {
		return execEntry{}, features.ErrConflict
	}
	b, err := io.ReadAll(io.LimitReader(f, maxExecBytes+1))
	var rec execRecord
	if err != nil || json.Unmarshal(b, &rec) != nil || rec.ID != id || rec.Version != version || rec.SHA256 != digest {
		return execEntry{}, features.ErrConflict
	}
	want, err := execBytes(id, rec.execution)
	if err != nil || !bytes.Equal(b, want) {
		return execEntry{}, features.ErrConflict
	}
	return execEntry{execution: rec.execution, info: st}, nil
}

func checkExec(p config.Paths, id string, rec execution) (bool, error) {
	if !validExecPaths(rec.Paths) {
		return false, features.ErrConflict
	}
	entry, err := readExec(p, id, rec.Version, rec.SHA256)
	if entry.info != nil && !entry.sameRelease(rec) {
		return false, features.ErrConflict
	}
	return entry.info != nil && entry.sameTools(rec), err
}

func (e execEntry) unchanged(p config.Paths, id string) error {
	now, err := readExec(p, id, e.Version, e.SHA256)
	if err != nil || now.info == nil || !os.SameFile(e.info, now.info) || !e.sameTools(now.execution) {
		return features.ErrConflict
	}
	return nil
}

// Call under the environment lock. Do not use config.WriteJSON here: it
// chmods existing parent directories, which can be owned by another tool.
func writeExec(p config.Paths, id string, rec execution) error {
	b, err := execBytes(id, rec)
	if err != nil {
		return err
	}
	old, err := readExec(p, id, rec.Version, rec.SHA256)
	if err != nil {
		return err
	}
	if old.info != nil && !old.sameRelease(rec) {
		return features.ErrConflict
	}
	if old.info != nil && old.sameTools(rec) {
		return nil
	}
	path := execPath(p, id, rec.Version)
	parent, name := filepath.Dir(path), filepath.Base(path)
	if err = os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	if err = checkMetadata(p.Data, path); err != nil {
		return features.ErrConflict
	}
	dir, err := os.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer dir.Close()
	tmp := ".exec-" + rand.Text()
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(tmp)
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if old.info == nil {
		// A file that appeared while staging may belong to the user.
		return dir.Link(tmp, name)
	}
	if err = old.unchanged(p, id); err != nil {
		return err
	}
	return dir.Rename(tmp, name)
}

func (e execEntry) remove(p config.Paths, id string) error {
	if e.info == nil {
		return nil
	}
	path := execPath(p, id, e.Version)
	if err := e.unchanged(p, id); err != nil {
		return err
	}
	return os.Remove(path)
}

// Prune only the displaced rollback copy. Never discard local edits or the
// record of a release still retained by the registry.
func pruneExec(p config.Paths, old features.Status) {
	if old.Previous == "" || old.Previous == old.Version {
		return
	}
	prev, err := readExec(p, old.ID, old.Previous, old.PreviousSHA256)
	if err != nil || prev.info == nil {
		return
	}
	// The registry keeps the old executable if edited or currently running.
	path := filepath.Join(Registry(p).Root, old.ID, old.Previous, "dk-"+old.ID)
	if checkMetadata(p.Data, path) != nil {
		return
	}
	if _, err = os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		_ = prev.remove(p, old.ID)
	}
}
