package marketplace

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestManagementIsAnExplicitCompleteOptIn(t *testing.T) {
	const doc = `{"schema":%d,"id":"notes","version":"1.0.0","protocol":1,"description":"A notebook","requires_plugins":[],"capabilities":%s,"platforms":{"linux-amd64":{"source":"dk-notes","sha256":"%s"}}}`
	const commands = `"commands":{"version":1,"actions":{"save":"review"}}`
	const management = `"management":{"version":1}`
	parse := func(schema int, caps string) (*Plugin, error) {
		p := new(Plugin)
		if err := Decode([]byte(fmt.Sprintf(doc, schema, caps, strings.Repeat("0", 64))), p); err != nil {
			return nil, err
		}
		return p, p.Validate(true)
	}
	for _, tc := range []struct {
		schema  int
		caps    string
		version int
	}{
		{3, `{"resources":1}`, 1},
		{4, "{" + commands + "}", 0},
		{4, "{" + commands + "," + management + "}", 1},
	} {
		p, err := parse(tc.schema, tc.caps)
		if err != nil || p.Capabilities.ManagerVersion() != tc.version {
			t.Fatal(tc, p, err)
		}
		if b, err := json.Marshal(p.Capabilities); err != nil || string(b) != tc.caps {
			t.Fatal("capability receipt changed", tc.caps, string(b), err)
		}
	}
	for _, fields := range []string{
		commands + "," + management, commands + `,"management":{"version":0}`, commands + `,"management":{"version":2}`,
		commands + `,"management":null`, commands + `,"management":{}`, commands + `,"management":{"version":1,"detach":false}`,
		commands + "," + management + "," + management, commands + `,"resources":1,` + management, management, `"resources":1,` + management,
	} {
		for _, schema := range []int{2, 3, 4} {
			if schema == 4 && fields == commands+","+management {
				continue
			}
			if _, err := parse(schema, "{"+fields+"}"); err == nil {
				t.Fatal("invalid capability accepted", schema, fields)
			}
		}
	}
	for _, name := range []string{"list", "status", "install", "sync", "remove", "market", "resource"} {
		c := strings.Replace(commands, "save", name, 1)
		if _, err := parse(4, "{"+c+"}"); err != nil {
			t.Fatal("reserved a non-manager command", name, err)
		}
		if _, err := parse(4, "{"+c+","+management+"}"); err == nil {
			t.Fatal("manager command shadowed", name)
		}
	}
}

func TestCommandMetadata(t *testing.T) {
	const meta = `{"schema":4,"id":"notes","version":"1.0.0","protocol":1,"description":"A notebook","requires_plugins":[],"capabilities":{"commands":{"version":1,"actions":{"page.list":"read","save":"review"}}},"platforms":{"linux-amd64":{"source":"dk-notes","sha256":"%s"}}}`
	good := fmt.Sprintf(meta, strings.Repeat("0", 64))
	var valid Plugin
	if err := Decode([]byte(good), &valid); err != nil || valid.Validate(true) != nil {
		t.Fatal(err, valid)
	}
	idx := Index{Schema: CommandSchema, Name: "demo", Plugins: []Plugin{valid}}
	if err := idx.Validate(true); err != nil {
		t.Fatal(err)
	}
	idx.Schema = ResourceSchema
	if err := idx.Validate(true); err == nil {
		t.Fatal("accepted old index")
	}
	for _, pair := range [][2]string{
		{`"schema":4`, `"schema":3`}, {`"schema":4`, `"schema":5`}, {`"version":1`, `"version":2`},
		{`"commands"`, `"resources":1,"commands"`}, {`"commands"`, `"resources":0,"commands"`},
		{`"commands"`, `"other"`}, {`"requires_plugins":[],`, ""},
		{`"page.list":"read","save":"review"`, ""}, {`"save"`, `"page.list"`},
		{"page.list", "page..list"}, {"page.list", "--file"}, {"page.list", "Status"},
		{"page.list", strings.Repeat("z", 64)}, {"review", "terminal"}, {"read", "execute"},
		{`"actions"`, `"extra":true,"actions"`},
	} {
		var bad Plugin
		raw := strings.Replace(good, pair[0], pair[1], 1)
		if Decode([]byte(raw), &bad) == nil && bad.Validate(true) == nil {
			t.Fatal("accepted", raw)
		}
	}
	for i := range 64 {
		valid.Capabilities.Commands.Actions[fmt.Sprintf("x%d", i)] = "read"
	}
	if valid.Validate(true) == nil {
		t.Fatal("accepted too many actions")
	}
}

func TestScheduledJobsAreDataOnly(t *testing.T) {
	const doc = `{"schema":4,"id":"notes","version":"1.0.0","protocol":1,"description":"A notebook","requires_plugins":[],"capabilities":{"commands":{"version":1,"actions":{"save":"review"},"scheduled_jobs":{"export":{"title":"Export notes","action":"save","every":"1h","input":{"public":false}}}}},"platforms":{"linux-amd64":{"source":"dk-notes","sha256":"%s"}}}`
	raw := fmt.Sprintf(doc, strings.Repeat("0", 64))
	var p Plugin
	if e := Decode([]byte(raw), &p); e != nil || p.Validate(true) != nil || p.Capabilities.Commands.ScheduledJobs["export"].Action != "save" {
		t.Fatal(p, e)
	}
	for _, change := range [][2]string{
		{`"id":"notes"`, `"id":"schedule"`},
		{`"export":`, `"foo.bar":`},
		{`"action":"save"`, `"action":"other"`},
		{`"action":"save"`, `"action":"save","action":"save"`},
		{`"input":`, `"enabled":true,"input":`},
		{`"input":`, `"command":"sh","input":`},
		{`"input":`, `"label":"x","input":`},
		{`"input":`, `"approved":true,"input":`},
		{`"input":`, `"timezone":"local","input":`},
		{`"public":false`, `"public":true,"public":false`},
		{`"public":false`, `"public":null`},
	} {
		var bad Plugin
		s := strings.Replace(raw, change[0], change[1], 1)
		if Decode([]byte(s), &bad) == nil && bad.Validate(true) == nil {
			t.Fatal(s)
		}
	}
}
