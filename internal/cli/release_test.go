package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/odeloic/rampe-cli/internal/release"
)

// Stand-ins for Apple's tools, which need Xcode, a certificate and an account.
// Files in $FAKE change what they do, and $FAKE/log has the calls.
var fakes = map[string]string{
	"xcodebuild": `
echo "xcodebuild $*" >> "$FAKE/log"
case "$*" in
-version) ;;
*-alltargets*)
	cp "$2/project.pbxproj" "$FAKE/copy"
	echo left > "$TMPDIR/ResultBundle"
	[ -e "$FAKE/interrupt-check" ] && { kill -INT $PPID; exec sleep 5; }
	[ -e "$FAKE/resolved-$5" ] || { echo "error: the copy is broken" >&2; exit 65; }
	cat "$FAKE/resolved-$5" ;;
*-showBuildSettings*)
	cat "$FAKE/settings" ;;
*-exportArchive*)
	while [ $# -gt 0 ]; do [ "$1" = -exportPath ] && out=$2; shift; done
	mkdir -p "$out/Demo.app" && echo app > "$out/Demo.app/Demo" ;;
*)
	[ -e "$FAKE/interrupt-archive" ] && { kill -INT $PPID; exec sleep 5; }
	[ -e "$FAKE/touch" ] && echo "// edited" >> "$(cat "$FAKE/touch")"
	[ -e "$FAKE/broken" ] && { echo "Main.swift:1:1: error: no such thing"; exit 65; }
	for a in "$@"; do
		case "$a" in
		MARKETING_VERSION=*) version=${a#*=} ;;
		CURRENT_PROJECT_VERSION=*) build=${a#*=} ;;
		*.xcarchive) archive=$a ;;
		esac
	done
	[ -e "$FAKE/fixed" ] && build=7
	mkdir -p "$archive/Products/Applications/Demo.app" && echo app > "$archive/Products/Applications/Demo.app/Demo"
	[ -e "$FAKE/profile" ] && cp "$FAKE/profile" "$archive/Products/Applications/Demo.app/embedded.provisionprofile"
	echo "<plist version=\"1.0\"><dict><key>ApplicationProperties</key><dict><key>ApplicationPath</key><string>Applications/Demo.app</string><key>CFBundleShortVersionString</key><string>$version</string><key>CFBundleVersion</key><string>$build</string></dict></dict></plist>" > "$archive/Info.plist" ;;
esac`,
	"xcrun": `
echo "$*" >> "$FAKE/log"
case "$2" in
history) [ -e "$FAKE/no-credentials" ] && { echo "Error: No Keychain password item found for profile: x" >&2; exit 69; } ;;
submit) [ -e "$FAKE/rejected" ] && echo '{"id":"abc","status":"Invalid"}' || echo '{"id":"abc","status":"Accepted"}' ;;
staple)
	left=$(cat "$FAKE/staple-failures" 2>/dev/null || echo 0)
	[ "$left" -gt 0 ] && { echo $((left - 1)) > "$FAKE/staple-failures"; echo "Record not found" >&2; exit 65; } ;;
log) echo '{"issues":[{"path":"Demo.zip/Demo.app","message":"The signature is invalid."}]}' ;;
esac
exit 0`,
	"security": `[ -e "$FAKE/no-certificate" ] || echo '  1) ABC "Developer ID Application: Someone (TEAM123456)"'`,
	"codesign": `
echo "codesign $*" >> "$FAKE/log"
[ -e "$FAKE/bad-signature" ] && { echo "Demo.app: a sealed resource is missing or invalid" >&2; exit 1; }
exit 0`,
	"defaults": `echo "$FAKE/archives"`,
	"ditto": `
case "$*" in
*/.rampe-*.zip)
	for path in "$@"; do :; done
	[ -e "$FAKE/zip-fails" ] && { echo "disk full" >&2; exit 1; }
	[ -e "$FAKE/interrupt-zip" ] && { echo half > "$path"; kill -INT $PPID; exec sleep 5; } ;;
*/archives/*)
	[ -e "$FAKE/archive-fails" ] && { echo "disk full" >&2; exit 1; } ;;
esac
exec /usr/bin/ditto "$@"`,
}

// fakeTools is the folder with the stand-ins. All tests share it, because macOS
// takes a while to check each new program.
var fakeTools string

