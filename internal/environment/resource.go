package environment

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/resources"
	wire "github.com/dokix2/dk/protocol/resourcev1"
)

// ResourceRequest is common to the CLI and RPC. Neither interface can supply a
// receipt, an executable path, a provider payload or a manager operation.
type ResourceRequest struct {
	Manager  string         `json:"manager"`
	Action   string         `json:"action"`
	Item     string         `json:"item,omitempty"`
	Targets  []string       `json:"targets,omitempty"`
	Machines []string       `json:"machines,omitempty"`
	Expect   string         `json:"expect_machine,omitempty"`
	From     string         `json:"from,omitempty"`
	Path     string         `json:"path,omitempty"`
	Alias    string         `json:"alias,omitempty"`
	Query    string         `json:"query,omitempty"`
	Enabled  []string       `json:"enabled_optional,omitzero"`
	Sources  []PluginSource `json:"sources,omitempty"`
}
type ResourceRow struct {
	Item     string       `json:"item"`
	Target   string       `json:"target,omitempty"`
	Targets  []string     `json:"targets,omitempty"`
	Version  string       `json:"version,omitempty"`
	Desired  string       `json:"desired,omitempty"`
	Source   string       `json:"source_sha256,omitempty"`
	Alias    string       `json:"alias,omitempty"`
	Revision string       `json:"revision,omitempty"`
	Content  string       `json:"content_sha256,omitempty"`
	Action   string       `json:"action"`
	State    string       `json:"state"`
	Reason   string       `json:"reason,omitempty"`
	Ready    string       `json:"readiness,omitempty"`
	Recovery string       `json:"recovery,omitempty"`
	Detail   string       `json:"detail,omitempty"`
	Launch   *wire.Launch `json:"launch,omitempty"`
	Requires []string     `json:"requires,omitempty"`
	Enabled  []string     `json:"enabled_optional,omitempty"`
}

func (i *ResourceRow) hold(why string) { i.Action = "hold"; i.State = "blocked"; i.Reason = why }

type ResourceReport struct {
	Schema       int              `json:"schema"`
	Manager      string           `json:"manager"`
	Machine      string           `json:"machine,omitempty"`
	Action       string           `json:"action"`
	State        string           `json:"state"`
	Reason       string           `json:"reason,omitempty"`
	PlanID       string           `json:"plan_id,omitempty"`
	CanApply     bool             `json:"can_apply,omitempty"`
	Items        []ResourceRow    `json:"items,omitempty"`
	Dependencies []Item           `json:"dependencies,omitempty"`
	Results      []ResourceReport `json:"results,omitempty"`
}

func (r *ResourceReport) summarize() {
	r.State = "ok"
	if r.Reason != "" {
		r.State = "partial"
	}
	add := func(state string) {
		switch state {
		case "failed", "partial", "unknown", "blocked", "unsupported":
			r.State = "partial"
		case "pending", "changes":
			if r.State == "ok" {
				r.State = "changes"
			}
		}
	}
	for _, it := range r.Items {
		add(it.State)
	}
	for _, it := range r.Dependencies {
		add(it.State)
	}
	for _, it := range r.Results {
		add(it.State)
	}
	r.CanApply = r.State == "changes" && r.PlanID != ""
}
func (r ResourceRequest) IsChange() bool {
	switch r.Action {
	case "install", "sync", "remove", "market_add", "market_remove":
		return true
	}
	return false
}
func (r ResourceRequest) normalize() (ResourceRequest, error) {
	bad := resources.ErrInvalid
	if !ValidFeatureName(r.Manager) || r.Item != "" && !resources.ValidItem(r.Item) || len(r.Targets) > 32 || !distinct(r.Targets, features.ValidID) || len(r.Machines) > 64 || !distinct(r.Machines, idPattern.MatchString) || len(r.From) > 2048 || len(r.Path) > 512 || !resources.Display(r.Query) {
		return r, bad
	}
	if r.Expect != "" && (!idPattern.MatchString(r.Expect) || len(r.Machines) != 0) {
		return r, bad
	}
	if (r.Expect != "" || len(r.Machines) > 0) && (r.Action != "sync" || r.Enabled != nil || len(r.Sources) != 0) {
		return r, bad
	}
	opts := PluginOptions{EnabledOptional: r.Enabled, Sources: r.Sources}
	if opts.Validate() != nil {
		return r, bad
	}
	if r.Action != "install" && r.Action != "sync" && (r.Enabled != nil || len(r.Sources) != 0) {
		return r, bad
	}
	if r.Action != "market_add" && r.Action != "list" && r.Action != "install" && (r.From != "" || r.Path != "") {
		return r, bad
	}
	if r.Action != "list" && r.Query != "" || r.Action != "sync" && len(r.Machines) > 0 {
		return r, bad
	}
	if r.Path != "" && (r.From == "" || !safeRelative(r.Path)) {
		return r, bad
	}
	if r.Action == "market_add" || r.Action == "market_remove" {
		if !features.ValidID(r.Alias) || r.Action == "market_add" && r.From == "" {
			return r, bad
		}
	} else if r.Alias != "" {
		return r, bad
	}
	switch r.Action {
	case "install", "remove":
		if r.Item == "" || len(r.Targets) == 0 || (r.Action == "install" && r.From == "") {
			return r, bad
		}
	case "status", "sync":
		if r.Action == "sync" && r.Enabled != nil && r.Item == "" {
			return r, bad
		}
	case "market_add", "market_remove", "markets", "list":
		if r.Item != "" || len(r.Targets) != 0 {
			return r, bad
		}
	default:
		return r, bad
	}
	r.Targets = slices.Clone(r.Targets)
	slices.Sort(r.Targets)
	r.Machines = slices.Clone(r.Machines)
	slices.Sort(r.Machines)
	r.Enabled = slices.Clone(r.Enabled)
	slices.Sort(r.Enabled)
	r.Sources = slices.Clone(r.Sources)
	slices.SortFunc(r.Sources, func(a, b PluginSource) int { return strings.Compare(a.ID, b.ID) })
	return r, nil
}

