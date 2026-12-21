package environment

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/dokix2/dk/internal/adapters/native"
	"github.com/dokix2/dk/internal/adapters/remote"
	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/features"
)

type Feature struct {
	Mode     string `toml:"mode"`
	Version  string `toml:"version"`
	Manifest string `toml:"manifest"`
	pin      *pluginPin
	localDir string
}
type layer struct {
	Native   map[string]string  `toml:"native,omitempty"`
	Core     CorePolicy         `toml:"core"`
	Toolset  string             `toml:"toolset"`
	Features map[string]Feature `toml:"features"`
}
type Settings struct {
	apps         map[string]appTarget
	Optional     map[string]PackageSpec `toml:"optional,omitempty"`
	Native       map[string]string      `toml:"native,omitempty"`
	Core         CorePolicy             `toml:"core"`
	Toolset      string                 `toml:"toolset"`
	Schema       int                    `toml:"schema"`
	Features     map[string]Feature     `toml:"features"`
	Environments map[string]layer       `toml:"environments"`
	Mise         MiseConfig             `toml:"-"`
	Inline       *MiseConfig            `toml:"mise,omitempty"`
}
type MiseConfig struct {
	Tools     map[string]string `toml:"tools,omitempty"`
	ToolAlias map[string]string `toml:"tool_alias,omitempty"`
	Bootstrap Bootstrap         `toml:"bootstrap,omitempty"`
	Dotfiles  map[string]File   `toml:"dotfiles,omitempty"`
}
type Bootstrap struct {
	Remote struct {
		Hosts map[string]remote.Host `toml:"hosts"`
	} `toml:"remote"`
	Packages map[string]string `toml:"packages,omitempty"`
	Files    map[string]File   `toml:"files,omitempty"`
}
type File struct {
	Source  string  `toml:"source,omitempty"`
	Content *string `toml:"content,omitempty"`
	Mode    string  `toml:"mode,omitempty"`
}

func decode(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if len(data) > 1<<20 {
		return errors.New("configuration file too large")
	}
	if err = toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(v); err != nil {
		return fmt.Errorf("invalid or unsupported TOML in %s", filepath.Base(path))
	}
	return nil
}

