package environment

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/coretools"
)

const fakeRustup = `#!/bin/sh
set -eu
dir="$HOME/.rustup"
cfg="$dir/settings.toml"
default=$(awk -F'"' '/default_toolchain/ {print $2}' "$cfg")
case "${0##*/}" in
 rustup)
   case "$1" in
   which)
     [ "$2" = --toolchain ] && [ "$4" = rustc ] || exit 9
     echo "$dir/toolchains/$3/bin/rustc" ;;
   default)
     target=$2
     case "$target" in
       none) target="" ;;
       *-test-host) ;;
       *) target="$target-test-host" ;;
     esac
     echo "default $2" >> "$HOME/log"
     printf 'default_toolchain = "%s"\n' "$target" > "$cfg"
     if [ -f "$HOME/reject-$2" ]; then exit 8; fi ;;
   *) exit 9 ;;
   esac ;;
 rustc|cargo)
   [ "$RUSTUP_AUTO_INSTALL" = 0 ] || exit 10
   [ "$1" = --version ] || exit 11
   v=${RUSTUP_TOOLCHAIN:-$default}
   v=${v%-test-host}
   test -f "$dir/toolchains/$v/ready"
   if test -e "$HOME/bad-$v"; then v=1.2.3; fi
   echo "${0##*/} $v (test)" ;;
 *) exit 1 ;;
esac
`

const fakeRustMise = `#!/bin/sh
set -eu
[ "$1" != --version ] || { echo '2026.12.9'; exit; }
v=$(awk '/^rust = / {print $3}' mise.toml | tr -d "'\"")
dir="$HOME/.local/share/mise/installs/rust"
bin="$HOME/.cargo/bin"
root="$HOME/.rustup"
case "$1" in
 ls)
   active=false
   if [ -L "$dir/$v" ]; then active=true; fi
   printf '{"rust":[{"version":"%s","requested_version":"%s","installed":%s,"active":%s,"install_path":"%s"}]}' "$v" "$v" "$active" "$active" "$dir/$v";;
 which)
   [ "$*" = "which --tool rust@$v -- rustc" ] || exit 11
   echo "$bin/rustc";;
 bootstrap)
   [ "$*" = "bootstrap --only tools" ] && [ "$MISE_LOCKED" = true ] || exit 17
   echo "install $v" >> "$HOME/log"
   if [ -f "$HOME/offline" ]; then exit 12; fi
   mkdir -p "$bin" "$dir" "$root/toolchains/$v"
   if ! test -x "$bin/rustup"; then
     cp "$HOME/fixture-manager" "$bin/rustup"
     ln -s rustup "$bin/rustc"
     ln -s rustup "$bin/cargo"
     printf 'default_toolchain = "%s-test-host"\n' "$v" > "$root/settings.toml"
   fi
   touch "$root/toolchains/$v/ready"
   [ -L "$dir/$v" ] || ln -s "$bin" "$dir/$v";;
 *) exit 15;;
esac
`

func pinRust(f *fixture, version string) {
	f.file("mise.lock", fmt.Sprintf("lockfile_version=5\n[[tools.rust]]\nversion='%s'\nbackend='core:rust'\nspecifiers=['latest']\n", version))
	f.save()
}

func rustEnvironment(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	write(t, filepath.Join(f.bin, "mise"), fakeRustMise, 0700)
	write(t, filepath.Join(f.p.Home, "fixture-manager"), fakeRustup, 0700)
	f.file("mise.toml", "[tools]\nrust='latest'\n")
	pinRust(f, "1.96.0")
	f.bind()
	return f
}

