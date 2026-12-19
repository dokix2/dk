package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/dokix2/dk/internal/app"
	"github.com/dokix2/dk/internal/environment"
)

type selectionTerminal interface {
	show(context.Context, menuScreen, bool) error
	confirm(context.Context) (bool, error)
}

type optionRow struct{ id, label, note string }
type selectionMenu struct {
	checklist
	title, subtitle, next string
	rows                  []optionRow
}

func (s *selectionMenu) selected() []string {
	var ids []string
	for i, row := range s.rows {
		if s.checked[i] {
			ids = append(ids, row.id)
		}
	}
	return ids
}

func (s *selectionMenu) frame(width, height int, color, _ bool) string {
	screen := screenText{width: width, color: color}
	screen.WriteString("\x1b[H")
	screen.line("  dk setup   /   "+s.title, "1;36")
	screen.line("  "+s.subtitle, "2")
	screen.line("", "")
	limit := max(1, height-8)
	start := max(0, min(s.cursor-limit/2, len(s.rows)-limit))
	end := min(len(s.rows), start+limit)
	for i := start; i < end; i++ {
		row := s.rows[i]
		screen.row(i == s.cursor, s.checked[i], row.label, row.note)
	}
	screen.line(fmt.Sprintf("  %d selected    %d–%d of %d", s.count(), start+1, end, len(s.rows)), "2")
	screen.line("  ↑↓ Move   Space Toggle   A All   Esc Cancel", "2")
	if s.count() == 0 {
		screen.line("  Select at least one entry", "33")
	} else {
		screen.line("  Enter "+s.next, "1")
	}
	screen.WriteString("\x1b[J")
	return screen.String()
}

func machineMenu(c environment.Choices) *selectionMenu {
	s := &selectionMenu{title: "Machines", subtitle: "Local by default. SSH starts only at review.", next: "Choose items"}
	for _, host := range c.Machines {
		note := "SSH"
		if host.Name == c.Local {
			note = "This computer"
			s.cursor = len(s.rows)
		}
		s.rows = append(s.rows, optionRow{host.Name, host.Name, note})
		s.checked = append(s.checked, host.Name == c.Local)
	}
	return s
}

// This is only a view of the shared declarations. Each selected machine
// verifies its own profile and dependencies again when producing its plan.
func itemMenu(c environment.Choices, names []string) *selectionMenu {
	s := &selectionMenu{title: "Items", subtitle: strings.Join(names, ", "), next: "Review changes"}
	var order []string
	rows := map[string]optionRow{}
	counts := map[string]int{}
	for _, host := range c.Machines {
		if !slices.Contains(names, host.Name) {
			continue
		}
		for _, it := range host.Items {
			note := it.Group
			if it.Version != "" {
				note += " · " + it.Version
			}
			if it.Installer != "" {
				note += " · ." + it.Installer + " · admin"
			}
			row := optionRow{it.ID, appLabel(it.Label, it.CLIPackages), note}
			if old, ok := rows[it.ID]; !ok {
				order = append(order, it.ID)
				rows[it.ID] = row
			} else if old != row {
				rows[it.ID] = optionRow{it.ID, it.ID, "Varies by machine"}
			}
			counts[it.ID]++
		}
	}
	for _, id := range order {
		if counts[id] == len(names) {
			s.rows = append(s.rows, rows[id])
		}
	}
	s.checked = make([]bool, len(s.rows))
	if len(names) > 1 {
		s.subtitle += "   /   shared items only"
	}
	return s
}

func chooseSetup(ctx context.Context, runtime app.Runtime, term selectionTerminal, out io.Writer) error {
	c, err := environment.SetupChoices(ctx, runtime.Paths)
	if err != nil {
		return err
	}
	choose := func(menu *selectionMenu) error {
		if len(menu.rows) == 0 {
			return errors.New("no shared items declared for this selection")
		}
		return term.show(ctx, menu, false)
	}
	machines := machineMenu(c)
	if len(machines.rows) > 1 {
		err = choose(machines)
	}
	targets := machines.selected()
	items := itemMenu(c, targets)
	if err == nil {
		err = choose(items)
	}
	if errors.Is(err, errPickCanceled) {
		_, err = fmt.Fprintln(out, "Canceled. No changes made.")
		return err
	}
	if err != nil {
		return err
	}
	selected := items.selected()
	if len(targets) == 0 || len(selected) == 0 {
		return errors.New("select machines and items")
	}
	q := environment.Request{DKVersion: runtime.Version, Action: "plan", Select: selected, Targets: targets}
	if len(targets) == 1 && targets[0] == c.Local {
		q.Apps = runtime.Apps
	}
	report, err := environment.Execute(ctx, runtime.Paths, q)
	if err != nil {
		return err
	}
	if report.Revision != c.Revision {
		return environment.ErrPlanChanged
	}
	if !report.CanApply {
		return printReport(out, report, false)
	}
	writeHuman(out, report)
	if report.State == "partial" {
		fmt.Fprintln(out, "Blocked apps will be skipped. Only the pending changes will run.")
	}
	ok, err := term.confirm(ctx)
	if err != nil {
		return err
	}
	if !ok {
		_, err = fmt.Fprintln(out, "Canceled. No changes made.")
		return err
	}
	q.Action, q.PlanID, q.Yes = "setup", report.PlanID, true
	applied, err := environment.Execute(ctx, runtime.Paths, q)
	if err != nil {
		return err
	}
	return printReport(out, applied, false)
}
