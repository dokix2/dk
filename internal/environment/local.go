package environment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/dependencies"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/platform"
)

type local struct {
	consumers              dependencies.Snapshot
	directTools            []features.Requirement
	catalog                *Catalog
	policy                 map[string]Feature
	pluginOptions          PluginOptions
	resolution             dependencies.Result
	livePlugins            dependencies.Snapshot
	graphBlocked           bool
	apps                   AppProvider
	natives                nativeProvider
	paths                  config.Paths
	snap                   *Snapshot
	cfg                    Settings
	feature                string
	onlyPackages           bool
	choices                []string
	options                []PackageOption
	dkVersion              string
	work                   string
	bin                    string
	miseProblem            string
	resolveCasks           bool
	units                  map[string]unit
	manifests              map[string]features.Plan
	tools                  map[string]Item
	fingerprints, receipts map[string]string
	pending                map[string]journal
	selected               selection
	switches               map[string]*versionSwitch
	rustChange             *rustTransition
	// Optional transition planned alongside the resources, but completed
	// before they can be applied (e.g. binding the first environment).
	sourceChange      bool
	sourceFingerprint string
}

func sortedKeys[M ~map[string]V, V any](m M) []string { return slices.Sorted(maps.Keys(m)) }
func blocked(it Item, code string) Item {
	it.State = "blocked"
	it.Action = "hold"
	it.Reason = code
	return it
}
func (l *local) inspectUnit(ctx context.Context, u unit) Item {
	switch u.kind {
	case "app":
		return l.app(ctx, u.key)
	case "native":
		return l.nativeTool(ctx, u.key)
	case "tools":
		return l.tool(ctx, u.key, u)
	case "packages":
		return l.pkg(ctx, u)
	default:
		return l.managedFile(ctx, u)
	}
}

