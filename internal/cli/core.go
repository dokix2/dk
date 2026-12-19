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
	"github.com/dokix2/dk/internal/platform"
)

const coreHelp = `Manage global core tools on this computer.

  dk core install-self [--plan-id ID] [--yes] [--json]
  dk core update-self [--from github:OWNER/REPO] [--version X.Y.Z] [--sha256 HEX] [--yes --plan-id ID] [--json]
  dk core uninstall-self [--yes --plan-id ID] [--json]
  dk core shellenv
  dk core status [TOOL] [--json]
  dk core outdated [TOOL] [--json]
  dk core update [TOOL] [--version X.Y.Z] [--plan-id ID] [--yes] [--json]

Manage git, gh and mise on both platforms, and brew on macOS.
install-self copies the running dk to ~/.local/bin/dk. Run it from the new build.
update-self previews a stable dk release. Development builds require --from. Review the source and digest before approval.
uninstall-self removes only the installed dk. Disable jobs and detach dk launch links first.
On macOS, dk setup --core can configure Git priority for future shells.
shellenv prints optional static PATH setup for sh, zsh and bash.
Use eval "$(dk core shellenv)" for the current shell only.
status reads local versions. outdated contacts release sources.
update previews upgrades through the current owner. On macOS use Homebrew.
Resolve installation conflicts before retrying. Other installations are left intact.
Without --yes, no changes are applied and dk does not prompt.
Use --yes --plan-id ID to approve the plan you reviewed.
Both flags are required for update-self and uninstall-self.
Core tools  https://github.com/dokix2/dk/blob/main/docs/core.md`

