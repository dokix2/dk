// Package remote sends a single, local-only dk request through mise Remote.
// The caller decides which machines to contact and what changes to approve.
package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dokix2/dk/internal/platform"
	"github.com/dokix2/dk/internal/sshhost"
)

// Host is the supported subset of a mise bootstrap.remote.hosts entry.
// Arbitrary ssh_options, hooks and forwarded environment variables are excluded.
type Host = sshhost.Host

type Client struct {
	Mise      string // absolute path or executable name, defaults to mise on PATH
	Inventory map[string]Host
	Timeout   time.Duration
}

type Request struct {
	Action   string
	Revision string // immutable commit ID, not a branch or tag
	Feature  string
	With     string
	Select   []string
	Only     bool
	PlanID   string
	Yes      bool
}

type Result struct {
	JSON     json.RawMessage
	ExitCode int // 0 for success, 2 for a well-formed partial result
}

type failure string

func (e failure) Error() string { return string(e) }

// Code deliberately excludes raw command output, config paths and credentials.
func Code(err error) string {
	var f failure
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.As(err, &f):
		return string(f)
	default:
		return "remote_failed"
	}
}

var (
	id           = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)
	revision     = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)
	planID       = regexp.MustCompile(`^[a-f0-9]{64}$`)
	featureID    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	packageNames = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}(,[a-z0-9][a-z0-9_-]{0,62})*$`)
	choiceID     = regexp.MustCompile(`^(tool|app|package|plugin):[a-z0-9][a-zA-Z0-9._:/-]{0,250}$`)
)

// CommandPath is also used by the read-only PATH preview. Only native
// Homebrew outranks the user's managed tools. In particular /usr/local/bin
// may contain Apple pip launchers on an arm64 Mac.
func CommandPath(target string) string {
	system, arch, _ := strings.Cut(target, "-")
	prefix := platform.ManagedPrefix(system, arch)
	if target != "darwin-amd64" {
		prefix += ":/usr/local/bin"
	}
	return prefix + ":/usr/bin:/bin:/usr/sbin:/sbin"
}

// Only constant path prefixes are included in the remote shell program.
// Select using the remote kernel, since the controller can run a different OS.
var runDK = `set -eu
case "$(PATH=/usr/bin:/bin uname -sm)" in
  "Darwin arm64"|"Darwin aarch64") dk_path="` + CommandPath("darwin-arm64") + `" ;;
  "Darwin x86_64"|"Darwin amd64") dk_path="` + CommandPath("darwin-amd64") + `" ;;
  *) dk_path="` + CommandPath("linux-amd64") + `" ;;
esac
PATH="$dk_path${PATH:+:$PATH}"
export PATH
if [ -e "$HOME/.local/bin/dk" ] || [ -L "$HOME/.local/bin/dk" ]; then
    dkbin="$HOME/.local/bin/dk"
else
    dkbin=$(command -v dk) || exit 127
