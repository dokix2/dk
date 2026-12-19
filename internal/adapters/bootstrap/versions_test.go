package bootstrap

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dokix2/dk/internal/adapters/mise"
)

func TestOfficialReleaseMustMatchPlatformAndDigest(t *testing.T) {
	asset := mise.ReleaseName(mise.Version)
	digest := strings.Repeat("a", 64)
	good := fmt.Sprintf(`{"tag_name":"v%s","assets":[{"name":%q,"digest":"sha256:%s"}]}`, mise.Version, asset, digest)
	release, err := parseRelease(strings.NewReader(good), "mise", mise.Version)
	if err != nil || release.Version != mise.Version || release.SHA256 != digest {
		t.Fatal(release, err)
	}
	for _, bad := range []string{
		strings.Replace(good, asset, "wrong-platform", 1),
		strings.Replace(good, "sha256:", "", 1),
		strings.Replace(good, digest, "zzzz", 1),
		strings.Replace(good, "{", `{"draft":true,`, 1),
		strings.Replace(good, "{", `{"prerelease":true,`, 1),
		strings.Replace(good, "v"+mise.Version, "v"+mise.Version+"-rc.1", 1),
		good + strings.Repeat(" ", 2<<20), "{",
	} {
		if _, err := parseRelease(strings.NewReader(bad), "mise", ""); err == nil {
			t.Fatal("invalid metadata accepted")
		}
	}
	if _, err := parseRelease(strings.NewReader(good), "mise", "2027.1.1"); err == nil {
		t.Fatal("different release accepted")
	}
	brew, err := parseRelease(strings.NewReader(`{"tag_name":"7.0.21"}`), "brew", "")
	if err != nil || brew.Version != "7.0.21" || brew.SHA256 != "" {
		t.Fatal(brew, err)
	}
}
