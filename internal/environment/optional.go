package environment

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/dokix2/dk/internal/adapters/bootstrap"
	"github.com/dokix2/dk/internal/config"
)

// A macOS application declares the installed bundle name separately from
// the Homebrew token. No external lookup is needed to recognize a local app.
type PackageSpec struct {
	CLIPackages   map[string]string `toml:"cli_packages,omitempty"`
	CheckCommands []string          `toml:"check_commands,omitempty"`
	Package       string            `toml:"package"`
	App           string            `toml:"app,omitempty"`
	BundleID      string            `toml:"bundle_id,omitempty"`
	Installer     string            `toml:"installer,omitempty"`
}

func (s PackageSpec) valid() bool {
	if !packageID.MatchString(s.Package) || strings.Contains(s.Package, "..") {
		return false
	}
	token, cask := strings.CutPrefix(s.Package, "brew-cask:")
	if !cask {
		return s.App == "" && s.BundleID == "" && s.Installer == "" && len(s.CheckCommands) == 0 && s.CLIPackages == nil
	}
	if s.Installer != "" && (s.Installer != bootstrap.PackageInstaller || s.BundleID == "") {
		return false
	}
	seen := map[string]bool{}
	for _, name := range s.CheckCommands {
		if !optionName.MatchString(name) || seen[name] {
			return false
		}
		seen[name] = true
	}
	if !validCLIPackages(s.Package, s.CLIPackages) {
		return false
	}
	for name := range s.CLIPackages {
		if seen[name] {
			return false
		}
	}
	return bootstrap.ValidCask(token) && filepath.Base(s.App) == s.App && len(s.App) > 4 &&
		strings.HasSuffix(s.App, ".app") && !strings.HasPrefix(s.App, ".") &&
		!strings.ContainsAny(s.App, "\\:") && !strings.ContainsFunc(s.App, unicode.IsControl) &&
		(s.BundleID == "" || idPattern.MatchString(s.BundleID))
}

// A separate cask owns each companion. A check_commands entry only
// observes a launcher that the GUI supplies itself.
type appTarget struct {
	PackageSpec
	Command string
}

func validCLIPackages(parent string, packages map[string]string) bool {
	if packages == nil {
		return true
	}
	parentToken, cask := strings.CutPrefix(parent, "brew-cask:")
	if len(packages) == 0 || len(packages) > 16 || !cask || !bootstrap.ValidCask(parentToken) {
		return false
	}
	seen := map[string]bool{parent: true}
	for name, key := range packages {
		token, ok := strings.CutPrefix(key, "brew-cask:")
		if !ok || !bootstrap.ValidCask(token) || reserved(toolCommand(key)) || seen[key] ||
			!optionName.MatchString(name) || name[0] < 'a' || name[0] > 'z' || reserved(name) {
			return false
		}
		seen[key] = true
	}
	return true
}

// PackageOption describes a catalog entry. It does not imply an installation
// or even a probe. Selected entries go through the ordinary package planner.
type PackageOption struct {
	CLIPackages map[string]string `json:"cli_packages,omitempty"`
	Name        string            `json:"name"`
	Package     string            `json:"package"`
	App         string            `json:"app,omitempty"`
	Installer   string            `json:"installer,omitempty"`
	Selected    bool              `json:"selected"`
}

// Packages returns the visible app and every separately reviewed cask.
func (o PackageOption) Packages() []string {
	keys := []string{o.Package}
	for _, cmd := range sortedKeys(o.CLIPackages) {
		keys = append(keys, o.CLIPackages[cmd])
	}
	return keys
}

func (o PackageOption) addTo(want map[string]bool) bool {
	if !packageID.MatchString(o.Package) || !validCLIPackages(o.Package, o.CLIPackages) || o.CLIPackages != nil && o.App == "" {
		return false
	}
	for _, key := range o.Packages() {
		id := "package:" + key
		if want[id] {
			return false
		}
		want[id] = true
	}
	return true
}

