package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"text/tabwriter"

	"github.com/odeloic/rampe-cli/internal/config"
	"github.com/odeloic/rampe-cli/internal/xcode"
)

func runScheme(args []string, dir string, out io.Writer) error {
	if len(args) == 0 {
		return usageError{errors.New("scheme needs add, list or remove")}
	}
	switch args[0] {
	case "add":
		return addScheme(args[1:], dir, out)
	case "list":
		return listSchemes(args[1:], dir, out)
	case "remove":
		return removeScheme(args[1:], dir, out)
	case "help", "--help", "-h":
		return flag.ErrHelp
	}
	return usageError{fmt.Errorf("unknown command \"scheme %s\"; use scheme add, list or remove", args[0])}
}

func addScheme(args []string, dir string, out io.Writer) error {
	flags := newFlags("scheme add")
	bundleID := flags.String("bundle-id", "", "")
	appName := flags.String("name", "", "")
	name, err := parseSchemeName(flags, args)
	if err != nil {
		return err
	}
	if *bundleID == "" {
		return usageError{errors.New("scheme add needs --bundle-id, such as --bundle-id com.example.myapp.dev")}
	}
	s := config.Scheme{Name: name, AppName: *appName, BundleID: *bundleID}
	if err := s.Check(); err != nil {
		return usageError{err}
	}

	added, err := config.Add(dir, s)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Added to %s:\n\n%s\nRun rampe apply to add it to the Xcode project.\n", config.FileName, added)
	return nil
}

func listSchemes(args []string, dir string, out io.Writer) error {
	if err := parseFlags(newFlags("scheme list"), args); err != nil {
		return err
	}
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	table := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "SCHEME\tNAME\tBUNDLE ID")
	for _, s := range cfg.Schemes {
		appName := s.AppName
		if appName == "" {
			appName = "-"
		}
		fmt.Fprintf(table, "%s\t%s\t%s\n", s.Name, appName, s.BundleID)
	}
	return table.Flush()
}

func removeScheme(args []string, dir string, out io.Writer) error {
	name, err := parseSchemeName(newFlags("scheme remove"), args)
	if err != nil {
		return err
	}
	if err := config.Remove(dir, name); err != nil {
		return err
	}
	fmt.Fprintf(out, "Removed %s from %s.\n", name, config.FileName)

	// The file is already changed, so a project that can't be read is no failure.
	project, err := xcode.Open(dir)
	if err == nil && slices.ContainsFunc(project.Schemes, func(s *xcode.Scheme) bool { return s.Name == name }) {
		fmt.Fprintf(out, "The scheme and its build configurations are still in %s. Rampe doesn't delete them.\n", project.Name())
	}
	return nil
}

// parseSchemeName reads the one argument of a command, with flags on either side.
func parseSchemeName(flags *flag.FlagSet, args []string) (string, error) {
	var names []string
	for {
		if err := flags.Parse(args); err != nil {
			return "", usageError{err}
		}
		if flags.NArg() == 0 {
			break
		}
		names = append(names, flags.Arg(0))
		args = flags.Args()[1:]
	}
	switch len(names) {
	case 0:
		return "", usageError{fmt.Errorf("%s needs the name of a scheme", flags.Name())}
	case 1:
		return names[0], nil
	}
	return "", usageError{fmt.Errorf("unexpected argument %q; put quotes around a name with spaces", names[1])}
}
