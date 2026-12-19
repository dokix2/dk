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
)

const resourceHelp = `dk MANAGER market add ALIAS SOURCE [--path SUBDIRECTORY]
dk MANAGER market list | market remove ALIAS
dk MANAGER list [--from ALIAS|SOURCE] [--query WORD]
dk MANAGER status [KIND/ID] [--target NAME,...]
dk MANAGER install KIND/ID --target NAME,... --from ALIAS|SOURCE
dk MANAGER sync [KIND/ID] [--target NAME,...] [--machines NAME,...]
dk MANAGER remove KIND/ID --target NAME,...
Sources are separate from executable marketplaces. A local folder uses
./directory. Git repositories use committed HEAD. Local install or sync
can specify --optional ID,... or --no-optional and --source ID=MARKET.
Preview first. To apply, repeat with --yes --plan-id ID. Add --json for JSON.`

func resourceCommand(ctx context.Context, runtime app.Runtime, name string, args []string, out, errOut io.Writer) error {
	q := environment.ResourceRequest{Manager: name, Action: args[0]}
	args = args[1:]
	if q.Action == "market" {
		if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
			_, e := fmt.Fprintln(out, resourceHelp)
			return e
		}
		switch args[0] {
		case "list":
			q.Action = "markets"
		case "add", "remove":
			q.Action = "market_" + args[0]
		default:
			return errors.New(resourceHelp)
		}
		args = args[1:]
	}
	fs := flag.NewFlagSet(name+" "+q.Action, flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.Usage = func() { fmt.Fprintln(errOut, resourceHelp) }
	asJSON := fs.Bool("json", false, "JSON result")
	var approved, disableOptional bool
	var id string
	if q.IsChange() {
		fs.BoolVar(&approved, "yes", false, "approve reviewed plan")
		fs.StringVar(&id, "plan-id", "", "reviewed plan ID")
	}
	if q.Action == "install" || q.Action == "list" {
		fs.StringVar(&q.From, "from", "", "source or alias")
	}
	if q.Action == "list" || q.Action == "install" || q.Action == "market_add" {
		fs.StringVar(&q.Path, "path", "", "subdirectory")
	}
	if q.Action == "list" {
		fs.StringVar(&q.Query, "query", "", "search")
	}
	switch q.Action {
	case "status", "sync", "install", "remove":
		fs.Var(listFlag{&q.Targets}, "target", "one or more target names")
	}
	if q.Action == "sync" {
		fs.Var(listFlag{&q.Machines}, "machines", "one or more configured machines")
		fs.StringVar(&q.Expect, "expect-machine", "", "require this local machine")
	}
	if q.Action == "install" || q.Action == "sync" {
		fs.BoolVar(&disableOptional, "no-optional", false, "disable optional dependencies")
		fs.Var(listFlag{&q.Enabled}, "optional", "optional plugin dependencies")
		fs.Var(sourceFlag{&q.Sources}, "source", "plugin publisher choice")
	}
	words, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	if disableOptional {
		if q.Enabled != nil {
			return errors.New("choose --optional or --no-optional")
		}
		q.Enabled = []string{}
	}
	switch q.Action {
	case "market_add":
		if len(words) != 2 {
			return errors.New(resourceHelp)
		}
		q.Alias, q.From = words[0], words[1]
	case "market_remove":
		if len(words) != 1 {
			return errors.New(resourceHelp)
		}
		q.Alias = words[0]
	case "install", "remove", "sync", "status":
		if len(words) > 1 {
			return errors.New(resourceHelp)
		}
		if len(words) == 1 {
			q.Item = words[0]
		}
	case "list", "markets":
		if len(words) != 0 {
			return errors.New(resourceHelp)
		}
	default:
		return errors.New(resourceHelp)
	}
	if approved != (id != "") {
		return errors.New("review the preview and supply both --yes and --plan-id ID")
	}
	r, err := runtime.Resources.Execute(ctx, q, approved, id)
	if err != nil {
		return err
	}
	if *asJSON {
		err = json.NewEncoder(out).Encode(r)
	} else {
		err = printResources(out, r, true)
	}
	if err != nil {
		return err
	}
	if r.State == "partial" {
		return ExitCode(2)
	}
	return nil
}

