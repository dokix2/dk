package environment

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const npmFixtureDir = ".mise/locks/npm-samplecli/1.2.3"
const npmFixtureID = "tool:npm:samplecli"

// Reuse the runtime fixture for Node. The npm backend only resolves the
// graph-specific installation when the project contains the reviewed digest.
func npmFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.isolateSystemTools()
	write(t, filepath.Join(f.p.Home, "log"), "", 0600)
	for _, k := range []string{"NPM_CONFIG_PREFIX", "npm_config_prefix", "PNPM_HOME"} {
		t.Setenv(k, "")
	}
	f.file("mise.toml", "[tools]\nnode='22'\n'npm:samplecli'='1'\nbun='1'\n")
	f.file("mise.lock", `lockfile_version=5
[[tools.node]]
version="22.24.0"
backend="core:node"
specifiers=["22"]
[[tools."npm:samplecli"]]
version="1.2.3"
backend="npm:samplecli"
specifiers=["1"]
aube={path=".mise/locks/npm-samplecli/1.2.3",digest="sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
[[tools.bun]]
version="1.4.5"
backend="core:bun"
specifiers=["1"]
`)
	f.file(npmFixtureDir+"/package.json", `{"name":"mise-npm-install","private":true,"dependencies":{"samplecli":"1.2.3"}}`)
	f.file(npmFixtureDir+"/aube-lock.yaml", "reviewed")
	f.file(npmFixtureDir+"/unrelated", "private")
	write(t, filepath.Join(f.bin, "runtime"), switchingMise, 0700)
	write(t, filepath.Join(f.bin, "mise"), `#!/bin/sh
set -eu
if [ "$1" = --version ] || ! grep -q npm:samplecli mise.toml; then
  exec "$HOME/bin/runtime" "$@"
fi
grep -q 'sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' mise.lock
grep -q '1.2.3' mise.toml
root="$HOME/.local/share/mise/installs/npm-samplecli/1.2.3~aube~test"
exe="$root/node_modules/.bin/samplecli"
graph=.mise/locks/npm-samplecli/1.2.3
case "$1" in
lock)
  [ "$*" = "lock --check" ] && [ "$MISE_OFFLINE" = true ] && [ "$MISE_LOCKED" = true ] || exit 3
  grep -q '"samplecli":"1.2.3"' "$graph/package.json"
  [ "$(cat "$graph/aube-lock.yaml")" = reviewed ]
  [ ! -e "$graph/unrelated" ];;
ls)
  active=false
  if [ -x "$exe" ]; then active=true; fi
  printf '{"npm:samplecli":[{"version":"1.2.3","requested_version":"1.2.3","installed":%s,"active":%s,"install_path":"%s"}]}' "$active" "$active" "$root";;
which)
  [ "$*" = "which --tool npm:samplecli@1.2.3 -- samplecli" ]
  echo "$exe";;
bootstrap)
  [ "$*" = "bootstrap --only tools" ] && [ "$MISE_LOCKED" = true ] || exit 4
  [ -x "$HOME/.local/bin/node" ]
  [ "$(cat "$graph/aube-lock.yaml")" = reviewed ]
  echo "install npm:samplecli@1.2.3" >> "$HOME/log"
  mkdir -p "$(dirname "$exe")"
  printf '#!/bin/sh\ncommand -v node\necho "$1"\n' > "$exe"
  chmod 700 "$exe";;
outdated)
  [ ! -d .mise ]
  echo '{}';;
*) exit 5;;
esac`, 0700)
	f.save()
	f.bind()
	return f
}

