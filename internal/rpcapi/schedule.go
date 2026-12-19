package rpcapi

import (
	"context"

	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/schedule"
)

type scheduleList struct {
	Live bool `json:"live"`
}
type scheduleShow struct {
	Name string `json:"name"`
	Live bool   `json:"live"`
}

func (a *API) registerSchedules() {
	svc := a.runtime.Schedules
	read(a, "schedule.list", func(ctx context.Context, q scheduleList) (any, error) { return svc.List(ctx, q.Live) })
	read(a, "schedule.show", func(ctx context.Context, q scheduleShow) (any, error) { return svc.Show(ctx, q.Name, q.Live) })
	change(a, "schedule.edit", previewOrApply, func(ctx context.Context, in struct {
		schedule.Request
		review
	}, q environment.Request) (any, error) {
		return svc.Change(ctx, "edit", in.Request, q.Yes, q.PlanID)
	})
	for _, op := range []string{"enable", "disable"} {
		change(a, "schedule."+op, previewOrApply, func(ctx context.Context, in struct {
			Name string `json:"name"`
			review
		}, q environment.Request) (any, error) {
			return svc.Change(ctx, op, schedule.Request{ID: in.Name}, q.Yes, q.PlanID)
		})
	}
}
