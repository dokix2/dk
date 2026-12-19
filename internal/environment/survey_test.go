package environment

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dokix2/dk/internal/adapters/inventory"
)

func TestInitialSurveyUsesExplicitAliasesAndPreservesPartialRows(t *testing.T) {
	var count, maxRunning, live atomic.Int32
	check := inventory.Check{Subject: "bootstrap"}
	read := func(ctx context.Context, host string) (inventory.Snapshot, error) {
		count.Add(1)
		n := live.Add(1)
		defer live.Add(-1)
		for prev := maxRunning.Load(); prev < n; prev = maxRunning.Load() {
			if maxRunning.CompareAndSwap(prev, n) {
				break
			}
		}
		if host == "offline" {
			return inventory.Snapshot{}, errors.New("timeout")
		}
		return inventory.Snapshot{Platform: "darwin-arm64", Tools: []inventory.Tool{{Name: "git", State: "selected", Binaries: []inventory.Binary{
			{Path: "/usr/bin/git", Version: "2.50.1", Source: "system", Selected: true},
			{Path: "/opt/homebrew/bin/git", Version: "2.54.0", Source: "homebrew"},
		}}}}, nil
	}
	if _, err := surveyMachines(t.Context(), check, []string{"a", "b", "-bad"}, read); err == nil || count.Load() != 0 {
		t.Fatal("did not validate all inputs first")
	}
	r, err := surveyMachines(t.Context(), check, nil, read)
	if err != nil || len(r.Results) != 1 || r.Results[0].Machine != "local" || count.Load() != 1 {
		t.Fatal(r, err)
	}
	r, err = surveyMachines(t.Context(), check, []string{"a", "b", "offline", "d", "e"}, read)
	if err != nil || len(r.Results) != 6 || r.State != "partial" || count.Load() != 7 || maxRunning.Load() > 3 {
		t.Fatal(r, err)
	}
	for n, name := range []string{"local", "a", "b", "offline", "d", "e"} {
		item := r.Results[n]
		if item.Machine != name {
			t.Fatal("wrong result order")
		}
		if name == "offline" {
			if item.Reason != "timeout" || item.Preview != nil || item.Tools != nil {
				t.Fatal(item)
			}
			continue
		}
		if item.Preview.Version != "2.54.0" || item.Preview.Source != "homebrew" || !item.Tools[0].Binaries[0].Selected {
			t.Fatal(item)
		}
	}
}

func TestSurveyCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := surveyMachines(ctx, inventory.Check{Subject: "node"}, []string{"a", "b", "c"}, func(ctx context.Context, host string) (inventory.Snapshot, error) {
		<-ctx.Done()
		return inventory.Snapshot{}, ctx.Err()
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestPreviewUsesExistingPATHOnlyAfterStandardBins(t *testing.T) {
	nvm := inventory.Binary{Path: "~/.nvm/versions/node/v22.20.0/bin/node", Source: "nvm", Version: "22.20.0", Selected: true}
	brew := inventory.Binary{Path: "/opt/homebrew/bin/node", Source: "homebrew", Version: "25.9.0"}
	local := inventory.Binary{Path: "~/.local/bin/node", Source: "nvm", Version: "22.23.1"}
	for _, tc := range []struct {
		state string
		bins  []inventory.Binary
		want  inventory.Binary
	}{
		{"selected", []inventory.Binary{nvm, brew, local}, brew},
		{"selected", []inventory.Binary{nvm, brew}, brew},
		{"selected", []inventory.Binary{nvm}, nvm},
		{"off_path", []inventory.Binary{{Path: nvm.Path, Source: "nvm"}}, inventory.Binary{}},
		{"custom", nil, inventory.Binary{Source: "custom"}},
	} {
		got := previewPath("darwin-arm64", inventory.Tool{Name: "node", State: tc.state, Binaries: tc.bins})
		if !reflect.DeepEqual(got, &PathPreview{Tool: "node", Path: tc.want.Path, Source: tc.want.Source, Version: tc.want.Version}) {
			t.Fatal(got)
		}
	}
}

func TestPreviewRespectsNativeHomebrewAndLocalTools(t *testing.T) {
	local := inventory.Binary{Path: "~/.local/bin/node", Source: "mise"}
	legacy := inventory.Binary{Path: "/usr/local/bin/node", Source: "usr-local", Selected: true}
	tool := inventory.Tool{Name: "node", State: "selected", Binaries: []inventory.Binary{legacy, local}}
	for target, want := range map[string]inventory.Binary{
		"darwin-arm64": local, "darwin-amd64": legacy, "linux-amd64": local, "linux-arm64": local,
	} {
		if got := previewPath(target, tool); got.Path != want.Path {
			t.Fatal(target, got, want)
		}
	}
}
