package xcode

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	productNameKey = "PRODUCT_NAME"
	moduleNameKey  = "PRODUCT_MODULE_NAME"
	displayNameKey = "INFOPLIST_KEY_CFBundleDisplayName"
)

var (
	notIdentifier = regexp.MustCompile(`[^A-Za-z0-9_]`)
	plistName     = regexp.MustCompile(`<key>(CFBundleDisplayName|CFBundleName)</key>\s*<string>([^<]*)</string>`)
)

// AppName is the name people see for the app that s archives, or "" if it can't
// be read from the project.
func (p *Project) AppName(s *Scheme) string { return p.appName(s.app, s.archive) }

func (p *Project) appName(app, configuration string) string {
	name := p.expand(app, p.setting(app, configuration, displayNameKey))
	if name == "" {
		name = p.productName(app, configuration)
	}
	if strings.Contains(name, "$") {
		return ""
	}
	return name
}

func (p *Project) productName(app, configuration string) string {
	name := p.setting(app, configuration, productNameKey)
	if name == "" {
		name = "$(TARGET_NAME)"
	}
	return p.expand(app, name)
}

func (p *Project) expand(target, value string) string {
	name := p.object(target).string("name")
	return strings.NewReplacer("$(TARGET_NAME)", name, "${TARGET_NAME}", name).Replace(value)
}

func (p *Project) isMac(app, configuration string) bool {
	return p.setting(app, configuration, "SDKROOT") == "macosx" ||
		strings.Contains(p.setting(app, configuration, "SUPPORTED_PLATFORMS"), "macosx")
}

// setAppName renames an app in one configuration. An iOS app with a display name
// only needs that changed. Otherwise the product is renamed, which on a Mac is
// also the name of the .app file.
func (p *Project) setAppName(app, configuration, name string) error {
	hasDisplayName := p.setting(app, configuration, displayNameKey) != ""
	if hasDisplayName {
		if err := p.set(app, configuration, displayNameKey, name); err != nil {
			return err
		}
	}
	old := p.productName(app, configuration)
	if old == name || hasDisplayName && !p.isMac(app, configuration) {
		return nil
	}

	// The Swift module is named after the product. Code imports it by name, so it
	// has to stay the same.
	if p.setting(app, configuration, moduleNameKey) == "" {
		module := notIdentifier.ReplaceAllString(old, "_")
		if strings.Contains(old, "$") {
			module = "$(TARGET_NAME:c99extidentifier)"
		}
		if err := p.set(app, configuration, moduleNameKey, module); err != nil {
			return err
		}
	}
	if err := p.set(app, configuration, productNameKey, name); err != nil {
		return err
	}

	// Unit tests point at the app's file.
	for _, target := range p.targets() {
		settings := p.object(p.configuration(p.object(target), configuration)).get("buildSettings")
		for _, key := range []string{"TEST_HOST", "BUNDLE_LOADER"} {
			host := settings.string(key)
			moved := strings.Replace(host, "/"+old+".app/", "/"+name+".app/", 1)
			if moved == host {
				continue
			}
			if rest, ok := strings.CutSuffix(moved, "/"+old); ok {
				moved = rest + "/" + name
			}
			if err := p.set(target, configuration, key, moved); err != nil {
				return err
			}
			settings = p.object(p.configuration(p.object(target), configuration)).get("buildSettings")
		}
	}
	return nil
}

// fixedName says where an app's Info.plist has a name of its own, which hides
// the one in the build settings, or returns "".
func (p *Project) fixedName(s *Scheme, name string) string {
	file := p.setting(s.app, s.archive, "INFOPLIST_FILE")
	file = strings.TrimPrefix(strings.TrimPrefix(p.expand(s.app, file), "$(SRCROOT)/"), "$(PROJECT_DIR)/")
	if file == "" || filepath.IsAbs(file) {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(p.Path), file))
	if err != nil {
		return ""
	}
	for _, m := range plistName.FindAllStringSubmatch(string(data), -1) {
		if !strings.Contains(m[2], "$") && m[2] != name {
			return fmt.Sprintf("%s: %s sets %s to %q, which hides this name", s.Name, file, m[1], m[2])
		}
	}
	return ""
}
