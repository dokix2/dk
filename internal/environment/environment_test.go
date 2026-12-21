package environment

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/coretools"
)

type fixture struct {
	p        config.Paths
	dir, bin string
	t        *testing.T
}

func write(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}
func newFixture(t *testing.T) *fixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	saved := coretools.Native
	t.Cleanup(func() { coretools.Native = saved })
	coretools.Native.Brew = root
	coretools.Native.AlternateBrew = root + "/other"
	t.Setenv("NVM_DIR", "")
	t.Setenv("BUN_INSTALL", "")
	t.Setenv("VIRTUAL_ENV", "")
	t.Setenv("PYENV_ROOT", "")
	t.Setenv("UV_PYTHON_INSTALL_DIR", "")
	t.Setenv("MISE_DATA_DIR", "")
	t.Setenv("GOROOT", "")
	t.Setenv("CARGO_HOME", "")
	t.Setenv("RUSTUP_HOME", "")
	t.Setenv("RUSTUP_TOOLCHAIN", "")
	for _, key := range []string{"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "GIT_INDEX_FILE", "GIT_WORK_TREE", "GIT_DIR"} {
		t.Setenv(key, "")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	bin := filepath.Join(root, "bin")
	t.Setenv("PATH", bin+":"+filepath.Join(root, ".local/bin")+":/usr/bin:/bin")
	t.Setenv("TMPDIR", root)
	p, err := config.PathsForUser()
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{p: p, dir: filepath.Join(root, "env"), bin: bin, t: t}
	write(t, filepath.Join(bin, "mise"), "#!/bin/sh\n[ \"$1\" = --version ] || exit 10\necho '2026.12.9 test'\n", 0700)
	if err = Init(t.Context(), p, f.dir, "alpha"); err != nil {
		t.Fatal(err)
	}
	return f
}

// Keep host copies of gh, go and other managed tools out of both PATH and
// fallback discovery. Only expose utilities used by the fixture scripts.
func (f *fixture) isolateSystemTools() {
	f.t.Helper()
	dir := f.t.TempDir()
	for _, cmd := range []string{"git", "sh", "awk", "tr", "ln", "rm", "mkdir", "chmod", "cp", "grep", "cat", "dirname"} {
		path, err := exec.LookPath(cmd)
		if err != nil {
			f.t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(dir, cmd)); err != nil {
			f.t.Fatal(err)
		}
	}
	coretools.Native.System = dir
	coretools.Native.AlternateSystem = f.t.TempDir()
	f.t.Setenv("PATH", f.bin+":"+filepath.Join(f.p.Home, ".local/bin")+":"+dir)
}

func (f *fixture) git(args ...string) string {
	f.t.Helper()
	args = append([]string{"-c", "user.email=test@example.invalid", "-c", "user.name=test", "-c", "core.hooksPath=/dev/null", "-c", "commit.gpgSign=false"}, args...)
	cmd := exec.Command("git", args...)
	cmd.Dir = f.dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + f.p.Home, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
	b, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git failed: %v %s", err, b)
	}
	return strings.TrimSpace(string(b))
}
func (f *fixture) save() string {
	f.t.Helper()
	f.git("add", ".")
	f.git("commit", "-qm", "test")
	return f.git("rev-parse", "HEAD")
}
func (f *fixture) file(name, body string) {
	f.t.Helper()
	write(f.t, filepath.Join(f.dir, name), body, 0600)
}
func (f *fixture) bind() {
	f.t.Helper()
	if _, err := Bind(f.t.Context(), f.p, Binding{Machine: "alpha", Dir: f.dir}, false); err != nil {
		f.t.Fatal(err)
	}
}
func (f *fixture) do(q Request) Report {
	f.t.Helper()
	r, err := Execute(f.t.Context(), f.p, q)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}
