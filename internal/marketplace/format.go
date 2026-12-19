// Package marketplace defines dk's versioned, data-only publication format.
// Reading an index never evaluates a plugin, an install script or a template.
package marketplace

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/strictjson"
)

const Schema = 1
const DependencySchema = 2
const ResourceSchema = 3
const CommandSchema = 4
const MaxBytes = 1 << 20
const MaxPlugins = 512

// ValidateFile reads only a publication manifest. It never executes an asset.
func ValidateFile(kind, path string, local bool) (string, int, error) {
	if kind != "plugin" && kind != "marketplace" {
		return "", 0, errors.New("expected plugin or marketplace")
	}
	if path == "" {
		path = kind + ".json"
	}
	if st, err := os.Lstat(path); err == nil && st.IsDir() {
		path = filepath.Join(path, kind+".json")
	}
	if kind == "plugin" {
		plugin, err := ReadPlugin(path, local)
		if err != nil {
			return "", 0, err
		}
		return plugin.ID + "@" + plugin.Version, plugin.Schema, nil
	}
	b, err := ReadFile(path)
	if err != nil {
		return "", 0, err
	}
	var index Index
	if err = Decode(b, &index); err != nil {
		return "", 0, err
	}
	if err = index.Validate(local); err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("%s (%d plugins)", index.Name, len(index.Plugins)), index.Schema, nil
}

type Index struct {
	Schema  int      `json:"schema"`
	Name    string   `json:"name"`
	Plugins []Plugin `json:"plugins"`
}

type Plugin struct {
	Schema int `json:"schema"`
	features.Manifest
	Description string   `json:"description"`
	Keywords    []string `json:"keywords,omitempty"`
}

func Digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func validText(text string, max int) bool {
	return text != "" && utf8.ValidString(text) && utf8.RuneCountInString(text) <= max &&
		text == strings.TrimSpace(text) && !strings.ContainsFunc(text, func(r rune) bool {
		return !unicode.IsPrint(r) && r != ' '
	})
}

func (p Plugin) Validate(allowLocal bool) error {
	if err := p.Manifest.ValidateRequirements(p.Schema, true); err != nil {
		return err
	}
	if !features.ValidCommand(p.ID) {
		return errors.New("invalid or reserved plugin id")
	}
	if !features.ValidVersion(p.Version) || p.Protocol != features.Protocol {
		return errors.New("expected exact plugin version and protocol 1")
	}
	if !validText(p.Description, 200) || len(p.Keywords) > 16 {
		return errors.New("expected a one-line description and at most 16 keywords")
	}
	seen := map[string]bool{}
	for _, word := range p.Keywords {
		key := strings.ToLower(word)
		if !validText(word, 40) || seen[key] {
			return errors.New("invalid or repeated plugin keyword")
		}
		seen[key] = true
	}
	if len(p.Platforms) == 0 {
		return errors.New("at least one platform is required")
	}
	for platform, asset := range p.Platforms {
		switch platform {
		case "darwin-arm64", "darwin-amd64", "linux-arm64", "linux-amd64":
		default:
			return errors.New("unsupported plugin platform")
		}
		if !validText(asset.Source, 2048) {
			return errors.New("invalid artifact source")
		}
		if err := asset.Validate(allowLocal); err != nil {
			return fmt.Errorf("%s: %w", platform, err)
		}
	}
	return nil
}

func (m Index) Validate(allowLocal bool) error {
	if (m.Schema < Schema || m.Schema > CommandSchema) || !validText(m.Name, 80) || m.Plugins == nil || len(m.Plugins) > MaxPlugins {
		return errors.New("expected marketplace schema 1, 2, 3 or 4, name and an array of up to 512 plugins")
	}
	seen := map[string]bool{}
	for i, p := range m.Plugins {
		if p.Schema > m.Schema {
			return fmt.Errorf("plugins[%d] requires marketplace schema %d", i, p.Schema)
		}
		if err := p.Validate(allowLocal); err != nil {
			return fmt.Errorf("plugins[%d]: %w", i, err)
		}
		if seen[p.ID] {
			return fmt.Errorf("duplicate plugin id %s", p.ID)
		}
		seen[p.ID] = true
	}
	return nil
}

func (p Plugin) Matches(alias, name string, terms []string) bool {
	haystack := strings.ToLower(strings.Join([]string{alias + "/" + p.ID, name, p.Description, strings.Join(p.Keywords, " ")}, "\n"))
	for _, term := range terms {
		if !strings.Contains(haystack, strings.ToLower(term)) {
			return false
		}
	}
	return true
}

func Decode(data []byte, dst any) error {
	if len(data) > MaxBytes {
		return errors.New("oversized marketplace JSON")
	}
	return strictjson.Decode(data, dst)
}

func ReadFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > MaxBytes {
		return nil, errors.New("expected a regular JSON file up to 1 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil || int64(len(data)) != st.Size() {
		return nil, errors.New("cannot read marketplace JSON")
	}
	return data, nil
}

func ReadPlugin(path string, allowLocal bool) (Plugin, error) {
	var p Plugin
	data, err := ReadFile(path)
	if err != nil {
		return p, err
	}
	if err = Decode(data, &p); err != nil {
		return p, err
	}
	return p, p.Validate(allowLocal)
}

// Build produces a stable index regardless of input order. A relative
// artifact path in a local index is relative to marketplace.json.
func Build(name string, paths []string, allowLocal bool) ([]byte, error) {
	if len(paths) == 0 || len(paths) > MaxPlugins {
		return nil, errors.New("supply between 1 and 512 plugin files")
	}
	index := Index{Schema: Schema, Name: name}
	for i, path := range paths {
		p, err := ReadPlugin(path, allowLocal)
		if err != nil {
			return nil, fmt.Errorf("plugin file %d: %w", i+1, err)
		}
		index.Schema = max(index.Schema, p.Schema)
		index.Plugins = append(index.Plugins, p)
	}
	if err := index.Validate(allowLocal); err != nil {
		return nil, err
	}
	slices.SortFunc(index.Plugins, func(a, b Plugin) int { return strings.Compare(a.ID, b.ID) })
	data, err := json.MarshalIndent(index, "", "  ")
	if err != nil || len(data) >= MaxBytes {
		return nil, errors.New("marketplace index exceeds 1 MiB")
	}
	return append(data, '\n'), nil
}
