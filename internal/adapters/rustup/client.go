// Package rustup verifies mise's shared Rust proxies and selects an already
// installed toolchain. Only mise is allowed to install a missing toolchain.
package rustup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/platform"
)

type Client struct{ Home string }

func (c Client) Bin() string { return filepath.Join(c.Home, ".cargo", "bin") }

type State struct {
	Installed bool
	Default   string
	Identity  string
}

func (s State) Matches(version string) bool {
	return s.Default == version || strings.HasPrefix(s.Default, version+"-")
}

func (s State) Fingerprint() string { return s.Identity + "/" + s.Default }

var (
	ErrLayout  = errors.New("unsupported rustup layout")
	ErrProxies = errors.New("incomplete rustup proxies")
	ErrAbsent  = errors.New("missing rustup toolchain")
	channel    = regexp.MustCompile("^(stable|beta|nightly|[0-9]+[.][0-9]+[.][0-9]+)(-[a-zA-Z0-9_]+)*$")
)

// Inspect never executes a proxy. A rustup proxy may be a hard link, or a
// symlink to the manager. Verify all three before trusting any of them.
func (c Client) Inspect() (State, error) {
	var state State
	if !filepath.IsAbs(c.Home) {
		return state, ErrLayout
	}
	for key, dir := range map[string]string{"CARGO_HOME": ".cargo", "RUSTUP_HOME": ".rustup"} {
		if v := os.Getenv(key); v != "" && filepath.Clean(v) != filepath.Join(c.Home, dir) {
			return state, ErrLayout
		}
	}
	for _, dir := range []string{".cargo", ".cargo/bin", ".rustup", ".rustup/toolchains"} {
		st, err := os.Lstat(filepath.Join(c.Home, dir))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			return state, ErrLayout
		}
	}
	manager := filepath.Join(c.Bin(), "rustup")
	st, err := os.Lstat(manager)
	if os.IsNotExist(err) {
		for _, rel := range []string{".cargo/bin/rustc", ".cargo/bin/cargo", ".rustup/settings.toml", ".rustup/toolchains"} {
			if _, e := os.Lstat(filepath.Join(c.Home, rel)); !os.IsNotExist(e) {
				return state, ErrProxies
			}
		}
		return state, nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 || st.Mode().Perm()&0022 != 0 {
		return state, ErrProxies
	}
	stat := st.Sys().(*syscall.Stat_t)
	if stat.Uid != uint32(os.Geteuid()) {
		return state, ErrLayout
	}
	for _, name := range []string{"rustc", "cargo"} {
		if !coretools.SameFile(filepath.Join(c.Bin(), name), manager) {
			return state, ErrProxies
		}
	}
	state.Installed = true
	state.Identity = fmt.Sprintf("%d:%d:%d:%d", stat.Dev, stat.Ino, st.Size(), st.ModTime().UnixNano())
	settings := filepath.Join(c.Home, ".rustup/settings.toml")
	info, err := os.Lstat(settings)
	if os.IsNotExist(err) {
		return state, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 || info.Mode().Perm()&0022 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return state, ErrLayout
	}
	var cfg struct {
		Default string `toml:"default_toolchain"`
	}
	data, err := os.ReadFile(settings)
	if err != nil || toml.Unmarshal(data, &cfg) != nil || (cfg.Default != "" && !channel.MatchString(cfg.Default)) {
		return state, ErrLayout
	}
	state.Default = cfg.Default
	return state, nil
}

func (c Client) run(ctx context.Context, version, name string, args ...string) (string, error) {
	env := []string{"HOME=" + c.Home, "PATH=" + c.Bin() + ":/usr/bin:/bin", "LC_ALL=C", "RUSTUP_AUTO_INSTALL=0", "CARGO_NET_OFFLINE=true",
		"CARGO_HOME=" + filepath.Dir(c.Bin()), "RUSTUP_HOME=" + filepath.Join(c.Home, ".rustup")}
	if version != "" {
		env = append(env, "RUSTUP_TOOLCHAIN="+version)
	}
	out, err := platform.Run(ctx, 5*time.Second, 16<<10, "/", env, filepath.Join(c.Bin(), name), args...)
	return strings.TrimSpace(string(out)), err
}

func (c Client) release(ctx context.Context, override, name string) string {
	line, err := c.run(ctx, override, name, "--version")
	fields := strings.Fields(line)
	if err != nil || len(fields) < 2 || fields[0] != name || !coretools.Version(fields[1]) {
		return ""
	}
	return fields[1]
}

// Show a moving channel's current release in the plan without ever
// downloading a toolchain or applying an override from the caller's repo.
func (c Client) Current(ctx context.Context, name string) string {
	if name != "rustc" && name != "cargo" {
		return ""
	}
	state, err := c.Inspect()
	if err != nil || !state.Installed || state.Default == "" {
		return ""
	}
	return c.release(ctx, "", name)
}

// Evaluate the public proxies outside any repository. The default may be
// a moving channel even when it currently reports the exact locked version.
func (c Client) Verify(ctx context.Context, version string) error {
	if !coretools.Version(version) {
		return ErrLayout
	}
	state, err := c.Inspect()
	if err != nil || !state.Installed {
		return ErrProxies
	}
	// Removing an individual toolchain leaves the mise proxy link intact.
	// Treat absence as repairable, and a replaced binary as a conflict.
	dirs, err := os.ReadDir(filepath.Join(c.Home, ".rustup/toolchains"))
	if err != nil && !os.IsNotExist(err) {
		return ErrLayout
	}
	found := false
	for _, d := range dirs {
		if d.Name() == version || strings.HasPrefix(d.Name(), version+"-") {
			if !d.IsDir() {
				return ErrLayout
			}
			found = true
		}
	}
	if !found {
		return ErrAbsent
	}
	override := version
	if state.Matches(version) {
		override = "" // also verify the effective default outside a project
	}
	// A Rust patch release can reuse Cargo from an earlier patch.
	series := version[:strings.LastIndexByte(version, '.')+1]
	if c.release(ctx, override, "rustc") != version || !strings.HasPrefix(c.release(ctx, override, "cargo"), series) {
		return errors.New("rustup toolchain unavailable or changed")
	}
	return nil
}

// SetDefault never searches PATH and never overrides a project. Recheck
// ownership and the prior setting immediately before the only write.
func (c Client) SetDefault(ctx context.Context, before State, next string) error {
	if !before.Installed || (next != "none" && !channel.MatchString(next)) {
		return ErrLayout
	}
	now, err := c.Inspect()
	if err != nil || now != before {
		return errors.New("rustup selection changed")
	}
	if next != "none" {
		path, err := c.run(ctx, "", "rustup", "which", "--toolchain", next, "rustc")
		rel, e := filepath.Rel(filepath.Join(c.Home, ".rustup/toolchains"), path)
		if err != nil || e != nil || !filepath.IsLocal(rel) || filepath.Base(path) != "rustc" {
			return errors.New("rustup target not installed")
		}
	}
	_, err = c.run(ctx, "", "rustup", "default", next)
	return err
}