func assertRust(f *fixture, version string) {
	f.t.Helper()
	cfg, err := os.ReadFile(filepath.Join(f.p.Home, ".rustup/settings.toml"))
	if err != nil || !strings.Contains(string(cfg), version+"-test-host") {
		f.t.Fatalf("wrong rustup default %s %v", cfg, err)
	}
	for _, cmd := range []string{"rust", "rustc", "cargo"} {
		if cmd != "rust" {
			if it := probe(f.t.Context(), f.p, cmd); it.State != "found" || it.Version != version {
				f.t.Fatal(it)
			}
		}
		var b bytes.Buffer
		code, e := RunTool(f.t.Context(), f.p, cmd, []string{"--version"}, nil, &b, &b)
		if e != nil || code != 0 || !strings.HasPrefix(b.String(), toolCommand(cmd)+" "+version+" ") {
			f.t.Fatalf("%s %s: %d %v %q", cmd, version, code, e, b.String())
		}
	}
}

func TestRustInstallAndSwitch(t *testing.T) {
	for _, onPath := range []bool{false, true} {
		t.Run(fmt.Sprint(onPath), func(t *testing.T) {
			f := rustEnvironment(t)
			home := f.p.Home
			bin := filepath.Join(home, ".cargo/bin")
			if onPath {
				t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
			}
			t.Setenv("RUSTUP_TOOLCHAIN", "nightly")
			private := filepath.Join(bin, "user-tool")
			write(t, private, "user-owned", 0700)
			q := Request{Action: "setup", Yes: true}
			if r := f.do(Request{Action: "plan"}); find(t, r, "tool:rust").Action != "install" {
				t.Fatal(r)
			}
			for _, action := range []string{"install", "noop"} {
				r := f.do(q)
				if r.State != "ok" || find(t, r, "tool:rust").Action != action {
					t.Fatal(r)
				}
				assertRust(f, "1.96.0")
			}
			for _, cmd := range []string{"rustc", "cargo", "rustup"} {
				if !coretools.SameFile(coretools.OnPath(cmd), filepath.Join(bin, "rustup")) {
					t.Fatal(cmd)
				}
				if onPath {
					if _, err := os.Lstat(filepath.Join(home, ".local/bin", cmd)); !os.IsNotExist(err) {
						t.Fatal("redundant link", cmd)
					}
				}
			}
			if !onPath {
				if err := os.Remove(filepath.Join(home, ".local/bin/cargo")); err != nil {
					t.Fatal(err)
				}
				if r := f.do(q); find(t, r, "tool:rust").Action != "link" || r.State != "ok" {
					t.Fatal(r)
				}
			}
			pinRust(f, "1.100.1")
			offline := filepath.Join(home, "offline")
			write(t, offline, "", 0600)
			if r := f.do(q); r.State != "partial" {
				t.Fatal(r)
			}
			assertRust(f, "1.96.0")
			if err := os.Remove(offline); err != nil {
				t.Fatal(err)
			}
			reject := filepath.Join(home, "reject-1.100.1")
			write(t, reject, "", 0600)
			if r := f.do(q); find(t, r, selectionID).Reason != "rustup_default_failed" {
				t.Fatal(r)
			}
			assertRust(f, "1.96.0")
			if err := os.Remove(reject); err != nil {
				t.Fatal(err)
			}
			if r := f.do(q); r.State != "ok" || find(t, r, "tool:rust").Action != "default" {
				t.Fatal(r)
			}
			assertRust(f, "1.100.1")
			oldlog := runtimeLog(f)
			if r := f.do(q); r.State != "ok" || find(t, r, "tool:rust").Action != "noop" || runtimeLog(f) != oldlog {
				t.Fatal(r)
			}
			if v, e := os.ReadFile(private); e != nil || string(v) != "user-owned" {
				t.Fatal(e)
			}
			if _, e := os.Stat(filepath.Join(home, ".rustup/toolchains/1.96.0/ready")); e != nil {
				t.Fatal("deleted user toolchain", e)
			}
		})
	}
}