func (l *local) plan(ctx context.Context) (Report, error) {
	r := newReport("plan")
	r.DKVersion = l.dkVersion
	r.Machine = l.snap.Machine
	r.Revision = l.snap.Revision
	r.Optional, r.Only = l.options, l.onlyPackages
	r.Selected = l.choices
	l.manifests = map[string]features.Plan{}
	l.units = map[string]unit{}
	l.tools = map[string]Item{}
	l.rustChange = nil
	l.fingerprints = map[string]string{}
	l.receipts = map[string]string{}
	if err := checkMetadata(l.paths.Data, receiptsPath(l.paths)); err != nil {
		return r, err
	}
	if err := checkMetadata(l.paths.State, pendingPath(l.paths)); err != nil {
		return r, err
	}
	if err := config.ReadJSON(receiptsPath(l.paths), &l.receipts); err != nil && !os.IsNotExist(err) {
		return r, errors.New("unable to read file ownership records")
	}
	if l.receipts == nil {
		return r, errors.New("invalid ownership records")
	}
	l.pending = map[string]journal{}
	if err := config.ReadJSON(pendingPath(l.paths), &l.pending); (err != nil && !os.IsNotExist(err)) || l.pending == nil {
		return r, errors.New("invalid pending journal")
	}
	fs, needed, err := l.features(ctx)
	if err != nil {
		return r, err
	}
	narrow := len(l.choices) > 0
	if narrow {
		l.restrictTools(needed)
	}
	var mi Item
	appsOnly := l.onlyPackages && len(l.cfg.apps) > 0 && len(l.cfg.apps) == len(l.cfg.Mise.Bootstrap.Packages)
	needsMise := !appsOnly && (l.feature == "" || l.cfg.Features[l.feature].pin == nil || len(needed) > 0)
	if narrow {
		needsMise = len(needed) > len(l.cfg.Native) || len(l.cfg.apps) < len(l.cfg.Mise.Bootstrap.Packages)
		if l.consumers != nil && len(l.cfg.Mise.Tools) == 0 && !needed["mise"] {
			needsMise = false
		}
	}
	if needsMise {
		l.bin = platform.Lookup(l.paths.Home, "mise")
		mi = Item{ID: "tool:mise", Path: l.bin, State: "ready", Action: "noop", Desired: ">=" + mise.Version}
		if mi = l.checkMisePaths(mi); mi.Conflict != nil {
			l.miseProblem = mi.Reason
		} else if l.bin == "" {
			l.miseProblem = "mise_missing"
		} else {
			c := mise.Client{Bin: l.bin, Dir: l.work, Home: l.paths.Home}
			mi.Version, err = c.Check(ctx)
			if err != nil {
				l.miseProblem = "mise_unsupported"
			}
		}
		if l.miseProblem != "" {
			mi = blocked(mi, l.miseProblem)
		}
		r.Items = append(r.Items, mi)
	}
	recordTools := l.feature == "" && !l.onlyPackages && (!narrow || len(l.cfg.Mise.Tools)+len(l.cfg.Native) > 0)
	if recordTools {
		l.selected, err = readSelection(l.paths)
		if err != nil {
			return r, err
		}
		if narrow && l.selected.Digest != "" && !sameSource(l.selected.Binding, l.snap.Binding) {
			return r, errors.New("existing tool selection belongs to another environment, review full setup first")
		}
		l.switches = map[string]*versionSwitch{}
		// Fleet plans may display the selected core versions. System and core
		// updates remain separate, explicitly local operations.
		if !narrow {
			l.observeCore(ctx, &r)
		}
		for tool := range l.cfg.Mise.Tools {
			needed[tool] = true
		}
		for tool := range l.cfg.Native {
			needed[tool] = true
		}
	}
	add := func(kind, key string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var u unit
		if _, app := l.cfg.apps[key]; kind == "packages" && app {
			u = unit{kind: "app", key: key}
		} else if kind == "tools" && l.cfg.Native[key] != "" {
			u = unit{kind: "native", key: key}
		} else if kind != "tools" || l.cfg.Mise.Tools[key] != "" {
			u, err = l.unit(kind, key)
			if err != nil {
				return err
			}
		} else {
			u = unit{kind: "tools", key: key}
		}
		it := l.inspectUnit(ctx, u)
		if u.kind == "tools" && key != "rust" && l.feature == "" && l.miseProblem == "" && !u.invalidLock {
			it = l.planSwitch(ctx, u, it)
		}
		if previous, ok := l.pending[it.ID]; ok && it.State == "ready" && previous.ownsWrite(l, it) && l.receipts[it.ID] != l.fingerprints[it.ID] {
			// A previous run may have died between mise and the ownership write.
			// Never claim an arbitrary pre-existing file on a normal no-op scan.
			it.Action = "record"
			it.State = "pending"
			it.Reason = "interrupted_write"
		}
		l.units[it.ID] = u
		r.Items = append(r.Items, it)
		if kind == "tools" {
			l.tools[key] = it
		}
		return nil
	}
	// Package installers may ask for an administrator password. Keep their
	// order deterministic and run them after all independent setup work.
	var installers []string
	if l.feature == "" {
		for _, id := range sortedKeys(l.cfg.Mise.Bootstrap.Packages) {
			if l.cfg.apps[id].Installer != "" {
				installers = append(installers, id)
				continue
			}
			if err = add("packages", id); err != nil {
				return r, err
			}
		}
	}
	for _, id := range sortedKeys(needed) {
		if id == "mise" {
			l.tools[id] = mi
			continue
		}
		if err = add("tools", id); err != nil {
			return r, err
		}
	}
	if recordTools {
		selected := l.planSelection()
		if selected.ID != "" {
			r.Items = append(r.Items, selected)
		}
		for _, id := range sortedKeys(l.cfg.Mise.Bootstrap.Files) {
			if err = add("files", id); err != nil {
				return r, err
			}
		}
		for _, id := range sortedKeys(l.cfg.Mise.Dotfiles) {
			if err = add("dotfiles", id); err != nil {
				return r, err
			}
		}
	}
	for _, id := range l.featureOrder(fs) {
		it := fs[id]
		if plan, ok := l.manifests[id]; ok && it.State != "blocked" {
			it = checkDependencies(it, plan, l.tools, false)
			rec := l.executionFor(plan)
			linkAfterInstall := false
			for _, dep := range plan.Requires {
				if dep.Phase == "run" && l.tools[dep.Tool].State == "pending" {
					linkAfterInstall = true
				}
			}
			if _, e := orderedPaths(rec.Paths); e != nil {
				it = blocked(it, "executable_path_conflict")
			} else if same, e := checkExec(l.paths, id, rec); e != nil {
				it = blocked(it, "unsafe_tool_record")
			} else if it.State == "ready" && (!same || linkAfterInstall) {
				it.State = "pending"
				it.Action = "link"
			}
		}
		if it.State == "blocked" && len(l.resolution.Releases) > 0 && (len(it.RequiresPlugins) > 0 || it.Total > 0) {
			l.graphBlocked = true
		}
		r.Items = append(r.Items, it)
	}
	if len(l.switches) > 0 {
		inUse := l.switchConsumers(true)
		for i, it := range r.Items {
			if reason := inUse[it.ID]; reason != "" {
				r.Items[i] = blocked(it, reason)
			}
		}
	}
	for _, id := range installers {
		if err = add("packages", id); err != nil {
			return r, err
		}
	}
	// Time and temporary staging directories must not affect plan identity.
	if l.sourceChange {
		r.Items = append([]Item{{ID: "environment:source", Action: "bind", State: "pending", Desired: r.Revision[:10]}}, r.Items...)
	}
	input := []any{Schema, r.DKVersion, r.Platform, l.snap.Binding, l.feature, r.Revision, r.Items, l.fingerprints, l.sourceFingerprint}
	if len(r.Optional) > 0 {
		input = append(input, r.Only, r.Optional)
	}
	if narrow {
		input = append(input, r.Selected)
	}
	bytes, _ := json.Marshal(input)
	hash := sha256.Sum256(bytes)
	r.PlanID = hex.EncodeToString(hash[:])
	summarize(&r)
	return r, ctx.Err()
}
func summarize(r *Report) {
	r.State = "ok"
	for _, it := range r.Items {
		if it.State == "blocked" || it.State == "failed" {
			r.State = "partial"
			return
		}
		if it.State == "pending" {
			r.State = "changes"
		}
	}
}
func failed(it Item, reason string) Item { it.State = "failed"; it.Reason = reason; return it }

