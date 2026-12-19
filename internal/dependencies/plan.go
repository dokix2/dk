package dependencies

import (
	"maps"
	"slices"

	"github.com/dokix2/dk/internal/pluginspec"
)

// Intent contains only explicitly requested releases. Unspecified optional
// selections survive upgrades. An explicitly empty selection disables them.
type Intent struct {
	// Consumers are external users of commands, never executable releases.
	// Their desired requirements participate in selection, while the active
	// ones still protect every intermediate step of a provider upgrade.
	Consumers Snapshot
	Targets   Snapshot
	Optional  map[string][]string
	Sources   map[string]string
}

type Candidates struct {
	Pins     Snapshot
	Markets  map[string]map[string]Release // plugin ID -> canonical source -> release
	ReadOnly map[string]bool
}

type Result struct {
	Releases Snapshot // targets and their transitive prerequisites only
	Issues   map[string]Issue
	Order    []string
}

func overlay(s, changes Snapshot) Snapshot {
	merged := make(Snapshot, len(s)+len(changes))
	maps.Copy(merged, s)
	maps.Copy(merged, changes)
	return merged
}

func configured(id string, candidate, previous Release, want Intent) Release {
	enabled := previous.Enabled
	if requested, ok := want.Optional[id]; ok {
		enabled = requested
	}
	candidate.Enabled = slices.Sorted(slices.Values(enabled))
	candidate.Providers = nil
	// A previously bound edge cannot silently change publisher when a
	// release or marketplace disappears. Disabling an edge releases its pin.
	for _, r := range candidate.Selected() {
		if source := previous.Providers[r.ID]; source != "" {
			if candidate.Providers == nil {
				candidate.Providers = map[string]string{}
			}
			candidate.Providers[r.ID] = source
		}
	}
	return candidate
}

// Plan expands only the selected closure but considers incoming requirements
// from ALL active users. Rebuild each round from the original snapshot so
// edges belonging exclusively to a superseded candidate cannot leak through.
func Plan(current Snapshot, want Intent, available Candidates) Result {
	roots := make(Snapshot, len(want.Targets))
	for id, v := range want.Targets {
		roots[id] = configured(id, v, current[id], want)
	}
	starts := maps.Clone(roots)
	for _, user := range want.Consumers {
		for _, dep := range user.Selected() {
			starts[dep.ID] = roots[dep.ID]
		}
	}
	desired := overlay(current, want.Consumers)
	chosen := roots
	// At most one installed and one advertised candidate per source. A
	// repeated oscillation is not a reason to search historic releases.
	limit := len(current) + len(available.Pins) + len(available.Markets) + len(starts) + 2
	for round := 0; round < 2*limit; round++ {
		live := overlay(desired, chosen)
		rev := users(live)
		next := make(Snapshot, len(chosen))
		issues := map[string]Issue{}
		reachable := map[string]bool{}
		queue := keys(starts)
		// Discover a chain of new providers in one pass. Changes to the
		// constraints of an already visited command are resolved by the
		// next pass, which also discards any superseded outgoing edges.
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if reachable[id] {
				continue
			}
			reachable[id] = true
			v, reason := selectRelease(id, current[id], roots[id], rev[id], available, want)
			if reason != "" {
				issues[id] = Issue{Reason: reason}
			}
			if v.Version == "" {
				continue
			}
			next[id] = v
			for _, req := range v.Selected() {
				if _, existed := live[id]; !existed {
					rev[req.ID] = append(rev[req.ID], v.edge(id, req))
				}
				if !reachable[req.ID] {
					queue = append(queue, req.ID)
				}
			}
		}
		if !maps.EqualFunc(chosen, next, Release.Same) {
			chosen = next
			continue
		}
		result := Result{Releases: next, Issues: issues}
		if len(issues) != 0 {
			return result
		}
		for id := range want.Sources {
			if !reachable[id] || len(rev[id]) == 0 {
				issues[id] = Issue{Reason: SourceConflict}
			}
		}
		for id, v := range next {
			for _, dep := range v.Selected() {
				if v.Providers == nil {
					v.Providers = map[string]string{}
				}
				v.Providers[dep.ID] = next[dep.ID].Source
			}
			next[id] = v
		}
		order, problem := walk(next, keys(starts))
		if problem.Reason != "" {
			for id := range starts {
				issues[id] = problem
			}
			return result
		}
		result.Order = transitionOrder(current, next, order)
		if len(result.Order) != len(order) {
			for id := range starts {
				issues[id] = Issue{Reason: Transition}
			}
		}
		return result
	}
	res := Result{Releases: chosen, Issues: map[string]Issue{}}
	for id := range starts {
		res.Issues[id] = Issue{Reason: Transition}
	}
	return res
}

