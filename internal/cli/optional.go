package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/dokix2/dk/internal/environment"
)

// Both flags set the same selection. Reject repeats instead of allowing
// "--only name --with all" to silently expand the requested operation.
type packageSelection struct {
	req  *environment.Request
	only bool
}

func (s packageSelection) String() string { return s.req.With }

func (s packageSelection) Set(value string) error {
	if s.req.With != "" || strings.TrimSpace(value) == "" {
		return errors.New("supply --with or --only once with a comma-separated list, or all")
	}
	s.req.With, s.req.Only = value, s.only
	return nil
}

var errPickCanceled = errors.New("package selection canceled")

type listFlag struct{ dst *[]string }

func (s listFlag) String() string {
	if s.dst == nil {
		return ""
	}
	return strings.Join(*s.dst, ",")
}

func (s listFlag) Set(value string) error {
	if *s.dst != nil || value == "" {
		return errors.New("supply one non-empty comma-separated list")
	}
	*s.dst = strings.Split(value, ",")
	return nil
}

type packageMenu struct {
	in    io.Reader
	out   io.Writer
	apply bool
	term  *setupTerminal
}

func (m packageMenu) Pick(ctx context.Context, menu environment.PackageMenu) (environment.PackageChoice, error) {
	if m.term != nil {
		return m.term.pick(ctx, menu, m.apply)
	}
	with, err := m.linePick(ctx, menu.Options)
	return environment.PackageChoice{With: with}, err
}

func appLabel(label string, commands map[string]string) string {
	if len(commands) == 0 {
		return label
	}
	return label + " + " + strings.Join(slices.Sorted(maps.Keys(commands)), ", ")
}

func (m packageMenu) linePick(ctx context.Context, options []environment.PackageOption) (string, error) {
	action := "Preview"
	if m.apply {
		action = "Apply"
	}
	if _, err := fmt.Fprintf(m.out, "%s base setup plus optional packages\n", action); err != nil {
		return "", err
	}
	tw := tabwriter.NewWriter(m.out, 0, 4, 2, ' ', 0)
	names := make(map[string]bool, len(options))
	for i, opt := range options {
		names[opt.Name] = true
		desc := strings.Join(opt.Packages(), " + ")
		if opt.Installer != "" {
			desc += " (.pkg, admin)"
		}
		fmt.Fprintf(tw, "  %d\t%s\t%s\t%s\n", i+1, opt.Name, appLabel(opt.App, opt.CLIPackages), desc)
	}
	if err := tw.Flush(); err != nil {
		return "", err
	}
	scanner := bufio.NewScanner(m.in)
	for {
		if _, err := fmt.Fprint(m.out, "Choose names or numbers (1,3), all, or Enter to cancel > "); err != nil {
			return "", err
		}
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return "", err
			}
			return "", errPickCanceled
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			return "", errPickCanceled
		}
		if line == "all" {
			return line, nil
		}
		seen := map[string]bool{}
		chosen := strings.Split(line, ",")
		valid := true
		for i, token := range chosen {
			name := strings.TrimSpace(token)
			if n, err := strconv.Atoi(name); err == nil && n > 0 && n <= len(options) {
				name = options[n-1].Name
			}
			if !names[name] || seen[name] {
				valid = false
				break
			}
			chosen[i], seen[name] = name, true
		}
		if valid {
			return strings.Join(chosen, ","), nil
		}
		fmt.Fprintln(m.out, "Choose each listed package once, or type all by itself.")
	}
}

func selectedPackages(options []environment.PackageOption) []string {
	var selected []string
	for _, opt := range options {
		if opt.Selected {
			selected = append(selected, opt.Name)
		}
	}
	return selected
}

func writeOptions(out io.Writer, r environment.Report) {
	selected := selectedPackages(r.Optional)
	if len(selected) != 0 {
		label := "Optional packages included"
		if r.Only {
			label = "Optional packages only"
		}
		fmt.Fprintf(out, "  %s    %s\n", label, cleanColumn(strings.Join(selected, ", ")))
		if r.Action == "setup" && r.State == "partial" {
			var retry []string
			for _, item := range r.Items {
				if item.State != "failed" || item.Reason != "app_install_failed" && item.Reason != "app_verification_failed" {
					continue
				}
				for _, opt := range r.Optional {
					if opt.Selected && slices.Contains(opt.Packages(), strings.TrimPrefix(item.ID, "package:")) && !slices.Contains(retry, opt.Name) {
						retry = append(retry, opt.Name)
					}
				}
			}
			if len(retry) > 0 {
				fmt.Fprintf(out, "  Retry failed apps in a terminal on this machine with dk setup --only %s --yes\n", cleanColumn(strings.Join(retry, ",")))
			}
		}
		return
	}
	var names []string
	for _, opt := range r.Optional {
		names = append(names, opt.Name)
	}
	fmt.Fprintf(out, "  Optional packages skipped    %s\n", cleanColumn(strings.Join(names, ", ")))
	fmt.Fprintln(out, "  Choose with dk setup --pick, --with NAME,... or --with all.")
}