type ResourceService struct {
	Paths   config.Paths
	Version string
	Remote  ResourceRemote
}

func (s ResourceService) Execute(ctx context.Context, request ResourceRequest, approved bool, planID string) (ResourceReport, error) {
	q, err := request.normalize()
	if err != nil || approved && (!q.IsChange() || !validSHA256(planID)) || !approved && planID != "" {
		return ResourceReport{}, resources.ErrInvalid
	}
	if err := CheckOrigin("manage"); err != nil {
		return ResourceReport{}, err
	}
	if len(q.Machines) > 0 {
		return s.fleet(ctx, q, planID)
	}
	return s.local(ctx, q, planID, q.Expect)
}

// Each transaction owns its snapshots. Only lock holders write, and every
// apply reconstructs the complete plan before the first mutation.
type resourceTransaction struct {
	host           ResourceService
	request        ResourceRequest
	result         ResourceReport
	fleetRequest   bool
	manager        resources.Manager
	release        execution
	state          resources.State
	snapshots      map[resources.Source]*resourceSnapshot
	snapshotErrors map[resources.Source]error
	actions        []resourceStep
	providers      *providerPlan
}

func (s ResourceService) local(ctx context.Context, q ResourceRequest, planID, machine string) (ResourceReport, error) {
	var empty ResourceReport
	if ctx.Err() != nil {
		return empty, ctx.Err()
	}
	if planID != "" {
		unlock, err := Lock(s.Paths)
		if err != nil {
			return empty, err
		}
		defer unlock()
	}
	b, err := optionalBinding(s.Paths)
	if err != nil {
		return empty, err
	}
	if b.Machine == "" && machine != "" {
		return empty, resources.ErrInvalid
	}
	if b.Machine == "" {
		b.Machine = "local"
	}
	if machine != "" && b.Machine != machine {
		return empty, resources.ErrInvalid
	}
	manager, err := openManager(s.Paths, q.Manager)
	if err != nil {
		return empty, err
	}
	state, err := loadResources(s.Paths)
	if err != nil {
		return empty, err
	}
	t := &resourceTransaction{host: s, fleetRequest: machine != "", request: q, result: ResourceReport{Schema: Schema, Manager: q.Manager, Machine: b.Machine, Action: q.Action}, manager: manager, release: manager.release, state: state, snapshots: map[resources.Source]*resourceSnapshot{}}
	defer t.close()
	before := digestJSON(state)
	switch q.Action {
	case "markets", "market_add", "market_remove", "list":
		err = t.catalog(ctx)
	default:
		err = t.plan(ctx)
	}
	if err != nil {
		return empty, err
	}
	if err = ctx.Err(); err != nil {
		return empty, err
	}
	r := &t.result
	r.summarize()
	if q.IsChange() {
		providerID := ""
		if t.providers != nil {
			providerID = t.providers.report.PlanID
		}
		r.PlanID = digestJSON([]any{Schema, s.Version, Platform, b.Machine, q, t.release, before, t.actions, providerID, r.Items, r.Dependencies})
		r.CanApply = r.State == "changes"
		if planID != "" {
			if planID != r.PlanID {
				return empty, ErrPlanChanged
			}
			if r.CanApply {
				if q.Action == "market_add" || q.Action == "market_remove" {
					if err = saveResources(s.Paths, t.state); err != nil {
						return empty, err
					}
					r.Items[0].State = "ready"
				} else if err = t.apply(ctx); err != nil {
					return empty, err
				}
				r.summarize()
				r.CanApply = false
			}
		}
	}
	return *r, nil
}

