package inventory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Never search the developer's system prefixes or their real HOME. A test
// can replace the embedded source here, but the program has no such option.
func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "test home")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	original := script
	t.Cleanup(func() { script = original })
	script = strings.Replace(script, "\nroot=\n", "\nroot=\"${HOME%/*}/host\"\n", 1)
	if script == original {
		t.Fatal("fixture would use real system directories")
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+"/.local/bin:"+filepath.Dir(home)+"/host/usr/bin")
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("GH_TOKEN", "redaction-sentinel")
	t.Setenv("GITHUB_TOKEN", "redaction-sentinel")
	t.Setenv("GH_CONFIG_DIR", "")
	return home
}

func executable(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0700); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, c Check, host string) Snapshot {
	t.Helper()
	s, err := c.Read(t.Context(), host)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(s)
	if err != nil || bytes.Contains(data, []byte("redaction-sentinel")) || bytes.Contains(data, []byte(os.Getenv("HOME"))) {
		t.Fatal("unexpected raw data in result")
	}
	return s
}

func tool(t *testing.T, s Snapshot, name string) Tool {
	t.Helper()
	for _, v := range s.Tools {
		if v.Name == name {
			return v
		}
	}
	t.Fatal("missing " + name)
	return Tool{}
}

func TestBootstrapDetectsSecondaryAndMissingPaths(t *testing.T) {
	home := fixture(t)
	brew := filepath.Dir(home) + "/host/opt/homebrew/bin/"
	executable(t, brew+"brew", "#!/bin/sh\necho Homebrew 7.0.21\n")
	executable(t, brew+"git", "#!/bin/sh\necho git version 2.51.0\n")
	executable(t, filepath.Dir(home)+"/host/usr/bin/git", `#!/bin/sh
case "$1" in
 --version) echo "git version 2.49.0 (Apple)" ;;
 -C)
   case "$6" in
     user.name) echo redaction-sentinel ;;
     user.email) exit 1 ;;
     *) exit 2 ;;
   esac ;;
esac
`)
	executable(t, brew+"gh", `#!/bin/sh
case "$1" in
 --version) echo "gh version 2.105.0 (date)";;
 api)
   echo used >> "$HOME/api-log"
   echo 'private response redaction-sentinel'
   case "$*" in
     *"user") echo 'HTTP/2.0 401 Unauthorized' ;;
   esac ;;
esac
`)
	executable(t, home+"/.local/bin/dk", "#!/bin/sh\n[ \"$1\" = version ] && echo v1.0.0\n")
	c := Check{Subject: "bootstrap"}
	s := read(t, c, "")
	if s.GitHub != nil || s.Git == nil || s.Git.Name != "set" || s.Git.Email != "unset" {
		t.Fatal(s.GitHub, s.Git)
	}
	if _, err := os.Stat(home + "/api-log"); !os.IsNotExist(err) {
		t.Fatal("contacted GitHub by default")
	}
	git := tool(t, s, "git")
	if git.State != "selected" || len(git.Binaries) != 2 || git.Binaries[0].Selected || git.Binaries[0].Version != "2.51.0" || !git.Binaries[1].Selected || git.Binaries[1].Version != "2.49.0" {
		t.Fatal(git)
	}
	if gh := tool(t, s, "gh"); gh.State != "off_path" || gh.Binaries[0].Path != "/opt/homebrew/bin/gh" || gh.Binaries[0].Version != "2.105.0" {
		t.Fatal(gh)
	}
	if tool(t, s, "brew").State != "off_path" || tool(t, s, "dk").Binaries[0].Version != "1.0.0" || tool(t, s, "mise").State != "absent" {
		t.Fatal(s)
	}
	c.GitHub = true
	s = read(t, c, "")
	if s.GitHub == nil || s.GitHub.User != "401" {
		t.Fatal(s.GitHub)
	}
	if b, err := os.ReadFile(home + "/api-log"); err != nil || string(b) != "used\n" {
		t.Fatal(err, string(b))
	}
}

