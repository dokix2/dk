package bootstrap

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/coretools"
)

const caskInfo = `{"casks":[{"token":"sample-app","tap":"homebrew/cask","installed":null,"version":"2.0","sha256":"abc","artifacts":[{"app":["Sample.app"],"target":"/Applications/Sample.app"},{"binary":["sample"]}]}]}`

func TestAppReleaseValidatesTarget(t *testing.T) {
	valid := []byte(caskInfo)
	if r, err := appRelease(valid, "sample-app", "Sample.app"); err != nil || r.Version != "2.0" || r.SHA256 != "abc" {
		t.Fatal(r, err)
	}
	for _, pair := range [][2]string{
		{"homebrew/cask", "other/cask"}, {"sample-app", "unrelated"}, {"null", `"1.2"`},
		{"Sample.app", "Different.app"}, {"/Applications", "/tmp"}, {`"artifacts"`, `"disabled":true,"artifacts"`},
		{`"app"`, `"pkg"`},
		{`"binary"`, `"pkg"`}, {`"binary"`, `"installer"`},
	} {
		data := []byte(strings.ReplaceAll(caskInfo, pair[0], pair[1]))
		if _, err := appRelease(data, "sample-app", "Sample.app"); err == nil {
			t.Fatal("accepted", string(data))
		}
	}
}

func TestAppReleaseValidatesSinglePackage(t *testing.T) {
	digest := strings.Repeat("ab", 32)
	pkg := `{"pkg":["Sample-2.0-macos.pkg"]}`
	info := `{"casks":[{"token":"sample-app","tap":"homebrew/cask","installed":null,"version":"2.0","sha256":"` + digest +
		`","artifacts":[{"uninstall":[{}]},` + pkg + `,{"zap":[{}]}]}]}`
	read := func(raw string) (AppRelease, error) {
		return appRelease([]byte(raw), "sample-app", "Sample.app")
	}
	if r, err := read(info); err != nil || r.PackageFile != "Sample-2.0-macos.pkg" || r.SHA256 != digest {
		t.Fatal(r, err)
	}
	for _, malformed := range []string{
		`{"pkg":null}`, `{"pkg":[]}`, `{"pkg":["../Sample.pkg"]}`, `{"pkg":["/tmp/Sample.pkg"]}`,
		`{"pkg":["sample.sh"]}`, `{"pkg":["--other.pkg"]}`, `{"pkg":["sample.pkg",{"allow_untrusted":true}]}`,
		pkg + "," + pkg, pkg + `,{"app":["Sample.app"]}`, pkg + `,{"installer":[{}]}`,
		pkg + `,{"postflight":null}`, `{"pkg":["sample.pkg"],"app":["Sample.app"]}`,
	} {
		if _, err := read(strings.Replace(info, pkg, malformed, 1)); err == nil {
			t.Error("accepted", malformed)
		}
	}
	for _, invalid := range []string{"", "no_check", "abcd", strings.Repeat("z", 64)} {
		if _, err := read(strings.Replace(info, digest, invalid, 1)); err == nil {
			t.Error("accepted invalid checksum", invalid)
		}
	}
}

func TestAppInstallerUsesOwnedBrewOnly(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prev := coretools.Native
	t.Cleanup(func() { coretools.Native = prev })
	coretools.Native = coretools.Layout{OS: "darwin", Brew: home, AlternateBrew: home + "/unused", System: "/usr/bin"}
	bin := filepath.Join(home, "bin")
	if err = os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	t.Setenv("HOMEBREW_CASK_OPTS", "--force")
	body := `#!/bin/sh
set -eu
test -z "${HOMEBREW_CASK_OPTS:-}"
test "$HOMEBREW_NO_AUTO_UPDATE" = 1
test "$HOMEBREW_NO_INSTALL_UPGRADE" = 1
case "$*" in
 "info --json=v2 --cask sample-app") echo '` + caskInfo + `';;
 "install --cask sample-app") echo "$*" >> "$HOME/log";;
 *) exit 15;;
esac`
	if err = os.WriteFile(filepath.Join(bin, "brew"), []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	client := Apps{Installer: Installer{Home: home}}
	if _, err = client.Resolve(t.Context(), "sample-app", "Sample.app"); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(home, "log")); !os.IsNotExist(err) {
		t.Fatal("plan installed app")
	}
	for _, token := range []string{"--force", "../sample", "a/b/c", "sample app", "file:/path", "app;ls"} {
		if client.InstallApp(t.Context(), token, "") == nil {
			t.Fatal("invalid cask", token)
		}
	}
	if err = client.InstallApp(t.Context(), "sample-app", ""); err != nil {
		t.Fatal(err)
	}
	if log, e := os.ReadFile(filepath.Join(home, "log")); e != nil || string(log) != "install --cask sample-app\n" {
		t.Fatal(e, string(log))
	}
	t.Setenv("PATH", "/bin:/usr/bin")
	if client.InstallApp(t.Context(), "sample-app", "") == nil {
		t.Fatal("accepted changed path")
	}
}

