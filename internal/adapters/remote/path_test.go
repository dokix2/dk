package remote

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRemotePathFollowsTarget(t *testing.T) {
	home := filepath.Join(t.TempDir(), "remote home")
	script(t, filepath.Join(home, ".local/bin/dk"), `printf '%s\n' "$PATH" "$@"`)
	for _, tc := range []struct {
		kernel, platform, prefix string
	}{
		{"Darwin arm64", "darwin-arm64", "/opt/homebrew/bin:$HOME/.local/bin:/usr/local/bin"},
		{"Darwin x86_64", "darwin-amd64", "/usr/local/bin:$HOME/.local/bin"},
		{"Linux x86_64", "linux-amd64", "$HOME/.local/bin:/usr/local/bin"},
		{"Linux aarch64", "linux-arm64", "$HOME/.local/bin:/usr/local/bin"},
		{"", runtime.GOOS + "-" + runtime.GOARCH, ""},
	} {
		t.Run(tc.kernel, func(t *testing.T) {
			program := runDK
			if tc.kernel != "" {
				program = strings.Replace(program, "$(PATH=/usr/bin:/bin uname -sm)", tc.kernel, 1)
				if program == runDK || CommandPath(tc.platform) != tc.prefix+":/usr/bin:/bin:/usr/sbin:/sbin" {
					t.Fatalf("wrong prefix for %s: %s", tc.platform, CommandPath(tc.platform))
				}
			}
			cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", program, "dk-remote", "status", "--local")
			cmd.Env = []string{"PATH=/existing", "HOME=" + home}
			out, err := cmd.CombinedOutput()
			want := strings.ReplaceAll(CommandPath(tc.platform), "$HOME", home) + ":/existing\nstatus\n--local\n"
			if err != nil || string(out) != want {
				t.Fatalf("got %q, expected %q (%v)", out, want, err)
			}
		})
	}
}
