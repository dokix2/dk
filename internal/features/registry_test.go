package features

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/coretools"
)

func checked(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testRegistry(t *testing.T) Registry {
	return Registry{Root: filepath.Join(t.TempDir(), "features")}
}

func manifest(id, version, source, body string) Manifest {
	return Manifest{
		ID: id, Version: version, Protocol: Protocol,
		Platforms: map[string]Artifact{platform: {Source: source, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(body)))}},
		Requires:  []Requirement{{Tool: "git", Phase: "setup"}},
	}
}

func saveManifest(t *testing.T, path string, m Manifest) {
	t.Helper()
	b, err := json.Marshal(m)
	checked(t, err)
	checked(t, os.WriteFile(path, b, 0600))
}

func newPlan(t *testing.T, r Registry, m Manifest) Plan {
	t.Helper()
	path := filepath.Join(t.TempDir(), "manifest.json")
	saveManifest(t, path, m)
	p, err := r.Plan(path, m.ID, m.Version)
	checked(t, err)
	return p
}

func local(t *testing.T, r Registry, id, version, body string) Plan {
	t.Helper()
	p := newPlan(t, r, manifest(id, version, "dk-"+id, body))
	checked(t, os.WriteFile(filepath.Join(filepath.Dir(p.ManifestPath), p.Source), []byte(body), 0600))
	return p
}

func install(t *testing.T, r Registry, p Plan) Status {
	t.Helper()
	got, err := r.Install(t.Context(), p)
	checked(t, err)
	if !got.Installed || !filepath.IsAbs(got.Path) || got.Version != p.Version || got.SHA256 != p.SHA256 {
		t.Fatalf("invalid status: %+v", got)
	}
	return got
}

func TestRegistryLifecycle(t *testing.T) {
	r := testRegistry(t)
	if status, err := r.Inspect("sample"); err != nil || status.Installed || status.ID != "sample" {
		t.Fatalf("expected not installed, got %+v %v", status, err)
	}
	if items, err := r.List(); err != nil || len(items) != 0 {
		t.Fatalf("empty registry: %v %v", items, err)
	}
	if code, err := r.Run(t.Context(), "sample", nil, nil, nil, nil, nil); code == 0 || !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("missing run: %v %v", code, err)
	}
	const body = `#!/bin/sh
read -r line
printf '%s/%s/%s/%s' "$MARK" "$1" "$2" "$line"
printf 'diagnostic' >&2
exit 17
`
	p := local(t, r, "sample", "v1.0.0", body)
	if !p.Changed || len(p.Requires) != 1 {
		t.Fatal(p)
	}
	if _, err := os.Stat(r.Root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only check created root: %v", err)
	}
	v1 := install(t, r, p)
	var out, stderr bytes.Buffer
	code, err := r.Run(t.Context(), "sample", []string{"a b", "$SECRET*"}, []string{"MARK=value"}, strings.NewReader("from stdin\n"), &out, &stderr)
	checked(t, err)
	if code != 17 || out.String() != "value/a b/$SECRET*/from stdin" || stderr.String() != "diagnostic" {
		t.Fatalf("child: %d %q %q", code, &out, &stderr)
	}

	// An already installed pinned release is usable offline.
	checked(t, os.Remove(filepath.Join(filepath.Dir(p.ManifestPath), p.Source)))
	current, err := r.Plan(p.ManifestPath, p.ID, p.Version)
	checked(t, err)
	if current.Changed || install(t, r, current) != v1 {
		t.Fatal("applying a matching release was not a no-op")
	}
	if _, err = r.Rollback("sample"); err == nil {
		t.Fatal("rolled back without a prior version")
	}
	v2 := install(t, r, local(t, r, "sample", "v2.0.0", "#!/bin/sh\nexit 2\n"))
	if v2.Previous != v1.Version {
		t.Fatal(v2)
	}
	got, err := r.Rollback("sample")
	checked(t, err)
	if got.Version != v1.Version || got.Previous != v2.Version {
		t.Fatal(got)
	}
	got, err = r.Rollback("sample")
	checked(t, err)
	if got != v2 {
		t.Fatal(got)
	}
	old := filepath.Join(filepath.Dir(v1.Path), "foreign")
	checked(t, os.WriteFile(old, []byte("keep"), 0600))
	v3 := install(t, r, local(t, r, "sample", "v3.0.0", "#!/bin/sh\nexit 3\n"))
	if v3.Previous != v2.Version {
		t.Fatal(v3)
	}
	if _, err = os.Stat(v1.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("older verified copy remains: %v", err)
	}
	_, err = os.Stat(old)
	checked(t, err)
	other := install(t, r, local(t, r, "example", "0.1.0", "#!/bin/sh\nexit 0\n"))
	items, err := r.List()
	checked(t, err)
	if len(items) != 2 || items[0] != other || items[1] != v3 {
		t.Fatalf("unexpected list: %+v", items)
	}
	checked(t, os.WriteFile(v3.Path, []byte("edited"), 0700))
	items, err = r.List()
	if !errors.Is(err, ErrIntegrity) || len(items) != 1 || items[0] != other {
		t.Fatalf("partial list: %v %v", items, err)
	}
	if _, err = r.Run(t.Context(), "sample", nil, nil, nil, nil, nil); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("ran damaged active binary: %v", err)
	}
}

