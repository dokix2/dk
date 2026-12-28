// Package rpcapi translates named RPC parameters to the same operations that
// the CLI calls. It owns no installer, SSH session, terminal or persistent state.
package rpcapi

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/dokix2/dk/internal/adapters/bootstrap"
	"github.com/dokix2/dk/internal/app"
	"github.com/dokix2/dk/internal/commands"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/resources"
	"github.com/dokix2/dk/internal/rpc"
	"github.com/dokix2/dk/internal/schedule"
	"github.com/dokix2/dk/internal/service"
)

type method struct {
	mode   string
	invoke func(context.Context, json.RawMessage) (any, error)
}

type API struct {
	runtime app.Runtime
	methods map[string]method
}

func New(runtime app.Runtime) *API {
	a := &API{runtime: runtime, methods: make(map[string]method)}
	a.registerCore()
	a.registerEnvironment()
	a.registerCatalog()
	a.registerMachines()
	a.registerSchedules()
	a.registerServices()
	a.registerTerminals()
	change(a, "plugin.call", previewOrApply, func(ctx context.Context, in struct {
		commands.Call
		review
	}, q environment.Request) (any, error) {
		return a.runtime.Commands.Execute(ctx, in.Call, q.Yes, q.PlanID)
	})
	a.registerResources()
	read(a, "hello", func(context.Context, empty) (any, error) {
		modes := make(map[string]string, len(a.methods))
		for name, entry := range a.methods {
			modes[name] = entry.mode
		}
		return map[string]any{"schema": 1, "version": runtime.Version, "methods": slices.Sorted(maps.Keys(modes)), "modes": modes}, nil
	})
	return a
}

type empty struct{}

var invalid = errors.New("invalid parameters")

func register[T any](a *API, name, mode string, fn func(context.Context, T) (any, error)) {
	if _, exists := a.methods[name]; name == "" || exists {
		panic("duplicate or empty RPC method: " + name)
	}
	a.methods[name] = method{mode, func(ctx context.Context, params json.RawMessage) (any, error) {
		var input T
		if !rpc.Decode(params, &input) {
			return nil, invalid
		}
		return fn(ctx, input)
	}}
}

func read[T any](a *API, name string, fn func(context.Context, T) (any, error)) {
	register(a, name, "read", fn)
}

// Embedding review makes permission explicit in every mutating input. Only
// the transport validates the presence of approval. The operation itself
// recomputes the digest from current state under its normal concurrency guard.
type review struct {
	Approved bool    `json:"approved"`
	PlanID   *string `json:"plan_id"`
}

func (r review) approval() review { return r }

type changeMode string

const (
	previewOrApply changeMode = "review"
	applyOnly      changeMode = "apply"
)

func change[T interface{ approval() review }](a *API, name string, mode changeMode, fn func(context.Context, T, environment.Request) (any, error)) {
	register(a, name, string(mode), func(ctx context.Context, input T) (any, error) {
		r := input.approval()
		q := environment.Request{DKVersion: a.runtime.Version, Action: "setup", Yes: r.Approved}
		if r.Approved {
			if r.PlanID == nil {
				return nil, invalid
			}
			q.PlanID = *r.PlanID
			if b, err := hex.DecodeString(q.PlanID); err != nil || len(b) != 32 || hex.EncodeToString(b) != q.PlanID {
				return nil, invalid
			}
		} else if mode != previewOrApply || r.PlanID != nil {
			return nil, invalid
		}
		return fn(ctx, input, q)
	})
}

func (a *API) Call(ctx context.Context, name string, params json.RawMessage) (any, *rpc.Error) {
	m, ok := a.methods[name]
	if !ok {
		return nil, &rpc.Error{Code: -32601, Message: "Method not found"}
	}
	if err := ctx.Err(); err != nil {
		return nil, callError(err)
	}
	if err := environment.CheckOrigin(m.mode); err != nil {
		return nil, callError(err)
	}
	result, err := m.invoke(ctx, params)
	if err != nil {
		return nil, callError(err)
	}
	return result, nil
}

