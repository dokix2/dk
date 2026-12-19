package environment

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/dokix2/dk/internal/config"
)

// Store a single verified snapshot for the active binding. A flat, immutable
// file lets us retire an old copy without deleting arbitrary directory trees.
const maxArchive = 48 << 20

func sourceDir(p config.Paths) string { return filepath.Join(p.Data, "environment", "sources") }
func archivePath(p config.Paths, b Binding) string {
	return filepath.Join(sourceDir(p), b.ArchiveSHA256+".zip")
}

func fetchSource(ctx context.Context, p config.Paths, b Binding, ref string) (*Snapshot, error) {
	if ref == "" {
		ref = "HEAD"
	}
	tmp, err := fetchCommit(ctx, p, b.Origin, ref)
	if err != nil {
		return nil, errRevision
	}
	defer os.RemoveAll(tmp)
	out, err := git(ctx, p, tmp, 128, "rev-parse", "--verify", "refs/heads/snapshot^{commit}")
	b.Revision = strings.TrimSpace(string(out))
	b.Dir = sourceDir(p)
	if err != nil || !revisionPattern.MatchString(b.Revision) || ref != "HEAD" && b.Revision != ref {
		return nil, errRevision
	}
	s, err := commitSnapshot(ctx, p, b, tmp, b.Revision)
	if err != nil {
		return nil, err
	}
	s.archive, err = archiveTree(ctx, s.Root)
	if err != nil {
		s.Close()
		return nil, err
	}
	s.ArchiveSHA256 = fmt.Sprintf("%x", sha256.Sum256(s.archive))
	if err = s.Binding.validate(); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// Sorted paths, fixed headers and no modification times make review IDs
// deterministic. Only the already validated Git tree enters this archive.
func archiveTree(ctx context.Context, root string) ([]byte, error) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	tree := os.DirFS(root)
	err := fs.WalkDir(tree, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("expected a regular snapshot file")
		}
		f, err := tree.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		dst, err := w.CreateHeader(&zip.FileHeader{Name: path, Method: zip.Store})
		if err != nil {
			return err
		}
		_, err = io.Copy(dst, f)
		return err
	})
	if err = errors.Join(err, w.Close()); err != nil {
		return nil, err
	}
	if buf.Len() > maxArchive {
		return nil, errors.New("environment archive is too large")
	}
	return buf.Bytes(), nil
}

func readArchive(p config.Paths, b Binding) ([]byte, error) {
	if b.Dir != sourceDir(p) || !validSHA256(b.ArchiveSHA256) {
		return nil, errors.New("invalid environment archive")
	}
	path := archivePath(p, b)
	if err := checkMetadataSize(p.Data, path, maxArchive); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, maxArchive+1))
	if err != nil || len(buf) > maxArchive || fmt.Sprintf("%x", sha256.Sum256(buf)) != b.ArchiveSHA256 {
		return nil, errors.New("environment archive checksum failed")
	}
	return buf, nil
}

func cachedSnapshot(ctx context.Context, p config.Paths, b Binding, revision string, remoteRequest bool) (*Snapshot, error) {
	if revision != "" && revision != b.Revision {
		if !remoteRequest {
			return nil, errors.New("different commit requested, use dk setup --from with --revision")
		}
		// Only the target can choose the source of a controller's commit.
		return fetchSource(ctx, p, b, revision)
	}
	data, err := readArchive(p, b)
	if err != nil {
		return nil, err
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(reader.File) > 4096 {
		return nil, errors.New("invalid cached environment")
	}
	var total uint64
	for _, f := range reader.File {
		if !fs.ValidPath(f.Name) || f.Name == "." || !f.Mode().IsRegular() || f.Method != zip.Store || f.UncompressedSize64 > 32<<20-total {
			return nil, errors.New("unsafe cached environment entry")
		}
		total += f.UncompressedSize64
	}
	dir, err := os.MkdirTemp("", "dk-env-")
	if err != nil {
		return nil, err
	}
	s := &Snapshot{Binding: b, Root: dir, Revision: b.Revision}
	if err = os.CopyFS(dir, reader); err != nil {
		s.Close()
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func cacheSource(p config.Paths, s *Snapshot) (bool, error) {
	path := archivePath(p, s.Binding)
	if _, err := readArchive(p, s.Binding); err == nil {
		return false, nil
	} else if !os.IsNotExist(err) {
		return false, err
	}
	if err := os.MkdirAll(sourceDir(p), 0700); err != nil {
		return false, err
	}
	if err := checkMetadataSize(p.Data, path, maxArchive); err != nil {
		return false, err
	}
	file, err := os.CreateTemp(sourceDir(p), ".source-")
	if err != nil {
		return false, err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(s.archive)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return false, err
	}
	err = os.Link(file.Name(), path)
	return err == nil, err
}

func retireArchive(p config.Paths, b Binding) {
	if _, err := readArchive(p, b); err == nil {
		_ = os.Remove(archivePath(p, b))
	}
}

func saveBinding(p config.Paths, old, b Binding) error {
	if err := writeMetadata(p.Config, bindingPath(p), b); err != nil {
		return err
	}
	// A modified or unrelated cache is not ours to delete. No globbing,
	// directory removal or writes to the user's original checkout.
	if old.Origin != "" && old.ArchiveSHA256 != b.ArchiveSHA256 {
		retireArchive(p, old)
	}
	return nil
}

func transition(p config.Paths, old Binding, s *Snapshot) *bindingChange {
	if old == s.Binding {
		if len(s.archive) == 0 {
			return nil
		}
		if _, err := readArchive(p, old); err == nil {
			return nil
		}
	}
	before, _ := json.Marshal(old)
	return &bindingChange{before: string(before), save: func() error {
		if err := checkWritable(p.Config, bindingPath(p)); err != nil {
			return err
		}
		created := false
		var err error
		if len(s.archive) != 0 {
			created, err = cacheSource(p, s)
			if err != nil {
				return err
			}
		}
		if err = saveBinding(p, old, s.Binding); err != nil && created && old.ArchiveSHA256 != s.ArchiveSHA256 {
			retireArchive(p, s.Binding)
		}
		return err
	}}
}
