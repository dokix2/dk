// Package scheduler observes per-user jobs and manages verified DK registrations.
package scheduler

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/platform"
	"github.com/dokix2/dk/internal/schedule"
	wire "github.com/dokix2/dk/protocol/commandv1"
)

type Observer struct {
	paths  config.Paths
	osName string
	zone   func() string
	query  func(context.Context, string, ...string) ([]byte, error)
}

func New(p config.Paths) Observer {
	return Observer{paths: p, osName: runtime.GOOS, query: func(ctx context.Context, cmd string, args ...string) ([]byte, error) {
		return platform.Run(ctx, 4*time.Second, 2<<20, p.Home, nil, cmd, args...)
	}}
}

var labelPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,223}$`)

func candidate(label string) bool {
	return labelPattern.MatchString(label) && (strings.HasPrefix(label, schedule.Prefix) || strings.HasPrefix(label, "dk-") || strings.Contains(label, ".dk."))
}

func refFor(label string) string {
	ref, ok := strings.CutPrefix(label, schedule.Prefix)
	if ok && schedule.ValidID(ref) {
		return ref
	}
	return ""
}

func (o Observer) Inspect(ctx context.Context, live bool) (schedule.Snapshot, error) {
	var result schedule.Snapshot
	var dir string
	var suffixes []string
	switch o.osName {
	case "darwin":
		result.Backend = "launchd"
		dir = filepath.Join(o.paths.Home, "Library", "LaunchAgents")
		suffixes = []string{".plist"}
	case "linux":
		result.Backend = "systemd"
		dir = filepath.Join(filepath.Dir(o.paths.Config), "systemd", "user")
		suffixes = []string{".timer", ".service"}
	default:
		return result, errors.New("unsupported schedule backend")
	}
	if !filepath.IsAbs(dir) {
		return result, errors.New("no schedule directory")
	}
	names := map[string]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		result.Issues = append(result.Issues, "directory_unreadable")
	}
	for _, entry := range entries {
		for _, suffix := range suffixes {
			if name, ok := strings.CutSuffix(entry.Name(), suffix); ok && candidate(name) {
				names[name] = true
			}
		}
	}
	var labels []string
	for name := range names {
		labels = append(labels, name)
	}
	slices.Sort(labels)
	for _, label := range labels {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		reg := schedule.Registration{Label: label, Ref: refFor(label), State: "file_present"}
		var args []string
		if result.Backend == "launchd" {
			args = readAgent(&reg, dir)
		} else {
			args = readTimer(&reg, dir)
		}
		if !identify(&reg, args) {
			continue
		}
		result.Registrations = append(result.Registrations, reg)
	}
	if live {
		o.observe(ctx, &result)
	}
	return result, ctx.Err()
}

// A candidate name alone is insufficient to trust an arbitrary executable.
func identify(r *schedule.Registration, argv []string) bool {
	if len(argv) == 0 {
		return len(r.Issues) > 0 || r.Ref != ""
	}
	exe := argv[0]
	if !filepath.IsAbs(exe) || filepath.Base(exe) != "dk" || !utf8.ValidString(exe) || strings.ContainsFunc(exe, func(v rune) bool { return !unicode.IsPrint(v) }) {
		if r.Ref == "" {
			return false
		}
		r.Issues = append(r.Issues, "unexpected_executable")
		return true
	}
	r.Executable = exe
	info, err := os.Stat(exe)
	switch {
	case errors.Is(err, os.ErrNotExist):
		r.Issues = append(r.Issues, "executable_missing")
	case err != nil:
		r.Issues = append(r.Issues, "executable_unknown")
	case !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0:
		r.Issues = append(r.Issues, "not_executable")
	}
	if (len(argv) == 4 || len(argv) == 6 && argv[4] == "--registration" && schedule.IsDigest(argv[5])) && argv[1] == "schedule" && argv[2] == "dispatch" && schedule.ValidID(argv[3]) {
		if r.Ref != argv[3] {
			r.Issues = append(r.Issues, "label_mismatch")
		}
		r.Ref = argv[3]
	} else if r.Ref != "" {
		r.Issues = append(r.Issues, "command_mismatch")
	} else if len(argv) >= 3 && wire.ValidName(argv[1]) && wire.ValidID(argv[2]) && slices.Contains(argv[3:], "--scheduled") {
		// A direct dk invocation is an external registration. Never infer a
		// scheduled job ID or ownership from an action with a similar name.
		r.Plugin, r.Action = argv[1], argv[2]
	}
	return true
}

// Reject symbolic links, pipes and oversized documents. A malformed job
// should not hide healthy jobs or expose its raw contents in diagnostics.
func readFile(name string) ([]byte, error) {
	const maxSize = 256 << 10
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxSize {
		return nil, errors.New("invalid scheduler file")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil || len(b) > maxSize {
		return nil, errors.New("cannot read scheduler file")
	}
	return b, nil
}
