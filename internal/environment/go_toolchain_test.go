package environment

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pinGo(f *fixture, v string) {
	f.file("mise.lock", fmt.Sprintf("lockfile_version=5\n[[tools.go]]\nversion='%s'\nbackend='core:go'\nspecifiers=['1.26']\n", v))
	f.save()
}

func goEnvironment(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.isolateSystemTools()
	f.file("mise.toml", "[tools]\ngo='1.26'\n")
	pinGo(f, "1.26.11")
	f.bind()
	write(t, filepath.Join(f.bin, "mise"), switchingMise, 0700)
	return f
}

func TestGoAndGofmtSwitchTogether(t *testing.T) {
	f := goEnvironment(t)
	t.Setenv("GOTOOLCHAIN", "go1.25.0")
	cached := filepath.Join(f.p.Home, "go/pkg/mod/golang.org/toolchain@v0.0.1-go1.24.0/bin/go")
	write(t, cached, "private", 0700)
	userTool := filepath.Join(f.p.Home, "go/bin/user-tool")
	write(t, userTool, "keep", 0700)
	setup := Request{Action: "setup", Yes: true}
	verify := func(want string) {
		t.Helper()
		for _, cmd := range []string{"go", "gofmt"} {
			dst, err := os.Readlink(filepath.Join(f.p.Home, ".local/bin", cmd))
			if err != nil || dst != filepath.Join(f.p.Home, ".local/share/mise/installs/go", want, "bin", cmd) {
				t.Fatal(cmd, dst, err)
			}
		}
		var out bytes.Buffer
		if code, err := RunTool(t.Context(), f.p, "go", []string{"version"}, nil, &out, &out); err != nil || code != 0 || !strings.Contains(out.String(), "go"+want+" ") {
			t.Fatal(code, err, out.String())
		}
	}
	for _, action := range []string{"install", "noop", "link", "noop"} {
		if action == "link" {
			if err := os.Remove(filepath.Join(f.p.Home, ".local/bin/gofmt")); err != nil {
				t.Fatal(err)
			}
		}
		r := f.do(setup)
		if r.State != "ok" || find(t, r, "tool:go").Action != action {
			t.Fatal(r)
		}
		verify("1.26.11")
	}
	pinGo(f, "1.26.12")
	offline := filepath.Join(f.p.Home, "offline-go")
	write(t, offline, "", 0600)
	if r := f.do(setup); r.State != "partial" {
		t.Fatal(r)
	}
	verify("1.26.11")
	if err := os.Remove(offline); err != nil {
		t.Fatal(err)
	}
	if r := f.do(setup); r.State != "ok" {
		t.Fatal(r)
	}
	verify("1.26.12")
	if r := f.do(setup); r.State != "ok" || find(t, r, "tool:go").Action != "noop" {
		t.Fatal(r)
	}
	for p, want := range map[string]string{cached: "private", userTool: "keep"} {
		if b, e := os.ReadFile(p); e != nil || string(b) != want {
			t.Fatal(p, e)
		}
	}
	if _, err := os.Stat(filepath.Join(f.p.Home, ".local/share/mise/installs/go/1.26.11")); !os.IsNotExist(err) {
		t.Fatal("old toolchain remains", err)
	}
}

func TestGoConflictsBeforeInstallation(t *testing.T) {
	for _, path := range []string{"Cellar/go/1.26.2/bin/go", "Cellar/go@1.26/1.26.11/bin/gofmt", "goroot/bin/go", ".local/bin/gofmt"} {
		t.Run(path, func(t *testing.T) {
			f := goEnvironment(t)
			t.Setenv("GOROOT", filepath.Join(f.p.Home, "goroot"))
			write(t, filepath.Join(f.p.Home, path), "#!/bin/sh\nexit 9\n", 0700)
			res := f.do(Request{Action: "setup", Yes: true})
			if it := find(t, res, "tool:go"); it.Conflict == nil || it.State != "blocked" {
				t.Fatal(it)
			}
			if _, err := os.Stat(filepath.Join(f.p.Home, "log")); !os.IsNotExist(err) {
				t.Fatal("installed despite conflict")
			}
		})
	}
}
