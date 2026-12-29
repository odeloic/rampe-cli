// Package release runs Apple's tools to turn a scheme into a signed and notarized
// Mac app.
package release

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/odeloic/rampe-cli/internal/git"
)

const macOS = "generic/platform=macOS"

// CheckXcode returns an error if xcodebuild can't run.
func CheckXcode() error {
	if _, err := run(context.Background(), "xcodebuild", "-version"); err != nil {
		return fmt.Errorf("a release needs Xcode: %w", err)
	}
	return nil
}

// Settings returns the build settings that a target archives with, as Xcode works
// them out.
func Settings(project, scheme, target string) (map[string]string, error) {
	out, err := run(context.Background(), "xcodebuild", "-project", project, "-scheme", scheme, "-destination", macOS, "-showBuildSettings", "-json", "archive")
	if err != nil {
		return nil, err
	}
	targets, err := parseSettings(out)
	if err != nil {
		return nil, err
	}
	if settings, ok := targets[target]; ok {
		return settings, nil
	}
	return nil, fmt.Errorf("xcodebuild gave no build settings for %s", target)
}

// CopySettings returns the build settings of every target in a project with the
// given text, by configuration, target and key. The project only exists meanwhile,
// in a temporary folder that gets everything Xcode writes.
func CopySettings(ctx context.Context, text string, configurations []string) (all map[string]map[string]map[string]string, err error) {
	dir, err := os.MkdirTemp("", "rampe-check-")
	if err != nil {
		return nil, err
	}
	defer func() {
		// Xcode's build service may still be writing for a moment.
		for try := 0; os.RemoveAll(dir) != nil && try < 20; try++ {
			time.Sleep(100 * time.Millisecond)
		}
	}()
	project := filepath.Join(dir, "Check.xcodeproj")
	if err := os.Mkdir(project, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(project, "project.pbxproj"), []byte(text), 0o644); err != nil {
		return nil, err
	}
	all = map[string]map[string]map[string]string{}
	for i, name := range configurations {
		cmd := command(ctx, "xcodebuild", "-project", project, "-alltargets", "-configuration", name, "-showBuildSettings", "-json",
			"-IDECustomDerivedDataLocation="+filepath.Join(dir, "DerivedData"),
			// Xcode writes this one only when it fails.
			"-resultBundlePath", filepath.Join(dir, fmt.Sprintf("Result%d", i)))
		cmd.Env = append(os.Environ(), "TMPDIR="+dir)
		out, err := capture(ctx, cmd)
		if err != nil {
			// The rest is about files that are gone by now.
			for line := range strings.Lines(err.Error()) {
				if errorLine.MatchString(line) {
					return nil, errors.New(strings.TrimSpace(line))
				}
			}
			return nil, err
		}
		if all[name], err = parseSettings(out); err != nil {
			return nil, err
		}
	}
	return all, nil
}

func parseSettings(out string) (map[string]map[string]string, error) {
	var targets []struct {
		Target   string            `json:"target"`
		Settings map[string]string `json:"buildSettings"`
	}
	if err := json.Unmarshal([]byte(out), &targets); err != nil {
		return nil, fmt.Errorf("can't read the build settings from xcodebuild: %w", err)
	}
	settings := map[string]map[string]string{}
	for _, t := range targets {
		settings[t.Target] = t.Settings
	}
	return settings, nil
}

// HasDeveloperID says whether the keychain has a valid Developer ID Application
// certificate of team, with its private key.
func HasDeveloperID(team string) (bool, error) {
	out, err := run(context.Background(), "security", "find-identity", "-v", "-p", "codesigning")
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(out) {
		if strings.Contains(line, `"Developer ID Application: `) && strings.Contains(line, "("+team+")") {
			return true, nil
		}
	}
	return false, nil
}

// ErrNoCredentials means the keychain has no notarization credentials.
var ErrNoCredentials = errors.New("no notarization credentials")

// Profile is the name that team's notarization credentials have in the keychain.
func Profile(team string) string { return "rampe-" + team }

// CheckCredentials asks Apple whether team's saved credentials work.
func CheckCredentials(team string) error {
	_, err := run(context.Background(), "xcrun", "notarytool", "history", "--keychain-profile", Profile(team), "--output-format", "json")
	if err != nil && strings.Contains(err.Error(), "No Keychain password item found") {
		return ErrNoCredentials
	}
	return err
}

