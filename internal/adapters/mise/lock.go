package mise

import (
	"errors"
	"regexp"
	"slices"

	"github.com/pelletier/go-toml/v2"
)

var errLock = errors.New("invalid or ambiguous tool lock; regenerate mise.lock with mise lock")
var releaseNumber = regexp.MustCompile(`^v?[0-9]+(\.[0-9]+){0,4}([-+][0-9a-zA-Z.-]+)?$`)

// NarrowLock resolves one request, retaining shared v5 package metadata.
// A local major symlink (e.g. node/24) can outrank a newer locked patch even
// in locked mode. Use the exact version and add it as an alias only to the
// disposable projection; all URLs and checksums still come from the commit.
func NarrowLock(src []byte, id, request, backend string) (string, []byte, error) {
	// Only the built-in Rust backend delegates to the shared rustup proxies.
	// Apply the same restriction in planning, installation and update checks.
	if id == "rust" {
		if backend != "" && backend != "core:rust" {
			return "", nil, errLock
		}
		backend = "core:rust"
	}
	var root map[string]any
	if len(src) > 8<<20 || toml.Unmarshal(src, &root) != nil {
		return "", nil, errLock
	}
	format, ok := root["lockfile_version"].(int64)
	if !ok || (format != 2 && format != 5) {
		return "", nil, errLock
	}
	tools, _ := root["tools"].(map[string]any)
	entries, _ := tools[id].([]any)
	version := ""
	for _, raw := range entries {
		entry, _ := raw.(map[string]any)
		specs, _ := entry["specifiers"].([]any)
		if !slices.Contains(specs, any(request)) {
			continue
		}
		if backend != "" && entry["backend"] != backend {
			return "", nil, errLock
		}
		if version != "" {
			return "", nil, errLock
		}
		v, ok := entry["version"].(string)
		if !ok || !releaseNumber.MatchString(v) {
			return "", nil, errLock
		}
		version = v
		if !slices.Contains(specs, any(v)) {
			entry["specifiers"] = append(specs, v)
		}
	}
	if version == "" {
		return "", nil, errLock
	}
	for _, raw := range entries {
		entry, _ := raw.(map[string]any)
		if entry["version"] != version {
			specs, _ := entry["specifiers"].([]any)
			if slices.Contains(specs, any(version)) {
				return "", nil, errLock
			}
		}
	}
	data, err := toml.Marshal(root)
	if err != nil {
		return "", nil, errLock
	}
	return version, data, nil
}