type PackageMenu struct {
	AppStates                        map[string]string
	Machine                          string
	Options                          []PackageOption
	Tools, Packages, Features, Files int
}

type PackageChoice struct {
	With string
	Only bool
}

// HasApplicableChanges permits a partial plan only when every problem is
// isolated to a selected app. A source binding alone is not useful progress.
// Core, tool, feature and file conflicts retain their existing approval gates.
func (r Report) HasApplicableChanges() bool {
	if r.Scope == "fleet" {
		changes := false
		for _, row := range r.Results {
			if row.PlanID == "" || row.Reason != "" {
				return false
			}
			if row.State == "ok" {
				continue
			}
			if !row.HasApplicableChanges() {
				return false
			}
			changes = true
		}
		return changes
	}
	if r.State != "partial" {
		return r.State == "changes"
	}
	if r.Scope != "local" || r.Reason != "" || len(r.Optional) == 0 {
		return false
	}
	apps := map[string]bool{}
	for _, opt := range r.Optional {
		if opt.Selected && opt.App != "" {
			if !opt.addTo(apps) {
				return false
			}
		}
	}
	problem, pending := false, false
	for _, it := range r.Items {
		if it.Conflict != nil {
			return false
		}
		switch it.State {
		case "failed", "blocked":
			if !apps[it.ID] {
				return false
			}
			problem = true
		case "pending":
			if it.ID != "environment:source" {
				pending = true
			}
		}
	}
	return problem && pending
}

// PackagePicker is invoked locally after loading a validated snapshot and
// before acquiring the apply lock. It can only return names, never commands.
type PackagePicker interface {
	Pick(context.Context, PackageMenu) (PackageChoice, error)
}

func (c Settings) pick(ctx context.Context, paths config.Paths, machine string, picker PackagePicker) (PackageChoice, error) {
	if err := c.checkOptions(""); err != nil {
		return PackageChoice{}, err
	}
	full, options, err := c.packagesFor("all", false)
	if err != nil {
		return PackageChoice{}, err
	}
	// Show local presence only while the menu is open. Never call brew,
	// start an app, or probe resources in normal unselected setup.
	l := local{cfg: full, paths: paths}
	states := map[string]string{}
	for i, opt := range options {
		options[i].Selected = false
		if opt.App != "" {
			states[opt.Name] = l.optionState(ctx, opt)
		}
	}
	if ctx.Err() != nil {
		return PackageChoice{}, ctx.Err()
	}
	menu := PackageMenu{Machine: machine, Options: options, AppStates: states,
		Tools: len(c.Mise.Tools) + len(c.Native), Packages: len(c.Mise.Bootstrap.Packages),
		Files: len(c.Mise.Bootstrap.Files) + len(c.Mise.Dotfiles)}
	for _, f := range c.Features {
		if f.Mode == "manage" {
			menu.Features++
		}
	}
	return picker.Pick(ctx, menu)
}

var optionName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

func validOption(name string) bool {
	return name != "all" && optionName.MatchString(name) && strings.Trim(name, "0123456789") != ""
}

func optionNames(with string) (map[string]bool, error) {
	if with == "" || with == "all" {
		return nil, nil
	}
	names := map[string]bool{}
	for _, name := range strings.Split(with, ",") {
		if !validOption(name) || names[name] {
			return nil, errors.New("choose distinct optional package names separated by commas, or all")
		}
		names[name] = true
	}
	return names, nil
}

func (q Request) validateOptions() error {
	if q.Picker != nil && (q.Action != "setup" || q.With != "" || q.Only || q.All || q.Machine != "" || q.Expect != "" || q.Local) {
		return errors.New("--pick is for local setup. Use --with or --only for an explicit selection")
	}
	if q.Only && q.With == "" {
		return errors.New("--only requires a selection")
	}
	if q.With != "" || q.Picker != nil {
		if q.Feature != "" {
			return errors.New("choose an individual feature or optional packages separately")
		}
		if _, err := optionNames(q.With); err != nil {
			return err
		}
	}
	return nil
}

