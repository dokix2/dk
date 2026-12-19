package environment

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/dependencies"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/platform"
	"github.com/dokix2/dk/internal/pluginspec"
	"github.com/dokix2/dk/internal/resources"
	wire "github.com/dokix2/dk/protocol/commandv1"
)

func Registry(p config.Paths) features.Registry {
	return features.Registry{Root: filepath.Join(p.Data, "features")}
}
func inspectFeatures(p config.Paths) []Item {
	statuses, err := Registry(p).List()
	var items []Item
	for _, s := range statuses {
		items = append(items, Item{ID: "feature:" + s.ID, State: "found", Via: "registry", Version: s.Version, Path: s.Path})
	}
	if err != nil {
		items = append(items, Item{ID: "registry", State: "unknown", Reason: "invalid_records"})
	}
	return items
}

func featureError(err error) string {
	switch {
	case errors.Is(err, features.ErrManifest):
		return "plugin_requirements_invalid"
	case errors.Is(err, features.ErrReleaseChanged):
		return dependencies.ReleaseConflict
	case errors.Is(err, features.ErrConflict):
		return "feature_conflict"
	case errors.Is(err, features.ErrIntegrity):
		return "checksum_failed"
	case errors.Is(err, features.ErrUnsupported):
		return "unsupported_platform_or_protocol"
	case errors.Is(err, features.ErrStalePlan):
		return "stale_plan"
	case errors.Is(err, os.ErrNotExist):
		return "artifact_missing"
	default:
		return "feature_unavailable"
	}
}
func matchVersion(have, want string) bool {
	if want == "" || want == "latest" {
		return true
	}
	have, want = strings.TrimPrefix(have, "v"), strings.TrimPrefix(want, "v")
	return have == want || strings.HasPrefix(have, want+".")
}
func checkDependencies(it Item, plan features.Plan, tools map[string]Item, applying bool) Item {
	for _, r := range plan.Requires {
		if r.Phase != "setup" && r.Phase != "run" {
			continue
		}
		dep := tools[r.Tool]
		if dep.State != "ready" && dep.State != "pending" {
			return blocked(it, "dependency_unavailable")
		}
		if dep.State == "pending" && applying {
			return blocked(it, "dependency_unavailable")
		}
		v := dep.Version
		if dep.State == "pending" {
			v = dep.Desired
		}
		if r.Version != "" && !matchVersion(v, r.Version) {
			return blocked(it, "dependency_version_conflict")
		}
	}
	return it
}

// Keep a separate record for each verified release so rollback restores its
// original tools, even if installing the replacement was interrupted.
type execution struct {
	Capabilities    *features.Capabilities   `json:"capabilities,omitempty"`
	Owner           string                   `json:"source_sha256,omitempty"`
	Marketplace     string                   `json:"marketplace,omitempty"`
	Manifest        string                   `json:"manifest_sha256,omitempty"`
	Version         string                   `json:"version"`
	SHA256          string                   `json:"sha256"`
	Paths           []string                 `json:"paths"`
	Versions        map[string]string        `json:"versions,omitempty"`
	RequiresPlugins []pluginspec.Requirement `json:"requires_plugins,omitempty"`
	EnabledOptional []string                 `json:"enabled_optional,omitempty"`
	PluginSources   map[string]string        `json:"plugin_sources,omitempty"`
}

func (f Feature) owner() string {
	if f.pin != nil {
		return f.pin.SourceSHA256
	}
	return ""
}
func (l *local) executionFor(plan features.Plan) execution {
	e := execFor(plan, l.tools)
	v := l.resolution.Releases[plan.ID]
	e.EnabledOptional = v.Enabled
	e.PluginSources = v.Providers
	if pin := l.cfg.Features[plan.ID].pin; pin != nil {
		e.Owner, e.Marketplace = pin.SourceSHA256, pin.Marketplace
	}
	return e
}

func execPath(p config.Paths, id, version string) string {
	return filepath.Join(p.Data, "environment", "binpaths", id, version+".json")
}
func execFor(plan features.Plan, tools map[string]Item) execution {
	e := execution{Version: plan.Version, SHA256: plan.SHA256, Manifest: plan.DeclarationSHA256, RequiresPlugins: plan.RequiresPlugins, Capabilities: plan.Capabilities}
	for _, r := range plan.Requires {
		if r.Phase != "run" {
			continue
		}
		dep := tools[r.Tool]
		// A native launcher may not exist yet. Record its stable path
		// after installation, when apply rechecks all dependencies.
		if dep.Via == "native" && dep.State == "pending" {
			continue
		}
		path := dep.Path
		pinned := r.Version != "" && r.Version != "latest" || dep.Desired != "" && dep.Desired != "latest"
		if pinned && filepath.IsAbs(path) && dep.Version != "" && slices.Contains(toolProbes, filepath.Base(path)) {
			if e.Versions == nil {
				e.Versions = make(map[string]string)
			}
			e.Versions[path] = strings.TrimPrefix(dep.Version, "v")
		}
		if filepath.IsAbs(path) && !slices.Contains(e.Paths, path) {
			e.Paths = append(e.Paths, path)
		}
	}
	return e
}
func executionEnv(ctx context.Context, p config.Paths, status features.Status, args ...string) ([]string, error) {
	rec, err := readExec(p, status.ID, status.Version, status.SHA256)
	if err != nil || rec.info == nil {
		return nil, errors.New("missing or inconsistent tool record; run dk setup for this feature")
	}
	// Check the release selected by the registry as well as initial routing.
	// The manager capability could have changed between the two.
	if rec.Capabilities.ManagerVersion() != 0 && resources.ManagerVerb(args) ||
		rec.Capabilities != nil && rec.Capabilities.Commands != nil && len(args) > 0 && args[0] == wire.Argument {
		return nil, ErrInvocation
	}
	if err := checkProviders(ctx, p, status.ID, rec.execution); err != nil {
		return nil, err
	}
	return ordinaryEnvironment(ctx, p, status, rec.execution)
}

