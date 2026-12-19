package environment

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/dokix2/dk/internal/commands"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/features"
	wire "github.com/dokix2/dk/protocol/commandv1"
)

// CommandRunner owns finite process I/O. The service selects and verifies
// the executable, invocation stage and request before calling it.
type CommandRunner interface {
	Run(context.Context, string, []string, []byte) ([]byte, int, error)
}

type CommandService struct {
	Paths   config.Paths
	Version string
	Runner  CommandRunner
}

type commandTarget struct {
	mode, scope string
}

// This path is available only to external callers. A plugin may use its
// declared ordinary CLI dependencies, never another RPC approval flow.
func (s CommandService) Execute(ctx context.Context, in commands.Call, approved bool, planID string) (commands.Result, error) {
	var empty commands.Result
	if err := CheckOrigin("review"); err != nil {
		return empty, err
	}
	in, err := in.Normalize()
	if err != nil || approved != (planID != "") || approved && !validSHA256(planID) {
		return empty, commands.ErrInvalid
	}
	if s.Runner == nil {
		return empty, commands.ErrRun
	}

	// Reopening the verified release for apply also detects changes to the
	// active selection, dependencies and tool paths during the planning call.
	target, result, err := s.exchange(ctx, in, exchangeOptions{approved: approved})
	if err != nil {
		return empty, err
	}
	if target.mode == wire.Read || result.State != "ok" {
		return result, nil
	}
	id := digestJSON([]any{"command-v1", target.scope, in, result.Data})
	if !approved {
		result.PlanID, result.CanApply = id, true
		return result, nil
	}
	if planID != id {
		return empty, ErrPlanChanged
	}
	_, result, err = s.exchange(ctx, in, exchangeOptions{approved: true, expected: target.scope, review: result.Data})
	return result, err
}

type exchangeOptions struct {
	approved bool
	expected string
	review   json.RawMessage
	// Scheduling may inspect a read action without performing it, or pin
	// execution exclusively. Ordinary commands keep their existing path.
	preflight bool
	exclusive bool
	release   string
}

func (s CommandService) exchange(ctx context.Context, in commands.Call, opt exchangeOptions) (commandTarget, commands.Result, error) {
	var target commandTarget
	var result commands.Result
	prepare := func(st features.Status) ([]string, error) {
		rec, err := readExec(s.Paths, in.Name, st.Version, st.SHA256)
		if err != nil || rec.info == nil {
			return nil, features.ErrIntegrity
		}
		if opt.release != "" && opt.release != digestJSON(rec.execution) {
			return nil, ErrPlanChanged
		}
		if rec.Capabilities == nil || rec.Capabilities.Commands == nil {
			return nil, commands.ErrUnsupported
		}
		mode := rec.Capabilities.Commands.Actions[in.Action]
		if mode == "" {
			return nil, commands.ErrUnsupported
		}
		if mode == wire.Read && opt.approved {
			return nil, commands.ErrInvalid
		}
		providers, err := verifiedProviders(ctx, s.Paths, in.Name, rec.execution)
		if err != nil {
			return nil, err
		}
		env, err := ordinaryEnvironment(ctx, s.Paths, st, rec.execution)
		if err != nil {
			return nil, err
		}
		scope := digestJSON([]any{s.Version, s.Paths, rec.execution, providers})
		if opt.expected != "" && opt.expected != scope {
			return nil, ErrPlanChanged
		}
		target = commandTarget{mode: mode, scope: scope}
		return env, nil
	}
	run := func(exe string, env []string) (int, error) {
		if opt.preflight && target.mode == wire.Read {
			return 0, nil
		}
		stage, timeout := wire.Read, 15*time.Minute
		if target.mode == wire.Review {
			stage, timeout = wire.Plan, 2*time.Minute
			if opt.expected != "" {
				if !opt.approved || len(opt.review) == 0 {
					return 1, commands.ErrInvalid
				}
				stage, timeout = wire.Apply, 25*time.Minute
			}
		}
		req := wire.Request{Schema: wire.Version, Name: in.Name, Action: in.Action, Input: in.Input, Stage: stage, Review: opt.review}
		data, err := json.Marshal(req)
		if err != nil || len(data) > wire.RequestLimit {
			return 1, commands.ErrInvalid
		}
		if err := ctx.Err(); err != nil {
			return 1, err
		}
		child, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		out, code, e := s.Runner.Run(child, exe, env, data)
		if e == nil {
			result, e = commands.Decode(req, out, code)
		}
		if e != nil {
			// Once a write was handed off we cannot infer rejection from
			// a timeout, a missing response or malformed acknowledgement.
			if stage == wire.Apply {
				result = commands.Unknown(req)
				return 0, nil
			}
			if child.Err() != nil {
				return 1, child.Err()
			}
			if errors.Is(e, commands.ErrContract) {
				return 1, commands.ErrContract
			}
			return 1, commands.ErrRun
		}
		if stage == wire.Apply && result.Error != nil && result.State == "failed" && result.Error.Code == "plan_changed" {
			return 1, ErrPlanChanged
		}
		return 0, nil
	}
	reg := Registry(s.Paths)
	pin := reg.WithVerified
	if opt.exclusive {
		pin = reg.WithExclusive
	}
	_, err := pin(ctx, in.Name, prepare, run)
	return target, result, err
}
