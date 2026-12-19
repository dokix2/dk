package rpcapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/app"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/rpc"
)

// Keep the discovery response, versioned envelope and user-facing command
// table in lockstep. No test in this package needs a live environment.
func TestContractAndDiscovery(t *testing.T) {
	home := t.TempDir()
	api := New(app.Headless(config.Paths{Home: home}, "test"))
	var out bytes.Buffer
	if err := rpc.RunMessage(t.Context(), api, []byte(`{"jsonrpc":"2.0","id":"hello","method":"hello"}`), &out); err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Result struct {
			Schema  int
			Version string
			Methods []string
			Modes   map[string]string
		}
	}
	if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	info := reply.Result
	if info.Schema != 1 || info.Version != "test" || !slices.Equal(info.Methods, slices.Sorted(maps.Keys(api.methods))) {
		t.Fatal(info)
	}
	readFile := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	var schema struct {
		Defs map[string]struct{ Enum []string } `json:"$defs"`
	}
	if err := json.Unmarshal(readFile("schemas/connect.v1.schema.json"), &schema); err != nil {
		t.Fatal(err)
	}
	declared := map[string]string{}
	for _, mode := range []string{"read", "review", "apply", "terminal"} {
		for _, name := range schema.Defs[mode].Enum {
			if _, duplicate := declared[name]; duplicate {
				t.Fatal("duplicate method", name)
			}
			declared[name] = mode
		}
	}
	if !maps.Equal(info.Modes, declared) {
		t.Fatalf("schema differs from hello\nhello: %v\nschema: %v", info.Modes, declared)
	}
	// Translations may change the prose. The CLI signatures, methods,
	// approval modes and parameter names must agree in both references.
	code := regexp.MustCompile("`[^`]+`")
	signatures := map[string][]string{}
	for _, doc := range []string{"docs/connect.md", "docs/connect.ko.md"} {
		documented := map[string]string{}
		for line := range strings.SplitSeq(string(readFile(doc)), "\n") {
			columns := strings.Split(line, " | ")
			if len(columns) != 4 || !strings.HasPrefix(columns[1], "`") {
				continue
			}
			name := strings.Trim(columns[1], "`")
			if _, duplicate := documented[name]; duplicate {
				t.Fatalf("%s: duplicate row for %s", doc, name)
			}
			documented[name] = columns[2]
			fields := code.FindAllString(line, -1)
			if previous, ok := signatures[name]; ok && !slices.Equal(previous, fields) {
				t.Errorf("%s: %s signature %v differs from %v", doc, name, fields, previous)
			}
			signatures[name] = fields
		}
		if !maps.Equal(info.Modes, documented) {
			t.Fatalf("%s differs from hello\nhello: %v\ndocs: %v", doc, info.Modes, documented)
		}
	}

	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatal("discovery changed HOME", entries, err)
	}
}

func TestNoMethodAcceptsPartialApproval(t *testing.T) {
	home := t.TempDir()
	api := New(app.Headless(config.Paths{Home: home}, "test"))
	for name, entry := range api.methods {
		for _, input := range []string{`{"approved":true}`, `{"plan_id":""}`, `{"plan_id":"` + strings.Repeat("f", 64) + `"}`, `{"approved":true,"plan_id":"invalid"}`} {
			if _, err := api.Call(t.Context(), name, []byte(input)); err == nil || err.Code != -32602 {
				t.Fatal(name, input, err)
			}
		}
		if entry.mode == "apply" {
			if _, err := api.Call(t.Context(), name, nil); err == nil || err.Code != -32602 {
				t.Fatal(name, err)
			}
		}
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestRejectBadScopesAndRedactErrors(t *testing.T) {
	a := New(app.Headless(config.Paths{Home: t.TempDir()}, "test"))
	for method, inputs := range map[string][]string{
		"env.plan":           {`{"base":true}`, `{"machines":["local"]}`, `{"machines":["local"],"base":true,"items":[]}`, `{"machines":["local"],"only":true}`, `{"machines":["local"],"with":["a,b"],"base":true}`, `{"machines":["local"],"items":["tool:node","tool:node"]}`},
		"setup.plan":         {`{}`, `{"core":true,"from":"example"}`, `{"core":true,"replace":true}`},
		"machine.list":       {`{"machines":["x"]}`},
		"marketplace.update": {`{}`, `{"alias":"demo","all":true}`},
		"inspect":            {`{"check_github":true}`, `{"subject":"node","check_github":true}`},
	} {
		for _, s := range inputs {
			if _, err := a.Call(t.Context(), method, []byte(s)); err == nil || err.Code != -32602 {
				t.Fatal(method, s, err)
			}
		}
	}
	for _, cause := range []error{errors.New("private-sentinel"), errors.Join(environment.ErrPlanChanged, errors.New("private-sentinel"))} {
		err := callError(cause)
		b, _ := json.Marshal(err)
		if strings.Contains(string(b), "private-sentinel") {
			t.Fatal("private diagnostic leaked")
		}
	}
}
