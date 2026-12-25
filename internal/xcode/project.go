// Package xcode reads Xcode projects.
package xcode

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"howett.net/plist"
)

const appProductType = "com.apple.product-type.application"

// Project is the part of an .xcodeproj that Rampe cares about.
type Project struct {
	Path    string
	Apps    []App
	Schemes []string // shared schemes only, sorted by name
}

// App is one application target.
type App struct {
	Name           string
	Platform       string
	Configurations []Configuration
}

// Configuration holds a target's settings for one build configuration. Settings
// the target doesn't set are taken from the project's configuration of the same
// name. Values from .xcconfig files are not resolved.
type Configuration struct {
	Name         string
	BundleID     string
	Team         string
	SignIdentity string
}

type object struct {
	ISA                    string         `plist:"isa"`
	Name                   string         `plist:"name"`
	ProductType            string         `plist:"productType"`
	Targets                []string       `plist:"targets"`
	BuildConfigurationList string         `plist:"buildConfigurationList"`
	BuildConfigurations    []string       `plist:"buildConfigurations"`
	BuildSettings          map[string]any `plist:"buildSettings"`
}

type pbxproj struct {
	RootObject string            `plist:"rootObject"`
	Objects    map[string]object `plist:"objects"`
}

// Open reads the only .xcodeproj in dir.
func Open(dir string) (*Project, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, e := range entries {
		if e.IsDir() && filepath.Ext(e.Name()) == ".xcodeproj" {
			found = append(found, e.Name())
		}
	}
	switch len(found) {
	case 0:
		return nil, errors.New("no Xcode project in this folder; run rampe from the folder that holds your .xcodeproj")
	case 1:
		return read(filepath.Join(dir, found[0]))
	default:
		return nil, fmt.Errorf("found more than one Xcode project in this folder: %s", strings.Join(found, ", "))
	}
}

func read(path string) (*Project, error) {
	data, err := os.ReadFile(filepath.Join(path, "project.pbxproj"))
	if err != nil {
		return nil, err
	}
	var file pbxproj
	if _, err := plist.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("can't read %s: %w", filepath.Base(path), err)
	}
	root, ok := file.Objects[file.RootObject]
	if !ok || root.ISA != "PBXProject" {
		return nil, fmt.Errorf("can't read %s: it has no project object", filepath.Base(path))
	}

	project := &Project{Path: path}
	shared := file.settings(root)
	for _, id := range root.Targets {
		target := file.Objects[id]
		if target.ProductType == appProductType {
			project.Apps = append(project.Apps, file.app(target, shared))
		}
	}
	if len(project.Apps) == 0 {
		return nil, fmt.Errorf("%s has no app target", filepath.Base(path))
	}

	project.Schemes, err = schemes(path)
	return project, err
}

func (f pbxproj) app(target object, shared map[string]map[string]any) App {
	app := App{Name: target.Name}
	for _, id := range f.Objects[target.BuildConfigurationList].BuildConfigurations {
		config := f.Objects[id]
		get := func(key string) string {
			if v, ok := config.BuildSettings[key].(string); ok {
				return v
			}
			v, _ := shared[config.Name][key].(string)
			return v
		}
		app.Configurations = append(app.Configurations, Configuration{
			Name:         config.Name,
			BundleID:     get("PRODUCT_BUNDLE_IDENTIFIER"),
			Team:         get("DEVELOPMENT_TEAM"),
			SignIdentity: get("CODE_SIGN_IDENTITY"),
		})
		if app.Platform == "" {
			app.Platform = platform(get("SDKROOT"), get("SUPPORTED_PLATFORMS"))
		}
	}
	return app
}

// settings maps each of owner's configuration names to its build settings.
func (f pbxproj) settings(owner object) map[string]map[string]any {
	byName := map[string]map[string]any{}
	for _, id := range f.Objects[owner.BuildConfigurationList].BuildConfigurations {
		config := f.Objects[id]
		byName[config.Name] = config.BuildSettings
	}
	return byName
}

func platform(sdk, supported string) string {
	platforms := strings.Fields(supported)
	mac := sdk == "macosx" || slices.Contains(platforms, "macosx")
	ios := sdk == "iphoneos" || slices.Contains(platforms, "iphoneos")
	switch {
	case mac && ios:
		return "iOS and macOS"
	case mac:
		return "macOS"
	case ios:
		return "iOS"
	default:
		return "unknown"
	}
}

func schemes(path string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(path, "xcshareddata", "xcschemes", "*.xcscheme"))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, file := range files {
		names = append(names, strings.TrimSuffix(filepath.Base(file), ".xcscheme"))
	}
	slices.Sort(names)
	return names, nil
}
