package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/environment"
)

func TestNativePreviewAndConflict(t *testing.T) {
	s := newSandbox(t)
	for _, name := range []string{"CODEX_HOME", "CODEX_INSTALL_DIR", "NPM_CONFIG_PREFIX", "npm_config_prefix", "PNPM_HOME", "BUN_INSTALL"} {
		t.Setenv(name, "")
	}
	path := filepath.Join(s.home, "native.toml")
	s.write(path, "schema=1\n[native]\nclaude='latest'\ncodex='latest'\nagy='latest'\n")
	// The existing fixture provides two foreign commands.
	out, err := callEnv(t, "setup", "--from", path, "--json")
	var report environment.Report
	if err != ExitCode(2) || json.Unmarshal([]byte(out), &report) != nil || report.State != "partial" {
		t.Fatal(err, out)
	}
	seen := 0
	for _, i := range report.Items {
		if i.Via != "native" {
			continue
		}
		seen++
		if i.Desired != "latest" || (i.ID == "tool:agy" && i.Action != "install") ||
			(i.ID != "tool:agy" && (i.Reason != "different_manager" || i.Conflict == nil)) {
			t.Fatal(i)
		}
	}
	if seen != 3 {
		t.Fatal(report)
	}
	out, err = callEnv(t, "setup", "--from", path)
	if err != ExitCode(2) || !strings.Contains(out, "tool:codex (native)") || !strings.Contains(out, "Check running sessions") {
		t.Fatal(err, out)
	}
	s.absent(filepath.Join(s.home, ".local/bin/agy"))
	s.absent(filepath.Join(s.home, ".config/dk/environment.json"))
	for _, exe := range []string{"claude", "codex"} {
		if err := os.Remove(filepath.Join(s.home, "bin", exe)); err != nil {
			t.Fatal(err)
		}
	}
	s.preview("setup", "--from", path)
	s.absent(filepath.Join(s.home, ".local/bin/claude"))
	s.absent(filepath.Join(s.home, ".local/bin/codex"))
	s.absent(filepath.Join(s.home, ".local/bin/agy"))
}
