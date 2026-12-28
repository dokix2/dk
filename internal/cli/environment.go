package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/dokix2/dk/internal/adapters/bootstrap"
	"github.com/dokix2/dk/internal/adapters/remote"
	"github.com/dokix2/dk/internal/app"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/features"
)

// ExitCode indicates a result already explained on stdout/stderr, including
// partial reports and a standalone feature's own diagnostics.
type ExitCode int

func (c ExitCode) Error() string { return fmt.Sprintf("exit status %d", c) }

const environmentHelp = `Manage development environments and standalone commands.

  dk version
  dk connect [--request JSON]
  dk MANAGER market | list | status | install | sync | remove  (resource v1)

  dk core status | outdated | update | install-self | update-self | uninstall-self | shellenv
  dk core help
  dk schedule list | show ID_OR_LABEL_OR_FILE [--live] [--json]
  dk schedule edit | enable | disable JOB_ID [OPTIONS]
  dk service add | list | status | logs | discover | import  (see dk service help)
  dk service enable | disable | start | stop | restart | remove NAME
  dk inspect [--json]
  dk inspect bootstrap [--ssh NAME ...] [--check-github] [--json]
  dk inspect node [--ssh NAME ...] [--json]
  dk env init --dir NEW_DIRECTORY --machine NAME [--preview | --plan-id ID] [--json]
  dk env bind --dir GIT_REPO --machine NAME [--environment NAME] [--replace] [--preview | --plan-id ID] [--json]
  dk env show [--expect-machine NAME] [--json]
  dk env machines [--json]
  dk machine list | add NAME | remove NAME | status [NAME | --all]  (see dk machine help)
  dk env choices [--json]
  dk env exec TOOL [ARGS...]
  dk env outdated [TOOL] [--json]
  dk setup [--core] [--github] [--plan-id ID] [--yes] [--json]
  dk setup --from FILE_OR_REPO [--github] [--as NAME] [--environment NAME] [--replace] [--revision SHA] [--plan-id ID] [--yes]
  dk status [FEATURE] [--machine NAME | --all] [--revision SHA] [--json]
  dk plan [FEATURE] [--machine NAME | --all] [--revision SHA] [--json]
  dk setup [FEATURE] [--machine NAME | --all] [--revision SHA] [--plan-id ID] [--yes] [--json]
  dk setup --pick [--from FILE_OR_REPO] [--yes]
  dk setup --select                         (interactive machines and items)
  dk setup [--with NAME,... | --only NAME,...] [--yes] [--json]
  dk plan | status | setup --select ID,... [--machines NAME,...] [--json]
  dk plan | status [--with NAME,... | --only NAME,...] [--json]
  dk feature list [--json]
  dk feature rollback NAME [--plan-id ID] [--yes] [--json]
  dk feature remove NAME [--plan-id ID] [--yes] [--json]
  dk marketplace add ALIAS SOURCE [--yes]
  dk marketplace list
  dk marketplace update (ALIAS | --all) [--yes]
  dk marketplace remove ALIAS [--yes]
  dk plugin search [WORDS...] [--marketplace ALIAS]
  dk plugin info [ALIAS/]ID
  dk plugin install [ALIAS/]ID [--optional ID,... | --no-optional] [--source ID=ALIAS] [--yes]
  dk plugin outdated
  dk plugin update [ALIAS/]ID [--optional ID,... | --no-optional] [--source ID=ALIAS] [--yes]
  dk plugin why ID [--json]
  dk plugin pin [ALIAS/]ID [--dir ENV_REPO] [--yes]
  dk plugin list | rollback ID | remove ID
  dk plugin call ID ACTION [--input JSON | --stdin] [--yes --plan-id ID] [--json]
  dk marketplace help
  dk provision --machine NAME --platform OS-ARCH [--dk-bin FILE --dk-sha256 SHA] [--mise-bin FILE --mise-sha256 SHA] [--plan-id ID] [--yes] [--json]

Without a binding, setup prepares Git, mise and (on macOS) Homebrew.
--core prepares those tools even when bound. --github includes gh and
implies --core unless using --from. A github: source includes gh automatically.
In a local terminal, setup offers a menu when the environment offers optional packages.
Review the plan and confirm with Y. Esc cancels. Use plan for preview only.
Noninteractive setup previews changes unless --yes is supplied. Plain --yes
skips optional packages. --with adds to base. --only selects packages alone.
Use --with all or --only all for every candidate. --all targets machines.
Use --select with IDs from dk env choices to include only specific tools,
apps, packages or plugins and required tools. Unselected items stay intact.
env init and env bind write immediately unless you supply --preview.
System installers may still ask for permission. Review the Git commit and
the plan first. Use --plan-id with --yes to reject changed preconditions.
Run an installed command with dk NAME [ARGS...].
Setup guide  https://github.com/dokix2/dk/blob/main/docs/environment.md`