// A fleet response must refer to the same selection the user requested.
// In particular, a target cannot silently treat --only as a complete setup.
func (q Request) matchesOptions(r Report) bool {
	if len(q.Select) > 0 || len(r.Selected) > 0 {
		return q.matchesChoices(r)
	}
	if q.Feature != "" {
		return !r.Only && len(r.Optional) == 0 && matchesResources(map[string]bool{"feature:" + q.Feature: true}, r)
	}
	if r.Only != q.Only || q.With != "" && len(r.Optional) == 0 {
		return false
	}
	requested, err := optionNames(q.With)
	if err != nil {
		return false
	}
	selected := map[string]bool{}
	seen := map[string]bool{}
	for _, opt := range r.Optional {
		if !validOption(opt.Name) || seen[opt.Name] || opt.Selected != (q.With == "all" || requested[opt.Name]) {
			return false
		}
		seen[opt.Name] = true
		if opt.Selected {
			if !opt.addTo(selected) {
				return false
			}
			delete(requested, opt.Name)
		}
	}
	for _, it := range r.Items {
		if q.Only && !selected[it.ID] && it.ID != "tool:mise" && it.ID != "environment:source" {
			return false
		}
		delete(selected, it.ID)
	}
	return len(requested) == 0 && len(selected) == 0
}

func (c Settings) checkOptions(with string) error {
	if len(c.Optional) == 0 {
		return errors.New("no optional packages configured. Add [optional] to your environment")
	}
	names, err := optionNames(with)
	if err != nil {
		return err
	}
	for _, name := range sortedKeys(names) {
		if _, ok := c.Optional[name]; !ok {
			return fmt.Errorf("unknown optional package %q. Check [optional] in your environment", name)
		}
	}
	return nil
}

// packagesFor projects one request into the existing planner. Never mutate a
// shared snapshot, including when multiple hosts share a fleet plan.
func (c Settings) packagesFor(with string, only bool) (Settings, []PackageOption, error) {
	names, err := optionNames(with)
	if err != nil {
		return c, nil, err
	}
	packages := maps.Clone(c.Mise.Bootstrap.Packages)
	if only || packages == nil {
		packages = map[string]string{}
	}
	var options []PackageOption
	apps := map[string]appTarget{}
	owners := map[string]bool{}
	for _, name := range sortedKeys(c.Optional) {
		spec := c.Optional[name]
		key := spec.Package
		if !validOption(name) || !spec.valid() {
			return c, nil, errors.New("invalid [optional] entry. Use a short name, a package ID and an app name for macOS casks")
		}
		selected := with == "all" || names[name]
		options = append(options, PackageOption{Name: name, Package: key, App: spec.App, Installer: spec.Installer, Selected: selected, CLIPackages: maps.Clone(spec.CLIPackages)})
		if selected {
			if _, exists := packages[key]; exists {
				return c, nil, fmt.Errorf("duplicate optional or required package %q", key)
			}
			if spec.App != "" {
				app := strings.ToLower(spec.App)
				if owners[app] || spec.BundleID != "" && owners["id:"+spec.BundleID] {
					return c, nil, fmt.Errorf("multiple optional packages for %q", spec.App)
				}
				owners[app], owners["id:"+spec.BundleID] = true, true
				apps[key] = appTarget{PackageSpec: spec}
				for _, command := range sortedKeys(spec.CLIPackages) {
					pkg := spec.CLIPackages[command]
					if _, exists := packages[pkg]; exists {
						return c, nil, fmt.Errorf("duplicate optional or required package %q", pkg)
					}
					apps[pkg] = appTarget{PackageSpec: PackageSpec{Package: pkg}, Command: command}
					packages[pkg] = "latest"
				}
			}
			packages[key] = "latest"
		}
	}
	if only {
		// A narrow package request must not inspect features, change the
		// selected tool record or apply unrelated files.
		c = Settings{Schema: c.Schema}
	}
	c.apps = apps
	c.Mise.Bootstrap.Packages = packages
	return c, options, nil
}
