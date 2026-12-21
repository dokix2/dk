package environment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/adapters/native"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/coretools"
)

// A remote setup can run from a commit that is absent in this machine's
// checkout. Preserve the exact selected versions independently of HEAD.
type selectedTool struct {
	Version   string `json:"version"`
	Path      string `json:"path"`
	Backend   string `json:"backend,omitempty"`
	NPMDigest string `json:"npm_digest,omitempty"`
}
type selection struct {
	Binding  Binding                 `json:"binding"`
	Revision string                  `json:"revision"`
	Tools    map[string]selectedTool `json:"tools"`
	Digest   string                  `json:"sha256"`
}

func (s selection) digest() string {
	s.Digest = ""
	data, _ := json.Marshal(s)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
func selectionPath(p config.Paths) string { return filepath.Join(p.Data, "environment", "tools.json") }

func readSelection(p config.Paths) (selection, error) {
	var s selection
	path := selectionPath(p)
	if err := checkMetadata(p.Data, path); err != nil {
		return s, err
	}
	if err := config.ReadJSON(path, &s); os.IsNotExist(err) {
		return s, nil
	} else if err != nil {
		return s, errors.New("cannot read selected tool versions")
	}
	invalid := errors.New("invalid tool selection record")
	if s.Binding.validate() != nil || !revisionPattern.MatchString(s.Revision) || s.Tools == nil || s.Digest != s.digest() {
		return s, invalid
	}
	for name, t := range s.Tools {
		if strings.HasPrefix(name, "npm:") {
			digest, ok := strings.CutPrefix(t.NPMDigest, "sha256:")
			if s.Tools["node"].Version == "" || t.NPMDigest != "" && (!ok || !validSHA256(digest)) {
				return s, invalid
			}
		} else if t.NPMDigest != "" {
			return s, invalid
		}
		if t.Backend == "native" {
			if !native.Known(name) || t.Version != "latest" || t.Path != filepath.Join(p.Home, ".local/bin", name) {
				return s, invalid
			}
			continue
		}
		if t.Backend != "" && !validToolAlias(name, t.Backend) {
			return s, invalid
		}
		if reserved(toolCommand(name)) || !toolID.MatchString(name) || !versionID.MatchString(t.Version) || !filepath.IsAbs(t.Path) || strings.ContainsAny(t.Path, "\n\r:") {
			return s, invalid
		}
	}
	return s, nil
}

func (l *local) toolSelection() (selection, bool) {
	s := selection{Binding: l.snap.Binding, Revision: l.snap.Revision, Tools: map[string]selectedTool{}}
	if len(l.choices) > 0 {
		// Unchecked tools remain at their last verified path and version.
		maps.Copy(s.Tools, l.selected.Tools)
	}
	// Native updaters own the version. Commit only the public launcher so
	// a self-update never changes the selection or triggers a downgrade.
	for name := range l.cfg.Native {
		t := l.tools[name]
		if t.State != "ready" || t.Via != "native" {
			return s, false
		}
		s.Tools[name] = selectedTool{Version: "latest", Path: t.Path, Backend: "native"}
	}
	for name := range l.cfg.Mise.Tools {
		t := l.tools[name]
		if t.State != "ready" || t.Via != "mise" {
			return s, false
		}
		s.Tools[name] = selectedTool{
			Version: t.Version, Path: t.Path, Backend: l.cfg.Mise.ToolAlias[name],
			NPMDigest: l.units["tool:"+name].npmDigest,
		}
	}
	s.Digest = s.digest()
	return s, true
}

const selectionID = "environment:tools"

func (l *local) planSelection() Item {
	before := l.selected
	if len(l.cfg.Mise.Tools) == 0 && len(l.cfg.Native) == 0 && len(before.Tools) == 0 {
		return Item{}
	}
	l.fingerprints[selectionID] = before.Digest
	it := Item{ID: selectionID, State: "pending", Action: "select", Desired: l.snap.Revision[:10]}
	if before.Revision != "" {
		it.Version = before.Revision[:10]
	}
	want, ready := l.toolSelection()
	if ready && before.Binding == want.Binding && maps.Equal(before.Tools, want.Tools) {
		it.State = "ready"
		it.Action = "noop"
		it.Desired = it.Version
	}
	for name, t := range l.tools {
		if (l.cfg.Mise.Tools[name] != "" || l.cfg.Native[name] != "") && t.State == "blocked" {
			return blocked(it, "dependency_unavailable")
		}
	}
	return it
}

func (l *local) selectTools(ctx context.Context, it Item) Item {
	s, ready := l.toolSelection()
	if !ready {
		return blocked(it, "dependency_unavailable")
	}
	before, err := readSelection(l.paths)
	if err != nil || before.Digest != l.fingerprints[selectionID] {
		return blocked(it, "stale_plan")
	}
	if change := l.rustChange; change != nil {
		if reason := change.publish(ctx); reason != "" {
			return failed(it, reason)
		}
	}
	if ctx.Err() != nil || writeMetadata(l.paths.Data, selectionPath(l.paths), s) != nil {
		if l.rustChange != nil && !l.rustChange.restore(ctx) {
			return failed(it, "rustup_recovery_pending")
		}
		return failed(it, "selection_write_failed")
	}
	it.State = "ready"
	it.Version = it.Desired
	l.rustChange = nil
	return it
}

func (l *local) selectedPath(ctx context.Context, name string, selected selectedTool) (string, error) {
	unavailable := errors.New("selected tool changed or is missing; review dk plan")
	if selected.Backend == "native" {
		t := l.nativeTool(ctx, name)
		if t.State != "ready" || t.Path != selected.Path {
			return "", unavailable
		}
		return t.Path, nil
	}
	// Re-query mise with the exact version in an isolated project. Never fall
	// back to a different globally installed version if this one has vanished.
	l.snap = &Snapshot{Root: l.work}
	l.cfg.Mise.Tools = map[string]string{name: selected.Version}
	if selected.Backend != "" {
		l.cfg.Mise.ToolAlias = map[string]string{name: selected.Backend}
	}
	u, err := l.unit("tools", name)
	if err != nil {
		return "", err
	}
	if selected.NPMDigest != "" {
		pin := mise.Projection{Version: selected.Version, NPMDigest: selected.NPMDigest}
		if u.client.WriteNPMIdentities(map[string]mise.Projection{name: pin}) != nil {
			return "", unavailable
		}
		u.client.Locked = true
	}
	t := l.tool(ctx, name, u)
	if t.Version != selected.Version || t.Path != selected.Path {
		return "", unavailable
	}
	// An exact, committed version remains usable if removal of the previous
	// release is pending. Still reject shadows, edited links and third copies.
	if t.State != "ready" && (t.Reason != "multiple_installations" || !l.awaitingCleanup(name, selected)) {
		return "", unavailable
	}
	return t.Path, nil
}

func (l *local) awaitingCleanup(name string, selected selectedTool) bool {
	if !coretools.Version(selected.Version) || selected.Backend != "" || strings.Contains(name, ":") {
		return false
	}
	var pending map[string]journal
	path := pendingPath(l.paths)
	if checkMetadata(l.paths.State, path) != nil || config.ReadJSON(path, &pending) != nil {
		return false
	}
	id := "tool:" + name
	j := pending[id]
	v := j.Switch
	if v == nil || j.Item != id || j.State != "running" || v.To != selected.Version || !coretools.Version(v.From) || v.From == v.To {
		return false
	}
	v.committed = true
	return selected.Path == commandIn(l.distribution(name, v.To), toolCommand(name)) && l.verifySwitch(name, v) == ""
}
