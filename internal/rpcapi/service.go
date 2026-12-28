package rpcapi

import (
	"context"

	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/service"
)

type serviceName struct {
	Name string `json:"name"`
}

func (a *API) registerServices() {
	svc := a.runtime.Services
	read(a, "service.list", func(ctx context.Context, _ empty) (any, error) { return svc.List(ctx, "") })
	read(a, "service.status", func(ctx context.Context, in serviceName) (any, error) {
		if in.Name == "" {
			return nil, invalid
		}
		return svc.List(ctx, in.Name)
	})
	read(a, "service.discover", func(ctx context.Context, _ empty) (any, error) { return svc.Discover(ctx) })
	read(a, "service.logs", func(ctx context.Context, in struct {
		serviceName
		Lines *int `json:"lines"`
	}) (any, error) {
		lines := 50
		if in.Lines != nil {
			lines = *in.Lines
		}
		return svc.Logs(ctx, in.Name, lines)
	})
	change(a, "service.add", previewOrApply, func(ctx context.Context, in struct {
		serviceName
		Argv    []string `json:"argv"`
		Cwd     string   `json:"cwd"`
		Restart *string  `json:"restart"`
		review
	}, q environment.Request) (any, error) {
		spec := service.Spec{Name: in.Name, Argv: in.Argv, Cwd: in.Cwd}
		if in.Restart != nil {
			if *in.Restart == "" {
				return nil, invalid
			}
			spec.Restart = *in.Restart
		}
		return svc.Change(ctx, "add", service.Request{Spec: spec}, q.Yes, q.PlanID)
	})
	change(a, "service.import", previewOrApply, func(ctx context.Context, in struct {
		serviceName
		Label string `json:"label"`
		review
	}, q environment.Request) (any, error) {
		return svc.Change(ctx, "import", service.Request{Spec: service.Spec{Name: in.Name}, Label: in.Label}, q.Yes, q.PlanID)
	})
	for _, op := range []string{"enable", "disable", "start", "stop", "restart", "remove"} {
		change(a, "service."+op, previewOrApply, func(ctx context.Context, in struct {
			serviceName
			review
		}, q environment.Request) (any, error) {
			return svc.Change(ctx, op, service.Request{Spec: service.Spec{Name: in.Name}}, q.Yes, q.PlanID)
		})
	}
}
