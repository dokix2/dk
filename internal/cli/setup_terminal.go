package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode"

	"github.com/dokix2/dk/internal/environment"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// Keep interactive terminal state in the CLI. JSON, fleet requests and pipes
// must not clear the screen, consume input or implicitly authorize a plan.
type setupTerminal struct {
	input, output int
	out           io.Writer
	color         bool
}

func interactiveTerminal(in io.Reader, out io.Writer) *setupTerminal {
	input, iok := in.(*os.File)
	output, ook := out.(*os.File)
	if !iok || !ook || os.Getenv("TERM") == "dumb" ||
		!term.IsTerminal(int(input.Fd())) || !term.IsTerminal(int(output.Fd())) {
		return nil
	}
	return &setupTerminal{int(input.Fd()), int(output.Fd()), out, os.Getenv("NO_COLOR") == ""}
}

// Read keys synchronously so canceling the menu never leaves a goroutine
// reading the next shell command. A lone Escape must not wait for an arrow.
func (t *setupTerminal) read(ctx context.Context, wait int) (byte, error) {
	fds := []unix.PollFd{{Fd: int32(t.input), Events: unix.POLLIN}}
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, err := unix.Poll(fds, wait)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || n == 0 {
			return 0, err
		}
		var key [1]byte
		n, err = unix.Read(t.input, key[:])
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if n == 0 {
			return 0, errPickCanceled
		}
		return key[0], nil
	}
}

func (t *setupTerminal) key(ctx context.Context) (byte, error) {
	k, err := t.read(ctx, 200)
	if err != nil {
		return 0, err
	}
	switch k {
	case 3, 4, 'q', 'Q':
		return 0, errPickCanceled
	case 27:
		prefix, err := t.read(ctx, 100)
		if err != nil {
			return 0, err
		}
		if prefix != '[' && prefix != 'O' {
			return 0, errPickCanceled
		}
		for i := 0; i < 16; i++ {
			code, err := t.read(ctx, 100)
			if err != nil {
				return 0, err
			}
			switch code {
			case 'A':
				return 'k', nil
			case 'B':
				return 'j', nil
			}
			if code == 0 || code >= 0x40 && code <= 0x7e {
				break
			}
		}
		return 0, nil
	}
	return k, nil
}

type menuState struct {
	menu environment.PackageMenu
	checklist
}

type checklist struct {
	cursor  int
	first   int
	checked []bool
}

func newMenu(menu environment.PackageMenu) *menuState {
	s := &menuState{menu: menu, checklist: checklist{first: 1, checked: make([]bool, len(menu.Options)+1)}}
	s.checked[0] = true
	if len(menu.Options) > 0 {
		s.cursor = 1
	}
	return s
}

func (s *menuState) selection() environment.PackageChoice {
	var selected []string
	for i, opt := range s.menu.Options {
		if s.checked[i+1] {
			selected = append(selected, opt.Name)
		}
	}
	return environment.PackageChoice{With: strings.Join(selected, ","), Only: !s.checked[0]}
}

func (s *checklist) count() int {
	n := 0
	for _, checked := range s.checked[s.first:] {
		if checked {
			n++
		}
	}
	return n
}

func (s *menuState) handle(k byte) bool {
	if k == 'b' || k == 'B' {
		s.checked[0] = !s.checked[0]
		return false
	}
	return s.checklist.handle(k)
}

func (s *checklist) handle(k byte) bool {
	if len(s.checked) == 0 {
		return false
	}
	switch k {
	case 'j':
		s.cursor = (s.cursor + 1) % len(s.checked)
	case 'k':
		s.cursor = (s.cursor + len(s.checked) - 1) % len(s.checked)
	case ' ':
		s.checked[s.cursor] = !s.checked[s.cursor]
	case 'a', 'A':
		on := s.count() != len(s.checked)-s.first
		for i := s.first; i < len(s.checked); i++ {
			s.checked[i] = on
		}
	case '\r', '\n':
		return slices.Contains(s.checked, true)
	}
	return false
}

func fitLine(s string, width int) string {
	// App names can include double-width glyphs. Never wrap a row into the
	// next option or let terminal controls enter the display.
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, s)
	n := 0
	for i, r := range s {
		n++
		if r > 127 {
			n++
		}
		if n >= width {
			return s[:i] + "…"
		}
	}
	return s
}

type screenText struct {
	strings.Builder
	width int
	color bool
}

func (s *screenText) line(text, style string) {
	if s.color && style != "" {
		fmt.Fprintf(s, "\x1b[%sm", style)
	}
	s.WriteString(fitLine(text, max(1, s.width-3)))
	s.WriteString("\x1b[0m\x1b[K\r\n")
}

func (s *screenText) row(focused, selected bool, label, desc string) {
	mark, prefix, style := "[ ]", "  ", ""
	if selected {
		mark, style = "[x]", "32"
	}
	if focused {
		prefix, style = "> ", "1;36"
	}
	s.line(fmt.Sprintf(" %s%s  %-20s  %s", prefix, mark, label, desc), style)
}

