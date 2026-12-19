package environment

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	"github.com/dokix2/dk/internal/adapters/remote"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/platform"
	"github.com/dokix2/dk/internal/resources"
	"github.com/dokix2/dk/internal/strictjson"
	wire "github.com/dokix2/dk/protocol/resourcev1"
)

type ResourceRemote interface {
	SyncResources(context.Context, string, remote.ResourceSync) (json.RawMessage, error)
}

func (s ResourceService) fleet(ctx context.Context, q ResourceRequest, approved string) (ResourceReport, error) {
	var empty ResourceReport
	b, err := ReadBinding(s.Paths)
	if err != nil {
		return empty, err
	}
	snap, err := OpenSnapshot(ctx, s.Paths, b, "")
	if err != nil {
		return empty, err
	}
	defer snap.Close()
	cfg, err := Load(snap)
	if err != nil {
		return empty, err
	}
	inventory := cfg.Mise.Bootstrap.Remote.Hosts
	needSSH := false
	for _, name := range q.Machines {
		if name == b.Machine {
			continue
		}
		if _, ok := inventory[name]; !ok {
			return empty, errors.New("unknown machine")
		}
		needSSH = true
	}
	if needSSH && s.Remote == nil {
		path := platform.Lookup(s.Paths.Home, "mise")
		if issue := controllerCheck(ctx, s.Paths, path); issue != "" {
			return empty, errors.New(issue)
		}
		s.Remote = remote.Client{Mise: path, Inventory: inventory}
	}
	run := func(plans []ResourceReport) ResourceReport {
		r := ResourceReport{Schema: Schema, Action: "sync", Manager: q.Manager, Results: make([]ResourceReport, len(q.Machines))}
		var workers sync.WaitGroup
		for k := 0; k < min(3, len(q.Machines)); k++ {
			workers.Go(func() {
				for i := k; i < len(q.Machines); i += 3 {
					name := q.Machines[i]
					child := q
					child.Machines = nil
					child.Expect = name
					id := ""
					if plans != nil {
						if !plans[i].CanApply {
							r.Results[i] = plans[i]
							continue
						}
						id = plans[i].PlanID
					}
					r.Results[i] = s.syncOne(ctx, b.Machine, child, id)
				}
			})
		}
		workers.Wait()
		if plans == nil {
			r.PlanID = digestJSON([]any{s.Version, snap.Revision, q, r.Results})
			if !consistentSources(r.Results) {
				r.Reason = "source_changed"
			}
		} else {
			r.PlanID = approved
		}
		r.summarize()
		if plans != nil {
			r.CanApply = false
		}
		return r
	}
	preview := run(nil)
	if err = ctx.Err(); err != nil {
		return empty, err
	}
	if approved == "" {
		return preview, nil
	}
	if preview.PlanID != approved {
		return empty, ErrPlanChanged
	}
	if !preview.CanApply {
		return preview, nil
	}
	return run(preview.Results), ctx.Err()
}

// A single repository moving while the fleet is planning invalidates the
// review. Different selections and different repositories are intentional.
func consistentSources(reports []ResourceReport) bool {
	seen := map[string]string{}
	contents := map[string]string{}
	for _, r := range reports {
		for _, v := range r.Items {
			if v.Source == "" || v.Revision == "" || v.Action == "confirm" {
				continue
			}
			if old := seen[v.Source]; old != "" && old != v.Revision {
				return false
			}
			seen[v.Source] = v.Revision
			key := v.Source + "/" + v.Item
			if prior := contents[key]; prior != "" && prior != v.Content {
				return false
			}
			contents[key] = v.Content
		}
	}
	return true
}

