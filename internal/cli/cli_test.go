package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const pbxproj = `// !$*UTF8*$!
{
	objects = {
		P /* Project object */ = {isa = PBXProject; buildConfigurationList = PL; targets = (A, T); };
		A /* Demo */ = {isa = PBXNativeTarget; name = Demo; buildConfigurationList = AL; productType = "com.apple.product-type.application"; };
		T /* DemoTests */ = {isa = PBXNativeTarget; name = DemoTests; buildConfigurationList = AL; productType = "com.apple.product-type.bundle.unit-test"; };
		PL = {isa = XCConfigurationList; buildConfigurations = (PD, PR); };
		AL = {isa = XCConfigurationList; buildConfigurations = (AD, AR); };
		PD = {isa = XCBuildConfiguration; name = Debug; buildSettings = {SDKROOT = macosx; }; };
		PR = {isa = XCBuildConfiguration; name = Release; buildSettings = {SDKROOT = macosx; DEVELOPMENT_TEAM = TEAM123456; }; };
		AD = {isa = XCBuildConfiguration; name = Debug; buildSettings = {CODE_SIGN_IDENTITY = "-"; PRODUCT_BUNDLE_IDENTIFIER = com.example.demo; LD_RUNPATH_SEARCH_PATHS = ("$(inherited)", "@executable_path"); }; };
		AR = {isa = XCBuildConfiguration; name = Release; buildSettings = {PRODUCT_BUNDLE_IDENTIFIER = com.example.demo; }; };
	};
	rootObject = P /* Project object */;
}
`

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func run(dir string, args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Run(args, dir, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestInitReadsXcodeProject(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "Demo.xcodeproj/project.pbxproj", pbxproj)
	write(t, dir, "Demo.xcodeproj/xcshareddata/xcschemes/Demo.xcscheme", "")

	code, out, errOut := run(dir, "init")
	want := `Found Demo.xcodeproj

Demo
  Platform     macOS
  Debug        com.example.demo, signed to run locally, no team
  Release      com.example.demo, team TEAM123456

  Schemes      Demo

Nothing was changed.
`
	if code != 0 || out != want {
		t.Errorf("code %d, stderr %q, output:\n%s\nwant:\n%s", code, errOut, out, want)
	}
}

func TestInitErrors(t *testing.T) {
	tests := map[string]struct {
		files map[string]string
		want  string
	}{
		"empty folder": {nil, "no Xcode project"},
		"two projects": {map[string]string{"A.xcodeproj/project.pbxproj": "", "B.xcodeproj/project.pbxproj": ""}, "A.xcodeproj, B.xcodeproj"},
		"broken":       {map[string]string{"A.xcodeproj/project.pbxproj": "{ nope"}, "can't read A.xcodeproj"},
		"expo":         {map[string]string{"package.json": `{"dependencies":{"expo":"1","react-native":"1"}}`}, "an Expo project"},
		"react native": {map[string]string{"package.json": `{"dependencies":{"react-native":"1"}}`}, "a React Native project"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for file, content := range tt.files {
				write(t, dir, file, content)
			}
			code, _, errOut := run(dir, "init")
			if code != 1 || !strings.Contains(errOut, tt.want) {
				t.Errorf("code %d, stderr %q, want it to contain %q", code, errOut, tt.want)
			}
		})
	}
}

func TestUnknownCommand(t *testing.T) {
	if code, _, errOut := run(t.TempDir(), "launch"); code != 2 || !strings.Contains(errOut, `unknown command "launch"`) {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
}