func (f *fixture) manifest(id, version string, binary string, requirements string) {
	f.file("features/"+id+"/manifest.json", fmt.Sprintf(`{"id":%q,"version":%q,"protocol":1,"platforms":{%q:{"source":"bin","sha256":"%x"}},"requires":%s}`, id, version, Platform, sha256.Sum256([]byte(binary)), requirements))
	f.file("features/"+id+"/bin", binary)
}
func find(t *testing.T, r Report, id string) Item {
	t.Helper()
	for _, it := range r.Items {
		if it.ID == id {
			return it
		}
	}
	t.Fatalf("missing %s: %+v", id, r)
	return Item{}
}
func TestSnapshotAndLayering(t *testing.T) {
	f := newFixture(t)
	f.file("dk.toml", `schema=1
[features.notes]
mode="observe"
[environments.dev.features.sample]
mode="manage"
version="1.0.0"
`)
	f.file("profiles/alpha.toml", "[features.notes]\nmode='ignore'\n")
	first := f.save()
	f.bind()
	b, _ := ReadBinding(f.p)
	b.Environment = "dev"
	if _, err := Bind(t.Context(), f.p, b, false); err == nil {
		t.Fatal("replaced binding without consent")
	}
	if _, err := Bind(t.Context(), f.p, b, true); err != nil {
		t.Fatal(err)
	}
	f.file("dk.toml", "invalid config")
	if _, err := OpenSnapshot(t.Context(), f.p, b, ""); err == nil {
		t.Fatal("dirty worktree")
	}
	snap, err := OpenSnapshot(t.Context(), f.p, b, first)
	if err != nil {
		t.Fatal(err)
	}
	root := snap.Root
	c, err := Load(snap)
	if err != nil || c.Features["notes"].Mode != "ignore" || c.Features["sample"].Version != "1.0.0" {
		t.Fatalf("settings: %+v %v", c, err)
	}
	snap.Close()
	if _, err = os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("snapshot leaked")
	}
	if _, err = OpenSnapshot(t.Context(), f.p, b, "--help"); err == nil {
		t.Fatal("accepted revision argument")
	}
	if _, err = OpenSnapshot(t.Context(), f.p, b, strings.Repeat("0", 40)); err == nil {
		t.Fatal("accepted missing commit")
	}
}