func TestNodeInventoryDoesNotExecuteWrappersOrShims(t *testing.T) {
	home := fixture(t)
	for _, p := range []string{"/.bun/bin/codex", "/.nvm/versions/node/v22.12.1/bin/npm"} {
		executable(t, home+p, "#!/usr/bin/env node\nredaction-sentinel\n")
	}
	executable(t, filepath.Dir(home)+"/host/opt/homebrew/lib/node_modules/pnpm/bin/pnpm.cjs", "#!/usr/bin/env node\n")
	brew := filepath.Dir(home) + "/host/opt/homebrew/bin"
	if err := os.MkdirAll(brew, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../lib/node_modules/pnpm/bin/pnpm.cjs", brew+"/pnpm"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/.local/bin/node", "/.asdf/shims/node", "/redaction-sentinel/cli/node", "/.nvm/versions/node/v22.12.1/bin/node", "/.nvm/versions/node/v$(false)/bin/node", "/.bun/bin/bun", "/.bun/bin/bunx", "/.local/share/mise/installs/bun/1.3.1/bin/bun"} {
		executable(t, home+p, "#!/bin/sh\ntouch '"+home+"/should-not-run'\n")
	}
	t.Setenv("PATH", strings.Join([]string{home + "/redaction-sentinel/cli", home + "/.bun/bin", brew, home + "/.local/bin"}, ":"))
	s := read(t, Check{Subject: "node"}, "")
	n := tool(t, s, "node")
	if n.State != "custom" || len(n.Binaries) != 3 || n.Binaries[0].Version != "" || n.Binaries[1].Source != "shim" || n.Binaries[2].Source != "nvm" {
		t.Fatal(n)
	}
	for _, name := range []string{"codex", "npm", "pnpm"} {
		if b := tool(t, s, name).Binaries; b[0].Launcher != "node" || b[0].Selected != (name != "npm") {
			t.Fatal(name, b)
		}
	}
	if tool(t, s, "pnpm").Binaries[0].Source != "npm" || tool(t, s, "codex").Binaries[0].Source != "bun" {
		t.Fatal(s)
	}
	bun := tool(t, s, "bun")
	if bun.State != "selected" || len(bun.Binaries) != 2 || bun.Binaries[0].Source != "bun" || bun.Binaries[1].Source != "mise" || tool(t, s, "bunx").State != "selected" {
		t.Fatal(bun)
	}
	if _, err := os.Stat(home + "/should-not-run"); !os.IsNotExist(err) {
		t.Fatal("executed a wrapper")
	}
}

