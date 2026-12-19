package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/adapters/inventory"
	"github.com/dokix2/dk/internal/environment"
)

func TestSurveyCLIRejectsUnsafeRequestBeforeConnecting(t *testing.T) {
	home := localHome(t)
	sentinel := filepath.Join(home, "invoked")
	if err := os.WriteFile(filepath.Join(home, "bin", "ssh"), []byte("#!/bin/sh\necho called > '"+sentinel+"'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"inspect", "--ssh", "second"},
		{"inspect", "bootstrap", "--ssh", "second", "--ssh", "SeCoNd"},
		{"inspect", "bootstrap", "--ssh", "second", "--ssh", "-R"},
		{"inspect", "bootstrap", "--ssh="},
		{"inspect", "bootstrap", "--ssh", "local"},
		{"inspect", "bootstrap", "--all"},
		{"inspect", "bootstrap", "--ssh", "second", "--yes"},
		{"inspect", "node", "--check-github", "--ssh", "second"},
		{"inspect", "arbitrary", "--ssh", "second"},
		{"inspect", "bootstrap", "--ssh", "second", "extra"},
	} {
		if _, err := callEnv(t, args...); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	for _, cmd := range []string{"bootstrap", "node"} {
		if _, err := callEnv(t, "inspect", cmd, "--help"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(sentinel); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("attempted SSH for invalid request")
	}
}

func TestSurveyKeepsActiveShimsAndDifferentInstallations(t *testing.T) {
	node := inventory.Tool{Name: "node", State: "selected", Binaries: []inventory.Binary{
		{Source: "mise", Version: "22.24.0", Selected: true},
		{Source: "shim"},
	}}
	if got := surveyCell(node); got != "mise 22.24.0" {
		t.Fatal(got)
	}
	node.Binaries = append(node.Binaries, inventory.Binary{Source: "homebrew", Version: "25.9.0"})
	if got := surveyCell(node); got != "mise 22.24.0 (also homebrew 25.9.0)" {
		t.Fatal(got)
	}
	node.Binaries[0].Selected, node.Binaries[1].Selected = false, true
	if got := surveyCell(node); !strings.HasPrefix(got, "shim (also mise 22.24.0") {
		t.Fatal(got)
	}
}

func TestSurveySummaryDistinguishesManagerFromRuntime(t *testing.T) {
	var text bytes.Buffer
	writeSurvey(&text, environment.Survey{Subject: "node", Results: []environment.Observation{
		{Machine: "local", Via: "local", Snapshot: inventory.Snapshot{Platform: "darwin-arm64", Tools: []inventory.Tool{
			{Name: "node", State: "selected", Binaries: []inventory.Binary{
				{Selected: true, Version: "22.23.1", Source: "nvm"}, {Source: "nvm", Version: "22.23.1"}, {Source: "homebrew", Version: "25.9.0"},
			}},
			{Name: "codex", State: "off_path", Binaries: []inventory.Binary{{Source: "bun", Launcher: "node"}}},
			{Name: "pnpm", State: "custom"},
			{Name: "yarn", State: "absent"},
		}}},
		{Machine: "second", Via: "ssh", Reason: "timeout"},
	}})
	if strings.Count(text.String(), "22.23.1") != 1 {
		t.Errorf("symlink counted twice: %q", text.String())
	}
	for _, term := range []string{"node", "local", "darwin-arm64", "second", "timeout", "off PATH", "25.9.0", "bun → node", "not found", "custom", "—"} {
		if !strings.Contains(text.String(), term) {
			t.Errorf("missing %q: %s", term, text.String())
		}
	}
}
