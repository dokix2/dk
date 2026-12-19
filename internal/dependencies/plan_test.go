package dependencies

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/dokix2/dk/internal/pluginspec"
)

type requirement = pluginspec.Requirement

func needs(id string) requirement {
	return requirement{ID: id, From: "self", Min: "1.3.0", Before: "2.0.0"}
}

func TestLargeGraphReportingAndLateBlocker(t *testing.T) {
	want, pool := chain(512)
	plan := Plan(nil, want, pool)
	if len(plan.Issues) != 0 || len(plan.Order) != 512 {
		t.Fatalf("%v", plan.Issues)
	}
	idx := NewIndex(plan.Releases)
	rows := make([]Usage, 0, 512)
	for n, id := range plan.Order {
		v := plan.Releases[id]
		row := idx.WhyWithin(id, Release{}, v, false, (384<<10)/len(plan.Order))
		if row.Total != 511-n || len(row.Impact)+row.Omitted != row.Total {
			t.Fatal(id, row)
		}
		rows = append(rows, row)
	}
	b, _ := json.Marshal(rows)
	if len(b) > 440<<10 {
		t.Fatal("large graph display exceeded budget", len(b))
	}
	s := Snapshot{"wiki": release("1.5.0")}
	for i := 0; i < 90; i++ {
		s[fmt.Sprintf("consumer-%02d", i)] = release("1.0.0", needs("wiki"))
	}
	r := needs("wiki")
	r.Before = "1.6.0"
	s["zz-last"] = release("1.5.0", r)
	why := NewIndex(s).Why("wiki", s["wiki"], release("1.7.0"), false)
	if why.Impact[0].Reason != VersionConflict || why.Impact[0].Path[0] != "plugin:zz-last" {
		t.Fatal("blocking consumer not visible")
	}
}

func chain(n int) (Intent, Candidates) {
	v := Snapshot{}
	for i := n - 1; i >= 0; i-- {
		id := fmt.Sprintf("plugin-%04d", i)
		v[id] = release("1.5.0")
		if i+1 < n {
			v[id] = release("1.5.0", needs(fmt.Sprintf("plugin-%04d", i+1)))
		}
	}
	return Intent{Targets: Snapshot{"plugin-0000": v["plugin-0000"]}}, market(v)
}

func BenchmarkChain(b *testing.B) {
	for _, n := range []int{64, 512} {
		want, c := chain(n)
		b.Run(fmt.Sprintf("n%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				p := Plan(nil, want, c)
				if len(p.Order) != n || len(p.Issues) != 0 {
					b.Fatal(p.Issues, len(p.Order))
				}
			}
		})
	}
}
func release(version string, requirements ...requirement) Release {
	return Release{Version: version, Source: "origin", Manifest: version, Requirements: requirements}
}
func market(releases Snapshot) Candidates {
	c := Candidates{Markets: map[string]map[string]Release{}}
	for id, v := range releases {
		c.Markets[id] = map[string]Release{v.Source: v}
	}
	return c
}

func TestVersionCases(t *testing.T) {
	standard := needs("wiki")
	other := standard
	other.Min = "1.5.0"
	incompatible := standard
	incompatible.Min, incompatible.Before = "2.0.0", "3.0.0"
	small := standard
	small.Min, small.Before = "1.5.2", "1.6.0"
	exact := func(v string) requirement { return requirement{ID: "wiki", From: "self", Exact: v} }
	for _, tt := range []struct {
		name, current, pin, advertised string
		requirements                   []requirement
		version, reason                string
	}{
		{"V01", "1.3.0", "", "1.8.0", []requirement{standard}, "1.3.0", ""},
		{"V02", "", "", "1.5.2", []requirement{standard}, "1.5.2", ""},
		{"V03", "1.2.0", "", "1.5.2", []requirement{standard}, "1.5.2", ""},
		{"V04", "1.2.0", "", "2.0.0", []requirement{standard}, "", VersionConflict},
		{"V05", "1.3.0", "1.5.2", "1.8.0", []requirement{standard}, "1.5.2", ""},
		{"V06", "", "1.5.2", "", []requirement{standard, other}, "1.5.2", ""},
		{"V07", "1.5.2", "1.2.0", "1.8.0", []requirement{standard}, "", VersionConflict},
		{"V08", "1.5.2", "", "1.8.0", []requirement{standard}, "1.5.2", ""},
		{"V09", "1.5.2", "2.0.0", "", []requirement{standard, incompatible}, "", VersionConflict},
		{"V10", "", "1.5.2", "", []requirement{exact("1.5.2"), small}, "1.5.2", ""},
		{"V11", "1.5.2", "1.5.2", "", []requirement{exact("1.5.2"), exact("1.5.3")}, "", VersionConflict},
		{"V12", "2.0.0", "", "1.5.2", []requirement{standard}, "", Downgrade},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := Snapshot{}
			c := market(nil)
			if tt.current != "" {
				s["wiki"] = release(tt.current)
			}
			if tt.advertised != "" {
				c = market(Snapshot{"wiki": release(tt.advertised)})
			}
			if tt.pin != "" {
				c.Pins = Snapshot{"wiki": release(tt.pin)}
			}
			want := Intent{Targets: Snapshot{}}
			for i, r := range tt.requirements {
				want.Targets[fmt.Sprintf("user-%d", i)] = release("1.0.0", r)
			}
			result := Plan(s, want, c)
			if result.Issues["wiki"].Reason != tt.reason {
				t.Fatalf("expected %q: %+v", tt.reason, result)
			}
			if tt.reason == "" && (len(result.Issues) != 0 || result.Releases["wiki"].Version != tt.version || result.Order[0] != "wiki") {
				t.Fatalf("expected wiki %s: %+v", tt.version, result)
			}
			reversed := Snapshot{}
			for _, id := range slices.Backward(keys(want.Targets)) {
				reversed[id] = want.Targets[id]
			}
			if q := Plan(s, Intent{Targets: reversed}, c); !reflect.DeepEqual(result, q) {
				t.Errorf("unstable results: %+v, %+v", result, q)
			}
		})
	}
}

