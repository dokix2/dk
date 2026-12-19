package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/environment"
)

func TestSetupWithNoBinding(t *testing.T) {
	s := newSandbox(t)
	report := func(args ...string) environment.Report {
		t.Helper()
		out := s.run(append(args, "--json")...)
		var r environment.Report
		if err := json.Unmarshal([]byte(out), &r); err != nil || r.Scope != "core" || r.State != "ok" || len(r.PlanID) != 64 {
			t.Fatal(out, err)
		}
		return r
	}
	r := report("setup")
	var ids []string
	for _, item := range r.Items {
		if item.Action != "noop" {
			t.Fatal(item)
		}
		ids = append(ids, item.ID)
	}
	want := []string{"core:git", "core:mise"}
	if runtime.GOOS == "darwin" {
		want = append([]string{"core:brew"}, want...)
	}
	if !slices.Equal(ids, want) {
		t.Fatal(ids)
	}
	s.absent(filepath.Join(s.home, ".local/state/dk"))
	s.reject("plan changed", "setup", "--github", "--yes", "--plan-id", r.PlanID)
	if got := report("setup", "--core", "--plan-id", r.PlanID, "--yes"); got.PlanID != r.PlanID {
		t.Fatal(got)
	}
	gh := report("setup", "--github")
	if len(gh.Items) != len(ids)+1 || gh.Items[len(ids)].ID != "core:gh" {
		t.Fatal(gh)
	}
	s.absent(filepath.Join(s.home, ".config/dk/environment.json"))
	s.reject("cannot be combined", "setup", "--core", "--from", "github:example/env", "--yes")
	s.reject("only prepare", "setup", "--core", "--all", "--yes")
	s.reject("only prepare", "setup", "--github", "--machine", "laptop", "--yes")
	s.reject("only prepare", "setup", "hello", "--core", "--yes")
}

func TestExplicitCoreDoesNotApplyPersonalProfile(t *testing.T) {
	s := newSandbox(t)
	file := filepath.Join(s.home, "profile.toml")
	s.write(file, "schema=1\n")
	s.run("setup", "--from", file, "--yes")
	binding := filepath.Join(s.home, ".config/dk/environment.json")
	old := s.read(binding)
	s.write(file, "not valid toml")
	s.reject("invalid", "setup", "--yes")
	for _, option := range []string{"--core", "--github"} {
		if got := s.run("setup", option, "--yes"); !strings.Contains(got, "core:mise") || s.read(binding) != old {
			t.Fatal(got)
		}
	}
	s.write(binding, "invalid binding")
	s.reject("cannot read", "setup", "--yes")
	if got := s.run("setup", "--core", "--yes"); !strings.Contains(got, "core:git") || s.read(binding) != "invalid binding" {
		t.Fatal(got)
	}
}

func TestCoreSkipsGitHubAndNeverAuthenticates(t *testing.T) {
	s := newSandbox(t)
	gh := filepath.Join(s.home, "bin/gh")
	log := filepath.Join(s.home, "invoked")
	s.write(gh, "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '"+log+"'\necho 'gh version 2.100.0'\n")
	s.run("setup")
	s.absent(log)
	s.run("setup", "--github")
	if got := s.read(log); got != "--version\n" {
		t.Fatal(got)
	}
}

func TestCoreDoesNotOverwriteBrokenMise(t *testing.T) {
	s := newSandbox(t)
	path := filepath.Join(s.home, "bin/mise")
	for _, tc := range []struct{ command, reason string }{
		{"echo 2025.12.1", "mise_unsupported"},
		{"echo PRIVATE-DETAIL; exit 1", "probe_failed"},
	} {
		s.write(path, "#!/bin/sh\n"+tc.command+"\n")
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := callEnv(t, "setup", "--yes", "--json")
		after, statErr := os.Stat(path)
		if err != ExitCode(2) || !strings.Contains(got, tc.reason) || strings.Contains(got, "PRIVATE-DETAIL") || statErr != nil || !os.SameFile(st, after) {
			t.Fatal(got, err, statErr)
		}
		standalone := filepath.Join(s.home, ".local/bin/mise")
		if runtime.GOOS == "darwin" {
			s.absent(standalone)
		} else if current, err := os.Stat(standalone); err != nil || !os.SameFile(st, current) || s.read(standalone) != "#!/bin/sh\n"+tc.command+"\n" {
			t.Fatalf("standalone mise changed: %v", err)
		}
	}
}
