package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/dokix2/dk/internal/app"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/rpcapi"
	"github.com/dokix2/dk/internal/schedule"
	"github.com/dokix2/dk/testdata/scheduletest"
)

// The integration host is available only in marked, disposable homes. It
// reconstitutes a single in-memory registration from a test receipt. No OS
// scheduler, user session or user binary is consulted, even for inspection.
func testSchedule(args []string) error {
	if len(args) < 2 || len(args) > 3 || !schedule.ValidID(args[1]) {
		return schedule.ErrInvalid
	}
	paths, err := config.PathsForUser()
	if err != nil {
		return err
	}
	rt := app.Headless(paths, "test")
	id := args[1]
	saved, err := rt.Schedules.Store.Read(id)
	if err != nil {
		return err
	}
	scheduletest.Attach(&rt, saved.Grant)
	ctx := context.Background()
	if args[0] == "tick" {
		if saved.Grant == nil || len(args) != 3 {
			return schedule.ErrInvalid
		}
		step, err := time.ParseDuration(args[2])
		if err != nil {
			return err
		}
		rt.Schedules.Now = func() time.Time { return time.Unix(saved.Grant.Since, 0).Add(step) }
		err = rt.Schedules.Dispatch(ctx, id, saved.Grant.Generation)
		if errors.Is(err, schedule.ErrDenied) {
			return json.NewEncoder(os.Stdout).Encode("denied")
		}
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode("ok")
	}
	switch args[0] {
	case "enable", "disable", "show":
	default:
		return schedule.ErrInvalid
	}
	input := map[string]any{"name": id}
	if len(args) == 3 {
		input["approved"] = true
		input["plan_id"] = args[2]
	}
	data, _ := json.Marshal(input)
	result, fail := rpcapi.New(rt).Call(ctx, "schedule."+args[0], data)
	if fail != nil {
		return errors.New(fail.Message)
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