func TestClosureAndUsage(t *testing.T) {
	c := market(Snapshot{"wiki": release("1.4.0", needs("index")), "index": release("1.4.0")})
	targets := Snapshot{"export": release("1.4.0", needs("wiki")), "report": release("1.4.0", needs("wiki"))}
	p := Plan(nil, Intent{Targets: targets}, c)
	if len(p.Issues) > 0 || !slices.Equal(p.Order, []string{"index", "wiki", "export", "report"}) {
		t.Fatalf("%+v", p)
	}
	if targets["report"].Providers != nil || c.Markets["wiki"]["origin"].Providers != nil {
		t.Fatal("mutated inputs")
	}
	s := p.Releases
	why := NewIndex(s).Why("index", s["index"], release("2.0.0"), false)
	if why.Total != 3 || why.Omitted != 0 || why.Impact[2].Reason != VersionConflict || !slices.Equal(why.Impact[2].Path, []string{"plugin:report", "plugin:wiki", "plugin:index"}) {
		t.Errorf("%+v", why)
	}
	if issue := CheckChange(s, "index", nil); issue.Reason != InUse {
		t.Errorf("%+v", issue)
	}
	if issue := CheckChange(s, "report", nil); issue.Reason != "" {
		t.Errorf("%+v", issue)
	}
	// Reuse verified installed releases even when their catalogs disappear.
	again := Plan(s, Intent{Targets: targets}, Candidates{})
	if !reflect.DeepEqual(p, again) {
		t.Errorf("not idempotent: %+v", again)
	}
	// Unselected installed users still protect an explicitly updated provider.
	if q := Plan(s, Intent{Targets: Snapshot{"index": release("2.0.0")}}, c); q.Issues["index"].Reason != VersionConflict {
		t.Errorf("%+v", q)
	}
	delete(s, "index")
	if issue := Check(s, "report"); issue.Reason != Missing || !slices.Equal(issue.Path, why.Impact[2].Path) {
		t.Errorf("%+v", issue)
	}
}

func TestOptionalBinding(t *testing.T) {
	opt := needs("wiki")
	opt.Optional = true
	opt.From = "marketplace"
	want := Intent{Targets: Snapshot{"report": release("1.0.0", opt)}}
	first := release("1.4.0")
	second := first
	second.Source = "other"
	c := market(Snapshot{"wiki": first})
	c.Markets["wiki"]["other"] = second
	if q := Plan(nil, want, c); len(q.Issues) > 0 || len(q.Releases) != 1 {
		t.Fatalf("not optional: %+v", q)
	}
	want.Optional = map[string][]string{"report": {"wiki"}}
	if q := Plan(nil, want, c); q.Issues["wiki"].Reason != SourceRequired {
		t.Fatalf("%+v", q)
	}
	want.Sources = map[string]string{"wiki": "other"}
	q := Plan(nil, want, c)
	if len(q.Issues) > 0 || q.Releases["report"].Providers["wiki"] != "other" {
		t.Fatalf("%+v", q)
	}
	want.Optional = nil
	want.Sources = nil
	want.Targets["report"] = release("1.1.0", opt)
	if p := Plan(q.Releases, want, c); len(p.Issues) > 0 || p.Releases["report"].Providers["wiki"] != "other" {
		t.Errorf("%+v", p)
	}
	want.Sources = map[string]string{"wiki": "origin"}
	if p := Plan(q.Releases, want, c); p.Issues["wiki"].Reason != SourceConflict {
		t.Errorf("%+v", p)
	}
	want.Sources = nil
	want.Targets["report"] = release("1.1.0")
	if p := Plan(q.Releases, want, c); p.Issues["report"].Reason != OptionalSelection {
		t.Errorf("%+v", p)
	}
	want.Optional = map[string][]string{"report": {}}
	if p := Plan(q.Releases, want, c); len(p.Issues) > 0 || len(p.Releases) != 1 {
		t.Errorf("%+v", p)
	}
}