func TestManifestValidation(t *testing.T) {
	r := testRegistry(t)
	path := filepath.Join(t.TempDir(), "manifest.json")
	check := func(m Manifest, want error) {
		t.Helper()
		saveManifest(t, path, m)
		_, err := r.Plan(path, "sample", "1.0.0")
		if !errors.Is(err, want) {
			t.Fatalf("manifest error %v, want %v", err, want)
		}
	}
	for _, invalid := range []string{"../bin", "x/../../escape", "/bin/sh", "dir\\..\\prog", "http://example.org", "https://token@host/release", "https://host/release?token=s", "data:abc", "file:///bin/sh", "."} {
		check(manifest("sample", "1.0.0", invalid, "x"), ErrIntegrity)
	}
	check(manifest("other", "1.0.0", "prog", "x"), ErrConflict)
	check(manifest("sample", "2.0.0", "prog", "x"), ErrConflict)
	m := manifest("sample", "1.0.0", "prog", "x")
	m.Protocol = 2
	check(m, ErrUnsupported)
	m.Protocol = Protocol
	delete(m.Platforms, platform)
	check(m, ErrUnsupported)
	m.Platforms[platform] = Artifact{Source: "prog", SHA256: "short"}
	check(m, ErrIntegrity)
	for _, bad := range []string{"", "Invalid", "../path", "/abs", "--x", "a/b", ".", "a b"} {
		if _, err := r.Inspect(bad); err == nil {
			t.Fatalf("accepted unsafe id %q", bad)
		}
	}
	for _, bad := range []string{"", "latest", "v2", "../1.2.3", "1/2/3", "1.2.3/../../escape"} {
		if _, err := r.Plan(path, "sample", bad); err == nil {
			t.Fatalf("accepted unsafe version %q", bad)
		}
	}
	for _, bad := range []string{`{"extra":true}`, `{}{}`, strings.Repeat(" ", maxMetadata+1)} {
		checked(t, os.WriteFile(path, []byte(bad), 0600))
		if _, err := r.Plan(path, "sample", "1.0.0"); !errors.Is(err, ErrIntegrity) {
			t.Fatalf("accepted invalid manifest: %v", err)
		}
	}
	if _, err := os.Stat(r.Root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("validation wrote registry files")
	}
}

