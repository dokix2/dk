package cli

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type params = map[string]any

func (s sandbox) request(method string, input params) rpcReply {
	s.t.Helper()
	if input == nil {
		input = params{}
	}
	raw := s.json(params{"jsonrpc": "2.0", "id": "test", "method": method, "params": input})
	var reply rpcReply
	out := s.run("connect", "--request", raw)
	if err := json.Unmarshal([]byte(out), &reply); err != nil || reply.ID != "test" {
		s.t.Fatal(method, out, err)
	}
	return reply
}
func (s sandbox) rpc(method string, input params) json.RawMessage {
	s.t.Helper()
	r := s.request(method, input)
	if r.Error != nil || r.Result == nil {
		s.t.Fatal(method, r.Error)
	}
	return r.Result
}
func (s sandbox) parity(method string, input params, cmd ...string) string {
	s.t.Helper()
	raw := s.rpc(method, input)
	cli := s.run(append(cmd, "--json")...)
	var a, b params
	if json.Unmarshal(raw, &a) != nil || json.Unmarshal([]byte(cli), &b) != nil {
		s.t.Fatal(method, string(raw), cli)
	}
	delete(a, "observed_at")
	delete(b, "observed_at")
	if !reflect.DeepEqual(a, b) {
		s.t.Fatal(method, a, b)
	}
	id, _ := a["plan_id"].(string)
	return id
}
func (s sandbox) approve(method string, input params, id string) json.RawMessage {
	s.t.Helper()
	if len(id) != 64 {
		s.t.Fatal("missing plan ID", method, id)
	}
	q := maps.Clone(input)
	q["approved"], q["plan_id"] = true, id
	return s.rpc(method, q)
}
func (s sandbox) rejectApproval(method string, input params, id string) {
	s.t.Helper()
	q := maps.Clone(input)
	q["approved"], q["plan_id"] = true, id
	if r := s.request(method, q); r.Error == nil || r.Error.Kind != "plan_changed" {
		s.t.Fatal(method, r.Error, string(r.Result))
	}
}

func TestRPCMarketAndPluginLifecycle(t *testing.T) {
	s := newSandbox(t)
	dir := filepath.Join(s.home, "demo")
	publish := func(version string) string {
		p := sample("greet", version, "greet-"+version)
		file := filepath.Join(dir, "plugin.json")
		s.write(file, s.json(p))
		s.index(dir, p)
		s.write(filepath.Join(dir, "greet-"+version), program("greet", version))
		return file
	}
	file := publish("1.0.0")
	for _, kind := range []string{"plugin", "marketplace"} {
		s.parity(kind+".validate", params{"path": dir, "local": true}, kind, "validate", dir, "--local")
	}
	built := s.rpc("marketplace.build", params{"name": "Demo", "files": []string{file}, "local": true})
	var index, expected params
	if json.Unmarshal(built, &index) != nil || json.Unmarshal([]byte(s.run("marketplace", "build", "--name", "Demo", "--local", file)), &expected) != nil || !reflect.DeepEqual(index, expected) {
		t.Fatal(string(built))
	}
	market := params{"alias": "demo", "source": dir}
	add := s.parity("marketplace.add", market, "marketplace", "add", "demo", dir)
	if s.run("marketplace", "list", "--json") == "" {
		t.Fatal("empty result")
	}
	s.approve("marketplace.add", market, add)
	s.parity("marketplace.list", nil, "marketplace", "list")
	s.parity("marketplace.search", params{"query": "document", "marketplace": "demo"}, "plugin", "search", "document", "--marketplace", "demo")
	plugin := params{"name": "demo/greet"}
	s.parity("plugin.info", plugin, "plugin", "info", "demo/greet")
	install := s.parity("plugin.install", plugin, "plugin", "install", "demo/greet")
	s.reject("unknown command", "greet")
	s.approve("plugin.install", plugin, install)
	s.parity("plugin.list", nil, "plugin", "list")
	s.parity("feature.list", nil, "feature", "list")
	handoff := s.rpc("plugin.run", params{"name": "greet", "args": []string{"a b", "$(unused)"}})
	if !strings.Contains(string(handoff), `"argv":["dk","greet","a b","$(unused)"]`) {
		t.Fatal(string(handoff))
	}
	publish("1.1.0")
	refresh := s.parity("marketplace.update", params{"alias": "demo"}, "marketplace", "update", "demo")
	publish("1.2.0")
	s.rejectApproval("marketplace.update", params{"alias": "demo"}, refresh)
	all := params{"all": true}
	refresh = s.parity("marketplace.update", all, "marketplace", "update", "--all")
	s.approve("marketplace.update", all, refresh)
	s.parity("plugin.outdated", nil, "plugin", "outdated")
	update := s.parity("plugin.update", plugin, "plugin", "update", "demo/greet")
	s.approve("plugin.update", plugin, update)
	if out := s.run("greet"); !strings.Contains(out, "1.2.0") {
		t.Fatal(out)
	}
	name := params{"name": "greet"}
	remove := s.parity("plugin.remove", name, "plugin", "remove", "greet")
	rollback := s.parity("plugin.rollback", name, "feature", "rollback", "greet")
	s.rejectApproval("plugin.remove", name, rollback)
	s.approve("plugin.rollback", name, rollback)
	s.rejectApproval("plugin.remove", name, remove)
	if out := s.run("greet"); !strings.Contains(out, "1.0.0") {
		t.Fatal(out)
	}
	remove = s.parity("plugin.remove", name, "feature", "remove", "greet")
	s.approve("plugin.remove", name, remove)
	s.reject("unknown command", "greet")
	rm := s.parity("marketplace.remove", params{"alias": "demo"}, "marketplace", "remove", "demo")
	s.approve("marketplace.remove", params{"alias": "demo"}, rm)
	if result := string(s.rpc("marketplace.list", nil)); !strings.Contains(result, `"marketplaces":[]`) {
		t.Fatal(result)
	}
}

