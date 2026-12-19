package environment

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/features"
)

func execFixture(t *testing.T) (config.Paths, execution) {
	t.Helper()
	root := t.TempDir()
	p := config.Paths{Home: root, Data: filepath.Join(root, "data"), State: filepath.Join(root, "state")}
	rec := execution{Version: "1.0.0", SHA256: strings.Repeat("a", 64), Paths: []string{filepath.Join(root, "tools", "foo")}}
	return p, rec
}

func execFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestExecRecordOwnedWrites(t *testing.T) {
	p, rec := execFixture(t)
	path := execPath(p, "sample", rec.Version)
	if same, err := checkExec(p, "sample", rec); same || err != nil {
		t.Fatalf("missing record: %t, %v", same, err)
	}
	if _, err := os.Lstat(p.Data); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("planning created state", err)
	}
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0755); err != nil {
		t.Fatal(err)
	}
	if err := writeExec(p, "sample", rec); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode() != 0600 {
		t.Fatal("record must be private", err)
	}
	if err := writeExec(p, "sample", rec); err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(path); err != nil || !os.SameFile(st, after) {
		t.Fatal("no-op replaced file", err)
	}
	before, err := readExec(p, "sample", rec.Version, rec.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	rec.Paths = []string{filepath.Join(p.Home, "somewhere", "else")}
	if same, err := checkExec(p, "sample", rec); err != nil || same {
		t.Fatal("path change not detected", err)
	}
	if err := writeExec(p, "sample", rec); err != nil {
		t.Fatal(err)
	}
	if same, err := checkExec(p, "sample", rec); err != nil || !same {
		t.Fatal("path change not recorded", err)
	}
	if err := before.remove(p, "sample"); !errors.Is(err, features.ErrConflict) {
		t.Fatal("removed replacement with stale identity", err)
	}
	if st, err = os.Stat(parent); err != nil || st.Mode().Perm() != 0755 {
		t.Fatal("changed existing directory permissions", err)
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 1 {
		t.Fatal("staging files not cleaned", entries, err)
	}
}

func TestExecRecordRejectsUnownedOrEdited(t *testing.T) {
	for _, kind := range []string{"user", "edited", "copied", "digest", "permissions", "symlink", "hardlink", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			p, rec := execFixture(t)
			path := execPath(p, "sample", rec.Version)
			body, err := execBytes("sample", rec)
			if err != nil {
				t.Fatal(err)
			}
			dst := path
			switch kind {
			case "user":
				body = []byte("personal settings")
			case "edited":
				body = bytes.Replace(body, []byte("/foo"), []byte("/bar"), 1)
			case "copied":
				body, err = execBytes("other", rec)
			case "digest":
				rec.SHA256 = strings.Repeat("b", 64)
			case "symlink", "hardlink":
				dst = filepath.Join(p.Home, "personal")
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if kind != "fifo" {
				write(t, dst, string(body), 0600)
			}
			switch kind {
			case "symlink":
				err = os.Symlink(dst, path)
			case "hardlink":
				err = os.Link(dst, path)
			case "fifo":
				err = syscall.Mkfifo(path, 0600)
			case "permissions":
				err = os.Chmod(path, 0644)
			}
			if err != nil {
				t.Fatal(err)
			}
			st, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if same, err := checkExec(p, "sample", rec); same || !errors.Is(err, features.ErrConflict) {
				t.Fatalf("accepted untrusted record: %t, %v", same, err)
			}
			if err := writeExec(p, "sample", rec); !errors.Is(err, features.ErrConflict) {
				t.Fatal("overwrote untrusted record", err)
			}
			pruneExec(p, features.Status{ID: "sample", Version: "1.1.0", Previous: rec.Version, PreviousSHA256: rec.SHA256})
			if after, err := os.Lstat(path); err != nil || !os.SameFile(st, after) || after.Mode() != st.Mode() {
				t.Fatal("changed untrusted record", err)
			}
			if kind != "fifo" && !bytes.Equal(execFile(t, dst), body) {
				t.Fatal("changed untrusted contents")
			}
		})
	}
}

func TestExecRejectsSymlinkedParents(t *testing.T) {
	for _, component := range []string{".", "environment", "environment/binpaths", "environment/binpaths/sample"} {
		t.Run(component, func(t *testing.T) {
			p, rec := execFixture(t)
			dir := filepath.Join(p.Data, component)
			outside := t.TempDir()
			if err := os.Chmod(outside, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, dir); err != nil {
				t.Fatal(err)
			}
			if _, err := checkExec(p, "sample", rec); !errors.Is(err, features.ErrConflict) {
				t.Fatal("unsafe plan accepted", err)
			}
			if err := writeExec(p, "sample", rec); !errors.Is(err, features.ErrConflict) {
				t.Fatal("unsafe write accepted", err)
			}
			if st, err := os.Stat(outside); err != nil || st.Mode().Perm() != 0755 {
				t.Fatal("modified target directory permissions", err)
			}
			if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
				t.Fatal("wrote through parent link", entries, err)
			}
		})
	}
}