func (l *local) applyItem(ctx context.Context, it Item, j journal) Item {
	if it.ID == selectionID {
		return l.selectTools(ctx, it)
	}
	if plan, ok := l.manifests[strings.TrimPrefix(it.ID, "feature:")]; ok && strings.HasPrefix(it.ID, "feature:") {
		it = checkDependencies(it, plan, l.tools, true)
		if it.State == "blocked" {
			return it
		}
		rec := l.executionFor(plan)
		if _, err := orderedPaths(rec.Paths); err != nil {
			return blocked(it, "executable_path_conflict")
		}
		// Prior failures can invalidate a later consumer-first transition.
		// Check our locked view before transfer, then verify against actual
		// provider records and binaries immediately before activation.
		release := rec.release()
		if issue := dependencies.CheckChange(l.livePlugins, plan.ID, &release); issue.Reason != "" {
			it.DependencyPath = issue.Path
			return blocked(it, issue.Reason)
		}
		var prepareErr error
		registry := Registry(l.paths)
		registry.LocalSourceDir = l.cfg.Features[plan.ID].localDir
		registry.Published = l.cfg.Features[plan.ID].pin != nil
		_, err := registry.InstallPrepared(ctx, plan, func() error {
			if err := l.verifyActivation(ctx, plan.ID, rec); err != nil {
				return features.ErrStalePlan
			}
			prepareErr = writeExec(l.paths, plan.ID, rec)
			return prepareErr
		})
		if prepareErr != nil {
			return failed(it, "feature_paths_failed")
		}
		if err != nil {
			return failed(it, featureError(err))
		}
		st, err := Registry(l.paths).Inspect(plan.ID)
		if err != nil || !st.Installed || st.Version != plan.Version || st.SHA256 != plan.SHA256 {
			return failed(it, "feature_verify_failed")
		}
		l.livePlugins[plan.ID] = release
		if old := plan.Current.Previous; old != "" && old != st.Version && old != st.Previous {
			// Remove only dk's old path record after a successful switch.
			pruneExec(l.paths, plan.Current)
		}
		it.State = "ready"
		it.Version = st.Version
		return it
	}
	u, ok := l.units[it.ID]
	if !ok {
		return failed(it, "unsupported_action")
	}
	before := l.fingerprints[it.ID]
	check := l.inspectUnit(ctx, u)
	if check.Conflict != nil || check.Reason == "dependency_unavailable" {
		return check
	}
	if it.Action == "record" {
		if check.State != "ready" || before == "" || before != l.fingerprints[it.ID] || !l.pending[it.ID].ownsWrite(l, it) {
			return blocked(it, "stale_plan")
		}
		l.receipts[it.ID] = before
		if err := writeMetadata(l.paths.Data, receiptsPath(l.paths), l.receipts); err != nil {
			return failed(it, "receipt_write_failed")
		}
		check.Action = "record"
		return check
	}
	if check.State == "ready" {
		return check
	}
	if check.Action != it.Action || check.State != "pending" || before != l.fingerprints[it.ID] {
		return blocked(it, "stale_plan")
	}
	if u.kind == "app" {
		return l.installApp(ctx, u.key, check)
	}
	if u.kind == "native" {
		return l.installNative(ctx, u.key, check)
	}
	if u.kind == "tools" {
		if check.Path != it.Path || check.Global != it.Global || check.Version != it.Version || !slices.Equal(check.Bundled, it.Bundled) {
			return blocked(it, "stale_plan")
		}
		if u.key == "rust" {
			return l.prepareRust(ctx, u, check)
		}
		if check.Action == "link" {
			return l.linkGlobal(ctx, u, check)
		}
	}
	if strings.HasPrefix(it.ID, "file:") {
		return l.applyFile(ctx, u, it, j)
	}
	if err := u.client.Apply(ctx, u.kind); err != nil {
		return failed(it, "mise_apply_failed")
	}
	after := l.inspectUnit(ctx, u)
	if u.kind == "tools" && after.Action == "link" && after.Global == it.Global {
		after = l.linkGlobal(ctx, u, after)
	}
	if after.Conflict != nil {
		return after
	}
	if after.State != "ready" {
		return failed(it, "verify_failed")
	}
	after.Action = it.Action
	return after
}