func TestFailedInstallPreservesActivation(t *testing.T) {
	r := testRegistry(t)
	const body = "#!/bin/sh\nexit 0\n"
	old := install(t, r, local(t, r, "sample", "1.0.0", body))
	path := filepath.Join(t.TempDir(), "manifest.json")
	saveManifest(t, path, manifest("sample", "1.0.0", "other", "changed"))
	if _, err := r.Plan(path, "sample", "1.0.0"); !errors.Is(err, ErrConflict) {
		t.Fatalf("same version republished: %v", err)
	}

	p := local(t, r, "sample", "2.0.0", body)
	p.Source = "evil"
	if _, err := r.Install(t.Context(), p); !errors.Is(err, ErrStalePlan) {
		t.Fatalf("mutated plan: %v", err)
	}
	p = local(t, r, "sample", "2.0.0", body)
	saveManifest(t, p.ManifestPath, manifest(p.ID, p.Version, p.Source, "changed"))
	if _, err := r.Install(t.Context(), p); !errors.Is(err, ErrStalePlan) {
		t.Fatalf("changed manifest: %v", err)
	}
	p = local(t, r, "sample", "2.0.0", body)
	src := filepath.Join(filepath.Dir(p.ManifestPath), p.Source)
	checked(t, os.WriteFile(src, []byte("wrong contents"), 0600))
	if _, err := r.Install(t.Context(), p); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("wrong digest: %v", err)
	}
	if got, err := r.Inspect(p.ID); err != nil || got != old {
		t.Fatalf("prior version changed: %v %v", got, err)
	}
	if files, _ := filepath.Glob(filepath.Join(r.Root, ".stage-*")); len(files) != 0 {
		t.Fatalf("partial files remain: %v", files)
	}
	checked(t, os.WriteFile(src, []byte(body), 0600))
	// Simulate a crash just after staging and before the activation rename.
	checked(t, r.stage(t.Context(), p, release{Version: p.Version, SHA256: p.SHA256}))
	checked(t, os.Remove(src))
	active := install(t, r, p)
	checked(t, os.WriteFile(old.Path, []byte("local change"), 0700))
	if _, err := r.Rollback("sample"); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("accepted tampered rollback: %v", err)
	}
	if got, err := r.Inspect(p.ID); err != nil || got != active {
		t.Fatalf("failed rollback: %v %v", got, err)
	}
	install(t, r, local(t, r, p.ID, "3.0.0", body))
	b, err := os.ReadFile(old.Path)
	checked(t, err)
	if string(b) != "local change" {
		t.Fatal("removed unowned edits")
	}
}

func TestUnsafeRegistryEntries(t *testing.T) {
	for _, entry := range []string{"", ".sample.lock", "sample", "sample/active.json", "sample/1.0.0", "sample/1.0.0/dk-sample"} {
		t.Run("symlink_"+entry, func(t *testing.T) {
			r := testRegistry(t)
			p := local(t, r, "sample", "1.0.0", "#!/bin/sh\nexit 0\n")
			path := filepath.Join(r.Root, entry)
			checked(t, os.MkdirAll(filepath.Dir(path), 0700))
			external := t.TempDir()
			checked(t, os.Symlink(external, path))
			if _, err := r.Install(t.Context(), p); !errors.Is(err, ErrConflict) {
				t.Fatalf("expected symlink rejection for %q: %v", entry, err)
			}
			files, err := os.ReadDir(external)
			checked(t, err)
			if len(files) != 0 {
				t.Fatal("wrote through symlink")
			}
		})
	}
	for _, name := range []string{"artifact", "dir/artifact"} {
		t.Run("source_"+name, func(t *testing.T) {
			r := testRegistry(t)
			body := "not allowed"
			p := newPlan(t, r, manifest("sample", "1.0.0", name, body))
			dir := t.TempDir()
			external := filepath.Join(dir, "artifact")
			checked(t, os.WriteFile(external, []byte(body), 0600))
			if name == "artifact" {
				checked(t, os.Symlink(external, filepath.Join(filepath.Dir(p.ManifestPath), name)))
			} else {
				checked(t, os.Symlink(dir, filepath.Join(filepath.Dir(p.ManifestPath), "dir")))
			}
			if _, err := r.Install(t.Context(), p); err == nil {
				t.Fatal("accepted source outside release directory")
			}
		})
	}
}

