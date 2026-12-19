package environment

import (
	"context"
	"errors"
	"fmt"

	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/marketplace"
)

// Descriptions and keywords may change. A published release's artifacts and
// requirements may not be silently replaced by a subsequent index refresh.
func checkRelease(old, next marketplace.Plugin) error {
	switch features.CompareVersions(next.Version, old.Version) {
	case -1:
		return fmt.Errorf("%s: refusing a marketplace downgrade from %s to %s", old.ID, old.Version, next.Version)
	case 0:
		if digestJSON(old.Manifest) != digestJSON(next.Manifest) {
			return fmt.Errorf("%s: release metadata changed without a version increase", old.ID)
		}
	}
	return nil
}

func checkReleases(old, next marketplace.Index) error {
	known := map[string]marketplace.Plugin{}
	for _, plugin := range old.Plugins {
		known[plugin.ID] = plugin
	}
	for _, plugin := range next.Plugins {
		if prev, ok := known[plugin.ID]; ok {
			if err := checkRelease(prev, plugin); err != nil {
				return err
			}
		}
	}
	return nil
}

type PluginUpdate struct {
	Name      string `json:"name"`
	Installed string `json:"installed"`
	Available string `json:"available,omitempty"`
	Pinned    string `json:"pinned,omitempty"`
	State     string `json:"state"`
}

// OutdatedPlugins only examines local registrations. Version information is
// advisory, never used as a substitute for install-time verification.
func (c Catalog) OutdatedPlugins(ctx context.Context) ([]PluginUpdate, error) {
	p := c.Paths
	aliases, err := marketAliases(p, "")
	if err != nil {
		return nil, err
	}
	type candidate struct {
		alias  string
		plugin marketplace.Plugin
	}
	index := map[string]candidate{}
	for _, alias := range aliases {
		m, e := c.registration(alias)
		if e != nil {
			return nil, e
		}
		for _, plugin := range m.Index.Plugins {
			index[m.owner()+"/"+plugin.ID] = candidate{alias, plugin}
		}
	}
	b, err := optionalBinding(p)
	if err != nil {
		return nil, err
	}
	var cfg Settings
	if b.Schema != 0 {
		s, e := OpenSnapshot(ctx, p, b, "")
		if e != nil {
			return nil, e
		}
		defer s.Close()
		cfg, e = Load(s)
		if e != nil {
			return nil, e
		}
	}
	items, err := Registry(p).List()
	if err != nil {
		return nil, errors.New("cannot verify installed plugins")
	}
	updates := []PluginUpdate{}
	for _, item := range items {
		record, e := readExec(p, item.ID, item.Version, item.SHA256)
		if e != nil || record.info == nil {
			return nil, errors.New("invalid installed plugin record")
		}
		if record.Owner == "" {
			continue
		}
		row := PluginUpdate{Name: record.Marketplace + "/" + item.ID, Installed: item.Version}
		hit, ok := index[record.Owner+"/"+item.ID]
		if !ok {
			row.State = "not_in_index"
		} else {
			row.Name = hit.alias + "/" + item.ID
			row.Available = hit.plugin.Version
			f, managed := cfg.Features[item.ID]
			if managed {
				row.Pinned = f.Version
			}
			_, supported := hit.plugin.Platforms[Platform]
			order := features.CompareVersions(row.Available, item.Version)
			switch {
			case order == 0 && digestJSON(hit.plugin.Manifest) != record.Manifest:
				row.State = "release_conflict"
			case order == 0:
				continue
			case !supported:
				row.State = "unsupported"
			case order < 0:
				row.State = "newer_installed"
			case managed && f.pin != nil && f.owner() == record.Owner && f.Version == row.Available:
				row.State = "setup"
			case managed && f.pin != nil && f.owner() == record.Owner:
				row.State = "pinned"
			case managed:
				row.State = "environment_managed"
			default:
				row.State = "update"
			}
		}
		updates = append(updates, row)
	}
	return updates, ctx.Err()
}
