package dependencies

import (
	"fmt"
	"maps"
	"testing"

	"github.com/dokix2/dk/internal/pluginspec"
)

// Every successful plan must be safe at each intermediate activation. The
// planner uses incremental checks; use the slower full walk as an oracle.
func FuzzActiveUsers(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6})
	f.Add([]byte{7, 45, 202, 53, 224, 21, 27, 2, 38, 6, 8, 211, 4, 13, 45, 33})
	f.Add([]byte{5, 17, 209, 177, 53, 7, 13, 21, 255})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) == 0 {
			return
		}
		pos := 0
		read := func() byte { n := data[pos%len(data)]; pos++; return n }
		count := int(read()%8) + 2
		ids := make([]string, count)
		for i := range ids {
			ids[i] = fmt.Sprintf("node-%d", i)
		}
		installed := Snapshot{}
		offered := Snapshot{}
		targets := Snapshot{}
		for i, id := range ids {
			// Initially each consumer uses only an earlier, installed provider.
			old := release("1.5.0")
			if i > 0 {
				key := ids[int(read())%i]
				if _, ok := installed[key]; ok && read()%2 == 1 {
					old.Requirements = []requirement{needs(key)}
					old.Providers = map[string]string{key: old.Source}
				}
			}
			if read()%4 != 0 {
				installed[id] = old
			}
			version := "1.8.0"
			if read()%2 == 0 {
				version = "2.0.0"
			}
			next := release(version)
			for j, key := range ids {
				if i == j {
					continue
				}
				n := read()
				if n%5 != 0 {
					continue
				}
				req := needs(key)
				switch n % 4 {
				case 0:
					req.Min = "1.7.0"
				case 1:
					req.Before = "3.0.0"
				case 2:
					req.Min = "2.0.0"
					req.Before = "3.0.0"
				}
				next.Requirements = append(next.Requirements, req)
			}
			offered[id] = next
			if i == count-1 || read()%3 == 0 {
				targets[id] = next
			}
		}
		intent := Intent{Targets: targets}
		c := market(offered)
		p := Plan(installed, intent, c)
		if len(p.Issues) != 0 {
			return
		}
		live := maps.Clone(installed)
		seen := map[string]bool{}
		for _, id := range p.Order {
			next := p.Releases[id]
			if seen[id] || next.Version == "" || !next.ValidSelection() {
				t.Fatalf("invalid activation: %+v", p)
			}
			if old, ok := live[id]; ok && (pluginspec.CompareVersions(next.Version, old.Version) < 0 || old.Source != next.Source) {
				t.Fatalf("regression: %+v", p)
			}
			if err := CheckChange(live, id, &next); err.Reason != "" {
				t.Fatalf("unsafe activation of %s: %+v, plan %+v", id, err, p)
			}
			seen[id] = true
			live[id] = next
			for user := range live {
				if issue := Check(live, user); issue.Reason != "" {
					t.Fatalf("broken %s after %s: %+v", user, id, issue)
				}
			}
		}
		if len(seen) != len(p.Releases) {
			t.Fatal("unscheduled release")
		}
		for id, v := range targets {
			if live[id].Version != v.Version {
				t.Fatal("discarded explicit target")
			}
		}
		again := Plan(live, intent, c)
		if len(again.Issues) != 0 || !maps.EqualFunc(again.Releases, p.Releases, Release.Same) {
			t.Fatalf("not idempotent: %+v, %+v", p, again)
		}
	})
}