func (s *menuState) frame(width, height int, color, apply bool) string {
	screen := screenText{width: width, color: color}
	screen.WriteString("\x1b[H")
	line := screen.line
	count := s.count()
	line(fmt.Sprintf("  dk setup   /   %s", s.menu.Machine), "1;36")
	scope := "Base + "
	if !s.checked[0] {
		scope = ""
	}
	line(fmt.Sprintf("  %s%d of %d optional packages", scope, count, len(s.menu.Options)), "2")
	maxRows := max(1, height-8)
	start := max(0, min(s.cursor-maxRows/2, len(s.checked)-maxRows))
	end := min(len(s.checked), start+maxRows)
	line("", "")
	for i := start; i < end; i++ {
		label := "Base environment"
		desc := fmt.Sprintf("%d tools, %d packages, %d plugins, %d files", s.menu.Tools, s.menu.Packages, s.menu.Features, s.menu.Files)
		if i > 0 {
			opt := s.menu.Options[i-1]
			label = opt.Name
			if opt.App != "" {
				label = appLabel(strings.TrimSuffix(opt.App, ".app"), opt.CLIPackages)
			}
			desc = strings.Join(opt.Packages(), " + ")
			state := ""
			switch s.menu.AppStates[opt.Name] {
			case "ready":
				state = "Installed"
			case "blocked":
				state = "Check setup"
			case "partial":
				state = "Partial install"
			case "pending":
				state = "Not installed"
				if opt.Installer != "" {
					state = ".pkg · admin"
				}
			case "unsupported":
				state = "Unsupported"
			}
			if state != "" {
				if width < 64 {
					desc = state
				} else {
					desc = fmt.Sprintf("%-14s  %s", state, desc)
				}
			}
		}
		screen.row(i == s.cursor, s.checked[i], label, desc)
	}
	if len(s.checked) > maxRows {
		line(fmt.Sprintf("  %d-%d of %d", start+1, end, len(s.checked)), "2")
	} else {
		line("", "")
	}
	if width < 53 {
		line("  ↑↓  Space   A All   B Base", "2")
	} else {
		line("  ↑↓ Move   Space Toggle   A All options   B Base", "2")
	}
	action := "Review"
	if apply {
		action = "Apply"
	}
	if !s.checked[0] && count == 0 {
		line("  Select at least one item or press Esc to cancel", "33")
	} else {
		line("  Enter "+action+"   Esc Cancel", "1")
	}
	screen.WriteString("\x1b[J")
	return screen.String()
}

type menuScreen interface {
	handle(byte) bool
	frame(width, height int, color, apply bool) string
}

func (t *setupTerminal) pick(ctx context.Context, menu environment.PackageMenu, apply bool) (environment.PackageChoice, error) {
	s := newMenu(menu)
	if err := t.show(ctx, s, apply); err != nil {
		return environment.PackageChoice{}, err
	}
	return s.selection(), nil
}

func (t *setupTerminal) show(ctx context.Context, s menuScreen, apply bool) (err error) {
	initial, err := term.MakeRaw(t.input)
	if err != nil {
		return err
	}
	defer func() {
		_, endErr := io.WriteString(t.out, "\x1b[0m\x1b[?25h\x1b[?1049l")
		err = errors.Join(err, endErr, term.Restore(t.input, initial))
	}()
	if _, err = io.WriteString(t.out, "\x1b[?1049h\x1b[?25l"); err != nil {
		return err
	}
	var width, height int
	dirty := true
	for {
		w, h, e := term.GetSize(t.output)
		if e != nil || w <= 0 || h <= 0 {
			w, h = 80, 24
		}
		if dirty || width != w || height != h {
			width, height = w, h
			if _, err = io.WriteString(t.out, s.frame(w, h, t.color, apply)); err != nil {
				return err
			}
		}
		k, e := t.key(ctx)
		if e != nil {
			return e
		}
		dirty = k != 0
		if s.handle(k) {
			return nil
		}
	}
}

// Confirmation runs in the normal screen so the reviewed plan remains in
// scrollback. The default answer and every cancel key leave it untouched.
func (t *setupTerminal) confirm(ctx context.Context) (ok bool, err error) {
	initial, err := term.MakeRaw(t.input)
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, term.Restore(t.input, initial)) }()
	if _, err = fmt.Fprint(t.out, "Apply these changes? [y/N] "); err != nil {
		return false, err
	}
	for {
		k, e := t.key(ctx)
		if e != nil && !errors.Is(e, errPickCanceled) {
			return false, e
		}
		if e != nil || k == 'n' || k == 'N' || k == '\r' || k == '\n' {
			_, err = fmt.Fprint(t.out, "No\r\n")
			return false, err
		}
		if k == 'y' || k == 'Y' {
			_, err = fmt.Fprint(t.out, "Yes\r\n")
			return true, err
		}
	}
}