func Load(s *Snapshot) (Settings, error) {
	var c Settings
	if err := decode(filepath.Join(s.Root, "dk.toml"), &c); err != nil {
		return c, errors.New("invalid or missing dk.toml (schema = 1)")
	}
	if c.Schema != Schema {
		return c, errors.New("unsupported dk.toml schema")
	}
	// A Git environment may keep the candidate list next to mise.toml. A
	// single-file environment never reads anything outside its snapshot.
	if s.File == "" {
		var catalog struct {
			Optional map[string]PackageSpec `toml:"optional"`
		}
		if err := decode(filepath.Join(s.Root, "optional.toml"), &catalog); err == nil {
			if c.Optional != nil {
				return c, errors.New("declare [optional] in either optional.toml or dk.toml")
			}
			c.Optional = catalog.Optional
		} else if !os.IsNotExist(err) {
			return c, err
		}
	}
	if err := c.Core.validate(); err != nil {
		return c, err
	}
	if err := validateNative(c.Native); err != nil {
		return c, err
	}
	if c.Native == nil {
		c.Native = map[string]string{}
	}
	for _, e := range c.Environments {
		if err := validateNative(e.Native); err != nil {
			return c, err
		}
		if err := e.Core.validate(); err != nil {
			return c, err
		}
	}
	if c.Core.Versions == nil {
		c.Core.Versions = make(map[string]string)
	}
	if c.Features == nil {
		c.Features = make(map[string]Feature)
	}
	if err := loadPins(s, c.Features); err != nil {
		return c, err
	}
	merge := func(l layer) {
		maps.Copy(c.Native, l.Native)
		maps.Copy(c.Core.Versions, l.Core.Versions)
		if l.Toolset != "" {
			c.Toolset = l.Toolset
		}
		for k, v := range l.Features {
			c.Features[k] = v
		}
	}
	if s.Environment != "" {
		e, ok := c.Environments[s.Environment]
		if !ok {
			return c, errors.New("selected environment not defined in dk.toml")
		}
		merge(e)
	}
	var overrides layer
	err := decode(filepath.Join(s.Root, "profiles", s.Machine+".toml"), &overrides)
	if err != nil && !os.IsNotExist(err) {
		return c, err
	}
	if err := overrides.Core.validate(); err != nil {
		return c, err
	}
	if err := validateNative(overrides.Native); err != nil {
		return c, err
	}
	merge(overrides)
	maps.DeleteFunc(c.Native, func(_ string, policy string) bool { return policy == "ignore" })
	if s.File != "" {
		if c.Inline != nil {
			c.Mise = *c.Inline
		}
		if c.Toolset != "" || len(c.Mise.Bootstrap.Remote.Hosts) != 0 {
			return c, errors.New("toolsets and machine inventory require a Git environment")
		}
	} else if c.Inline != nil {
		return c, errors.New("use mise.toml for a Git environment")
	} else if err = decode(filepath.Join(s.Root, "mise.toml"), &c.Mise); err != nil {
		return c, errors.New("invalid or unsupported mise.toml (use the documented declarative subset)")
	}
	if c.Toolset != "" {
		if !idPattern.MatchString(c.Toolset) || strings.Contains(c.Toolset, "..") {
			return c, errors.New("invalid toolset name")
		}
		var selected MiseConfig
		if err = decode(filepath.Join(s.Root, "toolsets", c.Toolset, "mise.toml"), &selected); err != nil {
			return c, errors.New("missing or unsupported toolset mise.toml")
		}
		if len(selected.Bootstrap.Remote.Hosts) > 0 {
			return c, errors.New("define the inventory only in the root mise.toml")
		}
		selected.Bootstrap.Remote = c.Mise.Bootstrap.Remote
		c.Mise = selected
	}
	// Validate every candidate as part of the same ownership domain. A
	// successful load also guarantees that choosing "all" is unambiguous.
	full, _, err := c.packagesFor("all", false)
	if err != nil {
		return c, err
	}
	if err = validateMise(s, &full.Mise); err != nil {
		return c, err
	}
	if err = validateNativeOwners(full); err != nil {
		return c, err
	}
	for name, f := range c.Features {
		if !ValidFeatureName(name) {
			return c, errors.New("invalid or reserved feature name")
		}
		switch f.Mode {
		case "observe", "ignore":
			if f.Manifest != "" || f.Version != "" {
				return c, errors.New("only managed features can specify version and manifest")
			}
		case "manage":
			if f.pin != nil {
				continue
			}
			if s.File != "" {
				return c, errors.New("managed plugin manifests require a Git environment")
			}
			if !features.ValidVersion(f.Version) {
				return c, fmt.Errorf("%s needs an exact feature version", name)
			}
			if f.Manifest == "" {
				f.Manifest = "features/" + name + "/manifest.json"
			}
			if !safeRelative(f.Manifest) || !strings.HasSuffix(f.Manifest, ".json") {
				return c, errors.New("manifest must be a relative JSON file")
			}
			c.Features[name] = f
		default:
			return c, fmt.Errorf("invalid feature mode for %s", name)
		}
	}
	return c, nil
}

var versionID = regexp.MustCompile(`^v?[0-9]+(\.[0-9]+){0,3}([-+][A-Za-z0-9.-]+)?$`)

func validateNative(tools map[string]string) error {
	for name, policy := range tools {
		if !native.Known(name) || (policy != "latest" && policy != "ignore") {
			return errors.New("[native] expects a supported CLI (agy, claude or codex) with latest or ignore")
		}
	}
	return nil
}

