package rpcapi

import (
	"context"

	"github.com/dokix2/dk/internal/environment"
)

type resourceApproval struct {
	environment.ResourceRequest
	review
}

func (a *API) registerResources() {
	for _, name := range []string{"list", "status", "markets"} {
		read(a, "resource."+name, func(ctx context.Context, in environment.ResourceRequest) (any, error) {
			if in.Action != "" {
				return nil, invalid
			}
			in.Action = name
			return a.runtime.Resources.Execute(ctx, in, false, "")
		})
	}
	read(a, "resource.plan", func(ctx context.Context, in environment.ResourceRequest) (any, error) {
		if !in.IsChange() {
			return nil, invalid
		}
		return a.runtime.Resources.Execute(ctx, in, false, "")
	})
	change(a, "resource.apply", applyOnly, func(ctx context.Context, in resourceApproval, q environment.Request) (any, error) {
		return a.runtime.Resources.Execute(ctx, in.ResourceRequest, q.Yes, q.PlanID)
	})
}
