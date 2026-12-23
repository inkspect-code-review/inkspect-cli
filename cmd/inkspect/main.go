package main

import (
	"os"

	"github.com/inkspect-code-review/inkspect-cli/internal/cli"
)

func main() {
	if err := cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		cli.WriteError(os.Stderr, os.Args[1:], err)
		os.Exit(1)
	}
}
