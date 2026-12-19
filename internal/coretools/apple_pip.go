package coretools

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// macOS can have root-installed pip entry points in /usr/local/bin that
// dispatch to Apple's Python. Recognize the generated wrapper only. The
// selected user installation must still win PATH before setup can proceed.
func applePipLauncher(name, path string) bool {
	if name != "pip" && name != "pip3" || path != filepath.Join("/usr/local/bin", name) {
		return false
	}
	if parent, err := os.Lstat(filepath.Dir(path)); err != nil || !parent.IsDir() || !rootControlled(parent) {
		return false
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Mode()&0111 == 0 || !rootControlled(fi) || fi.Size() > 1024 {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(f, 1025))
	return err == nil && int64(len(b)) == fi.Size() && applePipScript(string(b))
}

func rootControlled(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0 && fi.Mode().Perm()&0022 == 0
}

func applePipScript(script string) bool {
	line, body, ok := strings.Cut(script, "\n")
	if !ok {
		return false
	}
	switch line {
	case "#!/Library/Developer/CommandLineTools/usr/bin/python3", "#!/usr/bin/python3", "#!/Applications/Xcode.app/Contents/Developer/usr/bin/python3":
	default:
		return false
	}
	return body == `# -*- coding: utf-8 -*-
import sys
from pip._internal.cli.main import main
if __name__ == "__main__":
    if sys.argv[0].endswith("-script.pyw"):
        sys.argv[0] = sys.argv[0][:-11]
    elif sys.argv[0].endswith(".exe"):
        sys.argv[0] = sys.argv[0][:-4]
    sys.exit(main())
`
}
