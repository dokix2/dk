package gitexec

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/dokix2/dk/internal/adapters/githubcli"
	"github.com/dokix2/dk/internal/platform"
)

type Client struct{ Home string }

var errRevision = errors.New("Git commit unavailable")
var revisionPattern = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)

func (c Client) Run(ctx context.Context, dir string, limit int, in io.Reader, args ...string) ([]byte, error) {
	return c.run(ctx, dir, limit, in, "", args...)
}

func (c Client) run(ctx context.Context, dir string, maxBytes int, stdin io.Reader, remote string, args ...string) ([]byte, error) {
	exe := platform.Lookup(c.Home, "git")
	if exe == "" {
		return nil, errors.New("git is required to read this repository")
	}
	// No checkout hooks, pagers, auto-fetch of missing objects, or inherited
	// repository overrides when called from a git hook in another repository.
	env, err := Environment(ctx, dir, remote)
	if err != nil {
		return nil, err
	}
	args = append([]string{"--no-pager", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "submodule.recurse=false"}, args...)
	if remote != "" {
		args = append(BoundedFetch(exe), args...)
		exe = "/bin/sh"
	}
	return platform.RunInput(ctx, 30*time.Second, maxBytes, dir, env, stdin, exe, args...)
}

// Fetch returns a bounded, private bare repository at refs/heads/snapshot.
// The caller removes it. Neither hooks nor the fetched working tree run.
func (c Client) Fetch(ctx context.Context, origin, sha string) (string, error) {
	if !AllowedOrigin(origin) || sha != "HEAD" && !revisionPattern.MatchString(sha) {
		return "", errRevision
	}
	tmp, err := os.MkdirTemp("", "dk-origin-")
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.RemoveAll(tmp)
		}
	}()
	initArgs := []string{"init", "--template=", "-q", "--bare"}
	if len(sha) == 64 {
		initArgs = append(initArgs, "--object-format=sha256")
	}
	if _, err = c.Run(ctx, tmp, 4096, nil, initArgs...); err != nil {
		return "", errRevision
	}
	address := origin
	if repo, ok := githubcli.Repository(origin); ok {
		address = "https://github.com/" + repo + ".git"
	}
	if _, err = c.run(ctx, tmp, 4096, nil, origin, "-c", "fetch.unpackLimit=1", "-c", "http.followRedirects=false", "fetch", "--no-write-fetch-head", "--no-tags", "--depth=1", "--no-recurse-submodules", "--no-auto-maintenance", "--", address, sha+":refs/heads/snapshot"); err != nil {
		return "", errRevision
	}
	if obj, err := c.Run(ctx, tmp, 128, nil, "cat-file", "-t", "refs/heads/snapshot"); err != nil || strings.TrimSpace(string(obj)) != "commit" {
		return "", errRevision
	}
	cleanup = false
	return tmp, nil
}

var gitOrigin = regexp.MustCompile(`^((ssh://(git@)?|https://)[A-Za-z0-9][A-Za-z0-9._-]*(:[0-9]+)?/|git@[A-Za-z0-9][A-Za-z0-9._-]*:)[A-Za-z0-9._/-]+$`)

func AllowedOrigin(s string) bool {
	if _, ok := githubcli.Repository(s); ok {
		return true
	}
	return !strings.ContainsAny(s, "\x00\r\n") && (filepath.IsAbs(s) || gitOrigin.MatchString(s) && !strings.Contains(s, ".."))
}

// Blob reads exactly one regular file. Never follow a symlink or materialize
// any of the other files from a third-party catalog.
func (c Client) Blob(ctx context.Context, origin, name string, limit int) ([]byte, error) {
	dir, err := c.Fetch(ctx, origin, "HEAD")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	row, err := c.Run(ctx, dir, 512, nil, "ls-tree", "-z", "refs/heads/snapshot", "--", name)
	before, file, ok := strings.Cut(string(row), "\t")
	if err != nil || !ok || file != name+"\x00" || (!strings.HasPrefix(before, "100644 blob ") && !strings.HasPrefix(before, "100755 blob ")) {
		return nil, errors.New("expected a regular file at the repository root")
	}
	return c.Run(ctx, dir, limit, nil, "cat-file", "blob", "refs/heads/snapshot:"+name)
}
