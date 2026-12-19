package remote

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Run the same end-to-end tests with DK_TEST_MISE pointing to a locally
// verified mise executable. Both modes execute in an isolated HOME. The
// fake ssh is first on PATH, checks the reserved .invalid target and never
// invokes the real transport. Hide workstation-specific Homebrew paths so
// preinstalled tools on a developer's Mac cannot collide with this fixture.
func sandbox(t *testing.T) (Client, string) {
	t.Helper()
	return sandboxConfig(t, false)
}

func sandboxConfig(t *testing.T, xdg bool) (Client, string) {
	t.Helper()
	target := `
HOME="$HOME/target"
export HOME
PATH=/usr/bin:/bin`
	if xdg {
		target += `
export XDG_CONFIG_HOME="$HOME/xdg config"`
	}
	c := fake(t, `
while [ "$1" != "--" ]; do shift; done
shift
[ "$1" = /bin/sh ] && [ "$2" = -c ] || exit 1
shift 2
script=$(printf '%s' "$1" | sed 's|/opt/homebrew/bin:/usr/local/bin|/nonexistent|g')
shift`+target+`
exec /bin/sh -c "$script" "$@"`)
	controller := os.Getenv("HOME")
	home := filepath.Join(controller, "target")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	if mise := os.Getenv("DK_TEST_MISE"); mise != "" {
		if !filepath.IsAbs(mise) {
			t.Fatal("DK_TEST_MISE must be an absolute path")
		}
		c.Mise = mise
		t.Setenv("PATH", filepath.Join(controller, "bin"))
		script(t, filepath.Join(controller, "bin", "ssh"), `
while [ "$#" -gt 2 ]; do
    case "$1" in
        -o|-i|-p) shift 2 ;;
        -T) shift ;;
        *) exit 55 ;;
    esac
done
[ "$1" = node.invalid ] || exit 55`+target+`
script=$(printf '%s' "$2" | sed 's|/opt/homebrew/bin:/usr/local/bin|/nonexistent|g')
exec /bin/sh -c "$script"`)
	}
	return c, home
}

func artifact(t *testing.T, name, content string) Artifact {
	t.Helper()
	path := script(t, filepath.Join(t.TempDir(), name), content)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return Artifact{Path: path, SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
}

func bundle(t *testing.T) Bundle {
	t.Helper()
	return Bundle{
		Platform: runtime.GOOS + "-" + runtime.GOARCH,
		DK: artifact(t, "dk-local", `
if [ "$1" = version ]; then echo v1.0.0; exit 0; fi
[ "$*" = "status --json --local --expect-machine test --revision `+rev+`" ]
echo '{"schema":1,"machine":"test","revision":"`+rev+`","action":"status"}'`),
		Mise: artifact(t, "mise-local", `[ "$*" = "bootstrap remote exec --help" ]`),
	}
}

func TestStageAllowlist(t *testing.T) {
	b := bundle(t)
	var dst bytes.Buffer
	if err := stage(t.Context(), &dst, b); err != nil {
		t.Fatal(err)
	}
	r := tar.NewReader(&dst)
	for _, name := range []string{"dk", "mise"} {
		h, err := r.Next()
		if err != nil || h.Name != name || h.Mode != 0700 || h.Typeflag != tar.TypeReg {
			t.Fatalf("header %#v, %v", h, err)
		}
	}
	if _, err := r.Next(); err != io.EOF {
		t.Fatalf("extra content: %v", err)
	}
}

func TestProvisionAndRun(t *testing.T) {
	c, home := sandbox(t)
	b := bundle(t)
	for i := 0; i < 2; i++ {
		if err := c.Provision(t.Context(), "test", b); err != nil {
			t.Fatalf("pass %d: %v", i, err)
		}
	}
	dir := filepath.Join(home, ".local", "bin")
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 || entries[0].Name() != "dk" || entries[1].Name() != "mise" {
		t.Fatalf("destination contents %v, %v", entries, err)
	}
	for _, entry := range entries {
		fi, err := entry.Info()
		if err != nil || fi.Mode().Perm() != 0700 {
			t.Fatalf("unexpected mode %v %v", fi, err)
		}
	}
	res, err := c.Run(t.Context(), "test", Request{Action: "status", Revision: rev})
	if err != nil || res.ExitCode != 0 || len(res.JSON) == 0 {
		t.Fatalf("run: %v %v", res, err)
	}
}

func TestProvisionMiseOnly(t *testing.T) {
	c, home := sandbox(t)
	b := bundle(t)
	b.DK = Artifact{}
	existing := script(t, filepath.Join(home, ".local", "bin", "dk"), "echo old")
	before, err := os.ReadFile(existing)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Provision(t.Context(), "test", b); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(existing)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("existing dk changed")
	}
}

