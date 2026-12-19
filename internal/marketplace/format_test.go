package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/pluginspec"
)

func validPlugin() Plugin {
	return Plugin{Schema: Schema, Description: "Find documents", Keywords: []string{"Search"}, Manifest: features.Manifest{
		ID: "find-docs", Version: "v1.2.3", Protocol: features.Protocol,
		Platforms: map[string]features.Artifact{"linux-amd64": {Source: "https://example.invalid/docs", SHA256: strings.Repeat("a", 64)}},
		Requires:  []features.Requirement{{Tool: "node", Phase: "run", Version: "24"}},
	}}
}

func TestDependencySchemas(t *testing.T) {
	v2 := validPlugin()
	v2.Schema = 2
	v2.RequiresPlugins = []pluginspec.Requirement{{ID: "wiki", From: "self", Exact: "1.0.0"}}
	leaf := validPlugin()
	leaf.ID = "wiki"
	index := Index{Schema: 2, Name: "Dependencies", Plugins: []Plugin{v2, leaf}}
	if err := index.Validate(false); err != nil {
		t.Fatal(err)
	}
	index.Schema = 1
	if err := index.Validate(false); err == nil {
		t.Fatal("v1 reader can lose declarations")
	}
	raw, err := json.Marshal(v2)
	if err != nil {
		t.Fatal(err)
	}
	good := string(raw)
	for _, tc := range []struct{ before, after string }{
		{`"schema":2`, `"schema":1`},
		{`"requires_plugins"`, `"requires_Plugins"`},
		{`"requires_plugins"`, `"requires_plugins":[],"requires_plugins"`},
		{`"exact":"1.0.0"`, `"exact":"1.0.0","exact":"2.0.0"`},
		{`"exact":"1.0.0"`, `"exact":null`},
		{`"from":"self"`, `"from":"unknown"`},
		{`"id":"wiki"`, `"id":"find-docs"`},
		{`"from":"self"`, `"from":"self","other":1`},
		{`"exact":"1.0.0"`, `"min":"1.2.0","before":"1.1.0"`},
	} {
		bad := strings.Replace(good, tc.before, tc.after, 1)
		var v Plugin
		if bad == good || Decode([]byte(bad), &v) == nil && v.Validate(false) == nil {
			t.Fatal(tc)
		}
	}
	v2.RequiresPlugins = []pluginspec.Requirement{}
	if raw, err = json.Marshal(v2); err != nil || !strings.Contains(string(raw), `"requires_plugins":[]`) {
		t.Fatal(string(raw), err)
	}
}
func TestPluginValidation(t *testing.T) {
	p := validPlugin()
	if err := p.Validate(false); err != nil {
		t.Fatal(err)
	}
	if !p.Matches("demo", "My tools", []string{"DEMO/find", "document", "tools", "seARCH"}) {
		t.Fatal("expected match")
	}
	for label, mutate := range map[string]func(*Plugin){
		"schema":         func(p *Plugin) { p.Schema = 2 },
		"name":           func(p *Plugin) { p.ID = "plugin" },
		"version":        func(p *Plugin) { p.Version = "^2.0.0" },
		"protocol":       func(p *Plugin) { p.Protocol = 2 },
		"description":    func(p *Plugin) { p.Description = "hidden\u202e" },
		"keywords":       func(p *Plugin) { p.Keywords = []string{"one", "ONE"} },
		"platforms":      func(p *Plugin) { p.Platforms = nil },
		"other platform": func(p *Plugin) { p.Platforms["linux-arm64"] = features.Artifact{} },
		"platform name":  func(p *Plugin) { p.Platforms["invalid"] = p.Platforms["linux-amd64"] },
		"requirement":    func(p *Plugin) { p.Requires[0].Phase = "postinstall" },
		"tool":           func(p *Plugin) { p.Requires[0].Tool = "bad;true" },
		"range":          func(p *Plugin) { p.Requires[0].Version = "<=24" },
		"duplicate":      func(p *Plugin) { p.Requires = append(p.Requires, p.Requires[0]) },
	} {
		t.Run(label, func(t *testing.T) {
			p := validPlugin()
			mutate(&p)
			if p.Validate(true) == nil {
				t.Error("accepted invalid plugin")
			}
		})
	}
}
func TestInvalidArtifacts(t *testing.T) {
	for _, src := range []string{"../secret", "/bin/sh", "a/../b", "file:///path", "https://secret@host.invalid/bin", "https://host.invalid/a?key=token", "https://host.invalid/a#token", "github-release:example/repo/tag/*.zip", "https://x.invalid/a b", "http://example.invalid/a", "local\\file"} {
		p := validPlugin()
		p.Platforms["darwin-arm64"] = features.Artifact{Source: src, SHA256: strings.Repeat("a", 64)}
		if p.Validate(true) == nil {
			t.Fatal("accepted unsafe artifact")
		}
	}
}
func TestStrictJSON(t *testing.T) {
	for _, raw := range []string{
		`{"schema":1,"name":"x","plugins":null}`,
		`{"schema":1,"name":"x","Name":"y","plugins":[]}`,
		`{"schema":1,"name":"x","na\u006de":"y","plugins":[]}`,
		`{"schema":1,"name":"x","plugins":[],"postinstall":"command"}`,
		`{"schema":1,"name":"x","plugins":[{"platforms":{"a":{},"a":{}}}]}`,
		`{"schema":1,"name":"x","plugins":[]} true`,
		`{"schema":1}` + strings.Repeat(" ", MaxBytes), strings.Repeat("[", 14) + strings.Repeat("]", 14), "{", "\xff",
	} {
		var m Index
		if Decode([]byte(raw), &m) == nil {
			t.Error("accepted malformed or ambiguous document")
		}
	}
}

