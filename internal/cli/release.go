package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/odeloic/rampe-cli/internal/config"
	"github.com/odeloic/rampe-cli/internal/git"
	"github.com/odeloic/rampe-cli/internal/release"
	"github.com/odeloic/rampe-cli/internal/xcode"
)

const (
	defaultOutput = "dist"
	setupGuide    = "https://github.com/odeloic/rampe-cli/blob/main/docs/notarization.md"
)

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
	numbers        []xcode.Number // the ones to save
	apps           []string       // the names that this project's apps are built with
	team           string
	notarize       bool
	projectPath    string // the .xcodeproj
	projectText    string // the project.pbxproj as it was at the start
	outputDir      string
	zip            string // in outputDir
	title          string // such as Demo 1.2.0 (42)

	repo      *git.Repo // nil without git
	head, tag string
	changes   []string // what changed in git while archiving
}

func runRelease(args []string, dir string, out io.Writer) error {
	flags := newFlags("release")
	version := flags.String("version", "", "")
	build := flags.String("build", "", "")
	tag := flags.String("tag", "", "")
	noNotarize := flags.Bool("no-notarize", false, "")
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

	p, err := planRelease(dir, name, *version, *build, *tag, *output, !*noNotarize, out)
	if err != nil {
		return err
	}
	return p.run(dir, out)
}

// planRelease works out the numbers and checks everything a release needs, so
// that one doesn't fail halfway for something known at the start.
func planRelease(dir, name, version, build, tag, output string, notarize bool, out io.Writer) (*plan, error) {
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
	numbers := xcode.Numbers(oldVersion, version, oldBuild, build)
	// The first check needs nothing from Xcode, and the second one what it said.
	if err := checkSavable(project, s, numbers); err != nil {
		return nil, err
	}
	if err := settleNumbers(project, s, numbers); err != nil {
		return nil, err
	}
	if err := checkSavable(project, s, numbers); err != nil {
		return nil, err
	}

	text, err := os.ReadFile(project.File())
	if err != nil {
		return nil, err
	}
	appName := strings.TrimSuffix(settings["FULL_PRODUCT_NAME"], ".app")
	p := &plan{
		scheme: name, version: version, build: build, tag: tag,
		numbers:     numbers,
		apps:        append(project.ProductNames(), appName),
		team:        settings["DEVELOPMENT_TEAM"],
		notarize:    notarize,
		projectPath: project.Path, projectText: string(text),
		outputDir: output,
		zip:       filepath.Join(output, git.SafeName(fmt.Sprintf("%s-%s-%s", appName, version, build))+".zip"),
		title:     fmt.Sprintf("%s %s (%s)", name, version, build),
	}

	fmt.Fprintf(out, "%s %s, build %s\n", name, arrow(oldVersion, version), arrow(oldBuild, build))
	for _, n := range numbers {
		for _, kept := range project.Kept(s, n) {
			line(out, "!", "Numbers", fmt.Sprintf("%s takes %s from an .xcconfig file in %s, so Rampe doesn't change it there",
				kept.Target, n.Key, strings.Join(kept.Configurations, " and ")))
		}
	}
	for _, n := range []struct{ label, value string }{{"Version", version}, {"Build", build}} {
		if !storeNumber.MatchString(n.value) {
			line(out, "!", n.label, n.value+" wouldn't work in the App Store, which takes up to three numbers, such as 1.3.0")
		}
	}

	if !notarize {
		line(out, "!", "Opening", "macOS blocks an app that isn't notarized until people allow it in System Settings > Privacy & Security")
	}

	problems, err := p.check(dir)
	if err != nil {
		return nil, err
	}
	help := ""
	if notarize {
		setup, err := p.checkSetup(settings)
		if err != nil {
			return nil, err
		}
		if len(setup) > 0 {
			help = "\nHow to set up notarization: " + setupGuide + "\nTo release without it, add --no-notarize."
		}
		problems = append(problems, setup...)
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("not ready to release:\n  - %s%s", strings.Join(problems, "\n  - "), help)
	}
	return p, nil
}

// checkSavable makes sure that the numbers to change are in the project's own build
// settings, which is where Rampe can change them.
func checkSavable(project *xcode.Project, s *xcode.Scheme, numbers []xcode.Number) error {
	var keys, edits []string
	for _, n := range numbers {
		if project.Savable(s, n) {
			continue
		}
		key, value := n.Key, project.Number(s, n.Key)
		if strings.Contains(value, "$") {
			key += fmt.Sprintf(" (%s in the project)", value)
		}
		keys = append(keys, key)
		edits = append(edits, n.Key+" to "+n.To)
	}
	if len(keys) == 0 {
		return nil
	}
	return fmt.Errorf("Rampe can't change %s, because %s takes it from somewhere else than the project's own build settings, such as an .xcconfig file; "+
		"set %s there yourself, then release with the same --version and --build", strings.Join(keys, " and "), s.Name, strings.Join(edits, " and "))
}

