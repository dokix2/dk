package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/platform"
)

// Apps uses the same verified Homebrew installation as the core tools.
// The environment supplies a token, never a tap, URL or installer command.
type Apps struct {
	Installer
	SystemDir string
}

type AppRelease struct {
	Version     string
	SHA256      string
	PackageFile string
}

const PackageInstaller = "pkg"

var caskName = regexp.MustCompile(`^[a-z0-9][a-z0-9+_.@-]*$`)

func ValidCask(name string) bool {
	return caskName.MatchString(name) && !strings.Contains(name, "..")
}

func (a Apps) systemDir() string {
	if a.SystemDir != "" {
		return a.SystemDir
	}
	return "/Applications"
}

// Existing never runs the app or loads its preferences. A broken link, a
// partial bundle or two different copies cannot be treated as an empty slot.
func (a Apps) Existing(ctx context.Context, name, bundle string) (string, string) {
	if name == "" || filepath.Base(name) != name || !strings.HasSuffix(name, ".app") {
		return "", "invalid_app_bundle"
	}
	var found string
	for _, root := range []string{a.systemDir(), filepath.Join(a.Home, "Applications")} {
		path := filepath.Join(root, name)
		st, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !st.IsDir() {
			return path, "invalid_app_bundle"
		}
		if found != "" && !coretools.SameFile(found, path) {
			return found, "multiple_app_copies"
		}
		plist := filepath.Join(path, "Contents", "Info.plist")
		info, err := os.Lstat(plist)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 8<<20 {
			return path, "invalid_app_bundle"
		}
		field := func(key string) (string, error) {
			data, err := platform.Run(ctx, 5*time.Second, 1024, "/", []string{"LC_ALL=C"}, "/usr/bin/plutil",
				"-extract", key, "raw", plist)
			return strings.TrimSpace(string(data)), err
		}
		id, err := field("CFBundleIdentifier")
		if err != nil || id == "" || bundle != "" && id != bundle {
			return path, "app_identity_mismatch"
		}
		command, err := field("CFBundleExecutable")
		if err != nil || command == "" || filepath.Base(command) != command ||
			!executable(filepath.Join(path, "Contents", "MacOS", command)) {
			return path, "invalid_app_bundle"
		}
		found = path
	}
	return found, ""
}

func (a Apps) Resolve(ctx context.Context, token, app string) (AppRelease, error) {
	data, err := a.caskInfo(ctx, token)
	if err != nil {
		return AppRelease{}, err
	}
	return appRelease(data, token, app)
}

func (a Apps) caskInfo(ctx context.Context, token string) ([]byte, error) {
	brew, err := a.brew()
	if err != nil || !ValidCask(token) {
		return nil, errors.New("Homebrew or cask unavailable")
	}
	return platform.Run(ctx, 45*time.Second, 2<<20, "/", a.commandEnv(), brew, "info", "--json=v2", "--cask", token)
}

type caskMetadata struct {
	Token, Tap, Version, SHA256 string
	Installed                   any
	Disabled                    bool
	Artifacts                   []map[string]json.RawMessage
}

var errCask = errors.New("unexpected Homebrew cask metadata")

func parseCask(data []byte, token string) (caskMetadata, error) {
	var result struct{ Casks []caskMetadata }
	if json.Unmarshal(data, &result) != nil || len(result.Casks) != 1 {
		return caskMetadata{}, errCask
	}
	c := result.Casks[0]
	if c.Token != token || c.Tap != "homebrew/cask" || c.Disabled || c.Installed != nil || c.Version == "" {
		return caskMetadata{}, errCask
	}
	return c, nil
}

