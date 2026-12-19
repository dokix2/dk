package environment

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/coretools"
)

func TestProfileEditsOpenNewZshWithoutDK(t *testing.T) {
	if _, err := os.Stat("/bin/zsh"); err != nil {
		t.Skip("zsh is not installed")
	}
	f := newFixture(t)
	t.Setenv("ZDOTDIR", "")
	t.Setenv("SHELL", "/bin/zsh")
	saved := coretools.Native
	t.Cleanup(func() { coretools.Native = saved })
	coretools.Native.Brew = filepath.Join(f.p.Home, "example brew")
	expected := filepath.Join(coretools.Native.Brew, "bin/git")
	write(t, expected, "#!/bin/sh\necho good\n", 0700)
	original := "# untouched\nexport PREVIOUS_DK_TEST=1"
	target := filepath.Join(f.p.Home, ".zshenv")
	write(t, target, original, 0644)
	before, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	edits := profileEdits(f.p)
	if len(edits) != 2 {
		t.Fatal(edits)
	}
	if got, _ := os.ReadFile(target); string(got) != original {
		t.Fatal("preview modified shell")
	}
	for _, e := range edits {
		if e.item.State != "pending" || e.item.Action != "configure" {
			t.Fatal(e.item)
		}
		if it := e.apply(t.Context(), f.p.Home); it.State != "ready" {
			t.Fatal(it)
		}
		if it := e.apply(t.Context(), f.p.Home); it.Reason != "stale_plan" {
			t.Fatal(it)
		}
	}
	after, err := os.Stat(target)
	if err != nil || !os.SameFile(before, after) || after.Mode().Perm() != before.Mode().Perm() {
		t.Fatal("replaced user file", err)
	}
	body, err := os.ReadFile(target)
	if err != nil || !strings.HasPrefix(string(body), original+"\n") || strings.Count(string(body), pathStart) != 1 || strings.Contains(string(body), "eval") || strings.Contains(string(body), "$(dk") {
		t.Fatal("bad profile", err)
	}
	if edits := profileEdits(f.p); len(edits) != 0 {
		t.Fatal("duplicated startup edits")
	}
	for _, mode := range []string{"-c", "-lc", "-ic", "-lic"} {
		cmd := exec.Command("/bin/zsh", mode, `[[ $PREVIOUS_DK_TEST == 1 ]] || exit 4; command -v git; git; print -r -- $PATH`)
		cmd.Dir = f.p.Home
		cmd.Env = []string{"HOME=" + f.p.Home, "ZDOTDIR=" + f.p.Home, "PATH=/usr/bin:/bin", "TERM=dumb"}
		b, err := cmd.Output()
		if err != nil || !strings.HasPrefix(string(b), expected+"\ngood\n") || strings.Count(string(b), filepath.Dir(expected)) != 2 {
			t.Fatal(mode, string(b), err)
		}
	}
}

func TestShellProfileReuseAndSafety(t *testing.T) {
	for _, variant := range []string{"existing", "partial", "modified", "symlink", "hardlink", "writable", "zdir", "unknown", "bash", "raced"} {
		t.Run(variant, func(t *testing.T) {
			p := config.Paths{Home: t.TempDir()}
			t.Setenv("ZDOTDIR", "")
			t.Setenv("SHELL", "/bin/zsh")
			profile := filepath.Join(p.Home, ".zprofile")
			env := filepath.Join(p.Home, ".zshenv")
			switch variant {
			case "existing":
				write(t, profile, "eval \"$("+coretools.Native.Brew+"/bin/brew shellenv)\"\n", 0644)
				edits := profileEdits(p)
				if len(edits) != 1 || edits[0].item.Path != env {
					t.Fatal(edits)
				}
				return
			case "partial":
				write(t, env, pathStart, 0600)
			case "modified":
				write(t, env, pathStart+"\nuser custom\n"+pathEnd+"\n", 0600)
			case "symlink":
				if err := os.Symlink(filepath.Join(p.Home, "somewhere"), env); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				write(t, profile, "", 0600)
				if err := os.Link(profile, env); err != nil {
					t.Fatal(err)
				}
			case "writable":
				write(t, env, "", 0600)
				if err := os.Chmod(env, 0666); err != nil {
					t.Fatal(err)
				}
			case "zdir":
				t.Setenv("ZDOTDIR", t.TempDir())
			case "unknown":
				t.Setenv("SHELL", "/bin/unrecognized")
			case "bash":
				t.Setenv("SHELL", "/bin/bash")
				write(t, filepath.Join(p.Home, ".profile"), "# user", 0600)
				edits := profileEdits(p)
				if len(edits) != 2 || !strings.HasSuffix(edits[1].item.Path, "/.profile") {
					t.Fatal(edits)
				}
				return
			case "raced":
				edits := profileEdits(p)
				write(t, env, "changed externally", 0600)
				if it := edits[0].apply(t.Context(), p.Home); it.State != "blocked" {
					t.Fatal(it)
				}
				if data, _ := os.ReadFile(env); string(data) != "changed externally" {
					t.Fatal("clobbered file")
				}
				return
			}
			if edits := profileEdits(p); len(edits) != 1 || edits[0].item.State != "blocked" {
				t.Fatalf("accepted %s", variant)
			}
		})
	}
}

