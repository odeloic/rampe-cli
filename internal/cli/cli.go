// Package cli maps command line arguments to Rampe's commands.
package cli

import (
	"fmt"
	"io"
	"runtime/debug"
)

const usage = `Rampe sets up app schemes and signing in iOS and macOS projects.

Usage:
  rampe init       Read the project in this folder (changes nothing yet)
  rampe version    Print the version
  rampe help       Print this help
`

// Run executes one command against the project in dir and returns the exit code.
func Run(args []string, dir string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stdout, usage)
		return 0
	}
	if len(args) > 1 {
		fmt.Fprintf(stderr, "rampe: unexpected argument %q\n", args[1])
		return 2
	}

	switch args[0] {
	case "init":
		if err := runInit(dir, stdout); err != nil {
			fmt.Fprintf(stderr, "rampe: %v\n", err)
			return 1
		}
	case "version", "--version":
		fmt.Fprintf(stdout, "rampe %s\n", version())
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usage)
	default:
		fmt.Fprintf(stderr, "rampe: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	return 0
}

func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "unknown"
}
