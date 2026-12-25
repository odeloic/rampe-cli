package cli

import (
	"strings"
	"testing"
)

const commented = `# Signing
team: ABCDE12345

schemes:
    # The real app
    Demo: # live
        bundle_id: com.example.demo

    # For work in progress
    Demo Dev:
        name: Demo Dev
        bundle_id: com.example.demo.dev
        # its own data

# The end
`

func TestSchemeAdd(t *testing.T) {
	long := []string{"Demo Beta", "--bundle-id", "com.example.demo.beta", "--name", "Demo Beta"}
	tests := map[string]struct {
		before string
		args   []string
		want   string
	}{
		"keeps comments and indentation": {commented, long, strings.Replace(commented, "        # its own data\n",
			"        # its own data\n    Demo Beta:\n        name: Demo Beta\n        bundle_id: com.example.demo.beta\n", 1)},
		"flags first, no name": {twoSchemes, []string{"--bundle-id=com.example.live", "live"},
			twoSchemes + "  live:\n    bundle_id: com.example.live\n"},
		"no newline at the end": {strings.TrimSuffix(twoSchemes, "\n"), []string{"live", "--bundle-id=com.example.live"},
			twoSchemes + "  live:\n    bundle_id: com.example.live\n"},
		"Windows line endings": {strings.ReplaceAll(twoSchemes, "\n", "\r\n"), []string{"live", "--bundle-id=com.example.live"},
			strings.ReplaceAll(twoSchemes+"  live:\n    bundle_id: com.example.live\n", "\n", "\r\n")},
		"name that YAML reads as a number": {twoSchemes, []string{"2", "--bundle-id=com.example.two"},
			twoSchemes + "  \"2\":\n    bundle_id: com.example.two\n"},
		"schemes before team": {"schemes:\n  A:\n    bundle_id: a.b\nteam: ABCDE12345\n", []string{"B", "--bundle-id=b.c"},
			"schemes:\n  A:\n    bundle_id: a.b\n  B:\n    bundle_id: b.c\nteam: ABCDE12345\n"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "rampe.yml", tt.before)
			code, _, errOut := run(dir, append([]string{"scheme", "add"}, tt.args...)...)
			if got := read(t, dir, "rampe.yml"); code != 0 || got != tt.want {
				t.Errorf("code %d, stderr %q, rampe.yml:\n%s\nwant:\n%s", code, errOut, got, tt.want)
			}
		})
	}
}

func TestSchemeRemove(t *testing.T) {
	tests := map[string]struct{ before, scheme, want string }{
		"last, with its comments": {commented, "Demo Dev",
			"# Signing\nteam: ABCDE12345\n\nschemes:\n    # The real app\n    Demo: # live\n        bundle_id: com.example.demo\n\n# The end\n"},
		"first": {twoSchemes, "Demo",
			"team: ABCDE12345\nschemes:\n  Demo Dev:\n    bundle_id: com.example.demo.dev\n"},
		"one line": {"schemes:\n  A: {bundle_id: a.b}\n  B: {bundle_id: b.c}\n", "B", "schemes:\n  A: {bundle_id: a.b}\n"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "rampe.yml", tt.before)
			code, out, errOut := run(dir, "scheme", "remove", tt.scheme)
			if got := read(t, dir, "rampe.yml"); code != 0 || got != tt.want {
				t.Errorf("code %d, stderr %q, rampe.yml:\n%s\nwant:\n%s", code, errOut, got, tt.want)
			}
			if out != "Removed "+tt.scheme+" from rampe.yml.\n" {
				t.Errorf("output: %s", out)
			}
		})
	}
}

func TestSchemeAddApplyRemove(t *testing.T) {
	dir := demo(t, "schemes:\n  Demo:\n    bundle_id: com.example.demo\n")
	if code, _, errOut := run(dir, "scheme", "add", "Demo Dev", "--bundle-id", "com.example.demo.dev"); code != 0 {
		t.Fatal(errOut)
	}
	if read(t, dir, projectFile) != pbxproj {
		t.Error("scheme add changed the Xcode project")
	}
	apply(t, dir)
	applied := read(t, dir, projectFile)

	code, out, errOut := run(dir, "scheme", "remove", "Demo Dev")
	if code != 0 || !strings.Contains(out, "still in Demo.xcodeproj") {
		t.Errorf("code %d, stderr %q, output:\n%s", code, errOut, out)
	}
	if read(t, dir, projectFile) != applied || bundleIDs(t, dir)["Demo Dev"] != "com.example.demo.dev" {
		t.Error("scheme remove changed the Xcode project")
	}
	if out := apply(t, dir); !strings.Contains(out, "Demo Dev is not in rampe.yml, left in place") {
		t.Errorf("apply said:\n%s", out)
	}
}

func TestSchemeList(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "rampe.yml", commented)
	want := `SCHEME     NAME       BUNDLE ID
Demo       -          com.example.demo
Demo Dev   Demo Dev   com.example.demo.dev
`
	if code, out, errOut := run(dir, "scheme", "list"); code != 0 || out != want {
		t.Errorf("code %d, stderr %q, output:\n%s\nwant:\n%s", code, errOut, out, want)
	}
}

func TestSchemeErrors(t *testing.T) {
	one := "schemes:\n  Demo:\n    bundle_id: com.example.demo\n"
	id := "--bundle-id=com.example.new"
	tests := map[string]struct {
		yml  string
		args []string
		code int
		want string
	}{
		"no command":        {one, nil, 2, "needs add, list or remove"},
		"unknown command":   {one, []string{"rename"}, 2, `"scheme rename"`},
		"no scheme name":    {one, []string{"add", id}, 2, "scheme add needs the name"},
		"unquoted name":     {one, []string{"add", "Demo", "Dev", id}, 2, "put quotes around"},
		"no bundle ID":      {one, []string{"add", "Dev"}, 2, "needs --bundle-id"},
		"bad bundle ID":     {one, []string{"add", "Dev", "--bundle-id", "my app"}, 2, "not a bundle ID"},
		"bad scheme name":   {one, []string{"add", "a/b", id}, 2, "can't be a scheme name"},
		"bad app name":      {one, []string{"add", "Dev", id, "--name", "a/b"}, 2, "can't be an app name"},
		"already there":     {one, []string{"add", "demo", id}, 1, "Demo is already in rampe.yml"},
		"not there":         {twoSchemes, []string{"remove", "Dev"}, 1, "which has Demo, Demo Dev"},
		"only scheme":       {one, []string{"remove", "Demo"}, 1, "needs at least one"},
		"can't be edited":   {"schemes: {Demo: {bundle_id: a.b}}\n", []string{"add", "Dev", id}, 1, "edit it by hand"},
		"used by the other": {"schemes:\n  A: &a\n    bundle_id: a.b\n  B: *a\n", []string{"remove", "A"}, 1, "edit it by hand"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "rampe.yml", tt.yml)
			code, _, errOut := run(dir, append([]string{"scheme"}, tt.args...)...)
			if code != tt.code || !strings.Contains(errOut, tt.want) {
				t.Errorf("code %d, stderr %q, want %d and %q", code, errOut, tt.code, tt.want)
			}
			if read(t, dir, "rampe.yml") != tt.yml {
				t.Error("rampe.yml was changed")
			}
		})
	}

	if code, _, errOut := run(t.TempDir(), "scheme", "list"); code != 1 || !strings.Contains(errOut, "run rampe init") {
		t.Errorf("without rampe.yml: code %d, stderr %q", code, errOut)
	}
}