func TestRPCBindingPinAndMachines(t *testing.T) {
	s := newSandbox(t)
	repo := filepath.Join(s.home, "inventory")
	request := params{"directory": repo, "machine": "laptop"}
	args := []string{"--dir", repo, "--machine", "laptop", "--preview"}
	initID := s.parity("env.init", request, append([]string{"env", "init"}, args...)...)
	s.absent(repo)
	s.approve("env.init", request, initID)
	s.git(repo, "add", ".")
	s.git(repo, "commit", "-qm", "initial")
	bind := s.parity("env.bind", request, append([]string{"env", "bind"}, args...)...)
	s.write(filepath.Join(repo, "mise.toml"), "[bootstrap.remote.hosts.laptop]\nhost='laptop'\n[bootstrap.remote.hosts.lab]\nhost='lab.invalid'\n")
	s.git(repo, "commit", "-qam", "add lab")
	s.rejectApproval("env.bind", request, bind)
	s.absent(filepath.Join(s.home, ".config/dk/environment.json"))
	bind = s.parity("env.bind", request, append([]string{"env", "bind"}, args...)...)
	s.approve("env.bind", request, bind)
	s.parity("env.show", params{"expect_machine": "laptop"}, "env", "show")
	s.parity("machine.list", nil, "machine", "list")
	s.parity("env.machines", nil, "env", "machines")
	s.parity("setup.choices", nil, "env", "choices")
	s.parity("env.status", params{"base": true, "machines": []string{"laptop"}}, "status")
	s.parity("env.outdated", nil, "env", "outdated")

	path := filepath.Join(s.home, "build")
	s.write(path, "local test fixture")
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(s.read(path))))
	bundle := params{"platform": "linux-amd64", "dk": params{"path": path, "sha256": digest}}
	provision := params{"machine": "lab", "bundle": bundle}
	plan := s.parity("machine.provision", provision, "provision", "--platform", "linux-amd64", "--machine", "lab", "--dk-bin", path, "--dk-sha256", digest)
	if len(plan) != 64 {
		t.Fatal("no scoped provision plan")
	}
	s.write(path, "other bytes")
	if r := s.request("machine.provision", provision); r.Error == nil {
		t.Fatal("accepted changed bundle")
	}

	s.mockGitHub()
	s.publishRelease("1.0.0")
	s.run("marketplace", "add", "demo", "github:example/demo", "--yes")
	pin := params{"name": "demo/greet", "directory": repo}
	pinID := s.parity("plugin.pin", pin, "plugin", "pin", "demo/greet", "--dir", repo)
	target := filepath.Join(repo, "plugins", "greet.json")
	s.absent(target)
	s.approve("plugin.pin", pin, pinID)
	if !strings.Contains(s.read(target), "github-release:") {
		t.Fatal("missing pin")
	}
	unpin := params{"name": "greet", "directory": repo}
	removeID := s.parity("plugin.unpin", unpin, "plugin", "unpin", "greet", "--dir", repo)
	s.approve("plugin.unpin", unpin, removeID)
	s.absent(target)
	if dirty := s.git(repo, "status", "--porcelain"); dirty != "" {
		t.Fatal(dirty)
	}
}

func TestRPCBootstrapAndCore(t *testing.T) {
	s, src := packageSandbox(t)
	core := params{"core": true}
	s.parity("setup.plan", core, "setup", "--core")
	s.parity("core.status", params{"tool": "gh"}, "core", "status", "gh")
	if r := s.rpc("core.shellenv", nil); !strings.Contains(string(r), "script") {
		t.Fatal(string(r))
	}
	p := params{"from": src, "as": "demo", "with": []string{"editor"}}
	id := s.parity("setup.plan", p, "setup", "--from", src, "--as", "demo", "--with", "editor")
	s.absent(filepath.Join(s.home, "applies"))
	s.approve("setup.apply", p, id)
	if got := s.read(filepath.Join(s.home, "applies")); got != "brew:dk-test-base\nbrew:dk-test-editor\n" {
		t.Fatal(got)
	}
	s.parity("env.plan", params{"machines": []string{"demo"}, "only": true, "with": []string{"browser"}}, "plan", "--only", "browser")
	fakeFormulae(t, s)
	s.write(filepath.Join(s.home, "bin/gh"), "#!/bin/sh\necho 'gh version 2.105.0'\n")
	target, _ := fixtureGHUpdate()
	q := params{"tool": "gh", "version": target}
	plan := s.parity("core.update", q, "core", "update", "gh", "--version", target)
	s.rejectApproval("core.update", params{"tool": "gh", "version": "2.107.0"}, plan)
	if _, err := os.Stat(filepath.Join(s.home, ".local/share/dk/core")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
