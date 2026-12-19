package environment

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/resources"
	"github.com/dokix2/dk/internal/strictjson"
	wire "github.com/dokix2/dk/protocol/resourcev1"
)

type resourceFile struct {
	resources.State
	Checksum string `json:"checksum"`
}

func resourcePath(p config.Paths) string { return filepath.Join(p.Data, "resources", "state.json") }

func validResourceState(s resources.State) bool {
	if s.Schema != 1 || s.Active == nil || s.Pending == nil || s.Sources == nil || len(s.Active) > 4096 || len(s.Pending) > wire.MaxItems || len(s.Sources) > 256 {
		return false
	}
	for name, source := range s.Sources {
		manager, alias, ok := strings.Cut(name, "/")
		if !ok || !ValidFeatureName(manager) || !features.ValidID(alias) || !validResourceSource(source) {
			return false
		}
	}
	slots := map[string]string{}
	for id, r := range s.Protected() {
		key := strings.TrimSuffix(id, ":pending")
		if !r.Valid() || r.ID() != key || !validResourceSource(r.Source) {
			return false
		}
		if owner := slots[r.Location]; owner != "" && owner != key {
			return false
		}
		slots[r.Location] = key
	}
	for id, t := range s.Pending {
		if !validSHA256(t.ID) || !validSHA256(t.Plan) || !validSHA256(t.ManagerDigest) || !validSHA256(t.Prepared) {
			return false
		}
		if _, ok := s.Active[id]; !ok && t.Next == nil {
			return false
		}
	}
	return true
}

func readOwnership(path string) ([]byte, error) {
	st, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 8<<20 {
		return nil, resources.ErrState
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	now, e := f.Stat()
	if e != nil || !os.SameFile(st, now) {
		return nil, resources.ErrState
	}
	b, e := io.ReadAll(io.LimitReader(f, 8<<20+1))
	if e != nil || len(b) > 8<<20 {
		return nil, resources.ErrState
	}
	return b, nil
}

func loadResources(p config.Paths) (resources.State, error) {
	path := resourcePath(p)
	if checkMetadata(p.Data, path) != nil {
		return resources.State{}, resources.ErrState
	}
	b, err := readOwnership(path)
	if errors.Is(err, os.ErrNotExist) {
		// An existing directory with a missing file can be a deleted receipt.
		if _, e := os.Lstat(filepath.Dir(path)); errors.Is(e, os.ErrNotExist) {
			return resources.Empty(), nil
		}
		return resources.State{}, resources.ErrState
	}
	var f resourceFile
	if err != nil || strictjson.Decode(b, &f) != nil || !validResourceState(f.State) || f.Checksum != digestJSON(f.State) {
		return resources.State{}, resources.ErrState
	}
	return f.State, nil
}
func saveResources(p config.Paths, s resources.State) error {
	if !validResourceState(s) {
		return resources.ErrState
	}
	f := resourceFile{s, digestJSON(s)}
	// Compact encoding keeps manager payloads canonical across reads.
	return saveResourceFile(p, f)
}

func saveResourceFile(p config.Paths, f resourceFile) error {
	path := resourcePath(p)
	if checkWritable(p.Data, path) != nil {
		return resources.ErrState
	}
	b, err := json.Marshal(f)
	var roundtrip resourceFile
	if err != nil || len(b) > 8<<20 || strictjson.Decode(b, &roundtrip) != nil || digestJSON(roundtrip.State) != f.Checksum {
		return resources.ErrState
	}
	if _, err = os.Lstat(filepath.Dir(path)); errors.Is(err, os.ErrNotExist) {
		// Publish the initial store as a complete directory. A crash creating
		// its temporary file must not look like a deleted active registry.
		if err = os.MkdirAll(p.Data, 0700); err != nil {
			return err
		}
		dir, err := os.MkdirTemp(p.Data, ".resources-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if err = config.Write(filepath.Join(dir, filepath.Base(path)), b); err != nil {
			return err
		}
		return os.Rename(dir, filepath.Dir(path))
	}
	return config.Write(path, b)
}
