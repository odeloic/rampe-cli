// Package xcode reads and edits Xcode projects.
package xcode

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	appProductType = "com.apple.product-type.application"
	bundleIDKey    = "PRODUCT_BUNDLE_IDENTIFIER"
	teamKey        = "DEVELOPMENT_TEAM"
	styleKey       = "CODE_SIGN_STYLE"
	identityKey    = "CODE_SIGN_IDENTITY"
)

// ErrNoProject means the folder has no .xcodeproj.
var ErrNoProject = errors.New("no Xcode project in this folder")

// Project is an .xcodeproj. Changes stay in memory until Save.
type Project struct {
	Path    string
	Schemes []*Scheme // the schemes that build an app, sorted by name

	doc    *document
	shared bool // whether Schemes have files, rather than being Xcode's defaults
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
	default:
		return nil, fmt.Errorf("found more than one Xcode project in this folder: %s", strings.Join(found, ", "))
	}

	p := &Project{Path: filepath.Join(dir, found[0])}
	data, err := os.ReadFile(p.File())
	if err != nil {
		return nil, err
	}
	if p.doc, err = parse(string(data)); err != nil {
		return nil, fmt.Errorf("can't read %s: %w", p.Name(), err)
	}
	if p.root().string("isa") != "PBXProject" {
		return nil, fmt.Errorf("can't read %s: it has no project object", p.Name())
	}
	if len(p.apps()) == 0 {
		return nil, fmt.Errorf("%s has no app target", p.Name())
	}
	return p, p.readSchemes()
}

// Name is the project's file name, such as MyApp.xcodeproj.
func (p *Project) Name() string { return filepath.Base(p.Path) }

// Team is the signing team of the first app target, or "" if it has none.
func (p *Project) Team() string {
	app := p.apps()[0]
	return p.setting(app, p.defaultConfiguration(app), teamKey)
}

// BundleID is the bundle ID of the app that s archives.
func (p *Project) BundleID(s *Scheme) string {
	return p.setting(s.app, s.archive, bundleIDKey)
}

// File is the path of the project.pbxproj, which holds the build settings.
func (p *Project) File() string { return filepath.Join(p.Path, "project.pbxproj") }

func (p *Project) objects() *node { return p.doc.root.get("objects") }

func (p *Project) root() *node { return p.objects().get(p.doc.root.string("rootObject")) }

func (p *Project) object(id string) *node { return p.objects().get(id) }

func (p *Project) targets() []string { return p.root().strings("targets") }

func (p *Project) apps() []string {
	return slices.DeleteFunc(p.targets(), func(id string) bool { return !p.isApp(id) })
}

func (p *Project) isApp(target string) bool {
	return p.object(target).string("productType") == appProductType
}

func (p *Project) defaultConfiguration(target string) string {
	list := p.object(p.object(target).string("buildConfigurationList"))
	return list.string("defaultConfigurationName")
}

// configuration returns the ID of owner's build configuration with that name, or
// "". The owner is a target or the project.
func (p *Project) configuration(owner *node, name string) string {
	for _, id := range p.object(owner.string("buildConfigurationList")).strings("buildConfigurations") {
		if p.object(id).string("name") == name {
			return id
		}
	}
	return ""
}

// setting returns a target's value for key. A setting the target lacks comes from
// the project. Values from .xcconfig files are not resolved.
func (p *Project) setting(target, configuration, key string) string {
	for _, owner := range []*node{p.object(target), p.root()} {
		settings := p.object(p.configuration(owner, configuration)).get("buildSettings")
		if v := settings.get(key); v != nil {
			return v.str
		}
	}
	return ""
}
