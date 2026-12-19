package environment

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/resources"
	wire "github.com/dokix2/dk/protocol/resourcev1"
)

// The coordinates of a choice are independent of the manager's opaque key.
// The binding must be one-to-one in both directions, even across upgrades.
type coordinate struct{ item, target string }
type selectionRecord struct {
	id      string
	before  *resources.Record
	pending *resources.Transition
}

func (s selectionRecord) current() *resources.Record {
	if s.before != nil {
		return s.before
	}
	if s.pending != nil {
		return s.pending.Next
	}
	return nil
}

type resourceStep struct {
	ID             string
	Index          int
	Previous, Next *resources.Record
	Recovery       string
}

func (t *resourceTransaction) selected() (map[coordinate]selectionRecord, error) {
	q := t.request
	found := map[coordinate]selectionRecord{}
	ids := map[string]bool{}
	for id := range t.state.Active {
		ids[id] = true
	}
	for id := range t.state.Pending {
		ids[id] = true
	}
	for _, id := range sortedKeys(ids) {
		var s selectionRecord
		s.id = id
		if p, ok := t.state.Pending[id]; ok {
			s.pending = &p
		}
		if r, ok := t.state.Active[id]; ok {
			s.before = &r
		}
		l := s.current().Link
		if l.Definition.Manager != q.Manager || q.Item != "" && l.Item != q.Item || len(q.Targets) > 0 && !slices.Contains(q.Targets, l.Target) {
			continue
		}
		key := coordinate{l.Item, l.Target}
		if _, dup := found[key]; dup {
			return nil, resources.ErrState
		}
		found[key] = s
	}
	if q.Action == "install" || q.Action == "remove" {
		for _, target := range q.Targets {
			k := coordinate{q.Item, target}
			if _, ok := found[k]; !ok {
				found[k] = selectionRecord{}
			}
		}
	}
	if len(found) > wire.MaxItems {
		return nil, resources.ErrInvalid
	}
	return found, nil
}

func orderedCoordinates(m map[coordinate]selectionRecord) []coordinate {
	return slices.SortedFunc(maps.Keys(m), func(a, b coordinate) int {
		if c := strings.Compare(a.item, b.item); c != 0 {
			return c
		}
		return strings.Compare(a.target, b.target)
	})
}

func (t *resourceTransaction) plan(ctx context.Context) error {
	q := t.request
	found, err := t.selected()
	if err != nil {
		return err
	}
	var source resources.Source
	var alias string
	if q.Action == "install" {
		source, alias, err = t.resolve()
		if err != nil {
			return err
		}
	}
	// An alias is a display hint, never the identity of an installed item.
	// Multiple aliases for one source are resolved in lexical order.
	labels := map[resources.Source]string{}
	if q.Action == "status" {
		for _, key := range sortedKeys(t.state.Sources) {
			if name, ok := strings.CutPrefix(key, q.Manager+"/"); ok {
				s := t.state.Sources[key]
				if labels[s] == "" {
					labels[s] = name
				}
			}
		}
	}
	for _, k := range orderedCoordinates(found) {
		if err = ctx.Err(); err != nil {
			return err
		}
		s := found[k]
		row := ResourceRow{Item: k.item, Target: k.target, Alias: alias, Action: "noop", State: "ready"}
		old := s.current()
		if old != nil {
			row.describe(*old)
			if q.Action == "status" {
				row.Alias = labels[old.Source]
			}
			if s.before != nil {
				row.Version = old.Link.Definition.Version
			}
		}
		index := len(t.result.Items)
		t.result.Items = append(t.result.Items, row)
		dest := &t.result.Items[index]
		if old != nil && old.ManagerSource != t.release.Owner {
			dest.hold("manager_source_changed")
			continue
		}
		if t.fleetRequest && old != nil && resourceLocal(old.Source) {
			dest.hold("local_source")
			continue
		}
		if s.pending != nil {
			if t.recover(ctx, index, &s) {
				continue
			}
			old = s.current()
		}
		switch q.Action {
		case "remove", "status":
			if s.before == nil {
				if s.pending != nil {
					dest.Action, dest.State = "cancel", "pending"
					t.actions = append(t.actions, resourceStep{ID: s.id, Index: index, Recovery: "cancel"})
				}
				continue
			}
			t.inspect(ctx, index, s, nil, "")
		default:
			from := source
			if q.Action == "sync" {
				from = old.Source
			}
			if old != nil && from != old.Source {
				dest.hold("source_conflict")
				continue
			}
			v, e := t.snapshot(ctx, from)
			if e != nil {
				dest.hold(resourceReason(e))
				continue
			}
			next, e := t.describe(ctx, v, k, old)
			if e != nil {
				dest.hold(resourceReason(e))
				continue
			}
			if old != nil && next.ID() != old.ID() {
				dest.hold("key_changed")
				continue
			}
			dest.describe(*next)
			dest.Desired = next.Link.Definition.Version
			if !t.knownContent(*next) {
				dest.hold("release_changed")
				continue
			}
			if s.before != nil {
				if reason := compareDefinition(s.before.Link, next.Link); reason != "" {
					dest.hold(reason)
					continue
				}
			}
			t.inspect(ctx, index, s, next, v.Root)
		}
	}
	if q.Action == "status" || q.Action == "remove" {
		return ctx.Err()
	}
	// Resolve all providers once across targets. No system bootstrap or
	// unrelated environment installation is allowed as a side effect.
	if err = t.resolveProviders(ctx); err != nil {
		return err
	}
	return t.checkOwnership()
}

