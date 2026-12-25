package cli

import (
	"fmt"
	"io"

	"github.com/odeloic/rampe-cli/internal/config"
	"github.com/odeloic/rampe-cli/internal/xcode"
)

func runApply(args []string, dir string, out io.Writer) error {
	flags := newFlags("apply")
	dryRun := flags.Bool("dry-run", false, "")
	if err := parseFlags(flags, args); err != nil {
		return err
	}

	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	project, err := xcode.Open(dir)
	if err != nil {
		return err
	}
	var wants []xcode.Want
	for _, s := range cfg.Schemes {
		wants = append(wants, xcode.Want(s))
	}
	result, err := project.Apply(cfg.Team, wants)
	if err != nil {
		return err
	}
	if !*dryRun {
		if err := project.Save(); err != nil {
			return err
		}
	}

	fmt.Fprintln(out, project.Name())
	for _, c := range result.Changes {
		switch c.Field {
		case xcode.Team:
			if c.From == c.To {
				line(out, "~", "Team", c.To+", now with automatic signing in every target")
			} else {
				line(out, "~", "Team", orNone(c.From)+" → "+c.To)
			}
		case xcode.Added:
			line(out, "+", "Scheme", fmt.Sprintf("%s (%s)", c.Scheme, c.To))
		case xcode.BundleID:
			line(out, "~", "Scheme", fmt.Sprintf("%s: bundle ID %s → %s", c.Scheme, orNone(c.From), c.To))
		case xcode.AppName:
			line(out, "~", "Scheme", fmt.Sprintf("%s: name %s → %s", c.Scheme, orNone(c.From), c.To))
		}
	}
	for _, name := range result.Unchanged {
		line(out, "=", "Scheme", name+", unchanged")
	}
	for _, name := range result.Unlisted {
		line(out, "!", "Scheme", fmt.Sprintf("%s is not in %s, left in place", name, config.FileName))
	}
	for _, name := range result.Manual {
		line(out, "!", "Team", name+" uses manual signing, left as it is")
	}
	for _, text := range result.Hidden {
		line(out, "!", "Name", text)
	}
	if cfg.Team == "" {
		line(out, "!", "Team", fmt.Sprintf("none in %s, signing left as it is", config.FileName))
	}

	fmt.Fprintln(out)
	switch n := len(result.Changes); {
	case n == 0:
		fmt.Fprintln(out, "Nothing to change.")
	case *dryRun:
		fmt.Fprintf(out, "Dry run: %s to apply, nothing written.\n", count(n))
	default:
		fmt.Fprintf(out, "Applied %s.\n", count(n))
	}
	return nil
}

func line(out io.Writer, mark, label, text string) {
	fmt.Fprintf(out, "  %s %-8s %s\n", mark, label, text)
}

func orNone(value string) string {
	if value == "" {
		return "none"
	}
	return value
}

func count(n int) string {
	if n == 1 {
		return "1 change"
	}
	return fmt.Sprintf("%d changes", n)
}