func coreCommand(ctx context.Context, runtime app.Runtime, args []string, out, errOut io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprintln(out, coreHelp)
		return err
	}
	if args[0] == "shellenv" {
		if len(args) != 1 {
			return errors.New("usage: dk core shellenv")
		}
		_, err := io.WriteString(out, platform.ShellInit())
		return err
	}
	q := environment.CoreRequest{Action: args[0], DKVersion: runtime.Version}
	f := flag.NewFlagSet("core "+q.Action, flag.ContinueOnError)
	f.SetOutput(errOut)
	f.Usage = func() { fmt.Fprintln(errOut, coreHelp) }
	asJSON := f.Bool("json", false, "print a single JSON report")
	if q.Action == "update" || q.Action == "install-self" || q.Action == "update-self" || q.Action == "uninstall-self" {
		f.BoolVar(&q.Yes, "yes", false, "apply selected changes")
		f.StringVar(&q.PlanID, "plan-id", "", "only apply a matching plan")
	}
	var self environment.SelfUpdateRequest
	if q.Action == "update-self" {
		f.StringVar(&self.From, "from", "", "trusted release repository")
		f.StringVar(&self.SHA256, "sha256", "", "expected lowercase SHA-256")
	}
	if q.Action == "update" || q.Action == "update-self" {
		f.StringVar(&q.Version, "version", "", "select one exact release")
	}
	words, err := parseInterleaved(f, args[1:])
	if err != nil {
		return err
	}
	if len(words) > 1 {
		return errors.New("expected at most one core tool")
	}
	if len(words) == 1 {
		q.Tool = words[0]
	}
	if q.Action == "update-self" {
		if len(words) != 0 {
			return errors.New("usage: dk core update-self [--from github:OWNER/REPO] [--version X.Y.Z] [--sha256 HEX] [--yes --plan-id ID] [--json]")
		}
		self.Version, self.PlanID, self.Yes = q.Version, q.PlanID, q.Yes
		r, e := runtime.Self.Run(ctx, self)
		if e != nil {
			return e
		}
		if *asJSON {
			if err = json.NewEncoder(out).Encode(r); err != nil {
				return err
			}
		} else {
			displaySelfUpdate(out, r)
		}
		if r.State == "blocked" {
			return ExitCode(2)
		}
		return nil
	}
	if q.Action == "uninstall-self" {
		if q.Tool != "" || q.Yes != (q.PlanID != "") {
			return errors.New("usage: dk core uninstall-self [--yes --plan-id ID] [--json]")
		}
		r, e := environment.UninstallSelf(ctx, runtime.Paths, runtime.Schedules.Native, q)
		if e != nil {
			return e
		}
		if *asJSON {
			e = json.NewEncoder(out).Encode(r)
		} else {
			fmt.Fprintln(out, "dk", r.Action, cleanColumn(r.Path), r.State)
			fmt.Fprintln(out, "Only the executable is removed. Settings, plugins and data remain.")
			for _, id := range r.Schedules {
				fmt.Fprintln(out, "  Check registration before removal", cleanColumn(id))
			}
			for _, id := range r.Links {
				fmt.Fprintln(out, "  Check saved invocation", cleanColumn(id))
			}
			for _, issue := range r.Issues {
				fmt.Fprintln(out, "  Check current OS session", cleanColumn(issue))
			}
			if r.State == "changes" {
				fmt.Fprintln(out, "Preview only. Repeat with --yes --plan-id", r.PlanID)
			}
		}
		if e != nil {
			return e
		}
		if r.State == "blocked" {
			return ExitCode(2)
		}
		return nil
	}
	if q.Action == "install-self" {
		r, err := environment.InstallSelf(ctx, runtime.Paths, q)
		if err != nil {
			return err
		}
		if *asJSON {
			return json.NewEncoder(out).Encode(r)
		}
		fmt.Fprintf(out, "dk %s   %s   %s   %s\n", cleanColumn(r.Version), r.Action, cleanColumn(r.Path), r.State)
		if r.Current != "" && r.Current != r.Target {
			fmt.Fprintln(out, "Current SHA-256", r.Current)
		}
		fmt.Fprintln(out, "Target SHA-256 ", r.Target)
		if !q.Yes && r.State == "changes" {
			fmt.Fprintln(out, "Plan", r.PlanID)
			fmt.Fprintln(out, "Preview only. Run this same executable with core install-self --yes --plan-id", r.PlanID)
		}
		return nil
	}
	r, err := runtime.Core.Run(ctx, q)
	if err != nil {
		return err
	}
	if *asJSON {
		if err = json.NewEncoder(out).Encode(r); err != nil {
			return err
		}
	} else {
		displayCore(out, r, q.Yes)
	}
	if r.State == "partial" {
		return ExitCode(2)
	}
	return nil
}
func displayCore(out io.Writer, r environment.CoreReport, applied bool) {
	fmt.Fprintf(out, "Core %s   %s   %s\n", r.Action, r.Platform, r.State)
	tw := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	head := []string{"Tool", "Current", "Policy"}
	if r.Action == "outdated" {
		head = append(head, "Latest")
	}
	if r.Action == "update" || r.Action == "outdated" {
		head = append(head, "Target")
	}
	fmt.Fprintln(tw, strings.Join(append(head, "Source", "Action", "Details"), "\t"))
	for _, i := range r.Items {
		detail := strings.ReplaceAll(i.Reason, "_", " ")
		if r.Action == "status" {
			detail = strings.TrimSpace(detail + "  " + i.Path)
		}
		fields := []string{i.Tool, i.Current, i.Policy}
		if r.Action == "outdated" {
			fields = append(fields, i.Latest)
		}
		if r.Action == "update" || r.Action == "outdated" {
			fields = append(fields, i.Target)
		}
		fields = append(fields, i.Source, i.Action, detail)
		for j, v := range fields {
			if v == "" {
				v = "—"
			}
			fields[j] = cleanColumn(v)
		}
		fmt.Fprintln(tw, strings.Join(fields, "\t"))
	}
	_ = tw.Flush()
	for _, it := range r.Items {
		writeAdvice(out, it.Tool, it.System, it.Conflict)
	}
	if r.State == "partial" {
		return
	}
	if !applied && r.PlanID != "" {
		if r.State == "ok" {
			fmt.Fprintln(out, "No changes planned.")
			return
		}
		fmt.Fprintln(out, "Plan", r.PlanID)
		fmt.Fprintln(out, "Preview only. Use --yes to apply all planned changes without per-tool prompts.")
	}
}

func displaySelfUpdate(out io.Writer, r environment.SelfUpdateReport) {
	fmt.Fprintf(out, "dk %s -> %s  %s  %s  %s\n", cleanColumn(r.CurrentVersion), r.Release.Version, r.Action, cleanColumn(r.Path), r.State)
	fmt.Fprintln(out, "Release", r.Release.Source, r.Release.Name, "asset", r.Release.AssetID)
	fmt.Fprintln(out, "Current SHA-256", r.Current)
	fmt.Fprintln(out, "Target SHA-256 ", r.Release.SHA256)
	switch {
	case r.State == "blocked":
		for _, id := range r.Schedules {
			fmt.Fprintln(out, "  Active schedule", cleanColumn(id))
		}
		fmt.Fprintln(out, "Review dk schedule list --live. Disable these jobs separately, then preview again. No jobs were changed.")
	case r.Applied:
		fmt.Fprintln(out, "Reconnect using the installed dk. Review any previously disabled jobs separately.")
	case r.State == "changes":
		fmt.Fprintln(out, "Preview only. Check the repository and digest, then repeat the same command with --yes --plan-id", r.PlanID)
	}
}
