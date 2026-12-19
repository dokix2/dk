package environment

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fixture honours the per-tool exact request, even on a downgrade.
// Every write is recorded so a successful retry cannot hide extra installs.
const switchingMise = `#!/bin/sh
set -eu
[ "$1" != --version ] || { echo 2026.12.9; exit; }
root="$HOME/.local/share/mise/installs"
if [ "$1" = uninstall ]; then
  [ "$#" = 3 ] && [ "$2" = --yes ] && [ "$MISE_OFFLINE" = true ] || exit 14
  case "$3" in node@22.23.1|node@22.24.0|bun@1.4.4|bun@1.4.5|python@3.13.1[78]|uv@0.13.1[45]|go@1.26.1[12]) ;; *) exit 15 ;; esac
  echo "remove $3" >> "$HOME/log"
  if [ -e "$HOME/hold-$3" ]; then exit 9; fi
  rm -rf "$root/${3%@*}/${3#*@}"
  exit
fi
key=$(awk '/^(node|bun|python|uv|go) = / {print $1}' mise.toml)
version=$(awk '/^(node|bun|python|uv|go) = / {print $3}' mise.toml | tr -d "'\"")
case "$key@$version" in node@22.23.1|node@22.24.0|bun@1.4.4|bun@1.4.5|python@3.13.1[78]|uv@0.13.1[45]|go@1.26.1[12]) ;; *) exit 16 ;; esac
path="$root/$key/$version"
bin="$path/bin"
exe="$key"
case "$key" in
  python) exe=python3 ;;
  uv) bin="$path/uv-aarch64-apple-darwin" ;;
esac
case "$1" in
ls)
  active=false
  if [ -x "$bin/$exe" ]; then active=true; fi
  printf '{"%s":[{"version":"%s","requested_version":"%s","installed":%s,"active":%s,"install_path":"%s"}]}' "$key" "$version" "$version" "$active" "$active" "$path";;
which) echo "$bin/$exe";;
bootstrap)
  [ "$*" = "bootstrap --only tools" ] && [ "$MISE_LOCKED" = true ] || exit 17
  echo "install $key@$version" >> "$HOME/log"
  if [ -e "$HOME/offline-$key" ]; then exit 10; fi
  mkdir -p "$bin"
  if [ -e "$HOME/invalid-$key" ]; then version=0.0.0; fi
  printf '#!/bin/sh\necho %s\n' "$version" > "$bin/$exe"
  chmod 700 "$bin/$exe"
  if [ "$key" = node ]; then
    ln -s node "$path/bin/npm"
    ln -s node "$path/bin/npx"
    if [ "$version" = 22.23.1 ]; then ln -s node "$path/bin/corepack"; fi
  elif [ "$key" = uv ]; then
    ln -s uv "$bin/uvx"
  elif [ "$key" = go ]; then
    printf '#!/bin/sh\n[ "$GOTOOLCHAIN" = local ] || exit 21\necho go version go%s darwin/arm64\n' "$version" > "$bin/go"
    cp "$bin/go" "$bin/gofmt"
  elif [ "$key" = python ]; then
    mv "$bin/python3" "$bin/python3.13"
    for cmd in python python3 pip pip3 pip3.13; do ln -s python3.13 "$bin/$cmd"; done
    mkdir -p "$path/lib/python3.13/site-packages/pip-26.3.1.dist-info"
  else
    ln -s bun "$path/bin/bunx"
  fi
  if [ -e "$HOME/error-$key" ]; then exit 11; fi
  if [ -e "$HOME/block-selection-$key" ]; then chmod 0755 "$HOME/.local/share/dk/environment"; fi
  ;;
*) exit 12;;
esac`

func lockRuntimes(f *fixture, bun, node string) string {
	f.file("mise.lock", fmt.Sprintf(`lockfile_version=5
[[tools.bun]]
version='%s'
backend='core:bun'
specifiers=['1']
[[tools.node]]
version='%s'
backend='core:node'
specifiers=['22']
`, bun, node))
	return f.save()
}

func switchFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f := newFixture(t)
	write(t, filepath.Join(f.bin, "mise"), switchingMise, 0700)
	f.file("mise.toml", "[tools]\nnode='22'\nbun='1'\n")
	first := lockRuntimes(f, "1.4.4", "22.23.1")
	f.bind()
	if r := f.do(Request{Action: "setup", Yes: true}); r.State != "ok" {
		t.Fatal(r)
	}
	lockRuntimes(f, "1.4.5", "22.24.0")
	return f, first
}

func runtimeLog(f *fixture) string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.p.Home, "log"))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(data)
}

