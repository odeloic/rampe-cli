package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odeloic/rampe-cli/internal/xcode"
)

const (
	projectFile = "Demo.xcodeproj/project.pbxproj"
	schemeDir   = "Demo.xcodeproj/xcshareddata/xcschemes/"
)

// demo is a project with a shared Demo scheme, and the given rampe.yml.
func demo(t *testing.T, yml string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, projectFile, pbxproj)
	write(t, dir, schemeDir+"Demo.xcscheme", scheme("A", "Release"))
	write(t, dir, "rampe.yml", yml)
	return dir
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func apply(t *testing.T, dir string, args ...string) string {
	t.Helper()
	code, out, errOut := run(dir, append([]string{"apply"}, args...)...)
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	return out
}

func bundleIDs(t *testing.T, dir string) map[string]string {
	t.Helper()
	p, err := xcode.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, s := range p.Schemes {
		ids[s.Name] = p.BundleID(s)
	}
	return ids
}

const twoSchemes = `team: ABCDE12345
schemes:
  Demo:
    bundle_id: com.example.demo
  Demo Dev:
    bundle_id: com.example.demo.dev
`

func TestApplyAddsScheme(t *testing.T) {
	dir := demo(t, twoSchemes)

	dry := apply(t, dir, "--dry-run")
	if read(t, dir, projectFile) != pbxproj || !strings.Contains(dry, "Dry run: 2 changes to apply, nothing written.") {
		t.Fatalf("dry run wrote something, or said:\n%s", dry)
	}

	want := `Demo.xcodeproj
  ~ Team     TEAM123456 → ABCDE12345
  + Scheme   Demo Dev (com.example.demo.dev)
  = Scheme   Demo, unchanged

Applied 2 changes.
`
	if out := apply(t, dir); out != want {
		t.Errorf("output:\n%s\nwant:\n%s", out, want)
	}
	ids := bundleIDs(t, dir)
	if ids["Demo"] != "com.example.demo" || ids["Demo Dev"] != "com.example.demo.dev" {
		t.Errorf("bundle IDs: %v", ids)
	}
	after := read(t, dir, projectFile)
	for _, text := range []string{
		"/* Project object */", "/* Release Demo Dev */", "com.example.demo.debug;",
		"com.example.demo.tests;", "com.example.demo.dev.tests;",
		"CODE_SIGN_STYLE = Automatic", "DEVELOPMENT_TEAM = ABCDE12345",
	} {
		if !strings.Contains(after, text) {
			t.Errorf("project is missing %q", text)
		}
	}
	if s := read(t, dir, schemeDir+"Demo Dev.xcscheme"); !strings.Contains(s, `<ArchiveAction buildConfiguration="Release Demo Dev"/>`) {
		t.Errorf("scheme uses the wrong configuration:\n%s", s)
	}

	if out := apply(t, dir); !strings.Contains(out, "Nothing to change.") || read(t, dir, projectFile) != after {
		t.Errorf("second run changed something:\n%s", out)
	}
}

func TestApplyChangesBundleID(t *testing.T) {
	dir := demo(t, "schemes:\n  Demo:\n    bundle_id: com.example.renamed\n")
	out := apply(t, dir)
	if !strings.Contains(out, "~ Scheme   Demo: bundle ID com.example.demo → com.example.renamed") ||
		!strings.Contains(out, "none in rampe.yml, signing left as it is") {
		t.Errorf("output:\n%s", out)
	}
	after := read(t, dir, projectFile)
	// Debug keeps its own ID, and nothing else moves.
	want := strings.NewReplacer("com.example.demo; };", "com.example.renamed; };", "com.example.demo.tests;", "com.example.renamed.tests;").Replace(pbxproj)
	if after != want {
		t.Errorf("project:\n%s", after)
	}
}

