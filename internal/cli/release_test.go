package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Stand-ins for Apple's tools, which need Xcode, a certificate and an account.
// Files in $FAKE change what they do, and $FAKE/log has the calls.
var fakes = map[string]string{
	"xcodebuild": `
echo "xcodebuild $*" >> "$FAKE/log"
case "$*" in
-version) ;;
*-showBuildSettings*)
	cat "$FAKE/settings" ;;
*-exportArchive*)
	while [ $# -gt 0 ]; do [ "$1" = -exportPath ] && out=$2; shift; done
	mkdir -p "$out/Demo.app" && echo app > "$out/Demo.app/Demo" ;;
*)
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
	mkdir -p "$archive"
	echo "<plist version=\"1.0\"><dict><key>ApplicationProperties</key><dict><key>CFBundleShortVersionString</key><string>$version</string><key>CFBundleVersion</key><string>$build</string></dict></dict></plist>" > "$archive/Info.plist" ;;
esac`,
	"xcrun": `
echo "$*" >> "$FAKE/log"
case "$2" in
history) [ -e "$FAKE/no-credentials" ] && { echo "Error: No Keychain password item found for profile: x" >&2; exit 69; } ;;
submit) [ -e "$FAKE/rejected" ] && echo '{"id":"abc","status":"Invalid"}' || echo '{"id":"abc","status":"Accepted"}' ;;
log) echo '{"issues":[{"path":"Demo.zip/Demo.app","message":"The signature is invalid."}]}' ;;
esac
exit 0`,
	"security": `[ -e "$FAKE/no-certificate" ] || echo '  1) ABC "Developer ID Application: Someone (TEAM123456)"'`,
	"defaults": `echo "$FAKE/archives"`,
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
	for name, script := range fakes {
		write(t, fake, "bin/"+name, "#!/bin/sh\n"+script+"\n")
		if err := os.Chmod(filepath.Join(fake, "bin", name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FAKE", fake)
	t.Setenv("PATH", filepath.Join(fake, "bin")+":"+os.Getenv("PATH"))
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
