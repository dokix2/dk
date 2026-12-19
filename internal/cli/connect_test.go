package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/rpc"
)

type rpcReply struct {
	ID     any             `json:"id"`
	Error  *rpc.Error      `json:"error"`
	Result json.RawMessage `json:"result"`
}

func TestConnectSameApprovalAndRetry(t *testing.T) {
	s, src := packageSandbox(t)
	s.run("setup", "--from", src, "--yes")
	var menu environment.Choices
	if err := json.Unmarshal([]byte(s.run("env", "choices", "--json")), &menu); err != nil || len(menu.Machines) != 1 || len(menu.Machines[0].Items) != 3 {
		t.Fatal(menu, err)
	}
	call := func(method string, p any) rpcReply {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": p, "id": "test"})
		if err != nil {
			t.Fatal(err)
		}
		data := s.run("connect", "--request", string(raw))
		var r rpcReply
		if err = json.Unmarshal([]byte(data), &r); err != nil || r.ID != "test" {
			t.Fatal(data, err)
		}
		return r
	}
	choices := call("setup.choices", struct{}{})
	if !bytes.Equal(bytes.TrimSpace([]byte(s.run("env", "choices", "--json"))), choices.Result) {
		t.Fatal("different catalog", string(choices.Result))
	}
	p := map[string]any{"items": []string{"package:browser", "package:editor"}, "machines": []string{menu.Local}}
	plan := call("env.plan", p)
	var r environment.Report
	if err := json.Unmarshal(plan.Result, &r); err != nil || r.State != "changes" || len(r.Items) != 3 {
		t.Fatal(plan.Error, r, err)
	}
	cliPlan := s.preview("plan", "--machines", menu.Local, "--select", "package:editor,package:browser")
	if cliPlan != r.PlanID {
		t.Fatal("RPC/CLI plan mismatch", cliPlan, r.PlanID)
	}
	applies := filepath.Join(s.home, "applies")
	before := s.read(applies)
	if r := call("env.apply", p); r.Error == nil || r.Error.Code != -32602 {
		t.Fatal(r)
	}
	p["plan_id"] = cliPlan
	if r := call("env.apply", p); r.Error == nil || r.Error.Code != -32602 {
		t.Fatal(r)
	}
	p["approved"] = true
	p["items"] = []string{"package:editor"}
	if r := call("env.apply", p); r.Error == nil || r.Error.Kind != "plan_changed" {
		t.Fatal(r.Error)
	}
	s.reject("plan changed", "setup", "--select", "package:browser", "--plan-id", cliPlan, "--yes")
	if s.read(applies) != before {
		t.Fatal("changed without exact approval")
	}
	p["items"] = []string{"package:editor", "package:browser"}
	got := call("env.apply", p)
	if err := json.Unmarshal(got.Result, &r); err != nil || r.State != "ok" || s.read(applies) != before+"brew:dk-test-browser\nbrew:dk-test-editor\n" {
		t.Fatal(err, r, got.Error)
	}
	after := s.read(applies)
	if r := call("env.apply", p); r.Error == nil || r.Error.Kind != "plan_changed" || s.read(applies) != after {
		t.Fatal("stale apply", r)
	}
	for _, args := range [][]string{{"--select", ""}, {"--machines", ""}, {"--select", "package:editor", "--select", "package:browser"}, {"--select", "package:editor", "--with", "all"}, {"--machines", menu.Local, "--all"}, {"--select", "package:editor", "--core"}} {
		if out, err := callEnv(t, append([]string{"setup", "--yes"}, args...)...); err == nil {
			t.Fatal(args, out)
		}
	}
	if s.read(applies) != after {
		t.Fatal("bad flags changed state")
	}
}

func TestConnectMultipleCallsAndInvalidInput(t *testing.T) {
	s := newSandbox(t)
	var out, diag bytes.Buffer
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","method":"hello","id":1}`,
		`not JSON`,
		`{"jsonrpc":"2.0","method":"hello","id":1,"id":2}`,
		`{"jsonrpc":"2.0","method":"env.apply","params":{"approved":true}}`,
		`{"jsonrpc":"2.0","method":"env.apply","params":{"machines":[],"items":[]},"id":3}`,
		`{"jsonrpc":"2.0","method":"env.plan","params":{"machines":["a"],"items":["app:x"],"extra":true},"id":4}`,
		`{"jsonrpc":"2.0","method":"env.apply","params":{"approved":false,"approved":true},"id":5}`,
		`{"jsonrpc":"2.0","method":"arbitrary.shell","id":6}`,
		`{"jsonrpc":"2.0","method":"plugin.list","id":7}`,
		`{"jsonrpc":"2.0","method":"marketplace.search","params":{"query":"hello"},"id":8}`,
		`{"jsonrpc":"2.0","method":"hello","id":"end"}`,
	}, "\n")
	if err := environmentCommand(t.Context(), []string{"connect"}, strings.NewReader(input), &out, &diag, "test"); err != nil || diag.Len() != 0 {
		t.Fatal(err, diag.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	codes := []int{0, -32700, -32600, -32602, -32602, -32600, -32601, 0, 0, 0}
	if len(lines) != len(codes) {
		t.Fatal(out.String())
	}
	for i, line := range lines {
		var reply rpcReply
		if err := json.Unmarshal([]byte(line), &reply); err != nil {
			t.Fatal(line, err)
		}
		if codes[i] == 0 && (reply.Error != nil || reply.Result == nil) || codes[i] != 0 && (reply.Error == nil || reply.Error.Code != codes[i]) {
			t.Fatal(i, line)
		}
	}
	if !strings.Contains(lines[0], "env.apply") || !strings.Contains(lines[len(lines)-1], `"id":"end"`) {
		t.Fatal(out.String())
	}
	s.absent(filepath.Join(s.home, ".config/dk/environment.json"))
	s.reject("usage: dk connect", "connect", "--request", "{}", "--yes")
	s.reject("usage: dk connect", "connect", "--shell")
}

func TestConnectNeverExecutesNotification(t *testing.T) {
	s, src := packageSandbox(t)
	s.run("setup", "--from", src, "--yes")
	var menu environment.Choices
	if err := json.Unmarshal([]byte(s.run("env", "choices", "--json")), &menu); err != nil {
		t.Fatal(err)
	}
	id := s.preview("plan", "--select", "package:browser")
	data := fmt.Sprintf(`{"jsonrpc":"2.0","method":"env.apply","params":{"machines":[%q],"items":["package:browser"],"approved":true,"plan_id":%q}}`, menu.Local, id)
	before := s.read(filepath.Join(s.home, "applies"))
	if got := s.run("connect", "--request", data); got != "" || s.read(filepath.Join(s.home, "applies")) != before {
		t.Fatal("unattended write", got)
	}
}
