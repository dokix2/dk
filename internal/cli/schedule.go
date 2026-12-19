package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	"github.com/dokix2/dk/internal/schedule"
)

const scheduleHelp = `dk schedule list [--live] [--json]
dk schedule show JOB_ID_OR_LABEL_OR_FILE [--live] [--json]
dk schedule edit PLUGIN.JOB (--every INTERVAL | --at HH:MM[,HH:MM] [--timezone ZONE])
dk schedule enable PLUGIN.JOB
dk schedule disable PLUGIN.JOB
Changes preview by default. To apply, repeat with --yes --plan-id ID.
All commands accept --json. Editing an inactive job only saves its cadence.
An enabled job runs the reviewed action repeatedly, including external effects.
Use disable to revoke approval and remove the owned registration.
"available" means a declaration with no observed registration.
"file_present" means the file exists. Use --live to check the current session.
--live also queries the OS scheduler once. Discovery never runs a job.`

func scheduleCommand(ctx context.Context, svc schedule.Service, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		_, e := fmt.Fprintln(out, scheduleHelp)
		return e
	}
	switch args[0] {
	case "edit", "enable", "disable":
		return changeSchedule(ctx, svc, args, out)
	case "dispatch":
		if len(args) != 4 || args[2] != "--registration" {
			return errors.New(scheduleHelp)
		}
		return svc.Dispatch(ctx, args[1], args[3])
	}
	fs := flag.NewFlagSet("schedule", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	live := fs.Bool("live", false, "query the current OS session")
	asJSON := fs.Bool("json", false, "print one JSON object")
	words, err := parseInterleaved(fs, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		_, err = fmt.Fprintln(out, scheduleHelp)
		return err
	}
	if err != nil {
		return errors.New(scheduleHelp)
	}
	var report schedule.Report
	switch {
	case args[0] == "list" && len(words) == 0:
		report, err = svc.List(ctx, *live)
	case args[0] == "show" && len(words) == 1:
		report, err = svc.Show(ctx, words[0], *live)
	default:
		return errors.New(scheduleHelp)
	}
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(report)
	}
	_, err = fmt.Fprint(out, scheduleText(report, args[0] == "show"))
	return err
}

func scheduleText(report schedule.Report, detail bool) string {
	var b strings.Builder
	for _, p := range report.Issues {
		fmt.Fprintln(&b, "!", p)
	}
	if len(report.Jobs) == 0 && len(report.Issues) == 0 {
		b.WriteString("No DK schedules or job declarations found.\n")
	}
	for _, job := range report.Jobs {
		fmt.Fprintf(&b, "%s  [%s]  %s\n", job.DisplayName, job.ID, describeState(job.State))
		if settings := job.Setting; settings != nil {
			fmt.Fprintf(&b, "  %s · %s\n", settings.Phase, whenText(settings.When))
			writeAttempt(&b, settings.Last)
		}
		if detail && job.Declared {
			cadence := whenText(schedule.Cadence{Every: job.Every, At: job.At, Timezone: job.Timezone})
			fmt.Fprintf(&b, "  %s@%s · %s · default %s\n", job.Plugin, job.Version, job.Action, cadence)
			fmt.Fprintf(&b, "  Expected OS label  %s\n", job.ExpectedLabel)
		}
		for _, reg := range job.Registrations {
			fmt.Fprintf(&b, "  OS label  %s · %s", reg.Label, describeState(reg.State))
			if len(reg.Issues) > 0 {
				fmt.Fprintf(&b, " · %s", strings.Join(reg.Issues, ", "))
			}
			b.WriteByte('\n')
			if detail {
				for _, field := range []struct{ label, path string }{{"Registration", reg.File}, {"Service", reg.ServiceFile}, {"Executable", reg.Executable}} {
					file := field.path
					if file != "" {
						fmt.Fprintf(&b, "    %-12s  %s\n", field.label, strings.Map(func(r rune) rune {
							if !unicode.IsPrint(r) {
								return '�'
							}
							return r
						}, file))
					}
				}
			}
		}
	}
	return b.String()
}

