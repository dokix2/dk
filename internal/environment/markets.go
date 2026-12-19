package environment

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/marketplace"
)

// A registration holds one validated index. Replacing this file never mutates
// the active plugin registry or a user's environment repository.
type registration struct {
	Schema   int               `json:"schema"`
	Alias    string            `json:"alias"`
	Source   string            `json:"source"`
	Index    marketplace.Index `json:"index"`
	Checksum string            `json:"checksum"`
}

func (r registration) digest() string { r.Checksum = ""; return digestJSON(r) }
func (r registration) owner() string  { return marketplace.Digest([]byte(r.Source)) }

type Market struct {
	Alias    string `json:"alias"`
	Name     string `json:"name"`
	Source   string `json:"source"`
	Count    int    `json:"plugins"`
	Checksum string `json:"checksum"`
}

func (r registration) summary() Market {
	return Market{r.Alias, r.Index.Name, r.Source, len(r.Index.Plugins), r.Checksum}
}

func marketPath(p config.Paths, alias string) string {
	return filepath.Join(p.Config, "marketplaces", alias+".json")
}

// Catalog composes the configured index providers with this user's local
// registrations. Only explicit mutations invoke a provider's Read method.
type Catalog struct {
	Paths     config.Paths
	Providers marketplace.Providers
}

func NewCatalog(p config.Paths) Catalog {
	return Catalog{Paths: p, Providers: marketplace.Sources(p.Home)}
}

func (c Catalog) registration(alias string) (registration, error) {
	p := c.Paths
	if !features.ValidID(alias) {
		return registration{}, errors.New("invalid marketplace alias")
	}
	path := marketPath(p, alias)
	if err := checkMetadata(p.Config, path); err != nil {
		return registration{}, err
	}
	var m registration
	if err := config.ReadJSON(path, &m); err != nil {
		if os.IsNotExist(err) {
			return registration{}, os.ErrNotExist
		}
		return registration{}, fmt.Errorf("cannot read saved marketplace %s", alias)
	}
	canonical, parseErr := c.Providers.Resolve(m.Source)
	local := marketplace.Local(m.Source)
	if m.Schema != Schema || m.Alias != alias || parseErr != nil || canonical != m.Source || m.Index.Validate(local) != nil || m.Checksum != m.digest() {
		return registration{}, fmt.Errorf("invalid saved marketplace %s", alias)
	}
	return m, nil
}

func marketAliases(p config.Paths, filter string) ([]string, error) {
	if filter != "" {
		if !features.ValidID(filter) {
			return nil, errors.New("invalid marketplace alias")
		}
		return []string{filter}, nil
	}
	probe := marketPath(p, ".probe")
	if err := checkMetadata(p.Config, probe); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Dir(probe))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var names []string
	for _, item := range entries {
		if alias, ok := strings.CutSuffix(item.Name(), ".json"); ok && features.ValidID(alias) {
			names = append(names, alias)
		}
	}
	slices.Sort(names)
	return names, nil
}

func (c Catalog) Markets() ([]Market, error) {
	p := c.Paths
	aliases, err := marketAliases(p, "")
	if err != nil {
		return nil, err
	}
	out := make([]Market, 0, len(aliases))
	for _, alias := range aliases {
		m, err := c.registration(alias)
		if err != nil {
			return nil, err
		}
		out = append(out, m.summary())
	}
	return out, nil
}

type Selection struct {
	Marketplace string             `json:"marketplace"`
	Source      string             `json:"source"`
	Plugin      marketplace.Plugin `json:"plugin"`
}

func (s Selection) Name() string  { return s.Marketplace + "/" + s.Plugin.ID }
func (s Selection) owner() string { return marketplace.Digest([]byte(s.Source)) }

func (c Catalog) Select(name string) (Selection, error) {
	p := c.Paths
	filter, id, qualified := strings.Cut(name, "/")
	if !qualified {
		id, filter = name, ""
	}
	if !features.ValidCommand(id) || qualified && !features.ValidID(filter) {
		return Selection{}, errors.New("expected [MARKETPLACE/]PLUGIN")
	}
	aliases, err := marketAliases(p, filter)
	if err != nil {
		return Selection{}, err
	}
	var match Selection
	var matches []string
	for _, alias := range aliases {
		m, e := c.registration(alias)
		if e != nil {
			return Selection{}, e
		}
		for _, plugin := range m.Index.Plugins {
			if plugin.ID == id {
				match = Selection{alias, m.Source, plugin}
				matches = append(matches, match.Name())
			}
		}
	}
	switch len(matches) {
	case 0:
		return Selection{}, errors.New("plugin not found, use dk plugin search")
	case 1:
		return match, nil
	default:
		return Selection{}, fmt.Errorf("ambiguous plugin, choose %s", strings.Join(matches, " or "))
	}
}

type Match struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Supported   bool   `json:"supported"`
	Installed   string `json:"installed,omitempty"`
	Conflict    bool   `json:"conflict,omitempty"`
}

func (c Catalog) Search(filter string, terms []string) ([]Match, error) {
	p := c.Paths
	aliases, err := marketAliases(p, filter)
	if err != nil {
		return nil, err
	}
	results := []Match{}
	for _, alias := range aliases {
		m, e := c.registration(alias)
		if e != nil {
			return nil, e
		}
		for _, plugin := range m.Index.Plugins {
			if !plugin.Matches(alias, m.Index.Name, terms) {
				continue
			}
			_, supported := plugin.Platforms[Platform]
			row := Match{Name: alias + "/" + plugin.ID, Version: plugin.Version, Description: plugin.Description, Supported: supported}
			st, e := Registry(p).Selected(plugin.ID)
			if e != nil {
				row.Conflict = true
			} else if st.Installed {
				exec, e := readExec(p, st.ID, st.Version, st.SHA256)
				if e != nil || exec.Owner != m.owner() {
					row.Conflict = true
				} else {
					row.Installed = st.Version
				}
			}
			results = append(results, row)
		}
	}
	slices.SortFunc(results, func(a, b Match) int { return strings.Compare(a.Name, b.Name) })
	return results, nil
}

type Installed struct {
	Capabilities *features.Capabilities `json:"capabilities,omitempty"`
	ID           string                 `json:"id"`
	Marketplace  string                 `json:"marketplace,omitempty"`
	Version      string                 `json:"version"`
	Previous     string                 `json:"previous,omitempty"`
}

func InstalledPlugins(p config.Paths) ([]Installed, error) {
	statuses, err := Registry(p).List()
	out := make([]Installed, 0, len(statuses))
	for _, s := range statuses {
		record, e := readExec(p, s.ID, s.Version, s.SHA256)
		if e != nil || record.info == nil {
			err = errors.New("invalid runtime records")
			continue
		}
		out = append(out, Installed{Capabilities: record.Capabilities, ID: s.ID, Marketplace: record.Marketplace, Version: s.Version, Previous: s.Previous})
	}
	return out, err
}
