package gitexec

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/coretools"
)

func isolateHomebrew(t *testing.T) {
	t.Helper()
	saved := coretools.Native
	t.Cleanup(func() { coretools.Native = saved })
	coretools.Native.Brew = t.TempDir()
	coretools.Native.AlternateBrew = t.TempDir()
}
func TestHelperOnNewMachineWithoutShellActivation(t *testing.T) {
	isolateHomebrew(t)
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	// The runner may already supply gh in /usr/bin.
	path := t.TempDir()
	t.Setenv("PATH", path)
	for _, tc := range []struct{ origin, want string }{
		{"github:example/env", "PATH=" + path + ":" + bin},
		{"git@example.invalid:group/env", "PATH=" + path},
	} {
		env, err := Environment(t.Context(), home, tc.origin)
		if err != nil || !slices.Contains(env, tc.want) || os.Getenv("PATH") != path {
			t.Fatal("incorrect helper search path", err)
		}
	}
}

func TestEnvironmentScope(t *testing.T) {
	isolateHomebrew(t)
	for _, key := range []string{"GH_TOKEN", "OPENAI_API_KEY", "BASH_ENV", "GIT_DIR", "GIT_ASKPASS", "SSH_ASKPASS", "GIT_CONFIG_COUNT", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES"} {
		t.Setenv(key, "test-sentinel")
	}
	t.Setenv("PATH", "relative:/usr/bin:.:/bin:")
	for _, tc := range []struct{ remote, protocol string }{
		{"", ""}, {"/tmp/example", "file"}, {"git@host.invalid:owner/repo", "ssh"},
	} {
		env, err := Environment(t.Context(), t.TempDir(), tc.remote)
		if err != nil || strings.Contains(strings.Join(env, "\n"), "test-sentinel") || !slices.Contains(env, "PATH=/usr/bin:/bin") || !slices.Contains(env, "GIT_ALLOW_PROTOCOL="+tc.protocol) {
			t.Fatal("unexpected Git environment", err)
		}
	}
}
func TestOutputLimit(t *testing.T) {
	out := Output{Limit: 4}
	if _, e := out.Write([]byte("1234")); e != nil {
		t.Fatal(e)
	}
	if _, e := out.Write([]byte("56")); e == nil || string(out.Bytes()) != "1234" {
		t.Fatal("excess output accepted")
	}
}

func TestGitHubHelperIsRequestScoped(t *testing.T) {
	t.Setenv("GH_TOKEN", "sentinel")
	t.Setenv("GH_HOST", "wrong.invalid")
	t.Setenv("GIT_CONFIG_COUNT", "99")
	t.Setenv("GIT_CONFIG_VALUE_0", "sentinel")
	for _, origin := range []string{"github:example/repo", "git@example.invalid:work/repo", "/tmp/local", ""} {
		env, err := Environment(t.Context(), t.TempDir(), origin)
		if err != nil {
			t.Fatal(err)
		}
		all := strings.Join(env, "\n")
		if strings.Contains(all, "sentinel") || strings.Contains(all, "wrong.invalid") {
			t.Fatal("unexpected inherited configuration")
		}
		hasHelper := strings.Contains(all, "GIT_CONFIG_VALUE_0=!gh auth git-credential")
		if hasHelper != (origin == "github:example/repo") {
			t.Fatal("incorrect credential scope", origin)
		}
		if hasHelper && !slices.Contains(env, "GIT_ALLOW_PROTOCOL=https") {
			t.Fatal("unexpected protocol")
		}
	}
	for _, bad := range []string{"github:example/repo/other", "github:bad@host/path", "github:example/repo?token=bad"} {
		if _, err := Environment(t.Context(), t.TempDir(), bad); err == nil {
			t.Fatal("expected invalid repository")
		}
	}
}