func TestZshActiveVenvUpgrade(t *testing.T) {
	if _, err := os.Stat("/bin/zsh"); err != nil {
		t.Skip("zsh is not installed")
	}
	p := config.Paths{Home: t.TempDir()}
	t.Setenv("SHELL", "/bin/zsh")
	t.Setenv("ZDOTDIR", "")
	old := pathBlock("zsh")
	before := old + "# user settings without a trailing newline"
	for _, name := range []string{".zshenv", ".zprofile"} {
		write(t, filepath.Join(p.Home, name), before, 0600)
	}
	edits := profileEdits(p)
	if len(edits) != 2 {
		t.Fatal(edits)
	}
	for _, e := range edits {
		if string(e.add) != "\n"+zshVenvBlock {
			t.Fatalf("unexpected append %q", e.add)
		}
		if it := e.apply(t.Context(), p.Home); it.State != "ready" {
			t.Fatal(it)
		}
		data, err := os.ReadFile(e.item.Path)
		if err != nil || string(data) != before+"\n"+zshVenvBlock {
			t.Fatal("changed existing profile", err)
		}
	}
	if edits := profileEdits(p); len(edits) != 0 {
		t.Fatal("second upgrade", edits)
	}
	for _, body := range []string{
		venvStart, old + venvEnd, zshVenvBlock, zshVenvBlock + old,
		old + zshVenvBlock + zshVenvBlock, old + strings.Replace(zshVenvBlock, "bin", "custom", 1),
	} {
		if _, ok := profileAppend(body, ".zshenv", "zsh"); ok {
			t.Errorf("accepted damaged or misplaced block: %q", body)
		}
	}
	global := filepath.Join(p.Home, ".local/bin")
	venv := filepath.Join(p.Home, "a project [x] *", ".venv")
	bin := filepath.Join(venv, "bin")
	for _, dir := range []string{global, bin} {
		write(t, filepath.Join(dir, "python"), "#!/bin/sh\nexit 0\n", 0700)
	}
	for _, mode := range []string{"-c", "-ic", "-lc", "-lic"} {
		for _, tc := range []struct{ name, env, path, want string }{
			{"active", venv, bin + ":" + bin + ":/usr/bin:/bin", bin},
			{"stale", venv, "/usr/bin:/bin", global},
			{"inactive", "", bin + ":/usr/bin:/bin", global},
			{"similar", venv, bin + "-other:/usr/bin:/bin", global},
			{"relative", "local", "local/bin:/usr/bin:/bin", global},
			{"separator", "/usr/bin:/usr", "/usr/bin:/bin", global},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				cmd := exec.Command("/bin/zsh", mode, `command -v python; print -r -- "$PATH"`)
				cmd.Dir = p.Home
				cmd.Env = []string{"HOME=" + p.Home, "ZDOTDIR=" + p.Home, "TERM=dumb", "PATH=" + tc.path}
				if tc.env != "" {
					cmd.Env = append(cmd.Env, "VIRTUAL_ENV="+tc.env)
				}
				out, err := cmd.Output()
				python, dirs, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
				if err != nil || python != filepath.Join(tc.want, "python") {
					t.Fatal(err, string(out))
				}
				if tc.want == bin && strings.Count(dirs, bin) != 1 {
					t.Error("duplicate venv", dirs)
				}
			})
		}
	}
}