func appRelease(data []byte, token, app string) (AppRelease, error) {
	c, err := parseCask(data, token)
	if err != nil {
		return AppRelease{}, err
	}
	invalid := errCask
	release := AppRelease{Version: c.Version, SHA256: c.SHA256}
	matches := 0
	pkgCompatible := true
	for _, artifact := range c.Artifacts {
		if artifact["installer"] != nil {
			return AppRelease{}, invalid
		}
		// A package has no app target to inspect before installation. Only
		// accept a single, checksummed package with no extra install steps.
		for key := range artifact {
			if key != "pkg" && key != "uninstall" && key != "zap" {
				pkgCompatible = false
			}
		}
		if raw := artifact["pkg"]; raw != nil {
			var args []string
			digest, err := hex.DecodeString(c.SHA256)
			if err != nil || len(digest) != sha256.Size || json.Unmarshal(raw, &args) != nil || len(args) != 1 || !validPackageFile(args[0]) {
				return AppRelease{}, invalid
			}
			release.PackageFile = args[0]
			matches++
			continue
		}
		if artifact["app"] == nil {
			continue
		}
		var args []json.RawMessage
		var src, target string
		if json.Unmarshal(artifact["app"], &args) != nil || len(args) == 0 ||
			json.Unmarshal(args[0], &src) != nil || filepath.Base(src) != app ||
			artifact["target"] != nil && json.Unmarshal(artifact["target"], &target) != nil ||
			target != "" && target != filepath.Join("/Applications", app) {
			return AppRelease{}, invalid
		}
		matches++
	}
	if matches != 1 || release.PackageFile != "" && !pkgCompatible {
		return AppRelease{}, invalid
	}
	return release, nil
}

func validPackageFile(name string) bool {
	return len(name) > 4 && strings.HasSuffix(name, ".pkg") && filepath.Base(name) == name &&
		name[0] != '.' && name[0] != '-' && !strings.ContainsAny(name, "\\:") &&
		!strings.ContainsFunc(name, unicode.IsControl)
}

func (a Apps) InstallApp(ctx context.Context, token, installer string) error {
	brew, err := a.brew()
	if err != nil || !ValidCask(token) || installer != "" && installer != PackageInstaller {
		return errors.New("Homebrew or cask unavailable")
	}
	env := append(a.commandEnv(), "HOMEBREW_NO_INSTALL_CLEANUP=1")
	args := []string{"install", "--cask", token}
	// Only the local terminal supplies these streams. Homebrew owns the
	// administrator prompt. Never read a password into dk or forward it.
	if installer == PackageInstaller && a.In != nil && a.Log != nil {
		code, err := platform.Foreground(ctx, brew, args, env, a.In, a.Log, a.Log)
		if err != nil || code != 0 {
			return errors.New("Homebrew package installation failed")
		}
		return nil
	}
	_, err = platform.Run(ctx, 15*time.Minute, 4<<20, "/", env, brew, args...)
	return err
}

// ResolveCommand accepts only an official, checksummed, single-binary cask
// with the expected global link. A GUI, package installer, additional binary
// or changed executable path requires a new catalog decision.
func (a Apps) ResolveCommand(ctx context.Context, token, command string) (AppRelease, error) {
	data, err := a.caskInfo(ctx, token)
	if err != nil {
		return AppRelease{}, err
	}
	return commandRelease(data, token, command, coretools.Native.Brew)
}

func commandRelease(data []byte, token, command, prefix string) (AppRelease, error) {
	c, err := parseCask(data, token)
	if err != nil || !ValidCask(command) || !filepath.IsAbs(prefix) || filepath.Base(c.Version) != c.Version || strings.HasPrefix(c.Version, ".") || strings.ContainsFunc(c.Version, unicode.IsControl) {
		return AppRelease{}, errCask
	}
	digest, err := hex.DecodeString(c.SHA256)
	if err != nil || len(digest) != sha256.Size {
		return AppRelease{}, errCask
	}
	binaries := 0
	for _, artifact := range c.Artifacts {
		for k, raw := range artifact {
			switch k {
			case "binary":
				var args []string
				if json.Unmarshal(raw, &args) != nil || len(args) != 1 || args[0] != command {
					return AppRelease{}, errCask
				}
				binaries++
			case "target":
				var dst string
				if artifact["binary"] == nil || json.Unmarshal(raw, &dst) != nil || dst != filepath.Join(prefix, "bin", command) {
					return AppRelease{}, errCask
				}
			case "generate_completions_from_executable":
				// Homebrew generates shell completions as part of some CLI casks.
				var args []json.RawMessage
				var binary, action string
				if json.Unmarshal(raw, &args) != nil || len(args) < 2 || len(args) > 3 || json.Unmarshal(args[0], &binary) != nil || binary != command || json.Unmarshal(args[1], &action) != nil || action != "completion" {
					return AppRelease{}, errCask
				}
			case "uninstall", "zap":
			default:
				return AppRelease{}, errCask
			}
		}
	}
	if binaries != 1 {
		return AppRelease{}, errCask
	}
	return AppRelease{Version: c.Version, SHA256: c.SHA256}, nil
}
