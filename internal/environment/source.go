package environment

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/dokix2/dk/internal/adapters/githubcli"
	"github.com/dokix2/dk/internal/config"
)

// Source describes a local bootstrap. It cannot be supplied by a fleet controller.
type Source struct {
	From, As, Environment string
	Replace               bool
}

func optionalBinding(p config.Paths) (Binding, error) {
	if err := checkMetadata(p.Config, bindingPath(p)); err != nil {
		return Binding{}, err
	}
	if _, err := os.Lstat(bindingPath(p)); os.IsNotExist(err) {
		return Binding{}, nil
	}
	return ReadBinding(p)
}

func (b Binding) Location() string {
	if b.Origin != "" {
		return b.Origin
	}
	return filepath.Join(b.Dir, b.File)
}

func fileSnapshot(b Binding, revision string) (*Snapshot, error) {
	actual, err := filepath.EvalSymlinks(b.Dir)
	if err != nil || actual != b.Dir {
		return nil, errors.New("environment file directory changed")
	}
	f, err := os.OpenFile(b.Location(), os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, errors.New("cannot read environment file")
	}
	defer f.Close()
	if st, e := f.Stat(); e != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return nil, errors.New("expected a regular TOML file up to 1 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return nil, errors.New("cannot read environment file")
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(data))
	if revision != "" && revision != sum {
		return nil, errors.New("environment file changed, review it again")
	}
	dir, err := os.MkdirTemp("", "dk-file-")
	if err != nil {
		return nil, err
	}
	s := &Snapshot{Binding: b, Root: dir, Revision: sum}
	if err = os.WriteFile(filepath.Join(dir, "dk.toml"), data, 0600); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func resolveSource(src Source, old Binding) (Binding, error) {
	b := Binding{Schema: Schema, Machine: src.As, Environment: src.Environment}
	if b.Machine == "" {
		b.Machine = old.Machine
	}
	if b.Machine == "" {
		b.Machine = "local"
	}
	if !idPattern.MatchString(b.Machine) || b.Environment != "" && !idPattern.MatchString(b.Environment) {
		return b, errors.New("invalid machine or environment name")
	}
	from := src.From
	if from == "" || strings.ContainsAny(from, "\x00\r\n") {
		return b, errors.New("invalid environment source")
	}
	if repo, ok := githubcli.Repository(from); ok {
		from = "github:" + repo
	}
	switch {
	case !filepath.IsAbs(from) && allowedOrigin(from):
		b.Origin = from
	default:
		path, err := filepath.Abs(from)
		if err != nil {
			return b, errors.New("invalid environment source")
		}
		st, err := os.Lstat(path)
		if err != nil || !st.IsDir() && !st.Mode().IsRegular() {
			return b, errors.New("expected a Git directory, a TOML file or a supported Git URL")
		}
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			return b, err
		}
		b.Dir = path
		if !st.IsDir() {
			b.Dir, b.File = filepath.Dir(path), filepath.Base(path)
			if b.File == "dk.toml" {
				if _, e := os.Lstat(filepath.Join(b.Dir, ".git")); e == nil {
					b.File = ""
				}
			}
		} else if _, e := os.Lstat(filepath.Join(path, "HEAD")); e == nil {
			if _, e := os.Lstat(filepath.Join(path, "objects")); e == nil {
				if _, e := os.Lstat(filepath.Join(path, ".git")); os.IsNotExist(e) {
					b.Origin, b.Dir = path, ""
				}
			}
		}
	}
	if old.Location() == b.Location() && b.Environment == "" && !src.Replace {
		b.Environment = old.Environment
	}
	return b, nil
}

// Validate the requested binding before provisioning tools or contacting a host.
func prepareSource(src Source, old Binding) (Binding, error) {
	b, err := resolveSource(src, old)
	if err != nil {
		return Binding{}, err
	}
	if b.Origin == "" {
		if err = b.validate(); err != nil {
			return Binding{}, err
		}
	}
	if old.Schema != 0 && !src.Replace && (b.Location() != old.Location() || b.Machine != old.Machine || b.Environment != old.Environment || (old.Origin == "") != (b.Origin == "")) {
		return Binding{}, errors.New("existing environment binding differs, review it before using --replace")
	}
	return b, nil
}

func setupFrom(ctx context.Context, p config.Paths, old, b Binding, q Request) (Report, error) {
	var s *Snapshot
	var err error
	if b.Origin != "" {
		s, err = fetchSource(ctx, p, b, q.Revision)
		if errors.Is(err, errRevision) {
			if _, github := githubcli.Repository(b.Origin); github {
				return Report{}, errors.New("cannot fetch environment, check GitHub CLI access in this session, repository permissions, network and requested commit")
			}
			return Report{}, errors.New("cannot fetch environment, check Git access and the requested commit")
		}
	} else {
		s, err = OpenSnapshot(ctx, p, b, q.Revision)
	}
	if err != nil {
		return Report{}, err
	}
	defer s.Close()
	c, err := Load(s)
	if err != nil {
		return Report{}, err
	}
	return executeLocal(ctx, p, old, s, c, q)
}
