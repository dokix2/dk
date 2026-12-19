package githubcli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixture = `{"id":91,"tag_name":"v1.2.3","draft":false,"prerelease":false,"assets":[{"id":31,"name":"dk-test","state":"uploaded","size":5,"digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}]}`

func TestReleaseMetadata(t *testing.T) {
	parse := func(s string) error {
		_, err := parseRelease([]byte(s), "github:project/cli", "1.2.3", "dk-test")
		return err
	}
	if e := parse(fixture); e != nil {
		t.Fatal(e)
	}
	for _, change := range [][2]string{
		{`"draft":false`, `"draft":true`}, {`"draft":false,`, ""}, {`"prerelease":false`, `"prerelease":true`},
		{"v1.2.3", "v1.2.30"}, {"v1.2.3", "v1.2.3-rc.1"}, {"v1.2.3", "1.2.3"}, {"dk-test", "dk-x"},
		{"uploaded", "new"}, {"sha256", "md5"}, {"31", "0"}, {"91", "-1"}, {`"size":5`, `"size":0`},
		{`}]}`, `},{"id":88,"name":"dk-test"}]}`},
	} {
		if err := parse(strings.Replace(fixture, change[0], change[1], 1)); err == nil {
			t.Fatal(change)
		}
	}
}

func TestReleaseReadsByID(t *testing.T) {
	dir := t.TempDir()
	gh := filepath.Join(dir, "fake-gh")
	script := fmt.Sprintf(`#!/bin/sh
test "$GH_HOST" = github.com && test "$GH_PROMPT_DISABLED" = 1 && test -z "$GH_DEBUG" || exit 1
case "$*" in
 "api --hostname github.com --method GET -H Accept: application/vnd.github+json repos/team/cli/releases/latest"|"api --hostname github.com --method GET -H Accept: application/vnd.github+json repos/team/cli/releases/tags/v1.2.3") echo '%s';;
 "api --hostname github.com --method GET -H Accept: application/octet-stream repos/team/cli/releases/assets/31") printf 'A\000BCD';;
 *) echo PRIVATE-DIAGNOSTIC >&2; exit 9;;
esac
`, fixture)
	if err := os.WriteFile(gh, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_DEBUG", "api")
	t.Setenv("GH_HOST", "other.example")
	c := Releases{Home: dir, lookup: func(home, name string) string {
		if home != dir || name != "gh" {
			t.Fatal(home, name)
		}
		return gh
	}}
	for _, v := range []string{"", "1.2.3"} {
		r, e := c.Resolve(t.Context(), "github:Team/CLI", v, "dk-test")
		if e != nil || r.Version != "1.2.3" || r.Source != "github:team/cli" || r.AssetID != 31 || r.ReleaseID != 91 || r.Size != 5 {
			t.Fatal(r, e)
		}
		var b bytes.Buffer
		if e = c.Fetch(t.Context(), r.Source, r.AssetID, &b); e != nil || b.String() != "A\x00BCD" {
			t.Fatal(b.String(), e)
		}
	}
	for _, source := range []string{"github:../cli", "github:x/cli/something", "github:team/cli#secret", "file:///a"} {
		if _, e := c.Resolve(t.Context(), source, "", "dk-test"); e == nil {
			t.Fatal(source)
		}
		if e := c.Fetch(t.Context(), source, 31, &bytes.Buffer{}); e == nil {
			t.Fatal(source)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if e := c.Fetch(ctx, "github:team/cli", 31, &bytes.Buffer{}); e == nil {
		t.Fatal("canceled fetch")
	}
	if e := c.Fetch(t.Context(), "github:team/cli", 99, &bytes.Buffer{}); e == nil || strings.Contains(e.Error(), "PRIVATE") {
		t.Fatal(e)
	}
	if _, e := c.Resolve(t.Context(), "github:team/cli", "1.2.4", "dk-test"); e == nil || strings.Contains(e.Error(), "PRIVATE") {
		t.Fatal(e)
	}
}