// Keep inventory compact. Mutation previews below always show the full
// source, revision, command and requirements. JSON never abbreviates a digest.
func printInventory(out io.Writer, r environment.ResourceReport) error {
	if len(r.Items) == 0 {
		var hint string
		switch r.Action {
		case "markets":
			hint = "No content markets. Use dk " + r.Manager + " market add ALIAS SOURCE."
		case "list":
			hint = "No matching items. See dk " + r.Manager + " market list."
		case "status":
			hint = "No matching connections. See dk " + r.Manager + " list."
		}
		_, err := fmt.Fprintln(out, hint)
		return err
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	line := func(cols ...string) {
		for i, s := range cols {
			if s == "" {
				s = "-"
			}
			cols[i] = cleanColumn(s)
		}
		fmt.Fprintln(w, strings.Join(cols, "\t"))
	}
	switch r.Action {
	case "markets":
		line("MARKET", "TYPE", "SOURCE SHA256")
	case "list":
		line("MARKET", "ITEM", "VERSION", "TARGETS")
	case "status":
		line("MARKET", "ITEM", "VERSION", "TARGET", "STATE", "NOTES")
	}
	for _, v := range r.Items {
		where := v.Alias
		if where == "" && v.Source != "" {
			where = "#" + v.Source[:min(10, len(v.Source))]
		}
		switch r.Action {
		case "markets":
			line(v.Item, v.Detail, v.Source)
		case "list":
			if v.Reason != "" {
				line(v.Item, "", "", v.Reason)
				continue
			}
			line(where, v.Item, v.Version, strings.Join(v.Targets, ","))
		case "status":
			line(where, v.Item, v.Version, v.Target, v.State, strings.TrimSpace(v.Reason+" "+v.Ready))
		}
	}
	return w.Flush()
}

func printResources(out io.Writer, r environment.ResourceReport, top bool) error {
	var text strings.Builder
	fmt.Fprintln(&text, strings.TrimSpace(r.Manager+" "+r.Machine+"  "+r.State+" "+r.Reason))
	if r.Action == "markets" || r.Action == "list" || r.Action == "status" {
		if _, err := io.WriteString(out, text.String()); err != nil {
			return err
		}
		return printInventory(out, r)
	}
	for _, v := range r.Dependencies {
		fmt.Fprintln(&text, " ", strings.TrimSpace(strings.Join([]string{v.Action, v.ID, v.Version, v.Desired, v.Reason, strings.Join(v.Candidates, ", ")}, " ")))
	}
	for _, v := range r.Items {
		version := v.Version
		if v.Desired != "" && v.Desired != version {
			if version != "" {
				version += " → "
			}
			version += v.Desired
		}
		fields := []string{v.Action, v.Alias, v.Item, version, v.Target, strings.Join(v.Targets, ","), v.Ready, v.Reason}
		var info []string
		if v.Recovery != "" && v.Recovery != v.Action {
			info = append(info, cleanColumn(v.Recovery)+" →")
		}
		for _, f := range fields {
			if f != "" {
				info = append(info, cleanColumn(f))
			}
		}
		fmt.Fprintln(&text, " ", strings.Join(info, "  "))
		if v.Detail != "" {
			fmt.Fprintln(&text, "   ", cleanColumn(v.Detail))
		}
		if v.Launch != nil {
			launch, _ := json.Marshal(v.Launch)
			fmt.Fprintln(&text, "   ", "launch", string(launch))
		}
		if v.Source != "" && v.Action != "noop" {
			fmt.Fprintln(&text, "   ", "source", cleanColumn(v.Source))
		}
		if v.Revision != "" && v.Action != "list" && v.Action != "noop" {
			fmt.Fprintln(&text, "   ", "revision", cleanColumn(v.Revision))
		}
		if len(v.Requires) > 0 {
			fmt.Fprintln(&text, "   ", "requires", cleanColumn(strings.Join(v.Requires, ", ")))
		}
	}
	for _, v := range r.Results {
		if err := printResources(&text, v, false); err != nil {
			return err
		}
	}
	if top && r.CanApply {
		fmt.Fprintln(&text, "Preview only. Repeat with --yes --plan-id", r.PlanID)
	}
	_, err := io.WriteString(out, text.String())
	return err
}