func environmentCommand(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer, version string) error {
	cmd := args[0]
	if err := environment.CheckCLI(cmd); err != nil {
		return err
	}
	args = args[1:]
	p, err := config.PathsForUser()
	if err != nil {
		return err
	}
	if cmd == "connect" {
		return connect(ctx, app.Headless(p, version), args, in, out)
	}
	runtime := app.Terminal(p, version, in, errOut)
	if cmd == "plugin" && len(args) > 0 && args[0] == "call" {
		return pluginCall(ctx, runtime, args[1:], in, out, errOut)
	}
	if cmd == "machine" {
		return machineCommand(ctx, runtime.Machines, args, out, errOut)
	}
	if cmd == "schedule" {
		return scheduleCommand(ctx, runtime.Schedules, args, out)
	}
	if cmd == "service" {
		return serviceCommand(ctx, runtime.Services, args, out)
	}
	if cmd == "core" {
		return coreCommand(ctx, runtime, args, out, errOut)
	}
	if cmd == "plugin" && len(args) > 0 && args[0] == "invoke" {
		if len(args) != 2 {
			return errors.New("expected one resource reference")
		}
		code, e := environment.InvokeResource(ctx, p, args[1], in, out, errOut)
		if e != nil {
			return e
		}
		if code != 0 {
			return ExitCode(code)
		}
		return nil
	}
	if cmd == "plugin" && len(args) > 0 && (args[0] == "remove" || args[0] == "rollback") {
		cmd = "feature"
	}
	if cmd == "plugin" || cmd == "marketplace" || cmd == "catalog" || cmd == "search" {
		return marketCommand(ctx, runtime, cmd, args, out, errOut)
	}
	if cmd == "env" || cmd == "feature" {
		if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
			_, err = fmt.Fprintln(out, environmentHelp)
			return err
		}
		cmd += " " + args[0]
		args = args[1:]
	}
	flags := flag.NewFlagSet(cmd, flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { fmt.Fprintln(errOut, environmentHelp) }
	parse := func() error {
		if err := flags.Parse(args); err != nil {
			return err
		}
		var invalid string
		flags.Visit(func(f *flag.Flag) {
			if strings.TrimSpace(f.Value.String()) == "" {
				invalid = f.Name
			}
		})
		if invalid != "" {
			return fmt.Errorf("--%s requires a non-empty value", invalid)
		}
		if flags.NArg() > 0 {
			return errors.New("unexpected arguments; see dk env help")
		}
		return nil
	}
	var asJSON bool
	jsonFlag := func() { flags.BoolVar(&asJSON, "json", false, "emit a single JSON object") }
	var req environment.Request
	var dir, machine string
	switch cmd {
	case "env machines":
		jsonFlag()
		if err = parse(); err != nil {
			return err
		}
		inventory, err := environment.ListMachines(ctx, p)
		if err != nil {
			return err
		}
		if asJSON {
			return json.NewEncoder(out).Encode(inventory)
		}
		for _, name := range inventory.Names {
			kind := "SSH"
			if name == inventory.Local {
				kind = "local"
			}
			if _, err = fmt.Fprintln(out, name, kind); err != nil {
				return err
			}
		}
		return nil
	case "env choices":
		jsonFlag()
		if err = parse(); err != nil {
			return err
		}
		menu, e := environment.SetupChoices(ctx, p)
		if e != nil {
			return e
		}
		if asJSON {
			return json.NewEncoder(out).Encode(menu)
		}
		tw := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
		fmt.Fprintln(tw, "Machine\tChoice\tName\tVersion")
		for _, host := range menu.Machines {
			for _, o := range host.Items {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", host.Name, o.ID, cleanColumn(appLabel(o.Label, o.CLIPackages)), cleanColumn(o.Version))
			}
		}
		return tw.Flush()
	case "env outdated":
		jsonFlag()
		words, e := parseInterleaved(flags, args)
		if e != nil {
			return e
		}
		if len(words) > 1 {
			return errors.New("usage: dk env outdated [TOOL] [--json]")
		}
		filter := ""
		if len(words) > 0 {
			filter = words[0]
		}
		rows, e := environment.OutdatedTools(ctx, p, filter)
		if e != nil {
			return e
		}
		if asJSON {
			return json.NewEncoder(out).Encode(map[string]any{"schema": environment.Schema, "tools": rows})
		}
		if len(rows) == 0 {
			fmt.Fprintln(out, "No newer versions reported for the selected mise tools.")
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		for _, row := range rows {
			current := row.Current
			if current == "" {
				current = "?"
			}
			request := "requested " + row.Requested
			if row.Locked != "" {
				request += "  locked " + row.Locked
			}
			fmt.Fprintf(tw, "%s\t%s → %s\t%s\n", row.Name, current, row.Latest, request)
		}
		return tw.Flush()
	case "env exec":
		if len(args) == 0 {
			return errors.New("usage: dk env exec TOOL [ARGS...]")
		}
		code, err := environment.RunTool(ctx, p, args[0], args[1:], in, out, errOut)
		if err != nil {
			return err
		}
		if code != 0 {
			return ExitCode(code)
		}
		return nil
	case "env show":
		expected := flags.String("expect-machine", "", "verify local machine identity")
		jsonFlag()
		if err = parse(); err != nil {
			return err
		}
		b, err := environment.ReadBinding(p)
		if err != nil {
			return err
		}
		if *expected != "" && b.Machine != *expected {
			return errors.New("wrong target machine")
		}
		if asJSON {
			return json.NewEncoder(out).Encode(b)
		}
		name := b.Environment
		if name == "" {
			name = "(default)"
		}
		_, err = fmt.Fprintf(out, "Machine     %s\nSource      %s\nEnvironment %s\n", b.Machine, cleanColumn(b.Location()), name)
		if err == nil && b.Revision != "" {
			_, err = fmt.Fprintln(out, "Revision   ", b.Revision)
		}
		return err
	case "env init", "env bind":
		flags.StringVar(&dir, "dir", "", "personal environment repository")
		flags.StringVar(&machine, "machine", "", "inventory name")
		var profile string
		var replace bool
		if cmd == "env bind" {
			flags.StringVar(&profile, "environment", "", "named environment")
			flags.BoolVar(&replace, "replace", false, "change existing environment binding")
		}
		preview := flags.Bool("preview", false, "preview without writing")
		flags.StringVar(&req.PlanID, "plan-id", "", "only apply the reviewed operation")
		jsonFlag()
		if err = parse(); err != nil {
			return err
		}
		if dir == "" || machine == "" {
			return errors.New("supply --dir and --machine")
		}
		if *preview && req.PlanID != "" {
			return errors.New("--preview and --plan-id are mutually exclusive")
		}
		req.Yes = !*preview
		if cmd == "env init" {
			r, e := environment.InitChange(ctx, p, dir, machine, req)
			if e != nil {
				return e
			}
			if asJSON {
				return json.NewEncoder(out).Encode(r)
			}
			if *preview {
				return describeChange(out, r)
			}
			_, err = fmt.Fprintln(out, "Starter created. Review dk.toml and mise.toml, commit locally, then run dk env bind.")
			return err
		}
		r, e := environment.BindChange(ctx, p, environment.Binding{Machine: machine, Dir: dir, Environment: profile}, replace, req)
		if e != nil {
			return e
		}
		if asJSON {
			return json.NewEncoder(out).Encode(r)
		}
		if *preview {
			return describeChange(out, r.Change)
		}
		_, err = fmt.Fprintf(out, "Bound %s at %s\n", machine, r.Revision)
		return err
	case "inspect":
		if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
			return inspectMachines(ctx, args, out, errOut)
		}
		jsonFlag()
		if err = parse(); err != nil {
			return err
		}
		report := environment.Inspect(ctx, p, version)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return printReport(out, report, asJSON)
	case "plan", "status", "setup":
		if cmd == "setup" && slices.Equal(args, []string{"--select"}) {
			terminal := interactiveTerminal(in, out)
			if terminal == nil {
				return errors.New("interactive selection requires a terminal. Supply --select ID,... for scripts")
			}
			return chooseSetup(ctx, runtime, terminal, out)
		}
		req.Action = cmd
		req.DKVersion = version
		if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
			if strings.TrimSpace(args[0]) == "" {
				return errors.New("empty feature name")
			}
			req.Feature = args[0]
			args = args[1:]
		}
		jsonFlag()
		flags.StringVar(&req.Machine, "machine", "", "target machine")
		flags.BoolVar(&req.All, "all", false, "all registered targets")
		flags.BoolVar(&req.Local, "local", false, "do not expand inventory")
		flags.StringVar(&req.Revision, "revision", "", "exact environment commit")
		flags.StringVar(&req.Expect, "expect-machine", "", "require local identity")
		flags.Var(packageSelection{req: &req}, "with", "include optional packages by name or all")
		flags.Var(packageSelection{req: &req, only: true}, "only", "select only optional packages by name or all")
		flags.Var(listFlag{&req.Select}, "select", "install only selected IDs from dk env choices")
		flags.Var(listFlag{&req.Targets}, "machines", "target a comma-separated set of machines")
		var pick bool
		var setup environment.SetupOptions
		if cmd == "setup" {
			flags.BoolVar(&pick, "pick", false, "pick optional packages interactively")
			setup.Installer = runtime.Installer
			source := &setup.Source
			flags.BoolVar(&setup.Core, "core", false, "prepare only this computer's core tools")
			flags.BoolVar(&setup.GitHub, "github", false, "include GitHub CLI in local preparation")
			flags.StringVar(&source.From, "from", "", "environment TOML, Git worktree or Git URL")
			flags.StringVar(&source.As, "as", "", "local inventory name")
			flags.StringVar(&source.Environment, "environment", "", "environment profile")
			flags.BoolVar(&source.Replace, "replace", false, "change the existing environment source")
			flags.BoolVar(&req.Yes, "yes", false, "apply reviewed changes")
			flags.StringVar(&req.PlanID, "plan-id", "", "verify plan before applying")
		}
		if err = parse(); err != nil {
			return err
		}
		var report environment.Report
		var terminal *setupTerminal
		if cmd == "setup" {
			if pick && asJSON {
				return errors.New("use --with or --only instead of --pick for JSON")
			}
			// A single explicitly named local machine still owns its terminal.
			// remoteOne never forwards the process streams to an SSH target.
			if !asJSON && !req.All && req.Expect == "" && len(req.Targets) <= 1 && interactiveTerminal(in, errOut) != nil {
				req.Apps = runtime.Apps
			}
			if pick || !asJSON && !req.Yes && req.With == "" && req.Select == nil && req.Targets == nil && req.Feature == "" && !req.Local && !req.All && req.Machine == "" && !setup.Core && !setup.GitHub {
				terminal = interactiveTerminal(in, out)
				if pick || terminal != nil {
					req.AutoPick = !pick
					req.Picker = packageMenu{in: in, out: out, apply: req.Yes, term: terminal}
				}
			}
			report, err = environment.Setup(ctx, p, req, setup)
		} else {
			report, err = environment.Execute(ctx, p, req)
		}
		if errors.Is(err, errPickCanceled) {
			_, err = fmt.Fprintln(out, "Canceled. No changes made.")
			return err
		}
		if err != nil {
			return err
		}
		if terminal != nil && !req.Yes && len(report.Optional) != 0 && report.HasApplicableChanges() {
			writeHuman(out, report)
			if report.State == "partial" {
				fmt.Fprintln(out, "Blocked apps will be skipped. Only the pending changes will run.")
			}
			ok, e := terminal.confirm(ctx)
			if e != nil {
				return e
			}
			if !ok {
				_, err = fmt.Fprintln(out, "Canceled. No changes made.")
				return err
			}
			// Use the existing approval gate. Re-read the environment and
			// all preconditions after the user has reviewed the exact plan.
			req.Picker, req.AutoPick = nil, false
			req.With, req.Only = strings.Join(selectedPackages(report.Optional), ","), report.Only
			req.PlanID, req.Yes = report.PlanID, true
			fmt.Fprintln(out, "Applying the reviewed plan…")
			report, err = environment.Setup(ctx, p, req, setup)
			if err != nil {
				return err
			}
		}
		if cmd == "setup" && !req.Yes && !asJSON {
			switch report.State {
			case "ok":
				fmt.Fprintln(out, "Preview only. No changes needed.")
			case "changes":
				if report.Reason == "optional_requires_core" {
					fmt.Fprintln(out, "Preview only. Prepare core tools separately before choosing optional packages.")
				} else if pick {
					fmt.Fprintf(out, "Preview only. Replace --pick with --with %s --yes to apply.\n", strings.Join(selectedPackages(report.Optional), ","))
				} else {
					fmt.Fprintln(out, "Preview only. Use --yes to apply the plan.")
				}
			}
		}
		return printReport(out, report, asJSON)
	case "provision":
		var b remote.Bundle
		flags.StringVar(&machine, "machine", "", "one remote machine")
		flags.StringVar(&b.Platform, "platform", "", "OS-ARCH")
		flags.StringVar(&b.DK.Path, "dk-bin", "", "local dk binary")
		flags.StringVar(&b.DK.SHA256, "dk-sha256", "", "expected dk digest")
		flags.StringVar(&b.Mise.Path, "mise-bin", "", "local mise binary")
		flags.StringVar(&b.Mise.SHA256, "mise-sha256", "", "expected mise digest")
		flags.BoolVar(&req.Yes, "yes", false, "provision machine")
		flags.StringVar(&req.PlanID, "plan-id", "", "verify the reviewed bundle and target")
		jsonFlag()
		if err = parse(); err != nil {
			return err
		}
		if req.PlanID != "" && !req.Yes {
			return errors.New("--plan-id requires --yes")
		}
		r, e := environment.ProvisionChange(ctx, p, machine, b, req)
		if e != nil {
			return e
		}
		if asJSON {
			return json.NewEncoder(out).Encode(r)
		}
		if !req.Yes {
			return describeChange(out, r.Change)
		}
		_, err = fmt.Fprintln(out, "Verified binaries on", machine, "— check dk env bind before using setup.")
		return err
	case "feature list":
		jsonFlag()
		if err = parse(); err != nil {
			return err
		}
		list, listErr := environment.Registry(p).List()
		if list == nil {
			list = []features.Status{}
		}
		if asJSON {
			response := map[string]any{"schema": environment.Schema, "features": list}
			if listErr != nil {
				response["reason"] = "invalid_records"
			}
			if err = json.NewEncoder(out).Encode(response); err != nil {
				return err
			}
		} else {
			for _, s := range list {
				fmt.Fprintf(out, "%s  %s  %s\n", s.ID, s.Version, s.Path)
			}
			if listErr != nil {
				fmt.Fprintln(errOut, "Some feature records are invalid.")
			} else if len(list) == 0 {
				fmt.Fprintln(out, "No standalone features installed.")
			}
		}
		if listErr != nil {
			return ExitCode(2)
		}
		return nil
	case "feature remove", "feature rollback":
		if len(args) == 0 || !environment.ValidFeatureName(args[0]) {
			return fmt.Errorf("usage: dk %s NAME [--yes]", cmd)
		}
		name := args[0]
		args = args[1:]
		flags.BoolVar(&req.Yes, "yes", false, "change installed feature binaries only")
		flags.StringVar(&req.PlanID, "plan-id", "", "only apply a reviewed change")
		jsonFlag()
		if err = parse(); err != nil {
			return err
		}
		if req.PlanID != "" && !req.Yes {
			return errors.New("--plan-id requires --yes")
		}
		r, e := environment.ChangeFeature(ctx, p, name, strings.TrimPrefix(cmd, "feature "), req)
		if e != nil {
			return e
		}
		if r.State == "blocked" {
			if asJSON {
				if err := json.NewEncoder(out).Encode(r); err != nil {
					return err
				}
			} else {
				fmt.Fprintln(out, "Blocked", r.Target, r.Reason)
				if len(r.EnabledOptional)+len(r.PreviousOptional) > 0 {
					fmt.Fprintln(out, "    Enabled now", r.EnabledOptional, "   Previous release", r.PreviousOptional)
				}
				writeDependencyHint(out, r.Reason, r.DependencyPath)
				writePluginUsage(out, r.Usage)
			}
			return ExitCode(2)
		}
		if asJSON {
			return json.NewEncoder(out).Encode(r)
		}
		writePluginUsage(out, r.Usage)
		if !req.Yes {
			if r.Action == "remove" {
				fmt.Fprintf(out, "Remove %s %s", name, r.Before.Version)
				if r.Before.Previous != "" {
					fmt.Fprint(out, " and ", r.Before.Previous)
				}
				fmt.Fprintln(out, ". Keep data, settings and shared tools. A managed pin can reinstall the feature.")
			} else {
				fmt.Fprintf(out, "Switch %s from %s to %s. Data and repository pins stay unchanged.\n", name, r.Before.Version, r.Before.Previous)
			}
			_, err = fmt.Fprintln(out, "Preview only. Use --yes --plan-id", r.PlanID)
		} else if r.Active != nil {
			_, err = fmt.Fprintln(out, "Active release", r.Active.ID, r.Active.Version, "— the repository pin is unchanged.")
		} else {
			_, err = fmt.Fprintln(out, "Removed binaries for", name)
		}
		return err
	default:
		if strings.Contains(cmd, " ") {
			return errors.New("unknown subcommand; see dk env help")
		}
		if managed, e := environment.ResourceCommand(p, cmd, args); e != nil {
			return e
		} else if managed {
			return resourceCommand(ctx, runtime, cmd, args, out, errOut)
		}
		code, err := environment.Dispatch(ctx, p, cmd, args, in, out, errOut)
		if errors.Is(err, features.ErrNotInstalled) {
			return fmt.Errorf("unknown command %q; run dk help", cmd)
		}
		if err != nil {
			return err
		}
		if code != 0 {
			return ExitCode(code)
		}
		return nil
	}
}
func describeChange(out io.Writer, r environment.Change) error {
	_, err := fmt.Fprintf(out, "Preview only. %s  %s  %s\nPlan %s\n", r.Action, cleanColumn(r.Target), cleanColumn(r.Detail), r.PlanID)
	return err
}
func cleanColumn(s string) string {
	if strings.ContainsFunc(s, func(r rune) bool { return r < 32 || r == 127 }) {
		return strconv.Quote(s)
	}
	return s
}
func printReport(out io.Writer, r environment.Report, asJSON bool) error {
	if asJSON {
		if err := json.NewEncoder(out).Encode(r); err != nil {
			return err
		}
	} else {
		writeHuman(out, r)
	}
	if r.State == "partial" {
		return ExitCode(2)
	}
	return nil
}
func writeHuman(out io.Writer, r environment.Report) {
	if r.Scope == "fleet" && r.Action == "status" {
		writeFleetStatus(out, r)
		for _, child := range r.Results {
			for _, it := range child.Items {
				if it.Conflict != nil {
					writeAdvice(out, child.Machine+" "+it.ID, it.System, it.Conflict)
				}
			}
		}
		return
	}
	name := r.Machine
	if name == "" {
		name = r.Scope
	}
	fmt.Fprintf(out, "%s  %s  %s", cleanColumn(name), cleanColumn(r.Platform), cleanColumn(r.State))
	if r.DKVersion != "" && r.Action != "inspect" {
		fmt.Fprint(out, "  dk ", cleanColumn(r.DKVersion))
	}
	if r.Reason != "" {
		fmt.Fprint(out, "  ", cleanColumn(r.Reason))
	}
	fmt.Fprintln(out)
	if r.Revision != "" {
		fmt.Fprintln(out, "  revision", cleanColumn(r.Revision))
	}
	if r.PlanID != "" && r.Action != "status" {
		fmt.Fprintln(out, "  plan    ", cleanColumn(r.PlanID))
	}
	for _, i := range r.Items {
		name := i.ID
		if strings.HasPrefix(i.ID, "core:") && i.Action == "install" {
			i.ID += " via " + i.Via
		}
		if strings.HasPrefix(i.ID, "feature:") && strings.Contains(i.Via, "/") {
			i.ID = "plugin:" + i.Via
		}
		version := i.Version
		if i.Via == "native" {
			i.ID += " (native)"
		}
		if i.Desired != "" && i.Desired != "present" && version != i.Desired && i.State != "ready" {
			if version != "" {
				version += " → "
			}
			version += i.Desired
		}
		fmt.Fprintf(out, "  %-25s %-11s %-9s %s\n", cleanColumn(i.ID), cleanColumn(i.State), cleanColumn(i.Action), cleanColumn(strings.TrimSpace(strings.Join([]string{version, i.Reason, i.Path}, "  "))))
		if strings.HasPrefix(name, "feature:") {
			writePluginDetails(out, i)
		}
		if i.Global != "" && i.Global != i.Path {
			fmt.Fprintln(out, "    Global command", cleanColumn(i.Global))
		}
		if i.RetireVersion != "" && i.State == "pending" {
			fmt.Fprintln(out, "    Remove after verification", cleanColumn(strings.TrimPrefix(i.ID, "tool:")+"@"+i.RetireVersion))
			if i.ID == "tool:python" {
				fmt.Fprintln(out, "    Virtual environments linked to this Python may need to be recreated. dk does not scan projects.")
			}
		}
		for _, cmd := range i.AppCommands {
			state := cmd.Path
			if state == "" {
				state = "not found"
			}
			fmt.Fprintf(out, "    %-23s %s\n", cleanColumn(cmd.Name), cleanColumn(state))
		}
		if i.Installer == bootstrap.PackageInstaller && i.Action == "install" {
			switch i.State {
			case "pending":
				fmt.Fprintln(out, "    Homebrew runs the .pkg after other installs and may ask for an administrator password.")
			case "ready":
				fmt.Fprintln(out, "    Open the installed app to complete any permissions or sign-in.")
			}
		}
		switch i.Reason {
		case "app_setup_pending":
			fmt.Fprintln(out, "    App present. Open the app to finish setup, then run dk plan with this selection.")
		case "multiple_app_copies", "invalid_app_bundle", "app_identity_mismatch":
			fmt.Fprintln(out, "    Review the app in /Applications and ~/Applications. dk will not replace or delete it.")
		case "cli_cask_unavailable":
			fmt.Fprintln(out, "    Check the Homebrew cask, its checksum and the expected CLI binary. No app or package installer is allowed for this command.")
		case "alternate_installation", "cask_link_missing":
			fmt.Fprintln(out, "    Review the existing Homebrew installation and global link before installing another copy.")
		case "app_cask_unavailable":
			fmt.Fprintln(out, "    Check Homebrew, the cask token and its app name. Review any existing Homebrew receipt.")
		case "app_installer_changed":
			fmt.Fprintln(out, "    The Homebrew install method differs from the catalog. Review the cask before changing the installer setting.")
		case "app_install_failed", "app_verification_failed":
			fmt.Fprintln(out, "    Check Homebrew and the installed app or CLI. Review dk plan before retrying.")
		case "custom_native_path":
			fmt.Fprintln(out, "    Review custom install paths before adding a native CLI. Check CODEX_HOME and CODEX_INSTALL_DIR for Codex or XDG_DATA_HOME for Claude.")
		case "native_timeout", "native_probe_failed", "native_unrecognized_version", "native_version_mismatch":
			fmt.Fprintln(out, "    Unable to verify the native CLI version. Check its --version output before retrying.")
		case "native_installer_changed":
			fmt.Fprintln(out, "    The official installer differs from the reviewed SHA-256. Check for a dk update before retrying.")
		case "native_download_failed", "native_install_failed":
			fmt.Fprintln(out, "    The native installer could not finish in its temporary home. Retry dk setup after checking connectivity.")
		case "native_verification_failed", "native_layout_invalid":
			fmt.Fprintln(out, "    Check the vendor installation, signature and version. dk will not replace an unverified executable.")
		case "version_cleanup_pending":
			fmt.Fprintln(out, "    New version selected. Review dk plan and retry dk setup to finish cleanup.")
		case "global_packages_present":
			fmt.Fprintln(out, "    Additional packages or commands were found in this installation. Review them before replacing it.")
		}
		for _, link := range i.Bundled {
			label := "Link"
			if link.Path == "" {
				label = "Link if bundled"
			}
			fmt.Fprintln(out, "    "+label, cleanColumn(link.Global))
		}
		writeAdvice(out, name, i.System, i.Conflict)
	}
	if len(r.Selected) > 0 {
		fmt.Fprintln(out, "  Selected   ", cleanColumn(strings.Join(r.Selected, ", ")))
	}
	if len(r.Optional) != 0 {
		writeOptions(out, r)
	}
	if r.Scope == "core" && r.Reason == "environment_pending" {
		if r.State == "changes" {
			fmt.Fprintln(out, "Only core tools were previewed. Use --yes --plan-id ID for this stage alone.")
			fmt.Fprintln(out, "Using --yes alone continues into environment setup after installing core tools.")
		} else {
			fmt.Fprintln(out, "The environment has not been applied. Repeat --from to review it once core tools are ready.")
		}
	}
	if r.Reason == "review_core_versions" {
		fmt.Fprintln(out, "Review dk core update on this machine to match the configured versions.")
	}
	for _, row := range r.Results {
		// The enclosing fleet plan owns the revision and approval ID.
		row.PlanID = ""
		row.Revision = ""
		writeHuman(out, row)
	}
}