type stubProvider struct {
	raw     []byte
	calls   int
	failure error
}

func (s *stubProvider) Parse(source string) (string, bool, error) {
	return source, source == "other:org/repo", nil
}
func (s *stubProvider) Read(ctx context.Context, _ string) ([]byte, error) {
	s.calls++
	return s.raw, s.failure
}

func TestCustomProviderCannotBypassValidation(t *testing.T) {
	fake := &stubProvider{}
	sources := Providers{fake}
	id, err := sources.Resolve("other:org/repo")
	if err != nil || fake.calls != 0 {
		t.Fatal("resolving a source should not fetch it")
	}
	p := validPlugin()
	index := Index{Schema: Schema, Name: "Other market", Plugins: []Plugin{p}}
	fake.raw, _ = json.Marshal(index)
	got, err := sources.Load(t.Context(), id)
	if err != nil || got.Name != index.Name || fake.calls != 1 {
		t.Fatal(got, err)
	}
	p.Platforms["linux-amd64"] = features.Artifact{Source: "local", SHA256: strings.Repeat("b", 64)}
	fake.raw, _ = json.Marshal(index)
	if _, err = sources.Load(t.Context(), id); err == nil {
		t.Fatal("remote provider allowed a local path")
	}
	fake.failure = errors.New("offline")
	if _, err = sources.Load(t.Context(), id); !errors.Is(err, fake.failure) {
		t.Fatal(err)
	}
}

func TestIndexLimitsAndLinks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "index.json")
	if err := os.WriteFile(path, make([]byte, MaxBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(path); err == nil {
		t.Fatal("oversized file")
	}
	if err := os.WriteFile(path, []byte(`{"schema":1,"name":"example","plugins":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "linked.json")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(link); err == nil {
		t.Fatal("symlink accepted")
	}
	if _, err := Sources(dir).Load(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if _, err := Build("test", make([]string, MaxPlugins+1), false); err == nil {
		t.Fatal("too many plugins")
	}
}
