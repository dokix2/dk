package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/platform"
	"github.com/dokix2/dk/internal/schedule"
)

// OS doubles accept only a fixed set of commands and never use PATH.
type manager struct {
	o                                                 Observer
	g                                                 schedule.Grant
	loaded, running, disabled, foreign, fail, started bool
	changes                                           []string
	missing, changed                                  string
}

func newManager(t *testing.T, system string) *manager {
	t.Helper()
	home := filepath.Join(t.TempDir(), "a space & $ %")
	p := config.Paths{Home: home, Config: filepath.Join(home, ".config/dk"), Data: filepath.Join(home, ".local/share/dk"), State: filepath.Join(home, ".local/state/dk"), Cache: filepath.Join(home, ".cache/dk")}
	exe := filepath.Join(home, ".local/bin/dk")
	write(t, exe, "fake")
	if e := os.Chmod(exe, 0700); e != nil {
		t.Fatal(e)
	}
	m := &manager{o: New(p), g: schedule.Grant{Job: schedule.Job{ID: "notes.export", Plugin: "notes", Title: "Share notes 50%"}, Host: schedule.Identity{Path: exe}, Generation: strings.Repeat("b", 64), When: schedule.Cadence{Every: "6h"}}}
	m.o.osName = system
	m.o.zone = func() string { return "Asia/Seoul" }
	m.o.query = func(ctx context.Context, cmd string, args ...string) ([]byte, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if m.fail {
			return nil, errors.New("private-error")
		}
		label := schedule.Prefix + m.g.Job.ID
		switch {
		case system == "darwin" && cmd == launchctl:
			switch args[0] {
			case "print-disabled":
				if m.disabled {
					return []byte("disabled services = {\n\"" + label + "\" => disabled\n}"), nil
				}
				return []byte("disabled services = {\n}"), nil
			case "print":
				if !m.loaded {
					return nil, platform.ExitStatus(113)
				}
				status := "not running"
				if m.running {
					status = "running"
				}
				args := arguments(m.g)
				if m.foreign {
					args[5] = strings.Repeat("c", 64)
				}
				return []byte(fmt.Sprintf("gui/1/%s = {\npath = %s\nstate = %s\nprogram = %s\narguments = {\n%s\n}\n}", label, m.o.pathsFor(m.g.Job.ID)[0], status, m.g.Host.Path, strings.Join(args, "\n"))), nil
			case "bootstrap":
				if !slices.Equal(args, []string{"bootstrap", guiDomain(), m.o.pathsFor(m.g.Job.ID)[0]}) || m.loaded {
					t.Fatal(args)
				}
				m.loaded = true
			case "bootout":
				if !slices.Equal(args, []string{"bootout", guiDomain() + "/" + label}) || m.running {
					t.Fatal(args)
				}
				m.loaded = false
			default:
				t.Fatal("unexpected launchctl call", args)
			}
		case system == "linux" && cmd == systemctl && args[0] == "--user":
			switch args[1] {
			case "show":
				if !m.loaded || m.missing == args[2] {
					return []byte("LoadState=not-found\nActiveState=inactive\n"), nil
				}
				active := "inactive"
				file := "static"
				if args[2] == label+".timer" {
					file = "enabled"
					if m.disabled {
						file = "disabled"
					}
					if m.started {
						active = "active"
					}
				} else if args[2] != label+".service" {
					t.Fatal(args)
				} else if m.running {
					active = "activating"
				}
				name := filepath.Join(filepath.Dir(m.o.pathsFor(m.g.Job.ID)[0]), args[2])
				extra := ""
				if m.foreign {
					extra = "/etc/override.conf"
				}
				reload := "no"
				if m.changed == args[2] {
					reload = "yes"
				}
				return []byte("LoadState=loaded\nActiveState=" + active + "\nUnitFileState=" + file + "\nFragmentPath=" + name + "\nDropInPaths=" + extra + "\nNeedDaemonReload=" + reload + "\n"), nil
			case "daemon-reload":
				_, e := os.Stat(m.o.pathsFor(m.g.Job.ID)[0])
				m.loaded = e == nil
			case "start", "stop":
				if !m.loaded || args[2] != label+".timer" || m.running {
					t.Fatal(args)
				}
				m.started = args[1] == "start"
			default:
				t.Fatal("unexpected systemctl call", args)
			}
		default:
			t.Fatal("unexpected OS call", cmd, args)
		}
		m.changes = append(m.changes, strings.Join(args, " "))
		return nil, nil
	}
	var e error
	m.g.Artifacts, e = m.o.Artifacts(m.g)
	if e != nil {
		t.Fatal(e)
	}
	return m
}

