package environment

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/features"
)

// Only the current branch travels with a process. These markers enforce the
// contract for cooperating programs; they are not an OS security boundary.
const managerPath = "@manager"
const MaxCallDepth = 32

var ErrInvocation = errors.New("plugin_call_denied")

// CheckOrigin is the one gate for nested requests. A caller can query the
// host or dispatch a direct dependency. A manager cannot reenter the host.
func CheckOrigin(mode string) error {
	path := os.Getenv("DK_CALL_PATH")
	if path == "" {
		return nil
	}
	if path == managerPath || mode != "read" && mode != "command" {
		return ErrInvocation
	}
	if len(path) > MaxCallDepth*64 || !validSHA256(os.Getenv("DK_CALL_RELEASE")) {
		return ErrInvocation
	}
	for _, id := range strings.Split(path, ",") {
		if !ValidFeatureName(id) {
			return ErrInvocation
		}
	}
	return nil
}

// CheckCLI allows only the read RPC path or an ordinary command. The RPC
// registry checks the mode of every request, including each batch element.
func CheckCLI(cmd string) error {
	if cmd == "connect" {
		return nil
	}
	if ValidFeatureName(cmd) {
		return CheckOrigin("command")
	}
	return CheckOrigin("builtin")
}

func installedExecution(p config.Paths, id string) (execution, error) {
	if !ValidFeatureName(id) {
		return execution{}, features.ErrNotInstalled
	}
	st, err := Registry(p).Selected(id)
	if err != nil {
		return execution{}, err
	}
	if !st.Installed {
		return execution{}, features.ErrNotInstalled
	}
	rec, err := readExec(p, id, st.Version, st.SHA256)
	if err != nil || rec.info == nil {
		return execution{}, features.ErrIntegrity
	}
	return rec.execution, nil
}

func commandEnvironment(p config.Paths, env []string, exe string, st features.Status, rec execution) ([]string, error) {
	if err := CheckOrigin("command"); err != nil {
		return nil, err
	}
	path := os.Getenv("DK_CALL_PATH")
	if path != "" {
		ids := strings.Split(path, ",")
		if slices.Contains(ids, st.ID) {
			return nil, fmt.Errorf("%w: call_cycle (%s -> %s)", ErrInvocation, strings.Join(ids, " -> "), st.ID)
		}
		if len(ids) >= MaxCallDepth {
			return nil, fmt.Errorf("%w: call_depth", ErrInvocation)
		}
		// A running command must not inherit permissions from a new release.
		caller, err := installedExecution(p, ids[len(ids)-1])
		if err != nil || digestJSON(caller) != os.Getenv("DK_CALL_RELEASE") {
			return nil, fmt.Errorf("%w: caller_changed", ErrInvocation)
		}
		allowed := false
		for _, dep := range caller.release().Selected() {
			if dep.ID == st.ID && dep.Matches(st.Version) && rec.Owner != "" && caller.PluginSources[st.ID] == rec.Owner {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, fmt.Errorf("%w: undeclared_dependency", ErrInvocation)
		}
		path += ","
	}
	return append(env, "DK_EXECUTABLE="+exe, "DK_ENABLED_OPTIONAL="+strings.Join(rec.EnabledOptional, ","), "DK_CALL_PATH="+path+st.ID, "DK_CALL_RELEASE="+digestJSON(rec)), nil
}
