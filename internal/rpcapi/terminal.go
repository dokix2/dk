package rpcapi

import (
	"context"
	"strings"

	"github.com/dokix2/dk/internal/environment"
)

type terminalInput struct {
	nameInput
	Args []string `json:"args"`
}

// Protocol v1 gives tools and plugins ownership of their terminal. Return a
// checked argument vector only. The caller must show it for user confirmation
// and launch the same trusted dk directly, never concatenate a shell command.
func (a *API) registerTerminals() {
	for _, name := range []string{"env.exec", "plugin.run"} {
		register(a, name, "terminal", func(ctx context.Context, in terminalInput) (any, error) {
			if in.Name == "" || strings.HasPrefix(in.Name, "-") || len(in.Args) > 1024 {
				return nil, invalid
			}
			for _, arg := range in.Args {
				if strings.ContainsRune(arg, 0) {
					return nil, invalid
				}
			}
			argv := []string{"dk"}
			if name == "plugin.run" {
				if managed, e := environment.ResourceCommand(a.runtime.Paths, in.Name, in.Args); e != nil || managed {
					return nil, invalid
				}
				if err := environment.CheckCommand(ctx, a.runtime.Paths, in.Name, in.Args...); err != nil {
					return nil, err
				}
			} else {
				if err := environment.CheckTool(ctx, a.runtime.Paths, in.Name); err != nil {
					return nil, err
				}
				argv = append(argv, "env", "exec")
			}
			argv = append(argv, in.Name)
			return map[string]any{"schema": 1, "mode": "terminal", "argv": append(argv, in.Args...)}, nil
		})
	}
}
