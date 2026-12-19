package environment

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/config"
)

func TestSelectionOutlivesTemporaryRevision(t *testing.T) {
	f := newFixture(t)
	f.file("mise.toml", "[tools]\nnode='22'\n")
	first := f.save()
	f.bind()
	f.file("mise.toml", "[tools]\nnode='24'\n")
	next := f.save()
	f.git("checkout", "--detach", first)
	managed := filepath.Join(f.p.Home, "installs/node/24.7.1/bin/node")
	write(t, managed, "#!/bin/sh\necho v24.7.1\n", 0700)
	// Even the same version from a second owner must stop the plan.
	write(t, filepath.Join(f.bin, "node"), "#!/bin/sh\ntouch \""+filepath.Join(f.p.Home, "external-ran")+"\"\necho v24.7.1\n", 0700)
	write(t, filepath.Join(f.bin, "mise"), `#!/bin/sh
case "$1" in
--version) echo '2026.12.9 test';;
ls)
  if grep -q '24.7.1' mise.toml; then request=24.7.1; else request=24; fi
  printf '{"node":[{"requested_version":"%s","version":"24.7.1","installed":true,"active":true,"install_path":"%s/installs/node/24.7.1"}]}' "$request" "$HOME";;
which) echo "$HOME/installs/node/24.7.1/bin/node";;
*) exit 11;;
esac`, 0700)
	q := Request{Action: "setup", Yes: true, Revision: next, Local: true, Expect: "alpha"}
	r := f.do(q)
	if r.State != "partial" || find(t, r, "tool:node").Conflict == nil {
		t.Fatal(r)
	}
	if _, err := os.Lstat(selectionPath(f.p)); !os.IsNotExist(err) {
		t.Fatal("conflict wrote a selection")
	}
	if err := os.Remove(filepath.Join(f.bin, "node")); err != nil {
		t.Fatal(err)
	}
	r = f.do(q)
	if target, err := os.Readlink(filepath.Join(f.p.Home, ".local/bin/node")); err != nil || target != managed {
		t.Fatal(target, err, r)
	}
	if r.State != "ok" || find(t, r, selectionID).Action != "select" {
		t.Fatal(r)
	}
	if tool := find(t, r, "tool:node"); tool.Via != "mise" || tool.Path != managed {
		t.Fatal(tool)
	}
	if _, err := os.Stat(filepath.Join(f.p.Home, "external-ran")); !os.IsNotExist(err) {
		t.Fatal("declared node probed the host binary", err)
	}
	if r = f.do(q); r.State != "ok" || find(t, r, selectionID).Action != "noop" {
		t.Fatal(r)
	}
	if f.git("rev-parse", "HEAD") != first {
		t.Fatal("checkout changed")
	}
	f.file("untouched", "dirty")
	alternate := filepath.Join(f.p.Home, "alternate")
	write(t, filepath.Join(alternate, "node"), "#!/bin/sh\necho v22.1.0\n", 0700)
	original := os.Getenv("PATH")
	t.Setenv("PATH", alternate+":"+original)
	var buf bytes.Buffer
	if _, err := RunTool(t.Context(), f.p, "node", nil, nil, &buf, &buf); err == nil {
		t.Fatal("shadowed path ignored")
	}
	t.Setenv("PATH", original)
	if code, err := RunTool(t.Context(), f.p, "node", []string{"--version"}, nil, &buf, &buf); err != nil || code != 0 || buf.String() != "v24.7.1\n" {
		t.Fatal(code, err, buf.String())
	}
	write(t, managed, "#!/bin/sh\necho v25.0.0\n", 0700)
	if _, err := RunTool(t.Context(), f.p, "node", nil, nil, &buf, &buf); err == nil {
		t.Fatal("changed runtime accepted")
	}
	s, err := readSelection(f.p)
	if err != nil {
		t.Fatal(err)
	}
	delete(s.Tools, "node")
	if err = config.WriteJSON(selectionPath(f.p), s); err != nil {
		t.Fatal(err)
	}
	if _, err = readSelection(f.p); err == nil {
		t.Fatal("tampered record accepted")
	}
}