func TestMain(m *testing.M) {
	os.Exit(func() int {
		var err error
		if fakeTools, err = os.MkdirTemp("", "rampe-fakes-"); err != nil {
			panic(err)
		}
		defer os.RemoveAll(fakeTools)
		for name, script := range fakes {
			if err := os.WriteFile(filepath.Join(fakeTools, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
				panic(err)
			}
		}
		return m.Run()
	}())
}

// releasable is a project that is ready to release as Demo 1.2.0, build 41.
func releasable(t *testing.T) (dir, fake string) {
	t.Helper()
	if _, err := exec.LookPath("ditto"); err != nil {
		t.Skip("needs macOS")
	}
	dir, fake = demo(t, "team: TEAM123456\nschemes:\n  Demo:\n    bundle_id: com.example.demo\n"), t.TempDir()
	apply(t, dir)
	numbers := strings.NewReplacer(
		"PRODUCT_BUNDLE_IDENTIFIER = com.example.demo", "CURRENT_PROJECT_VERSION = 41; MARKETING_VERSION = 1.2.0; PRODUCT_BUNDLE_IDENTIFIER = com.example.demo")
	write(t, dir, projectFile, numbers.Replace(read(t, dir, projectFile)))
	settings(t, fake, "1.2.0", "41", "YES")
	wait := release.StapleWait
	release.StapleWait = 0
	t.Cleanup(func() { release.StapleWait = wait })
	t.Setenv("FAKE", fake)
	t.Setenv("PATH", fakeTools+":"+os.Getenv("PATH"))
	t.Setenv("TMPDIR", t.TempDir())
	// The repository this test is in, and the person's own git settings, don't matter.
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	return dir, fake
}

func settings(t *testing.T, fake, version, build, hardened string) {
	t.Helper()
	write(t, fake, "settings", `[{"target":"Demo","buildSettings":{"MARKETING_VERSION":"`+version+`","CURRENT_PROJECT_VERSION":"`+build+
		`","DEVELOPMENT_TEAM":"TEAM123456","ENABLE_HARDENED_RUNTIME":"`+hardened+`","FULL_PRODUCT_NAME":"Demo.app"}}]`)
}

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	gitRun(t, dir, "init", "--quiet")
	gitRun(t, dir, "config", "user.name", "Someone")
	gitRun(t, dir, "config", "user.email", "someone@example.com")
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "--quiet", "-m", "start")
}

func exists(paths ...string) bool {
	_, err := os.Stat(filepath.Join(paths...))
	return err == nil
}

func TestReleaseWithGit(t *testing.T) {
	dir, fake := releasable(t)
	gitInit(t, dir)

	code, out, errOut := run(dir, "release", "Demo")
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	contains(t, out, `Demo 1.2.0, build 41 → 42
  ✓ archived
  ✓ exported and signed
  ✓ notarized by Apple
  ✓ numbers saved to Demo.xcodeproj
  ✓ committed and tagged v1.2.0-42
`, "dist/Demo-1.2.0-42.zip")
	// Every configuration counts along, and so do the tests.
	after := read(t, dir, projectFile)
	if strings.Contains(after, "= 41;") || strings.Count(after, "CURRENT_PROJECT_VERSION = 42;") != 3 {
		t.Errorf("project:\n%s", after)
	}
	if got := gitRun(t, dir, "log", "-1", "--format=%s", "v1.2.0-42"); got != "chore: release Demo 1.2.0 (42)" {
		t.Errorf("commit %q", got)
	}
	if got := gitRun(t, dir, "status", "--porcelain"); got != "" {
		t.Errorf("left uncommitted: %s", got)
	}
	contains(t, gitRun(t, "/", "-C", dir, "show", "--stat", "--format="), "1 file changed")
	contains(t, read(t, fake, "log"), "notarytool submit", "--keychain-profile rampe-TEAM123456", "stapler staple")
	if kept, _ := filepath.Glob(filepath.Join(fake, "archives/*/Demo-1.2.0-42 *.xcarchive/Info.plist")); len(kept) != 1 {
		t.Errorf("archives: %v", kept)
	}

	// The output of one release doesn't block the next.
	settings(t, fake, "1.2.0", "42", "YES")
	if code, _, errOut := run(dir, "release", "Demo"); code != 0 {
		t.Errorf("second release: %s", errOut)
	}
}

func TestReleaseWithoutGit(t *testing.T) {
	dir, _ := releasable(t)
	target := filepath.Join(t.TempDir(), "new")
	code, out, errOut := run(dir, "release", "Demo", "--version", "2026.12/a b", "--build", "1.4b", "-o", target)
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	contains(t, out, "Demo 1.2.0 → 2026.12/a b, build 41 → 1.4b", "! Version", "! Build")
	contains(t, read(t, dir, projectFile), `MARKETING_VERSION = "2026.12/a b";`, "CURRENT_PROJECT_VERSION = 1.4b;")
	if !exists(target, "Demo-2026.12-a-b-1.4b.zip") || exists(dir, "dist") || strings.Contains(out, "tagged") {
		t.Errorf("output:\n%s", out)
	}
}