func (r *ResourceRow) describe(v resources.Record) {
	d := v.Link.Definition
	r.Detail = v.Link.Detail
	r.Launch = d.Launch
	r.Source = digestJSON(v.Source)
	r.Content = d.Content
	r.Revision = v.Revision
	r.Enabled = slices.Clone(d.Enabled)
	r.Requires = nil
	for _, dep := range v.Consumer(false).Selected() {
		r.Requires = append(r.Requires, "plugin:"+dep.ID+" "+dep.Constraint())
	}
	for _, tool := range d.Tools {
		r.Requires = append(r.Requires, strings.TrimSpace("tool:"+tool.Tool+" "+tool.Version))
	}
	slices.Sort(r.Requires)
}

// Compare a new target with existing connections, including interrupted
// writes. Two targets cannot disagree on the bytes of one published version.
func (t *resourceTransaction) knownContent(next resources.Record) bool {
	same := func(r resources.Record) bool {
		a, b := r.Link.Definition, next.Link.Definition
		return r.Source != next.Source || a.Manager != b.Manager || r.Link.Item != next.Link.Item || features.CompareVersions(a.Version, b.Version) != 0 ||
			(a.Content == b.Content && slices.Equal(a.Plugins, b.Plugins) && slices.Equal(a.Tools, b.Tools))
	}
	for _, r := range t.state.Active {
		if !same(r) {
			return false
		}
	}
	for _, p := range t.state.Pending {
		if p.Next != nil && !same(*p.Next) {
			return false
		}
	}
	for _, a := range t.actions {
		if a.Next != nil && !same(*a.Next) {
			return false
		}
	}
	return true
}

// An item version identifies both its bytes and the authority it requests.
// An optional edge can change only by explicit selection, independently.
func compareDefinition(a, b wire.Link) string {
	x, y := a.Definition, b.Definition
	cmp := features.CompareVersions(y.Version, x.Version)
	if cmp < 0 {
		return "version_regression"
	}
	if cmp > 0 {
		return ""
	}
	x.Enabled = nil
	y.Enabled = nil
	if digestJSON(x) != digestJSON(y) {
		return "release_changed"
	}
	return ""
}

func (t *resourceTransaction) describe(ctx context.Context, v *resourceSnapshot, k coordinate, old *resources.Record) (*resources.Record, error) {
	enabled := t.request.Enabled
	if enabled == nil && old != nil {
		enabled = old.Link.Definition.Enabled
	}
	if enabled == nil {
		enabled = []string{}
	}
	choice := wire.Choice{Item: k.item, Target: k.target, Enabled: enabled}
	out, err := t.manager.Call(ctx, wire.Request{Op: "describe", Root: v.Root, Choices: []wire.Choice{choice}})
	if err != nil {
		return nil, err
	}
	if len(out.Descriptions) != 1 {
		return nil, resources.ErrContract
	}
	d := out.Descriptions[0]
	if d.Item != k.item || d.Target != k.target || !slices.Equal(d.Definition.Enabled, enabled) || resources.Validate(d, t.request.Manager) != nil {
		return nil, resources.ErrContract
	}
	r := &resources.Record{Link: wire.Link{Description: d}, Source: v.Source, Revision: v.Revision, ManagerSource: t.release.Owner}
	if old != nil {
		r.Providers = maps.Clone(old.Providers)
	}
	if err := bindLaunch(r); err != nil {
		return nil, err
	}
	return r, nil
}

func linkOf(r *resources.Record) *wire.Link {
	if r == nil {
		return nil
	}
	return &r.Link
}
func stampOf(r *resources.Record) string {
	if r == nil {
		return ""
	}
	return r.Link.Stamp
}
func (t *resourceTransaction) observe(ctx context.Context, before, next *resources.Record, root, change string) (wire.Observation, error) {
	out, err := t.manager.Call(ctx, wire.Request{Op: "inspect", Previous: linkOf(before), Desired: linkOf(next), Root: root, Change: change})
	if err != nil {
		return wire.Observation{}, err
	}
	if out.Observation == nil {
		return wire.Observation{}, resources.ErrContract
	}
	o := *out.Observation
	if !resources.ValidDigest(o.Location) || next != nil && !resources.ValidDigest(o.Expected) || next == nil && o.Expected != "" {
		return o, resources.ErrContract
	}
	if before != nil && before.Location != o.Location || next != nil && next.Location != "" && next.Location != o.Location {
		return o, managerError("location_changed")
	}
	if next != nil && next.Link.Stamp != "" && next.Link.Stamp != o.Expected {
		return o, managerError("definition_changed")
	}
	return o, nil
}

