// Package environment reconciles a user's environment without requiring a UI
// or a long-lived dk process. Reports are the stable client-facing boundary.
package environment

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dokix2/dk/internal/adapters/rustup"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/dependencies"
	"github.com/dokix2/dk/internal/platform"
	"github.com/dokix2/dk/internal/pluginspec"
)

const Schema = 1
const Platform = runtime.GOOS + "-" + runtime.GOARCH

// BundledLink is a pending link to a command provided by the selected tool.
// Before installation its presence in the distribution is conditional.
type BundledLink struct {
	Name   string `json:"name"`
	Path   string `json:"path,omitempty"`
	Global string `json:"global_path"`
}

type Item struct {
	dependencies.Usage
	Pinned             string                   `json:"pinned,omitempty"`
	PinnedSourceSHA256 string                   `json:"pinned_source_sha256,omitempty"`
	ActiveSourceSHA256 string                   `json:"active_source_sha256,omitempty"`
	SourceSHA256       string                   `json:"source_sha256,omitempty"`
	RequiresPlugins    []pluginspec.Requirement `json:"requires_plugins,omitempty"`
	EnabledOptional    []string                 `json:"enabled_optional,omitempty"`
	DependencyPath     []string                 `json:"dependency_path,omitempty"`
	AppCommands        []AppCommand             `json:"app_commands,omitempty"`
	Installer          string                   `json:"installer,omitempty"`
	Bundled            []BundledLink            `json:"bundled_links,omitempty"`
	Global             string                   `json:"global_path,omitempty"`
	Conflict           *Conflict                `json:"conflict,omitempty"`
	System             []string                 `json:"system_paths,omitempty"`
	ID                 string                   `json:"id"`
	State              string                   `json:"state"`
	Version            string                   `json:"version,omitempty"`
	Desired            string                   `json:"desired,omitempty"`
	RetireVersion      string                   `json:"retire_version,omitempty"`
	Action             string                   `json:"action,omitempty"`
	Path               string                   `json:"path,omitempty"`
	Candidates         []string                 `json:"candidates,omitempty"`
	Via                string                   `json:"via,omitempty"`
	Reason             string                   `json:"reason,omitempty"`
	Requires           []string                 `json:"requires,omitempty"`
}
type Report struct {
	Schema     int             `json:"schema"`
	Action     string          `json:"action"`
	Machine    string          `json:"machine,omitempty"`
	Revision   string          `json:"revision,omitempty"`
	Scope      string          `json:"scope"`
	DKVersion  string          `json:"dk_version,omitempty"`
	Platform   string          `json:"platform,omitempty"`
	PlanID     string          `json:"plan_id,omitempty"`
	CanApply   bool            `json:"can_apply,omitempty"`
	ObservedAt string          `json:"observed_at"`
	State      string          `json:"state"`
	Reason     string          `json:"reason,omitempty"`
	Optional   []PackageOption `json:"optional,omitempty"`
	Selected   []string        `json:"selected,omitempty"`
	Only       bool            `json:"only,omitempty"`
	Items      []Item          `json:"items,omitempty"`
	Results    []Report        `json:"results,omitempty"`
}

func newReport(action string) Report {
	return Report{Schema: Schema, Action: action, Scope: "local", Platform: Platform, ObservedAt: time.Now().UTC().Format(time.RFC3339), State: "ok"}
}

var versionPattern = regexp.MustCompile(`(?:^|[[:space:]])v?([0-9]{1,5}(?:\.[0-9]{1,6}){1,4}(?:-[A-Za-z0-9.-]{1,30})?)(?:[[:space:]]|$)`)
var toolProbes = []string{"agy", "brew", "bun", "cargo", "claude", "codex", "gh", "git", "go", "mise", "node", "python3", "rustc", "uv"}

func probe(ctx context.Context, p config.Paths, name string) Item {
	item := Item{ID: "tool:" + name, State: "not_found"}
	paths := platform.PathsFor(p.Home, name)
	if len(paths) == 0 {

		return item
	}
	item.Path = paths[0]
	item.Via = "path"
	if !slices.Contains(filepath.SplitList(os.Getenv("PATH")), filepath.Dir(item.Path)) {
		item.Via = "fallback"
	}
	if len(paths) > 1 {
		item.Candidates = paths
	}
	return probeVersion(ctx, p.Home, name, item)
}

