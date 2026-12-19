// Package cli parses orthanc's command line and dispatches subcommands.
package cli

import (
	"fmt"
	"io"

	"github.com/petebeegle-lab/orthanc/internal/version"
)

const usage = `Usage: orthanc <command>

Commands:
  version   Print the build version.
  help      Print this help.
`

// Run executes the command named by args and returns the process exit code:
// 0 on success, 2 for a usage error.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "version":
		_, _ = fmt.Fprintln(stdout, version.Version)
		return 0
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, usage)
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "orthanc: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}