func checkRuntimes(f *fixture, bun, node string) {
	f.t.Helper()
	s, err := readSelection(f.p)
	if err != nil {
		f.t.Fatal(err)
	}
	for name, version := range map[string]string{"bun": bun, "node": node} {
		root := filepath.Join(f.p.Home, ".local/share/mise/installs", name)
		entries, err := os.ReadDir(root)
		if err != nil || len(entries) != 1 || entries[0].Name() != version || s.Tools[name].Version != version {
			f.t.Fatal(name, version, entries, err, s.Tools[name])
		}
		for _, cmd := range commandsFor(name) {
			dst := filepath.Join(f.p.Home, ".local/bin", cmd)
			got, err := os.Readlink(dst)
			if cmd == "corepack" && node == "22.24.0" {
				if !os.IsNotExist(err) {
					f.t.Fatal(cmd, got, err)
				}
				continue
			}
			if err != nil || got != filepath.Join(root, version, "bin", cmd) {
				f.t.Fatal(cmd, got, err)
			}
		}
		var output bytes.Buffer
		code, err := RunTool(f.t.Context(), f.p, name, []string{"--version"}, nil, &output, &output)
		if err != nil || code != 0 || strings.TrimSpace(output.String()) != version {
			f.t.Fatal(name, output.String(), code, err)
		}
	}
	if hidden, _ := filepath.Glob(filepath.Join(f.p.Home, ".local/bin/.dk-link-*")); len(hidden) != 0 {
		f.t.Fatal(hidden)
	}
}

func TestRuntimeSwitchRoundTrip(t *testing.T) {
	f, first := switchFixture(t)
	for _, tc := range []struct{ action, revision, bun, node string }{{"upgrade", "", "1.4.5", "22.24.0"}, {"downgrade", first, "1.4.4", "22.23.1"}} {
		start := runtimeLog(f)
		plan := f.do(Request{Action: "plan", Revision: tc.revision})
		if plan.State != "changes" || find(t, plan, "tool:node").Action != tc.action || find(t, plan, "tool:bun").Action != tc.action || runtimeLog(f) != start {
			t.Fatal(plan)
		}
		q := Request{Action: "setup", Revision: tc.revision, Yes: true, PlanID: plan.PlanID}
		r := f.do(q)
		if r.State != "ok" {
			t.Fatalf("%+v\n%s", r, runtimeLog(f))
		}
		checkRuntimes(f, tc.bun, tc.node)
		after := runtimeLog(f)
		q.PlanID = ""
		if r = f.do(q); r.State != "ok" || find(t, r, "tool:node").Action != "noop" || runtimeLog(f) != after {
			t.Fatal(r)
		}
		if _, err := os.Lstat(pendingPath(f.p)); !os.IsNotExist(err) {
			t.Fatal("pending journal after success", err)
		}
	}
	want := "install bun@1.4.4\ninstall node@22.23.1\ninstall bun@1.4.5\ninstall node@22.24.0\nremove bun@1.4.4\nremove node@22.23.1\ninstall bun@1.4.4\ninstall node@22.23.1\nremove bun@1.4.5\nremove node@22.24.0\n"
	if got := runtimeLog(f); got != want {
		t.Fatal(got)
	}
}

func TestRuntimeSwitchAbortAndRetry(t *testing.T) {
	for _, tc := range []struct{ fail, reason string }{
		{"offline-node", "mise_apply_failed"}, {"invalid-node", "tool_runtime_mismatch"},
		{"error-node", "mise_apply_failed"}, {"block-selection-node", "selection_write_failed"},
	} {
		t.Run(tc.fail, func(t *testing.T) {
			f, _ := switchFixture(t)
			flag := filepath.Join(f.p.Home, tc.fail)
			write(t, flag, "", 0600)
			q := Request{Action: "setup", Yes: true}
			r := f.do(q)
			if r.State != "partial" || find(t, r, selectionID).Reason != tc.reason {
				t.Fatalf("%+v", r)
			}
			checkRuntimes(f, "1.4.4", "22.23.1")
			if _, err := os.Lstat(pendingPath(f.p)); !os.IsNotExist(err) {
				t.Fatal("rolled-back switch left pending state", err)
			}
			if err := os.Remove(flag); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(filepath.Dir(selectionPath(f.p)), 0700); err != nil {
				t.Fatal(err)
			}
			if r = f.do(q); r.State != "ok" {
				t.Fatalf("%+v", r)
			}
			checkRuntimes(f, "1.4.5", "22.24.0")
		})
	}
}

