// Package gitexec prepares the process environment for Git operations.
// Commands receive only their explicit repository, protocol and credentials.
package gitexec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dokix2/dk/internal/adapters/githubcli"
	"github.com/dokix2/dk/internal/platform"
)

func baseEnv(path string) []string {
	env := []string{"LC_ALL=C", "PATH=" + path}
	for _, k := range []string{"HOME", "USER", "LOGNAME", "TMPDIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "SSH_AUTH_SOCK", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func Environment(ctx context.Context, dir, remote string) ([]string, error) {
	path := platform.AbsolutePath()
	if _, github := githubcli.Repository(remote); github {
		// The current shell may not have been activated after installing gh.
		path = platform.WithTool(os.Getenv("HOME"), "gh")
	}
	path = platform.ToolPath(os.Getenv("HOME"), "git", path)
	env := append(baseEnv(path), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
	protocol := ""
	switch {
	case remote == "":
	case filepath.IsAbs(remote):
		protocol = "file"
	case strings.HasPrefix(remote, "github:"):
		if _, ok := githubcli.Repository(remote); !ok {
			return nil, errors.New("invalid GitHub repository")
		}
		// Only the explicit github: shortcut opts into gh's Git credential
		// helper. This configuration lives in the fetch process, never on disk.
		protocol = "https"
		env = append(env,
			"GH_PROMPT_DISABLED=1",
			"GH_NO_UPDATE_NOTIFIER=1",
			"GH_HOST=github.com",
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=credential.https://github.com.helper",
			"GIT_CONFIG_VALUE_0=!gh auth git-credential",
		)
		if dir := os.Getenv("GH_CONFIG_DIR"); filepath.IsAbs(dir) {
			env = append(env, "GH_CONFIG_DIR="+dir)
		}
	case strings.HasPrefix(remote, "https://"):
		protocol = "https"
		auth, err := credentialEnv(ctx, dir)
		if err != nil {
			return nil, err
		}
		env = append(env, auth...)
	default:
		protocol = "ssh"
		env = append(env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o StrictHostKeyChecking=yes -o ForwardAgent=no -o ForwardX11=no -o PermitLocalCommand=no -o ClearAllForwardings=yes -o ControlMaster=no -o ControlPath=none -o ConnectTimeout=8")
	}
	return append(env, "GIT_ALLOW_PROTOCOL="+protocol), nil
}

// Bound the size of the incoming pack on disk even before object inspection.
// sh measures the file limit in 512 or 1024 byte blocks.
func BoundedFetch(exe string) []string {
	return []string{"-c", `ulimit -f 131072 || exit 1; exec "$@"`, "dk-fetch", exe}
}

// Retain the user's HTTPS credential helper chain (including helper resets
// and host-specific entries) without enabling URL rewrites, aliases, hooks or
// arbitrary transport settings. Do not put helper arguments on the command
// line or include configuration values in errors.
func credentialEnv(ctx context.Context, dir string) ([]string, error) {
	const keys = `^credential(\..*)?\.(helper|username|usehttppath)$`
	git := platform.Lookup(os.Getenv("HOME"), "git")
	if git == "" {
		return nil, errors.New("git is required to read HTTPS credentials")
	}
	cmd := exec.CommandContext(ctx, git, "config", "--includes", "--null", "--get-regexp", keys)
	cmd.Dir = dir
	cmd.Env = append(baseEnv(platform.AbsolutePath()), "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))
	if os.Getenv("GIT_CONFIG_NOSYSTEM") == "1" {
		cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1")
	}
	cmd.WaitDelay = 2 * time.Second
	out := Output{Limit: 1 << 20}
	cmd.Stdout = &out
	if err := platform.RunGroup(cmd); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && out.buf.Len() == 0 {
			return nil, nil // No matching settings.
		}
		return nil, errors.New("cannot read Git credential helper configuration")
	}
	var env []string
	n := 0
	for row := range strings.SplitSeq(out.buf.String(), "\x00") {
		if row == "" {
			continue
		}
		key, value, _ := strings.Cut(row, "\n")
		if !strings.HasPrefix(key, "credential.") {
			return nil, errors.New("unexpected credential configuration key")
		}
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", n, key), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", n, value))
		n++
	}
	return append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(n)), nil
}

type Output struct {
	buf   bytes.Buffer
	Limit int
}

func (b *Output) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.Limit {
		return 0, errors.New("oversized Git response")
	}
	return b.buf.Write(p)
}

func (b *Output) Bytes() []byte { return b.buf.Bytes() }
