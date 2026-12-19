package native

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBootstrapPolicy(t *testing.T) {
	t.Setenv("CODEX_HOME", "/do-not-carry")
	t.Setenv("CLAUDE_CONFIG_DIR", "/do-not-carry")
	t.Setenv("BASH_ENV", "/do-not-carry")
	t.Setenv("AGY_CLI_DISABLE_AUTO_UPDATE", "false")
	t.Setenv("OPENAI_API_KEY", "do-not-carry")
	home := t.TempDir()
	env := strings.Join(stageEnv(home), "\n")
	if strings.Contains(env, "do-not-carry") || !strings.Contains(env, "HOME="+home+"\n") || !strings.Contains(env, "CODEX_NON_INTERACTIVE=1") {
		t.Fatal("incorrect installer environment")
	}
	data := []byte("installer fixture")
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	got, err := checkedScript(bytes.NewReader(data), hash)
	if err != nil || !bytes.Equal(data, got) {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{nil, []byte("unexpected"), data[:4], make([]byte, 512<<10+1)} {
		if _, err := checkedScript(bytes.NewReader(bad), hash); !errors.Is(err, ErrChecksum) {
			t.Fatal(err)
		}
	}
	if err := (Installer{}).Stage(t.Context(), "https://invalid/", home); err == nil {
		t.Fatal("accepted arbitrary installer")
	}
	for _, name := range []string{"agy", "codex", "claude"} {
		if !Known(name) || len(Digest(name)) != 64 {
			t.Fatal(name)
		}
	}
}

func TestRejectForeignBinary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho 1.2.3\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := (Installer{}).Verify(t.Context(), "agy", path); err == nil {
		t.Fatal("accepted a wrapper as the native executable")
	}
}

func TestUnrecognizedLayoutIsNotAbsence(t *testing.T) {
	for _, tc := range []struct{ name, path, target string }{
		{"claude", ".local/bin/claude", "/bin/sh"},
		{"codex", ".codex/packages/standalone/current", "/usr/local/bin"},
		{"codex", ".local/bin/codex", "/nowhere"},
		{"agy", ".local/bin/agy", "/bin/sh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, tc.path)
			if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(tc.target, p); err != nil {
				t.Fatal(err)
			}
			if _, err := Locate(dir, tc.name); !errors.Is(err, ErrLayout) {
				t.Fatal(err)
			}
		})
	}
}
