// Package inventory probes an existing machine before it has dk, mise, or a
// bound environment. Only the embedded, non-interactive checks can run here.
package inventory

import (
	"context"
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dokix2/dk/internal/platform"
	"github.com/dokix2/dk/internal/sshhost"
)

//go:embed probe.sh
var script string

type Check struct {
	Subject string
	GitHub  bool
}

type Binary struct {
	Path     string `json:"path"`
	Selected bool   `json:"selected"`
	Source   string `json:"source"`
	Version  string `json:"version,omitempty"`
	Launcher string `json:"launcher,omitempty"`
}

type Tool struct {
	Name     string   `json:"name"`
	State    string   `json:"state"`
	Binaries []Binary `json:"binaries,omitempty"`
}

type Git struct {
	Name  string `json:"user_name"`
	Email string `json:"user_email"`
}

type GitHub struct {
	User string `json:"user"`
}

type Snapshot struct {
	Platform string  `json:"platform,omitempty"`
	Tools    []Tool  `json:"tools,omitempty"`
	Git      *Git    `json:"git_identity,omitempty"`
	GitHub   *GitHub `json:"github,omitempty"`
}

var (
	alias    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	protocol = errors.New("invalid_inventory_response")
)

// Code keeps raw transport diagnostics out of aggregated CLI and RPC output.
func Code(err error) string {
	if err == nil {
		return ""
	}
	switch err.Error() {
	case "invalid_ssh_alias", "ssh_missing", "identity_unavailable", "timeout", "ssh_or_probe_failed", "probe_failed", "invalid_inventory_response":
		return err.Error()
	}
	return "probe_failed"
}

func (c Check) Validate() error {
	switch c.Subject {
	case "bootstrap":
	case "node":
		if c.GitHub {
			return errors.New("--check-github requires dk inspect bootstrap")
		}
	default:
		return errors.New("expected dk inspect bootstrap or dk inspect node")
	}
	return nil
}

func ValidAlias(s string) bool {
	return alias.MatchString(s) && !strings.EqualFold(s, "local")
}

// Read uses the caller's PATH to observe precedence. For SSH, never forward
// credentials, the agent or any caller-provided part of a remote command.
func (c Check) Read(ctx context.Context, host string) (Snapshot, error) {
	if host == "" {
		return c.ReadTarget(ctx, nil)
	}
	if !ValidAlias(host) {
		return Snapshot{}, errors.New("invalid_ssh_alias")
	}
	return c.ReadTarget(ctx, &sshhost.Host{Host: host})
}

// ReadTarget accepts structured destinations, never shell fragments.
// A nil target is the local machine. A malformed remote cannot become local.
func (c Check) ReadTarget(ctx context.Context, host *sshhost.Host) (Snapshot, error) {
	if err := c.Validate(); err != nil {
		return Snapshot{}, err
	}
	env := []string{"PATH=" + platform.AbsolutePath(), "LC_ALL=C"}
	keys := []string{"HOME", "USER", "LOGNAME", "TMPDIR"}
	mode := "offline"
	if c.GitHub {
		mode = "github"
	}
	bin := "/bin/sh"
	args := []string{"-s", "--", c.Subject, mode}
	if host != nil {
		if host.Validate() != nil {
			return Snapshot{}, errors.New("invalid_ssh_alias")
		}
		bin = platform.Lookup(os.Getenv("HOME"), "ssh")
		if !filepath.IsAbs(bin) {
			return Snapshot{}, errors.New("ssh_missing")
		}
		keys = append(keys, "SSH_AUTH_SOCK")
		flags := []string{"-T", "-oBatchMode=yes", "-oConnectTimeout=6", "-oConnectionAttempts=1",
			"-oStrictHostKeyChecking=yes", "-oUpdateHostKeys=no", "-oClearAllForwardings=yes",
			"-oForwardAgent=no", "-oForwardX11=no", "-oControlMaster=no", "-oControlPath=none",
			"-oPermitLocalCommand=no"}
		if host.User != "" {
			flags = append(flags, "-l", host.User)
		}
		if host.Port != 0 {
			flags = append(flags, "-p", strconv.Itoa(host.Port))
		}
		key, e := host.Identity()
		if e != nil {
			return Snapshot{}, errors.New("identity_unavailable")
		}
		if key != "" {
			flags = append(flags, "-i", key)
		}
		args = append(append(flags, "--", host.Host, "/bin/sh"), args...)
	} else {
		keys = append(keys, "XDG_CONFIG_HOME", "GIT_CONFIG_GLOBAL")
		if c.GitHub {
			keys = append(keys, "GH_CONFIG_DIR", "GH_TOKEN", "GITHUB_TOKEN", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR")
		}
	}
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	data, err := platform.RunInput(ctx, 20*time.Second, 64<<10, "/", env, strings.NewReader(script), bin, args...)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return Snapshot{}, errors.New("timeout")
		}
		if ctx.Err() != nil {
			return Snapshot{}, ctx.Err()
		}
		if host != nil {
			return Snapshot{}, errors.New("ssh_or_probe_failed")
		}
		return Snapshot{}, errors.New("probe_failed")
	}
	return c.parse(string(data))
}

