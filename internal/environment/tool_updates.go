package environment

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/platform"
)

// ToolVersionSource only observes releases. It cannot change a tool request,
// edit a lockfile or install anything through this interface.
type ToolVersionSource interface {
	Outdated(context.Context) (map[string]mise.Update, error)
}

type ToolUpdate struct {
	Name      string `json:"name"`
	Requested string `json:"requested"`
	Locked    string `json:"locked,omitempty"`
	Current   string `json:"current,omitempty"`
	Latest    string `json:"latest"`
}

func toolUpdates(ctx context.Context, provider ToolVersionSource, requests, locks map[string]string) ([]ToolUpdate, error) {
	rows, err := provider.Outdated(ctx)
	if err != nil {
		return nil, err
	}
	result := []ToolUpdate{}
	for _, name := range sortedKeys(requests) {
		item, ok := rows[name]
		if !ok {
			continue
		}
		if item.Name != name || !versionID.MatchString(item.Latest) || item.Current != "" && !versionID.MatchString(item.Current) {
			return nil, errors.New("unrecognized tool version response")
		}
		result = append(result, ToolUpdate{Name: name, Requested: requests[name], Locked: locks[name], Current: item.Current, Latest: item.Latest})
	}
	return result, ctx.Err()
}

// Project just the requested tools. Never run mise in the original checkout,
// or pass the entire environment (including files or remote inventory) to it.
func OutdatedTools(ctx context.Context, p config.Paths, filter string) ([]ToolUpdate, error) {
	b, err := ReadBinding(p)
	if err != nil {
		return nil, err
	}
	s, err := OpenSnapshot(ctx, p, b, "")
	if err != nil {
		return nil, err
	}
	defer s.Close()
	cfg, err := Load(s)
	if err != nil {
		return nil, err
	}
	if filter != "" && cfg.Native[filter] != "" {
		return nil, errors.New("this native CLI manages its own updates. Use dk status to inspect the installed version")
	}
	if filter != "" && cfg.Mise.Tools[filter] == "" && cfg.Mise.Tools["npm:"+filter] != "" {
		filter = "npm:" + filter
	}
	if filter != "" && cfg.Mise.Tools[filter] == "" {
		return nil, errors.New("tool is not declared in this environment")
	}
	if len(cfg.Mise.Tools) == 0 {
		return []ToolUpdate{}, nil
	}
	dir, err := os.MkdirTemp("", "dk-versions-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	client := mise.Client{Bin: platform.Lookup(p.Home, "mise"), Dir: dir, Home: p.Home}
	if _, err = client.Check(ctx); err != nil {
		return nil, err
	}
	projection := MiseConfig{Tools: map[string]string{}, ToolAlias: map[string]string{}}
	base := s.Root
	if cfg.Toolset != "" {
		base = filepath.Join(base, "toolsets", cfg.Toolset)
	}
	lock, err := os.ReadFile(filepath.Join(base, "mise.lock"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	requests, locks := map[string]string{}, map[string]string{}
	npm := map[string]mise.Projection{}
	for name, want := range cfg.Mise.Tools {
		if filter != "" && name != filter {
			continue
		}
		requests[name] = want
		backend := cfg.Mise.ToolAlias[name]
		if backend != "" {
			projection.ToolAlias[name] = backend
		}
		if lock != nil {
			pin, e := mise.NarrowLock(lock, name, want, backend)
			if e != nil || !matchVersion(pin.Version, want) {
				return nil, errors.New("lock mismatch, review mise.lock")
			}
			locks[name], want = pin.Version, pin.Version
			if pin.NPMDigest != "" {
				npm[name] = mise.Projection{Version: pin.Version, NPMDigest: pin.NPMDigest}
			}
		}
		projection.Tools[name] = want
	}
	if len(npm) != 0 {
		if err = client.WriteNPMIdentities(npm); err != nil {
			return nil, err
		}
	}
	data, err := toml.Marshal(projection)
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(dir, "mise.toml"), data, 0600); err != nil {
		return nil, err
	}
	return toolUpdates(ctx, client, requests, locks)
}
