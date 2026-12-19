package environment

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/schedule"
)

type releaseFixture struct {
	asset          coretools.Distribution
	body           string
	reads, fetches int
	onFetch        func()
}

func (f *releaseFixture) Resolve(ctx context.Context, source, version, name string) (coretools.Distribution, error) {
	f.reads++
	return f.asset, ctx.Err()
}
func (f *releaseFixture) Fetch(ctx context.Context, from string, id int64, w io.Writer) error {
	f.fetches++
	if from != f.asset.Source || id != f.asset.AssetID {
		return errors.New("wrong release")
	}
	if f.onFetch != nil {
		f.onFetch()
	}
	_, err := io.WriteString(w, f.body)
	return err
}

func updateFixture(t *testing.T) (SelfUpdater, *releaseFixture) {
	t.Helper()
	p, path := stagedSelf(t)
	t.Setenv("PATH", filepath.Dir(path)+":/usr/bin:/bin")
	t.Setenv("HOME", p.Home)
	f := &releaseFixture{body: "fixture"}
	f.asset = coretools.Distribution{Source: "github:team/cli", Version: "1.2.3", ReleaseID: 9, AssetID: 17, Name: "dk-" + Platform, Size: int64(len(f.body)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(f.body)))}
	u := NewSelfUpdater(p, "1.2.2", f.asset.Source, f)
	if _, err := u.Run(t.Context(), SelfUpdateRequest{}); !errors.Is(err, errHostChanged) {
		t.Fatal("non-installed host", err)
	}
	var err error
	u.host, err = os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return u, f
}

func TestSelfUpdatePolicy(t *testing.T) {
	u, f := updateFixture(t)
	ctx := t.Context()
	for _, q := range []SelfUpdateRequest{
		{From: "github:other/cli"}, {From: "file:///a"}, {From: "github:team/../cli"}, {Version: "latest"}, {Version: "1.2.3-beta.1"},
		{Version: "01.2.3"}, {Version: "v"}, {Yes: true}, {PlanID: strings.Repeat("3", 64)}, {Yes: true, PlanID: "invalid"}, {SHA256: "a"},
	} {
		if _, err := u.Run(ctx, q); err == nil {
			t.Fatal(q)
		}
	}
	u.origin = ""
	if _, err := u.Run(ctx, SelfUpdateRequest{}); err == nil || f.reads != 0 {
		t.Fatal("untrusted source", err, f.reads)
	}
	u.origin = f.asset.Source
	orig := f.asset
	for _, edit := range []func(*coretools.Distribution){
		func(d *coretools.Distribution) { d.Source = "github:other/cli" },
		func(d *coretools.Distribution) { d.Version = "1.2.2" },
		func(d *coretools.Distribution) { d.Version = "1.2.1" },
		func(d *coretools.Distribution) { d.Version = "v1.2.3" },
		func(d *coretools.Distribution) { d.Version = "1.2.3-rc.1" },
		func(d *coretools.Distribution) { d.SHA256 = strings.Repeat("z", 64) },
		func(d *coretools.Distribution) { d.AssetID = 0 },
		func(d *coretools.Distribution) { d.ReleaseID = -1 },
		func(d *coretools.Distribution) { d.Size = maxDKSize + 1 },
		func(d *coretools.Distribution) { d.Name = "another-file" },
	} {
		f.asset = orig
		edit(&f.asset)
		if _, err := u.Run(ctx, SelfUpdateRequest{}); err == nil {
			t.Fatal(f.asset)
		}
	}
	f.asset = orig
	if _, err := u.Run(ctx, SelfUpdateRequest{SHA256: strings.Repeat("f", 64)}); !errors.Is(err, errAsset) {
		t.Fatal(err)
	}
	if _, err := u.Run(ctx, SelfUpdateRequest{Version: "v1.2.4"}); !errors.Is(err, errAsset) {
		t.Fatal(err)
	}
	r, err := u.Run(ctx, SelfUpdateRequest{})
	if err != nil || r.Action != "replace" || !validSHA256(r.PlanID) || r.Applied {
		t.Fatal(r, err)
	}
	q := SelfUpdateRequest{Yes: true, PlanID: r.PlanID}
	f.asset.AssetID++
	if _, err = u.Run(ctx, q); !errors.Is(err, ErrPlanChanged) {
		t.Fatal(err)
	}
	f.asset = orig
	q.Version = orig.Version
	if _, err = u.Run(ctx, q); !errors.Is(err, ErrPlanChanged) || f.fetches != 0 {
		t.Fatal(err, f.fetches)
	}
	u.version = orig.Version
	f.asset.SHA256 = r.Current
	f.asset.Size = u.host.Size()
	plan, err := u.Run(ctx, SelfUpdateRequest{})
	if err != nil || plan.Action != "noop" || plan.State != "ok" {
		t.Fatal(plan, err)
	}
	if r, err = u.Run(ctx, SelfUpdateRequest{Yes: true, PlanID: plan.PlanID}); err != nil || r.Applied || f.fetches != 0 {
		t.Fatal(err, r)
	}
}