func TestHTTPSAndInterruptedTransfers(t *testing.T) {
	r := testRegistry(t)
	var requests atomic.Int32
	started := make(chan struct{})
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		switch req.URL.Path {
		case "/start":
			http.Redirect(w, req, "/artifact?signed", http.StatusFound)
		case "/artifact":
			_, _ = io.WriteString(w, "#!/bin/sh\nexit 0\n")
		case "/insecure":
			http.Redirect(w, req, "http://example.invalid/?secret", http.StatusFound)
		case "/wait":
			close(started)
			<-req.Context().Done()
		default:
			http.Error(w, "secret", http.StatusForbidden)
		}
	}))
	defer s.Close()
	r.Transports = Transports{HTTPS{Client: s.Client()}, LocalFiles{}}
	const body = "#!/bin/sh\nexit 0\n"
	newRemote := func(ver, path string) Plan {
		return newPlan(t, r, manifest("sample", ver, s.URL+path, body))
	}
	p := newRemote("1.0.0", "/start")
	if requests.Load() != 0 {
		t.Fatal("read-only planning made a network request")
	}
	old := install(t, r, p)
	if requests.Load() != 2 {
		t.Fatalf("unexpected request count: %d", requests.Load())
	}
	for _, path := range []string{"/insecure", "/forbidden"} {
		if _, err := r.Install(t.Context(), newRemote("2.0.0", path)); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("expected sanitized failure: %v", err)
		}
	}
	p = newRemote("2.0.0", "/wait")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := r.Install(ctx, p); done <- err }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := r.Install(t.Context(), p); !errors.Is(err, config.ErrLocked) {
		t.Fatalf("concurrent install: %v", err)
	}
	if got, err := r.Inspect("sample"); err != nil || got != old {
		t.Fatalf("old version not available during install: %v %v", got, err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
	if got, err := r.Inspect("sample"); err != nil || got != old {
		t.Fatalf("cancellation lost old version: %v %v", got, err)
	}
}

func TestRunCancellation(t *testing.T) {
	r := testRegistry(t)
	marker := filepath.Join(t.TempDir(), "marker")
	old := install(t, r, local(t, r, "sample", "1.0.0", "#!/bin/sh\necho ready > \"$1\"\nsleep 20\n"))
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := r.Run(ctx, "sample", []string{marker}, nil, nil, io.Discard, io.Discard)
		done <- err
	}()
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	install(t, r, local(t, r, "sample", "2.0.0", "#!/bin/sh\nexit 0\n"))
	install(t, r, local(t, r, "sample", "3.0.0", "#!/bin/sh\nkill -TERM $$\n"))
	_, err := os.Stat(old.Path)
	checked(t, err)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("process group still running")
	}
	code, err := r.Run(t.Context(), "sample", nil, nil, nil, nil, nil)
	checked(t, err)
	if code != 128+int(syscall.SIGTERM) {
		t.Fatalf("wrong signal status: %d", code)
	}
}

func TestGitHubRelease(t *testing.T) {
	// Never resolve the workstation's gh, even when its Homebrew path
	// would normally take precedence over a custom PATH.
	saved := coretools.Native
	t.Cleanup(func() { coretools.Native = saved })
	coretools.Native.Brew = t.TempDir()
	coretools.Native.AlternateBrew = t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	r := testRegistry(t)
	bin := t.TempDir()
	marker := filepath.Join(bin, "request")
	t.Setenv("PATH", bin)
	t.Setenv("FEATURE_TEST_MARKER", marker)
	t.Setenv("GH_FORCE_TTY", "true")
	const gh = `#!/bin/sh
[ "$GH_PROMPT_DISABLED" = 1 ] && [ -z "$GH_FORCE_TTY" ] || exit 4
printf '%s\n' "$@" > "$FEATURE_TEST_MARKER"
[ "$7" = "download-fail" ] && { printf 'private secret details' >&2; exit 1; }
printf '#!/bin/sh\nexit 3\n'`
	checked(t, os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0700))
	const source = "github-release:owner/repo/sample-v1.2.3/dk-sample_v1.2.3_darwin_arm64"
	p := newPlan(t, r, manifest("sample", "1.2.3", source, "#!/bin/sh\nexit 3\n"))
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("plan executed gh")
	}
	a := install(t, r, p)
	b, err := os.ReadFile(marker)
	checked(t, err)
	if string(b) != "release\ndownload\nsample-v1.2.3\n--repo\ngithub.com/owner/repo\n--pattern\ndk-sample_v1.2.3_darwin_arm64\n--output\n-\n" {
		t.Fatalf("unexpected arguments: %q", b)
	}
	p = newPlan(t, r, manifest("sample", "1.3.0", "github-release:owner/repo/v1.3.0/download-fail", "body"))
	if _, err := r.Install(t.Context(), p); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("expected redacted download failure, got %v", err)
	}
	got, err := r.Inspect("sample")
	checked(t, err)
	if got != a {
		t.Fatal("failed update changed active version")
	}
	for _, u := range []string{"github-release:owner/repo/v1/*.tar", "github-release:foo/bar/-TAG/file", "github-release:host/owner/repo/v1/file", "github-release:owner/repo/v1/../file", "github-release:owner/repo/v1/$(cmd)"} {
		if validSource(u) {
			t.Fatalf("unsafe gh reference accepted: %q", u)
		}
	}
}

