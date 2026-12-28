// Package service manages per-user, continuously supervised commands. The OS
// owns process lifetime. There is no dk dispatcher or long-lived dk process.
package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	wire "github.com/dokix2/dk/protocol/commandv1"
)

const Prefix = "dk.service."

var (
	ErrInvalid     = errors.New("invalid service request, command, directory or approval")
	ErrMissing     = errors.New("no such managed service")
	ErrChanged     = errors.New("service plan changed, preview again")
	ErrState       = errors.New("cannot verify the local service registry")
	ErrConflict    = errors.New("service registration is foreign, unsafe or changed")
	ErrOS          = errors.New("cannot verify the user service manager, check status and the login session")
	ErrUnsupported = errors.New("unsupported LaunchAgent or platform")
	ErrLogs        = errors.New("cannot read verified service logs")
)

type Spec struct {
	Name    string   `json:"name"`
	Argv    []string `json:"argv"`
	Cwd     string   `json:"cwd"`
	Restart string   `json:"restart"`
}

func ValidText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(c rune) bool { return !unicode.IsPrint(c) })
}

func Absolute(s string) bool {
	return filepath.IsAbs(s) && filepath.Clean(s) == s && len(s) <= 4096 && ValidText(s)
}

func (s Spec) Valid() bool {
	if !wire.ValidID(s.Name) || !Absolute(s.Cwd) || len(s.Argv) == 0 || len(s.Argv) > 256 ||
		!Absolute(s.Argv[0]) || (s.Restart != "always" && s.Restart != "on-failure") {
		return false
	}
	n := 0
	for _, arg := range s.Argv {
		n += len(arg)
		if n > 32<<10 || !ValidText(arg) {
			return false
		}
	}
	return true
}

var labelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,223}$`)

func ImportLabel(label string) bool {
	lower := strings.ToLower(label)
	return labelPattern.MatchString(label) && !strings.HasPrefix(lower, Prefix) && !strings.HasPrefix(lower, "dk.schedule.")
}

func digest(v any) string {
	raw, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func validDigest(s string) bool {
	raw, err := hex.DecodeString(s)
	return err == nil && len(raw) == sha256.Size && s == strings.ToLower(s)
}

// Generated files include a random ownership marker. An imported file keeps
// its original label and exact bytes, including settings dk never serializes.
type Record struct {
	Spec
	Label      string `json:"label"`
	Generation string `json:"generation,omitempty"`
	Original   string `json:"original_sha256,omitempty"`
	Removing   bool   `json:"removing,omitempty"`
}

func (r Record) Imported() bool { return r.Original != "" }

func (r Record) Valid() bool {
	if !r.Spec.Valid() {
		return false
	}
	if r.Imported() {
		return r.Generation == "" && ImportLabel(r.Label) && validDigest(r.Original)
	}
	return r.Label == Prefix+r.Name && validDigest(r.Generation)
}

type Registry struct {
	Revision string   `json:"revision"`
	Records  []Record `json:"records"`
}

func (reg Registry) Valid() bool {
	if !validDigest(reg.Revision) || reg.Records == nil || len(reg.Records) > 1024 {
		return false
	}
	names, labels := map[string]bool{}, map[string]bool{}
	for _, r := range reg.Records {
		label := strings.ToLower(r.Label)
		if !r.Valid() || names[r.Name] || labels[label] {
			return false
		}
		names[r.Name], labels[label] = true, true
	}
	return true
}

type Store interface {
	Lock() (func(), error)
	Read() (Registry, error)
	Write(Registry) error
}

type Target struct {
	Backend string `json:"backend"`
	Host    string `json:"host"`
	UID     int    `json:"uid"`
	Home    string `json:"home"`
	Config  string `json:"config"`
	Data    string `json:"data"`
}

// Enabled comes from the login registration. Loaded and Running are separate
// observations. A waiting supervisor may still restart its process.
type Observation struct {
	State       string   `json:"state"`
	Enabled     bool     `json:"enabled"`
	Loaded      bool     `json:"loaded"`
	Running     bool     `json:"running"`
	PID         int      `json:"pid,omitempty"`
	LastExit    *int     `json:"last_exit,omitempty"`
	Reason      string   `json:"reason,omitempty"`
	File        string   `json:"file,omitempty"`
	LoadedFile  string   `json:"loaded_file,omitempty"`
	LoginFile   string   `json:"login_file"`
	PrivateFile string   `json:"private_file"`
	LogPaths    []string `json:"log_paths,omitempty"`
	Reload      bool     `json:"reload_required,omitempty"`
	Disabled    bool     `json:"os_disabled,omitempty"`
}

type Candidate struct {
	Label string `json:"label"`
	File  string `json:"file"`
	State string `json:"state"`
	Name  string `json:"name,omitempty"`
}

type Log struct {
	Source    string `json:"source"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
}

// The backend inspects the exact OS identity before acting. CheckDuplicate
// also covers unowned LaunchAgents with a different label.
type Backend interface {
	Target() Target
	Discover(context.Context) ([]Candidate, error)
	Import(name, label string) (Record, error)
	CheckDuplicate(context.Context, Record) error
	Inspect(context.Context, Record) (Observation, error)
	Apply(context.Context, string, Record, Observation) error
	Logs(context.Context, Record, int) ([]Log, error)
}

type Manager struct {
	Store   Store
	Backend Backend
}