// The macOS Claude cask installs only the desktop app. The distinct
// claude-code and antigravity-cli casks publish terminal commands.
func validateNativeOwners(c Settings) error {
	owned := map[string]string{}
	maps.Copy(owned, c.Native)
	overlaps := func(a, b string) bool { return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/") }
	for name := range c.Native {
		if helper := native.Companion(name); helper != "" {
			owned[helper] = "bundled"
		}
	}
	for key, app := range c.apps {
		if cmd := app.Command; cmd != "" {
			if owned[cmd] != "" {
				return fmt.Errorf("multiple managers for %s. Choose one global installation", cmd)
			}
			owned[cmd] = key
		}
	}
	if len(owned) == 0 {
		return nil
	}
	for _, app := range c.apps {
		for _, cmd := range app.CheckCommands {
			if strings.HasPrefix(owned[cmd], "brew-cask:") {
				return fmt.Errorf("%s is already declared as an app launcher. Choose one global installation", cmd)
			}
		}
	}
	check := func(key string) error {
		cmd := toolCommand(key)
		switch cmd {
		case "claude-code":
			cmd = "claude"
		case "antigravity-cli":
			cmd = "agy"
		case "claude":
			if strings.HasPrefix(key, "brew-cask:") {
				return nil
			}
		}
		if owned[cmd] != "" && owned[cmd] != key {
			return fmt.Errorf("multiple managers for %s. Choose one global installation", cmd)
		}
		return nil
	}
	for k := range c.Mise.Tools {
		for _, bundled := range bundledCommands(k) {
			if owned[bundled] != "" {
				return fmt.Errorf("multiple managers for %s. Choose one global installation", bundled)
			}
		}
		if err := check(k); err != nil {
			return err
		}
	}
	for k := range c.Mise.Bootstrap.Packages {
		if err := check(k); err != nil {
			return err
		}
	}
	for _, files := range []map[string]File{c.Mise.Bootstrap.Files, c.Mise.Dotfiles} {
		for k := range files {
			k = strings.ToLower(k)
			for cmd := range owned {
				for _, dst := range []string{"~/.local/bin/" + cmd, "~/bin/" + cmd} {
					if overlaps(k, dst) {
						return errors.New("managed file overlaps a native command")
					}
				}
			}
			if c.Native["codex"] != "" && overlaps(k, "~/.codex/packages/standalone") ||
				c.Native["claude"] != "" && overlaps(k, "~/.local/share/claude/versions") {
				return errors.New("managed file overlaps a native installation")
			}
		}
	}
	return nil
}

// ValidFeatureName returns true for extension names outside the core command set.
func ValidFeatureName(s string) bool {
	return features.ValidCommand(s)
}
func safeRelative(path string) bool {
	return path != "." && filepath.IsLocal(path) && filepath.Clean(path) == path && !strings.ContainsAny(path, "\x00\r\n\\{}$~")
}

var packageID = regexp.MustCompile(`^(brew|brew-cask|apt|dnf):[a-zA-Z0-9][a-zA-Z0-9+_.@/-]*$`)
var toolID = regexp.MustCompile(`^((?:npm:)?[a-z][a-z0-9_-]*|(?:github|aqua):[a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+)$`)

// Keep the executable name used by feature requirements and env exec.
// Only plain same-name conda packages are supported as backend aliases.
func validToolAlias(name, backend string) bool {
	return name != "rust" && !strings.Contains(name, ":") && backend == "conda:"+name
}

// Map aliases to the executable the user will invoke. Ownership is by
// command name, not by registry key or package spelling.
func executableName(name string) string {
	name = strings.ToLower(name)
	if strings.Contains(name, ":") {
		_, name, _ = strings.Cut(name, ":")
	}
	name = filepath.Base(name)
	name, _, _ = strings.Cut(name, "@")
	switch name {
	case "github-cli":
		return "gh"
	case "python":
		return "python3"
	case "rust":
		return "rustc"
	case "nodejs":
		return "node"
	case "homebrew":
		return "brew"
	}
	return name
}
func toolCommand(key string) string {
	if cmd, ok := strings.CutPrefix(key, "npm:"); ok {
		return cmd
	}
	switch strings.ToLower(key) {
	case "aqua:cli/cli", "github:cli/cli":
		return "gh"
	case "aqua:homebrew/brew", "github:homebrew/brew":
		return "brew"
	}
	return executableName(key)
}

// Only export known commands distributed with a runtime. Never glob bin/,
// which may also contain tools separately installed by the user.
func bundledCommands(name string) []string {
	switch name {
	case "bun", "core:bun":
		return []string{"bunx"}
	case "go", "core:go":
		return []string{"gofmt"}
	case "rust", "core:rust":
		return []string{"cargo", "rustup"}
	case "node", "nodejs", "core:node":
		return []string{"npm", "npx", "corepack"}
	case "python", "core:python":
		return []string{"python", "pip", "pip3"}
	case "uv", "aqua:astral-sh/uv", "github:astral-sh/uv":
		return []string{"uvx"}
	default:
		return nil
	}
}

// The standard Go bundle and rustup proxies always include the commands
// listed above. Other distributions can change their optional commands.
func requiredCompanions(name string) bool {
	return name == "go" || name == "rust"
}

func reserved(name string) bool { return coretools.IsCore(name) || name == "dk" }
func validateMise(s *Snapshot, c *MiseConfig) error {
	hosts := c.Bootstrap.Remote.Hosts
	endpoints := map[remote.Host]bool{}
	names := map[string]bool{}
	for id, h := range hosts {
		if !idPattern.MatchString(id) || h.Validate() != nil {
			return errors.New("invalid SSH inventory")
		}
		canonical := strings.ToLower(id)
		endpoint := h.Endpoint()
		if names[canonical] || endpoints[endpoint] {
			return errors.New("duplicate machine or SSH destination")
		}
		names[canonical] = true
		endpoints[endpoint] = true
	}
	if len(hosts) > 0 && hosts[s.Machine].Host == "" {
		return errors.New("machine is absent from bootstrap.remote.hosts")
	}
	commands := map[string]bool{}
	for name, v := range c.Tools {
		cmd := toolCommand(name)
		if strings.HasPrefix(name, "npm:") && c.Tools["node"] == "" {
			return errors.New("declare node in [tools] for npm commands")
		}
		if reserved(cmd) {
			return fmt.Errorf("%s is a core command. Use dk setup and [core.versions] instead of a second installation", cmd)
		}
		if commands[cmd] {
			return fmt.Errorf("multiple managers for %s. Choose one global installation", cmd)
		}
		commands[cmd] = true
		for _, bundled := range bundledCommands(name) {
			if commands[bundled] {
				return fmt.Errorf("multiple managers for %s. Choose one global installation", bundled)
			}
			commands[bundled] = true
		}
		if !toolID.MatchString(name) || strings.Contains(name, "..") || (!versionID.MatchString(v) && v != "latest") {
			return errors.New("expected registry tool name and numeric version or latest")
		}
	}
	for name, backend := range c.ToolAlias {
		if c.Tools[name] == "" || !validToolAlias(name, backend) {
			return errors.New("tool_alias requires a declared tool and a matching conda package")
		}
	}
	packages := map[string]bool{}
	for k, v := range c.Bootstrap.Packages {
		cmd := executableName(k)
		if reserved(cmd) {
			return fmt.Errorf("%s is a core command. Use dk setup and [core.versions] instead of a second installation", cmd)
		}
		manager, _, _ := strings.Cut(k, ":")
		if manager == "brew-cask" {
			manager = "brew"
		}
		if commands[cmd] || packages[manager+":"+cmd] {
			return fmt.Errorf("multiple managers for %s. Choose one global installation", cmd)
		}
		packages[manager+":"+cmd] = true
		if !packageID.MatchString(k) || strings.Contains(k, "..") || v != "latest" {
			return errors.New("bootstrap packages must use a supported manager and latest")
		}
	}
	seen := map[string]bool{}
	for section, files := range map[string]map[string]File{"dotfiles": c.Dotfiles, "files": c.Bootstrap.Files} {
		for key, file := range files {
			rel, home := strings.CutPrefix(key, "~/")
			canonical := strings.ToLower(key)
			if dir, cmd := filepath.Split(canonical); (dir == "~/.local/bin/" || dir == "~/bin/") && (reserved(cmd) || commands[cmd]) {
				return errors.New("managed file overlaps a global tool")
			}
			if !home || !safeRelative(rel) || seen[canonical] {
				return errors.New("declare each managed ~/file once")
			}
			for other := range seen {
				if strings.HasPrefix(canonical, other+"/") || strings.HasPrefix(other, canonical+"/") {
					return errors.New("overlapping managed file paths")
				}
			}
			seen[canonical] = true
			if (file.Content == nil) == (file.Source == "") {
				return errors.New("files require exactly one of source or content")
			}
			if file.Source != "" {
				if !safeRelative(file.Source) || !strings.HasPrefix(file.Source, "dotfiles/") {
					return errors.New("source must be under dotfiles/")
				}
				st, err := os.Lstat(filepath.Join(s.Root, file.Source))
				if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
					return errors.New("missing or oversized dotfile source")
				}
				data, err := os.ReadFile(filepath.Join(s.Root, file.Source))
				if err != nil || hasTemplate(string(data)) {
					return errors.New("unsupported dotfile source or template")
				}
			}
			if file.Content != nil && hasTemplate(*file.Content) {
				return errors.New("file templates are not supported")
			}
			if section == "dotfiles" {
				if (file.Source != "" && file.Mode != "copy") || (file.Content != nil && file.Mode != "") {
					return errors.New("use mode = copy for dotfile sources, omit mode for inline content")
				}
			} else if file.Mode != "0600" && file.Mode != "0644" {
				return errors.New("set bootstrap file mode to 0600 or 0644")
			}
		}
	}
	return nil
}

// mise may evaluate template expressions even in a read-only status query.
func hasTemplate(v string) bool {
	return strings.Contains(v, "{{") || strings.Contains(v, "{%") || strings.Contains(v, "{#")
}
