// Package dependencies plans changes to a single machine. All inputs are
// verified values supplied by the caller. Planning never reads a catalog,
// executes a plugin, or mutates the supplied snapshot.
package dependencies

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/dokix2/dk/internal/pluginspec"
)

const (
	InUse             = "dependency_in_use"
	Missing           = "dependency_unavailable"
	Unknown           = "dependency_state_unknown"
	SourceConflict    = "plugin_source_conflict"
	SourceRequired    = "source_required"
	VersionConflict   = "dependency_version_conflict"
	Downgrade         = "downgrade_required"
	Cycle             = "dependency_cycle"
	Transition        = "transition_required"
	OptionalSelection = "optional_selection_required"
	ReleaseConflict   = "plugin_release_conflict"
	PolicyConflict    = "dependency_policy_conflict"
)

// Source is the digest of a canonical marketplace location. An alias is
// display-only. Providers records the approved source for every enabled edge.
type Release struct {
	Version         string
	Source          string
	Manifest        string
	ManagerProtocol int
	// An active command using a reserved verb must remain an ordinary command.
	OrdinaryProvider string
	Requirements     []pluginspec.Requirement
	Enabled          []string
	Providers        map[string]string
}

type Snapshot map[string]Release

func keys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func (v Release) Selected() []pluginspec.Requirement {
	if len(v.Requirements) == 0 {
		return nil
	}
	if len(v.Requirements) == 1 && !v.Requirements[0].Optional {
		return v.Requirements
	}
	out := make([]pluginspec.Requirement, 0, len(v.Requirements))
	for _, dep := range v.Requirements {
		if !dep.Optional || slices.Contains(v.Enabled, dep.ID) {
			out = append(out, dep)
		}
	}
	slices.SortFunc(out, func(a, b pluginspec.Requirement) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return out
}

func (v Release) ValidSelection() bool {
	allowed := map[string]bool{}
	for _, dep := range v.Requirements {
		if dep.Optional {
			allowed[dep.ID] = true
		}
	}
	for _, id := range v.Enabled {
		if !allowed[id] {
			return false
		}
		delete(allowed, id)
	}
	return true
}

// The same release may be configured with different approved optional edges.
func (v Release) Same(other Release) bool {
	return v.Version == other.Version && v.Source == other.Source && v.Manifest == other.Manifest && v.ManagerProtocol == other.ManagerProtocol && v.OrdinaryProvider == other.OrdinaryProvider &&
		slices.Equal(v.Requirements, other.Requirements) && slices.Equal(v.Enabled, other.Enabled) && maps.Equal(v.Providers, other.Providers)
}

type edge struct {
	ordinaryOnly bool
	user         string
	req          pluginspec.Requirement
	source       string
}

func (v Release) edge(user string, dep pluginspec.Requirement) edge {
	source := v.Providers[dep.ID]
	if dep.From == "self" {
		source = v.Source
	}
	return edge{user: user, req: dep, source: source, ordinaryOnly: v.OrdinaryProvider == dep.ID}
}

func (e edge) reason(target Release) string {
	// A managed connection pins its manager's publisher and protocol,
	// independently of the manager's own release version.
	if e.ordinaryOnly && target.ManagerProtocol != 0 {
		return PolicyConflict
	}
	// A local reservation pins this exact release, including directly
	// installed plugins whose marketplace identity is empty.
	if e.req.From == "schedule" {
		switch {
		case target.Version == "":
			return Missing
		case target.Source != e.source:
			return SourceConflict
		case target.Version != e.req.Exact:
			return VersionConflict
		default:
			return ""
		}
	}
	if e.req.From == "manager" {
		switch {
		case target.Version == "":
			return Missing
		case target.Source != e.source:
			return SourceConflict
		case target.ManagerProtocol != 1:
			return PolicyConflict
		default:
			return ""
		}
	}
	switch {
	case target.Version == "":
		return Missing
	case target.Source == "" || e.source != "" && e.source != target.Source:
		return SourceConflict
	case !e.req.Matches(target.Version):
		return VersionConflict
	default:
		return ""
	}
}

type reverse map[string][]edge

func users(s Snapshot) reverse {
	rev := reverse{}
	for _, id := range keys(s) {
		v := s[id]
		for _, dep := range v.Selected() {
			rev[dep.ID] = append(rev[dep.ID], v.edge(id, dep))
		}
	}
	return rev
}

type Issue struct {
	Reason string   `json:"reason"`
	Path   []string `json:"path,omitempty"`
}

// Impact describes the last edge into the requested provider. Each user
// has a single representative shortest path, including in a diamond.
type Impact struct {
	Path     []string `json:"path"`
	From     string   `json:"from"`
	Exact    string   `json:"exact,omitempty"`
	Min      string   `json:"min,omitempty"`
	Before   string   `json:"before,omitempty"`
	Optional bool     `json:"optional,omitempty"`
	Current  string   `json:"current,omitempty"`
	Proposed string   `json:"proposed,omitempty"`
	Reason   string   `json:"reason,omitempty"`
}

type Usage struct {
	Impact  []Impact `json:"impact,omitempty"`
	Total   int      `json:"impact_count,omitempty"`
	Omitted int      `json:"impact_omitted,omitempty"`
}

func prefixed(ids []string) []string {
	ret := make([]string, len(ids))
	for i, id := range ids {
		if id == "..." || strings.HasPrefix(id, "resource:") || strings.HasPrefix(id, "schedule:") {
			ret[i] = id
			continue
		}
		ret[i] = "plugin:" + id
	}
	return ret
}

// Show only bounded paths. The planner checks every edge regardless of the
// display limit. A caller can reuse the reverse index across several queries.
type Index struct{ rev reverse }

func NewIndex(s Snapshot) Index { return Index{users(s)} }

func (idx Index) Why(id string, current, proposed Release, removing bool) Usage {
	return idx.WhyWithin(id, current, proposed, removing, 256<<10)
}

// WhyWithin shares a response budget across the rows of a large plan.
// Prioritize direct blockers before compatible users, then indirect paths.
func (idx Index) WhyWithin(id string, current, proposed Release, removing bool, budget int) Usage {
	var out Usage
	if len(idx.rev[id]) == 0 {
		return out
	}
	next := map[string]string{id: ""}
	last := map[string]edge{}
	queue := []string{id}
	for len(queue) > 0 {
		provider := queue[0]
		queue = queue[1:]
		refs := idx.rev[provider]
		if provider == id && !removing && len(refs) > 1 {
			refs = slices.Clone(refs)
			slices.SortStableFunc(refs, func(a, b edge) int {
				switch ar, br := a.reason(proposed) != "", b.reason(proposed) != ""; {
				case ar && !br:
					return -1
				case br && !ar:
					return 1
				default:
					return 0
				}
			})
		}
		for _, e := range refs {
			if _, seen := next[e.user]; seen {
				continue
			}
			next[e.user] = provider
			queue = append(queue, e.user)
			out.Total++
			if budget <= 0 || len(out.Impact) >= 64 {
				continue
			}
			last[e.user] = e
			if provider != id {
				last[e.user] = last[provider]
			}
			path := []string{}
			for i := e.user; i != ""; i = next[i] {
				if len(path) == 32 {
					path = append(path, "...", id)
					break
				}
				path = append(path, i)
			}
			edge := last[e.user]
			r := edge.req
			reason := edge.reason(proposed)
			if removing {
				reason = InUse
			}
			item := Impact{Path: prefixed(path), From: r.From, Exact: r.Exact, Min: r.Min, Before: r.Before, Optional: r.Optional, Current: current.Version, Proposed: proposed.Version, Reason: reason}
			data, _ := json.Marshal(item)
			budget -= len(data) + 1
			if budget >= 0 {
				out.Impact = append(out.Impact, item)
			}
		}
	}
	out.Omitted = out.Total - len(out.Impact)
	return out
}

// Check validates only the reachable subgraph, with no candidate lookup.
func Check(s Snapshot, id string) Issue {
	_, problem := walk(s, []string{id})
	return problem
}

// CheckChange protects both sides of a replacement. A rollback must work
// using only the recorded previous release and currently installed providers.
func CheckChange(s Snapshot, id string, next *Release) Issue {
	if problem := users(s).incoming(id, next); problem.Reason != "" || next == nil {
		return problem
	}
	after := maps.Clone(s)
	after[id] = *next
	return Check(after, id)
}

func (rev reverse) incoming(id string, next *Release) Issue {
	for _, e := range rev[id] {
		reason := InUse
		if next != nil {
			reason = e.reason(*next)
		}
		if reason != "" {
			return Issue{reason, prefixed([]string{e.user, id})}
		}
	}
	return Issue{}
}

// walk produces provider-first ordering. Cycles include the repeated node.
func walk(s Snapshot, ids []string) ([]string, Issue) {
	stack := []string{}
	order := []string{}
	seen := map[string]bool{}
	visiting := map[string]int{}
	var visit func(string) Issue
	visit = func(id string) Issue {
		if pos, found := visiting[id]; found {
			path := append(slices.Clone(stack[pos:]), id)
			return Issue{Cycle, prefixed(path)}
		}
		if seen[id] {
			return Issue{}
		}
		if s[id].Version == "" {
			return Issue{Missing, prefixed(append(stack, id))}
		}
		visiting[id] = len(stack)
		stack = append(stack, id)
		for _, dep := range s[id].Selected() {
			if reason := s[id].edge(id, dep).reason(s[dep.ID]); reason != "" {
				return Issue{reason, prefixed(append(stack, dep.ID))}
			}
			if problem := visit(dep.ID); problem.Reason != "" {
				return problem
			}
		}
		delete(visiting, id)
		stack = stack[:len(stack)-1]
		seen[id] = true
		order = append(order, id)
		return Issue{}
	}
	for _, id := range ids {
		if problem := visit(id); problem.Reason != "" {
			return nil, problem
		}
	}
	return order, Issue{}
}
