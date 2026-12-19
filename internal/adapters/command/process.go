// Package command runs one non-interactive exchange, never sharing the RPC
// streams or a terminal with the plugin. No caller-controlled program or argv.
package command

import (
	"bytes"
	"context"

	"github.com/dokix2/dk/internal/commands"
	"github.com/dokix2/dk/internal/platform"
	wire "github.com/dokix2/dk/protocol/commandv1"
)

type Process struct{}

type limited struct {
	buf      bytes.Buffer
	cancel   context.CancelFunc
	exceeded bool
}

func (w *limited) Write(b []byte) (int, error) {
	if w.exceeded || len(b) > wire.OutputLimit-w.buf.Len() {
		w.exceeded = true
		w.cancel()
		return 0, commands.ErrContract
	}
	return w.buf.Write(b)
}

func (Process) Run(ctx context.Context, exe string, env []string, request []byte) ([]byte, int, error) {
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	out := &limited{cancel: cancel}
	code, err := platform.ScopedStreams(child, exe, []string{wire.Argument}, env, bytes.NewReader(request), out, nil)
	if out.exceeded {
		return nil, 1, commands.ErrContract
	}
	if ctx.Err() != nil {
		return nil, 1, ctx.Err()
	}
	if err != nil {
		return nil, 1, commands.ErrRun
	}
	return out.buf.Bytes(), code, nil
}