func TestRustSwitchAlsoLinksOffPathProxies(t *testing.T) {
	f := rustEnvironment(t)
	q := Request{Action: "setup", Yes: true}
	if r := f.do(q); r.State != "ok" {
		t.Fatal(r)
	}
	// A pre-existing rustup can own the proxies without being on PATH.
	for _, cmd := range []string{"rustc", "cargo", "rustup"} {
		if err := os.Remove(filepath.Join(f.p.Home, ".local/bin", cmd)); err != nil {
			t.Fatal(err)
		}
	}
	pinRust(f, "1.100.1")
	plan := f.do(Request{Action: "plan"})
	if it := find(t, plan, "tool:rust"); it.Version != "1.96.0" || it.Action != "install" {
		t.Fatal(it)
	}
	for _, action := range []string{"install", "noop"} {
		r := f.do(q)
		if got := find(t, r, "tool:rust"); r.State != "ok" || got.Action != action || got.Version != "1.100.1" {
			t.Fatal(r)
		}
		assertRust(f, "1.100.1")
	}
}

func TestRustMissingToolchainKeepsSharedProxies(t *testing.T) {
	f := rustEnvironment(t)
	q := Request{Action: "setup", Yes: true}
	if r := f.do(q); r.State != "ok" {
		t.Fatal(r)
	}
	home := f.p.Home
	manager := filepath.Join(home, ".cargo/bin/rustup")
	original, err := os.Stat(manager)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, ".rustup/toolchains/1.96.0")
	if err := os.Rename(root, root+".backup"); err != nil {
		t.Fatal(err)
	}
	log := runtimeLog(f)
	for _, action := range []string{"status", "plan"} {
		r := f.do(Request{Action: action})
		if it := find(t, r, "tool:rust"); it.Action != "install" || runtimeLog(f) != log {
			t.Fatal(it)
		}
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("inspection installed a missing toolchain")
	}
	if r := f.do(q); r.State != "ok" {
		t.Fatal(r)
	}
	assertRust(f, "1.96.0")
	if after, e := os.Stat(manager); e != nil || !os.SameFile(original, after) {
		t.Fatal("replaced shared rustup")
	}
}

func TestRustKeepsExternalDefaultWhenPlanCannotCommit(t *testing.T) {
	f := rustEnvironment(t)
	q := Request{Action: "setup", Yes: true}
	if r := f.do(q); r.State != "ok" {
		t.Fatal(r)
	}
	// Simulate an existing stable installation, with project overrides.
	cfg := filepath.Join(f.p.Home, ".rustup/settings.toml")
	write(t, cfg, "default_toolchain = \"stable-test-host\"\n", 0600)
	pinRust(f, "1.100.1")
	// Simulate rustup writing the default but failing before it confirms.
	write(t, filepath.Join(f.p.Home, "reject-1.100.1"), "", 0600)
	r := f.do(q)
	if got := find(t, r, "tool:rust"); got.State == "ready" || got.Reason != "version_change_aborted" {
		t.Fatal(got)
	}
	if b, e := os.ReadFile(cfg); e != nil || !strings.Contains(string(b), "stable-test-host") {
		t.Fatal(string(b), e)
	}
	if s, e := readSelection(f.p); e != nil || s.Tools["rust"].Version != "1.96.0" {
		t.Fatal(s, e)
	}
}

