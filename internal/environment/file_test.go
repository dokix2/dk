package environment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/config"
)

func TestConcurrentManagedFileEdit(t *testing.T) {
	f := newFixture(t)
	f.file("mise.toml", "[bootstrap.files.'~/example']\ncontent='owned'\nmode='0600'\n")
	// During rendering, simulate another editor creating the user's target.
	write(t, filepath.Join(f.bin, "mise"), `#!/bin/sh
case "$1 $2" in
"--version ") echo "2026.12.9 test";;
"bootstrap plan")
 printf '{"resources":[{"id":{"kind":"file","name":"%s/example"},"action":"create"}]}\n' "$HOME";;
"bootstrap --only")
 [ "$HOME" != "$TMPDIR" ] && [ -n "$TMPDIR" ] || exit 44
 printf mine > "$TMPDIR/example"
 printf owned > "$HOME/example";;
*) exit 11;;
esac`, 0700)
	f.save()
	f.bind()
	r := f.do(Request{Action: "setup", Yes: true})
	if find(t, r, "file:~/example").Reason != "stale_plan" {
		t.Fatal(r)
	}
	if b, err := os.ReadFile(filepath.Join(f.p.Home, "example")); err != nil || string(b) != "mine" {
		t.Fatal("edit was replaced", err)
	}
	for _, path := range []string{pendingPath(f.p), receiptsPath(f.p)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("claimed a concurrent file")
		}
	}
}

func TestReplacedFileDoesNotInheritReceipt(t *testing.T) {
	f := newFixture(t)
	dst := filepath.Join(f.p.Home, "item")
	write(t, dst, "same", 0600)
	before, err := fileFingerprint(f.p.Home, dst)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(dst, dst+".original"); err != nil {
		t.Fatal(err)
	}
	write(t, dst, "same", 0600)
	after, err := fileFingerprint(f.p.Home, dst)
	if err != nil || before == after {
		t.Fatal("receipt matched an unrelated inode", err)
	}
}

func TestRejectedTemplatesAndSharedState(t *testing.T) {
	f := newFixture(t)
	f.file("mise.toml", "[dotfiles.'~/example']\nsource='dotfiles/x'\nmode='copy'\n")
	for _, value := range []string{"{% set x = 1 %}", "{{ value }}", "{# comment #}"} {
		f.file("dotfiles/x", value)
		if _, err := Load(&Snapshot{Root: f.dir, Binding: Binding{Machine: "alpha"}}); err == nil {
			t.Fatal("accepted template", value)
		}
	}
	dir := filepath.Join(f.p.State, "environment")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if unlock, err := Lock(f.p); err == nil {
		unlock()
		t.Fatal("changed a shared directory")
	}
	if st, err := os.Lstat(dir); err != nil || st.Mode().Perm() != 0755 {
		t.Fatal("changed permissions", err)
	}
}

func TestInterruptedRecordRequiresSameTarget(t *testing.T) {
	f := newFixture(t)
	f.file("mise.toml", "[bootstrap.files.'~/example']\ncontent='owned'\nmode='0600'\n")
	write(t, filepath.Join(f.bin, "mise"), `#!/bin/sh
case "$1" in
--version) echo "2026.12.9 test";;
bootstrap) printf '{"resources":[{"id":{"kind":"file","name":"%s/example"},"action":"noop"}]}\n' "$HOME";;
esac`, 0700)
	rev := f.save()
	f.bind()
	dst := filepath.Join(f.p.Home, "example")
	write(t, dst, "owned", 0600)
	fp, err := fileFingerprint(f.p.Home, dst)
	if err != nil {
		t.Fatal(err)
	}
	j := journal{Item: "file:~/example", Revision: rev, Machine: "alpha", State: "running", After: fp}
	for _, tc := range []struct{ field, value string }{{"environment", "other"}, {"toolset", "other"}, {"machine", "beta"}, {"after", strings.Repeat("0", 64)}} {
		other := j
		switch tc.field {
		case "environment":
			other.Environment = tc.value
		case "toolset":
			other.Toolset = tc.value
		case "machine":
			other.Machine = tc.value
		case "after":
			other.After = tc.value
		}
		if err := config.WriteJSON(pendingPath(f.p), map[string]journal{j.Item: other}); err != nil {
			t.Fatal(err)
		}
		r := f.do(Request{Action: "plan"})
		if got := find(t, r, j.Item).Action; got != "noop" {
			t.Fatalf("claimed foreign record for %s: %s", tc.field, got)
		}
	}
}