func TestSelfUpdateStagingAndCancellation(t *testing.T) {
	u, f := updateFixture(t)
	q := SelfUpdateRequest{From: "github:Team/CLI", Version: "v1.2.3", SHA256: f.asset.SHA256}
	plan, err := u.Run(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	q.Yes, q.PlanID = true, plan.PlanID
	for _, data := range []string{"trunc", "changed", "fixture extra bytes", "fixture"} {
		f.body = data
		if _, err = u.Run(t.Context(), q); err == nil {
			t.Fatal("accepted invalid payload", data)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.onFetch = cancel
	if _, err = u.Run(ctx, q); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if info, err := os.Stat(u.path()); err != nil || !os.SameFile(info, u.host) {
		t.Fatal("installation changed", err)
	}
	if list, e := os.ReadDir(filepath.Dir(u.path())); e != nil || len(list) != 1 {
		t.Fatal("staging leak", list, e)
	}
	if f.fetches != 5 {
		t.Fatal(f.fetches)
	}
}

func TestSelfUpdateScheduleRace(t *testing.T) {
	u, f := updateFixture(t)
	plan, err := u.Run(t.Context(), SelfUpdateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	req := SelfUpdateRequest{Yes: true, PlanID: plan.PlanID}
	store := ScheduleStore{u.paths}
	f.onFetch = func() {
		job := schedule.Record{ID: "notes.export", Revision: strings.Repeat("c", 64), Phase: schedule.Activating, When: schedule.Cadence{Every: "1h"}}
		job.Grant = &schedule.Grant{Job: schedule.Job{ID: job.ID, Plugin: "notes", Version: "1.0.0", Action: "save"},
			Host: schedule.Identity{Path: u.path(), Digest: plan.Current}, Generation: strings.Repeat("a", 64), Scope: strings.Repeat("b", 64), Since: 1, When: job.When,
			Artifacts: []schedule.Artifact{{Path: "/example", SHA256: strings.Repeat("f", 64)}}}
		if e := store.Write(job); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := u.Run(t.Context(), req); !errors.Is(e, ErrPlanChanged) {
		t.Fatal("late grant", e)
	}
	if r, e := u.Run(t.Context(), SelfUpdateRequest{}); e != nil || r.State != "blocked" || r.PlanID != "" || len(r.Schedules) != 1 || r.Schedules[0] != "notes.export" {
		t.Fatal(r, e)
	}
	if _, e := u.Run(t.Context(), req); !errors.Is(e, ErrPlanChanged) || f.fetches != 1 {
		t.Fatal(e, f.fetches)
	}
	if record, e := store.Read("notes.export"); e != nil || record.Grant == nil {
		t.Fatal("modified grant", e)
	}
}