// Raw diagnostics can contain repository URLs, tokens or command output.
// Only stable error kinds cross the protocol boundary.
func callError(err error) *rpc.Error {
	switch {
	case errors.Is(err, environment.ErrInvocation):
		return &rpc.Error{Code: -32005, Kind: "plugin_call_denied", Message: "This operation is not allowed from a plugin"}
	case errors.Is(err, service.ErrMissing):
		return &rpc.Error{Code: -32021, Kind: "service_missing", Message: "No such managed service"}
	case errors.Is(err, service.ErrState):
		return &rpc.Error{Code: -32022, Kind: "service_state", Message: "Cannot verify the service registry"}
	case errors.Is(err, service.ErrConflict), errors.Is(err, service.ErrOS):
		return &rpc.Error{Code: -32023, Kind: "service_registration", Message: "Check service status and the user session before retrying"}
	case errors.Is(err, service.ErrUnsupported):
		return &rpc.Error{Code: -32024, Kind: "service_unsupported", Message: "Unsupported LaunchAgent or platform"}
	case errors.Is(err, service.ErrLogs):
		return &rpc.Error{Code: -32025, Kind: "service_logs", Message: "Cannot read verified service logs"}
	case errors.Is(err, environment.ErrSchedulesInUse):
		return &rpc.Error{Code: -32018, Kind: "schedule_in_use", Message: "Disable registered jobs before replacing dk"}
	case errors.Is(err, schedule.ErrState):
		return &rpc.Error{Code: -32015, Kind: "schedule_state", Message: "The schedule record could not be verified"}
	case errors.Is(err, schedule.ErrOS), errors.Is(err, schedule.ErrConflict):
		return &rpc.Error{Code: -32016, Kind: "schedule_registration", Message: "Cannot verify the OS registration. Inspect the job before retrying"}
	case errors.Is(err, schedule.ErrHost):
		return &rpc.Error{Code: -32017, Kind: "schedule_host", Message: "Use the installed dk to manage a live schedule"}
	case errors.Is(err, schedule.ErrMissing):
		return &rpc.Error{Code: -32013, Kind: "schedule_missing", Message: "No matching scheduled job"}
	case errors.Is(err, schedule.ErrAmbiguous):
		return &rpc.Error{Code: -32014, Kind: "schedule_ambiguous", Message: "Multiple jobs match that name. Use the full ID"}
	case errors.Is(err, environment.ErrMachineConflict):
		return &rpc.Error{Code: -32019, Kind: "machine_conflict", Message: "Review the local and environment machine entries"}
	case errors.Is(err, environment.ErrMachineStore):
		return &rpc.Error{Code: -32020, Kind: "machine_store", Message: "Could not verify the local machine directory"}
	case errors.Is(err, service.ErrInvalid), errors.Is(err, environment.ErrMachineInput), errors.Is(err, environment.ErrSelfUpdateInput), errors.Is(err, schedule.ErrZone), errors.Is(err, schedule.ErrInvalid), errors.Is(err, schedule.ErrQuery), errors.Is(err, invalid), errors.Is(err, resources.ErrInvalid), errors.Is(err, commands.ErrInvalid):
		return &rpc.Error{Code: -32602, Message: "Invalid params"}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return &rpc.Error{Code: -32001, Kind: "canceled", Message: "Request canceled or timed out"}
	case errors.Is(err, resources.ErrState):
		return &rpc.Error{Code: -32006, Kind: "resource_state", Message: "The ownership record could not be verified"}
	case errors.Is(err, resources.ErrMixedMarket):
		return &rpc.Error{Code: -32009, Kind: "mixed_market", Message: "Register a separate content marketplace"}
	case errors.Is(err, resources.ErrSource):
		return &rpc.Error{Code: -32007, Kind: "resource_source", Message: "The resource market could not be read"}
	case errors.Is(err, resources.ErrContract):
		return &rpc.Error{Code: -32008, Kind: "resource_contract", Message: "The manager returned an invalid response"}
	case errors.Is(err, commands.ErrUnsupported):
		return &rpc.Error{Code: -32010, Kind: "command_unsupported", Message: "Installed plugin does not declare this action"}
	case errors.Is(err, commands.ErrContract):
		return &rpc.Error{Code: -32011, Kind: "command_contract", Message: "Invalid plugin command response"}
	case errors.Is(err, commands.ErrRun):
		return &rpc.Error{Code: -32012, Kind: "command_failed", Message: "Could not run the plugin command"}
	case errors.Is(err, schedule.ErrRunning), errors.Is(err, features.ErrRunning), errors.Is(err, config.ErrLocked):
		return &rpc.Error{Code: -32002, Kind: "busy", Message: "Another setup operation is in progress"}
	case errors.Is(err, service.ErrChanged), errors.Is(err, schedule.ErrChanged), errors.Is(err, environment.ErrPlanChanged):
		return &rpc.Error{Code: -32003, Kind: "plan_changed", Message: "Review the new plan before applying"}
	case errors.Is(err, bootstrap.ErrTerminalRequired):
		return &rpc.Error{Code: -32004, Kind: "terminal_required", Message: "Use a local terminal for this operation"}
	}
	return &rpc.Error{Code: -32000, Kind: "unavailable", Message: "Check the configuration and review the request"}
}
