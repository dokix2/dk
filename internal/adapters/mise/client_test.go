package mise

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestNarrowLock(t *testing.T) {
	const lock = `lockfile_version = 2
[[tools.node]]
version = "24.7.1"
backend = "core:node"
specifiers = ["24"]
[tools.node."platforms.macos-arm64"]
checksum = "sha256:abc"
url = "https://example.invalid/file"
`
	lockData, err := NarrowLock([]byte(lock), "node", "24", "")
	v, b := lockData.Version, lockData.Data
	if err != nil || v != "24.7.1" {
		t.Fatalf("pin %s %v", v, err)
	}
	var actual map[string]any
	if err := toml.Unmarshal(b, &actual); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "sha256:abc") || !strings.Contains(string(b), "https://example.invalid/file") {
		t.Fatal("lost checksum data")
	}
	if _, err = NarrowLock(b, "node", v, ""); err != nil {
		t.Fatal("exact version did not resolve", err)
	}
	for _, s := range []string{"", "bad", "lockfile_version=8", strings.Replace(lock, "node", "go", 1), strings.Replace(lock, "24.7.1", "bad", 1), lock + "\n[[tools.node]]\nversion='24.7.2'\nspecifiers=['24']", lock + "\n[[tools.node]]\nversion='25.0.0'\nspecifiers=['24.7.1']"} {
		if _, err := NarrowLock([]byte(s), "node", "24", ""); err == nil {
			t.Errorf("accepted lock %q", s)
		}
	}
}
func TestCondaLockKeepsPinnedDependencies(t *testing.T) {
	const lock = `lockfile_version = 5
[conda-packages.macos-arm64.libfoo]
url = "https://example.invalid/libfoo.conda"
checksum = "sha256:123"
[[tools.git]]
version = "2.54.0"
backend = "conda:git"
specifiers = ["2.54"]
[tools.git."platforms.macos-arm64"]
conda_deps = ["libfoo"]
`
	lockData, err := NarrowLock([]byte(lock), "git", "2.54", "conda:git")
	v, b := lockData.Version, lockData.Data
	if err != nil || v != "2.54.0" || !strings.Contains(string(b), "sha256:123") || !strings.Contains(string(b), "conda_deps") {
		t.Fatal(v, string(b), err)
	}
	if _, err = NarrowLock(b, "git", v, "conda:git"); err != nil {
		t.Fatal(err)
	}
	if _, err = NarrowLock(b, "git", v, "another:git"); err == nil {
		t.Fatal("accepted a conflicting backend")
	}
}

