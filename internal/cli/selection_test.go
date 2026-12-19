package cli

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/app"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/environment"
)

type scriptedSelection struct {
	t             *testing.T
	screens       [][]string
	approve       bool
	beforeConfirm func()
	confirmations int
}

func (s *scriptedSelection) show(_ context.Context, view menuScreen, immediate bool) error {
	menu := view.(*selectionMenu)
	if immediate || len(s.screens) == 0 {
		s.t.Fatal("unexpected selection", menu.title)
	}
	desired := s.screens[0]
	s.screens = s.screens[1:]
	if desired == nil {
		return errPickCanceled
	}
	for i, row := range menu.rows {
		if menu.checked[i] != slices.Contains(desired, row.id) {
			menu.cursor = i
			menu.handle(' ')
		}
	}
	if !menu.handle('\r') || !slices.Equal(menu.selected(), desired) {
		s.t.Fatal(menu.title, menu.selected(), desired)
	}
	return nil
}

func (s *scriptedSelection) confirm(context.Context) (bool, error) {
	s.confirmations++
	if s.beforeConfirm != nil {
		s.beforeConfirm()
	}
	return s.approve, nil
}

func TestSelectionOnlySharedItems(t *testing.T) {
	c := environment.Choices{Local: "laptop", Machines: []environment.MachineChoices{
		{Name: "desk", Items: []environment.Choice{{ID: "tool:node", Label: "node", Version: "22"}, {ID: "app:desk", Label: "Desk App"}}},
		{Name: "laptop", Items: []environment.Choice{{ID: "tool:node", Label: "node", Version: "24"}, {ID: "app:vpn", Label: "VPN", Installer: "pkg"}}},
	}}
	hosts := machineMenu(c)
	if !slices.Equal(hosts.selected(), []string{"laptop"}) || !strings.Contains(hosts.frame(70, 20, false, false), "This computer") {
		t.Fatal(hosts)
	}
	local := itemMenu(c, hosts.selected())
	if local.handle('\r') || len(local.rows) != 2 || !strings.Contains(local.frame(80, 20, false, false), ".pkg · admin") {
		t.Fatal(local)
	}
	hosts.handle('a')
	common := itemMenu(c, hosts.selected())
	if len(common.rows) != 1 || !strings.Contains(common.frame(92, 23, true, false), "Varies by machine") {
		t.Fatal(common)
	}
	common.handle(' ')
	if !common.handle('\r') || !slices.Equal(common.selected(), []string{"tool:node"}) {
		t.Fatal(common)
	}
	hosts.handle('a')
	if hosts.handle('\r') {
		t.Fatal("empty machine selection")
	}
}

func TestSelectInteractivePreviewApprovalAndRetry(t *testing.T) {
	s, src := packageSandbox(t)
	s.run("setup", "--from", src, "--yes")
	p, err := config.PathsForUser()
	if err != nil {
		t.Fatal(err)
	}
	runtime := app.Headless(p, "test")
	var out bytes.Buffer
	log := filepath.Join(s.home, "applies")
	baseline := s.read(log)
	selected := []string{"package:browser"}
	for _, pick := range [][]string{nil, selected} {
		term := &scriptedSelection{t: t, screens: [][]string{pick}}
		if err = chooseSetup(t.Context(), runtime, term, &out); err != nil || !strings.Contains(out.String(), "Canceled.") || s.read(log) != baseline {
			t.Fatal(err, out.String())
		}
		out.Reset()
	}
	term := &scriptedSelection{t: t, screens: [][]string{selected}, approve: true}
	if err = chooseSetup(t.Context(), runtime, term, &out); err != nil || term.confirmations != 1 || s.read(log) != baseline+"brew:dk-test-browser\n" {
		t.Fatal(err, out.String(), s.read(log))
	}
	out.Reset()
	term.screens = [][]string{selected}
	if err = chooseSetup(t.Context(), runtime, term, &out); err != nil || term.confirmations != 1 || s.read(log) != baseline+"brew:dk-test-browser\n" {
		t.Fatal("not idempotent", err, out.String())
	}
	s.reject("requires a terminal", "setup", "--select")

	before := s.read(log)
	term.screens = [][]string{{"package:editor"}}
	term.beforeConfirm = func() { s.write(src, s.read(src)+"\n# revision changed\n") }
	if err = chooseSetup(t.Context(), runtime, term, &out); !errors.Is(err, environment.ErrPlanChanged) || s.read(log) != before {
		t.Fatal(err, out.String(), s.read(log))
	}
}