func TestRustSelectionWriteFailureRestoresPreviousVersion(t *testing.T) {
	f := rustEnvironment(t)
	q := Request{Action: "setup", Yes: true}
	if r := f.do(q); r.State != "ok" {
		t.Fatal(r)
	}
	pinRust(f, "1.100.1")
	dir := filepath.Dir(selectionPath(f.p))
	// Readable, but a shared directory must never be chmodded by dk.
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	r := f.do(q)
	if item := find(t, r, selectionID); item.Reason != "selection_write_failed" {
		t.Fatal(item)
	}
	assertRust(f, "1.96.0")
	if log := runtimeLog(f); !strings.HasSuffix(log, "default 1.100.1\ndefault 1.96.0-test-host\n") {
		t.Fatal(log)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if r = f.do(q); r.State != "ok" || find(t, r, "tool:rust").Action != "default" {
		t.Fatal(r)
	}
	assertRust(f, "1.100.1")
}

func TestGoRustOwnership(t *testing.T) {
	for _, extra := range []string{
		"go='1.26'\ngofmt='1.26'",
		"rust='latest'\nrustc='1.96.0'",
		"rust='latest'\ncargo='latest'",
		"rust='latest'\n[bootstrap.packages]\n'brew:rustup'='latest'",
		"rust='latest'\n[bootstrap.packages]\n'brew:rust'='latest'",
		"rust='latest'\n[tool_alias]\nrust='conda:rust'",
		"rust='latest'\n[dotfiles.'~/.local/bin/cargo']\ncontent='collision'",
	} {
		t.Run(extra, func(t *testing.T) {
			f := newFixture(t)
			f.file("mise.toml", "[tools]\n"+extra+"\n")
			f.save()
			if _, err := Bind(t.Context(), f.p, Binding{Machine: "alpha", Dir: f.dir}, false); err == nil {
				t.Fatal("accepted duplicate ownership")
			}
		})
	}
}

func TestRustGuardrails(t *testing.T) {
	for _, s := range []string{"foreign", "shadow", "proxy", "wrong-version", "moved-link", "swap-default", "custom-home", "unlocked", "wrong-backend"} {
		t.Run(s, func(t *testing.T) {
			f := rustEnvironment(t)
			home := f.p.Home
			q := Request{Action: "setup", Yes: true}
			switch s {
			case "foreign":
				write(t, filepath.Join(home, "Cellar/rust/1.96.0/bin/cargo"), "foreign", 0700)
			case "custom-home":
				t.Setenv("CARGO_HOME", filepath.Join(home, "custom"))
			case "unlocked":
				if err := os.Remove(filepath.Join(f.dir, "mise.lock")); err != nil {
					t.Fatal(err)
				}
				f.save()
			case "wrong-backend":
				f.file("mise.lock", "lockfile_version=5\n[[tools.rust]]\nversion='1.96.0'\nbackend='other:rust'\nspecifiers=['latest']\n")
				f.save()
			default:
				if r := f.do(q); r.State != "ok" {
					t.Fatal(r)
				}
				switch s {
				case "shadow":
					write(t, filepath.Join(f.bin, "rustc"), "foreign", 0700)
				case "proxy":
					p := filepath.Join(home, ".cargo/bin/cargo")
					if err := os.Remove(p); err != nil {
						t.Fatal(err)
					}
					write(t, p, "#!/bin/sh\ntouch \"$HOME/executed\"\n", 0700)
				case "wrong-version":
					write(t, filepath.Join(home, "bad-1.96.0"), "", 0600)
				case "moved-link":
					p := filepath.Join(home, ".local/share/mise/installs/rust/1.96.0")
					if err := os.Remove(p); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(home, p); err != nil {
						t.Fatal(err)
					}
				case "swap-default":
					pinRust(f, "1.100.1")
					q.PlanID = f.do(Request{Action: "plan"}).PlanID
					write(t, filepath.Join(home, ".rustup/settings.toml"), "default_toolchain='stable-test-host'\n", 0600)
					if _, e := Execute(t.Context(), f.p, q); e == nil || !strings.Contains(e.Error(), "changed") {
						t.Fatal(e)
					}
					return
				}
			}
			if r := f.do(q); find(t, r, "tool:rust").State != "blocked" {
				t.Fatal(r)
			}
			if _, e := os.Stat(filepath.Join(home, "executed")); !os.IsNotExist(e) {
				t.Fatal("ran invalid proxy")
			}
			if data, _ := os.ReadFile(filepath.Join(home, "log")); len(data) > 0 && string(data) != "install 1.96.0\n" {
				t.Fatal(string(data))
			}
		})
	}
}