func TestOnlyReadOnlyProbeDeadlinesAreTransient(t *testing.T) {
	for _, system := range []string{"darwin", "linux"} {
		t.Run(system, func(t *testing.T) {
			m := newManager(t, system)
			ctx, g := t.Context(), m.g
			if err := m.o.Activate(ctx, g); err != nil {
				t.Fatal(err)
			}
			original := m.o.query
			timeout := func(at int) {
				calls := 0
				m.o.query = func(ctx context.Context, cmd string, args ...string) ([]byte, error) {
					calls++
					if calls == at {
						return nil, context.DeadlineExceeded
					}
					return original(ctx, cmd, args...)
				}
			}
			for _, at := range []int{1, 2} {
				timeout(at)
				obs, err := m.o.Probe(ctx, g.Job.ID, &g)
				if obs.Ready || !errors.Is(err, schedule.ErrProbeTimeout) || !errors.Is(err, schedule.ErrOS) {
					t.Fatal(at, obs, err)
				}
			}
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			timeout(1)
			if _, err := m.o.Probe(canceled, g.Job.ID, &g); !errors.Is(err, schedule.ErrOS) || errors.Is(err, schedule.ErrProbeTimeout) {
				t.Fatal("canceled parent classified as a transient OS timeout", err)
			}
			timeout(1)
			if err := m.o.call(ctx, "mock-mutation"); !errors.Is(err, schedule.ErrOS) || errors.Is(err, schedule.ErrProbeTimeout) {
				t.Fatal("mutation has an uncertain outcome", err)
			}
			m.o.query = original
			m.fail = true
			if _, err := m.o.Probe(ctx, g.Job.ID, &g); !errors.Is(err, schedule.ErrOS) || errors.Is(err, schedule.ErrProbeTimeout) {
				t.Fatal("unclassified error must not skip a slot", err)
			}
			m.fail = false
			if system == "darwin" {
				m.disabled = true
			} else {
				m.missing = schedule.Prefix + g.Job.ID + ".service"
			}
			timeout(2)
			if _, err := m.o.Probe(ctx, g.Job.ID, &g); !errors.Is(err, schedule.ErrConflict) {
				t.Fatal("timeout masked disabled or missing registration", err)
			}
			if err := os.Remove(m.o.pathsFor(g.Job.ID)[0]); err != nil {
				t.Fatal(err)
			}
			timeout(1)
			if _, err := m.o.Probe(ctx, g.Job.ID, &g); !errors.Is(err, schedule.ErrConflict) {
				t.Fatal("timeout masked missing file", err)
			}
		})
	}
}

func TestManagedRegistrationRoundTrip(t *testing.T) {
	for _, osName := range []string{"darwin", "linux"} {
		t.Run(osName, func(t *testing.T) {
			m := newManager(t, osName)
			ctx := t.Context()
			g := m.g
			if s, e := m.o.Probe(ctx, g.Job.ID, nil); e != nil || !s.Empty {
				t.Fatal(s, e)
			}
			if e := m.o.Activate(ctx, g); e != nil {
				t.Fatal(e)
			}
			if s, e := m.o.Probe(ctx, g.Job.ID, &g); e != nil || !s.Ready || s.Empty || s.Running {
				t.Fatal(s, e)
			}
			if e := m.o.Activate(ctx, g); !errors.Is(e, schedule.ErrConflict) {
				t.Fatal("claimed existing files", e)
			}
			inv, e := m.o.Inspect(ctx, false)
			if e != nil || len(inv.Registrations) != 1 {
				t.Fatal(inv, e)
			}
			r := inv.Registrations[0]
			raw, _ := json.Marshal(r)
			if r.Ref != g.Job.ID || r.Executable != g.Host.Path || len(r.Issues) > 0 || strings.Contains(string(raw), g.Generation) {
				t.Fatal(r)
			}
			b, _ := os.ReadFile(g.Artifacts[0].Path)
			if osName == "darwin" {
				for _, fragment := range []string{"<key>RunAtLoad</key><false/>", "<key>KeepAlive</key><false/>", "<integer>21600</integer>", "&amp;"} {
					if !strings.Contains(string(b), fragment) {
						t.Fatal(string(b))
					}
				}
			} else {
				if !strings.Contains(string(b), "Description=DK · Notes · Share notes 50%%") {
					t.Fatal(string(b))
				}
				timer, _ := os.ReadFile(g.Artifacts[1].Path)
				if !strings.Contains(string(timer), "OnActiveSec=21600s\nOnUnitActiveSec=21600s") {
					t.Fatal(string(timer))
				}
			}
			count := len(m.changes)
			m.running = true
			if e := m.o.Deactivate(ctx, g); !errors.Is(e, schedule.ErrRunning) {
				t.Fatal(e)
			}
			m.running = false
			m.foreign = true
			if e := m.o.Deactivate(ctx, g); !errors.Is(e, schedule.ErrConflict) {
				t.Fatal("foreign OS definition", e)
			}
			m.foreign = false
			m.fail = true
			if e := m.o.Deactivate(ctx, g); !errors.Is(e, schedule.ErrOS) {
				t.Fatal(e)
			}
			if count != len(m.changes) {
				t.Fatal(m.changes)
			}
			m.fail = false
			if e := m.o.Deactivate(ctx, g); e != nil {
				t.Fatal(e)
			}
			if s, e := m.o.Probe(ctx, g.Job.ID, &g); e != nil || !s.Empty || s.Ready {
				t.Fatal(s, e)
			}
			for _, f := range g.Artifacts {
				if _, e := os.Lstat(f.Path); !os.IsNotExist(e) {
					t.Fatal(f.Path, e)
				}
			}
		})
	}
}