func TestVersionPins(t *testing.T) {
	for _, s := range []string{"0.0.0", "v1.2.3", "100.2.0-alpha.1", "v1.2.3-rc.1+build.12", "1.0.0+darwin-arm64"} {
		if !ValidVersion(s) {
			t.Errorf("rejected %q", s)
		}
	}
	for _, s := range []string{"v01.2.3", "1.02.03", "1.2.3-01", "1.2.3+foo..bar", "1.0.0-.alpha", "^1.2.3", "latest", "../1.2.3"} {
		if ValidVersion(s) {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestRunPreparedUsesPinnedRelease(t *testing.T) {
	r := testRegistry(t)
	v1 := install(t, r, local(t, r, "sample", "0.1.0", "#!/bin/sh\nprintf '%s' \"$RELEASE\"\n"))
	v2 := local(t, r, "sample", "0.2.0", "#!/bin/sh\nexit 2\n")
	var buf bytes.Buffer
	code, err := r.RunPrepared(t.Context(), "sample", nil, func(s Status) ([]string, error) {
		if s != v1 {
			t.Fatalf("expected selected release %v, got %v", v1, s)
		}
		install(t, r, v2)
		return []string{"RELEASE=" + s.Version}, nil
	}, nil, &buf, nil)
	checked(t, err)
	if code != 0 || buf.String() != v1.Version {
		t.Fatalf("version changed mid-call: %d, %q", code, &buf)
	}
	if code, err = r.Run(t.Context(), "sample", nil, nil, nil, nil, nil); code != 2 || err != nil {
		t.Fatalf("did not activate newer release: %d %v", code, err)
	}
	if _, err = r.RunPrepared(t.Context(), "sample", nil, func(s Status) ([]string, error) {
		return nil, ErrStalePlan
	}, nil, nil, nil); !errors.Is(err, ErrStalePlan) {
		t.Fatalf("did not propagate environment error: %v", err)
	}
}

func TestManifestChangedMidTransfer(t *testing.T) {
	r := testRegistry(t)
	old := install(t, r, local(t, r, "sample", "1.0.0", "#!/bin/sh\nexit 0\n"))
	const body = "#!/bin/sh\nexit 2\n"
	started, release := make(chan struct{}), make(chan struct{})
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		close(started)
		select {
		case <-release:
			_, _ = io.WriteString(w, body)
		case <-req.Context().Done():
		}
	}))
	defer s.Close()
	r.Transports = Transports{HTTPS{Client: s.Client()}, LocalFiles{}}
	p := newPlan(t, r, manifest("sample", "2.0.0", s.URL, body))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := r.Install(ctx, p); done <- err }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	saveManifest(t, p.ManifestPath, manifest("sample", "2.0.0", "different", "changed"))
	close(release)
	if err := <-done; !errors.Is(err, ErrStalePlan) {
		t.Fatalf("activated stale download: %v", err)
	}
	if got, err := r.Inspect("sample"); err != nil || got != old {
		t.Fatalf("stale plan changed active release: %+v %v", got, err)
	}
	install(t, r, local(t, r, "sample", "2.0.0", "#!/bin/sh\nexit 1\n"))
}