func TestProvisionChecksBoundTarget(t *testing.T) {
	for _, tc := range []struct {
		name, verifier string
		xdg, link      bool
		allow          bool
	}{
		{name: "matching", verifier: "exit 0", allow: true},
		{name: "wrong", verifier: "exit 1"},
		{name: "xdg-matching", verifier: "exit 0", xdg: true, allow: true},
		{name: "xdg-wrong", verifier: "exit 2", xdg: true},
		{name: "unavailable-dk"},
		{name: "unavailable-binding", verifier: "exit 1", link: true},
		{name: "changed-in-transit", verifier: `for stage in "$HOME"/.local/bin/.dk-provision.*; do [ ! -d "$stage" ] || exit 1; done`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, home := sandboxConfig(t, tc.xdg)
			b := bundle(t)
			dir := filepath.Join(home, ".local", "bin")
			cfg := ".config"
			if tc.xdg {
				cfg = "xdg config"
			}
			binding := filepath.Join(home, cfg, "dk", "environment.json")
			if err := os.MkdirAll(filepath.Dir(binding), 0700); err != nil {
				t.Fatal(err)
			}
			if tc.link {
				if err := os.Symlink("missing", binding); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(binding, []byte("private"), 0600); err != nil {
				t.Fatal(err)
			}
			var original []byte
			if tc.verifier != "" {
				b.DK = Artifact{}
				path := script(t, filepath.Join(dir, "dk"), `
[ "$*" = "env show --expect-machine test" ] || exit 1
if read -r payload; then exit 1; fi
echo private-out
echo private-err >&2
`+tc.verifier)
				var err error
				original, err = os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
			}
			err := c.Provision(t.Context(), "test", b)
			if tc.allow {
				if err != nil {
					t.Fatal(err)
				}
			} else if Code(err) != "wrong_machine" {
				t.Fatalf("failed target verification should reject the entire install: %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "mise")); tc.allow && err != nil || !tc.allow && !os.IsNotExist(err) {
				t.Fatalf("unexpected mise installation state: %v", err)
			}
			if tc.verifier == "" {
				if _, err := os.Lstat(filepath.Join(home, ".local")); !os.IsNotExist(err) {
					t.Fatal("target installation directory created before verification")
				}
			} else if data, err := os.ReadFile(filepath.Join(dir, "dk")); err != nil || !bytes.Equal(data, original) {
				t.Fatal("existing dk changed")
			}
			if entries, err := filepath.Glob(filepath.Join(dir, ".dk-provision.*")); err != nil || len(entries) != 0 {
				t.Fatal("staging leaked")
			}
		})
	}
}

func TestProvisionRejectsConflicts(t *testing.T) {
	for _, kind := range []string{"other file", "symlink", "broken symlink", "directory"} {
		t.Run(kind, func(t *testing.T) {
			c, home := sandbox(t)
			b := bundle(t)
			dir := filepath.Join(home, ".local", "bin")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "dk")
			var err error
			switch kind {
			case "other file":
				script(t, path, "echo existing")
			case "symlink":
				err = os.Symlink(b.DK.Path, path)
			case "broken symlink":
				err = os.Symlink("absent", path)
			case "directory":
				err = os.Mkdir(path, 0700)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Provision(t.Context(), "test", b); Code(err) != "conflict" {
				t.Fatalf("conflict: %v", err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 || entries[0].Name() != "dk" {
				t.Fatalf("changed target: %v %v", entries, err)
			}
		})
	}
}

func TestProvisionRejectsBadArtifacts(t *testing.T) {
	c, home := sandbox(t)
	b := bundle(t)
	b.Mise.SHA256 = strings.Repeat("0", 64)
	if err := c.Provision(t.Context(), "test", b); Code(err) != "checksum_failed" {
		t.Fatalf("bad checksum: %v", err)
	}
	b = bundle(t)
	link := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(b.DK.Path, link); err != nil {
		t.Fatal(err)
	}
	b.DK.Path = link
	if err := c.Provision(t.Context(), "test", b); Code(err) != "invalid_artifact" {
		t.Fatalf("symlink: %v", err)
	}
	b = bundle(t)
	b.Platform = "linux-amd64"
	if runtime.GOOS+"-"+runtime.GOARCH == b.Platform {
		b.Platform = "darwin-arm64"
	}
	if err := c.Provision(t.Context(), "test", b); Code(err) != "platform_mismatch" {
		t.Fatalf("platform: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".local")); !os.IsNotExist(err) {
		t.Fatal("invalid bundle wrote files")
	}
	b = bundle(t)
	b.DK = artifact(t, "wrong", "exit 1")
	if err := c.Provision(t.Context(), "test", b); Code(err) != "invalid_artifact" {
		t.Fatalf("incompatible artifact: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(home, ".local", "bin"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("incompatible artifacts installed: %v, %v", entries, err)
	}
}

func TestProvisionReleasePayloads(t *testing.T) {
	if os.Getenv("DK_TEST_DK") == "" || os.Getenv("DK_TEST_MISE") == "" {
		t.Skip("opt-in real executables, no actual SSH")
	}
	c, home := sandbox(t)
	deployed := func(path string) Artifact {
		t.Helper()
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			t.Fatal(err)
		}
		return Artifact{Path: path, SHA256: fmt.Sprintf("%x", h.Sum(nil))}
	}
	b := Bundle{
		Platform: runtime.GOOS + "-" + runtime.GOARCH,
		DK:       deployed(os.Getenv("DK_TEST_DK")),
		Mise:     deployed(os.Getenv("DK_TEST_MISE")),
	}
	if err := c.Provision(t.Context(), "test", b); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"dk": b.DK.SHA256, "mise": b.Mise.SHA256} {
		if deployed(filepath.Join(home, ".local", "bin", name)).SHA256 != want {
			t.Errorf("%s changed in transit", name)
		}
	}
}

func TestProvisionResumeAfterPartialInstall(t *testing.T) {
	c, home := sandbox(t)
	b := bundle(t)
	if err := c.Provision(t.Context(), "test", Bundle{Platform: b.Platform, Mise: b.Mise}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".local", "bin", "mise")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Provision(t.Context(), "test", b); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("previous installation was replaced")
	}
}

func TestProvisionCancelledBeforeStaging(t *testing.T) {
	c, home := sandbox(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.Provision(ctx, "test", bundle(t)); Code(err) != "canceled" {
		t.Fatalf("unexpected failure %v", err)
	}
	if files, err := os.ReadDir(home); err != nil || len(files) > 0 {
		t.Fatalf("target touched %v %v", files, err)
	}
	if files, err := filepath.Glob(filepath.Join(os.Getenv("TMPDIR"), "dk-provision-*")); err != nil || len(files) > 0 {
		t.Fatalf("staging leaked %v %v", files, err)
	}
}

func TestRemoteIgnoresAmbientMiseConfig(t *testing.T) {
	c, home := sandbox(t)
	conf := filepath.Join(os.Getenv("HOME"), ".config", "mise", "config.toml")
	if err := os.MkdirAll(filepath.Dir(conf), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conf, []byte("[not-valid"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MISE_GLOBAL_CONFIG_FILE", conf)
	t.Setenv("MISE_CONFIG_FILE", conf)
	t.Setenv("MISE_AUTO_INSTALL", "1")
	script(t, filepath.Join(home, ".local", "bin", "dk"), `
[ "$*" = "plan --json --local --expect-machine test --revision `+rev+`" ]
echo '{"schema":1,"machine":"test","revision":"`+rev+`","action":"plan"}'
exit 2`)
	res, err := c.Run(t.Context(), "test", Request{Action: "plan", Revision: rev})
	if err != nil || res.ExitCode != 2 {
		t.Fatalf("expected isolated partial response: %v %v", res, err)
	}
}

func TestInterruptedTransferLeavesNoPartialPayload(t *testing.T) {
	c, home := sandbox(t)
	b := bundle(t)
	good := c.Mise
	c.Mise = script(t, filepath.Join(t.TempDir(), "truncated"), `
while [ "$1" != "--" ]; do shift; done
shift
HOME="$HOME/target"
export HOME
PATH=/usr/bin:/bin
head -c 512 | "$@"`)
	err := c.Provision(t.Context(), "test", b)
	if err == nil {
		t.Fatal("truncated payload accepted")
	}
	if entries, err := os.ReadDir(filepath.Join(home, ".local", "bin")); err != nil || len(entries) != 0 {
		t.Fatalf("payload residue %v %v", entries, err)
	}
	c.Mise = good
	if err := c.Provision(t.Context(), "test", b); err != nil {
		t.Errorf("retry failed %v", err)
	}
}