fi
[ -f "$dkbin" ] && [ -x "$dkbin" ] || exit 126
exec "$dkbin" "$@"`

func (c Client) Run(ctx context.Context, host string, req Request) (Result, error) {
	if req.Action != "status" && req.Action != "plan" && req.Action != "setup" ||
		!revision.MatchString(req.Revision) || req.Feature != "" && !featureID.MatchString(req.Feature) ||
		req.Only && req.With == "" || req.With != "" && (req.Feature != "" || !packageNames.MatchString(req.With)) ||
		req.PlanID != "" && (!req.Yes || !planID.MatchString(req.PlanID)) ||
		req.Action != "setup" && (req.Yes || req.PlanID != "") {
		return Result{}, failure("invalid_request")
	}

	args := []string{req.Action}
	if req.Feature != "" {
		args = append(args, req.Feature)
	}
	args = append(args, "--json", "--local", "--expect-machine", host, "--revision", req.Revision)
	if req.Select != nil {
		if req.With != "" || req.Feature != "" || len(req.Select) == 0 || len(req.Select) > 512 {
			return Result{}, failure("invalid_request")
		}
		seen := map[string]bool{}
		for _, choice := range req.Select {
			if !choiceID.MatchString(choice) || strings.Contains(choice, "..") || seen[choice] {
				return Result{}, failure("invalid_request")
			}
			seen[choice] = true
		}
		args = append(args, "--select", strings.Join(req.Select, ","))
	}
	if req.With != "" {
		flag := "--with"
		if req.Only {
			flag = "--only"
		}
		args = append(args, flag, req.With)
	}
	if req.PlanID != "" {
		args = append(args, "--plan-id", req.PlanID)
	}
	if req.Yes {
		args = append(args, "--yes")
	}

	timeout := 45 * time.Second
	if req.Action == "setup" {
		timeout = 15 * time.Minute
	}
	ctx, cancel := c.withTimeout(ctx, timeout)
	defer cancel()
	out, code, err := c.execute(ctx, host, nil, runDK, args...)
	if err != nil {
		return Result{}, err
	}
	switch code {
	case 127:
		return Result{}, failure("dk_missing")
	case 126:
		return Result{}, failure("dk_unavailable")
	case 0, 2:
		var report struct {
			Schema   int    `json:"schema"`
			Action   string `json:"action"`
			Machine  string `json:"machine"`
			Revision string `json:"revision"`
			PlanID   string `json:"plan_id"`
		}
		if json.Unmarshal(out, &report) != nil || report.Schema != 1 ||
			report.Action != req.Action || report.Machine != host || report.Revision != req.Revision ||
			report.PlanID != "" && !planID.MatchString(report.PlanID) {
			return Result{}, failure("protocol")
		}
		return Result{JSON: bytes.TrimSpace(out), ExitCode: code}, nil
	default:
		return Result{}, failure("remote_failed")
	}
}

func (c Client) withTimeout(ctx context.Context, fallback time.Duration) (context.Context, context.CancelFunc) {
	if c.Timeout > 0 {
		fallback = c.Timeout
	}
	return context.WithTimeout(ctx, fallback)
}

func (c Client) args(name string) ([]string, error) {
	h, ok := c.Inventory[name]
	if !ok || !id.MatchString(name) || h.Validate() != nil {
		return nil, failure("invalid_inventory")
	}
	dest := h.Host
	if h.User != "" {
		dest = h.User + "@" + dest
	}
	// --host permits a one-host request without loading any local mise
	// configuration. The inventory has already been pinned by the caller.
	args := []string{"bootstrap", "remote", "exec", "--host", dest,
		"--ssh-option", "BatchMode=yes", "--ssh-option", "StrictHostKeyChecking=yes",
		"--ssh-option", "ForwardAgent=no", "--ssh-option", "ClearAllForwardings=yes",
		"--ssh-option", "ControlMaster=no", "--ssh-option", "ControlPath=none",
		"--ssh-option", "ForwardX11=no", "--ssh-option", "PermitLocalCommand=no", "--ssh-option", "UpdateHostKeys=no"}
	if h.Port != 0 {
		args = append(args, "--port", strconv.Itoa(h.Port))
	}
	file, err := h.Identity()
	if errors.Is(err, sshhost.ErrInvalid) {
		return nil, failure("invalid_inventory")
	}
	if err != nil {
		return nil, failure("identity_unavailable")
	}
	if file != "" {
		args = append(args, "--identity-file", file)
	}
	return args, nil
}

// runEnv excludes caller credentials and environment overrides that could
// activate project hooks or change the requested mise configuration.
func runEnv() []string {
	env := []string{"MISE_NO_CONFIG=1", "MISE_NO_HOOKS=1", "MISE_AUTO_INSTALL=0", "MISE_OFFLINE=1", "LC_ALL=C"}
	for _, key := range []string{"HOME", "USER", "LOGNAME", "TMPDIR", "SSH_AUTH_SOCK"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return append(env, "PATH="+platform.AbsolutePath())
}

func (c Client) execute(ctx context.Context, name string, stdin io.Reader, script string, params ...string) ([]byte, int, error) {
	args, err := c.args(name)
	if err != nil {
		return nil, 0, err
	}
	bin := c.Mise
	if bin == "" {
		bin = "mise"
	}
	if !filepath.IsAbs(bin) && strings.ContainsRune(bin, '/') {
		return nil, 0, failure("mise_missing")
	}
	args = append(args, "--", "/bin/sh", "-c", script, "dk-remote")
	procCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(procCtx, bin, append(args, params...)...)
	cmd.Dir = "/"
	temp, err := os.MkdirTemp("", "dk-remote-")
	if err != nil {
		return nil, 0, failure("temporary_directory")
	}
	defer os.RemoveAll(temp)
	cmd.Env = append(runEnv(), "MISE_STATE_DIR="+filepath.Join(temp, "state"), "MISE_CACHE_DIR="+filepath.Join(temp, "cache"))
	cmd.WaitDelay = 2 * time.Second
	stdout := &bounded{remaining: 1 << 20, onLimit: cancel}
	stderr := &bounded{remaining: 16 << 10}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	// Cleanup includes local SSH children of an exited mise wrapper. A remote
	// command interrupted by connection loss still requires reinspection.
	err = platform.RunGroup(cmd)
	if ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}
	if stdout.exceeded {
		return nil, 0, failure("output_limit")
	}
	if err != nil {
		var status *exec.ExitError
		if !errors.As(err, &status) {
			if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
				return nil, 0, failure("mise_missing")
			}
			return nil, 0, failure("mise_failed")
		}
		if status.ExitCode() == 255 {
			return nil, 0, sshFailure(stderr.data.String())
		}
		if stdout.data.Len() == 0 && strings.Contains(stderr.data.String(), "mise ERROR") {
			return nil, 0, failure("mise_failed")
		}
		return stdout.data.Bytes(), status.ExitCode(), nil
	}
	return stdout.data.Bytes(), 0, nil
}

func sshFailure(text string) error {
	switch {
	case strings.Contains(text, "Host key verification failed"),
		strings.Contains(text, "REMOTE HOST IDENTIFICATION HAS CHANGED"):
		return failure("host_key")
	case strings.Contains(text, "Could not resolve hostname"):
		return failure("dns_failed")
	case strings.Contains(text, "Connection refused"):
		return failure("connection_refused")
	case strings.Contains(text, "Load key "), strings.Contains(text, "sign_and_send_pubkey: signing failed"),
		strings.Contains(text, "agent refused operation"), strings.Contains(text, "Identity file "):
		return failure("identity_unavailable")
	case strings.Contains(text, "Permission denied"), strings.Contains(text, "Authentication failed"):
		return failure("unauthorized")
	case strings.Contains(text, "Connection timed out"), strings.Contains(text, "Operation timed out"),
		strings.Contains(text, "Network is unreachable"), strings.Contains(text, "No route to host"):
		return failure("offline")
	default:
		return failure("ssh_failed")
	}
}

// Keep draining both pipes even after the capture limit has been reached.
type bounded struct {
	data      bytes.Buffer
	remaining int
	exceeded  bool
	onLimit   func()
}

func (b *bounded) Write(p []byte) (int, error) {
	n := len(p)
	if n > b.remaining {
		if !b.exceeded && b.onLimit != nil {
			b.onLimit()
		}
		b.exceeded = true
		p = p[:b.remaining]
	}
	b.remaining -= len(p)
	b.data.Write(p)
	return n, nil
}