func (s ResourceService) syncOne(ctx context.Context, local string, q ResourceRequest, id string) ResourceReport {
	fail := func(reason string) ResourceReport {
		if id != "" && reason != "plan_changed" && reason != "busy" {
			reason = "apply_unknown"
		}
		return ResourceReport{Schema: Schema, Machine: q.Expect, Manager: q.Manager, Action: "sync", State: "partial", Reason: reason}
	}
	if q.Expect == local {
		r, err := s.local(ctx, q, id, q.Expect)
		if err != nil {
			return fail(resourceReason(err))
		}
		return r
	}
	b, err := s.Remote.SyncResources(ctx, q.Expect, remote.ResourceSync{Manager: q.Manager, Item: q.Item, Targets: q.Targets, PlanID: id})
	if err != nil {
		return fail(remote.Code(err))
	}
	var r ResourceReport
	if len(b) > wire.Limit || strictjson.Decode(b, &r) != nil || !validResourceReply(q, id, r) {
		return fail("invalid_reply")
	}
	return r
}

func validResourceReply(q ResourceRequest, id string, r ResourceReport) bool {
	if r.Schema != Schema || r.Manager != q.Manager || r.Machine != q.Expect || r.Action != "sync" || len(r.Results) > 0 || !validSHA256(r.PlanID) || id != "" && r.PlanID != id || len(r.Items) > wire.MaxItems || r.Reason != "" && !resources.ValidReason(r.Reason) {
		return false
	}
	before, can := r.State, r.CanApply
	r.summarize()
	if before != r.State || can != r.CanApply || id != "" && r.State == "changes" {
		return false
	}
	seen := map[coordinate]bool{}
	for _, row := range r.Items {
		key := coordinate{row.Item, row.Target}
		if seen[key] || !resources.ValidItem(row.Item) || !features.ValidID(row.Target) || q.Item != "" && q.Item != row.Item || len(q.Targets) > 0 && !slices.Contains(q.Targets, row.Target) {
			return false
		}
		if !validSyncRow(row) || !resources.Display(row.Detail) || row.Reason != "" && !resources.ValidReason(row.Reason) || row.Ready != "" && !resources.ValidReason(row.Ready) {
			return false
		}
		if !validSHA256(row.Source) || !resources.ValidRevision(row.Revision) || !validSHA256(row.Content) {
			return false
		}
		if row.State != "ready" && row.State != "blocked" && row.State != "pending" && row.State != "failed" {
			return false
		}
		seen[key] = true
	}
	for _, it := range r.Dependencies {
		if !validProviderRow(it) {
			return false
		}
	}
	return true
}

func validSyncRow(v ResourceRow) bool {
	switch v.Action {
	case "noop", "retry", "connect", "update", "detach", "confirm", "relink", "hold":
	default:
		return false
	}
	if v.Alias != "" || len(v.Targets) != 0 || v.Recovery != "" && v.Recovery != "confirm" || !resources.ValidLaunch(v.Launch) {
		return false
	}
	if v.Version != "" && !features.ValidVersion(v.Version) || v.Desired != "" && !features.ValidVersion(v.Desired) {
		return false
	}
	if len(v.Enabled) > 32 || !distinct(v.Enabled, features.ValidCommand) || len(v.Requires) > 64 {
		return false
	}
	for _, req := range v.Requires {
		if !resources.Display(req) {
			return false
		}
	}
	return (v.Action == "hold") == (v.State == "blocked") && (v.Action != "noop" || v.State == "ready")
}

func validProviderRow(it Item) bool {
	if it.Path != "" || it.Global != "" || len(it.System) > 0 || it.Conflict != nil ||
		it.Installer != "" || len(it.AppCommands) > 0 || len(it.Bundled) > 0 || it.ID == "" {
		return false
	}
	switch it.State {
	case "ready", "pending", "blocked", "failed", "unknown", "unsupported":
	default:
		return false
	}
	for _, field := range []string{it.ID, it.Action, it.Via, it.Version, it.Desired, it.Pinned, it.RetireVersion, it.Reason} {
		if !resources.Display(field) {
			return false
		}
	}
	for _, list := range [][]string{it.Requires, it.DependencyPath, it.Candidates} {
		for _, field := range list {
			if !resources.Display(field) {
				return false
			}
		}
	}
	for _, hash := range []string{it.PinnedSourceSHA256, it.SourceSHA256, it.ActiveSourceSHA256} {
		if hash != "" && !validSHA256(hash) {
			return false
		}
	}
	return true
}
