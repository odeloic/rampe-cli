// Package release runs Apple's tools to turn a scheme into a signed and notarized
// Mac app.
package release

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const macOS = "generic/platform=macOS"

// CheckXcode returns an error if xcodebuild can't run.
func CheckXcode() error {
	if _, err := run("xcodebuild", "-version"); err != nil {
		return fmt.Errorf("a release needs Xcode: %w", err)
	}
	return nil
}

// Settings returns the build settings that a target archives with, as Xcode works
// them out.
func Settings(project, scheme, target string) (map[string]string, error) {
	out, err := run("xcodebuild", "-project", project, "-scheme", scheme, "-destination", macOS, "-showBuildSettings", "-json", "archive")
	if err != nil {
		return nil, err
	}
	var targets []struct {
		Target   string            `json:"target"`
		Settings map[string]string `json:"buildSettings"`
	}
	if err := json.Unmarshal([]byte(out), &targets); err != nil {
		return nil, fmt.Errorf("can't read the build settings from xcodebuild: %w", err)
	}
	for _, t := range targets {
		if t.Target == target {
			return t.Settings, nil
		}
	}
	return nil, fmt.Errorf("xcodebuild gave no build settings for %s", target)
}

// HasDeveloperID says whether the keychain has a valid Developer ID Application
// certificate of team, with its private key.
func HasDeveloperID(team string) (bool, error) {
	out, err := run("security", "find-identity", "-v", "-p", "codesigning")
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
	_, err := run("xcrun", "notarytool", "history", "--keychain-profile", Profile(team), "--output-format", "json")
	if err != nil && strings.Contains(err.Error(), "No Keychain password item found") {
		return ErrNoCredentials
	}
	return err
}

// Archive builds scheme with the given version and build number, without changing
// the project, and checks that the app really has them.
func Archive(project, scheme, version, build, archive string) error {
	err := xcodebuild("-project", project, "-scheme", scheme, "-destination", macOS, "-archivePath", archive,
		"archive", "MARKETING_VERSION="+version, "CURRENT_PROJECT_VERSION="+build)
	if err != nil {
		return err
	}
	for _, number := range []struct{ key, want, setting string }{
		{"CFBundleShortVersionString", version, "MARKETING_VERSION"},
		{"CFBundleVersion", build, "CURRENT_PROJECT_VERSION"},
	} {
		got, err := run("plutil", "-extract", "ApplicationProperties."+number.key, "raw", filepath.Join(archive, "Info.plist"))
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
func Export(archive, team, dir string) (string, error) {
	options := filepath.Join(dir, "ExportOptions.plist")
	if err := os.WriteFile(options, []byte(strings.Replace(exportOptions, "TEAM", team, 1)), 0o644); err != nil {
		return "", err
	}
	exported := filepath.Join(dir, "export")
	if err := xcodebuild("-exportArchive", "-archivePath", archive, "-exportOptionsPlist", options, "-exportPath", exported); err != nil {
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

// Notarize has Apple check the app, waits for the result and attaches it to the
// app, so that it opens without a warning.
func Notarize(app, team string) error {
	upload := app + ".zip"
	if err := Zip(app, upload); err != nil {
		return err
	}
	// The exit code doesn't say whether the app was accepted, but the status does.
	out, submitErr := run("xcrun", "notarytool", "submit", upload, "--keychain-profile", Profile(team), "--wait", "--output-format", "json")
	var result struct{ ID, Status string }
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		return errors.Join(submitErr, fmt.Errorf("can't read the answer from notarytool: %w", err))
	}
	if result.Status != "Accepted" {
		if result.ID == "" {
			return errors.Join(errors.New("Apple didn't notarize the app"), submitErr)
		}
		return fmt.Errorf("Apple didn't notarize the app (%s)%s", result.Status, issues(result.ID, team))
	}
	_, err := run("xcrun", "stapler", "staple", app)
	return err
}

// issues lists what Apple found wrong with a submission.
func issues(id, team string) string {
	show := fmt.Sprintf("xcrun notarytool log %s --keychain-profile %s", id, Profile(team))
	out, err := run("xcrun", "notarytool", "log", id, "--keychain-profile", Profile(team))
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
func Zip(app, path string) error {
	_, err := run("ditto", "-c", "-k", "--sequesterRsrc", "--keepParent", app, path)
	if err != nil {
		os.Remove(path)
	}
	return err
}

// KeepArchive copies the archive to where Xcode's Organizer looks for it.
func KeepArchive(archive, name string, now time.Time) (string, error) {
	folder, err := run("defaults", "read", "com.apple.dt.Xcode", "IDECustomDistributionArchivesLocation")
	if err != nil || !filepath.IsAbs(folder) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		folder = filepath.Join(home, "Library", "Developer", "Xcode", "Archives")
	}
	kept := filepath.Join(folder, now.Format("2006-01-02"), name+" "+now.Format("15.04.05")+".xcarchive")
	if _, err := run("ditto", archive, kept); err != nil {
		os.RemoveAll(kept)
		return "", err
	}
	return kept, nil
}

// run returns what a command prints, also when it fails.
func run(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	if err != nil {
		text := strings.TrimSpace(stderr.String())
		if text == "" {
			text = out
		}
		if text == "" {
			text = err.Error()
		}
		if name == "xcrun" {
			name = args[0]
		}
		return out, fmt.Errorf("%s: %s", name, text)
	}
	return out, nil
}

var errorLine = regexp.MustCompile(`(?:^|\s)error: `)

// xcodebuild runs a build. If it fails, the error has the lines that say why, and
// the place of the full log.
func xcodebuild(args ...string) error {
	log, err := os.CreateTemp("", "rampe-xcodebuild-*.log")
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command("xcodebuild", args...)
	cmd.Stdout, cmd.Stderr = log, log
	buildErr := cmd.Run()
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
