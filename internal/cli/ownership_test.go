package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/adapters/mise"
	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/platform"
)

func TestGitIsGlobalAndShellInitIsIdempotent(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Apple Git fallback")
	}
	s := newSandbox(t)
	command := filepath.Join(s.home, "bin/git")
	s.write(command, "#!/bin/sh\necho 'git version 2.54.0'\n")
	t.Setenv("PATH", "/usr/bin:/bin:"+filepath.Join(s.home, "bin"))
	if p := platform.Lookup(s.home, "git"); p != command {
		t.Fatalf("dk would invoke %q", p)
	}
	if got := platform.ToolPath(s.home, "git", os.Getenv("PATH")); got != filepath.Join(s.home, "bin")+":/usr/bin:/bin" {
		t.Fatal(got)
	}
	out, err := callEnv(t, "core", "status", "git", "--json")
	var r environment.CoreReport
	if err != ExitCode(2) || json.Unmarshal([]byte(out), &r) != nil || len(r.Items) != 1 || r.Items[0].Reason != "path_shadowed" || r.Items[0].Conflict.Active != "/usr/bin/git" || r.Items[0].Current != "2.54.0" {
		t.Fatal(err, out)
	}
	t.Setenv("SHELL", "/bin/zsh")
	t.Setenv("ZDOTDIR", "")
	if got := s.run("setup", "--core", "--yes"); !strings.Contains(got, "configure") {
		t.Fatal(got)
	}
	if err = os.Remove(command); err != nil {
		t.Fatal(err)
	}
	// An unlinked keg is not permission to install yet another copy.
	s.reject("unexpected_location", "core", "status", "git")
	if err = os.Remove(filepath.Join(s.home, "Cellar/git/1.0.0/bin/git")); err != nil {
		t.Fatal(err)
	}
	out = s.run("core", "status", "git", "--json")
	if !strings.Contains(out, "setup_required") || strings.Contains(out, "2.54.0") {
		t.Fatal(out)
	}
	if got := s.run("setup", "--core"); !strings.Contains(got, "core:git via brew") {
		t.Fatal(got)
	}
	t.Setenv("PATH", filepath.Join(s.home, "bin")+":/usr/bin:/bin")
	if out = s.run("setup", "--core"); !strings.Contains(out, "core:git via brew") {
		t.Fatal(out)
	}
}

func TestShellInitUsesOnlyFixedInputs(t *testing.T) {
	s := newSandbox(t)
	t.Setenv("PATH", "/usr/bin:/bin:/tmp/PRIVATE-CONTENT")
	script := s.run("core", "shellenv")
	if strings.Contains(script, "PRIVATE-CONTENT") || strings.Contains(script, s.home) {
		t.Fatal(script)
	}
	s.reject("usage", "core", "shellenv", "--yes")
	original := script
	for _, shell := range []string{"/bin/sh", "/bin/bash", "/bin/zsh"} {
		script := original
		if _, err := os.Stat(shell); err != nil {
			continue
		}
		args := []string{"-c"}
		if shell == "/bin/zsh" {
			args = []string{"-f", "-c"}
		}
		home := filepath.Join(s.home, "home with spaces")
		// Exercise the generated shell code in a throwaway prefix in place of
		// the fixed native one. No real shell startup file runs.
		prefix := home + "/mock/bin"
		name := "example"
		if runtime.GOOS == "darwin" {
			name = "git"
			native := "/opt/homebrew/bin"
			if runtime.GOARCH == "amd64" {
				native = "/usr/local/bin"
			}
			if !strings.Contains(script, native) {
				t.Fatal(script)
			}
			script = strings.ReplaceAll(script, native, prefix)
		} else {
			prefix = home + "/.local/bin"
		}
		path := filepath.Join(prefix, name)
		s.write(path, "#!/bin/sh\necho correct\n")
		if err := os.Chmod(path, 0700); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(shell, append(args, script+"\nfirst=$PATH\n"+script+"\n[ \"$first\" = \"$PATH\" ] && command -v "+name+" && "+name)...)
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
		if data, err := cmd.CombinedOutput(); err != nil || string(data) != path+"\ncorrect\n" {
			t.Fatal(shell, string(data), err)
		}
	}
}

