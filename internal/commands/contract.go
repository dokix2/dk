// Package commands checks the untrusted process boundary of command v1.
// Domain-specific fields belong to the selected plugin.
package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode"

	"github.com/dokix2/dk/internal/pluginspec"
	wire "github.com/dokix2/dk/protocol/commandv1"
)

var (
	ErrInvalid     = errors.New("invalid plugin command parameters or approval")
	ErrUnsupported = errors.New("installed plugin does not declare this command")
	ErrContract    = errors.New("invalid plugin command response")
	ErrRun         = errors.New("could not run the plugin command")
)

type Call struct {
	Name   string          `json:"name"`
	Action string          `json:"action"`
	Input  json.RawMessage `json:"input,omitempty"`
}

type Result struct {
	wire.Response
	ExitCode int    `json:"exit_code"`
	PlanID   string `json:"plan_id,omitempty"`
	CanApply bool   `json:"can_apply,omitempty"`
}

var inputKey = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
var reason = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// CLI and RPC both use lower-case named parameters, no nulls or duplicate
// fields. Preserve large integers and normalize whitespace and object order.
func (in Call) Normalize() (Call, error) {
	if !pluginspec.ValidCommand(in.Name) || !wire.ValidAction(in.Action) {
		return Call{}, ErrInvalid
	}
	if len(in.Input) == 0 {
		in.Input = json.RawMessage("{}")
	}
	data := bytes.TrimSpace(in.Input)
	if !wire.ValidInput(in.Input) {
		return Call{}, ErrInvalid
	}
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if dec.Decode(&obj) != nil {
		return Call{}, ErrInvalid
	}
	canonical, err := json.Marshal(obj)
	if err != nil || len(canonical) > wire.InputLimit {
		return Call{}, ErrInvalid
	}
	in.Input = canonical
	return in, nil
}

func validProblem(p *wire.Problem) bool {
	return p != nil && reason.MatchString(p.Code) && (p.Cause == "" || reason.MatchString(p.Cause)) &&
		strings.TrimSpace(p.Message) != "" && len(p.Message) <= 2048 &&
		!strings.ContainsFunc(p.Message, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }) &&
		(p.HTTPStatus == 0 || p.HTTPStatus >= 100 && p.HTTPStatus <= 599) && p.RetryAfter >= 0
}

// Permit arbitrary result keys (channel aliases, for instance), but require
// an exact envelope, an explicit error member and a matching exit status.
func Decode(req wire.Request, data []byte, code int) (Result, error) {
	bad := func() (Result, error) { return Result{}, ErrContract }
	if !wire.ValidOutput(data) {
		return bad()
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || len(fields) != 7 {
		return bad()
	}
	for _, key := range []string{"schema", "name", "action", "stage", "state", "data", "error"} {
		if fields[key] == nil {
			return bad()
		}
	}
	var r wire.Response
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || r.Schema != wire.Version || r.Name != req.Name || r.Action != req.Action || r.Stage != req.Stage {
		return bad()
	}
	object := len(r.Data) > 0 && r.Data[0] == '{'
	if !object && string(r.Data) != "null" {
		return bad()
	}
	if r.Error != nil {
		var problem map[string]json.RawMessage
		if json.Unmarshal(fields["error"], &problem) != nil || !validProblem(r.Error) {
			return bad()
		}
		for k, v := range problem {
			if !inputKey.MatchString(k) || string(v) == "null" ||
				k == "cause" && r.Error.Cause == "" || k == "http_status" && r.Error.HTTPStatus == 0 {
				return bad()
			}
		}
	}
	switch r.State {
	case "ok":
		if code != 0 || r.Error != nil || !object || r.Stage == wire.Plan && len(r.Data) > wire.ReviewLimit {
			return bad()
		}
	case "failed", "partial", "unknown":
		if code < 1 || code > 3 || r.Error == nil || r.State == "partial" && !object ||
			r.Stage == wire.Plan && r.State != "failed" {
			return bad()
		}
	default:
		return bad()
	}
	return Result{Response: r, ExitCode: code}, nil
}

func Unknown(req wire.Request) Result {
	return Result{Response: wire.Response{Schema: wire.Version, Name: req.Name, Action: req.Action, Stage: wire.Apply,
		State: "unknown", Error: &wire.Problem{Code: "command_outcome_unknown", Message: "No valid acknowledgement. Check the target before retrying."}}, ExitCode: 1}
}