func TestExistingMacApp(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("uses plutil")
	}
	a := Apps{Installer: Installer{Home: t.TempDir()}, SystemDir: t.TempDir()}
	app := "Example.app"
	makeApp := func(root string) string {
		path := filepath.Join(root, app)
		if err := os.MkdirAll(filepath.Join(path, "Contents/MacOS"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "Contents/Info.plist"), []byte(`<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>org.example.test</string><key>CFBundleExecutable</key><string>Sample</string></dict></plist>`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "Contents/MacOS/Sample"), []byte("never execute"), 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if path, issue := a.Existing(t.Context(), app, "org.example.test"); path != "" || issue != "" {
		t.Fatal(path, issue)
	}
	userApp := makeApp(filepath.Join(a.Home, "Applications"))
	if path, issue := a.Existing(t.Context(), app, "org.example.test"); path != userApp || issue != "" {
		t.Fatal(path, issue)
	}
	if _, issue := a.Existing(t.Context(), app, "org.example.other"); issue != "app_identity_mismatch" {
		t.Fatal(issue)
	}
	sysApp := makeApp(a.SystemDir)
	if _, issue := a.Existing(t.Context(), app, ""); issue != "multiple_app_copies" {
		t.Fatal(issue)
	}
	if err := os.Remove(filepath.Join(sysApp, "Contents/MacOS/Sample")); err != nil {
		t.Fatal(err)
	}
	if _, issue := a.Existing(t.Context(), app, ""); issue != "invalid_app_bundle" {
		t.Fatal(issue)
	}
}

func TestCommandCaskVerifiesBinaryAndRelease(t *testing.T) {
	digest := strings.Repeat("ab", 32)
	binary := `{"binary":["deskctl"],"target":"/fixture/bin/deskctl"}`
	data := `{"casks":[{"token":"desk-cli","tap":"homebrew/cask","version":"2.3.4","installed":null,"sha256":"` + digest + `","artifacts":[` + binary + `,{"generate_completions_from_executable":["deskctl","completion",{}]},{"zap":[{}]}]}]}`
	inspect := func(s string) (AppRelease, error) {
		return commandRelease([]byte(s), "desk-cli", "deskctl", "/fixture")
	}
	if r, err := inspect(data); err != nil || r.Version != "2.3.4" || r.SHA256 != digest || r.PackageFile != "" {
		t.Fatal(r, err)
	}
	for _, pair := range [][2]string{
		{"homebrew/cask", "other/tap"}, {"desk-cli", "substitute"}, {"null", `"2.2"`},
		{digest, "no_check"}, {"2.3.4", "../bin"}, {"2.3.4", ".metadata"},
		{`"artifacts"`, `"disabled":true,"artifacts"`}, {"/fixture/bin/deskctl", "/tmp/deskctl"},
		{`["deskctl"]`, `["different"]`}, {`["deskctl"]`, `["dir/deskctl"]`},
		{binary, `{"pkg":["desk.pkg"]}`}, {binary, binary + "," + binary},
		{binary, binary + `,{"app":["Other.app"]}`}, {binary, binary + `,{"postflight":true}`},
		{binary, binary + `,{"installer":[]}`}, {`"completion"`, `"install"`},
		{`"deskctl","completion"`, `"shell","completion"`},
	} {
		if _, err := inspect(strings.Replace(data, pair[0], pair[1], 1)); err == nil {
			t.Errorf("accepted change %q", pair)
		}
	}
}