func TestConflictsAreLocalAndShareable(t *testing.T) {
	s := newSandbox(t)
	if runtime.GOOS != "darwin" {
		t.Skip("Homebrew fixture")
	}
	extra := filepath.Join(s.home, "PRIVATE-PROJECT", "git")
	marker := filepath.Join(s.home, "unexpected")
	s.write(extra, "#!/bin/sh\ntouch '"+marker+"'\n")
	if err := os.Chmod(extra, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(extra)+":"+os.Getenv("PATH"))
	t.Setenv("GH_TOKEN", "PRIVATE-TOKEN")
	for _, args := range [][]string{{"setup", "--core", "--yes"}, {"core", "status", "git"}, {"core", "update", "git", "--yes"}} {
		out, err := callEnv(t, append(args, "--json")...)
		if err != ExitCode(2) || !json.Valid([]byte(out)) {
			t.Fatal(args, out, err)
		}
		var report struct {
			Items []struct{ Conflict *environment.Conflict }
		}
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			t.Fatal(err)
		}
		var advice *environment.Conflict
		for _, i := range report.Items {
			if i.Conflict != nil {
				advice = i.Conflict
			}
		}
		if advice == nil || advice.Owner != "homebrew" || len(advice.Found) != 2 || !strings.Contains(advice.Prompt, "read-only") || strings.Contains(advice.Prompt, "PRIVATE-") || strings.Contains(advice.Prompt, s.home) || strings.Contains(out, "PRIVATE-TOKEN") {
			t.Fatalf("%+v", advice)
		}
		s.absent(marker)
	}
	s.absent(filepath.Join(s.home, ".local/share/dk/core"))
	s.reject("Homebrew", "provision", "--platform", "darwin-arm64", "--machine", "other", "--mise-bin", "unused", "--yes")
}

// A fake Homebrew updates one public link. No test ever calls the workstation
// package manager, installs a real formula, or writes to the user's dotfiles.
func TestHomebrewLifecycleAndExternalChanges(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS")
	}
	s := newSandbox(t)
	public := filepath.Join(s.home, "bin/git")
	keg := filepath.Join(s.home, "Cellar/git/1.0.0/bin/git")
	if err := os.Remove(public); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(keg); err != nil {
		t.Fatal(err)
	}
	s.write(filepath.Join(s.home, "bin/brew"), `#!/bin/sh
set -eu
[ "$HOMEBREW_NO_AUTO_UPDATE" = 1 ] || exit 10
case "$*" in
 --version) echo 'Homebrew 7.0.21'; exit ;;
 "info --json=v2 --formula git") echo '{"formulae":[{"tap":"homebrew/core","name":"git","versions":{"stable":"2.55.0"}}]}';exit;;
 "install --formula git") version=2.54.0;;
 "upgrade --formula git") version=2.55.0;;
 *) exit 47;;
esac
echo "$*" >> "$HOME/changes"
path="$HOME/Cellar/git/fixture/bin/git"
mkdir -p "${path%/*}"
printf '#!/bin/sh\necho "git version %s"\n' "$version" > "$path"
chmod 700 "$path"
[ -L "$HOME/bin/git" ] || ln -s "$path" "$HOME/bin/git"
`)
	changes := filepath.Join(s.home, "changes")
	plan := s.preview("setup", "--core")
	s.absent(changes)
	s.run("setup", "--core", "--yes", "--plan-id", plan)
	s.run("setup", "--core", "--yes")
	if s.read(changes) != "install --formula git\n" {
		t.Fatal("non-idempotent setup")
	}
	if got := s.run("core", "status", "git"); !strings.Contains(got, "2.54.0") || !strings.Contains(got, public) {
		t.Fatal(got)
	}
	s.run("core", "update", "git", "--version", "2.54.0", "--yes")
	if s.read(changes) != "install --formula git\n" {
		t.Fatal("replaced matching version")
	}
	s.reject("version unavailable", "core", "update", "git", "--version", "2.54.1", "--yes")
	before := s.preview("core", "update", "git")
	// A different package manager command ran after the preview.
	s.write(public, "#!/bin/sh\necho 'git version 2.54.1'\n")
	s.reject("changed", "core", "update", "git", "--plan-id", before, "--yes")
	if !strings.Contains(s.run("core", "status", "git"), "2.54.1") {
		t.Fatal("stale version")
	}
	s.run("core", "update", "git", "--yes")
	s.run("core", "update", "git", "--yes")
	if s.read(changes) != "install --formula git\nupgrade --formula git\n" {
		t.Fatal(s.read(changes))
	}
	s.write(public, "#!/bin/sh\necho 'git version 2.60.0'\n")
	if got := s.run("core", "update", "git", "--yes"); !strings.Contains(got, "newer than candidate") {
		t.Fatal(got)
	}
	s.reject("downgrade requires review", "core", "update", "git", "--version", "2.55.0", "--yes")
	if s.read(changes) != "install --formula git\nupgrade --formula git\n" {
		t.Fatal(s.read(changes))
	}
	for _, file := range []string{".local/share/dk/core", ".gitconfig", ".zshrc", ".zprofile", ".config/gh/hosts.yml"} {
		s.absent(filepath.Join(s.home, file))
	}
}