// Keep stable state codes in JSON and explain the difference between an
// installed offer, an observed file and a live job in terminal output.
func describeState(state string) string {
	switch state {
	case "saved":
		return "saved · inactive"
	case "running_or_interrupted":
		return "running or interrupted · check --live before reviewing the last attempt"
	case "held":
		return "on hold · review last attempt before enabling again"
	case "cleanup_required":
		return "incomplete · review disable to finish cleanup"
	case "available":
		return "available · no registration observed"
	case "file_present":
		return "file present · live status not checked"
	case "not_observed":
		return "not seen in this OS session"
	case "unmatched":
		return "no matching job declaration"
	case "multiple":
		return "multiple registrations — check for duplicates"
	case "check":
		return "needs attention"
	default:
		return state
	}
}

func whenText(c schedule.Cadence) string {
	if c.Every != "" {
		return "every " + c.Every
	}
	return strings.Join(c.At, ", ") + " " + c.Timezone
}

func writeAttempt(w io.Writer, a *schedule.Attempt) {
	if a != nil {
		fmt.Fprintf(w, "  Last attempt  %s  %s %s\n", time.Unix(a.At, 0).Format(time.RFC3339), a.State, a.Code)
	}
}

func changeSchedule(ctx context.Context, svc schedule.Service, args []string, out io.Writer) error {
	op := args[0]
	f := flag.NewFlagSet("schedule "+op, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	asJSON := f.Bool("json", false, "print JSON")
	yes := f.Bool("yes", false, "approve the reviewed plan")
	id := f.String("plan-id", "", "reviewed plan ID")
	var q schedule.Request
	var times string
	if op == "edit" {
		f.StringVar(&q.Every, "every", "", "interval")
		f.StringVar(&times, "at", "", "comma-separated times")
		f.StringVar(&q.Timezone, "timezone", "", "local or IANA timezone")
	}
	words, e := parseInterleaved(f, args[1:])
	if errors.Is(e, flag.ErrHelp) {
		_, e = fmt.Fprintln(out, scheduleHelp)
		return e
	}
	if e != nil || len(words) != 1 || *yes != (*id != "") {
		return errors.New(scheduleHelp)
	}
	q.ID = words[0]
	if times != "" {
		q.At = strings.Split(times, ",")
	}
	r, e := svc.Change(ctx, op, q, *yes, *id)
	if e != nil {
		return e
	}
	if *asJSON {
		e = json.NewEncoder(out).Encode(r)
	} else {
		_, e = fmt.Fprint(out, changeText(r))
	}
	if e != nil {
		return e
	}
	if r.State == "blocked" {
		return ExitCode(2)
	}
	return nil
}

func changeText(r schedule.Change) string {
	var b strings.Builder
	title := "DK · " + r.ID
	if r.Job != nil {
		title = r.Job.DisplayTitle()
	}
	fmt.Fprintf(&b, "%s  [%s]  %s · %s\n", cleanColumn(title), r.ID, r.Action, r.State)
	if r.Reason != "" {
		fmt.Fprintln(&b, "  Check", cleanColumn(r.Reason))
	}
	if r.When.Every != "" || len(r.When.At) > 0 {
		fmt.Fprintln(&b, "  Schedule", whenText(r.When))
	}
	if r.Host != nil {
		fmt.Fprintln(&b, "  Host", cleanColumn(r.Host.Machine), cleanColumn(r.Host.Path))
	}
	for _, path := range r.Files {
		fmt.Fprintln(&b, "  Registration", cleanColumn(path))
	}
	if r.Enabled && r.Mode != "" && r.Job != nil {
		fmt.Fprintf(&b, "  Repeated action  %s@%s · %s (%s)\n", r.Job.Plugin, r.Job.Version, r.Job.Action, r.Mode)
		fmt.Fprintln(&b, "  Input", string(r.Input))
		if len(r.Review) > 0 {
			fmt.Fprintln(&b, "  Review", string(r.Review))
		}
	}
	writeAttempt(&b, r.Previous)
	if r.State == "changes" {
		fmt.Fprintln(&b, "Preview only. Repeat the same request with --yes --plan-id", r.PlanID)
	}
	return b.String()
}
