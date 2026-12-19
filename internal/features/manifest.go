// Package features installs pinned standalone dk commands in a private registry.
// The caller chooses a trusted manifest and prepares any declared tools.
package features

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/dokix2/dk/internal/pluginspec"
	command "github.com/dokix2/dk/protocol/commandv1"
	resource "github.com/dokix2/dk/protocol/resourcev1"
)

const Protocol = 1

var (
	ErrUnsupported    = errors.New("unsupported feature protocol or platform")
	ErrConflict       = errors.New("feature path or version conflict")
	ErrIntegrity      = errors.New("feature integrity check failed")
	ErrManifest       = errors.New("invalid plugin requirements")
	ErrReleaseChanged = errors.New("plugin release contents changed")
	ErrNotInstalled   = errors.New("feature not installed")
	ErrStalePlan      = errors.New("feature changed, plan again")
)

const platform = runtime.GOOS + "-" + runtime.GOARCH

func ValidID(s string) bool           { return pluginspec.ValidID(s) }
func ValidCommand(s string) bool      { return pluginspec.ValidCommand(s) }
func ValidVersion(s string) bool      { return pluginspec.ValidVersion(s) }
func CompareVersions(a, b string) int { return pluginspec.CompareVersions(a, b) }

// Document is the execution-only form, also used by direct environment
// manifests. Published descriptions and search terms do not affect execution.
type Document struct {
	Schema int `json:"schema,omitempty"`
	Manifest
}

// Capabilities is a versioned opt-in, verified as part of the release.
// Ordinary commands, including status and install, keep their original argv.
type Capabilities struct {
	// Kept in its original form for schema 3 release hashes and receipts.
	Resources  int                   `json:"resources,omitempty"`
	Commands   *command.Declaration  `json:"commands,omitempty"`
	Management *resource.Declaration `json:"management,omitempty"`
}

// Preserve the distinction between a missing field and explicit version 0.
func (c *Capabilities) UnmarshalJSON(data []byte) error {
	var raw struct {
		Resources  *int                  `json:"resources"`
		Commands   *command.Declaration  `json:"commands"`
		Management *resource.Declaration `json:"management"`
	}
	d := json.NewDecoder(strings.NewReader(string(data)))
	d.DisallowUnknownFields()
	if d.Decode(&raw) != nil || raw.Resources != nil && *raw.Resources != resource.Version {
		return ErrManifest
	}
	*c = Capabilities{Commands: raw.Commands, Management: raw.Management}
	if raw.Resources != nil {
		c.Resources = *raw.Resources
	}
	return nil
}

func (c *Capabilities) Valid() bool {
	if c == nil {
		return true
	}
	if c.Resources != 0 {
		return c.Resources == resource.Version && c.Commands == nil && c.Management == nil
	}
	return c.Commands.Valid() && c.Management.Compatible(c.Commands.Actions)
}

func (c *Capabilities) ManagerVersion() int {
	if c == nil {
		return 0
	}
	if c.Management != nil {
		return c.Management.Version
	}
	return c.Resources
}

func (c *Capabilities) validFor(schema int) bool {
	switch schema {
	case 1, 2:
		return c == nil
	case 3:
		return c != nil && c.Resources == resource.Version && c.Valid()
	case 4:
		return c != nil && c.Commands != nil && c.Valid()
	default:
		return false
	}
}

type Manifest struct {
	Capabilities    *Capabilities            `json:"capabilities,omitempty"`
	ID              string                   `json:"id"`
	Version         string                   `json:"version"`
	Protocol        int                      `json:"protocol"`
	Platforms       map[string]Artifact      `json:"platforms"`
	Requires        []Requirement            `json:"requires,omitempty"`
	RequiresPlugins []pluginspec.Requirement `json:"requires_plugins,omitzero"`
}

var toolVersion = regexp.MustCompile(`^(latest|v?[0-9]+(\.[0-9]+){0,3}([-+][A-Za-z0-9.-]+)?)$`)

// ValidateRequirements applies the publication rules to both marketplace
// plugins and versioned direct manifests. Unversioned direct manifests may include
// advisory phases that are not installation or runtime requirements.
func (m Manifest) ValidateRequirements(schema int, published bool) error {
	switch schema {
	case 1:
		if m.RequiresPlugins != nil {
			return errors.New("requires_plugins needs schema 2")
		}
	case 2, 3, 4:
		if m.RequiresPlugins == nil {
			return errors.New("schema 2, 3 or 4 requires a requires_plugins array")
		}
	default:
		return errors.New("expected plugin schema 1, 2, 3 or 4")
	}
	if !m.Capabilities.validFor(schema) {
		return errors.New("invalid plugin capabilities for this schema")
	}
	if err := pluginspec.Validate(m.ID, m.RequiresPlugins, published); err != nil {
		return err
	}
	if !published && schema == 1 {
		for _, dep := range m.Requires {
			if !ValidID(dep.Tool) || !ValidID(dep.Phase) {
				return errors.New("invalid feature tool requirement")
			}
		}
		return nil
	}
	if len(m.Requires) > 32 {
		return errors.New("at most 32 requirements are allowed")
	}
	deps := map[string]bool{}
	for _, req := range m.Requires {
		key := req.Phase + "/" + req.Tool
		if deps[key] || !ValidID(req.Tool) || req.Tool == "dk" || req.Phase != "setup" && req.Phase != "run" ||
			len(req.Version) > 100 || req.Version != "" && !toolVersion.MatchString(req.Version) {
			return errors.New("invalid or repeated tool requirement")
		}
		deps[key] = true
	}
	return nil
}

