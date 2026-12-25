// Package xcode reads Xcode projects.
package xcode

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"howett.net/plist"
)

const appProductType = "com.apple.product-type.application"

// ErrNoProject means the folder has no .xcodeproj.
var ErrNoProject = errors.New("no Xcode project in this folder")

// Project is the part of an .xcodeproj that Rampe cares about.
type Project struct {
	Path    string
	Team    string // the first app's team, or "" if it has none
	Schemes []Scheme
}

// Scheme is a shared scheme that builds an app.
type Scheme struct {
	Name     string
	BundleID string // from the configuration the scheme archives with
}

type object struct {
	ISA                      string         `plist:"isa"`
	Name                     string         `plist:"name"`
	ProductType              string         `plist:"productType"`
	Targets                  []string       `plist:"targets"`
	BuildConfigurationList   string         `plist:"buildConfigurationList"`
	BuildConfigurations      []string       `plist:"buildConfigurations"`
	DefaultConfigurationName string         `plist:"defaultConfigurationName"`
	BuildSettings            map[string]any `plist:"buildSettings"`
}

type pbxproj struct {
	RootObject string            `plist:"rootObject"`
	Objects    map[string]object `plist:"objects"`
}

type xcscheme struct {
	Targets []struct {
		ID string `xml:"BlueprintIdentifier,attr"`
	} `xml:"BuildAction>BuildActionEntries>BuildActionEntry>BuildableReference"`
	Archive struct {
		Configuration string `xml:"buildConfiguration,attr"`
	} `xml:"ArchiveAction"`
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
		return nil, ErrNoProject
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
	var apps []string
	for _, id := range root.Targets {
		if file.Objects[id].ProductType == appProductType {
			apps = append(apps, id)
		}
	}
	if len(apps) == 0 {
		return nil, fmt.Errorf("%s has no app target", filepath.Base(path))
	}
	project.Team = file.setting(file.Objects[apps[0]], "", "DEVELOPMENT_TEAM")

	if project.Schemes, err = file.sharedSchemes(path); err != nil {
		return nil, err
	}
	// Without a shared scheme for an app, Xcode makes one named after each target.
	if len(project.Schemes) == 0 {
		for _, id := range apps {
			app := file.Objects[id]
			project.Schemes = append(project.Schemes, Scheme{app.Name, file.setting(app, "", "PRODUCT_BUNDLE_IDENTIFIER")})
		}
	}
	return project, nil
}

func (f pbxproj) sharedSchemes(path string) ([]Scheme, error) {
	files, err := filepath.Glob(filepath.Join(path, "xcshareddata", "xcschemes", "*.xcscheme"))
	if err != nil {
		return nil, err
	}
	var schemes []Scheme
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		var s xcscheme
		if err := xml.Unmarshal(data, &s); err != nil {
			return nil, fmt.Errorf("can't read %s: %w", filepath.Base(name), err)
		}
		for _, t := range s.Targets {
			if target := f.Objects[t.ID]; target.ProductType == appProductType {
				schemes = append(schemes, Scheme{
					Name:     strings.TrimSuffix(filepath.Base(name), ".xcscheme"),
					BundleID: f.setting(target, s.Archive.Configuration, "PRODUCT_BUNDLE_IDENTIFIER"),
				})
				break
			}
		}
	}
	return schemes, nil
}

// setting returns a target's value for key in the named configuration, or in the
// target's default configuration when the name is empty. A setting the target
// lacks comes from the project. Values from .xcconfig files are not resolved.
func (f pbxproj) setting(target object, configuration, key string) string {
	if configuration == "" {
		configuration = f.Objects[target.BuildConfigurationList].DefaultConfigurationName
	}
	for _, owner := range []object{target, f.Objects[f.RootObject]} {
		for _, id := range f.Objects[owner.BuildConfigurationList].BuildConfigurations {
			config := f.Objects[id]
			if value, ok := config.BuildSettings[key].(string); ok && config.Name == configuration {
				return value
			}
		}
	}
	return ""
}
