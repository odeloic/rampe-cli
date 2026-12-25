package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/odeloic/rampe-cli/internal/xcode"
)

func runInit(dir string, out io.Writer) error {
	kind, err := javaScriptKind(dir)
	if err != nil {
		return err
	}
	if kind != "" {
		return fmt.Errorf("this is %s project, which init can't read yet; it only reads native Xcode projects for now", kind)
	}

	project, err := xcode.Open(dir)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "Found %s\n", filepath.Base(project.Path))
	for _, app := range project.Apps {
		fmt.Fprintf(out, "\n%s\n", app.Name)
		row(out, "Platform", app.Platform)
		for _, c := range app.Configurations {
			row(out, c.Name, fmt.Sprintf("%s, %s", orElse(c.BundleID, "no bundle ID"), signing(c)))
		}
	}
	fmt.Fprintln(out)
	row(out, "Schemes", orElse(strings.Join(project.Schemes, ", "), "none shared"))
	fmt.Fprintln(out, "\nNothing was changed.")
	return nil
}

func row(out io.Writer, label, value string) {
	fmt.Fprintf(out, "  %-12s %s\n", label, value)
}

func signing(c xcode.Configuration) string {
	switch {
	case c.Team != "":
		return "team " + c.Team
	case c.SignIdentity == "-":
		return "signed to run locally, no team"
	default:
		return "no team"
	}
}

func orElse(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// javaScriptKind names the kind of React Native project in dir, or returns ""
// when package.json is missing or doesn't use React Native.
func javaScriptKind(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var manifest struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return "", fmt.Errorf("can't read package.json: %w", err)
	}
	if _, ok := manifest.Dependencies["expo"]; ok {
		return "an Expo", nil
	}
	if _, ok := manifest.Dependencies["react-native"]; ok {
		return "a React Native", nil
	}
	return "", nil
}
