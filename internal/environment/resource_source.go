package environment

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/resources"
)

// The content catalog is a distinct source namespace. Never interpret the
// program marketplace, environment, or a plugin's executable as content.
func validResourceSource(s resources.Source) bool {
	return s.Origin != "" && len(s.Origin) <= 2048 && allowedOrigin(s.Origin) &&
		(s.Git || filepath.IsAbs(s.Origin)) && s.Origin != "/" && (s.Path == "" || safeRelative(s.Path))
}
func resolveResourceSource(from, path string) (resources.Source, error) {
	if from == "" || strings.ContainsAny(from, "\x00\r\n") {
		return resources.Source{}, resources.ErrSource
	}
	s := resources.Source{Origin: from, Path: path, Git: true}
	if !allowedOrigin(from) || filepath.IsAbs(from) {
		full, err := filepath.Abs(from)
		if err != nil {
			return s, resources.ErrSource
		}
		st, err := os.Lstat(full)
		if err != nil || !st.IsDir() {
			return s, resources.ErrSource
		}
		full, err = filepath.EvalSymlinks(full)
		if err != nil {
			return s, resources.ErrSource
		}
		s.Origin = full
		_, repo := os.Lstat(filepath.Join(full, ".git"))
		_, bare := os.Lstat(filepath.Join(full, "HEAD"))
		s.Git = repo == nil || bare == nil
	}
	if !validResourceSource(s) {
		return s, resources.ErrSource
	}
	return s, nil
}

type resourceSnapshot struct {
	Source         resources.Source
	Root, Revision string
	temp           string
}

func (s *resourceSnapshot) Close() {
	if s.temp != "" {
		os.RemoveAll(s.temp)
		s.temp = ""
	}
}

func readResourceSource(ctx context.Context, p config.Paths, s resources.Source) (*resourceSnapshot, error) {
	if !validResourceSource(s) {
		return nil, resources.ErrSource
	}
	tmp, err := os.MkdirTemp("", "dk-content-*")
	if err != nil {
		return nil, err
	}
	view := &resourceSnapshot{Source: s, temp: tmp, Root: filepath.Join(tmp, s.Path)}
	ok := false
	defer func() {
		if !ok {
			view.Close()
		}
	}()
	if s.Git {
		repo, e := fetchCommit(ctx, p, s.Origin, "HEAD")
		if e != nil {
			return nil, resources.ErrSource
		}
		defer os.RemoveAll(repo)
		head, e := git(ctx, p, repo, 128, "rev-parse", "--verify", "refs/heads/snapshot^{commit}")
		view.Revision = strings.TrimSpace(string(head))
		if e != nil || !revisionPattern.MatchString(view.Revision) {
			return nil, resources.ErrSource
		}
		if e = extractTree(ctx, p, repo, view.Revision, tmp, validateContentTree); e != nil {
			if errors.Is(e, resources.ErrMixedMarket) {
				return nil, e
			}
			return nil, resources.ErrSource
		}
	} else {
		for _, base := range []string{s.Origin, filepath.Join(s.Origin, s.Path)} {
			if _, e := os.Lstat(filepath.Join(base, "marketplace.json")); e == nil {
				return nil, resources.ErrMixedMarket
			}
		}
		if pathsOverlap(tmp, s.Origin) {
			return nil, resources.ErrSource
		}
		view.Revision, err = copyResourceTree(ctx, s.Origin, tmp)
		if errors.Is(err, resources.ErrMixedMarket) {
			return nil, err
		}
		if err != nil {
			return nil, resources.ErrSource
		}
	}
	for _, root := range []string{tmp, view.Root} {
		if _, e := os.Lstat(filepath.Join(root, "marketplace.json")); !errors.Is(e, fs.ErrNotExist) {
			return nil, resources.ErrMixedMarket
		}
	}
	if st, e := os.Lstat(view.Root); e != nil || !st.IsDir() {
		return nil, resources.ErrSource
	}
	ok = true
	return view, nil
}

// The environment reader only provides bounded Git blobs. A content
// marketplace adds stricter rules without changing any environment policy.
func validateContentTree(files []blob) error {
	seen := map[string]bool{}
	for _, f := range files {
		name := strings.ToLower(f.name)
		if filepath.Base(name) == "marketplace.json" {
			return resources.ErrMixedMarket
		}
		if f.executable || seen[name] || !safeRelative(f.name) {
			return resources.ErrSource
		}
		seen[name] = true
	}
	return nil
}

// A local snapshot cannot change while a manager is applying it. It has
// the same file and size limits as a Git tree, with no executable content.
func copyResourceTree(ctx context.Context, from, to string) (string, error) {
	root, err := os.OpenRoot(from)
	if err != nil {
		return "", err
	}
	defer root.Close()
	h := sha256.New()
	count, remaining := 0, int64(32<<20)
	seen := map[string]bool{}
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if name == "." {
			return nil
		}
		lower := strings.ToLower(name)
		if filepath.Base(lower) == "marketplace.json" {
			return resources.ErrMixedMarket
		}
		count++
		if count > 4096 || seen[lower] || !safeRelative(name) || strings.ContainsRune(name, '\t') || strings.Contains("/"+lower+"/", "/.git/") {
			return resources.ErrSource
		}
		seen[lower] = true
		dest := filepath.Join(to, name)
		if d.IsDir() {
			return os.Mkdir(dest, 0700)
		}
		info, e := d.Info()
		if e != nil || !info.Mode().IsRegular() || info.Mode()&0111 != 0 || info.Size() > remaining {
			return resources.ErrSource
		}
		f, e := root.Open(name)
		if e != nil {
			return e
		}
		defer f.Close()
		if now, e := f.Stat(); e != nil || !os.SameFile(info, now) {
			return resources.ErrSource
		}
		b, e := io.ReadAll(io.LimitReader(f, info.Size()+1))
		if e != nil || int64(len(b)) != info.Size() {
			return resources.ErrSource
		}
		remaining -= int64(len(b))
		fmt.Fprintf(h, "%d:%s:%x", len(name), name, sha256.Sum256(b))
		return os.WriteFile(dest, b, 0600)
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