func TestRejectInvalidConfigs(t *testing.T) {
	f := newFixture(t)
	good := "schema=1\n"
	for _, tc := range []struct{ dk, mise string }{
		{"schema=2", ""}, {"schema=1\nsecret='hidden'", ""}, {good + "[features.help]\nmode='manage'\nversion='1.0.0'", ""},
		{good + "[features.update]\nmode='observe'", ""}, {good + "[features.sample]\nmode='manage'\nversion='1.0.0'\nmanifest='../m.json'", ""},
		{good, "[tools]\nnode='{{exec(command=1)}}'"}, {good, "[bootstrap.hooks]\npost='echo x'"},
		{good, "[tool_alias]\ngit='conda:git'"},
		{good, "[tools]\ngit='2.54.0'\n[tool_alias]\ngit='conda:other'"},
		{good, "[tools]\ngit='2.54.0'\n[tool_alias]\ngit='{{exec(command=1)}}'"},
		{good, "[dotfiles.'~/data']\ncontent='{% set x = 1 %}'"},
		{good, "[bootstrap.remote.hosts.alpha]\nhost='one'\n[bootstrap.remote.hosts.beta]\nhost='ONE'\nport=22"},
		{good, "[dotfiles.'~/bad']\nmode='symlink'\nsource='../../bad'"},
		{good, "[bootstrap.files.'~/../bad']\nmode='0600'\ncontent='hi'"},
		{good, "[bootstrap.files.'~/bad']\nmode='0777'\ncontent='hi'"},
		{good, "[bootstrap.packages]\n'brew:gh'='absent'"},
		{good, "[bootstrap.remote.hosts.alpha]\nhost='-oanything'"},
		{good, "[bootstrap.remote.hosts.other]\nhost='other'"},
	} {
		f.file("dk.toml", tc.dk)
		f.file("mise.toml", tc.mise)
		if _, err := Load(&Snapshot{Root: f.dir, Binding: Binding{Machine: "alpha"}}); err == nil || strings.Contains(err.Error(), "hidden") {
			t.Errorf("bad settings accepted/leaked %q %q %v", tc.dk, tc.mise, err)
		}
	}
}
func TestScopedInstallAndRerun(t *testing.T) {
	f := newFixture(t)
	f.file("dk.toml", "schema=1\n[features.sample]\nmode='manage'\nversion='1.2.3'\n")
	f.manifest("sample", "1.2.3", "#!/bin/sh\nprintf '%s:%s' \"$1\" \"$2\"\nexit 17\n", `[{"tool":"git","phase":"setup"},{"tool":"later","phase":"publish"}]`)
	f.file("mise.toml", "[tools]\nnode='24'\n")
	f.save()
	f.bind()
	req := Request{Action: "setup", Feature: "sample"}
	a := f.do(req)
	b := f.do(req)
	if a.PlanID != b.PlanID || a.State != "changes" || len(a.Items) != 3 {
		t.Fatalf("unstable plan: %+v %+v", a, b)
	}
	if _, err := os.Stat(f.p.Data); !os.IsNotExist(err) {
		t.Error("preview wrote feature state")
	}
	req.Yes = true
	req.PlanID = strings.Repeat("0", 64)
	if _, err := Execute(t.Context(), f.p, req); err == nil {
		t.Fatal("allowed stale plan")
	}
	req.PlanID = a.PlanID
	if r := f.do(req); r.State != "ok" {
		t.Fatalf("setup failed %+v", r)
	}
	req.PlanID = ""
	if r := f.do(req); r.State != "ok" || find(t, r, "feature:sample").Action != "noop" {
		t.Fatalf("rerun changed state %+v", r)
	}
	var out bytes.Buffer
	code, err := Dispatch(t.Context(), f.p, "sample", []string{"show", "a b"}, nil, &out, &out)
	if code != 17 || err != nil || out.String() != "show:a b" {
		t.Fatalf("dispatch %d %v %s", code, err, out.String())
	}
	if _, err = Dispatch(t.Context(), f.p, "env", nil, nil, &out, &out); err == nil {
		t.Error("accepted builtin hijack")
	}
}
func TestIndependentFailureAndRetry(t *testing.T) {
	f := newFixture(t)
	f.file("dk.toml", "schema=1\n[features.alpha]\nmode='manage'\nversion='1.2.3'\n[features.beta]\nmode='manage'\nversion='1.2.3'\n")
	for _, id := range []string{"alpha", "beta"} {
		req := "[]"
		if id == "alpha" {
			req = `[{"tool":"required","phase":"setup"}]`
		}
		f.manifest(id, "1.2.3", "#!/bin/sh\nexit 0\n", req)
	}
	f.save()
	f.bind()
	q := Request{Action: "setup", Yes: true}
	a := f.do(q)
	if a.State != "partial" || find(t, a, "feature:beta").State != "ready" || find(t, a, "feature:alpha").Reason != "dependency_unavailable" {
		t.Fatal(a)
	}
	write(t, filepath.Join(f.bin, "required"), "#!/bin/sh\nexit 0\n", 0700)
	b := f.do(q)
	if b.State != "ok" || find(t, b, "feature:beta").Action != "noop" || find(t, b, "feature:alpha").Action != "install" {
		t.Fatal(b)
	}
}
func TestInspectAndTimeout(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"brew", "codex", "go", "python3", "uv"} {
		write(t, filepath.Join(f.bin, name), "#!/bin/sh\necho 1.2.3\n", 0700)
	}
	write(t, filepath.Join(f.bin, "node"), "#!/bin/sh\necho v22.14.2\necho SECRET123\n", 0700)
	write(t, filepath.Join(f.bin, "claude"), "#!/bin/sh\necho SECRET123 >&2\nexit 1\n", 0700)
	write(t, filepath.Join(f.bin, "gh"), "#!/bin/sh\nsleep 20\n", 0700)
	r := Inspect(t.Context(), f.p, "dev")
	b, _ := json.Marshal(r)
	if bytes.Contains(b, []byte("SECRET123")) || find(t, r, "tool:node").Version != "22.14.2" || find(t, r, "tool:claude").Reason != "probe_failed" || find(t, r, "tool:gh").Reason != "timeout" {
		t.Fatalf("unexpected probes %s", b)
	}
	if !slices.IsSortedFunc(r.Items, func(a, b Item) int { return strings.Compare(a.ID, b.ID) }) {
		t.Error("unstable ordering")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := probe(ctx, f.p, "node"); got.Reason != "canceled" {
		t.Error(got)
	}
}

