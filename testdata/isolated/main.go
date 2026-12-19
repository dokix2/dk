// This integration-only entry point uses the real CLI and RPC registry,
// with command discovery confined to an explicitly marked test home.
// It is never a build target for dk releases.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/dokix2/dk/internal/cli"
	"github.com/dokix2/dk/internal/coretools"
)

func main() {
	home := os.Getenv("HOME")
	marker, e := os.ReadFile(filepath.Join(home, ".dk-integration-test"))
	if !filepath.IsAbs(home) || home == "/" || e != nil || string(marker) != "isolated\n" {
		os.Exit(98)
	}
	for _, name := range []string{"mise", "git", "ssh"} {
		path := filepath.Join(home, "bin", name)
		st, e := os.Lstat(path)
		if e != nil || !st.Mode().IsRegular() || st.Mode()&0111 == 0 {
			os.Exit(99)
		}
	}
	coretools.Native.Brew = home
	coretools.Native.AlternateBrew = filepath.Join(home, "alternate")
	os.Setenv("PATH", filepath.Join(home, "bin")+":/usr/bin:/bin")
	var err error
	if len(os.Args) > 1 && os.Args[1] == "test-schedule" {
		err = testSchedule(os.Args[2:])
	} else {
		err = cli.Run(os.Args[1:], os.Stdout, os.Stderr, "test")
	}
	if err != nil {
		if status, ok := err.(cli.ExitCode); ok {
			os.Exit(int(status))
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