func TestReleaseFindsEveryProblemFirst(t *testing.T) {
	dir, fake := releasable(t)
	gitInit(t, dir)
	gitRun(t, dir, "tag", "v1.2.0-42")
	write(t, dir, "new.swift", "")
	write(t, fake, "no-certificate", "")
	write(t, fake, "no-credentials", "")
	settings(t, fake, "1.2.0", "41", "NO")
	code, _, errOut := run(dir, "release", "Demo")
	if code != 1 {
		t.Errorf("code %d", code)
	}
	contains(t, errOut, "?? new.swift", "tag v1.2.0-42 already exists", "Hardened Runtime", "certificate for team TEAM123456",
		"store-credentials rampe-TEAM123456 --team-id TEAM123456")
	if strings.Contains(read(t, fake, "log"), "-archivePath") {
		t.Error("it started building")
	}
}

func TestReleaseWithoutNotarizing(t *testing.T) {
	dir, fake := releasable(t)
	gitInit(t, dir)
	write(t, fake, "no-certificate", "")
	write(t, fake, "no-credentials", "")
	settings(t, fake, "1.2.0", "41", "NO")

	_, _, errOut := run(dir, "release", "Demo")
	contains(t, errOut, "docs/notarization.md", "add --no-notarize")

	// Only Macs in the team could open this one.
	write(t, fake, "profile", "<key>ProvisionedDevices</key>")
	code, _, errOut := run(dir, "release", "Demo", "--no-notarize")
	if code != 1 || exists(dir, "dist") || gitRun(t, dir, "status", "--porcelain") != "" {
		t.Errorf("code %d", code)
	}
	contains(t, errOut, "only open on Macs registered with your team")

	write(t, fake, "profile", "<key>ProvisionsAllDevices</key>")

	// Other Macs would call this one damaged.
	write(t, fake, "bad-signature", "")
	code, _, errOut = run(dir, "release", "Demo", "--no-notarize")
	if code != 1 || exists(dir, "dist") || gitRun(t, dir, "status", "--porcelain") != "" || gitRun(t, dir, "tag") != "" {
		t.Errorf("code %d", code)
	}
	contains(t, errOut, "no valid signature", "a sealed resource is missing or invalid")
	contains(t, read(t, fake, "log"), "codesign --verify --deep --strict ")
	if err := os.Remove(filepath.Join(fake, "bad-signature")); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := run(dir, "release", "Demo", "--no-notarize")
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	contains(t, out, "! Opening", "Privacy & Security", `
  ✓ archived
  ✓ numbers saved to Demo.xcodeproj
  ✓ committed and tagged v1.2.0-42
`)
	contains(t, gitRun(t, dir, "ls-files", "--others"), "dist/Demo-1.2.0-42.zip")
	if log := read(t, fake, "log"); strings.Contains(log, "submit") || strings.Contains(log, "-exportArchive") {
		t.Errorf("it used Apple's service or the certificate:\n%s", log)
	}
}

func TestFailedReleaseChangesNothing(t *testing.T) {
	tests := map[string]string{
		"broken":   "Main.swift:1:1: error: no such thing",
		"fixed":    `CFBundleVersion "7" instead of "42"`,
		"rejected": "Demo.zip/Demo.app: The signature is invalid.",
	}
	for cause, want := range tests {
		t.Run(cause, func(t *testing.T) {
			dir, fake := releasable(t)
			gitInit(t, dir)
			before := read(t, dir, projectFile)
			write(t, fake, cause, "")
			code, _, errOut := run(dir, "release", "Demo")
			if code != 1 {
				t.Errorf("code %d", code)
			}
			contains(t, errOut, want)
			if read(t, dir, projectFile) != before || exists(dir, "dist") || exists(fake, "archives") || gitRun(t, dir, "tag") != "" {
				t.Error("it changed something")
			}
		})
	}
}

func TestReleaseKeepsEditsMadeMeanwhile(t *testing.T) {
	dir, fake := releasable(t)
	gitInit(t, dir)
	write(t, fake, "touch", filepath.Join(dir, projectFile))
	code, _, errOut := run(dir, "release", "Demo")
	if code != 1 {
		t.Errorf("code %d", code)
	}
	contains(t, errOut, "nothing is committed or tagged")
	contains(t, read(t, dir, projectFile), "// edited", "CURRENT_PROJECT_VERSION = 42;")
	if gitRun(t, dir, "tag") != "" {
		t.Error("it tagged the release")
	}
}