func TestFetchPinnedRevisionFromTargetOrigin(t *testing.T) {
	f := newFixture(t)
	original := f.dir
	first := f.save()
	clone := filepath.Join(f.p.Home, "clone")
	f.git("clone", "--no-local", original, clone)
	f.file("dk.toml", "schema=1\n[features.notes]\nmode='observe'\n")
	next := f.save()
	f.dir = clone
	f.bind()
	f.file("untracked", "keep me")
	req := Request{Action: "plan", Local: true, Expect: "alpha", Revision: next}
	r := f.do(req)
	if r.State != "ok" || r.Revision != next || find(t, r, "feature:notes").State != "not_found" {
		t.Fatalf("wrong plan %v", r)
	}
	if f.git("rev-parse", "HEAD") != first || f.git("status", "--porcelain") != "?? untracked" {
		t.Fatal("modified worktree")
	}
	if _, err := Execute(t.Context(), f.p, Request{Action: "plan", Revision: next}); !errors.Is(err, errRevision) {
		t.Fatal("fetch persisted in local checkout", err)
	}
	req.Revision = strings.Repeat("f", 40)
	if row := f.do(req); row.Reason != "revision_unavailable" {
		t.Fatal(row)
	}
	for _, url := range []string{"https://key@server.invalid/path", "-u", "ext::file", "git@-o:repo", "/tmp/a\nb"} {
		if allowedOrigin(url) {
			t.Error("unsafe origin accepted")
		}
	}
	for _, url := range []string{"https://github.com/user/project.git", "git@repo.invalid:org/env.git", "ssh://git@repo.invalid:2222/p.git"} {
		if !allowedOrigin(url) {
			t.Error("valid origin rejected")
		}
	}
}

