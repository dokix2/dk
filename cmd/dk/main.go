package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"

	"github.com/dokix2/dk/internal/cli"
)

var version = "dev"

func main() {
	if err := cli.Run(os.Args[1:], os.Stdout, os.Stderr, version); err != nil {
		if code, ok := err.(cli.ExitCode); ok {
			os.Exit(int(code))
		}
		fmt.Fprintln(os.Stderr, "dk:", err)
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			os.Exit(exit.ExitCode())
		}
		os.Exit(1)
	}
}
