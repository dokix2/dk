package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/dokix2/dk/internal/adapters/inventory"
	"github.com/dokix2/dk/internal/environment"
)

func inspectMachines(ctx context.Context, args []string, out, errOut io.Writer) error {
	f := flag.NewFlagSet("inspect "+args[0], flag.ContinueOnError)
	f.SetOutput(errOut)
	f.Usage = func() { fmt.Fprintln(errOut, environmentHelp) }
	var hosts []string
	f.Func("ssh", "also inspect this SSH alias (repeatable)", func(s string) error { hosts = append(hosts, s); return nil })
	gh := f.Bool("check-github", false, "check GitHub API access from each process (bootstrap only)")
	asJSON := f.Bool("json", false, "include all detected binary paths and sources")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return fmt.Errorf("unexpected arguments; see dk env help")
	}
	s, err := environment.SurveyMachines(ctx, args[0], hosts, *gh)
	if err != nil {
		return err
	}
	if *asJSON {
		if err := json.NewEncoder(out).Encode(s); err != nil {
			return err
		}
	} else {
		writeSurvey(out, s)
	}
	if s.State == "partial" {
		return ExitCode(2)
	}
	return nil
}

func binarySummary(b inventory.Binary) string {
	name := b.Source
	if name == "brew-prefix" {
		name = "brew dir"
	}
	fields := []string{name}
	if b.Version != "" {
		fields = append(fields, b.Version)
	}
	if b.Launcher != "" && b.Launcher != "binary" && b.Launcher != "script" {
		fields = append(fields, "→ "+b.Launcher)
	}
	return strings.Join(fields, " ")
}

func surveyCell(t inventory.Tool) string {
	var selected string
	var others []string
	for _, b := range t.Binaries {
		// Keep inactive dispatchers in JSON without counting them as
		// additional runtimes next to a selected command.
		if t.State == "selected" && !b.Selected && b.Source == "shim" {
			continue
		}
		desc := binarySummary(b)
		if b.Selected {
			selected = desc
		} else if !slices.Contains(others, desc) {
			others = append(others, desc)
		}
	}
	others = slices.DeleteFunc(others, func(x string) bool { return x == selected })
	switch t.State {
	case "absent":
		return "not found"
	case "custom":
		selected = "custom"
	case "off_path":
		return "off PATH · " + strings.Join(others, ", ")
	}
	if len(others) > 0 {
		selected += " (also " + strings.Join(others, ", ") + ")"
	}
	return selected
}

func writeSurvey(out io.Writer, s environment.Survey) {
	fmt.Fprintf(out, "Inspect %s   %s\n", s.Subject, s.ObservedAt)
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	var fields []string
	rows := make([]map[string]string, len(s.Results))
	for i, m := range s.Results {
		cells := map[string]string{}
		add := func(k, v string) {
			if !slices.Contains(fields, k) {
				fields = append(fields, k)
			}
			cells[k] = v
		}
		add("Machine", m.Machine)
		add("Session", m.Via)
		if m.Reason != "" {
			add("Platform", m.Reason)
		} else {
			add("Platform", m.Platform)
		}
		for _, tool := range m.Tools {
			add(tool.Name, surveyCell(tool))
			if p := m.Preview; p != nil && p.Tool == tool.Name {
				v := "not found"
				if p.Source != "" {
					v = binarySummary(inventory.Binary{Source: p.Source, Version: p.Version})
				}
				add(tool.Name+" (dk PATH)", v)
			}
		}
		if m.Git != nil {
			add("git user.name", m.Git.Name)
			add("git user.email", m.Git.Email)
		}
		if m.GitHub != nil {
			add("GitHub /user", m.GitHub.User)
		}
		rows[i] = cells
	}
	for _, k := range fields {
		fmt.Fprint(w, k)
		for _, cells := range rows {
			v := cells[k]
			if v == "" {
				v = "—"
			}
			fmt.Fprintf(w, "\t%s", cleanColumn(v))
		}
		fmt.Fprintln(w)
	}
	_ = w.Flush()
	fmt.Fprintln(out, "dk PATH previews remote search order. Off PATH means found elsewhere. Use --json for paths.")
}
