package environment

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/marketplace"
)

type exampleProvider struct{ reads int }

func (*exampleProvider) Parse(id string) (string, bool, error) { return id, id == "example:tools", nil }
func (p *exampleProvider) Read(context.Context, string) ([]byte, error) {
	p.reads++
	return json.Marshal(marketplace.Index{Schema: 1, Name: "Independent", Plugins: []marketplace.Plugin{{
		Schema: 1, Description: "Test publishing", Manifest: features.Manifest{ID: "demo", Protocol: 1, Version: "1.0.0", Platforms: map[string]features.Artifact{
			Platform: {Source: "https://example.invalid/demo", SHA256: strings.Repeat("b", 64)},
		}},
	}}})
}

func TestProviderCanBeRegisteredWithoutChangingSelection(t *testing.T) {
	f := newFixture(t)
	provider := new(exampleProvider)
	c := Catalog{Paths: f.p, Providers: marketplace.Providers{provider}}
	change, err := c.ChangeMarket(t.Context(), "add", "test", "example:tools", Request{Yes: true})
	if err != nil || !change.Applied {
		t.Fatal(err)
	}
	rows, err := c.Search("", []string{"test", "publishing"})
	if err != nil || len(rows) != 1 || rows[0].Name != "test/demo" {
		t.Fatal(rows, err)
	}
	sel, err := c.Select("demo")
	if err != nil || sel.Source != "example:tools" {
		t.Fatal(sel, err)
	}
	report, err := c.InstallPlugin(t.Context(), "test/demo", false, Request{})
	if err != nil || report.State != "changes" || provider.reads != 1 {
		t.Fatal(report, err, provider.reads)
	}
}

type exampleVersions struct {
	rows map[string]mise.Update
	err  error
}

func (e exampleVersions) Outdated(context.Context) (map[string]mise.Update, error) {
	return e.rows, e.err
}

func TestToolUpdateBoundary(t *testing.T) {
	requests := map[string]string{"node": "24"}
	failure := errors.New("cannot contact registry")
	if _, err := toolUpdates(t.Context(), exampleVersions{err: failure}, requests, nil); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	provider := exampleVersions{rows: map[string]mise.Update{"node": {Name: "node", Current: "24.1.0", Latest: "26.2.0"}, "ruby": {Name: "ruby", Current: "3.2.0", Latest: "3.4.0"}}}
	rows, err := toolUpdates(t.Context(), provider, requests, map[string]string{"node": "24.1.0"})
	if err != nil || len(rows) != 1 || rows[0].Name != "node" || rows[0].Locked != rows[0].Current {
		t.Fatal(rows, err)
	}
	provider.rows["node"] = mise.Update{Name: "node", Latest: "bad\nvalue"}
	if _, err = toolUpdates(t.Context(), provider, requests, nil); err == nil {
		t.Fatal("accepted an invalid version")
	}
}