func (t *resourceTransaction) close() {
	for _, s := range t.snapshots {
		s.Close()
	}
	if t.providers != nil {
		t.providers.close()
	}
}
func (t *resourceTransaction) snapshot(ctx context.Context, s resources.Source) (*resourceSnapshot, error) {
	if v := t.snapshots[s]; v != nil {
		return v, nil
	}
	if err := t.snapshotErrors[s]; err != nil {
		return nil, err
	}
	v, e := readResourceSource(ctx, t.host.Paths, s)
	if e != nil {
		if t.snapshotErrors == nil {
			t.snapshotErrors = map[resources.Source]error{}
		}
		t.snapshotErrors[s] = e
		return nil, e
	}
	t.snapshots[s] = v
	return v, nil
}
func (t *resourceTransaction) resolve() (resources.Source, string, error) {
	q := t.request
	if q.Action != "market_add" && features.ValidID(q.From) {
		s, exists := t.state.Sources[q.Manager+"/"+q.From]
		if !exists || q.Path != "" {
			return s, "", errors.New("unknown resource market. Use ./directory for a local path")
		}
		return s, q.From, nil
	}
	s, err := resolveResourceSource(q.From, q.Path)
	return s, "", err
}
func (t *resourceTransaction) catalog(ctx context.Context) error {
	q := t.request
	key := q.Manager + "/" + q.Alias
	sources := t.state.Sources
	if q.Action == "market_remove" {
		row := ResourceRow{Item: q.Alias, Action: "noop", State: "ready"}
		if s, ok := sources[key]; ok {
			row.Source = digestJSON(s)
			delete(sources, key)
			row.Action, row.State = "unregister", "pending"
		}
		t.result.Items = append(t.result.Items, row)
		return nil
	}
	var catalogs []string
	if q.From != "" {
		s, alias, err := t.resolve()
		if err != nil {
			return err
		}
		if q.Action == "market_add" {
			alias = q.Alias
		}
		return t.describeMarket(ctx, alias, s)
	}
	for _, name := range sortedKeys(sources) {
		if strings.HasPrefix(name, q.Manager+"/") {
			catalogs = append(catalogs, name)
		}
	}
	for _, name := range catalogs {
		alias := strings.TrimPrefix(name, q.Manager+"/")
		s := sources[name]
		if q.Action == "markets" {
			kind := "local"
			if s.Git {
				kind = "git"
			}
			t.result.Items = append(t.result.Items, ResourceRow{Item: alias, Source: digestJSON(s), Action: "registered", State: "ready", Detail: kind})
			continue
		}
		if err := t.describeMarket(ctx, alias, s); err != nil {
			t.result.Items = append(t.result.Items, ResourceRow{Item: alias, Action: "list", State: "unknown", Reason: resourceReason(err)})
		}
	}
	return nil
}
func (t *resourceTransaction) describeMarket(ctx context.Context, alias string, s resources.Source) error {
	v, err := t.snapshot(ctx, s)
	if err != nil {
		return err
	}
	out, err := t.manager.Call(ctx, wire.Request{Op: "describe", Root: v.Root})
	if err != nil {
		return err
	}
	q := t.request
	seen := map[string]bool{}
	for _, o := range out.Offers {
		if !resources.ValidItem(o.Item) || seen[o.Item] || !features.ValidVersion(o.Version) || !validSHA256(o.Content) || len(o.Targets) == 0 || len(o.Targets) > 32 || !distinct(o.Targets, features.ValidID) {
			return resources.ErrContract
		}
		seen[o.Item] = true
	}
	if q.Action == "market_add" {
		key := q.Manager + "/" + alias
		row := ResourceRow{Item: alias, Source: digestJSON(s), Revision: v.Revision, Action: "register", State: "pending", Detail: "content market"}
		if old, ok := t.state.Sources[key]; ok {
			if old != s {
				row.hold("source_conflict")
			} else {
				row.Action, row.State = "noop", "ready"
			}
		}
		t.state.Sources[key] = s
		t.result.Items = append(t.result.Items, row)
		return nil
	}
	slices.SortFunc(out.Offers, func(a, b wire.Offer) int { return strings.Compare(a.Item, b.Item) })
	for _, o := range out.Offers {
		if !strings.Contains(strings.ToLower(o.Item), strings.ToLower(q.Query)) {
			continue
		}
		slices.Sort(o.Targets)
		t.result.Items = append(t.result.Items, ResourceRow{Item: o.Item, Alias: alias, Targets: o.Targets, Version: o.Version, Source: digestJSON(s), Revision: v.Revision, Content: o.Content, Action: "list", State: "ready"})
		if len(t.result.Items) > wire.MaxItems {
			return errors.New("limit the resource search to one market or query")
		}
	}
	return nil
}

func resourceLocal(s resources.Source) bool { return !s.Git || filepath.IsAbs(s.Origin) }