func TestRollbackRejectsUntrustedMetadata(t *testing.T) {
	for _, kind := range []string{"id", "active version", "previous version", "redirect", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			r := testRegistry(t)
			const body = "#!/bin/sh\nexit 0\n"
			v1 := install(t, r, local(t, r, "sample", "1.0.0", body))
			install(t, r, local(t, r, "sample", "1.0.1", body))
			dir := filepath.Join(r.Root, "sample")
			path := filepath.Join(dir, "active.json")
			a, err := r.readActivation("sample")
			checked(t, err)
			switch kind {
			case "id":
				a.ID = "../example"
			case "active version":
				a.Active.Version = "../../example"
			case "previous version":
				a.Previous.Version = "../../example"
			case "symlink":
				target := filepath.Join(t.TempDir(), "external")
				checked(t, os.Rename(filepath.Dir(v1.Path), target))
				checked(t, os.Symlink(target, filepath.Dir(v1.Path)))
			}
			if kind == "redirect" {
				checked(t, config.WriteJSON(path, struct {
					activation
					Path string `json:"path"`
				}{a, "/usr/bin/false"}))
			} else {
				checked(t, config.WriteJSON(path, a))
			}
			before, err := os.ReadFile(path)
			checked(t, err)
			if _, err := r.Rollback("sample"); err == nil {
				t.Fatal("untrusted rollback accepted")
			}
			after, err := os.ReadFile(path)
			checked(t, err)
			if !bytes.Equal(before, after) {
				t.Fatal("rejected rollback changed metadata")
			}
		})
	}
}

func TestUnownedDestination(t *testing.T) {
	r := testRegistry(t)
	const body = "#!/bin/sh\nexit 0\n"
	p := local(t, r, "sample", "1.0.0", body)
	dir := filepath.Join(r.Root, p.ID, p.Version)
	checked(t, os.MkdirAll(dir, 0700))
	path := filepath.Join(dir, "dk-sample")
	checked(t, os.WriteFile(path, []byte(body), 0700))
	if _, err := r.Plan(p.ManifestPath, p.ID, p.Version); !errors.Is(err, ErrConflict) {
		t.Fatalf("unowned executable accepted: %v", err)
	}
	if _, err := r.Install(t.Context(), p); !errors.Is(err, ErrConflict) {
		t.Fatalf("adopted unowned executable: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.Root, p.ID, "active.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("activated unowned binary")
	}
}

func TestRegistryProtectsExistingDirectoriesAndLinks(t *testing.T) {
	for _, component := range []string{".", "sample", "sample/1.0.0", "sample/active.json", "sample/1.0.0/receipt.json", "sample/1.0.0/dk-sample", ".sample.lock"} {
		t.Run(component, func(t *testing.T) {
			r := testRegistry(t)
			old := install(t, r, local(t, r, "sample", "1.0.0", "first"))
			next := local(t, r, "sample", "1.1.0", "next")
			path := filepath.Join(r.Root, component)
			st, err := os.Stat(path)
			checked(t, err)
			if st.IsDir() {
				checked(t, os.Chmod(path, 0755))
			} else {
				checked(t, os.Link(path, filepath.Join(t.TempDir(), "other")))
			}
			before, err := os.Stat(path)
			checked(t, err)
			if _, err := r.Install(t.Context(), next); !errors.Is(err, ErrConflict) {
				t.Fatalf("accepted a shared registry entry: %v", err)
			}
			if err := r.Remove(old); !errors.Is(err, ErrConflict) {
				t.Fatalf("removed a shared registry entry: %v", err)
			}
			after, err := os.Stat(path)
			checked(t, err)
			if !os.SameFile(before, after) || before.Mode() != after.Mode() {
				t.Fatal("changed an existing registry entry")
			}
		})
	}
}

func TestRollbackPreservesChangeDuringPreparation(t *testing.T) {
	r := testRegistry(t)
	install(t, r, local(t, r, "sample", "1.0.0", "first"))
	install(t, r, local(t, r, "sample", "1.1.0", "second"))
	pointer := filepath.Join(r.Root, "sample", "active.json")
	const user = "user data"
	_, err := r.RollbackChecked("sample", func(Status) error {
		return os.WriteFile(pointer, []byte(user), 0600)
	})
	if !errors.Is(err, ErrIntegrity) {
		t.Fatalf("accepted an edited pointer: %v", err)
	}
	b, err := os.ReadFile(pointer)
	checked(t, err)
	if string(b) != user {
		t.Fatal("overwrote an edited activation record")
	}
}
