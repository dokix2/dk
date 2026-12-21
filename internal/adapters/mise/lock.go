package mise

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

var errLock = errors.New("invalid or ambiguous tool lock; regenerate mise.lock with mise lock")
var releaseNumber = regexp.MustCompile(`^v?[0-9]+(\.[0-9]+){0,4}([-+][0-9a-zA-Z.-]+)?$`)

// A locked npm tool is identified by both its version and its dependency graph.
type Projection struct {
	Version   string
	Data      []byte
	NPMDigest string
}

// NarrowLock resolves one request, retaining shared v5 package metadata.
// A local major symlink (e.g. node/24) can outrank a newer locked patch even
// in locked mode. Use the exact version and add it as an alias only to the
// disposable projection; all URLs and checksums still come from the commit.
func NarrowLock(src []byte, id, request, backend string) (Projection, error) {
	// Only the built-in Rust backend delegates to the shared rustup proxies.
	// Apply the same restriction in planning, installation and update checks.
	if id == "rust" {
		if backend != "" && backend != "core:rust" {
			return Projection{}, errLock
		}
		backend = "core:rust"
	}
	if strings.HasPrefix(id, "npm:") {
		if backend != "" && backend != id {
			return Projection{}, errLock
		}
		backend = id
	}
	var root map[string]any
	if len(src) > 8<<20 || toml.Unmarshal(src, &root) != nil {
		return Projection{}, errLock
	}
	format, ok := root["lockfile_version"].(int64)
	if !ok || (format != 2 && format != 5) {
		return Projection{}, errLock
	}
	tools, _ := root["tools"].(map[string]any)
	entries, _ := tools[id].([]any)
	var lock Projection
	var selected int
	for i, raw := range entries {
		entry, _ := raw.(map[string]any)
		specs, _ := entry["specifiers"].([]any)
		if !slices.Contains(specs, any(request)) {
			continue
		}
		if backend != "" && entry["backend"] != backend {
			return Projection{}, errLock
		}
		if lock.Version != "" {
			return Projection{}, errLock
		}
		v, ok := entry["version"].(string)
		if !ok || !releaseNumber.MatchString(v) {
			return Projection{}, errLock
		}
		lock.Version, selected = v, i
		if strings.HasPrefix(id, "npm:") {
			graph, _ := entry["aube"].(map[string]any)
			lock.NPMDigest, _ = graph["digest"].(string)
			if format != 5 || !lock.validNPM(id) || graph["path"] != npmGraphPath(id, v) {
				return Projection{}, errLock
			}
		}
		if !slices.Contains(specs, any(v)) {
			entry["specifiers"] = append(specs, v)
		}
	}
	if lock.Version == "" {
		return Projection{}, errLock
	}
	for i, raw := range entries {
		if i == selected {
			continue
		}
		entry, _ := raw.(map[string]any)
		specs, _ := entry["specifiers"].([]any)
		if slices.Contains(specs, any(lock.Version)) || lock.NPMDigest != "" && entry["version"] == lock.Version {
			return Projection{}, errLock
		}
	}
	data, err := toml.Marshal(root)
	if err != nil {
		return Projection{}, errLock
	}
	lock.Data = data
	return lock, nil
}
