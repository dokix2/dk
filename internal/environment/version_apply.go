package environment

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/dokix2/dk/internal/adapters/mise"
)

// One exact version at a time. Distribution managers own their aliases,
// shims and package metadata. dk only publishes its own public launchers.
type versionRemover interface {
	UninstallVersion(context.Context, string, string) error
}

func retireVersion(ctx context.Context, manager versionRemover, key string, dist mise.Tool, expected string) bool {
	id, err := distributionID(dist)
	if err != nil {
		return false
	}
	if id == "" {
		return true
	}
	if id != expected || expected == "" || ctx.Err() != nil {
		return false
	}
	err = manager.UninstallVersion(ctx, key, dist.Version)
	remaining, check := distributionID(dist)
	return err == nil && check == nil && remaining == ""
}

func (l *local) saveSwitch(j journal, id string, v *versionSwitch) error {
	j.Item, j.Before, j.Switch = id, l.selected.Digest, v
	l.pending[id] = j
	return writeMetadata(l.paths.State, pendingPath(l.paths), l.pending)
}

func (l *local) prepareSwitch(ctx context.Context, u unit, v *versionSwitch, j journal) string {
	id := "tool:" + u.key
	previous := l.distribution(u.key, v.From)
	expected := l.distribution(u.key, v.To)
	if stamp, e := distributionID(previous); e != nil || stamp != v.OldID {
		return "selected_installation_changed"
	}
	if stamp, e := distributionID(expected); e != nil || stamp != v.NewID {
		return "stale_plan"
	}
	if _, reason := l.switchLinks(u.key, *v); reason != "" {
		return reason
	}
	if err := l.saveSwitch(j, id, v); err != nil {
		return "journal_write_failed"
	}
	if v.NewID == "" {
		if ctx.Err() != nil {
			return "canceled"
		}
		err := u.client.Apply(ctx, "tools")
		stamp, e := distributionID(expected)
		if e != nil {
			return "unsafe_distribution"
		}
		v.NewID = stamp
		if l.saveSwitch(j, id, v) != nil {
			return "journal_write_failed"
		}
		if err != nil {
			return "mise_apply_failed"
		}
		if stamp == "" {
			return "verify_failed"
		}
	}
	version, it := resolveRuntime(ctx, u, Item{ID: id, Via: "mise", State: "ready", Action: l.tools[u.key].Action, Desired: v.To})
	if it.State != "ready" {
		if it.Reason != "" {
			return it.Reason
		}
		return "verify_failed"
	}
	if version.Path != expected.Path || it.Version != v.To || it.Path != commandIn(expected, toolCommand(u.key)) {
		return "tool_version_mismatch"
	}
	if reason := checkDistribution(u.key, expected); reason != "" {
		return reason
	}
	it.Global = filepath.Join(l.paths.Home, ".local/bin", toolCommand(u.key))
	l.tools[u.key] = it
	return ""
}

func (l *local) publishSwitch(ctx context.Context, dir *os.File, key string, v *versionSwitch) string {
	links, reason := l.switchLinks(key, *v)
	if reason != "" {
		return reason
	}
	// Publish the runtime last. Its companions may be added or removed by
	// the target distribution (for instance corepack in newer Node releases).
	slices.Reverse(links)
	for _, link := range links {
		if ctx.Err() != nil {
			return "canceled"
		}
		if err := publishLink(dir, link.Name, link.Current, link.After); err != nil {
			return "global_link_changed"
		}
	}
	return ""
}

func (l *local) verifySwitch(key string, v *versionSwitch) string {
	old, next := l.distribution(key, v.From), l.distribution(key, v.To)
	if stamp, e := distributionID(old); e != nil || stamp != v.OldID {
		return "selected_installation_changed"
	}
	if stamp, e := distributionID(next); e != nil || stamp != v.NewID {
		return "staged_installation_changed"
	}
	if reason := checkDistribution(key, next); reason != "" {
		return reason
	}
	links, reason := l.switchLinks(key, *v)
	if reason != "" {
		return reason
	}
	for _, link := range links {
		if link.Current != link.After {
			return "global_verification_failed"
		}
	}
	return checkDistribution(key, old)
}

// Only restore links still pointing at our staged version. Concurrent user
// edits are never overwritten. Keep the journal if recovery cannot finish.
func (l *local) undoSwitch(ctx context.Context, dir *os.File, u unit, v *versionSwitch) bool {
	if v.NewID == "" {
		return true
	}
	old, next := l.distribution(u.key, v.From), l.distribution(u.key, v.To)
	if stamp, e := distributionID(old); e != nil || stamp != v.OldID {
		return false
	}
	if stamp, e := distributionID(next); e != nil || stamp != v.NewID {
		return false
	}
	restored := true
	for _, cmd := range commandsFor(u.key) {
		previous := ""
		if slices.Contains(v.Linked, cmd) {
			previous = commandIn(old, cmd)
		}
		current, err := linkAt(int(dir.Fd()), cmd)
		if err != nil || current == previous {
			continue
		}
		if current != bundledPath(next, cmd) {
			continue
		}
		if publishLink(dir, cmd, current, previous) != nil {
			restored = false
		}
	}
	return restored && retireVersion(ctx, u.client, u.key, next, v.NewID)
}

