package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/service"
	wire "github.com/dokix2/dk/protocol/commandv1"
)

func TestServiceAddParityAndApproval(t *testing.T) {
	s := newSandbox(t)
	p, err := config.PathsForUser()
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(s.home, "bin", "board service")
	fired := filepath.Join(s.home, "started")
	s.write(exe, "#!/bin/sh\ntouch "+fired+"\n")
	if err := os.Chmod(exe, 0700); err != nil {
		t.Fatal(err)
	}
	argv := []string{exe, "-B", "serve.py", "--json", "--yes", "--plan-id", "--", "$USER %n", "", "두 단어"}
	args := []string{"service", "add", "board", "--cwd", s.home, "--json", "--"}
	q := params{"name": "board", "cwd": s.home, "argv": argv}
	raw := s.run(append(args, argv...)...)
	var got, expected service.Change
	if json.Unmarshal([]byte(raw), &got) != nil || json.Unmarshal(s.rpc("service.add", q), &expected) != nil ||
		!reflect.DeepEqual(got, expected) || got.State != "changes" || got.Spec.Restart != "on-failure" || !reflect.DeepEqual(got.Spec.Argv, argv) {
		t.Fatalf("preview %s vs %+v", raw, expected)
	}
	s.absent(filepath.Join(p.Data, "services"))
	s.absent(fired)
	id := got.PlanID
	q["argv"] = argv[:2]
	s.rejectApproval("service.add", q, id)
	q["argv"] = argv
	s.write(exe, "#!/bin/sh\nexit 44\n")
	s.rejectApproval("service.add", q, id)
	s.absent(filepath.Join(p.Data, "services"))
	if json.Unmarshal(s.rpc("service.add", q), &got) != nil || got.PlanID == id {
		t.Fatal(got)
	}
	if !bytes.Contains(s.approve("service.add", q, got.PlanID), []byte(`"applied":true`)) {
		t.Fatal(got)
	}
	s.rejectApproval("service.add", q, got.PlanID)
	s.absent(fired)
	s.absent(filepath.Join(s.home, "Library", "LaunchAgents"))
	s.absent(filepath.Join(filepath.Dir(p.Config), "systemd"))
	path := filepath.Join(p.Data, "services", "registry.json")
	if info, err := os.Lstat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	if !strings.Contains(s.run(append(args, argv...)...), `"action":"noop"`) {
		t.Fatal("duplicate name not idempotent")
	}
	s.write(path, strings.Replace(s.read(path), "serve.py", "altered.py", 1))
	if r := s.request("service.list", nil); r.Error == nil || r.Error.Kind != "service_state" {
		t.Fatal(r)
	}
}

func TestServiceParameters(t *testing.T) {
	s := newSandbox(t)
	s.parity("service.list", nil, "service", "list")
	if wire.ValidName("service") || environment.ValidFeatureName("service") {
		t.Fatal("command not reserved")
	}
	for method, params := range map[string][]params{
		"service.list":     {{"name": "target"}},
		"service.discover": {{"all": true}},
		"service.status":   {{}, {"name": "../a"}},
		"service.logs":     {{"name": "a", "lines": 0}, {"name": "a", "lines": 1001}},
		"service.import":   {{"name": "a"}, {"name": "a", "label": "../other"}, {"name": "a", "label": "dk.schedule.demo.export"}},
		"service.add":      {{"name": "a", "argv": []string{"relative"}, "cwd": "/"}, {"name": "a", "argv": []string{"/path", "\n"}, "cwd": "/"}, {"name": "a", "argv": []string{"/path"}, "cwd": "/", "restart": "never"}},
		"service.stop":     {{"name": "a", "label": "external.agent"}, {"name": "a", "approved": true}},
	} {
		for _, q := range params {
			r := s.request(method, q)
			if r.Error == nil || r.Error.Code != -32602 {
				t.Fatal(method, q, r.Error)
			}
		}
	}
	for _, args := range [][]string{{"add", "a", "--cwd", "/", "/bin/example"}, {"status"}, {"import", "com.example.app"}, {"logs", "a", "--lines", "0"}, {"list", "--yes"}, {"remove", "../a"}, {"restart", "a", "--yes"}} {
		if _, err := callEnv(t, append([]string{"service"}, args...)...); err == nil {
			t.Fatal(args)
		}
	}
	if r := s.request("service.remove", params{"name": "other"}); r.Error == nil || r.Error.Kind != "service_missing" {
		t.Fatal(r)
	}
	t.Setenv("DK_CALL_PATH", "caller")
	t.Setenv("DK_CALL_RELEASE", strings.Repeat("a", 64))
	if _, err := callEnv(t, "service", "start", "a"); !errors.Is(err, environment.ErrInvocation) {
		t.Fatal(err)
	}
	if r := s.request("service.start", params{"name": "a"}); r.Error == nil || r.Error.Kind != "plugin_call_denied" {
		t.Fatal(r)
	}
}