func TestMiseShimResolvingToBrewIsNotAnotherNode(t *testing.T) {
	home := fixture(t)
	bin := filepath.Join(filepath.Dir(home), "host/opt/homebrew/Cellar/mise/2026.12.9/bin/mise")
	executable(t, bin, "#!/bin/sh\nexit 1\n")
	shims := filepath.Join(home, ".local/share/mise/shims")
	if err := os.MkdirAll(shims, 0700); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"node", "npm", "npx", "corepack"} {
		if err := os.Symlink(bin, filepath.Join(shims, cmd)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", shims+":/usr/bin:/bin")
	s := read(t, Check{Subject: "node"}, "")
	for _, cmd := range []string{"node", "npm", "npx", "corepack"} {
		entries := tool(t, s, cmd).Binaries
		if len(entries) != 1 || entries[0].Source != "shim" || !entries[0].Selected || entries[0].Version != "" {
			t.Fatal(cmd, entries)
		}
	}
}

func TestSSHTransportIsFixedAndDoesNotForwardSecrets(t *testing.T) {
	home := fixture(t)
	c := Check{Subject: "bootstrap", GitHub: true}
	local := read(t, c, "")
	executable(t, home+"/.local/bin/ssh", `#!/bin/sh
test -z "${GH_TOKEN:-}${GITHUB_TOKEN:-}" || exit 20
test -z "${GIT_CONFIG_GLOBAL:-}" || exit 21
for x in BatchMode=yes StrictHostKeyChecking=yes ForwardAgent=no ForwardX11=no ControlMaster=no ControlPath=none UpdateHostKeys=no ClearAllForwardings=yes PermitLocalCommand=no; do
 case "$*" in *"-o$x "*) ;; *) exit 22 ;; esac
done
while test "$1" != --; do shift; done; shift
test "$*" = "second /bin/sh -s -- bootstrap github" || exit 23
shift
exec "$@"
`)
	if got := read(t, c, "second"); !reflect.DeepEqual(got, local) {
		t.Fatal(got)
	}
	for _, name := range []string{"local", "LOCAL", "x y", "-v", "-oWhatever", "root@remote", "test;echo", "a\nb", "a/../b"} {
		if _, err := c.Read(t.Context(), name); err == nil || err.Error() != "invalid_ssh_alias" {
			t.Fatal(name, err)
		}
	}
	executable(t, home+"/.local/bin/ssh", "#!/bin/sh\necho redaction-sentinel >&2\nexit 255\n")
	if _, err := c.Read(t.Context(), "second"); err == nil || err.Error() != "ssh_or_probe_failed" {
		t.Fatal(err)
	}
	executable(t, home+"/.local/bin/ssh", "#!/bin/sh\n/bin/sleep 3\n")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := c.Read(ctx, "second"); err == nil || err.Error() != "timeout" || time.Since(start) > 2*time.Second {
		t.Fatal(err)
	}
}

func TestNoUnexpectedRecords(t *testing.T) {
	c := Check{Subject: "bootstrap"}
	ok := "dk-inspect-1\tbootstrap\tDarwin\tarm64\nB\tgit\t1\t/usr/bin/git\tsystem\t2.53.0\t-\nT\tgit\tselected\nT\tgh\tabsent\nT\tbrew\tabsent\nT\tdk\tabsent\nT\tmise\tabsent\nG\tset\tunknown\nend\n"
	if _, err := c.parse(ok); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(ok)-1; i++ {
		if _, err := c.parse(ok[:i]); !errors.Is(err, protocol) {
			t.Fatal(i, err)
		}
	}
	for _, pair := range [][2]string{{"2.53.0", "2.1.2 private"}, {"selected", "absent"}, {"system", "private"}, {"/usr/bin/git", "/usr/bin/../bin/git"}, {"bootstrap", "node"}, {"set", "secret"}, {"end", "A\t200\t401\nend"}, {"B\tgit", "B\tgit\t1\t~/.local/bin/git\tlocal\t2.0\t-\nB\tgit"}, {"git\t1", "git\t0"}, {"arm64", "arm64\x1b[0m"}, {"end", "end\nredaction-sentinel"}} {
		if _, err := c.parse(strings.Replace(ok, pair[0], pair[1], 1)); !errors.Is(err, protocol) {
			t.Fatal(pair, err)
		}
	}
}

func TestCheckSeparatesAPIConnectivityFromCredentialAccess(t *testing.T) {
	home := fixture(t)
	gh := home + "/.local/bin/gh"
	for _, tc := range []struct{ detail, status string }{
		{"no oauth token found", "credential_unavailable"},
		{"keychain error -25308", "credential_store"},
		{"error connecting, lookup api.github.com: no such host", "dns"},
		{"proxyconnect: connection refused", "connection"},
		{"HTTP/2 403 Forbidden", "403"},
		{"HTTP/2.0 200 OK", "200"},
		{"unknown redaction-sentinel", "unknown"},
	} {
		executable(t, gh, `#!/bin/sh
if [ "$1" = --version ]; then
   echo "gh version 2.99.1"
   exit 3
fi
case "$*" in
 'api --hostname github.com --method GET --include --silent user') ;;
 *) echo "HTTP/2.0 400 Unexpected request"; exit 1 ;;
esac
printf '%s\n' '`+tc.detail+`' >&2
exit 1
`)
		r := read(t, Check{Subject: "bootstrap", GitHub: true}, "")
		if r.GitHub == nil || r.GitHub.User != tc.status {
			t.Fatal(tc.status, r.GitHub)
		}
		if tool(t, r, "gh").Binaries[0].Version != "" {
			t.Fatal("treated failing version probe as proof")
		}
	}
}
