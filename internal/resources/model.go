// Package resources defines the host's policy for independently managed
// connections. Item names, targets and definition payloads are opaque to dk.
package resources

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/dokix2/dk/internal/dependencies"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/pluginspec"
	wire "github.com/dokix2/dk/protocol/resourcev1"
)

var (
	ErrInvalid      = errors.New("invalid resource request")
	ErrContract     = errors.New("invalid manager response")
	ErrUnavailable  = errors.New("resource manager unavailable")
	ErrState        = errors.New("resource ownership record unreadable")
	ErrSource       = errors.New("resource marketplace unavailable")
	ErrMixedMarket  = errors.New("use a separate resource marketplace for content. This source includes a plugin marketplace")
	KeyPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,127}$`)
	digestPattern   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	revisionPattern = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)
	reasonPattern   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
)

func Digest(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func ValidDigest(s string) bool   { return digestPattern.MatchString(s) }
func ValidRevision(s string) bool { return revisionPattern.MatchString(s) }
func ValidReason(s string) bool   { return reasonPattern.MatchString(s) }
func Display(s string) bool {
	return len(s) <= 300 && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

// ManagerVerb is reserved even if chosen as the entry point of a saved command.
func ManagerVerb(args []string) bool {
	return len(args) > 0 && wire.Reserved(args[0])
}

func ValidItem(s string) bool {
	a, b, ok := strings.Cut(s, "/")
	return ok && pluginspec.ValidID(a) && pluginspec.ValidID(b)
}
func Unique(ids []string, valid func(string) bool) bool {
	seen := map[string]bool{}
	for _, id := range ids {
		if !valid(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

type Manager interface {
	Call(context.Context, wire.Request) (wire.Result, error)
}

type Source struct {
	Origin string `json:"origin"`
	Path   string `json:"path,omitempty"`
	Git    bool   `json:"git"`
}

type Record struct {
	Link          wire.Link         `json:"link"`
	Location      string            `json:"location"`
	Source        Source            `json:"source"`
	Revision      string            `json:"revision"`
	ManagerSource string            `json:"manager_source,omitempty"`
	Providers     map[string]string `json:"providers,omitempty"`
	// An external tool is bound to the specific path seen at approval.
	// A selected tool follows dk's own verified global runtime selection.
	Runtimes map[string]string `json:"runtimes,omitempty"`
}

func ID(manager, key string) string { return "resource:" + manager + ":" + key }
func (r Record) ID() string         { return ID(r.Link.Definition.Manager, r.Link.Definition.Key) }

type Transition struct {
	ID            string  `json:"id"`
	Plan          string  `json:"plan"`
	ManagerDigest string  `json:"manager_digest"`
	Next          *Record `json:"next,omitempty"`
	Prepared      string  `json:"prepared,omitempty"`
}
type State struct {
	Schema  int                   `json:"schema"`
	Sources map[string]Source     `json:"sources"`
	Active  map[string]Record     `json:"active"`
	Pending map[string]Transition `json:"pending"`
}

func Empty() State {
	return State{Schema: 1, Sources: map[string]Source{}, Active: map[string]Record{}, Pending: map[string]Transition{}}
}

// Consumer describes only the edges declared by the item. An installed
// connection additionally holds its manager by protocol and publisher.
func (r Record) Consumer(protectManager bool) dependencies.Release {
	d := r.Link.Definition
	v := dependencies.Release{Version: d.Version, Manifest: d.Content, Enabled: d.Enabled, Providers: map[string]string{}}
	if l := d.Launch; l != nil && l.Plugin != "" && ManagerVerb(l.Args) {
		v.OrdinaryProvider = l.Plugin
	}
	for _, p := range d.Plugins {
		v.Requirements = append(v.Requirements, pluginspec.Requirement(p))
		if h := r.Providers[p.ID]; h != "" {
			v.Providers[p.ID] = h
		}
	}
	if protectManager {
		v.Requirements = append(v.Requirements, pluginspec.Requirement{ID: d.Manager, From: "manager"})
		v.Providers[d.Manager] = r.ManagerSource
	}
	return v
}
func (s State) Protected() map[string]Record {
	out := make(map[string]Record, len(s.Active)+len(s.Pending))
	for k, r := range s.Active {
		out[k] = r
	}
	for k, p := range s.Pending {
		if p.Next != nil {
			out[k+":pending"] = *p.Next
		}
	}
	return out
}
func (r Record) Tools() []features.Requirement {
	var result []features.Requirement
	for _, t := range r.Link.Definition.Tools {
		result = append(result, features.Requirement(t))
	}
	return result
}

// ValidLaunch checks the representation. Validate also requires the
// corresponding tool or plugin to be declared and selected.
func ValidLaunch(l *wire.Launch) bool {
	if l == nil {
		return true
	}
	if (l.Tool == "") == (l.Plugin == "") || l.Args == nil || len(l.Args) > 64 ||
		l.Tool != "" && (!pluginspec.ValidID(l.Tool) || l.Tool == "dk") || l.Plugin != "" && !pluginspec.ValidCommand(l.Plugin) {
		return false
	}
	for _, a := range l.Args {
		if len(a) > 1024 || strings.IndexFunc(a, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			return false
		}
	}
	return true
}

// Validate the parts that grant authority. The manager alone understands
// payload, but its bytes are covered by the approved digest.
func Validate(d wire.Description, manager string) error {
	m := d.Definition
	if !ValidItem(d.Item) || !pluginspec.ValidID(d.Target) || !Display(d.Detail) ||
		m.Schema != wire.Version || m.Manager != manager || !pluginspec.ValidCommand(manager) || !KeyPattern.MatchString(m.Key) ||
		m.State != "enabled" || !pluginspec.ValidVersion(m.Version) || !ValidDigest(m.Content) || m.Enabled == nil || m.Plugins == nil ||
		len(m.Payload) > 64<<10 || !slices.IsSorted(m.Enabled) {
		return ErrContract
	}
	var payload map[string]json.RawMessage
	if json.Unmarshal(m.Payload, &payload) != nil || len(payload) == 0 {
		return ErrContract
	}
	rec := Record{Link: wire.Link{Description: d}}
	v := rec.Consumer(false)
	check := features.Manifest{ID: manager, RequiresPlugins: make([]pluginspec.Requirement, 0, len(v.Requirements)), Requires: rec.Tools()}
	check.RequiresPlugins = append(check.RequiresPlugins, v.Requirements...)
	if check.ValidateRequirements(2, false) != nil || !v.ValidSelection() {
		return ErrContract
	}
	allow := false
	for _, t := range m.Tools {
		if t.Phase != "run" {
			return ErrContract
		}
		if m.Launch != nil && t.Tool == m.Launch.Tool {
			allow = true
		}
	}
	if l := m.Launch; l != nil {
		for _, p := range v.Selected() {
			if p.ID == l.Plugin {
				allow = true
			}
		}
		if !allow || !ValidLaunch(l) {
			return ErrContract
		}
	}
	return nil
}
func (r Record) Valid() bool {
	d := r.Link.Definition
	if Validate(r.Link.Description, d.Manager) != nil || !ValidDigest(r.Location) || !ValidDigest(r.Link.Stamp) ||
		!ValidRevision(r.Revision) || r.ManagerSource != "" && !ValidDigest(r.ManagerSource) {
		return false
	}
	if d.Launch == nil {
		if r.Link.Reference != "" || r.Link.Executable != "" {
			return false
		}
	} else if !ValidDigest(r.Link.Reference) || !strings.HasPrefix(r.Link.Executable, "/") {
		return false
	}
	if len(d.Tools) != len(r.Runtimes) {
		return false
	}
	for _, req := range d.Tools {
		path := r.Runtimes[req.Tool]
		if path != "selected" && (!filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\x00\r\n:")) {
			return false
		}
	}
	selected := r.Consumer(false).Selected()
	if len(selected) != len(r.Providers) {
		return false
	}
	for _, dep := range selected {
		if !ValidDigest(r.Providers[dep.ID]) {
			return false
		}
	}
	return true
}