// Reproduce a Mac opening a non-login SSH command with Apple's PATH,
// stale Homebrew metadata and a transient failure on mise's first launch.
func TestSetupColdHomebrewMise(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Homebrew fixture")
	}
	s := newSandbox(t)
	t.Setenv("SHELL", "/bin/zsh")
	t.Setenv("ZDOTDIR", "")
	t.Setenv("PATH", "/usr/bin:/bin")
	for _, path := range []string{"bin/mise", "Cellar/mise/1.0.0/bin/mise"} {
		if err := os.Remove(filepath.Join(s.home, path)); err != nil {
			t.Fatal(err)
		}
	}
	s.write(filepath.Join(s.home, "bin/brew"), strings.ReplaceAll(`#!/bin/sh
set -eu
[ "$HOMEBREW_NO_AUTO_UPDATE" = 1 ] || exit 10
case "$*" in
 --version) echo 'Homebrew 7.0.13' ;;
 "info --json=v2 --formula mise")
   version=2026.11.7
   if [ -n "${HOMEBREW_CACHE:-}" ]; then
     version=BASELINE
     printf '%s\n' "$HOMEBREW_CACHE" > "$HOME/cache-used"
   fi
   printf '{"formulae":[{"tap":"homebrew/core","name":"mise","versions":{"stable":"%s"}}]}\n' "$version"
   echo "$version" >> "$HOME/actions"
   ;;
 "install --formula mise")
   [ -d "$HOMEBREW_CACHE" ] && [ "$HOMEBREW_CACHE" = "$(cat "$HOME/cache-used")" ] || exit 11
   echo install >> "$HOME/actions"
   mkdir -p "$HOME/Cellar/mise/BASELINE/bin"
   exe="$HOME/Cellar/mise/BASELINE/bin/mise"
   cat > "$exe" <<'M'
#!/bin/sh
# One attempt fails. The caller must retry the probe, never the installer.
if [ ! -e "$0.seen" ]; then
  touch "$0.seen"
  exit 1
fi
echo BASELINE
M
   chmod 700 "$exe"
   ln -s "$exe" "$HOME/bin/mise"
   ;;
 *) exit 12 ;;
esac
`, "BASELINE", mise.Version))
	log := filepath.Join(s.home, "actions")
	plan := s.preview("setup", "--core")
	s.absent(log)
	s.run("setup", "--core", "--yes", "--plan-id", plan)
	cache := strings.TrimSpace(s.read(filepath.Join(s.home, "cache-used")))
	if !filepath.IsAbs(cache) {
		t.Fatal("missing disposable cache")
	}
	s.absent(cache)
	t.Setenv("PATH", filepath.Join(s.home, "bin")+":"+filepath.Join(s.home, ".local/bin")+":/usr/bin:/bin")
	s.run("setup", "--core", "--yes")
	if got := s.run("setup", "--core"); !strings.Contains(got, "No changes needed.") || strings.Contains(got, "--yes") {
		t.Fatal("prompted to reapply a completed plan", got)
	}
	if got := s.read(log); got != "2026.11.7\n"+mise.Version+"\ninstall\n" {
		t.Fatal(got)
	}
	for _, name := range []string{".zshenv", ".zprofile"} {
		if strings.Count(s.read(filepath.Join(s.home, name)), "# >>> dk global PATH >>>") != 1 {
			t.Fatal("PATH was not configured exactly once", name)
		}
	}
}
