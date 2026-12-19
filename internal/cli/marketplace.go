package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/dokix2/dk/internal/app"
	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/marketplace"
)

const marketHelp = `dk marketplace — register and search independent plugin catalogs

  dk marketplace add ALIAS github:OWNER/REPO|DIR|FILE
  dk marketplace list
  dk marketplace update ALIAS | --all
  dk marketplace remove ALIAS
  dk plugin search [WORDS...] [--marketplace ALIAS]
  dk plugin info [ALIAS/]ID
  dk plugin install [ALIAS/]ID [--optional ID,... | --no-optional] [--source ID=ALIAS]
  dk plugin outdated
  dk plugin update [ALIAS/]ID [--optional ID,... | --no-optional] [--source ID=ALIAS]
  dk plugin list
  dk plugin why ID [--json]
  dk plugin call ID ACTION [--input JSON | --stdin] [--yes --plan-id ID] [--json]
  dk plugin pin [ALIAS/]ID [--dir ENV_REPO]
  dk plugin unpin ID [--dir ENV_REPO]
  dk plugin rollback ID [--plan-id ID] [--yes] [--json]
  dk plugin remove ID [--plan-id ID] [--yes] [--json]
  dk ID [ARGS...]

  dk plugin validate [plugin.json] [--local]
  dk marketplace validate [marketplace.json] [--local]
  dk marketplace build --name TITLE PLUGIN_FILES... [--local]

Changes preview by default. Add --yes to apply, optionally with --plan-id ID
for a reviewed add, update, removal, install, rollback, pin or unpin.
Reviewable plugin calls require both --yes and --plan-id ID.
Search reads saved catalogs. Pin writes one portable lock in an
environment working tree. It never installs a plugin or commits to Git.
Build writes JSON to stdout. Allow relative assets only with --local.
Keep existing optional choices by omitting both flags. Repeat --source
to resolve different dependency IDs.
Marketplace guide  https://github.com/dokix2/dk/blob/main/docs/marketplaces.md`

type sourceFlag struct{ dst *[]environment.PluginSource }

func (f sourceFlag) String() string {
	if f.dst == nil {
		return ""
	}
	var values []string
	for _, s := range *f.dst {
		values = append(values, s.ID+"="+s.Marketplace)
	}
	return strings.Join(values, ",")
}
func (f sourceFlag) Set(s string) error {
	id, alias, ok := strings.Cut(s, "=")
	if !ok || id == "" || alias == "" {
		return errors.New("expected --source ID=ALIAS")
	}
	*f.dst = append(*f.dst, environment.PluginSource{ID: id, Marketplace: alias})
	return nil
}