func TestRuntimeSwitchCleanupRetry(t *testing.T) {
	f, _ := switchFixture(t)
	flag := filepath.Join(f.p.Home, "hold-node@22.23.1")
	write(t, flag, "", 0600)
	q := Request{Action: "setup", Yes: true}
	if r := f.do(q); r.State != "partial" || find(t, r, "tool:node").Reason != "version_cleanup_pending" {
		t.Fatal(r)
	}
	var out bytes.Buffer
	if code, err := RunTool(t.Context(), f.p, "node", []string{"--version"}, nil, &out, &out); err != nil || code != 0 || out.String() != "22.24.0\n" {
		t.Fatal("committed runtime unavailable", code, err, out.String())
	}
	unrelated := filepath.Join(f.p.Home, ".nvm/versions/node/v20.0.0/bin/node")
	write(t, unrelated, "foreign", 0700)
	if _, err := RunTool(t.Context(), f.p, "node", nil, nil, &out, &out); err == nil {
		t.Fatal("ignored third installation")
	}
	if err := os.Remove(unrelated); err != nil {
		t.Fatal(err)
	}
	plan := f.do(Request{Action: "plan"})
	if find(t, plan, "tool:bun").Action != "noop" || find(t, plan, "tool:node").Action != "cleanup" {
		t.Fatal(plan)
	}
	before := runtimeLog(f)
	if err := os.Remove(flag); err != nil {
		t.Fatal(err)
	}
	q.PlanID = plan.PlanID
	if r := f.do(q); r.State != "ok" || runtimeLog(f) != before+"remove node@22.23.1\n" {
		t.Fatalf("%+v\n%s", r, runtimeLog(f))
	}
	checkRuntimes(f, "1.4.5", "22.24.0")
}