// A missing cell means the item was not reported by this machine. Only an
// explicit not_found result may be interpreted as an absent installation.
func writeFleetStatus(out io.Writer, r environment.Report) {
	fmt.Fprintf(out, "Environment %s  %s\n", cleanColumn(r.Revision), cleanColumn(r.State))
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	values := make([]map[string]string, len(r.Results))
	var keys []string
	seen := map[string]bool{}
	for index, m := range r.Results {
		cells := map[string]string{
			"Machine":  m.Machine,
			"Platform": m.Platform,
			"dk":       m.DKVersion,
			"Status":   strings.TrimSpace(m.State + " " + m.Reason),
		}
		for _, it := range m.Items {
			if !strings.Contains(it.ID, ":") {
				continue
			}
			if !seen[it.ID] {
				keys = append(keys, it.ID)
				seen[it.ID] = true
			}
			cells[it.ID] = statusCell(it)
		}
		values[index] = cells
	}
	slices.Sort(keys)
	for _, key := range append([]string{"Machine", "Platform", "dk", "Status"}, keys...) {
		fmt.Fprint(w, cleanColumn(key))
		for _, cells := range values {
			text := cells[key]
			if text == "" {
				text = "—"
			}
			fmt.Fprintf(w, "\t%s", cleanColumn(text))
		}
		fmt.Fprintln(w)
	}
	_ = w.Flush()
}