func (c Check) names() []string {
	if c.Subject == "bootstrap" {
		return []string{"git", "gh", "brew", "dk", "mise"}
	}
	return []string{"node", "npm", "npx", "pnpm", "yarn", "corepack", "bun", "bunx", "codex", "gemini", "claude"}
}

var (
	version   = regexp.MustCompile(`^([0-9]{1,6}\.){1,3}[0-9]{1,6}$`)
	prefix    = regexp.MustCompile(`^(~/(\.local/bin|\.bun/bin|\.volta/bin|\.local/share/mise/shims|\.asdf/shims|(\.nvm/versions/node|\.local/share/mise/installs/(node|bun))/v?[0-9.]{1,32}/bin)|/opt/homebrew/bin|/usr/local/bin|/usr/bin)$`)
	apiResult = regexp.MustCompile(`^([1-5][0-9][0-9]|dns|connection|credential_store|credential_unavailable|unavailable|unknown)$`)
)

func member(s string, options ...string) bool { return slices.Contains(options, s) }

// Parsing is allowlisted, not a passthrough of remote stdout. Reject truncated
// records, unexpected fields and multiple PATH selections for the same tool.
func (c Check) parse(data string) (Snapshot, error) {
	lines := strings.Split(strings.TrimSuffix(data, "\n"), "\n")
	header := strings.Split(lines[0], "\t")
	if len(header) != 4 || header[0] != "dk-inspect-1" || header[1] != c.Subject ||
		!member(header[2], "Darwin", "Linux") || !member(header[3], "arm64", "aarch64", "x86_64", "amd64") {
		return Snapshot{}, protocol
	}
	arch := "amd64"
	if member(header[3], "arm64", "aarch64") {
		arch = "arm64"
	}
	s := Snapshot{Platform: strings.ToLower(header[2]) + "-" + arch}
	lines = lines[1:]
	for _, name := range c.names() {
		t := Tool{Name: name}
		seen := map[string]bool{}
		chosen := false
		for len(lines) > 0 && strings.HasPrefix(lines[0], "B\t") {
			fields := strings.Split(lines[0], "\t")
			lines = lines[1:]
			if len(fields) != 7 || fields[1] != name || !member(fields[2], "0", "1") || chosen && fields[2] == "1" ||
				seen[fields[3]] || filepath.Base(fields[3]) != name || filepath.Clean(fields[3]) != fields[3] || !prefix.MatchString(filepath.Dir(fields[3])) ||
				!member(fields[4], "local", "system", "brew-prefix", "usr-local", "mise", "nvm", "npm", "bun", "shim", "standalone", "homebrew") ||
				fields[5] != "-" && !version.MatchString(fields[5]) || !member(fields[6], "-", "binary", "script", "node", "node-absolute", "bun") {
				return Snapshot{}, protocol
			}
			b := Binary{Path: fields[3], Selected: fields[2] == "1", Source: fields[4]}
			if fields[5] != "-" {
				b.Version = fields[5]
			}
			if fields[6] != "-" {
				b.Launcher = fields[6]
			}
			seen[b.Path] = true
			chosen = chosen || b.Selected
			t.Binaries = append(t.Binaries, b)
		}
		if len(lines) == 0 {
			return Snapshot{}, protocol
		}
		parts := strings.Split(lines[0], "\t")
		lines = lines[1:]
		if len(parts) != 3 || parts[0] != "T" || parts[1] != name || !member(parts[2], "selected", "custom", "absent") || chosen != (parts[2] == "selected") {
			return Snapshot{}, protocol
		}
		t.State = parts[2]
		if t.State == "absent" && len(t.Binaries) > 0 {
			t.State = "off_path"
		}
		s.Tools = append(s.Tools, t)
	}
	if c.Subject == "bootstrap" {
		if len(lines) == 0 {
			return Snapshot{}, protocol
		}
		parts := strings.Split(lines[0], "\t")
		lines = lines[1:]
		if len(parts) != 3 || parts[0] != "G" || !member(parts[1], "set", "unset", "unknown") || !member(parts[2], "set", "unset", "unknown") {
			return Snapshot{}, protocol
		}
		s.Git = &Git{Name: parts[1], Email: parts[2]}
		if c.GitHub {
			if len(lines) == 0 {
				return Snapshot{}, protocol
			}
			parts = strings.Split(lines[0], "\t")
			lines = lines[1:]
			if len(parts) != 2 || parts[0] != "A" || !apiResult.MatchString(parts[1]) {
				return Snapshot{}, protocol
			}
			s.GitHub = &GitHub{User: parts[1]}
		}
	}
	if len(lines) != 1 || lines[0] != "end" {
		return Snapshot{}, protocol
	}
	return s, nil
}