func TestDeclaredToolMissingFromMise(t *testing.T) {
	f := newFixture(t)
	f.file("mise.toml", "[tools]\nnode='22.23.1'\n")
	f.save()
	f.bind()
	write(t, filepath.Join(f.bin, "node"), "#!/bin/sh\necho v22.23.1\n", 0700)
	write(t, filepath.Join(f.bin, "mise"), `#!/bin/sh
case "$1" in
--version) echo '2026.12.9 test';;
ls) echo '{"node":[{"requested_version":"22.23.1","installed":false,"active":false}]}';;
*) exit 11;;
esac`, 0700)
	for _, action := range []string{"status", "plan", "setup"} {
		it := find(t, f.do(Request{Action: action}), "tool:node")
		if it.State != "blocked" || it.Action != "hold" || it.Via != "mise" || it.Conflict == nil || it.Reason != "different_manager" {
			t.Fatalf("%s accepted an unmanaged node: %+v", action, it)
		}
	}
	var out bytes.Buffer
	if _, err := RunTool(t.Context(), f.p, "node", nil, nil, &out, &out); err == nil || out.Len() != 0 {
		t.Fatal("ran host binary as fallback", err, out.String())
	}
}

func TestBackendAliasAndLauncherSurviveSelection(t *testing.T) {
	f := newFixture(t)
	f.file("mise.toml", "[tool_alias]\nsampletool='conda:sampletool'\n[tools]\nsampletool='2.54.0'\n")
	f.file("mise.lock", "lockfile_version=5\n[[tools.sampletool]]\nversion='2.54.0'\nbackend='conda:sampletool'\nspecifiers=['2.54.0']\n")
	f.save()
	f.bind()
	prefix := filepath.Join(f.p.Home, "installs/sampletool/2.54.0")
	launcher := filepath.Join(prefix, ".mise-bins/sampletool")
	write(t, filepath.Join(prefix, "bin/sampletool"), "#!/bin/sh\nexit 17\n", 0700)
	write(t, launcher, "#!/bin/sh\necho 'sampletool version 2.54.0'\n", 0700)
	write(t, filepath.Join(f.bin, "mise"), `#!/bin/sh
if [ "$1" = --version ]; then echo '2026.12.9 test'; exit; fi
grep -q 'conda:sampletool' mise.toml || exit 12
case "$1" in
ls) printf '{"sampletool":[{"requested_version":"2.54.0","version":"2.54.0","installed":true,"active":true,"install_path":"%s/installs/sampletool/2.54.0"}]}' "$HOME";;
which) [ "$*" = 'which --tool sampletool@2.54.0 -- sampletool' ] || exit 10
       echo "$HOME/installs/sampletool/2.54.0/.mise-bins/sampletool";;
*) exit 11;;
esac`, 0700)
	q := Request{Action: "setup", Yes: true}
	r := f.do(q)
	if r.State != "ok" || find(t, r, "tool:sampletool").Path != launcher || find(t, r, selectionID).Action != "select" {
		t.Fatal(r)
	}
	if r = f.do(q); r.State != "ok" || find(t, r, selectionID).Action != "noop" {
		t.Fatal(r)
	}
	var out bytes.Buffer
	if code, err := RunTool(t.Context(), f.p, "sampletool", []string{"--version"}, nil, &out, &out); err != nil || code != 0 || out.String() != "sampletool version 2.54.0\n" {
		t.Fatal(code, err, out.String())
	}
	if err := os.Remove(launcher); err != nil {
		t.Fatal(err)
	}
	if _, err := RunTool(t.Context(), f.p, "sampletool", nil, nil, &out, &out); err == nil {
		t.Fatal("fell back to another sampletool")
	}
}

func TestMetadataAndUserFileAliases(t *testing.T) {
	f := newFixture(t)
	other := filepath.Join(f.p.Home, "other")
	if err := os.MkdirAll(other, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(f.p.State, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(f.p.State, "environment")); err != nil {
		t.Fatal(err)
	}
	if release, err := Lock(f.p); err == nil {
		release()
		t.Fatal("followed state symlink")
	}
	if _, err := os.Stat(filepath.Join(other, "apply.lock")); !os.IsNotExist(err) {
		t.Fatal("created lock at unowned path")
	}
	if !pathsOverlap(filepath.Join(f.p.Home, ".LOCAL/SHARE/DK/some.json"), f.p.Data) || !pathsOverlap(filepath.Join(other, "one"), filepath.Join(f.p.State, "environment")) {
		t.Fatal("alias escaped reserved paths")
	}
	dst := filepath.Join(f.p.Home, "file")
	write(t, dst, "value", 0600)
	if err := os.Link(dst, filepath.Join(other, "copy")); err != nil {
		t.Fatal(err)
	}
	if _, err := fileFingerprint(f.p.Home, dst); err == nil {
		t.Fatal("accepted hardlink")
	}
	f.file("mise.toml", "[dotfiles.'~/one']\ncontent='a'\n[dotfiles.'~/ONE/two']\ncontent='b'\n")
	if _, err := Load(&Snapshot{Root: f.dir, Binding: Binding{Machine: "alpha"}}); err == nil || !strings.Contains(err.Error(), "overlapping") {
		t.Fatal("accepted case variant", err)
	}
}