func TestRegistrationTamperPreservesFiles(t *testing.T) {
	for _, sys := range []string{"darwin", "linux"} {
		t.Run(sys, func(t *testing.T) {
			m := newManager(t, sys)
			g := m.g
			ctx := t.Context()
			if e := m.o.Activate(ctx, g); e != nil {
				t.Fatal(e)
			}
			f := g.Artifacts[0].Path
			count := len(m.changes)
			write(t, f, "user edit")
			if e := m.o.Deactivate(ctx, g); !errors.Is(e, schedule.ErrConflict) {
				t.Fatal(e)
			}
			if b, _ := os.ReadFile(f); string(b) != "user edit" || len(m.changes) != count {
				t.Fatal("touched foreign registration")
			}
			if e := os.Remove(f); e != nil {
				t.Fatal(e)
			}
			victim := filepath.Join(t.TempDir(), "victim")
			write(t, victim, "keep")
			if e := os.Symlink(victim, f); e != nil {
				t.Fatal(e)
			}
			if e := m.o.Deactivate(ctx, g); !errors.Is(e, schedule.ErrConflict) {
				t.Fatal(e)
			}
			if b, _ := os.ReadFile(victim); string(b) != "keep" {
				t.Fatal("followed symlink")
			}
		})
	}
}

func TestMinuteTriggersPreserveApprovedPlists(t *testing.T) {
	m := newManager(t, "darwin")
	g, ctx := m.g, t.Context()
	g.When = schedule.Cadence{Every: "1m"}
	docs, err := m.o.render(g)
	if err != nil {
		t.Fatal(err)
	}
	body := string(docs[0].body)
	if strings.Contains(body, "StartInterval") || strings.Count(body, "StartCalendarInterval") != 1 ||
		strings.Count(body, "<key>Minute</key>") != 60 || strings.Contains(body, "<key>Hour</key>") {
		t.Fatal("expected one trigger per minute")
	}
	for minute := range 60 {
		want := fmt.Sprintf("<dict><key>Minute</key><integer>%d</integer></dict>", minute)
		if strings.Count(body, want) != 1 {
			t.Fatalf("invalid trigger at minute %d", minute)
		}
	}
	var reg schedule.Registration
	reg.Label = schedule.Prefix + g.Job.ID
	if !slices.Equal(readPlist(docs[0].body, &reg), arguments(g)) || len(reg.Issues) != 0 {
		t.Fatal("calendar job did not round trip", reg.Issues)
	}
	g.Artifacts = artifacts(docs)
	if err := m.o.Activate(ctx, g); err != nil {
		t.Fatal(err)
	}
	if err := m.o.Deactivate(ctx, g); err != nil {
		t.Fatal(err)
	}
	// Simulate an existing receipt and its exact interval-based file.
	begin, end := strings.Index(body, "<key>StartCalendarInterval"), strings.LastIndex(body, "</array>")
	legacy := body[:begin] + "<key>StartInterval</key><integer>60</integer>" + body[end+len("</array>"):]
	old := g
	old.Artifacts = []schedule.Artifact{{Path: docs[0].path, SHA256: digest([]byte(legacy))}}
	if err := m.o.publish(document{path: docs[0].path, body: []byte(legacy)}); err != nil {
		t.Fatal(err)
	}
	m.loaded = true
	if !m.o.FilesMatch(old) || m.o.FilesMatch(g) {
		t.Fatal("old and new receipts are not interchangeable")
	}
	if err := m.o.Deactivate(ctx, g); !errors.Is(err, schedule.ErrConflict) || !m.loaded {
		t.Fatal("removed legacy registration with a different receipt", err)
	}
	if err := m.o.Deactivate(ctx, old); err != nil || m.loaded {
		t.Fatal("could not remove approved legacy file", err)
	}
	g.When = schedule.Cadence{Every: "2m"}
	if docs, err := m.o.render(g); err != nil || !strings.Contains(string(docs[0].body), "<key>StartInterval</key><integer>120</integer>") {
		t.Fatal("longer intervals changed", err)
	}
}