func selectRelease(id string, active, target Release, refs []edge, pool Candidates, intent Intent) (Release, string) {
	pin := pool.Pins[id]
	source := active.Source
	bind := func(owner string) bool {
		if owner == "" {
			return true
		}
		if source != "" && source != owner {
			return false
		}
		source = owner
		return true
	}
	if !bind(pin.Source) || !bind(target.Source) || !bind(intent.Sources[id]) {
		return target, SourceConflict
	}
	for _, ref := range refs {
		if !bind(ref.source) {
			return target, SourceConflict
		}
	}
	if active.Version != "" && active.Source != source {
		return active, SourceConflict
	}
	matches := func(v Release) bool {
		for _, ref := range refs {
			if ref.reason(v) != "" {
				return false
			}
		}
		return true
	}
	candidate := target
	switch {
	case target.Version != "":
		if target.Source != "" && pool.ReadOnly[id] {
			return target, PolicyConflict
		}
		if pin.Version != "" && (pin.Version != target.Version || pin.Manifest != target.Manifest) {
			return target, VersionConflict
		}
	case pool.ReadOnly[id]:
		if active.Version == "" || !matches(active) {
			return active, PolicyConflict
		}
		candidate = active
	case pin.Version != "":
		candidate = pin
	case active.Version != "" && matches(active):
		candidate = active
	default:
		options := pool.Markets[id]
		if source == "" {
			if len(options) > 1 {
				return Release{}, SourceRequired
			}
			for key := range options {
				source = key
			}
		}
		candidate = options[source]
		if candidate.Version == "" {
			if len(options) > 0 || active.Version != "" && active.Source == "" {
				return active, SourceConflict
			}
			if active.Version != "" {
				return active, VersionConflict
			}
			return Release{}, Missing
		}
	}
	if candidate.Source != source || len(refs) > 0 && source == "" {
		return candidate, SourceConflict
	}
	// Only a compatible candidate can be a downgrade. A conflicting pin
	// must be reviewed even if its version is older than the current one.
	if !matches(candidate) {
		return candidate, VersionConflict
	}
	if active.Version != "" {
		switch pluginspec.CompareVersions(candidate.Version, active.Version) {
		case -1:
			return candidate, Downgrade
		case 0:
			if candidate.Version != active.Version || candidate.Manifest != active.Manifest ||
				!slices.Equal(active.Requirements, candidate.Requirements) {
				return candidate, ReleaseConflict
			}
		}
	}
	v := configured(id, candidate, active, intent)
	if !v.ValidSelection() {
		return v, OptionalSelection
	}
	return v, ""
}

// Try providers first. If an old consumer prevents that upgrade, it may
// itself move first only if it can use the still-installed provider.
// No sequence of individual activations is allowed to break an active user.
func transitionOrder(current, next Snapshot, preferred []string) []string {
	live := overlay(current, nil)
	rev := users(live)
	settled := make(map[string]bool, len(preferred))
	pending := slices.Clone(preferred)
	ordered := make([]string, 0, len(pending))
	for len(pending) > 0 {
		count := len(ordered)
		later := pending[:0]
		for _, id := range pending {
			v := next[id]
			old := live[id]
			deps := v.Selected()
			final := !slices.ContainsFunc(deps, func(r pluginspec.Requirement) bool { return !settled[r.ID] })
			if !old.Same(v) {
				if rev.incoming(id, &v).Reason != "" {
					later = append(later, id)
					continue
				}
				live[id] = v
				// The final graph was verified by walk. Only an intermediate
				// combination needs another reachability and cycle check.
				if !final && Check(live, id).Reason != "" {
					live[id] = old
					later = append(later, id)
					continue
				}
				for _, dep := range old.Selected() {
					rev[dep.ID] = slices.DeleteFunc(rev[dep.ID], func(e edge) bool { return e.user == id })
				}
				for _, dep := range deps {
					rev[dep.ID] = append(rev[dep.ID], v.edge(id, dep))
				}
			}
			settled[id] = final
			ordered = append(ordered, id)
		}
		if len(ordered) == count {
			break
		}
		pending = later
	}
	return ordered
}
