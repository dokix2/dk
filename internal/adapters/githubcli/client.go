// Package githubcli reads GitHub data with the existing gh identity or, for
// public host updates, anonymously over HTTPS. Response bodies stay private.
package githubcli

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/dokix2/dk/internal/platform"
)

const repoPattern = `[a-zA-Z0-9][a-zA-Z0-9-]{0,38}/[a-zA-Z0-9][a-zA-Z0-9_.-]{0,99}`

var repository = regexp.MustCompile(`^github:(` + repoPattern + `)$`)
var release = regexp.MustCompile(`^github-release:(` + repoPattern + `)/([a-zA-Z0-9][a-zA-Z0-9._+-]{0,149})/([a-zA-Z0-9][a-zA-Z0-9._+-]{0,199})$`)

type Client struct{ Home string }

func Repository(source string) (string, bool) {
	match := repository.FindStringSubmatch(source)
	if match == nil || strings.Contains(match[1], "..") {
		return "", false
	}
	return strings.ToLower(match[1]), true
}
func IsRelease(ref string) bool { return release.MatchString(ref) }

func environment() []string {
	return append(platform.EnvExcept("GH_FORCE_TTY=", "GH_PROMPT_DISABLED=", "GH_NO_UPDATE_NOTIFIER=", "GH_HOST=", "GH_DEBUG="),
		"GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "GH_HOST=github.com")
}

func (c Client) Index(ctx context.Context, source string, limit int) ([]byte, error) {
	repo, ok := Repository(source)
	if !ok {
		return nil, errors.New("invalid GitHub repository")
	}
	gh := platform.Lookup(c.Home, "gh")
	if gh == "" {
		return nil, errors.New("GitHub CLI (gh) is required to read a GitHub marketplace, preview dk setup --github")
	}
	data, err := platform.Run(ctx, 30*time.Second, limit, c.Home, environment(), gh, "api", "--hostname", "github.com", "--method", "GET", "-H", "Accept: application/vnd.github.raw+json", "repos/"+repo+"/contents/marketplace.json")
	if err != nil {
		return nil, errors.New("cannot read marketplace.json, check GitHub access, file size and connection")
	}
	return data, nil
}

func (c Client) Download(ctx context.Context, dir, ref string, dst io.Writer) error {
	parts := release.FindStringSubmatch(ref)
	if parts == nil {
		return errors.New("invalid GitHub release")
	}
	gh := platform.Lookup(c.Home, "gh")
	if gh == "" {
		return errors.New("GitHub CLI (gh) unavailable for release download, preview dk setup --github")
	}
	cmd := exec.CommandContext(ctx, gh, "release", "download", parts[2], "--repo", "github.com/"+parts[1], "--pattern", parts[3], "--output", "-")
	cmd.Dir = dir
	cmd.Env = environment()
	cmd.Stdout = dst
	if err := platform.RunGroup(cmd); err != nil {
		return errors.New("GitHub release download failed, check connection, repository access and asset name")
	}
	return nil
}