func TestRuntimeSwitchForeignPathsAndExtraPackages(t *testing.T) {
	for _, variant := range []string{"nvm", "manual-link", "bundle", "global-library", "global-bin", "second-mise", "untracked-target", "no-selection"} {
		t.Run(variant, func(t *testing.T) {
			f, _ := switchFixture(t)
			p := f.do(Request{Action: "plan"})
			h := f.p.Home
			root := filepath.Join(h, ".local/share/mise/installs/node")
			bin := filepath.Join(h, ".local/bin")
			before := runtimeLog(f)
			switch variant {
			case "nvm":
				write(t, filepath.Join(h, ".nvm/versions/node/v20.0.0/bin/node"), "foreign", 0700)
			case "manual-link":
				alt := filepath.Join(h, "alias")
				if err := os.Symlink(filepath.Join(root, "22.23.1/bin/node"), alt); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(filepath.Join(bin, "node")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(alt, filepath.Join(bin, "node")); err != nil {
					t.Fatal(err)
				}
			case "bundle":
				if err := os.Remove(filepath.Join(bin, "npm")); err != nil {
					t.Fatal(err)
				}
				write(t, filepath.Join(bin, "npm"), "foreign", 0700)
			case "global-library":
				write(t, filepath.Join(root, "22.23.1/lib/node_modules/tool/package.json"), "{}", 0600)
			case "global-bin":
				write(t, filepath.Join(root, "22.23.1/bin/extra"), "foreign", 0700)
			case "second-mise":
				write(t, filepath.Join(root, "22.24.0/bin/node"), "#!/bin/sh\necho 22.24.0\n", 0700)
			case "untracked-target":
				write(t, filepath.Join(root, "22.24.0/unrelated"), "foreign", 0600)
			case "no-selection":
				if err := os.Remove(selectionPath(f.p)); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Execute(t.Context(), f.p, Request{Action: "setup", Yes: true, PlanID: p.PlanID}); err == nil {
				t.Fatal("accepted stale plan")
			}
			r := f.do(Request{Action: "setup", Yes: true})
			item := find(t, r, "tool:node")
			if r.State != "partial" || item.State != "blocked" || runtimeLog(f) != before {
				t.Fatalf("%+v\n%s", r, runtimeLog(f))
			}
			if strings.HasPrefix(variant, "global-") && (item.Reason != "global_packages_present" || item.Conflict == nil || !strings.Contains(item.Conflict.Prompt, "reason=global_packages_present")) {
				t.Fatal(item)
			}
		})
	}
}
func TestRuntimeSwitchFeatureLinks(t *testing.T) {
	f, _ := switchFixture(t)
	f.file("dk.toml", "schema=1\n[features.sample]\nmode='manage'\nversion='1.0.0'\n")
	f.manifest("sample", "1.0.0", "#!/bin/sh\nnode --version\n", `[{"tool":"node","phase":"run","version":"22"}]`)
	lockRuntimes(f, "1.4.4", "22.23.1")
	setup := Request{Action: "setup", Yes: true}
	if r := f.do(setup); r.State != "ok" {
		t.Fatal(r)
	}
	next := lockRuntimes(f, "1.4.5", "22.24.0")
	f.file("dk.toml", "schema=1\n")
	f.save()
	before := runtimeLog(f)
	if r := f.do(setup); find(t, r, "tool:node").Reason != "runtime_in_use:sample" || before != runtimeLog(f) {
		t.Fatal(r)
	}
	setup.Revision = next
	if r := f.do(setup); r.State != "ok" || find(t, r, "feature:sample").Action != "link" {
		t.Fatal(r)
	}
	var out bytes.Buffer
	if code, err := Dispatch(t.Context(), f.p, "sample", nil, nil, &out, &out); err != nil || code != 0 || out.String() != "22.24.0\n" {
		t.Fatal(code, err, out.String())
	}
	checkRuntimes(f, "1.4.5", "22.24.0")
}

// Leave the same durable state as an interrupted setup without sending
// process signals or changing any real runtime on this host.
func interruptedSwitch(t *testing.T, f *fixture, phase string) {
	t.Helper()
	ctx := t.Context()
	b, err := ReadBinding(f.p)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := OpenSnapshot(ctx, f.p, b, "")
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	settings, err := Load(snap)
	if err != nil {
		t.Fatal(err)
	}
	l := local{paths: f.p, snap: snap, cfg: settings, work: t.TempDir()}
	r, err := l.plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	j := journal{State: "running", Machine: r.Machine, Revision: r.Revision, PlanID: r.PlanID}
	dir, err := fileParent(f.p.Home, filepath.Join(f.p.Home, ".local/bin/bun"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	for _, id := range sortedKeys(l.switches) {
		u, v := l.units[id], l.switches[id]
		if phase == "before-receipt" {
			if err = l.saveSwitch(j, id, v); err != nil {
				t.Fatal(err)
			}
			if err = u.client.Apply(ctx, "tools"); err != nil {
				t.Fatal(err)
			}
			return
		}
		if reason := l.prepareSwitch(ctx, u, v, j); reason != "" {
			t.Fatal(reason)
		}
		if phase == "mixed-links" {
			old, next := l.distribution(u.key, v.From), l.distribution(u.key, v.To)
			if err = publishLink(dir, "bunx", commandIn(old, "bunx"), commandIn(next, "bunx")); err != nil {
				t.Fatal(err)
			}
			return
		}
		if reason := l.publishSwitch(ctx, dir, u.key, v); reason != "" {
			t.Fatal(reason)
		}
	}
	if phase == "committed" {
		if sel := l.selectTools(t.Context(), find(t, r, selectionID)); sel.State != "ready" {
			t.Fatal(sel)
		}
	}
}

func TestRuntimeSwitchResume(t *testing.T) {
	for _, phase := range []string{"before-receipt", "mixed-links", "before-commit", "committed"} {
		t.Run(phase, func(t *testing.T) {
			f, _ := switchFixture(t)
			interruptedSwitch(t, f, phase)
			before := runtimeLog(f)
			plan := f.do(Request{Action: "plan"})
			if plan.State != "changes" || runtimeLog(f) != before {
				t.Fatal(plan)
			}
			r := f.do(Request{Action: "setup", Yes: true, PlanID: plan.PlanID})
			if r.State != "ok" {
				t.Fatal(r)
			}
			if log := runtimeLog(f); strings.Count(log, "install bun@1.4.5\n") != 1 || strings.Count(log, "install node@22.24.0\n") != 1 {
				t.Fatal(log)
			}
			checkRuntimes(f, "1.4.5", "22.24.0")
		})
	}
}

func TestRuntimeSwitchProtectsReplacedFilesAfterInterruption(t *testing.T) {
	f, _ := switchFixture(t)
	interruptedSwitch(t, f, "committed")
	before := runtimeLog(f)
	old := filepath.Join(f.p.Home, ".local/share/mise/installs/bun/1.4.4/bin/bun")
	write(t, old, "user replacement", 0700)
	r := f.do(Request{Action: "setup", Yes: true})
	if find(t, r, "tool:bun").Reason != "selected_installation_changed" || before != runtimeLog(f) {
		t.Fatal(r)
	}
	if data, _ := os.ReadFile(old); string(data) != "user replacement" {
		t.Fatal("removed edited release")
	}
}