func (t *resourceTransaction) inspect(ctx context.Context, idx int, s selectionRecord, next *resources.Record, root string) {
	row := &t.result.Items[idx]
	old := s.before
	o, err := t.observe(ctx, old, next, root, "")
	if err != nil {
		row.hold(resourceReason(err))
		return
	}
	row.Ready = o.Readiness
	if o.Actual != stampOf(old) {
		switch {
		case old == nil:
			row.hold("unmanaged")
		case o.Actual == "" && t.request.Action == "remove" && s.pending == nil:
			// Explicitly release an absent slot. No manager write or automatic
			// re-adoption is possible on this path.
			row.Action, row.State, row.Reason = "forget", "pending", "already_absent"
			t.actions = append(t.actions, resourceStep{ID: s.id, Index: idx, Previous: old, Recovery: "forget"})
		case o.Actual == "":
			row.hold("connection_missing")
		default:
			row.hold("local_edits")
		}
		return
	}
	if t.request.Action == "status" {
		row.Action = "inspect"
		if err := verifyResource(ctx, t.host.Paths, *old); err != nil {
			row.hold("dependency_unavailable")
		}
		return
	}
	step := resourceStep{ID: s.id, Index: idx, Previous: old, Next: next}
	if next == nil {
		row.Action, row.State = "detach", "pending"
	} else {
		next.Link.Stamp = o.Expected
		next.Location = o.Location
		step.ID = next.ID()
		if old == nil {
			row.Action, row.State = "connect", "pending"
		} else if digestJSON(old.Link) != digestJSON(next.Link) {
			row.Action, row.State = "update", "pending"
		}
	}
	if s.pending != nil {
		step.Recovery = "retry"
		row.State = "pending"
		if row.Action == "noop" {
			row.Action = "retry"
		}
	}
	t.actions = append(t.actions, step)
}

// If the writer was interrupted, inspect both receipts before deciding.
// Unknown state protects both releases. Never retry an already visible write.
func (t *resourceTransaction) recover(ctx context.Context, index int, s *selectionRecord) bool {
	p := s.pending
	row := &t.result.Items[index]
	observed, err := t.observe(ctx, s.before, p.Next, "", p.ID)
	if err != nil {
		row.hold("recovery_required")
		return true
	}
	row.Ready = observed.Readiness
	if t.request.Action == "status" {
		row.hold("recovery_required")
		return true
	}
	if observed.Actual == stampOf(p.Next) {
		// Settle the journal independently of the new request. A confirmed
		// install followed by remove must actually remove the connection.
		t.actions = append(t.actions, resourceStep{ID: s.id, Index: index, Previous: s.before, Next: p.Next, Recovery: "confirm"})
		s.before, s.pending = p.Next, nil
		row.Recovery = "confirm"
		if p.Next == nil {
			if t.request.Action != "install" {
				row.Action, row.State = "confirm", "pending"
				return true
			}
			row.Version = ""
		} else {
			row.describe(*p.Next)
			row.Version = p.Next.Link.Definition.Version
		}
		return false
	}
	if observed.Actual != stampOf(s.before) {
		row.hold("recovery_required")
		return true
	}
	// A previous detach that never reached the writer is still a request
	// to remove. A plain sync must not silently re-enable the selection.
	if p.Next == nil && t.request.Action == "sync" {
		t.inspect(ctx, index, *s, nil, "")
		return true
	}
	return false
}

func (t *resourceTransaction) checkOwnership() error {
	slots := map[string]string{}
	ids := map[string]coordinate{}
	for _, r := range t.state.Protected() {
		slots[r.Location] = r.ID()
		ids[r.ID()] = coordinate{r.Link.Item, r.Link.Target}
	}
	for _, a := range t.actions {
		if a.Next == nil || a.Recovery == "confirm" {
			continue
		}
		row := &t.result.Items[a.Index]
		if row.State == "blocked" {
			continue
		}
		n := a.Next
		c := coordinate{n.Link.Item, n.Link.Target}
		prev, exists := ids[a.ID]
		if owner := slots[n.Location]; owner != "" && owner != a.ID || exists && prev != c {
			row.hold("ownership_conflict")
			continue
		}
		if !n.Valid() {
			return resources.ErrContract
		}
		if a.Previous != nil && row.State == "ready" &&
			(!maps.Equal(n.Runtimes, a.Previous.Runtimes) || !maps.Equal(n.Providers, a.Previous.Providers)) {
			row.Action, row.State = "relink", "pending"
		}
		if row.Recovery == "confirm" && row.State == "ready" {
			row.Action, row.State = "confirm", "pending"
		}
		slots[n.Location] = a.ID
		ids[a.ID] = c
	}
	return nil
}
