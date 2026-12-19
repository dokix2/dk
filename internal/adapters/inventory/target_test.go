package inventory

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dokix2/dk/internal/sshhost"
)

func TestStructuredSSHHostUsesFixedProbe(t *testing.T) {
	home := fixture(t)
	c := Check{Subject: "bootstrap"}
	local := read(t, c, "")
	executable(t, home+"/.local/bin/ssh", `#!/bin/sh
test -z "${GH_TOKEN:-}${GITHUB_TOKEN:-}" || exit 20
while test "$1" != "-l";do shift;done
test "$1" = "-l" && test "$2" = dev && test "$3" = "-p" && test "$4" = 2200 || exit 21
test "$5" = "-i" && test "$6" = "$HOME/test key" && test "$7" = "--" || exit 22
test "$8" = '2001:db8::2' || exit 23
shift 8
test "$*" = "/bin/sh -s -- bootstrap offline" || exit 24
exec "$@"
`)
	dst := sshhost.Host{Host: "2001:db8::2", User: "dev", Port: 2200, IdentityFile: "~/test key"}
	if _, err := c.ReadTarget(t.Context(), &dst); err == nil || err.Error() != "identity_unavailable" {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "test key"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := c.ReadTarget(t.Context(), &dst)
	if err != nil || !reflect.DeepEqual(r, local) {
		t.Fatal(r, err)
	}
	if _, err = c.ReadTarget(t.Context(), &sshhost.Host{}); err == nil {
		t.Fatal("bad remote treated as local")
	}
}
