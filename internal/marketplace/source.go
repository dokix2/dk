package marketplace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/dokix2/dk/internal/adapters/gitexec"
	"github.com/dokix2/dk/internal/adapters/githubcli"
)

// Provider is the only entry point for remote index bytes. Parse must be
// deterministic and offline, even when a saved catalog's origin is unreachable.
// A recognized but invalid address is an error, not a reason to try a fallback.
type Provider interface {
	Parse(address string) (canonical string, matched bool, err error)
	Read(context.Context, string) ([]byte, error)
}

type Providers []Provider

func Sources(home string) Providers {
	return Providers{
		GitHub{githubcli.Client{Home: home}},
		Git{gitexec.Client{Home: home}},
		Files{},
	}
}

func (sources Providers) parse(from string) (Provider, string, error) {
	if from == "" || strings.ContainsAny(from, "\x00\r\n") {
		return nil, "", errors.New("invalid marketplace address")
	}
	for _, provider := range sources {
		source, ok, err := provider.Parse(from)
		if err != nil {
			return nil, "", err
		}
		if ok {
			return provider, source, nil
		}
	}
	return nil, "", errors.New("expected github:OWNER/REPO, a Git URL or a local JSON index")
}

func (sources Providers) Resolve(from string) (string, error) {
	_, source, err := sources.parse(from)
	return source, err
}

// Validation is mandatory for every provider. Only an explicit local index
// may refer to an asset on this machine.
func (sources Providers) Load(ctx context.Context, source string) (Index, error) {
	provider, canonical, err := sources.parse(source)
	if err != nil || canonical != source {
		return Index{}, errors.New("invalid marketplace location")
	}
	data, err := provider.Read(ctx, canonical)
	if err != nil {
		return Index{}, err
	}
	var index Index
	if err = Decode(data, &index); err != nil {
		return Index{}, err
	}
	return index, index.Validate(Local(source))
}

type GitHub struct{ Client githubcli.Client }

func (GitHub) Parse(from string) (string, bool, error) {
	if !strings.HasPrefix(from, "github:") {
		return "", false, nil
	}
	repo, ok := githubcli.Repository(from)
	if !ok {
		return "", true, errors.New("expected github:OWNER/REPO")
	}
	return "github:" + repo, true, nil
}
func (s GitHub) Read(ctx context.Context, source string) ([]byte, error) {
	return s.Client.Index(ctx, source, MaxBytes)
}

type Git struct{ Client gitexec.Client }

func (Git) Parse(from string) (string, bool, error) {
	if absolute, ok := strings.CutPrefix(from, "git:"); ok {
		if !filepath.IsAbs(absolute) || filepath.Clean(absolute) != absolute {
			return "", true, errors.New("expected git:/absolute/repository")
		}
		return from, true, nil
	}
	if filepath.IsAbs(from) || strings.HasPrefix(from, "github:") || !gitexec.AllowedOrigin(from) {
		return "", false, nil
	}
	return from, true, nil
}
func (s Git) Read(ctx context.Context, source string) ([]byte, error) {
	data, err := s.Client.Blob(ctx, strings.TrimPrefix(source, "git:"), "marketplace.json", MaxBytes)
	if err != nil {
		return nil, errors.New("cannot read marketplace.json, check the Git URL, access and file size")
	}
	return data, nil
}

type Files struct{}

func Local(source string) bool {
	return filepath.IsAbs(source) && filepath.Clean(source) == source && strings.HasSuffix(source, ".json") && !strings.ContainsAny(source, ":\x00\r\n")
}
func (Files) Parse(from string) (string, bool, error) {
	if strings.Contains(from, ":") {
		return "", false, nil
	}
	// Resolving a cached path must not stat its original directory. In
	// particular, searching a saved index must still work on an offline laptop.
	if Local(from) {
		return from, true, nil
	}
	path, err := filepath.Abs(from)
	if err != nil {
		return "", true, err
	}
	if st, e := os.Lstat(path); e == nil && st.IsDir() {
		path = filepath.Join(path, "marketplace.json")
	}
	if !Local(path) {
		return "", true, errors.New("expected a JSON index file or a directory")
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", true, err
	}
	return filepath.Join(dir, filepath.Base(path)), true, nil
}
func (Files) Read(ctx context.Context, path string) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return ReadFile(path)
}
