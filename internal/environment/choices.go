package environment

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/dependencies"
	"github.com/dokix2/dk/internal/pluginspec"
)

// Choices describes declared resources, never an inventory of the user's
// computer. A controller can draw the initial menu without contacting a host.
type Choices struct {
	Schema   int              `json:"schema"`
	Revision string           `json:"revision"`
	Local    string           `json:"local"`
	Machines []MachineChoices `json:"machines"`
}

type MachineChoices struct {
	Name  string   `json:"name"`
	Items []Choice `json:"items"`
}

type Choice struct {
	CLIPackages map[string]string `json:"cli_packages,omitempty"`
	ID          string            `json:"id"`
	Group       string            `json:"group"`
	Label       string            `json:"label"`
	Version     string            `json:"version,omitempty"`
	Installer   string            `json:"installer,omitempty"`
}

func machineNames(c Settings, local string) []string {
	names := sortedKeys(c.Mise.Bootstrap.Remote.Hosts)
	if !slices.Contains(names, local) {
		names = append(names, local)
		slices.Sort(names)
	}
	return names
}

func SetupChoices(ctx context.Context, p config.Paths) (Choices, error) {
	b, err := ReadBinding(p)
	if err != nil {
		return Choices{}, err
	}
	s, err := OpenSnapshot(ctx, p, b, "")
	if err != nil {
		return Choices{}, err
	}
	defer s.Close()
	c, err := Load(s)
	if err != nil {
		return Choices{}, err
	}
	result := Choices{Schema: Schema, Revision: s.Revision, Local: b.Machine}
	for _, name := range machineNames(c, b.Machine) {
		if err := ctx.Err(); err != nil {
			return Choices{}, err
		}
		profile := c
		if name != b.Machine {
			view := *s
			view.Machine = name
			profile, err = Load(&view)
			if err != nil {
				return Choices{}, fmt.Errorf("cannot read profile for %s: %w", name, err)
			}
		}
		result.Machines = append(result.Machines, MachineChoices{Name: name, Items: profile.choices()})
	}
	return result, nil
}

func (c Settings) choices() []Choice {
	items := []Choice{}
	for _, k := range sortedKeys(c.Mise.Tools) {
		items = append(items, Choice{ID: "tool:" + k, Group: "tools", Label: k, Version: c.Mise.Tools[k]})
	}
	for _, k := range sortedKeys(c.Native) {
		items = append(items, Choice{ID: "tool:" + k, Group: "native", Label: k, Version: c.Native[k]})
	}
	for _, k := range sortedKeys(c.Optional) {
		spec := c.Optional[k]
		if spec.App != "" {
			items = append(items, Choice{ID: "app:" + k, Group: "apps", Label: strings.TrimSuffix(spec.App, ".app"), Installer: spec.Installer, CLIPackages: maps.Clone(spec.CLIPackages)})
		} else {
			items = append(items, Choice{ID: "package:" + k, Group: "packages", Label: k})
		}
	}
	for _, k := range sortedKeys(c.Features) {
		f := c.Features[k]
		if f.Mode == "manage" {
			items = append(items, Choice{ID: "plugin:" + k, Group: "plugins", Label: k, Version: f.Version})
		}
	}
	return items
}

func validChoice(id string) bool {
	kind, name, ok := strings.Cut(id, ":")
	if !ok || len(id) > 256 {
		return false
	}
	switch kind {
	case "tool":
		return toolID.MatchString(name) && !strings.Contains(name, "..")
	case "plugin":
		return ValidFeatureName(name)
	case "app", "package":
		return validOption(name)
	}
	return false
}

func distinct(values []string, valid func(string) bool) bool {
	seen := map[string]bool{}
	for _, v := range values {
		if seen[v] || !valid(v) {
			return false
		}
		seen[v] = true
	}
	return true
}

func (q Request) validateChoices() error {
	if q.Targets != nil && (len(q.Targets) == 0 || len(q.Targets) > 128 || q.All || q.Machine != "" || q.Local || q.Expect != "" || q.Picker != nil || !distinct(q.Targets, idPattern.MatchString)) {
		return errors.New("choose distinct registered machines with --machines and no other target flag")
	}
	if q.Select != nil && (len(q.Select) == 0 || len(q.Select) > 512 || q.Feature != "" || q.With != "" || q.Only || q.Picker != nil || !distinct(q.Select, validChoice)) {
		return errors.New("use --select with distinct tool:, app:, package: or plugin: IDs and no other selection")
	}
	return nil
}