type journal struct {
	Machine     string         `json:"machine"`
	Environment string         `json:"environment,omitempty"`
	Toolset     string         `json:"toolset,omitempty"`
	Revision    string         `json:"revision"`
	PlanID      string         `json:"plan_id"`
	State       string         `json:"state"`
	At          string         `json:"at"`
	Item        string         `json:"item,omitempty"`
	Before      string         `json:"before,omitempty"`
	After       string         `json:"after,omitempty"`
	Switch      *versionSwitch `json:"version_switch,omitempty"`
}

func (j journal) ownsWrite(l *local, it Item) bool {
	if !strings.HasPrefix(it.ID, "file:") || !j.matches(l, it.ID) || j.After == "" || j.After == j.Before || j.After != l.fingerprints[it.ID] {
		return false
	}
	st, err := targetStamp(l.paths.Home, it.Path)
	return err == nil && st.fingerprint() == j.After
}

func (j journal) matches(l *local, id string) bool {
	return j.State == "running" && j.Item == id && j.Machine == l.snap.Machine && j.Revision == l.snap.Revision && j.Environment == l.snap.Environment && j.Toolset == l.cfg.Toolset
}
func pendingPath(p config.Paths) string { return filepath.Join(p.State, "environment", "pending.json") }

func (l *local) apply(ctx context.Context, r Report) (Report, error) {
	if hasConflict(r.Items) || l.miseProblem != "" || (l.feature != "" || len(l.switches) > 0) && r.State == "partial" && !r.HasApplicableChanges() {
		// Do not install tools solely for a feature known to be incompatible.
		return r, nil
	}
	mark := pendingPath(l.paths)
	history := filepath.Join(l.paths.State, "environment", "history.json")
	if err := checkMetadata(l.paths.State, history); err != nil {
		return r, err
	}
	var recent []journal
	if err := config.ReadJSON(history, &recent); err != nil && !os.IsNotExist(err) {
		return r, errors.New("corrupt apply history")
	}
	j := journal{Machine: r.Machine, Environment: l.snap.Environment, Toolset: l.cfg.Toolset, Revision: r.Revision, PlanID: r.PlanID, At: r.ObservedAt, State: "running"}
	failedPlugins := map[string]bool{}
	changed, recorded, switched := false, false, false
	for i, it := range r.Items {
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
		prev, interrupted := l.pending[it.ID]
		// Prepare all replacements together at the selection boundary. Until
		// then first-time installations can fail without changing active tools.
		if _, switching := l.switches[it.ID]; switching {
			continue
		}
		if id, plugin := strings.CutPrefix(it.ID, "feature:"); plugin && it.State == "pending" {
			for _, dep := range it.Requires {
				if failedPlugins[dep] {
					it = blocked(it, dependencies.Missing)
					failedPlugins["plugin:"+id] = true
					r.Items[i] = it
					break
				}
			}
		}
		if it.State == "pending" {
			changed = true
			j.Item = it.ID
			// Files and tool switches journal their exact targets after the
			// final precondition checks. Selection itself is an atomic write.
			switching := it.ID == selectionID && len(l.switches) > 0
			if !strings.HasPrefix(it.ID, "file:") && !switching {
				l.pending[it.ID] = j
				if err := writeMetadata(l.paths.State, mark, l.pending); err != nil {
					return r, err
				}
			}
			if switching {
				it = l.applySwitches(ctx, &r, it, j)
				switched = it.State == "ready"
				delete(l.pending, selectionID)
				recorded = true
			} else {
				it = l.applyItem(ctx, it, j)
			}
			if id, plugin := strings.CutPrefix(it.ID, "feature:"); plugin && it.State != "ready" {
				failedPlugins["plugin:"+id] = true
			}
			r.Items[i] = it
			if it.Conflict != nil {
				break
			}
			if name, tool := strings.CutPrefix(it.ID, "tool:"); tool {
				l.tools[name] = it
			}
			if it.State == "ready" {
				delete(l.pending, it.ID)
				recorded = true
			}
		} else if it.State == "ready" && interrupted && prev.matches(l, it.ID) {
			delete(l.pending, it.ID)
			recorded = true
		}
	}
	if switched {
		l.finishSwitches(ctx, &r)
	}
	if l.rustChange != nil {
		// The toolchain could be staged successfully while another tool
		// or the selection write failed. Its default was never committed.
		for i, it := range r.Items {
			if it.ID == "tool:rust" && it.State == "ready" {
				r.Items[i] = blocked(it, "version_change_aborted")
			}
		}
	}
	summarize(&r)
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	if changed {
		j.State = r.State
		j.Item = ""
		j.At = time.Now().UTC().Format(time.RFC3339)
		recent = append(recent, j)
		if len(recent) > 20 {
			recent = recent[len(recent)-20:]
		}
		if err := writeMetadata(l.paths.State, history, recent); err != nil {
			return r, err
		}
	}
	if recorded {
		if len(l.pending) == 0 {
			if err := os.Remove(mark); err != nil && !os.IsNotExist(err) {
				return r, err
			}
		} else if err := writeMetadata(l.paths.State, mark, l.pending); err != nil {
			return r, err
		}
	}
	return r, nil
}

