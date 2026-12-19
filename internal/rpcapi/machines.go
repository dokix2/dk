package rpcapi

import (
	"context"

	"github.com/dokix2/dk/internal/adapters/remote"
	"github.com/dokix2/dk/internal/environment"
)

type inspectInput struct {
	Subject string   `json:"subject"`
	SSH     []string `json:"ssh"`
	GitHub  bool     `json:"check_github"`
}
type machineName struct {
	Name string `json:"name"`
}
type machineStatus struct {
	machineName
	All bool `json:"all"`
}
type machineAdd struct {
	review
	machineName
	Host    string `json:"host"`
	User    string `json:"user"`
	Port    *int   `json:"port"`
	Replace bool   `json:"replace"`
}
type machineRemove struct {
	review
	machineName
}
type provisionInput struct {
	review
	Machine string        `json:"machine"`
	Bundle  remote.Bundle `json:"bundle"`
}

func (a *API) registerMachines() {
	read(a, "inspect", func(ctx context.Context, in inspectInput) (any, error) {
		if in.Subject == "" {
			if in.SSH != nil || in.GitHub {
				return nil, invalid
			}
			return environment.Inspect(ctx, a.runtime.Paths, a.runtime.Version), ctx.Err()
		}
		if in.Subject != "bootstrap" && in.Subject != "node" || len(in.SSH) > 128 || in.Subject == "node" && in.GitHub {
			return nil, invalid
		}
		return environment.SurveyMachines(ctx, in.Subject, in.SSH, in.GitHub)
	})
	read(a, "machine.list", func(ctx context.Context, _ empty) (any, error) {
		return a.runtime.Machines.List(ctx)
	})
	read(a, "machine.status", func(ctx context.Context, in machineStatus) (any, error) {
		return a.runtime.Machines.Status(ctx, in.Name, in.All)
	})
	change(a, "machine.add", previewOrApply, func(ctx context.Context, in machineAdd, q environment.Request) (any, error) {
		edit := environment.MachineEdit{Name: in.Name, Host: in.Host, User: in.User, Replace: in.Replace}
		if in.Port != nil {
			if *in.Port == 0 {
				return nil, invalid
			}
			edit.Port = *in.Port
		}
		return a.runtime.Machines.Change(ctx, "add", edit, q)
	})
	change(a, "machine.remove", previewOrApply, func(ctx context.Context, in machineRemove, q environment.Request) (any, error) {
		return a.runtime.Machines.Change(ctx, "remove", environment.MachineEdit{Name: in.Name}, q)
	})
	read(a, "env.machines", func(ctx context.Context, _ empty) (any, error) {
		return environment.ListMachines(ctx, a.runtime.Paths)
	})
	change(a, "machine.provision", previewOrApply, func(ctx context.Context, in provisionInput, q environment.Request) (any, error) {
		if in.Machine == "" || in.Bundle.Platform == "" {
			return nil, invalid
		}
		return environment.ProvisionChange(ctx, a.runtime.Paths, in.Machine, in.Bundle, q)
	})
}