// Archive builds scheme with the given version and build number, without changing
// the project, and checks that the app really has them.
func Archive(ctx context.Context, project, scheme, version, build, archive string) error {
	err := xcodebuild(ctx, "-project", project, "-scheme", scheme, "-destination", macOS, "-archivePath", archive,
		"archive", "MARKETING_VERSION="+version, "CURRENT_PROJECT_VERSION="+build)
	if err != nil {
		return err
	}
	for _, number := range []struct{ key, want, setting string }{
		{"CFBundleShortVersionString", version, "MARKETING_VERSION"},
		{"CFBundleVersion", build, "CURRENT_PROJECT_VERSION"},
	} {
		got, err := run(ctx, "plutil", "-extract", "ApplicationProperties."+number.key, "raw", filepath.Join(archive, "Info.plist"))
		if err != nil {
			return fmt.Errorf("the archive doesn't hold exactly one app with a %s: %w", number.key, err)
		}
		if got != number.want {
			return fmt.Errorf("the app has %s %q instead of %q; set it to $(%s) in the app's Info.plist", number.key, got, number.want, number.setting)
		}
	}
	return nil
}

const exportOptions = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>method</key>
	<string>developer-id</string>
	<key>destination</key>
	<string>export</string>
	<key>teamID</key>
	<string>TEAM</string>