func executeLocal(ctx context.Context, p config.Paths, bound Binding, s *Snapshot, c Settings, req Request) (Report, error) {
	if req.Picker != nil && (!req.AutoPick || len(c.Optional) > 0) {
		choice, err := c.pick(ctx, p, s.Machine, req.Picker)
		if err != nil {
			return Report{}, err
		}
		if choice.Only && choice.With == "" {
			return Report{}, errors.New("no package selected")
		}
		req.With, req.Only = choice.With, choice.Only
	}
	if req.With != "" {
		if err := c.checkOptions(req.With); err != nil {
			return Report{}, err
		}
	}
	if req.Action == "setup" && req.Yes {
		unlock, err := Lock(p)
		if err != nil {
			return Report{}, err
		}
		defer unlock()
		current, err := optionalBinding(p)
		if err != nil || current != bound {
			return Report{}, errors.New("environment binding changed, plan again")
		}
	}
	return runLocal(ctx, p, s, c, req, transition(p, bound, s))
}

// The caller holds the same environment lock for all writes, including
// source changes. A preview never runs the binding or install steps.
type bindingChange struct {
	before string
	save   func() error
}

func runLocal(ctx context.Context, p config.Paths, s *Snapshot, c Settings, req Request, change *bindingChange) (Report, error) {
	policy := c.Features
	var options []PackageOption
	if len(req.Select) > 0 {
		var err error
		c, options, err = c.projectChoices(req.Select)
		if err != nil {
			return Report{}, err
		}
	} else if req.Feature == "" && (len(c.Optional) != 0 || req.Only) {
		var err error
		c, options, err = c.packagesFor(req.With, req.Only)
		if err != nil {
			return Report{}, err
		}
	}
	work, err := os.MkdirTemp("", "dk-mise-")
	if err != nil {
		return Report{}, err
	}
	defer os.RemoveAll(work)
	l := local{paths: p, snap: s, cfg: c, work: work, feature: req.Feature, dkVersion: req.DKVersion, resolveCasks: req.Action != "status", apps: req.Apps}
	l.options, l.onlyPackages = options, req.Only
	l.policy, l.pluginOptions = policy, req.Plugin
	if req.install != nil {
		l.catalog = &req.install.catalog
		l.cfg.Features = map[string]Feature{req.Feature: req.install.root}
	}
	l.choices = req.Select
	if change != nil {
		l.sourceChange, l.sourceFingerprint = true, change.before
	}
	report, err := l.plan(ctx)
	if err != nil {
		return report, err
	}
	report.Action = req.Action
	if req.Action != "setup" || !req.Yes {
		return report, nil
	}
	if req.PlanID != "" && req.PlanID != report.PlanID {
		return report, fmt.Errorf("%w; run dk plan again", ErrPlanChanged)
	}
	if l.graphBlocked {
		return report, nil
	}
	if change != nil {
		if report.State == "partial" && !report.HasApplicableChanges() || ctx.Err() != nil {
			return report, ctx.Err()
		}
		if err := change.save(); err != nil {
			return report, err
		}
		report.Items[0].State = "ready"
	}
	return l.apply(ctx, report)
}
