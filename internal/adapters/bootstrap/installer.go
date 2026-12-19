// Package bootstrap installs the core tools and explicitly selected macOS apps.
// The environment repository cannot supply commands, arguments or URLs here.
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"time"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/platform"
)

type Installer struct {
	Home string
	In   io.Reader
	Log  io.Writer
}

var ErrTerminalRequired = errors.New("interactive terminal required")

// CheckInstall is a preflight for the entire approved core plan. Headless
// callers never start an installer that may need to read from a TTY.
func (i Installer) CheckInstall(method string) error {
	if i.In != nil {
		return nil
	}
	switch method {
	case "homebrew-install":
		return ErrTerminalRequired
	case "apt-get", "dnf":
		if os.Geteuid() != 0 {
			return ErrTerminalRequired
		}
	}
	return nil
}

func executable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0
}

// Package managers run with system paths only. Never choose a command to
// elevate by searching the user's PATH or a repository's tool directory.
func method(system, tool string, exists func(string) bool) string {
	switch tool {
	case "mise":
		if system == "darwin" {
			return "brew"
		}
		if system == "linux" {
			return "dk"
		}
	case "brew":
		if system == "darwin" {
			return "homebrew-install"
		}
	case "git", "gh":
		switch system {
		case "darwin":
			return "brew"
		case "linux":
			for _, name := range []string{"apt-get", "dnf"} {
				if exists("/usr/bin/" + name) {
					return name
				}
			}
		}
	}
	return ""
}

func (i Installer) Method(tool string) string {
	return method(runtime.GOOS, tool, executable)
}

func linuxCommand(manager, tool string, root bool) (string, []string, error) {
	if tool != "git" && tool != "gh" {
		return "", nil, errors.New("unsupported system package")
	}
	var args []string
	switch manager {
	case "apt-get":
		args = []string{"--no-upgrade", "--no-remove", "-y", "install", tool}
	case "dnf":
		args = []string{"-y", "install", tool}
	default:
		return "", nil, errors.New("unsupported system package manager")
	}
	exe := "/usr/bin/" + manager
	if root {
		return exe, args, nil
	}
	return "/usr/bin/sudo", append([]string{"--", exe}, args...), nil
}

func (i Installer) commandEnv() []string {
	env := []string{"HOME=" + i.Home, "PATH=/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin:/usr/local/bin",
		"HOMEBREW_NO_ANALYTICS=1", "HOMEBREW_NO_AUTO_UPDATE=1",
		"HOMEBREW_NO_INSTALL_UPGRADE=1", "HOMEBREW_NO_INSTALLED_DEPENDENTS_CHECK=1",
		"GIT_TERMINAL_PROMPT=0"}
	for _, key := range []string{"USER", "LOGNAME", "TERM", "LANG", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func (i Installer) Install(ctx context.Context, tool, via string) (err error) {
	if via == "" || via != i.Method(tool) {
		return errors.New("installation method changed")
	}
	if err := i.CheckInstall(via); err != nil {
		return err
	}
	if i.Log != nil {
		fmt.Fprintf(i.Log, "Installing %s via %s...\n", tool, via)
		defer func() {
			if err != nil {
				fmt.Fprintf(i.Log, "Could not prepare %s: %v\n", tool, err)
			}
		}()
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	var exe string
	var args []string
	switch via {
	case "dk":
		_, err = mise.Install(ctx, i.Home, "")
		return err
	case "homebrew-install":
		script, cleanup, err := downloadHomebrew(ctx)
		if err != nil {
			return err
		}
		defer cleanup()
		exe, args = "/bin/bash", []string{script}
	case "brew":
		exe = coretools.Native.Expected(i.Home, "brew")
		if !coretools.Native.Owned(i.Home, "brew") || !executable(exe) {
			return errors.New("Homebrew unavailable")
		}
		args = []string{"install", "--formula", tool}
	default:
		var err error
		exe, args, err = linuxCommand(via, tool, os.Geteuid() == 0)
		if err != nil {
			return err
		}
		if !executable(exe) {
			return errors.New("system installer or sudo unavailable")
		}
	}
	// Keep any native permission prompts on the user's terminal. stdout is
	// reserved for dk's single report even when an installer is interactive.
	env := append(i.commandEnv(), "HOMEBREW_NO_INSTALL_CLEANUP=1")
	if via == "brew" && tool == "mise" {
		// Brew with auto-update disabled can keep an old formula snapshot.
		// Refresh metadata in a disposable cache only when the candidate is
		// below the required baseline, without updating Homebrew or other apps.
		candidate := func() bool {
			data, err := platform.Run(ctx, 90*time.Second, 2<<20, "/", env, exe, "info", "--json=v2", "--formula", tool)
			if err != nil {
				return false
			}
			r, err := formulaRelease(data, tool)
			return err == nil && coretools.Compare(r.Version, mise.Version) >= 0
		}
		if !candidate() {
			cache, err := os.MkdirTemp("", "dk-brew-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(cache)
			env = append(env, "HOMEBREW_CACHE="+cache)
			if !candidate() {
				return errors.New("no compatible Homebrew mise formula")
			}
		}
	}
	code, err := platform.Foreground(ctx, exe, args, env, i.In, i.Log, i.Log)
	if err != nil || code != 0 {
		return fmt.Errorf("%s failed to install %s", via, tool)
	}
	return nil
}