func TestCycleAndTransition(t *testing.T) {
	wiki := release("1.4.0", needs("index"))
	idx := release("1.4.0", needs("wiki"))
	q := Plan(nil, Intent{Targets: Snapshot{"wiki": wiki}}, market(Snapshot{"index": idx}))
	if q.Issues["wiki"].Reason != Cycle || !slices.Equal(q.Issues["wiki"].Path, []string{"plugin:wiki", "plugin:index", "plugin:wiki"}) {
		t.Fatalf("%+v", q)
	}
	s := Snapshot{"report": release("1.0.0", needs("wiki")), "wiki": release("1.5.0")}
	dep := needs("wiki")
	dep.Min = "2.0.0"
	dep.Before = "3.0.0"
	want := Intent{Targets: Snapshot{"report": release("2.0.0", dep), "wiki": release("2.0.0")}}
	if q := Plan(s, want, Candidates{}); q.Issues["report"].Reason != Transition {
		t.Errorf("%+v", q)
	}
	dep.Min = "1.0.0"
	want.Targets["report"] = release("1.5.0", dep)
	if q := Plan(s, want, Candidates{}); len(q.Issues) > 0 || !slices.Equal(q.Order, []string{"report", "wiki"}) {
		t.Errorf("%+v", q)
	}
}

func TestSupersededEdgesAndImmutability(t *testing.T) {
	current := Snapshot{"wiki": release("1.3.0", needs("old")), "old": release("1.3.0")}
	high := needs("wiki")
	high.Min = "1.5.0"
	targets := Snapshot{"report": release("1.4.0", needs("wiki"), needs("extra"))}
	c := market(Snapshot{"extra": release("1.5.0", high), "wiki": release("1.5.0", needs("new")), "new": release("1.5.0")})
	before, _ := json.Marshal(current)
	q := Plan(current, Intent{Targets: targets}, c)
	after, _ := json.Marshal(current)
	if !slices.Equal(before, after) || len(q.Issues) > 0 || len(q.Releases) != 4 || q.Releases["old"].Version != "" {
		t.Errorf("%+v", q)
	}
	for _, bad := range []Release{release("1.3.0"), release("v1.3.0", needs("old")), release("1.3.0+build", needs("old"))} {
		if p := Plan(current, Intent{Targets: Snapshot{"wiki": bad}}, c); p.Issues["wiki"].Reason != ReleaseConflict {
			t.Errorf("%+v", p)
		}
	}
	c.ReadOnly = map[string]bool{"wiki": true}
	if p := Plan(current, Intent{Targets: targets}, c); p.Issues["wiki"].Reason != "dependency_policy_conflict" {
		t.Errorf("%+v", p)
	}
	other := maps.Clone(current)
	v := other["wiki"]
	v.Source = "other"
	other["wiki"] = v
	if p := Plan(other, Intent{Targets: targets}, c); p.Issues["wiki"].Reason != SourceConflict {
		t.Errorf("%+v", p)
	}
}

func TestUsageBoundDoesNotLimitProtection(t *testing.T) {
	s := Snapshot{"wiki": release("1.3.0")}
	for i := 0; i < 75; i++ {
		s[fmt.Sprintf("consumer-%02d", i)] = release("1.5.2", needs("wiki"))
	}
	r := needs("wiki")
	r.Before = "1.4.0"
	s["last"] = release("1.0.0", r)
	q := NewIndex(s).Why("wiki", s["wiki"], Release{}, true)
	if len(q.Impact) != 64 || q.Total != 76 || q.Omitted != 12 {
		t.Fatalf("%+v", q)
	}
	next := release("1.5.0")
	if issue := CheckChange(s, "wiki", &next); issue.Reason != VersionConflict {
		t.Errorf("%+v", issue)
	}
}
