package features

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/dokix2/dk/internal/adapters/githubcli"
)

// A transport supplies bytes. It does not choose the release, validate its
// digest, write the registry, or execute code. Accepts must not perform I/O.
type Transport interface {
	Accepts(source string, allowLocal bool) bool
	Fetch(context.Context, Transfer, io.Writer) error
}

type Transfer struct {
	Source  string
	BaseDir string // only for relative files
	WorkDir string // private temporary directory
}

type Transports []Transport

func DefaultTransports() Transports {
	return Transports{GitHubRelease{}, HTTPS{}, LocalFiles{}}
}

func (t Transports) resolve(source string, allowLocal bool) Transport {
	if t == nil {
		t = DefaultTransports()
	}
	for _, provider := range t {
		if provider.Accepts(source, allowLocal) {
			return provider
		}
	}
	return nil
}

func (r Registry) download(ctx context.Context, p Plan, stage string, dst io.Writer) error {
	transport := r.Transports.resolve(p.Source, true)
	if transport == nil {
		return ErrUnsupported
	}
	dir := r.LocalSourceDir
	if dir == "" {
		dir = filepath.Dir(p.ManifestPath)
	}
	return transport.Fetch(ctx, Transfer{Source: p.Source, BaseDir: dir, WorkDir: stage}, dst)
}

type GitHubRelease struct{}

func (GitHubRelease) Accepts(source string, _ bool) bool { return githubcli.IsRelease(source) }
func (GitHubRelease) Fetch(ctx context.Context, t Transfer, dst io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return (githubcli.Client{Home: home}).Download(ctx, t.WorkDir, t.Source, dst)
}

type LocalFiles struct{}

func (LocalFiles) Accepts(source string, allowLocal bool) bool {
	return allowLocal && fs.ValidPath(source) && source != "." && !strings.ContainsAny(source, ":\\\x00\r\n")
}
func (LocalFiles) Fetch(ctx context.Context, t Transfer, dst io.Writer) error {
	root, err := os.OpenRoot(t.BaseDir)
	if err != nil {
		return err
	}
	defer root.Close()
	st, err := root.Lstat(t.Source)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() > maxArtifact {
		return fmt.Errorf("%w: expected a regular release file", ErrConflict)
	}
	file, err := root.OpenFile(t.Source, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	if opened, e := file.Stat(); e != nil || !os.SameFile(st, opened) {
		return ErrConflict
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	_, err = io.Copy(dst, file)
	return err
}

type HTTPS struct{ Client *http.Client }

func (HTTPS) Accepts(source string, _ bool) bool {
	if !strings.HasPrefix(source, "https://") || strings.ContainsAny(source, "?#\\ \r\n\t") {
		return false
	}
	u, err := url.Parse(source)
	return err == nil && u.Hostname() != "" && u.User == nil
}
func (h HTTPS) Fetch(ctx context.Context, t Transfer, dst io.Writer) error {
	var client http.Client
	if h.Client != nil {
		client = *h.Client
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || req.URL.Scheme != "https" || req.URL.User != nil {
			return errors.New("unsafe release redirect")
		}
		if h.Client != nil && h.Client.CheckRedirect != nil {
			return h.Client.CheckRedirect(req, via)
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.Source, nil)
	if err != nil {
		return errors.New("invalid release URL")
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Redirects can include signed URLs. Keep error bodies and URLs out
		// of logs and diagnostics.
		return errors.New("could not download feature release over HTTPS")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > maxArtifact {
		return fmt.Errorf("invalid feature release response (HTTP %d)", resp.StatusCode)
	}
	if _, err = io.Copy(dst, resp.Body); err != nil {
		return errors.New("could not transfer feature release")
	}
	return nil
}
