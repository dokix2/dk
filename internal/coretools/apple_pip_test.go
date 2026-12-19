package coretools

import (
	"strings"
	"testing"
)

func TestRecognizeOnlyStandardApplePipEntrypoints(t *testing.T) {
	const launcher = `#!/Library/Developer/CommandLineTools/usr/bin/python3
# -*- coding: utf-8 -*-
import sys
from pip._internal.cli.main import main
if __name__ == "__main__":
    if sys.argv[0].endswith("-script.pyw"):
        sys.argv[0] = sys.argv[0][:-11]
    elif sys.argv[0].endswith(".exe"):
        sys.argv[0] = sys.argv[0][:-4]
    sys.exit(main())
`
	if !applePipScript(launcher) {
		t.Fatal("system launcher rejected")
	}
	for _, script := range []string{
		launcher + "print('extra')\n",
		strings.Replace(launcher, "import sys", "import sys, os", 1),
		strings.Replace(launcher, "/Library/Developer/CommandLineTools/usr/bin", "/opt/homebrew/bin", 1),
		"#!/usr/bin/python3\n",
		"#!/usr/bin/env python3\nimport pip\n",
	} {
		if applePipScript(script) {
			t.Fatal("accepted unknown script")
		}
	}
	l, h, _ := testLayout(t)
	path := tool(t, h+"/.local/bin/pip")
	if l.SystemFallback("pip", path) {
		t.Fatal("classified user pip as system")
	}
	if applePipLauncher("pip3", path) || applePipLauncher("uv", "/usr/local/bin/uv") {
		t.Fatal("incorrect path or name")
	}
}
