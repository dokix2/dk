// Package pluginspec defines identifiers and release constraints shared by
// publishers, the registry and the dependency planner. It performs no I/O.
package pluginspec

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/dokix2/dk/protocol/commandv1"
	"golang.org/x/mod/semver"
)

// ValidID checks a portable command name. Core also reserves its built-ins.
func ValidID(s string) bool { return commandv1.ValidID(s) }

// ValidCommand also excludes the names handled directly by the CLI.
func ValidCommand(s string) bool { return commandv1.ValidName(s) }

// ValidVersion accepts exact SemVer pins with an optional leading v.
func ValidVersion(s string) bool {
	base, _, _ := strings.Cut(s, "+")
	base, _, _ = strings.Cut(base, "-")
	return len(s) <= 100 && strings.Count(base, ".") == 2 && semver.IsValid(normalize(s))
}
func normalize(version string) string { return "v" + strings.TrimPrefix(version, "v") }

// CompareVersions compares two validated releases by SemVer precedence.
// A build suffix or optional v never constitutes a new release.
func CompareVersions(a, b string) int { return semver.Compare(normalize(a), normalize(b)) }

// Requirement constrains another dk command. A setup/run tool requirement
// has different version semantics and cannot be used here.
type Requirement struct {
	ID       string `json:"id"`
	From     string `json:"from"`
	Exact    string `json:"exact,omitempty"`
	Min      string `json:"min,omitempty"`
	Before   string `json:"before,omitempty"`
	Optional bool   `json:"optional,omitempty"`
}

// Reject explicit empty constraint keys. Without this check the JSON
// decoder would turn an invalid mixture of range and exact into a valid one.
func (r *Requirement) UnmarshalJSON(data []byte) error {
	type rawRequirement Requirement
	var raw rawRequirement
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&raw); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for key, value := range map[string]string{"exact": raw.Exact, "min": raw.Min, "before": raw.Before} {
		if _, present := fields[key]; present && value == "" {
			return errors.New("empty plugin constraint")
		}
	}
	*r = Requirement(raw)
	return nil
}

func stable(v string) bool {
	return ValidVersion(v) && !strings.ContainsAny(v, "-+")
}

// Validate validates a complete declaration including disabled edges.
// Directly connected manifests have no marketplace of their own.
func Validate(id string, requirements []Requirement, hasMarket bool) error {
	if len(requirements) > 32 {
		return errors.New("at most 32 plugin requirements are allowed")
	}
	seen := make(map[string]bool, len(requirements))
	for _, r := range requirements {
		if !ValidCommand(r.ID) || r.ID == id || seen[r.ID] {
			return errors.New("invalid, duplicate or self-referencing plugin requirement")
		}
		seen[r.ID] = true
		if r.From != "marketplace" && (r.From != "self" || !hasMarket) {
			return errors.New("expected a marketplace source for plugin requirement")
		}
		if r.Exact != "" {
			if !ValidVersion(r.Exact) || r.Min != "" || r.Before != "" {
				return errors.New("use an exact plugin version or a range, not both")
			}
		} else if !stable(r.Min) || !stable(r.Before) || CompareVersions(r.Min, r.Before) >= 0 {
			return errors.New("expected a stable inclusive minimum and a higher exclusive upper bound")
		}
	}
	return nil
}

func (r Requirement) Matches(version string) bool {
	if !ValidVersion(version) {
		return false
	}
	if r.Exact != "" {
		return CompareVersions(version, r.Exact) == 0
	}
	return semver.Prerelease(normalize(version)) == "" && CompareVersions(version, r.Min) >= 0 && CompareVersions(version, r.Before) < 0
}

func (r Requirement) Constraint() string {
	if r.Exact != "" {
		return "=" + r.Exact
	}
	return "[" + r.Min + ", " + r.Before + ")"
}
