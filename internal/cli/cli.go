// Package cli maps command line arguments to Rampe's commands.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"runtime/debug"
)

const usage = `Rampe sets up app schemes and signing in iOS and macOS projects, and releases
Mac apps.

Usage:
  rampe init [--team <id>]   Create a starter rampe.yml, filled in from the
                             Xcode project in this folder if there is one
  rampe apply [--dry-run]    Make the Xcode project match rampe.yml, or only
                             show what would change
  rampe scheme add <scheme> --bundle-id <id> [--name <app name>]
                             Add a scheme to rampe.yml
  rampe scheme list          List the schemes in rampe.yml
  rampe scheme remove <scheme>
                             Remove a scheme from rampe.yml, but not from Xcode
  rampe release <scheme> [--version <version>] [--build <number>]
                [--tag <name>] [-o <folder>] [--no-notarize]
                             Build a signed and notarized Mac app as a zip, in
                             dist or the folder you give with -o or --output-dir.
                             In git, tag it v<version>-<build> or with your name.
                             With --no-notarize, macOS blocks the app until
                             people allow it, but you need no paid membership
  rampe version              Print the version
  rampe help                 Print this help
`

// usageError is a mistake in how the command was typed. It exits with 2.
type usageError struct{ error }

func (e usageError) Unwrap() error { return e.error }

// Run executes one command against the project in dir and returns the exit code.
func Run(args []string, dir string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stdout, usage)
		return 0
	}

	var err error
	switch args[0] {
	case "init":
		err = runInit(args[1:], dir, stdout)
	case "apply":
		err = runApply(args[1:], dir, stdout)
	case "scheme":
		err = runScheme(args[1:], dir, stdout)
	case "release":
		err = runRelease(args[1:], dir, stdout)
	case "version", "--version":
		fmt.Fprintf(stdout, "rampe %s\n", version())
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usage)
	default:
		err = usageError{fmt.Errorf("unknown command %q; run rampe help to see the commands", args[0])}
	}

	var mistyped usageError
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "rampe: %v\n", err)
	if errors.As(err, &mistyped) {
		return 2
	}
	return 1
}

func newFlags(name string) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return flags
}

func parseFlags(flags *flag.FlagSet, args []string) error {
	if err := flags.Parse(args); err != nil {
		return usageError{err}
	}
	if flags.NArg() > 0 {
		return usageError{fmt.Errorf("unexpected argument %q", flags.Arg(0))}
	}
	return nil
}

func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "unknown"
}
