package rpcapi

import (
	"context"

	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/platform"
)

type toolInput struct {
	Tool string `json:"tool"`
}
type updateInput struct {
	review
	toolInput
	Version string `json:"version"`
}

type selfUpdateInput struct {
	review
	From    string `json:"from"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

func (a *API) registerCore() {
	manager := a.runtime.Core
	for _, op := range []string{"status", "outdated"} {
		read(a, "core."+op, func(ctx context.Context, in toolInput) (any, error) {
			return manager.Run(ctx, environment.CoreRequest{Action: op, DKVersion: a.runtime.Version, Tool: in.Tool})
		})
	}
	change(a, "core.update", previewOrApply, func(ctx context.Context, in updateInput, q environment.Request) (any, error) {
		return manager.Run(ctx, environment.CoreRequest{Action: "update", DKVersion: a.runtime.Version, Tool: in.Tool, Version: in.Version, Yes: q.Yes, PlanID: q.PlanID})
	})
	change(a, "core.install_self", previewOrApply, func(ctx context.Context, _ review, q environment.Request) (any, error) {
		return environment.InstallSelf(ctx, a.runtime.Paths, environment.CoreRequest{Action: "install-self", DKVersion: a.runtime.Version, Yes: q.Yes, PlanID: q.PlanID})
	})
	change(a, "core.update_self", previewOrApply, func(ctx context.Context, in selfUpdateInput, q environment.Request) (any, error) {
		return a.runtime.Self.Run(ctx, environment.SelfUpdateRequest{From: in.From, Version: in.Version, SHA256: in.SHA256, Yes: q.Yes, PlanID: q.PlanID})
	})
	change(a, "core.uninstall_self", previewOrApply, func(ctx context.Context, _ review, q environment.Request) (any, error) {
		return environment.UninstallSelf(ctx, a.runtime.Paths, a.runtime.Schedules.Native, environment.CoreRequest{Action: "uninstall-self", DKVersion: a.runtime.Version, Yes: q.Yes, PlanID: q.PlanID})
	})
	read(a, "core.shellenv", func(context.Context, empty) (any, error) {
		return map[string]any{"schema": environment.Schema, "script": platform.ShellInit()}, nil
	})
}