func TestReleaseErrors(t *testing.T) {
	tests := map[string]struct {
		setup func(t *testing.T, dir, fake string)
		args  []string
		code  int
		want  string
	}{
		"no scheme":      {nil, nil, 2, "needs the name of a scheme"},
		"unknown scheme": {nil, []string{"Other"}, 1, "which has Demo"},
		"empty version":  {nil, []string{"Demo", "--version", ""}, 2, "--version is empty"},
		"bad build":      {nil, []string{"Demo", "--build", "$(X)"}, 2, "can't be a build"},
		"not applied": {func(t *testing.T, dir, _ string) {
			write(t, dir, "rampe.yml", "team: TEAM123456\nschemes:\n  Demo:\n    bundle_id: com.example.other\n")
		}, []string{"Demo"}, 1, "run rampe apply first"},
		"phone app": {func(t *testing.T, dir, _ string) {
			write(t, dir, projectFile, strings.ReplaceAll(read(t, dir, projectFile), "macosx", "iphoneos"))
		}, []string{"Demo"}, 1, "isn't a Mac app"},
		"build isn't a number": {func(t *testing.T, _, fake string) { settings(t, fake, "1.2.0", "1.4b", "YES") },
			[]string{"Demo"}, 1, "set the new one with --build"},
		"empty tag":   {nil, []string{"Demo", "--tag", ""}, 2, "--tag is empty"},
		"tag, no git": {nil, []string{"Demo", "--tag", "v1"}, 1, "--tag needs a git repository"},
		"numbers from elsewhere": {func(t *testing.T, _, fake string) { settings(t, fake, "1.2.0", "50", "YES") },
			[]string{"Demo"}, 1, ".xcconfig"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir, fake := releasable(t)
			if tt.setup != nil {
				tt.setup(t, dir, fake)
			}
			code, _, errOut := run(dir, append([]string{"release"}, tt.args...)...)
			if code != tt.code || !strings.Contains(errOut, tt.want) {
				t.Errorf("code %d, stderr %q, want %d and %q", code, errOut, tt.code, tt.want)
			}
		})
	}
}

// builds gives the build number that each of the project and its targets has itself.
func builds(t *testing.T, dir string, ids ...string) string {
	t.Helper()
	text := read(t, dir, projectFile)
	var found []string
	for _, id := range ids {
		config := regexp.MustCompile(`(?m)^\s*` + id + ` = .*$`).FindString(text)
		value := "-"
		if m := regexp.MustCompile(`CURRENT_PROJECT_VERSION = ([^;]*);`).FindStringSubmatch(config); m != nil {
			value = m[1]
		}
		found = append(found, value)
	}
	return strings.Join(found, " ")
}

// The numbers are those of the project, Demo, its widget and the widget's
// framework, and then Other and its widget. A dash is a target without its own.
func TestReleaseChangesTheRightNumbers(t *testing.T) {
	tests := map[string]struct{ before, after string }{
		"other app has its own":            {"- 41 41 41 41 41", "- 42 42 42 41 41"},
		"widget inherits the old one":      {"41 41 - - 41 41", "41 42 42 42 41 41"},
		"all share the project's":          {"41 - - - - -", "42 - - - - -"},
		"only the other widget shares it":  {"41 - - - 41 -", "41 42 42 42 41 -"},
		"only the other app shares it":     {"41 - - - - 41", "41 42 42 42 - 41"},
		"other app shares nothing":         {"41 - - - 7 7", "42 - - - 7 7"},
		"extension with a different build": {"- 41 7 41 41 41", "- 42 7 42 41 41"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir, _ := releasable(t)
			var numbers []any
			for _, n := range strings.Fields(tt.before) {
				if n == "-" {
					numbers = append(numbers, "")
				} else {
					numbers = append(numbers, "CURRENT_PROJECT_VERSION = "+n+";")
				}
			}
			project := fmt.Sprintf(`{ objects = {
		P = {isa = PBXProject; buildConfigurationList = PL; targets = (A, W, F, B, V); };
		A = {isa = PBXNativeTarget; name = Demo; buildConfigurationList = AL; dependencies = (AW); productType = "com.apple.product-type.application"; };
		W = {isa = PBXNativeTarget; name = Widget; buildConfigurationList = WL; buildPhases = (WP); productType = "com.apple.product-type.app-extension"; };
		F = {isa = PBXNativeTarget; name = Kit; buildConfigurationList = FL; productReference = FF; productType = "com.apple.product-type.framework"; };
		B = {isa = PBXNativeTarget; name = Other; buildConfigurationList = BL; dependencies = (BV); productType = "com.apple.product-type.application"; };
		V = {isa = PBXNativeTarget; name = OtherWidget; buildConfigurationList = VL; productType = "com.apple.product-type.app-extension"; };
		AW = {isa = PBXTargetDependency; target = W; };
		BV = {isa = PBXTargetDependency; targetProxy = BX; };
		BX = {isa = PBXContainerItemProxy; remoteGlobalIDString = V; };
		WP = {isa = PBXFrameworksBuildPhase; files = (WF); };
		WF = {isa = PBXBuildFile; fileRef = FF; };
		PL = {isa = XCConfigurationList; buildConfigurations = (PR); defaultConfigurationName = Release; };
		AL = {isa = XCConfigurationList; buildConfigurations = (AR); defaultConfigurationName = Release; };
		WL = {isa = XCConfigurationList; buildConfigurations = (WR); defaultConfigurationName = Release; };
		FL = {isa = XCConfigurationList; buildConfigurations = (FR); defaultConfigurationName = Release; };
		BL = {isa = XCConfigurationList; buildConfigurations = (BR); defaultConfigurationName = Release; };
		VL = {isa = XCConfigurationList; buildConfigurations = (VR); defaultConfigurationName = Release; };
		PR = {isa = XCBuildConfiguration; name = Release; buildSettings = {SDKROOT = macosx; DEVELOPMENT_TEAM = TEAM123456; CODE_SIGN_STYLE = Automatic; %s }; };
		AR = {isa = XCBuildConfiguration; name = Release; buildSettings = {PRODUCT_BUNDLE_IDENTIFIER = com.example.demo; %s }; };
		WR = {isa = XCBuildConfiguration; name = Release; buildSettings = {%s }; };
		FR = {isa = XCBuildConfiguration; name = Release; buildSettings = {%s }; };
		BR = {isa = XCBuildConfiguration; name = Release; buildSettings = {%s }; };
		VR = {isa = XCBuildConfiguration; name = Release; buildSettings = {%s }; };
	}; rootObject = P; }`, numbers...)
			write(t, dir, projectFile, project)
			if code, _, errOut := run(dir, "release", "Demo"); code != 0 {
				t.Fatal(errOut)
			}
			if got := builds(t, dir, "PR", "AR", "WR", "FR", "BR", "VR"); got != tt.after {
				t.Errorf("builds %s, want %s", got, tt.after)
			}
		})
	}
}

