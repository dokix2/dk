package rpcapi

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/marketplace"
)

type manifestInput struct {
	Path  string `json:"path"`
	Local bool   `json:"local"`
}
type buildInput struct {
	Name  string   `json:"name"`
	Files []string `json:"files"`
	Local bool     `json:"local"`
}
type searchInput struct {
	Marketplace string `json:"marketplace"`
	Query       string `json:"query"`
}
type nameInput struct {
	Name string `json:"name"`
}
type pluginInput struct {
	review
	nameInput
}
type installInput struct {
	pluginInput
	environment.PluginOptions
}
type pinInput struct {
	pluginInput
	Directory string `json:"directory"`
}
type marketInput struct {
	review
	Alias string `json:"alias"`
}
type addInput struct {
	marketInput
	Source string `json:"source"`
}
type refreshInput struct {
	marketInput
	All bool `json:"all"`
}

func object(name string, v any) map[string]any {
	return map[string]any{"schema": environment.Schema, name: v}
}

func (a *API) registerCatalog() {
	c := a.runtime.Catalog
	for _, kind := range []string{"marketplace", "plugin"} {
		read(a, kind+".validate", func(ctx context.Context, in manifestInput) (any, error) {
			label, _, err := marketplace.ValidateFile(kind, in.Path, in.Local)
			return object("valid", label), err
		})
	}
	read(a, "marketplace.build", func(ctx context.Context, in buildInput) (any, error) {
		if in.Name == "" || len(in.Files) == 0 || len(in.Files) > marketplace.MaxPlugins {
			return nil, invalid
		}
		data, err := marketplace.Build(in.Name, in.Files, in.Local)
		return json.RawMessage(data), err
	})
	read(a, "marketplace.list", func(context.Context, empty) (any, error) {
		items, err := c.Markets()
		return object("marketplaces", items), err
	})
	read(a, "marketplace.search", func(ctx context.Context, in searchInput) (any, error) {
		terms := strings.Fields(in.Query)
		if len(in.Query) > 2048 || len(terms) > 64 {
			return nil, invalid
		}
		items, err := c.Search(in.Marketplace, terms)
		return object("plugins", items), err
	})
	change(a, "marketplace.add", previewOrApply, func(ctx context.Context, in addInput, q environment.Request) (any, error) {
		if in.Alias == "" || in.Source == "" {
			return nil, invalid
		}
		return c.ChangeMarket(ctx, "add", in.Alias, in.Source, q)
	})
	change(a, "marketplace.remove", previewOrApply, func(ctx context.Context, in marketInput, q environment.Request) (any, error) {
		if in.Alias == "" {
			return nil, invalid
		}
		return c.ChangeMarket(ctx, "remove", in.Alias, "", q)
	})
	change(a, "marketplace.update", previewOrApply, func(ctx context.Context, in refreshInput, q environment.Request) (any, error) {
		if in.All == (in.Alias != "") {
			return nil, invalid
		}
		if !in.All {
			return c.ChangeMarket(ctx, "update", in.Alias, "", q)
		}
		report, err := c.RefreshAll(ctx, q)
		for i, entry := range report.Results {
			if entry.Action == "failed" {
				report.Results[i].Detail = "refresh_failed"
			}
		}
		return report, err
	})
	read(a, "plugin.info", func(ctx context.Context, in nameInput) (any, error) {
		if in.Name == "" {
			return nil, invalid
		}
		item, err := c.Select(in.Name)
		return object("selection", item), err
	})
	read(a, "plugin.why", func(ctx context.Context, in nameInput) (any, error) {
		if !environment.ValidFeatureName(in.Name) {
			return nil, invalid
		}
		return environment.WhyPlugin(a.runtime.Paths, in.Name)
	})
	read(a, "plugin.list", func(context.Context, empty) (any, error) {
		items, err := environment.InstalledPlugins(a.runtime.Paths)
		return object("plugins", items), err
	})
	read(a, "plugin.outdated", func(ctx context.Context, _ empty) (any, error) {
		items, err := c.OutdatedPlugins(ctx)
		return object("plugins", items), err
	})
	read(a, "feature.list", func(context.Context, empty) (any, error) {
		items, err := environment.Registry(a.runtime.Paths).List()
		if items == nil {
			items = []features.Status{}
		}
		v := object("features", items)
		if err != nil {
			v["reason"] = "invalid_records"
		}
		return v, nil
	})
	for _, op := range []string{"install", "update"} {
		change(a, "plugin."+op, previewOrApply, func(ctx context.Context, in installInput, q environment.Request) (any, error) {
			if in.Name == "" || in.PluginOptions.Validate() != nil {
				return nil, invalid
			}
			q.Plugin = in.PluginOptions
			return c.InstallPlugin(ctx, in.Name, op == "update", q)
		})
	}
	for _, op := range []string{"remove", "rollback"} {
		change(a, "plugin."+op, previewOrApply, func(ctx context.Context, in pluginInput, q environment.Request) (any, error) {
			if in.Name == "" {
				return nil, invalid
			}
			return environment.ChangeFeature(ctx, a.runtime.Paths, in.Name, op, q)
		})
	}
	for _, op := range []string{"pin", "unpin"} {
		change(a, "plugin."+op, previewOrApply, func(ctx context.Context, in pinInput, q environment.Request) (any, error) {
			if in.Name == "" {
				return nil, invalid
			}
			return c.PinPlugin(ctx, in.Name, in.Directory, op == "unpin", q)
		})
	}
}
