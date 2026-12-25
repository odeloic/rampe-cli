package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/odeloic/rampe-cli/internal/config"
	"github.com/odeloic/rampe-cli/internal/git"
	"github.com/odeloic/rampe-cli/internal/release"
	"github.com/odeloic/rampe-cli/internal/xcode"
)

const defaultOutput = "dist"

var (
	// A $ would start an Xcode variable.
	number = regexp.MustCompile(`^[^\pC\s$"'\\]([^\pC$"'\\]*[^\pC\s$"'\\])?$`)
	// Apple's rule for the App Store.
	storeNumber = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,2}$`)
)

// plan is a release that has passed every check.
type plan struct {
	scheme         string
	version, build string
	team           string
	projectPath    string // the .xcodeproj
	projectText    string // the project.pbxproj as it was at the start
	outputDir      string
	zip            string // in outputDir
	title          string // such as Demo 1.2.0 (42)

	repo      *git.Repo // nil without git
	head, tag string
}

func runRelease(args []string, dir string, out io.Writer) error {
	flags := newFlags("release")
	version := flags.String("version", "", "")
	build := flags.String("build", "", "")
	output := flags.String("output-dir", defaultOutput, "")
	flags.StringVar(output, "o", defaultOutput, "")
	name, err := parseSchemeName(flags, args)
	if err != nil {
		return err
	}
	flags.Visit(func(f *flag.Flag) {
		value := f.Value.String()
		switch {
		case value == "":
			err = usageError{fmt.Errorf("--%s is empty", f.Name)}
		case (f.Name == "version" || f.Name == "build") && !number.MatchString(value):
			err = usageError{fmt.Errorf("%q can't be a %s", value, f.Name)}
		}
	})
	if err != nil {
		return err
	}
	if !filepath.IsAbs(*output) {
		*output = filepath.Join(dir, *output)
	}

	p, err := planRelease(dir, name, *version, *build, *output, out)
	if err != nil {
		return err
	}
	return p.run(dir, out)
}

// planRelease works out the numbers and checks everything a release needs, so
// that one doesn't fail halfway for something known at the start.
func planRelease(dir, name, version, build, output string, out io.Writer) (*plan, error) {
	if err := checkApplied(dir, name); err != nil {
		return nil, err
	}
	project, err := xcode.Open(dir)
	if err != nil {
		return nil, err
	}
	s := project.Schemes[slices.IndexFunc(project.Schemes, func(s *xcode.Scheme) bool { return s.Name == name })]
	if !project.IsMac(s) {
		return nil, fmt.Errorf("%s isn't a Mac app, and rampe release only works with those for now", name)
	}
	if err := release.CheckXcode(); err != nil {
		return nil, err
	}
	settings, err := release.Settings(project.Path, name, project.Target(s))
	if err != nil {
		return nil, err
	}

	oldVersion, oldBuild := settings["MARKETING_VERSION"], settings["CURRENT_PROJECT_VERSION"]
	if version == "" {
		if version = oldVersion; version == "" {
			return nil, fmt.Errorf("%s has no version yet; set one with --version", name)
		}
	}
	if build == "" {
		n, err := strconv.ParseUint(oldBuild, 10, 63)
		if err != nil {
			return nil, fmt.Errorf("can't add 1 to the build number %q; set the new one with --build", oldBuild)
		}
		build = strconv.FormatUint(n+1, 10)
	}
	if version != oldVersion && project.Version(s) != oldVersion || build != oldBuild && project.Build(s) != oldBuild {
		return nil, fmt.Errorf("Rampe can't save the new numbers, because %s takes them from somewhere else than its own build settings, such as an .xcconfig file", name)
	}

	text, err := os.ReadFile(project.File())
	if err != nil {
		return nil, err
	}
	appName := strings.TrimSuffix(settings["FULL_PRODUCT_NAME"], ".app")
	p := &plan{
		scheme: name, version: version, build: build,
		team:        settings["DEVELOPMENT_TEAM"],
		projectPath: project.Path, projectText: string(text),
		outputDir: output,
		zip:       filepath.Join(output, git.SafeName(fmt.Sprintf("%s-%s-%s", appName, version, build))+".zip"),
		title:     fmt.Sprintf("%s %s (%s)", name, version, build),
	}

	fmt.Fprintf(out, "%s %s, build %s\n", name, arrow(oldVersion, version), arrow(oldBuild, build))
	for _, n := range []struct{ label, value string }{{"Version", version}, {"Build", build}} {
		if !storeNumber.MatchString(n.value) {
			line(out, "!", n.label, n.value+" wouldn't work in the App Store, which takes up to three numbers, such as 1.3.0")
		}
	}

	problems, err := p.check(dir, settings["ENABLE_HARDENED_RUNTIME"] == "YES")
	if err != nil {
		return nil, err
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("not ready to release:\n  - %s", strings.Join(problems, "\n  - "))
	}
	return p, nil
}

// checkApplied makes sure that Xcode has the scheme as rampe.yml describes it.
func checkApplied(dir, name string) error {
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	var names []string
	var wants []xcode.Want
	for _, s := range cfg.Schemes {
		names = append(names, s.Name)
		wants = append(wants, xcode.Want(s))
	}
	if !slices.Contains(names, name) {
		return fmt.Errorf("no scheme %q in %s, which has %s", name, config.FileName, strings.Join(names, ", "))
	}
	project, err := xcode.Open(dir)
	if err != nil {
		return err
	}
	result, err := project.Apply(cfg.Team, wants)
	if err != nil {
		return err
	}
	for _, c := range result.Changes {
		if c.Field == xcode.Team || c.Scheme == name {
			return fmt.Errorf("%s has changes that aren't in the Xcode project yet; run rampe apply first", config.FileName)
		}
	}
	return nil
}

// check finds everything that stands in the way at once.
func (p *plan) check(dir string, hardened bool) (problems []string, err error) {
	if info, err := os.Stat(p.outputDir); err == nil && !info.IsDir() {
		problems = append(problems, p.outputDir+" is not a folder")
	}
	if _, err := os.Stat(p.zip); err == nil {
		problems = append(problems, p.zip+" already exists")
	}

	if p.repo, err = git.Open(dir); err != nil {
		return nil, err
	}
	if p.repo != nil {
		changes, err := p.repo.Changes()
		if err != nil {
			return nil, err
		}
		if len(changes) > 0 {
			problems = append(problems, "commit or stash your changes in git first:\n      "+strings.Join(changes, "\n      "))
		} else if p.head, err = p.repo.Head(); err != nil {
			return nil, err
		}
		p.tag = "v" + git.SafeName(p.version+"-"+p.build)
		if err := p.repo.CheckNewTag(p.tag); err != nil {
			problems = append(problems, err.Error()+"; use another --version or --build")
		}
	}

	if !hardened {
		problems = append(problems, "turn on Hardened Runtime, which Apple needs to notarize the app: in Xcode, open the target's Signing & Capabilities, click + Capability and add it")
	}
	if p.team == "" {
		return append(problems, "set your Apple team in "+config.FileName+" and run rampe apply"), nil
	}
	found, err := release.HasDeveloperID(p.team)
	if err != nil {
		return nil, err
	}
	if !found {
		problems = append(problems, fmt.Sprintf("create a Developer ID Application certificate for team %s: in Xcode, open Settings > Accounts, select the team, click Manage Certificates, then +", p.team))
	}
	switch err := release.CheckCredentials(p.team); {
	case errors.Is(err, release.ErrNoCredentials):
		problems = append(problems, fmt.Sprintf("save your Apple credentials for notarization, with an app-specific password from account.apple.com:\n      xcrun notarytool store-credentials %s --team-id %s --apple-id <your Apple ID>", release.Profile(p.team), p.team))
	case err != nil:
		problems = append(problems, "Apple's notary service didn't accept the saved credentials: "+err.Error())
	}
	return problems, nil
}

// run makes the release. The project changes only once the app is finished.
func (p *plan) run(dir string, out io.Writer) error {
	work, err := os.MkdirTemp("", "rampe-release-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	archive := filepath.Join(work, "app.xcarchive")

	var app string
	if err := step(out, "archiving", "archived", func() error {
		return release.Archive(p.projectPath, p.scheme, p.version, p.build, archive)
	}); err != nil {
		return err
	}
	if err := step(out, "exporting", "exported and signed", func() (err error) {
		app, err = release.Export(archive, p.team, work)
		return err
	}); err != nil {
		return err
	}
	if err := step(out, "waiting for Apple to notarize it", "notarized by Apple", func() error {
		return release.Notarize(app, p.team)
	}); err != nil {
		return err
	}

	if err := p.makeOutputDir(dir); err != nil {
		return err
	}
	if err := release.Zip(app, p.zip); err != nil {
		return err
	}
	kept, err := release.KeepArchive(archive, git.SafeName(p.scheme+"-"+p.version+"-"+p.build), time.Now())
	if err != nil {
		os.Remove(p.zip)
		return err
	}
	if err := p.record(dir, out); err != nil {
		return fmt.Errorf("the app is ready in %s, but %w", p.zip, err)
	}
	fmt.Fprintf(out, "\nApp      %s\nArchive  %s\n", p.zip, kept)
	return nil
}

// makeOutputDir also keeps the default folder out of git, so that the app in it
// doesn't count as an uncommitted change.
func (p *plan) makeOutputDir(dir string) error {
	if err := os.MkdirAll(p.outputDir, 0o755); err != nil {
		return err
	}
	if p.repo == nil || p.outputDir != filepath.Join(dir, defaultOutput) || p.repo.Tracks(defaultOutput) {
		return nil
	}
	file, err := os.OpenFile(filepath.Join(p.outputDir, ".gitignore"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = file.WriteString("*\n")
	return errors.Join(err, file.Close())
}

// record saves the new numbers to the project, and to git if the project uses it.
func (p *plan) record(dir string, out io.Writer) error {
	// The build takes minutes, so the project may have changed since.
	project, err := xcode.Open(dir)
	if err != nil {
		return fmt.Errorf("its numbers aren't saved: %w", err)
	}
	now, err := os.ReadFile(project.File())
	if err != nil {
		return fmt.Errorf("its numbers aren't saved: %w", err)
	}
	i := slices.IndexFunc(project.Schemes, func(s *xcode.Scheme) bool { return s.Name == p.scheme })
	if i < 0 {
		return fmt.Errorf("its numbers aren't saved: the scheme %s is gone", p.scheme)
	}
	if err := errors.Join(project.SetNumbers(project.Schemes[i], p.version, p.build), project.Save()); err != nil {
		return fmt.Errorf("its numbers aren't saved: %w", err)
	}
	fmt.Fprintf(out, "  ✓ numbers saved to %s\n", project.Name())
	if p.repo == nil {
		return nil
	}

	head, err := p.repo.Head()
	if err != nil {
		return err
	}
	if head != p.head || string(now) != p.projectText {
		return errors.New("the project changed during the release, so nothing is committed or tagged")
	}
	changed, err := os.ReadFile(project.File())
	if err != nil {
		return err
	}
	// There is nothing to commit if the numbers stayed the same, or if git
	// ignores a project that another tool generates.
	file := filepath.Join(project.Name(), "project.pbxproj")
	commits, done := string(changed) != p.projectText && p.repo.Tracks(file), "tagged "+p.tag
	if commits {
		done = "committed and " + done
	}
	// A commit can take a while in a project with git hooks.
	return step(out, "recording it in git", done, func() error {
		if commits {
			if err := p.repo.Commit(file, "chore: release "+p.title); err != nil {
				return fmt.Errorf("the new numbers aren't committed or tagged: %w", err)
			}
		}
		if err := p.repo.Tag(p.tag, p.title); err != nil {
			return fmt.Errorf("it isn't tagged: %w", err)
		}
		return nil
	})
}

// step runs part of a release. A terminal shows what is running meanwhile.
func step(out io.Writer, doing, done string, run func() error) error {
	terminal := false
	if f, ok := out.(*os.File); ok {
		info, err := f.Stat()
		terminal = err == nil && info.Mode()&os.ModeCharDevice != 0
	}
	if terminal {
		fmt.Fprintf(out, "  … %s", doing)
	}
	err := run()
	if terminal {
		fmt.Fprint(out, "\r\033[K")
	}
	if err == nil {
		fmt.Fprintf(out, "  ✓ %s\n", done)
	}
	return err
}

func arrow(from, to string) string {
	if from == to {
		return to
	}
	return orNone(from) + " → " + to
}
