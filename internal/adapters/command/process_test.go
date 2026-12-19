package command

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dokix2/dk/internal/commands"
	wire "github.com/dokix2/dk/protocol/commandv1"
)

func TestCommandProcess(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "program")
	write := func(script string) {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(`[ "$#" = 1 ] && [ "$1" = '--dk-command-v1' ] || exit 91
echo private >&2
cat
exit 3`)
	in := []byte("$ignored; safe && private input\n")
	runner := Process{}
	env := []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}
	b, code, err := runner.Run(t.Context(), path, env, in)
	if err != nil || code != 3 || string(b) != string(in) {
		t.Fatal(err, code, string(b))
	}
	write("exec /bin/sleep 10")
	ctx, cancel := context.WithTimeout(t.Context(), 130*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, _, err := runner.Run(ctx, path, env, nil); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second {
		t.Fatal(err)
	}
	_, _, err = runner.Run(t.Context(), filepath.Join(dir, "missing"), env, nil)
	if !errors.Is(err, commands.ErrRun) {
		t.Fatal(err)
	}
	write("exec /usr/bin/yes")
	limited, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	b, _, err = runner.Run(limited, path, env, nil)
	if !errors.Is(err, commands.ErrContract) || len(b) > 0 || limited.Err() != nil {
		t.Fatal(err, len(b))
	}
}

func TestCommandLimitBoundary(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := limited{cancel: cancel}
	block := []byte(strings.Repeat("x", 64<<10))
	for n := 0; n < wire.OutputLimit; n += len(block) {
		if _, err := w.Write(block); err != nil {
			t.Fatal(err)
		}
	}
	if ctx.Err() != nil {
		t.Fatal("canceled on boundary")
	}
	if _, err := w.Write([]byte("1")); err != commands.ErrContract || ctx.Err() == nil {
		t.Fatal("accepted excess output")
	}
}
