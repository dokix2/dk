package schedule

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	wire "github.com/dokix2/dk/protocol/commandv1"
)

// A declaration is an offer. A local grant is permission to run one reviewed
// command, in one host installation, from one generation of OS registration.
const (
	Saved      = "saved"
	Activating = "activating"
	Enabled    = "enabled"
	Disabling  = "disabling"
)

var (
	ErrHost     = errors.New("use the installed ~/.local/bin/dk to manage a live schedule")
	ErrInvalid  = errors.New("invalid schedule request or approval")
	ErrChanged  = errors.New("schedule plan changed, preview again")
	ErrState    = errors.New("schedule record could not be verified")
	ErrOS       = errors.New("cannot verify the user scheduler, check the logged-in session")
	ErrConflict = errors.New("registration is missing, foreign or changed")
	ErrRunning  = errors.New("the scheduled job is busy, retry after it finishes")
	ErrDenied   = errors.New("schedule dispatch requires an active, matching registration")
	ErrZone     = errors.New("invalid or unsupported schedule timezone on this machine")
)

// ErrProbeTimeout marks a read-only scheduler lookup whose own deadline
// elapsed. A mutation, a plugin call or a caller timeout cannot use it.
var ErrProbeTimeout = fmt.Errorf("%w: status lookup timed out", ErrOS)

func hash(v any) string {
	data, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func IsDigest(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

type Cadence struct {
	Every    string   `json:"every,omitempty"`
	At       []string `json:"at,omitempty"`
	Timezone string   `json:"timezone,omitempty"`
}

func (c Cadence) empty() bool { return c.Every == "" && c.At == nil && c.Timezone == "" }

func (c Cadence) normalized() (Cadence, error) {
	if c.At != nil && c.Timezone == "" {
		c.Timezone = "local"
	}
	if !(wire.ScheduledJob{Every: c.Every, At: c.At, Timezone: c.Timezone}).ValidCadence() {
		return Cadence{}, ErrInvalid
	}
	if c.Every != "" {
		d, _ := time.ParseDuration(c.Every)
		switch {
		case d%time.Hour == 0:
			c.Every = fmt.Sprintf("%dh", d/time.Hour)
		case d%time.Minute == 0:
			c.Every = fmt.Sprintf("%dm", d/time.Minute)
		default:
			c.Every = fmt.Sprintf("%ds", d/time.Second)
		}
	} else {
		c.At = slices.Clone(c.At)
		slices.Sort(c.At)
	}
	return c, nil
}

func (c Cadence) Location() (*time.Location, error) {
	if c.Timezone == "" || c.Timezone == "local" {
		return time.Local, nil
	}
	if c.Timezone == "Local" {
		return nil, ErrZone
	}
	location, e := time.LoadLocation(c.Timezone)
	if e != nil {
		return nil, ErrZone
	}
	return location, nil
}

type Identity struct {
	Path    string `json:"path"`
	Machine string `json:"machine"`
	Digest  string `json:"digest"`
}

type Artifact struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type Grant struct {
	Job        Job        `json:"job"`
	Host       Identity   `json:"host"`
	When       Cadence    `json:"when"`
	Scope      string     `json:"scope"`
	Generation string     `json:"generation"`
	Artifacts  []Artifact `json:"artifacts"`
	Since      int64      `json:"since"`
}

type Attempt struct {
	At    int64  `json:"at"`
	State string `json:"state"`
	Code  string `json:"code,omitempty"`
}

// Only the latest attempt is retained. Persisting "running" before a process
// can write makes an interrupted process an explicit hold on the next tick.
type Record struct {
	ID       string   `json:"id"`
	Revision string   `json:"revision"`
	Phase    string   `json:"phase"`
	When     Cadence  `json:"when"`
	Grant    *Grant   `json:"grant,omitempty"`
	Last     *Attempt `json:"last,omitempty"`
}

func (r Record) Held() bool { return r.Last != nil && r.Last.State != "ok" }
func (r Record) Valid() bool {
	if !ValidID(r.ID) || !IsDigest(r.Revision) {
		return false
	}
	if c, e := r.When.normalized(); e != nil || hash(r.When) != hash(c) {
		return false
	}
	if a := r.Last; a != nil {
		if a.At <= 0 || !slices.Contains([]string{"running", "ok", "failed", "partial", "unknown", "held"}, a.State) || len(a.Code) > 64 || strings.IndexFunc(a.Code, func(x rune) bool { return !(x >= 'a' && x <= 'z' || x >= '0' && x <= '9' || x == '_') }) != -1 {
			return false
		}
	}
	g := r.Grant
	if g == nil {
		return r.Phase == Saved
	}
	if r.Phase != Enabled && r.Phase != Activating && r.Phase != Disabling {
		return false
	}
	if g.Job.ID != r.ID || !strings.HasPrefix(r.ID, g.Job.Plugin+".") || g.Job.Version == "" || !wire.ValidAction(g.Job.Action) || !IsDigest(g.Generation) || !IsDigest(g.Scope) || !IsDigest(g.Host.Digest) || !filepath.IsAbs(g.Host.Path) || g.Since < 1 || hash(g.When) != hash(r.When) || len(g.Artifacts) < 1 || len(g.Artifacts) > 3 {
		return false
	}
	for _, f := range g.Artifacts {
		if !filepath.IsAbs(f.Path) || !IsDigest(f.SHA256) {
			return false
		}
	}
	return true
}

type Store interface {
	Read(id string) (Record, error)
	All() ([]Record, error)
	Write(Record) error
	// A change also excludes setup and plugin replacement. Dispatch holds
	// just the job lock while the external command runs.
	Lock(id string, change bool) (func(), error)
}

type Prepared struct {
	Job           Job
	Scope         string
	Mode          string
	Input, Review json.RawMessage
	Failure       string
	Run           func(context.Context) (state, code string, err error)
}
type Executor interface {
	Identity() (Identity, error)
	Prepare(context.Context, string) (Prepared, error)
}

// Probe verifies paths, file hashes and the loaded OS identity. Empty is
// required before taking a new name. Running never authorizes a forced stop.
type Observation struct {
	Empty       bool   `json:"empty"`
	Ready       bool   `json:"ready"`
	Running     bool   `json:"running"`
	Fingerprint string `json:"fingerprint"`
}
type Backend interface {
	Artifacts(Grant) ([]Artifact, error)
	Probe(context.Context, string, *Grant) (Observation, error)
	Activate(context.Context, Grant) error
	Deactivate(context.Context, Grant) error
}
