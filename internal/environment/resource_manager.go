package environment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/features"
	"github.com/dokix2/dk/internal/platform"
	"github.com/dokix2/dk/internal/resources"
	"github.com/dokix2/dk/internal/strictjson"
	wire "github.com/dokix2/dk/protocol/resourcev1"
)

// Only manager releases that explicitly opted in reserve resource verbs.
// Caller-known names or marketplace candidates are never consulted.
func ResourceCommand(p config.Paths, id string, args []string) (bool, error) {
	if !resources.ManagerVerb(args) || !ValidFeatureName(id) {
		return false, nil
	}
	rec, err := installedExecution(p, id)
	if errors.Is(err, features.ErrNotInstalled) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if rec.Capabilities.ManagerVersion() != wire.Version {
		return false, nil
	}
	if args[0] == "resource" || CheckOrigin("manage") != nil {
		return false, ErrInvocation
	}
	return true, nil
}

type processManager struct {
	p       config.Paths
	id      string
	release execution
}

func openManager(p config.Paths, id string) (processManager, error) {
	rec, err := installedExecution(p, id)
	if err != nil {
		return processManager{}, err
	}
	if rec.Capabilities.ManagerVersion() != wire.Version {
		return processManager{}, features.ErrUnsupported
	}
	return processManager{p, id, rec}, nil
}

func (m processManager) Call(ctx context.Context, in wire.Request) (wire.Result, error) {
	var out wire.Result
	in.Schema, in.Manager = wire.Version, m.id
	data, err := json.Marshal(in)
	if err != nil || len(data) > wire.Limit {
		return out, resources.ErrContract
	}
	prepare := func(st features.Status) ([]string, error) {
		// Verify this exact release, even when a concurrent update keeps its ID.
		if st.Version != m.release.Version || st.SHA256 != m.release.SHA256 {
			return nil, ErrPlanChanged
		}
		current, e := installedExecution(m.p, m.id)
		if e != nil || digestJSON(current) != digestJSON(m.release) {
			return nil, ErrPlanChanged
		}
		if e = checkProviders(ctx, m.p, m.id, current); e != nil {
			return nil, e
		}
		env, e := runtimeEnv(ctx, m.p, current)
		if e != nil {
			return nil, e
		}
		return managerEnvironment(m.p.Home, env), nil
	}
	run := func(path string, env []string) (int, error) {
		result, err := platform.RunInput(ctx, 20*time.Second, wire.Limit, m.p.Home, env, bytes.NewReader(data), path, "resource", "v1", in.Op)
		if err != nil {
			return 1, resources.ErrUnavailable
		}
		if strictjson.Decode(result, &out) != nil || out.Schema != wire.Version || out.Manager != m.id || out.Op != in.Op || out.Change != in.Change || out.Key != in.Key() {
			return 1, resources.ErrContract
		}
		if (out.Op != "describe" || out.Error != "") && (out.Offers != nil || out.Descriptions != nil) ||
			(out.Op != "inspect" || out.Error != "") && out.Observation != nil ||
			(out.Op != "prepare" || out.Error != "") && out.Prepared != "" {
			return 1, resources.ErrContract
		}
		if out.Error != "" {
			if !resources.ValidReason(out.Error) {
				return 1, resources.ErrContract
			}
			return 1, managerError(out.Error)
		}
		switch in.Op {
		case "describe":
			if len(in.Choices) == 0 {
				if out.Offers == nil || len(out.Offers) > wire.MaxItems || out.Descriptions != nil {
					return 1, resources.ErrContract
				}
			} else if len(out.Descriptions) != len(in.Choices) || out.Offers != nil {
				return 1, resources.ErrContract
			}
		case "inspect":
			o := out.Observation
			if o == nil || !validSHA256(o.Location) || o.Actual != "" && !validSHA256(o.Actual) || o.Expected != "" && !validSHA256(o.Expected) || o.Readiness != "" && !resources.ValidReason(o.Readiness) {
				return 1, resources.ErrContract
			}
		case "prepare":
			if !validSHA256(out.Prepared) {
				return 1, resources.ErrContract
			}
		case "activate", "detach":
		default:
			return 1, resources.ErrContract
		}
		return 0, nil
	}
	_, err = Registry(m.p).WithVerified(ctx, m.id, prepare, run)
	return out, err
}

// Do not hand the manager the caller's tokens, host executable or approval
// state. This is data minimization, not a sandbox for untrusted binaries.
func managerEnvironment(home string, env []string) []string {
	out := []string{"HOME=" + home, "DK_CALL_PATH=" + managerPath}
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "TMPDIR", "PATH", "LANG", "LC_ALL", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME":
			out = append(out, entry)
		}
	}
	return out
}

type managerError string

func (e managerError) Error() string { return string(e) }

func resourceReason(e error) string {
	var remote managerError
	switch {
	case errors.As(e, &remote):
		return string(remote)
	case errors.Is(e, resources.ErrState):
		return "ownership_unverified"
	case errors.Is(e, resources.ErrContract):
		return "manager_contract"
	case errors.Is(e, resources.ErrMixedMarket):
		return "mixed_market"
	case errors.Is(e, resources.ErrSource):
		return "source_unavailable"
	case errors.Is(e, features.ErrNotInstalled):
		return "manager_missing"
	case errors.Is(e, features.ErrUnsupported):
		return "manager_unsupported"
	case errors.Is(e, ErrPlanChanged):
		return "plan_changed"
	case errors.Is(e, context.Canceled), errors.Is(e, context.DeadlineExceeded):
		return "canceled"
	default:
		return "manager_unavailable"
	}
}

// Every mounted command references its own immutable invocation. A changed
// binding must not turn a stale hook into an invocation of a different tool.
func bindLaunch(r *resources.Record) error {
	l := &r.Link
	if l.Definition.Launch == nil {
		return nil
	}
	exe, err := os.Executable()
	if err != nil || !filepath.IsAbs(exe) {
		return resources.ErrUnavailable
	}
	l.Executable = exe
	l.Reference = digestJSON([]any{r.ID(), r.ManagerSource, r.Source, l.Definition.Launch, l.Definition.Content, l.Definition.Enabled})
	return nil
}
