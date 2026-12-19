package schedule

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type catalog struct {
	jobs []Job
	err  error
}

func (c catalog) Jobs(context.Context) ([]Job, error) { return c.jobs, c.err }

type snapshot struct{ Snapshot }

func (s snapshot) Inspect(context.Context, bool) (Snapshot, error) { return s.Snapshot, nil }

func TestShowObservationIsNotConsent(t *testing.T) {
	c := catalog{jobs: []Job{{ID: "notes.export", Plugin: "notes", Title: "Export notes", Every: "6h", Action: "save"}, {ID: "notes.archive", Plugin: "notes", Title: "Archive", Every: "1h", Action: "save"}}}
	snap := Snapshot{Backend: "launchd", Registrations: []Registration{
		{Label: "dk.schedule.notes.export", Ref: "notes.export", File: "/user/a.plist", State: "file_present"},
		{Label: "dk.schedule.notes.export", Ref: "notes.export", File: "/user/b.plist", State: "file_present", Issues: []string{"filename_mismatch"}},
		{Label: "dk.schedule.notes.retired", Ref: "notes.retired", File: "/user/c.plist", State: "file_present"},
	}}
	s := Service{Catalog: c, Native: snapshot{snap}}
	r, e := s.List(t.Context(), false)
	if e != nil || len(r.Jobs) != 3 || r.Jobs[0].State != "available" || r.Jobs[1].State != "multiple" || r.Jobs[2].State != "unmatched" || r.Jobs[2].Declared || r.Jobs[2].Action != "" {
		t.Fatal(r, e)
	}
	for _, query := range []string{"notes.export", "dk.schedule.notes.export", "a.plist", "b.plist", "/user/a.plist"} {
		r, e = s.Show(t.Context(), query, false)
		if e != nil || len(r.Jobs) != 1 || r.Jobs[0].DisplayName != "DK · Notes · Export notes" || r.Jobs[0].Action != "save" || len(r.Jobs[0].Registrations) != 2 {
			t.Fatal(query, r, e)
		}
	}
	for _, query := range []string{"", " ..", "../x", "/dir/../etc", "x\n", strings.Repeat("x", 4097)} {
		if _, e = s.Show(t.Context(), query, false); !errors.Is(e, ErrQuery) {
			t.Fatal(query, e)
		}
	}
	if _, e = s.Show(t.Context(), "/etc/passwd", false); !errors.Is(e, ErrMissing) {
		t.Fatal(e)
	}
	snap.Registrations[2].Label = "dk.schedule.notes.export"
	if _, e = s.Show(t.Context(), "dk.schedule.notes.export", false); !errors.Is(e, ErrAmbiguous) {
		t.Fatal(e)
	}
	if _, e = s.Show(t.Context(), "notes.export", false); e != nil {
		t.Fatal(e)
	}
	c.err = errors.New("partial")
	s.Catalog = c
	r, e = s.List(t.Context(), false)
	if e != nil || len(r.Issues) != 1 || r.Issues[0] != "catalog_incomplete" || r.Jobs[0].State != "unknown" || r.Jobs[2].State != "unmatched" {
		t.Fatal(r, e)
	}
	if _, e = s.Show(t.Context(), "unknown", false); e == nil || errors.Is(e, ErrMissing) {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e = s.List(ctx, false); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
