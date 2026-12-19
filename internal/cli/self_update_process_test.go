package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/environment"
)

// Exercise the actual command and RPC transports. This build-time overlay
// isolates Homebrew discovery even on a Mac with an authenticated gh. No
// test-only config variable or environment override ships in the program.
func TestReleaseUpdateProcess(t *testing.T) {
	if !filepath.IsAbs(os.Getenv("DK_TEST_DK")) {
		t.Skip("set DK_TEST_DK to enable the local binary tests")
	}
	for _, mode := range []string{"authenticated", "public"} {
		t.Run(mode, func(t *testing.T) { releaseUpdateProcess(t, mode) })
	}
}

func releaseUpdateProcess(t *testing.T, mode string) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) {
		t.Helper()
		if e := os.WriteFile(name, data, 0700); e != nil {
			t.Fatal(e)
		}
	}
	file := func(path string) []byte {
		t.Helper()
		b, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	fixture := filepath.Join(dir, "fixture.go")
	write(fixture, []byte(`package main
import (
    "errors"
    "net/http"
    "os"
    "github.com/dokix2/dk/internal/coretools"
)

type releaseHTTP struct{}
func (releaseHTTP) RoundTrip(r *http.Request) (*http.Response, error) {
    home := os.Getenv("HOME")
    if _, err := os.Stat(home+"/anonymous"); err != nil || r.Header.Get("Authorization") != "" {
        return nil, errors.New("unexpected HTTP request")
    }
    var name string
    switch r.URL.String() {
    case "https://api.github.com/repos/example/cli/releases/latest":
        name = "release"
    case "https://api.github.com/repos/example/cli/releases/assets/29":
        name = "asset"
        f, err := os.OpenFile(home+"/fetches", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
        if err != nil { return nil, err }
        f.WriteString("fetch\n")
        f.Close()
    default:
        return nil, errors.New("unexpected release endpoint")
    }
    body, err := os.Open(home+"/"+name)
    if err != nil { return nil, err }
    return &http.Response{StatusCode:200, Body:body, Header:make(http.Header)}, nil
}
func init() {
    http.DefaultTransport = releaseHTTP{}
	home:=os.Getenv("HOME")
	coretools.Native.Brew=home+"/fixture"
	coretools.Native.AlternateBrew=home+"/fixture-alt"
}
`))
	overlay, _ := json.Marshal(map[string]any{"Replace": map[string]string{filepath.Join(root, "cmd/dk/fixture.go"): fixture}})
	cfg := filepath.Join(dir, "overlay.json")
	write(cfg, overlay)
	build := func(name, version string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-mod=readonly", "-buildvcs=false", "-overlay", cfg, "-ldflags", "-X main.version="+version+" -X github.com/dokix2/dk/internal/app.releaseSource=github:example/cli -X github.com/dokix2/dk/internal/app.releaseAccess="+mode, "-o", name, "./cmd/dk")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOWORK=off", "GOTELEMETRY=off")
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(e, string(b))
		}
	}
	bin := filepath.Join(dir, ".local/bin")
	if e := os.MkdirAll(bin, 0700); e != nil {
		t.Fatal(e)
	}
	dst := filepath.Join(bin, "dk")
	asset := filepath.Join(dir, "asset")
	build(dst, "1.0.1")
	build(asset, "1.0.2")
	before := file(dst)
	next := file(asset)
	hash := fmt.Sprintf("%x", sha256.Sum256(next))
	write(filepath.Join(bin, "gh"), []byte(`#!/bin/sh
case "$*" in
 "api --hostname github.com --method GET -H Accept: application/vnd.github+json repos/example/cli/releases/latest") cat "$HOME/release" ;;
 "api --hostname github.com --method GET -H Accept: application/octet-stream repos/example/cli/releases/assets/29")
  echo fetch >> "$HOME/fetches"
  cat "$HOME/asset" ;;
 *) exit 3 ;;
esac
`))
	if mode == "public" {
		write(filepath.Join(dir, "anonymous"), nil)
		write(filepath.Join(bin, "gh"), []byte("#!/bin/sh\nexit 99\n"))
	}
	metadata := func(id int, version string) {
		write(filepath.Join(dir, "release"), []byte(fmt.Sprintf(`{"id":3,"draft":false,"prerelease":false,"tag_name":"v%s","assets":[{"state":"uploaded","name":"dk-%s","id":%d,"size":%d,"digest":"sha256:%s"}]}`, version, environment.Platform, id, len(next), hash)))
	}
	run := func(ok bool, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), dst, args...)
		cmd.Env = []string{"HOME=" + dir, "PATH=" + bin + ":/usr/bin:/bin", "TMPDIR=" + dir}
		cmd.Dir = dir
		b, e := cmd.CombinedOutput()
		if (e == nil) != ok {
			t.Fatal(args, e, string(b))
		}
		return b
	}
	preview := func() environment.SelfUpdateReport {
		t.Helper()
		a := run(true, "core", "update-self", "--json")
		b := run(true, "connect", "--request", `{"jsonrpc":"2.0","method":"core.update_self","id":1}`)
		var cli environment.SelfUpdateReport
		var rpc struct{ Result json.RawMessage }
		if json.Unmarshal(a, &cli) != nil || json.Unmarshal(b, &rpc) != nil || !bytes.Equal(bytes.TrimSpace(a), rpc.Result) || len(cli.PlanID) != 64 {
			t.Fatal(string(a), string(b))
		}
		return cli
	}
	rpcApply := func(plan string) []byte {
		return run(true, "connect", "--request", `{"jsonrpc":"2.0","method":"core.update_self","params":{"approved":true,"plan_id":"`+plan+`"},"id":2}`)
	}
	run(false, "core", "update-self", "--yes")
	run(false, "core", "update-self", "--from", "github:wrong/cli")
	metadata(29, "1.0.2")
	first := preview()
	if first.Action != "replace" || first.Applied || first.Release.SHA256 != hash {
		t.Fatal(first)
	}
	metadata(30, "1.0.2")
	if b := rpcApply(first.PlanID); !bytes.Contains(b, []byte("plan_changed")) {
		t.Fatal(string(b))
	}
	if _, e := os.Stat(filepath.Join(dir, "fetches")); !os.IsNotExist(e) {
		t.Fatal("unexpected fetch")
	}
	metadata(29, "1.0.2")
	write(asset, []byte("incomplete"))
	run(false, "core", "update-self", "--yes", "--plan-id", first.PlanID)
	write(asset, next)
	metadata(29, "1.0.3")
	wrong := preview()
	if b := run(false, "core", "update-self", "--yes", "--plan-id", wrong.PlanID); !strings.Contains(string(b), "version check failed") {
		t.Fatal(string(b))
	}
	if !bytes.Equal(before, file(dst)) {
		t.Fatal("old installation lost")
	}
	metadata(29, "1.0.2")
	if b := rpcApply(first.PlanID); !bytes.Contains(b, []byte(`"applied":true`)) {
		t.Fatal(string(b))
	}
	if !bytes.Equal(next, file(dst)) || string(run(true, "version")) != "1.0.2\n" {
		t.Fatal("failed to activate")
	}
	last := preview()
	if last.Action != "noop" || last.State != "ok" || last.Applied {
		t.Fatal(last)
	}
	st, _ := os.Stat(dst)
	run(true, "core", "update-self", "--yes", "--plan-id", last.PlanID)
	after, _ := os.Stat(dst)
	if !os.SameFile(st, after) || string(file(filepath.Join(dir, "fetches"))) != "fetch\nfetch\nfetch\n" {
		t.Fatal("repeat rewrote or fetched")
	}
	if names, e := os.ReadDir(bin); e != nil || len(names) != 2 {
		t.Fatal(names, e)
	}
}
