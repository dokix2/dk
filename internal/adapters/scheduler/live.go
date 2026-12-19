package scheduler

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/dokix2/dk/internal/schedule"
)

// One bounded query, only on explicit request. Absence from the caller's
// launchd session is not proof that a job was disabled by the user.
func (o Observer) observe(ctx context.Context, out *schedule.Snapshot) {
	var states map[string]string
	var err error
	if o.osName == "darwin" {
		states, err = o.launchd(ctx)
	} else {
		states, err = o.systemd(ctx)
	}
	if err != nil {
		out.Issues = append(out.Issues, "os_query_failed")
		for i := range out.Registrations {
			out.Registrations[i].State = "unknown"
		}
		return
	}
	seen := map[string]bool{}
	for i := range out.Registrations {
		reg := &out.Registrations[i]
		seen[reg.Label] = true
		reg.State = states[reg.Label]
		if reg.State == "" {
			reg.State = "not_observed"
		}
	}
	var labels []string
	for label := range states {
		if !seen[label] && refFor(label) != "" {
			labels = append(labels, label)
		}
	}
	slices.Sort(labels)
	for _, label := range labels {
		out.Registrations = append(out.Registrations, schedule.Registration{
			Label: label, Ref: refFor(label), State: states[label], Issues: []string{"file_not_observed"},
		})
	}
}

var invalidOutput = errors.New("unrecognized OS scheduler output")

func (o Observer) launchd(ctx context.Context) (map[string]string, error) {
	b, err := o.query(ctx, "/bin/launchctl", "list")
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if !slices.Equal(strings.Fields(lines[0]), []string{"PID", "Status", "Label"}) {
		return nil, invalidOutput
	}
	states := map[string]string{}
	for _, line := range lines[1:] {
		f := strings.Fields(line)
		if len(f) < 3 || !candidate(f[2]) {
			continue
		}
		state := "loaded"
		if f[0] != "-" {
			if pid, e := strconv.Atoi(f[0]); e != nil || pid <= 0 {
				return nil, invalidOutput
			}
			state = "running"
		}
		states[f[2]] = state
	}
	return states, nil
}

func (o Observer) systemd(ctx context.Context) (map[string]string, error) {
	b, err := o.query(ctx, "/usr/bin/systemctl", "--user", "list-units", "--all", "--type=timer,service", "--plain", "--no-pager", "--no-legend", "--full")
	if err != nil {
		return nil, err
	}
	states := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if len(f) < 4 {
			return nil, invalidOutput
		}
		name, service := strings.CutSuffix(f[0], ".service")
		if !service {
			var timer bool
			name, timer = strings.CutSuffix(f[0], ".timer")
			if !timer {
				return nil, invalidOutput
			}
		}
		if !candidate(name) {
			continue
		}
		if service {
			switch f[2] {
			case "active", "activating":
				states[name] = "running"
			case "failed":
				states[name] = "failed"
			}
		} else if states[name] != "running" && states[name] != "failed" {
			switch f[2] {
			case "active":
				states[name] = "loaded"
			case "inactive":
				states[name] = "inactive"
			case "failed":
				states[name] = "failed"
			default:
				states[name] = "unknown"
			}
		}
	}
	return states, nil
}
