package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"strconv"
	"text/tabwriter"

	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/sshhost"
)

const machineHelp = `Manage a local SSH directory. No environment template is required.

  dk machine list [--json]
  dk machine add NAME [--host HOST] [--user USER] [--port PORT] [--replace] [--yes] [--plan-id ID] [--json]
  dk machine remove NAME [--yes] [--plan-id ID] [--json]
  dk machine status [NAME | --all] [--json]

The SSH destination defaults to NAME. Configure keys in ~/.ssh/config.
Changes are previewed unless --yes is given. --replace sets the entire entry.
Only status connects to remote hosts. It defaults to this computer.
These entries never extend the targets of setup --all or resource sync.
Use dk env machines to see the managed inventory.`

func machineCommand(ctx context.Context, service environment.MachineService, args []string, out, log io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		_, err := fmt.Fprintln(out, machineHelp)
		return err
	}
	op := args[0]
	fs := flag.NewFlagSet("machine "+op, flag.ContinueOnError)
	fs.SetOutput(log)
	fs.Usage = func() { fmt.Fprintln(log, machineHelp) }
	asJSON := fs.Bool("json", false, "print structured output")
	var all bool
	var port string
	var edit environment.MachineEdit
	var q environment.Request
	switch op {
	case "list":
	case "status":
		fs.BoolVar(&all, "all", false, "also inspect all listed SSH destinations")
	case "add":
		fs.StringVar(&edit.Host, "host", "", "SSH alias, DNS name or IP address")
		fs.StringVar(&edit.User, "user", "", "SSH username")
		fs.StringVar(&port, "port", "", "SSH port")
		fs.BoolVar(&edit.Replace, "replace", false, "replace the existing local destination")
		fallthrough
	case "remove":
		fs.BoolVar(&q.Yes, "yes", false, "apply the local change")
		fs.StringVar(&q.PlanID, "plan-id", "", "require the reviewed plan")
	default:
		return errors.New("unknown machine command. See dk machine help")
	}
	words, err := parseInterleaved(fs, args[1:])
	if err != nil {
		return err
	}
	if len(words) > 1 || op == "list" && len(words) > 0 || (op == "remove" || op == "add") && len(words) != 1 || all && len(words) != 0 || q.PlanID != "" && !q.Yes {
		return errors.New("invalid machine arguments. See dk machine help")
	}
	if port != "" {
		n, e := strconv.ParseUint(port, 10, 16)
		if e != nil || n == 0 {
			return errors.New("use a port from 1 to 65535")
		}
		edit.Port = int(n)
	}
	if len(words) == 1 {
		edit.Name = words[0]
	}
	var result any
	var state string
	switch op {
	case "list":
		d, e := service.List(ctx)
		if e != nil {
			return e
		}
		state, result = d.State, d
		if !*asJSON {
			w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
			fmt.Fprintln(w, "NAME\tSOURCE\tSSH\tISSUE")
			for _, row := range d.Entries {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", row.Name, row.Source, destination(row.SSH), row.Conflict)
			}
			if e := w.Flush(); e != nil {
				return e
			}
			if d.Environment == "unavailable" {
				fmt.Fprintln(out, "Environment unavailable. Showing the local directory only.")
			}
		}
	case "status":
		report, e := service.Status(ctx, edit.Name, all)
		if e != nil {
			return e
		}
		result, state = report, report.State
		if !*asJSON {
			writeSurvey(out, report.Survey)
			if report.Environment == "unavailable" {
				fmt.Fprintln(out, "Environment unavailable. Showing the local directory only.")
			}
		}
	default:
		r, e := service.Change(ctx, op, edit, q)
		if e != nil {
			return e
		}
		result = r
		if !*asJSON {
			fmt.Fprintf(out, "%s  %s  %s -> %s\n", r.Action, r.Target, destination(r.Before), destination(r.After))
			if r.RetainedBy != "" {
				fmt.Fprintf(out, "Still listed by %s. Only the local registration can be removed here.\n", r.RetainedBy)
			}
			if r.Environment == "unavailable" {
				fmt.Fprintln(out, "Environment unavailable. Check dk env machines before relying on the merged list.")
			}
			if !r.Applied && r.Action != "noop" {
				fmt.Fprintln(out, "Preview only. Apply with --yes --plan-id", r.PlanID)
			}
		}
	}
	if *asJSON {
		if e := json.NewEncoder(out).Encode(result); e != nil {
			return e
		}
	}
	if state == "partial" {
		return ExitCode(2)
	}
	return nil
}

func destination(h *sshhost.Host) string {
	if h == nil {
		return "-"
	}
	label := h.Host
	if h.Port > 0 {
		label = net.JoinHostPort(label, strconv.Itoa(h.Port))
	}
	if h.User != "" {
		label = h.User + "@" + label
	}
	return label
}
