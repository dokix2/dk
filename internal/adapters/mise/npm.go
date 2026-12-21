package mise

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/dokix2/dk/internal/strictjson"
)

var graphDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func (p Projection) validNPM(id string) bool {
	name, ok := strings.CutPrefix(id, "npm:")
	return ok && simpleTool.MatchString(name) && releaseNumber.MatchString(p.Version) && graphDigest.MatchString(p.NPMDigest)
}

func npmGraphPath(id, version string) string {
	return ".mise/locks/npm-" + strings.TrimPrefix(id, "npm:") + "/" + version
}

// mise lock --check covers the dependency graph, but the adjacent package
// manifest can change independently. Only accept the single locked request.
func validNPMManifest(data []byte, id, version string) bool {
	var m struct {
		Name         string            `json:"name"`
		Private      bool              `json:"private"`
		Dependencies map[string]string `json:"dependencies"`
	}
	return strictjson.Decode(data, &m) == nil && m.Name == "mise-npm-install" && m.Private &&
		len(m.Dependencies) == 1 && m.Dependencies[strings.TrimPrefix(id, "npm:")] == version
}

// StageNPM copies only the selected npm graph. The source is a regular-file snapshot
// of the approved commit. Never use an arbitrary path supplied by the lock.
func (p Projection) StageNPM(base, dir, id string) error {
	if !p.validNPM(id) {
		return errLock
	}
	rel := npmGraphPath(id, p.Version)
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = os.MkdirAll(filepath.Join(dir, rel), 0700); err != nil {
		return err
	}
	for _, file := range []string{"package.json", "aube-lock.yaml"} {
		path := filepath.Join(rel, file)
		data, err := root.ReadFile(path)
		if err != nil || file == "package.json" && !validNPMManifest(data, id, p.Version) {
			return errLock
		}
		if err = os.WriteFile(filepath.Join(dir, path), data, 0600); err != nil {
			return err
		}
	}
	return nil
}

// CheckNPMGraph verifies the graph offline even for existing installations,
// which skip the download.
func (c Client) CheckNPMGraph(ctx context.Context) error {
	_, err := c.run(ctx, false, "lock", "--check")
	return err
}

// WriteNPMIdentities projects only the metadata needed to locate previously
// installed versions. Neither exec nor outdated installs or re-resolves them.
func (c Client) WriteNPMIdentities(pins map[string]Projection) error {
	tools := map[string]any{}
	for id, pin := range pins {
		if !pin.validNPM(id) {
			return errLock
		}
		tools[id] = []any{map[string]any{
			"version": pin.Version, "backend": id, "specifiers": []string{pin.Version},
			"aube": map[string]string{"path": npmGraphPath(id, pin.Version), "digest": pin.NPMDigest},
		}}
	}
	data, err := toml.Marshal(map[string]any{"lockfile_version": 5, "tools": tools})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(c.Dir, "mise.lock"), data, 0600)
}
