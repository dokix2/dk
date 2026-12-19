// Package mise runs a minimal, per-operation mise project. No command
// inherits the caller's project, hooks, shell activation or tool overrides.
package mise

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/platform"
)

const Version = "2026.12.9"

type Client struct {
	Bin    string
	Dir    string
	Home   string
	Locked bool
}

func (c Client) run(ctx context.Context, online bool, args ...string) ([]byte, error) {
	if !filepath.IsAbs(c.Bin) || !filepath.IsAbs(c.Dir) {
		return nil, errors.New("invalid mise paths")
	}
	root, err := filepath.EvalSymlinks(c.Dir)
	if err != nil || strings.Contains(root, ":") {
		return nil, errors.New("unsupported mise working directory")
	}
	// Allow only named environment inputs. Never expose raw command output
	// to callers of dk status. Network access requires an explicit request.
	path := platform.AbsolutePath()
	if len(args) > 0 && args[0] == "bootstrap" {
		path = platform.WithTool(c.Home, "brew")
	}
	env := []string{
		"HOME=" + c.Home, "PATH=" + path, "NO_COLOR=1", "LC_ALL=C",
		"MISE_CEILING_PATHS=" + filepath.Dir(root), "MISE_TRUSTED_CONFIG_PATHS=" + root,
		"MISE_CONFIG_DIR=" + filepath.Join(root, "config"),
		// Do not leave tracked-config symlinks or overwrite the user's own
		// last-applied bootstrap record with a temporary dk project.
		"MISE_STATE_DIR=" + filepath.Join(root, "state"),
		"MISE_CACHE_DIR=" + filepath.Join(root, "cache"),
		"MISE_GLOBAL_CONFIG_FILE=" + filepath.Join(root, "global.toml"),
		"MISE_SYSTEM_CONFIG_FILE=" + filepath.Join(root, "system.toml"),
		"MISE_AUTO_INSTALL=false", "MISE_EXEC_AUTO_INSTALL=false", "MISE_NOT_FOUND_AUTO_INSTALL=false", "MISE_NO_HOOKS=1", "MISE_NO_ENV=1", "MISE_SELF_UPDATE_AVAILABLE=false",
		"MISE_OFFLINE=" + strconv.FormatBool(!online), "MISE_LOCKED=" + strconv.FormatBool(c.Locked),
		"HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ANALYTICS=1", "GIT_TERMINAL_PROMPT=0",
	}
	// rustup has its own automatic installer, independent of mise's
	// offline mode. Looking up a missing compiler must stay read-only.
	if len(args) == 0 || args[0] != "bootstrap" || !online {
		env = append(env, "RUSTUP_AUTO_INSTALL=0")
	}
	for _, key := range []string{"USER", "LOGNAME", "TMPDIR", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if v := os.Getenv(key); v != "" {
			env = append(env, key+"="+v)
		}
	}
	d := 15 * time.Second
	if online {
		d = 10 * time.Minute
	}
	return platform.Run(ctx, d, 4<<20, root, env, c.Bin, args...)
}

// Update includes only public version information. Source paths, upstream
// diagnostics and unrelated records are not exposed to the CLI.
type Update struct {
	Name    string `json:"name"`
	Current string `json:"current"`
	Latest  string `json:"latest"`
}

func (c Client) Outdated(ctx context.Context) (map[string]Update, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	b, err := c.run(ctx, true, "outdated", "--no-global", "--bump", "--json")
	if err != nil {
		return nil, errors.New("mise could not check upstream tool versions")
	}
	var updates map[string]Update
	if json.Unmarshal(b, &updates) != nil || updates == nil {
		return nil, errors.New("invalid mise outdated response")
	}
	return updates, nil
}

var releaseRE = regexp.MustCompile(`^([0-9]{4})\.([0-9]{1,2})\.([0-9]{1,3})(?: |$)`)

func (c Client) Check(ctx context.Context) (string, error) {
	b, err := c.run(ctx, false, "--version")
	if err != nil {
		return "", err
	}
	return CheckVersion(strings.TrimSpace(string(b)))
}

