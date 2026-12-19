package bootstrap

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/coretools"
)

func TestNoInstallerPromptOnProtocolStreams(t *testing.T) {
	headless := Installer{}
	if err := headless.CheckInstall("homebrew-install"); err != ErrTerminalRequired {
		t.Fatal(err)
	}
	if err := headless.CheckInstall("brew"); err != nil {
		t.Fatal(err)
	}
	interactive := Installer{In: strings.NewReader("")}
	if err := interactive.CheckInstall("homebrew-install"); err != nil {
		t.Fatal(err)
	}
}

func TestSystemMethods(t *testing.T) {
	for _, tc := range []struct{ system, tool, binary, want string }{
		{"darwin", "brew", "", "homebrew-install"},
		{"darwin", "git", "", "brew"},
		{"darwin", "gh", "", "brew"},
		{"darwin", "mise", "", "brew"},
		{"linux", "brew", "/usr/bin/apt-get", ""},
		{"linux", "git", "/usr/bin/apt-get", "apt-get"},
		{"linux", "gh", "/usr/bin/dnf", "dnf"},
		{"linux", "git", "/home/test/bin/apt-get", ""},
		{"linux", "mise", "", "dk"},
		{"linux", "--config=custom", "/usr/bin/dnf", ""},
		{"darwin", "node", "", ""},
	} {
		got := method(tc.system, tc.tool, func(path string) bool { return path == tc.binary })
		if got != tc.want {
			t.Errorf("%v: got %q", tc, got)
		}
	}
}

func TestLinuxPackageManagerCommands(t *testing.T) {
	exe, args, err := linuxCommand("apt-get", "git", false)
	if err != nil || exe != "/usr/bin/sudo" || !slices.Equal(args, []string{"--", "/usr/bin/apt-get", "--no-upgrade", "--no-remove", "-y", "install", "git"}) {
		t.Fatal(exe, args, err)
	}
	exe, args, err = linuxCommand("dnf", "gh", true)
	if err != nil || exe != "/usr/bin/dnf" || !slices.Equal(args, []string{"-y", "install", "gh"}) {
		t.Fatal(exe, args, err)
	}
	for _, bad := range [][2]string{{"custom", "git"}, {"apt-get", "--unsafe"}, {"dnf", "git gh"}} {
		if _, _, err := linuxCommand(bad[0], bad[1], false); err == nil {
			t.Fatal("unapproved command", bad)
		}
	}
}

func TestHomebrewScriptVerification(t *testing.T) {
	src := "echo verified\n"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(src)))
	good, err := verifiedScript(strings.NewReader(src), digest)
	if err != nil || string(good) != src {
		t.Fatal(good, err)
	}
	for _, bad := range []string{src + "more", src[:2], "", strings.Repeat("x", 512<<10+1)} {
		if _, err := verifiedScript(strings.NewReader(bad), digest); err == nil {
			t.Fatal("unexpected script accepted")
		}
	}
	if _, err := verifiedScript(strings.NewReader(src), brewSHA256); err == nil {
		t.Fatal("untrusted script accepted")
	}
}

func TestInstallerEnvironmentAndAllowlist(t *testing.T) {
	i := Installer{Home: t.TempDir()}
	for _, key := range []string{"BASH_ENV", "ENV", "GITHUB_TOKEN", "GH_TOKEN", "HOMEBREW_BREW_GIT_REMOTE", "HOMEBREW_CORE_GIT_REMOTE", "GIT_CONFIG_VALUE_0", "PATH"} {
		t.Setenv(key, "redaction-sentinel")
	}
	if strings.Contains(strings.Join(i.commandEnv(), "\n"), "redaction-sentinel") {
		t.Fatal("installer inherited unsafe override")
	}
	if i.Install(t.Context(), "git", "dk") == nil || i.Install(t.Context(), "hello", "") == nil {
		t.Fatal("unreviewed installation method")
	}
}

func TestBrewInstallsOnlyRequestedPackage(t *testing.T) {
	if methodName := (Installer{}).Method("gh"); methodName != "brew" {
		t.Skip("Homebrew adapter")
	}
	// On macOS /var is a symlink. Compare the test prefix with the same
	// canonical path the installer uses to verify ownership.
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	saved := coretools.Native
	t.Cleanup(func() { coretools.Native = saved })
	coretools.Native.Brew = home
	if err := os.MkdirAll(filepath.Join(home, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "bin", "brew")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n[ \"$HOMEBREW_NO_AUTO_UPDATE\" = 1 ] && [ \"$HOMEBREW_NO_INSTALLED_DEPENDENTS_CHECK\" = 1 ] || exit 2\necho \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(path))
	var log bytes.Buffer
	i := Installer{Home: home, Log: &log}
	if err := i.Install(t.Context(), "gh", "brew"); err != nil || log.String() != "Installing gh via brew...\ninstall --formula gh\n" {
		t.Fatal(err, log.String())
	}
}
