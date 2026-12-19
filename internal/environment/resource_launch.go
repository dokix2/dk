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
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/platform"
	"github.com/dokix2/dk/internal/resources"
	wire "github.com/dokix2/dk/protocol/resourcev1"
)

var errBinding = errors.New("inactive or unverified resource command")

// Resolve the approved path without executing the registered server. For
// selected tools the host owns version switches. For external tools use only
// the absolute path that was reviewed, never the invocation's project PATH.
type resourceTool struct {
	exe string
	env []string
}

func resolveResourceTool(ctx context.Context, p config.Paths, r resources.Record, req wire.Tool) (resourceTool, error) {
	path := r.Runtimes[req.Tool]
	var resolved resourceTool
	if path == "selected" {
		sel, err := readSelection(p)
		if err != nil || sel.Tools[req.Tool].Version == "" || !matchVersion(sel.Tools[req.Tool].Version, req.Version) {
			return resolved, errBinding
		}
		_, err = withTool(ctx, p, req.Tool, func(exe string, env []string) (int, error) { resolved = resourceTool{exe, env}; return 0, nil })
		if err != nil {
			return resolved, errBinding
		}
	} else {
		if !filepath.IsAbs(path) || filepath.Base(path) != req.Tool || strings.Contains(path, "/shims/") {
			return resolved, errBinding
		}
		if req.Version != "" && req.Version != "latest" {
			if !slices.Contains(toolProbes, req.Tool) {
				return resolved, errBinding
			}
			got := probeVersion(ctx, p.Home, req.Tool, Item{Path: path})
			if got.State != "found" || !matchVersion(got.Version, req.Version) {
				return resolved, errBinding
			}
		}
		resolved = resourceTool{path, platform.EnvExcept("DK_CALL_PATH=", "DK_EXECUTABLE=", "DK_CALL_RELEASE=", "DK_ENABLED_OPTIONAL=")}
	}
	st, err := os.Stat(resolved.exe)
	if err != nil || !st.Mode().IsRegular() || st.Mode()&0111 == 0 {
		return resolved, errBinding
	}
	return resolved, nil
}

func verifyResource(ctx context.Context, p config.Paths, r resources.Record) error {
	if !r.Valid() {
		return resources.ErrState
	}
	v := r.Consumer(true)
	root := execution{RequiresPlugins: v.Requirements, EnabledOptional: v.Enabled, PluginSources: v.Providers, Version: v.Version, Manifest: v.Manifest}
	if err := checkProviders(ctx, p, r.ID(), root); err != nil {
		return err
	}
	if cmd := r.Link.Definition.Launch; cmd != nil && cmd.Plugin != "" {
		if reserved, e := ResourceCommand(p, cmd.Plugin, cmd.Args); reserved || e != nil {
			return errBinding
		}
	}
	for _, tool := range r.Link.Definition.Tools {
		if _, err := resolveResourceTool(ctx, p, r, tool); err != nil {
			return err
		}
	}
	return nil
}

func activeReference(p config.Paths, ref string) (resources.Record, error) {
	var r resources.Record
	if !resources.ValidDigest(ref) || CheckOrigin("manage") != nil {
		return r, errBinding
	}
	state, err := loadResources(p)
	if err != nil {
		return r, errBinding
	}
	for id, rec := range state.Active {
		if rec.Link.Reference != ref {
			continue
		}
		_, pending := state.Pending[id]
		if r.Link.Reference != "" || pending || rec.Link.Definition.Launch == nil {
			return r, errBinding
		}
		r = rec
	}
	if r.Link.Reference == "" || bindLaunch(&r) != nil || r.Link.Reference != ref {
		return r, errBinding
	}
	return r, nil
}

// InvokeResource is a stream boundary. No catalog, managed item source or
// manager is consulted. The caller can supply only the binding reference.
func InvokeResource(ctx context.Context, p config.Paths, ref string, in io.Reader, out, errOut io.Writer) (int, error) {
	r, err := activeReference(p, ref)
	if err != nil || verifyResource(ctx, p, r) != nil {
		return 1, errBinding
	}
	launch := r.Link.Definition.Launch
	if launch.Plugin != "" {
		// Verify the selected provider again against the *pinned* status in
		// WithVerified, so a concurrent update cannot bypass the approved range.
		return Registry(p).WithVerified(ctx, launch.Plugin, func(st features.Status) ([]string, error) {
			entry, e := readExec(p, st.ID, st.Version, st.SHA256)
			if e != nil || entry.info == nil || entry.Owner != r.Providers[st.ID] {
				return nil, errBinding
			}
			for _, dep := range r.Consumer(false).Selected() {
				if dep.ID == st.ID && dep.Matches(st.Version) {
					return executionEnv(ctx, p, st, launch.Args...)
				}
			}
			return nil, errBinding
		}, func(exe string, env []string) (int, error) {
			return platform.ScopedStreams(ctx, exe, launch.Args, env, in, out, errOut)
		})
	}
	for _, req := range r.Link.Definition.Tools {
		if req.Tool != launch.Tool {
			continue
		}
		tool, e := resolveResourceTool(ctx, p, r, req)
		if e != nil {
			return 1, e
		}
		// Ordinary tools do not acquire plugin call permissions.
		return platform.ScopedStreams(ctx, tool.exe, launch.Args, append(tool.env, "DK_CALL_PATH="+managerPath), in, out, errOut)
	}
	return 1, errBinding
}