func TestWhichRejectsFallbacks(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "installs", "git", "2.54.0")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	c := Client{Bin: filepath.Join(home, "mise"), Dir: home, Home: home}
	external := filepath.Join(home, "git")
	if err := os.WriteFile(external, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "git")
	if err := os.Symlink(external, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{external, link, "relative/git", link + "\n" + external} {
		if err := os.WriteFile(c.Bin, []byte("#!/bin/sh\ncat <<'END'\n"+path+"\nEND\n"), 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Which(t.Context(), "git", "git", Tool{Path: root, Version: "2.54.0"}); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
}

func TestCheckAndIsolation(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "project")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MISE_CONFIG_FILE", "must not inherit")
	t.Setenv("FAKE_SECRET", "do not expose")
	c := Client{Bin: filepath.Join(home, "mise"), Dir: dir, Home: home}
	for _, pair := range []struct {
		version string
		ok      bool
	}{{"2026.12.8", false}, {"2026.12.9", true}, {"2027.1.1", true}, {"2.0.0", false}, {"unexpected", false}} {
		if err := os.WriteFile(c.Bin, []byte("#!/bin/sh\n"+`
test "$MISE_OFFLINE" = true && test "$MISE_NO_HOOKS" = 1 && test "$RUSTUP_AUTO_INSTALL" = 0 &&
test "$MISE_AUTO_INSTALL" = false && test -z "$MISE_CONFIG_FILE" && test -z "$FAKE_SECRET" || exit 19
echo `+pair.version+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		v, err := c.Check(t.Context())
		if (err == nil) != pair.ok || pair.ok && v != pair.version {
			t.Fatalf("check %s %s %v", pair.version, v, err)
		}
	}
	if err := c.Apply(t.Context(), "task"); err == nil {
		t.Fatal("task allowed")
	}
	if _, err := c.Tools(t.Context()); err == nil {
		t.Fatal("invalid JSON")
	}
	if _, err := c.Plan(t.Context()); err == nil {
		t.Fatal("invalid JSON")
	}
	if _, err := c.Dots(t.Context()); err == nil {
		t.Fatal("invalid JSON")
	}
}
func TestInstallerNoClobber(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(root, "bin", "mise")
	const release = "verified test bytes"
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(release)))
	if err := installVerified(t.Context(), dest, strings.NewReader(release), "bad"); err == nil {
		t.Fatal("incorrect hash allowed")
	}
	entries, err := os.ReadDir(filepath.Dir(dest))
	if err != nil || len(entries) != 0 {
		t.Fatal("leaked partial binary")
	}
	if err := installVerified(t.Context(), dest, strings.NewReader(release), hash); err != nil {
		t.Fatal(err)
	}
	if err := installVerified(t.Context(), dest, strings.NewReader(release), hash); !errors.Is(err, os.ErrExist) {
		t.Fatal("overwrote existing binary", err)
	}
	st, err := os.Stat(dest)
	if err != nil || st.Mode().Perm() != 0755 {
		t.Fatal("not executable")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Install(ctx, root, dest); !errors.Is(err, context.Canceled) {
		t.Fatal("cancel ignored")
	}
	if _, err := Install(t.Context(), root, dest); err == nil {
		t.Fatal("invalid raw binary accepted")
	}
	fifo := filepath.Join(root, "fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(t.Context(), root, fifo); err == nil {
		t.Fatal("FIFO source")
	}
	alt := t.TempDir()
	if err := os.Symlink(root, filepath.Join(alt, ".local")); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(t.Context(), alt, dest); err == nil || !strings.Contains(err.Error(), "directories") {
		t.Fatal("unsafe installer destination", err)
	}
}

func TestVerifyInstalledNeverRepairsOrOverwrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mise")
	body := []byte("#!/bin/sh\nexit 0\n")
	hash := fmt.Sprintf("%x", sha256.Sum256(body))
	if err := verifyInstalled(path, hash); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("missing file was recreated")
	}
	if err := os.WriteFile(path, body, 0700); err != nil {
		t.Fatal(err)
	}
	if err := verifyInstalled(path, hash); err != nil {
		t.Fatal(err)
	}
	if err := verifyInstalled(path, strings.Repeat("0", 64)); err == nil {
		t.Fatal("mismatched release accepted")
	}
	other := filepath.Join(dir, "link")
	if err := os.Symlink(path, other); err != nil {
		t.Fatal(err)
	}
	if err := verifyInstalled(other, hash); err == nil {
		t.Fatal("followed a link")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != string(body) {
		t.Fatal(err)
	}
}
func TestUninstallOnlyExactVersion(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cli := Client{Home: root, Dir: root, Bin: filepath.Join(root, "mise")}
	if err := os.WriteFile(cli.Bin, []byte(`#!/bin/sh
[ "$MISE_OFFLINE" = true ] || exit 7
echo "$*" >> "$HOME/requests"
`), 0700); err != nil {
		t.Fatal(err)
	}
	for _, arg := range [][2]string{{"node", "22"}, {"node", "22.1"}, {"node", "latest"}, {"node", "22.1.0 "}, {"--all", "1.0.0"}, {"bun@1", "1.0.0"}, {"github:owner/tool", "2.0.0"}, {"git", "2.0.0"}, {"dk", "1.0.0"}} {
		if err := cli.UninstallVersion(t.Context(), arg[0], arg[1]); err == nil {
			t.Fatal(arg)
		}
	}
	if err := cli.UninstallVersion(t.Context(), "node", "22.24.0"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "requests")); err != nil || string(got) != "uninstall --yes node@22.24.0\n" {
		t.Fatal(string(got), err)
	}
}