func marketCommand(ctx context.Context, runtime app.Runtime, cmd string, args []string, out, errOut io.Writer) error {
	if cmd == "catalog" {
		cmd = "marketplace"
	}
	if cmd == "search" {
		cmd = "plugin"
		args = append([]string{"search"}, args...)
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		_, err := fmt.Fprintln(out, marketHelp)
		return err
	}
	op := args[0]
	if cmd == "marketplace" && op == "search" {
		cmd = "plugin"
	}
	cmd += " " + op
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.Usage = func() { fmt.Fprintln(errOut, marketHelp) }
	var filter, title, dir string
	var local, asJSON, disableOptional bool
	q := environment.Request{DKVersion: runtime.Version}
	catalog := runtime.Catalog
	min, max := 1, 1
	switch cmd {
	case "plugin search":
		min, max = 0, 64
		fs.StringVar(&filter, "marketplace", "", "search one saved index")
	case "plugin list", "marketplace list", "plugin outdated":
		min, max = 0, 0
	case "marketplace build", "marketplace validate", "plugin validate":
		if op == "build" {
			max = marketplace.MaxPlugins
			fs.StringVar(&title, "name", "", "display name")
		} else {
			min = 0
		}
		fs.BoolVar(&local, "local", false, "allow relative artifact paths in a local marketplace")
	case "plugin info", "plugin why":
	case "marketplace add", "marketplace update", "marketplace remove", "plugin install", "plugin update", "plugin pin", "plugin unpin":
		if cmd == "marketplace update" {
			min = 0
			fs.BoolVar(&q.All, "all", false, "refresh all registered indexes")
		}
		if op == "add" {
			min, max = 2, 2
		}
		if cmd == "plugin install" || cmd == "plugin update" {
			fs.BoolVar(&disableOptional, "no-optional", false, "disable all optional plugin requirements")
			fs.Var(listFlag{&q.Plugin.EnabledOptional}, "optional", "comma-separated optional plugin IDs")
			fs.Var(sourceFlag{&q.Plugin.Sources}, "source", "bind a dependency to ID=ALIAS")
		}
		if op == "pin" || op == "unpin" {
			fs.StringVar(&dir, "dir", "", "environment Git working tree")
		}
		fs.BoolVar(&q.Yes, "yes", false, "apply changes")
		fs.StringVar(&q.PlanID, "plan-id", "", "verify a preview before applying")
	default:
		return errors.New("unknown subcommand, see dk marketplace help")
	}
	if op != "build" {
		fs.BoolVar(&asJSON, "json", false, "emit a JSON object")
	}
	words, err := parseInterleaved(fs, args[1:])
	if err != nil {
		return err
	}
	if len(words) < min || len(words) > max {
		return fmt.Errorf("invalid arguments for dk %s, see dk marketplace help", cmd)
	}
	if q.PlanID != "" && !q.Yes {
		return errors.New("--plan-id requires --yes")
	}
	if cmd == "marketplace update" {
		if q.All != (len(words) == 0) {
			return errors.New("choose one marketplace alias or --all")
		}
		if q.All {
			report, e := catalog.RefreshAll(ctx, q)
			if e != nil {
				return e
			}
			return writeRefresh(out, report, asJSON, q.Yes)
		}
	}
	emit := func(key string, data any) error {
		return json.NewEncoder(out).Encode(map[string]any{"schema": environment.Schema, key: data})
	}
	var first string
	if len(words) > 0 {
		first = words[0]
	}
	switch cmd {
	case "marketplace build":
		data, e := marketplace.Build(title, words, local)
		if e != nil {
			return e
		}
		_, err = out.Write(data)
		return err
	case "marketplace validate", "plugin validate":
		kind := strings.Fields(cmd)[0]
		label, version, e := marketplace.ValidateFile(kind, first, local)
		if e != nil {
			return e
		}
		if asJSON {
			return emit("valid", label)
		}
		_, err = fmt.Fprintf(out, "Valid %s v%d  %s\n", kind, version, label)
		return err
	case "marketplace list":
		items, e := catalog.Markets()
		if e != nil {
			return e
		}
		if asJSON {
			return emit("marketplaces", items)
		}
		if len(items) == 0 {
			fmt.Fprintln(out, "No marketplaces registered. Use dk marketplace add ALIAS SOURCE.")
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		for _, m := range items {
			fmt.Fprintf(tw, "%s\t%s\t%d plugins\t%s\n", m.Alias, m.Name, m.Count, cleanColumn(m.Source))
		}
		return tw.Flush()
	case "plugin search":
		items, e := catalog.Search(filter, words)
		if e != nil {
			return e
		}
		if asJSON {
			return emit("plugins", items)
		}
		if len(items) == 0 {
			fmt.Fprintln(out, "No matching plugins in saved indexes. See dk marketplace list.")
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		for _, item := range items {
			state := ""
			switch {
			case item.Conflict:
				state = "name in use"
			case !item.Supported:
				state = "unsupported"
			case item.Installed != "":
				state = "installed " + item.Installed
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", item.Name, item.Version, item.Description, state)
		}
		return tw.Flush()
	case "plugin list":
		items, e := environment.InstalledPlugins(runtime.Paths)
		if asJSON {
			if err = emit("plugins", items); err != nil {
				return err
			}
		} else {
			for _, item := range items {
				name := item.ID
				if item.Marketplace != "" {
					name = item.Marketplace + "/" + item.ID
				}
				fmt.Fprintf(out, "%s  %s\n", name, item.Version)
			}
			if len(items) == 0 && e == nil {
				fmt.Fprintln(out, "No installed plugins.")
			}
		}
		if e != nil {
			return e
		}
		return nil
	case "plugin why":
		usage, e := environment.WhyPlugin(runtime.Paths, first)
		if e != nil {
			return e
		}
		if asJSON {
			if e = json.NewEncoder(out).Encode(usage); e != nil {
				return e
			}
		} else if usage.Reason != "" {
			fmt.Fprintln(out, usage.ID, usage.Reason)
			writeDependencyHint(out, usage.Reason, usage.DependencyPath)
			writePluginUsage(out, usage.Usage)
		} else {
			version := usage.Version
			if !usage.Installed {
				version = "not installed"
			}
			label := "active users"
			if usage.Total == 1 {
				label = "active user"
			}
			fmt.Fprintf(out, "%s  %s  %d %s\n", usage.ID, version, usage.Total, label)
			writePluginUsage(out, usage.Usage)
		}
		if usage.Reason != "" {
			return ExitCode(2)
		}
		return nil
	case "plugin info":
		item, e := catalog.Select(first)
		if e != nil {
			return e
		}
		if asJSON {
			return emit("selection", item)
		}
		data, e := json.MarshalIndent(item.Plugin, "", "  ")
		if e != nil {
			return e
		}
		_, err = fmt.Fprintf(out, "%s  %s\n%s\n", item.Name(), cleanColumn(item.Source), data)
		return err
	case "plugin outdated":
		updates, e := catalog.OutdatedPlugins(ctx)
		if e != nil {
			return e
		}
		if asJSON {
			return emit("plugins", updates)
		}
		if len(updates) == 0 {
			fmt.Fprintln(out, "No plugin updates in saved indexes. Use dk marketplace update ALIAS to refresh.")
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		for _, row := range updates {
			available := row.Available
			if available == "" {
				available = "?"
			}
			fmt.Fprintf(tw, "%s\t%s → %s\t%s\n", row.Name, row.Installed, available, row.State)
		}
		return tw.Flush()
	case "plugin install", "plugin update":
		if disableOptional {
			if q.Plugin.EnabledOptional != nil {
				return errors.New("choose --optional or --no-optional")
			}
			q.Plugin.EnabledOptional = []string{}
		}
		r, e := catalog.InstallPlugin(ctx, first, op == "update", q)
		if e != nil {
			return e
		}
		if !q.Yes && !asJSON && r.HasApplicableChanges() {
			fmt.Fprintln(out, "Preview only. Repeat the choices with --yes --plan-id", r.PlanID)
		}
		return printReport(out, r, asJSON)
	}
	var change environment.Change
	if op == "pin" || op == "unpin" {
		change, err = catalog.PinPlugin(ctx, first, dir, op == "unpin", q)
	} else {
		var source string
		if op == "add" {
			source = words[1]
		}
		change, err = catalog.ChangeMarket(ctx, op, first, source, q)
	}
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(out).Encode(change)
	}
	if !q.Yes && change.Action != "noop" {
		fmt.Fprintln(out, "Preview only. Use --yes to apply.")
	}
	fmt.Fprintf(out, "%s  %s  %s\n", change.Action, cleanColumn(change.Target), cleanColumn(change.Detail))
	if !q.Yes && change.Action != "noop" {
		fmt.Fprintln(out, "  plan", change.PlanID)
	}
	return nil
}

func writeRefresh(out io.Writer, r environment.RefreshReport, asJSON, yes bool) error {
	if asJSON {
		if err := json.NewEncoder(out).Encode(r); err != nil {
			return err
		}
	} else {
		if len(r.Results) == 0 {
			fmt.Fprintln(out, "No marketplaces registered.")
		}
		for _, row := range r.Results {
			fmt.Fprintf(out, "%s  %s  %s\n", row.Target, row.Action, cleanColumn(row.Detail))
		}
		if !yes && len(r.Results) > 0 {
			fmt.Fprintln(out, "Preview only. Use --yes to refresh saved indexes.\n  plan", r.PlanID)
		}
	}
	if r.Partial {
		return ExitCode(2)
	}
	return nil
}
