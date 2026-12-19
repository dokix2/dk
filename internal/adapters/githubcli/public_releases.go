package githubcli

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/dokix2/dk/internal/coretools"
)

// PublicReleases serves the embedded public update channel. A failed read
// never triggers a login, a call to gh or a change of repository.
type PublicReleases struct {
	transport http.RoundTripper
}

func (c PublicReleases) get(ctx context.Context, path string, asset bool) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/"+path, nil)
	if err != nil {
		return nil, errMetadata
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if asset {
		req.Header.Set("Accept", "application/octet-stream")
	}
	client := http.Client{Transport: c.transport, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		// The asset API may redirect to a short-lived download. Never forward
		// a redirect to another repository, a local endpoint or plain HTTP.
		if asset && len(via) <= 3 && r.URL.Scheme == "https" && r.URL.User == nil {
			switch r.URL.Host {
			case "release-assets.githubusercontent.com", "objects.githubusercontent.com":
				return nil
			}
		}
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// An error string from a redirect could contain a signed URL.
		return nil, errors.New("could not reach the public dk release, check the connection")
	}
	if resp.StatusCode == http.StatusOK {
		return resp.Body, nil
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0" {
		return nil, errors.New("GitHub API rate limit reached, retry the update later")
	}
	return nil, errors.New("public dk release unavailable, check the repository and published version")
}

func (c PublicReleases) Resolve(ctx context.Context, source, version, name string) (coretools.Distribution, error) {
	var empty coretools.Distribution
	repo, path, err := releasePath(source, version)
	if err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	body, err := c.get(ctx, path, false)
	if err != nil {
		return empty, err
	}
	defer body.Close()
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil || len(data) > limit {
		return empty, errMetadata
	}
	return parseRelease(data, "github:"+repo, version, name)
}

func (c PublicReleases) Fetch(ctx context.Context, source string, id int64, dst io.Writer) error {
	path, err := assetPath(source, id)
	if err != nil {
		return err
	}
	body, err := c.get(ctx, path, true)
	if err != nil {
		return err
	}
	defer body.Close()
	// SelfUpdater supplies the deadline, enforces the approved size and
	// verifies the digest before it can install anything.
	_, err = io.Copy(dst, body)
	return err
}