func statusCell(it environment.Item) string {
	if (strings.HasPrefix(it.ID, "core:") || it.ID == "tool:mise") && it.Action == "review" && it.Version != "" {
		if it.Desired == it.Version {
			return it.Version + " (host)"
		}
		return it.Version + " → " + it.Desired
	}
	switch it.State {
	case "ready", "found":
		if it.Version != "" {
			return it.Version
		}
	case "pending":
		if it.Desired != "" && it.Desired != "present" {
			if it.Version != "" && it.Version != it.Desired {
				return it.Version + " → " + it.Desired
			}
			return it.Action + " " + it.Desired
		}
		return it.Action
	}
	if it.Reason != "" {
		return it.State + " " + it.Reason
	}
	return it.State
}

func writeAdvice(out io.Writer, label string, system []string, c *environment.Conflict) {
	for _, p := range system {
		fmt.Fprintf(out, "  %s  System fallback (left intact)  %s\n", cleanColumn(label), cleanColumn(p))
	}
	if c == nil {
		return
	}
	fmt.Fprintf(out, "  %s  expected %s  %s\n", cleanColumn(label), cleanColumn(c.Owner), cleanColumn(c.Expected))
	if c.Active != "" {
		fmt.Fprintln(out, "    First on PATH", cleanColumn(c.Active))
	}
	for _, found := range c.Found {
		fmt.Fprintln(out, "    Found", cleanColumn(found.Source), cleanColumn(found.Path))
	}
	if c.Owner == "native" {
		if len(c.Found) > 0 {
			fmt.Fprintln(out, "    Check running sessions and the existing installer's location before switching. dk leaves those files intact.")
		} else {
			fmt.Fprintln(out, "    Check that ~/.local/bin is on PATH in this shell. Then run dk plan.")
		}
	} else if c.Expected != "" && (c.Active == "" || c.Expected != c.Active) && (len(c.Found) == 0 || c.Owner == "homebrew" && len(c.Found) == 1 && c.Found[0].Source == c.Owner) {
		if c.Owner == "homebrew" {
			fmt.Fprintln(out, "  Run dk setup --core to review PATH changes for new shells.")
		}
		fmt.Fprintln(out, `  To check PATH in this shell, run eval "$(dk core shellenv)" and then dk core status.`)
	}
	fmt.Fprintln(out, "  Resolve this conflict first. Optional prompt to copy into your AI assistant")
	fmt.Fprintln(out, "  "+cleanColumn(c.Prompt))
}
