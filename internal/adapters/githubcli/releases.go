package githubcli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/platform"
)

// Releases reads public or private releases using the same GitHub CLI identity
// as the marketplace. Neither the publisher nor the payload supplies a URL.
type Releases struct {
	Home   string
	lookup func(string, string) string
}

func (c Releases) cli() (string, error) {
	lookup := c.lookup
	if lookup == nil {
		lookup = platform.Lookup
	}
	gh := lookup(c.Home, "gh")
	if gh == "" {
		return "", errors.New("GitHub CLI (gh) unavailable for dk releases, preview dk setup --github")
	}
	return gh, nil
}

var errMetadata = errors.New("expected a published stable dk release with one matching asset and SHA-256 digest")

func releasePath(source, version string) (repo, path string, err error) {
	repo, ok := Repository(source)
	if !ok || version != "" && !coretools.Version(version) {
		return "", "", errMetadata
	}
	suffix := "latest"
	if version != "" {
		suffix = "tags/v" + version
	}
	return repo, "repos/" + repo + "/releases/" + suffix, nil
}

func (c Releases) Resolve(ctx context.Context, source, version, name string) (coretools.Distribution, error) {
	var empty coretools.Distribution
	repo, path, err := releasePath(source, version)
	if err != nil {
		return empty, err
	}
	gh, err := c.cli()
	if err != nil {
		return empty, err
	}
	data, err := platform.Run(ctx, 30*time.Second, 2<<20, c.Home, environment(), gh,
		"api", "--hostname", "github.com", "--method", "GET", "-H", "Accept: application/vnd.github+json", path)
	if err != nil {
		if ctx.Err() != nil {
			return empty, ctx.Err()
		}
		return empty, errors.New("cannot read dk release, check repository, published version, GitHub access and connection")
	}
	return parseRelease(data, "github:"+repo, version, name)
}

func parseRelease(data []byte, source, version, name string) (coretools.Distribution, error) {
	var r struct {
		ID                int64
		Tag               string `json:"tag_name"`
		Draft, Prerelease *bool
		Assets            []struct {
			ID, Size            int64
			Name, Digest, State string
		}
	}
	var out coretools.Distribution
	if json.Unmarshal(data, &r) != nil || r.ID <= 0 || r.Draft == nil || *r.Draft || r.Prerelease == nil || *r.Prerelease {
		return out, errMetadata
	}
	v, ok := strings.CutPrefix(r.Tag, "v")
	if !ok || !coretools.Version(v) || version != "" && v != version {
		return out, errMetadata
	}
	for _, a := range r.Assets {
		if a.Name != name {
			continue
		}
		hash, ok := strings.CutPrefix(a.Digest, "sha256:")
		if out.AssetID != 0 || !ok || len(hash) != 64 || a.State != "uploaded" || a.ID <= 0 || a.Size <= 0 {
			return coretools.Distribution{}, errMetadata
		}
		out = coretools.Distribution{Source: source, Version: v, ReleaseID: r.ID, AssetID: a.ID, Name: name, Size: a.Size, SHA256: hash}
	}
	if out.AssetID == 0 {
		return out, errMetadata
	}
	return out, nil
}

func assetPath(source string, id int64) (string, error) {
	repo, ok := Repository(source)
	if !ok || id <= 0 {
		return "", errMetadata
	}
	return "repos/" + repo + "/releases/assets/" + strconv.FormatInt(id, 10), nil
}

func (c Releases) Fetch(ctx context.Context, source string, id int64, dst io.Writer) error {
	path, err := assetPath(source, id)
	if err != nil {
		return err
	}
	gh, err := c.cli()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, gh, "api", "--hostname", "github.com", "--method", "GET", "-H", "Accept: application/octet-stream", path)
	cmd.Dir, cmd.Env, cmd.Stdout = c.Home, environment(), dst
	if err = platform.RunGroup(cmd); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("dk release download failed, check connection, asset and repository access")
	}
	return nil
}