func ordinaryEnvironment(ctx context.Context, p config.Paths, status features.Status, rec execution) ([]string, error) {
	env, err := runtimeEnv(ctx, p, rec)
	if err != nil {
		return nil, err
	}
	// A plugin may call another command through the very same dk binary.
	// Always replace inherited choices, including for nested invocations.
	executable, err := os.Executable()
	if err != nil || !filepath.IsAbs(executable) {
		return nil, errors.New("cannot resolve the running dk executable")
	}
	return commandEnvironment(p, env, executable, status, rec)
}

func runtimeEnv(ctx context.Context, p config.Paths, rec execution) ([]string, error) {
	for path, expected := range rec.Versions {
		observed := probeVersion(ctx, p.Home, filepath.Base(path), Item{Path: path})
		if observed.State != "found" || observed.Version != expected {
			return nil, errors.New("required runtime version changed; review dk plan before running this feature")
		}
	}
	dirs, err := orderedPaths(rec.Paths)
	if err != nil {
		return nil, err
	}
	if len(dirs) == 0 {
		return platform.EnvExcept("DK_CALL_PATH=", "DK_CALL_RELEASE=", "DK_EXECUTABLE=", "DK_ENABLED_OPTIONAL="), nil
	}
	if path := os.Getenv("PATH"); path != "" {
		dirs = append(dirs, path)
	}
	return append(platform.EnvExcept("PATH=", "DK_CALL_PATH=", "DK_CALL_RELEASE=", "DK_EXECUTABLE=", "DK_ENABLED_OPTIONAL="), "PATH="+strings.Join(dirs, ":")), nil
}

func CheckCommand(ctx context.Context, p config.Paths, id string, args ...string) error {
	if !ValidFeatureName(id) {
		return features.ErrNotInstalled
	}
	s, err := Registry(p).Inspect(id)
	if err != nil {
		return err
	}
	if !s.Installed {
		return features.ErrNotInstalled
	}
	_, err = executionEnv(ctx, p, s, args...)
	return err
}

func Dispatch(ctx context.Context, p config.Paths, id string, args []string, in io.Reader, out, errOut io.Writer) (int, error) {
	if !ValidFeatureName(id) {
		return 1, features.ErrNotInstalled
	}
	return Registry(p).RunPrepared(ctx, id, args, func(status features.Status) ([]string, error) {
		return executionEnv(ctx, p, status, args...)
	}, in, out, errOut)
}

// Order required directories so each selected executable wins over other
// tools of the same name. Reject cycles instead of silently using a different
// runtime (e.g. the Homebrew node next to a required Git executable).
func orderedPaths(paths []string) ([]string, error) {
	pending := map[string][]string{}
	for _, path := range paths {
		if !filepath.IsAbs(path) || strings.Contains(path, ":") {
			return nil, errors.New("invalid feature executable path")
		}
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() || st.Mode()&0111 == 0 {
			return nil, errors.New("required tool unavailable; review dk plan")
		}
		dir := filepath.Dir(path)
		pending[dir] = append(pending[dir], filepath.Base(path))
	}
	var dirs []string
	for len(pending) > 0 {
		added := false
		for _, dir := range sortedKeys(pending) {
			shadows := false
			for other, names := range pending {
				if other == dir {
					continue
				}
				for _, name := range names {
					st, err := os.Stat(filepath.Join(dir, name))
					if err == nil && st.Mode().IsRegular() && st.Mode()&0111 != 0 {
						shadows = true
						break
					}
				}
				if shadows {
					break
				}
			}
			if !shadows {
				dirs = append(dirs, dir)
				delete(pending, dir)
				added = true
			}
		}
		if !added {
			return nil, errors.New("required executables shadow each other")
		}
	}
	return dirs, nil
}

func Rollback(ctx context.Context, p config.Paths, name string) (features.Status, error) {
	r, err := ChangeFeature(ctx, p, name, "rollback", Request{Yes: true})
	if err != nil {
		return features.Status{}, err
	}
	if r.Active == nil {
		return features.Status{}, dependencyError(dependencies.Issue{Reason: r.Reason, Path: r.DependencyPath})
	}
	return *r.Active, nil
}

// RemoveFeature detaches only verified binaries and their executable records.
// Feature data, scheduled jobs and configuration remain the caller's responsibility.
func RemoveFeature(p config.Paths, s features.Status) error {
	if !ValidFeatureName(s.ID) || !s.Installed {
		return errors.New("invalid or uninstalled feature")
	}
	unlock, err := Lock(p)
	if err != nil {
		return err
	}
	defer unlock()
	if r := reviewFeatureChange(context.Background(), p, s, "remove"); r.State == "blocked" {
		return dependencyError(dependencies.Issue{Reason: r.Reason, Path: r.DependencyPath})
	}
	return removeLocked(p, s)
}

func removeLocked(p config.Paths, s features.Status) error {
	current, err := readExec(p, s.ID, s.Version, s.SHA256)
	if err != nil {
		return err
	}
	var previous execEntry
	if s.Previous != "" {
		previous, err = readExec(p, s.ID, s.Previous, s.PreviousSHA256)
		if err != nil {
			return err
		}
	}
	if err = Registry(p).Remove(s); err != nil {
		return err
	}
	return errors.Join(current.remove(p, s.ID), previous.remove(p, s.ID))
}