// CheckVersion is also used before a personal environment is available.
func CheckVersion(output string) (string, error) {
	m := releaseRE.FindStringSubmatch(output)
	if len(m) == 0 {
		return "", errors.New("unsupported mise build")
	}
	version := strings.Join(m[1:], ".")
	y, _ := strconv.Atoi(m[1])
	month, _ := strconv.Atoi(m[2])
	day, _ := strconv.Atoi(m[3])
	if y*100000+month*1000+day < 202612009 {
		return version, errors.New("mise " + Version + " or newer required")
	}
	return version, nil
}

type Tool struct {
	Version   string `json:"version"`
	Request   string `json:"requested_version"`
	Installed bool   `json:"installed"`
	Path      string `json:"install_path"`
	Active    bool   `json:"active"`
}

func (c Client) Tools(ctx context.Context) (map[string][]Tool, error) {
	b, err := c.run(ctx, false, "ls", "--current", "--project", "--json")
	if err != nil {
		return nil, err
	}
	var t map[string][]Tool
	if err = json.Unmarshal(b, &t); err != nil {
		return nil, errors.New("mise tools protocol error")
	}
	return t, nil
}

// Which asks mise for the public executable. Some backends put launchers
// outside bin/ to set up a private dependency prefix for the child process.
func (c Client) Which(ctx context.Context, name, exe string, tool Tool) (string, error) {
	b, err := c.run(ctx, false, "which", "--tool", name+"@"+tool.Version, "--", exe)
	if err != nil {
		return "", err
	}
	return tool.Executable(strings.TrimSuffix(string(b), "\n"), exe)
}

// Executable validates both mise's selected command and commands shipped in
// the same installation. A symlink into another tool must never be exported.
func (tool Tool) Executable(path, exe string) (string, error) {
	invalid := errors.New("mise executable outside selected installation or unavailable")
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Base(path) != exe || strings.ContainsAny(path, "\x00\r\n:") {
		return "", invalid
	}
	// Reject PATH fallbacks as well as links escaping the reported install.
	inside := func(root, p string) bool {
		rel, err := filepath.Rel(root, p)
		return err == nil && filepath.IsLocal(rel)
	}
	if !inside(tool.Path, path) {
		return "", invalid
	}
	root, err := filepath.EvalSymlinks(tool.Path)
	if err != nil {
		return "", invalid
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil || !inside(root, target) {
		return "", invalid
	}
	if st, err := os.Stat(target); err != nil || !st.Mode().IsRegular() || st.Mode()&0111 == 0 {
		return "", invalid
	}
	return path, nil
}

type Resource struct {
	ID struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"id"`
	Action string `json:"action"`
}

func (c Client) Plan(ctx context.Context) ([]Resource, error) {
	return c.PackagePlan(ctx, false)
}
func (c Client) PackagePlan(ctx context.Context, resolve bool) ([]Resource, error) {
	b, err := c.run(ctx, resolve, "bootstrap", "plan", "--json", "--unprivileged")
	if err != nil {
		return nil, err
	}
	var plan struct {
		Resources []Resource `json:"resources"`
	}
	if err = json.Unmarshal(b, &plan); err != nil || plan.Resources == nil {
		return nil, errors.New("mise bootstrap protocol error")
	}
	return plan.Resources, nil
}

func (c Client) Dots(ctx context.Context) (map[string]string, error) {
	b, err := c.run(ctx, false, "dotfiles", "status", "--json")
	if err != nil {
		return nil, err
	}
	var plan struct {
		Files []struct{ Target, State string }
	}
	if err = json.Unmarshal(b, &plan); err != nil || plan.Files == nil {
		return nil, errors.New("mise dotfiles protocol error")
	}
	result := map[string]string{}
	for _, f := range plan.Files {
		result[f.Target] = f.State
	}
	return result, nil
}

func (c Client) Apply(ctx context.Context, section string) error {
	switch section {
	case "dotfiles", "files", "packages", "tools":
	default:
		return fmt.Errorf("unsupported bootstrap section")
	}
	_, err := c.run(ctx, true, "bootstrap", "--only", section)
	return err
}

var simpleTool = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

// UninstallVersion accepts only one fully qualified release. Never pass a
// prefix, backend override, --project, or --all to the shared mise store.
func (c Client) UninstallVersion(ctx context.Context, name, version string) error {
	if !simpleTool.MatchString(name) || !coretools.Version(version) || coretools.IsCore(name) || name == "dk" {
		return errors.New("expected one registry tool and an exact version")
	}
	_, err := c.run(ctx, false, "uninstall", "--yes", name+"@"+version)
	return err
}