func TestNPMSelectionAndExecution(t *testing.T) {
	f := npmFixture(t)
	q := Request{Action: "plan", Select: []string{npmFixtureID}}
	plan := f.do(q)
	cli := find(t, plan, npmFixtureID)
	if plan.State != "changes" || len(plan.Items) != 4 || !q.matchesChoices(plan) ||
		cli.Desired != "1.2.3" || cli.Action != "install" || !slices.Equal(cli.Requires, []string{"tool:node"}) ||
		cli.Global != filepath.Join(f.p.Home, ".local/bin/samplecli") || find(t, plan, "tool:node").Desired != "22.24.0" {
		t.Fatal(plan)
	}
	for _, drop := range []string{"tool:node", npmFixtureID} {
		bad := plan
		bad.Items = slices.DeleteFunc(slices.Clone(plan.Items), func(i Item) bool { return i.ID == drop })
		if q.matchesChoices(bad) {
			t.Fatal("missing resource accepted", drop)
		}
	}
	bad := plan
	bad.Items = append(slices.Clone(plan.Items), Item{ID: "tool:bun"})
	if q.matchesChoices(bad) || runtimeLog(f) != "" {
		t.Fatal("unexpected resource or side effect")
	}
	q.Action, q.Yes, q.PlanID = "setup", true, plan.PlanID
	if got := f.do(q); got.State != "ok" || !q.matchesChoices(got) {
		t.Fatal(got)
	}
	if got := strings.TrimSpace(runtimeLog(f)); got != "install node@22.24.0\ninstall npm:samplecli@1.2.3" {
		t.Fatal(got)
	}
	q.Action, q.Yes, q.PlanID = "plan", false, ""
	if got := f.do(q); got.State != "ok" {
		t.Fatal(got)
	}
	for _, name := range []string{"samplecli", "npm:samplecli"} {
		if got, err := OutdatedTools(t.Context(), f.p, name); err != nil || len(got) != 0 {
			t.Fatal(got, err)
		}
	}
	// A bad later commit cannot replace the previously selected graph.
	f.file(npmFixtureDir+"/aube-lock.yaml", "edited")
	f.save()
	if it := find(t, f.do(q), npmFixtureID); it.Reason != "lock_mismatch" {
		t.Fatal(it)
	}
	node := filepath.Join(f.p.Home, ".local/share/mise/installs/node/22.24.0/bin/node")
	for _, name := range []string{"samplecli", "npm:samplecli"} {
		var buf bytes.Buffer
		code, err := RunTool(t.Context(), f.p, name, []string{"two words"}, nil, &buf, &buf)
		if err != nil || code != 0 || buf.String() != node+"\ntwo words\n" {
			t.Fatal(code, err, buf.String())
		}
	}
	if err := os.Remove(node); err != nil {
		t.Fatal(err)
	}
	if CheckTool(t.Context(), f.p, "samplecli") == nil {
		t.Fatal("accepted missing selected Node")
	}
}

func TestNPMPrerequisitesAndOwnership(t *testing.T) {
	t.Run("failed node", func(t *testing.T) {
		f := npmFixture(t)
		write(t, filepath.Join(f.p.Home, "offline-node"), "", 0600)
		r := f.do(Request{Action: "setup", Yes: true, Select: []string{npmFixtureID}})
		if find(t, r, "tool:node").State != "failed" || find(t, r, npmFixtureID).Reason != "dependency_unavailable" || strings.Contains(runtimeLog(f), "npm:") {
			t.Fatal(r)
		}
	})
	t.Run("missing graph", func(t *testing.T) {
		f := npmFixture(t)
		f.git("rm", npmFixtureDir+"/package.json")
		f.save()
		if it := find(t, f.do(Request{Action: "plan"}), npmFixtureID); it.Reason != "lock_mismatch" {
			t.Fatal(it)
		}
	})
	t.Run("wrong manifest version", func(t *testing.T) {
		f := npmFixture(t)
		f.file(npmFixtureDir+"/package.json", `{"name":"mise-npm-install","private":true,"dependencies":{"samplecli":"1.0.0"}}`)
		f.save()
		if it := find(t, f.do(Request{Action: "plan"}), npmFixtureID); it.Reason != "lock_mismatch" {
			t.Fatal(it)
		}
	})
	t.Run("existing npm global", func(t *testing.T) {
		f := npmFixture(t)
		existing := filepath.Join(f.p.Home, ".npm-global/bin/samplecli")
		write(t, existing, "#!/bin/sh\nexit 1\n", 0700)
		r := f.do(Request{Action: "setup", Yes: true, Select: []string{npmFixtureID}})
		if it := find(t, r, npmFixtureID); it.Conflict == nil || runtimeLog(f) != "" {
			t.Fatal(it)
		}
	})
	t.Run("other mise version outside PATH", func(t *testing.T) {
		f := npmFixture(t)
		existing := filepath.Join(f.p.Home, ".local/share/mise/installs/npm-samplecli/1.0.0/node_modules/.bin/samplecli")
		write(t, existing, "#!/bin/sh\nexit 1\n", 0700)
		r := f.do(Request{Action: "plan", Select: []string{npmFixtureID}})
		if it := find(t, r, npmFixtureID); it.Reason != "another_version_installed" {
			t.Fatal(it)
		}
	})
}

func TestNPMDeclarations(t *testing.T) {
	for _, tc := range []struct{ key, other string }{
		{"npm:samplecli", ""}, {"npm:node", "node"}, {"npm:npx", "node"}, {"npm:dk", "node"},
		{"npm:@org/pkg", "node"}, {"npm:../x", "node"}, {"npm:sample@latest", "node"},
		{"npm:samplecli", "samplecli"}, {"npm:SampleCLI", "node"},
	} {
		c := MiseConfig{Tools: map[string]string{tc.key: "1"}}
		if tc.other != "" {
			c.Tools["node"] = "22"
			c.Tools[tc.other] = "1"
		}
		if validateMise(&Snapshot{}, &c) == nil {
			t.Fatal("accepted", tc)
		}
	}
}
