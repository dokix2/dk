package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/dokix2/dk/internal/dependencies"
	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/pluginspec"
)

func writePluginUsage(out io.Writer, u dependencies.Usage) {
	for _, item := range u.Impact {
		if item.From == "manager" {
			fmt.Fprintln(out, "   ", cleanColumn(strings.Join(item.Path, " → ")), " resources/v1", cleanColumn(item.Reason))
			continue
		}
		r := pluginspec.Requirement{Min: item.Min, Before: item.Before, Exact: item.Exact}
		fmt.Fprintf(out, "    %s  %s  %s\n", cleanColumn(strings.Join(item.Path, " → ")), cleanColumn(r.Constraint()), cleanColumn(item.Reason))
	}
	if u.Omitted != 0 {
		fmt.Fprintln(out, "    Other users", u.Omitted)
	}
}

func writeDependencyHint(out io.Writer, reason string, path []string) {
	if len(path) > 0 {
		fmt.Fprintln(out, "   ", cleanColumn(strings.Join(path, " → ")))
	}
	switch reason {
	case dependencies.ReleaseConflict:
		fmt.Fprintln(out, "    Publish changed binaries or requirements with a higher plugin version.")
	case dependencies.SourceConflict:
		fmt.Fprintln(out, "    Compare publisher hashes. An existing command cannot switch publishers during an install.")
	case "plugin_requirements_invalid":
		fmt.Fprintln(out, "    Check schema, version bounds and sources. Direct manifests require a marketplace source.")
	case dependencies.Transition:
		fmt.Fprintln(out, "    Choose a release compatible with both versions or detach the consumer first.")
	case dependencies.OptionalSelection:
		fmt.Fprintln(out, "    Review enabled dependencies. Use --optional ID,... or --no-optional on install or update.")
	case dependencies.PolicyConflict:
		fmt.Fprintln(out, "    This command is managed by the environment. Review its mode before installing.")
	case dependencies.SourceRequired:
		fmt.Fprintln(out, "    Choose a publisher with --source ID=ALIAS during plugin install or update.")
	case dependencies.Unknown:
		fmt.Fprintln(out, "    Check the active plugin and its execution record before changing this installation.")
	case dependencies.InUse:
		fmt.Fprintln(out, "    Update or remove the users first. Shared dependencies stay installed.")
	}
}

func writePluginDetails(out io.Writer, it environment.Item) {
	if it.SourceSHA256 != "" {
		fmt.Fprintln(out, "    Publisher", cleanColumn(it.Via), cleanColumn(it.SourceSHA256))
	}
	if it.ActiveSourceSHA256 != "" {
		fmt.Fprintln(out, "    Installed publisher", cleanColumn(it.ActiveSourceSHA256))
	}
	if it.Pinned != "" {
		fmt.Fprintln(out, "    Environment pin", cleanColumn(it.Pinned))
		if it.PinnedSourceSHA256 != it.SourceSHA256 {
			fmt.Fprintln(out, "    Pinned publisher", cleanColumn(it.PinnedSourceSHA256))
		}
		if it.Pinned != it.Desired {
			fmt.Fprintln(out, "    This command is managed by the environment. Review dk plugin pin and dk setup.")
		}
	}
	if it.Reason == dependencies.OptionalSelection {
		fmt.Fprintln(out, "    Requested optional IDs", cleanColumn(strings.Join(it.EnabledOptional, ", ")))
	}
	if it.Reason == dependencies.SourceRequired {
		fmt.Fprintln(out, "    Candidates", cleanColumn(strings.Join(it.Candidates, ", ")))
	}
	for _, r := range it.RequiresPlugins {
		label := "Requires"
		if r.Optional {
			label = "Optional (off)"
			if slices.Contains(it.EnabledOptional, r.ID) {
				label = "Optional (on)"
			}
		}
		fmt.Fprintln(out, "   ", label, cleanColumn(r.ID), cleanColumn(r.Constraint()), cleanColumn(r.From))
	}
	writeDependencyHint(out, it.Reason, it.DependencyPath)
	writePluginUsage(out, it.Usage)
}
