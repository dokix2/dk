package environment

import (
	"errors"
	"path/filepath"
	"slices"

	"github.com/dokix2/dk/internal/dependencies"
	"github.com/dokix2/dk/internal/marketplace"
)

func (p pluginPin) release() dependencies.Release {
	return dependencies.Release{ManagerProtocol: p.Plugin.Capabilities.ManagerVersion(), Version: p.Plugin.Version, Source: p.SourceSHA256, Manifest: digestJSON(p.Plugin.Manifest), Requirements: p.Plugin.RequiresPlugins}
}

func (s Selection) managed() Feature {
	f := s.pin().managed()
	if marketplace.Local(s.Source) {
		f.localDir = filepath.Dir(s.Source)
	}
	return f
}

// Keep delivery metadata outside the pure version resolver. A candidate is
// bound to its canonical publisher, never just to a reusable display alias.
type pluginCandidates struct {
	dependencies.Candidates
	features map[string]map[string]Feature
}

func candidatesFor(policy map[string]Feature) pluginCandidates {
	c := pluginCandidates{Candidates: dependencies.Candidates{
		Pins: dependencies.Snapshot{}, ReadOnly: map[string]bool{}, Markets: map[string]map[string]dependencies.Release{},
	}, features: map[string]map[string]Feature{}}
	for id, f := range policy {
		if f.pin != nil {
			c.Pins[id] = f.pin.release()
		} else {
			c.ReadOnly[id] = true
		}
	}
	return c
}

// Use only saved snapshots. No provider.Read, search of historical versions,
// or implicit marketplace refresh is permitted during a plan.
func (c *pluginCandidates) addSaved(catalog Catalog) error {
	aliases, err := marketAliases(catalog.Paths, "")
	if err != nil {
		return err
	}
	for _, alias := range aliases {
		m, err := catalog.registration(alias)
		if err != nil {
			return err
		}
		owner := m.owner()
		for _, p := range m.Index.Plugins {
			f := Selection{Marketplace: alias, Source: m.Source, Plugin: p}.managed()
			if c.Markets[p.ID] == nil {
				c.Markets[p.ID] = map[string]dependencies.Release{}
				c.features[p.ID] = map[string]Feature{}
			}
			v := f.pin.release()
			if previous, ok := c.Markets[p.ID][owner]; ok {
				if !previous.Same(v) {
					return errors.New("conflicting saved releases for the same publisher, refresh the marketplaces")
				}
				continue
			}
			c.Markets[p.ID][owner] = v
			c.features[p.ID][owner] = f
		}
	}
	return nil
}

func (c pluginCandidates) names(id string) []string {
	names := []string{}
	for _, f := range c.features[id] {
		names = append(names, f.pin.Marketplace+"/"+id)
	}
	slices.Sort(names)
	return names
}

func (l *local) resolvePlugins(active, roots dependencies.Snapshot) (pluginCandidates, error) {
	options := l.pluginOptions
	catalog := NewCatalog(l.paths)
	if l.catalog != nil {
		catalog = *l.catalog
	}
	intent := dependencies.Intent{Targets: roots, Consumers: l.consumers, Sources: map[string]string{}}
	if options.EnabledOptional != nil {
		intent.Optional = map[string][]string{l.feature: options.EnabledOptional}
	}
	for _, source := range options.Sources {
		id, alias := source.ID, source.Marketplace
		m, err := catalog.registration(alias)
		if err != nil {
			return pluginCandidates{}, errors.New("expected a registered marketplace for " + id)
		}
		intent.Sources[id] = m.owner()
	}
	c := candidatesFor(l.policy)
	l.resolution = dependencies.Plan(active, intent, c.Candidates)
	// No need to scan unrelated catalogs when pins and installed versions
	// already satisfy the request, even if a former market is no longer saved.
	for id, issue := range l.resolution.Issues {
		if _, root := roots[id]; root || c.ReadOnly[id] || c.Pins[id].Version != "" {
			continue
		}
		if issue.Reason == dependencies.Missing || issue.Reason == dependencies.VersionConflict {
			if err := c.addSaved(catalog); err != nil {
				return c, err
			}
			l.resolution = dependencies.Plan(active, intent, c.Candidates)
			break
		}
	}
	l.fingerprints["plugin:request"] = digestJSON([]any{intent.Sources, l.resolution.Releases, l.resolution.Issues})
	return c, nil
}