// Stage only synthetic, local releases. No network, git or user configuration.
func stageExecRelease(t *testing.T, p config.Paths, version string) features.Status {
	t.Helper()
	f := fixture{p: p, t: t, dir: t.TempDir()}
	f.manifest("sample", version, "synthetic binary "+version, "[]")
	r := Registry(p)
	plan, err := r.Plan(filepath.Join(f.dir, "features", "sample", "manifest.json"), "sample", version)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeExec(p, plan.ID, execFor(plan, nil)); err != nil {
		t.Fatal(err)
	}
	s, err := r.Install(t.Context(), plan)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestExecRemoveValidatesBothRecordsBeforeDetaching(t *testing.T) {
	for _, version := range []string{"1.0.0", "1.1.0"} {
		t.Run(version, func(t *testing.T) {
			p, _ := execFixture(t)
			first := stageExecRelease(t, p, "1.0.0")
			cur := stageExecRelease(t, p, "1.1.0")
			if cur.Previous != first.Version || cur.PreviousSHA256 != first.SHA256 {
				t.Fatal("incorrect rollback identity", cur)
			}
			path := execPath(p, cur.ID, version)
			original := execFile(t, path)
			sibling := filepath.Join(filepath.Dir(path), "user.conf")
			write(t, sibling, "unrelated", 0600)
			write(t, path, "user edits", 0600)
			if err := RemoveFeature(p, cur); !errors.Is(err, features.ErrConflict) {
				t.Fatal("removed feature with unowned record", err)
			}
			if active, err := Registry(p).Inspect(cur.ID); err != nil || active != cur {
				t.Fatal("unverified remove changed activation", err)
			}
			if string(execFile(t, path)) != "user edits" {
				t.Fatal("lost edited file")
			}
			if version == first.Version {
				if _, err := Rollback(t.Context(), p, cur.ID); err == nil {
					t.Fatal("rolled back with untrusted tool record")
				}
			} else if _, err := executionEnv(t.Context(), p, cur); err == nil {
				t.Fatal("accepted edited execution record")
			}
			write(t, path, string(original), 0600)
			if err := RemoveFeature(p, cur); err != nil {
				t.Fatal(err)
			}
			for _, v := range []features.Status{first, cur} {
				for _, removed := range []string{v.Path, execPath(p, v.ID, v.Version)} {
					if _, err := os.Lstat(removed); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("owned file not removed", removed, err)
					}
				}
			}
			if string(execFile(t, sibling)) != "unrelated" {
				t.Fatal("deleted unrelated file")
			}
		})
	}
}

func TestExecPruneOnlyDisplacedRecord(t *testing.T) {
	p, _ := execFixture(t)
	first := stageExecRelease(t, p, "1.0.0")
	second := stageExecRelease(t, p, "1.1.0")
	path := execPath(p, first.ID, first.Version)
	original := execFile(t, path)
	pruneExec(p, second)
	if !bytes.Equal(execFile(t, path), original) {
		t.Fatal("pruned a retained release")
	}
	third := stageExecRelease(t, p, "1.2.0")
	write(t, path, "personal", 0600)
	pruneExec(p, second)
	if string(execFile(t, path)) != "personal" {
		t.Fatal("deleted edited record")
	}
	write(t, path, string(original), 0600)
	pruneExec(p, second)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("retired record still present", err)
	}
	for _, v := range []features.Status{second, third} {
		if _, err := executionEnv(t.Context(), p, v); err != nil {
			t.Fatal("deleted retained record", err)
		}
	}
}

func TestExecRejectsAmbiguousPathsBeforeWriting(t *testing.T) {
	p, rec := execFixture(t)
	for _, path := range []string{"relative", "/tools/../other", "/a:/b", "/name\r", "/nul\x00", "/bad\xff"} {
		rec.Paths = []string{path}
		if _, err := checkExec(p, "sample", rec); !errors.Is(err, features.ErrConflict) {
			t.Fatalf("unsafe plan path %q: %v", path, err)
		}
		if err := writeExec(p, "sample", rec); !errors.Is(err, features.ErrConflict) {
			t.Fatalf("unsafe path %q: %v", path, err)
		}
	}
	if _, err := os.Lstat(p.Data); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid paths caused side effects", err)
	}
}
