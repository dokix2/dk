package environment

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dokix2/dk/internal/adapters/inventory"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/sshhost"
)

type machineReader func(context.Context, *sshhost.Host) (inventory.Snapshot, error)

func (fn machineReader) ReadTarget(ctx context.Context, h *sshhost.Host) (inventory.Snapshot, error) {
	return fn(ctx, h)
}

func TestMachineStatusOnlyContactsSelectedEntries(t *testing.T) {
	f := newFixture(t)
	var calls []string
	var mu sync.Mutex
	read := func(_ context.Context, h *sshhost.Host) (inventory.Snapshot, error) {
		name := "local"
		if h != nil {
			name = h.Host
		}
		mu.Lock()
		calls = append(calls, name)
		mu.Unlock()
		if name == "missing.invalid" {
			return inventory.Snapshot{}, errors.New("ssh_or_probe_failed")
		}
		return inventory.Snapshot{Platform: "linux-amd64"}, nil
	}
	service := MachineService{f.p, machineReader(read)}
	for k, v := range map[string]string{"laptop": "lab.invalid", "nas": "missing.invalid"} {
		if _, err := service.Change(t.Context(), "add", MachineEdit{Name: k, Host: v}, Request{Yes: true}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.Status(t.Context(), "unknown", false); !errors.Is(err, ErrMachineInput) {
		t.Fatal(err)
	}
	if _, err := service.Status(t.Context(), "nas", true); !errors.Is(err, ErrMachineInput) {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatal(calls)
	}
	for _, step := range []struct {
		target string
		all    bool
		want   []string
		state  string
	}{
		{"", false, []string{"local"}, "ok"},
		{"laptop", false, []string{"lab.invalid"}, "ok"},
		{"", true, []string{"lab.invalid", "local", "missing.invalid"}, "partial"},
	} {
		calls = nil
		r, err := service.Status(t.Context(), step.target, step.all)
		slices.Sort(calls)
		if err != nil || r.State != step.state || len(r.Results) != len(step.want) || !slices.Equal(calls, step.want) {
			t.Fatal(step, r, calls, err)
		}
		if step.all && (r.Results[0].Machine != "laptop" || r.Results[1].Machine != "local" || r.Results[2].Machine != "nas" || r.Results[2].Reason != "ssh_or_probe_failed") {
			t.Fatal(r)
		}
	}
	// An unavailable optional binding must not erase registrations or imply
	// a complete response to --all.
	write(t, bindingPath(f.p), "broken", 0600)
	partial, e := service.Status(t.Context(), "", true)
	if e != nil || partial.Environment != "unavailable" || partial.State != "partial" || len(partial.Results) != 3 {
		t.Fatal(partial, e)
	}
	if _, e = service.Change(t.Context(), "remove", MachineEdit{Name: "nas"}, Request{Yes: true}); e != nil {
		t.Fatal(e)
	}
}

func TestMachineCannotOverwriteInvalidStore(t *testing.T) {
	f := newFixture(t)
	service := MachineService{Paths: f.p}
	for _, data := range []string{
		`{"schema":2,"hosts":[]}`,
		`{"schema":1,"hosts":[],"hosts":[]}`,
		`{"schema":1,"hosts":[{"name":"a","host":"x","port":-1}]}`,
		`{"schema":1,"hosts":[{"name":"A","host":"x"},{"name":"a","host":"y"}]}`,
		`{"schema":1,"hosts":[{"name":"a","host":"x"},{"name":"b","host":"X."}]}`,
		`{"schema":1,"hosts":[{"name":"a","host":"x","identity_file":"/private"}]}`,
		`{"schema":1,"hosts":[{"name":"a","host":"x","secret":"private-sentinel"}]}`,
		strings.Repeat(" ", 256<<10+1),
	} {
		write(t, service.path(), data, 0600)
		if _, err := service.Change(t.Context(), "add", MachineEdit{Name: "other"}, Request{Yes: true}); !errors.Is(err, ErrMachineStore) {
			t.Fatal(err)
		}
		if b, e := os.ReadFile(service.path()); e != nil || string(b) != data {
			t.Fatal("directory changed")
		}
	}
	if err := os.Remove(service.path()); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(f.p.Home, "target")
	write(t, target, `{"schema":1,"hosts":[]}`, 0600)
	if err := os.Symlink(target, service.path()); err != nil {
		t.Fatal(err)
	}
	if _, err := service.List(t.Context()); !errors.Is(err, ErrMachineStore) {
		t.Fatal("followed symlink")
	}
}

func TestMachineStoreLockAndCanceledRead(t *testing.T) {
	f := newFixture(t)
	service := MachineService{Paths: f.p, Probe: machineReader(func(ctx context.Context, _ *sshhost.Host) (inventory.Snapshot, error) {
		<-ctx.Done()
		return inventory.Snapshot{}, ctx.Err()
	})}
	unlock, e := Lock(f.p)
	if e != nil {
		t.Fatal(e)
	}
	_, e = service.Change(t.Context(), "add", MachineEdit{Name: "lab"}, Request{Yes: true})
	unlock()
	if !errors.Is(e, config.ErrLocked) {
		t.Fatalf("expected lock error: %v", e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, e = service.Status(ctx, "", false); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
	if _, e = os.Lstat(service.path()); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("unexpected write")
	}
}