// settleNumbers finds out which numbers come from .xcconfig files. Xcode's answer
// for the project itself doesn't say, because they can be the same as the
// project's, so this asks about a copy with other numbers.
func settleNumbers(project *xcode.Project, s *xcode.Scheme, numbers []xcode.Number) error {
	unclear := project.Unclear(s, numbers)
	if len(unclear) == 0 {
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var configurations, fixes []string
	for _, u := range unclear {
		for _, name := range u.Configurations {
			if !slices.Contains(configurations, name) {
				configurations = append(configurations, name)
			}
		}
		fixes = append(fixes, fmt.Sprintf("%s in %s (%s)", strings.Join(u.Keys, " and "), u.Target, strings.Join(u.Configurations, ", ")))
	}
	text, err := project.Marked(s, numbers)
	if err != nil {
		return err
	}
	settings, err := release.CopySettings(ctx, text, configurations)
	if err == nil {
		for _, u := range unclear {
			for _, name := range u.Configurations {
				if settings[name][u.Target] == nil {
					err = fmt.Errorf("xcodebuild gave no build settings for %s in %s", u.Target, name)
				}
			}
		}
	}
	switch {
	case ctx.Err() != nil:
		return release.ErrInterrupted
	case err != nil:
		return fmt.Errorf("can't find out which numbers come from an .xcconfig file: %w\n"+
			"To release without this check, set the numbers in the targets' own build settings:\n  - %s", err, strings.Join(fixes, "\n  - "))
	}
	project.Settle(s, numbers, settings)
	return nil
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

// check finds everything in the project that stands in the way at once.
func (p *plan) check(dir string) (problems []string, err error) {
	if info, err := os.Stat(p.outputDir); err == nil && !info.IsDir() {
		problems = append(problems, p.outputDir+" is not a folder")
	}
	if _, err := os.Stat(p.zip); err == nil {
		problems = append(problems, p.zip+" already exists")
	}

	if p.repo, err = git.Open(dir); err != nil {
		return nil, err
	}
	if p.repo == nil && p.tag != "" {
		problems = append(problems, "--tag needs a git repository, and this project isn't in one")
	}
	if p.repo != nil {
		changes, err := p.uncommitted()
		if err != nil {
			return nil, err
		}
		if len(changes) > 0 {
			problems = append(problems, "commit or stash your changes in git first:\n      "+strings.Join(changes, "\n      "))
		} else if p.head, err = p.repo.Head(); err != nil {
			return nil, err
		}
		instead := "use another --tag"
		if p.tag == "" {
			p.tag = "v" + git.SafeName(p.version+"-"+p.build)
			instead = "use another --version or --build, or name the tag yourself with --tag"
		}
		if err := p.repo.CheckNewTag(p.tag); err != nil {
			problems = append(problems, err.Error()+"; "+instead)
		}
	}
	return problems, nil
}

// checkSetup finds everything that Apple needs for notarization and isn't there.
func (p *plan) checkSetup(settings map[string]string) (problems []string, err error) {
	profile := settings["PROVISIONING_PROFILE_SPECIFIER"]
	if profile == "" {
		profile = settings["PROVISIONING_PROFILE"]
	}
	if settings["CODE_SIGN_STYLE"] == "Manual" && profile != "" {
		problems = append(problems, fmt.Sprintf("%s is signed manually with the provisioning profile %s, which rampe release doesn't support yet: in Xcode, open the target's Signing & Capabilities and turn on automatic signing, or remove the profile if the app doesn't need one", p.scheme, profile))
	}
	if settings["ENABLE_HARDENED_RUNTIME"] != "YES" {
		problems = append(problems, "turn on Hardened Runtime for "+p.scheme+" in Xcode")
	}
	if p.team == "" {
		return append(problems, "set your Apple team in "+config.FileName+" and run rampe apply"), nil
	}
	found, err := release.HasDeveloperID(p.team)
	if err != nil {
		return nil, err
	}
	if !found {
		problems = append(problems, fmt.Sprintf("create a Developer ID Application certificate for team %s", p.team))
	}
	switch err := release.CheckCredentials(p.team); {
	case errors.Is(err, release.ErrNoCredentials):
		problems = append(problems, fmt.Sprintf("save your Apple credentials for notarization:\n      xcrun notarytool store-credentials %s --team-id %s --apple-id <your Apple ID>", release.Profile(p.team), p.team))
	case err != nil:
		problems = append(problems, "Apple's notary service didn't accept the saved credentials: "+err.Error())
	}
	return problems, nil
}

// uncommitted lists the changes in git, other than the zips of earlier releases.
func (p *plan) uncommitted() ([]string, error) {
	return p.repo.Changes(func(path string) bool { return release.IsZip(path, p.apps) })
}

// run makes the release. The project changes only once the app is finished.
func (p *plan) run(dir string, out io.Writer) (err error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	undo, err := p.makeOutputDir(dir)
	if err != nil {
		return fmt.Errorf("can't save the app in %s: %w", p.outputDir, err)
	}
	work, err := os.MkdirTemp("", "rampe-release-")
	if err != nil {
		undo()
		return err
	}
	accepted, delivered := false, false
	defer func() {
		if !delivered {
			undo()
		}
		if accepted && !delivered {
			err = fmt.Errorf("%w\nApple accepted the app, so it's kept with its archive in %s", err, work)
			return
		}
		os.RemoveAll(work)
	}()
	archive := filepath.Join(work, "app.xcarchive")

	var app string
	if err := step(out, "archiving", "archived", func() error {
		return release.Archive(ctx, p.projectPath, p.scheme, p.version, p.build, archive)
	}); err != nil {
		return err
	}
	if err := p.checkUnchanged(out); err != nil {
		return err
	}
	if !p.notarize {
		if app, err = release.ArchivedApp(ctx, archive); err != nil {
			return err
		}
	} else if err := step(out, "exporting", "exported and signed", func() (err error) {
		app, err = release.Export(ctx, archive, p.team, work)
		return err
	}); err != nil {
		return err
	} else if err := step(out, "waiting for Apple to notarize it", "notarized by Apple", func() error {
		if err := release.Notarize(ctx, app, p.team); err != nil {
			return err
		}
		accepted = true
		if err := release.Staple(ctx, app); err != nil {
			return fmt.Errorf("can't attach Apple's approval to the app: %w", err)
		}
		return nil
	}); err != nil {
		return err
	}

	// The zip gets its name once it's complete.
	partial := filepath.Join(p.outputDir, ".rampe-"+filepath.Base(p.zip))
	if err := release.Zip(ctx, app, partial); err != nil {
		return err
	}
	if err := os.Rename(partial, p.zip); err != nil {
		os.Remove(partial)
		return err
	}
	kept, err := release.KeepArchive(ctx, archive, git.SafeName(p.scheme+"-"+p.version+"-"+p.build), time.Now())
	if err != nil {
		os.Remove(p.zip)
		return err
	}
	delivered = true
	if err := p.record(ctx, dir, out); err != nil {
		return fmt.Errorf("the app is ready in %s, but %w", p.zip, err)
	}
	fmt.Fprintf(out, "\nApp      %s\nArchive  %s\n", p.zip, kept)
	if ctx.Err() != nil {
		return errors.New("interrupted, but the release was already finished")
	}
	return nil
}

// checkUnchanged finds out whether the app was built from what is in git. If not,
// a tag would point to other code than the app's.
func (p *plan) checkUnchanged(out io.Writer) error {
	if p.repo == nil {
		return nil
	}
	changes, err := p.uncommitted()
	if err != nil {
		return err
	}
	head, err := p.repo.Head()
	if err != nil {
		return err
	}
	if head != p.head {
		changes = append(changes, "the current commit")
	}
	if p.changes = changes; len(changes) > 0 {
		line(out, "!", "Git", "changed while archiving, so this release won't be committed or tagged")
	}
	return nil
}

// makeOutputDir makes sure that the app can be saved before it's built. It also
// keeps the default folder out of git, so that the app in it doesn't count as an
// uncommitted change. The returned function removes what it made.
func (p *plan) makeOutputDir(dir string) (undo func(), err error) {
	var made []string
	undo = func() {
		for _, path := range made {
			os.Remove(path) // leaves a folder with something in it
		}
	}
	defer func() {
		if err != nil {
			undo()
		}
	}()
	for path := p.outputDir; ; path = filepath.Dir(path) {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			break
		}
		made = append(made, path)
	}
	if err := os.MkdirAll(p.outputDir, 0o755); err != nil {
		return undo, err
	}
	test, err := os.CreateTemp(p.outputDir, ".rampe-*")
	if err != nil {
		return undo, err
	}
	if err := errors.Join(test.Close(), os.Remove(test.Name())); err != nil {
		return undo, err
	}
	if p.repo == nil || p.outputDir != filepath.Join(dir, defaultOutput) || p.repo.Tracks(defaultOutput) {
		return undo, nil
	}
	ignore := filepath.Join(p.outputDir, ".gitignore")
	file, err := os.OpenFile(ignore, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return undo, nil
	}
	if err != nil {
		return undo, err
	}
	made = append([]string{ignore}, made...)
	_, err = file.WriteString("*\n")
	return undo, errors.Join(err, file.Close())
}

// record saves the new numbers to the project, and to git if the project uses it.
func (p *plan) record(ctx context.Context, dir string, out io.Writer) error {
	if ctx.Err() != nil {
		return fmt.Errorf("its numbers aren't saved: %w", release.ErrInterrupted)
	}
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
	if err := errors.Join(project.SetNumbers(project.Schemes[i], p.numbers), project.Save()); err != nil {
		return fmt.Errorf("its numbers aren't saved: %w", err)
	}
	if len(p.numbers) > 0 {
		fmt.Fprintf(out, "  ✓ numbers saved to %s\n", project.Name())
	}
	if p.repo == nil {
		return nil
	}
	if len(p.changes) > 0 {
		return fmt.Errorf("it may not match what is in git, so nothing is committed or tagged. This changed while archiving:\n  %s", strings.Join(p.changes, "\n  "))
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
		if ctx.Err() != nil {
			return fmt.Errorf("nothing is committed or tagged: %w", release.ErrInterrupted)
		}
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
