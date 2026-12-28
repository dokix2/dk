package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"

	"github.com/dokix2/dk/internal/service"
)

const serviceHelp = `dk service add NAME --cwd /DIR [--restart on-failure|always] [OPTIONS] -- /PROGRAM [ARGS...]
dk service list
dk service status NAME
dk service logs NAME [--lines 1..1000]
dk service discover                       (macOS user LaunchAgents)
dk service import LABEL --name NAME       (adopt one existing agent in place)
dk service enable | disable NAME          (login only)
dk service start | stop | restart NAME    (current session only)
dk service remove NAME                    (stop first, preserve imported files)

All commands accept --json. Changes preview by default. To apply, repeat
with --yes --plan-id ID. For add, put all dk options before --.
Adding a service saves it disabled and stopped. The default restart policy
is on-failure. Stop also cancels pending restarts until start or next login.`

func serviceCommand(ctx context.Context, svc service.Manager, args []string, out io.Writer) error {
	help := func() error { _, err := fmt.Fprintln(out, serviceHelp); return err }
	if len(args) == 0 || slices.Contains([]string{"help", "-h", "--help"}, args[0]) {
		return help()
	}
	op, args := args[0], args[1:]
	f := flag.NewFlagSet("service "+op, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	asJSON := f.Bool("json", false, "print one JSON object")
	var yes bool
	var plan string
	var lines int
	var q service.Request
	switch op {
	case "list", "status", "discover":
	case "logs":
		f.IntVar(&lines, "lines", 50, "maximum lines per source")
	case "add", "import", "start", "stop", "restart", "enable", "disable", "remove":
		f.BoolVar(&yes, "yes", false, "apply the reviewed plan")
		f.StringVar(&plan, "plan-id", "", "reviewed plan ID")
		if op == "add" {
			f.StringVar(&q.Cwd, "cwd", "", "absolute working directory")
			f.StringVar(&q.Restart, "restart", "", "restart policy")
			if i := slices.Index(args, "--"); i >= 0 {
				q.Argv, args = args[i+1:], args[:i]
			}
		}
		if op == "import" {
			f.StringVar(&q.Name, "name", "", "local service name")
		}
	default:
		return errors.New(serviceHelp)
	}
	words, err := parseInterleaved(f, args)
	if errors.Is(err, flag.ErrHelp) {
		return help()
	}
	want := 1
	if op == "list" || op == "discover" {
		want = 0
	}
	if err != nil || len(words) != want || want == 1 && words[0] == "" || op == "add" && len(q.Argv) == 0 {
		return errors.New(serviceHelp)
	}
	if op == "import" {
		q.Label = words[0]
	} else if want == 1 {
		q.Name = words[0]
	}
	var result any
	switch op {
	case "list", "status":
		result, err = svc.List(ctx, q.Name)
	case "logs":
		result, err = svc.Logs(ctx, q.Name, lines)
	case "discover":
		result, err = svc.Discover(ctx)
	default:
		result, err = svc.Change(ctx, op, q, yes, plan)
	}
	if err != nil {
		return err
	}
	if *asJSON {
		err = json.NewEncoder(out).Encode(result)
	} else {
		_, err = fmt.Fprint(out, serviceText(result))
	}
	if err != nil {
		return err
	}
	if change, ok := result.(service.Change); ok && change.State == "blocked" {
		return ExitCode(2)
	}
	return nil
}

func serviceText(result any) string {
	var b strings.Builder
	printSpec := func(s *service.Spec) {
		if s == nil {
			return
		}
		fmt.Fprintf(&b, "  Command %q\n  Directory %q · restart %s\n", s.Argv, s.Cwd, s.Restart)
	}
	printState := func(o service.Observation) {
		fmt.Fprintf(&b, "%s · login=%t · loaded=%t", o.State, o.Enabled, o.Loaded)
		if o.PID != 0 {
			fmt.Fprintf(&b, " · PID %d", o.PID)
		}
		if o.LastExit != nil {
			fmt.Fprintf(&b, " · last exit %d", *o.LastExit)
		}
		if o.Reason != "" {
			fmt.Fprintf(&b, " · %s", o.Reason)
		}
		if o.Disabled {
			b.WriteString(" · OS disabled")
		}
		if o.Reload {
			b.WriteString(" · reload required")
		}
		b.WriteByte('\n')
	}
	switch v := result.(type) {
	case service.Report:
		if len(v.Services) == 0 {
			b.WriteString("No managed services.\n")
		}
		for _, s := range v.Services {
			fmt.Fprintf(&b, "%s [%s]  ", s.Name, s.Label)
			printState(s.Observation)
			if s.Removing {
				b.WriteString("  Interrupted removal. Review remove again.\n")
			}
			printSpec(s.Spec)
			if s.Spec != nil && s.File != "" {
				fmt.Fprintln(&b, "  Registration", cleanColumn(s.File))
			}
		}
	case service.Discovery:
		if len(v.Agents) == 0 {
			b.WriteString("No external LaunchAgents found.\n")
		}
		for _, agent := range v.Agents {
			fmt.Fprintf(&b, "%s  %s  %s  %s\n", agent.Label, agent.State, agent.Name, cleanColumn(agent.File))
		}
	case service.Logs:
		if len(v.Logs) == 0 {
			b.WriteString("No log paths declared.\n")
		}
		for _, l := range v.Logs {
			fmt.Fprintln(&b, cleanColumn(l.Source))
			if l.Truncated {
				b.WriteString("…\n")
			}
			b.WriteString(strings.Map(func(r rune) rune {
				if r == '\n' || r == '\t' || unicode.IsPrint(r) {
					return r
				}
				return '�'
			}, l.Text))
			if !strings.HasSuffix(l.Text, "\n") {
				b.WriteByte('\n')
			}
		}
	case service.Change:
		fmt.Fprintf(&b, "%s [%s]  %s · %s · %s on %s\n", v.Name, v.Label, v.Action, v.State, v.Target.Backend, cleanColumn(v.Target.Host))
		printSpec(v.Spec)
		if v.Before != nil {
			b.WriteString("  Before  ")
			printState(*v.Before)
			fmt.Fprintln(&b, "  Login file", cleanColumn(v.Before.LoginFile))
			fmt.Fprintln(&b, "  Private file", cleanColumn(v.Before.PrivateFile))
		}
		if v.Original != "" {
			fmt.Fprintln(&b, "  Original SHA-256", v.Original)
		}
		if v.After != nil {
			b.WriteString("  After   ")
			printState(*v.After)
		}
		if v.Reason != "" {
			fmt.Fprintln(&b, "  Check", v.Reason)
		}
		if v.State == "changes" {
			if v.Operation == "add" {
				b.WriteString("  Save disabled and stopped. Place approval options before --.\n")
			}
			if v.Operation == "import" {
				b.WriteString("  Keep the original file and process. Review the source file, including its environment.\n")
			}
			if v.Action == "preserve_original" {
				b.WriteString("  Leave the original in the private location outside LaunchAgents.\n")
			}
			fmt.Fprintln(&b, "Preview only. Repeat the same request with --yes --plan-id", v.PlanID)
		}
	}
	return b.String()
}