</dict>
</plist>
`

// Export signs the archived app with team's Developer ID and returns its path,
// which is in dir.
func Export(ctx context.Context, archive, team, dir string) (string, error) {
	options := filepath.Join(dir, "ExportOptions.plist")
	if err := os.WriteFile(options, []byte(strings.Replace(exportOptions, "TEAM", team, 1)), 0o644); err != nil {
		return "", err
	}
	exported := filepath.Join(dir, "export")
	if err := xcodebuild(ctx, "-exportArchive", "-archivePath", archive, "-exportOptionsPlist", options, "-exportPath", exported); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(exported)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".app" {
			return filepath.Join(exported, e.Name()), nil
		}
	}
	return "", errors.New("Xcode exported no app")
}

// ArchivedApp returns the path of the app in the archive, which has the signature
// that the project gives it. It returns an error if other Macs could never open it.
func ArchivedApp(ctx context.Context, archive string) (string, error) {
	path, err := run(ctx, "plutil", "-extract", "ApplicationProperties.ApplicationPath", "raw", filepath.Join(archive, "Info.plist"))
	if err != nil {
		return "", fmt.Errorf("can't find the app in the archive: %w", err)
	}
	app := filepath.Join(archive, "Products", path)
	err = filepath.WalkDir(app, func(path string, _ fs.DirEntry, err error) error {
		if err != nil || filepath.Base(path) != "embedded.provisionprofile" {
			return err
		}
		profile, err := os.ReadFile(path)
		if err == nil && !strings.Contains(string(profile), "<key>ProvisionsAllDevices</key>") {
			err = errors.New("the app would only open on Macs registered with your team, because it uses a capability that needs a provisioning profile, such as iCloud or push notifications; release it without --no-notarize")
		}
		return err
	})
	if err != nil {
		return "", err
	}
	// Exporting would have signed the app again, but this app is released as it is.
	if _, err := run(ctx, "codesign", "--verify", "--deep", "--strict", app); err != nil {
		return "", fmt.Errorf("the app has no valid signature, so other Macs would say it's damaged; check that the project signs it (CODE_SIGNING_ALLOWED) and that no build script changes it afterwards: %w", err)
	}
	return app, nil
}

// Notarize has Apple check the app and waits for the result.
func Notarize(ctx context.Context, app, team string) error {
	upload := app + ".zip"
	if err := Zip(ctx, app, upload); err != nil {
		return err
	}
	// The exit code doesn't say whether the app was accepted, but the status does.
	out, submitErr := run(ctx, "xcrun", "notarytool", "submit", upload, "--keychain-profile", Profile(team), "--wait", "--output-format", "json")
	if errors.Is(submitErr, ErrInterrupted) && !strings.Contains(out, `"Accepted"`) {
		return submitErr
	}
	var result struct{ ID, Status string }
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		return errors.Join(submitErr, fmt.Errorf("can't read the answer from notarytool: %w", err))
	}
	if result.Status != "Accepted" {
		if result.ID == "" {
			return errors.Join(errors.New("Apple didn't notarize the app"), submitErr)
		}
		return fmt.Errorf("Apple didn't notarize the app (%s)%s", result.Status, issues(ctx, result.ID, team))
	}
	return nil
}

// StapleWait is the time between attempts to attach a notarization.
var StapleWait = 10 * time.Second

const stapleAttempts = 6

// Staple attaches Apple's approval to a notarized app, so that it opens without a
// warning. The approval can take a moment to show up on Apple's servers.
func Staple(ctx context.Context, app string) error {
	for attempt := 1; ; attempt++ {
		_, err := run(ctx, "xcrun", "stapler", "staple", app)
		if err == nil || ctx.Err() != nil || attempt == stapleAttempts {
			return err
		}
		select {
		case <-ctx.Done():
			return ErrInterrupted
		case <-time.After(StapleWait):
		}
	}
}

// issues lists what Apple found wrong with a submission.
func issues(ctx context.Context, id, team string) string {
	show := fmt.Sprintf("xcrun notarytool log %s --keychain-profile %s", id, Profile(team))
	out, err := run(ctx, "xcrun", "notarytool", "log", id, "--keychain-profile", Profile(team))
	var log struct {
		Issues []struct{ Path, Message string }
	}
	if err != nil || json.Unmarshal([]byte(out), &log) != nil || len(log.Issues) == 0 {
		return "; see why with " + show
	}
	var text strings.Builder
	for _, i := range log.Issues {
		fmt.Fprintf(&text, "\n  - %s: %s", i.Path, i.Message)
	}
	return ":" + text.String()
}

// Zip puts the app in a new zip file at path.
func Zip(ctx context.Context, app, path string) error {
	_, err := run(ctx, "ditto", "-c", "-k", "--sequesterRsrc", "--keepParent", app, path)
	if err != nil {
		os.Remove(path)
	}
	return err
}

// IsZip says whether the file at path is a zip that a release of one of the apps
// made: it's named after the app, which is all it holds.
func IsZip(path string, apps []string) bool {
	if filepath.Ext(path) != ".zip" {
		return false
	}
	files, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer files.Close()
	app := ""
	for _, f := range files.File {
		top, _, _ := strings.Cut(f.Name, "/")
		if top == "__MACOSX" { // where ditto keeps extended attributes
			continue
		}
		if app != "" && top != app {
			return false
		}
		app = top
	}
	name, ok := strings.CutSuffix(app, ".app")
	return ok && slices.Contains(apps, name) && strings.HasPrefix(filepath.Base(path), git.SafeName(name+"-"))
}

// KeepArchive copies the archive to where Xcode's Organizer looks for it.
func KeepArchive(ctx context.Context, archive, name string, now time.Time) (string, error) {
	folder, err := run(ctx, "defaults", "read", "com.apple.dt.Xcode", "IDECustomDistributionArchivesLocation")
	if err != nil || !filepath.IsAbs(folder) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		folder = filepath.Join(home, "Library", "Developer", "Xcode", "Archives")
	}
	kept := filepath.Join(folder, now.Format("2006-01-02"), name+" "+now.Format("15.04.05")+".xcarchive")
	if _, err := run(ctx, "ditto", archive, kept); err != nil {
		os.RemoveAll(kept)
		return "", err
	}
	return kept, nil
}

// ErrInterrupted means the person stopped the release.
var ErrInterrupted = errors.New("interrupted")

// command is a command that gets the chance to stop by itself when ctx ends.
func command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// run returns what a command prints, also when it fails.
func run(ctx context.Context, name string, args ...string) (string, error) {
	return capture(ctx, command(ctx, name, args...))
}

func capture(ctx context.Context, cmd *exec.Cmd) (string, error) {
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	if ctx.Err() != nil {
		return out, ErrInterrupted
	}
	// The command worked, but something it started is still running.
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	if err != nil {
		text := strings.TrimSpace(stderr.String())
		if text == "" {
			text = out
		}
		if text == "" {
			text = err.Error()
		}
		name := cmd.Args[0]
		if name == "xcrun" {
			name = cmd.Args[1]
		}
		return out, fmt.Errorf("%s: %s", name, text)
	}
	return out, nil
}

var errorLine = regexp.MustCompile(`(?:^|\s)error: `)

// xcodebuild runs a build. If it fails, the error has the lines that say why, and
// the place of the full log.
func xcodebuild(ctx context.Context, args ...string) error {
	log, err := os.CreateTemp("", "rampe-xcodebuild-*.log")
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := command(ctx, "xcodebuild", args...)
	cmd.Stdout, cmd.Stderr = log, log
	buildErr := cmd.Run()
	if ctx.Err() != nil {
		os.Remove(log.Name())
		return ErrInterrupted
	}
	if buildErr == nil {
		return os.Remove(log.Name())
	}

	data, err := os.ReadFile(log.Name())
	if err != nil {
		return errors.Join(buildErr, err)
	}
	var lines []string
	for line := range strings.Lines(string(data)) {
		if line = strings.TrimSpace(line); errorLine.MatchString(line) && !slices.Contains(lines, line) && len(lines) < 10 {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		lines = []string{buildErr.Error()}
	}
	return fmt.Errorf("xcodebuild failed:\n  %s\nFull log: %s", strings.Join(lines, "\n  "), log.Name())
}