func probeVersion(ctx context.Context, userHome, name string, item Item) Item {
	// A tool shim could install a runtime or evaluate an unrelated project's
	// config. Do not run shims as a side effect of inventory.
	real, _ := filepath.EvalSymlinks(item.Path)
	if strings.Contains(item.Path, "/shims/") || strings.Contains(real, "/shims/") || (name != "mise" && filepath.Base(real) == "mise") {
		item.State = "unknown"
		item.Reason = "shim"
		return item
	}
	if platform.AppleToolStub(name, item.Path) {
		item.State = "unknown"
		item.Reason = "apple_tool_stub"
		return item
	}
	// A rustup proxy needs the user's actual default, independent of the
	// current repository. Never give an arbitrary binary the user's HOME.
	if name == "rustc" || name == "cargo" {
		manager := rustup.Client{Home: userHome}
		if coretools.SameFile(item.Path, filepath.Join(manager.Bin(), name)) {
			item.Version = manager.Current(ctx, name)
			if item.Version == "" {
				item.State, item.Reason = "unknown", "rustup_default_unavailable"
			} else {
				item.State = "found"
			}
			return item
		}
	}
	args := []string{"--version"}
	if name == "go" {
		args = []string{"version"}
	}
	home, err := os.MkdirTemp("", "dk-probe-")
	if err != nil {
		item.State = "unknown"
		item.Reason = "temporary_directory"
		return item
	}
	defer os.RemoveAll(home)
	env := []string{"HOME=" + home, "PATH=" + platform.AbsolutePath(), "LC_ALL=C", "HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ANALYTICS=1", "GOTOOLCHAIN=local", "MISE_NO_CONFIG=1", "MISE_OFFLINE=1", "MISE_AUTO_INSTALL=false", "MISE_NO_HOOKS=1", "MISE_SELF_UPDATE_AVAILABLE=false", "DISABLE_TELEMETRY=1", "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1"}
	env = append(env, "AGY_CLI_DISABLE_AUTO_UPDATE=true")
	for _, key := range []string{"USER", "TMPDIR"} {
		if v := os.Getenv(key); v != "" {
			env = append(env, key+"="+v)
		}
	}
	timeout := 2 * time.Second
	// The first start of a newly downloaded, verified native binary on
	// macOS can exceed the normal inventory budget. Keep ordinary probes
	// short, especially when all we're doing is listing PATH entries.
	if item.Via == "native" {
		timeout = 12 * time.Second
	}
	data, err := platform.Run(ctx, timeout, 16<<10, "/", env, item.Path, args...)
	if err != nil {
		item.State = "unknown"
		item.Reason = "probe_failed"
		if errors.Is(err, context.DeadlineExceeded) {
			item.Reason = "timeout"
		}
		if errors.Is(err, context.Canceled) {
			item.Reason = "canceled"
		}
		return item
	}
	line, _, _ := strings.Cut(string(data), "\n")
	if name == "go" {
		line = strings.Replace(line, "go version go", "", 1)
	}
	m := versionPattern.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		item.State = "unknown"
		item.Reason = "unrecognized_version"
		return item
	}
	item.State = "found"
	item.Version = m[1]
	return item
}

func Inspect(ctx context.Context, p config.Paths, build string) Report {
	report := newReport("inspect")
	report.DKVersion = build
	if b, err := ReadBinding(p); err == nil {
		report.Machine = b.Machine
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	report.Items = make([]Item, len(toolProbes))
	var wg sync.WaitGroup
	for i := range 3 {
		wg.Go(func() {
			for j := i; j < len(toolProbes); j += 3 {
				report.Items[j] = probe(ctx, p, toolProbes[j])
			}
		})
	}
	wg.Wait()
	exe, _ := os.Executable()
	report.Items = append(report.Items, Item{ID: "tool:dk", Path: exe, Version: build, State: "found", Via: "running"})
	report.Items = append(report.Items, inspectFeatures(p)...)
	slices.SortFunc(report.Items, func(a, b Item) int { return strings.Compare(a.ID, b.ID) })
	return report
}
