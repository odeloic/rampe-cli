package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"regexp"

	"github.com/odeloic/rampe-cli/internal/config"
	"github.com/odeloic/rampe-cli/internal/xcode"
)

var teamID = regexp.MustCompile(`^[A-Z0-9]{10}$`)

func runInit(args []string, dir string, out io.Writer) error {
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	team := flags.String("team", "", "")
	if err := flags.Parse(args); err != nil {
		return usageError{err}
	}
	if flags.NArg() > 0 {
		return usageError{fmt.Errorf("unexpected argument %q", flags.Arg(0))}
	}
	if *team != "" && !teamID.MatchString(*team) {
		return usageError{fmt.Errorf("%q is not an Apple team ID, which is 10 capital letters and digits", *team)}
	}

	cfg := config.Starter()
	source := "No Xcode project here, so it has example values to replace."
	project, err := xcode.Open(dir)
	switch {
	case err == nil:
		cfg = fromProject(project)
		source = "Filled in from " + filepath.Base(project.Path) + "."
	case !errors.Is(err, xcode.ErrNoProject):
		return err
	}
	if *team != "" {
		cfg.Team = *team
	}

	written, err := config.Create(dir, cfg)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Created %s. %s\n\n%s", config.FileName, source, written)
	if cfg.Team == "" {
		fmt.Fprintln(out, "\nNo signing team yet. Add your Apple team ID under team.")
	}
	return nil
}

func fromProject(project *xcode.Project) config.Config {
	cfg := config.Config{Team: project.Team, Schemes: map[string]config.Scheme{}}
	for _, s := range project.Schemes {
		cfg.Schemes[s.Name] = config.Scheme{BundleID: s.BundleID}
	}
	return cfg
}
