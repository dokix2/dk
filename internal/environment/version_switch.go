package environment

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/coretools"
)

// A receipt is only evidence for the exact version in the active environment.
// Persist names and identities, never arbitrary paths to remove.
type versionSwitch struct {
	From      string   `json:"from"`
	To        string   `json:"to"`
	OldID     string   `json:"old_id"`
	NewID     string   `json:"new_id,omitempty"`
	Linked    []string `json:"linked"`
	committed bool
}

// A different commit of the same remote source changes both archive fields.
func sameSource(a, b Binding) bool {
	a.ArchiveSHA256, b.ArchiveSHA256 = "", ""
	a.Revision, b.Revision = "", ""
	return a == b
}

func (l *local) distribution(key, version string) mise.Tool {
	root := filepath.Join(filepath.Dir(l.paths.Data), "mise", "installs", key, version)
	return mise.Tool{Version: version, Path: root}
}

func commandsFor(key string) []string {
	return append([]string{toolCommand(key)}, bundledCommands(key)...)
}

func commandIn(t mise.Tool, cmd string) string {
	dir, err := coretools.MiseBin(t.Path)
	if err != nil {
		return ""
	}
	return filepath.Join(dir, cmd)
}

// Inspect the version directory without following a replacement symlink.
// A missing directory is different from an inaccessible or unsafe one.
func distributionID(t mise.Tool) (string, error) {
	store := filepath.Dir(filepath.Dir(filepath.Dir(t.Path)))
	parent, err := fileParent(store, t.Path, false)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer parent.Close()
	st, err := os.Lstat(t.Path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	stat := st.Sys().(*syscall.Stat_t)
	if !st.IsDir() || stat.Uid != uint32(os.Geteuid()) || st.Mode().Perm()&0022 != 0 {
		return "", errors.New("unsafe mise version directory")
	}
	// A directory can keep its inode when a user replaces a launcher. Bind
	// approval and cleanup to the actual files without hashing large runtimes
	// on every inspection. Never follow a launcher out of the installation.
	h := sha256.New()
	fmt.Fprintf(h, "%d:%d", stat.Dev, stat.Ino)
	for idx, cmd := range commandsFor(filepath.Base(filepath.Dir(t.Path))) {
		path := commandIn(t, cmd)
		if path == "" {
			return "", errors.New("unsafe mise command directory")
		}
		info, e := os.Lstat(path)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return "", e
		}
		file := info.Sys().(*syscall.Stat_t)
		fmt.Fprintf(h, "/%s:%d:%d:%d:%d:%d", cmd, file.Dev, file.Ino, info.Size(), info.ModTime().UnixNano(), info.Mode())
		// A Python patch release may expose python3 as a symlink to
		// python3.13. Replacing the interpreter leaves the symlink intact.
		if idx == 0 && info.Mode()&os.ModeSymlink != 0 {
			if _, err := t.Executable(path, cmd); err != nil {
				return "", err
			}
			target, err := os.Stat(path)
			if err != nil {
				return "", err
			}
			st := target.Sys().(*syscall.Stat_t)
			fmt.Fprintf(h, "->%d:%d:%d:%d:%d", st.Dev, st.Ino, target.Size(), target.ModTime().UnixNano(), target.Mode())
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// A global package install may have added commands or libraries to this
// distribution. Never copy or remove them as part of a version change.
func checkDistribution(key string, tool mise.Tool) string {
	for i, cmd := range commandsFor(key) {
		src := commandIn(tool, cmd)
		if _, err := os.Lstat(src); i != 0 && !requiredCompanions(key) && os.IsNotExist(err) {
			continue
		}
		if _, err := tool.Executable(src, cmd); err != nil {
			return "invalid_distribution"
		}
	}
	switch key {
	case "node", "bun", "go":
		if reason := checkContents(tool, "bin", commandsFor(key)); reason != "" {
			return reason
		}
		if key == "node" {
			return checkContents(tool, "lib/node_modules", []string{"npm", "corepack"})
		}
	case "uv":
		bin, err := coretools.MiseBin(tool.Path)
		if err != nil {
			return "unsafe_distribution"
		}
		sub := "."
		if bin != tool.Path {
			sub = filepath.Base(bin)
			if reason := checkContents(tool, ".", []string{sub}); reason != "" {
				return reason
			}
		}
		return checkContents(tool, sub, commandsFor(key))
	case "python":
		parts := strings.Split(tool.Version, ".")
		if len(parts) != 3 {
			return "invalid_distribution"
		}
		minor := parts[0] + "." + parts[1]
		bins := append(commandsFor(key), "idle3", "idle"+minor, "pydoc3", "pydoc"+minor,
			"python3-config", "python"+minor, "python"+minor+"-config", "pip"+minor)
		if reason := checkContents(tool, "bin", bins); reason != "" {
			return reason
		}
		return checkContents(tool, filepath.Join("lib", "python"+minor, "site-packages"), []string{"README.txt", "pip"})
	}
	return ""
}

// Only allow the package manager shipped with the interpreter. Projects
// and uv's own Python store are deliberately outside this inspection.
var pipMetadata = regexp.MustCompile(`^pip-[0-9]+(?:[.][0-9]+)*[.]dist-info$`)

func checkContents(tool mise.Tool, sub string, allowed []string) string {
	dir := filepath.Join(tool.Path, sub)
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return ""
	}
	real, err := filepath.EvalSymlinks(dir)
	if root, e := filepath.EvalSymlinks(tool.Path); err != nil || e != nil || real != filepath.Join(root, sub) {
		return "unsafe_distribution"
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "unsafe_distribution"
	}
	for _, entry := range entries {
		if filepath.Base(sub) == "site-packages" && entry.IsDir() && pipMetadata.MatchString(entry.Name()) {
			continue
		}
		if !slices.Contains(allowed, entry.Name()) {
			return "global_packages_present"
		}
	}
	return ""
}

func (l *local) planSwitch(ctx context.Context, u unit, it Item) Item {
	key := u.key
	selected, ok := l.selected.Tools[key]
	prior := l.pending[it.ID]
	if !ok || !sameSource(l.selected.Binding, l.snap.Binding) || !coretools.Version(it.Desired) ||
		!coretools.Version(selected.Version) || selected.Backend != "" || l.cfg.Mise.ToolAlias[key] != "" ||
		strings.Contains(key, ":") || reserved(toolCommand(key)) {
		return it
	}
	if prior.Switch == nil && (it.Reason != "another_version_installed" || selected.Version == it.Desired) {
		return it
	}
	selectedTool := l.distribution(key, selected.Version)
	if selected.Path != commandIn(selectedTool, toolCommand(key)) {
		return it
	}
	// The initial conflict describes the previous version. If a more
	// specific check fails, keep the copyable diagnosis in sync with it.
	hold := func(reason string) Item {
		cmd := toolCommand(key)
		inv := coretools.Native.Discover(l.paths.Home, l.paths.Data, cmd)
		inv.Owner, inv.Expected = "mise", filepath.Join(l.paths.Home, ".local/bin", cmd)
		it.Version = selected.Version
		return conflictItem(it, l.paths, cmd, reason, inv)
	}
	change := versionSwitch{From: selected.Version, To: it.Desired}
	if prior.Switch != nil {
		change = *prior.Switch
		change.committed = selected.Version == change.To
		if prior.Item != it.ID || prior.State != "running" || prior.Machine != l.snap.Machine ||
			!coretools.Version(change.From) || change.From == change.To || change.To != it.Desired ||
			!change.committed && (change.From != selected.Version || prior.Before != l.selected.Digest) {
			return hold("pending_version_change")
		}
		if it.Conflict == nil && it.State == "blocked" {
			return it
		}
	}
	old, next := l.distribution(key, change.From), l.distribution(key, change.To)
	oldID, err := distributionID(old)
	if err != nil {
		return hold("unsafe_distribution")
	}
	newID, err := distributionID(next)
	if err != nil {
		return hold("unsafe_distribution")
	}
	if change.committed && oldID == "" {
		return it
	}
	if oldID == "" || prior.Switch != nil && oldID != change.OldID {
		return hold("selected_installation_changed")
	}
	if prior.Switch == nil && newID != "" {
		return it // Never adopt or remove a pre-existing second installation.
	}
	if prior.Switch != nil && (change.NewID != "" && newID != "" && change.NewID != newID || change.committed && (newID == "" || change.NewID == "")) {
		return hold("staged_installation_changed")
	}
	change.OldID, change.NewID = oldID, newID
	if reason := checkDistribution(key, old); reason != "" {
		return hold(reason)
	}
	if newID != "" {
		if reason := checkDistribution(key, next); reason != "" {
			return hold(reason)
		}
	}
	if !change.committed && slices.Contains(toolProbes, toolCommand(key)) {
		seen := probeVersion(ctx, l.paths.Home, toolCommand(key), Item{Path: selected.Path})
		if seen.State != "found" || seen.Version != selected.Version {
			return hold("tool_runtime_mismatch")
		}
	}
	links, reason := l.switchLinks(key, change)
	if reason != "" {
		return hold(reason)
	}
	if prior.Switch == nil {
		for _, link := range links {
			if link.Current != "" {
				change.Linked = append(change.Linked, link.Name)
			}
		}
		if !slices.Contains(change.Linked, toolCommand(key)) {
			return it
		}
	}
	l.switches[it.ID] = &change
	data, _ := json.Marshal([]any{change, links})
	l.fingerprints[it.ID] = fmt.Sprintf("%x", sha256.Sum256(data))
	action := "upgrade"
	if coretools.Compare(change.From, change.To) > 0 {
		action = "downgrade"
	}
	if change.committed {
		action = "cleanup"
	}
	item := Item{
		ID: it.ID, State: "pending", Action: action, Via: "mise",
		Path: selected.Path, Global: links[0].Global, Version: selected.Version,
		Desired: it.Desired, RetireVersion: change.From,
	}
	if !change.committed {
		for _, link := range links[1:] {
			item.Bundled = append(item.Bundled, BundledLink{Name: link.Name, Global: link.Global})
		}
	}
	return item
}
