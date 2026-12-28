// Package commandv1 describes the single-request stdio exchange for an
// installed ordinary plugin. It has no dependency on a dk implementation.
package commandv1

import (
	"encoding/json"
	"regexp"
)

const (
	Version      = 1
	Argument     = "--dk-command-v1"
	Read         = "read"
	Review       = "review"
	Plan         = "plan"
	Apply        = "apply"
	InputLimit   = 1 << 20
	ReviewLimit  = 64 << 10
	RequestLimit = InputLimit + ReviewLimit + 1024
	OutputLimit  = 32 << 20
)

type Declaration struct {
	Version       int                     `json:"version"`
	Actions       map[string]string       `json:"actions"`
	ScheduledJobs map[string]ScheduledJob `json:"scheduled_jobs,omitempty"`
}

var identifier = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
var actionName = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)

// ValidID is the portable spelling shared by names and marketplace aliases.
func ValidID(s string) bool { return identifier.MatchString(s) }

// ValidName also excludes built-ins. Check it at registration and installation.
func ValidName(s string) bool {
	switch s {
	case "version", "help", "update", "doctor", "core", "env", "setup", "feature", "inspect", "status", "plan", "provision", "marketplace", "catalog", "plugin", "search", "connect", "schedule", "machine", "service":
		return false
	}
	return ValidID(s)
}

func ValidAction(name string) bool {
	return len(name) <= 63 && actionName.MatchString(name)
}

func (d *Declaration) Valid() bool {
	if d == nil || d.Version != Version || len(d.Actions) == 0 || len(d.Actions) > 64 {
		return false
	}
	for name, mode := range d.Actions {
		if !ValidAction(name) || mode != Read && mode != Review {
			return false
		}
	}
	return validJobs(d.ScheduledJobs, d.Actions)
}

// Review is present only on apply, after the host has recomputed the plan.
// The plugin must compare it with the snapshot it is about to use.
type Request struct {
	Schema int             `json:"schema"`
	Name   string          `json:"name"`
	Action string          `json:"action"`
	Stage  string          `json:"stage"`
	Input  json.RawMessage `json:"input"`
	Review json.RawMessage `json:"review,omitempty"`
}

type Problem struct {
	Code       string  `json:"code"`
	Message    string  `json:"message"`
	Cause      string  `json:"cause,omitempty"`
	HTTPStatus int     `json:"http_status,omitempty"`
	RetryAfter float64 `json:"retry_after_seconds,omitempty"`
}

// Data is a public object or null. Only the plugin defines its contents.
type Response struct {
	Schema int             `json:"schema"`
	Name   string          `json:"name"`
	Action string          `json:"action"`
	Stage  string          `json:"stage"`
	State  string          `json:"state"`
	Data   json.RawMessage `json:"data"`
	Error  *Problem        `json:"error"`
}
