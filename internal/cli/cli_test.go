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
		T /* DemoTests */ = {isa = PBXNativeTarget; name = DemoTests; buildConfigurationList = TL; productType = "com.apple.product-type.bundle.unit-test"; };
		PL = {isa = XCConfigurationList; buildConfigurations = (PD, PR); defaultConfigurationName = Release; };
		AL = {isa = XCConfigurationList; buildConfigurations = (AD, AR); defaultConfigurationName = Release; };
		TL = {isa = XCConfigurationList; buildConfigurations = (TR); defaultConfigurationName = Release; };
		TR = {isa = XCBuildConfiguration; name = Release; buildSettings = {PRODUCT_BUNDLE_IDENTIFIER = com.example.demo.tests; TEST_HOST = "$(BUILT_PRODUCTS_DIR)/Demo.app/$(BUNDLE_EXECUTABLE_FOLDER_PATH)/Demo"; }; };
		PD = {isa = XCBuildConfiguration; name = Debug; buildSettings = {SDKROOT = macosx; }; };
		PR = {isa = XCBuildConfiguration; name = Release; buildSettings = {SDKROOT = macosx; DEVELOPMENT_TEAM = TEAM123456; }; };
		AD = {isa = XCBuildConfiguration; name = Debug; buildSettings = {PRODUCT_BUNDLE_IDENTIFIER = com.example.demo.debug; LD_RUNPATH_SEARCH_PATHS = ("$(inherited)", "@executable_path"); }; };
		AR = {isa = XCBuildConfiguration; name = Release; buildSettings = {PRODUCT_BUNDLE_IDENTIFIER = com.example.demo; }; };
	};
	rootObject = P /* Project object */;
}
`

func scheme(target, archiveConfiguration string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<Scheme version="1.7">
   <BuildAction><BuildActionEntries><BuildActionEntry>
      <BuildableReference BlueprintIdentifier="` + target + `"/>
   </BuildActionEntry></BuildActionEntries></BuildAction>
   <ArchiveAction buildConfiguration="` + archiveConfiguration + `"/>
</Scheme>`
}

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

func TestInitWritesConfig(t *testing.T) {
	project := map[string]string{"Demo.xcodeproj/project.pbxproj": pbxproj}
	withSchemes := map[string]string{
		"Demo.xcodeproj/project.pbxproj":                            pbxproj,
		"Demo.xcodeproj/xcshareddata/xcschemes/Demo.xcscheme":       scheme("A", "Release"),
		"Demo.xcodeproj/xcshareddata/xcschemes/Demo Debug.xcscheme": scheme("A", "Debug"),
		"Demo.xcodeproj/xcshareddata/xcschemes/Tests only.xcscheme": scheme("T", "Release"),
	}
	tests := map[string]struct {
		files map[string]string
		args  []string
		want  string
	}{
		"no project": {nil, nil, "team: \"\"\nschemes:\n  MyApp:\n    name: MyApp\n    bundle_id: com.example.myapp\n"},
		"no project, team": {nil, []string{"--team", "ABCDE12345"},
			"team: ABCDE12345\nschemes:\n  MyApp:\n    name: MyApp\n    bundle_id: com.example.myapp\n"},
		"no shared schemes": {project, nil, "team: TEAM123456\nschemes:\n  Demo:\n    name: Demo\n    bundle_id: com.example.demo\n"},
		"shared schemes": {withSchemes, nil,
			"team: TEAM123456\nschemes:\n  Demo:\n    name: Demo\n    bundle_id: com.example.demo\n  Demo Debug:\n    name: Demo\n    bundle_id: com.example.demo.debug\n"},
		"team flag wins": {project, []string{"--team=ABCDE12345"},
			"team: ABCDE12345\nschemes:\n  Demo:\n    name: Demo\n    bundle_id: com.example.demo\n"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for file, content := range tt.files {
				write(t, dir, file, content)
			}
			code, out, errOut := run(dir, append([]string{"init"}, tt.args...)...)
			got, err := os.ReadFile(filepath.Join(dir, "rampe.yml"))
			if code != 0 || err != nil || string(got) != tt.want {
				t.Fatalf("code %d, stderr %q, err %v, rampe.yml:\n%s\nwant:\n%s", code, errOut, err, got, tt.want)
			}
			if !strings.Contains(out, tt.want) {
				t.Errorf("output doesn't show the file:\n%s", out)
			}
		})
	}
}

func TestInitKeepsExistingConfig(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "rampe.yml", "mine")
	code, _, errOut := run(dir, "init")
	got, _ := os.ReadFile(filepath.Join(dir, "rampe.yml"))
	if code != 1 || string(got) != "mine" || !strings.Contains(errOut, "already exists") {
		t.Errorf("code %d, stderr %q, rampe.yml %q", code, errOut, got)
	}
}

func TestErrors(t *testing.T) {
	broken := map[string]string{"A.xcodeproj/project.pbxproj": "{ nope"}
	two := map[string]string{"A.xcodeproj/project.pbxproj": "", "B.xcodeproj/project.pbxproj": ""}
	tests := map[string]struct {
		files map[string]string
		args  []string
		code  int
		want  string
	}{
		"broken project":  {broken, []string{"init"}, 1, "can't read A.xcodeproj"},
		"two projects":    {two, []string{"init"}, 1, "A.xcodeproj, B.xcodeproj"},
		"bad team":        {nil, []string{"init", "--team", "me"}, 2, "not an Apple team ID"},
		"unknown flag":    {nil, []string{"init", "--dev"}, 2, "-dev"},
		"extra argument":  {nil, []string{"init", "here"}, 2, `unexpected argument "here"`},
		"unknown command": {nil, []string{"launch"}, 2, `unknown command "launch"`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for file, content := range tt.files {
				write(t, dir, file, content)
			}
			code, _, errOut := run(dir, tt.args...)
			if code != tt.code || !strings.Contains(errOut, tt.want) {
				t.Errorf("code %d, stderr %q, want %d and %q", code, errOut, tt.code, tt.want)
			}
			if _, err := os.Stat(filepath.Join(dir, "rampe.yml")); err == nil {
				t.Error("rampe.yml was written")
			}
		})
	}
}
