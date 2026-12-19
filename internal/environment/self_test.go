package environment

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// Exercise the shipped entry point in a private home, even on a host whose
// actual PATH already contains another dk. Never execute an existing target.
func TestSelfInstall(t *testing.T) {
	binary := os.Getenv("DK_TEST_DK")
	if !filepath.IsAbs(binary) {
		t.Skip("set DK_TEST_DK to an absolute path to the new build")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, ".local/bin")
	dst := filepath.Join(bin, "dk")
	run := func(ok bool, args ...string) SelfReport {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binary, append([]string{"core", "install-self", "--json"}, args...)...)
		cmd.Env = []string{"HOME=" + home, "PATH=" + bin + ":/usr/bin:/bin"}
		cmd.Dir = home
		out, err := cmd.CombinedOutput()
		if (err == nil) != ok {
			t.Fatalf("install-self %v: %v, %s", args, err, out)
		}
		var r SelfReport
		if ok {
			if err := json.Unmarshal(out, &r); err != nil {
				t.Fatal(err)
			}
			if len(r.PlanID) != 64 || r.Path != dst {
				t.Fatal(r)
			}
		}
		return r
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(dst, data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	hash := func(path string) string { return fmt.Sprintf("%x", sha256.Sum256(read(path))) }
	info := func() os.FileInfo {
		t.Helper()
		st, err := os.Stat(dst)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	preview := run(true)
	if preview.State != "changes" || preview.Action != "install" || preview.Current != "" || preview.Target != hash(binary) {
		t.Fatal(preview)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatal("preview wrote to HOME", entries, err)
	}
	run(false, "--plan-id", preview.PlanID)
	created := run(true, "--yes", "--plan-id", preview.PlanID)
	if created.State != "ok" || created.Action != "install" || hash(dst) != preview.Target {
		t.Fatal(created)
	}
	st := info()
	run(false, "--yes", "--plan-id", preview.PlanID)
	for range 2 {
		r := run(true, "--yes")
		if r.State != "ok" || r.Action != "noop" || r.Current != r.Target || !os.SameFile(st, info()) || st.ModTime() != info().ModTime() {
			t.Fatal(r)
		}
	}
	if previous := os.Getenv("DK_TEST_PREVIOUS"); filepath.IsAbs(previous) {
		old := read(previous)
		write(old)
		example, err := filepath.Abs("../../examples/marketplace")
		if err != nil {
			t.Fatal(err)
		}
		command := func(args ...string) string {
			t.Helper()
			cmd := exec.CommandContext(t.Context(), dst, args...)
			cmd.Env = []string{"HOME=" + home, "PATH=" + bin + ":/usr/bin:/bin"}
			cmd.Dir = home
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatal(args, err, string(out))
			}
			return string(out)
		}
		command("marketplace", "add", "sample", example, "--yes")
		command("plugin", "install", "sample/hello", "--yes")
		want := command("hello", "World")
		if want != "Hello, World!\n" {
			t.Fatal(want)
		}
		list := command("plugin", "list")
		before := run(true)
		if before.Action != "replace" || before.Target == before.Current || before.Current != hash(previous) {
			t.Fatal(before)
		}
		// Recreating a file with the same content invalidates an accepted plan.
		if err := os.Rename(dst, dst+".moved"); err != nil {
			t.Fatal(err)
		}
		write(old)
		run(false, "--yes", "--plan-id", before.PlanID)
		if hash(dst) != before.Current {
			t.Fatal("stale plan changed the installed file")
		}
		if err := os.Remove(dst + ".moved"); err != nil {
			t.Fatal(err)
		}
		before = run(true)
		after := run(true, "--yes", "--plan-id", before.PlanID)
		if after.Action != "replace" || after.State != "ok" || hash(dst) != after.Target || run(true, "--yes").Action != "noop" {
			t.Fatal(after)
		}
		if got := command("hello", "World"); got != want || command("plugin", "list") != list {
			t.Fatal("installed plugin changed during dk replacement", got)
		}
		command("plugin", "info", "sample/hello")
	}
	if entries, err := os.ReadDir(bin); err != nil || len(entries) != 1 || entries[0].Name() != "dk" {
		t.Fatal("unexpected staging files", entries, err)
	}
	if err := os.Chmod(dst, 0777); err != nil {
		t.Fatal(err)
	}
	run(false, "--yes")
	if err := os.Chmod(dst, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(dst, dst+".other"); err != nil {
		t.Fatal(err)
	}
	run(false, "--yes")
	if err := os.Remove(dst + ".other"); err != nil {
		t.Fatal(err)
	}
	other := []byte("#!/bin/sh\ntouch touched\n")
	write(other)
	run(false, "--yes")
	if !slices.Equal(read(dst), other) {
		t.Fatal("overwrote unknown executable")
	}
	if _, err := os.Stat(filepath.Join(home, "touched")); !os.IsNotExist(err) {
		t.Fatal("ran unknown executable", err)
	}
	if err := os.Rename(dst, dst+".other"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dst+".other", dst); err != nil {
		t.Fatal(err)
	}
	run(false, "--yes")
	if dest, err := os.Readlink(dst); err != nil || dest != dst+".other" || !slices.Equal(read(dst), other) {
		t.Fatal("overwrote managed symlink or changed target", err)
	}
}