func TestToolsetPrecedenceAndPrivateLock(t *testing.T) {
	f := newFixture(t)
	f.file("dk.toml", "schema=1\ntoolset='common'\n[environments.dev]\ntoolset='development'\n")
	f.file("profiles/alpha.toml", "toolset='machine'\n")
	f.file("toolsets/machine/mise.toml", "[tools]\nnode='24'\n")
	f.file("toolsets/machine/mise.lock", "lockfile_version=2\n[[tools.node]]\nversion='24.7.1'\nspecifiers=['24']\n")
	f.file("mise.lock", "wrong project lock")
	f.save()
	if _, err := Bind(t.Context(), f.p, Binding{Machine: "alpha", Dir: f.dir, Environment: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	r := f.do(Request{Action: "plan"})
	if it := find(t, r, "tool:node"); it.Desired != "24.7.1" || it.Reason == "lock_mismatch" {
		t.Fatal(it)
	}
	f.file("toolsets/machine/mise.toml", "[bootstrap.remote.hosts.alpha]\nhost='other'\n")
	f.save()
	if _, err := Execute(t.Context(), f.p, Request{Action: "plan"}); err == nil {
		t.Fatal("toolset replaced SSH inventory")
	}
}

func TestVersionedRuntimeAndRollback(t *testing.T) {
	f := newFixture(t)
	setup := func(version, tool string) {
		f.file("dk.toml", "schema=1\n[features.sample]\nmode='manage'\nversion='"+version+"'\n")
		f.manifest("sample", version, "#!/bin/sh\n"+tool+"\n", fmt.Sprintf(`[{"tool":"git","phase":"setup"},{"tool":%q,"phase":"run"}]`, tool))
		write(t, filepath.Join(f.bin, tool), "#!/bin/sh\necho "+version+"\n", 0700)
		f.save()
		f.bind()
		if r := f.do(Request{Action: "setup", Yes: true}); r.State != "ok" {
			t.Fatal(r)
		}
	}
	testVersion := func(v string) {
		t.Helper()
		var buf bytes.Buffer
		rc, err := Dispatch(t.Context(), f.p, "sample", nil, nil, &buf, &buf)
		if rc != 0 || err != nil || strings.TrimSpace(buf.String()) != v {
			t.Fatalf("wrong version: %d, %v, %q", rc, err, buf.String())
		}
	}
	setup("1.0.0", "firsttool")
	testVersion("1.0.0")
	setup("1.1.0", "secondtool")
	testVersion("1.1.0")
	if _, err := Rollback(t.Context(), f.p, "sample"); err != nil {
		t.Fatal(err)
	}
	testVersion("1.0.0")
	if err := os.Remove(execPath(f.p, "sample", "1.1.0")); err != nil {
		t.Fatal(err)
	}
	if _, err := Rollback(t.Context(), f.p, "sample"); err == nil {
		t.Fatal("rolled back without a valid tool record")
	}
	testVersion("1.0.0")
	if err := os.Remove(execPath(f.p, "sample", "1.0.0")); err != nil {
		t.Fatal(err)
	}
	if _, err := Dispatch(t.Context(), f.p, "sample", nil, nil, nil, nil); err == nil {
		t.Fatal("unprepared feature ran using ambient PATH")
	}
}
func TestOrderedRuntimePaths(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	for _, file := range []string{"a/git", "a/node", "b/node"} {
		write(t, filepath.Join(root, file), "executable", 0700)
	}
	paths := []string{filepath.Join(a, "git"), filepath.Join(b, "node")}
	dirs, err := orderedPaths(paths)
	if err != nil || !slices.Equal(dirs, []string{b, a}) {
		t.Fatal(dirs, err)
	}
	write(t, filepath.Join(b, "git"), "other", 0700)
	if _, err = orderedPaths(paths); err == nil {
		t.Fatal("ambiguous runtime paths")
	}
}

func TestRawGitTree(t *testing.T) {
	for _, tc := range []struct{ mode, name, size string }{
		{"100644", "../outside", "0"}, {"100644", "/absolute", "0"}, {"120000", "link", "8"}, {"160000", "module", "-"},
		{"100644", "x/.Git/data", "0"}, {"100644", "oversize", "33554433"}, {"100644", "truncated", "-1"},
	} {
		line := tc.mode + " blob " + strings.Repeat("a", 40) + " " + tc.size + "\t" + tc.name + "\x00"
		if _, err := parseTree([]byte(line)); err == nil {
			t.Errorf("unsafe tree accepted: %+v", tc)
		}
	}
	f := newFixture(t)
	f.file("profiles/alpha.toml", "[features.notes]\nmode='ignore'\n")
	f.file("dk.toml", "schema=1\n[features.notes]\nmode='observe'\n")
	f.file("file name", "one\x00two\n")
	f.save()
	f.file(".git/info/attributes", "profiles/alpha.toml export-ignore\n")
	f.bind()
	b, _ := ReadBinding(f.p)
	s, err := OpenSnapshot(t.Context(), f.p, b, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg, err := Load(s)
	if err != nil || cfg.Features["notes"].Mode != "ignore" {
		t.Fatal("profile was ignored", err)
	}
	if data, err := os.ReadFile(filepath.Join(s.Root, "file name")); err != nil || string(data) != "one\x00two\n" {
		t.Fatal("binary contents changed", err)
	}
	if err = os.Rename(f.dir, f.dir+"-new"); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(f.dir+"-new", f.dir); err != nil {
		t.Fatal(err)
	}
	if _, err = OpenSnapshot(t.Context(), f.p, b, ""); err == nil {
		t.Fatal("followed a replaced repository")
	}
}

func TestRemoteReportConsistency(t *testing.T) {
	id := strings.Repeat("a", 64)
	q := Request{Action: "setup", Yes: true, PlanID: id}
	r := Report{State: "partial", PlanID: id, Items: []Item{{ID: "tool:node", State: "failed"}}}
	if !validRemoteReport(r, 2, q) || validRemoteReport(r, 0, q) {
		t.Fatal("partial state mismatch")
	}
	r.PlanID = strings.Repeat("b", 64)
	if validRemoteReport(r, 2, q) {
		t.Fatal("accepted result of another plan")
	}
	r.PlanID = id
	r.State = "ok"
	if validRemoteReport(r, 0, q) || validRemoteReport(r, 2, q) {
		t.Fatal("accepted contradictory report")
	}
	if !validRemoteReport(Report{State: "partial", Reason: "wrong_machine"}, 2, q) {
		t.Fatal("missing identity error")
	}
}

func TestFailedInstallRetentionAndRecovery(t *testing.T) {
	f := newFixture(t)
	f.file("dk.toml", "schema=1\n[features.sample]\nmode='manage'\nversion='1.0.0'\n")
	const binary = "#!/bin/sh\nexit 0\n"
	f.manifest("sample", "1.0.0", binary, "[]")
	f.file("features/sample/bin", "bad artifact")
	f.save()
	f.bind()
	q := Request{Action: "setup", Feature: "sample", Yes: true}
	history := filepath.Join(f.p.State, "environment", "history.json")
	for i := 0; i < 22; i++ {
		r := f.do(q)
		if r.State != "partial" || find(t, r, "feature:sample").Reason != "checksum_failed" {
			t.Fatal(i, r)
		}
		if _, err := os.Stat(execPath(f.p, "sample", "1.0.0")); !os.IsNotExist(err) {
			t.Fatal("failed transfer left an executable record")
		}
		for _, root := range []string{f.p.Home, Registry(f.p).Root} {
			entries, err := os.ReadDir(root)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), "dk-") || strings.HasPrefix(e.Name(), ".stage-") {
					t.Fatal("leaked scratch directory", e.Name())
				}
			}
		}
	}
	var pending map[string]journal
	if err := config.ReadJSON(pendingPath(f.p), &pending); err != nil || len(pending) != 1 {
		t.Fatal("duplicate unfinished entries", err)
	}
	f.file("features/sample/bin", binary)
	f.save()
	if r := f.do(q); r.State != "ok" {
		t.Fatal(r)
	}
	if _, err := os.Stat(pendingPath(f.p)); !os.IsNotExist(err) {
		t.Fatal("incomplete journal retained after success")
	}
	var runs []journal
	if err := config.ReadJSON(history, &runs); err != nil || len(runs) != 20 || runs[len(runs)-1].State != "ok" {
		t.Fatal("unbounded or incomplete history", len(runs), err)
	}
	st, err := os.Stat(history)
	if err != nil {
		t.Fatal(err)
	}
	if r := f.do(q); find(t, r, "feature:sample").Action != "noop" {
		t.Fatal(r)
	}
	if after, err := os.Stat(history); err != nil || !os.SameFile(st, after) {
		t.Fatal("no-op rewrote history")
	}
}

