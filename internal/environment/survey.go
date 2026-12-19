package environment

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dokix2/dk/internal/adapters/inventory"
	"github.com/dokix2/dk/internal/adapters/remote"
)

// Survey is separate from a desired-state plan. A machine does not need an
// environment binding or even a copy of dk to appear here.
type Survey struct {
	Schema     int           `json:"schema"`
	Subject    string        `json:"subject"`
	State      string        `json:"state"`
	ObservedAt string        `json:"observed_at"`
	Results    []Observation `json:"results"`
}

type Observation struct {
	Machine string       `json:"machine"`
	Via     string       `json:"via"`
	Reason  string       `json:"reason,omitempty"`
	Preview *PathPreview `json:"remote_path_preview,omitempty"`
	inventory.Snapshot
}

// Preview only the executable a PATH lookup would see. This neither resolves
// a mise selection nor changes the environment used for the actual checks.
type PathPreview struct {
	Tool    string `json:"tool"`
	Path    string `json:"path,omitempty"`
	Source  string `json:"source,omitempty"`
	Version string `json:"version,omitempty"`
}

func previewPath(target string, t inventory.Tool) *PathPreview {
	p := &PathPreview{Tool: t.Name}
	use := func(b inventory.Binary) *PathPreview {
		p.Path, p.Source, p.Version = b.Path, b.Source, b.Version
		return p
	}
	for _, dir := range strings.Split(remote.CommandPath(target), ":") {
		dir = strings.Replace(dir, "$HOME", "~", 1)
		for _, b := range t.Binaries {
			if filepath.Dir(b.Path) == dir {
				return use(b)
			}
		}
	}
	for _, b := range t.Binaries {
		if b.Selected {
			return use(b)
		}
	}
	if t.State == "custom" {
		p.Source = "custom"
	}
	return p
}

// SurveyMachines includes the current process and only explicitly named
// SSH aliases. Validate the entire request before making any connections.
func SurveyMachines(ctx context.Context, subject string, hosts []string, github bool) (Survey, error) {
	check := inventory.Check{Subject: subject, GitHub: github}
	return surveyMachines(ctx, check, hosts, check.Read)
}

func surveyMachines(ctx context.Context, check inventory.Check, hosts []string, read func(context.Context, string) (inventory.Snapshot, error)) (Survey, error) {
	if err := check.Validate(); err != nil {
		return Survey{}, err
	}
	seen := map[string]bool{}
	for _, host := range hosts {
		key := strings.ToLower(host)
		if !inventory.ValidAlias(host) || seen[key] {
			return Survey{}, errors.New("use unique SSH aliases other than local")
		}
		seen[key] = true
	}
	targets := make([]MachineEntry, 1, len(hosts)+1)
	targets[0] = MachineEntry{Name: "local", Source: "local"}
	for _, name := range hosts {
		targets = append(targets, MachineEntry{Name: name, Source: "ssh"})
	}
	return collectSurvey(ctx, check.Subject, targets, func(ctx context.Context, t MachineEntry) (inventory.Snapshot, error) {
		if t.Source == "local" {
			return read(ctx, "")
		}
		return read(ctx, t.Name)
	})
}

// One bounded fan-out for both explicit inspection and saved destinations.
// Each task writes its own row and cannot trigger another round of requests.
func collectSurvey(ctx context.Context, subject string, targets []MachineEntry, read func(context.Context, MachineEntry) (inventory.Snapshot, error)) (Survey, error) {
	s := Survey{Schema: Schema, Subject: subject, State: "ok", ObservedAt: time.Now().UTC().Format(time.RFC3339), Results: make([]Observation, len(targets))}
	var wg sync.WaitGroup
	for n := range min(3, len(targets)) {
		wg.Go(func() {
			for i := n; i < len(targets); i += 3 {
				if ctx.Err() != nil {
					return
				}
				target := targets[i]
				row := Observation{Machine: target.Name, Via: "ssh"}
				if target.Source == "local" {
					row.Via = "local"
				}
				if target.Conflict != "" {
					row.Reason = target.Conflict
					s.Results[i] = row
					continue
				}
				data, err := read(ctx, target)
				if err != nil {
					row.Reason = inventory.Code(err)
				} else {
					row.Snapshot = data
					for _, t := range data.Tools {
						if t.Name == "git" || t.Name == "node" {
							row.Preview = previewPath(data.Platform, t)
							break
						}
					}
				}
				s.Results[i] = row
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return Survey{}, err
	}
	for _, row := range s.Results {
		if row.Reason != "" {
			s.State = "partial"
		}
	}
	return s, nil
}