func TestRegistrationCalendarAndOSPermission(t *testing.T) {
	m := newManager(t, "darwin")
	m.disabled = true
	if e := m.o.Activate(t.Context(), m.g); !errors.Is(e, schedule.ErrConflict) || len(m.changes) != 0 {
		t.Fatal(e)
	}
	m.g.When = schedule.Cadence{At: []string{"08:09", "19:23"}, Timezone: "UTC"}
	if _, e := m.o.Artifacts(m.g); !errors.Is(e, schedule.ErrZone) {
		t.Fatal(e)
	}
	m.g.When.Timezone = "Asia/Seoul"
	docs, e := m.o.render(m.g)
	if e != nil || !strings.Contains(string(docs[0].body), "<integer>8</integer><key>Minute</key><integer>9</integer>") || strings.Contains(string(docs[0].body), "StartInterval") {
		t.Fatal(e)
	}
	m.o.osName = "linux"
	docs, e = m.o.render(m.g)
	if e != nil || !strings.Contains(string(docs[1].body), "OnCalendar=*-*-* 08:09:00 Asia/Seoul") || strings.Count(string(docs[1].body), "OnCalendar=") != 2 {
		t.Fatal(e)
	}
}

func TestNativePublishDoesNotFollowParentLinks(t *testing.T) {
	m := newManager(t, "darwin")
	base := t.TempDir()
	if e := os.Symlink(base, filepath.Join(m.o.paths.Home, "Library")); e != nil {
		t.Fatal(e)
	}
	if e := m.o.Activate(t.Context(), m.g); !errors.Is(e, schedule.ErrConflict) {
		t.Fatal(e)
	}
	if entries, e := os.ReadDir(base); e != nil || len(entries) > 0 {
		t.Fatal(entries, e)
	}
}

func TestLinuxIncompleteOrChangedUnitCannotRun(t *testing.T) {
	for _, name := range []string{".service", ".timer"} {
		m := newManager(t, "linux")
		m.missing = schedule.Prefix + m.g.Job.ID + name
		if e := m.o.Activate(t.Context(), m.g); !errors.Is(e, schedule.ErrConflict) || m.started {
			t.Fatal(e, m.changes)
		}
		m.started = true
		if state, e := m.o.Probe(t.Context(), m.g.Job.ID, &m.g); e != nil || state.Ready || state.Empty {
			t.Fatal(state, e)
		}
	}
	m := newManager(t, "linux")
	if e := m.o.Activate(t.Context(), m.g); e != nil {
		t.Fatal(e)
	}
	m.changed = schedule.Prefix + m.g.Job.ID + ".timer"
	if _, e := m.o.Probe(t.Context(), m.g.Job.ID, &m.g); !errors.Is(e, schedule.ErrConflict) {
		t.Fatal(e)
	}
	m.started = false
	for _, doc := range m.g.Artifacts {
		if e := os.Remove(doc.Path); e != nil {
			t.Fatal(e)
		}
	}
	if e := m.o.Deactivate(t.Context(), m.g); e != nil || m.loaded {
		t.Fatal(e, m.changes)
	}
}

func TestManagedRegistrationDiskDrift(t *testing.T) {
	for _, osName := range []string{"linux", "darwin"} {
		m := newManager(t, osName)
		if e := m.o.Activate(t.Context(), m.g); e != nil || !m.o.FilesMatch(m.g) {
			t.Fatal(e)
		}
		path := m.g.Artifacts[0].Path
		f, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if e != nil {
			t.Fatal(e)
		}
		_, e = f.WriteString("\n")
		f.Close()
		if e != nil || m.o.FilesMatch(m.g) {
			t.Fatal("unnoticed edit", e)
		}
	}
}
