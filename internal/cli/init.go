package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/odeloic/rampe-cli/internal/config"
	"github.com/odeloic/rampe-cli/internal/xcode"
)

func runInit(args []string, dir string, out io.Writer) error {
	flags := newFlags("init")
	team := flags.String("team", "", "")
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	if *team != "" {
		if err := config.CheckTeam(*team); err != nil {
			return usageError{err}
		}
	}

	cfg := config.Starter()
	source := "No Xcode project here, so it has example values to replace."
	project, err := xcode.Open(dir)
	switch {
	case err == nil:
		cfg = fromProject(project)
		source = "Filled in from " + project.Name() + "."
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
	cfg := config.Config{Team: project.Team()}
	for _, s := range project.Schemes {
		cfg.Schemes = append(cfg.Schemes, config.Scheme{Name: s.Name, AppName: project.AppName(s), BundleID: project.BundleID(s)})
	}
	return cfg
}