func TestPinnedFeatureRuntimeDrift(t *testing.T) {
	f := newFixture(t)
	f.file("dk.toml", "schema=1\n[features.sample]\nmode='manage'\nversion='1.0.0'\n")
	f.manifest("sample", "1.0.0", "#!/bin/sh\nnode --version\n", `[{"tool":"node","phase":"run","version":"24"}]`)
	write(t, filepath.Join(f.bin, "node"), "#!/bin/sh\necho v24.7.1\n", 0700)
	f.save()
	f.bind()
	q := Request{Action: "setup", Feature: "sample", Yes: true}
	if r := f.do(q); r.State != "ok" {
		t.Fatal(r)
	}
	var out bytes.Buffer
	run := func() error {
		out.Reset()
		_, err := Dispatch(t.Context(), f.p, "sample", nil, nil, &out, &out)
		return err
	}
	if err := run(); err != nil || out.String() != "v24.7.1\n" {
		t.Fatal(out.String(), err)
	}
	write(t, filepath.Join(f.bin, "node"), "#!/bin/sh\necho v25.0.0\n", 0700)
	if err := run(); err == nil || out.Len() != 0 {
		t.Fatal("ran an incompatible external binary", err, out.String())
	}
	if row := find(t, f.do(q), "feature:sample"); row.Reason != "dependency_version_conflict" {
		t.Fatal(row)
	}
	write(t, filepath.Join(f.bin, "node"), "#!/bin/sh\necho v24.8.0\n", 0700)
	if row := find(t, f.do(q), "feature:sample"); row.Action != "link" {
		t.Fatal("expected runtime selection only", row)
	}
	if err := run(); err != nil || out.String() != "v24.8.0\n" {
		t.Fatal(out.String(), err)
	}
}