func contains(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestApplyNamesNewApp(t *testing.T) {
	dir := demo(t, strings.Replace(twoSchemes, "  Demo Dev:\n", "  Demo Dev:\n    name: Demo Dev\n", 1))
	apply(t, dir)
	after := read(t, dir, projectFile)
	contains(t, after,
		`PRODUCT_NAME = "Demo Dev";`, "PRODUCT_MODULE_NAME = Demo;",
		`TEST_HOST = "$(BUILT_PRODUCTS_DIR)/Demo Dev.app/$(BUNDLE_EXECUTABLE_FOLDER_PATH)/Demo Dev";`,
		`TEST_HOST = "$(BUILT_PRODUCTS_DIR)/Demo.app/$(BUNDLE_EXECUTABLE_FOLDER_PATH)/Demo";`)
	if out := apply(t, dir); !strings.Contains(out, "Nothing to change.") {
		t.Errorf("second run:\n%s", out)
	}
}

func TestApplyRenamesExistingApp(t *testing.T) {
	dir := demo(t, "schemes:\n  Demo:\n    name: New\n    bundle_id: com.example.demo\n")
	contains(t, apply(t, dir), "~ Scheme   Demo: name Demo → New", "Applied 1 change.")
	contains(t, read(t, dir, projectFile), "PRODUCT_NAME = New;", "/New.app/$(BUNDLE_EXECUTABLE_FOLDER_PATH)/New\"")
}

func TestApplyNamesPhoneApp(t *testing.T) {
	dir := demo(t, "schemes:\n  Demo:\n    name: New\n    bundle_id: com.example.demo\n")
	phone := strings.ReplaceAll(pbxproj, "SDKROOT = macosx;", `SDKROOT = iphoneos; INFOPLIST_KEY_CFBundleDisplayName = "My Demo"; INFOPLIST_FILE = Info.plist;`)
	write(t, dir, projectFile, phone)
	write(t, dir, "Info.plist", "<key>CFBundleDisplayName</key>\n<string>Fixed</string>")
	contains(t, apply(t, dir), "Demo: name My Demo → New", `! Name     Demo: Info.plist sets CFBundleDisplayName to "Fixed", which hides this name`)
	after := read(t, dir, projectFile)
	contains(t, after, "INFOPLIST_KEY_CFBundleDisplayName = New;")
	if strings.Contains(after, "PRODUCT_NAME") {
		t.Errorf("renamed the product too:\n%s", after)
	}
}

func TestInitThenApplyChangesNothing(t *testing.T) {
	dir := demo(t, "")
	if err := os.Remove(filepath.Join(dir, "rampe.yml")); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run(dir, "init"); code != 0 {
		t.Fatal(errOut)
	}
	contains(t, apply(t, dir), "= Scheme   Demo, unchanged")
}

func TestApplyKeepsUnlistedScheme(t *testing.T) {
	dir := demo(t, "schemes:\n  Demo:\n    bundle_id: com.example.demo\n")
	write(t, dir, schemeDir+"Old.xcscheme", scheme("A", "Release"))
	if out := apply(t, dir); !strings.Contains(out, "! Scheme   Old is not in rampe.yml, left in place") {
		t.Errorf("output:\n%s", out)
	}
	read(t, dir, schemeDir+"Old.xcscheme")
}

func TestApplyWithoutSharedSchemes(t *testing.T) {
	dir := demo(t, twoSchemes)
	if err := os.RemoveAll(filepath.Join(dir, "Demo.xcodeproj/xcshareddata")); err != nil {
		t.Fatal(err)
	}
	apply(t, dir)
	// Demo needs a file too, because Xcode stops making it up.
	if ids := bundleIDs(t, dir); len(ids) != 2 || ids["Demo"] != "com.example.demo" || ids["Demo Dev"] != "com.example.demo.dev" {
		t.Errorf("bundle IDs: %v", ids)
	}
}

func TestApplySigning(t *testing.T) {
	dir := demo(t, "team: ABCDE12345\nschemes:\n  Demo:\n    bundle_id: com.example.demo\n")
	manual := strings.Replace(pbxproj, "com.example.demo; };", `com.example.demo; CODE_SIGN_STYLE = Manual; };`, 1)
	local := strings.Replace(manual, "com.example.demo.debug;", `com.example.demo.debug; "CODE_SIGN_IDENTITY[sdk=macosx*]" = "-";`, 1)
	write(t, dir, projectFile, local)

	out, after := apply(t, dir), read(t, dir, projectFile)
	if !strings.Contains(out, "! Team     Demo Release uses manual signing, left as it is") || !strings.Contains(after, "CODE_SIGN_STYLE = Manual") {
		t.Errorf("manual signing was touched:\n%s", out)
	}
	if !strings.Contains(after, `"CODE_SIGN_IDENTITY[sdk=macosx*]" = "Apple Development"`) {
		t.Errorf("still signs to run locally:\n%s", after)
	}
}

func TestApplyErrors(t *testing.T) {
	tests := map[string]struct{ yml, want string }{
		"no schemes":     {"team: ABCDE12345\n", "has no schemes"},
		"bad team":       {"team: me\n", "not an Apple team ID"},
		"typo":           {"teams: ABCDE12345\n", "teams"},
		"scheme typo":    {"schemes:\n  Demo:\n    bundle: x\n", "line 3: unknown setting bundle in Demo"},
		"no bundle ID":   {"schemes:\n  Demo:\n", "Demo needs a bundle_id"},
		"bad bundle ID":  {"schemes:\n  Demo:\n    bundle_id: a b\n", "not a bundle ID"},
		"bad name":       {"schemes:\n  ../Demo:\n    bundle_id: a.b\n", "can't be a scheme name"},
		"bad app name":   {"schemes:\n  Demo:\n    name: a/b\n    bundle_id: a.b\n", "can't be an app name"},
		"shared name":    {"schemes:\n  Demo:\n    name: A\n    bundle_id: a.b\n  Same:\n    name: B\n    bundle_id: a.b\n", "can't have different names"},
		"twice":          {"schemes:\n  Demo:\n    bundle_id: a.b\n  demo:\n    bundle_id: a.c\n", "listed twice"},
		"shared release": {"schemes:\n  Demo:\n    bundle_id: a.b\n  Same:\n    bundle_id: a.c\n", "both archive with the Release configuration"},
		"not an app":     {"schemes:\n  Demo:\n    bundle_id: a.b\n  Tests:\n    bundle_id: a.c\n", "doesn't build an app"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := demo(t, tt.yml)
			write(t, dir, schemeDir+"Same.xcscheme", scheme("A", "Release"))
			write(t, dir, schemeDir+"Tests.xcscheme", scheme("T", "Release"))
			code, _, errOut := run(dir, "apply")
			if code != 1 || !strings.Contains(errOut, tt.want) {
				t.Errorf("code %d, stderr %q, want it to contain %q", code, errOut, tt.want)
			}
			if read(t, dir, projectFile) != pbxproj {
				t.Error("the project was changed")
			}
		})
	}

	if code, _, errOut := run(t.TempDir(), "apply"); code != 1 || !strings.Contains(errOut, "run rampe init") {
		t.Errorf("without rampe.yml: code %d, stderr %q", code, errOut)
	}
}