func (l *local) applySwitches(ctx context.Context, r *Report, sel Item, j journal) Item {
	ids := sortedKeys(l.switches)
	for key := range l.cfg.Native {
		if l.tools[key].State != "ready" {
			return blocked(sel, "dependency_unavailable")
		}
	}
	for key := range l.cfg.Mise.Tools {
		if l.switches["tool:"+key] == nil && l.tools[key].State != "ready" {
			return blocked(sel, "dependency_unavailable")
		}
	}
	active, err := readSelection(l.paths)
	if err != nil || active.Digest != l.selected.Digest {
		return blocked(sel, "stale_plan")
	}
	dir, err := fileParent(l.paths.Home, filepath.Join(l.paths.Home, ".local/bin", toolCommand(l.units[ids[0]].key)), false)
	if err != nil {
		return blocked(sel, "unsafe_global_directory")
	}
	defer dir.Close()
	// A switch has one commit point for the entire set: the atomic write of
	// tools.json. Until then every old version and direct link is recoverable.
	abort := func(failing, reason string) Item {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		for i, item := range r.Items {
			v := l.switches[item.ID]
			if v == nil {
				continue
			}
			u := l.units[item.ID]
			if item.ID == failing {
				item = failed(item, reason)
			} else {
				item = blocked(item, "version_change_aborted")
			}
			if !v.committed && l.pending[item.ID].Switch != nil {
				if l.undoSwitch(cleanup, dir, u, v) {
					delete(l.pending, item.ID)
				} else {
					item = failed(item, "version_recovery_pending")
				}
			}
			r.Items[i] = item
			l.tools[u.key] = item
		}
		return failed(sel, reason)
	}
	for _, id := range ids {
		if reason := l.prepareSwitch(ctx, l.units[id], l.switches[id], j); reason != "" {
			return abort(id, reason)
		}
	}
	for _, id := range ids {
		if reason := l.publishSwitch(ctx, dir, l.units[id].key, l.switches[id]); reason != "" {
			return abort(id, reason)
		}
	}
	for _, id := range ids {
		if reason := l.verifySwitch(l.units[id].key, l.switches[id]); reason != "" {
			return abort(id, reason)
		}
	}
	if ctx.Err() != nil {
		return abort("", "canceled")
	}
	selected := l.selectTools(ctx, sel)
	if selected.State != "ready" {
		return abort("", selected.Reason)
	}
	for i, item := range r.Items {
		if v := l.switches[item.ID]; v != nil {
			v.committed = true
			r.Items[i] = l.tools[l.units[item.ID].key]
		}
	}
	return selected
}

// Plugin launch records are published after selection. Keep old versions
// until every consumer has moved. After commit retry only exact cleanup.
func (l *local) finishSwitches(ctx context.Context, r *Report) {
	inUse := l.switchConsumers(false)
	for i, item := range r.Items {
		v := l.switches[item.ID]
		if v == nil {
			continue
		}
		u := l.units[item.ID]
		result := l.tools[u.key]
		if inUse[item.ID] != "" || l.verifySwitch(u.key, v) != "" || !retireVersion(ctx, u.client, u.key, l.distribution(u.key, v.From), v.OldID) {
			result = failed(result, "version_cleanup_pending")
			result.RetireVersion = v.From
		} else {
			delete(l.pending, item.ID)
			after := l.inspectUnit(ctx, u)
			if after.State != "ready" || after.Path != result.Path || after.Version != result.Version {
				result = failed(result, "global_verification_failed")
				l.tools[u.key] = result
			}
		}
		r.Items[i] = result
	}
}

// Paths in an independent plugin or a rollback release cannot be silently
// rewritten. Only the current, unchanged release of a managed feature will
// refresh its launch record in this setup. Check again after that write.
func (l *local) switchConsumers(preview bool) map[string]string {
	used := map[string]string{}
	items, readErr := loadResources(l.paths)
	if readErr != nil {
		for id := range l.switches {
			used[id] = "runtime_references_unverified"
		}
		return used
	}
	active := items.Protected()
	for _, key := range sortedKeys(active) {
		for _, r := range active[key].Tools() {
			id := "tool:" + r.Tool
			if v, ok := l.switches[id]; ok && !matchVersion(v.To, r.Version) {
				used[id] = "runtime_in_use:" + key
			}
		}
	}
	root := filepath.Join(l.paths.Data, "environment", "binpaths")
	if _, err := os.Lstat(root); os.IsNotExist(err) {
		return used
	}
	unknown := func() map[string]string {
		for id := range l.switches {
			used[id] = "runtime_references_unverified"
		}
		return used
	}
	installed, err := Registry(l.paths).List()
	if err != nil {
		return unknown()
	}
	for _, s := range installed {
		for _, release := range [][2]string{{s.Version, s.SHA256}, {s.Previous, s.PreviousSHA256}} {
			if release[0] == "" {
				continue
			}
			entry, err := readExec(l.paths, s.ID, release[0], release[1])
			if err != nil {
				return unknown()
			}
			plan, relink := l.manifests[s.ID]
			if preview && relink && !plan.Changed && plan.Version == release[0] {
				continue
			}
			for id, v := range l.switches {
				old := l.distribution(l.units[id].key, v.From)
				for _, path := range entry.Paths {
					if pathsOverlap(old.Path, path) {
						used[id] = "runtime_in_use:" + s.ID
						break
					}
				}
			}
		}
	}
	return used
}
