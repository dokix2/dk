package environment

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/platform"
)

// A conflict is structured evidence for the human reviewing an installation.
// The shareable prompt is built from a separate allowlist, not a CLI dump.
type Conflict struct {
	Owner    string              `json:"owner"`
	Expected string              `json:"expected_path,omitempty"`
	Active   string              `json:"active_path,omitempty"`
	Found    []coretools.Finding `json:"found,omitempty"`
	Prompt   string              `json:"prompt"`
}

var publicPath = regexp.MustCompile(`^(?:/(?:usr/(?:local/)?bin|bin|opt/homebrew/bin|(?:opt/homebrew|usr/local)/Cellar/[a-z0-9_-]+(?:@[0-9.]+)?/[0-9._]+/bin)|~/(?:bin|\.local/bin|\.bun/bin|\.asdf/shims|\.pyenv/shims|\.volta/bin|\.cargo/bin|\.nvm/versions/node/v?[0-9.]+/bin|\.local/share/(?:dk/core|mise)/installs/[a-z0-9_-]+/v?[0-9.]+(?:/bin|/\.mise-bins|/uv-[a-z0-9_-]+)?))/[a-z0-9_-]+$`)

func sharePath(home, path string) string {
	if path == "" {
		return "none"
	}
	if rel, err := filepath.Rel(home, path); err == nil && filepath.IsLocal(rel) {
		path = "~/" + filepath.ToSlash(rel)
	}
	if publicPath.MatchString(path) {
		return path
	}
	return "[custom path hidden]"
}

func conflict(home, name, reason, desired string, inv coretools.Inventory) *Conflict {
	var buf strings.Builder
	fmt.Fprintf(&buf, "Diagnose a dk tool conflict on %s. Tool=%s, reason=%s, intended manager=%s", Platform, name, reason, inv.Owner)
	if desired != "" && desired != "present" {
		fmt.Fprintf(&buf, ", requested=%s", desired)
	}
	if inv.Expected != "" {
		fmt.Fprintf(&buf, ", expected=%s", sharePath(home, inv.Expected))
	}
	fmt.Fprintf(&buf, ", first on PATH=%s.", sharePath(home, inv.Active))
	for j, f := range inv.Included {
		if j >= 8 {
			fmt.Fprint(&buf, " Other locations omitted.")
			break
		}
		fmt.Fprintf(&buf, " Found %s (%s).", sharePath(home, f.Path), f.Source)
	}
	if len(inv.System) > 0 {
		fmt.Fprint(&buf, " Leave OS-provided tools intact.")
	}
	if name == "python3" || name == "python" || name == "pip" || name == "pip3" || name == "uv" || name == "uvx" {
		fmt.Fprint(&buf, " Preserve project virtual environments, uv-managed interpreters and other applications' dependencies.")
	}
	fmt.Fprint(&buf, " Use read-only checks to identify owners, PATH order and dependents. Propose the smallest reversible fix for one global installation and show how to verify it in the shell and dk. Do not install, delete, unlink or edit anything without my approval. Do not request or print secrets.")
	return &Conflict{Owner: inv.Owner, Expected: inv.Expected, Active: inv.Active, Found: inv.Included, Prompt: buf.String()}
}

func conflictItem(it Item, p config.Paths, name, reason string, inv coretools.Inventory) Item {
	it.Conflict = conflict(p.Home, name, reason, it.Desired, inv)
	it.System = inv.System
	return blocked(it, reason)
}

func hasConflict(items []Item) bool {
	for _, it := range items {
		if it.Conflict != nil {
			return true
		}
	}
	return false
}

func coreProbe(ctx context.Context, p config.Paths, name string) Item {
	return probeCoreWithPath(ctx, p, name, false)
}

func probeCoreWithPath(ctx context.Context, p config.Paths, name string, configurePath bool) Item {
	inv := coretools.Native.Discover(p.Home, p.Data, name)
	// Setup uses verified absolute paths while preparing new shells. Only
	// defer a PATH conflict. Preserve failures from the version probe.
	if configurePath && (inv.Reason == "not_on_path" || inv.Reason == "path_shadowed") && coretools.Native.Owned(p.Home, name) {
		inv.Reason = ""
	}
	it := Item{ID: "core:" + name, Via: inv.Owner, State: "not_found", System: inv.System}
	if inv.Reason != "" {
		// Only run the expected, owner-verified copy, never a shadowing script.
		if coretools.Native.Owned(p.Home, name) && inv.Reason != "invalid_executable" {
			it.Path = inv.Expected
			it.Version = probeVersion(ctx, p.Home, name, it).Version
		}
		return conflictItem(it, p, name, inv.Reason, inv)
	}
	if len(inv.Included) == 0 {
		it.Global = inv.Expected
		if len(inv.System) > 0 && platform.AppleToolStub(name, inv.System[0]) {
			it.System = nil
		}
		return it
	}
	it.Path = inv.Expected
	return probeVersion(ctx, p.Home, name, it)
}
