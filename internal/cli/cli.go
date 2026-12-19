// Package cli routes core operations and delegates installed extensions.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
)

// Run resolves a command without loading configuration for help or version.
func Run(args []string, out, errOut io.Writer, version string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprintln(out, "dk — "+environmentHelp)
		return err
	}
	if args[0] == "version" || args[0] == "--version" {
		if len(args) != 1 {
			return errors.New("usage: dk version")
		}
		_, err := fmt.Fprintln(out, version)
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	err := environmentCommand(ctx, args, os.Stdin, out, errOut, version)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	return err
}

// Allow both "search text --json" and "search --json text" without
// reinterpreting the value of an option as another option.
func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	var words []string
	for len(args) > 0 {
		if args[0] == "--" {
			words = append(words, args[1:]...)
			break
		}
		if !strings.HasPrefix(args[0], "-") {
			if strings.TrimSpace(args[0]) == "" {
				return nil, errors.New("expected a non-empty argument")
			}
			words = append(words, args[0])
			args = args[1:]
			continue
		}
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		left := fs.Args()
		if len(left) >= len(args) {
			return nil, errors.New("invalid marketplace option")
		}
		if args[len(args)-len(left)-1] == "--" {
			words = append(words, left...)
			break
		}
		args = left
	}
	var empty string
	fs.Visit(func(f *flag.Flag) {
		if strings.TrimSpace(f.Value.String()) == "" {
			empty = f.Name
		}
	})
	if empty != "" {
		return nil, fmt.Errorf("--%s expects a non-empty value", empty)
	}
	return words, nil
}