// projectChoices creates a narrow plan. Only declared optional packages
// and managed plugins can be selected. Keep the tool definitions until the
// selected plugins' manifests have supplied their actual prerequisites.
func (c Settings) projectChoices(ids []string) (Settings, []PackageOption, error) {
	available := map[string]bool{}
	for _, v := range c.choices() {
		available[v.ID] = true
	}
	plugins := map[string]Feature{}
	var options []string
	for _, id := range ids {
		if !available[id] {
			return Settings{}, nil, fmt.Errorf("unknown setup choice %q for this machine", id)
		}
		kind, k, _ := strings.Cut(id, ":")
		switch kind {
		case "app", "package":
			options = append(options, k)
		case "plugin":
			plugins[k] = c.Features[k]
		}
	}
	c.Features = plugins
	c.Mise.Bootstrap.Packages = nil
	c.Mise.Bootstrap.Files = nil
	c.Mise.Dotfiles = nil
	c, opts, err := c.packagesFor(strings.Join(options, ","), false)
	opts = slices.DeleteFunc(opts, func(v PackageOption) bool { return !v.Selected })
	return c, opts, err
}

func (l *local) restrictTools(needed map[string]bool) {
	for _, id := range l.choices {
		if key, ok := strings.CutPrefix(id, "tool:"); ok {
			needed[key] = true
		}
	}
	for key := range needed {
		if strings.HasPrefix(key, "npm:") {
			needed["node"] = true
			break
		}
	}
	keep := func(tools map[string]string) map[string]string {
		tools = maps.Clone(tools)
		maps.DeleteFunc(tools, func(k, v string) bool { return !needed[k] })
		return tools
	}
	l.cfg.Native = keep(l.cfg.Native)
	l.cfg.Mise.Tools = keep(l.cfg.Mise.Tools)
	l.cfg.Mise.ToolAlias = keep(l.cfg.Mise.ToolAlias)
}

// Reject a response from an older target that dropped the selection or
// silently interpreted it as full setup. Expand the selected commands' verified
// declarations independently of the order of items in a remote response.
func (q Request) matchesChoices(r Report) bool {
	if r.Only || len(q.Select) == 0 || !slices.Equal(q.Select, r.Selected) {
		return false
	}
	want, options := map[string]bool{}, map[string]bool{}
	for _, id := range q.Select {
		kind, key, _ := strings.Cut(id, ":")
		switch kind {
		case "plugin":
			want["feature:"+key] = true
		case "tool":
			want[id] = true
		default:
			options[id] = true
		}
	}
	for _, o := range r.Optional {
		k := "package:" + o.Name
		if o.App != "" {
			k = "app:" + o.Name
		}
		if !o.Selected || !options[k] || !o.addTo(want) {
			return false
		}
		delete(options, k)
	}
	if len(options) > 0 {
		return false
	}
	return matchesResources(want, r)
}

func matchesResources(want map[string]bool, r Report) bool {
	items := map[string]Item{}
	for _, it := range r.Items {
		if _, dup := items[it.ID]; dup {
			return false
		}
		items[it.ID] = it
	}
	queue := sortedKeys(want)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if strings.HasPrefix(id, "tool:npm:") {
			if !slices.Equal(items[id].Requires, []string{"tool:node"}) {
				return false
			}
			want["tool:node"] = true
		}
		name, ok := strings.CutPrefix(id, "feature:")
		if !ok {
			continue
		}
		it := items[id]
		v := dependencies.Release{Source: it.SourceSHA256, Requirements: it.RequiresPlugins, Enabled: it.EnabledOptional}
		if v.Source != "" && !validSHA256(v.Source) || pluginspec.Validate(name, v.Requirements, v.Source != "") != nil || !v.ValidSelection() && it.State != "blocked" {
			return false
		}
		declared := map[string]bool{}
		for _, req := range v.Selected() {
			declared["plugin:"+req.ID] = true
		}
		seen := map[string]bool{}
		for _, dep := range it.Requires {
			if seen[dep] || !validChoice(dep) {
				return false
			}
			seen[dep] = true
			target := dep
			if key, plugin := strings.CutPrefix(dep, "plugin:"); plugin {
				if !declared[dep] {
					return false
				}
				delete(declared, dep)
				target = "feature:" + key
			} else if !strings.HasPrefix(dep, "tool:") {
				return false
			}
			if !want[target] {
				queue = append(queue, target)
				want[target] = true
			}
		}
		if len(declared) != 0 {
			return false
		}
	}
	for _, it := range r.Items {
		if !want[it.ID] && it.ID != "tool:mise" && it.ID != selectionID && it.ID != "environment:source" {
			return false
		}
		delete(want, it.ID)
	}
	return len(want) == 0
}