type Artifact struct {
	Source string `json:"source"`
	SHA256 string `json:"sha256"`
}

type Requirement struct {
	Tool    string `json:"tool"`
	Phase   string `json:"phase"`
	Version string `json:"version,omitempty"`
}

// Plan binds an install to the exact manifest, platform and observed activation.
// Source and ManifestPath are local implementation details, not CLI diagnostics.
type Plan struct {
	Capabilities      *Capabilities            `json:"capabilities,omitempty"`
	ID                string                   `json:"id"`
	Version           string                   `json:"version"`
	Platform          string                   `json:"platform"`
	SHA256            string                   `json:"sha256"`
	Source            string                   `json:"-"`
	ManifestPath      string                   `json:"-"`
	ManifestSHA256    string                   `json:"manifest_sha256"`
	DeclarationSHA256 string                   `json:"declaration_sha256"`
	Requires          []Requirement            `json:"requires,omitempty"`
	RequiresPlugins   []pluginspec.Requirement `json:"requires_plugins,omitzero"`
	Current           Status                   `json:"current"`
	Changed           bool                     `json:"changed"`
}

func validDigest(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func validSource(s string) bool { return DefaultTransports().resolve(s, true) != nil }

// Validate checks every advertised platform, including those other than the
// author's. A remote catalog must never select a file from the consumer's disk.
func (a Artifact) Validate(allowLocal bool) error {
	if !validDigest(a.SHA256) || strings.ToLower(a.SHA256) != a.SHA256 {
		return errors.New("expected a lowercase SHA-256 digest")
	}
	if len(a.Source) > 2048 || strings.ContainsAny(a.Source, " \t\r\n") || DefaultTransports().resolve(a.Source, allowLocal) == nil {
		if !allowLocal {
			return errors.New("expected a portable HTTPS or github-release source")
		}
		return errors.New("invalid artifact source")
	}
	return nil
}

// Plan only reads local metadata and verifies installed artifacts. It never
// downloads a release, creates a directory or executes the requested feature.
func (r Registry) Plan(manifestPath, id, version string) (Plan, error) {
	if !ValidID(id) || !ValidVersion(version) {
		return Plan{}, errors.New("expected a feature ID and an exact release version")
	}
	path, err := filepath.Abs(manifestPath)
	if err != nil {
		return Plan{}, err
	}
	var m Document
	hash, err := readMetadata(path, &m)
	if err != nil {
		return Plan{}, err
	}
	if m.ID != id || m.Version != version {
		return Plan{}, fmt.Errorf("%w: manifest does not match %s@%s", ErrConflict, id, version)
	}
	schema := m.Schema
	if schema == 0 && !r.Published {
		schema = 1
	}
	if err := m.ValidateRequirements(schema, r.Published); err != nil {
		return Plan{}, fmt.Errorf("%w: %w: %v", ErrIntegrity, ErrManifest, err)
	}
	declaration, err := json.Marshal(m.Manifest)
	if err != nil {
		return Plan{}, err
	}
	a, ok := m.Platforms[platform]
	if m.Protocol != Protocol || !ok {
		return Plan{}, fmt.Errorf("%w: %s@%s, %s", ErrUnsupported, id, version, platform)
	}
	if !validDigest(a.SHA256) || r.Transports.resolve(a.Source, true) == nil {
		return Plan{}, fmt.Errorf("%w: invalid source or SHA-256 for %s", ErrIntegrity, platform)
	}
	current, err := r.Inspect(id)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{
		ID: id, Version: version, Platform: platform, SHA256: strings.ToLower(a.SHA256),
		Source: a.Source, ManifestPath: path, ManifestSHA256: hash, Requires: m.Requires,
		DeclarationSHA256: fmt.Sprintf("%x", sha256.Sum256(declaration)), RequiresPlugins: m.RequiresPlugins, Capabilities: m.Capabilities,
		Current: current, Changed: current.Version != version,
	}
	if !p.Changed && p.SHA256 != current.SHA256 {
		return Plan{}, fmt.Errorf("%w: %w: %s@%s already has a different digest", ErrConflict, ErrReleaseChanged, id, version)
	}
	if p.Changed {
		if err := r.checkDestination(p); err != nil {
			return Plan{}, err
		}
	}
	return p, nil
}
