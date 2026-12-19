// Package native prepares self-updating command-line tools in an empty
// home. The environment owns approval, path checks and publication.
package native

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/dokix2/dk/internal/platform"
)

// Pin the reviewed bootstrap code, not the product version it resolves.
// These scripts verify the vendor release before running it. Neither the
// commands nor their digests can be supplied by an environment repository.
type bootstrap struct {
	url, digest string
	shell       string
	args        []string
}

var installers = map[string]bootstrap{
	"claude": {
		url:    "https://claude.ai/install.sh",
		digest: "2c5506d110560bf618bbe88f678f2c2a0047c86a9c6585fc84976120b1de0b44",
		shell:  "/bin/bash", args: []string{"latest"},
	},
	"codex": {
		url:    "https://chatgpt.com/codex/install.sh",
		digest: "a1b306ce2341477eb7d1394055936020e2e1e2889ef02381b2265b57b37b991d",
		shell:  "/bin/sh",
	},
	"agy": {
		url:    "https://antigravity.google/cli/install.sh",
		digest: "62966c07365423bd4dc209355060744058fb30d60f5323e2d360e39de64e5042",
		shell:  "/bin/bash",
	},
}

func Known(name string) bool    { _, ok := installers[name]; return ok }
func Digest(name string) string { return installers[name].digest }
func Supported() bool {
	return (runtime.GOOS == "darwin" || runtime.GOOS == "linux") &&
		(runtime.GOARCH == "arm64" || runtime.GOARCH == "amd64")
}

// On macOS Codex also publishes a helper beside the main launcher.
func Companion(name string) string {
	if name == "codex" && runtime.GOOS == "darwin" {
		return "codex-code-mode-host"
	}
	return ""
}

var (
	ErrChecksum = errors.New("native installer failed SHA-256 verification")
	ErrDownload = errors.New("native installer download failed")
)

type Installer struct{}

func (b bootstrap) download(ctx context.Context) ([]byte, error) {
	client := http.Client{
		Timeout: time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" || len(via) > 5 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.url, nil)
	if err != nil {
		return nil, ErrDownload
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, ErrDownload
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, ErrDownload
	}
	return checkedScript(resp.Body, b.digest)
}

func checkedScript(r io.Reader, digest string) ([]byte, error) {
	const limit = 512 << 10
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || len(data) == 0 || len(data) > limit || fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return nil, ErrChecksum
	}
	return data, nil
}

func stageEnv(home string) []string {
	return []string{
		"HOME=" + home, "TMPDIR=" + filepath.Join(home, "tmp"), "SHELL=/bin/bash",
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin:" + filepath.Join(home, ".local/bin"),
		"CODEX_NON_INTERACTIVE=1", "DISABLE_TELEMETRY=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "AGY_CLI_DISABLE_AUTO_UPDATE=true",
	}
}

func (Installer) Stage(ctx context.Context, name, home string) error {
	b, ok := installers[name]
	if !ok || !Supported() {
		return errors.New("unsupported native command")
	}
	script, err := b.download(ctx)
	if err != nil {
		return err
	}
	for _, dir := range []string{"tmp", ".local/bin"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0700); err != nil {
			return err
		}
	}
	path := filepath.Join(home, "install.sh")
	if err := os.WriteFile(path, script, 0600); err != nil {
		return err
	}
	_, err = platform.Run(ctx, 6*time.Minute, 1<<20, home, stageEnv(home), b.shell, append([]string{path}, b.args...)...)
	return err
}

// Existing launchers are checked again after a vendor update. Never run a
// script at the expected path as a native binary to find out what it is.
func (Installer) Verify(ctx context.Context, name, path string) error {
	invalid := errors.New("unrecognized native executable")
	if !Known(name) && name != "codex-code-mode-host" {
		return invalid
	}
	if runtime.GOOS == "darwin" {
		var team, id string
		switch name {
		case "claude":
			team, id = "Q6L2SF6YDW", "com.anthropic.claude-code"
		case "codex", "codex-code-mode-host":
			team, id = "2DC432GLL2", name
		case "agy":
			team, id = "EQHXZ8M8AV", "cli"
		}
		rule := fmt.Sprintf("anchor apple generic and certificate leaf[subject.OU] = %q and identifier %q", team, id)
		_, err := platform.Run(ctx, 15*time.Second, 4096, "/", []string{"PATH=/usr/bin:/bin"}, "/usr/bin/codesign", "--verify", "-R="+rule, path)
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var header [4]byte
	if _, err := io.ReadFull(f, header[:]); err != nil || string(header[:]) != "\x7fELF" {
		return invalid
	}
	return nil
}