func TestReleaseLeavesNumbersFromElsewhere(t *testing.T) {
	dir, _ := releasable(t)
	project := strings.ReplaceAll(read(t, dir, projectFile), "MARKETING_VERSION = 1.2.0;", `MARKETING_VERSION = "$(APP_VERSION)";`)
	write(t, dir, projectFile, project)

	// It can stay the same, but Rampe can't change it.
	code, _, errOut := run(dir, "release", "Demo", "--version", "1.3.0")
	if code != 1 || strings.Contains(errOut, "CURRENT_PROJECT_VERSION") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
	contains(t, errOut, "MARKETING_VERSION ($(APP_VERSION) in the project)", "set MARKETING_VERSION to 1.3.0")
	if code, _, errOut := run(dir, "release", "Demo"); code != 0 {
		t.Fatal(errOut)
	}
	if want := strings.ReplaceAll(project, "= 41;", "= 42;"); read(t, dir, projectFile) != want {
		t.Errorf("project:\n%s", read(t, dir, projectFile))
	}
}

func TestReleaseNamesEverySettingToEdit(t *testing.T) {
	dir, fake := releasable(t)
	settings(t, fake, "2.0", "50", "YES")
	code, _, errOut := run(dir, "release", "Demo", "--version", "2.1")
	if code != 1 {
		t.Errorf("code %d", code)
	}
	contains(t, errOut, "MARKETING_VERSION to 2.1", "CURRENT_PROJECT_VERSION to 51")
	if strings.Contains(read(t, fake, "log"), "-archivePath") {
		t.Error("it started building")
	}
	// Once they are edited, there is nothing left for Rampe to save.
	settings(t, fake, "2.1", "51", "YES")
	before := read(t, dir, projectFile)
	if code, _, errOut := run(dir, "release", "Demo", "--version", "2.1", "--build", "51"); code != 0 || read(t, dir, projectFile) != before {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
}

func TestReleaseNoticesSourceEditedWhileArchiving(t *testing.T) {
	dir, fake := releasable(t)
	write(t, dir, "Main.swift", "")
	gitInit(t, dir)
	write(t, fake, "touch", filepath.Join(dir, "Main.swift"))
	code, out, errOut := run(dir, "release", "Demo")
	if code != 1 {
		t.Errorf("code %d", code)
	}
	contains(t, out, "! Git      changed while archiving")
	contains(t, errOut, "nothing is committed or tagged", " M Main.swift")
	if gitRun(t, dir, "tag") != "" || gitRun(t, dir, "rev-list", "--count", "HEAD") != "1" {
		t.Error("it was recorded in git")
	}
}

func TestReleaseSeesNewFilesThatGitHides(t *testing.T) {
	dir, _ := releasable(t)
	gitInit(t, dir)
	gitRun(t, dir, "config", "status.showUntrackedFiles", "no")
	write(t, dir, "new.swift", "")
	code, _, errOut := run(dir, "release", "Demo")
	if code != 1 || !strings.Contains(errOut, "?? new.swift") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
}

func TestReleaseWithTag(t *testing.T) {
	dir, fake := releasable(t)
	gitInit(t, dir)
	code, out, errOut := run(dir, "release", "Demo", "--version", "1.3.0", "--tag", "demo/v1.3.0")
	if code != 0 {
		t.Fatal(errOut)
	}
	contains(t, out, "committed and tagged demo/v1.3.0")
	if got := gitRun(t, dir, "tag"); got != "demo/v1.3.0" {
		t.Errorf("tags %q", got)
	}

	settings(t, fake, "1.3.0", "42", "YES")
	gitRun(t, dir, "tag", "v1.3.0-43")
	write(t, fake, "log", "")
	for tag, want := range map[string]string{
		"demo/v1.3.0": "tag demo/v1.3.0 already exists; use another --tag",
		"demo":        "next to the tag demo/v1.3.0",
		"my tag":      `can't have a tag named "my tag"`,
		"-v1":         `can't have a tag named "-v1"`,
		"":            "tag v1.3.0-43 already exists; use another --version or --build, or name the tag yourself with --tag",
	} {
		args := []string{"release", "Demo"}
		if tag != "" {
			args = append(args, "--tag", tag)
		}
		if code, _, errOut := run(dir, args...); code != 1 || !strings.Contains(errOut, want) {
			t.Errorf("%q: code %d, stderr %q", tag, code, errOut)
		}
	}
	if strings.Contains(read(t, fake, "log"), "-archivePath") {
		t.Error("it started building")
	}
}

func TestReleaseIgnoresOnlyItsOwnZips(t *testing.T) {
	dir, fake := releasable(t)
	gitInit(t, dir)
	for _, build := range []string{"41", "42"} {
		settings(t, fake, "1.2.0", build, "YES")
		if code, _, errOut := run(dir, "release", "Demo", "-o", "my releases"); code != 0 {
			t.Fatalf("after build %s: %s", build, errOut)
		}
	}
	settings(t, fake, "1.2.0", "43", "YES")
	write(t, dir, "my releases/New.swift", "")
	write(t, dir, "my releases/Demo-1.2.0-9.zip", "not an app")
	code, _, errOut := run(dir, "release", "Demo", "-o", "my releases")
	if code != 1 || strings.Contains(errOut, "Demo-1.2.0-42.zip") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
	contains(t, errOut, "?? my releases/New.swift", "?? my releases/Demo-1.2.0-9.zip")
}

func TestReleaseInAFolderOfARepository(t *testing.T) {
	dir, fake := releasable(t)
	root := filepath.Dir(dir)
	// The stand-ins' own files are next to the project.
	write(t, root, ".gitignore", "/*\n!/.gitignore\n!/all releases\n!/"+filepath.Base(dir)+"\n")
	gitInit(t, root)
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	output := filepath.Join(root, "all releases")
	for _, build := range []string{"41", "42"} {
		settings(t, fake, "1.2.0", build, "YES")
		if code, _, errOut := run(dir, "release", "Demo", "-o", output); code != 0 {
			t.Fatalf("after build %s: %s", build, errOut)
		}
	}
	write(t, output, "New.swift", "")
	settings(t, fake, "1.2.0", "43", "YES")
	if code, _, errOut := run(dir, "release", "Demo"); code != 1 || !strings.Contains(errOut, "?? all releases/New.swift") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
}

func TestReleaseChecksTheOutputFolderFirst(t *testing.T) {
	dir, fake := releasable(t)
	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	for _, output := range []string{locked, filepath.Join(locked, "new"), filepath.Join(dir, "rampe.yml", "new")} {
		code, _, errOut := run(dir, "release", "Demo", "-o", output)
		if code != 1 || !strings.Contains(errOut, "can't save the app in "+output) {
			t.Errorf("code %d, stderr %q", code, errOut)
		}
	}
	if strings.Contains(read(t, fake, "log"), "-archivePath") {
		t.Error("it started building")
	}
}

// workFolders lists the temporary folders that releases left behind.
func workFolders(t *testing.T) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(os.Getenv("TMPDIR"), "rampe-release-*"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestReleaseKeepsAcceptedApp(t *testing.T) {
	for cause, value := range map[string]string{"staple-failures": "99", "zip-fails": "", "archive-fails": "", "interrupt-zip": ""} {
		t.Run(cause, func(t *testing.T) {
			dir, fake := releasable(t)
			before := read(t, dir, projectFile)
			write(t, fake, cause, value)
			code, _, errOut := run(dir, "release", "Demo")
			work := workFolders(t)
			if code != 1 || len(work) != 1 || !exists(work[0], "export/Demo.app/Demo") || !exists(work[0], "app.xcarchive") {
				t.Fatalf("code %d, stderr %q, kept %v", code, errOut, work)
			}
			contains(t, errOut, "kept with its archive in "+work[0])
			if exists(dir, "dist") || read(t, dir, projectFile) != before {
				t.Error("it left a zip or changed the project")
			}
		})
	}
}

func TestReleaseRetriesStapling(t *testing.T) {
	dir, fake := releasable(t)
	write(t, fake, "staple-failures", "2")
	if code, _, errOut := run(dir, "release", "Demo"); code != 0 {
		t.Fatal(errOut)
	}
	if got := strings.Count(read(t, fake, "log"), "stapler staple"); got != 3 {
		t.Errorf("stapled %d times", got)
	}
	if work := workFolders(t); len(work) != 0 {
		t.Errorf("left %v", work)
	}
}

func TestInterruptedBuildLeavesNothing(t *testing.T) {
	dir, fake := releasable(t)
	write(t, fake, "interrupt-archive", "")
	code, _, errOut := run(dir, "release", "Demo")
	if code == 0 || !strings.Contains(errOut, "interrupted") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
	if work := workFolders(t); len(work) != 0 || exists(dir, "dist") {
		t.Errorf("left %v", work)
	}
}

func TestReleaseWithManualSigning(t *testing.T) {
	dir, fake := releasable(t)
	manual := strings.Replace(read(t, fake, "settings"), `"DEVELOPMENT_TEAM"`, `"CODE_SIGN_STYLE":"Manual","PROVISIONING_PROFILE_SPECIFIER":"Demo Direct","DEVELOPMENT_TEAM"`, 1)
	write(t, fake, "settings", manual)
	write(t, fake, "no-certificate", "")
	code, _, errOut := run(dir, "release", "Demo")
	if code != 1 || strings.Contains(read(t, fake, "log"), "-archivePath") {
		t.Errorf("code %d", code)
	}
	contains(t, errOut, "provisioning profile Demo Direct", "certificate for team")

	if err := os.Remove(filepath.Join(fake, "no-certificate")); err != nil {
		t.Fatal(err)
	}
	write(t, fake, "settings", strings.Replace(manual, "Demo Direct", "", 1))
	if code, _, errOut := run(dir, "release", "Demo"); code != 0 {
		t.Errorf("without a profile: %s", errOut)
	}
}

// withConfigFile gives Demo a widget that has an .xcconfig file and no numbers of
// its own, or gives that file to Demo itself. The project has build 41.
func withConfigFile(t *testing.T, dir, target string) {
	t.Helper()
	project := read(t, dir, projectFile)
	project = strings.ReplaceAll(project, "SDKROOT = macosx;", "SDKROOT = macosx; CURRENT_PROJECT_VERSION = 41;")
	project = strings.Replace(project, "targets = (A, T);", `mainGroup = G; packageReferences = (K); targets = (A, T, W);`, 1)
	project = strings.Replace(project, "name = Demo;", "name = Demo; dependencies = (AW); packageProductDependencies = (KP);", 1)
	widget := `
		G = {isa = PBXGroup; children = (X, "S-1"); sourceTree = "<group>"; };
		X = {isa = PBXFileReference; path = Widget.xcconfig; sourceTree = "<group>"; };
		"S-1" = {isa = PBXFileReference; lastKnownFileType = wrapper; path = LocalPackage; sourceTree = "<group>"; };
		AW = {isa = PBXTargetDependency; target = W; };
		W = {isa = PBXNativeTarget; name = Widget; buildConfigurationList = WL; productType = "com.apple.product-type.app-extension"; };
		WL = {isa = XCConfigurationList; buildConfigurations = (WD, WR); defaultConfigurationName = Release; };
		WD = {isa = XCBuildConfiguration; name = Debug; buildSettings = {CODE_SIGN_STYLE = Automatic; DEVELOPMENT_TEAM = TEAM123456; PRODUCT_NAME = Widget; }; };
		WR = {isa = XCBuildConfiguration; name = Release; buildSettings = {CODE_SIGN_STYLE = Automatic; DEVELOPMENT_TEAM = TEAM123456; PRODUCT_NAME = Widget; }; };
	};
	rootObject`
	project = strings.Replace(project, "\n\t};\n\trootObject", widget, 1)
	ids := "WD WR"
	if target == "Demo" {
		ids = "AD AR"
		project = regexp.MustCompile(`(?m)^(\s*A[DR] = .*?)CURRENT_PROJECT_VERSION = 41;`).ReplaceAllString(project, "$1")
	}
	for _, id := range strings.Fields(ids) {
		project = strings.Replace(project, id+" = {isa = XCBuildConfiguration;", id+" = {isa = XCBuildConfiguration; baseConfigurationReference = X;", 1)
	}
	write(t, dir, projectFile, project)
}

// resolved is what Xcode says about the copy of the project.
func resolved(t *testing.T, fake, configuration, target, build string) {
	t.Helper()
	write(t, fake, "resolved-"+configuration, `[{"target":"`+target+`","buildSettings":{"CURRENT_PROJECT_VERSION":"`+build+`"}}]`)
}

func TestReleaseLeavesExtensionNumbersFromConfigFiles(t *testing.T) {
	tests := map[string]struct {
		debug, release string // what the widget resolves to
		after          string // the widget's own numbers
		says           string
	}{
		"different number":     {"7", "7", "- -", "Widget takes CURRENT_PROJECT_VERSION from an .xcconfig file in Debug and Release"},
		"same number":          {"41", "41", "- -", "in Debug and Release"},
		"without the number":   {"rampe-marker", "rampe-marker", "42 42", ""},
		"inherited with more":  {"rampe-marker.1", "rampe-marker.1", "- -", "in Debug and Release"},
		"only in debug":        {"7", "rampe-marker", "- 42", "in Debug, so"},
		"only in release":      {"rampe-marker", "7", "42 -", "in Release, so"},
		"already the new one":  {"42", "42", "- -", ""},
		"set to nothing there": {"", "", "- -", "in Debug and Release"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir, fake := releasable(t)
			withConfigFile(t, dir, "Widget")
			resolved(t, fake, "Debug", "Widget", tt.debug)
			resolved(t, fake, "Release", "Widget", tt.release)
			code, out, errOut := run(dir, "release", "Demo")
			if code != 0 {
				t.Fatal(errOut)
			}
			if got := builds(t, dir, "WD", "WR", "AR", "PR"); got != tt.after+" 42 41" {
				t.Errorf("builds %s", got)
			}
			if !strings.Contains(out, tt.says) || tt.says == "" && strings.Contains(out, ".xcconfig") {
				t.Errorf("output:\n%s", out)
			}
		})
	}
}

func TestReleaseRefusesAppNumberFromConfigFile(t *testing.T) {
	dir, fake := releasable(t)
	withConfigFile(t, dir, "Demo")
	before := read(t, dir, projectFile)
	resolved(t, fake, "Debug", "Demo", "41")
	resolved(t, fake, "Release", "Demo", "41")
	code, _, errOut := run(dir, "release", "Demo")
	if code != 1 || read(t, dir, projectFile) != before || strings.Contains(read(t, fake, "log"), "-archivePath") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
	contains(t, errOut, "set CURRENT_PROJECT_VERSION to 42 there yourself")

	// Nothing stands in the way if the file doesn't have the number.
	resolved(t, fake, "Debug", "Demo", "rampe-marker")
	resolved(t, fake, "Release", "Demo", "rampe-marker")
	if code, _, errOut := run(dir, "release", "Demo"); code != 0 {
		t.Fatal(errOut)
	}
	if got := builds(t, dir, "PD", "PR", "AD", "AR"); got != "42 42 - -" {
		t.Errorf("builds %s", got)
	}
}

func TestReleaseChecksConfigFilesInACopy(t *testing.T) {
	dir, fake := releasable(t)
	withConfigFile(t, dir, "Widget")
	resolved(t, fake, "Debug", "Widget", "7")
	resolved(t, fake, "Release", "Widget", "7")
	if code, _, errOut := run(dir, "release", "Demo"); code != 0 {
		t.Fatal(errOut)
	}
	copied := read(t, fake, "copy")
	contains(t, copied, "projectDirPath = "+dir+";", `CURRENT_PROJECT_VERSION = "rampe-marker"`, "targets = (W)",
		"packageReferences = ()", "children = (X)", "MARKETING_VERSION = 1.2.0")

	// No check is needed for numbers that stay, or that the target has itself.
	if err := os.Remove(filepath.Join(fake, "copy")); err != nil {
		t.Fatal(err)
	}
	settings(t, fake, "1.2.0", "42", "YES")
	if code, _, errOut := run(dir, "release", "Demo", "--build", "42", "-o", "again"); code != 0 {
		t.Fatal(errOut)
	}
	own := strings.ReplaceAll(read(t, dir, projectFile), "PRODUCT_NAME = Widget;", "PRODUCT_NAME = Widget; CURRENT_PROJECT_VERSION = 42;")
	write(t, dir, projectFile, own)
	if code, _, errOut := run(dir, "release", "Demo"); code != 0 {
		t.Fatal(errOut)
	}
	if exists(fake, "copy") {
		t.Error("it made a copy")
	}
}

func TestReleaseStopsWhenTheCheckFails(t *testing.T) {
	for cause, want := range map[string]string{"": "error: the copy is broken", "interrupt-check": "interrupted"} {
		t.Run(want, func(t *testing.T) {
			dir, fake := releasable(t)
			withConfigFile(t, dir, "Widget")
			if cause != "" {
				write(t, fake, cause, "")
			}
			code, _, errOut := run(dir, "release", "Demo")
			if code != 1 || !strings.Contains(errOut, want) || strings.Contains(read(t, fake, "log"), "-archivePath") {
				t.Errorf("code %d, stderr %q", code, errOut)
			}
			if cause == "" {
				contains(t, errOut, "own build settings:\n  - CURRENT_PROJECT_VERSION in Widget (Debug, Release)")
			}
			if left, _ := filepath.Glob(filepath.Join(os.Getenv("TMPDIR"), "*")); len(left) != 0 {
				t.Errorf("left %v", left)
			}
		})
	}
}
