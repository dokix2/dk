package bootstrap

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/platform"
)

// Versions resolves candidates from the same manager that owns the live
// command. In particular an exact request is not proof of availability.
type Versions struct{ Installer }

func (v Versions) Resolve(ctx context.Context, tool, pin string) (coretools.Release, error) {
	if !coretools.IsCore(tool) {
		return coretools.Release{}, errors.New("unsupported release source")
	}
	if coretools.Native.OS == "darwin" {
		if tool == "brew" {
			return officialRelease(ctx, tool, "")
		}
		brew, e := v.brew()
		if e != nil {
			return coretools.Release{}, e
		}
		b, e := platform.Run(ctx, 30*time.Second, 2<<20, "/", v.commandEnv(), brew, "info", "--json=v2", "--formula", tool)
		if e != nil {
			return coretools.Release{}, errors.New("brew formula lookup failed")
		}
		return formulaRelease(b, tool)
	}
	if tool == "mise" {
		return officialRelease(ctx, tool, pin)
	}
	return coretools.Release{}, errors.New("distribution package manager required")
}

func (v Installer) brew() (string, error) {
	brew := coretools.Native.Expected(v.Home, "brew")
	if !coretools.Native.Owned(v.Home, "brew") || !coretools.SameFile(brew, coretools.OnPath("brew")) {
		return "", errors.New("Homebrew path changed")
	}
	return brew, nil
}

func formulaRelease(data []byte, name string) (coretools.Release, error) {
	var body struct {
		Formulae []struct {
			Name, Tap        string
			Versions         struct{ Stable string }
			Disabled, Pinned bool
		}
	}
	if json.Unmarshal(data, &body) != nil || len(body.Formulae) != 1 {
		return coretools.Release{}, errors.New("invalid Homebrew response")
	}
	f := body.Formulae[0]
	if f.Name != name || f.Tap != "homebrew/core" || f.Disabled || !coretools.Version(f.Versions.Stable) {
		return coretools.Release{}, errors.New("no stable Homebrew formula")
	}
	return coretools.Release{Version: f.Versions.Stable, Pinned: f.Pinned}, nil
}

func officialRelease(ctx context.Context, tool, pin string) (coretools.Release, error) {
	repo := "Homebrew/brew"
	if tool == "mise" {
		repo = "jdx/mise"
	}
	suffix := "latest"
	if pin != "" {
		if tool != "mise" || !coretools.Version(pin) {
			return coretools.Release{}, errors.New("unsupported release pin")
		}
		suffix = "tags/v" + pin
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+repo+"/releases/"+suffix, nil)
	if err != nil {
		return coretools.Release{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return coretools.Release{}, errors.New("release lookup unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return coretools.Release{}, errors.New("release metadata unavailable")
	}
	return parseRelease(res.Body, tool, pin)
}

func parseRelease(r io.Reader, tool, pin string) (coretools.Release, error) {
	invalid := errors.New("invalid release metadata")
	var data struct {
		Tag               string `json:"tag_name"`
		Draft, Prerelease bool
		Assets            []struct{ Name, Digest string }
	}
	b, err := io.ReadAll(io.LimitReader(r, (2<<20)+1))
	if err != nil || len(b) > 2<<20 || json.Unmarshal(b, &data) != nil || data.Draft || data.Prerelease {
		return coretools.Release{}, invalid
	}
	result := coretools.Release{Version: strings.TrimPrefix(data.Tag, "v")}
	if !coretools.Version(result.Version) || pin != "" && result.Version != pin {
		return coretools.Release{}, invalid
	}
	if tool == "brew" {
		return result, nil
	}
	if tool != "mise" || coretools.Compare(result.Version, mise.Version) < 0 {
		return coretools.Release{}, invalid
	}
	for _, a := range data.Assets {
		if a.Name != mise.ReleaseName(result.Version) {
			continue
		}
		hash, ok := strings.CutPrefix(a.Digest, "sha256:")
		if _, err := hex.DecodeString(hash); err != nil || !ok || len(hash) != 64 || result.SHA256 != "" {
			return coretools.Release{}, invalid
		}
		result.SHA256 = hash
	}
	if result.SHA256 == "" {
		return coretools.Release{}, invalid
	}
	return result, nil
}

// Upgrade never installs a missing package or chooses another backend.
func (v Versions) Upgrade(ctx context.Context, tool, current string, r coretools.Release) error {
	if !coretools.IsCore(tool) || !coretools.Version(r.Version) || !coretools.Version(current) || coretools.Compare(current, r.Version) >= 0 || r.Pinned {
		return errors.New("invalid upgrade")
	}
	if !coretools.Native.Owned(v.Home, tool) {
		return errors.New("tool ownership changed")
	}
	if coretools.Native.OS != "darwin" {
		if tool != "mise" {
			return errors.New("distribution package manager required")
		}
		old, err := officialRelease(ctx, "mise", current)
		if err != nil {
			return err
		}
		return mise.Upgrade(ctx, v.Home, old, r)
	}
	brew, err := v.brew()
	if err != nil {
		return err
	}
	args := []string{"update"}
	if tool != "brew" {
		latest, err := v.Resolve(ctx, tool, "")
		if err != nil || latest != r {
			return errors.New("Homebrew candidate changed")
		}
		args = []string{"upgrade", "--formula", tool}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	code, err := platform.Foreground(ctx, brew, args, v.commandEnv(), v.In, v.Log, v.Log)
	if err != nil || code != 0 {
		return errors.New("Homebrew upgrade failed")
	}
	return nil
}
