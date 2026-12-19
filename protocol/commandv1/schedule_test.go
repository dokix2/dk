package commandv1

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestScheduledJob(t *testing.T) {
	d := Declaration{Version: Version, Actions: map[string]string{"inspect": Read, "notes.save": Review}}
	if !d.Valid() || ValidName("schedule") {
		t.Fatal("optional jobs and reserved name")
	}
	d.ScheduledJobs = map[string]ScheduledJob{}
	if d.Valid() {
		t.Fatal("explicitly empty jobs")
	}
	check := func(want bool, key string, j ScheduledJob) {
		t.Helper()
		d.ScheduledJobs = map[string]ScheduledJob{key: j}
		if d.Valid() != want {
			t.Fatalf("validity %v wanted for %s %v", want, key, j)
		}
	}
	base := ScheduledJob{Title: "Export notes · daily", Action: "notes.save", Input: json.RawMessage(`{"labels":["draft"],"publish":true}`), Every: "1h30m"}
	check(true, "export", base)
	check(true, "ping", ScheduledJob{Title: "Check", Action: "inspect", At: []string{"00:00", "23:59"}, Timezone: "Asia/Seoul"})
	for _, key := range []string{"", "bad.id", "../target", "Check", strings.Repeat("x", 64)} {
		check(false, key, base)
	}
	for _, title := range []string{"", " x", "x ", "x\nz", "x\u202ey", "\x1b[1m", strings.Repeat("界", 97)} {
		j := base
		j.Title = title
		check(false, "export", j)
	}
	for _, duration := range []string{"", "59s", "1", "-60s", "1h0.1s", "1d", "745h", "1.1ms"} {
		j := base
		j.Every = duration
		check(false, "export", j)
	}
	for _, input := range []string{`null`, `[]`, `{"apply":true,"apply":false}`, `{"foo-bar":0}`, `{"x":null}`, `{"nested":{"x":0,"x":1}}`, `{"text":"` + strings.Repeat("x", 8192) + `"}`} {
		j := base
		j.Input = json.RawMessage(input)
		check(false, "export", j)
	}
	j := base
	j.Action = "undeclared"
	check(false, "export", j)
	j = base
	j.Timezone = "local"
	check(false, "export", j)
	j.At = []string{"12:45"}
	check(false, "export", j)
	j.Every = ""
	check(true, "export", j)
	for _, zone := range []string{"", "../zone", "/tmp/time", "local\n", ".."} {
		j.Timezone = zone
		check(false, "export", j)
	}
	j.Timezone = "UTC"
	for _, at := range [][]string{nil, {}, {"24:00"}, {"02:60"}, {"9:32"}, {"01:00", "01:00"}} {
		j.At = at
		check(false, "export", j)
	}
	d.ScheduledJobs = map[string]ScheduledJob{}
	for i := range 33 {
		d.ScheduledJobs[fmt.Sprintf("job%d", i)] = base
	}
	if d.Valid() {
		t.Fatal("oversized declaration")
	}
}
