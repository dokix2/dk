// Package resourcev1 contains the data-only contract between a dk host and
// a resource manager. Protocol v1 uses one request and one response per child.
// Keep this file independent of the host and manager implementations.
package resourcev1

import "encoding/json"

const Version = 1
const Limit = 1 << 20
const MaxItems = 512

// Declaration opts an entire plugin into the complete management lifecycle.
type Declaration struct {
	Version int `json:"version"`
}

// Reserved names are routed by the host only for a registered manager.
func Reserved(verb string) bool {
	switch verb {
	case "list", "status", "install", "sync", "remove", "market", "resource":
		return true
	}
	return false
}

func (d *Declaration) Compatible(actions map[string]string) bool {
	if d == nil {
		return true
	}
	if d.Version != Version {
		return false
	}
	for name := range actions {
		if Reserved(name) {
			return false
		}
	}
	return true
}

type Plugin struct {
	ID       string `json:"id"`
	From     string `json:"from"`
	Exact    string `json:"exact,omitempty"`
	Min      string `json:"min,omitempty"`
	Before   string `json:"before,omitempty"`
	Optional bool   `json:"optional,omitempty"`
}
type Tool struct {
	Tool    string `json:"tool"`
	Phase   string `json:"phase"`
	Version string `json:"version,omitempty"`
}

// Launch identifies a single declared provider. Only fixed argv is accepted.
type Launch struct {
	Plugin string   `json:"plugin,omitempty"`
	Tool   string   `json:"tool,omitempty"`
	Args   []string `json:"args"`
}
type Definition struct {
	Schema  int             `json:"schema"`
	Manager string          `json:"manager"`
	Key     string          `json:"key"`
	State   string          `json:"state"`
	Version string          `json:"version,omitempty"`
	Content string          `json:"content_sha256,omitempty"`
	Plugins []Plugin        `json:"requires_plugins,omitzero"`
	Tools   []Tool          `json:"requires,omitempty"`
	Enabled []string        `json:"enabled_optional,omitzero"`
	Launch  *Launch         `json:"launch,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}
type Choice struct {
	Item   string `json:"item"`
	Target string `json:"target"`
	// Omitted when listing. An empty slice is an explicit empty selection.
	Enabled []string `json:"enabled_optional,omitzero"`
}
type Description struct {
	Item       string     `json:"item"`
	Target     string     `json:"target"`
	Definition Definition `json:"definition"`
	// Non-sensitive details to review before installing, e.g. event or endpoint.
	Detail string `json:"detail,omitempty"`
}
type Offer struct {
	Item    string   `json:"item"`
	Version string   `json:"version"`
	Targets []string `json:"targets"`
	Content string   `json:"content_sha256"`
}
type Link struct {
	Description
	// A receipt for this one managed fragment. Never the whole user file.
	Stamp      string `json:"stamp,omitempty"`
	Reference  string `json:"reference,omitempty"`
	Executable string `json:"executable,omitempty"`
}
type Request struct {
	Schema   int      `json:"schema"`
	Manager  string   `json:"manager"`
	Op       string   `json:"op"`
	Root     string   `json:"root,omitempty"`
	Choices  []Choice `json:"choices,omitempty"`
	Previous *Link    `json:"previous,omitempty"`
	Desired  *Link    `json:"desired,omitempty"`
	Change   string   `json:"change_id,omitempty"`
	Prepared string   `json:"prepared,omitempty"`
}
type Observation struct {
	// Actual and Expected are per-fragment content digests. Empty means absent.
	Actual   string `json:"actual,omitempty"`
	Expected string `json:"expected,omitempty"`
	// Location identifies the effective physical slot, without exposing a path.
	Location  string `json:"location"`
	Readiness string `json:"readiness,omitempty"`
}
type Result struct {
	Schema       int           `json:"schema"`
	Manager      string        `json:"manager"`
	Op           string        `json:"op"`
	Change       string        `json:"change_id,omitempty"`
	Key          string        `json:"key,omitempty"`
	Error        string        `json:"error,omitempty"`
	Offers       []Offer       `json:"offers,omitzero"`
	Descriptions []Description `json:"descriptions,omitzero"`
	Observation  *Observation  `json:"observation,omitempty"`
	Prepared     string        `json:"prepared,omitempty"`
}

func (r Request) Key() string {
	if r.Desired != nil {
		return r.Desired.Definition.Key
	}
	if r.Previous != nil {
		return r.Previous.Definition.Key
	}
	return ""
}
func (r Request) Reply() Result {
	return Result{Schema: Version, Manager: r.Manager, Op: r.Op, Change: r.Change, Key: r.Key()}
}
