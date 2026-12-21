package mise

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNPMLockIdentity(t *testing.T) {
	const lock = `lockfile_version = 5
[[tools."npm:samplecli"]]
version = "1.2.3"
backend = "npm:samplecli"
specifiers = ["1"]
aube = {path=".mise/locks/npm-samplecli/1.2.3", digest="sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
`
	const id = "npm:samplecli"
	pin, err := NarrowLock([]byte(lock), id, "1", "")
	if err != nil || pin.Version != "1.2.3" || pin.NPMDigest != "sha256:"+strings.Repeat("a", 64) {
		t.Fatal(pin, err)
	}
	for _, bad := range []string{
		strings.Replace(lock, "version = 5", "version = 2", 1),
		strings.Replace(lock, "backend = \"npm:samplecli\"", "backend = \"npm:other\"", 1),
		strings.Replace(lock, ".mise/locks", "../.mise/locks", 1),
		strings.Replace(lock, "/npm-samplecli/", "/npm-other/", 1),
		strings.Replace(lock, "sha256:a", "sha256:", 1),
		strings.Split(lock, "aube =")[0],
		lock + "[[tools.'npm:samplecli']]\nversion='1.2.3'\nspecifiers=['1.2.3']\n",
	} {
		if _, err := NarrowLock([]byte(bad), id, "1", ""); err == nil {
			t.Fatalf("accepted invalid lock %s", bad)
		}
	}
	client := Client{Dir: t.TempDir()}
	if err := client.WriteNPMIdentities(map[string]Projection{id: pin}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(client.Dir, "mise.lock"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := NarrowLock(data, id, pin.Version, "")
	if err != nil || got.NPMDigest != pin.NPMDigest || got.Version != pin.Version {
		t.Fatal(got, err)
	}
	if err := client.WriteNPMIdentities(map[string]Projection{"npm:../outside": pin}); err == nil {
		t.Fatal("accepted an unsafe identity")
	}
}
