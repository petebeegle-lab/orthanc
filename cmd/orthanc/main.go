// Command orthanc is the controller that runs Claude Code agents from a
// GitHub Projects board.
package main

import (
	"os"

	"github.com/petebeegle-lab/orthanc/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
